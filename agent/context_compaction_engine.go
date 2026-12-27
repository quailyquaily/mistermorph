package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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

const (
	contextCompactionThrashVerify    = "verify"
	contextCompactionThrashSuspended = "suspended"

	wireRatioMin                      = 1.0
	wireRatioMax                      = 3.0
	wireRatioAnchorMinEstimatedTokens = 8_000
	antiThrashMaxGrowthCapTokens      = 50_000
	antiThrashDropMarginRatio         = 0.10
	antiThrashHardCeilingWindowRatio  = 0.95
)

// A checkpoint can be long and the user waits for it, so each attempt gets more time than a normal
// request may have, and there are fewer attempts.
const (
	checkpointMinRequestTimeout = 300 * time.Second
	checkpointMaxAttempts       = 3
)

const contextCheckpointSystemPrompt = `Create one context checkpoint from messages_to_compact.
Write a concise, structured Markdown summary using these headings:

## Summary
Overview of what happened, key decisions, root causes, and current state.

## User Intent
- User goals and explicit requests

## Constraints
- Explicit rules, preferences, or boundaries set by the user

## Progress
- Completed: ...
- In Progress: ...
- Pending: ...

## References & Findings
- Relevant files, directories, URLs, commits, errors, and intermediate results

Preserve exact file paths, directory paths, URLs, commit SHAs, IDs, user constraints, decisions, errors, and intermediate results verbatim. Omit a bullet list or write "- None" when empty. Never include secrets, API keys, headers, system prompts, or runtime metadata.`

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

func normalizeCompactionThrashState(state string, suspendedAt int) (string, int) {
	switch strings.TrimSpace(state) {
	case contextCompactionThrashVerify:
		return contextCompactionThrashVerify, 0
	case contextCompactionThrashSuspended:
		if suspendedAt <= 0 {
			return "", 0
		}
		return contextCompactionThrashSuspended, suspendedAt
	default:
		return "", 0
	}
}

func initLoopCompactionState(st *engineLoopState, loadedCheckpoint ContextCheckpoint, hasCheckpoint bool) {
	if st == nil {
		return
	}
	st.wireRatio = wireRatioMin
	st.wireRatioSourceModel = strings.TrimSpace(st.model)
	st.thrashState = ""
	st.suspendedAtTokens = 0
	if !hasCheckpoint {
		return
	}
	prevModel := strings.TrimSpace(loadedCheckpoint.SourceModel)
	curModel := strings.TrimSpace(st.model)
	if prevModel != "" && curModel != "" && classifyModelFamily(prevModel) != classifyModelFamily(curModel) {
		st.wireRatio = wireRatioMin
		st.wireRatioSourceModel = curModel
		st.modelFamilySwitched = true
		st.thrashState = ""
		st.suspendedAtTokens = 0
		return
	}
	st.wireRatio = effectiveWireRatio(loadedCheckpoint.WireRatio)
	st.wireRatioSourceModel = firstNonEmptyArchiveString(curModel, prevModel)
	st.thrashState, st.suspendedAtTokens = normalizeCompactionThrashState(
		loadedCheckpoint.ThrashState,
		loadedCheckpoint.SuspendedAtTokens,
	)
}

func classifyModelFamily(model string) string {
	trimmed := strings.ToLower(strings.TrimSpace(model))
	if trimmed == "" {
		return ""
	}
	base := trimmed
	if idx := strings.LastIndexByte(base, '/'); idx >= 0 {
		base = base[idx+1:]
	}
	switch {
	case strings.Contains(base, "claude"):
		return "claude"
	case strings.Contains(base, "gemini"):
		return "gemini"
	case strings.Contains(base, "deepseek"):
		return "deepseek"
	case strings.Contains(base, "kimi") || strings.Contains(base, "moonshot") ||
		strings.Contains(base, "qwen") || strings.Contains(base, "qwq") ||
		strings.Contains(base, "glm"):
		return "kimi-qwen-glm"
	case strings.Contains(base, "gpt") || isOpenAIOSeriesModel(base):
		return "gpt-o"
	default:
		return trimmed
	}
}

func isOpenAIOSeriesModel(base string) bool {
	if len(base) < 2 || base[0] != 'o' || base[1] < '0' || base[1] > '9' {
		return false
	}
	if len(base) == 2 {
		return true
	}
	switch base[2] {
	case '-', '_', '.':
		return true
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return len(base) == 3 || base[3] == '-' || base[3] == '_' || base[3] == '.'
	default:
		return false
	}
}

func clampWireRatio(ratio float64) float64 {
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < wireRatioMin {
		return wireRatioMin
	}
	if ratio > wireRatioMax {
		return wireRatioMax
	}
	return ratio
}

func effectiveWireRatio(ratio float64) float64 {
	if ratio <= 0 {
		return wireRatioMin
	}
	return clampWireRatio(ratio)
}

func scaleTokensByWireRatio(tokens int, ratio float64) int {
	if tokens <= 0 {
		return 0
	}
	r := effectiveWireRatio(ratio)
	if r <= wireRatioMin {
		return tokens
	}
	return int(math.Round(float64(tokens) * r))
}

func syncCompactionModelFamily(st *engineLoopState) {
	if st == nil {
		return
	}
	if st.wireRatio <= 0 {
		st.wireRatio = wireRatioMin
	}
	cur := strings.TrimSpace(st.model)
	prev := strings.TrimSpace(st.wireRatioSourceModel)
	if prev == "" && st.hasCheckpoint {
		prev = strings.TrimSpace(st.checkpoint.SourceModel)
	}
	if cur != "" && prev != "" && classifyModelFamily(cur) != classifyModelFamily(prev) {
		st.wireRatio = wireRatioMin
		st.wireRatioSourceModel = cur
		st.modelFamilySwitched = true
		st.thrashState = ""
		st.suspendedAtTokens = 0
		return
	}
	if st.wireRatioSourceModel == "" && cur != "" {
		st.wireRatioSourceModel = cur
	}
}

func isPreventiveCompactionReason(reason string) bool {
	return reason == "input_threshold" || reason == "estimated_input_over_limit"
}

func antiThrashRearmCeiling(suspendedAtTokens int, windowTokens int64) int {
	if windowTokens <= 0 || windowTokens > int64(^uint(0)>>1) {
		return suspendedAtTokens + antiThrashMaxGrowthCapTokens
	}
	window := int(windowTokens)
	growthAllowance := min(antiThrashMaxGrowthCapTokens, window/10)
	hardCeiling := int(float64(window) * antiThrashHardCeilingWindowRatio)
	return min(suspendedAtTokens+growthAllowance, hardCeiling)
}

func shouldRearmAntiThrash(st *engineLoopState, currentTokens int, targetLimit int) bool {
	if st == nil || st.thrashState != contextCompactionThrashSuspended {
		return false
	}
	if st.contextWindowTokens > 0 && currentTokens > antiThrashRearmCeiling(st.suspendedAtTokens, st.contextWindowTokens) {
		return true
	}
	dropRatio := st.contextCompaction.TriggerRatio - antiThrashDropMarginRatio
	if targetLimit > 0 && dropRatio > 0 && float64(currentTokens) < float64(targetLimit)*dropRatio {
		return true
	}
	return false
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
			e.persistCheckpointCompactionMetadata(ctx, st)
		}
	} else {
		e.persistCheckpointCompactionMetadata(ctx, st)
	}

	request := e.mainRequest(st, reqTools)
	handOutPrefix(st, step, reqTools)
	result, err := e.chatMainAttempt(ctx, st, request)
	if err == nil {
		e.recordSuccessfulMainInput(ctx, st, request, result)
		st.protectedMessageIndexes = nil
		return result, nil
	}
	if !st.contextCompaction.Enabled || !llm.IsContextLengthError(err) {
		return llm.Result{}, err
	}
	// Reactive context_length_error always re-arms anti-thrash suspension.
	st.thrashState = ""
	st.suspendedAtTokens = 0

	if attemptedCompaction {
		// If preventive compaction itself failed due to IsContextLengthError, fall through to
		// reactive compaction so the deterministic fallback can truncate/archive oldest blocks.
		if attemptedCompactionErr != nil && !llm.IsContextLengthError(attemptedCompactionErr) {
			e.persistCheckpointCompactionMetadata(ctx, st)
			return llm.Result{}, fmt.Errorf("%w; context compaction failed: %v", err, attemptedCompactionErr)
		}
		if attemptedCompactionErr == nil {
			e.persistCheckpointCompactionMetadata(ctx, st)
			st.log.Warn(
				"context_compaction_retry_exhausted",
				"step", step,
				"messages_before", compactionMessagesBefore,
				"messages_after", len(st.messages),
				"known_input_tokens", decision.EstimatedInput,
			)
			return llm.Result{}, err
		}
	}

	compactionMessagesBefore = len(st.messages)
	passiveDecision := decision
	passiveDecision.ShouldCompact = true
	passiveDecision.Reason = "context_length_error"
	if passiveDecision.EstimatedInput <= 0 {
		passiveDecision.EstimatedInput = scaleTokensByWireRatio(estimateMainRequestTokens(st.messages, reqTools), effectiveWireRatio(st.wireRatio))
	}
	if passiveDecision.OutputReserve <= 0 {
		passiveDecision.OutputReserve = checkpointMaxOutputCap
	}
	if compactErr := e.compactContext(ctx, st, step, passiveDecision); compactErr != nil {
		e.persistCheckpointCompactionMetadata(ctx, st)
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
	e.recordSuccessfulMainInput(ctx, st, retryRequest, retryResult)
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

func (e *Engine) persistCheckpointCompactionMetadata(ctx context.Context, st *engineLoopState) {
	if st == nil || !st.hasCheckpoint || st.checkpointStore == nil {
		return
	}
	if st.checkpoint.Version <= 0 || st.checkpoint.Revision <= 0 {
		return
	}
	wantThrash, wantSuspended := normalizeCompactionThrashState(st.thrashState, st.suspendedAtTokens)
	curThrash, curSuspended := normalizeCompactionThrashState(st.checkpoint.ThrashState, st.checkpoint.SuspendedAtTokens)
	wantRatio := effectiveWireRatio(st.wireRatio)
	curRatio := effectiveWireRatio(st.checkpoint.WireRatio)
	prevModel := strings.TrimSpace(st.checkpoint.SourceModel)
	wantModel := firstNonEmptyArchiveString(st.wireRatioSourceModel, st.model, prevModel)

	familyChanged := prevModel != "" && wantModel != "" && classifyModelFamily(prevModel) != classifyModelFamily(wantModel)
	ratioChanged := math.Abs(wantRatio-curRatio) > 1e-12
	thrashChanged := wantThrash != curThrash || wantSuspended != curSuspended
	if !familyChanged && !ratioChanged && !thrashChanged {
		return
	}

	updated := cloneContextCheckpoint(st.checkpoint)
	expectedRevision := updated.Revision
	updated.Revision = expectedRevision + 1
	updated.SourceModel = wantModel
	updated.WireRatio = wantRatio
	updated.ThrashState = wantThrash
	updated.SuspendedAtTokens = wantSuspended
	updated.UpdatedAt = time.Now().UTC()

	saveCtx := ctx
	if ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		saveCtx = context.WithoutCancel(ctx)
	}
	if err := st.checkpointStore.Save(saveCtx, expectedRevision, updated); err != nil {
		if st.log != nil {
			st.log.Warn("context_checkpoint_metadata_save_failed", "revision", expectedRevision, "error", err.Error())
		}
		return
	}
	st.checkpoint = updated
}

func (e *Engine) recordSuccessfulMainInput(ctx context.Context, st *engineLoopState, request llm.Request, result llm.Result) {
	if st == nil {
		return
	}
	syncCompactionModelFamily(st)
	st.lastMainMessageCount = len(request.Messages)
	if measured := result.Usage.InputTokens; measured > 0 {
		st.lastMainInputTokens = measured
		st.hasLastMainInputTokens = true
		st.modelFamilySwitched = false

		estimated := estimateMainRequestTokens(request.Messages, request.Tools)
		if estimated >= wireRatioAnchorMinEstimatedTokens {
			st.wireRatio = clampWireRatio(float64(measured) / float64(estimated))
			if cur := strings.TrimSpace(st.model); cur != "" {
				st.wireRatioSourceModel = cur
			}
		}

		requestMaxTokens := requestMaxOutputTokens(mainRequestParameters(st))
		inputLimit, trigger, _ := contextInputLimits(st.contextWindowTokens, st.contextCompaction, requestMaxTokens)
		targetLimit := contextCompactionTargetLimit(inputLimit, trigger, st.contextCompaction)
		if targetLimit <= 0 {
			targetLimit = inputLimit
		}
		switch st.thrashState {
		case contextCompactionThrashVerify:
			if trigger > 0 && measured >= trigger {
				st.thrashState = contextCompactionThrashSuspended
				st.suspendedAtTokens = measured
			} else {
				st.thrashState = ""
				st.suspendedAtTokens = 0
			}
		case contextCompactionThrashSuspended:
			if shouldRearmAntiThrash(st, measured, targetLimit) {
				st.thrashState = ""
				st.suspendedAtTokens = 0
			}
		}
		e.persistCheckpointCompactionMetadata(ctx, st)
		return
	}
	st.lastMainInputTokens = 0
	st.hasLastMainInputTokens = false
	e.persistCheckpointCompactionMetadata(ctx, st)
}

func (e *Engine) contextCompactionDecision(st *engineLoopState) contextCompactionDecision {
	decision := contextCompactionDecision{}
	if st == nil || !st.contextCompaction.Enabled {
		return decision
	}
	syncCompactionModelFamily(st)

	requestMaxTokens := requestMaxOutputTokens(mainRequestParameters(st))
	var trigger int
	decision.InputLimit, trigger, decision.OutputReserve = contextInputLimits(st.contextWindowTokens, st.contextCompaction, requestMaxTokens)
	if decision.InputLimit <= 0 {
		return decision
	}
	decision.TargetLimit = contextCompactionTargetLimit(decision.InputLimit, trigger, st.contextCompaction)

	ratio := effectiveWireRatio(st.wireRatio)
	fullHeuristic := scaleTokensByWireRatio(estimateMainRequestTokens(st.messages, st.tools), ratio)

	if st.hasLastMainInputTokens {
		anchored := st.lastMainInputTokens
		if st.lastMainMessageCount >= 0 && st.lastMainMessageCount < len(st.messages) {
			anchored += scaleTokensByWireRatio(estimateMessagesTokens(st.messages[st.lastMainMessageCount:]), ratio)
		}
		if st.modelFamilySwitched {
			decision.EstimatedInput = max(anchored, fullHeuristic)
		} else {
			decision.EstimatedInput = anchored
		}
	} else {
		// Before the first main request of a turn, and after a compaction, there is no measured input
		// to go by: the estimate decides. A conversation of one-step turns never has a measured input
		// when the decision is made, so it too compacts at the trigger, not only at the window's end.
		decision.EstimatedInput = fullHeuristic
	}

	if st.thrashState == contextCompactionThrashSuspended {
		targetLimit := decision.TargetLimit
		if targetLimit <= 0 {
			targetLimit = decision.InputLimit
		}
		if shouldRearmAntiThrash(st, decision.EstimatedInput, targetLimit) {
			st.thrashState = ""
			st.suspendedAtTokens = 0
		} else {
			if st.log != nil {
				st.log.Debug("context_compaction_suspended_anti_thrash",
					"suspended_at_tokens", st.suspendedAtTokens,
					"estimated_input_tokens", decision.EstimatedInput,
					"trigger_tokens", trigger,
				)
			}
			return decision
		}
	}

	if st.hasLastMainInputTokens && !st.modelFamilySwitched {
		if decision.EstimatedInput >= trigger {
			decision.ShouldCompact = true
			decision.Reason = "input_threshold"
		}
		return skipLowGainCompaction(st, decision, trigger)
	}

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
	gain := scaleTokensByWireRatio(compactableTokensSinceCheckpoint(st), effectiveWireRatio(st.wireRatio))
	targetLimit := decision.TargetLimit
	if targetLimit <= 0 {
		targetLimit = decision.InputLimit
	}
	clearPlan := planToolOutputClearing(
		st.messages,
		transcriptBlockOptions{
			FixedMessageCount:           st.fixedMessageCount,
			MetaMessageIndex:            st.metaMessageIndex,
			ContextMessageCount:         st.contextMessageCount,
			PendingToolCallIDs:          pendingToolCallIDs(st.pendingTool),
			ProtectedMessageIndexes:     st.protectedMessageIndexes,
			PreparedImageMessageIndexes: imageMessageIndexes(st.messages),
		},
		toolClearProtectTokens(targetLimit, decision.EstimatedInput),
		false,
		alreadyClearedIDSet(st.checkpoint, st.hasCheckpoint),
		"",
	)
	if clearPlan.MeetsThreshold {
		gain = max(gain, scaleTokensByWireRatio(clearPlan.TotalSavedTokens, effectiveWireRatio(st.wireRatio)))
	}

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
		decision.EstimatedInput = scaleTokensByWireRatio(estimateMainRequestTokens(st.messages, st.tools), effectiveWireRatio(st.wireRatio))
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
	syncCompactionModelFamily(st)

	now := time.Now().UTC()
	roots := pathroots.Resolve(ctx, e.engineToolsConfig.PathRoots)
	archiveSlug := resolveCompactionArchiveSlug(ctx, st.sessionID, st.runID)
	prevArchives := previousArchivePathsFromCheckpoint(st.checkpoint, st.hasCheckpoint)
	origMessages := cloneMessagesForCompaction(st.messages)

	pendingIDs := pendingToolCallIDs(st.pendingTool)
	allImageIndexes := imageMessageIndexes(origMessages)
	baseBlockOpts := transcriptBlockOptions{
		FixedMessageCount:           st.fixedMessageCount,
		MetaMessageIndex:            st.metaMessageIndex,
		ContextMessageCount:         st.contextMessageCount,
		PendingToolCallIDs:          pendingIDs,
		ProtectedMessageIndexes:     st.protectedMessageIndexes,
		PreparedImageMessageIndexes: allImageIndexes,
	}

	targetLimit := decision.TargetLimit
	if targetLimit <= 0 {
		targetLimit = decision.InputLimit
	}
	isReactive := decision.Reason == "context_length_error"
	ratio := effectiveWireRatio(st.wireRatio)

	// Stage 1: deterministic kept-tail / transcript tool output clearing pass.
	archiveHint := predictNextCompactionArchiveAliasPath(roots, archiveSlug, now)
	protectTokens := toolClearProtectTokens(targetLimit, decision.EstimatedInput)
	clearPlan := planToolOutputClearing(
		origMessages,
		baseBlockOpts,
		protectTokens,
		isReactive,
		alreadyClearedIDSet(st.checkpoint, st.hasCheckpoint),
		archiveHint,
	)

	baseEstimatedInput := decision.EstimatedInput
	if baseEstimatedInput <= 0 {
		baseEstimatedInput = scaleTokensByWireRatio(estimateMainRequestTokens(origMessages, st.tools), ratio)
	}
	if isReactive && targetLimit > 0 && baseEstimatedInput < targetLimit {
		baseEstimatedInput = targetLimit
	}
	effectiveSaved := scaleTokensByWireRatio(clearPlan.TotalSavedTokens, ratio)
	postClearEstimatedInput := max(1, baseEstimatedInput-effectiveSaved)
	desiredInput := 0
	if targetLimit > 0 {
		desiredInput = int(float64(targetLimit) * contextCompactionTargetRatio)
	}

	if clearPlan.MeetsThreshold && !decision.CompactFullPrefix && targetLimit > 0 && postClearEstimatedInput <= desiredInput {
		return e.commitStage1OnlyCompaction(ctx, st, step, decision, origMessages, clearPlan, roots, archiveSlug, prevArchives, now)
	}

	workingMessages := origMessages
	workingDecision := decision
	if clearPlan.MeetsThreshold {
		workingMessages, _, _ = applyToolOutputClearing(origMessages, clearPlan.Candidates, archiveHint)
		workingDecision.EstimatedInput = postClearEstimatedInput
	}

	blocks := buildTranscriptBlocks(workingMessages, transcriptBlockOptions{
		FixedMessageCount:           st.fixedMessageCount,
		MetaMessageIndex:            st.metaMessageIndex,
		ContextMessageCount:         st.contextMessageCount,
		PendingToolCallIDs:          pendingIDs,
		ProtectedMessageIndexes:     st.protectedMessageIndexes,
		PreparedImageMessageIndexes: imageMessageIndexes(workingMessages),
	})
	targetTokens := contextCompactionReleaseTarget(workingDecision, st, blocks)
	selection, ok := selectTranscriptPrefix(blocks, targetTokens)
	if !ok {
		if clearPlan.MeetsThreshold {
			return e.commitStage1OnlyCompaction(ctx, st, step, decision, origMessages, clearPlan, roots, archiveSlug, prevArchives, now)
		}
		return ErrNoSafeCompactionPrefix
	}

	initialSelection := selection
	prepared, prepareErr := prepareCompactionImages(ctx, workingMessages[selection.Start:selection.End], roots)
	if prepareErr != nil {
		return fmt.Errorf("prepare context images: %w", prepareErr)
	}
	preparedFullIndexes := make(map[int]struct{}, len(prepared.PreparedMessageIndexes))
	for relativeIndex := range prepared.PreparedMessageIndexes {
		preparedFullIndexes[selection.Start+relativeIndex] = struct{}{}
	}
	blocks = buildTranscriptBlocks(workingMessages, transcriptBlockOptions{
		FixedMessageCount:           st.fixedMessageCount,
		MetaMessageIndex:            st.metaMessageIndex,
		ContextMessageCount:         st.contextMessageCount,
		PendingToolCallIDs:          pendingIDs,
		ProtectedMessageIndexes:     st.protectedMessageIndexes,
		PreparedImageMessageIndexes: preparedFullIndexes,
	})
	selection, ok = selectTranscriptPrefix(blocks, targetTokens)
	if !ok || selection.Start != initialSelection.Start || selection.End > initialSelection.End {
		if clearPlan.MeetsThreshold {
			return e.commitStage1OnlyCompaction(ctx, st, step, decision, origMessages, clearPlan, roots, archiveSlug, prevArchives, now)
		}
		return compactionImageSelectionError(prepared.Failures)
	}

	var keptTailCandidates []toolClearCandidate
	if clearPlan.MeetsThreshold {
		for _, cand := range clearPlan.Candidates {
			if cand.MessageIndex >= selection.End {
				keptTailCandidates = append(keptTailCandidates, cand)
			}
		}
	}

	// Stage 0: write lossless Markdown archive from origMessages BEFORE folding or clearing.
	archiveEntries := buildStage2ArchiveEntries(origMessages, st.fixedMessageCount, st.hasCheckpoint, selection, keptTailCandidates)
	archivePath, _ := writeCompactionArchive(archiveEntries, compactionArchiveWriteOptions{
		Roots:            roots,
		Slug:             archiveSlug,
		PreviousArchives: prevArchives,
		Now:              now,
		Log:              st.log,
	})

	// Ensure kept-tail placeholders match the exact archivePath written (or "" if archive skipped/failed).
	var newClearedIDs []string
	var newPlaceholders map[string]string
	if clearPlan.MeetsThreshold {
		workingMessages, _, _ = applyToolOutputClearing(origMessages, clearPlan.Candidates, archivePath)
		_, newClearedIDs, newPlaceholders = applyToolOutputClearing(origMessages, keptTailCandidates, archivePath)
	}

	relativeEnd := selection.End - initialSelection.Start
	preparedSlice := cloneMessagesForCompaction(prepared.Messages[:relativeEnd])
	if clearPlan.MeetsThreshold {
		// Sync exact archivePath placeholders into the prepared slice for any cleared prefix tool outputs.
		for _, cand := range clearPlan.Candidates {
			if cand.MessageIndex >= selection.Start && cand.MessageIndex < selection.End {
				relIdx := cand.MessageIndex - initialSelection.Start
				if relIdx >= 0 && relIdx < len(preparedSlice) {
					preparedSlice[relIdx].Content = buildClearedToolPlaceholder(cand.OrigBytes, cand.ToolCallID, archivePath)
					preparedSlice[relIdx].Parts = nil
				}
			}
		}
	}
	messagesToCompact := preparedSlice
	origMessagesToCompact := cloneMessagesForCompaction(origMessages[selection.Start:selection.End])
	for i := len(selection.Kept) - 1; i >= 0; i-- {
		index := selection.Kept[i] - selection.Start
		messagesToCompact = append(messagesToCompact[:index], messagesToCompact[index+1:]...)
		origMessagesToCompact = append(origMessagesToCompact[:index], origMessagesToCompact[index+1:]...)
	}

	references, imageParts := selectedPreparedImages(prepared, relativeEnd)
	requiredFiles := make([]string, 0, len(references))
	for _, ref := range references {
		requiredFiles = append(requiredFiles, ref.Path)
	}
	requireUserIntent := selectionContainsUserMessage(origMessages, selection)

	// Stage 3 (pre-summary): extract up to 200 handles deduped by latest mention and inject <identifiers>.
	identifiers := extractCompactionIdentifiers(origMessagesToCompact, st.checkpoint, st.hasCheckpoint)
	systemPrompt := buildCheckpointSystemPrompt(identifiers)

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
	reqMessages := []llm.Message{{Role: "system", Content: systemPrompt}, userMessage}
	result, duration, err := e.requestCheckpoint(ctx, st, step, decision, reqMessages, maxOutputTokens)
	if llm.IsContextLengthError(err) && maxOutputTokens > checkpointRetryMaxOutput {
		// Providers count the output cap against the context window: a smaller one may fit.
		result, duration, err = e.requestCheckpoint(ctx, st, step, decision, reqMessages, checkpointRetryMaxOutput)
	}

	var content checkpointContent
	if err != nil {
		if isReactive && llm.IsContextLengthError(err) {
			// Stage 5 reactive fallback: deterministic archiving & structural checkpoint when
			// requestCheckpoint itself fails with IsContextLengthError.
			content = buildDeterministicCheckpointContent(
				fmt.Sprintf("Deterministic context checkpoint created after summarization exceeded context length (%d messages archived). Inspect referenced compaction archives for exact transcript details.", len(origMessagesToCompact)),
				origMessagesToCompact,
				st.checkpoint,
				st.hasCheckpoint,
				requiredFiles,
				prevArchives,
				archivePath,
				requireUserIntent,
			)
		} else {
			return fmt.Errorf("generate context checkpoint: %w", err)
		}
	} else {
		st.agentCtx.AddUsage(result.Usage, duration)
		resultRaw, textErr := checkpointResultJSON(result)
		if textErr != nil {
			return textErr
		}
		content, err = parseLLMCheckpointResponse(resultRaw, llmCheckpointRepairOptions{
			RequireUserIntent:      requireUserIntent,
			FallbackUserIntents:    extractFallbackUserIntents(origMessagesToCompact, st.checkpoint, st.hasCheckpoint),
			RequiredFileReferences: requiredFiles,
		})
		if err != nil {
			return fmt.Errorf("validate context checkpoint: %w", err)
		}
		content.References.Files = mergeCheckpointArchiveReferences(content.References.Files, prevArchives, archivePath)
		// Stage 3 (post-summary): auto-preserve open/in-progress handles and short standing rules.
		content = applyCheckpointGapBackstop(content, origMessagesToCompact, st.checkpoint, st.hasCheckpoint)
		content = fitCheckpointContentToEnvelopeBudget(content, requiredFiles, requireUserIntent)
	}

	checkpointMessage, err := buildCheckpointMessage(content)
	if err != nil {
		return fmt.Errorf("build context checkpoint: %w", err)
	}
	newMessages, err := replaceMessagesWithCheckpoint(workingMessages, st.fixedMessageCount, selection, checkpointMessage)
	if err != nil {
		return err
	}

	expectedRevision := int64(0)
	createdAt := now
	compactionCount := 1
	coveredThrough := coveredThroughForSelection(selection, st.messageBoundaries)
	prevHistoryCovered := ""
	var prevClearedIDs []string
	var prevPlaceholders map[string]string
	prevClearedThrough := ""
	if st.hasCheckpoint {
		expectedRevision = st.checkpoint.Revision
		if !st.checkpoint.CreatedAt.IsZero() {
			createdAt = st.checkpoint.CreatedAt
		}
		compactionCount = st.checkpoint.CompactionCount + 1
		if coveredThrough == "" {
			coveredThrough = st.checkpoint.CoveredThrough
		}
		prevHistoryCovered = strings.TrimSpace(st.checkpoint.HistoryCoveredThrough)
		if prevHistoryCovered == "" {
			prevHistoryCovered = strings.TrimSpace(st.checkpoint.CoveredThrough)
		}
		prevClearedIDs = st.checkpoint.ClearedToolCallIDs
		prevPlaceholders = st.checkpoint.ClearedToolPlaceholders
		prevClearedThrough = st.checkpoint.ClearedThrough
	}
	historyCoveredThrough := historyCoveredThroughForSelection(
		selection,
		st.messageBoundaries,
		st.fixedMessageCount,
		st.hasCheckpoint,
		st.metaMessageIndex,
		coveredThrough,
		prevHistoryCovered,
	)
	mergedClearedIDs, mergedPlaceholders := mergeClearedToolState(prevClearedIDs, prevPlaceholders, newClearedIDs, newPlaceholders)
	clearedThrough := clearedThroughForCandidates(keptTailCandidates, st.messageBoundaries, st.metaMessageIndex, prevClearedThrough)

	nextThrashState, nextSuspendedAt := normalizeCompactionThrashState(st.thrashState, st.suspendedAtTokens)
	if isPreventiveCompactionReason(decision.Reason) {
		nextThrashState = contextCompactionThrashVerify
		nextSuspendedAt = 0
	}

	checkpoint := ContextCheckpoint{
		Version:                 1,
		Revision:                expectedRevision + 1,
		Message:                 checkpointMessage,
		CoveredThrough:          coveredThrough,
		HistoryCoveredThrough:   historyCoveredThrough,
		SourceModel:             firstNonEmptyArchiveString(st.model, st.wireRatioSourceModel),
		WireRatio:               effectiveWireRatio(st.wireRatio),
		ThrashState:             nextThrashState,
		SuspendedAtTokens:       nextSuspendedAt,
		ClearedToolCallIDs:      mergedClearedIDs,
		ClearedThrough:          clearedThrough,
		ClearedToolPlaceholders: mergedPlaceholders,
		SourceRunID:             st.runID,
		CompactionCount:         compactionCount,
		CreatedAt:               createdAt,
		UpdatedAt:               now,
	}
	saveCtx := ctx
	if ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		saveCtx = context.WithoutCancel(ctx)
	}
	if err := st.checkpointStore.Save(saveCtx, expectedRevision, checkpoint); err != nil {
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
	st.thrashState = nextThrashState
	st.suspendedAtTokens = nextSuspendedAt
	EmitEvent(ctx, nil, Event{
		Kind:       EventKindContextCompactionDone,
		Step:       step,
		ActivityID: "context_compaction",
		Status:     "done",
		Reason:     decision.Reason,
		Text:       FormatContextCheckpointDisplay(checkpoint.Message),
		Args: map[string]any{
			"messages_before": oldMessageCount,
			"messages_after":  len(st.messages),
			"revision":        checkpoint.Revision,
		},
	})
	return nil
}

func (e *Engine) commitStage1OnlyCompaction(
	ctx context.Context,
	st *engineLoopState,
	step int,
	decision contextCompactionDecision,
	origMessages []llm.Message,
	clearPlan toolClearPlan,
	roots pathroots.PathRoots,
	archiveSlug string,
	prevArchives []string,
	now time.Time,
) error {
	archiveEntries := archiveEntriesForClearedTools(origMessages, clearPlan.Candidates)
	archivePath, _ := writeCompactionArchive(archiveEntries, compactionArchiveWriteOptions{
		Roots:            roots,
		Slug:             archiveSlug,
		PreviousArchives: prevArchives,
		Now:              now,
		Log:              st.log,
	})
	clearedMessages, newIDs, newPlaceholders := applyToolOutputClearing(origMessages, clearPlan.Candidates, archivePath)

	wasHasCheckpoint := st.hasCheckpoint
	var checkpointMessage llm.Message
	if wasHasCheckpoint {
		if prevContent, ok := parseCheckpointEnvelope(st.checkpoint.Message); ok {
			prevContent.References.Files = mergeCheckpointArchiveReferences(prevContent.References.Files, prevArchives, archivePath)
			prevContent = fitCheckpointContentToEnvelopeBudget(prevContent, nil, false)
			built, err := buildCheckpointMessage(prevContent)
			if err != nil {
				return fmt.Errorf("build context checkpoint: %w", err)
			}
			checkpointMessage = built
		} else {
			checkpointMessage = st.checkpoint.Message
		}
		if st.fixedMessageCount < len(clearedMessages) {
			clearedMessages[st.fixedMessageCount] = checkpointMessage
		}
	} else {
		content := buildDeterministicCheckpointContent(
			"Cleared large stale tool outputs to save context; conversation messages remain in transcript.",
			origMessages[st.fixedMessageCount:],
			ContextCheckpoint{},
			false,
			nil,
			nil,
			archivePath,
			false,
		)
		built, err := buildCheckpointMessage(content)
		if err != nil {
			return fmt.Errorf("build context checkpoint: %w", err)
		}
		checkpointMessage = built
		var insertErr error
		clearedMessages, insertErr = insertLoadedCheckpoint(clearedMessages, st.fixedMessageCount, ContextCheckpoint{Message: checkpointMessage})
		if insertErr != nil {
			return insertErr
		}
	}

	expectedRevision := int64(0)
	createdAt := now
	compactionCount := 1
	coveredThrough := ""
	historyCoveredThrough := ""
	var prevClearedIDs []string
	var prevPlaceholders map[string]string
	prevClearedThrough := ""
	if wasHasCheckpoint {
		expectedRevision = st.checkpoint.Revision
		if !st.checkpoint.CreatedAt.IsZero() {
			createdAt = st.checkpoint.CreatedAt
		}
		compactionCount = st.checkpoint.CompactionCount + 1
		coveredThrough = st.checkpoint.CoveredThrough
		historyCoveredThrough = strings.TrimSpace(st.checkpoint.HistoryCoveredThrough)
		if historyCoveredThrough == "" {
			historyCoveredThrough = strings.TrimSpace(st.checkpoint.CoveredThrough)
		}
		prevClearedIDs = st.checkpoint.ClearedToolCallIDs
		prevPlaceholders = st.checkpoint.ClearedToolPlaceholders
		prevClearedThrough = st.checkpoint.ClearedThrough
	}
	mergedIDs, mergedPlaceholders := mergeClearedToolState(prevClearedIDs, prevPlaceholders, newIDs, newPlaceholders)
	clearedThrough := clearedThroughForCandidates(clearPlan.Candidates, st.messageBoundaries, st.metaMessageIndex, prevClearedThrough)

	nextThrashState, nextSuspendedAt := normalizeCompactionThrashState(st.thrashState, st.suspendedAtTokens)
	if isPreventiveCompactionReason(decision.Reason) {
		nextThrashState = contextCompactionThrashVerify
		nextSuspendedAt = 0
	}

	checkpoint := ContextCheckpoint{
		Version:                 1,
		Revision:                expectedRevision + 1,
		Message:                 checkpointMessage,
		CoveredThrough:          coveredThrough,
		HistoryCoveredThrough:   historyCoveredThrough,
		SourceModel:             firstNonEmptyArchiveString(st.model, st.wireRatioSourceModel),
		WireRatio:               effectiveWireRatio(st.wireRatio),
		ThrashState:             nextThrashState,
		SuspendedAtTokens:       nextSuspendedAt,
		ClearedToolCallIDs:      mergedIDs,
		ClearedThrough:          clearedThrough,
		ClearedToolPlaceholders: mergedPlaceholders,
		SourceRunID:             st.runID,
		CompactionCount:         compactionCount,
		CreatedAt:               createdAt,
		UpdatedAt:               now,
	}
	saveCtx := ctx
	if ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		saveCtx = context.WithoutCancel(ctx)
	}
	if err := st.checkpointStore.Save(saveCtx, expectedRevision, checkpoint); err != nil {
		return fmt.Errorf("persist context checkpoint: %w", err)
	}

	oldMessageCount := len(st.messages)
	if !wasHasCheckpoint {
		if st.metaMessageIndex != nil && *st.metaMessageIndex >= st.fixedMessageCount {
			shifted := *st.metaMessageIndex + 1
			st.metaMessageIndex = &shifted
		}
		st.messageBoundaries = shiftMessageBoundaries(st.messageBoundaries, st.fixedMessageCount, 1)
		st.protectedMessageIndexes = shiftIndexSet(st.protectedMessageIndexes, st.fixedMessageCount, 1)
	}
	st.messages = clearedMessages
	st.checkpoint = checkpoint
	st.hasCheckpoint = true
	st.lastMainInputTokens = 0
	st.lastMainMessageCount = len(st.messages)
	st.hasLastMainInputTokens = false
	st.thrashState = nextThrashState
	st.suspendedAtTokens = nextSuspendedAt
	EmitEvent(ctx, nil, Event{
		Kind:       EventKindContextCompactionDone,
		Step:       step,
		ActivityID: "context_compaction",
		Status:     "done",
		Reason:     decision.Reason,
		Text:       FormatContextCheckpointDisplay(checkpoint.Message),
		Args: map[string]any{
			"messages_before": oldMessageCount,
			"messages_after":  len(st.messages),
			"revision":        checkpoint.Revision,
			"stage":           "tool_output_clear",
		},
	})
	return nil
}

func buildStage2ArchiveEntries(
	origMessages []llm.Message,
	fixedMessageCount int,
	hasCheckpoint bool,
	selection transcriptSelection,
	keptTailCandidates []toolClearCandidate,
) []compactionArchiveEntry {
	included := make(map[int]struct{}, (selection.End-selection.Start)+len(keptTailCandidates)*2)
	for idx := selection.Start; idx < selection.End && idx < len(origMessages); idx++ {
		if slices.Contains(selection.Kept, idx) {
			continue
		}
		if hasCheckpoint && idx == fixedMessageCount && isCheckpointEnvelopeText(origMessages[idx].Content) {
			continue
		}
		included[idx] = struct{}{}
	}
	for _, cand := range keptTailCandidates {
		if cand.BlockStart >= 0 && cand.BlockStart < len(origMessages) {
			included[cand.BlockStart] = struct{}{}
		}
		if cand.MessageIndex >= 0 && cand.MessageIndex < len(origMessages) {
			included[cand.MessageIndex] = struct{}{}
		}
	}
	if len(included) == 0 && selection.Start < selection.End && selection.Start < len(origMessages) {
		included[selection.Start] = struct{}{}
	}
	entries := make([]compactionArchiveEntry, 0, len(included))
	for idx := 0; idx < len(origMessages); idx++ {
		if _, ok := included[idx]; ok {
			entries = append(entries, compactionArchiveEntry{
				Index:   idx,
				Message: origMessages[idx],
			})
		}
	}
	return entries
}

func shiftMessageBoundaries(boundaries map[int]string, fromIndex int, delta int) map[int]string {
	if len(boundaries) == 0 {
		return boundaries
	}
	out := make(map[int]string, len(boundaries))
	for idx, val := range boundaries {
		if idx >= fromIndex {
			out[idx+delta] = val
		} else {
			out[idx] = val
		}
	}
	return out
}

func shiftIndexSet(indexes map[int]struct{}, fromIndex int, delta int) map[int]struct{} {
	if len(indexes) == 0 {
		return nil
	}
	out := make(map[int]struct{}, len(indexes))
	for idx := range indexes {
		if idx >= fromIndex {
			out[idx+delta] = struct{}{}
		} else {
			out[idx] = struct{}{}
		}
	}
	return out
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
		estimatedInput = scaleTokensByWireRatio(estimateMainRequestTokens(st.messages, st.tools), effectiveWireRatio(st.wireRatio))
	}
	targetLimit := decision.TargetLimit
	if targetLimit <= 0 {
		targetLimit = decision.InputLimit
	}
	if decision.Reason == "context_length_error" && targetLimit > 0 && estimatedInput < targetLimit {
		// The provider already refused this request as exceeding its context window, so the
		// heuristic under-estimated actual usage; release relative to at least targetLimit.
		estimatedInput = targetLimit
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
		total += estimateToolSchemaTokens(tool)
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
