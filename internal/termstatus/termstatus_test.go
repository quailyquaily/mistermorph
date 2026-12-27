package termstatus

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestFormatOSC7501StatesAndKinds(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	tests := []struct {
		name string
		st   Status
		want string
	}{
		{
			name: "working with msg and progress",
			st:   Status{State: StateWorking, Progress: Progress(42), Title: "Build", Msg: "Thinking..."},
			want: "\x1b]7501;state=working:app=morph:progress=42:title=" + b64("Build") + ":msg=" + b64("Thinking...") + "\x1b\\",
		},
		{
			name: "working clamps progress bounds",
			st:   Status{State: StateWorking, Progress: Progress(150), Msg: "bash"},
			want: "\x1b]7501;state=working:app=morph:progress=100:msg=" + b64("bash") + "\x1b\\",
		},
		{
			name: "blocked permission",
			st:   Status{State: StateBlocked, Kind: KindPermission, Msg: "bash · $ rm -rf build"},
			want: "\x1b]7501;state=blocked:kind=permission:app=morph:msg=" + b64("bash · $ rm -rf build") + "\x1b\\",
		},
		{
			name: "blocked question",
			st:   Status{State: StateBlocked, Kind: KindQuestion, Msg: "Which target environment?"},
			want: "\x1b]7501;state=blocked:kind=question:app=morph:msg=" + b64("Which target environment?") + "\x1b\\",
		},
		{
			name: "blocked auth",
			st:   Status{State: StateBlocked, Kind: KindAuth, Msg: "$ apt-get update"},
			want: "\x1b]7501;state=blocked:kind=auth:app=morph:msg=" + b64("$ apt-get update") + "\x1b\\",
		},
		{
			name: "error state",
			st:   Status{State: StateError, Msg: "provider rate limit exceeded"},
			want: "\x1b]7501;state=error:app=morph:msg=" + b64("provider rate limit exceeded") + "\x1b\\",
		},
		{
			name: "idle state",
			st:   Status{State: StateIdle},
			want: "\x1b]7501;state=idle:app=morph\x1b\\",
		},
		{
			name: "done state",
			st:   Status{State: StateDone},
			want: "\x1b]7501;state=done:app=morph\x1b\\",
		},
		{
			name: "clear state",
			st:   Status{State: StateClear, Title: "ignored", Msg: "ignored"},
			want: "\x1b]7501;state=clear\x1b\\",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatOSC7501(tc.st)
			if got != tc.want {
				t.Fatalf("FormatOSC7501() = %q, want %q", got, tc.want)
			}
			// Verify colon field separator invariant: only the initial "7501;" uses ';'.
			inner := strings.TrimSuffix(strings.TrimPrefix(got, "\x1b]7501;"), "\x1b\\")
			if strings.Contains(inner, ";") {
				t.Fatalf("OSC 7501 payload contains semicolon separator: %q", inner)
			}
		})
	}
}

func TestFormatOSC7501PaddingAndClamps(t *testing.T) {
	// 1-byte and 2-byte inputs require '==' and '=' RFC 4648 standard padding.
	seq := FormatOSC7501(Status{State: StateWorking, Title: "a", Msg: "ab"})
	if !strings.Contains(seq, ":title=YQ==:msg=YWI=\x1b\\") {
		t.Fatalf("expected standard padded base64 in %q", seq)
	}

	// Multibyte UTF-8 ("基" is 3 bytes in UTF-8) should clamp <= 192 / <= 2048 without splitting runes.
	longTitle := strings.Repeat("基", 100) // 300 bytes
	longMsg := strings.Repeat("里曼", 500)  // 3000 bytes
	clamped := FormatOSC7501(Status{
		State:    StateWorking,
		Progress: Progress(50),
		Title:    longTitle,
		Msg:      longMsg,
	})
	if len(clamped) > MaxOSC7501Bytes {
		t.Fatalf("len(seq) = %d, exceeds %d", len(clamped), MaxOSC7501Bytes)
	}

	inner := strings.TrimSuffix(strings.TrimPrefix(clamped, "\x1b]7501;"), "\x1b\\")
	fields := map[string]string{}
	for _, part := range strings.Split(inner, ":") {
		k, v, ok := strings.Cut(part, "=")
		if ok {
			fields[k] = v
		}
	}
	decodedTitle, err := base64.StdEncoding.DecodeString(fields["title"])
	if err != nil {
		t.Fatalf("decode title: %v", err)
	}
	if len(decodedTitle) > MaxTitleBytes || len(decodedTitle) == 0 || !utf8.Valid(decodedTitle) {
		t.Fatalf("decoded title len=%d valid=%v", len(decodedTitle), utf8.Valid(decodedTitle))
	}

	decodedMsg, err := base64.StdEncoding.DecodeString(fields["msg"])
	if err != nil {
		t.Fatalf("decode msg: %v", err)
	}
	if len(decodedMsg) > MaxMsgBytes || len(decodedMsg) == 0 || !utf8.Valid(decodedMsg) {
		t.Fatalf("decoded msg len=%d valid=%v", len(decodedMsg), utf8.Valid(decodedMsg))
	}

	// Post-encoding total escape byte limit enforcement.
	tight := formatOSC7501WithLimit(Status{
		State: StateWorking,
		Title: strings.Repeat("T", 100),
		Msg:   strings.Repeat("M", 500),
	}, 120)
	if len(tight) == 0 || len(tight) > 120 {
		t.Fatalf("post-encoding limit not enforced: len=%d seq=%q", len(tight), tight)
	}
	if !strings.HasPrefix(tight, "\x1b]7501;state=working:app=morph") || !strings.HasSuffix(tight, "\x1b\\") {
		t.Fatalf("unexpected tight sequence: %q", tight)
	}
}

func TestFormatOSC7577KnownVectorAndTokenGate(t *testing.T) {
	ts := time.Unix(1700000000, 0)
	argv := []string{"/usr/local/bin/morph", "chat", "--topic", "t_123"}
	cwd := "/workspace/demo"

	if got := FormatOSC7577Register(4242, ts, argv, cwd, ""); got != "" {
		t.Fatalf("expected empty output when token is empty, got %q", got)
	}
	if got := FormatOSC7577Clear(4242, ts, ""); got != "" {
		t.Fatalf("expected empty clear output when token is empty, got %q", got)
	}

	const token = "secret-pty-token"
	got := FormatOSC7577Register(4242, ts, argv, cwd, token)

	// Known vector calculation:
	// "/usr/local/bin/morph" -> L3Vzci9sb2NhbC9iaW4vbW9ycGg=
	// "chat"                 -> Y2hhdA==
	// "--topic"              -> LS10b3BpYw==
	// "t_123"                -> dF8xMjM=
	// "/workspace/demo"      -> L3dvcmtzcGFjZS9kZW1v
	wantBody := "pid=4242:time=1700000000:argv=L3Vzci9sb2NhbC9iaW4vbW9ycGg=,Y2hhdA==,LS10b3BpYw==,dF8xMjM=:cwd=L3dvcmtzcGFjZS9kZW1v"
	plainSum := sha256.Sum256([]byte(wantBody + ":" + token))
	wantMAC := hex.EncodeToString(plainSum[:])

	// Ensure MAC is plain SHA-256(body + ":" + token), NOT HMAC-SHA256.
	hm := hmac.New(sha256.New, []byte(token))
	_, _ = hm.Write([]byte(wantBody))
	hmacHex := hex.EncodeToString(hm.Sum(nil))
	if wantMAC == hmacHex {
		t.Fatal("plain sha256 unexpectedly matched hmac")
	}

	want := "\x1b]7577;" + wantBody + ":mac=" + wantMAC + "\x1b\\"
	if got != want {
		t.Fatalf("FormatOSC7577Register() =\n%q\nwant:\n%q", got, want)
	}

	gotClear := FormatOSC7577Clear(4242, ts, token)
	clearBody := "pid=4242:time=1700000000:clear=1"
	clearSum := sha256.Sum256([]byte(clearBody + ":" + token))
	wantClear := "\x1b]7577;" + clearBody + ":mac=" + hex.EncodeToString(clearSum[:]) + "\x1b\\"
	if gotClear != wantClear {
		t.Fatalf("FormatOSC7577Clear() = %q, want %q", gotClear, wantClear)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestReporterDedupeAndExitSemantics(t *testing.T) {
	var tty syncBuffer
	now := time.Unix(1700000100, 0)
	env := map[string]string{
		"TERM":          "xterm-256color",
		"OSC7577_TOKEN": "tok-abc",
	}

	r := New(Options{
		Getenv: func(k string) string { return env[k] },
		Now:    func() time.Time { return now },
		PID:    99,
		TTY:    &tty,
	})
	r.ConfigureResume("/work", func(topicID string) []string {
		args := []string{"/bin/morph", "chat"}
		if topicID != "" {
			args = append(args, "--topic", topicID)
		}
		return args
	})

	// Initial startup registration + duplicate call should emit only once.
	r.SetTopic("")
	now = now.Add(5 * time.Second)
	r.SetTopic("")

	// Duplicate OSC 7501 status emissions should emit only once.
	r.Report(Status{State: StateIdle})
	r.Report(Status{State: StateIdle})
	r.Report(Status{State: StateWorking, Msg: "Thinking..."})
	r.Report(Status{State: StateWorking, Msg: "Thinking..."})

	// Topic created -> re-emits OSC 7577 with --topic t1.
	r.SetTopic("t1")

	// Close() alone must emit OSC 7501 state=clear, and MUST NOT emit OSC 7577 clear=1.
	if err := r.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	out := tty.String()
	if strings.Count(out, "\x1b]7501;state=idle:app=morph\x1b\\") != 1 {
		t.Fatalf("idle emitted %d times in %q, want 1", strings.Count(out, "\x1b]7501;state=idle:app=morph\x1b\\"), out)
	}
	if strings.Count(out, "\x1b]7501;state=working:") != 1 {
		t.Fatalf("working emitted %d times in %q, want 1", strings.Count(out, "\x1b]7501;state=working:"), out)
	}
	if strings.Count(out, "\x1b]7577;") != 2 {
		t.Fatalf("OSC 7577 emitted %d times in %q, want 2 (initial + topic t1)", strings.Count(out, "\x1b]7577;"), out)
	}
	if strings.Contains(out, ":clear=1:") {
		t.Fatalf("non-deliberate Close() emitted OSC 7577 clear=1: %q", out)
	}
	if !strings.HasSuffix(out, "\x1b]7501;state=clear\x1b\\") {
		t.Fatalf("Close() did not end with OSC 7501 state=clear: %q", out)
	}

	// Now verify deliberate exit calls ClearResume() before Close().
	var tty2 syncBuffer
	r2 := New(Options{
		Getenv: func(k string) string { return env[k] },
		Now:    func() time.Time { return now },
		PID:    100,
		TTY:    &tty2,
	})
	r2.ClearResume()
	r2.ClearResume() // deduplicated
	_ = r2.Close()
	out2 := tty2.String()
	if strings.Count(out2, ":clear=1:") != 1 {
		t.Fatalf("deliberate exit clear=1 count = %d in %q, want 1", strings.Count(out2, ":clear=1:"), out2)
	}
}

type mockUnixServer struct {
	path  string
	ln    net.Listener
	mu    sync.Mutex
	cond  *sync.Cond
	lines []string
	wg    sync.WaitGroup
}

// maxUnixSocketPath is the portable sun_path limit across macOS/BSD (104 including NUL) and Linux (108).
const maxUnixSocketPath = 103

func shortUnixSocketTempDir(t *testing.T, relSock string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ft367-*")
	if err == nil && len(filepath.Join(dir, relSock)) <= maxUnixSocketPath {
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		return dir
	}
	if err == nil {
		_ = os.RemoveAll(dir)
	}
	dir, err = os.MkdirTemp("/tmp", "ft367-*")
	if err != nil {
		t.Fatalf("MkdirTemp /tmp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func startMockUnixServer(t *testing.T) *mockUnixServer {
	t.Helper()
	dir := shortUnixSocketTempDir(t, "s.sock")
	sockPath := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen unix %s: %v", sockPath, err)
	}
	s := &mockUnixServer{path: sockPath, ln: ln}
	s.cond = sync.NewCond(&s.mu)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			scanner := bufio.NewScanner(conn)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" {
					continue
				}
				s.mu.Lock()
				s.lines = append(s.lines, line)
				s.cond.Broadcast()
				s.mu.Unlock()
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		s.wg.Wait()
	})
	return s
}

func (s *mockUnixServer) waitLines(t *testing.T, want int, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	done := make(chan struct{})
	go func() {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			s.mu.Lock()
			s.cond.Broadcast()
			s.mu.Unlock()
		}
	}()
	defer close(done)

	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.lines) < want && time.Now().Before(deadline) {
		s.cond.Wait()
	}
	return append([]string(nil), s.lines...)
}

func (s *mockUnixServer) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

func TestSuppressionWithDumbTermAndNoTTYStillReportsToHerdrAndHerdrCore(t *testing.T) {
	for _, mode := range []string{"dumb", "notty"} {
		t.Run(mode, func(t *testing.T) {
			herdrSrv := startMockUnixServer(t)
			hcSrv := startMockUnixServer(t)

			var tty syncBuffer
			env := map[string]string{
				"TERM":               "xterm-256color",
				"OSC7577_TOKEN":      "tok-xyz",
				"HERDR_PANE_ID":      "w1:p2",
				"HERDR_SOCKET_PATH":  herdrSrv.path,
				"HC_TERMINAL_SOCKET": hcSrv.path,
				"HC_TERMINAL_ID":     "term-77",
			}
			opts := Options{
				Getenv: func(k string) string { return env[k] },
				PID:    555,
			}
			if mode == "dumb" {
				env["TERM"] = "dumb"
				opts.TTY = &tty
			} else {
				opts.NoTTY = true
			}

			r := New(opts)
			r.ConfigureResume("/work", func(topicID string) []string {
				return []string{"/bin/morph", "chat", "--topic", topicID}
			})
			r.SetTopic("topic_alpha")
			r.Report(Status{State: StateWorking, Msg: "Thinking..."})
			// Fine-grained message update inside working must NOT spam sockets.
			r.Report(Status{State: StateWorking, Msg: "bash", Progress: Progress(50)})
			r.Report(Status{State: StateBlocked, Kind: KindPermission, Msg: "approve bash"})
			r.SetTopic("topic_beta")
			r.Report(Status{State: StateIdle})
			r.ClearResume()
			if err := r.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			if tty.String() != "" {
				t.Fatalf("expected zero raw OSC bytes when mode=%s, got %q", mode, tty.String())
			}

			// Wait for the server to accept and read all 5 queued connections before closing listeners.
			herdrLines := herdrSrv.waitLines(t, 5, 2*time.Second)
			hcLines := hcSrv.waitLines(t, 5, 2*time.Second)
			_ = herdrSrv.ln.Close()
			_ = hcSrv.ln.Close()
			herdrSrv.wg.Wait()
			hcSrv.wg.Wait()

			// Expected Classic Herdr RPCs:
			// 1. working + topic_alpha
			// 2. blocked + topic_alpha
			// 3. blocked + topic_beta
			// 4. idle + topic_beta
			// 5. pane.release_agent
			if len(herdrLines) != 5 {
				t.Fatalf("herdr RPC count = %d, lines = %v, want 5", len(herdrLines), herdrLines)
			}
			var firstHerdr struct {
				ID     string                 `json:"id"`
				Method string                 `json:"method"`
				Params herdrReportAgentParams `json:"params"`
			}
			if err := json.Unmarshal([]byte(herdrLines[0]), &firstHerdr); err != nil {
				t.Fatalf("unmarshal herdr[0]: %v", err)
			}
			if firstHerdr.Method != "pane.report_agent" ||
				firstHerdr.Params.PaneID != "w1:p2" ||
				firstHerdr.Params.Source != "morph" ||
				firstHerdr.Params.Agent != "morph" ||
				firstHerdr.Params.State != "working" ||
				firstHerdr.Params.SessionKind != "morph-topic" ||
				firstHerdr.Params.SessionValue != "topic_alpha" {
				t.Fatalf("unexpected herdr[0]: %+v", firstHerdr)
			}

			var lastHerdr struct {
				Method string                  `json:"method"`
				Params herdrReleaseAgentParams `json:"params"`
			}
			if err := json.Unmarshal([]byte(herdrLines[4]), &lastHerdr); err != nil {
				t.Fatalf("unmarshal herdr[4]: %v", err)
			}
			if lastHerdr.Method != "pane.release_agent" || lastHerdr.Params.PaneID != "w1:p2" || lastHerdr.Params.Source != "morph" {
				t.Fatalf("unexpected herdr release: %+v", lastHerdr)
			}

			// Expected Herdr Core terminal.label RPCs:
			// 1. topic_alpha, working
			// 2. topic_alpha, blocked
			// 3. topic_beta, blocked
			// 4. topic_beta, idle
			// 5. "", idle (on Close)
			if len(hcLines) != 5 {
				t.Fatalf("herdr-core RPC count = %d, lines = %v, want 5", len(hcLines), hcLines)
			}
			var firstHC struct {
				ID      string                `json:"id"`
				JSONRPC string                `json:"jsonrpc"`
				Method  string                `json:"method"`
				Params  hcTerminalLabelParams `json:"params"`
			}
			if err := json.Unmarshal([]byte(hcLines[0]), &firstHC); err != nil {
				t.Fatalf("unmarshal hc[0]: %v", err)
			}
			if firstHC.JSONRPC != "2.0" ||
				!strings.HasPrefix(firstHC.ID, "morph:555:") ||
				firstHC.Method != "terminal.label" ||
				firstHC.Params.Terminal != "term-77" ||
				firstHC.Params.Labels["morph.topic"] != "topic_alpha" ||
				firstHC.Params.Labels["morph.status"] != "working" {
				t.Fatalf("unexpected hc[0]: %+v", firstHC)
			}

			var lastHC struct {
				Method string                `json:"method"`
				Params hcTerminalLabelParams `json:"params"`
			}
			if err := json.Unmarshal([]byte(hcLines[4]), &lastHC); err != nil {
				t.Fatalf("unmarshal hc[4]: %v", err)
			}
			if lastHC.Method != "terminal.label" ||
				lastHC.Params.Labels["morph.topic"] != "" ||
				lastHC.Params.Labels["morph.status"] != "idle" {
				t.Fatalf("unexpected hc exit label: %+v", lastHC)
			}
		})
	}
}

func TestResolveHerdrSocketPathsAndCLIFallback(t *testing.T) {
	paths := resolveHerdrSocketPathsForOS("linux", func(k string) string {
		switch k {
		case "XDG_CONFIG_HOME":
			return "/xdg/cfg"
		case "HERDR_SESSION":
			return "dev"
		default:
			return ""
		}
	}, "/home/ignored")
	wantPaths := []string{
		filepath.Join("/xdg/cfg", "herdr", "sessions", "dev", "herdr.sock"),
		filepath.Join("/xdg/cfg", "herdr", "herdr.sock"),
	}
	if strings.Join(paths, "|") != strings.Join(wantPaths, "|") {
		t.Fatalf("ResolveHerdrSocketPaths() = %v, want %v", paths, wantPaths)
	}

	// Verify fallback from missing session socket to $HERDR_BIN_PATH CLI when sockets are unavailable.
	var mu sync.Mutex
	var calls [][]string
	dir, err := os.MkdirTemp("", "ft367-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	r := New(Options{
		NoTTY: true,
		Getenv: func(k string) string {
			switch k {
			case "HERDR_PANE_ID":
				return "p9"
			case "HERDR_SOCKET":
				return filepath.Join(dir, "missing.sock")
			case "HERDR_BIN_PATH":
				return "/opt/herdr/bin/herdr"
			default:
				return ""
			}
		},
		RunCommand: func(_ context.Context, bin string, args ...string) error {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, append([]string{bin}, args...))
			return nil
		},
	})
	r.Report(Status{State: StateWorking})
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("CLI fallback calls = %v, want 2", calls)
	}
	wantReport := "/opt/herdr/bin/herdr pane report-agent p9 --source morph --agent morph --state working"
	if strings.Join(calls[0], " ") != wantReport {
		t.Fatalf("CLI report = %q, want %q", strings.Join(calls[0], " "), wantReport)
	}
	wantRelease := "/opt/herdr/bin/herdr pane release-agent p9 --source morph --agent morph"
	if strings.Join(calls[1], " ") != wantRelease {
		t.Fatalf("CLI release = %q, want %q", strings.Join(calls[1], " "), wantRelease)
	}

	// Verify fallback from missing session socket to <config>/herdr/herdr.sock when listening.
	cfgDir := shortUnixSocketTempDir(t, filepath.Join("herdr", "herdr.sock"))
	herdrDir := filepath.Join(cfgDir, "herdr")
	if err := os.MkdirAll(herdrDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	rootSock := filepath.Join(herdrDir, "herdr.sock")
	ln, err := net.Listen("unix", rootSock)
	if err != nil {
		t.Fatalf("Listen root herdr.sock: %v", err)
	}
	received := make(chan string, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			sc := bufio.NewScanner(c)
			for sc.Scan() {
				received <- sc.Text()
			}
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })

	rFallback := New(Options{
		NoTTY: true,
		Getenv: func(k string) string {
			switch k {
			case "HERDR_PANE_ID":
				return "p10"
			case "XDG_CONFIG_HOME":
				return cfgDir
			case "HERDR_SESSION":
				return "nonexistent-session"
			default:
				return ""
			}
		},
	})
	rFallback.Report(Status{State: StateIdle})
	_ = rFallback.Close()

	select {
	case line := <-received:
		if !strings.Contains(line, `"pane.report_agent"`) || !strings.Contains(line, `"p10"`) {
			t.Fatalf("unexpected fallback socket payload: %s", line)
		}
	case <-time.After(time.Second):
		t.Fatal("expected fallback herdr.sock to receive pane.report_agent")
	}

	winPaths := resolveHerdrSocketPathsForOS("windows", func(k string) string {
		switch k {
		case "APPDATA":
			return `C:\Users\morph\AppData\Roaming`
		case "HERDR_SESSION":
			return "work"
		default:
			return ""
		}
	}, "")
	if len(winPaths) < 2 || winPaths[0] != `\\.\pipe\herdr-work` || winPaths[1] != `\\.\pipe\herdr` {
		t.Fatalf("windows ResolveHerdrSocketPaths = %v, want named pipes first", winPaths)
	}
}

func TestReporterConcurrentSerializationAndDedupe(t *testing.T) {
	var tty syncBuffer
	r := New(Options{
		Getenv: func(k string) string {
			switch k {
			case "TERM":
				return "xterm-256color"
			case "OSC7577_TOKEN":
				return "tok-race"
			default:
				return ""
			}
		},
		Now: func() time.Time { return time.Unix(1700000200, 0) },
		PID: 777,
		TTY: &tty,
	})
	r.ConfigureResume("/work", func(topicID string) []string {
		args := []string{"/bin/morph", "chat"}
		if topicID != "" {
			args = append(args, "--topic", topicID)
		}
		return args
	})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				r.SetTopic("t_same")
				r.Report(Status{State: StateWorking, Msg: "Thinking..."})
			}
		}()
	}
	wg.Wait()
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	out := tty.String()
	if strings.Count(out, "\x1b]7577;") != 1 {
		t.Fatalf("concurrent identical SetTopic emitted %d OSC 7577 sequences in %q, want 1", strings.Count(out, "\x1b]7577;"), out)
	}
	if strings.Count(out, "\x1b]7501;state=working:") != 1 {
		t.Fatalf("concurrent identical Report emitted %d working sequences in %q, want 1", strings.Count(out, "\x1b]7501;state=working:"), out)
	}
}

type stalledTTYWriter struct {
	unblock chan struct{}
	mu      sync.Mutex
	buf     strings.Builder
}

func (w *stalledTTYWriter) Write(p []byte) (int, error) {
	<-w.unblock
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *stalledTTYWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestReporterNonBlockingWhenTTYAndSocketsStall(t *testing.T) {
	stalledTTY := &stalledTTYWriter{unblock: make(chan struct{})}
	unblockDial := make(chan struct{})
	defer close(unblockDial)

	r := New(Options{
		Getenv: func(k string) string {
			switch k {
			case "TERM":
				return "xterm-256color"
			case "OSC7577_TOKEN":
				return "tok-stall"
			case "HERDR_PANE_ID":
				return "w1:p1"
			case "HERDR_SOCKET_PATH":
				return `\\.\pipe\stalled-herdr`
			default:
				return ""
			}
		},
		PID: 999,
		TTY: stalledTTY,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			// Simulate a synchronous pipe open ignoring ctx until unblockDial closes.
			<-unblockDial
			return nil, ctx.Err()
		},
	})
	r.ConfigureResume("/work", func(topicID string) []string {
		return []string{"/bin/morph", "chat", "--topic", topicID}
	})

	start := time.Now()
	r.Report(Status{State: StateWorking, Msg: "step 1"})
	for i := 0; i < 80; i++ {
		r.SetTopic("topic_stalled")
		r.Report(Status{State: StateWorking, Progress: Progress(i % 100), Msg: "step"})
	}
	r.ClearResume()
	callElapsed := time.Since(start)
	if callElapsed > 100*time.Millisecond {
		t.Fatalf("Report/SetTopic/ClearResume blocked for %s on stalled TTY/socket, want <= 100ms", callElapsed)
	}

	closeStart := time.Now()
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if closeElapsed := time.Since(closeStart); closeElapsed > 350*time.Millisecond {
		t.Fatalf("Close() blocked for %s on stalled TTY/socket, want <= 350ms", closeElapsed)
	}

	// Unblock the stalled TTY and verify worker drains cleanly without panic.
	close(stalledTTY.unblock)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = r.Flush(ctx)
	if !strings.HasSuffix(stalledTTY.String(), "\x1b]7501;state=clear\x1b\\") {
		t.Fatalf("expected drained stalled TTY to end with state=clear, got %q", stalledTTY.String())
	}
}
