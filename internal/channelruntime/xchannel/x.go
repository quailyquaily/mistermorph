// Package xchannel runs Morph as an X (Twitter) account: direct messages through the shared
// accountdm engine, and public mentions through socialpost. Every X API call is billed, so polling
// is slow by default and the day's usage is shown in the overview. See
// docs/feat/feat_20261011_x_bluesky_channels.md.
package xchannel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/accountdm"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/socialpost"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/promptprofile"
	"github.com/quailyquaily/mistermorph/internal/runtimelock"
	"github.com/quailyquaily/mistermorph/internal/xapi"
	"github.com/quailyquaily/mistermorph/internal/xlogin"
)

// Connection states shown in the overview.
const (
	StatusConnecting   = "connecting"
	StatusOnline       = "online"
	StatusDisconnected = "disconnected"
	StatusReauth       = "reauth_needed"
	StatusNoCredits    = "out_of_credits"
)

const (
	maxBackoff = 15 * time.Minute
	// replayWindow is how old a message may be and still be answered after a start.
	replayWindow    = 24 * time.Hour
	maxImageBytes   = int64(5 << 20)
	defaultDMPoll   = 60 * time.Second
	defaultPostPoll = 120 * time.Second
	dmPageSize      = 20
	mentionPageSize = 20
	// maxPollPages bounds how far back one poll reads to reach its cursor (10 pages of 20). After
	// an outage that left more than that unread, the older ones are skipped, with a warning.
	maxPollPages = 10
	// maxDeliveryAttempts is how many polls try to deliver one message or mention before it is
	// skipped, so one that can never be delivered does not hold the cursor forever.
	maxDeliveryAttempts = 3
)

// Poll modes. Each reports its own status, and the worst of them is the account's.
const (
	modeDM       = "dm"
	modeMentions = "mentions"
)

// RunOptions configure the X runtime.
type RunOptions struct {
	accountdm.Options
	ClientID     string
	ClientSecret string
	RefreshToken string
	BaseURL      string

	DMEnabled        bool
	DMPollInterval   time.Duration
	DMAllowedUserIDs []string
	// Owners get heartbeat notifications: user IDs or @usernames.
	Owners []string

	MentionsEnabled        bool
	MentionsPollInterval   time.Duration
	MentionsAllowedUserIDs []string
	MentionsBlockedUserIDs []string
	ThreadContextDepth     int
	MaxReplyPosts          int
	MaxPostsPerDay         int
	AllowLinksInPosts      bool

	OnStatusChange func(status string)
	RuntimeLabel   string

	client *xapi.Client
	now    func() time.Time
}

// Run serves the account until ctx ends. Only one process may serve an account at a time.
func Run(ctx context.Context, d accountdm.Dependencies, opts RunOptions) error {
	if !opts.DMEnabled && !opts.MentionsEnabled {
		return fmt.Errorf("x: both x.dm.enabled and x.mentions.enabled are off")
	}
	client := opts.client
	if client == nil {
		if strings.TrimSpace(opts.ClientID) == "" {
			return fmt.Errorf("missing x.client_id: register an app in the X Developer Console, then log in (`morph x login`, or Console > Settings > Channels > X)")
		}
		if !xlogin.Configured(d.RuntimePaths.StateDir, opts.RefreshToken) {
			return fmt.Errorf("x is not logged in: run `morph x login`, or log in from Console > Settings > Channels > X")
		}
		var err error
		client, err = xapi.NewClient(xapi.Options{
			ClientID: opts.ClientID, ClientSecret: opts.ClientSecret, RefreshToken: opts.RefreshToken, BaseURL: opts.BaseURL,
			Store: xlogin.Store{StateDir: d.RuntimePaths.StateDir},
		})
		if err != nil {
			return err
		}
	}
	logger, err := d.Logger()
	if err != nil {
		return err
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("channel", "x")
	now := opts.now
	if now == nil {
		now = time.Now
	}
	status := &statusTracker{onChange: opts.OnStatusChange, logger: logger}
	status.set(StatusConnecting)
	me, err := whoAmI(ctx, client, status, logger)
	if err != nil {
		return err
	}
	lock, err := runtimelock.Acquire(d.RuntimePaths.StateDir, "x-"+me.ID, firstNonEmpty(opts.RuntimeLabel, "morph x"))
	if err != nil {
		return err
	}
	defer lock.Release()
	state, err := newState(filepath.Join(d.RuntimePaths.StateDir, "x", "state.json"), logger)
	if err != nil {
		return fmt.Errorf("x: the state file cannot be read; fix or remove it (removing it forgets where the polls stopped and who wrote first): %w", err)
	}
	resolve := func(ids []string) []string { return resolveUsers(ctx, client, ids, logger) }

	if opts.TaskStore == nil {
		store, err := daemonruntime.NewTaskViewForTarget("x", opts.ServerMaxQueue, daemonruntime.TaskViewConfig{
			PersistenceTargets: d.TaskPersistenceTargets, TasksDir: d.RuntimePaths.TasksDir,
			JournalDir: d.RuntimePaths.JournalDir, RotateMaxBytes: d.TaskRotateMaxBytes,
		})
		if err != nil {
			return err
		}
		opts.TaskStore = store
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	if opts.DMEnabled {
		transport := &dmTransport{
			client: client, me: me, logger: logger.With("mode", "dm"), now: now, status: status, state: state,
			poll:    durationOr(opts.DMPollInterval, defaultDMPoll),
			allowed: toSet(resolve(opts.DMAllowedUserIDs)), owners: resolve(opts.Owners),
		}
		engineOpts := opts.Options
		engineOpts.Channel = busruntime.ChannelX
		engineOpts.Transport = transport
		engineOpts.PromptBlocks = func(spec *agent.PromptSpec) { promptprofile.AppendXRuntimeBlocks(spec) }
		wg.Add(1)
		go func() {
			defer wg.Done()
			errCh <- accountdm.Run(runCtx, d, engineOpts)
		}()
	}
	if opts.MentionsEnabled {
		source := &postSource{
			client: client, me: me, logger: logger.With("mode", "mentions"), now: now, status: status, state: state,
			poll: durationOr(opts.MentionsPollInterval, defaultPostPoll), allowLinks: opts.AllowLinksInPosts,
		}
		maxPosts := max(opts.MaxReplyPosts, 1)
		postOpts := socialpost.Options{
			Channel: "x", Source: source,
			AllowedUserIDs: resolve(opts.MentionsAllowedUserIDs), BlockedUserIDs: resolve(opts.MentionsBlockedUserIDs),
			ThreadContextDepth: opts.ThreadContextDepth, MaxReplyPosts: maxPosts, MaxPostsPerDay: opts.MaxPostsPerDay,
			PromptBlocks: func(spec *agent.PromptSpec) {
				promptprofile.AppendSocialPostRuntimeBlocks(spec, promptprofile.SocialPostPolicy{
					Platform: "X", PostLimit: "280 characters (CJK characters count double)", MaxPosts: maxPosts, AllowLinks: opts.AllowLinksInPosts,
				})
			},
			TaskTimeout: opts.TaskTimeout, MaxConcurrency: opts.MaxConcurrency, AgentLimits: opts.AgentLimits,
			EngineToolsConfig: opts.EngineToolsConfig, InspectPrompt: opts.InspectPrompt, InspectRequest: opts.InspectRequest,
			FileCacheDir: opts.FileCacheDir, TaskStore: opts.TaskStore, ServerMaxQueue: opts.ServerMaxQueue,
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			errCh <- socialpost.Run(runCtx, d.CommonDependencies, postOpts)
		}()
	}
	go func() {
		wg.Wait()
		close(errCh)
	}()
	var firstErr error
	for err := range errCh {
		if err != nil && !errors.Is(err, context.Canceled) && firstErr == nil {
			firstErr = err
		}
		cancel()
	}
	return firstErr
}

// whoAmI reads the authorized account, retrying a network failure; a refused token ends the run.
func whoAmI(ctx context.Context, client *xapi.Client, status *statusTracker, logger *slog.Logger) (xapi.User, error) {
	backoff := time.Second
	for {
		me, err := client.Me(ctx)
		if err == nil && me.ID != "" {
			status.set(StatusOnline)
			logger.Info("account_ready", "user_id", me.ID, "username", me.Username)
			return me, nil
		}
		if ctx.Err() != nil {
			return xapi.User{}, ctx.Err()
		}
		switch {
		case xapi.IsUnauthorized(err):
			status.set(StatusReauth)
			return xapi.User{}, fmt.Errorf("x: the login was refused; log in again (`morph x login`, or Console > Settings > Channels > X): %w", err)
		case xapi.IsOutOfCredits(err):
			status.set(StatusNoCredits)
			return xapi.User{}, fmt.Errorf("x: the account has no API credits left: %w", err)
		}
		status.set(StatusDisconnected)
		logger.Warn("account_lookup_failed", "retry_in", backoff.String(), "error", fmt.Sprint(err))
		if err := sleep(ctx, backoff); err != nil {
			return xapi.User{}, err
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// resolveUsers turns @usernames into user IDs; numeric IDs pass as they are.
func resolveUsers(ctx context.Context, client *xapi.Client, ids []string, logger *slog.Logger) []string {
	var out []string
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if isNumeric(id) {
			out = append(out, id)
			continue
		}
		user, err := client.UserByUsername(ctx, id)
		if err != nil || user.ID == "" {
			logger.Warn("username_unresolved", "username", id, "error", fmt.Sprint(err))
			continue
		}
		out = append(out, user.ID)
	}
	return out
}

func isNumeric(value string) bool {
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return value != ""
}

type statusTracker struct {
	value    atomic.Value
	onChange func(string)
	logger   *slog.Logger

	// mu orders the changes: the stored value, the log line and onChange follow one another in
	// the same order for every change.
	mu    sync.Mutex
	modes map[string]string
}

// set records the status of the whole account (the login), replacing what the poll modes saw.
func (s *statusTracker) set(status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modes = nil
	s.publishLocked(status)
}

// setMode records what one poll mode last saw. The account's status is the worst of its modes, so
// a mode that works does not hide one that fails.
func (s *statusTracker) setMode(mode, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.modes == nil {
		s.modes = map[string]string{}
	}
	s.modes[mode] = status
	worst := status
	for _, other := range s.modes {
		if statusRank(other) > statusRank(worst) {
			worst = other
		}
	}
	s.publishLocked(worst)
}

func (s *statusTracker) publishLocked(status string) {
	if previous, _ := s.value.Swap(status).(string); previous != status {
		s.logger.Info("connection_status", "status", status)
		if s.onChange != nil {
			s.onChange(status)
		}
	}
}

// statusRank orders the statuses from fine to worst.
func statusRank(status string) int {
	switch status {
	case StatusReauth:
		return 4
	case StatusNoCredits:
		return 3
	case StatusDisconnected:
		return 2
	case StatusConnecting:
		return 1
	}
	return 0
}

func (s *statusTracker) get() string {
	status, _ := s.value.Load().(string)
	return status
}

// noteError records what an API error says about a poll mode's connection, and returns how long
// to wait before trying again: a refused token or spent credits wait the longest.
func (s *statusTracker) noteError(mode string, err error, base time.Duration, backoff *time.Duration) time.Duration {
	switch {
	case err == nil:
		s.setMode(mode, StatusOnline)
		*backoff = base
		return base
	case xapi.IsUnauthorized(err):
		s.setMode(mode, StatusReauth)
		return maxBackoff
	case xapi.IsOutOfCredits(err):
		s.setMode(mode, StatusNoCredits)
		return maxBackoff
	}
	s.setMode(mode, StatusDisconnected)
	wait := *backoff
	*backoff = min(*backoff*2, maxBackoff)
	return wait
}

// deliveryAttempts counts the failed deliveries of the one message a cursor is waiting on.
type deliveryAttempts struct {
	id    string
	count int
}

// failed records a failed delivery of id and reports whether to give up on it.
func (a *deliveryAttempts) failed(id string) bool {
	if a.id != id {
		a.id, a.count = id, 0
	}
	a.count++
	return a.count >= maxDeliveryAttempts
}

// state is what the runtime keeps in file_state_dir/x/state.json: where the mention and message
// polls stopped, and who wrote first (X lets an automated account message only those).
type state struct {
	mu     sync.Mutex
	path   string
	logger *slog.Logger
	data   stateFile
}

type stateFile struct {
	MentionsSinceID string          `json:"mentions_since_id,omitempty"`
	LastDMEventID   string          `json:"last_dm_event_id,omitempty"`
	DMPeers         map[string]bool `json:"dm_peers,omitempty"`
}

// newState loads the state file. A file that exists but cannot be read is an error: starting
// from nothing would overwrite it at the next change.
func newState(path string, logger *slog.Logger) (*state, error) {
	s := &state{path: path, logger: logger}
	if _, err := fsstore.ReadJSON(path, &s.data); err != nil {
		return nil, err
	}
	if s.data.DMPeers == nil {
		s.data.DMPeers = map[string]bool{}
	}
	return s, nil
}

// update changes the state and saves it. A failed save is logged and the change stays in memory;
// the next change saves it again.
func (s *state) update(fn func(*stateFile)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.data)
	if err := fsstore.WriteJSONAtomic(s.path, s.data, fsstore.FileOptions{DirPerm: 0o700, FilePerm: 0o600}); err != nil {
		s.logger.Warn("state_write_failed", "path", s.path, "error", err.Error())
	}
}

func (s *state) read() stateFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.data
	out.DMPeers = make(map[string]bool, len(s.data.DMPeers))
	for id := range s.data.DMPeers {
		out.DMPeers[id] = true
	}
	return out
}

// dmTransport is the accountdm transport for direct messages.
type dmTransport struct {
	client  *xapi.Client
	me      xapi.User
	logger  *slog.Logger
	now     func() time.Time
	status  *statusTracker
	state   *state
	poll    time.Duration
	allowed map[string]bool
	owners  []string
	// attempts is used by the poll loop only.
	attempts deliveryAttempts
}

func (t *dmTransport) AccountID() string { return t.me.ID }

func (t *dmTransport) Owners() []string { return append([]string(nil), t.owners...) }

func (t *dmTransport) MaxTextLength() int { return xapi.MaxDMLength }

func (t *dmTransport) MaxFileBytes() int64 { return 0 }

func (t *dmTransport) Typing(context.Context, string, string) func() { return func() {} }

func (t *dmTransport) SendFile(context.Context, string, string, accountdm.OutboundFile) error {
	return fmt.Errorf("x direct messages from Morph cannot carry files")
}

func (t *dmTransport) Overview() map[string]any {
	status := t.status.get()
	connected := status == StatusOnline
	return map[string]any{
		"configured": true, "running": "x", "connected": connected, "status": status, "account": "@" + t.me.Username,
		"x_configured": true, "x_running": true, "x_connected": connected, "x_status": status,
		"x_usage": t.client.Usage(),
	}
}

// Run polls the messages, delivering those from others that are newer than the last one handled
// (or, on the first poll, at most a day old).
func (t *dmTransport) Run(ctx context.Context, deliver func(context.Context, accountdm.Inbound) error) error {
	startedAt := t.now()
	backoff := t.poll
	for {
		err := t.pollOnce(ctx, startedAt, deliver)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait := t.status.noteError(modeDM, err, t.poll, &backoff)
		if err != nil {
			t.logger.Warn("poll_failed", "retry_in", wait.String(), "error", err.Error())
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// pollOnce reads the events after the saved cursor and handles them oldest first. The cursor
// moves past an event only once it is handled: one whose delivery failed is read again by the
// next poll, up to maxDeliveryAttempts times.
func (t *dmTransport) pollOnce(ctx context.Context, startedAt time.Time, deliver func(context.Context, accountdm.Inbound) error) error {
	saved := t.state.read().LastDMEventID
	fresh, includes, err := t.eventsAfter(ctx, saved, startedAt)
	if err != nil {
		return err
	}
	sort.SliceStable(fresh, func(i, j int) bool { return compareIDs(fresh[i].ID, fresh[j].ID) < 0 })
	cursor := saved
	save := func() {
		if cursor == saved {
			return
		}
		saved = cursor
		t.state.update(func(s *stateFile) {
			if compareIDs(cursor, s.LastDMEventID) > 0 {
				s.LastDMEventID = cursor
			}
		})
	}
	// Events that are only skipped are saved with the next delivered one, or here.
	defer save()
	for _, event := range fresh {
		delivered, err := t.handle(ctx, event, includes, startedAt, deliver)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !t.attempts.failed(event.ID) {
				t.logger.Warn("deliver_failed", "event_id", event.ID, "error", err.Error())
				return nil
			}
			t.logger.Error("deliver_gave_up", "event_id", event.ID, "attempts", maxDeliveryAttempts, "error", err.Error())
		}
		cursor = event.ID
		if delivered {
			save()
		}
	}
	return nil
}

// eventsAfter reads the events newer than cursor: newest first, a page at a time, until it
// reaches the cursor. It stops early at events too old to be answered and after maxPollPages
// pages; without a cursor (the first poll) it reads the newest page only.
func (t *dmTransport) eventsAfter(ctx context.Context, cursor string, startedAt time.Time) ([]xapi.DMEvent, xapi.Includes, error) {
	var fresh []xapi.DMEvent
	var includes xapi.Includes
	pageToken := ""
	for page := 1; ; page++ {
		events, pageIncludes, next, err := t.client.DMEvents(ctx, dmPageSize, pageToken)
		if err != nil {
			return nil, xapi.Includes{}, err
		}
		includes.Users = append(includes.Users, pageIncludes.Users...)
		for _, event := range events {
			if cursor != "" && compareIDs(event.ID, cursor) <= 0 {
				return fresh, includes, nil
			}
			fresh = append(fresh, event)
		}
		if cursor == "" || next == "" || len(events) == 0 {
			return fresh, includes, nil
		}
		if sentAt := events[len(events)-1].Time(); !sentAt.IsZero() && startedAt.Sub(sentAt) > replayWindow {
			return fresh, includes, nil
		}
		if page == maxPollPages {
			t.logger.Warn("dm_backlog_truncated", "pages", page, "events", len(fresh), "cursor", cursor,
				"hint", "more messages arrived since the last poll than one poll reads; the older ones are skipped")
			return fresh, includes, nil
		}
		pageToken = next
	}
}

// handle delivers one event when it is a message from someone else that may be answered, and
// reports whether it called deliver. An event that is skipped is handled too (nil).
func (t *dmTransport) handle(ctx context.Context, event xapi.DMEvent, includes xapi.Includes, startedAt time.Time, deliver func(context.Context, accountdm.Inbound) error) (bool, error) {
	if event.EventType != "MessageCreate" || event.SenderID == "" || event.SenderID == t.me.ID {
		return false, nil
	}
	if sentAt := event.Time(); !sentAt.IsZero() && startedAt.Sub(sentAt) > replayWindow {
		return false, nil
	}
	t.state.update(func(s *stateFile) { s.DMPeers[event.SenderID] = true })
	if len(t.allowed) > 0 && !t.allowed[event.SenderID] {
		t.logger.Debug("dm_not_allowed", "sender_id", event.SenderID)
		return false, nil
	}
	name := ""
	if user, ok := includes.User(event.SenderID); ok {
		name = firstNonEmpty(user.Name, user.Username)
	}
	in := accountdm.Inbound{
		AccountID: t.me.ID, PeerID: event.SenderID, MessageID: event.ID, SentAt: event.Time(),
		DisplayName: name, Text: event.Text,
	}
	if strings.TrimSpace(in.Text) == "" {
		in.Unsupported = true
	}
	return true, deliver(ctx, in)
}

// SendText sends a direct message. X lets an automated account message only people who wrote to
// it first, so a message to anyone else is refused here.
func (t *dmTransport) SendText(ctx context.Context, _ string, peerID, text, _ string) error {
	if !t.state.read().DMPeers[peerID] {
		return fmt.Errorf("x: user %s has not sent this account a direct message, and X lets automated accounts message only people who wrote first", peerID)
	}
	err := t.client.SendDM(ctx, peerID, text)
	if xapi.IsUnauthorized(err) {
		t.status.setMode(modeDM, StatusReauth)
	} else if xapi.IsOutOfCredits(err) {
		t.status.setMode(modeDM, StatusNoCredits)
	}
	return err
}

// postSource polls the account's mentions.
type postSource struct {
	client     *xapi.Client
	me         xapi.User
	logger     *slog.Logger
	now        func() time.Time
	status     *statusTracker
	state      *state
	poll       time.Duration
	allowLinks bool
	// attempts is used by the poll loop only.
	attempts deliveryAttempts
}

func (s *postSource) SelfID() string { return s.me.ID }

func (s *postSource) Run(ctx context.Context, deliver func(context.Context, socialpost.Post) error) error {
	backoff := s.poll
	for {
		err := s.pollOnce(ctx, deliver)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait := s.status.noteError(modeMentions, err, s.poll, &backoff)
		if err != nil {
			s.logger.Warn("poll_failed", "retry_in", wait.String(), "error", err.Error())
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// pollOnce reads the mentions after the saved cursor and delivers them oldest first. The cursor
// moves past a mention only once it is delivered: one whose delivery failed is read again by the
// next poll, up to maxDeliveryAttempts times. The first poll ever only records where to start:
// mentions made before the channel ran are not answered.
func (s *postSource) pollOnce(ctx context.Context, deliver func(context.Context, socialpost.Post) error) error {
	since := s.state.read().MentionsSinceID
	if since == "" {
		_, _, newest, _, err := s.client.Mentions(ctx, s.me.ID, "", mentionPageSize, "")
		if err != nil {
			return err
		}
		if newest != "" {
			s.state.update(func(f *stateFile) {
				if compareIDs(newest, f.MentionsSinceID) > 0 {
					f.MentionsSinceID = newest
				}
			})
		}
		s.logger.Info("mentions_baseline", "since_id", newest)
		return nil
	}
	posts, includes, err := s.mentionsAfter(ctx, since)
	if err != nil {
		return err
	}
	sort.SliceStable(posts, func(i, j int) bool { return compareIDs(posts[i].ID, posts[j].ID) < 0 })
	for _, post := range posts {
		if err := deliver(ctx, s.toPost(post, includes)); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !s.attempts.failed(post.ID) {
				s.logger.Warn("deliver_failed", "post_id", post.ID, "error", err.Error())
				return nil
			}
			s.logger.Error("deliver_gave_up", "post_id", post.ID, "attempts", maxDeliveryAttempts, "error", err.Error())
		}
		delivered := post.ID
		s.state.update(func(f *stateFile) {
			if compareIDs(delivered, f.MentionsSinceID) > 0 {
				f.MentionsSinceID = delivered
			}
		})
	}
	return nil
}

// mentionsAfter reads the mentions newer than since: newest first, a page at a time, to the last
// page or maxPollPages pages.
func (s *postSource) mentionsAfter(ctx context.Context, since string) ([]xapi.Post, xapi.Includes, error) {
	var posts []xapi.Post
	var includes xapi.Includes
	pageToken := ""
	for page := 1; ; page++ {
		pagePosts, pageIncludes, _, next, err := s.client.Mentions(ctx, s.me.ID, since, mentionPageSize, pageToken)
		if err != nil {
			return nil, xapi.Includes{}, err
		}
		posts = append(posts, pagePosts...)
		includes.Users = append(includes.Users, pageIncludes.Users...)
		includes.Media = append(includes.Media, pageIncludes.Media...)
		if next == "" || len(pagePosts) == 0 {
			return posts, includes, nil
		}
		if page == maxPollPages {
			s.logger.Warn("mentions_backlog_truncated", "pages", page, "posts", len(posts), "since_id", since,
				"hint", "more mentions arrived since the last poll than one poll reads; the older ones are skipped")
			return posts, includes, nil
		}
		pageToken = next
	}
}

func (s *postSource) toPost(post xapi.Post, includes xapi.Includes) socialpost.Post {
	author, _ := includes.User(post.AuthorID)
	out := socialpost.Post{
		ID: post.ID, ThreadID: firstNonEmpty(post.ConversationID, post.ID),
		AuthorID: post.AuthorID, AuthorHandle: author.Username, AuthorName: author.Name,
		Text: post.Text, CreatedAt: post.Time(),
	}
	for _, media := range includes.MediaFor(post) {
		if media.Type != "photo" || media.URL == "" {
			continue
		}
		mediaURL := media.URL
		out.Images = append(out.Images, socialpost.Image{Fetch: func(ctx context.Context) ([]byte, string, error) {
			return s.client.DownloadImage(ctx, mediaURL, maxImageBytes)
		}})
	}
	return out
}

// Thread follows the reply chain up from post, one lookup per post, since each is billed.
func (s *postSource) Thread(ctx context.Context, post socialpost.Post, depth int) ([]socialpost.Post, error) {
	if depth <= 0 {
		return nil, nil
	}
	posts, _, err := s.client.Posts(ctx, []string{post.ID})
	if err != nil || len(posts) == 0 {
		return nil, err
	}
	var chain []socialpost.Post
	parentID := posts[0].RepliedTo()
	for parentID != "" && len(chain) < depth {
		parents, includes, err := s.client.Posts(ctx, []string{parentID})
		if err != nil || len(parents) == 0 {
			break
		}
		parent := s.toPost(parents[0], includes)
		parent.ThreadID = post.ThreadID
		parent.Images = nil
		chain = append(chain, parent)
		parentID = parents[0].RepliedTo()
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain, nil
}

// Reply posts parts as a chain: the first under the mention, each next under the previous one.
func (s *postSource) Reply(ctx context.Context, post socialpost.Post, parts []string) error {
	parent := post.ID
	for _, part := range parts {
		id, err := s.client.Reply(ctx, parent, part)
		if err != nil {
			if xapi.IsOutOfCredits(err) {
				s.status.setMode(modeMentions, StatusNoCredits)
			}
			return err
		}
		parent = id
	}
	return nil
}

// Split cuts text into posts; without links allowed, URLs are taken out first, since a post with a
// link costs far more.
func (s *postSource) Split(text string, maxPosts int) []string {
	if !s.allowLinks {
		text = xapi.StripLinks(text)
	}
	return xapi.SplitPosts(text, maxPosts)
}

// compareIDs orders X's numeric IDs (snowflakes), which are longer as they are newer.
func compareIDs(a, b string) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func durationOr(value, fallback time.Duration) time.Duration {
	if value <= 0 {
		return fallback
	}
	return value
}

func toSet(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
