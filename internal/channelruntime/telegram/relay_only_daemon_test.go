package telegram

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/spf13/viper"
)

// A standalone daemon with awareness or cron on has a task store and so no default listen
// address. With only server.relay.enabled set it must still serve its runtime over the tunnel.
func TestTelegramDaemonServesOverRelayWithoutListenAddress(t *testing.T) {
	relay, err := relaytunnel.NewServer(relaytunnel.ServerOptions{Token: "relay-secret"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	relayHTTP := httptest.NewServer(relay.Handler())
	t.Cleanup(relayHTTP.Close)

	newState := func(t *testing.T, server ServerOptions) *telegramRuntimeState {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		reader := viper.New()
		reader.Set("contacts.agent_link.enabled", false)
		state := &telegramRuntimeState{
			ctx:       ctx,
			logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
			options:   RunOptions{Server: server},
			taskStore: daemonruntime.NewMemoryStore(10),
		}
		state.dependencies.AgentSettingsReader = agentsettings.NewReaderSnapshot(reader)
		state.dependencies.RuntimePaths.StateDir = t.TempDir()
		state.runner = runtimecore.NewConversationRunner[string, telegramJob](
			ctx,
			make(chan struct{}, 1),
			1,
			func(context.Context, string, telegramJob) {},
			runtimecore.ConversationRunnerOptions[string, telegramJob]{},
		)
		t.Cleanup(func() {
			if state.server != nil {
				_ = state.server.Shutdown(context.Background())
			}
			cancel()
		})
		return state
	}

	t.Run("relay only", func(t *testing.T) {
		state := newState(t, ServerOptions{
			AuthToken: "runtime-token",
			Relay: daemonruntime.RelayOptions{
				Enabled:    true,
				URL:        relayHTTP.URL,
				Token:      "relay-secret",
				EndpointID: "telegram-daemon",
			},
		})
		if !state.daemonServerWanted() {
			t.Fatal("daemonServerWanted() = false with the relay enabled and no listen address")
		}
		state.startDaemonServer()
		if state.server == nil {
			t.Fatal("startDaemonServer() started nothing with the relay enabled and no listen address")
		}

		deadline := time.Now().Add(4 * time.Second)
		for {
			req, _ := http.NewRequest(http.MethodGet, relayHTTP.URL+"/e/telegram-daemon/runtime/health", nil)
			req.Header.Set("Authorization", "Bearer runtime-token")
			resp, err := http.DefaultClient.Do(req)
			status := 0
			if err == nil {
				status = resp.StatusCode
				_ = resp.Body.Close()
			}
			if status == http.StatusOK {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("runtime not reachable over the relay: status = %d, err = %v", status, err)
			}
			time.Sleep(15 * time.Millisecond)
		}
	})

	t.Run("neither listen nor relay", func(t *testing.T) {
		state := newState(t, ServerOptions{AuthToken: "runtime-token"})
		if state.daemonServerWanted() {
			t.Fatal("daemonServerWanted() = true without a listen address or the relay")
		}
		state.startDaemonServer()
		if state.server != nil {
			t.Fatal("startDaemonServer() started a server without a listen address or the relay")
		}
	})
}
