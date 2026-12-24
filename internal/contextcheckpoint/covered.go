package contextcheckpoint

import (
	"context"
	"strings"
)

// CoveredThrough returns the history boundary the conversation's checkpoint covers
// through, or "" when the conversation has no checkpoint or the checkpoint has no
// boundary.
func CoveredThrough(ctx context.Context, root string, conversationKey string) (string, error) {
	if strings.TrimSpace(conversationKey) == "" {
		return "", nil
	}
	store, err := NewFileStore(root, conversationKey)
	if err != nil {
		return "", err
	}
	checkpoint, found, err := store.Load(ctx)
	if err != nil || !found {
		return "", err
	}
	return strings.TrimSpace(checkpoint.CoveredThrough), nil
}
