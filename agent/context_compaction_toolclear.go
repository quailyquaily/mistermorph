package agent

import (
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/llm"
)

const (
	toolClearKeepNewestCount    = 3
	toolClearMaxProtectTokens   = 40_000
	toolClearMinBytes           = 600
	toolClearMinSavedTokens     = 8_000
	toolClearMaxPersistedIDs    = 512
	clearedToolOutputPrefix     = "[Output cleared to save context: "
	clearedToolOutputSuffixHint = "if current state is needed.]"
)

type toolClearCandidate struct {
	MessageIndex int
	BlockStart   int
	BlockEnd     int
	ToolCallID   string
	OrigBytes    int
	BeforeTokens int
	AfterTokens  int
	SavedTokens  int
}

type toolClearPlan struct {
	Candidates       []toolClearCandidate
	TotalSavedTokens int
	MeetsThreshold   bool
	ProtectedTokens  int
}

func toolClearProtectTokens(targetLimit int, estimatedInput int) int {
	if targetLimit > 0 {
		return min(toolClearMaxProtectTokens, targetLimit/4)
	}
	if estimatedInput > 0 {
		return min(toolClearMaxProtectTokens, estimatedInput/4)
	}
	return 0
}

func buildClearedToolPlaceholder(origBytes int, toolCallID string, archiveAliasPath string) string {
	toolCallID = strings.TrimSpace(toolCallID)
	archiveAliasPath = strings.TrimSpace(archiveAliasPath)
	if archiveAliasPath != "" {
		return fmt.Sprintf(
			"[Output cleared to save context: %d bytes. Full output saved in compaction archive %s; search for tool_call_id %s or re-run the tool if current state is needed.]",
			origBytes,
			archiveAliasPath,
			toolCallID,
		)
	}
	return fmt.Sprintf(
		"[Output cleared to save context: %d bytes. Compaction archive unavailable; search for tool_call_id %s or re-run the tool if current state is needed.]",
		origBytes,
		toolCallID,
	)
}

func toolResultTextBytes(msg llm.Message) int {
	if len(msg.Parts) == 0 {
		return len(msg.Content)
	}
	total := 0
	for _, part := range msg.Parts {
		if isImagePart(part) {
			continue
		}
		total += len(part.Text)
	}
	if total == 0 {
		return len(msg.Content)
	}
	return total
}

func isAlreadyClearedToolOutput(msg llm.Message, alreadyCleared map[string]struct{}) bool {
	id := strings.TrimSpace(msg.ToolCallID)
	if id != "" && alreadyCleared != nil {
		if _, ok := alreadyCleared[id]; ok {
			return true
		}
	}
	trimmed := strings.TrimSpace(msg.Content)
	return strings.HasPrefix(trimmed, clearedToolOutputPrefix) && strings.HasSuffix(trimmed, clearedToolOutputSuffixHint)
}

type completedToolResultRef struct {
	MessageIndex int
	BlockStart   int
	BlockEnd     int
}

func planToolOutputClearing(
	messages []llm.Message,
	opts transcriptBlockOptions,
	protectTokens int,
	isReactive bool,
	alreadyCleared map[string]struct{},
	archivePathHint string,
) toolClearPlan {
	blocks := buildTranscriptBlocks(messages, opts)
	if len(blocks) == 0 {
		return toolClearPlan{}
	}

	var completed []completedToolResultRef
	for _, block := range blocks {
		if block.Start < 0 || block.End > len(messages) || block.End <= block.Start {
			continue
		}
		if normalizedMessageRole(messages[block.Start].Role) != "assistant" || len(messages[block.Start].ToolCalls) == 0 {
			continue
		}
		switch block.Reason {
		case transcriptBlockReasonInvalidTool, transcriptBlockReasonPendingTool, transcriptBlockReasonProtected:
			continue
		}
		for idx := block.Start + 1; idx < block.End; idx++ {
			if normalizedMessageRole(messages[idx].Role) == "tool" {
				completed = append(completed, completedToolResultRef{
					MessageIndex: idx,
					BlockStart:   block.Start,
					BlockEnd:     block.End,
				})
			}
		}
	}
	if len(completed) <= toolClearKeepNewestCount {
		protected := 0
		for _, ref := range completed {
			protected += estimateMessageTokens(messages[ref.MessageIndex])
		}
		return toolClearPlan{ProtectedTokens: protected}
	}

	if protectTokens < 0 {
		protectTokens = 0
	}
	protectedTokens := 0
	exceededProtect := false
	var reverseCandidates []toolClearCandidate

	for i := len(completed) - 1; i >= 0; i-- {
		rankFromNewest := len(completed) - 1 - i
		ref := completed[i]
		msg := messages[ref.MessageIndex]
		beforeTokens := estimateMessageTokens(msg)

		if rankFromNewest < toolClearKeepNewestCount {
			protectedTokens += beforeTokens
			if protectedTokens > protectTokens {
				exceededProtect = true
			}
			continue
		}
		if !exceededProtect {
			if protectedTokens+beforeTokens <= protectTokens {
				protectedTokens += beforeTokens
				continue
			}
			exceededProtect = true
		}

		id := strings.TrimSpace(msg.ToolCallID)
		if id == "" || messageHasImagePart(msg) || isAlreadyClearedToolOutput(msg, alreadyCleared) {
			continue
		}
		origBytes := toolResultTextBytes(msg)
		if origBytes < toolClearMinBytes {
			continue
		}
		placeholder := buildClearedToolPlaceholder(origBytes, id, archivePathHint)
		clearedMsg := msg
		clearedMsg.Content = placeholder
		clearedMsg.Parts = nil
		afterTokens := estimateMessageTokens(clearedMsg)
		saved := beforeTokens - afterTokens
		if saved <= 0 {
			continue
		}
		reverseCandidates = append(reverseCandidates, toolClearCandidate{
			MessageIndex: ref.MessageIndex,
			BlockStart:   ref.BlockStart,
			BlockEnd:     ref.BlockEnd,
			ToolCallID:   id,
			OrigBytes:    origBytes,
			BeforeTokens: beforeTokens,
			AfterTokens:  afterTokens,
			SavedTokens:  saved,
		})
	}

	candidates := make([]toolClearCandidate, len(reverseCandidates))
	totalSaved := 0
	for i := range reverseCandidates {
		cand := reverseCandidates[len(reverseCandidates)-1-i]
		candidates[i] = cand
		totalSaved += cand.SavedTokens
	}
	meets := false
	if isReactive {
		meets = totalSaved > 0
	} else {
		meets = totalSaved >= toolClearMinSavedTokens
	}
	return toolClearPlan{
		Candidates:       candidates,
		TotalSavedTokens: totalSaved,
		MeetsThreshold:   meets,
		ProtectedTokens:  protectedTokens,
	}
}

// archiveEntriesForClearedTools collects the original assistant tool-call message and cleared tool
// result messages for each candidate in ascending transcript order.
func archiveEntriesForClearedTools(origMessages []llm.Message, candidates []toolClearCandidate) []compactionArchiveEntry {
	if len(candidates) == 0 {
		return nil
	}
	included := make(map[int]struct{}, len(candidates)*2)
	for _, cand := range candidates {
		if cand.BlockStart >= 0 && cand.BlockStart < len(origMessages) {
			included[cand.BlockStart] = struct{}{}
		}
		if cand.MessageIndex >= 0 && cand.MessageIndex < len(origMessages) {
			included[cand.MessageIndex] = struct{}{}
		}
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

func applyToolOutputClearing(
	messages []llm.Message,
	candidates []toolClearCandidate,
	archiveAliasPath string,
) ([]llm.Message, []string, map[string]string) {
	out := cloneMessagesForCompaction(messages)
	if len(candidates) == 0 {
		return out, nil, nil
	}
	clearedIDs := make([]string, 0, len(candidates))
	placeholders := make(map[string]string, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, cand := range candidates {
		if cand.MessageIndex < 0 || cand.MessageIndex >= len(out) {
			continue
		}
		ph := buildClearedToolPlaceholder(cand.OrigBytes, cand.ToolCallID, archiveAliasPath)
		out[cand.MessageIndex].Content = ph
		out[cand.MessageIndex].Parts = nil
		if _, exists := seen[cand.ToolCallID]; !exists {
			seen[cand.ToolCallID] = struct{}{}
			clearedIDs = append(clearedIDs, cand.ToolCallID)
		}
		placeholders[cand.ToolCallID] = ph
	}
	return out, clearedIDs, placeholders
}

func clearedThroughForCandidates(
	candidates []toolClearCandidate,
	messageBoundaries map[int]string,
	metaMessageIndex *int,
	prevClearedThrough string,
) string {
	clearedThrough := strings.TrimSpace(prevClearedThrough)
	if len(candidates) == 0 || len(messageBoundaries) == 0 {
		return clearedThrough
	}
	maxIdx := candidates[len(candidates)-1].MessageIndex
	if b := strings.TrimSpace(messageBoundaries[maxIdx]); b != "" {
		return b
	}
	// If cleared inside pre-meta history where only turn-end or turn-start items carry boundaries,
	// look forward up to metaMessageIndex for the enclosing turn's boundary, else backward.
	limit := len(messageBoundaries)
	if metaMessageIndex != nil {
		if maxIdx < *metaMessageIndex {
			for idx := maxIdx + 1; idx < *metaMessageIndex; idx++ {
				if b := strings.TrimSpace(messageBoundaries[idx]); b != "" {
					return b
				}
			}
		}
	}
	_ = limit
	for idx := maxIdx; idx >= 0; idx-- {
		if b := strings.TrimSpace(messageBoundaries[idx]); b != "" {
			return b
		}
	}
	return clearedThrough
}

func mergeClearedToolState(
	prevIDs []string,
	prevPlaceholders map[string]string,
	newIDs []string,
	newPlaceholders map[string]string,
) ([]string, map[string]string) {
	if len(prevIDs) == 0 && len(newIDs) == 0 {
		return nil, nil
	}
	mergedIDs := make([]string, 0, len(prevIDs)+len(newIDs))
	seen := make(map[string]struct{}, len(prevIDs)+len(newIDs))
	mergedPlaceholders := make(map[string]string, len(prevPlaceholders)+len(newPlaceholders))

	for k, v := range prevPlaceholders {
		if k = strings.TrimSpace(k); k != "" && v != "" {
			mergedPlaceholders[k] = v
		}
	}
	for k, v := range newPlaceholders {
		if k = strings.TrimSpace(k); k != "" && v != "" {
			mergedPlaceholders[k] = v
		}
	}
	for _, id := range append(append([]string(nil), prevIDs...), newIDs...) {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		mergedIDs = append(mergedIDs, id)
	}
	if len(mergedIDs) > toolClearMaxPersistedIDs {
		evicted := mergedIDs[:len(mergedIDs)-toolClearMaxPersistedIDs]
		for _, id := range evicted {
			delete(mergedPlaceholders, id)
		}
		mergedIDs = mergedIDs[len(mergedIDs)-toolClearMaxPersistedIDs:]
	}
	if len(mergedPlaceholders) == 0 {
		mergedPlaceholders = nil
	}
	return mergedIDs, mergedPlaceholders
}

func alreadyClearedIDSet(checkpoint ContextCheckpoint, hasCheckpoint bool) map[string]struct{} {
	if !hasCheckpoint || (len(checkpoint.ClearedToolCallIDs) == 0 && len(checkpoint.ClearedToolPlaceholders) == 0) {
		return nil
	}
	out := make(map[string]struct{}, len(checkpoint.ClearedToolCallIDs)+len(checkpoint.ClearedToolPlaceholders))
	for _, id := range checkpoint.ClearedToolCallIDs {
		if id = strings.TrimSpace(id); id != "" {
			out[id] = struct{}{}
		}
	}
	for id := range checkpoint.ClearedToolPlaceholders {
		if id = strings.TrimSpace(id); id != "" {
			out[id] = struct{}{}
		}
	}
	return out
}

// reapplyCheckpointClearedToolOutputs deterministically re-applies persisted placeholders to
// rebuilt history messages without mutating history when no cleared tool call IDs match.
func reapplyCheckpointClearedToolOutputs(
	history []llm.Message,
	historyBoundaries []string,
	checkpoint ContextCheckpoint,
) []llm.Message {
	if len(history) == 0 || (len(checkpoint.ClearedToolCallIDs) == 0 && len(checkpoint.ClearedToolPlaceholders) == 0) {
		return history
	}
	clearedSet := alreadyClearedIDSet(checkpoint, true)
	if len(clearedSet) == 0 {
		return history
	}

	// If ClearedThrough is tracked and historyBoundaries are populated, do not touch messages
	// belonging to newer turns after ClearedThrough (protects against provider reuse of generic IDs
	// like "call_1", including after ClearedThrough has been folded out of the history window).
	stopAfterIdx := -1
	clearedThrough := strings.TrimSpace(checkpoint.ClearedThrough)
	hasNonEmptyBoundary := false
	for i := 0; i < len(history) && i < len(historyBoundaries); i++ {
		if strings.TrimSpace(historyBoundaries[i]) != "" {
			hasNonEmptyBoundary = true
			break
		}
	}
	if clearedThrough != "" && hasNonEmptyBoundary {
		lastMatch := -1
		for i := 0; i < len(history) && i < len(historyBoundaries); i++ {
			if strings.TrimSpace(historyBoundaries[i]) == clearedThrough {
				lastMatch = i
			}
		}
		if lastMatch < 0 {
			return history
		}
		stopAfterIdx = len(history) - 1
		for i := lastMatch + 1; i < len(history) && i < len(historyBoundaries); i++ {
			b := strings.TrimSpace(historyBoundaries[i])
			if b != "" && b != clearedThrough {
				stopAfterIdx = i - 1
				break
			}
		}
	}

	var fallbackArchive string
	fallbackArchiveLoaded := false
	getFallbackArchive := func() string {
		if !fallbackArchiveLoaded {
			fallbackArchiveLoaded = true
			archives := previousArchivePathsFromCheckpoint(checkpoint, true)
			if len(archives) > 0 {
				fallbackArchive = archives[len(archives)-1]
			}
		}
		return fallbackArchive
	}

	var out []llm.Message
	for i, msg := range history {
		if stopAfterIdx >= 0 && i > stopAfterIdx {
			break
		}
		if normalizedMessageRole(msg.Role) != "tool" || messageHasImagePart(msg) {
			continue
		}
		id := strings.TrimSpace(msg.ToolCallID)
		if id == "" {
			continue
		}
		if _, ok := clearedSet[id]; !ok {
			continue
		}
		placeholder := checkpoint.ClearedToolPlaceholders[id]
		if placeholder == "" {
			if isAlreadyClearedToolOutput(msg, nil) {
				continue
			}
			placeholder = buildClearedToolPlaceholder(toolResultTextBytes(msg), id, getFallbackArchive())
		}
		if msg.Content == placeholder && len(msg.Parts) == 0 {
			continue
		}
		if out == nil {
			out = cloneMessagesForCompaction(history)
		}
		out[i].Content = placeholder
		out[i].Parts = nil
	}
	if out == nil {
		return history
	}
	return out
}
