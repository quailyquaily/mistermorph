package consolecmd

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/internal/audience"
	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/consoleuser"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/idempotency"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

// The Console's human. The identifiers are fixed; the name shown is console.user_name when one is
// saved (consoleUserDisplayName), and consoleDisplayName otherwise.
const (
	consoleParticipantKey = consoleuser.ParticipantKey
	consoleUsername       = consoleuser.Username
	consoleDisplayName    = consoleuser.DefaultDisplayName
)

type acceptTaskOptions struct {
	operation            chatcommands.TaskOperation
	coder                string
	coderBypassApprovals *bool
	startedFrom          string
	roleSetID            string
	avatarRole           *taskdomain.AvatarRole
	replaceTaskID        string
	taskID               string
}

func (r *consoleLocalRuntime) nextConsoleTaskID(now time.Time) string {
	if r != nil && r.nextTaskIDFunc != nil {
		if id := strings.TrimSpace(r.nextTaskIDFunc(now)); id != "" {
			return id
		}
	}
	seq := r.seq.Add(1)
	return daemonruntime.BuildTaskID("console", now.UnixNano(), seq, rand.Uint64())
}

// resolveTaskAdmissionRoute resolves the concrete route, model, and effective LLM profile a task
// will be admitted on for topicID using taskID as the weighted selection key. Shared by
// acceptTaskWithOptions and work-thread inheritance so both always evaluate the exact same route.
func (r *consoleLocalRuntime) resolveTaskAdmissionRoute(generation *consoleLocalRuntimeGeneration, think bool, requestedModel string, requestedProfile string, topicID string, taskID string) (llmutil.ResolvedRoute, string, string, error) {
	llmProfile := strings.TrimSpace(requestedProfile)
	// A work thread's task that names no model profile runs on the thread's assigned profile,
	// else its avatar's role's.
	if llmProfile == "" {
		llmProfile = r.threadModelProfile(generation, topicID)
	}
	admittedRoute, resolvedModel, err := resolveConsoleAdmittedRoute(generation, think, requestedModel, llmProfile, taskID, r.store.TopicIncognito(topicID))
	if err != nil {
		if llmProfile != "" {
			return llmutil.ResolvedRoute{}, "", llmProfile, daemonruntime.BadRequest(strings.TrimSpace(err.Error()))
		}
		return llmutil.ResolvedRoute{}, "", llmProfile, err
	}
	return admittedRoute, resolvedModel, llmProfile, nil
}

func (r *consoleLocalRuntime) submitTaskViaBus(ctx context.Context, generation *consoleLocalRuntimeGeneration, task string, model string, llmProfile string, timeout time.Duration, topicID string, topicTitle string, workspaceDir string, fileReferences []daemonruntime.FileReference, trigger daemonruntime.TaskTrigger) (daemonruntime.SubmitTaskResponse, bool, error) {
	return r.submitTaskViaBusWithOptions(ctx, generation, task, model, llmProfile, timeout, topicID, topicTitle, workspaceDir, fileReferences, trigger, acceptTaskOptions{})
}

func (r *consoleLocalRuntime) submitTaskViaBusWithOptions(ctx context.Context, generation *consoleLocalRuntimeGeneration, task string, model string, llmProfile string, timeout time.Duration, topicID string, topicTitle string, workspaceDir string, fileReferences []daemonruntime.FileReference, trigger daemonruntime.TaskTrigger, opts acceptTaskOptions) (daemonruntime.SubmitTaskResponse, bool, error) {
	job, resp, _, err := r.acceptTaskWithOptions(generation, task, model, llmProfile, timeout, topicID, topicTitle, workspaceDir, fileReferences, trigger, opts)
	if err != nil {
		return daemonruntime.SubmitTaskResponse{}, false, err
	}
	if originTopicID := strings.TrimSpace(opts.startedFrom); originTopicID != "" {
		cardTitle := ""
		var avatar *daemonruntime.TopicAvatar
		if topic, ok := r.store.GetTopic(job.TopicID); ok && topic != nil {
			cardTitle = strings.TrimSpace(topic.Title)
			avatar = topic.Avatar
		}
		if cardTitle == "" {
			cardTitle = seedConsoleTopicTitleFromFiles(task, topicTitle, fileReferences)
		}
		display := ownertools.DisplayPath(job.WorkspaceDir, workspace.HostHomeDir())
		if cardErr := r.writeSoloThreadCard(daemonruntime.SoloThread{
			Kind:          daemonruntime.SoloRecordCard,
			TopicID:       job.TopicID,
			TaskID:        job.TaskID,
			Title:         cardTitle,
			Workspace:     display,
			WorkspaceDir:  job.WorkspaceDir,
			OriginTopicID: originTopicID,
			ModelProfile:  job.LLMProfile,
			State:         daemonruntime.SoloThreadRunning,
			StartedAt:     job.CreatedAt.UTC().Format(time.RFC3339),
			Avatar:        avatar,
		}); cardErr != nil {
			_ = runtimecore.MarkTaskFailed(r.store, job.TaskID, "Could not record the thread: "+cardErr.Error(), false)
			return daemonruntime.SubmitTaskResponse{}, false, cardErr
		}
	}
	return r.publishAcceptedTask(ctx, job, resp)
}

// publishAcceptedTask hands a recorded task to the bus for its run. The bool reports whether the
// run took over the generation the caller acquired.
func (r *consoleLocalRuntime) publishAcceptedTask(ctx context.Context, job consoleLocalTaskJob, resp daemonruntime.SubmitTaskResponse) (daemonruntime.SubmitTaskResponse, bool, error) {
	if r.consoleExecutionState == nil {
		err := errConsoleExecutionClosed
		if stateErr := runtimecore.MarkTaskFailed(r.store, job.TaskID, err.Error(), false); stateErr != nil {
			return daemonruntime.SubmitTaskResponse{}, false, fmt.Errorf("register console task: %v; persist failed state: %w", err, stateErr)
		}
		return daemonruntime.SubmitTaskResponse{}, false, err
	}
	if err := r.consoleExecutionState.addPendingJob(job); err != nil {
		if stateErr := runtimecore.MarkTaskFailed(r.store, job.TaskID, strings.TrimSpace(err.Error()), false); stateErr != nil {
			return daemonruntime.SubmitTaskResponse{}, false, fmt.Errorf("register console task: %v; persist failed state: %w", err, stateErr)
		}
		return daemonruntime.SubmitTaskResponse{}, false, err
	}
	if r.beforeConsoleInboundPublish != nil {
		r.beforeConsoleInboundPublish()
	}
	if err := r.publishConsoleInbound(ctx, job); err != nil {
		_, ownershipReturned := r.consoleExecutionState.takePendingJob(job.TaskID)
		if ownershipReturned {
			if stateErr := runtimecore.MarkTaskFailed(r.store, job.TaskID, strings.TrimSpace(err.Error()), taskdomain.EndedByCancellation(ctx, err)); stateErr != nil {
				return daemonruntime.SubmitTaskResponse{}, false, fmt.Errorf("publish console task: %v; persist failed state: %w", err, stateErr)
			}
		}
		return daemonruntime.SubmitTaskResponse{}, !ownershipReturned, err
	}
	return resp, true, nil
}

func (r *consoleLocalRuntime) acceptTask(generation *consoleLocalRuntimeGeneration, task string, model string, llmProfile string, timeout time.Duration, topicID string, topicTitle string, workspaceDir string, fileReferences []daemonruntime.FileReference, trigger daemonruntime.TaskTrigger) (consoleLocalTaskJob, daemonruntime.SubmitTaskResponse, error) {
	job, resp, _, err := r.acceptTaskWithOptions(generation, task, model, llmProfile, timeout, topicID, topicTitle, workspaceDir, fileReferences, trigger, acceptTaskOptions{})
	return job, resp, err
}

// acceptTaskReplacing records a task as acceptTask does; with replaceTaskID it records it in place
// of that message of the topic and every task after it (ConsoleFileStore.ReplaceTopicTasks), and
// returns the dropped tasks' IDs.
func (r *consoleLocalRuntime) acceptTaskReplacing(generation *consoleLocalRuntimeGeneration, task string, model string, llmProfile string, timeout time.Duration, topicID string, topicTitle string, workspaceDir string, fileReferences []daemonruntime.FileReference, trigger daemonruntime.TaskTrigger, replaceTaskID string) (consoleLocalTaskJob, daemonruntime.SubmitTaskResponse, []string, error) {
	return r.acceptTaskWithOptions(generation, task, model, llmProfile, timeout, topicID, topicTitle, workspaceDir, fileReferences, trigger, acceptTaskOptions{replaceTaskID: replaceTaskID})
}

func (r *consoleLocalRuntime) acceptTaskWithOptions(generation *consoleLocalRuntimeGeneration, task string, model string, llmProfile string, timeout time.Duration, topicID string, topicTitle string, workspaceDir string, fileReferences []daemonruntime.FileReference, trigger daemonruntime.TaskTrigger, opts acceptTaskOptions) (consoleLocalTaskJob, daemonruntime.SubmitTaskResponse, []string, error) {
	if r == nil || r.store == nil {
		return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, fmt.Errorf("console runtime is not initialized")
	}
	if generation == nil {
		return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, fmt.Errorf("console runtime generation is not initialized")
	}
	now := time.Now().UTC()
	if opts.operation.Kind == chatcommands.Prompt {
		opts.operation = chatcommands.ParseTaskOperation(task)
	}
	taskID := strings.TrimSpace(opts.taskID)
	if taskID == "" {
		taskID = r.nextConsoleTaskID(now)
	}
	topicID = strings.TrimSpace(topicID)
	directCoderBackend := strings.ToLower(strings.TrimSpace(opts.coder))
	if existingCoder := r.topicCoderOf(topicID); existingCoder != nil {
		directCoderBackend = existingCoder.Backend
	}
	var (
		resolvedRoute *llmutil.ResolvedRoute
	)
	if directCoderBackend != "" {
		model = directCoderBackend
		llmProfile = ""
	} else {
		// A new work thread submitted without a profile takes its origin topic's, when that
		// topic has one the config can still run.
		if topicID == "" && strings.TrimSpace(llmProfile) == "" {
			if origin := strings.TrimSpace(opts.startedFrom); origin != "" {
				llmProfile = r.inheritedThreadModelProfile(generation, origin, "")
			}
		}
		admittedRoute, resolvedModel, resolvedProfile, err := r.resolveTaskAdmissionRoute(generation, opts.operation.Kind == chatcommands.Think, model, llmProfile, topicID, taskID)
		if err != nil {
			return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
		}
		resolvedRoute = &admittedRoute
		model = resolvedModel
		llmProfile = resolvedProfile
	}
	trigger = normalizeConsoleTrigger(&trigger, daemonruntime.TaskTrigger{})
	if strings.TrimSpace(trigger.TraceID) == "" {
		trigger.TraceID = taskID
	}
	explicitTopicTitle := strings.TrimSpace(topicTitle)
	requestedWorkspaceDir := strings.TrimSpace(workspaceDir)
	validatedWorkspaceDir := ""
	workspaceStore := r.currentWorkspaceStore()
	if directCoderBackend == "" && requestedWorkspaceDir != "" {
		if workspaceStore == nil {
			return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, fmt.Errorf("workspace store is not configured")
		}
		dir, err := workspace.ValidateDir(requestedWorkspaceDir, nil)
		if err != nil {
			return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, daemonruntime.BadRequest(strings.TrimSpace(err.Error()))
		}
		validatedWorkspaceDir = dir
	}
	// A new topic is named after its first task; so is an existing one still without a title,
	// such as one made empty with POST /topics, or one whose prior turns were attachment-only and
	// still hold their file-seeded title. maybeRefreshTopicTitle leaves named topics alone.
	// Direct-coder topics keep their seed title without calling an outer LLM.
	autoRenameTopic := directCoderBackend == "" && explicitTopicTitle == "" &&
		(topicID == "" || r.topicAwaitsTitle(topicID) || r.topicHasUnrefreshedFileSeedTitle(topicID, ""))
	topicTitle = explicitTopicTitle
	resolvedWorkspaceDir := ""
	createdTopic := false
	startedFrom := strings.TrimSpace(opts.startedFrom)
	if directCoderBackend != "" {
		dir, _, err := r.resolveDirectCoderWorkspaceDir(generation, topicID, requestedWorkspaceDir)
		if err != nil {
			return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
		}
		resolvedWorkspaceDir = dir
	}
	if topicID == "" {
		topicTitle = seedConsoleTopicTitleFromFiles(task, explicitTopicTitle, fileReferences)
		if directCoderBackend != "" {
			if daemonruntime.IsSoloTopicID(startedFrom) {
				r.ensureSoloTopic()
			}
			bypass := consoleDefaultCoderBypassApprovals(generation.reader, directCoderBackend)
			if opts.coderBypassApprovals != nil {
				bypass = *opts.coderBypassApprovals
			}
			var (
				created daemonruntime.TopicInfo
				err     error
			)
			if opts.avatarRole != nil {
				created, err = r.store.CreateTopicWithOptions(daemonruntime.TopicCreateOptions{
					Title:           topicTitle,
					TitleCustomized: explicitTopicTitle != "",
					StartedFrom:     startedFrom,
					RoleSetID:       opts.roleSetID,
					Role:            opts.avatarRole,
					Coder: &daemonruntime.TopicCoder{
						Backend:         directCoderBackend,
						WorkspaceDir:    resolvedWorkspaceDir,
						BypassApprovals: bypass,
						RoleGiven:       true,
					},
				})
			} else {
				created, err = r.store.CreateCoderTopic(topicTitle, startedFrom, "", daemonruntime.TopicCoder{
					Backend:         directCoderBackend,
					WorkspaceDir:    resolvedWorkspaceDir,
					BypassApprovals: bypass,
				})
			}
			if err != nil {
				return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
			}
			topicID = created.ID
			createdTopic = true
		} else if opts.avatarRole != nil {
			if daemonruntime.IsSoloTopicID(startedFrom) {
				r.ensureSoloTopic()
			}
			created, err := r.store.CreateTopicWithOptions(daemonruntime.TopicCreateOptions{
				Title:           topicTitle,
				TitleCustomized: explicitTopicTitle != "",
				StartedFrom:     startedFrom,
				ModelProfile:    llmProfile,
				RoleSetID:       opts.roleSetID,
				Role:            opts.avatarRole,
			})
			if err != nil {
				return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
			}
			topicID = created.ID
			createdTopic = true
		} else if startedFrom != "" {
			if daemonruntime.IsSoloTopicID(startedFrom) {
				r.ensureSoloTopic()
			}
			// The profile the thread starts on is stored with it, so its later tasks keep it.
			created, err := r.store.CreateThreadTopicWithModelProfile(topicTitle, startedFrom, "", llmProfile)
			if err != nil {
				return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
			}
			topicID = created.ID
			createdTopic = true
		} else {
			id, err := uuid.NewV7()
			if err != nil {
				id = uuid.New()
			}
			topicID = id.String()
		}
	}
	conversationKey := buildConsoleConversationKey(topicID)
	if directCoderBackend == "" {
		if validatedWorkspaceDir != "" {
			if _, _, err := workspaceStore.Set(conversationKey, workspace.Attachment{WorkspaceDir: validatedWorkspaceDir}); err != nil {
				if createdTopic {
					_, _ = r.deleteTopic(topicID)
				}
				return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
			}
			resolvedWorkspaceDir = validatedWorkspaceDir
		} else if workspaceStore != nil {
			defaultWorkspaceDir := ""
			if generation != nil && generation.reader != nil {
				defaultWorkspaceDir = generation.reader.GetString("workspace_dir")
			}
			resolution, err := workspace.Resolve(workspaceStore, conversationKey, defaultWorkspaceDir)
			if err != nil {
				if createdTopic {
					_, _ = r.deleteTopic(topicID)
				}
				return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
			}
			resolvedWorkspaceDir = resolution.WorkspaceDir
		}
	}
	validatedFileReferences, err := validateConsoleFileReferences(
		fileReferences,
		resolvedWorkspaceDir,
		consoleFileCacheDir(generation.reader),
	)
	if err != nil {
		if createdTopic {
			_, _ = r.deleteTopic(topicID)
		}
		return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
	}
	// The name is recorded with the task: a later change of console.user_name does not rename it.
	userDisplayName := r.consoleUserDisplayName()
	info := daemonruntime.TaskInfo{
		ID:             taskID,
		Status:         daemonruntime.TaskQueued,
		Task:           strings.TrimSpace(task),
		Model:          model,
		LLMProfile:     strings.TrimSpace(llmProfile),
		Timeout:        timeout.String(),
		CreatedAt:      now,
		TopicID:        topicID,
		FileReferences: validatedFileReferences,
		// The Console is local: whoever uses it is the owner.
		Conversation: runtimecore.ConversationWithAudience(runtimecore.BuildTaskConversation(
			conversationKey,
			"private",
			consoleParticipantKey,
			userDisplayName,
			"",
			nil,
		), audience.Owner()),
	}
	var removed []string
	if opts.replaceTaskID == "" {
		err = r.store.UpsertWithTrigger(info, trigger, topicTitle)
	} else {
		removed, err = r.store.ReplaceTopicTasks(opts.replaceTaskID, info, trigger)
	}
	if err != nil {
		if createdTopic {
			_, _ = r.deleteTopic(topicID)
		}
		return consoleLocalTaskJob{}, daemonruntime.SubmitTaskResponse{}, nil, err
	}
	job := consoleLocalTaskJob{
		Operation:       opts.operation,
		TaskID:          taskID,
		ConversationKey: conversationKey,
		TopicID:         topicID,
		UserDisplayName: userDisplayName,
		WorkspaceDir:    resolvedWorkspaceDir,
		Task:            strings.TrimSpace(task),
		Model:           model,
		Route:           resolvedRoute,
		LLMProfile:      strings.TrimSpace(llmProfile),
		FileReferences:  validatedFileReferences,
		Timeout:         timeout,
		CreatedAt:       now,
		Trigger:         trigger,
		AutoRenameTopic: autoRenameTopic,
		Generation:      generation,
	}
	return job, daemonruntime.SubmitTaskResponse{
		ID:      taskID,
		Status:  daemonruntime.TaskQueued,
		TopicID: topicID,
	}, removed, nil
}

func consoleBusSessionID(topicID string) string {
	topicID = strings.TrimSpace(topicID)
	if id, err := uuid.Parse(topicID); err == nil && id.Version() == uuid.Version(7) {
		return id.String()
	}
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

func (r *consoleLocalRuntime) publishConsoleInbound(ctx context.Context, job consoleLocalTaskJob) error {
	if r == nil || r.bus == nil {
		return fmt.Errorf("console bus is not initialized")
	}
	if ctx == nil {
		return fmt.Errorf("context is required")
	}
	sessionID := consoleBusSessionID(job.TopicID)
	userDisplayName := strings.TrimSpace(job.UserDisplayName)
	if userDisplayName == "" {
		userDisplayName = consoleDisplayName
	}
	// The bus envelope requires a non-empty canonical string; handleConsoleBusInbound reads the
	// task from the pending job / task store, where attachment-only turns keep Task == "".
	envelopeText := strings.TrimSpace(job.Task)
	if envelopeText == "" && len(job.FileReferences) > 0 {
		envelopeText = seedConsoleTopicTitleFromFiles("", "", job.FileReferences)
		if envelopeText == "" {
			envelopeText = "[attachment]"
		}
	}
	payloadBase64, err := busruntime.EncodeMessageEnvelope(busruntime.TopicChatMessage, busruntime.MessageEnvelope{
		MessageID: strings.TrimSpace(job.TaskID),
		Text:      envelopeText,
		SentAt:    job.CreatedAt.UTC().Format(time.RFC3339),
		SessionID: sessionID,
	})
	if err != nil {
		return err
	}
	msg := busruntime.BusMessage{
		ID:              "bus_" + uuid.NewString(),
		Direction:       busruntime.DirectionInbound,
		Channel:         busruntime.ChannelConsole,
		Topic:           busruntime.TopicChatMessage,
		ConversationKey: strings.TrimSpace(job.ConversationKey),
		ParticipantKey:  consoleParticipantKey,
		IdempotencyKey:  idempotency.MessageEnvelopeKey(job.TaskID),
		CorrelationID:   strings.TrimSpace(job.TaskID),
		PayloadBase64:   payloadBase64,
		CreatedAt:       job.CreatedAt.UTC(),
		Extensions: busruntime.MessageExtensions{
			SessionID:       sessionID,
			ChatType:        "private",
			FromUserRef:     consoleParticipantKey,
			FromUsername:    consoleUsername,
			FromDisplayName: userDisplayName,
		},
	}
	if err := r.bus.PublishValidated(ctx, msg); err != nil {
		return err
	}
	return nil
}

func (r *consoleLocalRuntime) handleConsoleBusMessage(ctx context.Context, msg busruntime.BusMessage) error {
	if r == nil {
		return fmt.Errorf("console runtime is not initialized")
	}
	switch msg.Direction {
	case busruntime.DirectionInbound:
		return r.handleConsoleBusInbound(ctx, msg)
	case busruntime.DirectionOutbound:
		if msg.Channel != busruntime.ChannelConsole {
			return fmt.Errorf("unsupported outbound channel: %s", msg.Channel)
		}
		return nil
	default:
		return fmt.Errorf("unsupported direction: %s", msg.Direction)
	}
}

func (r *consoleLocalRuntime) handleConsoleBusInbound(ctx context.Context, msg busruntime.BusMessage) error {
	if msg.Channel != busruntime.ChannelConsole {
		return fmt.Errorf("unsupported inbound channel: %s", msg.Channel)
	}
	taskID := strings.TrimSpace(msg.CorrelationID)
	if taskID == "" {
		envelope, err := msg.Envelope()
		if err != nil {
			return err
		}
		taskID = strings.TrimSpace(envelope.MessageID)
	}
	job, foundPending := r.takePendingJob(taskID)
	generation := job.Generation
	if !foundPending {
		var err error
		generation, err = r.captureGeneration()
		if err != nil {
			return err
		}
		job.Generation = generation
	}
	logger := r.currentLogger()
	if generation != nil && generation.logger != nil {
		logger = generation.logger
	}
	if generation != nil && generation.contactsSvc != nil {
		if err := generation.contactsSvc.ObserveInboundBusMessage(context.Background(), msg, time.Now().UTC()); err != nil {
			logger.Warn("contacts_observe_bus_error", "channel", msg.Channel, "idempotency_key", msg.IdempotencyKey, "error", err.Error())
		}
	}
	stored, exists := r.store.Get(taskID)
	if !exists || stored == nil {
		if generation != nil {
			generation.release()
		}
		return fmt.Errorf("console task %q not found", taskID)
	}
	if !foundPending {
		trigger, ok := r.store.GetTrigger(taskID)
		if !ok {
			trigger = daemonruntime.TaskTrigger{
				Source: "ui",
				Event:  "chat_submit",
				Ref:    "web/console",
			}
		}
		autoRename := false
		if topic, ok := r.store.GetTopic(stored.TopicID); ok && topic != nil && topic.Coder == nil {
			autoRename = shouldAutoRenameConsoleTopic(stored.TopicID, strings.TrimSpace(stored.Task), stored.FileReferences, strings.TrimSpace(topic.Title)) ||
				r.topicHasUnrefreshedFileSeedTitle(stored.TopicID, stored.ID)
		}
		job = consoleLocalTaskJob{
			TaskID:          stored.ID,
			ConversationKey: buildConsoleConversationKey(stored.TopicID),
			TopicID:         stored.TopicID,
			UserDisplayName: consoleUserNameOfConversation(stored.Conversation),
			WorkspaceDir:    "",
			Task:            stored.Task,
			Model:           stored.Model,
			LLMProfile:      stored.LLMProfile,
			FileReferences:  append([]daemonruntime.FileReference(nil), stored.FileReferences...),
			Timeout:         parseConsoleTaskTimeout(stored.Timeout, consoleDefaultTimeoutFromReader(generation.reader)),
			CreatedAt:       stored.CreatedAt,
			Trigger:         trigger,
			AutoRenameTopic: autoRename,
			Generation:      generation,
		}
		if store := r.currentWorkspaceStore(); store != nil {
			defaultWorkspaceDir := ""
			if generation != nil && generation.reader != nil {
				defaultWorkspaceDir = generation.reader.GetString("workspace_dir")
			}
			resolution, err := workspace.Resolve(store, job.ConversationKey, defaultWorkspaceDir)
			if err != nil {
				if generation != nil {
					generation.release()
				}
				return err
			}
			job.WorkspaceDir = resolution.WorkspaceDir
		}
	}
	// Naming runs independently as soon as the admitted task reaches the queue.
	r.maybeRefreshTopicTitle(job)
	if err := r.runner.Enqueue(ctx, job.ConversationKey, func(version uint64) consoleLocalTaskJob {
		job.Version = version
		return job
	}); err != nil {
		if generation != nil {
			generation.release()
		}
		if stateErr := runtimecore.MarkTaskFailed(r.store, job.TaskID, strings.TrimSpace(err.Error()), taskdomain.EndedByCancellation(ctx, err)); stateErr != nil {
			return fmt.Errorf("enqueue console task: %v; persist failed state: %w", err, stateErr)
		}
		return err
	}
	return nil
}

func parseConsoleTaskTimeout(raw string, fallback time.Duration) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout <= 0 {
		return fallback
	}
	return timeout
}

func shouldAutoRenameConsoleTopic(topicID string, task string, fileReferences []daemonruntime.FileReference, currentTitle string) bool {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || daemonruntime.IsReservedTopicID(topicID) {
		return false
	}
	currentTitle = strings.TrimSpace(currentTitle)
	if currentTitle == "" {
		return false
	}
	seed := seedConsoleTopicTitleFromFiles(task, "", fileReferences)
	if seed == "" {
		return false
	}
	return currentTitle == seed
}

// topicHasUnrefreshedFileSeedTitle reports whether topicID still holds the file-seeded title of an
// attachment-only start and has had no prior text turn to generate an LLM title from.
func (r *consoleLocalRuntime) topicHasUnrefreshedFileSeedTitle(topicID string, excludeTaskID string) bool {
	if r == nil || r.store == nil {
		return false
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || daemonruntime.IsReservedTopicID(topicID) {
		return false
	}
	topic, ok := r.store.GetTopic(topicID)
	if !ok || topic == nil || topic.DeletedAt != nil || topic.Coder != nil ||
		topic.TitleCustomized || topic.TitleRevision != 0 || topic.LLMTitleGeneratedAt != nil {
		return false
	}
	currentTitle := strings.TrimSpace(topic.Title)
	if currentTitle == "" {
		return false
	}
	tasks := r.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Limit: 20})
	excludeTaskID = strings.TrimSpace(excludeTaskID)
	var oldest *daemonruntime.TaskInfo
	for i := range tasks {
		item := &tasks[i]
		if excludeTaskID != "" && strings.TrimSpace(item.ID) == excludeTaskID {
			continue
		}
		if strings.TrimSpace(item.Task) != "" {
			return false
		}
		oldest = item
	}
	if oldest == nil || len(oldest.FileReferences) == 0 {
		return false
	}
	return currentTitle == seedConsoleTopicTitleFromFiles("", "", oldest.FileReferences)
}

// topicAwaitsTitle reports whether a topic exists with no title yet and nothing that names it.
func (r *consoleLocalRuntime) topicAwaitsTitle(topicID string) bool {
	if r == nil || r.store == nil {
		return false
	}
	topic, ok := r.store.GetTopic(topicID)
	return ok && topic != nil && strings.TrimSpace(topic.Title) == "" && !topic.TitleCustomized &&
		topic.TitleRevision == 0 && topic.LLMTitleGeneratedAt == nil
}
