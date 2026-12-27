package contextcheckpoint

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/llm"
)

type PreparedHistory struct {
	Store                  *FileStore
	PrefixMessages         []llm.Message
	PrefixBoundaries       []string
	History                []chathistory.ChatHistoryItem
	HistoryBoundaries      []string
	CurrentMessageBoundary string
}

func PrepareHistory(ctx context.Context, root string, conversationKey string, history []chathistory.ChatHistoryItem, current chathistory.ChatHistoryItem) (PreparedHistory, error) {
	store, err := NewFileStore(root, conversationKey)
	if err != nil {
		return PreparedHistory{}, err
	}
	checkpoint, found, err := store.Load(ctx)
	if err != nil {
		return PreparedHistory{}, fmt.Errorf("load context checkpoint: %w", err)
	}
	prefix, hasPrefix, err := LoadWorkThreadPrefix(root, conversationKey)
	if err != nil {
		return PreparedHistory{}, fmt.Errorf("load work thread prefix: %w", err)
	}
	coveredThrough := ""
	historyCoveredThrough := ""
	if found {
		coveredThrough = strings.TrimSpace(checkpoint.CoveredThrough)
		historyCoveredThrough = strings.TrimSpace(checkpoint.HistoryCoveredThrough)
	}
	if found && isHistoryStartOrBeforeMarker(historyCoveredThrough) {
		nextHistoryCovered := historyCoveredThrough
		if coveredThrough != "" && !checkpointOutlived(history, coveredThrough) {
			// The first-turn message has now entered external history, so replace the start
			// marker with that real history boundary to restore normal sliding-window expiry.
			nextHistoryCovered = coveredThrough
		} else if historyCoveredThrough == agent.ContextCheckpointHistoryStart && len(history) > 0 {
			// The interrupted first turn's message never entered history, and newer history items
			// now exist. Anchor ahead of history[0] so interrupt recovery holds while history[0]
			// stays in the window, and expires once the window slides past history[0].
			if firstBoundary := strings.TrimSpace(chathistory.BoundaryForItem(history[0])); firstBoundary != "" {
				nextHistoryCovered = agent.ContextCheckpointHistoryBeforePrefix + firstBoundary
			}
		}
		if nextHistoryCovered != historyCoveredThrough {
			updated := checkpoint
			updated.Revision = checkpoint.Revision + 1
			updated.HistoryCoveredThrough = nextHistoryCovered
			if !updated.UpdatedAt.IsZero() {
				updated.UpdatedAt = time.Now().UTC()
			}
			if saveErr := store.Save(ctx, checkpoint.Revision, updated); saveErr != nil {
				if !errors.Is(saveErr, agent.ErrContextCheckpointRevisionConflict) {
					return PreparedHistory{}, fmt.Errorf("update context checkpoint history boundary: %w", saveErr)
				}
			} else {
				checkpoint = updated
				historyCoveredThrough = nextHistoryCovered
			}
		}
	}
	beforeAnchor, hasBeforeAnchor := historyBeforeAnchor(historyCoveredThrough)
	beforeAnchorLive := hasBeforeAnchor && !checkpointOutlived(history, beforeAnchor)

	resolveThreadCoveredThrough := func() (string, bool) {
		if coveredThrough == "" {
			return "", false
		}
		if !checkpointOutlived(history, coveredThrough) {
			return coveredThrough, false
		}
		if historyCoveredThrough != "" && !isHistoryStartOrBeforeMarker(historyCoveredThrough) && !checkpointOutlived(history, historyCoveredThrough) {
			return historyCoveredThrough, false
		}
		return coveredThrough, true
	}
	resolvePrefixCoveredBoundary := func() string {
		if boundaryIndex(prefix.Boundaries, coveredThrough) >= 0 {
			return coveredThrough
		}
		if historyCoveredThrough != "" && !isHistoryStartOrBeforeMarker(historyCoveredThrough) && boundaryIndex(prefix.Boundaries, historyCoveredThrough) >= 0 {
			return historyCoveredThrough
		}
		return ""
	}

	var prefixMessages []llm.Message
	var prefixBoundaries []string
	filterThreadHistoryThrough := coveredThrough

	if hasPrefix {
		effectiveCovered, outlivedThread := resolveThreadCoveredThrough()
		prefixCoveredBoundary := resolvePrefixCoveredBoundary()
		switch {
		case !found:
			// No checkpoint yet: prepend the entire inherited prefix ahead of thread history.
			prefixMessages = append([]llm.Message(nil), prefix.Messages...)
			prefixBoundaries = append([]string(nil), prefix.Boundaries...)
			filterThreadHistoryThrough = ""
		case coveredThrough != "" && !outlivedThread:
			// A thread compaction covered through a native thread history boundary, which is
			// strictly after the inherited prefix. Drop the prefix file and filter thread history.
			if clearErr := ClearWorkThreadPrefix(root, conversationKey); clearErr != nil {
				return PreparedHistory{}, clearErr
			}
			filterThreadHistoryThrough = effectiveCovered
		case prefixCoveredBoundary != "":
			// A compaction covered part or all of the inherited prefix. Keep only the uncovered
			// tail of the prefix (empty when covered through the last prefix boundary) and keep
			// the checkpoint alive without filtering thread history.
			idx := boundaryIndex(prefix.Boundaries, prefixCoveredBoundary)
			if idx+1 < len(prefix.Messages) {
				prefixMessages = append([]llm.Message(nil), prefix.Messages[idx+1:]...)
				prefixBoundaries = append([]string(nil), prefix.Boundaries[idx+1:]...)
			}
			// Persist the folded prefix state so subsequent runs stop prepending covered messages
			// while still recognizing prefixCoveredBoundary as a valid non-outlived checkpoint boundary.
			folded := prefix
			folded.Messages = prefixMessages
			folded.Boundaries = prefixBoundaries
			folded.SeededCheckpoint = true
			folded.SeededCoveredThrough = prefixCoveredBoundary
			if saveErr := SaveWorkThreadPrefix(root, conversationKey, folded); saveErr != nil {
				return PreparedHistory{}, fmt.Errorf("update folded work thread prefix: %w", saveErr)
			}
			filterThreadHistoryThrough = ""
		case prefix.SeededCheckpoint && ((coveredThrough != "" && coveredThrough == strings.TrimSpace(prefix.SeededCoveredThrough)) || (historyCoveredThrough != "" && historyCoveredThrough == strings.TrimSpace(prefix.SeededCoveredThrough))):
			// Seeded origin checkpoint (or folded prefix checkpoint with empty tail): keep it
			// alive and prepend whatever prefix tail remains ahead of all thread history.
			prefixMessages = append([]llm.Message(nil), prefix.Messages...)
			prefixBoundaries = append([]string(nil), prefix.Boundaries...)
			filterThreadHistoryThrough = ""
		case coveredThrough == "" || historyCoveredThrough == agent.ContextCheckpointHistoryStart || beforeAnchorLive:
			// A checkpoint without a history boundary (or created mid-turn on the first turn before
			// any history existed, while still within the active window) cannot be placed after any
			// history item; keep it and prepend prefix.
			prefixMessages = append([]llm.Message(nil), prefix.Messages...)
			prefixBoundaries = append([]string(nil), prefix.Boundaries...)
			filterThreadHistoryThrough = ""
		default:
			// The checkpoint has outlived both the inherited prefix and the thread's own history
			// window. Expire it and drop the prefix if a post-seed compaction had already passed it.
			if err := store.Delete(ctx, checkpoint.Revision); err != nil && !errors.Is(err, agent.ErrContextCheckpointRevisionConflict) {
				return PreparedHistory{}, fmt.Errorf("expire context checkpoint: %w", err)
			}
			if !prefix.SeededCheckpoint || checkpoint.Revision > 1 {
				if clearErr := ClearWorkThreadPrefix(root, conversationKey); clearErr != nil {
					return PreparedHistory{}, clearErr
				}
			} else {
				prefixMessages = append([]llm.Message(nil), prefix.Messages...)
				prefixBoundaries = append([]string(nil), prefix.Boundaries...)
			}
			filterThreadHistoryThrough = ""
		}
	} else if found && checkpointOutlived(history, coveredThrough) {
		if historyCoveredThrough == agent.ContextCheckpointHistoryStart || beforeAnchorLive {
			// A previous first turn compacted mid-turn through its current inbound message before
			// any external history existed, and was cut short before that inbound item was
			// committed. Keep the checkpoint without filtering later history items while the
			// window has not slid past the earliest subsequent history item.
			filterThreadHistoryThrough = ""
		} else if historyCoveredThrough != "" && !isHistoryStartOrBeforeMarker(historyCoveredThrough) && !checkpointOutlived(history, historyCoveredThrough) {
			// A previous turn compacted mid-turn through its current inbound message and was then
			// cut short (canceled, timed out, or failed) before that inbound item was committed to
			// external history. Its latest prior history boundary is still present, so keep the
			// checkpoint and filter covered prior history through historyCoveredThrough.
			filterThreadHistoryThrough = historyCoveredThrough
		} else {
			// The history window has moved past everything the checkpoint summarizes, so those turns
			// would have dropped out of the prompt without compaction too. Keeping the checkpoint would
			// carry an old topic (and its unfinished work) into the conversation for good.
			if err := store.Delete(ctx, checkpoint.Revision); err != nil && !errors.Is(err, agent.ErrContextCheckpointRevisionConflict) {
				return PreparedHistory{}, fmt.Errorf("expire context checkpoint: %w", err)
			}
			filterThreadHistoryThrough = ""
		}
	}

	filtered := chathistory.FilterAfterBoundary(history, filterThreadHistoryThrough)
	prepared := PreparedHistory{
		Store:                  store,
		PrefixMessages:         prefixMessages,
		PrefixBoundaries:       prefixBoundaries,
		History:                filtered,
		CurrentMessageBoundary: chathistory.BoundaryForItem(current),
	}
	for _, item := range filtered {
		prepared.HistoryBoundaries = append(prepared.HistoryBoundaries, chathistory.BoundaryForItem(item))
	}
	return prepared, nil
}

func isHistoryStartOrBeforeMarker(boundary string) bool {
	boundary = strings.TrimSpace(boundary)
	return boundary == agent.ContextCheckpointHistoryStart ||
		strings.HasPrefix(boundary, agent.ContextCheckpointHistoryBeforePrefix)
}

func historyBeforeAnchor(boundary string) (string, bool) {
	boundary = strings.TrimSpace(boundary)
	if !strings.HasPrefix(boundary, agent.ContextCheckpointHistoryBeforePrefix) {
		return "", false
	}
	anchor := strings.TrimSpace(strings.TrimPrefix(boundary, agent.ContextCheckpointHistoryBeforePrefix))
	if anchor == "" {
		return "", false
	}
	return anchor, true
}

// checkpointOutlived reports whether the item a checkpoint covers through is no longer in the
// history window. A checkpoint without a boundary can't be placed, so it is kept.
func checkpointOutlived(history []chathistory.ChatHistoryItem, coveredThrough string) bool {
	coveredThrough = strings.TrimSpace(coveredThrough)
	if coveredThrough == "" {
		return false
	}
	for _, item := range history {
		if chathistory.BoundaryForItem(item) == coveredThrough {
			return false
		}
	}
	return true
}

func Reset(ctx context.Context, root string, conversationKey string) error {
	if strings.TrimSpace(conversationKey) == "" {
		return nil
	}
	// A reset also forgets the tools the conversation found through tool search
	// and any inherited work-thread prefix.
	if err := ClearFoundTools(root, conversationKey); err != nil {
		return err
	}
	if err := ClearWorkThreadPrefix(root, conversationKey); err != nil {
		return err
	}
	store, err := NewFileStore(root, conversationKey)
	if err != nil {
		return err
	}
	checkpoint, found, err := store.Load(ctx)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	return store.Delete(ctx, checkpoint.Revision)
}

func FilterMessageHistory(messages []llm.Message, boundaries []string, coveredThrough string) ([]llm.Message, []string) {
	start := 0
	coveredThrough = strings.TrimSpace(coveredThrough)
	if coveredThrough != "" {
		for index := len(messages) - 1; index >= 0; index-- {
			if index < len(boundaries) && strings.TrimSpace(boundaries[index]) == coveredThrough {
				start = index + 1
				break
			}
		}
	}
	filteredMessages := append([]llm.Message(nil), messages[start:]...)
	filteredBoundaries := make([]string, len(filteredMessages))
	for index := range filteredMessages {
		sourceIndex := start + index
		if sourceIndex < len(boundaries) {
			filteredBoundaries[index] = boundaries[sourceIndex]
		}
	}
	return filteredMessages, filteredBoundaries
}
