package codersessions

import (
	"context"
	"os"
	"reflect"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

// Request is one protocol task and its runtime-owned callbacks.
type Request struct {
	Backend, Command, CWD, Task string
	// CWDInfo, when non-nil, binds CWD to the validated directory identity captured when CWD was
	// checked against PathRoots. Sessions.Run and process startup verify that CWD still resolves
	// to this exact realpath and directory identity (os.SameFile) instead of re-resolving it.
	CWDInfo os.FileInfo
	Env     []string
	// SessionID optionally seeds a cold backend session (e.g., after a host restart) so the
	// CLI reopens that session/thread when supported.
	SessionID               string
	BypassApprovals, CanAsk bool
	// PerCWD keys the session by (scope, backend, canonical CWD) instead of (scope, backend),
	// so one scope can keep and run concurrent sessions for the same backend in different
	// working directories. Reset(scope) still closes every session in scope.
	PerCWD bool
	// agyACP selects the retained `agy acp` transport instead of the default headless
	// `agy --input-format stream-json --output-format stream-json` transport (tests / fallback).
	agyACP bool
	// agyModelProbe, when set, stands in for coderusage.ReadAgyModel: what a stream-json session
	// asks for the model of a process whose stream does not name it (tests).
	agyModelProbe func(ctx context.Context, command string, env []string) (string, error)
	Ask           func(context.Context, Question) (Answer, error)
	Progress      func(string)
	Note          func(string)
	Process       func(int)
	// Quota receives live subscription quota updates as soon as the CLI stream emits them.
	Quota  func(coderusage.Quota)
	Report func(coderusage.Run, *coderusage.Quota)
	// Session reports the active backend session/thread ID once known or updated.
	Session func(string)
	// Stream receives structured live events during a turn when non-nil.
	// When nil, Progress and Note behave unchanged.
	Stream func(Event)
}

type quotaDedupe struct {
	has  bool
	last coderusage.Quota
}

func (d *quotaDedupe) shouldEmit(q coderusage.Quota) bool {
	if d.has && d.last.Status == q.Status && d.last.Plan == q.Plan && reflect.DeepEqual(d.last.Windows, q.Windows) {
		return false
	}
	d.has = true
	d.last = cloneCoderQuota(q)
	return true
}

func cloneCoderQuota(q coderusage.Quota) coderusage.Quota {
	out := q
	if q.Windows != nil {
		out.Windows = make([]coderusage.Window, len(q.Windows))
		for i, w := range q.Windows {
			if w.UsedPercent != nil {
				v := *w.UsedPercent
				w.UsedPercent = &v
			}
			out.Windows[i] = w
		}
	}
	if len(q.Groups) > 0 {
		out.Groups = make([]coderusage.Group, len(q.Groups))
		for i, g := range q.Groups {
			out.Groups[i] = coderusage.Group{
				Name:   g.Name,
				Models: append([]string(nil), g.Models...),
			}
		}
	}
	return out
}

// EventKind identifies a structured live streaming event from a coding CLI.
type EventKind string

const (
	EventTextDelta     EventKind = "text_delta"
	EventThinkingDelta EventKind = "thinking_delta"
	EventToolCall      EventKind = "tool_call"
	EventToolResult    EventKind = "tool_result"
	EventPlan          EventKind = "plan"
)

// PlanStep is one entry in a coder plan update.
type PlanStep struct {
	Step   string `json:"step"`
	Status string `json:"status,omitempty"`
}

// Event is one structured live event emitted by a coding CLI during a turn.
type Event struct {
	Kind            EventKind  `json:"kind"`
	Text            string     `json:"text,omitempty"`
	ID              string     `json:"id,omitempty"`
	Name            string     `json:"name,omitempty"`
	Title           string     `json:"title,omitempty"`
	Status          string     `json:"status,omitempty"`
	Input           string     `json:"input,omitempty"`
	Output          string     `json:"output,omitempty"`
	IsError         bool       `json:"is_error,omitempty"`
	Plan            []PlanStep `json:"plan,omitempty"`
	ParentToolUseID string     `json:"parent_tool_use_id,omitempty"`
	Subagent        bool       `json:"subagent,omitempty"`
}

// Question is what a coder asks the user: an approval, or a question of its own.
type Question struct {
	Text        string
	Options     []string
	ChoicesOnly bool
}

// Answer is the user's reply to a Question.
type Answer struct {
	Option int // Negative for a text answer.
	Text   string
}

type askIDContextKey struct{}

// WithAskID attaches a stable protocol-level identifier for an interactive ask callback.
func WithAskID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, askIDContextKey{}, id)
}

// WithSubAskID appends a sub-question discriminator to any ask ID already on ctx.
func WithSubAskID(ctx context.Context, sub string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return ctx
	}
	if base := AskIDFromContext(ctx); base != "" {
		return context.WithValue(ctx, askIDContextKey{}, base+"#"+sub)
	}
	return context.WithValue(ctx, askIDContextKey{}, "#"+sub)
}

// AskIDFromContext returns the stable protocol-level identifier for an interactive ask, if set.
func AskIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(askIDContextKey{}).(string)
	return strings.TrimSpace(id)
}
