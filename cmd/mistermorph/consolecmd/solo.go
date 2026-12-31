package consolecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/pagination"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"github.com/quailyquaily/mistermorph/internal/solo"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/quailyquaily/mistermorph/llm"
)

// Solo is the owner's one pinned conversation with the agent (daemonruntime.ConsoleSoloTopicID).
// Its runs are owner chat runs with one tool more, work_thread, which starts work in an ordinary
// topic of its own (a work thread) with the workspace it needs, and returns at once. Solo keeps a
// card for each thread it started, following the thread's task, and gets the thread's summary
// when that task ends (daemonruntime.SoloThread records). Its replies carry the workspace they
// used and the threads and sources they touched (daemonruntime.SoloSource), from the run's own
// tool calls.

const (
	// soloSummaryRunes and soloCardSummaryRunes cut a thread's reply for its summary and its card.
	soloSummaryRunes     = 1500
	soloCardSummaryRunes = 600
)

// consoleSoloTopics is the topic reader of the Console's routes: the store, with Solo made on the
// first listing (or the first look at it), so every agent's Console shows it from the start.
// Solo is always first on the first page, however many topics were used since, and the pages
// after it leave it out.
type consoleSoloTopics struct {
	r *consoleLocalRuntime
}

func (t consoleSoloTopics) ListTopicsPage(opts daemonruntime.TopicListOptions) []daemonruntime.TopicInfo {
	// The Console's own list shows the incognito topics, which no tool of the agent's sees.
	opts.IncludeIncognito = true
	first := strings.TrimSpace(opts.Cursor) == ""
	if first {
		t.r.ensureSoloTopic()
	}
	// The route asks for one more than it shows and takes its next cursor from the last one shown,
	// so a pinned Solo needs at least one store topic after it on the page (Limit > 2).
	if opts.Limit <= 2 {
		return t.r.store.ListTopicsPage(opts)
	}
	items := t.r.store.ListTopicsPage(opts)
	out := make([]daemonruntime.TopicInfo, 0, len(items)+1)
	if first {
		solo, ok := t.r.store.GetTopic(daemonruntime.ConsoleSoloTopicID)
		if !ok || solo == nil {
			return items
		}
		out = append(out, *solo)
	}
	// Solo, wherever the store has it (even as the route's look-ahead), is only in front of the
	// first page; a page that loses it takes the store's next topic in its place.
	for _, item := range items {
		if !daemonruntime.IsSoloTopicID(item.ID) {
			out = append(out, item)
		}
	}
	if len(out) > opts.Limit {
		return out[:opts.Limit]
	}
	if len(out) < opts.Limit && len(items) == opts.Limit {
		last := items[len(items)-1]
		next := t.r.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 1, IncludeIncognito: true, Cursor: pagination.EncodeKeysetCursor(last.UpdatedAt, last.ID)})
		out = append(out, next...)
	}
	return out
}

func (t consoleSoloTopics) GetTopic(id string) (*daemonruntime.TopicInfo, bool) {
	if daemonruntime.IsSoloTopicID(id) {
		t.r.ensureSoloTopic()
	}
	return t.r.store.GetTopic(id)
}

// ensureSoloTopic makes Solo once per runtime: Solo cannot be deleted, so once made it stays.
func (r *consoleLocalRuntime) ensureSoloTopic() {
	if r == nil || r.store == nil || r.soloReady.Load() {
		return
	}
	if _, err := r.store.EnsureSoloTopic(); err != nil {
		r.currentLogger().Warn("console_solo_topic_create_failed", "error", err.Error())
		return
	}
	r.soloReady.Store(true)
}

// consoleSoloRun reports whether a Console task is a Solo run: the owner's chat run in Solo.
func consoleSoloRun(job consoleLocalTaskJob) bool {
	return daemonruntime.IsSoloTopicID(job.TopicID) && consoleOwnerChatRun(job)
}

// consoleSoloThreadTask reports whether a task is a work thread's task that Solo started.
func consoleSoloThreadTask(trigger daemonruntime.TaskTrigger) bool {
	return strings.TrimSpace(trigger.Event) == daemonruntime.SoloThreadTriggerEvent
}

// workThreadTaskWithOriginNote appends a short trailing note telling a work thread which topic
// (and task, when known) started it, and—for ordinary model-backed threads—how to read that
// conversation with topic_read when instructions leave out something it needs. It is the single
// point that constructs the origin note so per-thread context policies can switch it in one place.
func workThreadTaskWithOriginNote(task, originTopicID, originTaskID string, originExists, canReadOrigin bool) string {
	if strings.TrimSpace(task) == "" || !originExists {
		return task
	}
	originTopicID = strings.TrimSpace(originTopicID)
	if originTopicID == "" {
		return task
	}
	originTaskID = strings.TrimSpace(originTaskID)
	var note string
	if originTaskID != "" {
		note = fmt.Sprintf("Origin: topic %s, task %s.", originTopicID, originTaskID)
	} else {
		note = fmt.Sprintf("Origin: topic %s.", originTopicID)
	}
	if canReadOrigin {
		note += " If these instructions leave out something you need, read that conversation with topic_read (found with tool_search when it is not listed) before guessing or asking."
	}
	return strings.TrimRight(task, " \t\r\n") + "\n\n" + note
}

// workThreadOriginSnapshot captures the calling run's route, checkpoint, and rendered history
// (plus the calling turn's user message as a history record) so a newly created work thread on
// the same route can inherit a byte-identical cached prefix without reading live mutable state.
// LLMProfile is the model profile the calling run was submitted with, which a new thread that
// names none (and whose role names none) runs on. A run whose context cannot be inherited (an
// incognito one, or one whose checkpoint could not be read) has a snapshot without a prefix.
type workThreadOriginSnapshot struct {
	TopicID             string
	TaskID              string
	ConversationKey     string
	Scene               string
	Route               llmutil.ResolvedRoute
	Model               string
	LLMProfile          string
	Incognito           bool
	HasOriginCheckpoint bool
	OriginCheckpoint    agent.ContextCheckpoint
	PrefixMessages      []llm.Message
	PrefixBoundaries    []string
}

func sameWorkThreadRoute(originRoute llmutil.ResolvedRoute, originModel, originScene string, threadRoute llmutil.ResolvedRoute, threadModel, threadScene string) bool {
	if strings.TrimSpace(originScene) != "console.loop" || strings.TrimSpace(threadScene) != "console.loop" {
		return false
	}
	originProvider := strings.ToLower(strings.TrimSpace(originRoute.ClientConfig.Provider))
	threadProvider := strings.ToLower(strings.TrimSpace(threadRoute.ClientConfig.Provider))
	originModel = strings.TrimSpace(originModel)
	threadModel = strings.TrimSpace(threadModel)
	if originProvider == "" || originModel == "" {
		return false
	}
	if originProvider != threadProvider || originModel != threadModel {
		return false
	}
	if strings.TrimSpace(originRoute.ClientConfig.Endpoint) != strings.TrimSpace(threadRoute.ClientConfig.Endpoint) {
		return false
	}
	return true
}

// inheritedWorkThreadFoundTools are the tool_search tools the calling run's requests carry when it
// calls work_thread, as SaveFoundTools takes them: what the run found or used so far (recent),
// and what its conversation had found before (earlier). A new thread on the same route starts
// with them, so its tools match the calling run's cached prefix. A steer run reports no finds of
// its own (it runs on the task's prefix), so its thread takes the conversation's; a run without
// tool search gives none.
func inheritedWorkThreadFoundTools(ctx context.Context, checkpointRoot string, origin *workThreadOriginSnapshot, logger *slog.Logger) (recent, earlier []string) {
	if origin == nil {
		return nil, nil
	}
	recent, ok := agent.RunFoundTools(ctx)
	if !ok {
		return nil, nil
	}
	// The calling run's own finds are saved only when it ends, so the file still holds what the
	// run loaded when it was prepared.
	earlier, err := contextcheckpoint.LoadFoundTools(checkpointRoot, origin.ConversationKey)
	if err != nil {
		// The calling run could not read them either, and runs without them.
		if logger != nil {
			logger.Warn("console_work_thread_origin_found_tools_unreadable", "origin_topic_id", origin.TopicID, "error", err.Error())
		}
		earlier = nil
	}
	return recent, earlier
}

// currentWorkThreadOrigin is origin brought up to the origin conversation's checkpoint as stored
// now (workThreadOriginAfterCompaction). A checkpoint that cannot be read leaves origin as it is.
func (r *consoleLocalRuntime) currentWorkThreadOrigin(ctx context.Context, checkpointRoot string, origin *workThreadOriginSnapshot) *workThreadOriginSnapshot {
	if origin == nil || strings.TrimSpace(origin.ConversationKey) == "" {
		return origin
	}
	store, err := contextcheckpoint.NewFileStore(checkpointRoot, origin.ConversationKey)
	if err != nil {
		return origin
	}
	checkpoint, found, err := store.Load(ctx)
	if err != nil {
		r.currentLogger().Warn("console_work_thread_origin_checkpoint_load_failed", "topic_id", origin.TopicID, "error", err.Error())
		return origin
	}
	return workThreadOriginAfterCompaction(origin, checkpoint, found)
}

// workThreadOriginAfterCompaction is origin as the calling run sends it once it has compacted
// its context after the snapshot was taken: with the checkpoint that compaction wrote, and of the
// prefix only the messages after the one the checkpoint covers through. The snapshot itself is
// shared by every work_thread call of the run and is left as it is. origin is returned unchanged
// when the checkpoint is the snapshot's own, or covers through a message the prefix does not hold
// (the snapshot is then still a consistent one, of the run before that compaction).
func workThreadOriginAfterCompaction(origin *workThreadOriginSnapshot, checkpoint agent.ContextCheckpoint, found bool) *workThreadOriginSnapshot {
	if origin == nil || !found {
		return origin
	}
	if origin.HasOriginCheckpoint && origin.OriginCheckpoint.Revision == checkpoint.Revision {
		return origin
	}
	coveredThrough := strings.TrimSpace(checkpoint.CoveredThrough)
	covered := -1
	if coveredThrough != "" {
		for i := len(origin.PrefixBoundaries) - 1; i >= 0; i-- {
			if strings.TrimSpace(origin.PrefixBoundaries[i]) == coveredThrough {
				covered = i
				break
			}
		}
	}
	if covered < 0 || covered >= len(origin.PrefixMessages) {
		return origin
	}
	current := *origin
	current.HasOriginCheckpoint = true
	current.OriginCheckpoint = checkpoint
	current.PrefixMessages = append([]llm.Message(nil), origin.PrefixMessages[covered+1:]...)
	current.PrefixBoundaries = append([]string(nil), origin.PrefixBoundaries[covered+1:]...)
	return &current
}

// persistInheritedWorkThreadPrefix seeds a new thread's conversation from the calling run: its
// checkpoint and prefix, and the found tools its requests carry (recentFound ahead of
// earlierFound, as SaveFoundTools keeps them). After an error the caller resets the thread's
// conversation, which clears whatever was seeded.
func persistInheritedWorkThreadPrefix(ctx context.Context, checkpointRoot, threadConversationKey string, origin *workThreadOriginSnapshot, recentFound, earlierFound []string) error {
	if origin == nil || len(origin.PrefixMessages) == 0 {
		return fmt.Errorf("origin prefix is empty")
	}
	if len(recentFound)+len(earlierFound) > 0 {
		if err := contextcheckpoint.SaveFoundTools(checkpointRoot, threadConversationKey, recentFound, earlierFound); err != nil {
			return fmt.Errorf("seed thread found tools: %w", err)
		}
	}
	if origin.HasOriginCheckpoint {
		if err := contextcheckpoint.SeedWorkThreadCheckpoint(ctx, checkpointRoot, threadConversationKey, origin.OriginCheckpoint); err != nil {
			return fmt.Errorf("seed thread checkpoint: %w", err)
		}
	}
	prefix := contextcheckpoint.WorkThreadPrefix{
		Version:              1,
		Messages:             append([]llm.Message(nil), origin.PrefixMessages...),
		Boundaries:           append([]string(nil), origin.PrefixBoundaries...),
		SeededCheckpoint:     origin.HasOriginCheckpoint,
		SeededCoveredThrough: strings.TrimSpace(origin.OriginCheckpoint.CoveredThrough),
		OriginTopicID:        strings.TrimSpace(origin.TopicID),
		OriginTaskID:         strings.TrimSpace(origin.TaskID),
		Provider:             strings.TrimSpace(origin.Route.ClientConfig.Provider),
		Model:                strings.TrimSpace(origin.Model),
	}
	if err := contextcheckpoint.SaveWorkThreadPrefix(checkpointRoot, threadConversationKey, prefix); err != nil {
		return fmt.Errorf("save thread prefix: %w", err)
	}
	return nil
}

// startSoloThread is work_thread's starter without an active calling run snapshot (direct/test callers).
func (r *consoleLocalRuntime) startSoloThread(ctx context.Context, req ownertools.ThreadRequest) (ownertools.ThreadStarted, error) {
	return r.startSoloThreadWithOrigin(ctx, req, nil)
}

// startSoloThreadWithOrigin is work_thread's starter: it records the thread's task in its topic
// (a new one named for the work, or the existing one), seeds an inherited prefix when a new
// model-backed thread matches the calling run's route (otherwise appending the FT335 origin note),
// records the thread's card in the origin topic (Solo or an ordinary owner topic), then hands the
// task to the queue like any Console task. It does not wait for the task.
func (r *consoleLocalRuntime) startSoloThreadWithOrigin(ctx context.Context, req ownertools.ThreadRequest, originSnap *workThreadOriginSnapshot) (ownertools.ThreadStarted, error) {
	if r == nil || r.store == nil {
		return ownertools.ThreadStarted{}, fmt.Errorf("console runtime is not initialized")
	}
	originTopicID := strings.TrimSpace(req.OriginTopicID)
	if originTopicID == "" {
		originTopicID = daemonruntime.ConsoleSoloTopicID
	}
	if err := r.store.ValidateThreadOrigin(originTopicID); err != nil {
		return ownertools.ThreadStarted{}, err
	}
	if daemonruntime.IsSoloTopicID(originTopicID) {
		r.ensureSoloTopic()
	}
	generation, err := r.captureGeneration()
	if err != nil {
		return ownertools.ThreadStarted{}, err
	}
	releaseGeneration := true
	defer func() {
		if releaseGeneration {
			generation.release()
		}
	}()
	reqCoder := strings.ToLower(strings.TrimSpace(req.Coder))
	reqModelProfile := strings.TrimSpace(req.ModelProfile)
	if reqCoder != "" && reqModelProfile != "" {
		return ownertools.ThreadStarted{}, fmt.Errorf("model_profile cannot be combined with coder; the coding CLI runs its own model")
	}
	topicID := strings.TrimSpace(req.TopicID)
	continued := topicID != ""
	var (
		resolvedQualifiedRole *resolvedTopicCreationRole
	)
	if !continued {
		if setID := strings.TrimSpace(req.RoleSetID); setID != "" {
			resolved, roleErr := resolveExplicitTopicRole(ctx, generation, setID+"/"+strings.TrimSpace(req.Role), reqCoder, reqModelProfile)
			if roleErr != nil {
				return ownertools.ThreadStarted{}, roleErr
			}
			resolvedQualifiedRole = &resolved
			if reqCoder == "" && resolved.Coder != "" {
				reqCoder = resolved.Coder
			}
		} else if rawRole := strings.TrimSpace(req.Role); rawRole != "" {
			if set := rolesets.PickFrom(generation.reader, rolesets.AvatarConfigKey).Set(); set != nil {
				if reqCoder != "" {
					if _, roleErr := resolveExplicitTopicRole(ctx, generation, rawRole, reqCoder, ""); roleErr != nil {
						return ownertools.ThreadStarted{}, roleErr
					}
				} else if reqModelProfile == "" {
					if found, ok := set.Role(rawRole); ok {
						if _, isCoder := agent.RoleProfileCoder(found.ModelProfile); isCoder {
							resolved, roleErr := resolveExplicitTopicRole(ctx, generation, rawRole, "", "")
							if roleErr != nil {
								return ownertools.ThreadStarted{}, roleErr
							}
							reqCoder = resolved.Coder
						}
					}
				}
			}
		}
	}
	if !canSubmitGeneration(generation) && reqCoder == "" && !r.isDirectCoderTopic(topicID) {
		return ownertools.ThreadStarted{}, fmt.Errorf("the runtime cannot run tasks now")
	}
	title := strings.TrimSpace(req.Title)
	worktreeMode := strings.TrimSpace(req.Worktree)
	switch worktreeMode {
	case "", ownertools.WorktreeInherit:
	case ownertools.WorktreeNew:
		if continued {
			return ownertools.ThreadStarted{}, fmt.Errorf("worktree=%q cannot be combined with topic_id; an existing thread keeps its workspace", ownertools.WorktreeNew)
		}
	default:
		return ownertools.ThreadStarted{}, fmt.Errorf("unsupported worktree %q (must be %q or %q)", worktreeMode, ownertools.WorktreeInherit, ownertools.WorktreeNew)
	}
	if !continued && reqCoder == "" && reqModelProfile != "" {
		if err := validateThreadModelProfile(generation, reqModelProfile); err != nil {
			return ownertools.ThreadStarted{}, err
		}
	}
	var createdWorktree workspace.ManagedWorktree
	worktreeAdopted := false
	defer func() {
		if worktreeAdopted || createdWorktree.ID == "" {
			return
		}
		if wsStore := r.currentWorkspaceStore(); wsStore != nil {
			if rmErr := wsStore.RemoveWorktree(context.Background(), createdWorktree.ID, workspace.RemoveWorktreeOptions{Force: true}); rmErr != nil {
				r.currentLogger().Warn("console_worktree_rollback_failed", "worktree_id", createdWorktree.ID, "error", rmErr.Error())
			}
		}
	}()
	if worktreeMode == ownertools.WorktreeNew {
		srcDir := strings.TrimSpace(req.WorkspaceDir)
		if srcDir == "" {
			defaultWS := ""
			if generation.reader != nil {
				defaultWS = strings.TrimSpace(generation.reader.GetString("workspace_dir"))
			}
			if res, wsErr := r.workspaceForTopic(ctx, originTopicID, defaultWS); wsErr == nil && strings.TrimSpace(res.WorkspaceDir) != "" {
				srcDir = strings.TrimSpace(res.WorkspaceDir)
			} else if defaultWS != "" {
				srcDir = defaultWS
			}
		}
		if srcDir == "" {
			return ownertools.ThreadStarted{}, fmt.Errorf("worktree=new needs a git workspace")
		}
		wsStore := r.currentWorkspaceStore()
		if wsStore == nil {
			return ownertools.ThreadStarted{}, fmt.Errorf("workspace store is not configured")
		}
		wt, wtErr := wsStore.CreateWorktree(ctx, workspace.CreateWorktreeOptions{
			SourceDir:   srcDir,
			OriginScope: buildConsoleConversationKey(originTopicID),
			Title:       title,
		})
		if wtErr != nil {
			return ownertools.ThreadStarted{}, wtErr
		}
		createdWorktree = wt
		req.WorkspaceDir = wt.WorkspaceDir
	}
	createdTopic := false
	var avatar *daemonruntime.TopicAvatar
	var threadCoder string
	isDirectCoder := reqCoder != ""
	if continued {
		if topicID == originTopicID {
			return ownertools.ThreadStarted{}, fmt.Errorf("%s is the current topic; work_thread cannot target its own topic — do the work here or start a new thread", topicID)
		}
		topic, ok := r.store.GetTopic(topicID)
		if !ok || topic == nil || topic.DeletedAt != nil {
			return ownertools.ThreadStarted{}, fmt.Errorf("no topic %s", topicID)
		}
		if reqModelProfile != "" {
			if topic.Coder != nil {
				return ownertools.ThreadStarted{}, fmt.Errorf("topic %s is a direct coder thread (runs %s) and does not use a model_profile; omit model_profile to continue it, or start a new thread", topicID, topic.Coder.Backend)
			}
			assigned := strings.TrimSpace(topic.ModelProfile)
			if assigned == "" {
				return ownertools.ThreadStarted{}, fmt.Errorf("topic %s has no assigned model_profile; omit model_profile to continue it, or start a new thread", topicID)
			}
			if assigned != reqModelProfile {
				return ownertools.ThreadStarted{}, fmt.Errorf("topic %s runs on model_profile %q, not %q; omit model_profile to continue it, or start a new thread", topicID, assigned, reqModelProfile)
			}
		}
		if strings.TrimSpace(topic.Title) != "" {
			title = strings.TrimSpace(topic.Title)
		}
		avatar = topic.Avatar
		isDirectCoder = topic.Coder != nil
		if topic.Coder != nil {
			threadCoder = topic.Coder.Backend
		}
	} else if reqCoder != "" {
		threadCoder = reqCoder
		resolvedDir, _, dirErr := r.resolveDirectCoderWorkspaceDir(generation, "", req.WorkspaceDir)
		if dirErr != nil {
			return ownertools.ThreadStarted{}, dirErr
		}
		req.WorkspaceDir = resolvedDir
		var (
			topic daemonruntime.TopicInfo
			err   error
		)
		if resolvedQualifiedRole != nil {
			topic, err = r.store.CreateTopicWithOptions(daemonruntime.TopicCreateOptions{
				Title:           title,
				TitleCustomized: title != "",
				StartedFrom:     originTopicID,
				RoleSetID:       resolvedQualifiedRole.SetID,
				Role:            resolvedQualifiedRole.AvatarRole,
				Coder: &daemonruntime.TopicCoder{
					Backend:         reqCoder,
					WorkspaceDir:    resolvedDir,
					BypassApprovals: consoleDefaultCoderBypassApprovals(generation.reader, reqCoder),
					RoleGiven:       true,
				},
			})
		} else {
			topic, err = r.store.CreateCoderTopic(title, originTopicID, req.Role, daemonruntime.TopicCoder{
				Backend:         reqCoder,
				WorkspaceDir:    resolvedDir,
				BypassApprovals: consoleDefaultCoderBypassApprovals(generation.reader, reqCoder),
			})
		}
		if err != nil {
			return ownertools.ThreadStarted{}, err
		}
		topicID = topic.ID
		createdTopic = true
		avatar = topic.Avatar
		isDirectCoder = true
	} else {
		var (
			topic daemonruntime.TopicInfo
			err   error
		)
		if resolvedQualifiedRole != nil {
			assignedProfile := resolvedQualifiedRole.ModelProfile
			if assignedProfile == "" {
				runProfile := ""
				if originSnap != nil {
					runProfile = originSnap.LLMProfile
				}
				assignedProfile = r.inheritedThreadModelProfile(generation, originTopicID, runProfile)
			}
			topic, err = r.store.CreateTopicWithOptions(daemonruntime.TopicCreateOptions{
				Title:           title,
				TitleCustomized: title != "",
				StartedFrom:     originTopicID,
				ModelProfile:    assignedProfile,
				RoleSetID:       resolvedQualifiedRole.SetID,
				Role:            resolvedQualifiedRole.AvatarRole,
			})
		} else {
			// The thread's profile, stored with its topic for every task in it: the call's own, else
			// (unless the thread's role names a usable one, which then holds without being stored) the
			// calling run's or the origin topic's. Without any, the thread runs on the default route.
			assignedProfile := reqModelProfile
			if reqModelProfile != "" {
				if err := validateThreadModelProfile(generation, reqModelProfile); err != nil {
					return ownertools.ThreadStarted{}, err
				}
			} else if role, roleProfile, unavailable := newThreadRoleModelProfile(generation, req.Role); roleProfile == "" {
				runProfile := ""
				if originSnap != nil {
					runProfile = originSnap.LLMProfile
				}
				assignedProfile = r.inheritedThreadModelProfile(generation, originTopicID, runProfile)
				// With an inherited profile stored, the thread's tasks no longer look at its role's.
				if unavailable != "" && assignedProfile != "" {
					r.currentLogger().Warn("console_thread_role_model_profile_unavailable", "origin_topic_id", originTopicID, "role", role.ID, "model_profile", unavailable)
				}
			}
			topic, err = r.store.CreateThreadTopicWithModelProfile(title, originTopicID, req.Role, assignedProfile)
		}
		if err != nil {
			return ownertools.ThreadStarted{}, err
		}
		topicID = topic.ID
		createdTopic = true
		avatar = topic.Avatar
		isDirectCoder = false
	}
	if createdWorktree.ID != "" {
		if wsStore := r.currentWorkspaceStore(); wsStore != nil {
			if setErr := wsStore.SetWorktreeOriginScope(createdWorktree.ID, buildConsoleConversationKey(topicID)); setErr != nil {
				r.currentLogger().Warn("console_worktree_scope_update_failed", "worktree_id", createdWorktree.ID, "topic_id", topicID, "error", setErr.Error())
			}
		}
	}
	originExists := false
	if originTopicID != "" {
		if origin, ok := r.store.GetTopic(originTopicID); ok && origin != nil && origin.DeletedAt == nil && origin.ID == originTopicID {
			originExists = true
		}
	}
	baseTask := req.Task
	if createdWorktree.ID != "" {
		worktreeNote := fmt.Sprintf("[Worktree: %s on branch %s]", createdWorktree.WorkspaceDir, createdWorktree.Branch)
		if !strings.Contains(baseTask, worktreeNote) {
			baseTask = worktreeNote + "\n\n" + strings.TrimLeft(baseTask, " \t\r\n")
		}
	}
	var (
		preTaskID     string
		threadProfile string
	)
	inherited := false
	if !continued && !isDirectCoder && originSnap != nil && !originSnap.Incognito && !r.store.TopicIncognito(originTopicID) && len(originSnap.PrefixMessages) > 0 {
		// Pre-generate the task ID so weighted route selection and every admission input
		// (profile, privacy flag, /think purpose) match acceptTaskWithOptions exactly.
		// workThreadTaskWithOriginNote only appends a trailing note, so /think extraction
		// on baseTask matches the admitted taskText whether or not inheritance succeeds.
		preTaskID = r.nextConsoleTaskID(time.Now().UTC())
		threadRoute, threadModel, resolvedProfile, routeErr := r.resolveTaskAdmissionRoute(generation, chatcommands.ParseTaskOperation(baseTask).Kind == chatcommands.Think, "", "", topicID, preTaskID)
		if routeErr != nil {
			r.currentLogger().Warn("console_work_thread_route_resolve_failed", "topic_id", topicID, "origin_topic_id", originTopicID, "error", routeErr.Error())
		} else {
			threadProfile = resolvedProfile
			if sameWorkThreadRoute(originSnap.Route, originSnap.Model, originSnap.Scene, threadRoute, threadModel, "console.loop") {
				threadConversationKey := buildConsoleConversationKey(topicID)
				checkpointRoot := generation.paths.CheckpointRoot
				// The calling run may have compacted since it took the snapshot (before its first
				// request, once the conversation reached the trigger): the thread inherits what
				// the run sends now.
				origin := r.currentWorkThreadOrigin(ctx, checkpointRoot, originSnap)
				// A checkpoint that covers the calling message too leaves no prefix to hand over.
				if len(origin.PrefixMessages) > 0 {
					recentFound, earlierFound := inheritedWorkThreadFoundTools(ctx, checkpointRoot, origin, r.currentLogger())
					if err := persistInheritedWorkThreadPrefix(ctx, checkpointRoot, threadConversationKey, origin, recentFound, earlierFound); err != nil {
						r.currentLogger().Warn("console_work_thread_prefix_save_failed", "topic_id", topicID, "origin_topic_id", originTopicID, "error", err.Error())
						_ = contextcheckpoint.Reset(ctx, checkpointRoot, threadConversationKey)
					} else {
						inherited = true
					}
				}
			}
		}
	}
	taskText := baseTask
	if !inherited {
		taskText = workThreadTaskWithOriginNote(baseTask, originTopicID, req.OriginTaskID, originExists, !isDirectCoder)
	}
	trigger := daemonruntime.TaskTrigger{Source: "ui", Event: daemonruntime.SoloThreadTriggerEvent, Ref: consoleChatTriggerRef}
	job, resp, _, err := r.acceptTaskWithOptions(generation, taskText, "", threadProfile, consoleDefaultTimeoutFromReader(generation.reader), topicID, "", req.WorkspaceDir, nil, trigger, acceptTaskOptions{taskID: preTaskID})
	if err != nil {
		if createdTopic {
			if _, delErr := r.deleteTopic(topicID); delErr != nil {
				r.currentLogger().Warn("console_solo_thread_topic_cleanup_failed", "topic_id", topicID, "error", delErr.Error())
			}
		}
		if errors.Is(err, daemonruntime.ErrTopicBusy) {
			return ownertools.ThreadStarted{}, fmt.Errorf("topic %s is still working on something; wait for it, or start a new thread", topicID)
		}
		return ownertools.ThreadStarted{}, err
	}
	worktreeAdopted = true
	cardWorkspaceDir := ""
	if strings.TrimSpace(req.WorkspaceDir) != "" || isDirectCoder {
		cardWorkspaceDir = job.WorkspaceDir
	} else if wsStore := r.currentWorkspaceStore(); wsStore != nil {
		if attached, lookErr := workspace.LookupWorkspaceDir(wsStore, buildConsoleConversationKey(topicID)); lookErr == nil && strings.TrimSpace(attached) != "" {
			cardWorkspaceDir = attached
		}
	}
	display := ownertools.DisplayPath(cardWorkspaceDir, workspace.HostHomeDir())
	started := ownertools.ThreadStarted{
		TopicID:      topicID,
		TaskID:       job.TaskID,
		Title:        title,
		Workspace:    display,
		Continued:    continued,
		ModelProfile: job.LLMProfile,
		WorktreeDir:  createdWorktree.WorktreeDir,
		Branch:       createdWorktree.Branch,
	}
	if avatar != nil && avatar.HasRole() {
		started.Helper = avatar.Name
	}
	if err := r.writeSoloThreadCard(daemonruntime.SoloThread{
		Kind:          daemonruntime.SoloRecordCard,
		TopicID:       topicID,
		TaskID:        job.TaskID,
		Title:         title,
		Workspace:     display,
		WorkspaceDir:  cardWorkspaceDir,
		OriginTaskID:  strings.TrimSpace(req.OriginTaskID),
		OriginTopicID: originTopicID,
		ModelProfile:  job.LLMProfile,
		Coder:         threadCoder,
		State:         daemonruntime.SoloThreadRunning,
		StartedAt:     job.CreatedAt.UTC().Format(time.RFC3339),
		Continued:     continued,
		Avatar:        avatar,
	}); err != nil {
		// Without its card the thread would run unseen from its origin topic: it does not start.
		_ = runtimecore.MarkTaskFailed(r.store, job.TaskID, "Could not record the thread: "+err.Error(), false)
		return ownertools.ThreadStarted{}, err
	}
	// The thread's task outlives the origin run that started it.
	_, transferred, err := r.publishAcceptedTask(context.Background(), job, resp)
	if transferred {
		releaseGeneration = false
	}
	if err != nil {
		r.syncSoloThread(job.TaskID)
		return ownertools.ThreadStarted{}, err
	}
	return started, nil
}

// soloRecordInfo is a work thread record as a finished task of its origin topic (Solo or an
// ordinary owner topic), its text what the agent reads of it in that topic's history.
func soloRecordInfo(id string, rec daemonruntime.SoloThread, text string, at time.Time, userDisplayName string) daemonruntime.TaskInfo {
	originTopicID := rec.OriginTopic()
	at = at.UTC()
	finished := at
	return daemonruntime.TaskInfo{
		ID:         id,
		Status:     daemonruntime.TaskDone,
		TopicID:    originTopicID,
		CreatedAt:  at,
		StartedAt:  &finished,
		FinishedAt: &finished,
		Result:     soloRecordResult(rec, text),
		Conversation: runtimecore.ConversationWithAudience(runtimecore.BuildTaskConversation(
			buildConsoleConversationKey(originTopicID),
			"private",
			consoleParticipantKey,
			userDisplayName,
			"",
			nil,
		), audience.Owner()),
	}
}

func soloRecordResult(rec daemonruntime.SoloThread, text string) map[string]any {
	return map[string]any{
		"final":                           map[string]any{"output": strings.TrimSpace(text)},
		daemonruntime.SoloThreadResultKey: rec,
	}
}

func soloCardText(rec daemonruntime.SoloThread) string {
	verb := "Started work thread"
	if rec.Continued {
		verb = "Gave more work to thread"
	}
	meta := fmt.Sprintf("topic %s", rec.TopicID)
	if ws := strings.TrimSpace(rec.Workspace); ws != "" {
		meta += ", workspace " + ws
	}
	if profile := strings.TrimSpace(rec.ModelProfile); profile != "" {
		meta += ", model_profile " + profile
	}
	text := fmt.Sprintf("%s %q (%s).", verb, rec.Title, meta)
	switch rec.State {
	case daemonruntime.SoloThreadWaiting:
		text += " It waits for the user's approval in the thread."
	case daemonruntime.SoloThreadDone, daemonruntime.SoloThreadFailed, daemonruntime.SoloThreadCanceled:
		text += " It ended: " + rec.State + "."
	}
	return text
}

func (r *consoleLocalRuntime) writeSoloThreadCard(rec daemonruntime.SoloThread) error {
	r.soloMu.Lock()
	defer r.soloMu.Unlock()
	info := soloRecordInfo(daemonruntime.SoloThreadCardID(rec.TaskID), rec, soloCardText(rec), time.Now(), r.consoleUserDisplayName())
	return r.store.UpsertWithTrigger(info, daemonruntime.TaskTrigger{Source: "ui", Event: "solo_thread_card", Ref: rec.TopicID}, "")
}

// observeSoloThreadTask follows the tasks of work threads Solo started: each change of status
// updates the thread's card, and the end brings its summary. It runs under the store's lock, so
// the update runs on its own.
func (r *consoleLocalRuntime) observeSoloThreadTask(previous, next daemonruntime.TaskInfo, trigger daemonruntime.TaskTrigger) {
	if r == nil || !consoleSoloThreadTask(trigger) || previous.Status == next.Status || strings.TrimSpace(next.ID) == "" {
		return
	}
	r.soloSyncs.Add(1)
	go func() {
		defer r.soloSyncs.Done()
		r.syncSoloThread(next.ID)
	}()
}

// syncSoloThread brings a thread's card up to its task's state and, once the task has ended,
// posts the thread's summary to its origin topic (Solo or an ordinary topic): once, whatever calls
// it again (a later update, the check after a restart).
func (r *consoleLocalRuntime) syncSoloThread(taskID string) {
	if r == nil || r.store == nil {
		return
	}
	taskID = strings.TrimSpace(taskID)
	r.soloMu.Lock()
	defer r.soloMu.Unlock()
	cardID := daemonruntime.SoloThreadCardID(taskID)
	card, ok := r.store.Get(cardID)
	if !ok || card == nil {
		return
	}
	rec, ok := solo.ThreadOf(*card)
	if !ok {
		return
	}
	originTopicID := rec.OriginTopic()
	if card.TopicID != originTopicID {
		return
	}
	if origin, ok := r.store.GetTopic(originTopicID); ok && origin != nil && origin.DeletedAt != nil {
		return
	}
	task, found := r.store.Get(taskID)
	state := daemonruntime.SoloThreadFailed
	if found && task != nil {
		state = daemonruntime.SoloThreadStateOf(task.Status)
	}
	ended := daemonruntime.SoloThreadStateEnded(state)
	// What the task's result kept of its workers (at a pause or its end) joins what the card has;
	// a worker still marked live when the task ended took the task's ending with it.
	participants, omitted := rec.Participants, rec.ParticipantsOmitted
	if found && task != nil {
		recorded, recordedOmitted := soloParticipantsOfResult(task.Result)
		participants, omitted = daemonruntime.MergeSoloParticipants(participants, omitted, recorded, recordedOmitted)
	}
	participants = daemonruntime.EndSoloParticipants(participants, state)
	participantsChanged := omitted != rec.ParticipantsOmitted || !daemonruntime.SoloParticipantsEqual(participants, rec.Participants)
	rec.Participants, rec.ParticipantsOmitted = participants, omitted
	if rec.State != state || participantsChanged {
		changedState := rec.State != state
		rec.State = state
		if ended && changedState {
			finished := time.Now().UTC()
			if found && task != nil && task.FinishedAt != nil {
				finished = task.FinishedAt.UTC()
			}
			rec.FinishedAt = finished.Format(time.RFC3339)
			rec.Summary = solo.CutRunes(soloThreadOutcome(task, found), soloCardSummaryRunes)
		}
		if err := r.store.Update(cardID, func(info *daemonruntime.TaskInfo) {
			info.Result = soloRecordResult(rec, soloCardText(rec))
		}); err != nil {
			r.currentLogger().Warn("console_solo_card_update_failed", "task_id", taskID, "error", err.Error())
			return
		}
	}
	if ended {
		r.postSoloSummaryLocked(rec, task, found)
	}
}

// soloParticipantsOfActivity is who a task's activity says worked on it: each worker's identity,
// kind and status, and nothing else of it (its task, output, result and processes stay in the
// thread). The second result counts the workers the activity no longer lists.
func soloParticipantsOfActivity(progress *consoleActivityProgress) ([]daemonruntime.SoloParticipant, int) {
	if progress == nil {
		return nil, 0
	}
	raw := make([]daemonruntime.SoloParticipant, 0, len(progress.Workers))
	for _, worker := range progress.Workers {
		raw = append(raw, daemonruntime.SoloParticipant{
			ID:                worker.ID,
			Name:              worker.Name,
			NameSet:           worker.NameSet,
			NameIndex:         worker.NameIndex,
			RoleSet:           worker.RoleSet,
			Role:              worker.Role,
			Coder:             worker.Coder,
			ProfileImageIndex: worker.ProfileImageIndex,
			Kind:              worker.Kind,
			Status:            worker.Status,
		})
	}
	out, cut := daemonruntime.NormalizeSoloParticipants(raw)
	return out, max(0, progress.WorkersOmitted) + cut
}

// soloParticipantsOfResult is soloParticipantsOfActivity for a stored task's result, whether it
// is still the run's own value or was read back from the store.
func soloParticipantsOfResult(result any) ([]daemonruntime.SoloParticipant, int) {
	values, ok := result.(map[string]any)
	if !ok || values["activity"] == nil {
		return nil, 0
	}
	if progress, ok := values["activity"].(*consoleActivityProgress); ok {
		return soloParticipantsOfActivity(progress)
	}
	raw, err := json.Marshal(values["activity"])
	if err != nil {
		return nil, 0
	}
	// Only a worker's identity, kind and status are read: SoloParticipant has no other field.
	var activity struct {
		Workers        []daemonruntime.SoloParticipant `json:"workers"`
		WorkersOmitted int                             `json:"workers_omitted"`
	}
	if json.Unmarshal(raw, &activity) != nil {
		return nil, 0
	}
	out, cut := daemonruntime.NormalizeSoloParticipants(activity.Workers)
	return out, max(0, activity.WorkersOmitted) + cut
}

// soloParticipantFeed follows a running work thread task's activity for its card: the card is
// written when who works on the task, or how one of them is doing, changed, and not otherwise
// (most activity updates are a worker's output).
type soloParticipantFeed struct {
	r      *consoleLocalRuntime
	taskID string

	mu      sync.Mutex
	seen    bool
	latest  []daemonruntime.SoloParticipant
	omitted int
}

// newSoloParticipantFeed is the feed of job's task, or nil when Solo did not start it.
func (r *consoleLocalRuntime) newSoloParticipantFeed(job consoleLocalTaskJob) *soloParticipantFeed {
	if r == nil || r.store == nil || !consoleSoloThreadTask(job.Trigger) || strings.TrimSpace(job.TaskID) == "" {
		return nil
	}
	return &soloParticipantFeed{r: r, taskID: strings.TrimSpace(job.TaskID)}
}

// activityUpdated takes the task's activity as it changes.
func (f *soloParticipantFeed) activityUpdated(progress *consoleActivityProgress) {
	if f == nil {
		return
	}
	participants, omitted := soloParticipantsOfActivity(progress)
	f.mu.Lock()
	if (f.seen || len(participants) == 0 && omitted == 0) && omitted == f.omitted && daemonruntime.SoloParticipantsEqual(participants, f.latest) {
		f.mu.Unlock()
		return
	}
	f.seen, f.latest, f.omitted = true, participants, omitted
	f.mu.Unlock()
	// The card takes the feed's latest reading when its turn comes, so two updates that cross
	// cannot leave the older one on the card.
	f.r.writeSoloThreadParticipants(f.taskID, func() ([]daemonruntime.SoloParticipant, int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.latest, f.omitted
	})
}

// writeSoloThreadParticipants brings a thread's card up to a reading of its task's workers; a
// reading that changes nothing on the card writes nothing.
func (r *consoleLocalRuntime) writeSoloThreadParticipants(taskID string, reading func() ([]daemonruntime.SoloParticipant, int)) {
	r.soloMu.Lock()
	defer r.soloMu.Unlock()
	cardID := daemonruntime.SoloThreadCardID(taskID)
	card, ok := r.store.Get(cardID)
	if !ok || card == nil {
		return
	}
	rec, ok := solo.ThreadOf(*card)
	if !ok {
		return
	}
	originTopicID := rec.OriginTopic()
	if card.TopicID != originTopicID {
		return
	}
	if origin, ok := r.store.GetTopic(originTopicID); ok && origin != nil && origin.DeletedAt != nil {
		return
	}
	more, moreOmitted := reading()
	participants, omitted := daemonruntime.MergeSoloParticipants(rec.Participants, rec.ParticipantsOmitted, more, moreOmitted)
	participants = daemonruntime.EndSoloParticipants(participants, rec.State)
	if omitted == rec.ParticipantsOmitted && daemonruntime.SoloParticipantsEqual(participants, rec.Participants) {
		return
	}
	rec.Participants, rec.ParticipantsOmitted = participants, omitted
	if err := r.store.Update(cardID, func(info *daemonruntime.TaskInfo) {
		info.Result = soloRecordResult(rec, soloCardText(rec))
	}); err != nil {
		r.currentLogger().Warn("console_solo_card_update_failed", "task_id", taskID, "error", err.Error())
	}
}

// soloThreadOutcome is what a finished thread came to, in its own words: its reply, or why it
// failed or stopped.
func soloThreadOutcome(task *daemonruntime.TaskInfo, found bool) string {
	if !found || task == nil {
		return "The thread's task is gone."
	}
	reply := chathistory.TaskResultOutput(task.Result)
	errText := strings.TrimSpace(task.Error)
	switch task.Status {
	case daemonruntime.TaskDone:
		if reply == "" {
			return "It finished without a reply."
		}
		return reply
	case daemonruntime.TaskCanceled:
		if errText != "" {
			return errText
		}
		return "It was stopped."
	default:
		if errText != "" {
			return errText
		}
		if reply != "" {
			return reply
		}
		return "It stopped without saying why."
	}
}

func (r *consoleLocalRuntime) postSoloSummaryLocked(rec daemonruntime.SoloThread, task *daemonruntime.TaskInfo, found bool) {
	summaryID := daemonruntime.SoloThreadSummaryID(rec.TaskID)
	if _, exists := r.store.Get(summaryID); exists {
		return
	}
	outcome := soloThreadOutcome(task, found)
	rec.Kind = daemonruntime.SoloRecordSummary
	rec.Summary = solo.CutRunes(outcome, soloSummaryRunes)
	var head string
	switch rec.State {
	case daemonruntime.SoloThreadDone:
		head = fmt.Sprintf("Work thread %q is done", rec.Title)
	case daemonruntime.SoloThreadCanceled:
		head = fmt.Sprintf("Work thread %q was stopped", rec.Title)
	default:
		head = fmt.Sprintf("Work thread %q failed", rec.Title)
	}
	// The reply goes into Solo's history, which a later Solo run reads as its own: quoted as data.
	meta := fmt.Sprintf("topic %s", rec.TopicID)
	if ws := strings.TrimSpace(rec.Workspace); ws != "" {
		meta += ", workspace " + ws
	}
	text := fmt.Sprintf("%s (%s).", head, meta)
	if quoted := solo.QuoteReply(rec.Summary); quoted != "" {
		text += "\n\n" + quoted
	}
	info := soloRecordInfo(summaryID, rec, text, time.Now(), r.consoleUserDisplayName())
	if err := r.store.UpsertWithTrigger(info, daemonruntime.TaskTrigger{Source: "ui", Event: "solo_thread_summary", Ref: rec.TopicID}, ""); err != nil {
		r.currentLogger().Warn("console_solo_summary_write_failed", "task_id", rec.TaskID, "error", err.Error())
	}
}

// soloThreadRecords are Solo's thread cards, newest first (all of them when limit is 0).
func (r *consoleLocalRuntime) soloThreadRecords(limit int) []daemonruntime.SoloThread {
	if r == nil || r.store == nil {
		return nil
	}
	return solo.ThreadRecords(r.store, limit)
}

// reconcileSoloThreads catches up on work threads whose end was missed (in Solo or any ordinary
// topic): their task ended (or was failed by the recovery after a restart) while nothing was
// watching.
func (r *consoleLocalRuntime) reconcileSoloThreads() {
	if r == nil || r.store == nil {
		return
	}
	for _, rec := range solo.AllThreadRecords(r.store) {
		if _, ok := r.store.Get(daemonruntime.SoloThreadSummaryID(rec.TaskID)); ok {
			continue
		}
		r.syncSoloThread(rec.TaskID)
	}
}

// soloPromptBlock is a Console Solo run's Solo block (solo.PromptBlock).
func (r *consoleLocalRuntime) soloPromptBlock() agent.PromptBlock {
	return solo.PromptBlock(solo.PromptConsole, r.soloThreadRecords(solo.PromptThreads))
}
