package chatcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/chattrace"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/outputfmt"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/solo"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/internal/tui"
	"github.com/quailyquaily/mistermorph/llm"
)

// programWriter keeps partial lines between writes and forwards each complete
// block to the TUI. Keeping the block intact prevents a multi-line tool
// record from being interleaved with other transcript output.
type programWriter struct {
	p        *tui.Program
	fallback io.Writer
	mu       sync.Mutex
	buffer   strings.Builder
}

func (w *programWriter) setProgram(p *tui.Program) {
	w.mu.Lock()
	w.p = p
	w.mu.Unlock()
}

func (w *programWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.p == nil {
		if w.fallback != nil {
			return w.fallback.Write(p)
		}
		return len(p), nil
	}

	w.buffer.Write(p)
	data := w.buffer.String()

	if idx := strings.LastIndexByte(data, '\n'); idx >= 0 {
		// Exclude the final newline because transcript output supplies it. Any earlier
		// newlines remain part of the same atomic transcript block.
		w.p.Send(tuiOutputMsg{output: data[:idx]})
		data = data[idx+1:]
	}

	w.buffer.Reset()
	w.buffer.WriteString(data)
	return len(p), nil
}

type activeChatTurn struct {
	sharedTask    *daemonruntime.TaskInfo
	trace         *chattrace.Collector
	cancel        context.CancelCauseFunc
	timeoutCancel context.CancelFunc
	steerQueue    *runtimecontrol.SteerQueue
	steering      *chatTurnSteering
	// children keeps the steer queues of the turn's subagents (/steer), across an approval pause.
	children              *runtimecontrol.ChildSteering
	prepared              *taskruntime.PreparedEngine
	stopAcknowledged      bool
	runInput              string
	runID                 string
	checkpointStore       agent.ContextCheckpointStore
	userBoundary          string
	contextCompactionOnly bool
	// soloSources gathers, in a Solo turn, the workspace and sources it used, for its chips.
	soloSources *solo.SourceCollector
}

type pendingChatApproval struct {
	id     string
	record guard.ApprovalRecord
	turn   *activeChatTurn
}

type chatTurnResult struct {
	turn   *activeChatTurn
	final  *agent.Final
	runCtx *agent.Context
	err    error
	cause  error
}

func shouldSendChatStopFeedback(result chatTurnResult) bool {
	if !errors.Is(result.cause, runtimecontrol.ErrStoppedByUser) {
		return false
	}
	return result.turn == nil || !result.turn.stopAcknowledged
}

func (t *activeChatTurn) requestStop() {
	if t == nil {
		return
	}
	t.stopAcknowledged = true
	if t.steering != nil {
		// Messages still waiting are dropped as stopped, which the stop reply tells.
		t.steering.control.Stop(chatSteerRuntime, t.steering.key, "/stop")
	}
	if t.steerQueue != nil {
		t.steerQueue.Close()
	}
	if t.cancel != nil {
		t.cancel(runtimecontrol.ErrStoppedByUser)
	}
}

func cancelAndWaitActiveChatTurn(active *activeChatTurn, resultCh <-chan chatTurnResult) chatTurnResult {
	if active == nil {
		return chatTurnResult{}
	}
	if active.cancel != nil {
		active.cancel(context.Canceled)
	}
	result := <-resultCh
	if result.turn == nil {
		return result
	}
	if result.turn.timeoutCancel != nil {
		result.turn.timeoutCancel()
	}
	if result.turn.cancel != nil {
		result.turn.cancel(nil)
	}
	return result
}

func cleanupPreparedChatTurn(sess *chatSession, turn *activeChatTurn) {
	if turn == nil || turn.prepared == nil {
		return
	}
	prepared := turn.prepared
	turn.prepared = nil
	if err := prepared.Cleanup(); err != nil && sess != nil && sess.logger != nil {
		sess.logger.Warn("chat_runtime_client_close_failed", "error", err.Error())
	}
}

func expirePendingChatApproval(ctx context.Context, sess *chatSession, pending *pendingChatApproval, actor, comment string) error {
	if pending == nil {
		return nil
	}
	defer cleanupPreparedChatTurn(sess, pending.turn)
	if sess == nil || sess.taskRuntime == nil || sess.taskRuntime.SharedGuard == nil {
		return errors.New("approvals are unavailable")
	}
	_, _, err := runtimecore.ResolveApprovalCommit(ctx, sess.taskRuntime.SharedGuard, pending.id, guard.ApprovalExpired, actor, comment)
	return err
}

func getChatApproval(ctx context.Context, sess *chatSession, approvalID string) (guard.ApprovalRecord, error) {
	if sess == nil || sess.taskRuntime == nil || sess.taskRuntime.SharedGuard == nil {
		return guard.ApprovalRecord{}, errors.New("approvals are unavailable")
	}
	record, found, err := sess.taskRuntime.SharedGuard.GetApproval(ctx, approvalID)
	if err != nil {
		return guard.ApprovalRecord{}, err
	}
	if !found {
		return guard.ApprovalRecord{}, guard.ErrApprovalNotFound
	}
	return record, nil
}

func startChatTurn(
	sess *chatSession,
	turn *activeChatTurn,
	turnCtx context.Context,
	resultCh chan<- chatTurnResult,
	run func(context.Context) (*agent.Final, *agent.Context, error),
) {
	if turn.children != nil {
		// Subagents the turn starts, at any depth, take /steer messages from here.
		turnCtx = agent.WithChildSteerHub(turnCtx, turn.children)
	}
	if turn.trace != nil || turn.soloSources != nil {
		baseSink, _ := agent.EventSinkFromContext(turnCtx)
		turnCtx = agent.WithEventSinkContext(turnCtx, agent.EventSinkFunc(func(ctx context.Context, event agent.Event) {
			if turn.trace != nil {
				turn.trace.HandleEvent(ctx, event)
			}
			if turn.soloSources != nil {
				turn.soloSources.HandleEvent(ctx, event)
			}
			if baseSink != nil {
				baseSink.HandleEvent(ctx, event)
			}
		}))
	}
	go func() {
		final, runCtx, err := run(turnCtx)
		if turn.prepared != nil {
			turn.prepared.SaveFoundTools(runCtx)
			turn.prepared.CountMemoryTurn(final, err)
		}
		if _, waiting := runtimecore.PendingApprovalID(final); err != nil || !waiting {
			cleanupPreparedChatTurn(sess, turn)
		}
		resultCh <- chatTurnResult{
			turn:   turn,
			final:  final,
			runCtx: runCtx,
			err:    err,
			cause:  context.Cause(turnCtx),
		}
	}()
}

func runREPL(sess *chatSession, model *chatModel, options ...func(*tui.Program)) error {
	if sess.sharedTopics != nil && sess.topicID != "" {
		view, err := sess.localHistory("")
		if err != nil {
			return err
		}
		model.applyLocalHistory(view)
	}
	if err := model.loadHistory(); err != nil {
		sess.logger.Warn("chat_history_load_failed", "error", err.Error())
	}

	rootCtx := sess.rootContext
	if rootCtx == nil {
		rootCtx = context.Background()
	}
	p := tui.NewProgram(rootCtx, model, sess.cmd.InOrStdin(), sess.cmd.OutOrStdout())
	for _, opt := range options {
		opt(p)
	}

	printChatSessionHeader(sess.cmd.OutOrStdout(), strings.TrimSpace(sess.mainCfg.Provider), strings.TrimSpace(sess.mainCfg.Model), sess.workspaceDir, sess.version)

	sess.sendMsg = p.Send
	prompter := newLocalPrompter(sess.sendMsg)
	sess.setWriter(&programWriter{p: p})
	if sess.logWriter != nil {
		sess.logWriter.setProgram(p)
		defer sess.logWriter.setProgram(nil)
	}

	history := make([]llm.Message, 0, 32)
	historyBoundaries := make([]string, 0, 32)
	reg := newChatRuntimeCommandRegistry(sess)
	registerChatCommands(reg, sess, &history, &historyBoundaries)
	model.commandRegistry = reg

	ctx, cancel := context.WithCancel(rootCtx)
	baseSink, _ := agent.EventSinkFromContext(ctx)
	ctx = agent.WithEventSinkContext(ctx, agent.EventSinkFunc(func(eventCtx context.Context, event agent.Event) {
		model.agents.HandleEvent(eventCtx, event)
		if baseSink != nil {
			baseSink.HandleEvent(eventCtx, event)
		}
	}))
	ctx = llmutil.WithRetryNotification(ctx, func(retryCtx context.Context, event llmutil.RetryEvent) {
		if model.agents.HandleRetry(retryCtx, event) {
			return
		}
		p.Send(tuiOutputMsg{output: chatSecondaryStyle.Render("↻ " + event.StatusText())})
	})
	processorDone := make(chan struct{})

	// Agent turn processing goroutine
	go func() {
		defer close(processorDone)
		turn := 0
		var active *activeChatTurn
		var pending *pendingChatApproval
		resultCh := make(chan chatTurnResult, 1)
		finishCanceledApproval := func(approval *pendingChatApproval, output string) {
			if approval == nil {
				return
			}
			cleanupPreparedChatTurn(sess, approval.turn)
			if err := sess.recordLocalResult(chatTurnResult{turn: approval.turn, final: &agent.Final{Output: output}, err: context.Canceled}); err != nil {
				p.Send(agentResultMsg{err: err})
			}
			p.Send(approvalClearedMsg{})
			p.Send(agentResultMsg{output: output})
			if approval.turn != nil && !approval.turn.contextCompactionOnly {
				history = append(history,
					llm.Message{Role: "user", Content: approval.turn.runInput},
					llm.Message{Role: "assistant", Content: output},
				)
				historyBoundaries = append(historyBoundaries,
					approval.turn.userBoundary,
					"chat:v1:"+approval.turn.runID+":assistant",
				)
			}
			if approval.turn != nil && approval.turn.checkpointStore != nil {
				var loadErr error
				history, historyBoundaries, loadErr = reconcileChatHistoryWithCheckpoint(
					ctx,
					approval.turn.checkpointStore,
					history,
					historyBoundaries,
					"",
				)
				if loadErr != nil {
					sess.logger.Warn("chat_context_checkpoint_load_failed", "error", loadErr.Error())
				}
			}
			turn++
		}
		for {
			select {
			case <-ctx.Done():
				result := cancelAndWaitActiveChatTurn(active, resultCh)
				if err := sess.recordLocalResult(result); err != nil {
					sess.logger.Error("chat_history_write_failed", "error", err)
				}
				cleanupPreparedChatTurn(sess, active)
				if pending != nil {
					if err := expirePendingChatApproval(context.Background(), sess, pending, "chat:session", "chat session closed"); err != nil && !errors.Is(err, guard.ErrApprovalNotPending) && sess.logger != nil {
						sess.logger.Warn("chat_approval_expire_failed", "approval_id", pending.id, "error", err.Error())
					}
					if err := sess.recordLocalResult(chatTurnResult{turn: pending.turn, err: context.Canceled}); err != nil {
						sess.logger.Error("chat_history_write_failed", "error", err)
					}
				}
				return
			case result := <-resultCh:
				if err := sess.recordLocalResult(result); err != nil {
					p.Send(agentResultMsg{err: fmt.Errorf("save shared history: %w", err)})
				}
				if active == result.turn {
					active = nil
				}
				p.Send(sessionStatusMsg{status: chatSessionStatusFromSession(sess)})
				if result.turn != nil {
					if result.turn.timeoutCancel != nil {
						result.turn.timeoutCancel()
					}
					if result.turn.cancel != nil {
						result.turn.cancel(nil)
					}
				}

				if result.err != nil {
					if result.turn != nil && result.turn.checkpointStore != nil {
						var loadErr error
						history, historyBoundaries, loadErr = reconcileChatHistoryWithCheckpoint(
							ctx,
							result.turn.checkpointStore,
							history,
							historyBoundaries,
							result.turn.userBoundary,
						)
						if loadErr != nil {
							sess.logger.Warn("chat_context_checkpoint_load_failed", "error", loadErr.Error())
						}
					}
					if errors.Is(result.cause, runtimecontrol.ErrStoppedByUser) ||
						(result.turn != nil && result.turn.stopAcknowledged && errors.Is(result.err, context.Canceled)) {
						if shouldSendChatStopFeedback(result) {
							p.Send(agentResultMsg{output: runtimecontrol.StopFeedback(true)})
						} else {
							p.Send(thinkingMsg{on: false})
						}
						continue
					}
					if errors.Is(result.err, context.Canceled) {
						p.Send(agentResultMsg{err: result.err})
						continue
					}
					displayErr := strings.TrimSpace(outputfmt.FormatErrorForDisplay(result.err))
					if displayErr == "" {
						displayErr = strings.TrimSpace(result.err.Error())
					}
					p.Send(agentResultMsg{err: errors.New(displayErr)})
					continue
				}

				if approvalID, ok := runtimecore.PendingApprovalID(result.final); ok {
					record, approvalErr := getChatApproval(ctx, sess, approvalID)
					if approvalErr != nil {
						cleanupPreparedChatTurn(sess, result.turn)
						approvalErr = errors.Join(approvalErr, sess.recordLocalResult(chatTurnResult{turn: result.turn, err: approvalErr, runCtx: result.runCtx}))
						p.Send(agentResultMsg{err: approvalErr})
						continue
					}
					pending = &pendingChatApproval{id: approvalID, record: record, turn: result.turn}
					p.Send(approvalMsg{record: record})
					continue
				}

				rawOutput := formatRawChatHistoryOutput(result.final)
				displayOutput := formatChatOutput(result.final)
				p.Send(agentResultMsg{output: displayOutput, turnDone: true})

				runInput := ""
				contextCompactionOnly := false
				if result.turn != nil {
					runInput = result.turn.runInput
					contextCompactionOnly = result.turn.contextCompactionOnly
				}
				// What the person sent the turn's subagents while it ran sits between the request
				// and the reply.
				var childMessages []string
				if result.turn != nil {
					childMessages = chatChildMessageHistory(result.turn.children)
				}
				if !contextCompactionOnly {
					history = append(history, llm.Message{Role: "user", Content: runInput})
					for _, text := range childMessages {
						history = append(history, llm.Message{Role: "user", Content: text})
					}
					history = append(history, llm.Message{Role: "assistant", Content: rawOutput})
				}
				if result.turn != nil {
					if !contextCompactionOnly {
						historyBoundaries = append(historyBoundaries, result.turn.userBoundary)
						for i := range childMessages {
							historyBoundaries = append(historyBoundaries, fmt.Sprintf("chat:v1:%s:child:%d", result.turn.runID, i+1))
						}
						historyBoundaries = append(historyBoundaries, "chat:v1:"+result.turn.runID+":assistant")
					}
					if result.turn.checkpointStore != nil {
						var loadErr error
						history, historyBoundaries, loadErr = reconcileChatHistoryWithCheckpoint(
							ctx,
							result.turn.checkpointStore,
							history,
							historyBoundaries,
							"",
						)
						if loadErr != nil {
							sess.logger.Warn("chat_context_checkpoint_load_failed", "error", loadErr.Error())
						}
					}
				}

				if result.runCtx != nil {
					sess.logger.Info("chat_turn_done",
						"turn", turn,
						"steps", len(result.runCtx.Steps),
						"llm_rounds", result.runCtx.Metrics.LLMRounds,
						"total_tokens", result.runCtx.Metrics.TotalTokens,
					)
				}

				turn++
			case name := <-model.modelPicks:
				if active != nil || pending != nil {
					p.Send(agentResultMsg{err: errors.New("wait for the current turn before changing models"), keepThinking: active != nil})
					continue
				}
				output, err := sess.selectModel(name)
				p.Send(agentResultMsg{output: output, err: err})
				p.Send(sessionStatusMsg{status: chatSessionStatusFromSession(sess)})
			case input := <-model.submitted:
				input = strings.TrimSpace(input)
				if input == "" {
					continue
				}
				command, args := chatcommands.ParseCommand(input)
				command = chatcommands.NormalizeCommand(command)
				// A message for a subagent goes to it, or is refused: it never reaches the
				// main agent, an approval or a new turn.
				if command == chatSteerCommand {
					text, err := sess.steerChildCommand(active, args, model.agents.snapshot())
					p.Send(agentResultMsg{output: text, err: err, keepThinking: active != nil})
					continue
				}
				// Inspection remains available during execution and approvals; it
				// must never become a steer message or an approval response.
				if command == "/agents" {
					_, _, _ = reg.Dispatch(ctx, input)
					continue
				}
				if command == "/exit" {
					// Quit the UI first. Its return cancels the session, and the
					// ctx.Done branch joins the active turn and clears approvals.
					p.Send(quitMsg{})
					continue
				}
				if active != nil || pending != nil {
					readOnly := (command == "/topic" && (args == "" || args == "list" || strings.HasPrefix(args, "list "))) || command == "/help" || command == "/status" || command == "/skills" || (command == "/context" || command == "/workspace") && strings.TrimSpace(args) == ""
					if readOnly {
						result, _, err := reg.Dispatch(ctx, input)
						if err != nil {
							p.Send(agentResultMsg{err: err, keepThinking: active != nil})
						} else if result != nil && result.Reply != "" {
							p.Send(agentResultMsg{output: formatChatCommandOutput(input, result.Reply, reg), keepThinking: active != nil})
						}
						continue
					}
					switch command {
					case "/topic", "/workspace", chatcommands.CommandClear, "/new", "/history", chatSoloCommand, "/model", "/init", "/compact", "/context":
						p.Send(agentResultMsg{err: fmt.Errorf("wait for the current turn or approval to finish before using %s", command), keepThinking: active != nil})
						continue
					}
				}
				if pending != nil {
					var approvalGuard *guard.Guard
					if sess.taskRuntime != nil {
						approvalGuard = sess.taskRuntime.SharedGuard
					}
					decision, commitState, approvalErr := resolveChatApprovalInput(
						ctx,
						approvalGuard,
						pending.id,
						input,
						"chat:user",
						time.Now().UTC(),
					)
					if decision == chatApprovalUndecided {
						p.Send(agentResultMsg{output: "An approval is pending. Enter /approve or y to continue; /deny or n to cancel."})
						continue
					}
					if approvalErr != nil {
						if commitState != runtimecore.ApprovalCommitPending {
							cleanupPreparedChatTurn(sess, pending.turn)
							approvalErr = errors.Join(approvalErr, sess.recordLocalResult(chatTurnResult{turn: pending.turn, err: approvalErr}))
							pending = nil
							p.Send(approvalClearedMsg{})
						}
						p.Send(agentResultMsg{err: approvalErr})
						continue
					}
					if decision == chatApprovalExpired {
						approval := pending
						pending = nil
						finishCanceledApproval(approval, formatChatApprovalOutcome("Approval expired", approval.record)+". Task canceled.")
						continue
					}

					approval := pending
					pending = nil
					if decision == chatApprovalDeny {
						finishCanceledApproval(approval, formatChatApprovalOutcome("Approval denied", approval.record)+". Task canceled.")
						continue
					}

					currentTurn := approval.turn
					if currentTurn == nil || currentTurn.prepared == nil || currentTurn.prepared.Engine == nil {
						cleanupPreparedChatTurn(sess, currentTurn)
						p.Send(approvalClearedMsg{})
						err := errors.New("approval resume state is unavailable")
						p.Send(agentResultMsg{err: errors.Join(err, sess.recordLocalResult(chatTurnResult{turn: currentTurn, err: err}))})
						continue
					}
					if currentTurn.sharedTask != nil {
						err := sess.sharedTopics.Update(currentTurn.sharedTask.ID, func(task *daemonruntime.TaskInfo) {
							now := time.Now().UTC()
							task.Status, task.ResumedAt = daemonruntime.TaskRunning, &now
							task.PendingAt, task.ApprovalRequestID = nil, ""
						})
						if err != nil {
							cleanupPreparedChatTurn(sess, currentTurn)
							p.Send(approvalClearedMsg{})
							p.Send(agentResultMsg{err: errors.Join(err, sess.recordLocalResult(chatTurnResult{turn: currentTurn, err: err}))})
							continue
						}
					}
					stopCtx, stopCancel := context.WithCancelCause(ctx)
					resumeCtx, timeoutCancel := chatTimeoutContext(stopCtx, sess.timeout)
					resumeCtx = pathroots.WithWorkspaceDir(resumeCtx, sess.workspaceDir)
					resumeCtx = llmstats.WithRunID(resumeCtx, currentTurn.runID)
					resumeCtx = topiccontext.WithScope(resumeCtx, topiccontext.Scope{
						Runtime:         "chat",
						ConversationKey: sess.conversationKey(),
						TopicID:         sess.topicID,
					})
					resumeCtx = withLocalPrompts(resumeCtx, prompter)
					resumeCtx = taskruntime.WithContextCompactionNotification(resumeCtx, sess.logger, func(_ context.Context, _ agent.Event, text string) error {
						p.Send(agentResultMsg{output: text, keepThinking: true})
						return nil
					})
					steerQueue := runtimecontrol.NewSteerQueue(0)
					currentTurn.cancel = stopCancel
					currentTurn.timeoutCancel = timeoutCancel
					currentTurn.steerQueue = steerQueue
					currentTurn.stopAcknowledged = false
					if currentTurn.prepared != nil {
						sess.attachTurnSteering(ctx, currentTurn, steerQueue, stopCancel, nil, currentTurn.prepared.Route, currentTurn.prepared.Model)
					}
					active = currentTurn
					p.Send(thinkingMsg{on: true})
					p.Send(approvalClearedMsg{})
					p.Send(agentResultMsg{output: formatChatApprovalOutcome("Approved", approval.record) + ". Resuming task.", keepThinking: true})

					startChatTurn(sess, currentTurn, resumeCtx, resultCh, func(resumeCtx context.Context) (*agent.Final, *agent.Context, error) {
						prepared := currentTurn.prepared
						return prepared.Engine.ResumeWithOptions(resumeCtx, approval.id, agent.RunOptions{
							Model:                  strings.TrimSpace(prepared.Model),
							Scene:                  "chat.loop",
							SteerSource:            steerQueue,
							ContextWindowTokens:    prepared.ContextWindowTokens,
							ContextCheckpointStore: currentTurn.checkpointStore,
							ContextCompactionOnly:  currentTurn.contextCompactionOnly,
						})
					})
					continue
				}
				contextCompactionOnly := chatcommands.IsContextCompactCommand(input)
				if active != nil {
					cmdWord, _ := chatcommands.ParseCommand(input)
					if chatcommands.NormalizeCommand(cmdWord) == "/stop" {
						active.requestStop()
						p.Send(agentResultMsg{output: runtimecontrol.StopFeedback(true), keepThinking: true})
						continue
					}
					if contextCompactionOnly {
						p.Send(agentResultMsg{output: "Wait for the current turn to finish before running /compact.", keepThinking: true})
						continue
					}
					if err := sess.steerActiveTurn(active, input, func(text string) {
						p.Send(agentResultMsg{output: text, keepThinking: true})
					}); err != nil {
						p.Send(agentResultMsg{err: err, keepThinking: true})
					}
					continue
				}

				// Try dispatching as a slash command
				cmd, _ := chatcommands.ParseCommand(input)
				if cmd != "" && !contextCompactionOnly {
					result, handled, err := reg.Dispatch(ctx, input)
					if err != nil {
						p.Send(agentResultMsg{err: err, commandError: true})
						continue
					}
					if handled {
						if result != nil && result.Quit {
							p.Send(quitMsg{})
							return
						}
						if result != nil && result.Reply != "" {
							p.Send(agentResultMsg{output: formatChatCommandOutput(input, result.Reply, reg)})
						}
						p.Send(sessionStatusMsg{status: chatSessionStatusFromSession(sess)})
						continue
					}
				}

				// Not a command — run an agent turn
				runInput := input
				routePurpose := ""
				reasoningEffort := ""
				if thinkTask, ok := chatcommands.ExtractThinkTask(input); ok {
					runInput = strings.TrimSpace(thinkTask)
					routePurpose = llmutil.RoutePurposeThink
					reasoningEffort = llmutil.ReasoningEffortXHigh
					if runInput == "" {
						p.Send(agentResultMsg{err: errors.New("empty task")})
						continue
					}
				}
				runID := llmstats.NewSyntheticRunID("chat")
				currentTurn := &activeChatTurn{runInput: runInput, runID: runID, contextCompactionOnly: contextCompactionOnly}
				failTurn := func(err error) {
					err = errors.Join(err, sess.recordLocalResult(chatTurnResult{turn: currentTurn, err: err}))
					p.Send(agentResultMsg{err: err})
				}
				userBoundary := "chat:v1:" + runID + ":user"
				if sess.sharedTopics != nil {
					task, err := sess.startLocalTask(runID, input)
					if err != nil {
						p.Send(agentResultMsg{err: err})
						continue
					}
					currentTurn.sharedTask = &task
					p.Send(sessionStatusMsg{status: chatSessionStatusFromSession(sess)})
					history, historyBoundaries, userBoundary, err = sess.localTopicHistory(task)
					if err != nil {
						failTurn(err)
						continue
					}
					var g *guard.Guard
					if sess.taskRuntime != nil {
						g = sess.taskRuntime.SharedGuard
					}
					currentTurn.trace = chattrace.NewCollector(runID, pathroots.New(sess.workspaceDir, sess.fileStateDir, sess.fileCacheDir), g, nil)
					if daemonruntime.IsSoloTopicID(task.TopicID) {
						currentTurn.soloSources = solo.NewSourceCollector(runID).WithSoloThreads(sess.sharedTopics.TopicIsWorkThread)
					}
				}
				checkpointStore, checkpointErr := contextcheckpoint.NewFileStore(sess.contextCheckpointRoot(), sess.conversationKey())
				if checkpointErr != nil {
					failTurn(checkpointErr)
					continue
				}
				checkpoint, found, checkpointErr := checkpointStore.Load(ctx)
				if checkpointErr != nil {
					failTurn(checkpointErr)
					continue
				}
				if found && sess.sharedTopics != nil {
					history, historyBoundaries, checkpointErr = sess.topicHistoryAfterCheckpoint(ctx, checkpointStore, checkpoint, history, historyBoundaries)
					if checkpointErr != nil {
						failTurn(checkpointErr)
						continue
					}
				} else if found {
					history, historyBoundaries = contextcheckpoint.FilterMessageHistory(history, historyBoundaries, checkpoint.CoveredThrough)
				}
				stopCtx, stopCancel := context.WithCancelCause(ctx)
				turnCtx, timeoutCancel := chatTimeoutContext(stopCtx, sess.timeout)
				turnCtx = pathroots.WithWorkspaceDir(turnCtx, sess.workspaceDir)
				turnCtx = llmstats.WithRunID(turnCtx, runID)
				turnCtx = topiccontext.WithScope(turnCtx, topiccontext.Scope{
					Runtime:         "chat",
					ConversationKey: sess.conversationKey(),
					TopicID:         sess.topicID,
				})
				// Before the engine is prepared: ask_user is registered from this context.
				turnCtx = withLocalPrompts(turnCtx, prompter)
				turnCtx = taskruntime.WithContextCompactionNotification(turnCtx, sess.logger, func(_ context.Context, _ agent.Event, text string) error {
					p.Send(agentResultMsg{output: text, keepThinking: true})
					return nil
				})
				prepared, err := sess.prepareRuntimeForTaskRoute(turnCtx, runInput, routePurpose, reasoningEffort, runID)
				if err != nil {
					timeoutCancel()
					stopCancel(nil)
					failTurn(err)
					continue
				}
				p.Send(thinkingMsg{on: true})

				steerQueue := runtimecontrol.NewSteerQueue(0)
				currentTurn.cancel, currentTurn.timeoutCancel = stopCancel, timeoutCancel
				currentTurn.steerQueue, currentTurn.prepared = steerQueue, prepared
				sess.attachTurnSteering(ctx, currentTurn, steerQueue, stopCancel, history, prepared.Route, prepared.Model)
				currentTurn.checkpointStore, currentTurn.userBoundary = checkpointStore, userBoundary
				active = currentTurn
				historySnapshot := append([]llm.Message(nil), history...)
				historyBoundarySnapshot := append([]string(nil), historyBoundaries...)
				sessionID := sess.conversationKey()
				startChatTurn(sess, currentTurn, turnCtx, resultCh, func(turnCtx context.Context) (*agent.Final, *agent.Context, error) {
					return prepared.Engine.Run(turnCtx, runInput, agent.RunOptions{
						SessionID:              sessionID,
						Model:                  strings.TrimSpace(prepared.Model),
						Scene:                  "chat.loop",
						History:                historySnapshot,
						SteerSource:            steerQueue,
						ContextWindowTokens:    prepared.ContextWindowTokens,
						ContextCheckpointStore: checkpointStore,
						HistoryBoundaries:      historyBoundarySnapshot,
						CurrentMessageBoundary: userBoundary,
						ContextCompactionOnly:  contextCompactionOnly,
					})
				})
			}
		}
	}()

	err := p.Run()
	cancel()
	<-processorDone
	return err
}

func reconcileChatHistoryWithCheckpoint(
	ctx context.Context,
	checkpointStore agent.ContextCheckpointStore,
	history []llm.Message,
	boundaries []string,
	clearWhenCoveredThrough string,
) ([]llm.Message, []string, error) {
	if checkpointStore == nil {
		return history, boundaries, nil
	}
	checkpoint, found, err := checkpointStore.Load(ctx)
	if err != nil || !found {
		return history, boundaries, err
	}
	if clearWhenCoveredThrough != "" && checkpoint.CoveredThrough == clearWhenCoveredThrough {
		return nil, nil, nil
	}
	filteredHistory, filteredBoundaries := contextcheckpoint.FilterMessageHistory(history, boundaries, checkpoint.CoveredThrough)
	return filteredHistory, filteredBoundaries, nil
}
