package codersessions

import (
	"encoding/json"
	"strings"
	"time"
)

// cancelGraceWindow is the bounded window protocol-capable backends (codex, agy, grok) get
// to acknowledge mid-turn cancellation and settle their wire protocol so the warm process can
// stay alive for the next turn.
var cancelGraceWindow = 500 * time.Millisecond

func emitStream(req Request, ev Event) {
	if req.Stream != nil {
		req.Stream(ev)
	}
}

func reportSession(req Request, id string) {
	if req.Session != nil && strings.TrimSpace(id) != "" {
		req.Session(strings.TrimSpace(id))
	}
}

// textStream accumulates top-level assistant reply text and emits text_delta events with
// paragraph-boundary parity across tool calls so concatenating top-level text_delta chunks
// matches the final output.
type textStream struct {
	buf       strings.Builder
	segment   strings.Builder
	needBreak bool
}

// onTool marks that a tool invocation (or distinct message boundary) occurred after prior text.
func (ts *textStream) onTool() {
	if ts.buf.Len() > 0 {
		ts.needBreak = true
	}
	ts.segment.Reset()
}

// write appends delta and emits top-level EventTextDelta events, inserting a paragraph separator
// when needed after a tool boundary.
func (ts *textStream) write(req Request, delta string) {
	if delta == "" {
		return
	}
	if ts.needBreak {
		ts.needBreak = false
		if sep := paragraphSeparator(ts.buf.String(), delta); sep != "" {
			ts.buf.WriteString(sep)
			emitStream(req, Event{Kind: EventTextDelta, Text: sep})
		}
	}
	ts.buf.WriteString(delta)
	ts.segment.WriteString(delta)
	emitStream(req, Event{Kind: EventTextDelta, Text: delta})
}

// reconcile ensures finalText from a terminal result message is reflected in the stream
// without duplicating text that was already streamed.
func (ts *textStream) reconcile(req Request, finalText string) {
	ts.reconcileWithOptions(req, finalText, true)
}

func (ts *textStream) reconcileWithOptions(req Request, finalText string, allowDisjointAppend bool) {
	trimmedFinal := strings.TrimSpace(finalText)
	if trimmedFinal == "" {
		return
	}
	if ts.buf.Len() == 0 {
		ts.write(req, trimmedFinal)
		return
	}
	full := ts.buf.String()
	trimmedFull := strings.TrimSpace(full)
	seg := ts.segment.String()
	trimmedSeg := strings.TrimSpace(seg)
	if trimmedFull == trimmedFinal ||
		trimmedSeg == trimmedFinal ||
		strings.HasSuffix(trimmedFull, "\n"+trimmedFinal) {
		return
	}
	if !ts.needBreak {
		if strings.HasPrefix(finalText, full) {
			if rem := finalText[len(full):]; rem != "" {
				ts.write(req, rem)
			}
			return
		}
		if strings.HasPrefix(trimmedFinal, full) {
			if rem := trimmedFinal[len(full):]; rem != "" {
				ts.write(req, rem)
			}
			return
		}
		if strings.HasPrefix(trimmedFinal, trimmedFull) {
			if rem := trimmedFinal[len(trimmedFull):]; rem != "" {
				ts.write(req, rem)
			}
			return
		}
	}
	if seg != "" {
		if strings.HasPrefix(finalText, seg) {
			if rem := finalText[len(seg):]; rem != "" {
				ts.needBreak = false
				ts.write(req, rem)
			}
			return
		}
		if strings.HasPrefix(trimmedFinal, seg) {
			if rem := trimmedFinal[len(seg):]; rem != "" {
				ts.needBreak = false
				ts.write(req, rem)
			}
			return
		}
		if trimmedSeg != "" && strings.HasPrefix(trimmedFinal, trimmedSeg) {
			if rem := trimmedFinal[len(trimmedSeg):]; rem != "" {
				ts.needBreak = false
				ts.write(req, rem)
			}
			return
		}
		if !allowDisjointAppend {
			return
		}
	}
	ts.onTool()
	ts.write(req, trimmedFinal)
}

func paragraphSeparator(prev, next string) string {
	if prev == "" || next == "" {
		return ""
	}
	if strings.HasSuffix(prev, "\n\n") || strings.HasPrefix(next, "\n\n") {
		return ""
	}
	prevNL := strings.HasSuffix(prev, "\n")
	nextNL := strings.HasPrefix(next, "\n")
	if prevNL && nextNL {
		return ""
	}
	if prevNL || nextNL {
		return "\n"
	}
	return "\n\n"
}

type acpToolState struct {
	name    string
	title   string
	started bool
	output  strings.Builder
}

type acpToolTracker struct {
	tools map[string]*acpToolState
}

func (tr *acpToolTracker) emit(req Request, updateKind, id, name, title, status string, rawInput, rawOutput, content json.RawMessage) {
	if req.Stream == nil {
		return
	}
	if tr.tools == nil {
		tr.tools = map[string]*acpToolState{}
	}
	var st *acpToolState
	if id != "" {
		st = tr.tools[id]
		if st == nil {
			st = &acpToolState{}
			tr.tools[id] = st
		}
	} else {
		st = &acpToolState{}
	}
	if name != "" {
		st.name = name
	}
	if title != "" {
		st.title = title
	}
	resolvedName := firstNonEmptyString(name, st.name)
	resolvedTitle := firstNonEmptyString(title, st.title)
	inputStr := compactJSONValue(rawInput)
	chunkOut := acpContentText(content)
	if chunkOut == "" {
		chunkOut = acpRawOutputText(rawOutput)
	}
	if chunkOut != "" {
		if st.output.Len() > 0 && !strings.HasSuffix(st.output.String(), "\n") && !strings.HasPrefix(chunkOut, "\n") {
			st.output.WriteByte('\n')
		}
		st.output.WriteString(chunkOut)
	}
	lowerStatus := strings.ToLower(strings.TrimSpace(status))
	isTerminalStatus := lowerStatus == "completed" || lowerStatus == "failed" || lowerStatus == "cancelled" || lowerStatus == "canceled" || lowerStatus == "error"
	isTerminal := (updateKind == "tool_call_update" || updateKind == "tool_call") && isTerminalStatus
	if isTerminal {
		if updateKind == "tool_call" && !st.started {
			st.started = true
			emitStream(req, Event{
				Kind:   EventToolCall,
				ID:     id,
				Name:   resolvedName,
				Title:  resolvedTitle,
				Status: "started",
				Input:  inputStr,
			})
		}
		finalOut := st.output.String()
		if finalOut == "" {
			finalOut = chunkOut
		}
		emitStream(req, Event{
			Kind:    EventToolResult,
			ID:      id,
			Name:    resolvedName,
			Title:   resolvedTitle,
			Status:  status,
			Output:  finalOut,
			IsError: lowerStatus != "completed",
		})
		return
	}
	st.started = true
	if status == "" {
		if updateKind == "tool_call" {
			status = "started"
		} else {
			status = "in_progress"
		}
	}
	emitStream(req, Event{
		Kind:   EventToolCall,
		ID:     id,
		Name:   resolvedName,
		Title:  resolvedTitle,
		Status: status,
		Input:  inputStr,
		Output: chunkOut,
	})
}

func acpContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var one struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Content *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &one) == nil {
		if one.Text != "" {
			return one.Text
		}
		if one.Content != nil && one.Content.Text != "" {
			return one.Content.Text
		}
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	var parts []string
	for _, item := range list {
		if text := acpContentText(item); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

func acpRawOutputText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return compactJSONValue(raw)
}

func compactJSONValue(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" || trimmed == "[]" {
		return ""
	}
	return trimmed
}

type acpPlanEntry struct {
	Content  string `json:"content"`
	Step     string `json:"step"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
}

func acpPlanSteps(entries []acpPlanEntry) []PlanStep {
	if len(entries) == 0 {
		return nil
	}
	out := make([]PlanStep, 0, len(entries))
	for _, entry := range entries {
		step := strings.TrimSpace(firstNonEmptyString(entry.Content, entry.Step))
		if step == "" {
			continue
		}
		out = append(out, PlanStep{
			Step:   step,
			Status: strings.TrimSpace(entry.Status),
		})
	}
	return out
}
