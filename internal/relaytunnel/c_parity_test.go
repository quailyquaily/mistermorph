//go:build morph_c

package relaytunnel

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/quailyquaily/mistermorph/internal/relaye2e"
)

func init() {
	if bin := os.Getenv("MORPH_C_BIN"); bin != "" {
		startTestRelay = func(t *testing.T, token string) string {
			t.Helper()
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := l.Addr().String()
			l.Close()
			cmd := exec.Command(bin, "relay", "serve", "--listen", addr)
			cmd.Env = []string{"HOME=" + t.TempDir(), "MISTER_MORPH_RELAY_TOKEN=" + token}
			cmd.Stderr = os.Stderr
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				cmd.Process.Signal(os.Interrupt)
				if err := cmd.Wait(); err != nil {
					t.Error(err)
				}
			})
			for i := 0; i < 100; i++ {
				if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
					c.Close()
					return "http://" + addr
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatal("C relay did not start")
			return ""
		}
	}
}

func TestCParityEndpoint(t *testing.T) {
	bin := os.Getenv("MORPH_C_BIN")
	if bin == "" {
		t.Skip("set MORPH_C_BIN")
	}
	base := startTestRelay(t, "registration")
	for _, path := range []string{"/v1/tunnel?endpoint_id=old", "/e/old/runtime/health"} {
		r, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 404 {
			t.Fatalf("legacy path %s status %d", path, r.StatusCode)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	host := exec.Command(bin, "console", "serve", "--console-listen", addr, "--model", "fixture")
	host.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(),
		"MISTER_MORPH_SERVER_RELAY_URL=" + base, "MISTER_MORPH_SERVER_RELAY_TOKEN=registration",
		"MISTER_MORPH_SERVER_AUTH_TOKEN=runtime"}
	host.Stderr = os.Stderr
	if err = host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		host.Process.Signal(os.Interrupt)
		if err := host.Wait(); err != nil {
			t.Error(err)
		}
	})
	api := func(path string, auth bool, status int) string {
		t.Helper()
		method := "POST"
		if strings.HasSuffix(path, "-status") {
			method = "GET"
		}
		req, _ := http.NewRequest(method, "http://"+addr+"/api/"+path, nil)
		if auth {
			req.Header.Set("Authorization", "Bearer runtime")
		}
		client := http.Client{Timeout: 3 * time.Second}
		for i := 0; i < 100; i++ {
			resp, err := client.Do(req)
			if err != nil {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			defer resp.Body.Close()
			if resp.StatusCode != status {
				t.Fatalf("%s: status %d", path, resp.StatusCode)
			}
			if status != 200 {
				return ""
			}
			var reply struct {
				URI string `json:"pairing_uri"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
				t.Fatal(err)
			}
			target, err := relaye2e.ParsePairingURI(reply.URI)
			if err != nil || target.RelayURL != base {
				t.Fatal("invalid C pairing URI")
			}
			return target.ConnectCode
		}
		t.Fatal("C console unavailable")
		return ""
	}
	const statusPath = "settings/console/pairing-status"
	const rotatePath = "settings/console/pairing/rotate"
	api(statusPath, false, 401)
	api(rotatePath, false, 401)
	code := api(statusPath, true, 200)
	rid, _ := relaye2e.DeriveRoutingID(code)
	url, _ := E2EClientWebSocketURL(base, rid)
	var ws *websocket.Conn
	for i := 0; i < 100; i++ {
		var resp *http.Response
		ws, resp, err = websocket.DefaultDialer.Dial(url, nil)
		if err == nil {
			break
		}
		if resp != nil {
			resp.Body.Close()
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := relaye2e.ClientHandshake(ctx, relaye2e.NewWSFrameConn(ws, relaye2e.WSOptions{}), code)
	if err != nil {
		t.Fatal(err)
	}
	session := relaye2e.NewClientSession(conn)
	defer session.Close()
	t.Run("multiplex", func(t *testing.T) {
		for _, tc := range []struct {
			path   string
			status int
		}{{"/api/" + statusPath, 403}, {"/api/shutdown", 403}, {"/runtime/tasks", 403}, {"/api/topics", 200}} {
			t.Run(tc.path, func(t *testing.T) {
				t.Parallel()
				req, _ := http.NewRequestWithContext(ctx, "GET", "http://morph.e2e"+tc.path, nil)
				res, err := session.DoHTTP(req)
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(res.Body)
				res.Body.Close()
				if err != nil || res.StatusCode != tc.status || len(b) == 0 {
					t.Fatalf("%s: %d %s %v", tc.path, res.StatusCode, b, err)
				}
			})
		}
	})

	next := api(rotatePath, true, 200)
	if next == code || api(statusPath, true, 200) != next {
		t.Fatal("pairing code rotation failed")
	}
	select {
	case <-session.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("old session survived rotation")
	}
	// Use the Go responder to verify the C initiator independently of the C host.
	clientCode, _ := relaye2e.GenerateConnectCode()
	clientRID, _ := relaye2e.DeriveRoutingID(clientCode)
	snap := relaye2e.CodeSnapshot{Active: &relaye2e.CodeRecord{Code: clientCode, RoutingID: clientRID}}
	server := NewE2EHostSupervisor(func(ws *websocket.Conn, rid string) {
		defer ws.Close()
		c, err := relaye2e.ServerHandshake(ctx, relaye2e.NewWSFrameConn(ws, relaye2e.WSOptions{}), rid, snap.Matcher())
		if err != nil {
			return
		}
		s := relaye2e.NewServerSession(c, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" || r.URL.Path != "/api/tasks" {
				http.Error(w, "invalid", 401)
				return
			}
			io.WriteString(w, `{"id":"t","status":"done","result":{"final":{"output":"paired"}}}`)
		}))
		<-s.Done()
	}, nil)
	defer server.Close()
	server.Update(E2EHostConfig{Enabled: true, RelayURL: base, RelayToken: "registration", ActiveRoutingID: clientRID})
	waitForE2EHostState(t, server, StateConnected)
	for _, call := range []struct{ path, body, want string }{
		{"endpoints", `{"endpoint_ref":"test","url":"` + base + `","code":"` + clientCode + `"}`, `"mode":"e2e"`},
		{"proxy?endpoint=test&uri=%2Ftasks", `{"task":"hello"}`, `"output":"paired"`},
		{"proxy", `{"endpoint_ref":"test","path":"tasks","body":{"task":"hello"}}`, `"output":"paired"`},
	} {
		req, err := http.NewRequestWithContext(ctx, "POST", "http://"+addr+"/api/"+call.path, strings.NewReader(call.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer runtime")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || !strings.Contains(string(b), call.want) || strings.Contains(string(b), clientCode) {
			t.Fatalf("%s failed, status %d", call.path, res.StatusCode)
		}
	}
	client := exec.CommandContext(ctx, bin, "chat", "--runtime-url", base)
	client.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "MISTER_MORPH_CONNECT_CODE=" + clientCode}
	client.Stdin = strings.NewReader("hello\n")
	out, err := client.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "paired" {
		t.Fatalf("%s: %v", out, err)
	}
}
