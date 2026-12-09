package bluesky

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/blueskyapi"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/accountdm"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/socialpost"
)

// TestInsight_MentionPollHidesFailingDMPoll guards the rule that the account's status is the worst
// of its poll modes. The DM transport and the mention source share one statusTracker; with direct
// messages failing and mentions working, the overview and OnStatusChange keep reporting the
// failure instead of the last poll's result.
func TestInsight_MentionPollHidesFailingDMPoll(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch nsid := strings.TrimPrefix(r.URL.Path, "/xrpc/"); {
		case nsid == "com.atproto.server.createSession":
			_, _ = w.Write([]byte(`{"did":"did:plc:agent","handle":"agent.test","accessJwt":"a","refreshJwt":"r"}`))
		case strings.HasPrefix(nsid, "chat.bsky.convo."):
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"UpstreamFailure","message":"chat service unavailable"}`))
		default:
			_, _ = w.Write([]byte(`{"notifications":[]}`))
		}
	}))
	defer server.Close()
	client, err := blueskyapi.NewClient(blueskyapi.Options{ServiceURL: server.URL, Identifier: "agent.test", AppPassword: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	changes := make(chan string, 64)
	logger := discardLogger()
	// One tracker for both, exactly as Run wires them.
	status := &statusTracker{onChange: func(s string) { changes <- s }, logger: logger}
	status.set(StatusOnline)
	// The DM loop polls once, fails, and then waits out its (long) backoff.
	dm := &dmTransport{client: client, logger: logger, now: time.Now, status: status, poll: time.Hour, convos: map[string]string{}}
	mentions := &postSource{client: client, logger: logger, now: time.Now, status: status, poll: 10 * time.Millisecond}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitFor := func(want string) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case got := <-changes:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatalf("status never became %q", want)
			}
		}
	}
	waitFor(StatusOnline)
	go func() { _ = dm.Run(ctx, func(context.Context, accountdm.Inbound) error { return nil }) }()
	waitFor(StatusDisconnected) // the DM poll failed
	go func() { _ = mentions.Run(ctx, func(context.Context, socialpost.Post) error { return nil }) }()
	// Mention polls succeed, and must not change the status.
	select {
	case got := <-changes:
		t.Fatalf("status changed to %q while direct messages are failing", got)
	case <-time.After(300 * time.Millisecond):
	}

	overview := dm.Overview()
	if overview["connected"] == true || overview["status"] == StatusOnline {
		t.Fatalf("direct-message polling is failing (last poll: 502, now in backoff), yet the DM transport reports status=%v connected=%v because a mention poll succeeded",
			overview["status"], overview["connected"])
	}
}

// TestStatusIsTheWorstOfTheModes: a mode that works does not hide one that fails, a login status
// replaces what the modes saw, and changes reach onChange in the order they were made.
func TestStatusIsTheWorstOfTheModes(t *testing.T) {
	var seen []string
	status := &statusTracker{logger: discardLogger(), onChange: func(s string) { seen = append(seen, s) }}
	status.set(StatusOnline)
	status.noteError(modeDM, errors.New("bad gateway"))
	status.noteError(modeMentions, nil)
	if status.get() != StatusDisconnected {
		t.Fatalf("status = %q, want disconnected", status.get())
	}
	status.setMode(modeMentions, StatusReauth)
	status.noteError(modeDM, nil)
	status.set(StatusOnline)
	want := []string{StatusOnline, StatusDisconnected, StatusReauth, StatusOnline}
	if strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("changes = %v, want %v", seen, want)
	}
}

// TestStatusChangesArriveInOrder: with several goroutines setting the status, the last change
// onChange hears is the status the tracker holds.
func TestStatusChangesArriveInOrder(t *testing.T) {
	var last string
	status := &statusTracker{logger: discardLogger(), onChange: func(s string) { last = s }}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if (i+j)%2 == 0 {
					status.set(StatusOnline)
				} else {
					status.set(StatusDisconnected)
				}
			}
		}(i)
	}
	wg.Wait()
	if last != status.get() {
		t.Fatalf("onChange last heard %q, the tracker holds %q", last, status.get())
	}
}
