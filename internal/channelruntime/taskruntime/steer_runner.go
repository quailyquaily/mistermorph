package taskruntime

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/jobconfig"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/memorytools"
	"github.com/quailyquaily/mistermorph/internal/outputfmt"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// A steer run is the short run that replies to a message sent while a task runs. It is one piece
// of code for the Console and every channel: Runtime.Run binds a steerRunner to the run's steer
// source, and the runtimes' SteerResponders ask it (runtimecontrol.SteerRunner).
const (
	// SteerRunMaxSteps and SteerRunTimeout bound a steer run; the responder's own timeout bounds
	// it too.
	SteerRunMaxSteps = 5
	SteerRunTimeout  = 45 * time.Second

	steerToolOutcomeMaxRunes = 240
)

// steerAllowedTools are the tools a steer run may call: tool_search, reads (the memory and journal
// lookups among them), memory_save and work_thread. Everything else, memory_forget included, is
// refused before it runs (steerToolRefusal), whatever the run's tool schemas, which stay those of
// the task so its cached prefix is reused.
var steerAllowedTools = map[string]bool{
	"tool_search":                 true,
	"read_file":                   true,
	"web_search":                  true,
	"url_fetch":                   true,
	ownertools.WorkspaceListName:  true,
	ownertools.TopicSearchName:    true,
	ownertools.TopicReadName:      true,
	jobconfig.ListToolName:        true,
	jobconfig.LegacyListToolName:  true,
	"contacts_list":               true,
	"list_model_profiles":         true,
	memorytools.SaveName:          true,
	memorytools.SearchName:        true,
	memorytools.JournalSearchName: true,
	memorytools.JournalReadName:   true,
	ownertools.WorkThreadName:     true,
}

// steerToolRefusal says why a steer run may not make the call; "" for a call it may make.
func steerToolRefusal(tc agent.ToolCall, pluginTools map[string]bool) (why string, refused bool) {
	name := strings.ToLower(strings.TrimSpace(tc.Name))
	// A plugin's MCP tool that its manifest names for steer runs (steer_tools).
	if pluginTools[name] {
		return "", false
	}
	if !steerAllowedTools[name] {
		return "", true
	}
	if name != "url_fetch" {
		return "", false
	}
	// url_fetch reads only: GET or HEAD, with nothing sent and nothing saved. These are the calls
	// the tool itself runs as a bodiless read (tools/builtin/url_fetch.go): it takes a null or ""
	// method as GET, and a null or "" body on GET and HEAD as no body.
	method := "GET"
	if raw, ok := tc.Params["method"]; ok && raw != nil {
		text, isText := raw.(string)
		if !isText {
			return "only GET and HEAD requests are allowed", true
		}
		if text = strings.ToUpper(strings.TrimSpace(text)); text != "" {
			method = text
		}
	}
	if method != "GET" && method != "HEAD" {
		return "only GET and HEAD requests are allowed, not " + method, true
	}
	if body, ok := tc.Params["body"]; ok && body != nil && body != "" {
		return "a request body is not allowed", true
	}
	if path, ok := tc.Params["download_path"]; ok && path != nil {
		if text, isText := path.(string); !isText || strings.TrimSpace(text) != "" {
			return "saving the response to a file is not allowed", true
		}
	}
	return "", false
}

// steerRunState is what one steer run's tool hook notes.
type steerRunState struct {
	blocked atomic.Bool
}

type steerRunStateKey struct{}

// steerToolHooks is the steer run's default-deny PreToolUse hook. It checks a call twice: before
// any other hook and before the guard, so a refused call reaches neither a plugin nor a tool; and
// again after every hook (Confine), on the input the call will really run with, so a plugin's
// updatedInput cannot turn a call that was let through into one a steer run may not make.
func steerToolHooks(workThread bool, pluginTools map[string]bool) agent.ToolHooks {
	check := func(ctx context.Context, tc agent.ToolCall) string {
		why, refused := steerToolRefusal(tc, pluginTools)
		if !refused && !workThread && strings.EqualFold(strings.TrimSpace(tc.Name), ownertools.WorkThreadName) {
			why, refused = "a work thread cannot start another work thread", true
		}
		if !refused {
			return ""
		}
		if state, ok := ctx.Value(steerRunStateKey{}).(*steerRunState); ok && state != nil {
			state.blocked.Store(true)
		}
		return runtimecontrol.SteerBlockedToolObservation(tc.Name, workThread, why)
	}
	return agent.ToolHooks{Before: check, Confine: check}
}

// steerRunnerBinder is the steer source a run can bind its steer runner to
// (runtimecontrol.SteerQueue).
type steerRunnerBinder interface {
	BindSteerRunner(runner runtimecontrol.SteerRunner) (unbind func())
}

// steerRunner writes the replies to messages steered into one run of Runtime.Run, as steer runs on
// that run's cached prefix. Its life is the run's: it serves from the moment the run's first
// request is laid out (bind) until the run returns (close). close cancels the steer runs still
// going and waits for them, so nothing of the run (its clients, its tools) is used after it; a
// call that comes later, from a responder that still holds the runner, gets
// runtimecontrol.ErrSteerRunnerClosed and falls back to the plain reply.
type steerRunner struct {
	logger *slog.Logger
	// ctx is the run's context: a steer run has its values (workspace, topic, audience), and
	// ends with it.
	ctx       context.Context
	meta      map[string]any
	newEngine func() *agent.Engine
	has       runtimecontrol.SteerRunTools
	// notes are the run's own notes after mister_morph_meta (RunRequest.AfterHistoryNotes: the
	// topic's workspace, role and the like). A steer run reads them ahead of its own.
	notes []string
	// plugins are the run's plugins, nil without any: their UserPromptSubmit hooks hear a steered
	// message too. allowed are the plugin MCP tools a steer run may call.
	pluginRun *plugins.Run
	allowed   map[string]bool

	engineOnce sync.Once
	engine     *agent.Engine

	mu     sync.Mutex
	prefix *agent.RunPrefix
	unbind func()
	closed bool
	// steers are the messages replied to so far, for the plugins' TurnEnd hooks.
	steers []plugins.Steer
	nextID int
	cancel map[int]context.CancelFunc
	runs   sync.WaitGroup
}

// bind starts serving: prefix is what the run's first request sends before mister_morph_meta. A
// later call (the first request sent again after a compaction) replaces the prefix.
func (s *steerRunner) bind(binder steerRunnerBinder, prefix agent.RunPrefix) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	first := s.prefix == nil
	s.prefix = &prefix
	if first {
		s.unbind = binder.BindSteerRunner(s)
	}
}

func (s *steerRunner) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	unbind := s.unbind
	s.unbind = nil
	for _, cancel := range s.cancel {
		cancel()
	}
	s.mu.Unlock()
	if unbind != nil {
		unbind()
	}
	s.runs.Wait()
}

// replied are the messages the runner replied to, in the order the replies came.
func (s *steerRunner) replied() []plugins.Steer {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]plugins.Steer(nil), s.steers...)
}

func (s *steerRunner) RunSteer(ctx context.Context, req runtimecontrol.SteerReplyRequest) (runtimecontrol.SteerRunResult, error) {
	s.mu.Lock()
	if s.closed || s.prefix == nil {
		s.mu.Unlock()
		return runtimecontrol.SteerRunResult{}, runtimecontrol.ErrSteerRunnerClosed
	}
	prefix := *s.prefix
	// The run's values without its end: the steer run ends as canceled, not as a task past its
	// deadline that is asked to conclude.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(s.ctx))
	id := s.nextID
	s.nextID++
	if s.cancel == nil {
		s.cancel = map[int]context.CancelFunc{}
	}
	s.cancel[id] = cancel
	s.runs.Add(1)
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.cancel, id)
		s.mu.Unlock()
		s.runs.Done()
	}()
	defer context.AfterFunc(s.ctx, cancel)()
	defer context.AfterFunc(ctx, cancel)()
	defer time.AfterFunc(SteerRunTimeout, cancel).Stop()

	state := &steerRunState{}
	runCtx = context.WithValue(runCtx, steerRunStateKey{}, state)
	input := strings.TrimSpace(req.Input)
	// A folder the steered message names is one the user named, for a thread started from it.
	runCtx = ownertools.WithSteeredText(runCtx, input)
	// The reply's usage counts with the task it replies about.
	if llmstats.RunIDFromContext(runCtx) == "" {
		if taskID := strings.TrimSpace(req.TaskID); taskID != "" {
			runCtx = llmstats.WithRunID(runCtx, taskID)
		}
	}
	// The task's trace and progress are the task's: the steer run reports to neither.
	runCtx = agent.WithEventSinkContext(runCtx, agent.EventSinkFunc(func(context.Context, agent.Event) {}))
	runCtx = llmutil.WithRetryNotification(runCtx, func(context.Context, llmutil.RetryEvent) {})

	s.engineOnce.Do(func() { s.engine = s.newEngine() })
	meta := cloneMeta(s.meta)
	if meta == nil {
		meta = map[string]any{}
	}
	meta["steer_reply"] = true
	notes := append(append([]string(nil), s.notes...), runtimecontrol.SteerRunNotes(req, s.has)...)
	if s.pluginRun != nil {
		notes = append(notes, s.pluginRun.SteerPromptContext(runCtx, input)...)
	}
	final, agentCtx, err := s.engine.RunSidecar(runCtx, input, agent.RunOptions{
		Prefix:            &prefix,
		Meta:              meta,
		AfterHistoryNotes: notes,
		CurrentMessage:    &llm.Message{Role: "user", Content: input},
		NoApprovals:       true,
	})
	result := runtimecontrol.SteerRunResult{Tools: steerToolUses(agentCtx, s.allowed), Blocked: state.blocked.Load()}
	for _, use := range result.Tools {
		result.Blocked = result.Blocked || use.Blocked
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		} else if runCtx.Err() != nil {
			err = fmt.Errorf("the steer reply took too long or its task ended: %w", context.DeadlineExceeded)
		}
		return result, err
	}
	result.Text = outputfmt.FormatFinalOutput(final)
	s.mu.Lock()
	s.steers = append(s.steers, plugins.Steer{Prompt: input, Reply: result.Text})
	s.mu.Unlock()
	if s.logger != nil {
		s.logger.Info("steer_run_done", "task_id", req.TaskID, "tools", len(result.Tools), "blocked", result.Blocked)
	}
	return result, nil
}

// steerToolUses are the tool calls of a steer run, as the running task is told of them.
func steerToolUses(runCtx *agent.Context, pluginTools map[string]bool) []runtimecontrol.SteerToolUse {
	if runCtx == nil {
		return nil
	}
	var out []runtimecontrol.SteerToolUse
	for _, step := range runCtx.Steps {
		name := strings.TrimSpace(step.Action)
		if name == "" {
			continue
		}
		use := runtimecontrol.SteerToolUse{Name: name}
		observation := oneLine(step.Observation, steerToolOutcomeMaxRunes)
		switch {
		case step.Error == nil:
			use.Outcome = "done"
			if observation != "" {
				use.Outcome = "done: " + observation
			}
		case steerStepRefused(step, pluginTools):
			use.Blocked = true
		default:
			use.Outcome = "failed"
			if observation != "" {
				use.Outcome = "failed: " + observation
			}
		}
		out = append(out, use)
	}
	return out
}

// steerStepRefused tells a call that was not let through (the steer hook, a plugin hook, the
// guard, an approval nobody can give, or work_thread inside a work thread) from one that ran and failed.
func steerStepRefused(step agent.Step, pluginTools map[string]bool) bool {
	if _, refused := steerToolRefusal(agent.ToolCall{Name: step.Action, Params: step.ActionInput}, pluginTools); refused {
		return true
	}
	if strings.Contains(step.Observation, "cannot run inside a steer reply") {
		return true
	}
	if step.Error == nil {
		return false
	}
	msg := step.Error.Error()
	return strings.Contains(msg, "blocked by guard") || strings.Contains(msg, "refused by")
}

func oneLine(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if limit > 0 && len(runes) > limit {
		return strings.TrimSpace(string(runes[:limit])) + "…"
	}
	return text
}

// steerRunToolsOf says which of the tools a steer run may call the run has: those of its registry,
// and the engine's own tool_search and list_model_profiles when the run's engine registers them.
func steerRunToolsOf(reg *tools.Registry, toolSearch bool, modelProfiles bool, memoriesReadOnly bool) runtimecontrol.SteerRunTools {
	var has runtimecontrol.SteerRunTools
	if reg == nil {
		return has
	}
	for name := range steerAllowedTools {
		if name == "tool_search" || name == "list_model_profiles" {
			continue
		}
		if _, ok := reg.Get(name); !ok {
			continue
		}
		if name == memorytools.SaveName {
			if memoriesReadOnly {
				continue
			}
			has.MemorySave = true
		}
		if name == ownertools.WorkThreadName {
			if !hasWorkThreadTool(reg) {
				continue
			}
			has.WorkThread = true
		}
		has.Allowed = append(has.Allowed, name)
	}
	if toolSearch {
		has.Allowed = append(has.Allowed, "tool_search")
	}
	if modelProfiles {
		has.Allowed = append(has.Allowed, "list_model_profiles")
	}
	sort.Strings(has.Allowed)
	return has
}
