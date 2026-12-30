package codersessions

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

func (s *session) codex(ctx context.Context, req Request) (output string, run coderusage.Run, quota *coderusage.Quota, keepWarm bool, err error) {
	run.Backend = "codex"
	getenv := func(key string) string {
		if req.Env == nil {
			return os.Getenv(key)
		}
		v := ""
		for _, entry := range req.Env {
			if k, x, ok := strings.Cut(entry, "="); ok && k == key {
				v = x
			}
		}
		return v
	}
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	turnID := ""
	done := false
	var failure error
	var deltas strings.Builder
	var textOut textStream
	// streamedText/streamedThinking hold, per item id, what was already streamed for that item:
	// the item/completed that repeats the finished text emits only the missing suffix, and one
	// item's delta never suppresses another item's whole message.
	streamedText := map[string]*strings.Builder{}
	streamedThinking := map[string]*strings.Builder{}
	// Codex delta notifications may arrive without an itemId; attribute them to the most
	// recently started item of the matching kind so chunks of different messages never pool
	// under a shared empty key.
	lastMsgID := ""
	lastReasoningID := ""
	type codexToolMeta struct {
		name  string
		title string
	}
	tools := map[string]codexToolMeta{}
	tracking := false
	fallback := coderusage.ModelUsage{Model: s.model}
	var emittedQuota quotaDedupe
	onRateLimits := func(raw json.RawMessage) {
		if q, ok := parseCodexRateLimitsNotification(raw, time.Now()); ok {
			stored := cloneCoderQuota(q)
			quota = &stored
			if req.Quota != nil && emittedQuota.shouldEmit(q) {
				req.Quota(cloneCoderQuota(q))
			}
		}
	}
	handle := func(m message) error {
		if len(m.ID) > 0 && m.Method != "" {
			return s.codexQuestion(ctx, req, m)
		}
		var p struct {
			ThreadID    string `json:"threadId"`
			TurnID      string `json:"turnId"`
			ItemID      string `json:"itemId"`
			Delta       string `json:"delta"`
			Explanation string `json:"explanation"`
			Plan        []struct {
				Step   string `json:"step"`
				Status string `json:"status"`
			} `json:"plan"`
			Turn struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
			Item struct {
				ID               string          `json:"id"`
				Type             string          `json:"type"`
				Text             string          `json:"text"`
				Phase            string          `json:"phase"`
				Status           string          `json:"status"`
				Command          json.RawMessage `json:"command"`
				AggregatedOutput string          `json:"aggregatedOutput"`
				Output           string          `json:"output"`
				ExitCode         *int            `json:"exitCode"`
				Tool             string          `json:"tool"`
				Server           string          `json:"server"`
				Arguments        json.RawMessage `json:"arguments"`
				Result           json.RawMessage `json:"result"`
				Error            json.RawMessage `json:"error"`
				Query            string          `json:"query"`
				Changes          json.RawMessage `json:"changes"`
				Summary          []string        `json:"summary"`
				Content          []string        `json:"content"`
			} `json:"item"`
			TokenUsage struct {
				Total struct {
					Total int64 `json:"totalTokens"`
				} `json:"total"`
				Last struct {
					Input     int64 `json:"inputTokens"`
					Cached    int64 `json:"cachedInputTokens"`
					Write     int64 `json:"cacheWriteInputTokens"`
					Output    int64 `json:"outputTokens"`
					Reasoning int64 `json:"reasoningOutputTokens"`
				} `json:"last"`
			} `json:"tokenUsage"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			// Unknown or malformed notifications are ignored, not fatal.
			return nil
		}
		if p.ThreadID != "" && p.ThreadID != s.id {
			return nil
		}
		if turnID != "" && p.TurnID != "" && p.TurnID != turnID {
			return nil
		}
		switch m.Method {
		case "item/agentMessage/delta":
			deltas.WriteString(p.Delta)
			if p.Delta != "" {
				id := p.ItemID
				if id == "" {
					id = lastMsgID
				}
				codexMarkStreamed(streamedText, id, p.Delta)
				textOut.write(req, p.Delta)
			}
		case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta", "item/reasoning/delta":
			if p.Delta != "" {
				id := p.ItemID
				if id == "" {
					id = lastReasoningID
				}
				codexMarkStreamed(streamedThinking, id, p.Delta)
				emitStream(req, Event{Kind: EventThinkingDelta, Text: p.Delta})
			}
		case "item/started", "item/completed":
			progress(req, codexItemStep(p.Item.Type))
			switch p.Item.Type {
			case "agentMessage":
				if m.Method == "item/started" {
					delete(streamedText, p.Item.ID)
					lastMsgID = p.Item.ID
				} else {
					// A message before the last one is what Codex said while working: a note of
					// its own, whole, not the chunks it arrived in.
					note(req, output)
					output = p.Item.Text
					if suffix := codexMissingSuffix(streamedText, p.Item.ID, p.Item.Text); suffix != "" {
						textOut.write(req, suffix)
					}
					codexClearStreamed(streamedText, p.Item.ID)
					if p.Item.ID == "" || p.Item.ID == lastMsgID {
						lastMsgID = ""
					}
					textOut.onTool()
				}
			case "reasoning":
				if m.Method == "item/started" {
					delete(streamedThinking, p.Item.ID)
					lastReasoningID = p.Item.ID
				} else {
					reasoningText := firstNonEmptyString(
						p.Item.Text,
						strings.Join(p.Item.Summary, "\n"),
						strings.Join(p.Item.Content, "\n"),
					)
					if suffix := codexMissingSuffix(streamedThinking, p.Item.ID, reasoningText); suffix != "" {
						emitStream(req, Event{Kind: EventThinkingDelta, Text: suffix})
					}
					codexClearStreamed(streamedThinking, p.Item.ID)
					if p.Item.ID == "" || p.Item.ID == lastReasoningID {
						lastReasoningID = ""
					}
				}
			case "plan":
				if m.Method == "item/completed" {
					planText := firstNonEmptyString(p.Item.Text, strings.Join(p.Item.Summary, "\n"))
					emitStream(req, Event{Kind: EventPlan, Text: strings.TrimSpace(planText), Plan: codexPlanSteps(planText)})
				}
			case "userMessage", "":
			default:
				lastMsgID = ""
				lastReasoningID = ""
				textOut.onTool()
				name := codexToolName(p.Item.Type, p.Item.Server, p.Item.Tool)
				title := codexToolTitle(p.Item.Type, p.Item.Command, p.Item.Query, name)
				input := codexToolInput(p.Item.Command, p.Item.Arguments, p.Item.Query, p.Item.Changes)
				if p.Item.ID != "" {
					meta := tools[p.Item.ID]
					if name != "" {
						meta.name = name
					}
					if title != "" {
						meta.title = title
					}
					tools[p.Item.ID] = meta
					name = firstNonEmptyString(name, meta.name)
					title = firstNonEmptyString(title, meta.title)
				}
				if m.Method == "item/started" {
					emitStream(req, Event{
						Kind:   EventToolCall,
						ID:     p.Item.ID,
						Name:   name,
						Title:  title,
						Status: firstNonEmptyString(p.Item.Status, "started"),
						Input:  input,
					})
				} else {
					outText := codexToolOutput(p.Item.AggregatedOutput, p.Item.Output, p.Item.Result, p.Item.Error)
					isErr := strings.EqualFold(p.Item.Status, "failed") ||
						(p.Item.ExitCode != nil && *p.Item.ExitCode != 0) ||
						compactJSONValue(p.Item.Error) != ""
					status := firstNonEmptyString(p.Item.Status, "completed")
					if isErr && status == "completed" {
						status = "failed"
					}
					emitStream(req, Event{
						Kind:    EventToolResult,
						ID:      p.Item.ID,
						Name:    name,
						Title:   title,
						Status:  status,
						Output:  outText,
						IsError: isErr,
					})
				}
			}
		case "turn/plan/updated":
			progress(req, "planning")
			var steps []PlanStep
			for _, step := range p.Plan {
				if text := strings.TrimSpace(step.Step); text != "" {
					steps = append(steps, PlanStep{Step: text, Status: strings.TrimSpace(step.Status)})
				}
			}
			emitStream(req, Event{
				Kind: EventPlan,
				Text: strings.TrimSpace(p.Explanation),
				Plan: steps,
			})
		case "item/commandExecution/outputDelta":
			note(req, p.Delta)
			if p.Delta != "" {
				meta := tools[p.ItemID]
				emitStream(req, Event{
					Kind:   EventToolCall,
					ID:     p.ItemID,
					Name:   firstNonEmptyString(meta.name, "commandExecution"),
					Title:  meta.title,
					Status: "in_progress",
					Output: p.Delta,
				})
			}
		case "account/rateLimits/updated":
			onRateLimits(m.Params)
		case "thread/tokenUsage/updated":
			if !tracking {
				s.tokenTotal = p.TokenUsage.Total.Total
				return nil
			}
			if p.TokenUsage.Total.Total <= s.tokenTotal {
				return nil
			}
			s.tokenTotal = p.TokenUsage.Total.Total
			u := p.TokenUsage.Last
			fallback.InputTokens += u.Input
			fallback.CachedInputTokens += u.Cached
			fallback.CacheCreationInputTokens += u.Write
			fallback.OutputTokens += u.Output
			fallback.ReasoningTokens += u.Reasoning
			fallback.Requests = append(fallback.Requests, coderusage.RequestUsage{InputTokens: u.Input, CachedInputTokens: u.Cached, CacheCreationInputTokens: u.Write, OutputTokens: u.Output, Count: 1})
		case "turn/completed":
			if turnID != "" && p.Turn.ID != turnID {
				return nil
			}
			done = true
			run.Turns = 1
			if p.Turn.Status != "completed" {
				detail := p.Turn.Status
				if p.Turn.Error != nil {
					detail += "; " + p.Turn.Error.Message
				}
				failure = fmt.Errorf("codex turn %s", detail)
			}
		}
		return nil
	}
	if s.rpc == nil {
		s.rpc, err = startRPC(req, coderusage.CodexAppServerArgs()...)
		if err != nil {
			return
		}
		initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		_, err = s.rpc.call(initCtx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "mistermorph", "version": "1"}, "capabilities": map[string]any{"experimentalApi": true}}, nil)
		if err != nil {
			return
		}
		if err = s.rpc.notify(initCtx, "initialized", map[string]any{}); err != nil {
			return
		}
		policy, sandbox := "on-request", "workspace-write"
		if req.BypassApprovals {
			policy, sandbox = "never", "danger-full-access"
		}
		baseParams := func() map[string]any {
			return map[string]any{"cwd": req.CWD, "approvalPolicy": policy, "sandbox": sandbox}
		}
		prevID := s.id
		if prevID == "" {
			prevID = strings.TrimSpace(req.SessionID)
		}
		resumed := prevID != ""
		var raw json.RawMessage
		if resumed {
			params := baseParams()
			params["threadId"] = prevID
			raw, err = s.rpc.call(initCtx, "thread/resume", params, handle)
			if err != nil && initCtx.Err() == nil && !s.rpc.ended() {
				// Saved thread is gone or cannot be reopened: reset all thread-scoped
				// usage/token state and fall back cleanly to a fresh thread.
				s.resetCodexThread()
				resumed = false
				raw, err = s.rpc.call(initCtx, "thread/start", baseParams(), handle)
			}
		} else {
			s.resetCodexThread()
			raw, err = s.rpc.call(initCtx, "thread/start", baseParams(), handle)
		}
		if err != nil {
			return
		}
		var response struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
			Model string `json:"model"`
		}
		if err = json.Unmarshal(raw, &response); err != nil {
			return
		}
		if !resumed || (prevID != "" && response.Thread.ID != prevID) {
			s.resetCodexThread()
			resumed = false
		}
		s.setID(response.Thread.ID)
		s.model = response.Model
		if s.id == "" {
			err = fmt.Errorf("codex returned no thread id")
			return
		}
		if s.usage == nil {
			s.usage = NewCodexUsageReader(getenv, home, req.CWD, s.id, resumed)
		}
	}
	reportSession(req, s.id)
	fallback.Model = s.model
	if fallback.Model == "" {
		fallback.Model = "codex"
	}
	if req.Process != nil {
		req.Process(s.rpc.cmd.Process.Pid)
	}
	defer func() {
		if ctx.Err() != nil && turnID != "" && !done && s.rpc != nil && !s.rpc.ended() {
			stopCtx, cancel := context.WithTimeout(context.Background(), cancelGraceWindow)
			handleCancel := func(m message) error {
				if len(m.ID) > 0 && m.Method != "" {
					s.codexCancelReply(stopCtx, m)
					return nil
				}
				if m.Method == "account/rateLimits/updated" {
					onRateLimits(m.Params)
					return nil
				}
				if m.Method == "turn/completed" {
					var p struct {
						ThreadID string `json:"threadId"`
						Turn     struct {
							ID string `json:"id"`
						} `json:"turn"`
					}
					if json.Unmarshal(m.Params, &p) == nil && (p.ThreadID == "" || p.ThreadID == s.id) && (p.Turn.ID == "" || p.Turn.ID == turnID) {
						done = true
					}
				}
				return nil
			}
			_, interruptErr := s.rpc.call(stopCtx, "turn/interrupt", map[string]any{"threadId": s.id, "turnId": turnID}, handleCancel)
			if interruptErr == nil {
				for !done {
					m, readErr := s.rpc.read(stopCtx)
					if readErr != nil {
						break
					}
					_ = handleCancel(m)
				}
				if done && !s.rpc.ended() {
					keepWarm = true
				}
			}
			cancel()
		}
		if req.Stream != nil && textOut.buf.Len() > 0 {
			output = textOut.buf.String()
		} else if output == "" {
			output = deltas.String()
		}
		if s.usage != nil && !s.protocolUsage {
			u := s.usage.Take(getenv, home, req.CWD, s.id)
			run.Models = ModelsFromUsage(u)
		}
		if len(run.Models) == 0 && (fallback.InputTokens > 0 || fallback.OutputTokens > 0) {
			s.protocolUsage = true
			run.Models = []coderusage.ModelUsage{fallback}
		}
		tracking = false
		if ctx.Err() == nil && err == nil {
			quotaCtx, cancel := context.WithTimeout(ctx, coderusage.CodexReadTimeout)
			defer cancel()
			raw, e := s.rpc.call(quotaCtx, "account/rateLimits/read", nil, handle)
			if e == nil {
				if q, e := coderusage.ParseCodexRateLimits(raw, time.Now()); e == nil {
					quota = &q
				}
			}
		}
	}()
	tracking = true
	raw, e := s.rpc.call(ctx, "turn/start", map[string]any{"threadId": s.id, "input": []any{map[string]any{"type": "text", "text": req.Task}}}, handle)
	if e != nil {
		err = e
		return
	}
	var response struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err = json.Unmarshal(raw, &response); err != nil {
		return
	}
	turnID = response.Turn.ID
	if turnID == "" {
		err = fmt.Errorf("codex returned no turn id")
		return
	}
	for !done {
		m, e := s.rpc.read(ctx)
		if e != nil {
			err = e
			return
		}
		if err = handle(m); err != nil {
			return
		}
	}
	err = failure
	return
}
func (s *session) codexQuestion(ctx context.Context, req Request, m message) error {
	ctx = WithAskID(ctx, string(m.ID))
	if m.Method == "item/tool/requestUserInput" {
		var p struct {
			Questions []struct {
				ID       string `json:"id"`
				Question string `json:"question"`
				Options  []struct {
					Label string `json:"label"`
				} `json:"options"`
			} `json:"questions"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return err
		}
		answers := map[string]any{}
		for idx, q := range p.Questions {
			question := Question{Text: q.Question}
			for _, o := range q.Options {
				question.Options = append(question.Options, o.Label)
			}
			subID := strings.TrimSpace(q.ID)
			if subID == "" {
				subID = fmt.Sprint(idx)
			}
			a, err := ask(WithSubAskID(ctx, subID), req, question)
			if err != nil {
				if ctx.Err() != nil {
					stopCtx, cancel := context.WithTimeout(context.Background(), cancelGraceWindow)
					s.codexCancelReply(stopCtx, m)
					cancel()
				}
				return err
			}
			text := a.Text
			if a.Option >= 0 {
				if a.Option >= len(question.Options) {
					return fmt.Errorf("invalid Codex answer")
				}
				text = question.Options[a.Option]
			}
			answers[q.ID] = map[string]any{"answers": []string{text}}
		}
		return s.rpc.reply(ctx, m.ID, map[string]any{"answers": answers})
	}
	switch m.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval":
	default:
		return fmt.Errorf("unsupported Codex request %s: %s", m.Method, m.Params)
	}
	allow := req.BypassApprovals
	if !allow {
		a, err := ask(ctx, req, Question{Text: m.Method + "\n" + string(m.Params), Options: []string{"Allow once", "Deny"}, ChoicesOnly: true})
		if err != nil {
			if ctx.Err() != nil {
				stopCtx, cancel := context.WithTimeout(context.Background(), cancelGraceWindow)
				s.codexCancelReply(stopCtx, m)
				cancel()
			}
			return err
		}
		if a.Option != 0 && a.Option != 1 {
			return fmt.Errorf("invalid Codex approval choice")
		}
		allow = a.Option == 0
	}
	if m.Method == "item/permissions/requestApproval" {
		permissions := json.RawMessage(`{}`)
		if allow {
			var p struct {
				Permissions json.RawMessage `json:"permissions"`
			}
			if err := json.Unmarshal(m.Params, &p); err != nil {
				return err
			}
			if len(p.Permissions) > 0 {
				permissions = p.Permissions
			}
		}
		return s.rpc.reply(ctx, m.ID, map[string]any{"permissions": permissions, "scope": "turn"})
	}
	decision := "decline"
	if allow {
		decision = "accept"
	}
	return s.rpc.reply(ctx, m.ID, map[string]any{"decision": decision})
}
func (s *session) codexCancelReply(ctx context.Context, m message) {
	if s.rpc == nil {
		return
	}
	switch m.Method {
	case "item/tool/requestUserInput":
		_ = s.rpc.reply(ctx, m.ID, map[string]any{"answers": map[string]any{}})
	case "item/permissions/requestApproval":
		_ = s.rpc.reply(ctx, m.ID, map[string]any{"permissions": json.RawMessage(`{}`), "scope": "turn"})
	default:
		_ = s.rpc.reply(ctx, m.ID, map[string]any{"decision": "decline"})
	}
}

func codexToolName(kind, server, tool string) string {
	if tool != "" {
		if server != "" {
			return server + "." + tool
		}
		return tool
	}
	return kind
}

func codexCommandText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var argv []string
	if json.Unmarshal(raw, &argv) == nil && len(argv) > 0 {
		return strings.TrimSpace(strings.Join(argv, " "))
	}
	return compactJSONValue(raw)
}

func codexToolTitle(kind string, command json.RawMessage, query, name string) string {
	if cmd := codexCommandText(command); cmd != "" {
		return cmd
	}
	if q := strings.TrimSpace(query); q != "" {
		return q
	}
	return firstNonEmptyString(codexItemStep(kind), name)
}

func codexToolInput(command, arguments json.RawMessage, query string, changes json.RawMessage) string {
	if cmd := codexCommandText(command); cmd != "" {
		return cmd
	}
	if args := compactJSONValue(arguments); args != "" {
		return args
	}
	if q := strings.TrimSpace(query); q != "" {
		return q
	}
	return compactJSONValue(changes)
}

func codexToolOutput(aggregated, output string, result, errRaw json.RawMessage) string {
	if aggregated != "" {
		return aggregated
	}
	if output != "" {
		return output
	}
	if res := acpRawOutputText(result); res != "" {
		return res
	}
	return acpRawOutputText(errRaw)
}

// codexPlanSteps turns a plan item's text into plan steps: one per non-empty line, with any
// leading list marker removed. Codex sends a plan item's body, not a structured step list.
// codexMarkStreamed appends a delta to what was already streamed for an item. A delta without an
// item id is recorded under the empty key: it belongs to the turn's current message, so a later
// item completed without an id is reconciled against it too.
func codexMarkStreamed(streamed map[string]*strings.Builder, id, delta string) {
	b := streamed[id]
	if b == nil {
		b = &strings.Builder{}
		streamed[id] = b
	}
	b.WriteString(delta)
}

// codexStreamedText is what was streamed for an item: its own id's deltas, else the turn's
// id-less deltas, since an item completed without an id still belongs to that message.
func codexStreamedText(streamed map[string]*strings.Builder, id string) string {
	if b := streamed[id]; b != nil {
		return b.String()
	}
	if id != "" {
		if b := streamed[""]; b != nil {
			return b.String()
		}
	}
	return ""
}

// codexMissingSuffix is the part of whole not yet streamed for the item at id: empty when whole
// was streamed in full, the remaining suffix when only a prefix arrived, and whole when nothing
// arrived. A whole that is not a continuation of what was streamed falls back to whole.
func codexMissingSuffix(streamed map[string]*strings.Builder, id, whole string) string {
	if whole == "" {
		return ""
	}
	sent := codexStreamedText(streamed, id)
	switch {
	case sent == "":
		return whole
	case whole == sent:
		return ""
	case strings.HasPrefix(whole, sent):
		return whole[len(sent):]
	default:
		return whole
	}
}

// codexClearStreamed removes the streamed buffer consumed by an item completion, including
// the id-less fallback bucket when no per-id buffer existed.
func codexClearStreamed(streamed map[string]*strings.Builder, id string) {
	if streamed[id] != nil {
		delete(streamed, id)
		return
	}
	if id != "" {
		delete(streamed, "")
	}
}

func codexPlanSteps(text string) []PlanStep {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]PlanStep, 0, len(lines))
	for _, line := range lines {
		step := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*0123456789.) "))
		if step == "" {
			continue
		}
		out = append(out, PlanStep{Step: step})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func codexItemStep(kind string) string {
	switch kind {
	case "commandExecution":
		return "running a command"
	case "fileChange":
		return "editing files"
	case "mcpToolCall", "dynamicToolCall":
		return "using a tool"
	case "webSearch":
		return "searching the web"
	case "plan":
		return "planning"
	case "reasoning":
		return "thinking"
	case "agentMessage":
		return "writing a reply"
	case "collabAgentToolCall":
		return "working with a sub-agent"
	}
	return "working"
}

func parseCodexRateLimitsNotification(params json.RawMessage, now time.Time) (coderusage.Quota, bool) {
	if len(params) == 0 {
		return coderusage.Quota{}, false
	}
	if q, err := coderusage.ParseCodexRateLimits(params, now); err == nil {
		q.Source = coderusage.SourceRun
		return q, true
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(params, &raw) == nil && len(raw) > 0 && len(raw["rateLimits"]) == 0 {
		if wrapped, err := json.Marshal(map[string]json.RawMessage{"rateLimits": params}); err == nil {
			if q, err := coderusage.ParseCodexRateLimits(wrapped, now); err == nil {
				q.Source = coderusage.SourceRun
				return q, true
			}
		}
	}
	return coderusage.Quota{}, false
}

// ModelsFromUsage preserves individual requests for catalog pricing.
func ModelsFromUsage(usage Usage) []coderusage.ModelUsage {
	var models []coderusage.ModelUsage
	for _, m := range usage.Models {
		model := coderusage.ModelUsage{Model: m.Model, InputTokens: m.InputTokens, CachedInputTokens: m.CachedInputTokens, CacheCreationInputTokens: m.CacheCreationInputTokens, OutputTokens: m.OutputTokens, ReasoningTokens: m.ReasoningTokens, CacheDetails: m.CacheCreation}
		for _, r := range m.Responses {
			model.Requests = append(model.Requests, coderusage.RequestUsage{InputTokens: r.InputTokens, CachedInputTokens: r.CachedInputTokens, CacheCreationInputTokens: r.CacheCreationInputTokens, OutputTokens: r.OutputTokens, CacheDetails: r.CacheCreation, Count: r.Count})
		}
		models = append(models, model)
	}
	return models
}
