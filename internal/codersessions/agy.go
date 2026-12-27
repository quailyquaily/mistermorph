package codersessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

const agySignIn = "agy is not signed in: run agy once in a terminal and sign in with a Google account, then try again"

// agyACPArgs builds the command line for a persistent `agy acp` stdio server,
// disabling telemetry via the `agy acp --disable-telemetry` flag.
func agyACPArgs(bypass bool) []string {
	args := []string{"acp", "--disable-telemetry"}
	if bypass {
		args = append(args, "--dangerously-skip-permissions")
	}
	return args
}

// agyACP runs one prompt over `agy acp` (retained while the default `agy` path uses headless
// `stream-json` so `agy` honors `~/.gemini/antigravity-cli/settings.json` model selection).
func (s *session) agyACP(ctx context.Context, req Request) (string, coderusage.Run, bool, error) {
	run := coderusage.Run{Backend: "agy"}
	var answer strings.Builder
	var textOut textStream
	var tools acpToolTracker
	noted := 0 // how much of the answer was handed over as notes
	lastStep := ""
	var pendingPerm json.RawMessage
	replyText := func() string {
		if req.Stream != nil {
			return textOut.buf.String()
		}
		return answer.String()
	}
	handle := func(m message) error {
		if m.Method == "session/update" {
			var p struct {
				SessionID string `json:"sessionId"`
				Update    struct {
					Kind string `json:"sessionUpdate"`
					// A message chunk's content is one block; a tool call's is a list of them.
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
			if err := json.Unmarshal(m.Params, &p); err != nil {
				return nil
			}
			if p.SessionID != s.id {
				return nil
			}
			switch p.Update.Kind {
			case "agent_message_chunk":
				var block struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				// A block that is not text (an image, a resource) has nothing to show here.
				_ = json.Unmarshal(p.Update.Content, &block)
				if block.Text != "" && (block.Type == "" || block.Type == "text") {
					answer.WriteString(block.Text)
					textOut.write(req, block.Text)
				}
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
				// What agy wrote before it went on working is a note of its own, whole, not
				// the chunks it arrived in.
				note(req, strings.TrimSpace(answer.String()[noted:]))
				noted = answer.Len()
				textOut.onTool()
				// An update carries only what changed: without a title it says nothing new,
				// and with the same one it would repeat the line.
				step := strings.TrimPrefix(p.Update.KindTool+": "+p.Update.Title, ": ")
				if p.Update.Title != "" && step != lastStep {
					lastStep = step
					progress(req, step)
				}
				tools.emit(req, p.Update.Kind, p.Update.ToolCallID, p.Update.KindTool, p.Update.Title, p.Update.Status, p.Update.RawInput, p.Update.RawOutput, p.Update.Content)
			case "plan":
				progress(req, "planning")
				emitStream(req, Event{Kind: EventPlan, Plan: acpPlanSteps(p.Update.Entries)})
			case "current_model_update":
				s.model = p.Update.CurrentModelID
			}
			return nil
		}
		if len(m.ID) == 0 {
			return nil
		}
		if m.Method != "session/request_permission" {
			return fmt.Errorf("agy needs a user answer (%s): %s", m.Method, m.Params)
		}
		pendingPerm = m.ID
		var p agyPermissionParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			pendingPerm = nil
			return err
		}
		planText, planSteps := agyPermissionPlan(p)
		if planText != "" || len(planSteps) > 0 {
			emitStream(req, Event{Kind: EventPlan, Text: planText, Plan: planSteps})
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		choice := -1
		if req.BypassApprovals {
			for i, o := range p.Options {
				if o.Kind == "allow_once" {
					choice = i
					break
				}
			}
		} else {
			q := Question{Text: firstNonEmptyString(p.ToolCall.Title, planText), ChoicesOnly: true}
			for _, o := range p.Options {
				q.Options = append(q.Options, o.Name)
			}
			a, err := ask(ctx, req, q)
			if err != nil {
				return err
			}
			choice = a.Option
		}
		if choice < 0 || choice >= len(p.Options) {
			pendingPerm = nil
			return fmt.Errorf("agy returned an invalid permission choice")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		pendingPerm = nil
		return s.rpc.reply(ctx, m.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": p.Options[choice].ID}})
	}
	if s.rpc == nil {
		r, err := startRPC(req, agyACPArgs(req.BypassApprovals)...)
		if err != nil {
			return "", run, false, err
		}
		s.rpc = r
		initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		raw, err := r.call(initCtx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]any{"name": "mistermorph", "version": "1"}}, nil)
		if err != nil {
			return "", run, false, err
		}
		var capabilities struct {
			AgentCapabilities struct {
				SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
				LoadSession         bool                       `json:"loadSession"`
			} `json:"agentCapabilities"`
		}
		_ = json.Unmarshal(raw, &capabilities)
		openAuthErr := func(err error) bool {
			return coderusage.IsAgyAuthError(err.Error()) || strings.Contains(strings.ToLower(err.Error()), "auth")
		}
		resumeID := s.id
		if resumeID == "" {
			resumeID = strings.TrimSpace(req.SessionID)
		}
		opened := false
		if resumeID != "" {
			method := ""
			if _, ok := capabilities.AgentCapabilities.SessionCapabilities["resume"]; ok {
				method = "session/resume"
			} else if capabilities.AgentCapabilities.LoadSession {
				method = "session/load"
			}
			if method != "" {
				// No handler during reopen: session/load replays earlier conversation messages.
				raw, err = r.call(initCtx, method, map[string]any{"sessionId": resumeID, "cwd": req.CWD, "mcpServers": []any{}}, nil)
				if err == nil {
					opened = true
				} else if openAuthErr(err) {
					run.NotSignedIn = true
					return "", run, false, fmt.Errorf("%s", agySignIn)
				} else if initCtx.Err() != nil || r.ended() {
					return "", run, false, err
				}
			}
			if !opened {
				// Saved session is gone or cannot be reopened: fall back cleanly to a fresh session.
				s.setID("")
			}
		}
		if !opened {
			raw, err = r.call(initCtx, "session/new", map[string]any{"cwd": req.CWD, "mcpServers": []any{}}, nil)
			if err != nil {
				if openAuthErr(err) {
					run.NotSignedIn = true
					return "", run, false, fmt.Errorf("%s", agySignIn)
				}
				return "", run, false, err
			}
		}
		var result struct {
			SessionID string `json:"sessionId"`
			Models    struct {
				Current string `json:"currentModelId"`
			} `json:"models"`
		}
		if err = json.Unmarshal(raw, &result); err != nil {
			return "", run, false, err
		}
		if result.SessionID != "" {
			s.setID(result.SessionID)
		} else if opened && resumeID != "" {
			s.setID(resumeID)
		}
		s.model = result.Models.Current
		if s.id == "" {
			return "", run, false, fmt.Errorf("agy returned no session id")
		}
	}
	reportSession(req, s.id)
	if req.Process != nil {
		req.Process(s.rpc.cmd.Process.Pid)
	}
	if err := ctx.Err(); err != nil {
		return replyText(), run, false, err
	}
	raw, err := s.rpc.call(ctx, "session/prompt", map[string]any{"sessionId": s.id, "prompt": []any{map[string]any{"type": "text", "text": req.Task}}}, handle)
	if err != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), cancelGraceWindow)
		defer stopCancel()
		if len(pendingPerm) > 0 {
			_ = s.rpc.reply(stopCtx, pendingPerm, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
		}
		if ctx.Err() != nil {
			_ = s.rpc.notify(stopCtx, "session/cancel", map[string]any{"sessionId": s.id})
			cancelRaw, settled := s.acpAwaitCancelled(stopCtx)
			if len(cancelRaw) > 0 {
				_, _ = s.applyAgyPromptResult(&run, cancelRaw)
			}
			return replyText(), run, settled && !s.rpc.ended(), ctx.Err()
		}
		return replyText(), run, false, err
	}
	stopReason, parseErr := s.applyAgyPromptResult(&run, raw)
	if parseErr != nil {
		return replyText(), run, false, parseErr
	}
	if stopReason != "end_turn" {
		return replyText(), run, false, fmt.Errorf("agy prompt ended: %s", stopReason)
	}
	return replyText(), run, false, nil
}

func (s *session) applyAgyPromptResult(run *coderusage.Run, raw json.RawMessage) (string, error) {
	var result struct {
		Stop  string `json:"stopReason"`
		Usage struct {
			Input   int64 `json:"inputTokens"`
			Output  int64 `json:"outputTokens"`
			Read    int64 `json:"cachedReadTokens"`
			Write   int64 `json:"cachedWriteTokens"`
			Thought int64 `json:"thoughtTokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	u := result.Usage
	// The model agy says it runs, so the catalog can price it; a model the catalog has no price
	// for keeps its tokens and no cost. ACP reports the prompt's total, not its requests: the
	// prompt is priced as one request.
	if u.Input > 0 || u.Output > 0 || u.Read > 0 || u.Write > 0 || u.Thought > 0 || result.Stop == "end_turn" {
		model := s.model
		if model == "" {
			model = "agy"
		}
		run.Turns = 1
		run.Models = []coderusage.ModelUsage{{Model: model, InputTokens: u.Input, CachedInputTokens: u.Read, CacheCreationInputTokens: u.Write, OutputTokens: u.Output, ReasoningTokens: u.Thought}}
	}
	return result.Stop, nil
}

// acpAwaitCancelled reads what an ACP server (agy, grok) sends after session/cancel until it
// answers the in-flight session/prompt request or stopCtx elapses, returning any JSON result
// payload so usage reported on a cancelled prompt is preserved.
func (s *session) acpAwaitCancelled(stopCtx context.Context) (json.RawMessage, bool) {
	if s.rpc == nil || s.rpc.ended() {
		return nil, false
	}
	id := fmt.Sprint(s.rpc.next)
	for {
		m, err := s.rpc.read(stopCtx)
		if err != nil {
			return nil, false
		}
		if m.Method == "" {
			if string(m.ID) == id {
				return m.Result, true
			}
			continue
		}
		if len(m.ID) > 0 {
			_ = s.rpc.reply(stopCtx, m.ID, grokPending{method: strings.TrimPrefix(m.Method, "_")}.cancelled())
		}
	}
}

type agyPermissionParams struct {
	PlanContent string         `json:"planContent"`
	Plan        string         `json:"plan"`
	Entries     []acpPlanEntry `json:"entries"`
	ToolCall    struct {
		Title     string          `json:"title"`
		Kind      string          `json:"kind"`
		Content   json.RawMessage `json:"content"`
		RawInput  json.RawMessage `json:"rawInput"`
		RawOutput json.RawMessage `json:"rawOutput"`
		Entries   []acpPlanEntry  `json:"entries"`
	} `json:"toolCall"`
	Options []struct {
		ID   string `json:"optionId"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"options"`
}

// agyPermissionPlan extracts plan content from an agy session/request_permission payload so plan
// approvals reach the event stream as EventPlan without falsely tagging regular tool approvals.
func agyPermissionPlan(p agyPermissionParams) (string, []PlanStep) {
	steps := acpPlanSteps(p.Entries)
	if len(steps) == 0 {
		steps = acpPlanSteps(p.ToolCall.Entries)
	}
	text := strings.TrimSpace(firstNonEmptyString(p.PlanContent, p.Plan))
	var rawIn struct {
		PlanContent string         `json:"planContent"`
		Plan        string         `json:"plan"`
		Content     string         `json:"content"`
		Entries     []acpPlanEntry `json:"entries"`
	}
	if len(p.ToolCall.RawInput) > 0 && json.Unmarshal(p.ToolCall.RawInput, &rawIn) == nil {
		if text == "" {
			text = strings.TrimSpace(firstNonEmptyString(rawIn.PlanContent, rawIn.Plan))
		}
		if len(steps) == 0 {
			steps = acpPlanSteps(rawIn.Entries)
		}
	}
	isPlanTool := strings.Contains(strings.ToLower(p.ToolCall.Kind), "plan") ||
		strings.Contains(strings.ToLower(p.ToolCall.Title), "plan")
	if isPlanTool && text == "" {
		text = strings.TrimSpace(firstNonEmptyString(
			acpContentText(p.ToolCall.Content),
			rawIn.Content,
			acpRawOutputText(p.ToolCall.RawOutput),
		))
	}
	if len(steps) == 0 && text != "" {
		steps = codexPlanSteps(text)
	}
	return text, steps
}
