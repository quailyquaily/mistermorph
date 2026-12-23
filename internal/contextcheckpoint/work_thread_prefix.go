package contextcheckpoint

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/topicstate"
	"github.com/quailyquaily/mistermorph/llm"
)

const (
	workThreadPrefixFileName = "work_thread_prefix.json"
	workThreadPrefixVersion  = 1
)

// WorkThreadPrefix stores the inherited origin context for a work thread in its topic folder,
// file_state_dir/topics/<key>/work_thread_prefix.json. It is kept separately from the thread's
// own tasks so topic_read, topic_search, and the Console UI show only the thread's own messages.
type WorkThreadPrefix struct {
	Version              int           `json:"version"`
	Messages             []llm.Message `json:"messages,omitempty"`
	Boundaries           []string      `json:"boundaries,omitempty"`
	SeededCheckpoint     bool          `json:"seeded_checkpoint,omitempty"`
	SeededCoveredThrough string        `json:"seeded_covered_through,omitempty"`
	OriginTopicID        string        `json:"origin_topic_id,omitempty"`
	OriginTaskID         string        `json:"origin_task_id,omitempty"`
	Provider             string        `json:"provider,omitempty"`
	Model                string        `json:"model,omitempty"`
}

func workThreadPrefixPath(root, conversationKey string) string {
	return filepath.Join(topicstate.Dir(root, conversationKey), workThreadPrefixFileName)
}

// LoadWorkThreadPrefix loads a work thread's persisted inherited prefix, if any.
func LoadWorkThreadPrefix(root, conversationKey string) (WorkThreadPrefix, bool, error) {
	root, conversationKey = strings.TrimSpace(root), strings.TrimSpace(conversationKey)
	if root == "" || conversationKey == "" {
		return WorkThreadPrefix{}, false, nil
	}
	var prefix WorkThreadPrefix
	found, err := fsstore.ReadJSONStrict(workThreadPrefixPath(root, conversationKey), &prefix)
	if err != nil {
		return WorkThreadPrefix{}, false, err
	}
	if !found {
		return WorkThreadPrefix{}, false, nil
	}
	if prefix.Version <= 0 {
		return WorkThreadPrefix{}, false, fmt.Errorf("stored work thread prefix has invalid version")
	}
	return prefix, true, nil
}

// SaveWorkThreadPrefix writes a work thread's inherited prefix atomically to its topic folder.
func SaveWorkThreadPrefix(root, conversationKey string, prefix WorkThreadPrefix) error {
	root, conversationKey = strings.TrimSpace(root), strings.TrimSpace(conversationKey)
	if root == "" {
		return fmt.Errorf("work thread prefix root is required")
	}
	if conversationKey == "" {
		return fmt.Errorf("work thread prefix conversation key is required")
	}
	if prefix.Version <= 0 {
		prefix.Version = workThreadPrefixVersion
	}
	if len(prefix.Boundaries) != len(prefix.Messages) {
		bounds := make([]string, len(prefix.Messages))
		copy(bounds, prefix.Boundaries)
		prefix.Boundaries = bounds
	}
	return fsstore.WriteJSONAtomic(workThreadPrefixPath(root, conversationKey), prefix, fsstore.FileOptions{
		DirPerm:  0o700,
		FilePerm: 0o600,
	})
}

// ClearWorkThreadPrefix removes a work thread's persisted inherited prefix, if present.
func ClearWorkThreadPrefix(root, conversationKey string) error {
	root, conversationKey = strings.TrimSpace(root), strings.TrimSpace(conversationKey)
	if root == "" || conversationKey == "" {
		return nil
	}
	if err := os.Remove(workThreadPrefixPath(root, conversationKey)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete work thread prefix: %w", err)
	}
	topicstate.RemoveIfEmpty(root, conversationKey)
	return nil
}

// SeedWorkThreadCheckpoint clones an origin checkpoint as revision 1 in the new thread's checkpoint
// store so the engine inserts it at the exact fixed position ahead of inherited history messages.
func SeedWorkThreadCheckpoint(ctx context.Context, root, conversationKey string, origin agent.ContextCheckpoint) error {
	store, err := NewFileStore(root, conversationKey)
	if err != nil {
		return err
	}
	seeded := origin
	seeded.Version = 1
	seeded.Revision = 1
	if len(origin.Message.Parts) > 0 {
		seeded.Message.Parts = append([]llm.Part(nil), origin.Message.Parts...)
	}
	return store.Save(ctx, 0, seeded)
}

func boundaryIndex(boundaries []string, target string) int {
	target = strings.TrimSpace(target)
	if target == "" {
		return -1
	}
	for i := len(boundaries) - 1; i >= 0; i-- {
		if strings.TrimSpace(boundaries[i]) == target {
			return i
		}
	}
	return -1
}
