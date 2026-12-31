package codersessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

// Muse Code (`muse`) as an ACP agent: `muse acp -c <key>=<value> ...`, ACP v1 as JSON lines over
// stdio (Muse Code 1.5.5, 2026-12-31). It follows copilot.go and shares its transport (rpc.go),
// stream events (stream.go) and elicitation mapping; what is Muse's own:
//
//   - The settings come after the subcommand: `muse -c k=v acp` is refused ("unknown argument
//     `acp`"). They and the environment (coderusage.MuseEnv) are the same for every process and
//     turn off self-update, remote feature configuration, telemetry, feedback and diagnostic
//     upload, cross-session messaging and computer use. The remote and cross-device servers
//     (`muse serve --listen`, `--join`, `--enable-remote`) are never started.
//   - `muse acp` has no approval flag: approval is a session mode. With BypassApprovals the
//     session is switched to the mode "allowAll" (session/set_mode) once it is open. The CLI keeps
//     a session's mode with the session, so a reopened session that is still in "allowAll"
//     without BypassApprovals is put back to "onRequest", the mode of a new session, before a turn.
//   - A missing sign-in is the JSON-RPC error -32000 "log in to Muse before opening a session",
//     answered to session/new.
const (
	museSignIn = "muse is not signed in: run `muse login` in a terminal, then try again"
	// museNoTextReply is returned when Muse Code ends a turn with no assistant text.
	museNoTextReply = "Muse Code finished this task without a text reply."
	// museNewSessionNote explains that a cold session could not be reopened.
	museNewSessionNote = "Muse Code could not reopen the earlier session: this task starts a new one, without the earlier conversation."
	// museAllowAllNote says the session stayed in its asking mode though approvals are off.
	museAllowAllNote = "Muse Code could not switch this session to its allow-all mode; its approval requests are allowed one by one instead."
	museExitGrace    = 3 * time.Second

	// The approval modes of a Muse session used here, as session/new lists them (availableModes).
	museModeAllowAll  = "allowAll"
	museModeOnRequest = "onRequest"
)

// museConfigFlags are the settings every `muse acp` process is started with.
var museConfigFlags = []string{
	"feature_config.enabled=false",
	"local_session_messaging.enabled=false",
	"tools.cua.enabled=false",
	"telemetry.enabled=false",
	"tui.feedback_enabled=false",
	"tui.diagnostic_upload_enabled=false",
}

// museArgs is the command line of the session's process: the subcommand first, then its flags.
func museArgs() []string {
	args := []string{"acp"}
	for _, kv := range museConfigFlags {
		args = append(args, "-c", kv)
	}
	return args
}

func (s *session) muse(ctx context.Context, req Request) (string, coderusage.Run, bool, error) {
	run := coderusage.Run{Backend: coderusage.BackendMuse}
	var answer strings.Builder
	var textOut textStream
	var tools acpToolTracker
	noted := 0
	gap := false
	lastStep := ""
	var pending *grokPending
	replyText := func() string {
		if req.Stream != nil {
			return textOut.buf.String()
		}
		return answer.String()
	}

	// Tokens are recorded only when the CLI reports them in the prompt's result, as ACP's `usage`
	// object; Muse Code 1.5.5 was seen answering without one (echo provider), and its
	// `usage_update` session updates carry the context window's fill, not a run's tokens.
	applyUsage := func(promptResult json.RawMessage) {
		if len(promptResult) == 0 {
			return
		}
		model := firstNonEmptyString(strings.TrimSpace(s.model), coderusage.BackendMuse)
		if models := acpPromptResultUsage(promptResult, model); len(models) > 0 {
			run.Turns = 1
			run.Models = models
		}
	}

	handle := func(m message) error {
		method := strings.TrimPrefix(m.Method, "_")
		if m.Method == "session/update" {
			var p struct {
				SessionID string `json:"sessionId"`
				Update    struct {
					Kind           string          `json:"sessionUpdate"`
					Content        json.RawMessage `json:"content"`
					ToolCallID     string          `json:"toolCallId"`
					Title          string          `json:"title"`
					KindTool       string          `json:"kind"`
					Status         string          `json:"status"`
					RawInput       json.RawMessage `json:"rawInput"`
					RawOutput      json.RawMessage `json:"rawOutput"`
					Entries        []acpPlanEntry  `json:"entries"`
					CurrentModelID string          `json:"currentModelId"`
				} `json:"update"`
			}
			if err := json.Unmarshal(m.Params, &p); err != nil || p.SessionID != s.id {
				return nil
			}
			switch p.Update.Kind {
			case "agent_message_chunk":
				var block struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				_ = json.Unmarshal(p.Update.Content, &block)
				if block.Text == "" || (block.Type != "" && block.Type != "text") {
					break
				}
				if gap {
					answer.WriteString("\n\n")
					gap = false
				}
				answer.WriteString(block.Text)
				textOut.write(req, block.Text)
			case "agent_thought_chunk":
				var block struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				_ = json.Unmarshal(p.Update.Content, &block)
				if block.Text != "" && (block.Type == "" || block.Type == "text") {
					emitStream(req, Event{Kind: EventThinkingDelta, Text: block.Text})
				}
			case "tool_call", "tool_call_update":
				note(req, strings.TrimSpace(answer.String()[noted:]))
				noted = answer.Len()
				gap = noted > 0
				textOut.onTool()
				step := grokStep(p.Update.Title)
				if step != "" && step != lastStep {
					lastStep = step
					progress(req, step)
				}
				tools.emit(req, p.Update.Kind, p.Update.ToolCallID, p.Update.KindTool, p.Update.Title, p.Update.Status, p.Update.RawInput, p.Update.RawOutput, p.Update.Content)
			case "plan":
				progress(req, "planning")
				emitStream(req, Event{Kind: EventPlan, Plan: acpPlanSteps(p.Update.Entries)})
			case "current_model_update":
				if modelID := strings.TrimSpace(p.Update.CurrentModelID); modelID != "" {
					s.model = modelID
				}
			}
			return nil
		}
		if len(m.ID) == 0 || m.Method == "" {
			return nil
		}
		pending = &grokPending{id: m.ID, method: method}
		var (
			result any
			err    error
		)
		switch method {
		case "session/request_permission":
			result, err = s.musePermission(WithAskID(ctx, string(m.ID)), req, m.Params)
		case "elicitation/create":
			result, err = s.copilotElicitation(WithAskID(ctx, string(m.ID)), req, m.Params)
		default:
			pending = nil
			_ = s.rpc.replyError(ctx, m.ID, -32601, "Method not found")
			return fmt.Errorf("muse sent a request this host does not answer: %s", m.Method)
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		pending = nil
		return s.rpc.reply(ctx, m.ID, result)
	}

	if s.rpc == nil {
		start := req
		start.Env = coderusage.MuseEnv(req.Env)
		r, err := startRPC(start, museArgs()...)
		if err != nil {
			return "", run, false, err
		}
		r.grace = museExitGrace
		s.rpc = r
		initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := s.museOpen(initCtx, req); err != nil {
			if museAuthError(err) {
				run.NotSignedIn = true
				return "", run, false, errors.New(museSignIn)
			}
			return "", run, false, museError(err)
		}
	}
	reportSession(req, s.id)
	if req.Process != nil {
		req.Process(s.rpc.cmd.Process.Pid)
	}
	if err := ctx.Err(); err != nil {
		return replyText(), run, false, err
	}

	raw, err := s.rpc.call(ctx, "session/prompt", map[string]any{
		"sessionId": s.id,
		"prompt":    []any{map[string]any{"type": "text", "text": req.Task}},
	}, handle)
	if err != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), cancelGraceWindow)
		defer stopCancel()
		if pending != nil {
			_ = s.rpc.reply(stopCtx, pending.id, pending.cancelled())
		}
		if ctx.Err() != nil {
			_ = s.rpc.notify(stopCtx, "session/cancel", map[string]any{"sessionId": s.id})
			cancelRaw, settled := s.acpAwaitCancelled(stopCtx)
			applyUsage(cancelRaw)
			return replyText(), run, settled && !s.rpc.ended(), ctx.Err()
		}
		if museAuthError(err) {
			run.NotSignedIn = true
			return replyText(), run, false, errors.New(museSignIn)
		}
		return replyText(), run, false, museError(err)
	}

	var result struct {
		Stop string `json:"stopReason"`
	}
	if err = json.Unmarshal(raw, &result); err != nil {
		return replyText(), run, false, fmt.Errorf("muse answered the prompt with a result this host cannot read: %w", err)
	}
	applyUsage(raw)

	switch result.Stop {
	case "end_turn":
	case "":
		return replyText(), run, false, fmt.Errorf("muse prompt ended without a stop reason")
	default:
		return replyText(), run, false, fmt.Errorf("muse prompt ended: %s", result.Stop)
	}
	if strings.TrimSpace(replyText()) == "" {
		if req.Stream != nil {
			textOut.write(req, museNoTextReply)
			return textOut.buf.String(), run, false, nil
		}
		return museNoTextReply, run, false, nil
	}
	return replyText(), run, false, nil
}

// museOpen does the handshake and opens the session: the one the scope had, reopened by what the
// CLI advertises (session/resume, else session/load), or a new one; then sets its approval mode.
func (s *session) museOpen(ctx context.Context, req Request) error {
	clientCaps := map[string]any{}
	// Without the form capability Muse cancels a question of its own and goes on with the turn.
	if req.CanAsk && !req.BypassApprovals {
		clientCaps["elicitation"] = map[string]any{"form": map[string]any{}}
	}
	s.acpCanReopen = false
	raw, err := s.rpc.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": clientCaps,
		"clientInfo":         map[string]any{"name": "mistermorph", "version": "1"},
	}, nil)
	if err != nil {
		return err
	}
	method := acpReopenMethod(raw)
	s.acpCanReopen = method != ""

	resumeID := s.id
	if resumeID == "" {
		resumeID = strings.TrimSpace(req.SessionID)
	}
	if resumeID != "" {
		if method != "" {
			// Reopen with a nil handler so replayed history updates are not emitted as the new turn.
			raw, err = s.rpc.call(ctx, method, map[string]any{"sessionId": resumeID, "cwd": req.CWD, "mcpServers": []any{}}, nil)
			if err == nil {
				var result struct {
					SessionID string `json:"sessionId"`
				}
				_ = json.Unmarshal(raw, &result)
				if result.SessionID != "" {
					s.setID(result.SessionID)
				} else {
					s.setID(resumeID)
				}
				s.copilotModel(raw)
				return s.museMode(ctx, req, raw)
			}
			if museAuthError(err) || ctx.Err() != nil || s.rpc.ended() {
				return err
			}
		}
		s.setID("")
		s.model = ""
		note(req, museNewSessionNote)
	}

	raw, err = s.rpc.call(ctx, "session/new", map[string]any{"cwd": req.CWD, "mcpServers": []any{}}, nil)
	if err != nil {
		return err
	}
	var result struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(raw, &result)
	if result.SessionID == "" {
		return fmt.Errorf("muse returned no session id")
	}
	s.setID(result.SessionID)
	s.copilotModel(raw)
	return s.museMode(ctx, req, raw)
}

// museMode sets the approval mode of the session just opened, whose session/new, session/load or
// session/resume result is opened. With BypassApprovals it asks for "allowAll"; if the CLI
// refuses, the turn still runs, its approval requests allowed one by one (musePermission).
// Without it, a session the CLI reopened in "allowAll" (it keeps the mode an earlier bypassing
// run set) is put back to "onRequest", and the session is not used if that fails: it would run
// every action unasked.
func (s *session) museMode(ctx context.Context, req Request, opened json.RawMessage) error {
	var result struct {
		Modes struct {
			Current string `json:"currentModeId"`
		} `json:"modes"`
	}
	_ = json.Unmarshal(opened, &result)
	current := strings.TrimSpace(result.Modes.Current)
	if req.BypassApprovals {
		if current == museModeAllowAll {
			return nil
		}
		if _, err := s.rpc.call(ctx, "session/set_mode", map[string]any{"sessionId": s.id, "modeId": museModeAllowAll}, nil); err != nil {
			if ctx.Err() != nil || s.rpc.ended() || museAuthError(err) {
				return err
			}
			note(req, museAllowAllNote)
		}
		return nil
	}
	if current != museModeAllowAll {
		return nil
	}
	if _, err := s.rpc.call(ctx, "session/set_mode", map[string]any{"sessionId": s.id, "modeId": museModeOnRequest}, nil); err != nil {
		if ctx.Err() != nil || s.rpc.ended() || museAuthError(err) {
			return err
		}
		return fmt.Errorf("muse reopened the session in its allow-all mode and could not leave it: %w", museError(err))
	}
	return nil
}

// musePermission answers session/request_permission: through the user (req.Ask), or by allowing
// once when approvals are bypassed and the CLI asks all the same.
func (s *session) musePermission(ctx context.Context, req Request, params json.RawMessage) (any, error) {
	var p struct {
		ToolCall struct {
			Title string `json:"title"`
			Kind  string `json:"kind"`
		} `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("muse asked for an approval this host cannot read: %w", err)
	}
	title := firstNonEmptyString(strings.TrimSpace(p.ToolCall.Title), strings.TrimSpace(p.ToolCall.Kind), "an action")
	choice := -1
	if req.BypassApprovals {
		for i, o := range p.Options {
			if o.Kind == "allow_once" {
				choice = i
				break
			}
		}
		if choice < 0 {
			return nil, fmt.Errorf("muse asked for an approval it should not need, and offers no way to allow it once: %s", title)
		}
		note(req, "Muse Code asked for an approval though approvals are off for it; allowed once: "+title)
	} else {
		q := Question{Text: title, ChoicesOnly: true}
		for _, o := range p.Options {
			q.Options = append(q.Options, o.Name)
		}
		a, err := ask(ctx, req, q)
		if err != nil {
			return nil, err
		}
		choice = a.Option
	}
	if choice < 0 || choice >= len(p.Options) {
		return nil, fmt.Errorf("muse returned an invalid permission choice")
	}
	return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": p.Options[choice].ID}}, nil
}

// museAuthError reports a missing sign-in: ACP's auth_required code (-32000), which Muse answers
// session/new with, or its wording.
func museAuthError(err error) bool {
	if err == nil {
		return false
	}
	var call *callError
	if errors.As(err, &call) {
		if call.Code == -32000 || coderusage.IsMuseSignInError(call.Message) {
			return true
		}
		var data struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(call.Data, &data) == nil && coderusage.IsMuseSignInError(data.Message) {
			return true
		}
		return false
	}
	return coderusage.IsMuseSignInError(err.Error())
}

func museError(err error) error {
	var call *callError
	if !errors.As(err, &call) {
		return err
	}
	return fmt.Errorf("muse %s failed: %s", call.method, call.Message)
}
