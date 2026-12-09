package xchannel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/accountdm"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/socialpost"
	"github.com/quailyquaily/mistermorph/internal/xapi"
)

// insightX is an X API that pages its lists the way X does: newest first, max_results per page,
// and meta.next_token for the older page (sent back as pagination_token).
type insightX struct {
	mu       sync.Mutex
	dmEvents []string // event JSON objects, newest first
	mentions []string // post JSON objects, newest first
	ids      map[string]string
}

func (f *insightX) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/oauth2/token" {
		_, _ = w.Write([]byte(`{"access_token":"access","refresh_token":"refresh-next","expires_in":7200}`))
		return
	}
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("max_results"))
	if limit <= 0 {
		limit = 100
	}
	var items []string
	switch path := strings.TrimPrefix(r.URL.Path, "/2"); {
	case path == "/dm_events":
		items = f.dmEvents
	case strings.HasSuffix(path, "/mentions"):
		// since_id keeps only the newer posts, as X does.
		for _, item := range f.mentions {
			if since := query.Get("since_id"); since == "" || compareIDs(f.ids[item], since) > 0 {
				items = append(items, item)
			}
		}
	default:
		_, _ = w.Write([]byte(`{}`))
		return
	}
	start := 0
	if token := query.Get("pagination_token"); token != "" {
		start, _ = strconv.Atoi(strings.TrimPrefix(token, "page-"))
	}
	end := min(start+limit, len(items))
	meta := ""
	if len(items) > 0 {
		meta = `"newest_id":"` + f.ids[items[0]] + `"`
	}
	if end < len(items) {
		meta += `,"next_token":"page-` + strconv.Itoa(end) + `"`
	}
	_, _ = fmt.Fprintf(w, `{"data":[%s],"meta":{%s}}`, strings.Join(items[start:end], ","), meta)
}

func newInsightX(t *testing.T) (*insightX, *xapi.Client) {
	t.Helper()
	fake := &insightX{ids: map[string]string{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client, err := xapi.NewClient(xapi.Options{ClientID: "id", RefreshToken: "refresh", BaseURL: server.URL + "/2", TokenURL: server.URL + "/oauth2/token"})
	if err != nil {
		t.Fatal(err)
	}
	return fake, client
}

func (f *insightX) addDM(id, sender, text string, at time.Time) {
	item := fmt.Sprintf(`{"id":%q,"event_type":"MessageCreate","text":%q,"sender_id":%q,"created_at":%q}`, id, text, sender, at.Format(time.RFC3339Nano))
	f.mu.Lock()
	f.ids[item] = id
	f.dmEvents = append([]string{item}, f.dmEvents...)
	f.mu.Unlock()
}

func (f *insightX) addMention(id, author, text string) {
	item := fmt.Sprintf(`{"id":%q,"text":%q,"author_id":%q,"conversation_id":%q}`, id, text, author, id)
	f.mu.Lock()
	f.ids[item] = id
	f.mentions = append([]string{item}, f.mentions...)
	f.mu.Unlock()
}

func mustState(t *testing.T, path string) *state {
	t.Helper()
	s, err := newState(path, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestInsight_DMCursorSkipsUndelivered guards the rule that last_dm_event_id moves past a message
// only once its delivery returned nil. A message the engine could not take (the bus refuses a
// publish when the runtime stops, or the inbox cannot be written) stays after the saved cursor,
// so the next poll, also after a restart, delivers it.
func TestInsight_DMCursorSkipsUndelivered(t *testing.T) {
	fake, client := newInsightX(t)
	now := time.Now().UTC()
	fake.addDM("1300", "2000", "hello", now.Add(-time.Minute))
	logger := discardLogger()
	statePath := filepath.Join(t.TempDir(), "state.json")
	transport := &dmTransport{
		client: client, me: me, logger: logger, now: time.Now, status: &statusTracker{logger: logger},
		state: mustState(t, statePath), poll: time.Second,
	}

	// First poll: the engine cannot take the message (as when the runtime is stopping).
	failed := 0
	err := transport.pollOnce(context.Background(), now, func(context.Context, accountdm.Inbound) error {
		failed++
		return errors.New("bus closed")
	})
	if err != nil || failed != 1 {
		t.Fatalf("first poll: err = %v, deliver calls = %d, want nil and 1", err, failed)
	}

	// The next start: a new transport over the same state file, and an engine that works.
	restarted := &dmTransport{
		client: client, me: me, logger: logger, now: time.Now, status: &statusTracker{logger: logger},
		state: mustState(t, statePath), poll: time.Second,
	}
	var got []accountdm.Inbound
	if err := restarted.pollOnce(context.Background(), now, func(_ context.Context, in accountdm.Inbound) error {
		got = append(got, in)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].MessageID != "1300" {
		t.Fatalf("after a failed delivery the message was not delivered again: got %+v (saved cursor %q); it is lost",
			got, restarted.state.read().LastDMEventID)
	}
}

// TestInsight_DMPollDropsOlderPage guards the rule that a poll reads back to its cursor: when
// more than one page (20 events, the account's own sent ones included) arrived since the last
// poll, the older pages are read too, and everything is delivered oldest first.
func TestInsight_DMPollDropsOlderPage(t *testing.T) {
	fake, client := newInsightX(t)
	now := time.Now().UTC()
	fake.addDM("1000", "2000", "seen before", now.Add(-time.Hour))
	logger := discardLogger()
	transport := &dmTransport{
		client: client, me: me, logger: logger, now: time.Now, status: &statusTracker{logger: logger},
		state: mustState(t, filepath.Join(t.TempDir(), "state.json")), poll: time.Second,
	}
	var got []string
	deliver := func(_ context.Context, in accountdm.Inbound) error {
		got = append(got, in.MessageID)
		return nil
	}
	if err := transport.pollOnce(context.Background(), now, deliver); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("baseline poll delivered %v, want the one message", got)
	}

	// 25 people write between two polls.
	got = nil
	for i := 1; i <= 25; i++ {
		fake.addDM(strconv.Itoa(1000+i), strconv.Itoa(3000+i), "hi", now.Add(-time.Minute))
	}
	for poll := 0; poll < 3; poll++ {
		if err := transport.pollOnce(context.Background(), now, deliver); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 25 {
		t.Fatalf("25 new messages arrived, %d were delivered over three polls (%v); cursor is %q, so the other %d are never read",
			len(got), got, transport.state.read().LastDMEventID, 25-len(got))
	}
}

// TestInsight_MentionsPollDropsOlderPage guards the same rule for mentions: a poll reads every
// page of posts after since_id, delivers them oldest first, and since_id follows what was
// delivered.
func TestInsight_MentionsPollDropsOlderPage(t *testing.T) {
	fake, client := newInsightX(t)
	fake.addMention("5000", "2000", "@agent before the channel ran")
	logger := discardLogger()
	source := &postSource{
		client: client, me: me, logger: logger, now: time.Now, status: &statusTracker{logger: logger},
		state: mustState(t, filepath.Join(t.TempDir(), "state.json")), poll: time.Second,
	}
	var got []string
	deliver := func(_ context.Context, p socialpost.Post) error {
		got = append(got, p.ID)
		return nil
	}
	// The first poll only records where to start (documented).
	if err := source.pollOnce(context.Background(), deliver); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 || source.state.read().MentionsSinceID != "5000" {
		t.Fatalf("baseline: delivered %v, since_id %q", got, source.state.read().MentionsSinceID)
	}

	for i := 1; i <= 25; i++ {
		fake.addMention(strconv.Itoa(5000+i), strconv.Itoa(3000+i), "@agent hi")
	}
	for poll := 0; poll < 3; poll++ {
		if err := source.pollOnce(context.Background(), deliver); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 25 {
		t.Fatalf("25 new mentions arrived, %d were delivered over three polls (%v); since_id is %q, so the other %d are never read",
			len(got), got, source.state.read().MentionsSinceID, 25-len(got))
	}
}

// TestDeliveryGivesUpAfterMaxAttempts: a message whose delivery keeps failing holds the cursor for
// maxDeliveryAttempts polls, and is then skipped so the ones behind it are delivered.
func TestDeliveryGivesUpAfterMaxAttempts(t *testing.T) {
	fake, client := newInsightX(t)
	now := time.Now().UTC()
	fake.addDM("1300", "2000", "poison", now.Add(-2*time.Minute))
	fake.addDM("1400", "2000", "fine", now.Add(-time.Minute))
	logger := discardLogger()
	transport := &dmTransport{
		client: client, me: me, logger: logger, now: time.Now, status: &statusTracker{logger: logger},
		state: mustState(t, filepath.Join(t.TempDir(), "state.json")), poll: time.Second,
	}
	var got []string
	deliver := func(_ context.Context, in accountdm.Inbound) error {
		if in.MessageID == "1300" {
			return errors.New("never")
		}
		got = append(got, in.MessageID)
		return nil
	}
	for poll := 1; poll < maxDeliveryAttempts; poll++ {
		if err := transport.pollOnce(context.Background(), now, deliver); err != nil {
			t.Fatal(err)
		}
		if len(got) != 0 || transport.state.read().LastDMEventID != "" {
			t.Fatalf("poll %d: delivered %v, cursor %q; want the cursor held", poll, got, transport.state.read().LastDMEventID)
		}
	}
	if err := transport.pollOnce(context.Background(), now, deliver); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "1400" || transport.state.read().LastDMEventID != "1400" {
		t.Fatalf("after giving up: delivered %v, cursor %q", got, transport.state.read().LastDMEventID)
	}
}

// TestPollStopsAtMaxPollPages: a backlog larger than maxPollPages pages is read only that far;
// the newest are delivered and the cursor moves on.
func TestPollStopsAtMaxPollPages(t *testing.T) {
	fake, client := newInsightX(t)
	fake.addMention("5000", "2000", "@agent baseline")
	logger := discardLogger()
	source := &postSource{
		client: client, me: me, logger: logger, now: time.Now, status: &statusTracker{logger: logger},
		state: mustState(t, filepath.Join(t.TempDir(), "state.json")), poll: time.Second,
	}
	var got []string
	deliver := func(_ context.Context, p socialpost.Post) error {
		got = append(got, p.ID)
		return nil
	}
	if err := source.pollOnce(context.Background(), deliver); err != nil {
		t.Fatal(err)
	}
	total := maxPollPages*mentionPageSize + 15
	for i := 1; i <= total; i++ {
		fake.addMention(strconv.Itoa(5000+i), "3000", "@agent hi")
	}
	for poll := 0; poll < 2; poll++ {
		if err := source.pollOnce(context.Background(), deliver); err != nil {
			t.Fatal(err)
		}
	}
	want := maxPollPages * mentionPageSize
	if len(got) != want || got[0] != strconv.Itoa(5000+16) || source.state.read().MentionsSinceID != strconv.Itoa(5000+total) {
		t.Fatalf("delivered %d (first %s), since_id %q; want the newest %d", len(got), got[0], source.state.read().MentionsSinceID, want)
	}
}

// TestStateFileErrors: an unreadable state file is an error, not an empty state that would
// overwrite it.
func TestStateFileErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newState(path, discardLogger()); err == nil {
		t.Fatal("newState() on a corrupt file = nil error")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{not json" {
		t.Fatalf("the file was changed: %q", raw)
	}
}

// TestStatusIsTheWorstOfTheModes: a mode that works does not hide one that fails, and changes
// reach onChange in the order they were made.
func TestStatusIsTheWorstOfTheModes(t *testing.T) {
	var seen []string
	status := &statusTracker{logger: discardLogger(), onChange: func(s string) { seen = append(seen, s) }}
	status.set(StatusOnline)
	status.setMode(modeDM, StatusDisconnected)
	status.setMode(modeMentions, StatusOnline)
	if status.get() != StatusDisconnected {
		t.Fatalf("status = %q, want disconnected", status.get())
	}
	status.setMode(modeMentions, StatusNoCredits)
	status.setMode(modeDM, StatusOnline)
	status.setMode(modeMentions, StatusOnline)
	want := []string{StatusOnline, StatusDisconnected, StatusNoCredits, StatusOnline}
	if strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("changes = %v, want %v", seen, want)
	}
}
