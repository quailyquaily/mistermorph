package codersessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

const agyNoTextReply = "Antigravity finished this task without a text reply."

// agyStreamArgs builds the command line for a persistent headless `agy` JSON-stream process.
// Note: `-p` must not precede `--input-format`; `agy` treats the token after `-p` as a prompt.
// Model and non-bypass permission settings come from `~/.gemini/antigravity-cli/settings.json`.
// Top-level `agy` exposes no telemetry opt-out flag (`--disable-telemetry` exists only on
// `agy acp` and is rejected here), no `settings.json` telemetry key, and no telemetry env var.
func agyStreamArgs(conversationID string, bypass bool) []string {
	args := []string{
		"--input-format", "stream-json",
		"--output-format", "stream-json",
	}
	if strings.TrimSpace(conversationID) != "" {
		args = append(args, "--conversation", strings.TrimSpace(conversationID))
	}
	if bypass {
		args = append(args, "--dangerously-skip-permissions")
	}
	return args
}

// agyStream runs one task in the session's persistent `agy --input-format stream-json` process,
// starting or reopening it first. When a cold-seeded conversation ID no longer exists on disk, it
// falls back cleanly once to a fresh conversation without re-running arbitrary crashes.
func (s *session) agyStream(ctx context.Context, req Request) (output string, run coderusage.Run, err error) {
	output, run, retryFresh, err := s.agyStreamOnce(ctx, req, true)
	if retryFresh {
		if s.rpc != nil {
			s.rpc.close()
			s.rpc = nil
		}
		s.setID("")
		s.model = ""
		s.dropAgyModelProbe()
		s.resumable = false
		output, run, _, err = s.agyStreamOnce(ctx, req, false)
	}
	return output, run, err
}

func (s *session) agyStreamOnce(ctx context.Context, req Request, allowSeed bool) (output string, run coderusage.Run, retryFresh bool, err error) {
	run.Backend = coderusage.BackendAgy
	started := false
	seededResume := false
	resumed := false
	launchID := ""
	if s.rpc == nil {
		resumed = s.id != "" && s.resumable
		switch {
		case resumed:
			launchID = s.id
		case allowSeed && s.id == "" && strings.TrimSpace(req.SessionID) != "":
			launchID = strings.TrimSpace(req.SessionID)
			resumed = true
			seededResume = true
		default:
			s.setID("")
			s.model = ""
			s.resumable = false
		}
		// What was asked of the last process's settings says nothing of this one's: a restarted
		// process asks again, and an answer still on its way is not this one's.
		s.dropAgyModelProbe()
		s.rpc, err = startProcess(req, true, agyStreamArgs(launchID, req.BypassApprovals)...)
		if err != nil {
			return
		}
		started = true
	}

	task := &agyStreamTask{
		s:       s,
		req:     req,
		resumed: resumed,
	}
	if !started {
		task.between()
		if id := s.sessionID(); id != "" {
			reportSession(req, id)
		}
	}
	if req.Process != nil {
		req.Process(s.rpc.cmd.Process.Pid)
	}

	// Headless `agy` without stored credentials prints a browser login link to stderr and waits a
	// minute for OAuth; watch stderr so unauthenticated runs fail immediately with agySignIn.
	readCtx, readCancel := context.WithCancel(ctx)
	defer readCancel()
	var signInPrompt atomic.Bool
	s.rpc.stderr.setOnWrite(func(snap string) {
		if coderusage.IsAgyAuthPrompt(snap) {
			signInPrompt.Store(true)
			readCancel()
		}
	})
	defer s.rpc.stderr.setOnWrite(nil)

	confirmed := !started && s.sessionID() != ""
	hadPriorID := resumed && !seededResume
	defer func() {
		stderr := ""
		if s.rpc != nil {
			stderr = s.rpc.stderr.String()
		}
		if signInPrompt.Load() || task.notSignedIn || coderusage.IsAgyAuthPrompt(stderr) || coderusage.IsAgyAuthError(stderr) {
			if ctx.Err() == nil {
				run.NotSignedIn = true
				err = fmt.Errorf("%s", agySignIn)
			}
		}
		output, run.Models, run.Turns = task.answerText(), task.usageModels(ctx), task.turns
		if err == nil && strings.TrimSpace(output) == "" {
			if req.Stream != nil {
				task.streamed.write(req, agyNoTextReply)
				output = task.streamed.buf.String()
			} else {
				output = agyNoTextReply
			}
		}
		if err != nil && !confirmed && !task.replied {
			if resumed && !run.NotSignedIn && ctx.Err() == nil && agyMissingConversationError(stderr, task.resultError, err) {
				if hadPriorID {
					note(req, "Antigravity could not resume the previous session; started a new one without earlier context.")
				}
				s.setID("")
				s.resumable = false
				s.dropAgyModelProbe()
				retryFresh = true
			} else if !hadPriorID {
				s.setID("")
				s.resumable = false
				s.dropAgyModelProbe()
			}
		}
	}()

	if err = ctx.Err(); err != nil {
		return
	}
	line := map[string]any{
		"event": "user",
		"message": map[string]any{
			"content": req.Task,
		},
	}
	if err = s.rpc.sendCtx(readCtx, line); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return
	}
	for {
		m, readErr := s.rpc.read(readCtx)
		if readErr != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			} else {
				err = readErr
			}
			return
		}
		lineConfirmed, done, lineErr := task.line(m.line)
		if lineConfirmed {
			confirmed = true
		}
		if lineErr != nil {
			err = lineErr
			return
		}
		if done {
			err = task.failure
			return
		}
	}
}

// agyModelProbe is the one question a session asks the Antigravity CLI about the model its
// settings choose (`agy -p /model`), for a process whose stream does not say: asked once, beside
// the stream, and its answer or its failure kept for as long as the process is.
type agyModelProbe struct {
	done   chan struct{}
	cancel context.CancelFunc
	// Written before done is closed, read after.
	id  string
	err error
}

// agyModelProbes holds a session's probe. A session runs one task at a time, yet the probe's own
// goroutine and a reset can meet: the pointer is swapped under mu, and a probe writes only to
// itself, so one dropped while in flight cannot give its answer to the process that follows.
type agyModelProbes struct {
	mu      sync.Mutex
	current *agyModelProbe
}

// startAgyModelProbe asks the CLI for its model unless this process was asked already (answered,
// failed or still asking: a failure is not asked again). The default question goes to the
// session's own executable and environment; a request can put its own reader in its place.
func (s *session) startAgyModelProbe(req Request) *agyModelProbe {
	s.agyModels.mu.Lock()
	defer s.agyModels.mu.Unlock()
	if s.agyModels.current != nil {
		return s.agyModels.current
	}
	read := req.agyModelProbe
	if read == nil {
		read = coderusage.ReadAgyModel
	}
	// The session's, not the task's: the answer outlives the task that asked. The read bounds
	// itself (coderusage.AgyReadTimeout).
	ctx, cancel := context.WithCancel(context.Background())
	p := &agyModelProbe{done: make(chan struct{}), cancel: cancel}
	s.agyModels.current = p
	command, env := s.command, s.env
	go func() {
		defer close(p.done)
		defer cancel()
		id, err := read(ctx, command, env)
		if id = strings.TrimSpace(id); err == nil && id == "" {
			err = fmt.Errorf("agy /model: no model id reported")
		}
		if err != nil {
			id = ""
		}
		p.id, p.err = id, err
	}()
	return p
}

// dropAgyModelProbe forgets what was asked, stopping a question still in flight.
func (s *session) dropAgyModelProbe() {
	s.agyModels.mu.Lock()
	p := s.agyModels.current
	s.agyModels.current = nil
	s.agyModels.mu.Unlock()
	if p != nil {
		p.cancel()
	}
}

// agyUsageModel is the model a task's usage goes under: the one the stream said, else the one the
// CLI answers the probe with, waiting for an answer on its way (the probe ends by itself), else
// the backend's name. A stopped task does not wait.
func (s *session) agyUsageModel(ctx context.Context, req Request) string {
	if s.model != "" {
		return s.model
	}
	p := s.startAgyModelProbe(req)
	select {
	case <-p.done:
	default:
		select {
		case <-p.done:
		case <-ctx.Done():
			return coderusage.BackendAgy
		}
	}
	if p.err != nil || p.id == "" {
		return coderusage.BackendAgy
	}
	return p.id
}

// usageModels is the task's usage under the model it ran on. The stream's lines put it under the
// session's model as they come, or under none; a model the stream did not say is settled here,
// once, when the task ends, so that nothing of the stream waits for the probe.
func (t *agyStreamTask) usageModels(ctx context.Context) []coderusage.ModelUsage {
	if len(t.models) == 0 {
		return t.models
	}
	model := t.s.agyUsageModel(ctx, t.req)
	for i := range t.models {
		t.models[i].Model = model
	}
	return t.models
}

func agyMissingConversationError(stderr, resultErr string, runErr error) bool {
	var parts []string
	if stderr != "" {
		parts = append(parts, strings.ToLower(stderr))
	}
	if resultErr != "" {
		parts = append(parts, strings.ToLower(resultErr))
	}
	if runErr != nil {
		parts = append(parts, strings.ToLower(runErr.Error()))
	}
	combined := strings.Join(parts, "\n")
	for _, phrase := range []string{
		"no conversation found",
		"conversation not found",
		"session not found",
		"no session found",
		"could not find conversation",
		"could not find session",
		"unknown conversation",
		"invalid conversation",
		"cannot resume",
	} {
		if strings.Contains(combined, phrase) {
			return true
		}
	}
	if strings.Contains(combined, "conversation") && (strings.Contains(combined, "not found") || strings.Contains(combined, "does not exist")) {
		return true
	}
	return strings.Contains(combined, "session") && (strings.Contains(combined, "not found") || strings.Contains(combined, "does not exist"))
}

type agyStreamTask struct {
	s       *session
	req     Request
	resumed bool

	step     string
	answer   strings.Builder
	noted    int
	result   string
	streamed textStream
	replied  bool

	startedTools      map[int]bool
	announcedToolStep map[int]bool
	emittedPlanStep   map[int]bool
	countedSteps      map[int]bool

	stepUsage     coderusage.ModelUsage
	stepUsageSeen bool
	models        []coderusage.ModelUsage
	turns         int

	notSignedIn bool
	resultError string
	failure     error
}

func (t *agyStreamTask) between() {
	for {
		select {
		case _, ok := <-t.s.rpc.messages:
			if !ok {
				return
			}
		default:
			return
		}
	}
}

func (t *agyStreamTask) answerText() string {
	if t.req.Stream != nil {
		return t.streamed.buf.String()
	}
	if t.answer.Len() > 0 {
		return strings.TrimSpace(t.answer.String())
	}
	return strings.TrimSpace(t.result)
}

func (t *agyStreamTask) confirmSession(id string, overwrite bool) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	cur := t.s.sessionID()
	if cur != "" && !overwrite && cur != id {
		return true
	}
	t.s.setID(id)
	t.s.resumable = true
	reportSession(t.req, id)
	return true
}

func (t *agyStreamTask) setStep(step string) {
	if step != "" && step != t.step {
		t.step = step
		progress(t.req, step)
	}
}

func (t *agyStreamTask) flushModels(statusSuccess bool) {
	if !t.stepUsageSeen {
		return
	}
	// The model is settled when the task ends (usageModels).
	mu := t.stepUsage
	mu.Model = t.s.model
	if mu.InputTokens > 0 || mu.OutputTokens > 0 || mu.CachedInputTokens > 0 || mu.ReasoningTokens > 0 || statusSuccess {
		t.models = []coderusage.ModelUsage{mu}
		if t.turns <= 0 {
			t.turns = 1
		}
	}
}

type agyStreamEnvelope struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id"`
	Init           struct {
		ConversationID string `json:"conversation_id"`
		Model          string `json:"model"`
	} `json:"init"`
	StepUpdate struct {
		ConversationID string          `json:"conversation_id"`
		StepIndex      int             `json:"step_index"`
		State          string          `json:"state"`
		StepType       string          `json:"step_type"`
		ToolName       string          `json:"tool_name"`
		TextDelta      string          `json:"text_delta"`
		ThinkingDelta  string          `json:"thinking_delta"`
		Usage          json.RawMessage `json:"usage"`
		ToolInfo       struct {
			Name       string          `json:"name"`
			Parameters json.RawMessage `json:"parameters"`
			Output     string          `json:"output"`
			Error      *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"tool_info"`
		SubagentInfo json.RawMessage `json:"subagent_info"`
		Entries      []acpPlanEntry  `json:"entries"`
	} `json:"step_update"`
	Result struct {
		ConversationID string          `json:"conversation_id"`
		Status         string          `json:"status"`
		Response       string          `json:"response"`
		Error          string          `json:"error"`
		NumTurns       int             `json:"num_turns"`
		DeniedActions  json.RawMessage `json:"denied_actions"`
		Usage          json.RawMessage `json:"usage"`
	} `json:"result"`
}

func (t *agyStreamTask) line(raw []byte) (confirmed bool, done bool, err error) {
	var env agyStreamEnvelope
	if json.Unmarshal(raw, &env) != nil {
		return false, false, nil
	}
	switch strings.TrimSpace(env.Event) {
	case "init":
		if m := strings.TrimSpace(env.Init.Model); m != "" {
			t.s.model = m
		}
		if t.s.model == "" {
			// The process was started without --model and so does not say which one its settings
			// chose: ask the CLI now, beside the stream, so the answer is there when usage is.
			t.s.startAgyModelProbe(t.req)
		}
		id := firstNonEmptyString(env.ConversationID, env.Init.ConversationID)
		confirmed = t.confirmSession(id, true)
		return confirmed, false, nil

	case "step_update":
		su := env.StepUpdate
		isSub, parentID := parseAgySubagentInfo(su.SubagentInfo, su.StepIndex)
		if !isSub {
			id := firstNonEmptyString(su.ConversationID, env.ConversationID)
			confirmed = t.confirmSession(id, false)
		}

		if strings.EqualFold(su.State, "DONE") && len(su.Usage) > 0 {
			if t.countedSteps == nil {
				t.countedSteps = map[int]bool{}
			}
			if !t.countedSteps[su.StepIndex] {
				var uMap map[string]any
				if json.Unmarshal(su.Usage, &uMap) == nil && len(uMap) > 0 {
					t.countedSteps[su.StepIndex] = true
					mu := coderusage.AgyUsage(uMap)
					t.stepUsage.InputTokens += mu.InputTokens
					t.stepUsage.CachedInputTokens += mu.CachedInputTokens
					t.stepUsage.OutputTokens += mu.OutputTokens
					t.stepUsage.ReasoningTokens += mu.ReasoningTokens
					t.stepUsageSeen = true
					if !isSub && su.StepType == "agent_response" {
						t.turns++
					}
					t.flushModels(false)
				}
			}
		}

		switch su.StepType {
		case "thinking", "thought":
			t.setStep(claudeStepThinking)
			delta := su.ThinkingDelta
			if delta == "" {
				delta = su.TextDelta
			}
			if delta != "" {
				emitStream(t.req, Event{
					Kind:            EventThinkingDelta,
					Text:            delta,
					ParentToolUseID: parentID,
					Subagent:        isSub,
				})
			}

		case "plan":
			t.setStep(claudeStepPlan)
			steps := acpPlanSteps(su.Entries)
			if len(steps) == 0 && strings.TrimSpace(su.TextDelta) != "" {
				steps = codexPlanSteps(su.TextDelta)
			}
			emitStream(t.req, Event{
				Kind:            EventPlan,
				Text:            strings.TrimSpace(su.TextDelta),
				Plan:            steps,
				ParentToolUseID: parentID,
				Subagent:        isSub,
			})

		case "agent_response":
			if su.ThinkingDelta != "" {
				emitStream(t.req, Event{
					Kind:            EventThinkingDelta,
					Text:            su.ThinkingDelta,
					ParentToolUseID: parentID,
					Subagent:        isSub,
				})
			}
			if su.TextDelta != "" {
				if isSub {
					emitStream(t.req, Event{
						Kind:            EventTextDelta,
						Text:            su.TextDelta,
						ParentToolUseID: parentID,
						Subagent:        true,
					})
				} else {
					t.replied = true
					t.s.resumable = true
					t.answer.WriteString(su.TextDelta)
					t.streamed.write(t.req, su.TextDelta)
				}
			}

		case "tool":
			if !isSub {
				if seg := strings.TrimSpace(t.answer.String()[t.noted:]); seg != "" {
					note(t.req, clip(seg, claudeNoteMax))
				}
				t.noted = t.answer.Len()
				t.streamed.onTool()
			}
			toolName := firstNonEmptyString(su.ToolName, su.ToolInfo.Name, "tool")
			stepID := fmt.Sprintf("step-%d", su.StepIndex)
			title, progressStep := agyStreamToolLabels(toolName, su.ToolInfo.Parameters)
			if t.announcedToolStep == nil {
				t.announcedToolStep = map[int]bool{}
			}
			if !t.announcedToolStep[su.StepIndex] && progressStep != "" {
				t.announcedToolStep[su.StepIndex] = true
				t.setStep(progressStep)
			}
			if !isSub && toolName == "update_steps" {
				if steps := parseAgyUpdateSteps(su.ToolInfo.Parameters); len(steps) > 0 {
					if t.emittedPlanStep == nil {
						t.emittedPlanStep = map[int]bool{}
					}
					if !t.emittedPlanStep[su.StepIndex] {
						t.emittedPlanStep[su.StepIndex] = true
						emitStream(t.req, Event{Kind: EventPlan, Plan: steps})
					}
				}
			}
			if t.startedTools == nil {
				t.startedTools = map[int]bool{}
			}
			inputStr := compactJSONValue(su.ToolInfo.Parameters)
			upperState := strings.ToUpper(strings.TrimSpace(su.State))
			isTerminal := upperState == "DONE" || upperState == "ERROR" || upperState == "FAILED" ||
				upperState == "CANCELED" || upperState == "CANCELLED" || upperState == "INTERRUPTED"
			if isTerminal {
				if !t.startedTools[su.StepIndex] {
					t.startedTools[su.StepIndex] = true
					emitStream(t.req, Event{
						Kind:            EventToolCall,
						ID:              stepID,
						Name:            toolName,
						Title:           title,
						Status:          "started",
						Input:           inputStr,
						ParentToolUseID: parentID,
						Subagent:        isSub,
					})
				}
				outStr := su.ToolInfo.Output
				if su.ToolInfo.Error != nil && strings.TrimSpace(su.ToolInfo.Error.Message) != "" {
					if strings.TrimSpace(outStr) == "" {
						outStr = su.ToolInfo.Error.Message
					} else {
						outStr += "\n" + su.ToolInfo.Error.Message
					}
				}
				isErr := upperState != "DONE" || su.ToolInfo.Error != nil
				status := "completed"
				if isErr {
					status = "failed"
				}
				emitStream(t.req, Event{
					Kind:            EventToolResult,
					ID:              stepID,
					Name:            toolName,
					Title:           title,
					Status:          status,
					Output:          outStr,
					IsError:         isErr,
					ParentToolUseID: parentID,
					Subagent:        isSub,
				})
			} else {
				status := "in_progress"
				if !t.startedTools[su.StepIndex] {
					status = "running"
					t.startedTools[su.StepIndex] = true
				}
				emitStream(t.req, Event{
					Kind:            EventToolCall,
					ID:              stepID,
					Name:            toolName,
					Title:           title,
					Status:          status,
					Input:           inputStr,
					Output:          su.ToolInfo.Output,
					ParentToolUseID: parentID,
					Subagent:        isSub,
				})
			}
		}
		return confirmed, false, nil

	case "result":
		res := env.Result
		status := strings.ToUpper(strings.TrimSpace(res.Status))
		t.resultError = strings.TrimSpace(res.Error)
		if t.stepUsageSeen {
			t.flushModels(status == "SUCCESS")
		} else if len(res.Usage) > 0 && !t.resumed && res.NumTurns <= 1 {
			var uMap map[string]any
			if json.Unmarshal(res.Usage, &uMap) == nil && len(uMap) > 0 {
				mu := coderusage.AgyUsage(uMap)
				// As in flushModels: settled when the task ends.
				mu.Model = t.s.model
				if mu.InputTokens > 0 || mu.OutputTokens > 0 || mu.CachedInputTokens > 0 || mu.ReasoningTokens > 0 || status == "SUCCESS" {
					t.models = []coderusage.ModelUsage{mu}
					t.turns = 1
				}
			}
		}

		if coderusage.IsAgyAuthError(t.resultError) || coderusage.IsAgyAuthError(res.Response) {
			t.notSignedIn = true
			t.failure = fmt.Errorf("%s", agySignIn)
			return false, true, nil
		}
		if status != "SUCCESS" {
			detail := firstNonEmptyString(t.resultError, strings.TrimSpace(res.Response), strings.ToLower(status), "unknown error")
			t.failure = fmt.Errorf("agy failed (%s): %s", strings.ToLower(firstNonEmptyString(res.Status, "error")), detail)
			return false, true, nil
		}

		id := firstNonEmptyString(res.ConversationID, env.ConversationID)
		confirmed = t.confirmSession(id, false)

		if denied := parseAgyDeniedActions(res.DeniedActions); len(denied) > 0 {
			t.failure = fmt.Errorf(
				"agy denied %s in headless mode: enable tools.coder.bypass_approvals.agy or allow it under permissions.allow in ~/.gemini/antigravity-cli/settings.json",
				strings.Join(denied, ", "),
			)
			return confirmed, true, nil
		}

		t.replied = true
		t.result = res.Response
		if strings.TrimSpace(res.Response) != "" {
			if t.answer.Len() > 0 && t.noted == t.answer.Len() && strings.TrimSpace(res.Response) != strings.TrimSpace(t.answer.String()) {
				t.answer.WriteString(res.Response)
			}
			if t.answer.Len() == 0 {
				t.streamed.reconcileWithOptions(t.req, res.Response, true)
			} else {
				t.streamed.reconcileWithOptions(t.req, res.Response, false)
			}
		}
		return confirmed, true, nil
	}
	return false, false, nil
}

func parseAgySubagentInfo(raw json.RawMessage, stepIdx int) (bool, string) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return false, ""
	}
	var info map[string]any
	if json.Unmarshal(raw, &info) != nil || len(info) == 0 {
		return false, ""
	}
	for _, key := range []string{"conversation_id", "parent_tool_use_id", "id", "role"} {
		if v := claudeString(info, key); v != "" {
			return true, v
		}
	}
	return true, fmt.Sprintf("subagent-%d", stepIdx)
}

func parseAgyUpdateSteps(raw json.RawMessage) []PlanStep {
	if len(raw) == 0 {
		return nil
	}
	var payload struct {
		Steps []struct {
			Title  string `json:"title"`
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"steps"`
	}
	if json.Unmarshal(raw, &payload) != nil || len(payload.Steps) == 0 {
		return nil
	}
	out := make([]PlanStep, 0, len(payload.Steps))
	for _, item := range payload.Steps {
		label := strings.TrimSpace(firstNonEmptyString(item.Title, item.Step))
		if label == "" {
			continue
		}
		out = append(out, PlanStep{Step: label, Status: strings.TrimSpace(item.Status)})
	}
	return out
}

func agyStreamToolLabels(toolName string, rawParams json.RawMessage) (title string, progressStep string) {
	var params map[string]any
	if len(rawParams) > 0 {
		_ = json.Unmarshal(rawParams, &params)
	}
	switch toolName {
	case "run_command":
		cmd := claudeString(params, "CommandLine")
		if cmd == "" {
			cmd = claudeString(params, "command")
		}
		if cmd != "" {
			clipped := clip(cmd, claudeActivityMax)
			return clipped, "execute: " + clipped
		}
		return "run_command", "execute"
	case "view_file", "read_file", "list_dir", "find_by_name", "grep_search":
		target := firstNonEmptyString(
			claudeString(params, "Path"),
			claudeString(params, "AbsolutePath"),
			claudeString(params, "DirectoryPath"),
			claudeString(params, "Query"),
			claudeString(params, "Pattern"),
		)
		if target != "" {
			clipped := clip(target, claudeActivityMax)
			return clipped, "read: " + clipped
		}
		return toolName, "reading code"
	case "edit_file", "write_file", "write_to_file", "replace_file_content", "multi_replace_file_content", "sed_file":
		target := firstNonEmptyString(
			claudeString(params, "Path"),
			claudeString(params, "TargetFile"),
		)
		if target != "" {
			clipped := clip(target, claudeActivityMax)
			return clipped, "edit: " + clipped
		}
		return toolName, "editing files"
	case "update_steps":
		return "update_steps", "planning"
	case "search_web", "read_url_content":
		q := firstNonEmptyString(claudeString(params, "query"), claudeString(params, "Url"))
		if q != "" {
			clipped := clip(q, claudeActivityMax)
			return clipped, "search: " + clipped
		}
		return toolName, "searching the web"
	case "invoke_subagent":
		role := firstNonEmptyString(claudeString(params, "Role"), claudeString(params, "TypeName"))
		if role != "" {
			return role, "subagent: " + role
		}
		return toolName, "running a subagent"
	}
	for _, k := range []string{"toolSummary", "description", "Path", "CommandLine", "query"} {
		if v := claudeString(params, k); v != "" {
			clipped := clip(v, claudeActivityMax)
			return clipped, toolName + ": " + clipped
		}
	}
	return toolName, "using " + toolName
}

func parseAgyDeniedActions(raw json.RawMessage) []string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "[]" {
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, item := range items {
		var s string
		if json.Unmarshal(item, &s) == nil {
			s = strings.TrimSpace(s)
			if s != "" && !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
			continue
		}
		var obj struct {
			Action      string `json:"action"`
			DisplayName string `json:"display_name"`
			Name        string `json:"name"`
		}
		if json.Unmarshal(item, &obj) == nil {
			act := strings.TrimSpace(firstNonEmptyString(obj.Action, obj.Name))
			disp := strings.TrimSpace(obj.DisplayName)
			var label string
			switch {
			case disp != "" && act != "" && !strings.EqualFold(disp, act):
				label = disp + " (" + act + ")"
			case disp != "":
				label = disp
			default:
				label = act
			}
			if label != "" && !seen[label] {
				seen[label] = true
				out = append(out, label)
			}
		}
	}
	return out
}
