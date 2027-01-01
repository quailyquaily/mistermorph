package pluginchannel

import (
	"maps"

	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/audience"
	agentlinkruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/agentlink"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/imageinput"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/grouptrigger"
	"github.com/quailyquaily/mistermorph/internal/jobtriggers"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/outputfmt"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/personautil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/promptprofile"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/streaming"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/textsplit"
	"github.com/quailyquaily/mistermorph/internal/textutil"
	"github.com/quailyquaily/mistermorph/internal/todo"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/internal/voiceinput"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	dmtools "github.com/quailyquaily/mistermorph/tools/accountdm"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

const (
	// recentHistoryLimit is how many of the last history items the group addressing check reads.
	recentHistoryLimit = 12
	stickySkillsCap    = 16
	llmMaxImages       = 4
	llmImageMaxBytes   = int64(5 << 20)
	reactionEmojiPool  = "👍,👀,❤️,😂,🎉,🙏,✅,🤔"
	defaultConcurrency = 8
)

type pluginJob struct {
	TaskID           string
	ChannelID        string
	ConversationKey  string
	Mode             string // "chat" | "mention"
	ChatID           string
	ChatType         string // "dm" | "group"
	MessageID        string
	ReplyTo          string
	SenderID         string
	SenderName       string
	SenderUsername   string // without "@", in lower case
	SenderIsBot      bool
	Text             string
	ThreadContext    []string
	InteractionToken string
	ImagePaths       []string
	FileNotes        []string
	FileCacheDir     string
	WorkspaceDir     string
	Route            *llmutil.ResolvedRoute
	ResumeApprovalID string
	SentAt           time.Time
	Version          uint64
	Generation       *runtimecore.RuntimeGenerationLease
	Audience         audience.Audience
}

// errApprovalNotRequester answers somebody else who tries to decide an approval: it stays open.
var errApprovalNotRequester = daemonruntime.BadRequest("only the person who asked for the task can approve or deny it")

// approvalRequester reports whether userID, a channel's senderId, is the sender of the message
// the job's task came from. Only they decide the task's approvals in the chat: another member of
// the same group does not, and neither does a press that does not say who pressed.
func approvalRequester(j pluginJob, userID string) bool {
	userID = strings.TrimSpace(userID)
	return userID != "" && userID == strings.TrimSpace(j.SenderID)
}

func (j pluginJob) runtimeBundle() *runtimecore.ChannelRuntimeBundle {
	if j.Generation == nil {
		return nil
	}
	return j.Generation.Bundle()
}

func (j pluginJob) releaseGeneration() {
	if j.Generation != nil {
		j.Generation.Release()
	}
}

func (j pluginJob) approvalGuard() *guard.Guard {
	bundle := j.runtimeBundle()
	if bundle == nil || bundle.TaskRuntime == nil {
		return nil
	}
	return bundle.TaskRuntime.SharedGuard
}

func (j pluginJob) userContactID(protocols []string) string {
	for _, p := range protocols {
		if strings.HasSuffix(p, "_user") {
			return p + ":" + j.SenderID
		}
	}
	if len(protocols) > 0 {
		return protocols[0] + ":" + j.SenderID
	}
	return j.ChannelID + ":" + j.SenderID
}

// Run executes a JS channel plugin runtime until ctx is canceled.
func Run(ctx context.Context, d Dependencies, opts RunOptions) error {
	return runWithHooks(ctx, d, opts, nil, nil)
}

func runWithHooks(ctx context.Context, d Dependencies, opts RunOptions, httpClient *http.Client, onHostReady func()) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := d.CommonDependencies.Validate(); err != nil {
		return err
	}
	if opts.Plugin == nil || opts.Plugin.Channel == nil {
		return errors.New("plugin has no channel block")
	}
	spec := opts.Plugin.Channel
	channelID := spec.ID
	if spec.HostManaged {
		// Its host decides who is served (WeCom: the owner binding). Here a sender would be the
		// owner on the plugin's word or a setting, and a second connection would displace the
		// host's.
		return fmt.Errorf("channel %q is run by its own host: turn it on in Settings > Channels of the Console", channelID)
	}

	logger, err := d.Logger()
	if err != nil {
		return err
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("channel", channelID, "plugin", opts.Plugin.Name)

	maxConcurrency := opts.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = defaultConcurrency
	}
	groupMode := strings.ToLower(strings.TrimSpace(opts.GroupTriggerMode))
	if groupMode == "" {
		groupMode = spec.GroupTriggerDefault
	}
	confThreshold := opts.AddressingConfidenceThreshold
	if confThreshold <= 0 && !opts.AddressingThresholdsSet {
		confThreshold = 0.6
	}
	interjectThreshold := opts.AddressingInterjectThreshold
	if interjectThreshold <= 0 && !opts.AddressingThresholdsSet {
		interjectThreshold = 0.6
	}
	addrTimeout := opts.AddressingTimeout
	if addrTimeout <= 0 {
		addrTimeout = 20 * time.Second
	}
	taskTimeout := opts.TaskTimeout
	if taskTimeout <= 0 {
		taskTimeout = time.Hour
	}
	fileCacheDir := strings.TrimSpace(opts.FileCacheDir)
	if fileCacheDir == "" {
		fileCacheDir = d.RuntimePaths.CacheDir
	}

	unregisterContacts := contacts.RegisterPluginChannelWith(channelID, spec.ContactProtocols, contacts.PluginChannelOptions{
		DirectOnly: !spec.HasCapability(plugins.ChannelCapGroup),
	})
	defer unregisterContacts()

	var untriggeredRecorder *runtimecore.UntriggeredRecorder
	if opts.RecordUntriggered {
		journalDir := strings.TrimSpace(d.RuntimePaths.JournalDir)
		if journalDir == "" && strings.TrimSpace(d.RuntimePaths.StateDir) != "" {
			journalDir = filepath.Join(d.RuntimePaths.StateDir, "journal")
		}
		if journalDir != "" {
			untriggeredRecorder, err = runtimecore.NewUntriggeredRecorder(journalDir)
			if err != nil {
				return fmt.Errorf("%s untriggered journal: %w", channelID, err)
			}
			defer untriggeredRecorder.Close()
		}
	}

	daemonStore := opts.TaskStore
	if daemonStore == nil {
		daemonStore, err = daemonruntime.NewTaskViewForTarget(channelID, opts.ServerMaxQueue, daemonruntime.TaskViewConfig{
			PersistenceTargets: d.TaskPersistenceTargets,
			TasksDir:           d.RuntimePaths.TasksDir,
			JournalDir:         d.RuntimePaths.JournalDir,
		})
		if err != nil {
			return err
		}
	}

	contactsStore := contacts.NewStoreInStateDir(d.RuntimePaths.StateDir, d.RuntimePaths.ContactsDir)
	if err := contactsStore.Ensure(ctx); err != nil {
		return err
	}
	contactsService := contacts.NewService(contactsStore)
	workspaceStore := workspace.NewStore(d.RuntimePaths.WorkspaceAttachmentsPath)

	generations, err := runtimecore.BootstrapRuntimeGenerationManager(ctx, d.CommonDependencies, runtimecore.ChannelBootstrapOptions{
		Mode:              channelID,
		InspectRequest:    opts.InspectRequest,
		InspectPrompt:     opts.InspectPrompt,
		AgentConfig:       opts.AgentLimits.ToConfig(),
		EngineToolsConfig: &opts.EngineToolsConfig,
		Logger:            logger,
		JobRuns:           daemonStore,
	})
	if err != nil {
		return err
	}
	defer generations.Close()
	generations.Start(ctx)

	runControl := runtimecontrol.New()
	workersCtx, stopWorkers := context.WithCancel(context.WithoutCancel(ctx))
	steerReplies := runtimecore.NewGenerationSteerResponder(workersCtx, generations, logger)
	sem := make(chan struct{}, maxConcurrency)

	var statusMu sync.RWMutex
	currentStatus := StatusReport{State: "connecting"}
	setStatus := func(st StatusReport) {
		if strings.TrimSpace(st.State) == "" {
			st.State = "online"
		}
		statusMu.Lock()
		currentStatus = st
		statusMu.Unlock()
		if opts.OnStatusChange != nil {
			opts.OnStatusChange(st)
		}
	}

	var host *jsHost
	var sendLocks sync.Map
	lockChat := func(chatID string) *sync.Mutex {
		v, _ := sendLocks.LoadOrStore(chatID, &sync.Mutex{})
		return v.(*sync.Mutex)
	}

	sendSplitText := func(sendCtx context.Context, chatID, text, replyTo, interactionToken string) (string, error) {
		mu := lockChat(chatID)
		mu.Lock()
		defer mu.Unlock()
		parts := textsplit.Split(text, spec.MaxTextLength)
		var firstMsgID string
		for i, part := range parts {
			req := SendTextRequest{ChatID: chatID, Text: part}
			if i == 0 {
				req.ReplyTo = replyTo
				req.InteractionToken = interactionToken
			}
			var res SendTextResult
			if err := host.CallHook(sendCtx, "sendText", req, &res); err != nil {
				return firstMsgID, err
			}
			if i == 0 {
				firstMsgID = strings.TrimSpace(res.MessageID)
			}
		}
		return firstMsgID, nil
	}

	var stateMu sync.Mutex
	history := map[string][]chathistory.ChatHistoryItem{}
	stickySkills := map[string][]string{}
	seenMessages := map[string]time.Time{}
	inFlightMessages := map[string]struct{}{}

	var approvals *approvalManager
	var runner *runtimecore.ConversationRunner[string, pluginJob]

	hasEdit := false
	hasDelete := false
	hasTyping := false
	hasSendFile := false
	hasFetchMedia := false
	hasAddReaction := false
	hasSendApproval := false
	hasUpdateApproval := false
	hasReplyMention := false
	hasSendProactive := false
	hasNotifyTargets := false
	hasCreatePost := false
	hasSendQuestion := false
	hasUpdateQuestion := false

	// The transcription client is made when the first voice message comes in. Without the
	// llm.routes.transcription route there is none, and voice messages stay attached files.
	var transcriberOnce sync.Once
	var transcriber llm.TranscriptionClient
	voiceTranscriber := func() llm.TranscriptionClient {
		transcriberOnce.Do(func() {
			client, tErr := d.TranscriptionClient()
			if tErr != nil {
				logger.Warn("plugin_channel_transcription_unavailable", "error", tErr.Error())
				return
			}
			if client == nil {
				logger.Warn("plugin_channel_transcription_unconfigured", "detail", "llm.routes.transcription is not set; voice messages are passed on as files")
				return
			}
			transcriber = client
		})
		return transcriber
	}

	// The chat each open question was asked in, by question ID: a button pressed in another chat
	// does not answer it.
	var questionChats sync.Map
	showQuestion := func(j pluginJob) taskruntime.ShowUserQuestionFunc {
		return func(qCtx context.Context, q taskruntime.UserQuestion) (func(context.Context, *runtimecontrol.Answer), error) {
			req := QuestionPromptRequest{
				ChatID:      j.ChatID,
				ReplyTo:     j.MessageID,
				QuestionID:  q.ID,
				Text:        strings.TrimSpace(q.Text),
				ChoicesOnly: q.ChoicesOnly,
			}
			for i, option := range q.Options {
				req.Options = append(req.Options, QuestionOption{Index: i, Label: option.Label, Description: option.Description})
			}
			questionChats.Store(q.ID, j.ChatID)
			var res SendTextResult
			if err := host.CallHook(qCtx, "sendQuestion", req, &res); err != nil {
				questionChats.Delete(q.ID)
				return nil, err
			}
			messageID := strings.TrimSpace(res.MessageID)
			return func(sCtx context.Context, answer *runtimecontrol.Answer) {
				questionChats.Delete(q.ID)
				if messageID == "" {
					return
				}
				outcome := taskruntime.UserQuestionAnswerLabel(answer)
				var err error
				switch {
				case hasUpdateQuestion:
					update := QuestionUpdateRequest{ChatID: j.ChatID, MessageID: messageID, QuestionID: q.ID, Outcome: outcome}
					if answer != nil {
						update.Answered = true
						update.AnswerText = answer.Text
						if !answer.Typed() {
							selected := answer.Option
							update.SelectedIndex = &selected
						}
					}
					err = host.CallHook(sCtx, "updateQuestion", update, nil)
				case hasEdit && spec.HasCapability(plugins.ChannelCapEdit):
					err = host.CallHook(sCtx, "editText", EditTextRequest{ChatID: j.ChatID, MessageID: messageID, Text: req.Text + "\n\n" + outcome}, nil)
				}
				if err != nil {
					logger.Warn("plugin_channel_question_settle_error", "question_id", q.ID, "chat_id", j.ChatID, "error", err.Error())
				}
			}, nil
		}
	}

	approvals = newApprovalManager(
		channelID,
		func(pCtx context.Context, req ApprovalPromptRequest) (string, error) {
			if hasSendApproval && spec.HasCapability(plugins.ChannelCapApprovals) {
				var res SendTextResult
				if err := host.CallHook(pCtx, "sendApproval", req, &res); err == nil {
					return res.MessageID, nil
				}
			}
			return sendSplitText(pCtx, req.ChatID, req.Text, req.ReplyTo, "")
		},
		func(uCtx context.Context, req ApprovalUpdateRequest) error {
			if hasUpdateApproval && spec.HasCapability(plugins.ChannelCapApprovals) {
				return host.CallHook(uCtx, "updateApproval", req, nil)
			}
			if hasEdit && spec.HasCapability(plugins.ChannelCapEdit) {
				return host.CallHook(uCtx, "editText", EditTextRequest{ChatID: req.ChatID, MessageID: req.MessageID, Text: req.Outcome}, nil)
			}
			return nil
		},
		daemonStore,
		generations,
		workersCtx,
		logger,
	)
	defer approvals.close()

	runner = runtimecore.NewConversationRunner(workersCtx, sem, 16, func(workerCtx context.Context, conversationKey string, j pluginJob) {
		retainGeneration := false
		defer func() {
			if !retainGeneration {
				j.releaseGeneration()
			}
		}()
		bundle := j.runtimeBundle()
		if bundle == nil || bundle.TaskRuntime == nil {
			markPluginTaskFailed(daemonStore, j.TaskID, channelID+" runtime generation is unavailable", false)
			return
		}
		stateMu.Lock()
		prior := append([]chathistory.ChatHistoryItem(nil), history[conversationKey]...)
		skills := append([]string(nil), stickySkills[conversationKey]...)
		stateMu.Unlock()
		currentVersion := runner.CurrentVersion(conversationKey)
		if j.Version != currentVersion {
			prior = nil
		}
		_ = runtimecore.MarkTaskRunning(daemonStore, j.TaskID)

		lease, err := runControl.StartLease(workerCtx, taskTimeout, runtimecontrol.ActiveRun{
			Runtime:         channelID,
			ConversationKey: conversationKey,
			TopicID:         j.ChatID,
			TaskID:          j.TaskID,
			RunID:           j.TaskID,
			Task:            j.Text,
			Conversation:    runtimecore.SteerConversation(prior),
		})
		if err != nil {
			markPluginTaskFailed(daemonStore, j.TaskID, err.Error(), false)
			return
		}

		isMention := j.Mode == "mention"
		runCtx := audience.NewContext(lease.Context, j.Audience)
		if !isMention {
			runCtx = taskruntime.WithContextCompactionNotification(runCtx, logger, func(notifyCtx context.Context, _ agent.Event, text string) error {
				_, sErr := sendSplitText(notifyCtx, j.ChatID, text, "", "")
				return sErr
			})
			runCtx = taskruntime.WithCoderProgressNotification(runCtx, logger, func(notifyCtx context.Context, _ int, text string) error {
				_, sErr := sendSplitText(notifyCtx, j.ChatID, text, "", "")
				return sErr
			})
			runCtx = taskruntime.WithInsightNotification(runCtx, logger, taskruntime.InsightLimit, func(notifyCtx context.Context, _ int, text string) error {
				_, sErr := sendSplitText(notifyCtx, j.ChatID, text, "", "")
				return sErr
			})
			// ask_user only where one person answers: a direct message from a person.
			if j.ChatType == "dm" && !j.SenderIsBot && hasSendQuestion && spec.HasCapability(plugins.ChannelCapQuestions) {
				runCtx = taskruntime.WithUserQuestions(runCtx, taskruntime.LeaseUserQuestions(lease, logger, showQuestion(j)))
			}
		}

		stopTyping := func() {}
		if !isMention && hasTyping && spec.HasCapability(plugins.ChannelCapTyping) {
			typingCtx, cancelTyping := context.WithCancel(runCtx)
			stopTyping = cancelTyping
			go func() {
				_ = host.CallHook(typingCtx, "sendTyping", TypingRequest{ChatID: j.ChatID}, nil)
				ticker := time.NewTicker(7 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-typingCtx.Done():
						return
					case <-ticker.C:
						_ = host.CallHook(typingCtx, "sendTyping", TypingRequest{ChatID: j.ChatID}, nil)
					}
				}
			}()
		}

		// Optional live streaming sink when "stream" + "edit" are declared.
		var streamSink *pluginReplyStreamSink
		var onStream llm.StreamHandler
		if !isMention && spec.HasCapability(plugins.ChannelCapStream) && hasEdit && spec.HasCapability(plugins.ChannelCapEdit) {
			streamSink = &pluginReplyStreamSink{
				host:             host,
				chatID:           j.ChatID,
				replyTo:          j.MessageID,
				interactionToken: j.InteractionToken,
				maxLen:           spec.MaxTextLength,
				canDelete:        hasDelete && spec.HasCapability(plugins.ChannelCapDelete),
				lock:             lockChat(j.ChatID),
			}
			streamer := streaming.NewFinalOutputStreamer(streaming.FinalOutputStreamerOptions{
				Sink:        streamSink,
				MinInterval: time.Duration(spec.StreamMinIntervalMS) * time.Millisecond,
			})
			onStream = streamer.Handle
		}

		result, runErr := executePluginTask(
			runCtx,
			bundle.TaskRuntime,
			spec,
			host,
			j,
			prior,
			skills,
			lease.SteerQueue,
			onStream,
			hasEdit && spec.HasCapability(plugins.ChannelCapEdit) && !isMention,
			hasSendFile && spec.HasCapability(plugins.ChannelCapFiles) && !isMention,
			hasSendFile && spec.HasCapability(plugins.ChannelCapPhotos) && !isMention,
			hasSendFile && spec.HasCapability(plugins.ChannelCapVoice) && !isMention,
			hasAddReaction && spec.HasCapability(plugins.ChannelCapReactions) && !isMention,
			sendSplitText,
			logger,
		)
		stopTyping()
		userStopped := lease.UserStopped()
		lease.Finish()

		if runErr != nil {
			if streamSink != nil {
				_ = streamSink.Abort(context.Background(), runErr)
			}
			displayErr := depsutil.FormatRuntimeError(runErr)
			if userStopped {
				displayErr = "stopped by user"
			}
			markPluginTaskFailed(daemonStore, j.TaskID, displayErr, userStopped)
			if !userStopped {
				opts.Observer.failure(workerCtx, logger, ErrorEvent{Stage: ErrorStageRunTask, ChatID: j.ChatID, MessageID: j.MessageID, TaskID: j.TaskID, Err: runErr})
			}
			if !isMention && !userStopped && workerCtx.Err() == nil {
				_, _ = sendSplitText(workerCtx, j.ChatID, "error: "+displayErr, j.MessageID, j.InteractionToken)
			}
			return
		}

		if pendingID, ok := runtimecore.PendingApprovalID(result.Final); ok {
			if streamSink != nil {
				_ = streamSink.Retract(context.Background())
			}
			if isMention {
				markPluginTaskFailed(daemonStore, j.TaskID, "approvals are not supported on public mentions", false)
				return
			}
			pendingAt := time.Now().UTC()
			_ = daemonStore.Update(j.TaskID, func(info *daemonruntime.TaskInfo) {
				info.Status = daemonruntime.TaskPending
				info.PendingAt = &pendingAt
				info.ApprovalRequestID = pendingID
				info.Result = map[string]any{"source": channelID, "final": result.Final}
			})
			if err := approvals.register(pendingID, j); err != nil {
				_, _ = runtimecore.FailPendingApprovalTask(daemonStore, j.TaskID, pendingID, runtimecore.ApprovalRegistrationFailedTaskError)
				return
			}
			if err := approvals.notify(context.Background(), pendingID, j); err != nil {
				logger.Warn("approval_notify_error", "approval_request_id", pendingID, "error", err.Error())
			}
			retainGeneration = true
			return
		}

		output := strings.TrimSpace(outputfmt.FormatFinalOutput(result.Final))
		replyFailed := func(err error) {
			opts.Observer.failure(workerCtx, logger, ErrorEvent{Stage: ErrorStageSendReply, ChatID: j.ChatID, MessageID: j.MessageID, TaskID: j.TaskID, Err: err})
		}
		if output != "" {
			if isMention && hasReplyMention {
				if err := host.CallHook(workerCtx, "replyMention", MentionReplyRequest{
					ChatID:  j.ChatID,
					ReplyTo: j.MessageID,
					Text:    output,
				}, nil); err != nil {
					markPluginTaskFailed(daemonStore, j.TaskID, "reply mention: "+err.Error(), false)
					replyFailed(err)
					return
				}
			} else if streamSink != nil && streamSink.started() {
				if err := streamSink.Finalize(workerCtx, output); err != nil {
					markPluginTaskFailed(daemonStore, j.TaskID, "finalize stream: "+err.Error(), false)
					replyFailed(err)
					return
				}
			} else {
				if _, err := sendSplitText(workerCtx, j.ChatID, output, j.MessageID, j.InteractionToken); err != nil {
					markPluginTaskFailed(daemonStore, j.TaskID, "send response: "+err.Error(), false)
					replyFailed(err)
					return
				}
			}
			opts.Observer.reply(workerCtx, logger, ReplyEvent{ChatID: j.ChatID, MessageID: j.MessageID, TaskID: j.TaskID, Text: output})
		}
		_ = runtimecore.MarkTaskDone(daemonStore, j.TaskID, output)

		coveredThrough := bundle.TaskRuntime.ContextCoveredThrough(j.ConversationKey)
		stateMu.Lock()
		if runner.CurrentVersion(conversationKey) == currentVersion && !chatcommands.IsContextCompactCommand(j.Text) {
			if len(result.LoadedSkills) > 0 {
				if len(result.LoadedSkills) > stickySkillsCap {
					stickySkills[conversationKey] = append([]string(nil), result.LoadedSkills[:stickySkillsCap]...)
				} else {
					stickySkills[conversationKey] = append([]string(nil), result.LoadedSkills...)
				}
			}
			now := time.Now().UTC()
			history[conversationKey] = taskruntime.AppendTurnHistory(history[conversationKey], coveredThrough, buildInboundHistoryItem(j), buildOutboundHistoryItem(j, output, now))
		}
		stateMu.Unlock()
	}, runtimecore.ConversationRunnerOptions[string, pluginJob]{
		Logger: logger,
		OnDrop: func(_ string, j pluginJob) {
			j.releaseGeneration()
		},
		OnPanic: func(conversationKey string, j pluginJob) {
			defer j.releaseGeneration()
			runControl.Finish(channelID, conversationKey, j.TaskID)
			markPluginTaskFailed(daemonStore, j.TaskID, "conversation worker panicked", false)
		},
	})
	defer func() {
		stopWorkers()
		runner.WaitClosed()
	}()
	approvals.runner = runner

	processInbound := func(deliverCtx context.Context, ev InboundEvent) error {
		opts.Observer.inbound(deliverCtx, logger, ev)
		sentAt := time.Now().UTC()
		if strings.TrimSpace(ev.SentAt) != "" {
			if parsed, pErr := time.Parse(time.RFC3339, strings.TrimSpace(ev.SentAt)); pErr == nil {
				sentAt = parsed.UTC()
			}
		}

		// Record contact automatically so contacts_send can message this user/chat later.
		userProto := spec.ContactProtocols[0]
		for _, p := range spec.ContactProtocols {
			if strings.HasSuffix(p, "_user") {
				userProto = p
				break
			}
		}
		senderKind := contacts.KindHuman
		if ev.SenderIsBot {
			senderKind = contacts.KindAgent
		}
		ev.SenderUsername = contacts.NormalizePluginChannelUsername(ev.SenderUsername)
		sender := buildInboundSender(channelID, ev)
		_, _ = contactsService.ObservePluginChannelSender(deliverCtx, sender, senderKind, firstNonEmpty(ev.SenderName, ev.SenderUsername, ev.SenderID), sentAt)

		text := strings.TrimSpace(ev.Text)
		conversationKey := channelID + ":" + ev.ChatID

		if ev.Mode != "mention" {
			// Jobs that watch this chat start here, before anything decides whether the agent answers.
			opts.JobTriggers.HandleAsync(jobTriggerMessage(channelID, spec.ContactProtocols[0], userProto, ev, sentAt))
			// Group addressing check before unsupported replies / commands / media downloads:
			if ev.ChatType == "group" {
				cmd, _ := chatcommands.ParseCommand(text)
				isExplicitCmd := cmd != "" && (ev.MentionedSelf || ev.InteractionToken != "")
				if !isExplicitCmd {
					accepted, reacted := evaluatePluginGroupTrigger(
						deliverCtx,
						groupMode,
						confThreshold,
						interjectThreshold,
						addrTimeout,
						ev,
						channelID,
						d.RuntimePaths.PersonaDir,
						generations,
						func() []chathistory.ChatHistoryItem {
							stateMu.Lock()
							defer stateMu.Unlock()
							return append([]chathistory.ChatHistoryItem(nil), chathistory.Tail(history[conversationKey], recentHistoryLimit)...)
						},
						func(emoji string) error {
							if hasAddReaction && spec.HasCapability(plugins.ChannelCapReactions) {
								return host.CallHook(deliverCtx, "addReaction", ReactionRequest{
									ChatID:    ev.ChatID,
									MessageID: ev.MessageID,
									Emoji:     emoji,
								}, nil)
							}
							return nil
						},
					)
					if reacted || !accepted {
						if opts.RecordUntriggered {
							if text != "" {
								stateMu.Lock()
								history[conversationKey] = chathistory.AppendStored(history[conversationKey], chathistory.ChatHistoryItem{
									Channel:   channelID,
									Kind:      chathistory.KindInboundUser,
									ChatID:    conversationKey,
									ChatType:  "group",
									MessageID: ev.MessageID,
									SentAt:    sentAt,
									Sender:    chathistory.ChatHistorySender{UserID: ev.SenderID, Nickname: firstNonEmpty(ev.SenderName, ev.SenderID)},
									Text:      text,
								})
								stateMu.Unlock()
							}
							if untriggeredRecorder != nil && !ev.SenderIsBot {
								if recordErr := untriggeredRecorder.Record(runtimecore.UntriggeredMessage{
									Channel:         channelID,
									ConversationKey: conversationKey,
									MessageID:       ev.MessageID,
									SenderID:        firstNonEmpty(sender.UserID, ev.SenderID),
									SentAt:          sentAt,
									Text:            text,
									HasAttachment:   len(ev.Media) > 0,
								}); recordErr != nil {
									logger.Error("plugin_channel_untriggered_journal_append_error",
										"chat_id", ev.ChatID,
										"message_id", ev.MessageID,
										"error", recordErr.Error(),
									)
								}
							}
						}
						return nil
					}
				}
			}

			if ev.Unsupported {
				_, err := sendSplitText(deliverCtx, ev.ChatID, "I can't read this kind of message here.", ev.MessageID, ev.InteractionToken)
				return err
			}

			// Handle addressed commands before queueing a model turn.
			if ev.ChatType == "dm" || ev.MentionedSelf || ev.InteractionToken != "" {
				cmd, _ := chatcommands.ParseCommand(text)
				normCmd := chatcommands.NormalizeCommand(cmd)
				if normCmd == "/stop" {
					res := runControl.Stop(channelID, conversationKey, "/stop")
					_, err := sendSplitText(deliverCtx, ev.ChatID, runtimecontrol.StopFeedback(res.Found), ev.MessageID, ev.InteractionToken)
					return err
				}
				if approvalID, approved, isApproval := parseApprovalTextCommand(text); isApproval {
					notRequester := false
					_, _, decErr := approvals.apply(deliverCtx, approvalID, approved, userProto+":"+ev.SenderID, func(j pluginJob) bool {
						if j.ConversationKey != conversationKey {
							return false
						}
						notRequester = !approvalRequester(j, ev.SenderID)
						return !notRequester
					})
					msg := "Approved. Resuming task."
					if !approved {
						msg = "Approval denied. Task canceled."
					}
					if decErr != nil {
						msg = "Approval failed: " + strings.TrimSpace(decErr.Error())
					}
					if notRequester {
						msg = "Approval failed: " + errApprovalNotRequester.Error()
					}
					_, err := sendSplitText(deliverCtx, ev.ChatID, msg, ev.MessageID, ev.InteractionToken)
					return err
				}
				stateMu.Lock()
				curSkills := append([]string(nil), stickySkills[conversationKey]...)
				stateMu.Unlock()
				if out, handled := dispatchPluginCommand(deliverCtx, d, workspaceStore, conversationKey, channelID, userProto, ev, curSkills, func(resetCtx context.Context) error {
					runControl.Stop(channelID, conversationKey, chatcommands.CommandClear)
					gen, capErr := generations.Capture()
					if capErr != nil {
						return capErr
					}
					defer gen.Release()
					if b := gen.Bundle(); b != nil && b.TaskRuntime != nil {
						if rErr := b.TaskRuntime.ResetContextHistory(resetCtx, conversationKey); rErr != nil {
							return rErr
						}
					}
					stateMu.Lock()
					delete(history, conversationKey)
					delete(stickySkills, conversationKey)
					runner.IncrementVersion(conversationKey)
					stateMu.Unlock()
					return nil
				}); handled {
					if out == "" {
						return nil
					}
					_, err := sendSplitText(deliverCtx, ev.ChatID, out, ev.MessageID, ev.InteractionToken)
					return err
				}
			}

			// Steer the active run of this conversation, if one is executing, with a message that is
			// text alone: this is also how a typed answer reaches an open question. A message with
			// attachments is queued as a turn of its own, so that they are not lost.
			if !chatcommands.IsContextCompactCommand(text) && text != "" && len(ev.Media) == 0 {
				if steerRes := runControl.SteerForReply(channelID, conversationKey, text); steerRes.Found {
					return steerReplies.Respond(steerRes, func(rCtx context.Context, sr runtimecontrol.SteerReply) error {
						_, sErr := sendSplitText(rCtx, ev.ChatID, sr.Text, ev.MessageID, ev.InteractionToken)
						return sErr
					})
				}
			}
		}

		// Download media on demand only for messages that will actually start a task:
		var imagePaths []string
		var fileNotes []string
		for _, item := range ev.Media {
			withinLimit := spec.MaxFileBytes <= 0 || item.Size <= 0 || item.Size <= spec.MaxFileBytes
			if hasFetchMedia && withinLimit {
				var dl DownloadedMedia
				if fErr := host.CallHook(deliverCtx, "fetchMedia", item, &dl); fErr == nil && strings.TrimSpace(dl.Path) != "" {
					isVoice := item.Kind == "voice" || item.Kind == "audio"
					if !isVoice && (strings.HasPrefix(strings.ToLower(dl.MIMEType), "image/") || item.Kind == "image") {
						imagePaths = append(imagePaths, dl.Path)
						continue
					}
					fileNotes = append(fileNotes, fmt.Sprintf("[attached file: %s (%s)]", firstNonEmpty(dl.FileName, item.Name), dl.Path))
					if isVoice {
						mimeType := voiceMIMEType(dl.MIMEType, item.MIMEType, dl.Path)
						if client := voiceTranscriber(); client != nil && voiceinput.Transcribable(mimeType, dl.Path) {
							transcript, tErr := voiceinput.TranscribeFile(deliverCtx, client, dl.Path, mimeType, voiceinput.SceneChannel)
							if tErr != nil {
								logger.Warn("plugin_channel_voice_transcription_failed", "id", item.ID, "message_id", ev.MessageID, "error", tErr.Error())
							} else {
								fileNotes = append(fileNotes, voiceinput.Note(transcript))
							}
						}
					}
					continue
				} else if fErr != nil {
					logger.Warn("fetch_media_failed", "id", item.ID, "error", fErr.Error())
				}
			}
			if item.Name != "" {
				if item.Size > 0 {
					fileNotes = append(fileNotes, fmt.Sprintf("[attachment: %s (%d bytes)]", item.Name, item.Size))
				} else {
					fileNotes = append(fileNotes, fmt.Sprintf("[attachment: %s]", item.Name))
				}
			}
		}
		if len(fileNotes) > 0 {
			if text != "" {
				text = text + "\n" + strings.Join(fileNotes, "\n")
			} else {
				text = strings.Join(fileNotes, "\n")
			}
		}
		if text == "" && len(imagePaths) > 0 {
			text = "Describe or respond to the attached image."
		}
		if text == "" {
			return nil
		}

		taskID := daemonruntime.BuildTaskID(channelID, ev.ChatID, ev.MessageID)
		gen, err := generations.Capture()
		if err != nil {
			return err
		}
		bundle := gen.Bundle()
		if bundle == nil || bundle.TaskRuntime == nil {
			gen.Release()
			return fmt.Errorf("%s runtime generation is unavailable", channelID)
		}
		wsRes, err := workspace.Resolve(workspaceStore, conversationKey, d.DefaultWorkspaceDir)
		if err != nil {
			gen.Release()
			return err
		}
		route, err := bundle.TaskRuntime.ResolveTaskRouteForRun(llmstats.WithRunID(deliverCtx, taskID), text)
		if err != nil {
			gen.Release()
			return err
		}
		taskAud := audience.Resolve(deliverCtx, contactsService, audience.Input{
			ConversationKey: conversationKey,
			Group:           ev.ChatType == "group" || ev.Mode == "mention",
			Sender:          sender,
		})
		if ev.ChatType != "group" && ev.Mode != "mention" && (ev.SenderIsOwner || isConfiguredOwnerSender(opts.Config, ev.SenderID)) {
			taskAud = audience.Owner()
		}
		chatKind := "private"
		if ev.ChatType == "group" || ev.Mode == "mention" {
			chatKind = "group"
		}
		buildJob := func(version uint64) pluginJob {
			admitted := route
			return pluginJob{
				TaskID:           taskID,
				ChannelID:        channelID,
				ConversationKey:  conversationKey,
				Mode:             ev.Mode,
				ChatID:           ev.ChatID,
				ChatType:         ev.ChatType,
				MessageID:        ev.MessageID,
				ReplyTo:          ev.ReplyTo,
				SenderID:         ev.SenderID,
				SenderName:       ev.SenderName,
				SenderUsername:   ev.SenderUsername,
				SenderIsBot:      ev.SenderIsBot,
				Text:             text,
				ThreadContext:    append([]string(nil), ev.ThreadContext...),
				InteractionToken: ev.InteractionToken,
				ImagePaths:       imagePaths,
				FileNotes:        fileNotes,
				FileCacheDir:     fileCacheDir,
				WorkspaceDir:     wsRes.WorkspaceDir,
				Route:            &admitted,
				SentAt:           sentAt,
				Version:          version,
				Generation:       gen,
				Audience:         taskAud,
			}
		}

		convMeta := runtimecore.BuildTaskConversation(conversationKey, chatKind, ev.SenderID, firstNonEmpty(ev.SenderName, ev.SenderID), "", nil)
		if err := taskdomain.RecordTaskUpsert(daemonStore, daemonruntime.TaskInfo{
			ID:           taskID,
			Status:       daemonruntime.TaskQueued,
			Task:         textutil.TruncateRunes(text, 2000),
			Model:        route.ClientConfig.Model,
			Timeout:      taskTimeout.String(),
			CreatedAt:    sentAt,
			Conversation: runtimecore.ConversationWithAudience(convMeta, taskAud),
			Result:       map[string]any{"source": channelID, "chat_id": ev.ChatID, "message_id": ev.MessageID},
		}, daemonruntime.TaskTrigger{Source: channelID, Event: "plugin_inbound", Ref: ev.MessageID}); err != nil {
			gen.Release()
			return err
		}

		if err := runner.TryEnqueue(conversationKey, buildJob); err != nil {
			gen.Release()
			return err
		}
		return nil
	}

	onDeliver := func(deliverCtx context.Context, ev InboundEvent) error {
		ev.ChatID = strings.TrimSpace(ev.ChatID)
		ev.MessageID = strings.TrimSpace(ev.MessageID)
		ev.SenderID = strings.TrimSpace(ev.SenderID)
		if ev.ChatID == "" || ev.MessageID == "" || ev.SenderID == "" {
			return errors.New("inbound event requires chatId, messageId and senderId")
		}
		if ev.Mode == "" {
			ev.Mode = "chat"
		}
		if ev.ChatType == "" {
			ev.ChatType = "dm"
		}

		dedupeKey := ev.ChatID + "\n" + ev.MessageID
		stateMu.Lock()
		if _, dup := seenMessages[dedupeKey]; dup {
			stateMu.Unlock()
			return nil
		}
		if _, busy := inFlightMessages[dedupeKey]; busy {
			stateMu.Unlock()
			return nil
		}
		inFlightMessages[dedupeKey] = struct{}{}
		stateMu.Unlock()

		var deliverErr error
		succeeded := false
		defer func() {
			stateMu.Lock()
			delete(inFlightMessages, dedupeKey)
			if succeeded {
				if len(seenMessages) > 4096 {
					cutoff := time.Now().Add(-6 * time.Hour)
					for k, ts := range seenMessages {
						if ts.Before(cutoff) {
							delete(seenMessages, k)
						}
					}
				}
				seenMessages[dedupeKey] = time.Now()
			}
			stateMu.Unlock()
		}()

		deliverErr = processInbound(deliverCtx, ev)
		if deliverErr == nil {
			succeeded = true
		}
		return deliverErr
	}

	onApprovalClick := func(clickCtx context.Context, ev ApprovalClickEvent) error {
		userProto := spec.ContactProtocols[0]
		for _, p := range spec.ContactProtocols {
			if strings.HasSuffix(p, "_user") {
				userProto = p
				break
			}
		}
		notRequester := false
		_, _, err := approvals.apply(clickCtx, ev.ApprovalID, ev.Approved, userProto+":"+strings.TrimSpace(ev.UserID), func(j pluginJob) bool {
			if ev.ChatID != "" && j.ChatID != strings.TrimSpace(ev.ChatID) {
				return false
			}
			notRequester = !approvalRequester(j, ev.UserID)
			return !notRequester
		})
		if notRequester {
			return errApprovalNotRequester
		}
		return err
	}

	// A press of a question's button answers the question while it is open, in the chat it was
	// asked in. A press on a closed question, or from another chat, answers nothing.
	onQuestionClick := func(_ context.Context, ev QuestionClickEvent) (QuestionClickResult, error) {
		questionID := strings.TrimSpace(ev.QuestionID)
		askedIn, open := questionChats.Load(questionID)
		if !open {
			return QuestionClickResult{}, nil
		}
		if chatID := strings.TrimSpace(ev.ChatID); chatID != "" && chatID != askedIn.(string) {
			logger.Warn("plugin_channel_question_click_ignored", "question_id", questionID, "chat_id", chatID, "reason", "another chat")
			return QuestionClickResult{}, nil
		}
		_, chosen := runControl.Choose(channelID, questionID, ev.OptionIndex)
		return QuestionClickResult{Answered: chosen}, nil
	}

	channelConfig := opts.Config
	if channelID == "telegram" || channelID == "discord" {
		channelConfig = make(map[string]any, len(opts.Config)+1)
		maps.Copy(channelConfig, opts.Config)
		var commands []map[string]string
		for _, spec := range chatcommands.Catalog(chatcommands.Channel) {
			if strings.Contains(spec.Name, " ") || (channelID == "telegram" && spec.Group == "Approval") {
				continue
			}
			item := map[string]string{"command": strings.TrimPrefix(spec.Name, "/"), "description": spec.Description}
			if channelID == "discord" {
				item["usage"] = spec.Usage
			}
			commands = append(commands, item)
		}
		channelConfig["_commands"] = commands
	}
	host, err = startJSHost(ctx, jsHostOptions{
		Plugin:          opts.Plugin,
		Config:          channelConfig,
		RedactSecrets:   opts.RedactSecrets,
		FileCacheDir:    fileCacheDir,
		HTTPClient:      httpClient,
		Logger:          logger,
		OnDeliver:       onDeliver,
		OnApprovalClick: onApprovalClick,
		OnQuestionClick: onQuestionClick,
		OnStatus:        setStatus,
		Orchestration:   opts.Orchestration,
	})
	if err != nil {
		return err
	}
	defer host.Close()

	hasEdit = host.HasHook(ctx, "editText")
	hasDelete = host.HasHook(ctx, "deleteMessage")
	hasTyping = host.HasHook(ctx, "sendTyping")
	hasSendFile = host.HasHook(ctx, "sendFile")
	hasFetchMedia = host.HasHook(ctx, "fetchMedia")
	hasAddReaction = host.HasHook(ctx, "addReaction")
	hasSendApproval = host.HasHook(ctx, "sendApproval")
	hasUpdateApproval = host.HasHook(ctx, "updateApproval")
	hasReplyMention = host.HasHook(ctx, "replyMention")
	hasSendProactive = host.HasHook(ctx, "sendProactive")
	hasNotifyTargets = host.HasHook(ctx, "notifyTargets")
	hasCreatePost = host.HasHook(ctx, "createPost")
	hasSendQuestion = host.HasHook(ctx, "sendQuestion")
	hasUpdateQuestion = host.HasHook(ctx, "updateQuestion")

	// Register live sender so contacts_send, cron, and heartbeat can send out through this plugin!
	unregisterLive := livesend.Register(channelID, &pluginLiveSender{
		channelID:        channelID,
		host:             host,
		fileCacheDir:     fileCacheDir,
		maxFileBytes:     spec.MaxFileBytes,
		hasSendProactive: hasSendProactive,
		canSendFile:      hasSendFile && spec.HasCapability(plugins.ChannelCapFiles),
		hasNotifyTargets: hasNotifyTargets,
		canPost:          hasCreatePost && spec.HasCapability(plugins.ChannelCapPosts),
		sendSplitText:    sendSplitText,
	})
	defer unregisterLive()

	// A channel that declares "webhook" and exports onWebhook takes HTTP requests at
	// /webhooks/channel/<id> while it runs: the Console and `plugins channel --webhook-listen`
	// serve them from this registration.
	takesWebhooks := spec.HasCapability(plugins.ChannelCapWebhook) && host.HasHook(ctx, "onWebhook")
	if takesWebhooks {
		defer RegisterWebhookHandler(channelID, newWebhookHandler(host, logger))()
	}
	// Without the "webhook" capability the host has already refused a module with no run.
	hasRun := host.HasHook(ctx, "run")
	if ctx.Err() != nil {
		// Stopped while starting: HasHook answers false then, which says nothing of the module.
		return nil
	}
	if !hasRun && !takesWebhooks {
		return fmt.Errorf("%s must export a run(host) or an onWebhook(host, req) function", spec.Entry)
	}

	// Optional daemon /runtime server (on a listen address, over an outbound relay tunnel, or both).
	var daemonServer *http.Server
	var cancelDaemon context.CancelFunc
	var stopAgentLink func()
	serverListen := strings.TrimSpace(opts.ServerListen)
	if serverListen != "" || opts.ServerRelay.Enabled {
		if strings.TrimSpace(opts.ServerAuthToken) == "" {
			logger.Warn("plugin_channel_daemon_server_auth_empty", "hint", "set server.auth_token so console can read /runtime/tasks")
		}
		var daemonCtx context.Context
		daemonCtx, cancelDaemon = context.WithCancel(context.WithoutCancel(ctx))
		daemonServer, err = daemonruntime.StartServer(daemonCtx, logger, daemonruntime.ServerOptions{
			Listen: serverListen,
			Relay:  opts.ServerRelay,
			Routes: daemonruntime.RoutesOptions{
				Mode:          channelID,
				RuntimePaths:  d.RuntimePaths,
				AuthToken:     opts.ServerAuthToken,
				AgentNameFunc: func() string { return personautil.LoadAgentName(d.RuntimePaths.StateDir) },
				TaskTopic:     daemonruntime.TaskTopicRoutes{TaskReader: daemonStore},
				Approvals: daemonruntime.ApprovalRoutes{
					List:    approvals.listApprovals,
					Get:     approvals.getApproval,
					Approve: approvals.approve,
					Deny:    approvals.deny,
				},
				Overview: func(context.Context) (map[string]any, error) {
					statusMu.RLock()
					st := currentStatus
					statusMu.RUnlock()
					ov := map[string]any{
						"channel": map[string]any{
							"id":      channelID,
							"plugin":  opts.Plugin.Name,
							"state":   st.State,
							"account": st.Account,
							"detail":  st.Detail,
						},
						"poke_enabled":     opts.Poke != nil,
						"cron_run_enabled": opts.CronRun != nil,
					}
					for k, v := range st.Extra {
						ov[k] = v
					}
					return ov, nil
				},
				Poke:                 opts.Poke,
				CronRun:              opts.CronRun,
				AgentSettingsEnabled: true,
				AgentSettingsOwner:   d.AgentSettingsOwner,
				AgentSettingsReader:  d.AgentSettingsReader,
				HealthEnabled:        true,
			},
		})
		if err != nil {
			cancelDaemon()
			cancelDaemon = nil
			daemonServer = nil
			logger.Warn("plugin_channel_daemon_server_error", "addr", serverListen, "error", err.Error())
		} else {
			stopAgentLink = agentlinkruntime.StartForChannel(daemonCtx, d.CommonDependencies, agentlinkruntime.Options{
				JobTriggers:       opts.JobTriggers,
				TaskTimeout:       taskTimeout,
				MaxConcurrency:    maxConcurrency,
				AgentLimits:       opts.AgentLimits,
				EngineToolsConfig: opts.EngineToolsConfig,
				InspectPrompt:     opts.InspectPrompt,
				InspectRequest:    opts.InspectRequest,
				TaskStore:         daemonStore,
			})
		}
	}
	defer func() {
		if stopAgentLink != nil {
			stopAgentLink()
		}
		if daemonServer != nil {
			_ = daemonServer.Shutdown(context.Background())
		}
		if cancelDaemon != nil {
			cancelDaemon()
		}
	}()

	if onHostReady != nil {
		onHostReady()
	}

	if !hasRun {
		// Webhook-only: there is nothing to stay connected to. The channel is up while it runs.
		setStatus(StatusReport{State: "online"})
		<-ctx.Done()
		return nil
	}

	// Supervise exported run(host) with exponential backoff on unexpected disconnects.
	delay := time.Second
	const maxDelay = 2 * time.Minute
	for ctx.Err() == nil {
		startedAt := time.Now()
		var runRes RunHookResult
		runErr := host.CallHook(ctx, "run", nil, &runRes)
		if ctx.Err() != nil {
			return nil
		}
		wait := delay
		if runRes.RetryAfterMS > 0 {
			wait = time.Duration(runRes.RetryAfterMS) * time.Millisecond
		} else if time.Since(startedAt) >= 30*time.Second {
			delay = time.Second
			wait = delay
		}
		if runErr != nil {
			opts.Observer.failure(ctx, logger, ErrorEvent{Stage: ErrorStageConnect, Err: runErr})
			statusMu.RLock()
			cur := currentStatus
			statusMu.RUnlock()
			if opts.FailFastOffline && cur.State == "offline" {
				return runErr
			}
			logger.Warn("plugin_channel_run_stopped", "retry_in", wait, "error", runErr.Error())
			if cur.State == "online" || cur.State == "connecting" {
				setStatus(StatusReport{State: "reconnecting", Account: cur.Account, Detail: runErr.Error(), Extra: cur.Extra})
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		if runRes.RetryAfterMS <= 0 {
			delay *= 2
			if delay > maxDelay {
				delay = maxDelay
			}
		}
	}
	return nil
}

type pluginTaskOutcome struct {
	Final        *agent.Final
	Context      *agent.Context
	LoadedSkills []string
}

func executePluginTask(
	ctx context.Context,
	rt *taskruntime.Runtime,
	spec *plugins.ChannelSpec,
	host *jsHost,
	j pluginJob,
	history []chathistory.ChatHistoryItem,
	stickySkills []string,
	steerSource agent.SteerSource,
	onStream llm.StreamHandler,
	canEditPlan bool,
	canSendFile bool,
	canSendPhoto bool,
	canSendVoice bool,
	canReact bool,
	sendSplitText func(ctx context.Context, chatID, text, replyTo, interactionToken string) (string, error),
	logger *slog.Logger,
) (pluginTaskOutcome, error) {
	ctx = llmstats.WithMetadata(ctx, j.TaskID, j.MessageID)
	ctx = topiccontext.WithScope(ctx, topiccontext.Scope{Runtime: j.ChannelID, ConversationKey: j.ConversationKey, TopicID: j.ChatID})
	ctx = pathroots.WithWorkspaceDir(ctx, j.WorkspaceDir)
	forbidden := []string{j.userContactID(spec.ContactProtocols), spec.ContactProtocols[0] + ":" + j.ChatID}
	if alias := contacts.PluginChannelUsernameContactID(j.ChannelID, j.SenderUsername); alias != "" {
		forbidden = append(forbidden, alias)
	}
	ctx = builtin.WithContactsSendRuntimeContext(ctx, builtin.ContactsSendRuntimeContext{ForbiddenTargetIDs: forbidden})

	taskText := strings.TrimSpace(j.Text)
	routePurpose, reasoningEffort := "", ""
	if thinkTask, ok := chatcommands.ExtractThinkTask(taskText); ok {
		taskText = strings.TrimSpace(thinkTask)
		j.Text = taskText
		routePurpose = llmutil.RoutePurposeThink
		reasoningEffort = llmutil.ReasoningEffortXHigh
	}
	if taskText == "" {
		return pluginTaskOutcome{}, fmt.Errorf("empty %s task", j.ChannelID)
	}
	// Tool, skill, MCP and job references come only from the post being answered, never from
	// older posts prepended as thread context.
	referenceText := taskText
	if len(j.ThreadContext) > 0 {
		taskText = "Thread context (earlier posts):\n" + strings.Join(j.ThreadContext, "\n---\n") + "\n\nPost to reply to:\n" + taskText
	}

	var mainRoute llmutil.ResolvedRoute
	if j.Route != nil {
		mainRoute = *j.Route
	} else {
		resolved, err := rt.ResolveRouteForRun(ctx, routePurpose)
		if err != nil {
			return pluginTaskOutcome{}, err
		}
		mainRoute = resolved
	}
	if reasoningEffort != "" {
		mainRoute = llmutil.ResolvedRouteWithReasoningEffort(mainRoute, reasoningEffort)
	}

	inItem := buildInboundHistoryItem(j)
	checkpoint, err := rt.PrepareContextHistory(ctx, j.ConversationKey, history, inItem)
	if err != nil {
		return pluginTaskOutcome{}, err
	}
	renderedCurrent := chathistory.RenderCurrentMessage(inItem)
	if len(j.ThreadContext) > 0 {
		renderedCurrent = "Thread context:\n" + strings.Join(j.ThreadContext, "\n---\n") + "\n\n" + renderedCurrent
	}
	currentRaw := imageinput.AppendImagePathNotes(renderedCurrent, j.ImagePaths, j.FileCacheDir)
	currentMsg, err := imageinput.BuildUserMessage(currentRaw, strings.TrimSpace(mainRoute.ClientConfig.Model), j.ImagePaths, imageinput.MessageOptions{
		MaxImages:          llmMaxImages,
		MaxBytes:           llmImageMaxBytes,
		SupportsImageParts: mainRoute.Values.SupportsImageParts,
		Logger:             logger,
		LogPrefix:          j.ChannelID,
	})
	if err != nil {
		return pluginTaskOutcome{}, err
	}

	var planMu sync.Mutex
	var planMsgID string
	var planLast string
	updatePlanCard := func(plan *agent.Plan) {
		if !canEditPlan || plan == nil || len(plan.Steps) == 0 {
			return
		}
		lines := []string{"**Plan**"}
		for _, step := range plan.Steps {
			s := strings.Join(strings.Fields(step.Step), " ")
			if s == "" {
				continue
			}
			mark := "⬜"
			switch step.Status {
			case agent.PlanStatusCompleted:
				mark = "✅"
			case agent.PlanStatusInProgress:
				mark = "▶️"
			}
			lines = append(lines, mark+" "+s)
		}
		if len(lines) <= 1 {
			return
		}
		body := strings.Join(lines, "\n")
		planMu.Lock()
		defer planMu.Unlock()
		if body == planLast {
			return
		}
		if planMsgID == "" {
			var res SendTextResult
			if err := host.CallHook(ctx, "sendText", SendTextRequest{ChatID: j.ChatID, Text: body, ReplyTo: j.MessageID}, &res); err == nil {
				planMsgID = strings.TrimSpace(res.MessageID)
				planLast = body
			}
		} else {
			if err := host.CallHook(ctx, "editText", EditTextRequest{ChatID: j.ChatID, MessageID: planMsgID, Text: body}, nil); err == nil {
				planLast = body
			}
		}
	}

	planStepUpdate := func(runCtx *agent.Context, update agent.PlanStepUpdate) {
		if j.Mode == "mention" {
			return
		}
		if runCtx != nil && runCtx.Plan != nil {
			updatePlanCard(runCtx.Plan)
		}
		if note := strings.TrimSpace(update.CompletedNote); note != "" {
			_, _ = sendSplitText(ctx, j.ChatID, note, "", "")
		}
	}

	registry := rt.BaseRegistry.Clone()
	if spec.MaxFileBytes > 0 && strings.TrimSpace(j.FileCacheDir) != "" {
		sendAs := func(as string) dmtools.SendFunc {
			return func(sCtx context.Context, filePath, fileName, caption string) error {
				req := SendFileRequest{
					ChatID:  j.ChatID,
					Path:    filePath,
					Name:    fileName,
					Size:    fileSize(filePath),
					Caption: caption,
					As:      as,
				}
				if as == SendAsPhoto {
					req.Width, req.Height = imageSize(filePath)
				}
				return host.CallHook(sCtx, "sendFile", req, nil)
			}
		}
		if canSendFile {
			_ = registry.Replace(dmtools.NewSendFileTool(spec.Title, sendAs(SendAsFile), j.FileCacheDir, spec.MaxFileBytes))
		}
		if canSendPhoto {
			_ = registry.Replace(newSendPhotoTool(spec.Title, sendAs(SendAsPhoto), j.FileCacheDir, spec.MaxFileBytes))
		}
		if canSendVoice {
			_ = registry.Replace(newSendVoiceTool(spec.Title, sendAs(SendAsVoice), j.FileCacheDir, spec.MaxFileBytes))
		}
	}
	if canReact {
		_ = registry.Replace(newReactTool(spec.Title, j.ChatID, j.MessageID, func(rCtx context.Context, req ReactionRequest) error {
			return host.CallHook(rCtx, "addReaction", req, nil)
		}))
	}

	chatKind := "private"
	if j.ChatType == "group" || j.Mode == "mention" {
		chatKind = "group"
	}
	meta := taskruntime.ApplyObservationMeta(map[string]any{
		"trigger":          j.ChannelID,
		"chat_id":          j.ChatID,
		"origin_message":   j.MessageID,
		"conversation_key": j.ConversationKey,
	}, taskruntime.ObservationMetaIDs{TaskID: j.TaskID, TraceID: j.TaskID, TopicID: j.ChatID, OriginEventID: j.MessageID})

	req := taskruntime.RunRequest{
		Task:                    taskText,
		ReferenceText:           referenceText,
		Model:                   strings.TrimSpace(mainRoute.ClientConfig.Model),
		Route:                   &mainRoute,
		RoutePurpose:            routePurpose,
		ReasoningEffortOverride: reasoningEffort,
		Scene:                   j.ChannelID + ".loop",
		History:                 chathistory.RenderHistoryMessages(checkpoint.History),
		CurrentMessage:          &currentMsg,
		Meta:                    meta,
		StickySkills:            stickySkills,
		Registry:                registry,
		OnStream:                onStream,
		PromptAugment: func(ps *agent.PromptSpec, reg *tools.Registry) {
			if block := workspace.PromptBlock(j.WorkspaceDir); strings.TrimSpace(block.Content) != "" {
				ps.Blocks = append([]agent.PromptBlock{block}, ps.Blocks...)
			}
			toolsutil.SetJobManageToolAddContext(reg, todo.AddResolveContext{
				Channel:         j.ChannelID,
				ChatType:        chatKind,
				SpeakerUsername: j.userContactID(spec.ContactProtocols),
				UserInputRaw:    j.Text,
			})
			promptprofile.AppendPluginChannelRuntimeBlocks(ps, j.ChannelID)
			if j.Mode == "mention" {
				ps.Blocks = append(ps.Blocks, agent.PromptBlock{
					Content: "You are replying to a public social post that mentioned this account. Keep the reply concise and self-contained; never ask for tool approvals or interactive follow-up commands.",
				})
			}
		},
		PlanStepUpdate:         planStepUpdate,
		SteerSource:            steerSource,
		ImageToolScope:         j.ConversationKey,
		ImageToolRetention:     toolsutil.ImageToolRetentionCountdown,
		ContextCheckpointStore: checkpoint.Store,
		HistoryBoundaries:      checkpoint.HistoryBoundaries,
		CurrentMessageBoundary: checkpoint.CurrentMessageBoundary,
		// A group chat and a public thread get contacts_send only from $contacts_send, as on every
		// other channel: tool search does not offer it to anyone who writes in the group or
		// mentions the account.
		ContactsSendOptIn: chatKind == "group",
	}

	var res taskruntime.RunResult
	if approvalID := strings.TrimSpace(j.ResumeApprovalID); approvalID != "" {
		res, err = rt.Resume(ctx, approvalID, req)
	} else {
		res, err = rt.Run(ctx, req)
	}
	if res.Context != nil && res.Context.Plan != nil && j.Mode != "mention" {
		updatePlanCard(res.Context.Plan)
	}
	return pluginTaskOutcome{Final: res.Final, Context: res.Context, LoadedSkills: res.LoadedSkills}, err
}

// pluginReplyStreamSink synthesizes live streaming replies over sendText + editText (+ deleteMessage on Retract).
type pluginReplyStreamSink struct {
	host             *jsHost
	chatID           string
	replyTo          string
	interactionToken string
	maxLen           int
	canDelete        bool
	lock             *sync.Mutex

	mu        sync.Mutex
	messageID string
	lastText  string
}

func (s *pluginReplyStreamSink) started() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messageID != ""
}

func (s *pluginReplyStreamSink) Update(ctx context.Context, text string) error {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	preview := textsplit.Split(trimmed, s.maxLen)[0]
	s.lock.Lock()
	defer s.lock.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if preview == s.lastText {
		return nil
	}
	if s.messageID == "" {
		var res SendTextResult
		if err := s.host.CallHook(ctx, "sendText", SendTextRequest{
			ChatID:           s.chatID,
			Text:             preview,
			ReplyTo:          s.replyTo,
			InteractionToken: s.interactionToken,
		}, &res); err != nil {
			return nil
		}
		s.messageID = strings.TrimSpace(res.MessageID)
		s.lastText = preview
		return nil
	}
	if err := s.host.CallHook(ctx, "editText", EditTextRequest{
		ChatID:    s.chatID,
		MessageID: s.messageID,
		Text:      preview,
	}, nil); err == nil {
		s.lastText = preview
	}
	return nil
}

func (s *pluginReplyStreamSink) Retract(ctx context.Context) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.mu.Lock()
	msgID := s.messageID
	s.messageID = ""
	s.lastText = ""
	s.mu.Unlock()
	if msgID != "" && s.canDelete {
		_ = s.host.CallHook(ctx, "deleteMessage", DeleteMessageRequest{ChatID: s.chatID, MessageID: msgID}, nil)
	}
	return nil
}

func (s *pluginReplyStreamSink) Finalize(ctx context.Context, text string) error {
	parts := textsplit.Split(text, s.maxLen)
	if len(parts) == 0 {
		return nil
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	s.mu.Lock()
	msgID := s.messageID
	last := s.lastText
	s.mu.Unlock()

	if msgID == "" {
		for i, p := range parts {
			req := SendTextRequest{ChatID: s.chatID, Text: p}
			if i == 0 {
				req.ReplyTo = s.replyTo
				req.InteractionToken = s.interactionToken
			}
			if err := s.host.CallHook(ctx, "sendText", req, nil); err != nil {
				return err
			}
		}
		return nil
	}
	if parts[0] != last {
		if err := s.host.CallHook(ctx, "editText", EditTextRequest{ChatID: s.chatID, MessageID: msgID, Text: parts[0]}, nil); err != nil {
			return err
		}
	}
	for i := 1; i < len(parts); i++ {
		if err := s.host.CallHook(ctx, "sendText", SendTextRequest{ChatID: s.chatID, Text: parts[i]}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *pluginReplyStreamSink) Abort(_ context.Context, _ error) error {
	return nil
}

type pluginLiveSender struct {
	channelID string
	host      *jsHost
	// fileCacheDir is the only folder the plugin's host reads a file to upload from, and
	// maxFileBytes the largest file the channel takes (0: no limit of its own).
	fileCacheDir     string
	maxFileBytes     int64
	hasSendProactive bool
	canSendFile      bool
	hasNotifyTargets bool
	canPost          bool
	sendSplitText    func(ctx context.Context, chatID, text, replyTo, interactionToken string) (string, error)
}

func splitProtocolTarget(target string) (protocol, peerID string) {
	if idx := strings.IndexByte(target, ':'); idx > 0 {
		return strings.ToLower(strings.TrimSpace(target[:idx])), strings.TrimSpace(target[idx+1:])
	}
	return "", strings.TrimSpace(target)
}

func isTimelineTarget(peer string) bool {
	switch strings.ToLower(strings.TrimSpace(peer)) {
	case "timeline", "post", "posts":
		return true
	default:
		return false
	}
}

func isConfiguredOwnerSender(cfg map[string]any, senderID string) bool {
	senderID = strings.TrimSpace(senderID)
	if senderID == "" || len(cfg) == 0 {
		return false
	}
	for _, key := range []string{"owner_user_ids", "owners"} {
		raw, ok := cfg[key]
		if !ok || raw == nil {
			continue
		}
		for _, part := range strings.FieldsFunc(fmt.Sprint(raw), func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			if part == senderID {
				return true
			}
		}
	}
	return false
}

func (l *pluginLiveSender) SupportsPosting() bool {
	return l != nil && l.canPost
}

func (l *pluginLiveSender) CreatePost(ctx context.Context, req livesend.PostRequest) (livesend.PostResult, error) {
	if !livesend.CanPublishPost(ctx) {
		return livesend.PostResult{}, livesend.ErrPostUnauthorized
	}
	if !l.SupportsPosting() {
		return livesend.PostResult{}, fmt.Errorf("%s: %w", l.channelID, livesend.ErrPostingUnsupported)
	}
	var out livesend.PostResult
	if err := l.host.CallHook(ctx, "createPost", req, &out); err != nil {
		return livesend.PostResult{}, err
	}
	if out.Channel == "" {
		out.Channel = l.channelID
	}
	return out, nil
}

func (l *pluginLiveSender) SendText(ctx context.Context, target, text string) error {
	proto, peer := splitProtocolTarget(target)
	if isTimelineTarget(peer) {
		_, err := l.CreatePost(ctx, livesend.PostRequest{Text: text})
		return err
	}
	if l.hasSendProactive {
		return l.host.CallHook(ctx, "sendProactive", ProactiveSendRequest{
			Target:   target,
			Protocol: proto,
			PeerID:   peer,
			Text:     text,
		}, nil)
	}
	_, err := l.sendSplitText(ctx, peer, text, "", "")
	return err
}

func (l *pluginLiveSender) SendFile(ctx context.Context, target, filePath, filename, caption string) error {
	proto, peer := splitProtocolTarget(target)
	if isTimelineTarget(peer) {
		return fmt.Errorf("%s does not support file posting to timeline", l.channelID)
	}
	if !l.canSendFile {
		return fmt.Errorf("%s does not support file sending", l.channelID)
	}
	trimmedTarget := strings.TrimSpace(target)
	chatID := trimmedTarget
	if chatID == "" {
		chatID = peer
	}
	// The plugin's host uploads files of the file cache only. A file the caller checked that
	// lies elsewhere (contacts_send takes one from the workspace) is handed over as a copy there.
	sendPath, discard, err := stageOutboundFile(l.fileCacheDir, l.channelID, filePath, filename, l.maxFileBytes)
	if err != nil {
		return err
	}
	defer discard()
	return l.host.CallHook(ctx, "sendFile", SendFileRequest{
		ChatID:   chatID,
		Target:   trimmedTarget,
		Protocol: proto,
		PeerID:   peer,
		Path:     sendPath,
		Name:     filename,
		Size:     fileSize(sendPath),
		Caption:  caption,
		As:       SendAsFile,
	}, nil)
}

// fileSize is the size of the file at path, or 0 when it cannot be read.
func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	return info.Size()
}

func (l *pluginLiveSender) NotifyTargets() []string {
	if !l.hasNotifyTargets {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var targets []string
	_ = l.host.CallHook(ctx, "notifyTargets", nil, &targets)
	return targets
}

func evaluatePluginGroupTrigger(
	ctx context.Context,
	mode string,
	confThreshold, interjectThreshold float64,
	timeout time.Duration,
	ev InboundEvent,
	channelID, personaDir string,
	generations *runtimecore.RuntimeGenerationManager,
	getHistory func() []chathistory.ChatHistoryItem,
	reactFn func(emoji string) error,
) (accepted bool, reactedOnly bool) {
	addressed := ev.MentionedSelf || ev.RepliedToSelf || strings.TrimSpace(ev.InteractionToken) != ""
	if mode == "strict" {
		return addressed, false
	}
	if addressed {
		return true, false
	}
	if ev.Unsupported && strings.TrimSpace(ev.Text) == "" {
		return false, false
	}
	lease, err := generations.Capture()
	if err != nil {
		return false, false
	}
	defer lease.Release()
	bundle := lease.Bundle()
	if bundle == nil || bundle.TaskRuntime == nil {
		return false, false
	}
	addrRoute, err := bundle.TaskRuntime.ResolveRouteForRun(ctx, llmutil.RoutePurposeAddressing)
	if err != nil {
		return false, false
	}
	client, err := bundle.TaskRuntime.CreateClientForRoute(addrRoute)
	if err != nil || client == nil {
		return false, false
	}

	var reactEmojis []string
	var reactCb func(context.Context, string) error
	if reactFn != nil {
		reactEmojis = strings.Split(reactionEmojiPool, ",")
		reactCb = func(_ context.Context, emoji string) error {
			return reactFn(emoji)
		}
	}

	decision, ok, err := grouptrigger.Decide(ctx, grouptrigger.DecideOptions{
		Mode:                     mode,
		ConfidenceThreshold:      confThreshold,
		InterjectThreshold:       interjectThreshold,
		ExplicitReason:           "mention",
		ExplicitMatched:          addressed,
		AddressingFallbackReason: mode,
		AddressingTimeout:        timeout,
		React:                    reactCb,
		Addressing: func(addrCtx context.Context) (grouptrigger.Addressing, bool, error) {
			cur := map[string]any{
				"chat_id":    ev.ChatID,
				"chat_type":  ev.ChatType,
				"message_id": ev.MessageID,
				"user_id":    ev.SenderID,
				"user_name":  ev.SenderName,
				"text":       ev.Text,
			}
			sysPrompt, usrPrompt, pErr := grouptrigger.RenderAddressingPrompts(
				runtimecore.PersonaIdentity(personaDir),
				reactionEmojiPool,
				cur,
				chathistory.BuildMessages(channelID, getHistory()),
			)
			if pErr != nil {
				return grouptrigger.Addressing{}, false, pErr
			}
			return grouptrigger.DecideViaLLM(addrCtx, grouptrigger.LLMDecisionOptions{
				Client:         client,
				Model:          strings.TrimSpace(addrRoute.ClientConfig.Model),
				Scene:          channelID + ".addressing_decision",
				SystemPrompt:   sysPrompt,
				UserPrompt:     usrPrompt,
				ReactionEmojis: reactEmojis,
			})
		},
	})
	if err != nil {
		return false, false
	}
	if decision.ReactionHandled {
		return false, true
	}
	return ok, false
}

func dispatchPluginCommand(
	ctx context.Context,
	d Dependencies,
	store *workspace.Store,
	conversationKey, channelID, userProto string,
	ev InboundEvent,
	currentSkills []string,
	reset func(context.Context) error,
) (string, bool) {
	registry := chatcommands.NewRuntimeRegistry(chatcommands.RuntimeRegistryOptions{
		ModelCommand: d.HandleModelCommand,
		SkillCommand: func() chatcommands.SkillCommandFunc {
			if d.HandleSkillCommand == nil {
				return nil
			}
			snap := append([]string(nil), currentSkills...)
			return func() (string, error) { return d.HandleSkillCommand(snap) }
		}(),
		ContextCommand:      topiccontext.NewStore(d.RuntimePaths.TopicContextPath).CommandFunc(conversationKey),
		WorkspaceStore:      store,
		WorkspaceKey:        conversationKey,
		DefaultWorkspaceDir: d.DefaultWorkspaceDir,
	})
	registry.Bind("/id", func(context.Context, string) (*chatcommands.Result, error) {
		return &chatcommands.Result{Reply: fmt.Sprintf("chat_id=%s:%s user=%s:%s", channelID, ev.ChatID, userProto, ev.SenderID)}, nil
	})
	registry.Bind(chatcommands.CommandClear, func(commandCtx context.Context, _ string) (*chatcommands.Result, error) {
		if err := reset(commandCtx); err != nil {
			return nil, err
		}
		return &chatcommands.Result{Reply: "ok (reset)"}, nil
	})
	registry.Bind("/stop", nil)
	registry.Bind("/approve", nil)
	registry.Bind("/deny", nil)
	result, handled, err := registry.Dispatch(ctx, ev.Text)
	if !handled {
		return "", false
	}
	if result != nil && result.Action == chatcommands.ActionContextCompact {
		return "", false
	}
	if err != nil {
		return "error: " + strings.TrimSpace(err.Error()), true
	}
	if result != nil {
		return strings.TrimSpace(result.Reply), true
	}
	return "", true
}

// jobTriggerMessage is a message as a job's message trigger sees it. The chat is named as a job's
// chat_id names one: "<protocol>:<chat>". Threads also match their parent chat. Telegram
// forum topics additionally match the legacy "<chat>_<thread>" form.
func jobTriggerMessage(channelID, chatProto, userProto string, ev InboundEvent, sentAt time.Time) jobtriggers.Message {
	msg := jobtriggers.Message{
		Channel:     channelID,
		ChatIDs:     []string{chatProto + ":" + ev.ChatID},
		MessageID:   ev.MessageID,
		SenderID:    userProto + ":" + ev.SenderID,
		SenderName:  firstNonEmpty(ev.SenderName, ev.SenderUsername),
		SenderIsBot: ev.SenderIsBot,
		SentAt:      sentAt,
		Text:        strings.TrimSpace(ev.Text),
	}
	if parent, thread, ok := strings.Cut(ev.ChatID, "/"); ok && parent != "" && thread != "" {
		msg.ChatIDs = append(msg.ChatIDs, chatProto+":"+parent)
		if channelID == "telegram" {
			msg.ChatIDs = append(msg.ChatIDs, chatProto+":"+parent+"_"+thread)
		}
	}
	return msg
}

// voiceMIMEType is the type to transcribe a voice message or audio file as: the one the download
// or the channel gave, else the one its file name says, else Ogg, which is what the services send
// voice notes as, often without saying so.
func voiceMIMEType(downloaded, declared, path string) string {
	for _, raw := range []string{downloaded, declared, mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))} {
		base := strings.ToLower(strings.TrimSpace(strings.SplitN(raw, ";", 2)[0]))
		switch {
		case base == "application/ogg":
			return "audio/ogg"
		case strings.HasPrefix(base, "audio/"), strings.HasPrefix(base, "video/"):
			return base
		}
	}
	return "audio/ogg"
}

func parseApprovalTextCommand(text string) (id string, approved bool, ok bool) {
	cmd, arg := chatcommands.ParseCommand(text)
	switch chatcommands.NormalizeCommand(cmd) {
	case "/approve":
		id = strings.TrimSpace(arg)
		return id, true, id != ""
	case "/deny":
		id = strings.TrimSpace(arg)
		return id, false, id != ""
	default:
		return "", false, false
	}
}

func buildInboundHistoryItem(j pluginJob) chathistory.ChatHistoryItem {
	display := firstNonEmpty(j.SenderName, j.SenderID)
	chatKind := "private"
	if j.ChatType == "group" || j.Mode == "mention" {
		chatKind = "group"
	}
	return chathistory.ChatHistoryItem{
		Channel:          j.ChannelID,
		Kind:             chathistory.KindInboundUser,
		ChatID:           j.ConversationKey,
		ChatType:         chatKind,
		MessageID:        j.MessageID,
		ReplyToMessageID: j.ReplyTo,
		SentAt:           j.SentAt.UTC(),
		Sender:           chathistory.ChatHistorySender{UserID: j.SenderID, Nickname: display, DisplayRef: display},
		Text:             strings.TrimSpace(j.Text),
	}
}

func buildOutboundHistoryItem(j pluginJob, text string, sentAt time.Time) chathistory.ChatHistoryItem {
	chatKind := "private"
	if j.ChatType == "group" || j.Mode == "mention" {
		chatKind = "group"
	}
	return chathistory.ChatHistoryItem{
		Channel:          j.ChannelID,
		Kind:             chathistory.KindOutboundAgent,
		ChatID:           j.ConversationKey,
		ChatType:         chatKind,
		ReplyToMessageID: j.MessageID,
		SentAt:           sentAt.UTC(),
		Sender:           chathistory.ChatHistorySender{Username: "agent", Nickname: "agent", IsBot: true, DisplayRef: "agent"},
		Text:             strings.TrimSpace(text),
	}
}

func markPluginTaskFailed(store daemonruntime.TaskView, taskID, errText string, canceled bool) {
	if store == nil {
		return
	}
	now := time.Now().UTC()
	status := daemonruntime.TaskFailed
	if canceled {
		status = daemonruntime.TaskCanceled
	}
	_ = store.Update(taskID, func(info *daemonruntime.TaskInfo) {
		info.Status = status
		info.Error = strings.TrimSpace(errText)
		info.FinishedAt = &now
	})
}

// buildInboundSender converts a plugin channel's inbound event into the sender identity used by
// contacts.SenderContactIDs, LookupSender, and ObservePluginChannelSender. Slack contacts are
// keyed by separate TeamID and bare UserID ("slack:<team>:<user>").
func buildInboundSender(channelID string, ev InboundEvent) contacts.InboundSender {
	sender := contacts.InboundSender{
		Channel:  channelID,
		UserID:   strings.TrimSpace(ev.SenderID),
		Username: ev.SenderUsername,
		ChatID:   ev.ChatID,
		ChatType: ev.ChatType,
	}
	if strings.EqualFold(strings.TrimSpace(channelID), contacts.ChannelSlack) {
		if teamID, userID, ok := strings.Cut(sender.UserID, ":"); ok &&
			strings.TrimSpace(teamID) != "" && strings.TrimSpace(userID) != "" {
			sender.TeamID = strings.TrimSpace(teamID)
			sender.UserID = strings.TrimSpace(userID)
		} else if guildID := strings.TrimSpace(ev.GuildID); guildID != "" && sender.UserID != "" {
			sender.TeamID = guildID
		} else if chatTeam, _, ok := strings.Cut(strings.TrimSpace(ev.ChatID), ":"); ok &&
			strings.TrimSpace(chatTeam) != "" && sender.UserID != "" {
			sender.TeamID = strings.TrimSpace(chatTeam)
		}
	}
	return sender
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
