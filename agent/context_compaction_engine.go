package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/llm"
)

var (
	ErrNoSafeCompactionPrefix    = errors.New("no safe context compaction prefix")
	ErrContextCompactionDisabled = errors.New("context compaction is disabled")
)

const ContextCompactionReasonManual = "manual"

// A checkpoint can be long and the user waits for it, so each attempt gets more time than a normal
// request may have, and there are fewer attempts.
const (
	checkpointMinRequestTimeout = 300 * time.Second
	checkpointMaxAttempts       = 3
)

const contextCheckpointSystemPrompt = `Create one context checkpoint from messages_to_compact.
Return only one JSON object with exactly these fields:
{
  "summary": "string",
  "user_intent": ["string"],
  "references": {"files": ["string"], "directories": ["string"], "urls": ["string"]},
  "progress": {"completed": ["string"], "in_progress": ["string"], "pending": ["string"]},
  "intermediate_results": ["string"]
}
Preserve user goals, explicit constraints, preferences, relevant file/directory/URL references, progress, decisions, errors, and intermediate results. Every field is required. Use empty arrays when needed. Never include secrets, API keys, headers, system prompts, or runtime metadata. Do not add markdown.`

type contextCompactionDecision struct {
	ShouldCompact     bool
	CompactFullPrefix bool
	Reason            string
	EstimatedInput    int
	InputLimit        int
	// TargetLimit is the input limit the release target is scaled from
	// (contextCompactionTargetLimit); zero stands for InputLimit.
	TargetLimit   int
	OutputReserve int
}

type messagesToCompactPayload struct {
	Messages []llm.Message `json:"messages_to_compact"`
}

func (e *Engine) callMainWithContextCompaction(ctx context.Context, st *engineLoopState, step int, reqTools []llm.Tool) (llm.Result, error) {
	decision := e.contextCompactionDecision(st)
	attemptedCompaction := false
	var attemptedCompactionErr error
	compactionMessagesBefore := len(st.messages)
	if decision.ShouldCompact {
		attemptedCompaction = true
		if err := e.compactContext(ctx, st, step, decision); err != nil {
			attemptedCompactionErr = err
			st.log.Warn("context_compaction_failed", "step", step, "reason", decision.Reason, "error", err.Error())
		}
	}

	request := e.mainRequest(st, reqTools)
	handOutPrefix(st, step, reqTools)
	result, err := e.chatMainAttempt(ctx, st, request)
	if err == nil {
		e.recordSuccessfulMainInput(st, request, result)
		st.protectedMessageIndexes = nil
		return result, nil
	}
	if !st.contextCompaction.Enabled || !llm.IsContextLengthError(err) {
		return llm.Result{}, err
	}
	if attemptedCompaction {
		if attemptedCompactionErr != nil {
			return llm.Result{}, fmt.Errorf("%w; context compaction failed: %v", err, attemptedCompactionErr)
		}
		st.log.Warn(
			"context_compaction_retry_exhausted",
			"step", step,
			"messages_before", compactionMessagesBefore,
			"messages_after", len(st.messages),
			"known_input_tokens", decision.EstimatedInput,
		)
		return llm.Result{}, err
	}

	compactionMessagesBefore = len(st.messages)
	passiveDecision := decision
	passiveDecision.ShouldCompact = true
	passiveDecision.Reason = "context_length_error"
	if passiveDecision.EstimatedInput <= 0 {
		passiveDecision.EstimatedInput = estimateMainRequestTokens(st.messages, reqTools)
	}
	if passiveDecision.OutputReserve <= 0 {
		passiveDecision.OutputReserve = checkpointMaxOutputCap
	}
	if compactErr := e.compactContext(ctx, st, step, passiveDecision); compactErr != nil {
		return llm.Result{}, fmt.Errorf("%w; context compaction failed: %v", err, compactErr)
	}

	retryRequest := e.mainRequest(st, reqTools)
	handOutPrefix(st, step, reqTools)
	retryResult, retryErr := e.chatMainAttempt(ctx, st, retryRequest)
	if retryErr != nil {
		if llm.IsContextLengthError(retryErr) {
			st.log.Warn(
				"context_compaction_retry_exhausted",
				"step", step,
				"messages_before", compactionMessagesBefore,
				"messages_after", len(st.messages),
				"known_input_tokens", passiveDecision.EstimatedInput,
			)
		}
		return llm.Result{}, retryErr
	}
	e.recordSuccessfulMainInput(st, retryRequest, retryResult)
	st.protectedMessageIndexes = nil
	return retryResult, nil
}

// handOutPrefix gives RunOptions.OnPrefix the run's cached prefix as the request of its first
// step sends it: after the hooks and the compaction that come before that request, so with the
// checkpoint and the history the provider is really sent (and caches). A first request that is
// sent again after a compaction hands out the new prefix. Later steps hand out nothing: what
// they send before mister_morph_meta is this prefix until the context is compacted again.
func handOutPrefix(st *engineLoopState, step int, reqTools []llm.Tool) {
	if st.onPrefix == nil || st.metaMessageIndex == nil || step != 0 {
		return
	}
	meta := *st.metaMessageIndex
	if meta < 0 || meta > len(st.messages) {
		return
	}
	st.onPrefix(RunPrefix{
		SessionID:           st.sessionID,
		Model:               st.model,
		Scene:               st.scene,
		Messages:            append([]llm.Message(nil), st.messages[:meta]...),
		Tools:               append([]llm.Tool(nil), reqTools...),
		ReasoningDetails:    st.reasoningDetails,
		ContextWindowTokens: st.contextWindowTokens,
		fixedMessageCount:   st.fixedMessageCount,
		hasCheckpoint:       st.hasCheckpoint,
	})
}

// mainRequestLayout tags the messages of a main request: the system prompt, the summary of compacted
// context, history, this run's metadata and context messages, the current message (the first user
// message after them), and the steps of this run after it.
func mainRequestLayout(st *engineLoopState, request llm.Request) llm.RequestLayout {
	kinds := make([]string, len(request.Messages))
	meta := -1
	if st.metaMessageIndex != nil {
		meta = *st.metaMessageIndex
	}
	contextEnd := meta
	if meta >= 0 {
		contextEnd = meta + st.contextMessageCount
	}
	current := -1
	if meta >= 0 && contextEnd+1 < len(request.Messages) && normalizedMessageRole(request.Messages[contextEnd+1].Role) == "user" {
		current = contextEnd + 1
	}
	for i, message := range request.Messages {
		switch {
		case i < st.fixedMessageCount && normalizedMessageRole(message.Role) == "system":
			kinds[i] = llm.MessageKindSystem
		case st.hasCheckpoint && i == st.fixedMessageCount:
			kinds[i] = llm.MessageKindSummary
		case i == meta:
			kinds[i] = llm.MessageKindMeta
		case meta >= 0 && i > meta && i <= contextEnd:
			kinds[i] = llm.MessageKindContext
		case i == current:
			kinds[i] = llm.MessageKindCurrent
		case meta >= 0 && i > meta:
			kinds[i] = llm.MessageKindStep
		default:
			kinds[i] = llm.MessageKindHistory
		}
	}
	return llm.RequestLayout{MessageKinds: kinds}
}

func (e *Engine) mainRequest(st *engineLoopState, reqTools []llm.Tool) llm.Request {
	messages := st.messages
	if e.systemPromptCacheControl != nil && st.metaMessageIndex != nil && *st.metaMessageIndex > 1 {
		// Mark only the stable context before this run's metadata. Work on a
		// request copy so history, checkpoints and approval snapshots stay intact.
		index := *st.metaMessageIndex - 1
		messages = append([]llm.Message(nil), messages...)
		message := messages[index]
		message.Parts = append([]llm.Part(nil), message.Parts...)
		if len(message.Parts) == 0 && strings.TrimSpace(message.Content) != "" {
			message.Parts = []llm.Part{{Type: llm.PartTypeText, Text: message.Content}}
		}
		for i := len(message.Parts) - 1; i >= 0; i-- {
			if message.Parts[i].Type == llm.PartTypeText && strings.TrimSpace(message.Parts[i].Text) != "" {
				ctrl := *e.systemPromptCacheControl
				message.Parts[i].CacheControl = &ctrl
				break
			}
		}
		messages[index] = message
	}
	validateResult := validateMainResult
	if st.reacted {
		validateResult = validateMainResultAfterReaction
	}
	return llm.Request{
		SessionID:        st.sessionID,
		Model:            st.model,
		Scene:            st.scene,
		Messages:         messages,
		Tools:            reqTools,
		ForceJSON:        true,
		Parameters:       mainRequestParameters(st),
		ReasoningDetails: st.reasoningDetails,
		OnStream:         st.onStream,
		ValidateResult:   validateResult,
	}
}

func (e *Engine) chatMainAttempt(ctx context.Context, st *engineLoopState, request llm.Request) (llm.Result, error) {
	attemptCtx, cancelAttempt := context.WithCancelCause(ctx)
	defer cancelAttempt(nil)

	detector := NewRunawayStreamDetector()
	var runawayErr *RunawayStreamError
	baseStream := request.OnStream
	streamOpen := false
	request.OnStream = func(ev llm.StreamEvent) error {
		if err := detector.Observe(ev); err != nil {
			if errors.As(err, &runawayErr) {
				cancelAttempt(runawayErr)
			} else {
				cancelAttempt(err)
			}
			if streamOpen && baseStream != nil {
				_ = baseStream(llm.StreamEvent{Done: true})
				streamOpen = false
			}
			return err
		}
		if baseStream == nil {
			return nil
		}
		streamOpen = !ev.Done
		return baseStream(ev)
	}

	result, err := e.client.Chat(llm.WithRequestLayout(attemptCtx, mainRequestLayout(st, request)), request)
	if runawayErr != nil && ctx.Err() == nil {
		return llm.Result{}, runawayErr
	}
	if err != nil {
		var detected *RunawayStreamError
		if errors.As(err, &detected) && ctx.Err() == nil {
			return llm.Result{}, detected
		}
		if cause := context.Cause(attemptCtx); errors.As(cause, &detected) && ctx.Err() == nil {
			return llm.Result{}, detected
		}
		return llm.Result{}, err
	}
	for idx, tc := range result.ToolCalls {
		if period := DetectTrailingPeriod([]byte(tc.RawArguments)); period > 0 {
			return llm.Result{}, &RunawayStreamError{
				ToolIndex: idx,
				ToolName:  tc.Name,
				Period:    period,
				Bytes:     len(tc.RawArguments),
			}
		}
	}
	return result, nil
}

func (e *Engine) recordSuccessfulMainInput(st *engineLoopState, request llm.Request, result llm.Result) {
	st.lastMainMessageCount = len(request.Messages)
	if result.Usage.InputTokens > 0 {
		st.lastMainInputTokens = result.Usage.InputTokens
		st.hasLastMainInputTokens = true
		return
	}
	st.lastMainInputTokens = 0
	st.hasLastMainInputTokens = false
}

func (e *Engine) contextCompactionDecision(st *engineLoopState) contextCompactionDecision {
	decision := contextCompactionDecision{}
	if st == nil || !st.contextCompaction.Enabled {
		return decision
	}
	requestMaxTokens := requestMaxOutputTokens(mainRequestParameters(st))
	var trigger int
	decision.InputLimit, trigger, decision.OutputReserve = contextInputLimits(st.contextWindowTokens, st.contextCompaction, requestMaxTokens)
	if decision.InputLimit <= 0 {
		return decision
	}
	decision.TargetLimit = contextCompactionTargetLimit(decision.InputLimit, trigger, st.contextCompaction)

	if st.hasLastMainInputTokens {
		decision.EstimatedInput = st.lastMainInputTokens
		if st.lastMainMessageCount >= 0 && st.lastMainMessageCount < len(st.messages) {
			decision.EstimatedInput += estimateMessagesTokens(st.messages[st.lastMainMessageCount:])
		}
		if decision.EstimatedInput >= trigger {
			decision.ShouldCompact = true
			decision.Reason = "input_threshold"
		}
		return skipLowGainCompaction(st, decision, trigger)
	}

	// Before the first main request of a turn, and after a compaction, there is no measured input
	// to go by: the estimate decides. A conversation of one-step turns never has a measured input
	// when the decision is made, so it too compacts at the trigger, not only at the window's end.
	decision.EstimatedInput = estimateMainRequestTokens(st.messages, st.tools)
	switch {
	case decision.EstimatedInput > decision.InputLimit:
		decision.ShouldCompact = true
		decision.Reason = "estimated_input_over_limit"
	case decision.EstimatedInput >= trigger:
		decision.ShouldCompact = true
		decision.Reason = "input_threshold"
	}
	return skipLowGainCompaction(st, decision, trigger)
}

// skipLowGainCompaction turns down a compaction at the trigger that would fold too little.
// When what cannot be compacted (tools, system prompt, the checkpoint, the current message) is
// itself near or over the trigger, the input stays over it after a compaction, and without this
// every request would start with another one: a model call that folds the last turn into the
// checkpoint and gives the provider a new prefix to cache. A run with a checkpoint compacts
// again once enough has been added since it. A compaction for any other reason (input over the
// limit, a context length error, the user's own) is not turned down, and since the decision
// itself says no, a context length error after it still gets its compaction.
func skipLowGainCompaction(st *engineLoopState, decision contextCompactionDecision, trigger int) contextCompactionDecision {
	if !decision.ShouldCompact || decision.Reason != "input_threshold" {
		return decision
	}
	gain := compactableTokensSinceCheckpoint(st)
	minGain := minPreventiveCompactionGain(trigger)
	// Only a run that already has a checkpoint can compact over and over: its first compaction
	// goes ahead with whatever there is to fold. With nothing to fold (a first turn whose
	// fixed part is over the trigger) there is no compaction to try at all.
	if gain > 0 && (!st.hasCheckpoint || gain >= minGain) {
		return decision
	}
	if st.log != nil {
		st.log.Debug("context_compaction_skipped_low_gain",
			"new_compactable_tokens", gain,
			"min_gain_tokens", minGain,
			"trigger_tokens", trigger,
			"estimated_input_tokens", decision.EstimatedInput,
			"has_measured_input", st.hasLastMainInputTokens,
		)
	}
	decision.ShouldCompact = false
	decision.Reason = ""
	return decision
}

// minPreventiveCompactionGain is the least a compaction at the trigger must be able to fold, in
// estimated tokens: the size a checkpoint is expected to take, and for a small trigger an eighth
// of it, so a model with a small window still compacts at its trigger, not at its limit.
func minPreventiveCompactionGain(trigger int) int {
	return max(1, min(checkpointRetainedTokens, trigger/8))
}

// compactableTokensSinceCheckpoint estimates what a compaction now could fold that no
// checkpoint holds yet: the compactable prefix of the transcript, less the checkpoint message
// (it would only be rewritten) and less the runtime messages a compaction keeps.
func compactableTokensSinceCheckpoint(st *engineLoopState) int {
	blocks := buildTranscriptBlocks(st.messages, transcriptBlockOptions{
		FixedMessageCount:           st.fixedMessageCount,
		MetaMessageIndex:            st.metaMessageIndex,
		ContextMessageCount:         st.contextMessageCount,
		PendingToolCallIDs:          pendingToolCallIDs(st.pendingTool),
		ProtectedMessageIndexes:     st.protectedMessageIndexes,
		PreparedImageMessageIndexes: imageMessageIndexes(st.messages),
	})
	if len(blocks) < 2 {
		return 0
	}
	total := 0
	previousEnd := blocks[0].Start
	// As selectTranscriptPrefix walks them: the last block is never folded.
	for i := 0; i < len(blocks)-1; i++ {
		block := blocks[i]
		if !block.Compactable || block.Start != previousEnd || block.End <= block.Start {
			break
		}
		previousEnd = block.End
		if block.Meta || (st.hasCheckpoint && block.Start == st.fixedMessageCount) {
			continue
		}
		total += block.EstimatedTokens
	}
	return total
}

func (e *Engine) manualContextCompactionDecision(st *engineLoopState) contextCompactionDecision {
	decision := e.contextCompactionDecision(st)
	decision.ShouldCompact = true
	decision.CompactFullPrefix = true
	decision.Reason = ContextCompactionReasonManual
	if decision.EstimatedInput <= 0 {
		decision.EstimatedInput = estimateMainRequestTokens(st.messages, st.tools)
	}
	if decision.OutputReserve <= 0 {
		decision.OutputReserve = checkpointMaxOutputCap
	}
	return decision
}

func (e *Engine) compactContext(ctx context.Context, st *engineLoopState, step int, decision contextCompactionDecision) (err error) {
	EmitEvent(ctx, nil, Event{
		Kind:       EventKindContextCompactionStart,
		Step:       step,
		ActivityID: "context_compaction",
		Status:     "running",
		Reason:     decision.Reason,
	})
	defer func() {
		if err == nil {
			return
		}
		EmitEvent(ctx, nil, Event{
			Kind:       EventKindContextCompactionFailed,
			Step:       step,
			ActivityID: "context_compaction",
			Status:     "failed",
			Reason:     decision.Reason,
			Error:      err.Error(),
		})
	}()

	if st == nil || st.checkpointStore == nil {
		return fmt.Errorf("context checkpoint store is unavailable")
	}
	pendingToolCallIDs := pendingToolCallIDs(st.pendingTool)
	allImageIndexes := imageMessageIndexes(st.messages)
	blocks := buildTranscriptBlocks(st.messages, transcriptBlockOptions{
		FixedMessageCount:           st.fixedMessageCount,
		MetaMessageIndex:            st.metaMessageIndex,
		ContextMessageCount:         st.contextMessageCount,
		PendingToolCallIDs:          pendingToolCallIDs,
		ProtectedMessageIndexes:     st.protectedMessageIndexes,
		PreparedImageMessageIndexes: allImageIndexes,
	})
	targetTokens := contextCompactionReleaseTarget(decision, st, blocks)
	selection, ok := selectTranscriptPrefix(blocks, targetTokens)
	if !ok {
		return ErrNoSafeCompactionPrefix
	}

	initialSelection := selection
	roots := pathroots.Resolve(ctx, e.engineToolsConfig.PathRoots)
	prepared, prepareErr := prepareCompactionImages(ctx, st.messages[selection.Start:selection.End], roots)
	if prepareErr != nil {
		return fmt.Errorf("prepare context images: %w", prepareErr)
	}
	preparedFullIndexes := make(map[int]struct{}, len(prepared.PreparedMessageIndexes))
	for relativeIndex := range prepared.PreparedMessageIndexes {
		preparedFullIndexes[selection.Start+relativeIndex] = struct{}{}
	}
	blocks = buildTranscriptBlocks(st.messages, transcriptBlockOptions{
		FixedMessageCount:           st.fixedMessageCount,
		MetaMessageIndex:            st.metaMessageIndex,
		ContextMessageCount:         st.contextMessageCount,
		PendingToolCallIDs:          pendingToolCallIDs,
		ProtectedMessageIndexes:     st.protectedMessageIndexes,
		PreparedImageMessageIndexes: preparedFullIndexes,
	})
	selection, ok = selectTranscriptPrefix(blocks, targetTokens)
	if !ok || selection.Start != initialSelection.Start || selection.End > initialSelection.End {
		return compactionImageSelectionError(prepared.Failures)
	}

	relativeEnd := selection.End - initialSelection.Start
	messagesToCompact := cloneMessagesForCompaction(prepared.Messages[:relativeEnd])
	for i := len(selection.Kept) - 1; i >= 0; i-- {
		index := selection.Kept[i] - selection.Start
		messagesToCompact = append(messagesToCompact[:index], messagesToCompact[index+1:]...)
	}
	references, imageParts := selectedPreparedImages(prepared, relativeEnd)
	payloadRaw, err := json.Marshal(messagesToCompactPayload{Messages: messagesToCompact})
	if err != nil {
		return fmt.Errorf("encode messages to compact: %w", err)
	}
	userMessage := llm.Message{Role: "user", Content: string(payloadRaw)}
	if len(imageParts) > 0 {
		userMessage.Parts = append(userMessage.Parts, llm.Part{Type: llm.PartTypeText, Text: string(payloadRaw)})
		userMessage.Parts = append(userMessage.Parts, imageParts...)
	}

	maxOutputTokens := checkpointMaxOutputTokens(decision.OutputReserve)
	if maxOutputTokens <= 0 {
		maxOutputTokens = checkpointMaxOutputCap
	}
	messages := []llm.Message{{Role: "system", Content: contextCheckpointSystemPrompt}, userMessage}
	result, duration, err := e.requestCheckpoint(ctx, st, step, decision, messages, maxOutputTokens)
	if llm.IsContextLengthError(err) && maxOutputTokens > checkpointRetryMaxOutput {
		// Providers count the output cap against the context window: a smaller one may fit.
		result, duration, err = e.requestCheckpoint(ctx, st, step, decision, messages, checkpointRetryMaxOutput)
	}
	if err != nil {
		return fmt.Errorf("generate context checkpoint: %w", err)
	}
	st.agentCtx.AddUsage(result.Usage, duration)

	resultRaw, err := checkpointResultJSON(result)
	if err != nil {
		return err
	}
	requiredFiles := make([]string, 0, len(references))
	for _, ref := range references {
		requiredFiles = append(requiredFiles, ref.Path)
	}
	content, err := parseCheckpointContent(resultRaw, checkpointValidationOptions{
		RequireUserIntent:      selectionContainsUserMessage(st.messages, selection),
		RequiredFileReferences: requiredFiles,
	})
	if err != nil {
		return fmt.Errorf("validate context checkpoint: %w", err)
	}
	checkpointMessage, err := buildCheckpointMessage(content)
	if err != nil {
		return fmt.Errorf("build context checkpoint: %w", err)
	}
	newMessages, err := replaceMessagesWithCheckpoint(st.messages, st.fixedMessageCount, selection, checkpointMessage)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	expectedRevision := int64(0)
	createdAt := now
	compactionCount := 1
	coveredThrough := coveredThroughForSelection(selection, st.messageBoundaries)
	if st.hasCheckpoint {
		expectedRevision = st.checkpoint.Revision
		if !st.checkpoint.CreatedAt.IsZero() {
			createdAt = st.checkpoint.CreatedAt
		}
		compactionCount = st.checkpoint.CompactionCount + 1
		if coveredThrough == "" {
			coveredThrough = st.checkpoint.CoveredThrough
		}
	}
	checkpoint := ContextCheckpoint{
		Version:         1,
		Revision:        expectedRevision + 1,
		Message:         checkpointMessage,
		CoveredThrough:  coveredThrough,
		SourceModel:     st.model,
		SourceRunID:     st.runID,
		CompactionCount: compactionCount,
		CreatedAt:       createdAt,
		UpdatedAt:       now,
	}
	if err := st.checkpointStore.Save(ctx, expectedRevision, checkpoint); err != nil {
		return fmt.Errorf("persist context checkpoint: %w", err)
	}

	oldMessageCount := len(st.messages)
	if st.metaMessageIndex != nil {
		index := *st.metaMessageIndex
		if kept := slices.Index(selection.Kept, index); kept >= 0 {
			index = selection.Start + 1 + kept
		} else if index >= selection.End {
			index -= selection.End - selection.Start - 1 - len(selection.Kept)
		}
		st.metaMessageIndex = &index
	}
	st.messages = newMessages
	st.messageBoundaries = replaceMessageBoundaries(st.messageBoundaries, selection, coveredThrough)
	st.protectedMessageIndexes = replaceProtectedMessageIndexes(st.protectedMessageIndexes, selection)
	st.checkpoint = checkpoint
	st.hasCheckpoint = true
	st.lastMainInputTokens = 0
	st.lastMainMessageCount = len(st.messages)
	st.hasLastMainInputTokens = false
	EmitEvent(ctx, nil, Event{
		Kind:       EventKindContextCompactionDone,
		Step:       step,
		ActivityID: "context_compaction",
		Status:     "done",
		Reason:     decision.Reason,
		Args: map[string]any{
			"messages_before": oldMessageCount,
			"messages_after":  len(st.messages),
			"revision":        checkpoint.Revision,
		},
	})
	return nil
}

// requestCheckpoint asks for one checkpoint and reports how long the request took. A failure is logged
// with its limits and never with the messages.
func (e *Engine) requestCheckpoint(ctx context.Context, st *engineLoopState, step int, decision contextCompactionDecision, messages []llm.Message, maxOutputTokens int) (llm.Result, time.Duration, error) {
	parameters := cloneRequestParameters(st.extraParams)
	parameters["max_tokens"] = maxOutputTokens
	startedAt := time.Now()
	result, err := e.client.Chat(ctx, llm.Request{
		Model:             st.model,
		Scene:             contextCompactionScene(st.scene),
		Messages:          messages,
		ForceJSON:         true,
		Parameters:        parameters,
		MinRequestTimeout: checkpointMinRequestTimeout,
		MaxRetries:        checkpointMaxAttempts,
	})
	elapsed := time.Since(startedAt)
	if err != nil {
		st.log.Warn(
			"context_checkpoint_request_failed",
			"step", step,
			"reason", decision.Reason,
			"max_output_tokens", maxOutputTokens,
			"output_reserve", decision.OutputReserve,
			"context_window_tokens", st.contextWindowTokens,
			"elapsed", elapsed,
			"error", err.Error(),
		)
	}
	return result, elapsed, err
}

func replaceProtectedMessageIndexes(indexes map[int]struct{}, selection transcriptSelection) map[int]struct{} {
	if len(indexes) == 0 {
		return nil
	}
	out := make(map[int]struct{}, len(indexes))
	removed := selection.End - selection.Start - len(selection.Kept)
	for index := range indexes {
		switch {
		case index < selection.Start:
			out[index] = struct{}{}
		case index >= selection.End:
			out[index-removed+1] = struct{}{}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func contextCompactionReleaseTarget(decision contextCompactionDecision, st *engineLoopState, blocks []transcriptBlock) int {
	if decision.CompactFullPrefix {
		target := 0
		for index := 0; index < len(blocks)-1; index++ {
			block := blocks[index]
			if !block.Compactable {
				break
			}
			target += block.EstimatedTokens
		}
		if target > 0 {
			return target
		}
		return 1
	}
	estimatedInput := decision.EstimatedInput
	if estimatedInput <= 0 {
		estimatedInput = estimateMainRequestTokens(st.messages, st.tools)
	}
	targetLimit := decision.TargetLimit
	if targetLimit <= 0 {
		targetLimit = decision.InputLimit
	}
	desiredInput := 0
	if targetLimit > 0 {
		desiredInput = int(float64(targetLimit) * contextCompactionTargetRatio)
	}
	target := estimatedInput - desiredInput + checkpointRetainedEstimate(decision.OutputReserve)
	if target > 0 {
		return target
	}
	for _, block := range blocks {
		if block.Compactable {
			return 1
		}
		break
	}
	return 1
}

func pendingToolCallIDs(pending *pendingToolSnapshot) map[string]struct{} {
	if pending == nil {
		return nil
	}
	out := make(map[string]struct{}, 1+len(pending.RemainingToolCalls))
	for _, call := range append([]ToolCall{pending.ToolCall}, pending.RemainingToolCalls...) {
		if id := strings.TrimSpace(call.ID); id != "" {
			out[id] = struct{}{}
		}
	}
	return out
}

func imageMessageIndexes(messages []llm.Message) map[int]struct{} {
	out := make(map[int]struct{})
	for index, message := range messages {
		if messageHasImagePart(message) {
			out[index] = struct{}{}
		}
	}
	return out
}

func compactionImageSelectionError(failures map[int]error) error {
	for index, err := range failures {
		if err != nil {
			return fmt.Errorf("%w: image message %d: %v", ErrNoSafeCompactionPrefix, index, err)
		}
	}
	return ErrNoSafeCompactionPrefix
}

func selectedPreparedImages(prepared preparedCompactionImages, relativeEnd int) ([]contextImageReference, []llm.Part) {
	var references []contextImageReference
	var imageParts []llm.Part
	seenReferences := make(map[string]struct{})
	seenParts := make(map[string]struct{})
	for index := 0; index < relativeEnd; index++ {
		for _, ref := range prepared.ReferencesByMessage[index] {
			if _, ok := seenReferences[ref.SHA256]; ok {
				continue
			}
			seenReferences[ref.SHA256] = struct{}{}
			references = append(references, ref)
		}
		for _, part := range prepared.ImagePartsByMessage[index] {
			hash := part.DataBase64
			if _, ok := seenParts[hash]; ok {
				continue
			}
			seenParts[hash] = struct{}{}
			imageParts = append(imageParts, part)
		}
	}
	return references, imageParts
}

func checkpointResultJSON(result llm.Result) ([]byte, error) {
	if strings.TrimSpace(result.Text) != "" {
		return []byte(strings.TrimSpace(result.Text)), nil
	}
	if result.JSON != nil {
		raw, err := json.Marshal(result.JSON)
		if err != nil {
			return nil, fmt.Errorf("encode context checkpoint result: %w", err)
		}
		return raw, nil
	}
	return nil, fmt.Errorf("context checkpoint result is empty")
}

func selectionContainsUserMessage(messages []llm.Message, selection transcriptSelection) bool {
	for index := selection.Start; index < selection.End && index < len(messages); index++ {
		if slices.Contains(selection.Kept, index) {
			continue
		}
		if normalizedMessageRole(messages[index].Role) == "user" {
			return true
		}
	}
	return false
}

func replaceMessageBoundaries(boundaries map[int]string, selection transcriptSelection, checkpointBoundary string) map[int]string {
	out := make(map[int]string, len(boundaries)+1)
	removed := selection.End - selection.Start - len(selection.Kept)
	for index, boundary := range boundaries {
		switch {
		case index < selection.Start:
			out[index] = boundary
		case index >= selection.End:
			out[index-removed+1] = boundary
		}
	}
	if checkpointBoundary = strings.TrimSpace(checkpointBoundary); checkpointBoundary != "" {
		out[selection.Start] = checkpointBoundary
	}
	return out
}

func estimateMainRequestTokens(messages []llm.Message, requestTools []llm.Tool) int {
	total := estimateMessagesTokens(messages)
	for _, tool := range requestTools {
		raw, err := json.Marshal(tool)
		if err != nil {
			continue
		}
		total += (len(raw) + 2) / 3
	}
	return total
}

func requestMaxOutputTokens(parameters map[string]any) int {
	if len(parameters) == 0 {
		return 0
	}
	return positiveIntParameter(parameters["max_tokens"])
}

func positiveIntParameter(value any) int {
	switch typed := value.(type) {
	case int:
		if typed > 0 {
			return typed
		}
	case int64:
		if typed > 0 && typed <= int64(^uint(0)>>1) {
			return int(typed)
		}
	case float64:
		if typed > 0 && typed <= float64(^uint(0)>>1) {
			return int(typed)
		}
	case json.Number:
		if parsed, err := strconv.Atoi(string(typed)); err == nil && parsed > 0 {
			return parsed
		}
	}
	return 0
}

func cloneRequestParameters(parameters map[string]any) map[string]any {
	out := make(map[string]any, len(parameters)+1)
	for key, value := range parameters {
		out[key] = value
	}
	return out
}

func contextCompactionScene(scene string) string {
	scene = strings.TrimSpace(scene)
	if scene == "" {
		return "agent.context_compact"
	}
	if strings.HasSuffix(scene, ".loop") {
		scene = strings.TrimSuffix(scene, ".loop")
	}
	return scene + ".context_compact"
}
