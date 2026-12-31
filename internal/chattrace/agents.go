package chattrace

import (
	"time"

	"github.com/quailyquaily/mistermorph/agent"
)

// Subagent describes one child run in a task's retained trace.
type Subagent struct {
	ID         string                `json:"id"`
	ParentID   string                `json:"parent_id,omitempty"`
	Worker     *agent.WorkerMetadata `json:"worker,omitempty"`
	Mode       string                `json:"mode,omitempty"`
	Task       string                `json:"task,omitempty"`
	Model      string                `json:"model,omitempty"`
	Status     string                `json:"status"`
	Step       int                   `json:"step,omitempty"`
	StartedAt  time.Time             `json:"started_at,omitzero"`
	FinishedAt time.Time             `json:"finished_at,omitzero"`
	Summary    string                `json:"summary,omitempty"`
	Error      string                `json:"error,omitempty"`
	Entries    []Entry               `json:"entries,omitempty"`
}

// Subtask lifecycle events are emitted by the parent. Other events are
// emitted by the run itself.
func EventRunID(e agent.Event) string {
	if e.Kind == agent.EventKindSubtaskStart || e.Kind == agent.EventKindSubtaskDone {
		return e.TaskID
	}
	return e.RunID
}

// Subagents preserves spawn order. Only a requested child's own trace entries
// are included, never sibling tool calls or the parent's conversation.
func (s Snapshot) Subagents(detailID string) []Subagent {
	rows := make([]Subagent, 0)
	index := map[string]int{}
	for _, entry := range s.Entries {
		e := entry.Event
		if e.Kind != agent.EventKindSubtaskStart && e.Kind != agent.EventKindSubtaskDone {
			continue
		}
		if e.TaskID == "" || detailID != "" && detailID != e.TaskID {
			continue
		}
		if _, ok := index[e.TaskID]; !ok {
			index[e.TaskID] = len(rows)
			rows = append(rows, Subagent{ID: e.TaskID, ParentID: e.RunID, Worker: e.Worker, Status: "running"})
		}
	}
	for _, entry := range s.Entries {
		e := entry.Event
		i, ok := index[EventRunID(e)]
		if !ok {
			continue
		}
		row := &rows[i]
		if detailID != "" {
			row.Entries = append(row.Entries, entry)
		}
		if e.Model != "" {
			row.Model = e.Model
		}
		row.Step = max(row.Step, e.Step)
		switch e.Kind {
		case agent.EventKindSubtaskStart:
			row.Mode, row.Task, row.StartedAt = e.Mode, e.Text, entry.At
		case agent.EventKindSubtaskDone:
			row.Status, row.Summary, row.FinishedAt = e.Status, e.Summary, entry.At
			if e.Error != "" {
				row.Error = e.Error
			}
		case agent.EventKindTurnDone, agent.EventKindTurnCanceled:
			row.FinishedAt, row.Error = entry.At, e.Error
			row.Status = "done"
			if e.Status == "failed" || e.Error != "" {
				row.Status = "failed"
			}
			if e.Kind == agent.EventKindTurnCanceled {
				row.Status = "canceled"
			}
		}
	}
	return rows
}
