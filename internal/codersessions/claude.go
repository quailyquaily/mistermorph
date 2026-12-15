package codersessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

// claudeNoTextReply is the answer of a task that ended without one.
const claudeNoTextReply = "Claude Code finished this task without a text reply."

// What Claude Code is doing, as short labels without content.
const (
	claudeStepStarting = "starting up"
	claudeStepThinking = "thinking"
	claudeStepCommand  = "running a command"
	claudeStepEdit     = "editing files"
	claudeStepRead     = "reading code"
	claudeStepWeb      = "searching the web"
	claudeStepTool     = "calling a tool"
	claudeStepPlan     = "planning"
	claudeStepSubagent = "running a subagent"
	claudeStepQuestion = "waiting for an answer"
)

const (
	claudeActivityMax = 1000
	claudeNoteMax     = 2000
)

// claudeArgs is the command line of a session's process: JSON lines in and out, permission
// prompts sent to the host over them, and the session kept on disk so it can be reopened.
func claudeArgs(id string, resume, bypass bool) []string {
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--permission-prompt-tool", "stdio",
	}
	if resume {
		args = append(args, "--resume", id)
	} else {
		args = append(args, "--session-id", id)
	}
	if bypass {
		return append(args, "--dangerously-skip-permissions")
	}
	return append(args, "--permission-mode", "default")
}

// claude runs one task in the session's `claude -p` process, starting or reopening it first. A
// task is one user line on stdin; it ends with its `result` line, and the process waits for the
// next task.
func (s *session) claude(ctx context.Context, req Request) (output string, run coderusage.Run, quota *coderusage.Quota, err error) {
	output, run, quota, retryFresh, err := s.claudeOnce(ctx, req, true)
	if retryFresh {
		if s.rpc != nil {
			s.rpc.close()
			s.rpc = nil
		}
		s.setID("")
		s.resumable = false
		output, run, quota, _, err = s.claudeOnce(ctx, req, false)
	}
	return output, run, quota, err
}

func (s *session) claudeOnce(ctx context.Context, req Request, allowSeed bool) (output string, run coderusage.Run, quota *coderusage.Quota, retryFresh bool, err error) {
	run.Backend = coderusage.BackendClaude
	task := &claudeTask{s: s, req: req}
	started := false
	seededResume := false
	resume := false
	launchID := ""
	if s.rpc == nil {
		// A session that never got as far as a reply may not be on disk: it starts over.
		resume = s.id != "" && s.resumable
		switch {
		case resume:
			launchID = s.id
		case allowSeed && s.id == "" && strings.TrimSpace(req.SessionID) != "":
			launchID = strings.TrimSpace(req.SessionID)
			resume = true
			seededResume = true
		default:
			launchID = uuid.NewString()
			s.setID("")
			s.resumable = false
		}
		s.rpc, err = startProcess(req, true, claudeArgs(launchID, resume, req.BypassApprovals)...)
		if err != nil {
			return
		}
		started = true
	} else {
		task.between()
		if s.id != "" {
			reportSession(req, s.id)
		}
	}
	if req.Process != nil {
		req.Process(s.rpc.cmd.Process.Pid)
	}
	heard := false
	confirmedSeed := false
	defer func() {
		output, run.Models, run.Turns, quota = task.answer(), task.models, task.turns, task.quota
		if err == nil && output == "" {
			task.streamed.write(req, claudeNoTextReply)
			output = claudeNoTextReply
		}
		// A process that ended by itself without a line could not open the session (a reopened
		// one whose file is gone, say): the next task starts a new one instead of failing again.
		// When cold-starting from a caller-provided SessionID, fall back cleanly in-place.
		if err != nil && ctx.Err() == nil && started && !heard {
			s.setID("")
			s.resumable = false
			if seededResume {
				retryFresh = true
			}
		}
	}()
	line := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": req.Task}}
	if err = s.rpc.sendCtx(ctx, line); err != nil {
		return
	}
	for {
		m, e := s.rpc.read(ctx)
		if e != nil {
			err = e
			return
		}
		heard = true
		done, e := task.line(ctx, m.line)
		if seededResume && !confirmedSeed {
			confirmedSeed = true
			s.resumable = true
			if s.sessionID() == "" {
				s.setID(launchID)
				reportSession(req, launchID)
			}
		} else if started && !resume && s.sessionID() == "" {
			s.setID(launchID)
			reportSession(req, launchID)
		}
		if e != nil {
			err = e
			return
		}
		if done {
			err = task.failure
			return
		}
	}
}

// claudeTask reads the lines of one task. Nothing of it outlives the task: the answer, the
// progress and the usage of the task before are not this one's.
type claudeTask struct {
	s   *session
	req Request

	step string
	// text is the last message Claude Code wrote, not said as a note yet: its reply when the
	// task ends there, a note when it goes on working after it.
	text     string
	result   string
	streamed textStream
	tools    map[string]string // tool use ID to tool name

	// blockStreamedText/blockStreamedThinking record, per content-block index, that a block's
	// deltas were already streamed: the assistant message that repeats the finished block must
	// not stream its text again. Keyed by index so one block's state does not leak into the next.
	blockStreamedText     map[int]bool
	blockStreamedThinking map[int]bool
	// currentBlock is the last stream index seen for a block, used when a delta arrives without one.
	currentBlock        int
	subStreamedText     map[string]bool
	subStreamedThinking map[string]bool

	models  []coderusage.ModelUsage
	turns   int
	quota   *coderusage.Quota
	failure error
}

func (t *claudeTask) answer() string {
	if t.req.Stream != nil {
		return t.streamed.buf.String()
	}
	if t.failure == nil && t.result != "" {
		return t.result
	}
	return t.text
}

// between takes what the process wrote since its last task ended: lines of that task that came
// after its result. They are not the new task's, except the quota, which is the newest known.
func (t *claudeTask) between() {
	for {
		select {
		case m, ok := <-t.s.rpc.messages:
			if !ok {
				return
			}
			var p map[string]any
			if json.Unmarshal(m.line, &p) != nil {
				continue
			}
			switch claudeString(p, "type") {
			case "rate_limit_event":
				t.rateLimit(p)
			case "control_request":
				_ = t.respond(p, map[string]any{"behavior": "deny", "message": "No task is running."})
			}
		default:
			return
		}
	}
}

// line reads one line of the stream. done says the task's result arrived.
func (t *claudeTask) line(ctx context.Context, line []byte) (done bool, err error) {
	var p map[string]any
	if json.Unmarshal(line, &p) != nil {
		return false, nil
	}
	switch claudeString(p, "type") {
	case "system":
		switch {
		case claudeString(p, "subtype") == "init":
			if id := claudeString(p, "session_id"); id != "" {
				t.s.setID(id)
				reportSession(t.req, id)
			}
			t.setStep(claudeStepStarting)
		case claudeString(p, "status") == "requesting":
			t.setStep(claudeStepThinking)
		}
	case "tool_progress":
		parentID := claudeString(p, "parent_tool_use_id")
		subagent := parentID != ""
		name := claudeString(p, "tool_name")
		id := claudeString(p, "tool_use_id")
		t.setStep(claudeToolStep(name))
		emitStream(t.req, Event{
			Kind:            EventToolCall,
			ID:              id,
			Name:            name,
			Title:           claudeToolStep(name),
			Status:          "in_progress",
			ParentToolUseID: parentID,
			Subagent:        subagent,
		})
	case "stream_event":
		t.streamEvent(p)
	case "assistant", "user":
		t.message(p)
	case "rate_limit_event":
		t.rateLimit(p)
	case "control_request":
		return false, t.control(ctx, p)
	case "result":
		if claudeString(p, "parent_tool_use_id") != "" {
			return false, nil
		}
		t.finish(p)
		return true, nil
	}
	return false, nil
}

func (t *claudeTask) streamEvent(p map[string]any) {
	parentID := claudeString(p, "parent_tool_use_id")
	subagent := parentID != ""
	event, _ := p["event"].(map[string]any)
	if event == nil {
		return
	}
	eventType := claudeString(event, "type")
	switch eventType {
	case "content_block_start", "":
		idx := t.blockIndex(event)
		t.currentBlock = idx
		block, _ := event["content_block"].(map[string]any)
		switch claudeString(block, "type") {
		case "tool_use":
			name := claudeString(block, "name")
			id := claudeString(block, "id")
			if id != "" && name != "" {
				if t.tools == nil {
					t.tools = map[string]string{}
				}
				t.tools[id] = name
			}
			t.setStep(claudeToolStep(name))
			if !subagent {
				t.streamed.onTool()
			}
			emitStream(t.req, Event{
				Kind:            EventToolCall,
				ID:              id,
				Name:            name,
				Title:           claudeToolStep(name),
				Status:          "started",
				ParentToolUseID: parentID,
				Subagent:        subagent,
			})
		case "thinking":
			t.setStep(claudeStepThinking)
			if subagent {
				delete(t.subStreamedThinking, parentID)
			} else {
				delete(t.blockStreamedThinking, idx)
			}
		case "text":
			if subagent {
				delete(t.subStreamedText, parentID)
			} else {
				delete(t.blockStreamedText, idx)
			}
		}
	case "content_block_delta":
		delta, _ := event["delta"].(map[string]any)
		switch claudeString(delta, "type") {
		case "text_delta":
			raw, _ := delta["text"].(string)
			if raw == "" {
				return
			}
			if subagent {
				if t.subStreamedText == nil {
					t.subStreamedText = map[string]bool{}
				}
				t.subStreamedText[parentID] = true
				emitStream(t.req, Event{
					Kind:            EventTextDelta,
					Text:            raw,
					ParentToolUseID: parentID,
					Subagent:        true,
				})
				return
			}
			t.markStreamed(&t.blockStreamedText, t.blockIndex(event))
			t.streamed.write(t.req, raw)
		case "thinking_delta":
			raw, _ := delta["thinking"].(string)
			if raw == "" {
				raw, _ = delta["text"].(string)
			}
			if raw == "" {
				return
			}
			t.setStep(claudeStepThinking)
			if subagent {
				if t.subStreamedThinking == nil {
					t.subStreamedThinking = map[string]bool{}
				}
				t.subStreamedThinking[parentID] = true
			} else {
				t.markStreamed(&t.blockStreamedThinking, t.blockIndex(event))
			}
			emitStream(t.req, Event{
				Kind:            EventThinkingDelta,
				Text:            raw,
				ParentToolUseID: parentID,
				Subagent:        subagent,
			})
		}
	}
}

// message reads an assistant message or the tool results that answer it. A sub-agent's messages
// (parent_tool_use_id) show what is being done, but its text is not Claude Code's reply.
func (t *claudeTask) message(p map[string]any) {
	assistant := claudeString(p, "type") == "assistant"
	parentID := claudeString(p, "parent_tool_use_id")
	subagent := parentID != ""
	message, _ := p["message"].(map[string]any)
	blocks, _ := message["content"].([]any)
	if assistant && !subagent && len(blocks) > 0 {
		// The session is on disk once Claude Code has replied in it.
		t.s.resumable = true
	}
	for i, value := range blocks {
		block, ok := value.(map[string]any)
		if !ok {
			continue
		}
		switch claudeString(block, "type") {
		case "text":
			raw, _ := block["text"].(string)
			if text := strings.TrimSpace(raw); assistant && !subagent && text != "" {
				t.say()
				t.text = text
			}
			if assistant && raw != "" {
				if subagent {
					if !t.subStreamedText[parentID] {
						emitStream(t.req, Event{
							Kind:            EventTextDelta,
							Text:            raw,
							ParentToolUseID: parentID,
							Subagent:        true,
						})
					}
					delete(t.subStreamedText, parentID)
				} else {
					t.fullBlockText(&t.blockStreamedText, i, raw)
				}
			}
		case "thinking":
			raw, _ := block["thinking"].(string)
			if raw == "" {
				raw, _ = block["text"].(string)
			}
			if assistant && raw != "" {
				if subagent {
					if !t.subStreamedThinking[parentID] {
						emitStream(t.req, Event{
							Kind:            EventThinkingDelta,
							Text:            raw,
							ParentToolUseID: parentID,
							Subagent:        true,
						})
					}
					delete(t.subStreamedThinking, parentID)
				} else {
					t.fullBlockThinking(&t.blockStreamedThinking, i, raw)
				}
			}
		case "tool_use":
			id := claudeString(block, "id")
			name := claudeString(block, "name")
			if t.tools == nil {
				t.tools = map[string]string{}
			}
			t.tools[id] = name
			if !subagent {
				t.say()
				t.streamed.onTool()
			}
			t.setStep(claudeToolStep(name))
			input, _ := json.Marshal(block["input"])
			t.activity("[claude] " + name + " " + string(input))
			emitStream(t.req, Event{
				Kind:            EventToolCall,
				ID:              id,
				Name:            name,
				Title:           claudeToolTitle(name, block["input"]),
				Status:          "running",
				Input:           string(input),
				ParentToolUseID: parentID,
				Subagent:        subagent,
			})
			if !subagent && name == "TodoWrite" {
				emitStream(t.req, Event{Kind: EventPlan, Plan: claudeTodoSteps(block["input"])})
			}
		case "tool_result":
			id := claudeString(block, "tool_use_id")
			name := t.tools[id]
			if name == "" {
				name = "tool"
			}
			status := "completed"
			failed, _ := block["is_error"].(bool)
			if failed {
				status = "failed"
			}
			if !subagent {
				t.streamed.onTool()
			}
			content := claudeText(block["content"])
			t.setStep(claudeStepThinking)
			t.activity("[claude] " + name + " " + status + " " + content)
			emitStream(t.req, Event{
				Kind:            EventToolResult,
				ID:              id,
				Name:            name,
				Status:          status,
				Output:          content,
				IsError:         failed,
				ParentToolUseID: parentID,
				Subagent:        subagent,
			})
		}
	}
}

// blockIndex is the content-block index of a stream event. Claude Code numbers its blocks in
// message order; a delta without one belongs to the block the last start opened.
func (t *claudeTask) blockIndex(event map[string]any) int {
	if idx, ok := claudeBlockIndex(event); ok {
		t.currentBlock = idx
	}
	return t.currentBlock
}

func claudeBlockIndex(event map[string]any) (int, bool) {
	switch v := event["index"].(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n), true
		}
	}
	return 0, false
}

// markStreamed records that the block at idx had deltas streamed.
func (t *claudeTask) markStreamed(set *map[int]bool, idx int) {
	if *set == nil {
		*set = map[int]bool{}
	}
	(*set)[idx] = true
}

// fullBlockText writes the finished text of the block at idx when its deltas were not streamed.
// A block whose deltas were streamed never repeats them; its segment is consumed so the next
// block starts clean.
func (t *claudeTask) fullBlockText(set *map[int]bool, idx int, raw string) {
	if *set == nil || !(*set)[idx] {
		t.streamed.write(t.req, raw)
	} else if seg := t.streamed.segment.String(); seg != "" && strings.HasPrefix(raw, seg) && len(raw) > len(seg) {
		t.streamed.write(t.req, raw[len(seg):])
	}
	delete(*set, idx)
}

// fullBlockThinking emits the finished thinking of the block at idx when its deltas were not
// streamed, and consumes its state so the next block starts clean.
func (t *claudeTask) fullBlockThinking(set *map[int]bool, idx int, raw string) {
	if *set == nil || !(*set)[idx] {
		emitStream(t.req, Event{
			Kind: EventThinkingDelta,
			Text: raw,
		})
	}
	delete(*set, idx)
}

// say hands over, as a note, the message Claude Code wrote before it went on working.
func (t *claudeTask) say() {
	if t.text != "" {
		note(t.req, clip(t.text, claudeNoteMax))
		t.text = ""
	}
}

func (t *claudeTask) activity(text string) {
	note(t.req, clip(strings.TrimSpace(text), claudeActivityMax))
}

func (t *claudeTask) setStep(step string) {
	if step != "" && step != t.step {
		t.step = step
		progress(t.req, step)
	}
}

func (t *claudeTask) rateLimit(p map[string]any) {
	info, _ := p["rate_limit_info"].(map[string]any)
	if quota, ok := coderusage.ParseClaudeRateLimit(info, time.Now()); ok {
		t.quota = &quota
	}
}

// finish reads the task's result line: its answer, whether it failed, and what it used.
func (t *claudeTask) finish(p map[string]any) {
	t.models, t.turns = coderusage.ClaudeTaskUsage(p)
	if id := claudeString(p, "session_id"); id != "" {
		t.s.setID(id)
		reportSession(t.req, id)
	}
	t.s.resumable = true
	rawResult, _ := p["result"].(string)
	if failed, _ := p["is_error"].(bool); !failed {
		t.result = strings.TrimSpace(rawResult)
		t.streamed.reconcile(t.req, rawResult)
		return
	}
	detail := strings.TrimSpace(rawResult)
	if detail == "" {
		detail = claudeString(p, "error")
	}
	if detail == "" {
		errors, _ := json.Marshal(p["errors"])
		detail = claudeString(p, "subtype") + ": " + string(errors)
	}
	t.failure = fmt.Errorf("claude failed: %s", detail)
}

// control answers a request Claude Code puts to its host. The one it is started to send is
// can_use_tool: a permission prompt, or its own question to the user (the AskUserQuestion tool).
func (t *claudeTask) control(ctx context.Context, p map[string]any) error {
	t.streamed.onTool()
	request, _ := p["request"].(map[string]any)
	if claudeString(request, "subtype") != "can_use_tool" {
		return t.s.rpc.send(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "error", "request_id": p["request_id"], "error": "unsupported request: " + claudeString(request, "subtype"),
		}})
	}
	tool := claudeString(request, "tool_name")
	input, _ := request["input"].(map[string]any)
	if input == nil {
		input = map[string]any{}
	}
	if tool == "AskUserQuestion" {
		answers, err := t.questions(ctx, input)
		if err != nil {
			return err
		}
		updated := make(map[string]any, len(input)+1)
		for key, value := range input {
			updated[key] = value
		}
		updated["answers"] = answers
		return t.respond(p, map[string]any{"behavior": "allow", "updatedInput": updated})
	}
	allow := t.req.BypassApprovals
	if !allow {
		previous := t.step
		t.setStep(claudeStepQuestion)
		a, err := ask(ctx, t.req, Question{Text: claudePermissionText(tool, claudeString(request, "description"), input), Options: []string{"Allow once", "Deny"}, ChoicesOnly: true})
		if err != nil {
			return err
		}
		if a.Option != 0 && a.Option != 1 {
			return fmt.Errorf("invalid Claude Code approval choice")
		}
		allow = a.Option == 0
		t.setStep(previous)
	}
	if !allow {
		// A denied action does not end the task: Claude Code goes on and says what it could not do.
		return t.respond(p, map[string]any{"behavior": "deny", "message": "The user denied this action."})
	}
	return t.respond(p, map[string]any{"behavior": "allow", "updatedInput": input})
}

func (t *claudeTask) respond(p map[string]any, response map[string]any) error {
	return t.s.rpc.send(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": p["request_id"], "response": response,
	}})
}

// questions puts the questions of an AskUserQuestion call to the user, one card each, and
// returns the answers by question, as the tool takes them.
func (t *claudeTask) questions(ctx context.Context, input map[string]any) (map[string]string, error) {
	list, _ := input["questions"].([]any)
	answers := map[string]string{}
	for _, value := range list {
		item, _ := value.(map[string]any)
		text := claudeString(item, "question")
		if text == "" {
			continue
		}
		q := Question{Text: text}
		if header := claudeString(item, "header"); header != "" {
			q.Text = header + ": " + text
		}
		options, _ := item["options"].([]any)
		for _, value := range options {
			option, _ := value.(map[string]any)
			label := claudeString(option, "label")
			if label == "" {
				continue
			}
			q.Options = append(q.Options, label)
			if description := claudeString(option, "description"); description != "" {
				q.Text += "\n- " + label + ": " + description
			}
		}
		t.setStep(claudeStepQuestion)
		a, err := ask(ctx, t.req, q)
		if err != nil {
			return nil, err
		}
		answer := strings.TrimSpace(a.Text)
		if a.Option >= 0 {
			if a.Option >= len(q.Options) {
				return nil, fmt.Errorf("invalid Claude Code answer")
			}
			answer = q.Options[a.Option]
		}
		answers[text] = answer
	}
	if len(answers) == 0 {
		return nil, fmt.Errorf("Claude Code asked a question without text")
	}
	t.setStep(claudeStepThinking)
	return answers, nil
}

// claudePermissionText is what a permission card says: the tool, Claude Code's own description of
// the action, and the command or file it is about.
func claudePermissionText(tool, description string, input map[string]any) string {
	text := "Claude Code asks to use " + tool
	if description != "" {
		text += ": " + description
	}
	detail := claudeString(input, "command")
	if detail == "" {
		detail = claudeString(input, "file_path")
	}
	if detail == "" && len(input) > 0 {
		raw, _ := json.Marshal(input)
		detail = string(raw)
	}
	if detail != "" {
		text += "\n" + clip(detail, claudeActivityMax)
	}
	return text
}

// claudeTodoSteps reads TodoWrite's input.todos into plan steps: content plus its status.
func claudeTodoSteps(rawInput any) []PlanStep {
	input, ok := rawInput.(map[string]any)
	if !ok {
		return nil
	}
	todos, ok := input["todos"].([]any)
	if !ok {
		return nil
	}
	out := make([]PlanStep, 0, len(todos))
	for _, value := range todos {
		item, ok := value.(map[string]any)
		if !ok {
			continue
		}
		step := claudeString(item, "content")
		if step == "" {
			step = claudeString(item, "activeForm")
		}
		if step == "" {
			continue
		}
		out = append(out, PlanStep{Step: step, Status: claudeString(item, "status")})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func claudeToolTitle(name string, rawInput any) string {
	if input, ok := rawInput.(map[string]any); ok {
		for _, key := range []string{"description", "command", "file_path", "pattern", "query"} {
			if v := claudeString(input, key); v != "" {
				return clip(v, claudeActivityMax)
			}
		}
	}
	return firstNonEmptyString(claudeToolStep(name), name)
}

func claudeToolStep(name string) string {
	switch name {
	case "":
		return ""
	case "Bash", "BashOutput", "KillShell":
		return claudeStepCommand
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		return claudeStepEdit
	case "Read", "Glob", "Grep", "LS":
		return claudeStepRead
	case "WebFetch", "WebSearch":
		return claudeStepWeb
	case "TodoWrite":
		return claudeStepPlan
	case "Task", "Agent":
		return claudeStepSubagent
	case "AskUserQuestion":
		return claudeStepQuestion
	}
	if strings.HasPrefix(name, "mcp__") {
		return claudeStepTool
	}
	return "using " + name
}

func claudeString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

// claudeText is the text of a tool result's content: a string, or text blocks.
func claudeText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, item := range v {
			b.WriteString(claudeText(item))
		}
		return b.String()
	case map[string]any:
		return claudeString(v, "text")
	}
	return ""
}

func clip(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
