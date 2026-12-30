package pluginchannel

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/runtimetest"
)

// A public mention on Bluesky gets contacts_send only from $contacts_send, also with tool search
// on, and never reaches the post's author with a text. The mention goes through Run and the
// built-in plugin, as the channel is started.
func TestBlueskyPublicMentionKeepsContactsSendOptIn(t *testing.T) {
	runtimetest.CheckPublicThreadContactsSendOptIn(t, answerBlueskyMention, "bluesky_user:did.plc.stranger")
}

// answerBlueskyMention runs the Bluesky channel on deps until it has answered a post by
// @stranger.test that mentions the account and says text.
func answerBlueskyMention(tb testing.TB, deps depsutil.CommonDependencies, text string) error {
	t := tb.(*testing.T)
	t.Helper()
	mock := newBskyMock(t)
	stranger := bskyProfile("did:plc:stranger", "stranger.test", "Stranger")
	mock.notifications = []map[string]any{
		bskyNotification("mention", "at://did:plc:stranger/app.bsky.feed.post/ask1", "cid-ask1", stranger, map[string]any{"text": "@morph.test " + text}, time.Now()),
	}
	plugin, _ := loadBlueskyPlugin(t)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Dependencies{CommonDependencies: deps}, RunOptions{
			Plugin:        plugin,
			Config:        bskyConfig(mock, map[string]any{"dm_enabled": false, "thread_context_depth": 0}),
			RedactSecrets: []string{"app-pass"},
			FileCacheDir:  t.TempDir(),
		})
	}()
	stopped := false
	defer func() {
		cancel()
		if !stopped {
			<-done
		}
	}()

	// The task is over when its answer is posted under the mention.
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			stopped = true
			return fmt.Errorf("the channel stopped: %v", err)
		default:
		}
		mock.mu.Lock()
		answered := len(mock.records) > 0
		mock.mu.Unlock()
		if answered {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for the public reply")
}
