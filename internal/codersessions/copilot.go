package codersessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

// GitHub Copilot CLI (`copilot`) as an ACP agent:
// `copilot --acp --disable-builtin-mcps --no-auto-update` (plus `--allow-all` when BypassApprovals
// is true). Built-in MCP servers are always disabled so remote GitHub operations do not run under
// local coding permissions.

const (
	copilotSignIn = "copilot is not signed in: run copilot login in a terminal or set COPILOT_GITHUB_TOKEN, then try again"
	// copilotNoTextReply is returned when Copilot ends a turn with no assistant text.
	copilotNoTextReply = "GitHub Copilot CLI finished this task without a text reply."
	// copilotNewSessionNote explains that a cold session could not be reopened via session/load.
	copilotNewSessionNote = "GitHub Copilot CLI could not reopen the earlier session: this task starts a new one, without the earlier conversation."
	copilotExitGrace      = 3 * time.Second
)

type copilotUsageAccumulator struct {
	byModel map[string]*coderusage.ModelUsage
	calls   int
}

func (a *copilotUsageAccumulator) record(model string, input, read, write, output, reasoning int64) {
	if input < 0 || read < 0 || write < 0 || output < 0 || reasoning < 0 || input+output == 0 {
		return
	}
	if a.byModel == nil {
		a.byModel = map[string]*coderusage.ModelUsage{}
	}
	entry := a.byModel[model]
	if entry == nil {
		entry = &coderusage.ModelUsage{Model: model}
		a.byModel[model] = entry
	}
	entry.InputTokens += input
	entry.CachedInputTokens += read
	entry.CacheCreationInputTokens += write
	entry.OutputTokens += output
	entry.ReasoningTokens += reasoning
	entry.Requests = append(entry.Requests, coderusage.RequestUsage{
		InputTokens:              input,
		CachedInputTokens:        read,
		CacheCreationInputTokens: write,
		OutputTokens:             output,
		Count:                    1,
	})
	a.calls++
}

func (a *copilotUsageAccumulator) apply(run *coderusage.Run) bool {
	if len(a.byModel) == 0 {
		return false
	}
	names := make([]string, 0, len(a.byModel))
	for name := range a.byModel {
		names = append(names, name)
	}
	sort.Strings(names)
	models := make([]coderusage.ModelUsage, 0, len(names))
	for _, name := range names {
		models = append(models, *a.byModel[name])
	}
	run.Models = models
	run.Turns = max(a.calls, 1)
	return true
}

func (s *session) copilot(ctx context.Context, req Request) (string, coderusage.Run, bool, error) {
	run := coderusage.Run{Backend: coderusage.BackendCopilot}
	var answer strings.Builder
	var textOut textStream
	var tools acpToolTracker
	var usageAcc copilotUsageAccumulator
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

	applyUsage := func(promptResult json.RawMessage) {
		if usageAcc.apply(&run) {
			return
		}
		if len(promptResult) == 0 {
			return
		}
		if models := copilotPromptResultUsage(promptResult, s.model); len(models) > 0 {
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
		if method == "github.com/copilot/sessionEvent" {
			s.copilotSessionEvent(&usageAcc, m.Params)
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
			result, err = s.copilotPermission(WithAskID(ctx, string(m.ID)), req, m.Params)
		case "elicitation/create":
			result, err = s.copilotElicitation(WithAskID(ctx, string(m.ID)), req, m.Params)
		default:
			pending = nil
			_ = s.rpc.replyError(ctx, m.ID, -32601, "Method not found")
			return fmt.Errorf("copilot sent a request this host does not answer: %s", m.Method)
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
		args := []string{"--acp", "--disable-builtin-mcps", "--no-auto-update"}
		if req.BypassApprovals {
			args = append(args, "--allow-all")
		}
		r, err := startRPC(req, args...)
		if err != nil {
			return "", run, false, err
		}
		r.grace = copilotExitGrace
		s.rpc = r
		initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := s.copilotOpen(initCtx, req); err != nil {
			if copilotAuthError(err) {
				run.NotSignedIn = true
				return "", run, false, errors.New(copilotSignIn)
			}
			return "", run, false, copilotError(err)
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
		if copilotAuthError(err) {
			run.NotSignedIn = true
			return replyText(), run, false, errors.New(copilotSignIn)
		}
		return replyText(), run, false, copilotError(err)
	}

	var result struct {
		Stop string `json:"stopReason"`
	}
	if err = json.Unmarshal(raw, &result); err != nil {
		return replyText(), run, false, fmt.Errorf("copilot answered the prompt with a result this host cannot read: %w", err)
	}
	applyUsage(raw)

	switch result.Stop {
	case "end_turn":
	case "":
		return replyText(), run, false, fmt.Errorf("copilot prompt ended without a stop reason")
	default:
		return replyText(), run, false, fmt.Errorf("copilot prompt ended: %s", result.Stop)
	}
	if strings.TrimSpace(replyText()) == "" {
		if req.Stream != nil {
			textOut.write(req, copilotNoTextReply)
			return textOut.buf.String(), run, false, nil
		}
		return copilotNoTextReply, run, false, nil
	}
	return replyText(), run, false, nil
}

func (s *session) copilotOpen(ctx context.Context, req Request) error {
	clientCaps := map[string]any{
		"_meta": map[string]any{
			"github.com/copilot": map[string]any{
				"interactive": req.CanAsk,
				"events":      []string{"assistant.usage"},
			},
		},
	}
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
				return nil
			}
			if copilotAuthError(err) || ctx.Err() != nil || s.rpc.ended() {
				return err
			}
		}
		s.setID("")
		s.model = ""
		note(req, copilotNewSessionNote)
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
		return fmt.Errorf("copilot returned no session id")
	}
	s.setID(result.SessionID)
	s.copilotModel(raw)
	return nil
}

func (s *session) copilotModel(raw json.RawMessage) {
	var result struct {
		Models struct {
			Current string `json:"currentModelId"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &result) == nil && strings.TrimSpace(result.Models.Current) != "" {
		s.model = strings.TrimSpace(result.Models.Current)
	}
}

func (s *session) copilotSessionEvent(acc *copilotUsageAccumulator, params json.RawMessage) {
	type usageFields struct {
		Model             string `json:"model"`
		InputTokens       int64  `json:"inputTokens"`
		OutputTokens      int64  `json:"outputTokens"`
		CacheReadTokens   int64  `json:"cacheReadTokens"`
		CachedReadTokens  int64  `json:"cachedReadTokens"`
		CacheWriteTokens  int64  `json:"cacheWriteTokens"`
		CachedWriteTokens int64  `json:"cachedWriteTokens"`
		ReasoningTokens   int64  `json:"reasoningTokens"`
		ThoughtTokens     int64  `json:"thoughtTokens"`
	}
	var p struct {
		SessionID string          `json:"sessionId"`
		Type      string          `json:"type"`
		Data      json.RawMessage `json:"data"`
		usageFields
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	if p.SessionID != "" && p.SessionID != s.id {
		return
	}
	if p.Type != "assistant.usage" {
		return
	}
	u := p.usageFields
	if len(p.Data) > 0 {
		var nested usageFields
		if json.Unmarshal(p.Data, &nested) == nil &&
			(nested.Model != "" || nested.InputTokens > 0 || nested.OutputTokens > 0) {
			u = nested
		}
	}
	read := u.CacheReadTokens
	if read == 0 {
		read = u.CachedReadTokens
	}
	write := u.CacheWriteTokens
	if write == 0 {
		write = u.CachedWriteTokens
	}
	reasoning := u.ReasoningTokens
	if reasoning == 0 {
		reasoning = u.ThoughtTokens
	}
	model := firstNonEmptyString(strings.TrimSpace(u.Model), s.model, coderusage.BackendCopilot)
	acc.record(model, u.InputTokens, read, write, u.OutputTokens, reasoning)
}

func copilotPromptResultUsage(raw json.RawMessage, sessionModel string) []coderusage.ModelUsage {
	return acpPromptResultUsage(raw, firstNonEmptyString(strings.TrimSpace(sessionModel), coderusage.BackendCopilot))
}

// acpPromptResultUsage reads the token usage ACP lets a `session/prompt` result carry (`usage`:
// inputTokens, outputTokens, cachedReadTokens, cachedWriteTokens, thoughtTokens) as one model's
// use, or nil when the result has none.
func acpPromptResultUsage(raw json.RawMessage, model string) []coderusage.ModelUsage {
	var result struct {
		Usage struct {
			Input   int64 `json:"inputTokens"`
			Output  int64 `json:"outputTokens"`
			Read    int64 `json:"cachedReadTokens"`
			Write   int64 `json:"cachedWriteTokens"`
			Thought int64 `json:"thoughtTokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	u := result.Usage
	if u.Input < 0 || u.Output < 0 || u.Read < 0 || u.Write < 0 || u.Thought < 0 || u.Input+u.Output == 0 {
		return nil
	}
	return []coderusage.ModelUsage{{
		Model:                    model,
		InputTokens:              u.Input,
		CachedInputTokens:        u.Read,
		CacheCreationInputTokens: u.Write,
		OutputTokens:             u.Output,
		ReasoningTokens:          u.Thought,
	}}
}

func (s *session) copilotPermission(ctx context.Context, req Request, params json.RawMessage) (any, error) {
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
		return nil, fmt.Errorf("copilot asked for an approval this host cannot read: %w", err)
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
			return nil, fmt.Errorf("copilot asked for an approval it should not need, and offers no way to allow it once: %s", title)
		}
		note(req, "GitHub Copilot CLI asked for an approval though approvals are off for it; allowed once: "+title)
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
		return nil, fmt.Errorf("copilot returned an invalid permission choice")
	}
	return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": p.Options[choice].ID}}, nil
}

type copilotElicitationProperty struct {
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Enum        []string `json:"enum"`
	EnumNames   []string `json:"enumNames"`
	OneOf       []struct {
		Const string `json:"const"`
		Title string `json:"title"`
	} `json:"oneOf"`
}

func (p copilotElicitationProperty) choices() (labels []string, values []string) {
	if len(p.OneOf) > 0 {
		for _, item := range p.OneOf {
			if item.Const == "" {
				continue
			}
			values = append(values, item.Const)
			labels = append(labels, firstNonEmptyString(strings.TrimSpace(item.Title), item.Const))
		}
		return labels, values
	}
	if len(p.Enum) > 0 {
		for i, val := range p.Enum {
			values = append(values, val)
			label := val
			if i < len(p.EnumNames) && strings.TrimSpace(p.EnumNames[i]) != "" {
				label = strings.TrimSpace(p.EnumNames[i])
			}
			labels = append(labels, label)
		}
		return labels, values
	}
	return nil, nil
}

func (p copilotElicitationProperty) supported() bool {
	if _, vals := p.choices(); len(vals) > 0 {
		return p.Type == "" || p.Type == "string"
	}
	switch p.Type {
	case "string", "boolean", "integer", "number":
		return true
	default:
		return false
	}
}

// copilotElicitation maps simple ACP form elicitations through ask(). Unsupported schemas or
// non-interactive runs decline cleanly so a turn never hangs waiting for an answer.
func (s *session) copilotElicitation(ctx context.Context, req Request, params json.RawMessage) (any, error) {
	var p struct {
		Mode            string `json:"mode"`
		Message         string `json:"message"`
		RequestedSchema struct {
			Type       string                                `json:"type"`
			Properties map[string]copilotElicitationProperty `json:"properties"`
			Required   []string                              `json:"required"`
		} `json:"requestedSchema"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return map[string]any{"action": "decline"}, nil
	}
	if (p.Mode != "" && p.Mode != "form") || len(p.RequestedSchema.Properties) == 0 {
		return map[string]any{"action": "decline"}, nil
	}
	if !req.CanAsk || req.Ask == nil || req.BypassApprovals {
		return map[string]any{"action": "decline"}, nil
	}
	keys := make([]string, 0, len(p.RequestedSchema.Properties))
	for k, prop := range p.RequestedSchema.Properties {
		if !prop.supported() {
			return map[string]any{"action": "decline"}, nil
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	content := make(map[string]any, len(keys))
	header := strings.TrimSpace(p.Message)
	for i, key := range keys {
		prop := p.RequestedSchema.Properties[key]
		label := firstNonEmptyString(strings.TrimSpace(prop.Title), key)
		var textParts []string
		if i == 0 && header != "" {
			textParts = append(textParts, header)
		}
		if len(keys) > 1 || header == "" || !strings.EqualFold(header, label) {
			if desc := strings.TrimSpace(prop.Description); desc != "" {
				textParts = append(textParts, label+": "+desc)
			} else if len(keys) > 1 || header == "" {
				textParts = append(textParts, label)
			}
		} else if desc := strings.TrimSpace(prop.Description); desc != "" {
			textParts = append(textParts, desc)
		}
		q := Question{Text: strings.Join(textParts, "\n")}
		labels, values := prop.choices()
		switch {
		case len(values) > 0:
			q.Options = labels
			q.ChoicesOnly = true
		case prop.Type == "boolean":
			q.Options = []string{"Yes", "No"}
			q.ChoicesOnly = true
		}
		a, err := ask(WithSubAskID(ctx, key), req, q)
		if err != nil {
			return nil, err
		}
		switch {
		case len(values) > 0:
			if a.Option >= 0 && a.Option < len(values) {
				content[key] = values[a.Option]
			} else if text := strings.TrimSpace(a.Text); text != "" {
				content[key] = text
			} else {
				return map[string]any{"action": "decline"}, nil
			}
		case prop.Type == "boolean":
			if a.Option == 0 {
				content[key] = true
			} else if a.Option == 1 {
				content[key] = false
			} else {
				return map[string]any{"action": "decline"}, nil
			}
		case prop.Type == "integer":
			n, parseErr := strconv.ParseInt(strings.TrimSpace(a.Text), 10, 64)
			if parseErr != nil {
				return map[string]any{"action": "decline"}, nil
			}
			content[key] = n
		case prop.Type == "number":
			f, parseErr := strconv.ParseFloat(strings.TrimSpace(a.Text), 64)
			if parseErr != nil {
				return map[string]any{"action": "decline"}, nil
			}
			content[key] = f
		default:
			if a.Option >= 0 && a.Option < len(q.Options) {
				content[key] = q.Options[a.Option]
			} else {
				content[key] = strings.TrimSpace(a.Text)
			}
		}
	}
	return map[string]any{"action": "accept", "content": content}, nil
}

func copilotAuthError(err error) bool {
	if err == nil {
		return false
	}
	var call *callError
	if errors.As(err, &call) {
		if call.Code == -32000 {
			return true
		}
		lower := strings.ToLower(call.Message)
		if strings.Contains(lower, "authentication required") ||
			strings.Contains(lower, "not authenticated") ||
			strings.Contains(lower, "not signed in") ||
			strings.Contains(lower, "not logged in") {
			return true
		}
		var data struct {
			Status  int    `json:"http_status"`
			Message string `json:"message"`
		}
		if json.Unmarshal(call.Data, &data) == nil {
			if data.Status == 401 {
				return true
			}
			dataLower := strings.ToLower(data.Message)
			if strings.Contains(dataLower, "authentication required") || strings.Contains(dataLower, "not authenticated") {
				return true
			}
		}
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "authentication required") || strings.Contains(lower, "not authenticated")
}

func copilotError(err error) error {
	var call *callError
	if !errors.As(err, &call) {
		return err
	}
	var data struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(call.Data, &data) == nil && strings.TrimSpace(data.Message) != "" {
		return fmt.Errorf("copilot %s failed: %s", call.method, strings.TrimSpace(data.Message))
	}
	return fmt.Errorf("copilot %s failed: %s", call.method, call.Message)
}
