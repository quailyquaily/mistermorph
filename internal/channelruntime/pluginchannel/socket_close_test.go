package pluginchannel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/websocket"
)

const socketHolderModule = `
export default {
  async run(host) {},
  // Opens a socket, signals once openWebSocket has returned, and reads until the call is cancelled.
  async hold(host, req) {
    const ws = await host.openWebSocket(req.url);
    await ws.send("ready");
    return await ws.nextFrame();
  },
};`

// Closing a host returns when every socket of its module is closed, also one that the
// cancellation of a call is closing at that moment. A record that was dropped when its close
// began let Close return while the connection was still there, and a runtime started at once
// after it then had a second connection beside the first.
func TestJSHostCloseWaitsForASocketACancelledCallIsClosing(t *testing.T) {
	const unanswered = 400 * time.Millisecond
	up := make(chan struct{}, 1)
	var answered, gone atomic.Int64
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		// Wait until the client finishes openWebSocket and registers the session before signalling.
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		up <- struct{}{}
		// Nothing is read meanwhile, so a close frame has no answer yet.
		time.Sleep(unanswered)
		answered.Store(time.Now().UnixNano())
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				gone.Store(time.Now().UnixNano())
				return
			}
		}
	}))
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	for _, order := range []string{"the call is cancelled first", "the host is closed at once"} {
		t.Run(order, func(t *testing.T) {
			answered.Store(0)
			gone.Store(0)
			host, _ := startTransportHost(t, socketHolderModule)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				_ = host.CallHook(ctx, "hold", map[string]any{"url": url}, nil)
			}()
			select {
			case <-up:
			case <-time.After(10 * time.Second):
				t.Fatal("the module opened no socket")
			}
			cancel()
			if order == "the call is cancelled first" {
				// The cancellation has begun to close the socket by now.
				time.Sleep(50 * time.Millisecond)
			}
			host.Close()
			closed := time.Now().UnixNano()
			if at := answered.Load(); at == 0 || closed < at {
				t.Errorf("Close returned while the socket's close was unanswered (answered at %d, returned at %d)", at, closed)
			}
			select {
			case <-ended:
			case <-time.After(10 * time.Second):
				t.Fatal("the cancelled call did not end")
			}
			// The server hears of the end a moment after the client is done with it.
			deadline := time.Now().Add(5 * time.Second)
			for gone.Load() == 0 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if gone.Load() == 0 {
				t.Error("the connection is still there after Close")
			}
		})
	}
}

// A host that is closed while a socket is being dialed waits for the dial's end, and leaves no
// connection: the dial is given up with the host's context, and a connection it made after all
// is closed before Close returns.
func TestJSHostCloseWaitsForADialInFlight(t *testing.T) {
	const handshake = 300 * time.Millisecond
	asked := make(chan struct{}, 1)
	var open atomic.Int64
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		time.Sleep(handshake)
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			return
		}
		open.Add(1)
		defer open.Add(-1)
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	host, _ := startTransportHost(t, socketHolderModule)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = host.CallHook(context.Background(), "hold", map[string]any{"url": "ws" + strings.TrimPrefix(srv.URL, "http")}, nil)
	}()
	select {
	case <-asked:
	case <-time.After(10 * time.Second):
		t.Fatal("the module dialed nothing")
	}
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		host.Close()
	}()
	select {
	case <-returned:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return while a dial was in flight")
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not end")
	}
	// Whatever the server made of the handshake afterwards, no connection stays.
	time.Sleep(handshake + 200*time.Millisecond)
	if n := open.Load(); n != 0 {
		t.Errorf("%d connections are open after Close", n)
	}
}
