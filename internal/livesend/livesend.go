// Package livesend lets code outside a running channel runtime send through it. WeChat can only
// reply within a conversation context the running runtime holds in memory, and WhatsApp limits
// sends per agent, so contacts_send, cron results and heartbeats for these channels go through the
// runtime that polls them, in this process, rather than through a client of their own.
package livesend

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/internal/audience"
)

// Sender is a running channel runtime.
type Sender interface {
	// SendText sends text to a user of the channel, in order with the runtime's other messages.
	SendText(ctx context.Context, peerID, text string) error
	// SendFile sends a local file to a user of the channel, with caption as the transport handles
	// one. The runtime applies its transport's file size limit.
	SendFile(ctx context.Context, peerID, path, filename, caption string) error
	// NotifyTargets are the users heartbeat notifications go to.
	NotifyTargets() []string
}

// PostRequest asks a post-capable channel runtime to publish a public post or thread.
type PostRequest struct {
	Text        string   `json:"text,omitempty"`
	Thread      []string `json:"thread,omitempty"`
	ReplyToID   string   `json:"replyToId,omitempty"`
	QuotePostID string   `json:"quotePostId,omitempty"`
}

// PostResult describes the public post(s) published by a channel runtime.
type PostResult struct {
	Channel string   `json:"channel"`
	PostIDs []string `json:"postIds"`
	URL     string   `json:"url,omitempty"`
}

// Poster is implemented by a Sender whose channel supports publishing public timeline posts.
type Poster interface {
	SupportsPosting() bool
	CreatePost(ctx context.Context, req PostRequest) (PostResult, error)
}

// ErrNotRunning means no runtime for the channel runs in this process.
var ErrNotRunning = errors.New("the channel runtime is not running in this process")

// ErrPostUnauthorized means a non-owner or untrusted inbound run attempted to publish a public post.
var ErrPostUnauthorized = errors.New("proactive public posting is restricted to owner sessions and scheduled cron/heartbeat runs")

// ErrPostingUnsupported means the target channel does not support public timeline posting.
var ErrPostingUnsupported = errors.New("the channel does not support public posting")

type postAuthContextKey struct{}

// WithPostAuthorized marks ctx as a trusted proactive run (scheduled cron, heartbeat, or /poke)
// allowed to publish public timeline posts.
func WithPostAuthorized(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, postAuthContextKey{}, true)
}

// CanPublishPost reports whether ctx belongs to an owner conversation or an authorized proactive
// cron/heartbeat/poke run. All outsider DMs, group chats, public mentions, and zero-audience
// contexts fail closed.
func CanPublishPost(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if audience.FromContext(ctx).Kind == audience.KindOwner {
		return true
	}
	ok, _ := ctx.Value(postAuthContextKey{}).(bool)
	return ok
}

var (
	mu      sync.Mutex
	senders = map[string][]*entry{}
)

type entry struct{ sender Sender }

// Register makes sender the channel's live sender until the returned function is called. When
// several runtimes of a channel run, the latest one sends.
func Register(channel string, sender Sender) (unregister func()) {
	channel = strings.ToLower(strings.TrimSpace(channel))
	e := &entry{sender: sender}
	mu.Lock()
	senders[channel] = append(senders[channel], e)
	mu.Unlock()
	return func() {
		mu.Lock()
		defer mu.Unlock()
		list := senders[channel]
		for i, item := range list {
			if item == e {
				senders[channel] = append(list[:i:i], list[i+1:]...)
				break
			}
		}
	}
}

func lookup(channel string) (Sender, error) {
	channel = strings.ToLower(strings.TrimSpace(channel))
	mu.Lock()
	defer mu.Unlock()
	list := senders[channel]
	if len(list) == 0 {
		return nil, fmt.Errorf("%s: %w", channel, ErrNotRunning)
	}
	return list[len(list)-1].sender, nil
}

// Running reports whether a runtime of the channel runs in this process.
func Running(channel string) bool {
	_, err := lookup(channel)
	return err == nil
}

// Send sends text to peerID through the channel's running runtime.
func Send(ctx context.Context, channel, peerID, text string) error {
	sender, err := lookup(channel)
	if err != nil {
		return err
	}
	return sender.SendText(ctx, strings.TrimSpace(peerID), text)
}

// SendFile sends a local file to peerID through the channel's running runtime.
func SendFile(ctx context.Context, channel, peerID, path, filename, caption string) error {
	sender, err := lookup(channel)
	if err != nil {
		return err
	}
	return sender.SendFile(ctx, strings.TrimSpace(peerID), path, filename, caption)
}

// Notify sends text to each of the channel's notification targets. It returns the first error but
// still tries every target. With no runtime running, or no target, nothing is sent.
func Notify(ctx context.Context, channel, text string) error {
	sender, err := lookup(channel)
	if err != nil {
		return err
	}
	var first error
	for _, peerID := range sender.NotifyTargets() {
		if err := sender.SendText(ctx, peerID, text); err != nil && first == nil {
			first = fmt.Errorf("%s notify %s: %w", channel, peerID, err)
		}
	}
	return first
}

// PostingChannels returns the sorted IDs of currently running channels that support public posting.
func PostingChannels() []string {
	mu.Lock()
	defer mu.Unlock()
	var out []string
	for ch, list := range senders {
		if len(list) == 0 {
			continue
		}
		if poster, ok := list[len(list)-1].sender.(Poster); ok && poster.SupportsPosting() {
			out = append(out, ch)
		}
	}
	sort.Strings(out)
	return out
}

// PublishPost publishes a public post or thread through a running post-capable channel runtime.
func PublishPost(ctx context.Context, channel string, req PostRequest) (PostResult, error) {
	if !CanPublishPost(ctx) {
		return PostResult{}, ErrPostUnauthorized
	}
	channel = strings.ToLower(strings.TrimSpace(channel))
	if channel == "" {
		available := PostingChannels()
		switch len(available) {
		case 0:
			return PostResult{}, ErrNotRunning
		case 1:
			channel = available[0]
		default:
			return PostResult{}, fmt.Errorf("multiple posting channels are running (%s); specify channel", strings.Join(available, ", "))
		}
	}
	sender, err := lookup(channel)
	if err != nil {
		return PostResult{}, err
	}
	poster, ok := sender.(Poster)
	if !ok || !poster.SupportsPosting() {
		return PostResult{}, fmt.Errorf("%s: %w", channel, ErrPostingUnsupported)
	}
	res, err := poster.CreatePost(ctx, req)
	if err != nil {
		return PostResult{}, err
	}
	if res.Channel == "" {
		res.Channel = channel
	}
	return res, nil
}
