package taskruntime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/imagesession"
	"github.com/quailyquaily/mistermorph/internal/jobrefs"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/memories"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/promptprofile"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

type ClientDecorator func(client llm.Client, route llmutil.ResolvedRoute) llm.Client

type BootstrapOptions struct {
	AgentConfig       agent.Config
	EngineToolsConfig *agent.EngineToolsConfig
	ClientDecorator   ClientDecorator
	// CoderSessions, when non-nil, is shared with the caller (e.g., integration.Runtime)
	// instead of owning a per-taskruntime session map. Close() does not close shared sessions.
	CoderSessions *codersessions.Sessions
}

type runtimeClientOwners struct {
	clients []*ownedRuntimeClient
}

type ownedRuntimeClient struct {
	base      llm.Client
	closeOnce sync.Once
	closeErr  error
}

func (c *ownedRuntimeClient) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	if c == nil || c.base == nil {
		return llm.Result{}, io.ErrClosedPipe
	}
	return c.base.Chat(ctx, req)
}

func (c *ownedRuntimeClient) Unwrap() llm.Client {
	if c == nil {
		return nil
	}
	return c.base
}

func (c *ownedRuntimeClient) Close() error {
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		if closer, ok := c.base.(io.Closer); ok {
			c.closeErr = closer.Close()
		}
	})
	return c.closeErr
}

func (c *ownedRuntimeClient) Evaluate(ctx context.Context, req llm.EvaluateRequest) (*llm.EvaluateResult, error) {
	if c == nil {
		return nil, io.ErrClosedPipe
	}
	return llm.Evaluate(ctx, c.base, req)
}

func (owners *runtimeClientOwners) own(client llm.Client) llm.Client {
	if owners == nil || client == nil {
		return client
	}
	for _, owned := range owners.clients {
		if sameRuntimeClient(owned, client) || sameRuntimeClient(owned.base, client) {
			return owned
		}
	}
	owned := &ownedRuntimeClient{base: client}
	owners.clients = append(owners.clients, owned)
	return owned
}

func (owners *runtimeClientOwners) resources() []any {
	if owners == nil || len(owners.clients) == 0 {
		return nil
	}
	resources := make([]any, 0, len(owners.clients))
	for _, client := range owners.clients {
		resources = append(resources, client)
	}
	return resources
}

type Runtime struct {
	// CoderSessions are the coding CLIs' sessions of this runtime, closed with it.
	CoderSessions         codersessions.Sessions
	sharedCoderSessions   *codersessions.Sessions
	commonDeps            depsutil.CommonDependencies
	bootstrapClientOwners *runtimeClientOwners
	closeOnce             sync.Once
	closeErr              error

	Logger            *slog.Logger
	LogOptions        agent.LogOptions
	AgentConfig       agent.Config
	EngineToolsConfig agent.EngineToolsConfig
	ClientDecorator   ClientDecorator

	BaseRegistry *tools.Registry
	SharedGuard  *guard.Guard

	BootstrapMainRoute    llmutil.ResolvedRoute
	BootstrapMainClient   llm.Client
	BootstrapMainModel    string
	BootstrapMainProvider string

	PlanRoute  llmutil.ResolvedRoute
	PlanClient llm.Client
	PlanModel  string

	ImageClient    llm.ImageClient
	ImageSession   *imagesession.Store
	imageRetention *toolsutil.ImageToolRetentionStore

	// JobRuns holds the run records of the scheduled jobs (each job's runs under its topic), where
	// a job reference reads the job's latest output. Nil: this runtime keeps none, and a reference
	// gives the job's definition with a note that no result is available.
	JobRuns taskdomain.TaskReader
}

type PromptAugmentFunc func(spec *agent.PromptSpec, reg *tools.Registry)

type RunRequest struct {
	// When the caller has already parsed a queued operation, its prompt is literal.
	Operation chatcommands.OperationKind
	// CoderConversation keeps the coder sessions for this Console conversation between runs.
	// Empty scopes them to the run.
	CoderConversation string
	// CoderCanAsk is set only by the local Console runtime, independently of question channels.
	CoderCanAsk bool
	// SessionID overrides the conversation scope used for provider caching.
	SessionID               string
	Task                    string
	Model                   string
	Route                   *llmutil.ResolvedRoute
	LLMProfile              string
	RoutePurpose            string
	ReasoningEffortOverride string
	Scene                   string
	StickySkills            []string
	History                 []llm.Message
	CurrentMessage          *llm.Message
	Meta                    map[string]any
	AfterHistoryNotes       []string
	Registry                *tools.Registry
	// AllowedTools, when non-empty, restricts the run's available tools (including runtime, MCP, and
	// engine tools such as spawn/coder) to only those matching this role allowlist.
	AllowedTools             []string
	ToolTriggers             map[string]bool
	DisableRuntimeTools      bool
	DisableTodoWorkflow      bool
	Hook                     agent.Hook
	PromptAugment            PromptAugmentFunc
	PlanStepUpdate           func(*agent.Context, agent.PlanStepUpdate)
	OnToolStart              func(*agent.Context, string)
	OnToolCallStart          func(*agent.Context, agent.ToolCall)
	OnToolCallDone           func(*agent.Context, agent.ToolCall, string, error)
	ReasoningDetails         bool
	OnStream                 llm.StreamHandler
	SteerSource              agent.SteerSource
	EngineToolsConfig        *agent.EngineToolsConfig
	ImageToolScope           string
	ImageToolRetention       toolsutil.ImageToolRetentionMode
	ContextCheckpointStore   agent.ContextCheckpointStore
	HistoryBoundaries        []string
	CurrentMessageBoundary   string
	DisableContextCompaction bool
	RuntimeToolsConfig       *toolsutil.RuntimeToolsRegisterConfig
	CreateImageClient        func() (llm.ImageClient, error)
	// LightweightDecided is set when a decision-route check already chose a text reply, so the
	// run's prompt leaves out the lightweight-reaction rules.
	LightweightDecided bool
	// ReferenceText is where $skill, $tool and $mcp_<name> references are read, when it differs
	// from Task: a channel that adds a quoted message to the task passes the user's own text here.
	ReferenceText string
	// ContactsSendOptIn keeps contacts_send out of the run unless the task names it
	// ($contacts_send) or ToolTriggers asks for it: tool search does not offer it. Channels set it
	// for group chats, whose registries leave contacts_send out, and for public social threads.
	ContactsSendOptIn bool
	// JobReferences, when set, are the task's job references ("[label](job:<id>)") as the caller
	// already resolved them (Runtime.ResolveJobReferences). Nil has the run resolve the references
	// of ReferenceText, or of Task, as it is prepared, before anything is asked of a model; a
	// reference that cannot be used fails the run there.
	JobReferences *jobrefs.Resolved
	// JobReferenceRequester, when set, is who asks for the referenced jobs instead of the
	// audience in the run's context.
	JobReferenceRequester *jobrefs.Requester
}

type RunResult struct {
	Final        *agent.Final
	Context      *agent.Context
	LoadedSkills []string
}

type boundSubtaskRunner struct {
	runtime *Runtime
	route   llmutil.ResolvedRoute
}

func (r boundSubtaskRunner) RunSubtask(ctx context.Context, req agent.SubtaskRequest) (*agent.SubtaskResult, error) {
	route := r.route
	return r.runtime.runSubtask(ctx, req, &route)
}

func (rt *Runtime) PrepareContextHistory(ctx context.Context, conversationKey string, history []chathistory.ChatHistoryItem, current chathistory.ChatHistoryItem) (contextcheckpoint.PreparedHistory, error) {
	if rt == nil {
		return contextcheckpoint.PreparedHistory{}, fmt.Errorf("task runtime is nil")
	}
	return contextcheckpoint.PrepareHistory(ctx, rt.contextCheckpointRoot(), conversationKey, history, current)
}

func (rt *Runtime) ResetContextHistory(ctx context.Context, conversationKey string) error {
	if rt == nil {
		return fmt.Errorf("task runtime is nil")
	}
	return contextcheckpoint.Reset(ctx, rt.contextCheckpointRoot(), conversationKey)
}

func (rt *Runtime) contextCheckpointRoot() string {
	root := strings.TrimSpace(rt.commonDeps.RuntimePaths.CheckpointRoot)
	if root == "" {
		root = strings.TrimSpace(rt.EngineToolsConfig.PathRoots.FileStateDir)
	}
	if root == "" {
		root = strings.TrimSpace(rt.commonDeps.RuntimeToolsConfig.Image.FileStateDir)
	}
	return root
}

// NewRunPreparer creates the shared task preparation core without opening an
// LLM client. It is intended for entry points whose prepared result owns every
// client created for one run.
func NewRunPreparer(d depsutil.CommonDependencies, opts BootstrapOptions) (*Runtime, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	logger, err := d.Logger()
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	logOpts := agent.LogOptions{}
	if d.LogOptions != nil {
		logOpts = d.LogOptions()
	}
	imageSession := imagesession.NewStore(d.RuntimeToolsConfig.Image.FileStateDir)
	var baseRegistry *tools.Registry
	if d.Registry != nil {
		baseRegistry = d.Registry()
	}
	if baseRegistry == nil {
		baseRegistry = tools.NewRegistry()
	}
	engineToolsConfig := agent.DefaultEngineToolsConfig()
	if opts.EngineToolsConfig != nil {
		engineToolsConfig = *opts.EngineToolsConfig
	}
	engineToolsConfig.PathRoots = pathroots.New(
		engineToolsConfig.PathRoots.WorkspaceDir,
		firstNonEmpty(engineToolsConfig.PathRoots.FileCacheDir, d.RuntimeToolsConfig.Image.FileCacheDir),
		firstNonEmpty(engineToolsConfig.PathRoots.FileStateDir, d.RuntimeToolsConfig.Image.FileStateDir),
	)
	var sharedGuard *guard.Guard
	if d.Guard != nil {
		sharedGuard, err = d.Guard(logger)
		if err != nil {
			var closeErr error
			if sharedGuard != nil {
				closeErr = sharedGuard.Close()
			}
			return nil, fmt.Errorf("initialize guard: %w", errors.Join(err, closeErr))
		}
	}
	rt := &Runtime{
		sharedCoderSessions:   opts.CoderSessions,
		commonDeps:            d,
		bootstrapClientOwners: &runtimeClientOwners{},
		Logger:                logger,
		LogOptions:            logOpts,
		AgentConfig:           opts.AgentConfig,
		EngineToolsConfig:     engineToolsConfig,
		ClientDecorator:       opts.ClientDecorator,
		BaseRegistry:          baseRegistry,
		SharedGuard:           sharedGuard,
		ImageSession:          imageSession,
		imageRetention:        toolsutil.NewImageToolRetentionStore(),
	}
	if opts.CoderSessions == nil {
		rt.CoderSessions.SetIdleSleepTimeout(engineToolsConfig.CoderIdleSleepTimeout)
	}
	return rt, nil
}

func Bootstrap(d depsutil.CommonDependencies, opts BootstrapOptions) (*Runtime, error) {
	rt, err := NewRunPreparer(d, opts)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Runtime, error) {
		return nil, errors.Join(err, rt.Close())
	}
	mainRoute, err := d.ResolveLLMRoute(llmutil.RoutePurposeMainLoop)
	if err != nil {
		return fail(err)
	}
	bootstrapClientOwners := rt.bootstrapClientOwners
	mainClient, err := d.CreateLLMClient(mainRoute)
	mainClient = bootstrapClientOwners.own(mainClient)
	if err != nil {
		return fail(err)
	}
	mainClient = decorateOwnedRuntimeClient(bootstrapClientOwners, opts.ClientDecorator, mainClient, mainRoute)
	mainModel := strings.TrimSpace(mainRoute.ClientConfig.Model)

	planRoute, err := d.ResolveLLMRoute(llmutil.RoutePurposePlanCreate)
	if err != nil {
		return fail(err)
	}
	planClient := mainClient
	if !planRoute.SameProfile(mainRoute) {
		createdPlanClient, createErr := d.CreateLLMClient(planRoute)
		planClient = bootstrapClientOwners.own(createdPlanClient)
		err = createErr
		if err != nil {
			return fail(err)
		}
		planClient = decorateOwnedRuntimeClient(bootstrapClientOwners, opts.ClientDecorator, createdPlanClient, planRoute)
	}
	rt.BootstrapMainRoute = mainRoute
	rt.BootstrapMainClient = mainClient
	rt.BootstrapMainModel = mainModel
	rt.BootstrapMainProvider = strings.TrimSpace(mainRoute.ClientConfig.Provider)
	rt.PlanRoute = planRoute
	rt.PlanClient = planClient
	rt.PlanModel = strings.TrimSpace(planRoute.ClientConfig.Model)
	return rt, nil
}

func (rt *Runtime) coderSessions() *codersessions.Sessions {
	if rt != nil && rt.sharedCoderSessions != nil {
		return rt.sharedCoderSessions
	}
	return &rt.CoderSessions
}

func (rt *Runtime) Close() error {
	if rt == nil {
		return nil
	}
	rt.closeOnce.Do(func() {
		rt.CoderSessions.Close()
		clientErr := closeRuntimeClientScope(rt.Logger, rt.bootstrapClientOwners, rt.PlanClient, rt.BootstrapMainClient)
		var guardErr error
		if rt.SharedGuard != nil {
			guardErr = rt.SharedGuard.Close()
			if guardErr != nil && rt.Logger != nil {
				rt.Logger.Warn("task_runtime_guard_close_failed", "error", guardErr.Error())
			}
		}
		rt.closeErr = errors.Join(clientErr, guardErr)
	})
	return rt.closeErr
}

// OwnBootstrapClient puts a client under the runtime's bootstrap lifecycle.
// Callers must do this before applying a client decorator.
func (rt *Runtime) OwnBootstrapClient(client llm.Client) llm.Client {
	if rt == nil {
		return client
	}
	return rt.bootstrapClientOwners.own(client)
}

type preparedRuntimeRun struct {
	// pluginRun is the run's plugins, nil without any; pluginMemory its memories when a plugin
	// keeps them.
	pluginRun    *plugins.Run
	pluginMemory *pluginMemory
	askTracker   *askTurnEndTracker
	usageDBPath  string
	guard        *guard.Guard

	task                string
	model               string
	route               llmutil.ResolvedRoute
	scene               string
	logger              *slog.Logger
	engine              *agent.Engine
	loadedSkills        []string
	cleanup             func() error
	contextWindowTokens int64
	// conversationKey and foundTools keep tool search's finds for the conversation.
	conversationKey string
	foundTools      []string
	toolSearch      bool
	// memories is open while the run has an audience; the run counts its turn there.
	memories         *memories.Store
	audience         audience.Audience
	memoriesReadOnly bool
	// newSteerEngine builds the engine of the run's steer runs (steer_runner.go): the run's
	// client, registry, prompt and tools, with a steer run's hooks and bounds.
	newSteerEngine func() *agent.Engine
	steerTools     runtimecontrol.SteerRunTools
}

// PreparedEngine owns the Engine and all per-run clients created while
// preparing it. Cleanup is safe to call more than once.
type PreparedEngine struct {
	Engine              *agent.Engine
	Route               llmutil.ResolvedRoute
	Model               string
	LoadedSkills        []string
	ContextWindowTokens int64
	rt                  *Runtime
	prepared            *preparedRuntimeRun
}

func (rt *Runtime) PrepareEngine(ctx context.Context, req RunRequest) (*PreparedEngine, error) {
	prepared, err := rt.prepareRun(ctx, req)
	if err != nil {
		return nil, err
	}
	return &PreparedEngine{
		Engine:              prepared.engine,
		Route:               prepared.route,
		Model:               prepared.model,
		LoadedSkills:        append([]string(nil), prepared.loadedSkills...),
		ContextWindowTokens: prepared.contextWindowTokens,
		rt:                  rt,
		prepared:            &prepared,
	}, nil
}

// SaveFoundTools keeps the tools a run of this Engine found through tool search for the
// conversation's next runs, as Run and Resume do. Callers that run Engine themselves call it
// after each run or resume, also when it returns an error. It does nothing without tool search
// or a conversation scope.
func (p *PreparedEngine) SaveFoundTools(runCtx *agent.Context) {
	if p == nil || p.rt == nil || p.prepared == nil {
		return
	}
	p.rt.saveFoundTools(*p.prepared, runCtx)
}

// CountMemoryTurn counts a finished run of this Engine toward the memory reminder, as Run and
// Resume do. Callers that run Engine themselves call it once per run, with its result.
func (p *PreparedEngine) CountMemoryTurn(final *agent.Final, err error) {
	if p == nil || p.prepared == nil {
		return
	}
	p.prepared.countMemoryTurn(final, err)
}

func (p *PreparedEngine) Cleanup() error {
	if p == nil || p.prepared == nil {
		return nil
	}
	return p.prepared.close()
}

func (p preparedRuntimeRun) close() error {
	if p.cleanup != nil {
		return p.cleanup()
	}
	return nil
}

func (rt *Runtime) Run(ctx context.Context, req RunRequest) (RunResult, error) {
	prepared, err := rt.prepareRun(ctx, req)
	if err != nil {
		return RunResult{}, err
	}
	defer prepared.close()

	contextCompactionOnly := req.Operation == chatcommands.Compact || (req.Operation == chatcommands.Prompt && chatcommands.IsContextCompactCommand(prepared.task))
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		if scope, ok := topiccontext.ScopeFromContext(ctx); ok {
			sessionID = scope.ConversationKey
		}
	}
	// Messages steered into this run are replied to by steer runs on its cached prefix, from its
	// first request until it returns. The runner closes before the run's clients do.
	var onPrefix func(agent.RunPrefix)
	var steerRuns *steerRunner
	if binder, ok := req.SteerSource.(steerRunnerBinder); ok && prepared.newSteerEngine != nil && agent.SubtaskDepthFromContext(ctx) == 0 {
		steer := &steerRunner{
			logger:    prepared.logger,
			ctx:       ctx,
			meta:      cloneMeta(req.Meta),
			newEngine: prepared.newSteerEngine,
			has:       prepared.steerTools,
			notes:     append([]string(nil), req.AfterHistoryNotes...),
			pluginRun: prepared.pluginRun,
		}
		defer steer.close()
		steerRuns = steer
		prepared.askTracker.setSteerRunner(steer)
		onPrefix = func(prefix agent.RunPrefix) { steer.bind(binder, prefix) }
	}
	final, runCtx, err := prepared.engine.Run(ctx, prepared.task, agent.RunOptions{
		SessionID:                sessionID,
		Model:                    prepared.model,
		Scene:                    prepared.scene,
		History:                  append([]llm.Message(nil), req.History...),
		Meta:                     cloneMeta(req.Meta),
		AfterHistoryNotes:        append([]string(nil), req.AfterHistoryNotes...),
		CurrentMessage:           req.CurrentMessage,
		ReasoningDetails:         req.ReasoningDetails,
		OnStream:                 req.OnStream,
		SteerSource:              req.SteerSource,
		OnPrefix:                 onPrefix,
		ContextWindowTokens:      prepared.contextWindowTokens,
		ContextCheckpointStore:   req.ContextCheckpointStore,
		HistoryBoundaries:        append([]string(nil), req.HistoryBoundaries...),
		CurrentMessageBoundary:   req.CurrentMessageBoundary,
		DisableContextCompaction: req.DisableContextCompaction,
		ContextCompactionOnly:    contextCompactionOnly,
	})
	rt.saveFoundTools(prepared, runCtx)
	prepared.countMemoryTurn(final, err)
	if !contextCompactionOnly {
		prepared.turnEndWithContext(ctx, steerRuns, runCtx, final, err)
	}
	if err != nil {
		return RunResult{Final: final, Context: runCtx, LoadedSkills: prepared.loadedSkills}, err
	}
	return RunResult{
		Final:        final,
		Context:      runCtx,
		LoadedSkills: prepared.loadedSkills,
	}, nil
}

func (rt *Runtime) Resume(ctx context.Context, approvalRequestID string, req RunRequest) (RunResult, error) {
	// A resumed run keeps the job references it started with; they are not read again.
	req.JobReferences = &jobrefs.Resolved{}
	prepared, err := rt.prepareRun(ctx, req)
	if err != nil {
		return RunResult{}, err
	}
	defer prepared.close()

	final, runCtx, err := prepared.engine.ResumeWithOptions(ctx, approvalRequestID, agent.RunOptions{
		Model:                    prepared.model,
		Scene:                    prepared.scene,
		ReasoningDetails:         req.ReasoningDetails,
		OnStream:                 req.OnStream,
		SteerSource:              req.SteerSource,
		ContextWindowTokens:      prepared.contextWindowTokens,
		ContextCheckpointStore:   req.ContextCheckpointStore,
		DisableContextCompaction: req.DisableContextCompaction,
	})
	rt.saveFoundTools(prepared, runCtx)
	prepared.countMemoryTurn(final, err)
	prepared.turnEndWithContext(ctx, nil, runCtx, final, err)
	if err != nil {
		return RunResult{Final: final, Context: runCtx, LoadedSkills: prepared.loadedSkills}, err
	}
	return RunResult{
		Final:        final,
		Context:      runCtx,
		LoadedSkills: prepared.loadedSkills,
	}, nil
}

func (rt *Runtime) prepareRun(ctx context.Context, req RunRequest) (preparedRuntimeRun, error) {
	if rt == nil {
		return preparedRuntimeRun{}, fmt.Errorf("task runtime is nil")
	}
	task := strings.TrimSpace(req.Task)
	hasDirectContent := runRequestHasDirectTurnContent(req)
	if task == "" && !hasDirectContent && req.PromptAugment == nil {
		return preparedRuntimeRun{}, fmt.Errorf("empty task")
	}
	routePurpose := strings.ToLower(strings.TrimSpace(req.RoutePurpose))
	reasoningEffort := strings.TrimSpace(req.ReasoningEffortOverride)
	if thinkTask, ok := chatcommands.ExtractThinkTask(task); req.Operation == chatcommands.Prompt && ok {
		task = thinkTask
		routePurpose = llmutil.RoutePurposeThink
		reasoningEffort = llmutil.ReasoningEffortXHigh
		if task == "" && !hasDirectContent && req.PromptAugment == nil {
			return preparedRuntimeRun{}, fmt.Errorf("empty task")
		}
	}
	if routePurpose == llmutil.RoutePurposeThink && reasoningEffort == "" {
		reasoningEffort = llmutil.ReasoningEffortXHigh
	}
	logger := rt.Logger
	if logger == nil {
		logger = slog.Default()
	}
	scene := strings.TrimSpace(req.Scene)
	if scene == "" {
		scene = "runtime.loop"
	}
	if routePurpose == "" {
		routePurpose = llmutil.RoutePurposeMainLoop
	}
	var mainRoute llmutil.ResolvedRoute
	var err error
	profile := strings.TrimSpace(req.LLMProfile)
	if req.Route != nil {
		mainRoute = *req.Route
	} else if profile != "" {
		if rt.commonDeps.ResolveLLMRouteWithProfile == nil {
			return preparedRuntimeRun{}, fmt.Errorf("resolve LLM route with profile dependency is missing")
		}
		mainRoute, err = rt.commonDeps.ResolveLLMRouteWithProfile(routePurpose, profile)
	} else {
		mainRoute, err = rt.ResolveRouteForRun(ctx, routePurpose)
	}
	if err != nil {
		return preparedRuntimeRun{}, err
	}
	mainRoute = llmutil.SelectRouteCandidate(mainRoute, routeSelectionKey(ctx))
	if reasoningEffort != "" {
		mainRoute = llmutil.ResolvedRouteWithReasoningEffort(mainRoute, reasoningEffort)
	}
	// Job references are read here, before any client exists to ask a model anything. A subtask's
	// text is written by a model: references in it are not expanded.
	jobReferences := req.JobReferences
	if jobReferences == nil && agent.SubtaskDepthFromContext(ctx) == 0 {
		text := task
		if own := strings.TrimSpace(req.ReferenceText); own != "" {
			text = own
		}
		jobReferences, err = rt.ResolveJobReferences(ctx, text, req.JobReferenceRequester, mainRoute.ClientConfig.ContextWindowTokens)
		if err != nil {
			return preparedRuntimeRun{}, err
		}
	}
	runClientOwners := &runtimeClientOwners{}
	mainClient, err := rt.createClientForRoute(mainRoute, runClientOwners)
	if err != nil {
		return preparedRuntimeRun{}, err
	}
	planClient := mainClient
	planModel := strings.TrimSpace(mainRoute.ClientConfig.Model)
	var ownedImageClient llm.ImageClient
	closeTaskMCP := func() error { return nil }
	closeToolSearch := func() error { return nil }
	var memoryStore *memories.Store
	coderScope := req.CoderConversation
	if coderScope == "" {
		coderScope = "run:" + uuid.NewString()
	}
	var cleanupOnce sync.Once
	var cleanupErr error
	cleanup := func() error {
		cleanupOnce.Do(func() {
			if req.CoderConversation == "" {
				rt.coderSessions().Reset(coderScope)
			}
			cleanupErr = errors.Join(closeToolSearch(), closeTaskMCP(), memoryStore.Close(), closeRuntimeClientScope(logger, runClientOwners, ownedImageClient))
		})
		return cleanupErr
	}
	success := false
	defer func() {
		if !success {
			_ = cleanup()
		}
	}()
	if !req.DisableRuntimeTools {
		planRoute, routeErr := rt.ResolveRouteForRun(ctx, llmutil.RoutePurposePlanCreate)
		if routeErr != nil {
			return preparedRuntimeRun{}, routeErr
		}
		planModel = strings.TrimSpace(planRoute.ClientConfig.Model)
		if !planRoute.SameProfile(mainRoute) {
			planClient, err = rt.createClientForRoute(planRoute, runClientOwners)
			if err != nil {
				return preparedRuntimeRun{}, err
			}
		}
	}
	systemPromptCacheControl, err := llmutil.SystemPromptCacheControl(mainRoute.Values.CacheTTL)
	if err != nil {
		return preparedRuntimeRun{}, err
	}
	model := strings.TrimSpace(req.Model)
	if model == "" || strings.TrimSpace(routePurpose) == llmutil.RoutePurposeThink {
		model = strings.TrimSpace(mainRoute.ClientConfig.Model)
	}

	reg := req.Registry
	if reg == nil {
		reg = rt.BaseRegistry.Clone()
	}
	var toolSearchOption agent.Option
	var conversationKey string
	var foundTools []string
	referenceText := task
	if text := strings.TrimSpace(req.ReferenceText); text != "" {
		referenceText = text
	}
	var toolTriggers map[string]bool
	var explicitVisible []string
	// pluginMem is the run's memories when a plugin keeps them, nil when the built-in ones do.
	var pluginMem *pluginMemory
	runtimeToolsConfig := rt.commonDeps.RuntimeToolsConfig
	if req.RuntimeToolsConfig != nil {
		runtimeToolsConfig = *req.RuntimeToolsConfig
	}
	createImageClient := rt.commonDeps.CreateImageClient
	if req.CreateImageClient != nil {
		createImageClient = req.CreateImageClient
	}
	imageTask := imageToolRegistrationTask(task, req.CurrentMessage)
	imageRetained := false
	imageScope := imagesession.NewScope(req.ImageToolScope)
	imageClient := rt.ImageClient
	if req.CreateImageClient != nil {
		imageClient = nil
	}
	askTracker := &askTurnEndTracker{
		task:        task,
		usageDBPath: rt.commonDeps.RuntimePaths.UsageDBPath,
		guard:       rt.SharedGuard,
	}
	askUser := wrapAskUserTurnEnd(userQuestionsFromContext(ctx), askTracker)
	pluginRun := rt.beginPlugins(ctx, logger, req)
	var pluginPromptBlock string
	var disabledTools []string
	if pluginRun != nil {
		askTracker.setPluginRun(pluginRun)
		pluginPromptBlock = pluginRun.PromptBlock(ctx)
		disabledTools = pluginRun.DisabledTools()
	}
	if len(disabledTools) > 0 {
		RemoveDisabledTools(reg, disabledTools)
	}
	if !req.DisableRuntimeTools {
		if rt.commonDeps.ToolTriggers != nil {
			toolTriggers = rt.commonDeps.ToolTriggers(referenceText)
		}
		for name, triggered := range req.ToolTriggers {
			if !triggered {
				continue
			}
			if toolTriggers == nil {
				toolTriggers = make(map[string]bool)
			}
			toolTriggers[name] = true
		}
		for name, triggered := range toolTriggers {
			if triggered && name != toolsutil.BuiltinImageGenerate && name != toolsutil.BuiltinImageEdit {
				explicitVisible = append(explicitVisible, name)
			}
		}
		if rt.commonDeps.RegisterTriggeredStaticTools != nil {
			reg.Remove(toolsutil.BuiltinAgentSend)
			if toolTriggers == nil {
				toolTriggers = make(map[string]bool)
			}
			toolTriggers[toolsutil.BuiltinAgentSend] = true
		}
		if rt.commonDeps.RegisterTriggeredStaticTools != nil && len(toolTriggers) > 0 {
			staticTriggers := toolTriggers
			if !req.ContactsSendOptIn {
				staticTriggers = searchableStaticToolTriggers(reg, toolTriggers, runtimeToolsConfig.ToolSearch)
			}
			rt.commonDeps.RegisterTriggeredStaticTools(reg, staticTriggers)
		}
		activeImage := rt.imageSessionHasActive(ctx, logger, imageScope)
		toolTriggers = toolsutil.AddImageToolIntentTriggers(toolTriggers, imageTask, activeImage)
		imageToolTriggered := toolTriggers[toolsutil.BuiltinImageGenerate] || toolTriggers[toolsutil.BuiltinImageEdit]
		if rt.imageRetention != nil {
			imageRetained = rt.imageRetention.Resolve(req.ImageToolScope, req.ImageToolRetention, imageToolTriggered)
		}
		if runtimeToolsConfig.Image.Configured && (imageRetained || imageToolTriggered) && imageClient == nil {
			if createImageClient != nil {
				createdImageClient, imageErr := createImageClient()
				if imageErr != nil && logger != nil {
					logger.Warn("image_client_create_failed", "error", imageErr.Error())
				}
				if imageErr != nil {
					_ = closeRuntimeResources(logger, createdImageClient)
				} else {
					imageClient = createdImageClient
					ownedImageClient = createdImageClient
				}
			}
		}
		decisionClient, decisionModel := rt.decisionClientForRun(ctx, logger, mainRoute, runtimeToolsConfig, runClientOwners)
		toolsutil.RegisterRuntimeTools(reg, runtimeToolsConfig, toolsutil.RuntimeToolLLMOptions{
			DecisionClient:   decisionClient,
			DecisionModel:    decisionModel,
			DefaultClient:    mainClient,
			DefaultModel:     model,
			PlanCreateClient: planClient,
			PlanCreateModel:  planModel,
			ImageClient:      imageClient,
			ImageSession:     rt.ImageSession,
			ImageScope:       imageScope,
			ImageRetained:    imageRetained,
			ToolTriggers:     toolTriggers,
			PersonaDir:       rt.commonDeps.RuntimePaths.PersonaDir,
		})
		// Only the task's own run talks to the person; subtasks report to the agent that started them.
		if askUser != nil && agent.SubtaskDepthFromContext(ctx) == 0 {
			if err := reg.Replace(newAskUserTool(askUser)); err != nil {
				return preparedRuntimeRun{}, err
			}
		}
		// Only the task's own run remembers; subtasks report to the agent that started them.
		if agent.SubtaskDepthFromContext(ctx) == 0 {
			// A plugin that keeps this audience's memories takes the place of the built-in ones: the
			// run has the journal tools and the plugin's memory tools.
			memoriesConfig := runtimeToolsConfig.Memories
			memorySession := strings.TrimSpace(req.SessionID)
			if scope, ok := topiccontext.ScopeFromContext(ctx); ok {
				memorySession = scope.ConversationKey
			}
			pluginMem = PluginMemoryFor(ctx, rt.commonDeps.RuntimePaths, audience.FromContext(ctx), memorySession, memoriesReadOnlyFromContext(ctx), logger)
			if pluginMem != nil {
				memoriesConfig.Enabled = false
			}
			store, memErr := AttachMemories(ctx, rt.commonDeps.RuntimePaths, memoriesConfig, reg, audience.FromContext(ctx), memoriesReadOnlyFromContext(ctx))
			if memErr != nil {
				return preparedRuntimeRun{}, memErr
			}
			memoryStore = store
			if memErr := pluginMem.attach(reg); memErr != nil {
				return preparedRuntimeRun{}, memErr
			}
			// Expose channel_post to owner sessions (Console, built-in channels, plugin channels)
			// and authorized proactive runs whenever a post-capable channel runtime is active.
			// Execution remains fail-closed at the livesend boundary.
			if livesend.CanPublishPost(ctx) && len(livesend.PostingChannels()) > 0 {
				if err := reg.Replace(builtin.NewChannelPostTool()); err != nil {
					return preparedRuntimeRun{}, err
				}
			}
		}
		// $mcp_<name> servers are connected for this run only, before the prompt and tool schemas
		// are built, and closed with the run. Resume prepares the run again and reconnects them.
		// The enabled plugins' MCP servers are kept connected across runs; their tools join this
		// run's registry here, and their on-demand servers are loaded like the configured ones.
		mcpServers := rt.commonDeps.MCPServers
		pluginMCP := AttachPluginMCP(ctx, rt.commonDeps.RuntimePaths, mcpServers, reg, logger)
		AttachPluginTools(ctx, rt.commonDeps.RuntimePaths, req.SessionID, rt.commonDeps.DefaultWorkspaceDir, reg, logger)
		pluginMCPServers := pluginMCP.Servers
		mcpServers = append(append([]mcphost.ServerStatus(nil), mcpServers...), pluginMCPServers...)
		registeredBefore := toolNameSet(reg)
		if rt.commonDeps.LoadReferencedMCP != nil {
			closeMCP, mcpErr := rt.commonDeps.LoadReferencedMCP(ctx, referenceText, reg)
			if mcpErr != nil {
				return preparedRuntimeRun{}, mcpErr
			}
			closeTaskMCP = closeMCP
		}
		closePluginMCP, pluginMCPErr := LoadReferencedPluginMCP(ctx, referenceText, pluginMCPServers, reg, logger)
		if pluginMCPErr != nil {
			return preparedRuntimeRun{}, pluginMCPErr
		}
		closeConfiguredMCP := closeTaskMCP
		closeTaskMCP = func() error { return errors.Join(closePluginMCP(), closeConfiguredMCP()) }
		var roleAllow func(string) bool
		if len(req.AllowedTools) > 0 {
			roleFilter := agent.WorkerRole{Tools: req.AllowedTools}
			roleAllow = roleFilter.AllowsTool
			restrictRegistryToRole(reg, roleFilter)
			// Server-level filter avoids connecting servers with zero matching prefixed tools;
			// tool-level correctness is enforced via roleAllow in ToolSearchOptionWithAllow.
			mcpServers = filterMCPServersForRole(mcpServers, roleFilter)
		}
		if len(disabledTools) > 0 {
			RemoveDisabledTools(reg, disabledTools)
			for _, name := range disabledTools {
				delete(toolTriggers, name)
			}
			explicitVisible = filterDisabledToolNames(explicitVisible, disabledTools)
		}
		// With tool search, MCP tools stay hidden until found, except the referenced servers'
		// tools and the tools this conversation found before.
		if runtimeToolsConfig.ToolSearch.Enabled {
			if scope, ok := topiccontext.ScopeFromContext(ctx); ok {
				conversationKey = scope.ConversationKey
				if found, loadErr := contextcheckpoint.LoadFoundTools(rt.contextCheckpointRoot(), conversationKey); loadErr != nil {
					logger.Warn("tool_search_found_tools_unreadable", "error", loadErr.Error())
				} else {
					foundTools = filterToolNames(filterDisabledToolNames(found, disabledTools), roleAllow)
				}
			}
			visible := append(append(append(newToolNames(reg, registeredBefore), foundTools...), explicitVisible...), ReferencedPluginTools(referenceText, reg)...)
			visible = filterToolNames(filterDisabledToolNames(visible, disabledTools), roleAllow)
			option, closeSearch, searchErr := ToolSearchOptionWithAllow(reg, mcpServers, runtimeToolsConfig.ToolSearch, visible, roleAllow, logger)
			if searchErr != nil {
				return preparedRuntimeRun{}, searchErr
			}
			closeToolSearch = closeSearch
			toolSearchOption = option
		}
	}

	if req.DisableRuntimeTools && len(req.AllowedTools) > 0 {
		restrictRegistryToRole(reg, agent.WorkerRole{Tools: req.AllowedTools})
	}

	promptSpec, loadedSkills, err := rt.commonDeps.PromptSpec(ctx, logger, rt.LogOptions, referenceText, mainClient, model, req.StickySkills)
	if err != nil {
		return preparedRuntimeRun{}, err
	}
	promptSpec.LightweightDecided = req.LightweightDecided
	promptprofile.ApplyPersonaIdentity(&promptSpec, logger, rt.commonDeps.RuntimePaths.PersonaDir)
	promptprofile.AppendPlanCreateGuidanceBlock(&promptSpec, reg)
	// Only the task's own run talks to the person; subtasks report to the agent that started them.
	insightLimit := 0
	if !req.DisableRuntimeTools && agent.SubtaskDepthFromContext(ctx) == 0 {
		insightLimit = insightLimitFromContext(ctx)
	}
	promptprofile.AppendInsightBlock(&promptSpec, insightLimit)
	memoryAudience := audience.FromContext(ctx)
	memoriesReadOnly := memoriesReadOnlyFromContext(ctx)
	AppendMemoriesPrompt(memoryStore, &promptSpec, memoryAudience, memoriesReadOnly)
	pluginMem.appendPrompt(&promptSpec)
	promptprofile.AppendAskUserBlock(&promptSpec, reg)
	if !req.DisableTodoWorkflow {
		promptprofile.AppendTodoWorkflowBlock(&promptSpec, reg)
	}
	if req.PromptAugment != nil {
		req.PromptAugment(&promptSpec, reg)
	}
	if task == "" && !hasDirectContent && !promptBlocksHaveFileReferences(promptSpec.Blocks) {
		return preparedRuntimeRun{}, fmt.Errorf("empty task")
	}
	if imageRetained {
		rt.appendImageSessionBlock(ctx, logger, req.ImageToolScope, &promptSpec)
	}
	if rt.commonDeps.PromptAugment != nil {
		rt.commonDeps.PromptAugment(&promptSpec, reg)
	}
	promptprofile.AppendModelPromptPatches(&promptSpec, model)

	if pluginRun != nil {
		for _, skill := range pluginRun.Skills() {
			desc := skill.Description
			if desc == "" {
				desc = "(not provided)"
			}
			promptSpec.Skills = append(promptSpec.Skills, agent.PromptSkill{Name: skill.Name, FilePath: skill.File, Description: desc})
		}
		promptSpec.Blocks = append(promptSpec.Blocks, agent.PromptBlock{Content: pluginPromptBlock})
	}

	agentCfg := rt.AgentConfig
	agentCfg.DefaultModel = model
	engineToolsConfig := rt.EngineToolsConfig
	if req.EngineToolsConfig != nil {
		engineToolsConfig = *req.EngineToolsConfig
	}
	if len(toolTriggers) > 0 {
		clonedTriggers := make(map[string]bool, len(toolTriggers))
		for k, v := range toolTriggers {
			clonedTriggers[k] = v
		}
		toolTriggers = clonedTriggers
	}
	var roleToolFilter *agent.WorkerRole
	if len(req.AllowedTools) > 0 {
		f := agent.WorkerRole{Tools: req.AllowedTools}
		roleToolFilter = &f
		if !f.AllowsTool("spawn") {
			engineToolsConfig.SpawnEnabled = false
			delete(toolTriggers, "spawn")
		}
		if !f.AllowsTool("coder") {
			engineToolsConfig.CoderEnabled = false
			delete(toolTriggers, "coder")
		}
	}
	engineToolsConfig.ToolTriggers = toolTriggers

	engineOpts := []agent.Option{
		agent.WithLogger(logger),
		agent.WithLogOptions(rt.LogOptions),
		agent.WithSubtaskRunner(boundSubtaskRunner{runtime: rt, route: mainRoute}),
		agent.WithEngineToolsConfig(engineToolsConfig),
	}
	engineOpts = append(engineOpts, agent.WithCoderSessions(CoderSessionRunner(rt.coderSessions(), coderScope, req.CoderCanAsk, askUser)))
	// steerOpts are the options of the run's steer engine: what decides the tools the run has
	// (the same registry and engine tools, so a steer run can call what it may), with the steer
	// run's own default-deny hook first. It takes none of the run's hooks on steps and stops, its
	// callbacks or its insights. Of the run's context notes it takes the saved memories, found for
	// the steered message, and the job references; not the reminder to save memories.
	steerLogger := logger.With("steer_run", true)
	steerOpts := []agent.Option{
		agent.WithLogger(steerLogger),
		agent.WithLogOptions(rt.LogOptions),
		agent.WithSubtaskRunner(boundSubtaskRunner{runtime: rt, route: mainRoute}),
		agent.WithEngineToolsConfig(engineToolsConfig),
		agent.WithToolHooks(steerToolHooks(hasWorkThreadTool(reg))),
		// Kept for the same engine tools as the run's; a steer run may call none of them.
		agent.WithCoderSessions(CoderSessionRunner(rt.coderSessions(), coderScope, req.CoderCanAsk, askUser)),
	}

	// modelProfiles is set when the engines register list_model_profiles.
	modelProfiles := false
	_, hasWorkThread := reg.Get("work_thread")
	if (engineToolsConfig.SpawnEnabled || engineToolsConfig.ToolTriggers["spawn"] || hasWorkThread) &&
		(roleToolFilter == nil || roleToolFilter.AllowsTool("list_model_profiles")) {
		if lister := ModelProfileLister(rt.commonDeps, mainRoute.Profile); lister != nil {
			engineOpts = append(engineOpts, agent.WithModelProfiles(lister))
			steerOpts = append(steerOpts, agent.WithModelProfiles(lister))
			modelProfiles = true
		}
	}
	if systemPromptCacheControl != nil {
		engineOpts = append(engineOpts, agent.WithSystemPromptCacheControl(systemPromptCacheControl))
		steerOpts = append(steerOpts, agent.WithSystemPromptCacheControl(systemPromptCacheControl))
	}
	if rt.SharedGuard != nil {
		engineOpts = append(engineOpts, agent.WithGuard(rt.SharedGuard))
		steerOpts = append(steerOpts, agent.WithGuard(rt.SharedGuard))
	}
	if req.Hook != nil {
		engineOpts = append(engineOpts, agent.WithHook(req.Hook))
	}
	if memoryStore != nil {
		engineOpts = append(engineOpts, agent.WithRunContext(MemoriesRunContext(memoryStore, memoryAudience, logger)))
		steerOpts = append(steerOpts, agent.WithRunContext(MemoriesRunContext(memoryStore, memoryAudience, steerLogger)))
	}
	if memoryStore != nil && !memoriesReadOnly {
		engineOpts = append(engineOpts, agent.WithHook(memoryReminderHook(memoryStore, memoryAudience, logger)))
	}
	if recall := pluginMem.runContext(logger); recall != nil {
		engineOpts = append(engineOpts, agent.WithRunContext(recall))
		steerOpts = append(steerOpts, agent.WithRunContext(pluginMem.runContext(steerLogger)))
	}
	if note := JobReferencesRunContext(jobReferences); note != nil {
		engineOpts = append(engineOpts, agent.WithRunContext(note))
		steerOpts = append(steerOpts, agent.WithRunContext(note))
	}
	if pluginRun != nil {
		engineOpts = append(engineOpts, pluginEngineOptionsWithUsage(pluginRun, rt.commonDeps.RuntimePaths.UsageDBPath, rt.SharedGuard)...)
		// A call the steer hook lets through still goes through the plugins' tool hooks; the steer
		// hook then checks the input they leave it (agent.ToolHooks.Confine).
		steerOpts = append(steerOpts, agent.WithToolEnv(pluginRun.Env()), agent.WithToolHooks(PluginToolHooks(pluginRun)))
		if len(disabledTools) > 0 {
			steerOpts = append(steerOpts, agent.WithDisabledTools(disabledTools))
		}
	}
	if req.PlanStepUpdate != nil {
		engineOpts = append(engineOpts, agent.WithPlanStepUpdate(req.PlanStepUpdate))
	}
	if insightLimit > 0 {
		engineOpts = append(engineOpts, agent.WithInsights(insightLimit))
	}
	if req.OnToolStart != nil {
		engineOpts = append(engineOpts, agent.WithOnToolStart(req.OnToolStart))
	}
	if req.OnToolCallStart != nil {
		engineOpts = append(engineOpts, agent.WithOnToolCallStart(req.OnToolCallStart))
	}
	if req.OnToolCallDone != nil {
		engineOpts = append(engineOpts, agent.WithOnToolCallDone(req.OnToolCallDone))
	}
	if toolSearchOption != nil {
		engineOpts = append(engineOpts, toolSearchOption)
		steerOpts = append(steerOpts, toolSearchOption)
	}
	// Subtasks (DisableRuntimeTools) never get codemode.
	if !req.DisableRuntimeTools {
		codeModeOption, err := CodeModeOption(reg, runtimeToolsConfig.CodeMode)
		if err != nil {
			return preparedRuntimeRun{}, err
		}
		if codeModeOption != nil {
			engineOpts = append(engineOpts, codeModeOption)
			steerOpts = append(steerOpts, codeModeOption)
		}
	}
	steerCfg := agentCfg
	steerCfg.MaxSteps = SteerRunMaxSteps
	newSteerEngine := func() *agent.Engine {
		// The engine adds its own blocks to the spec it is given: not to the run's.
		steerSpec := promptSpec
		steerSpec.Blocks = append([]agent.PromptBlock(nil), promptSpec.Blocks...)
		return agent.New(mainClient, reg, steerCfg, steerSpec, steerOpts...)
	}
	engine := agent.New(
		mainClient,
		reg,
		agentCfg,
		promptSpec,
		engineOpts...,
	)
	success = true
	return preparedRuntimeRun{
		task:                task,
		model:               model,
		route:               mainRoute,
		scene:               scene,
		logger:              logger,
		engine:              engine,
		loadedSkills:        loadedSkills,
		cleanup:             cleanup,
		contextWindowTokens: mainRoute.ClientConfig.ContextWindowTokens,
		conversationKey:     conversationKey,
		foundTools:          foundTools,
		toolSearch:          toolSearchOption != nil,
		memories:            memoryStore,
		audience:            memoryAudience,
		memoriesReadOnly:    memoriesReadOnly,
		newSteerEngine:      newSteerEngine,
		pluginRun:           pluginRun,
		pluginMemory:        pluginMem,
		askTracker:          askTracker,
		usageDBPath:         rt.commonDeps.RuntimePaths.UsageDBPath,
		guard:               rt.SharedGuard,
		steerTools:          steerRunToolsOf(reg, toolSearchOption != nil && !slicesContains(disabledTools, "tool_search"), modelProfiles && !slicesContains(disabledTools, "list_model_profiles"), memoriesReadOnly),
	}, nil
}

type workThreadCapability interface {
	CanStartWorkThread() bool
}

func hasWorkThreadTool(reg *tools.Registry) bool {
	if reg == nil {
		return false
	}
	tool, ok := reg.Get("work_thread")
	if !ok {
		return false
	}
	if cap, ok := tool.(workThreadCapability); ok {
		return cap.CanStartWorkThread()
	}
	return true
}

func restrictRegistryToRole(reg *tools.Registry, role agent.WorkerRole) {
	if reg == nil || !role.LimitsTools() {
		return
	}
	for _, t := range reg.All() {
		if !role.AllowsTool(t.Name()) {
			reg.Remove(t.Name())
		}
	}
}

func filterToolNames(names []string, allow func(string) bool) []string {
	if allow == nil || len(names) == 0 {
		return names
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if allow(name) {
			out = append(out, name)
		}
	}
	return out
}

func filterMCPServersForRole(servers []mcphost.ServerStatus, role agent.WorkerRole) []mcphost.ServerStatus {
	if !role.LimitsTools() || len(servers) == 0 {
		return servers
	}
	out := make([]mcphost.ServerStatus, 0, len(servers))
	for _, srv := range servers {
		prefix := strings.ToLower("mcp_" + strings.TrimSpace(srv.Config.Name) + "__")
		for _, allowed := range role.Tools {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(allowed)), prefix) {
				out = append(out, srv)
				break
			}
		}
	}
	return out
}

// searchableStaticToolTriggers adds, for a run with tool search on, the trigger that registers an
// enabled contacts_send as a deferred tool: absent from the first request, found with tool_search,
// then called like any tool. A run that already has contacts_send (an awareness registry) keeps it.
// Without tool search the trigger is left out, so the ordinary run has no contacts_send at all
// rather than one in every request. A run with RunRequest.ContactsSendOptIn (a group chat, a
// public thread) does not ask for it. triggers itself is not changed: it also drives the run's
// other tools.
func searchableStaticToolTriggers(reg *tools.Registry, triggers map[string]bool, search toolsutil.ToolSearchConfig) map[string]bool {
	if !search.Enabled || reg == nil {
		return triggers
	}
	if _, ok := reg.Get(toolsutil.BuiltinContactsSend); ok {
		return triggers
	}
	out := make(map[string]bool, len(triggers)+1)
	for name, triggered := range triggers {
		out[name] = triggered
	}
	out[toolsutil.SearchableContactsSendTrigger] = true
	return out
}

func toolNameSet(reg *tools.Registry) map[string]bool {
	names := make(map[string]bool)
	for _, tool := range reg.All() {
		names[tool.Name()] = true
	}
	return names
}

// newToolNames are the tools registered since before was taken.
func newToolNames(reg *tools.Registry, before map[string]bool) []string {
	var out []string
	for _, tool := range reg.All() {
		if !before[tool.Name()] {
			out = append(out, tool.Name())
		}
	}
	return out
}

// saveFoundTools keeps the tools this run found or used through tool search for the
// conversation's next runs.
func (rt *Runtime) saveFoundTools(prepared preparedRuntimeRun, runCtx *agent.Context) {
	if !prepared.toolSearch || prepared.conversationKey == "" || runCtx == nil || len(runCtx.FoundTools) == 0 {
		return
	}
	if err := contextcheckpoint.SaveFoundTools(rt.contextCheckpointRoot(), prepared.conversationKey, runCtx.FoundTools, prepared.foundTools); err != nil && prepared.logger != nil {
		prepared.logger.Warn("tool_search_found_tools_save_failed", "error", err.Error())
	}
}

// decisionClientForRun returns the decision route's client for runtime tools that make
// structured judgments (job_manage's delete matching), when the route has its own profile.
// Otherwise those tools keep using the main client, and nil is returned.
func (rt *Runtime) decisionClientForRun(ctx context.Context, logger *slog.Logger, mainRoute llmutil.ResolvedRoute, cfg toolsutil.RuntimeToolsRegisterConfig, owners *runtimeClientOwners) (llm.Client, string) {
	if !cfg.JobManage.Enabled {
		return nil, ""
	}
	route, err := rt.ResolveRouteForRun(ctx, llmutil.RoutePurposeDecision)
	if err != nil || route.SameProfile(mainRoute) {
		return nil, ""
	}
	client, err := rt.createClientForRoute(route, owners)
	if err != nil {
		if logger != nil {
			logger.Warn("decision_client_unavailable", "purpose", "job_manage", "error", err.Error())
		}
		return nil, ""
	}
	return client, strings.TrimSpace(route.ClientConfig.Model)
}

func (rt *Runtime) appendImageSessionBlock(ctx context.Context, logger *slog.Logger, scopeKey string, spec *agent.PromptSpec) {
	if rt == nil || rt.ImageSession == nil || spec == nil {
		return
	}
	scope := imagesession.NewScope(scopeKey)
	if scope.Empty() {
		return
	}
	roots := rt.imageSessionRoots(ctx)
	block, err := rt.ImageSession.PromptBlock(scope, roots, 3)
	if err != nil {
		if logger != nil {
			logger.Warn("image_session_prompt_failed", "error", err.Error())
		}
		return
	}
	if strings.TrimSpace(block.Content) == "" {
		return
	}
	spec.Blocks = append(spec.Blocks, block)
}

func (rt *Runtime) imageSessionHasActive(ctx context.Context, logger *slog.Logger, scope imagesession.Scope) bool {
	if rt == nil || rt.ImageSession == nil || scope.Empty() {
		return false
	}
	active, err := rt.ImageSession.Active(scope, rt.imageSessionRoots(ctx))
	if err != nil {
		if logger != nil && !errors.Is(err, imagesession.ErrActiveImageMissing) {
			logger.Warn("image_session_active_check_failed", "error", err.Error())
		}
		return false
	}
	return active != nil && strings.TrimSpace(active.Path) != ""
}

func (rt *Runtime) imageSessionRoots(ctx context.Context) pathroots.PathRoots {
	if rt == nil {
		return pathroots.Resolve(ctx, pathroots.PathRoots{})
	}
	return pathroots.Resolve(ctx, pathroots.New(
		"",
		rt.commonDeps.RuntimeToolsConfig.Image.FileCacheDir,
		rt.commonDeps.RuntimeToolsConfig.Image.FileStateDir,
	))
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func slicesContains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func (rt *Runtime) ResolveMainRouteForRun(ctx context.Context) (llmutil.ResolvedRoute, error) {
	return rt.ResolveRouteForRun(ctx, llmutil.RoutePurposeMainLoop)
}

func (rt *Runtime) ResolveTaskRouteForRun(ctx context.Context, task string) (llmutil.ResolvedRoute, error) {
	purpose := llmutil.RoutePurposeMainLoop
	think := false
	if _, ok := chatcommands.ExtractThinkTask(task); ok {
		purpose = llmutil.RoutePurposeThink
		think = true
	}
	route, err := rt.ResolveRouteForRun(ctx, purpose)
	if err != nil {
		return llmutil.ResolvedRoute{}, err
	}
	if think {
		route = llmutil.ResolvedRouteWithReasoningEffort(route, llmutil.ReasoningEffortXHigh)
	}
	return route, nil
}

func (rt *Runtime) ResolveRouteForRun(ctx context.Context, purpose string) (llmutil.ResolvedRoute, error) {
	if rt == nil {
		return llmutil.ResolvedRoute{}, fmt.Errorf("task runtime is nil")
	}
	purpose = strings.TrimSpace(purpose)
	if purpose == "" {
		purpose = llmutil.RoutePurposeMainLoop
	}
	route, err := rt.commonDeps.ResolveLLMRoute(purpose)
	if err != nil {
		return llmutil.ResolvedRoute{}, err
	}
	return llmutil.SelectRouteCandidate(route, routeSelectionKey(ctx)), nil
}

func routeSelectionKey(ctx context.Context) string {
	if runID := strings.TrimSpace(llmstats.RunIDFromContext(ctx)); runID != "" {
		return runID
	}
	return strings.TrimSpace(llmstats.OriginEventIDFromContext(ctx))
}

func (rt *Runtime) RunSubtask(ctx context.Context, req agent.SubtaskRequest) (*agent.SubtaskResult, error) {
	return rt.runSubtask(ctx, req, nil)
}

func (rt *Runtime) runSubtask(ctx context.Context, req agent.SubtaskRequest, route *llmutil.ResolvedRoute) (*agent.SubtaskResult, error) {
	if rt == nil {
		return nil, fmt.Errorf("task runtime is nil")
	}
	if err := agent.ValidateSubtaskStart(ctx); err != nil {
		return agent.FailedSubtaskResult("", err), nil
	}
	task := strings.TrimSpace(req.Task)
	if task == "" && req.RunFunc == nil {
		return nil, fmt.Errorf("empty subtask")
	}
	logger := rt.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if profile := strings.TrimSpace(req.ModelProfile); profile != "" && req.RunFunc == nil {
		selected, err := resolveSubtaskProfileRoute(rt.commonDeps, profile)
		if err != nil {
			return agent.FailedSubtaskResult("", agent.SubtaskProfileError(profile, err)), nil
		}
		route = &selected
	} else if err := agent.SpawnRoleError(req.Role); err != nil && req.RunFunc == nil {
		// A role on a coding agent names no model profile: the value is never resolved as one.
		return agent.FailedSubtaskResult("", err), nil
	} else if req.Role != nil && strings.TrimSpace(req.Role.ModelProfile) != "" && req.RunFunc == nil {
		// The role's model profile, when the call names none. One the config no longer has leaves
		// the subagent on the model it would have had anyway.
		profile := strings.TrimSpace(req.Role.ModelProfile)
		if selected, err := resolveSubtaskProfileRoute(rt.commonDeps, profile); err == nil {
			route = &selected
			req.ModelProfile = profile
		} else {
			logger.Warn("subtask_role_model_profile_unavailable", "role", req.Role.ID, "model_profile", profile, "error", err.Error())
		}
	}

	taskID, runCtx, meta := agent.PrepareSubtaskContext(ctx, req.Meta)
	mode := "agent"
	if req.RunFunc != nil {
		mode = "direct"
	}
	model := ""
	if route != nil {
		model = strings.TrimSpace(route.ClientConfig.Model)
	}
	agent.EmitEvent(ctx, nil, agent.Event{
		Kind:    agent.EventKindSubtaskStart,
		Worker:  agent.WorkerFromContext(runCtx),
		TaskID:  taskID,
		Text:    task,
		Model:   model,
		Mode:    mode,
		Profile: string(agent.NormalizeObserveProfile(string(req.ObserveProfile))),
		Status:  "running",
	})
	logger.Info("subtask_start", "task_id", taskID, "mode", mode, "output_schema", strings.TrimSpace(req.OutputSchema),
		"model_profile", strings.TrimSpace(req.ModelProfile), "model", model)
	agentType := agent.SubagentTypeOf(runCtx, req.Role)
	if req.RunFunc == nil {
		agent.NotifySubagentStart(ctx, nil, agent.SubagentStartInfo{
			AgentID:   taskID,
			AgentType: agentType,
			Task:      task,
		})
	}

	steerSource, finishSteer := agent.OpenSubtaskSteer(runCtx, taskID, meta, req)
	var (
		result       *agent.SubtaskResult
		subRunResult RunResult
		subErr       error
	)
	if req.RunFunc != nil {
		directResult, err := req.RunFunc(runCtx)
		subErr = err
		if err != nil {
			result = agent.FailedSubtaskResult(taskID, err)
		} else {
			result = agent.NormalizeDirectSubtaskResult(taskID, req.OutputSchema, directResult)
		}
	} else {
		subRunResult, subErr = rt.Run(runCtx, RunRequest{
			SessionID:           taskID,
			Task:                agent.BuildSubtaskTask(task, req.OutputSchema),
			Route:               route,
			Scene:               "spawn.subtask",
			Registry:            req.Registry,
			DisableRuntimeTools: true,
			EngineToolsConfig: &agent.EngineToolsConfig{
				SpawnEnabled:        agent.SubtaskCanSpawn(runCtx, req),
				CoderEnabled:        false,
				CoderEnv:            rt.EngineToolsConfig.CoderEnv,
				WorkerNameSet:       rt.EngineToolsConfig.WorkerNameSet,
				WorkerRoles:         rt.EngineToolsConfig.WorkerRoles,
				AgentMaxConcurrency: rt.EngineToolsConfig.AgentMaxConcurrency,
			},
			PromptAugment: rolePromptAugment(req.Role),
			Meta:          meta,
			// Messages the person sends this subtask directly reach it at its next step.
			SteerSource: steerSource,
		})
		if subErr != nil {
			result = agent.FailedSubtaskResult(taskID, subErr)
		} else {
			result = agent.SubtaskResultFromFinal(taskID, req.OutputSchema, subRunResult.Final)
		}
	}
	finishSteer(result)
	result.Worker = agent.WorkerFromContext(runCtx)
	logger.Info("subtask_done", "task_id", taskID, "status", result.Status, "output_kind", result.OutputKind)
	agent.EmitEventDetached(ctx, nil, agent.Event{
		Kind:       agent.EventKindSubtaskDone,
		Worker:     result.Worker,
		TaskID:     taskID,
		Status:     strings.TrimSpace(result.Status),
		Summary:    strings.TrimSpace(result.Summary),
		OutputKind: strings.TrimSpace(result.OutputKind),
		Error:      strings.TrimSpace(result.Error),
	})
	if req.RunFunc == nil {
		errText := strings.TrimSpace(result.Error)
		if errText == "" && subErr != nil {
			errText = strings.TrimSpace(subErr.Error())
		}
		agent.NotifySubagentEnd(ctx, nil, agent.SubagentEndInfo{
			AgentID:     taskID,
			AgentType:   agentType,
			Outcome:     agent.SubagentOutcomeOf(runCtx, result, subErr),
			LastMessage: agent.SubagentOutputText(result),
			Error:       errText,
			Usage:       agent.SubagentUsageFromContext(subRunResult.Context),
		})
	}
	return result, nil
}

func (rt *Runtime) CreateClientForRoute(route llmutil.ResolvedRoute) (llm.Client, error) {
	return rt.createClientForRoute(route, &runtimeClientOwners{})
}

func (rt *Runtime) createClientForRoute(route llmutil.ResolvedRoute, owners *runtimeClientOwners) (llm.Client, error) {
	if rt == nil {
		return nil, fmt.Errorf("task runtime is nil")
	}
	client, err := rt.commonDeps.CreateLLMClient(route)
	client = owners.own(client)
	if err != nil {
		_ = closeRuntimeResources(rt.Logger, client)
		return nil, err
	}
	if rt.ClientDecorator != nil {
		client = rt.ClientDecorator(client, route)
	}
	return client, nil
}

func decorateOwnedRuntimeClient(owners *runtimeClientOwners, decorator ClientDecorator, client llm.Client, route llmutil.ResolvedRoute) llm.Client {
	client = owners.own(client)
	if decorator != nil && client != nil {
		client = decorator(client, route)
	}
	return client
}

func sameRuntimeClient(a, b llm.Client) bool {
	if a == nil || b == nil {
		return false
	}
	aType := reflect.TypeOf(a)
	if aType != reflect.TypeOf(b) || !aType.Comparable() {
		return false
	}
	return a == b
}

func closeRuntimeClientScope(logger *slog.Logger, owners *runtimeClientOwners, resources ...any) error {
	resources = append(resources, owners.resources()...)
	return closeRuntimeResources(logger, resources...)
}

func closeRuntimeResources(logger *slog.Logger, resources ...any) error {
	seen := make(map[io.Closer]struct{}, len(resources))
	var errs []error
	for _, resource := range resources {
		closer, ok := resource.(io.Closer)
		if !ok || closer == nil {
			continue
		}
		closerType := reflect.TypeOf(closer)
		if closerType != nil && closerType.Comparable() {
			if _, exists := seen[closer]; exists {
				continue
			}
			seen[closer] = struct{}{}
		}
		if err := closer.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	err := errors.Join(errs...)
	if err != nil && logger != nil {
		logger.Warn("task_runtime_client_close_failed", "error", err.Error())
	}
	return err
}

func cloneMeta(meta map[string]any) map[string]any {
	if len(meta) == 0 {
		return nil
	}
	out := make(map[string]any, len(meta))
	for k, v := range meta {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		out[key] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func runRequestHasDirectTurnContent(req RunRequest) bool {
	return messageHasNonTextParts(req.CurrentMessage) || notesHaveFileReferences(req.AfterHistoryNotes)
}

func messageHasNonTextParts(msg *llm.Message) bool {
	if msg == nil {
		return false
	}
	for _, part := range msg.Parts {
		if strings.TrimSpace(part.Type) != "" && part.Type != llm.PartTypeText {
			return true
		}
	}
	return false
}

func isTaskFileReferencesPromptNote(content string) bool {
	trimmed := strings.TrimSpace(content)
	return strings.HasPrefix(trimmed, "## Task File References\n") && strings.Contains(trimmed, `"file_references"`)
}

func notesHaveFileReferences(notes []string) bool {
	for _, note := range notes {
		if isTaskFileReferencesPromptNote(note) {
			return true
		}
	}
	return false
}

func promptBlocksHaveFileReferences(blocks []agent.PromptBlock) bool {
	for _, block := range blocks {
		if isTaskFileReferencesPromptNote(block.Content) {
			return true
		}
	}
	return false
}

func imageToolRegistrationTask(task string, current *llm.Message) string {
	parts := []string{strings.TrimSpace(task)}
	if current != nil {
		if content := strings.TrimSpace(current.Content); content != "" {
			parts = append(parts, content)
		}
		for _, part := range current.Parts {
			if part.Type != llm.PartTypeText {
				continue
			}
			if text := strings.TrimSpace(part.Text); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

// rolePromptAugment adds a role's prompt to its subagent's system prompt; nil without one. It adds
// to the instructions and never to the tools.
func rolePromptAugment(role *agent.WorkerRole) PromptAugmentFunc {
	if role == nil {
		return nil
	}
	block := agent.RolePromptBlock(role.Name, role.Prompt)
	if block.Content == "" {
		return nil
	}
	return func(spec *agent.PromptSpec, _ *tools.Registry) {
		spec.Blocks = append(spec.Blocks, block)
	}
}
