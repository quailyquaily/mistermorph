package consolecmd

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/wecomchannel"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/spf13/viper"
)

// The managed runtime "wecom" is the WeCom host with the built-in channel-wecom plugin as its
// transport: one socket, to the service's address, with the credentials of wecom.*. It is never
// a runtime of the generic plugin channel kind. With the plugin switched off nothing dials and
// the Console says so; switched off in the Console, nothing runs. No dial succeeds here.
func TestManagedWeComRunsTheBuiltinPluginAsItsTransport(t *testing.T) {
	plugins.BuiltinsForTest(t)
	var mu sync.Mutex
	var dialed []string
	wecomchannel.DialForTest(t, func(_ context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, network+" "+addr)
		mu.Unlock()
		return nil, errors.New("no network in this test")
	})
	dials := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), dialed...)
	}

	if kinds, err := normalizeManagedRuntimeKinds([]string{"plugin:wecom"}); err == nil {
		t.Fatalf("WeCom can be started as a generic plugin channel: %v", kinds)
	}
	stateDir := t.TempDir()
	reader := func(runtimes ...string) *viper.Viper {
		v := viper.New()
		v.Set("file_state_dir", stateDir)
		v.Set("wecom.bot_id", "fixture-bot")
		v.Set("wecom.bot_secret", "fixture-secret")
		v.Set("console.managed_runtimes", runtimes)
		return v
	}
	fatal := make(chan error, 4)
	sup := newManagedRuntimeSupervisor(nil, false, false)
	if err := sup.ReloadConfig(reader("wecom")); err != nil {
		t.Fatalf("ReloadConfig: %v", err)
	}
	if err := sup.Start(context.Background(), func(err error) { fatal <- err }); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sup.Close()
	srv := &server{cfg: serveConfig{password: "fixture"}, managed: sup}
	status := func() wecom.Status {
		t.Helper()
		w := httptest.NewRecorder()
		srv.handleWeCom(w, httptest.NewRequest(http.MethodGet, "/settings/wecom", nil))
		var view wecom.Status
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || w.Code != http.StatusOK {
			t.Fatalf("GET /settings/wecom = %d %s", w.Code, w.Body.String())
		}
		return view
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("%s: not in 15 seconds; dialed %v, status %+v", what, dials(), status())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	until("a dial", func() bool { return len(dials()) >= 1 })
	if got := dials(); got[0] != "tcp openws.work.weixin.qq.com:443" {
		t.Fatalf("dialed %v, want the service's address", got)
	}
	until("reconnecting", func() bool { return status().Connection == "reconnecting" })
	if view := status(); view.Bound || view.Owner != nil {
		t.Fatalf("status = %+v", view)
	}
	if !slices.Equal(sup.kinds, []string{"wecom"}) {
		t.Fatalf("managed kinds = %v", sup.kinds)
	}

	// The plugin is switched off: the host stays, its socket does not, and nothing spins.
	store := plugins.NewStore(pathutil.ResolveStateDir(stateDir))
	if err := store.SetEnabled(wecomchannel.PluginName, false); err != nil {
		t.Fatalf("disable the plugin: %v", err)
	}
	if err := sup.ReloadConfig(reader("wecom")); err != nil {
		t.Fatalf("ReloadConfig: %v", err)
	}
	until("transport unavailable", func() bool { return status().Connection == "transport_unavailable" })
	before := len(dials())
	time.Sleep(1500 * time.Millisecond)
	if after := len(dials()); after != before {
		t.Fatalf("%d dials with the plugin switched off", after-before)
	}
	// Switched on again, a reconnect from the Console brings the same host back up.
	if err := store.SetEnabled(wecomchannel.PluginName, true); err != nil {
		t.Fatalf("enable the plugin: %v", err)
	}
	post := httptest.NewRequest(http.MethodPost, "/settings/wecom", strings.NewReader(`{"action":"reconnect"}`))
	post.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.handleWeCom(w, post)
	if w.Code != http.StatusOK {
		t.Fatalf("reconnect = %d %s", w.Code, w.Body.String())
	}
	until("a dial after the reconnect", func() bool { return len(dials()) > before })

	// Switched off in the Console: nothing runs and nothing dials.
	if err := sup.ReloadConfig(reader()); err != nil {
		t.Fatalf("ReloadConfig: %v", err)
	}
	if view := status(); view.Connection != "disabled" {
		t.Fatalf("switched off, the status is %+v", view)
	}
	before = len(dials())
	time.Sleep(1500 * time.Millisecond)
	if after := len(dials()); after != before {
		t.Fatalf("%d dials with the channel switched off", after-before)
	}
	for _, addr := range dials() {
		if addr != "tcp openws.work.weixin.qq.com:443" {
			t.Errorf("dialed %q", addr)
		}
	}
	select {
	case err := <-fatal:
		t.Fatalf("the Console was told of a fatal error: %v", err)
	default:
	}
}

// "plugin:wecom" starts nothing: the plugin is only the socket of the WeCom host, and the generic
// plugin channel runtime, which would take a sender for the owner on a setting, never gets it.
func TestWeComIsNotAManagedPluginRuntime(t *testing.T) {
	reader := viper.New()
	reader.Set("file_state_dir", t.TempDir())
	plugin, _, _, missing, hint, err := resolveManagedPluginChannel(reader, "wecom")
	if err != nil {
		t.Fatalf("resolveManagedPluginChannel: %v", err)
	}
	if plugin != nil || missing != "plugin:wecom" || !strings.Contains(hint, `"wecom"`) {
		t.Fatalf("plugin:wecom resolved: plugin %v, missing %q, hint %q", plugin, missing, hint)
	}
}
