package chathistory

import "strings"

const (
	// StoredHistoryMaxItems is the most items a conversation's stored history holds.
	StoredHistoryMaxItems = 600
	// StoredHistoryDropStride is how many items leave the front at a time once the
	// stored history is over StoredHistoryMaxItems.
	StoredHistoryDropStride = 100
)

// AppendStored appends items to a conversation's stored history. The front is left
// alone, so the history a prompt starts with stays the same from turn to turn and
// the provider's prompt cache keeps matching. Only a history over
// StoredHistoryMaxItems loses items, StoredHistoryDropStride at a time.
func AppendStored(stored []ChatHistoryItem, items ...ChatHistoryItem) []ChatHistoryItem {
	return capStored(append(stored, items...), StoredHistoryMaxItems, StoredHistoryDropStride)
}

// PruneCovered drops the stored items before the one a context checkpoint covers
// through. That item stays, first in the history: a prompt leaves it out
// (FilterAfterBoundary), and while it is there the checkpoint counts as live. Without
// a boundary, or when no stored item has it, the history is returned as it is.
func PruneCovered(stored []ChatHistoryItem, coveredThrough string) []ChatHistoryItem {
	coveredThrough = strings.TrimSpace(coveredThrough)
	if coveredThrough == "" {
		return stored
	}
	for index := len(stored) - 1; index > 0; index-- {
		if BoundaryForItem(stored[index]) == coveredThrough {
			// A copy, so the dropped items are freed.
			return append([]ChatHistoryItem(nil), stored[index:]...)
		}
	}
	return stored
}

// Tail returns the last limit items, for the small-model calls that read only the
// recent messages. It does not change items; limit <= 0 returns all of them.
func Tail(items []ChatHistoryItem, limit int) []ChatHistoryItem {
	if limit <= 0 || len(items) <= limit {
		return items
	}
	return items[len(items)-limit:]
}

func capStored(items []ChatHistoryItem, maxItems int, stride int) []ChatHistoryItem {
	drop := ChunkedOverflow(len(items), maxItems, stride)
	if drop == 0 {
		return items
	}
	// A copy, so the dropped items are freed.
	return append([]ChatHistoryItem(nil), items[drop:]...)
}
