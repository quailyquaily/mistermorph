package taskruntime

import (
	"context"

	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
)

// ContextCoveredThrough returns the history boundary the conversation's context
// checkpoint covers through, or "" when there is none or it cannot be read.
func (rt *Runtime) ContextCoveredThrough(conversationKey string) string {
	if rt == nil {
		return ""
	}
	covered, err := contextcheckpoint.CoveredThrough(context.Background(), rt.contextCheckpointRoot(), conversationKey)
	if err != nil {
		return ""
	}
	return covered
}

// AppendTurnHistory adds a finished turn's items to a conversation's stored history
// and frees the items its context checkpoint already covers. coveredThrough comes
// from ContextCoveredThrough, read after the run. The covered items go first, so the
// stored-history ceiling is judged on what is left: judged before, it could drop the
// item a fresh checkpoint covers through, and the checkpoint would expire with it.
func AppendTurnHistory(stored []chathistory.ChatHistoryItem, coveredThrough string, items ...chathistory.ChatHistoryItem) []chathistory.ChatHistoryItem {
	return chathistory.AppendStored(chathistory.PruneCovered(append(stored, items...), coveredThrough))
}
