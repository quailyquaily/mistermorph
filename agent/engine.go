package agent

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/platformutil"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
	"github.com/quailyquaily/mistermorph/internal/runtimeclock"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type Hook func(ctx context.Context, step int, agentCtx *Context, messages *[]llm.Message) error

type Option func(*Engine)

func WithHook(h Hook) Option {
	return func(e *Engine) {
		if h != nil {
			e.hooks = append(e.hooks, h)
		}
	}
}

func WithLogger(l *slog.Logger) Option {
	return func(e *Engine) {
		if l != nil {
			e.log = l
		}
	}
}

func WithSystemPromptCacheControl(ctrl *llm.CacheControl) Option {
	return func(e *Engine) {
		if ctrl == nil {
			return
		}
		cloned := *ctrl
		e.systemPromptCacheControl = &cloned
	}
}

// RunContext returns notes for one run, such as the memories its audience may hear, chosen from
// what the run is about. Each non-empty string becomes a user message of its own.
type RunContext func(ctx context.Context, in RunInput) []string

// RunInput is what a run starts from: the task, the current message when the caller gives one, and
// the history before it. For a run on another run's prefix (RunOptions.Prefix) the history is the
// one that prefix carries.
type RunInput struct {
	Task    string
	Current *llm.Message
	History []llm.Message
}

// WithRunContext adds notes to every fresh run: the engine calls fn when a run starts (a resumed
// run keeps the notes it started with) and puts them right after the runtime metadata, before the
// current message. There they change without moving the cached prefix of system prompt and history,
// as they would in the system prompt. Like the metadata, they are kept through context compaction.
func WithRunContext(fn RunContext) Option {
	return func(e *Engine) {
		if fn != nil {
			e.runContext = append(e.runContext, fn)
		}
	}
}

// WithPromptBuilder replaces the default system prompt builder.
// This hook is intended for tests in this repository.
func WithPromptBuilder(fn func(*tools.Registry, string) string) Option {
	return func(e *Engine) {
		if fn != nil {
			e.promptBuilder = fn
		}
	}
}

func WithParamsBuilder(fn func(RunOptions) map[string]any) Option {
	return func(e *Engine) {
		if fn != nil {
			e.paramsBuilder = fn
		}
	}
}

func WithOnToolStart(fn func(*Context, string)) Option {
	return func(e *Engine) {
		if fn != nil {
			e.onToolStart = fn
		}
	}
}

func WithOnToolSuccess(fn func(*Context, string)) Option {
	return func(e *Engine) {
		if fn != nil {
			e.onToolSuccess = fn
		}
	}
}

func WithOnToolCallStart(fn func(*Context, ToolCall)) Option {
	return func(e *Engine) {
		if fn != nil {
			e.onToolCallStart = fn
		}
	}
}

func WithOnToolCallDone(fn func(*Context, ToolCall, string, error)) Option {
	return func(e *Engine) {
		if fn != nil {
			e.onToolCallDone = fn
		}
	}
}

// ToolHooks run around every tool call of a run, and around those of the subagents it starts
// (SubtaskDepthFromContext tells a hook which it is in).
type ToolHooks struct {
	// Before runs before a call. A non-empty result refuses the call: the tool is not run and the
	// model gets the text as the call's result.
	Before func(ctx context.Context, tc ToolCall) string
	// Confine, when set, runs after the Before and BeforeInput of every hook, on the call as it
	// will run: with the input those hooks left it. A non-empty result refuses the call like
	// Before's. It is for a limit that must hold whatever another hook makes of the input.
	Confine func(ctx context.Context, tc ToolCall) string
	// BeforeInput, when set, runs instead of Before and may refuse the call or replace its input
	// parameters using mapper to project and canonicalize tool-supported hook aliases.
	BeforeInput func(ctx context.Context, tc ToolCall, mapper ToolInputMapper) ToolHookBeforeResult
	// After runs after a call, also a failed one. A non-empty result is added to what the model
	// reads as the call's result.
	After func(ctx context.Context, tc ToolCall, observation string, err error) string
	// AfterInput, when set, runs instead of After with mapper to project tool-supported hook aliases.
	AfterInput func(ctx context.Context, tc ToolCall, mapper ToolInputMapper, observation string, err error) string
}

// WithToolHooks adds hooks around the run's tool calls.
func WithToolHooks(h ToolHooks) Option {
	return func(e *Engine) { e.toolHooks = append(e.toolHooks, h) }
}

type inheritedToolHooksKey struct{}

// withInheritedToolHooks gives the tool calls made under ctx the hooks of the run that made ctx:
// a tool that starts a subagent passes its context on, and the subagent's engine reads them.
func withInheritedToolHooks(ctx context.Context, hooks []ToolHooks) context.Context {
	return context.WithValue(ctx, inheritedToolHooksKey{}, hooks)
}

func inheritedToolHooks(ctx context.Context) []ToolHooks {
	if SubtaskDepthFromContext(ctx) == 0 {
		return nil
	}
	hooks, _ := ctx.Value(inheritedToolHooksKey{}).([]ToolHooks)
	return hooks
}

// StopHook runs when a run is about to end with its final answer. A non-empty result keeps the
// run going: the model gets it as a message and answers again. active is true once a stop hook
// has kept this run going.
type StopHook func(ctx context.Context, finalText string, active bool) string

// WithStopHook adds a stop hook. A run is kept going by stop hooks at most maxStopHookContinues
// times.
func WithStopHook(h StopHook) Option {
	return func(e *Engine) {
		if h != nil {
			e.stopHooks = append(e.stopHooks, h)
		}
	}
}

// WithSubagentHooks registers start and end lifecycle hooks for in-process sub-agents (spawn),
// inherited across nested sub-agent spawns.
func WithSubagentHooks(h SubagentHooks) Option {
	return func(e *Engine) {
		if h.OnStart != nil || h.OnEnd != nil {
			e.subagentHooks = append(e.subagentHooks, h)
		}
	}
}

// WithDisabledTools hides the named canonical tools from the engine's active registry, system
// prompt, tool schemas, tool_search, and sub-agent tool lookup without affecting security guards or
// PreToolUse hooks.
func WithDisabledTools(names []string) Option {
	return func(e *Engine) {
		for _, raw := range names {
			name := strings.TrimSpace(raw)
			if name == "" {
				continue
			}
			if e.disabledTools == nil {
				e.disabledTools = make(map[string]bool)
			}
			e.disabledTools[name] = true
		}
	}
}

// WithToolEnv adds variables to the environment of the commands the run's shell tools start.
func WithToolEnv(env map[string]string) Option {
	return func(e *Engine) {
		for k, v := range env {
			if e.toolEnv == nil {
				e.toolEnv = map[string]string{}
			}
			e.toolEnv[k] = v
		}
	}
}

func WithPlanStepUpdate(fn func(*Context, PlanStepUpdate)) Option {
	return func(e *Engine) {
		if fn != nil {
			e.onPlanStepUpdate = fn
		}
	}
}

// WithInsights lets the run send the user up to max messages before its final answer: the text a
// model writes with its tool calls when the run has no plan. Each is recorded on Context.Insights and
// emitted as an EventKindInsight event; delivering it is up to the event sink.
func WithInsights(max int) Option {
	return func(e *Engine) {
		if max > 0 {
			e.insightMax = max
		}
	}
}

func WithFallbackFinal(fn func() *Final) Option {
	return func(e *Engine) {
		if fn != nil {
			e.fallbackFinal = fn
		}
	}
}

// SubtaskProfile is what a subtask runs on when spawn selects a model profile.
type SubtaskProfile struct {
	Client                   llm.Client
	Model                    string
	SystemPromptCacheControl *llm.CacheControl
	// Close, when set, is called after the subtask ends.
	Close func()
}

// SubtaskProfileResolver resolves a model profile by name for a subtask the engine runs itself.
// It returns an error for a profile that does not exist or cannot run a subtask.
type SubtaskProfileResolver func(ctx context.Context, profile string) (SubtaskProfile, error)

// WithSubtaskProfileResolver lets spawn's model_profile work when the engine runs subtasks itself.
// Without it, a subtask that selects a profile fails. It is not used with WithSubtaskRunner.
func WithSubtaskProfileResolver(fn SubtaskProfileResolver) Option {
	return func(e *Engine) {
		if fn != nil {
			e.subtaskProfileResolver = fn
		}
	}
}

// WithModelProfiles registers list_model_profiles next to spawn or work_thread, listing the
// profiles a subtask or work thread can select. Leave it out when there is nothing to choose
// between.
func WithModelProfiles(fn ModelProfileLister) Option {
	return func(e *Engine) {
		if fn != nil {
			e.modelProfiles = fn
		}
	}
}

func WithSubtaskRunner(runner SubtaskRunner) Option {
	return func(e *Engine) {
		if runner != nil {
			e.subtaskRunner = runner
		}
	}
}

func WithEngineToolsConfig(cfg EngineToolsConfig) Option {
	return func(e *Engine) {
		e.engineToolsConfig = cfg
	}
}

// WithCoderSessions runs the coder tool's tasks (Codex, Claude Code, Antigravity, Grok Build) in
// runtime-owned sessions. Without it the coder tool reports that sessions are unavailable.
func WithCoderSessions(run func(context.Context, CoderRequest) (string, error)) Option {
	return func(e *Engine) { e.coderSessions = run }
}

type Config struct {
	MaxSteps          int
	MaxTokenBudget    int
	ParseRetries      int
	ToolRepeatLimit   int
	DefaultModel      string
	ToolCallTimeout   time.Duration
	ContextCompaction ContextCompactionConfig
}

type Engine struct {
	client   llm.Client
	registry *tools.Registry
	config   Config
	spec     PromptSpec
	hooks    []Hook
	log      *slog.Logger
	logOpts  LogOptions

	engineToolsConfig EngineToolsConfig
	coderSessions     func(context.Context, CoderRequest) (string, error)

	systemPromptCacheControl *llm.CacheControl
	// runContext adds notes to each fresh run, after the metadata (WithRunContext).
	runContext []RunContext

	promptBuilder    func(registry *tools.Registry, task string) string
	paramsBuilder    func(opts RunOptions) map[string]any
	onToolStart      func(ctx *Context, toolName string)
	onToolSuccess    func(ctx *Context, toolName string)
	onToolCallStart  func(ctx *Context, tc ToolCall)
	onToolCallDone   func(ctx *Context, tc ToolCall, observation string, err error)
	onPlanStepUpdate func(ctx *Context, update PlanStepUpdate)
	fallbackFinal    func() *Final
	insightMax       int
	toolHooks        []ToolHooks
	stopHooks        []StopHook
	subagentHooks    []SubagentHooks
	disabledTools    map[string]bool
	toolEnv          map[string]string

	subtaskRunner          SubtaskRunner
	subtaskProfileResolver SubtaskProfileResolver
	modelProfiles          ModelProfileLister

	guard *guard.Guard

	// toolSearch, when set, hides the tools it marks until the model finds them with tool_search.
	toolSearch *ToolSearchOptions
	codeMode   *CodeModeOptions
}

func New(client llm.Client, registry *tools.Registry, cfg Config, spec PromptSpec, opts ...Option) *Engine {
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = DefaultMaxSteps
	}
	if cfg.ParseRetries < 0 {
		cfg.ParseRetries = 0
	}
	if cfg.ToolRepeatLimit <= 0 {
		cfg.ToolRepeatLimit = DefaultToolRepeatLimit
	}
	if spec.Identity == "" {
		spec = DefaultPromptSpec()
	}
	e := &Engine{
		client:            client,
		registry:          registry.Clone(),
		config:            cfg,
		spec:              spec,
		log:               slog.Default(),
		logOpts:           DefaultLogOptions(),
		engineToolsConfig: DefaultEngineToolsConfig(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(e)
		}
	}
	if len(e.disabledTools) > 0 {
		for name := range e.disabledTools {
			e.registry.Remove(name)
		}
		if e.disabledTools[codeModeToolName] {
			e.codeMode = nil
		}
		if e.disabledTools[spawnToolName] || e.disabledTools[coderToolName] {
			var clonedTriggers map[string]bool
			if len(e.engineToolsConfig.ToolTriggers) > 0 {
				clonedTriggers = make(map[string]bool, len(e.engineToolsConfig.ToolTriggers))
				for k, v := range e.engineToolsConfig.ToolTriggers {
					clonedTriggers[k] = v
				}
			}
			if e.disabledTools[spawnToolName] {
				e.engineToolsConfig.SpawnEnabled = false
				delete(clonedTriggers, spawnToolName)
			}
			if e.disabledTools[coderToolName] {
				e.engineToolsConfig.CoderEnabled = false
				delete(clonedTriggers, coderToolName)
			}
			e.engineToolsConfig.ToolTriggers = clonedTriggers
		}
	}
	if e.subtaskRunner == nil {
		e.subtaskRunner = &localSubtaskRunner{engine: e}
	}
	if e.toolSearch != nil && !e.isToolDisabled(toolSearchToolName) {
		if err := e.registry.Register(&toolSearchTool{engine: e}); err != nil {
			// The runtime refuses a registry with its own tool_search before getting here.
			e.log.Warn("tool_search_disabled", "error", err.Error())
			e.toolSearch = nil
		} else {
			e.spec.Blocks = append(e.spec.Blocks, PromptBlock{Content: toolSearchPrompt(e.toolSearch.Catalog)})
		}
	}
	if e.codeMode != nil {
		if err := e.registry.Register(&codeModeTool{engine: e}); err != nil {
			// The runtime refuses a registry with its own codemode before getting here.
			e.log.Warn("codemode_disabled", "error", err.Error())
			e.codeMode = nil
		} else {
			e.spec.Blocks = append(e.spec.Blocks, PromptBlock{Content: codeModePromptBlock})
		}
	}
	modelProfiles := e.modelProfiles
	if e.isToolDisabled("list_model_profiles") {
		modelProfiles = nil
	}
	blocks := registerEngineTools(
		e.registry,
		e.engineToolsConfig,
		spawnToolDeps{
			LookupTool: e.lookupSubtaskTool,
			Runner:     e.subtaskRunner,
		},
		coderToolDeps{
			Runner:           e.subtaskRunner,
			RunSessions:      e.coderSessions,
			LookupTool:       e.registry.Get,
			Usage:            coderusage.Default,
			ReadAgyQuota:     readAgyQuota,
			ReadCopilotQuota: readCopilotQuota,
			ReadMuseQuota:    readMuseQuota,
		},
		modelProfiles,
	)
	for name := range e.disabledTools {
		e.registry.Remove(name)
	}
	e.spec.Blocks = append(e.spec.Blocks, blocks...)
	return e
}

func (e *Engine) isToolDisabled(name string) bool {
	if e == nil || len(e.disabledTools) == 0 {
		return false
	}
	return e.disabledTools[strings.TrimSpace(name)]
}

func (e *Engine) effectiveSubagentHooks(ctx context.Context) []SubagentHooks {
	var inherited []SubagentHooks
	if SubtaskDepthFromContext(ctx) > 0 {
		inherited, _ = inheritedSubagentHooks(ctx)
	}
	if len(inherited) == 0 && len(e.subagentHooks) == 0 {
		return nil
	}
	out := make([]SubagentHooks, 0, len(inherited)+len(e.subagentHooks))
	out = append(out, inherited...)
	out = append(out, e.subagentHooks...)
	return out
}

func (e *Engine) Run(ctx context.Context, task string, opts RunOptions) (*Final, *Context, error) {
	// The outermost run stops what its commands and coders left running when it ends.
	ctx, procs := proctrack.Default.Begin(ctx)
	final, agentCtx, err := e.run(ctx, task, opts)
	procs.End(isPending(final))
	return final, agentCtx, err
}

// RunSidecar runs task beside a run in progress, for that run's task: it shares the task's run id
// (llmstats) and keeps no processes of its own, so its end sweeps none of the task's.
func (e *Engine) RunSidecar(ctx context.Context, task string, opts RunOptions) (*Final, *Context, error) {
	return e.run(ctx, task, opts)
}

func (e *Engine) run(ctx context.Context, task string, opts RunOptions) (*Final, *Context, error) {
	if prefix := opts.Prefix; prefix != nil {
		opts.Model, opts.Scene, opts.SessionID = prefix.Model, prefix.Scene, prefix.SessionID
		opts.ReasoningDetails = prefix.ReasoningDetails
		opts.History, opts.HistoryBoundaries = nil, nil
		opts.ContextCheckpointStore = nil
		opts.DisableContextCompaction = true
		if opts.ContextWindowTokens <= 0 {
			opts.ContextWindowTokens = prefix.ContextWindowTokens
		}
	}
	ctx = withWorkerScopeRoles(ctx, e.engineToolsConfig.WorkerNameSet, e.engineToolsConfig.workerRoles())
	ctx = withTaskAgentMaxConcurrency(ctx, e.engineToolsConfig.AgentMaxConcurrency)
	agentCtx := NewContext(task, e.config.MaxSteps)
	if err := e.config.ContextCompaction.Validate(); err != nil {
		return nil, agentCtx, err
	}

	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = strings.TrimSpace(e.config.DefaultModel)
	}
	contextWindowTokens := opts.ContextWindowTokens
	if contextWindowTokens <= 0 {
		if entry, ok := llm.ResolveModelContextWindow(model); ok {
			contextWindowTokens = entry.ContextWindowTokens
		}
	}

	runID := llmstats.RunIDFromContext(ctx)
	if runID == "" {
		runID = newRunID()
	}
	agentCtx.RunID = runID
	ctx = llmstats.WithRunID(ctx, runID)
	proctrack.Attach(ctx, runID)
	log := e.log.With("run_id", runID, "model", model)
	toolLog := e.log.With("run_id", runID)
	log.Info("run_start", "task_len", len(task))
	if opts.SteerSource != nil {
		defer opts.SteerSource.Close()
	}

	var visibleNames []string
	if e.toolSearch != nil {
		visibleNames = e.toolSearch.Visible
	}
	search := e.startToolSearch(ctx, visibleNames, nil)
	if search != nil {
		search.borrowed = opts.Prefix != nil
	}
	promptRegistry := e.visibleRegistry(search)
	var systemPrompt string
	if opts.Prefix != nil {
		// The prefix carries the system prompt.
	} else if e.promptBuilder != nil {
		systemPrompt = e.promptBuilder(promptRegistry, task)
	} else {
		systemPrompt = BuildSystemPrompt(promptRegistry, e.spec)
	}

	systemMessage := llm.Message{Role: "system", Content: systemPrompt}
	if e.systemPromptCacheControl != nil && strings.TrimSpace(systemPrompt) != "" {
		ctrl := *e.systemPromptCacheControl
		systemMessage.Parts = []llm.Part{{
			Type:         llm.PartTypeText,
			Text:         systemPrompt,
			CacheControl: &ctrl,
		}}
	}

	messages := []llm.Message{systemMessage}

	fixedMessageCount := len(messages)
	checkpointStore := opts.ContextCheckpointStore
	if checkpointStore == nil {
		checkpointStore = newRunLocalCheckpointStore()
	}
	loadedCheckpoint, hasCheckpoint, err := checkpointStore.Load(ctx)
	if err != nil {
		return nil, agentCtx, fmt.Errorf("load context checkpoint: %w", err)
	}
	messageBoundaries := make(map[int]string)
	// contextHistory is the history the run's context notes are found with (RunInput.History).
	contextHistory := opts.History
	if opts.Prefix != nil {
		// Another run's prefix, as that run sent it: its system prompt, checkpoint and history.
		messages = append([]llm.Message(nil), opts.Prefix.Messages...)
		fixedMessageCount = max(0, min(opts.Prefix.fixedMessageCount, len(messages)))
		hasCheckpoint = opts.Prefix.hasCheckpoint
		contextHistory = prefixHistory(messages, fixedMessageCount, hasCheckpoint)
	} else if hasCheckpoint {
		messages, err = insertLoadedCheckpoint(messages, fixedMessageCount, loadedCheckpoint)
		if err != nil {
			return nil, agentCtx, fmt.Errorf("load context checkpoint: %w", err)
		}
		if boundary := strings.TrimSpace(loadedCheckpoint.CoveredThrough); boundary != "" {
			messageBoundaries[fixedMessageCount] = boundary
		}
	}

	historyForPrompt := opts.History
	if opts.Prefix == nil && hasCheckpoint {
		historyForPrompt = reapplyCheckpointClearedToolOutputs(opts.History, opts.HistoryBoundaries, loadedCheckpoint)
	}
	for historyIndex, m := range historyForPrompt {
		if strings.TrimSpace(strings.ToLower(m.Role)) == "system" {
			continue
		}
		if strings.TrimSpace(m.Content) == "" && len(m.Parts) == 0 && len(m.ToolCalls) == 0 {
			continue
		}
		messageIndex := len(messages)
		messages = append(messages, m)
		if historyIndex < len(opts.HistoryBoundaries) {
			if boundary := strings.TrimSpace(opts.HistoryBoundaries[historyIndex]); boundary != "" {
				messageBoundaries[messageIndex] = boundary
			}
		}
	}

	var metaMessageIndex *int
	contextMessageCount := 0
	injectedMeta := runtimeclock.WithRuntimeClockMeta(opts.Meta, time.Now())
	if modelName := llm.ShortModelName(model); modelName != "" {
		injectedMeta["model"] = modelName
	}
	injectedMeta["run_id"] = runID
	if _, ok := injectedMeta["host_os"]; !ok {
		injectedMeta["host_os"] = platformutil.Current()
	}
	if metaMsg, ok := buildInjectedMetaMessage(injectedMeta); ok {
		trigger := ""
		if v, ok := injectedMeta["trigger"].(string); ok {
			trigger = strings.TrimSpace(v)
		}
		index := len(messages)
		metaMessageIndex = &index
		messages = append(messages, llm.Message{Role: "user", Content: metaMsg})
		input := RunInput{Task: task, Current: opts.CurrentMessage, History: contextHistory}
		for _, fn := range e.runContext {
			for _, note := range fn(ctx, input) {
				if strings.TrimSpace(note) == "" {
					continue
				}
				messages = append(messages, llm.Message{Role: "user", Content: note})
				contextMessageCount++
			}
		}
		for _, note := range opts.AfterHistoryNotes {
			if strings.TrimSpace(note) == "" {
				continue
			}
			messages = append(messages, llm.Message{Role: "user", Content: note})
			contextMessageCount++
		}
		log.Debug(
			"run_meta_injected",
			"meta_bytes", len(metaMsg),
			"meta_keys", sortedMapKeys(injectedMeta),
			"meta_trigger", trigger,
			"meta_payload", metaMsg,
		)
	}

	if opts.CurrentMessage != nil {
		current := *opts.CurrentMessage
		current.Role = "user"
		if strings.TrimSpace(current.Content) != "" || len(current.Parts) > 0 {
			messageIndex := len(messages)
			messages = append(messages, current)
			if boundary := strings.TrimSpace(opts.CurrentMessageBoundary); boundary != "" {
				messageBoundaries[messageIndex] = boundary
			}
		}
	} else if !opts.SkipTaskMessage {
		if strings.TrimSpace(task) != "" {
			messageIndex := len(messages)
			messages = append(messages, llm.Message{Role: "user", Content: task})
			if boundary := strings.TrimSpace(opts.CurrentMessageBoundary); boundary != "" {
				messageBoundaries[messageIndex] = boundary
			}
		}
	}

	requestedWrites := ExtractFileWritePaths(task)
	runTools := e.llmToolsForRun(search)
	if opts.Prefix != nil {
		// A run beside another writes no file the task names, and sends that run's tools.
		requestedWrites = nil
		runTools = append([]llm.Tool(nil), opts.Prefix.Tools...)
	}
	// A run on another run's prefix, and one that only compacts, hand out no prefix of their own.
	onPrefix := opts.OnPrefix
	if opts.Prefix != nil || opts.ContextCompactionOnly {
		onPrefix = nil
	}

	var extraParams map[string]any
	if e.paramsBuilder != nil {
		extraParams = e.paramsBuilder(opts)
	}

	loopState := &engineLoopState{
		sessionID:             strings.TrimSpace(opts.SessionID),
		runID:                 runID,
		model:                 model,
		scene:                 strings.TrimSpace(opts.Scene),
		log:                   log,
		toolLog:               toolLog,
		messages:              messages,
		agentCtx:              agentCtx,
		extraParams:           extraParams,
		tools:                 runTools,
		noApprovals:           opts.NoApprovals,
		onPrefix:              onPrefix,
		search:                search,
		planRequired:          false,
		requestedWrites:       requestedWrites,
		reasoningDetails:      opts.ReasoningDetails,
		onStream:              opts.OnStream,
		steerSource:           opts.SteerSource,
		nextStep:              0,
		fixedMessageCount:     fixedMessageCount,
		metaMessageIndex:      metaMessageIndex,
		contextMessageCount:   contextMessageCount,
		messageBoundaries:     messageBoundaries,
		checkpointStore:       checkpointStore,
		checkpoint:            loadedCheckpoint,
		hasCheckpoint:         hasCheckpoint,
		contextCompaction:     resolveContextCompactionConfig(e.config.ContextCompaction, opts.DisableContextCompaction),
		contextCompactionOnly: opts.ContextCompactionOnly,
		contextWindowTokens:   contextWindowTokens,
	}
	initLoopCompactionState(loopState, loadedCheckpoint, hasCheckpoint)
	if opts.ContextCompactionOnly {
		loopState.protectLastMessage()
	}
	return e.runLoop(ctx, loopState)
}

// prefixHistory is the history a prefix carries: its messages after the fixed ones, without the
// summary of compacted context, which sits right after them when the prefix has one.
func prefixHistory(messages []llm.Message, fixedMessageCount int, hasCheckpoint bool) []llm.Message {
	start := max(0, fixedMessageCount)
	if hasCheckpoint {
		start++
	}
	if start >= len(messages) {
		return nil
	}
	return append([]llm.Message(nil), messages[start:]...)
}

func sortedMapKeys(m map[string]any) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// lookupSubtaskTool finds a tool a subtask may be given. Tools hidden by tool search, codemode and
// tools bound to the parent run (tools.SubtaskExcluded) are never handed to subtasks.
func (e *Engine) lookupSubtaskTool(name string) (tools.Tool, bool) {
	tool, ok := e.registry.Get(name)
	if name == codeModeToolName || (ok && tools.IsSubtaskExcluded(tool)) {
		return nil, false
	}
	if !ok || e.toolSearch == nil {
		return tool, ok
	}
	if e.toolSearch.Hidden(tool) || name == toolSearchToolName {
		return nil, false
	}
	return tool, true
}
