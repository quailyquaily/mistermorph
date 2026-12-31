package ownertools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/toolparams"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

const (
	WorkThreadName = "work_thread"

	WorktreeInherit = "inherit"
	WorktreeNew     = "new"

	threadTitleMaxRunes = 80
	threadTaskMaxRunes  = 20000
)

// ThreadRequest is a work thread an owner run asks for: a new topic (TopicID "") named Title, or
// the existing topic TopicID, given Task to do in WorkspaceDir.
type ThreadRequest struct {
	TopicID      string
	Title        string
	Task         string
	WorkspaceDir string
	// Worktree selects whether a new thread runs directly in the target workspace ("", "inherit")
	// or provisions an isolated managed git worktree from it ("new").
	Worktree string
	// OriginTaskID is the origin topic's task whose run starts or continues the thread.
	OriginTaskID string
	// OriginTopicID is the topic whose run starts or continues the thread (Solo "_solo" or an
	// ordinary topic). Empty defaults to Solo in the starter.
	OriginTopicID string
	// Role is the ID of the role a new thread's avatar takes, with the avatars on a role set; ""
	// otherwise, and for an existing thread, which keeps who it is.
	Role string
	// RoleSetID, when non-empty, names the explicit role set Role was resolved from (e.g. "plugin:showcase").
	RoleSetID string
	// Coder optionally starts a new thread directly as a coding-CLI session ("codex", "claude", "agy", "grok", "copilot", "muse").
	Coder string
	// ModelProfile optionally assigns one of llm.profiles (or "default") to a new thread; "" leaves
	// the thread on its role's profile or the default route.
	ModelProfile string
}

// ThreadStarted is the thread's task as it was submitted.
type ThreadStarted struct {
	TopicID   string
	TaskID    string
	Title     string
	Workspace string
	Continued bool
	// Helper is the name the thread's avatar goes by when it took a role ("Builder"), else "".
	Helper string
	// ModelProfile is the model profile the thread runs on when one applies, else "".
	ModelProfile string
	// WorktreeDir and Branch report the managed git worktree provisioned when Worktree is "new".
	WorktreeDir string
	Branch      string
}

// ThreadStarter submits a work thread's task to the runtime's own task queue, records the thread's
// card in the origin topic, and returns without waiting for the task.
type ThreadStarter func(ctx context.Context, req ThreadRequest) (ThreadStarted, error)

// NewWorkThread returns work_thread for one Console owner chat run. It is always directly visible
// (Deferred() == false) and shares one byte-identical schema across Solo, ordinary topics, and work
// threads so every Console owner run shares the same cached tools prefix on every turn; calling it
// inside a work thread itself is refused at execution time.
func NewWorkThread(deps Deps, start ThreadStarter) *WorkThreadTool {
	d := deps
	return &WorkThreadTool{ownerTool: ownerTool{direct: true}, deps: &d, start: start}
}

// WorkThreadTool is work_thread.
type WorkThreadTool struct {
	ownerTool
	deps  *Deps
	start ThreadStarter
}

func (t *WorkThreadTool) Name() string { return WorkThreadName }
func (*WorkThreadTool) Deferred() bool { return false }

// CodeModeExcluded: starting a thread is a decision the model makes directly, one call at a time.
func (t *WorkThreadTool) CodeModeExcluded() bool { return true }

// CanStartWorkThread reports whether this run may start or continue a work thread (true in Solo
// and ordinary owner topics; false inside a work thread itself, where the tool stays listed for
// prompt-cache identity and Execute refuses the call).
func (t *WorkThreadTool) CanStartWorkThread() bool {
	return t != nil && t.start != nil && t.deps.checkCallerOrigin() == nil
}

func (t *WorkThreadTool) isSoloOrigin() bool {
	if t == nil || t.deps == nil {
		return true
	}
	caller := strings.TrimSpace(t.deps.CallerTopicID)
	return caller == "" || daemonruntime.IsSoloTopicID(caller)
}

func (t *WorkThreadTool) Description() string {
	return "Starts a work thread: a separate topic of the owner's, optionally bound to its own workspace, where a task you describe runs in the background while this topic stays free for the next message. " +
		"Available in Solo and ordinary Console topics; a work thread itself cannot start another work thread. " +
		"A work thread is an avatar, you yourself at work in a topic of your own: work the user asks for \"in an avatar\" goes here (a subagent, for a piece of this run's work, is spawn). " +
		"Use it for work with a goal of its own, work that needs its own project folder, or work that will take more than a short while (in Solo, including any single timed or slow command — such as a multi-second ping, watch/poll loop, benchmark, build, or download — or task that will block or wait more than ~15 seconds of wall-clock time). A new thread on the same model profile inherits this conversation's context; a thread on a different model profile, a direct coder thread, or a continued thread does not (it is told where it came from and can read that conversation with topic_read if needed). Either way, task must still clearly state what to do and report back. " +
		"Pass workspace_dir (from workspace_list, a folder inside one, or a folder the user named in this message) when the work belongs to a project folder — when project-folder work is ambiguous, ask the user instead of guessing; required for a new coding-CLI thread (coder). Omit workspace_dir when the work does not belong to any project folder (such as network checks, system commands, web research, or writing), or when continuing an existing thread with topic_id. " +
		"Pass worktree:\"new\" on a new thread to provision an isolated managed git worktree of the given (or caller's) workspace so parallel threads can edit without colliding. " +
		"Pass topic_id (from an earlier work_thread or topic_search) to give an existing thread more work (not this topic). " +
		"Pass model_profile (from list_model_profiles) to run a new thread on a different model, cheaper or stronger than this topic's: it holds for the thread's later tasks, cannot be combined with coder, and a thread continued with topic_id keeps its own. Without it a new thread runs on its role's model profile, else on the one this run is on. " +
		"It returns at once with the thread's topic and task IDs; the thread's card shows its state and its summary arrives in the calling topic when it ends, so do not wait for it. " +
		"When workspace_dir is given, the thread works in that workspace as its own, without a further approval for it: choosing the workspace is what authorizes it, so choose with care."
}

func (t *WorkThreadTool) supportsQualifiedRoles() bool {
	return t != nil && t.deps != nil && t.deps.ResolveQualifiedRole != nil
}

func (t *WorkThreadTool) ParameterSchema() string {
	properties := map[string]any{
		"title":         prop("string", "The thread's title, a few words naming the work. Required for a new thread."),
		"task":          prop("string", "What the thread should do: the goal, what to look at, and what to report back. A new thread on the same model profile inherits this conversation, but task must still state the work clearly; threads on another profile, direct coder threads, and continued threads need self-contained instructions."),
		"workspace_dir": prop("string", "Optional workspace folder for the thread (an absolute path or one starting with ~/): pass it when the work belongs to a project folder (required for a new coding-CLI thread); omit it for folderless background work (such as network checks, long commands, web research, or writing) or when continuing an existing thread with topic_id."),
		"topic_id":      prop("string", "An existing thread's topic ID, to give it more work instead of starting a new one."),
		"coder": map[string]any{
			"type":        "string",
			"enum":        []string{taskdomain.TopicCoderCodex, taskdomain.TopicCoderClaude, taskdomain.TopicCoderAgy, taskdomain.TopicCoderGrok, taskdomain.TopicCoderCopilot, taskdomain.TopicCoderMuse},
			"description": "Optional direct coding CLI ('codex', 'claude', 'agy', 'grok', 'copilot', or 'muse') for a new thread when the user explicitly asks to run a dedicated coding-CLI session. A role that runs on a coding agent starts such a thread on it without this.",
		},
		"model_profile": prop("string", "Optional model profile name (from list_model_profiles) to run the whole thread on a different model, cheaper or stronger than this topic's. Holds for the thread's later tasks, cannot be combined with coder, and a thread continued with topic_id keeps its own. Omit it to run a new thread on its role's model profile, else on the one this run is on."),
		"worktree": map[string]any{
			"type":        "string",
			"enum":        []string{WorktreeInherit, WorktreeNew},
			"description": "Optional workspace isolation mode for a new thread: 'inherit' (default) runs directly in the workspace; 'new' provisions an isolated managed git worktree and morph/* branch of workspace (or this topic's workspace when workspace_dir is omitted). Cannot be combined with topic_id.",
		},
	}
	roles := t.deps.threadRoles()
	switch {
	case t.supportsQualifiedRoles() && len(roles) > 0:
		properties["role"] = prop("string", fmt.Sprintf(
			"The role a new thread takes, chosen by what the work needs (either an active role ID listed below, or a qualified <set>/<role> reference such as plugin:<plugin>/<role>); it goes by the role's name and follows the role's own instructions. Roles: %s. Required for a new thread unless coder is set; a thread continued with topic_id keeps the role it has.",
			agent.RoleList(roles),
		))
	case t.supportsQualifiedRoles():
		properties["role"] = prop("string",
			"Optional qualified role (<set>/<role>, such as plugin:<plugin>/<role>) for a new thread; the thread's avatar goes by the role's name and follows the role's own instructions. Omit to start a thread without a role, or when continuing a thread with topic_id.",
		)
	case len(roles) > 0:
		role := agent.RoleParamSchema("a new thread", roles)
		role["description"] = role["description"].(string) + " Required for a new thread unless coder is set; a thread continued with topic_id keeps the role it has."
		properties["role"] = role
	}
	return schema(properties, "task")
}

func (t *WorkThreadTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	params, paramErr := toolparams.Normalize(t.Name(), params, nil)
	if paramErr != nil {
		return "", paramErr
	}

	if err := checkCall(ctx, t.Name(), t.deps); err != nil {
		return "", err
	}
	if err := t.deps.checkCallerOrigin(); err != nil {
		return "", err
	}
	if _, ok := params["model"]; ok {
		return "", fmt.Errorf("param model is not supported; use model_profile with a profile name, or omit it to use the thread's default model")
	}
	if err := rejectUnknown(params, "title", "task", "workspace_dir", "topic_id", "role", "coder", "model_profile", "worktree"); err != nil {
		return "", err
	}
	if t.start == nil {
		return "", errNotOwnerRun(t.Name())
	}
	task := stringParam(params, "task")
	if task == "" {
		return "", fmt.Errorf("task is required")
	}
	if utf8.RuneCountInString(task) > threadTaskMaxRunes {
		return "", fmt.Errorf("task is too long (at most %d characters)", threadTaskMaxRunes)
	}
	title := strings.Join(strings.Fields(stringParam(params, "title")), " ")
	if utf8.RuneCountInString(title) > threadTitleMaxRunes {
		title = string([]rune(title)[:threadTitleMaxRunes])
	}
	topicID := stringParam(params, "topic_id")
	if topicID == "" && title == "" {
		return "", fmt.Errorf("title is required for a new thread")
	}
	worktreeMode := ""
	if rawWorktree, hasWorktree := params["worktree"]; hasWorktree && rawWorktree != nil {
		wtStr, ok := rawWorktree.(string)
		if !ok {
			return "", fmt.Errorf("unsupported worktree %v (must be %q or %q)", rawWorktree, WorktreeInherit, WorktreeNew)
		}
		switch wtStr = strings.TrimSpace(wtStr); wtStr {
		case "", WorktreeInherit:
			worktreeMode = wtStr
		case WorktreeNew:
			worktreeMode = WorktreeNew
		default:
			return "", fmt.Errorf("unsupported worktree %q (must be %q or %q)", wtStr, WorktreeInherit, WorktreeNew)
		}
	}
	if worktreeMode == WorktreeNew && topicID != "" {
		return "", fmt.Errorf("worktree=%q cannot be combined with topic_id; an existing thread keeps its workspace", WorktreeNew)
	}
	coder := ""
	if rawCoder := stringParam(params, "coder"); rawCoder != "" {
		validCoder, ok := taskdomain.ValidTopicCoderBackend(rawCoder)
		if !ok {
			return "", fmt.Errorf("unsupported coder %q (must be codex, claude, agy, grok, copilot, or muse)", rawCoder)
		}
		coder = validCoder
	}
	modelProfile := stringParam(params, "model_profile")
	if modelProfile != "" && coder != "" {
		return "", fmt.Errorf("model_profile cannot be combined with coder; the coding CLI runs its own model")
	}
	// A new thread's avatar takes a role while the avatars are on a role set: a call without one,
	// or with one the set does not have, fails and is told the roles. An existing thread keeps
	// who it is, with the avatars on a name set a role is not used, and a direct coder thread does
	// not require an outer avatar role.
	roleID := ""
	roleSetID := ""
	rawRole := stringParam(params, "role")
	if topicID == "" && (strings.Contains(rawRole, "/") || strings.HasPrefix(rawRole, "plugin:")) {
		if !t.supportsQualifiedRoles() {
			return "", fmt.Errorf("qualified role resolution is unavailable")
		}
		resolvedSetID, role, err := t.deps.ResolveQualifiedRole(ctx, rawRole)
		if err != nil {
			return "", err
		}
		roleSetID = resolvedSetID
		roleID = role.ID
		if coder == "" && modelProfile == "" {
			if backend, isCoder := agent.RoleProfileCoder(role.ModelProfile); backend != "" {
				coder = backend
			} else if isCoder {
				return "", fmt.Errorf("the role %s is set to run on %q, which is neither a model profile nor a coding agent this runtime knows: pass coder or model_profile, or pick another role",
					rawRole, strings.TrimSpace(role.ModelProfile))
			}
		}
		if coder != "" && role.LimitsTools() {
			return "", fmt.Errorf("the role %s may only use these tools: %s. A coding CLI has its own tools, which cannot be limited, so a coder cannot take this role: omit coder (or pass model_profile) to run a model-backed thread, or pick another role",
				rawRole, strings.Join(role.Tools, ", "))
		}
	} else if roles := t.deps.threadRoles(); len(roles) > 0 && topicID == "" && (coder == "" || rawRole != "") {
		role, err := agent.PickRole(params, roles)
		if err != nil {
			return "", err
		}
		roleID = role.ID
		// A role on a coding agent ("coder:<backend>" as its model profile) starts a direct coder
		// thread on that agent, as a call with coder does, unless the call says otherwise: its own
		// coder or model_profile stands. One that names no coding agent this runtime knows is
		// neither a profile nor a coder, and the thread is not started on the default model in
		// its place.
		if coder == "" && modelProfile == "" {
			if backend, isCoder := agent.RoleProfileCoder(role.ModelProfile); backend != "" {
				coder = backend
			} else if isCoder {
				return "", fmt.Errorf("the role %s is set to run on %q, which is neither a model profile nor a coding agent this runtime knows: pass coder or model_profile, or pick another role",
					role.ID, strings.TrimSpace(role.ModelProfile))
			}
		}
		if coder != "" && role.LimitsTools() {
			return "", fmt.Errorf("the role %s may only use these tools: %s. A coding CLI has its own tools, which cannot be limited, so a coder cannot take this role: omit coder (or pass model_profile) to run a model-backed thread, or pick another role",
				role.ID, strings.Join(role.Tools, ", "))
		}
	} else if topicID == "" && rawRole != "" && t.supportsQualifiedRoles() {
		return "", fmt.Errorf("unknown role %q: no global role set is active; pass a qualified role <set>/<role> (such as plugin:<plugin>/<role>) or omit role", rawRole)
	}
	rawWorkspace := stringParam(params, "workspace_dir")
	var (
		dir string
		err error
	)
	if rawWorkspace == "" {
		if worktreeMode == WorktreeNew {
			dir, err = t.deps.callerWorkspace(ctx)
			if err != nil {
				return "", err
			}
		}
		if dir == "" && topicID == "" && coder != "" {
			return "", fmt.Errorf("workspace is required for a coding-CLI thread (%s): ask the user which project folder the work belongs to when it is not clear", coder)
		}
	} else {
		dir, err = t.deps.threadWorkspace(rawWorkspace, SteeredTextFromContext(ctx))
		if err != nil {
			return "", err
		}
	}
	if topicID != "" {
		if err := t.deps.checkThreadTopic(ctx, topicID, dir, coder, modelProfile); err != nil {
			return "", err
		}
	} else if modelProfile != "" {
		if err := t.deps.checkThreadModelProfile(modelProfile); err != nil {
			return "", err
		}
	}
	started, err := t.start(ctx, ThreadRequest{
		TopicID:       topicID,
		Title:         title,
		Task:          task,
		WorkspaceDir:  dir,
		Worktree:      worktreeMode,
		OriginTopicID: strings.TrimSpace(t.deps.CallerTopicID),
		OriginTaskID:  strings.TrimSpace(t.deps.RunID),
		Role:          roleID,
		RoleSetID:     roleSetID,
		Coder:         coder,
		ModelProfile:  modelProfile,
	})
	if err != nil {
		return "", err
	}
	note := "The thread runs in the background. Tell the user briefly what it does; its card in Solo shows its state, and its summary comes to Solo when it ends. Do not wait for it or check on it now."
	if !t.isSoloOrigin() {
		note = "The thread runs in the background. Tell the user briefly what it does; its card here shows its state, and its summary arrives here when it ends. Do not wait for it or check on it now."
	}
	out := map[string]any{
		"topic_id":  started.TopicID,
		"task_id":   started.TaskID,
		"title":     started.Title,
		"workspace": started.Workspace,
		"state":     daemonruntime.SoloThreadRunning,
		"continued": started.Continued,
		"note":      note,
	}
	if started.Helper != "" {
		out["works_as"] = started.Helper
	}
	if started.ModelProfile != "" {
		out["model_profile"] = started.ModelProfile
	}
	if started.WorktreeDir != "" {
		out["worktree_dir"] = started.WorktreeDir
	}
	if started.Branch != "" {
		out["branch"] = started.Branch
	}
	return result(out)
}

func (d *Deps) callerWorkspace(ctx context.Context) (string, error) {
	if d == nil {
		return "", nil
	}
	if d.TopicWorkspace != nil {
		caller := strings.TrimSpace(d.CallerTopicID)
		if caller == "" {
			caller = daemonruntime.ConsoleSoloTopicID
		}
		resolved, _, err := d.TopicWorkspace(ctx, caller)
		if err != nil {
			return "", err
		}
		if resolved = strings.TrimSpace(resolved); resolved != "" {
			return resolved, nil
		}
	}
	return strings.TrimSpace(d.DefaultWorkspaceDir), nil
}

// threadWorkspace checks a thread's workspace as workspace_use checks a switch: an existing folder
// the agent may use (not denied, not its state), and one it knows or the user named in this message.
// steered is a message the user sent while the task was running, when the call answers it: a
// folder named there counts like one named in the task's own message.
func (d *Deps) threadWorkspace(raw string, steered string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("workspace is required: ask the user which project folder the work belongs to when it is not clear")
	}
	target := pathutil.ExpandHomePath(raw)
	if !filepath.IsAbs(target) {
		return "", fmt.Errorf("workspace %q is not an absolute path; give the full path (see workspace_list)", raw)
	}
	dir, err := workspace.ValidateDir(target, nil)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("workspace dir is not readable: %s", dir)
	}
	if err := d.checkAllowedDir(dir, real); err != nil {
		return "", err
	}
	known, err := d.knownWorkspaces()
	if err != nil {
		return "", err
	}
	if !isKnownDir(known, dir, real) && !mentionsAnyPath(d.UserText+"\n"+steered, raw, dir, displayPath(dir, d.HomeDir)) {
		return "", fmt.Errorf("%s is not a workspace you know (see workspace_list) nor a folder the user named in this message; ask the user which workspace to use", displayPath(dir, d.HomeDir))
	}
	return dir, nil
}

func (d *Deps) checkThreadModelProfile(profile string) error {
	if d == nil || d.CheckThreadModelProfile == nil {
		return fmt.Errorf("model_profile selection is unavailable here")
	}
	return d.CheckThreadModelProfile(profile)
}

// checkCallerOrigin refuses calls from a work thread itself (no chains of threads), a deleted
// origin topic, or a reserved non-Solo/non-default system topic (Awareness, TODO, Agent Link).
func (d *Deps) checkCallerOrigin() error {
	if d == nil {
		return nil
	}
	caller := strings.TrimSpace(d.CallerTopicID)
	if caller == "" || daemonruntime.IsSoloTopicID(caller) {
		return nil
	}
	if caller != daemonruntime.ConsoleDefaultTopicID && daemonruntime.IsReservedTopicID(caller) {
		return errNotOwnerRun(WorkThreadName)
	}
	if d.Topics == nil {
		return nil
	}
	topic, ok := d.Topics.GetTopic(caller)
	if !ok || topic == nil {
		return nil
	}
	if topic.DeletedAt != nil {
		return fmt.Errorf("topic %s has been deleted; cannot start a work thread from it", caller)
	}
	if strings.TrimSpace(topic.StartedFrom) != "" {
		return fmt.Errorf("a work thread cannot start another work thread")
	}
	return nil
}

// checkThreadTopic refuses an existing topic work_thread may not give work to: one that is gone,
// the caller's own topic, one the runtime keeps for itself (Solo, Awareness, TODO items', agents'),
// or one that works in another workspace than the one asked for.
func (d *Deps) checkThreadTopic(ctx context.Context, topicID, dir, coder, modelProfile string) error {
	if daemonruntime.IsReservedTopicID(topicID) {
		return fmt.Errorf("%s is not a topic a work thread can run in; start a new thread instead", topicID)
	}
	if caller := strings.TrimSpace(d.CallerTopicID); caller != "" && caller == topicID {
		return fmt.Errorf("%s is the current topic; work_thread cannot target its own topic — do the work here or start a new thread", topicID)
	}
	if d.Topics == nil {
		return errNoStore
	}
	topic, ok := d.Topics.GetTopic(topicID)
	if !ok || topic == nil || topic.DeletedAt != nil || topic.ID != topicID {
		return fmt.Errorf("no topic %s", topicID)
	}
	if coder != "" {
		if topic.Coder == nil {
			return fmt.Errorf("topic %s is not a direct coder thread; omit coder to continue it, or start a new thread", topicID)
		}
		if topic.Coder.Backend != coder {
			return fmt.Errorf("topic %s runs %s, not %s; omit coder to continue it, or start a new thread", topicID, topic.Coder.Backend, coder)
		}
	}
	if modelProfile != "" {
		if topic.Coder != nil {
			return fmt.Errorf("topic %s is a direct coder thread (runs %s) and does not use a model_profile; omit model_profile to continue it, or start a new thread", topicID, topic.Coder.Backend)
		}
		assigned := strings.TrimSpace(topic.ModelProfile)
		if assigned == "" {
			return fmt.Errorf("topic %s has no assigned model_profile; omit model_profile to continue it, or start a new thread", topicID)
		}
		if assigned != modelProfile {
			return fmt.Errorf("topic %s runs on model_profile %q, not %q; omit model_profile to continue it, or start a new thread", topicID, assigned, modelProfile)
		}
	}
	if d.TopicWorkspace == nil || dir == "" {
		return nil
	}
	current, source, err := d.TopicWorkspace(ctx, topicID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(current) != "" && source != string(workspace.SourceDefault) && !sameRealDir(current, dir) {
		return fmt.Errorf("topic %s works in %s, not %s; pass its own workspace (or omit workspace_dir), or start a new thread for the other one", topicID, displayPath(current, d.HomeDir), displayPath(dir, d.HomeDir))
	}
	return nil
}

type steeredTextKey struct{}

// WithSteeredText gives the tool calls made under ctx the message they answer: one the user sent
// while the run's task was running (a steer reply's run). work_thread takes a folder named there as
// one the user named.
func WithSteeredText(ctx context.Context, text string) context.Context {
	if text = strings.TrimSpace(text); text == "" {
		return ctx
	}
	return context.WithValue(ctx, steeredTextKey{}, text)
}

// SteeredTextFromContext is the message given by WithSteeredText, or "".
func SteeredTextFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	text, _ := ctx.Value(steeredTextKey{}).(string)
	return text
}
