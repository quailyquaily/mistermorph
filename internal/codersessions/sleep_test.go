package codersessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/proctrack"
)

type mapConfigReader map[string]any

func (m mapConfigReader) Get(k string) any { return m[k] }

func TestParseAndNormalizeIdleSleepTimeout(t *testing.T) {
	valid := []struct {
		raw      string
		wantDur  time.Duration
		wantNorm string
	}{
		{"30m", 30 * time.Minute, "30m"},
		{" 15m ", 15 * time.Minute, "15m"},
		{"1h30m", 90 * time.Minute, "1h30m"},
		{"0", 0, "0"},
		{"0s", 0, "0s"},
		{"0m", 0, "0m"},
		{"off", 0, "off"},
		{"OFF", 0, "off"},
		{" Off ", 0, "off"},
	}
	for _, tc := range valid {
		d, err := ParseIdleSleepTimeout(tc.raw)
		if err != nil || d != tc.wantDur {
			t.Fatalf("ParseIdleSleepTimeout(%q) = %v, %v; want %v, nil", tc.raw, d, err, tc.wantDur)
		}
		norm, err := NormalizeIdleSleepTimeout(tc.raw)
		if err != nil || norm != tc.wantNorm {
			t.Fatalf("NormalizeIdleSleepTimeout(%q) = %q, %v; want %q, nil", tc.raw, norm, err, tc.wantNorm)
		}
	}

	for _, bad := range []string{"", "   ", "-1s", "-30m", "soon", "on", "never"} {
		if _, err := ParseIdleSleepTimeout(bad); err == nil {
			t.Fatalf("ParseIdleSleepTimeout(%q) error = nil, want error", bad)
		}
		if _, err := NormalizeIdleSleepTimeout(bad); err == nil {
			t.Fatalf("NormalizeIdleSleepTimeout(%q) error = nil, want error", bad)
		}
	}

	if got := IdleSleepTimeoutFromReader(nil); got != DefaultIdleSleepTimeout {
		t.Fatalf("IdleSleepTimeoutFromReader(nil) = %v, want %v", got, DefaultIdleSleepTimeout)
	}
	if got := IdleSleepTimeoutFromReader(mapConfigReader{}); got != DefaultIdleSleepTimeout {
		t.Fatalf("IdleSleepTimeoutFromReader(empty) = %v, want %v", got, DefaultIdleSleepTimeout)
	}
	for _, offVal := range []any{"0", "0s", "off", "OFF", 0, int64(0), time.Duration(0), false} {
		got := IdleSleepTimeoutFromReader(mapConfigReader{IdleSleepTimeoutConfigKey: offVal})
		if got != 0 {
			t.Fatalf("IdleSleepTimeoutFromReader(%#v) = %v, want 0", offVal, got)
		}
	}
	if got := IdleSleepTimeoutFromReader(mapConfigReader{IdleSleepTimeoutConfigKey: "12m"}); got != 12*time.Minute {
		t.Fatalf("IdleSleepTimeoutFromReader(12m) = %v, want 12m", got)
	}
}

func TestSweepIdleMaxFourLongestIdleAndPreservesState(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()

	base := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	now := base
	var clockMu sync.Mutex
	setNow := func(ts time.Time) {
		clockMu.Lock()
		now = ts
		clockMu.Unlock()
	}
	sessions.clock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	// Empty descendant snapshot so only idle ordering and state preservation are tested here.
	sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
	sessions.SetIdleSleepTimeout(30 * time.Minute)

	// Start 6 warm codex sessions with staggered lastUsedAt:
	// scope-0 used at base+0m, scope-1 at base+1m, ..., scope-5 at base+5m.
	pids := make([]int, 6)
	ids := make([]string, 6)
	for i := 0; i < 6; i++ {
		setNow(base.Add(time.Duration(i) * time.Minute))
		req := fakeRequest(t, "codex", "ok")
		idx := i
		req.Process = func(pid int) { pids[idx] = pid }
		out, err := sessions.Run(context.Background(), fmt.Sprintf("scope-%d", i), req)
		if err != nil || out != "done" {
			t.Fatalf("scope-%d Run: out=%q err=%v", i, out, err)
		}
		ids[i] = sessions.SessionID(fmt.Sprintf("scope-%d", i), "codex")
		if ids[i] == "" {
			t.Fatalf("scope-%d empty session id", i)
		}
	}

	// At base+25m, none has been idle >= 30m yet.
	if slept := sessions.SweepIdle(base.Add(25 * time.Minute)); slept != 0 {
		t.Fatalf("SweepIdle before timeout = %d, want 0", slept)
	}

	// At base+40m, all 6 are idle >= 30m (idle 40m..35m). Sweep must cap at 4 longest-idle (0..3).
	if slept := sessions.SweepIdle(base.Add(40 * time.Minute)); slept != maxSleepPerSweep {
		t.Fatalf("first SweepIdle = %d, want %d", slept, maxSleepPerSweep)
	}

	for i := 0; i < 6; i++ {
		scope := fmt.Sprintf("scope-%d", i)
		s := testSession(t, &sessions, scope, "codex")
		sessions.mu.Lock()
		hasRPC := s.rpc != nil
		sleeping := s.sleeping
		busy := s.busy
		savedID := s.id
		savedModel := s.model
		savedTokens := s.tokenTotal
		savedProtoUsage := s.protocolUsage
		savedCWD := s.cwd
		savedCWDInfo := s.cwdInfo
		savedCmd := s.command
		savedEnvLen := len(s.env)
		savedBypass := s.bypass
		sessions.mu.Unlock()

		if i < 4 {
			if hasRPC || !sleeping || busy {
				t.Fatalf("%s expected sleeping (hasRPC=%v sleeping=%v busy=%v)", scope, hasRPC, sleeping, busy)
			}
			if savedID != ids[i] || sessions.SessionID(scope, "codex") != ids[i] {
				t.Fatalf("%s session ID lost on sleep: got %q / %q, want %q", scope, savedID, sessions.SessionID(scope, "codex"), ids[i])
			}
			if savedModel == "" || savedTokens <= 0 || !savedProtoUsage || savedCWD == "" || savedCWDInfo == nil || savedCmd == "" || savedEnvLen == 0 || !savedBypass {
				t.Fatalf("%s lost metadata on sleep: model=%q tokens=%d proto=%v cwd=%q cmd=%q env=%d bypass=%v",
					scope, savedModel, savedTokens, savedProtoUsage, savedCWD, savedCmd, savedEnvLen, savedBypass)
			}
		} else {
			if !hasRPC || sleeping || busy {
				t.Fatalf("%s expected still warm after cap-4 sweep (hasRPC=%v sleeping=%v busy=%v)", scope, hasRPC, sleeping, busy)
			}
		}
	}

	// Second sweep at base+40m sleeps the remaining 2 warm sessions (4..5).
	if slept := sessions.SweepIdle(base.Add(40 * time.Minute)); slept != 2 {
		t.Fatalf("second SweepIdle = %d, want 2", slept)
	}
	for i := 4; i < 6; i++ {
		s := testSession(t, &sessions, fmt.Sprintf("scope-%d", i), "codex")
		sessions.mu.Lock()
		hasRPC, sleeping := s.rpc != nil, s.sleeping
		sessions.mu.Unlock()
		if hasRPC || !sleeping {
			t.Fatalf("scope-%d expected sleeping after second sweep (hasRPC=%v sleeping=%v)", i, hasRPC, sleeping)
		}
	}

	// Third sweep finds all already sleeping -> 0.
	if slept := sessions.SweepIdle(base.Add(41 * time.Minute)); slept != 0 {
		t.Fatalf("third SweepIdle = %d, want 0", slept)
	}
}

func TestSweepIdleSkipsBusyApprovalNonResumableAndCleansEnded(t *testing.T) {
	base := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)

	t.Run("busy turn and pending ask approval block sleep", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		sessions.clock = func() time.Time { return base }
		sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
		sessions.SetIdleSleepTimeout(30 * time.Minute)

		// 1) Busy in streaming/wait turn.
		waitStarted := make(chan struct{})
		waitReq := fakeRequest(t, "codex", "wait")
		var waitOnce sync.Once
		waitReq.Process = func(int) { waitOnce.Do(func() { close(waitStarted) }) }
		waitCtx, waitCancel := context.WithCancel(context.Background())
		defer waitCancel()
		waitDone := make(chan error, 1)
		go func() {
			_, err := sessions.Run(waitCtx, "busy-turn", waitReq)
			waitDone <- err
		}()
		<-waitStarted

		// 2) Blocked inside ask() waiting for user approval.
		askEntered := make(chan struct{})
		askRelease := make(chan struct{})
		askReq := fakeRequest(t, "claude", "approve")
		askReq.BypassApprovals = false
		askReq.CanAsk = true
		askReq.Ask = func(ctx context.Context, _ Question) (Answer, error) {
			close(askEntered)
			select {
			case <-askRelease:
				return Answer{Option: 0}, nil
			case <-ctx.Done():
				return Answer{}, ctx.Err()
			}
		}
		askDone := make(chan error, 1)
		go func() {
			_, err := sessions.Run(context.Background(), "busy-ask", askReq)
			askDone <- err
		}()
		<-askEntered

		// Advance sweep time by 2 hours: neither busy session may sleep.
		if slept := sessions.SweepIdle(base.Add(2 * time.Hour)); slept != 0 {
			t.Fatalf("SweepIdle while busy/asking = %d, want 0", slept)
		}
		for _, pair := range [][2]string{{"busy-turn", "codex"}, {"busy-ask", "claude"}} {
			s := testSession(t, &sessions, pair[0], pair[1])
			sessions.mu.Lock()
			hasRPC, sleeping := s.rpc != nil, s.sleeping
			sessions.mu.Unlock()
			if !hasRPC || sleeping {
				t.Fatalf("%s unexpectedly slept (hasRPC=%v sleeping=%v)", pair[0], hasRPC, sleeping)
			}
		}

		close(askRelease)
		if err := <-askDone; err != nil {
			t.Fatalf("ask turn failed: %v", err)
		}
		waitCancel()
		<-waitDone
	})

	t.Run("non-resumable backends and ACP sessions without reopen capability are skipped", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("uses cat helper binary")
		}
		var sessions Sessions
		defer sessions.Close()
		sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
		sessions.SetIdleSleepTimeout(30 * time.Minute)

		makeLiveRPC := func() *rpc {
			r, err := startProcess(Request{Command: "cat", CWD: t.TempDir()}, false)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}

		cwd := t.TempDir()
		sessions.mu.Lock()
		sessions.items = map[key]*session{
			// Empty ID: never resumable on any backend.
			{"no-id-codex", "codex", ""}: {rpc: makeLiveRPC(), cwd: cwd, id: "", lastUsedAt: base},
			{"no-id-grok", "grok", ""}:   {rpc: makeLiveRPC(), cwd: cwd, id: "", acpCanReopen: true, lastUsedAt: base},
			// Claude and headless Agy gate on resumable=true.
			{"unresumable-claude", "claude", ""}: {rpc: makeLiveRPC(), cwd: cwd, id: "c1", resumable: false, lastUsedAt: base},
			{"unresumable-agy", "agy", ""}:       {rpc: makeLiveRPC(), cwd: cwd, id: "a1", resumable: false, lastUsedAt: base},
			// ACP backends (Grok, Agy ACP) gate on acpCanReopen (session/resume or session/load).
			{"unresumable-grok", "grok", ""}:   {rpc: makeLiveRPC(), cwd: cwd, id: "gk0", acpCanReopen: false, lastUsedAt: base},
			{"unresumable-agy-acp", "agy", ""}: {rpc: makeLiveRPC(), cwd: cwd, id: "acp0", useAgyACP: true, acpCanReopen: false, lastUsedAt: base},
			{"resumable-codex", "codex", ""}:   {rpc: makeLiveRPC(), cwd: cwd, id: "cx1", resumable: false, lastUsedAt: base},
			{"resumable-grok", "grok", ""}:     {rpc: makeLiveRPC(), cwd: cwd, id: "gk1", acpCanReopen: true, lastUsedAt: base},
			{"resumable-agy-acp", "agy", ""}:   {rpc: makeLiveRPC(), cwd: cwd, id: "acp1", useAgyACP: true, acpCanReopen: true, lastUsedAt: base},
		}
		sessions.mu.Unlock()

		slept := sessions.SweepIdle(base.Add(45 * time.Minute))
		if slept != 3 {
			t.Fatalf("SweepIdle = %d, want 3 (codex, grok with cap, agy-acp with cap)", slept)
		}

		for _, scope := range []string{"no-id-codex", "no-id-grok", "unresumable-claude", "unresumable-agy", "unresumable-grok", "unresumable-agy-acp"} {
			sessions.mu.Lock()
			var found *session
			for k, s := range sessions.items {
				if k.scope == scope {
					found = s
				}
			}
			hasRPC, sleeping := found.rpc != nil, found.sleeping
			sessions.mu.Unlock()
			if !hasRPC || sleeping {
				t.Fatalf("%s should NOT have slept (hasRPC=%v sleeping=%v)", scope, hasRPC, sleeping)
			}
		}
		for _, scope := range []string{"resumable-codex", "resumable-grok", "resumable-agy-acp"} {
			sessions.mu.Lock()
			var found *session
			for k, s := range sessions.items {
				if k.scope == scope {
					found = s
				}
			}
			hasRPC, sleeping := found.rpc != nil, found.sleeping
			sessions.mu.Unlock()
			if hasRPC || !sleeping {
				t.Fatalf("%s SHOULD have slept (hasRPC=%v sleeping=%v)", scope, hasRPC, sleeping)
			}
		}
	})

	t.Run("ended rpc while not busy is cleaned up with sleeping=(id!=\"\")", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("uses true helper binary")
		}
		var sessions Sessions
		defer sessions.Close()
		sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
		sessions.SetIdleSleepTimeout(30 * time.Minute)

		makeEndedRPC := func() *rpc {
			r, err := startProcess(Request{Command: "true", CWD: t.TempDir()}, false)
			if err != nil {
				t.Fatal(err)
			}
			<-r.waited
			<-r.done
			return r
		}

		rWithID := makeEndedRPC()
		rNoID := makeEndedRPC()
		sessions.mu.Lock()
		sessions.items = map[key]*session{
			{"ended-with-id", "codex", ""}: {rpc: rWithID, id: "dead-1", lastUsedAt: base},
			{"ended-no-id", "codex", ""}:   {rpc: rNoID, id: "", lastUsedAt: base},
		}
		sessions.mu.Unlock()

		// Even before timeout (base+1m), ended !busy RPCs are cleaned up and do not count as live sleeps.
		if slept := sessions.SweepIdle(base.Add(time.Minute)); slept != 0 {
			t.Fatalf("SweepIdle on already-ended rpcs = %d, want 0", slept)
		}
		sWithID := testSession(t, &sessions, "ended-with-id", "codex")
		sNoID := testSession(t, &sessions, "ended-no-id", "codex")
		sessions.mu.Lock()
		defer sessions.mu.Unlock()
		if sWithID.rpc != nil || !sWithID.sleeping {
			t.Fatalf("ended-with-id: rpc=%v sleeping=%v, want nil and true", sWithID.rpc, sWithID.sleeping)
		}
		if sNoID.rpc != nil || sNoID.sleeping {
			t.Fatalf("ended-no-id: rpc=%v sleeping=%v, want nil and false", sNoID.rpc, sNoID.sleeping)
		}
	})
}

func TestSweepIdleChildProcessFilteringAndCooldown(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()

	base := time.Date(2026, 12, 27, 2, 0, 0, 0, time.UTC)
	sessions.clock = func() time.Time { return base }
	sessions.SetIdleSleepTimeout(30 * time.Minute)

	var serverPID int
	req := fakeRequest(t, "codex", "ok")
	req.Process = func(pid int) { serverPID = pid }
	if out, err := sessions.Run(context.Background(), "child-check", req); err != nil || out != "done" {
		t.Fatalf("Run: out=%q err=%v", out, err)
	}
	if serverPID <= 0 {
		t.Fatalf("serverPID = %d", serverPID)
	}

	var snapMu sync.Mutex
	var currentProcs []proctrack.Proc
	setProcs := func(procs []proctrack.Proc) {
		snapMu.Lock()
		currentProcs = procs
		snapMu.Unlock()
	}
	sessions.procSnapshot = func() ([]proctrack.Proc, error) {
		snapMu.Lock()
		defer snapMu.Unlock()
		return slices.Clone(currentProcs), nil
	}

	// 1) Active non-helper descendant started 45s after server start -> skip sleep + 10m cooldown!
	setProcs([]proctrack.Proc{
		{PID: serverPID, PPID: 1, Start: base, Name: "codex"},
		// Startup shell within 30s (base+5s), spawning active pytest at base+45s.
		{PID: serverPID + 10, PPID: serverPID, Start: base.Add(5 * time.Second), Name: "bash", Args: []string{"bash"}},
		{PID: serverPID + 11, PPID: serverPID + 10, Start: base.Add(45 * time.Second), Name: "pytest", Args: []string{"pytest", "-q"}},
	})

	t1 := base.Add(35 * time.Minute)
	if slept := sessions.SweepIdle(t1); slept != 0 {
		t.Fatalf("SweepIdle with active child = %d, want 0", slept)
	}
	s := testSession(t, &sessions, "child-check", "codex")
	sessions.mu.Lock()
	wantCooldown := t1.Add(10 * time.Minute)
	gotCooldown := s.sleepBusyUntil
	hasRPC := s.rpc != nil
	sessions.mu.Unlock()
	if !hasRPC || !gotCooldown.Equal(wantCooldown) {
		t.Fatalf("hasRPC=%v sleepBusyUntil=%v, want true and %v", hasRPC, gotCooldown, wantCooldown)
	}

	// 2) Even if the active child exits immediately, cooldown prevents sleeping before t1+10m.
	setProcs([]proctrack.Proc{
		{PID: serverPID, PPID: 1, Start: base, Name: "codex"},
	})
	if slept := sessions.SweepIdle(t1.Add(5 * time.Minute)); slept != 0 {
		t.Fatalf("SweepIdle during 10m cooldown = %d, want 0", slept)
	}

	// 3) Shell -c command mentioning "mcp" in script text is NOT treated as an MCP helper.
	setProcs([]proctrack.Proc{
		{PID: serverPID, PPID: 1, Start: base, Name: "codex"},
		{PID: serverPID + 20, PPID: serverPID, Start: base.Add(2 * time.Minute), Name: "bash", Args: []string{"bash", "-c", "go test ./internal/mcp/..."}},
	})
	t2 := t1.Add(10 * time.Minute)
	if slept := sessions.SweepIdle(t2); slept != 0 {
		t.Fatalf("SweepIdle with bash -c mentioning mcp = %d, want 0", slept)
	}

	// 4) Regression cases:
	//    a) Descendants with empty/nil Args (unreadable /proc/<pid>/cmdline) MUST NOT panic and MUST block sleep.
	//    b) Ordinary background task started within 30s of server start MUST block sleep.
	//    c) User work process spawned beneath an MCP server MUST block sleep.
	//    d) pytest / python -m pytest with "mcp" or "mcp-server" in test path arguments MUST block sleep.
	//    e) Process snapshot failure MUST conservatively skip sleeping with cooldown.
	tCursor := t2
	blockingCases := []struct {
		name    string
		procs   []proctrack.Proc
		snapErr error
	}{
		{
			name: "empty Args on python and bash descendants",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex"},
				{PID: serverPID + 30, PPID: serverPID, Start: base.Add(2 * time.Minute), Name: "python3", Args: nil},
				{PID: serverPID + 31, PPID: serverPID, Start: base.Add(2 * time.Minute), Name: "bash", Args: []string{}},
			},
		},
		{
			name: "empty Args even with helper-like comm Name",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex"},
				{PID: serverPID + 32, PPID: serverPID, Start: base.Add(2 * time.Minute), Name: "mcp-server", Args: nil},
			},
		},
		{
			name: "ordinary user task started within 30s of server start",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex"}},
				{PID: serverPID + 33, PPID: serverPID, Start: base.Add(3 * time.Second), Name: "python3", Args: []string{"python3", "-m", "http.server", "8080"}},
			},
		},
		{
			name: "user work process spawned under an MCP server subtree",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex"}},
				{PID: serverPID + 34, PPID: serverPID, Start: base.Add(1 * time.Minute), Name: "node", Args: []string{"node", "/opt/mcp-server-shell/index.js"}},
				{PID: serverPID + 35, PPID: serverPID + 34, Start: base.Add(5 * time.Minute), Name: "sleep", Args: []string{"sleep", "600"}},
			},
		},
		{
			name: "pytest with mcp path argument",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex"}},
				{PID: serverPID + 36, PPID: serverPID, Start: base.Add(2 * time.Minute), Name: "pytest", Args: []string{"pytest", "tests/test_mcp_server.py"}},
			},
		},
		{
			name: "python -m pytest with mcp-server path argument",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex"}},
				{PID: serverPID + 37, PPID: serverPID, Start: base.Add(2 * time.Minute), Name: "python3", Args: []string{"python3", "-m", "pytest", "tests/mcp-server/index.py"}},
			},
		},
		{
			name:    "process snapshot error skips sleep with cooldown",
			snapErr: errors.New("procfs transiently unavailable"),
		},
	}
	for _, bc := range blockingCases {
		tCursor = tCursor.Add(10 * time.Minute)
		snapErr := bc.snapErr
		procs := bc.procs
		sessions.procSnapshot = func() ([]proctrack.Proc, error) {
			if snapErr != nil {
				return nil, snapErr
			}
			return slices.Clone(procs), nil
		}
		if slept := sessions.SweepIdle(tCursor); slept != 0 {
			t.Fatalf("%s: SweepIdle = %d, want 0", bc.name, slept)
		}
		sessions.mu.Lock()
		stillAlive := s.rpc != nil && !s.sleeping && s.sleepBusyUntil.Equal(tCursor.Add(10*time.Minute))
		sessions.mu.Unlock()
		if !stillAlive {
			t.Fatalf("%s: session slept or missed 10m cooldown", bc.name)
		}
	}
	sessions.procSnapshot = func() ([]proctrack.Proc, error) {
		snapMu.Lock()
		defer snapMu.Unlock()
		return slices.Clone(currentProcs), nil
	}

	// 5) Once cooldown expires, known helpers (mcp, mcp-server, language-server + tsserver child,
	// lsp, fsmonitor, gitstatusd) AND internal coder startup helpers started within 30s DO NOT block sleep.
	setProcs([]proctrack.Proc{
		{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex"}},
		{PID: serverPID + 101, PPID: serverPID, Start: base.Add(10 * time.Second), Name: "startup-helper", Args: []string{"startup-helper"}},
		{PID: serverPID + 102, PPID: serverPID, Start: base.Add(2 * time.Minute), Name: "mcp", Args: []string{"mcp", "serve"}},
		{PID: serverPID + 103, PPID: serverPID, Start: base.Add(2 * time.Minute), Name: "node", Args: []string{"node", "/opt/mcp-server-sqlite/index.js"}},
		{PID: serverPID + 104, PPID: serverPID, Start: base.Add(3 * time.Minute), Name: "typescript-language-server", Args: []string{"typescript-language-server", "--stdio"}},
		{PID: serverPID + 105, PPID: serverPID + 104, Start: base.Add(4 * time.Minute), Name: "node", Args: []string{"node", "/node_modules/typescript/lib/tsserver.js"}},
		{PID: serverPID + 106, PPID: serverPID, Start: base.Add(3 * time.Minute), Name: "rust-lsp", Args: []string{"rust-lsp"}},
		{PID: serverPID + 107, PPID: serverPID, Start: base.Add(3 * time.Minute), Name: "git", Args: []string{"git", "fsmonitor--daemon", "run"}},
		{PID: serverPID + 108, PPID: serverPID, Start: base.Add(3 * time.Minute), Name: "gitstatusd-linux-x86_64", Args: []string{"gitstatusd-linux-x86_64"}},
	})
	t3 := tCursor.Add(10 * time.Minute)
	if slept := sessions.SweepIdle(t3); slept != 1 {
		t.Fatalf("SweepIdle with only known/startup helpers = %d, want 1", slept)
	}
	sessions.mu.Lock()
	sleptOK := s.rpc == nil && s.sleeping
	sessions.mu.Unlock()
	if !sleptOK {
		t.Fatalf("expected session to sleep when only helpers remain")
	}
}

func TestWakeResumesAllBackendsAndSingleflightConcurrentWake(t *testing.T) {
	for _, backend := range []string{"codex", "claude", "agy", "grok"} {
		t.Run(backend, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()

			base := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
			var clockMu sync.Mutex
			now := base
			setNow := func(ts time.Time) {
				clockMu.Lock()
				now = ts
				clockMu.Unlock()
			}
			sessions.clock = func() time.Time {
				clockMu.Lock()
				defer clockMu.Unlock()
				return now
			}
			sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
			sessions.SetIdleSleepTimeout(30 * time.Minute)

			claudeLog := filepath.Join(t.TempDir(), "claude-starts.jsonl")
			agyLog := filepath.Join(t.TempDir(), "agy-starts.jsonl")

			var pidMu sync.Mutex
			var seenPIDs []int
			req := fakeRequest(t, backend, "ok")
			req.Env = append(slices.Clone(req.Env),
				"MM_CLAUDE_LOG="+claudeLog,
				"MM_AGY_LOG="+agyLog,
			)
			req.Process = func(pid int) {
				pidMu.Lock()
				seenPIDs = append(seenPIDs, pid)
				pidMu.Unlock()
			}

			// Turn 1: cold spawn.
			if out, err := sessions.Run(context.Background(), "wake-scope", req); err != nil || out != "done" {
				t.Fatalf("turn 1: out=%q err=%v", out, err)
			}
			firstID := sessions.SessionID("wake-scope", backend)
			if firstID == "" {
				t.Fatal("turn 1 produced empty session ID")
			}
			pidMu.Lock()
			firstPID := seenPIDs[0]
			pidMu.Unlock()

			// Put session to sleep after 31m idle.
			setNow(base.Add(31 * time.Minute))
			if slept := sessions.SweepIdle(base.Add(31 * time.Minute)); slept != 1 {
				t.Fatalf("SweepIdle = %d, want 1", slept)
			}
			if got := sessions.SessionID("wake-scope", backend); got != firstID {
				t.Fatalf("SessionID while sleeping = %q, want %q", got, firstID)
			}

			// Wake with 3 concurrent Run calls: all 3 must serialize and succeed, spawning
			// ONLY ONE new process that resumes firstID.
			wakeTime := base.Add(45 * time.Minute)
			setNow(wakeTime)
			const callers = 3
			startGate := make(chan struct{})
			var wg sync.WaitGroup
			errs := make([]error, callers)
			outs := make([]string, callers)
			for i := 0; i < callers; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					<-startGate
					r := req
					outs[idx], errs[idx] = sessions.Run(context.Background(), "wake-scope", r)
				}(i)
			}
			close(startGate)
			wg.Wait()

			for i := 0; i < callers; i++ {
				if errs[i] != nil || outs[i] != "done" {
					t.Fatalf("concurrent wake caller %d: out=%q err=%v", i, outs[i], errs[i])
				}
			}

			pidMu.Lock()
			pidsSnapshot := slices.Clone(seenPIDs)
			pidMu.Unlock()
			// 1 initial turn + 3 wake turns = 4 Process callbacks; pids[1..3] must all equal pids[1],
			// and pids[1] != firstPID (since firstPID was closed on sleep).
			if len(pidsSnapshot) != 1+callers {
				t.Fatalf("Process callback count = %d (%v), want %d", len(pidsSnapshot), pidsSnapshot, 1+callers)
			}
			wokenPID := pidsSnapshot[1]
			if wokenPID <= 0 || wokenPID == firstPID {
				t.Fatalf("wokenPID = %d, firstPID = %d; expected new spawned PID", wokenPID, firstPID)
			}
			for i := 2; i < len(pidsSnapshot); i++ {
				if pidsSnapshot[i] != wokenPID {
					t.Fatalf("multiple spawns during concurrent wake: pids=%v", pidsSnapshot)
				}
			}

			if got := sessions.SessionID("wake-scope", backend); got != firstID {
				t.Fatalf("SessionID after wake = %q, want %q", got, firstID)
			}
			s := testSession(t, &sessions, "wake-scope", backend)
			sessions.mu.Lock()
			stillSleeping := s.sleeping
			hasRPC := s.rpc != nil
			lastUsed := s.lastUsedAt
			sessions.mu.Unlock()
			if stillSleeping || !hasRPC || !lastUsed.Equal(wakeTime) {
				t.Fatalf("after wake: sleeping=%v hasRPC=%v lastUsed=%v (want %v)", stillSleeping, hasRPC, lastUsed, wakeTime)
			}

			if backend == "claude" {
				starts := claudeStarts(t, claudeLog)
				if len(starts) != 2 || flagValue(starts[1], "--resume") != firstID {
					t.Fatalf("claude starts = %v, want 2 launches with second --resume %s", starts, firstID)
				}
			}
			if backend == "agy" {
				starts := agyStarts(t, agyLog)
				if len(starts) != 2 || flagValue(starts[1], "--conversation") != firstID {
					t.Fatalf("agy starts = %v, want 2 launches with second --conversation %s", starts, firstID)
				}
			}
		})
	}
}

func TestMidSleepBarrierWaitsAndRespectsContext(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sleep helper binary")
	}
	var sessions Sessions
	defer sessions.Close()

	base := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	sessions.clock = func() time.Time { return base.Add(40 * time.Minute) }
	sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
	sessions.SetIdleSleepTimeout(30 * time.Minute)

	// Start a real warm codex session first so s has valid state + ID, then swap its rpc for a
	// slow-closing process (grace = 600ms) to hold SweepIdle inside toClose.close() outside m.mu.
	req := fakeRequest(t, "codex", "ok")
	var firstPID int
	req.Process = func(pid int) { firstPID = pid }
	if out, err := sessions.Run(context.Background(), "mid-sleep", req); err != nil || out != "done" {
		t.Fatalf("initial Run: out=%q err=%v", out, err)
	}
	savedID := sessions.SessionID("mid-sleep", "codex")

	slowRPC, err := startProcess(Request{Command: "sleep", CWD: req.CWD}, false, "30")
	if err != nil {
		t.Fatal(err)
	}
	slowRPC.grace = 600 * time.Millisecond

	s := testSession(t, &sessions, "mid-sleep", "codex")
	sessions.mu.Lock()
	origRPC := s.rpc
	s.rpc = slowRPC
	s.lastUsedAt = base
	sessions.mu.Unlock()
	origRPC.close()

	sweepDone := make(chan int, 1)
	go func() {
		sweepDone <- sessions.SweepIdle(base.Add(35 * time.Minute))
	}()

	// Wait until SweepIdle has set the sleepClosing barrier and released m.mu.
	deadline := time.Now().Add(3 * time.Second)
	for {
		sessions.mu.Lock()
		closing := s.sleepClosing && s.busy && s.rpc == nil && s.sleeping
		sessions.mu.Unlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for mid-sleep barrier")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 1) A Run whose context expires while mid-sleep returns DeadlineExceeded promptly.
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer shortCancel()
	if _, err := sessions.Run(shortCtx, "mid-sleep", req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("short-ctx Run during mid-sleep err = %v, want context.DeadlineExceeded", err)
	}

	// 2) A normal Run waits for the in-flight sleep close to finish, then spawns once & resumes.
	var wokenPID int
	wakeReq := req
	wakeReq.Process = func(pid int) { wokenPID = pid }
	wakeErrCh := make(chan error, 1)
	go func() {
		out, runErr := sessions.Run(context.Background(), "mid-sleep", wakeReq)
		if runErr == nil && out != "done" {
			runErr = fmt.Errorf("unexpected output %q", out)
		}
		wakeErrCh <- runErr
	}()

	if slept := <-sweepDone; slept != 1 {
		t.Fatalf("SweepIdle = %d, want 1", slept)
	}
	if err := <-wakeErrCh; err != nil {
		t.Fatalf("wake Run after mid-sleep barrier failed: %v", err)
	}
	if wokenPID <= 0 || wokenPID == firstPID || sessions.SessionID("mid-sleep", "codex") != savedID {
		t.Fatalf("wokenPID=%d (first=%d) id=%q (want %q)", wokenPID, firstPID, sessions.SessionID("mid-sleep", "codex"), savedID)
	}
}

func TestBackgroundIdleSweeperTickerAndLiveDisable(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()

	base := time.Date(2026, 12, 27, 5, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	now := base
	setNow := func(ts time.Time) {
		clockMu.Lock()
		now = ts
		clockMu.Unlock()
	}
	sessions.clock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
	sessions.sweepInterval = 15 * time.Millisecond
	sessions.SetIdleSleepTimeout(30 * time.Minute)

	req := fakeRequest(t, "codex", "ok")
	if out, err := sessions.Run(context.Background(), "ticker-scope", req); err != nil || out != "done" {
		t.Fatalf("Run: out=%q err=%v", out, err)
	}

	// Advance clock past 30m: background ticker must automatically sleep the session.
	setNow(base.Add(35 * time.Minute))
	s := testSession(t, &sessions, "ticker-scope", "codex")
	deadline := time.Now().Add(2 * time.Second)
	for {
		sessions.mu.Lock()
		asleep := s.rpc == nil && s.sleeping && !s.busy
		sessions.mu.Unlock()
		if asleep {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background ticker did not put idle session to sleep")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Live reload to 0 stops the background sweeper cleanly.
	sessions.SetIdleSleepTimeout(0)
	if got := sessions.IdleSleepTimeout(); got != 0 {
		t.Fatalf("IdleSleepTimeout() = %v, want 0", got)
	}
	sessions.mu.Lock()
	hasSweeper := sessions.sweepStop != nil
	sessions.mu.Unlock()
	if hasSweeper {
		t.Fatal("sweeper still running after SetIdleSleepTimeout(0)")
	}
}

func TestMidSleepResetWaitsAndDeletesSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sleep helper binary")
	}
	var sessions Sessions
	defer sessions.Close()

	base := time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC)
	sessions.clock = func() time.Time { return base }
	sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
	sessions.SetIdleSleepTimeout(30 * time.Minute)

	req := fakeRequest(t, "codex", "ok")
	if out, err := sessions.Run(context.Background(), "mid-sleep-reset", req); err != nil || out != "done" {
		t.Fatalf("initial Run: out=%q err=%v", out, err)
	}

	slowRPC, err := startProcess(Request{Command: "sleep", CWD: req.CWD}, false, "30")
	if err != nil {
		t.Fatal(err)
	}
	slowRPC.grace = 350 * time.Millisecond

	s := testSession(t, &sessions, "mid-sleep-reset", "codex")
	sessions.mu.Lock()
	origRPC := s.rpc
	s.rpc = slowRPC
	s.lastUsedAt = base
	sessions.mu.Unlock()
	origRPC.close()

	sweepDone := make(chan int, 1)
	go func() {
		sweepDone <- sessions.SweepIdle(base.Add(35 * time.Minute))
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		sessions.mu.Lock()
		closing := s.sleepClosing && s.busy
		sessions.mu.Unlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for mid-sleep barrier")
		}
		time.Sleep(5 * time.Millisecond)
	}

	sessions.Reset("mid-sleep-reset")
	<-sweepDone

	sessions.mu.Lock()
	leftItems := len(sessions.items)
	leftDraining := len(sessions.draining)
	sessions.mu.Unlock()
	if leftItems != 0 || leftDraining != 0 {
		t.Fatalf("after mid-sleep Reset: items=%d draining=%d, want 0 and 0", leftItems, leftDraining)
	}
	if got := sessions.SessionID("mid-sleep-reset", "codex"); got != "" {
		t.Fatalf("SessionID after Reset = %q, want empty", got)
	}
}

func TestSweepIdleEarlySameInterpreterBlocksSleepAndRecognizesNativeLauncher(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()

	base := time.Date(2026, 12, 27, 7, 0, 0, 0, time.UTC)
	sessions.clock = func() time.Time { return base }
	sessions.SetIdleSleepTimeout(30 * time.Minute)

	var serverPID int
	req := fakeRequest(t, "codex", "ok")
	req.Process = func(pid int) { serverPID = pid }
	if out, err := sessions.Run(context.Background(), "interp-check", req); err != nil || out != "done" {
		t.Fatalf("Run: out=%q err=%v", out, err)
	}
	s := testSession(t, &sessions, "interp-check", "codex")

	// 1) P1 #1 regressions: sharing an interpreter or executable basename within the 30s startup
	// window MUST NOT exempt live user work (e.g. `node cli.js` spawning `node server.js`).
	blockingTrees := []struct {
		name  string
		procs []proctrack.Proc
	}{
		{
			name: "node cli.js spawning node server.js within 30s",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "node", Args: []string{"node", "cli.js"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(2 * time.Second), Name: "node", Args: []string{"node", "server.js"}},
			},
		},
		{
			name: "node codex.js app-server spawning node server.js within 30s",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "node", Args: []string{"node", "codex.js", "app-server"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(2 * time.Second), Name: "node", Args: []string{"node", "server.js"}},
			},
		},
		{
			name: "python3 cli.py spawning python3 app.py within 30s",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "python3", Args: []string{"python3", "cli.py"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(1 * time.Second), Name: "python3", Args: []string{"python3", "app.py"}},
			},
		},
		{
			name: "native codex app-server spawning codex exec subcommand within 30s",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex", "app-server"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(3 * time.Second), Name: "codex", Args: []string{"codex", "exec", "run task"}},
			},
		},
		{
			name: "node codex.js app-server spawning codex non-server subcommand within 30s",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "node", Args: []string{"node", "codex.js", "app-server"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(2 * time.Second), Name: "codex", Args: []string{"codex", "mcp", "add", "app-server"}},
			},
		},
		{
			name: "node codex.js -> native codex app-server -> user node server.js within 30s",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "node", Args: []string{"node", "/usr/local/lib/node_modules/@openai/codex/bin/codex.js", "app-server"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(1 * time.Second), Name: "codex", Args: []string{"/usr/local/lib/node_modules/@openai/codex/vendor/codex", "app-server"}},
				{PID: serverPID + 2, PPID: serverPID + 1, Start: base.Add(4 * time.Second), Name: "node", Args: []string{"node", "server.js"}},
			},
		},
		{
			name: "user node assetsServer.js containing tsserver substring after lowercasing (outside startup window)",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex", "app-server"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(35 * time.Second), Name: "node", Args: []string{"node", "assetsServer.js"}},
			},
		},
		{
			name: "user node eventsServer.js containing tsserver substring after lowercasing (within startup window)",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex", "app-server"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(5 * time.Second), Name: "node", Args: []string{"node", "/workspace/app/eventsServer.js"}},
			},
		},
		{
			name: "user node paymentsServer.js and slangServer.js containing helper substrings",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex", "app-server"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(45 * time.Second), Name: "node", Args: []string{"node", "paymentsServer.js"}},
				{PID: serverPID + 2, PPID: serverPID, Start: base.Add(45 * time.Second), Name: "node", Args: []string{"node", "slangServer.js"}},
			},
		},
		{
			name: "user binary cargopls containing gopls substring",
			procs: []proctrack.Proc{
				{PID: serverPID, PPID: 1, Start: base, Name: "codex", Args: []string{"codex", "app-server"}},
				{PID: serverPID + 1, PPID: serverPID, Start: base.Add(45 * time.Second), Name: "cargopls", Args: []string{"/usr/local/bin/cargopls", "serve"}},
			},
		},
	}

	sweepAt := base.Add(35 * time.Minute)
	for _, tc := range blockingTrees {
		if !hasActiveChildWork(tc.procs, serverPID, base, false) {
			t.Fatalf("%s: hasActiveChildWork = false, want true", tc.name)
		}
		procs := tc.procs
		sessions.procSnapshot = func() ([]proctrack.Proc, error) {
			return slices.Clone(procs), nil
		}
		if slept := sessions.SweepIdle(sweepAt); slept != 0 {
			t.Fatalf("%s: SweepIdle = %d, want 0", tc.name, slept)
		}
		sessions.mu.Lock()
		alive := s.rpc != nil && !s.sleeping && s.sleepBusyUntil.Equal(sweepAt.Add(sleepChildBusyCooldown))
		sessions.mu.Unlock()
		if !alive {
			t.Fatalf("%s: session unexpectedly slept or missed cooldown", tc.name)
		}
		sweepAt = sweepAt.Add(sleepChildBusyCooldown)
	}

	// 2) P2 launcher case: `node codex.js app-server` -> native `codex app-server` (with no active
	// user descendants beneath it) is recognized and allowed to sleep once idle.
	launcherTree := []proctrack.Proc{
		{PID: serverPID, PPID: 1, Start: base, Name: "node", Args: []string{"node", "codex.js", "app-server"}},
		{PID: serverPID + 1, PPID: serverPID, Start: base.Add(1 * time.Second), Name: "codex", Args: []string{"/opt/codex/vendor/codex", "app-server"}},
	}
	if hasActiveChildWork(launcherTree, serverPID, base, false) {
		t.Fatal("node codex.js app-server -> native codex app-server: hasActiveChildWork = true, want false")
	}
	sessions.procSnapshot = func() ([]proctrack.Proc, error) {
		return slices.Clone(launcherTree), nil
	}
	if slept := sessions.SweepIdle(sweepAt); slept != 1 {
		t.Fatalf("SweepIdle on idle node->native codex launcher tree = %d, want 1", slept)
	}
	sessions.mu.Lock()
	asleep := s.rpc == nil && s.sleeping
	sessions.mu.Unlock()
	if !asleep {
		t.Fatal("expected idle node->native codex launcher session to sleep")
	}
}

func TestSweepIdleACPRequiresReopenCapability(t *testing.T) {
	base := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)

	readGrokMethods := func(t *testing.T, logPath string) []string {
		t.Helper()
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", logPath, err)
		}
		var methods []string
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var entry struct {
				Method string `json:"method"`
			}
			if json.Unmarshal([]byte(line), &entry) == nil && entry.Method != "" {
				methods = append(methods, entry.Method)
			}
		}
		return methods
	}

	t.Run("grok with MM_GROK_CAPS=none is never slept and preserves warm session", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()

		now := base
		var clockMu sync.Mutex
		setNow := func(ts time.Time) {
			clockMu.Lock()
			now = ts
			clockMu.Unlock()
		}
		sessions.clock = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
		sessions.SetIdleSleepTimeout(30 * time.Minute)

		grokLog := filepath.Join(t.TempDir(), "grok-none.jsonl")
		req := fakeRequest(t, "grok", "ok")
		req.Env = append(slices.Clone(req.Env),
			"MM_GROK_CAPS=none",
			"MM_GROK_LOG="+grokLog,
		)
		var pids []int
		req.Process = func(pid int) { pids = append(pids, pid) }

		if out, err := sessions.Run(context.Background(), "grok-none", req); err != nil || out != "done" {
			t.Fatalf("turn 1: out=%q err=%v", out, err)
		}
		firstID := sessions.SessionID("grok-none", "grok")
		if firstID == "" || len(pids) != 1 {
			t.Fatalf("turn 1 id=%q pids=%v", firstID, pids)
		}

		// Past idle timeout: must NOT sleep because grok advertised neither session/resume nor loadSession.
		setNow(base.Add(45 * time.Minute))
		if slept := sessions.SweepIdle(base.Add(45 * time.Minute)); slept != 0 {
			t.Fatalf("SweepIdle with MM_GROK_CAPS=none = %d, want 0", slept)
		}
		s := testSession(t, &sessions, "grok-none", "grok")
		sessions.mu.Lock()
		alive := s.rpc != nil && !s.sleeping && !s.acpCanReopen
		sessions.mu.Unlock()
		if !alive {
			t.Fatal("grok session without reopen capability was slept or marked acpCanReopen")
		}

		// Next turn reuses the live process and existing session without issuing a second session/new.
		setNow(base.Add(46 * time.Minute))
		if out, err := sessions.Run(context.Background(), "grok-none", req); err != nil || out != "done" {
			t.Fatalf("turn 2: out=%q err=%v", out, err)
		}
		if len(pids) != 2 || pids[1] != pids[0] {
			t.Fatalf("pids = %v, expected warm reuse of pid %d", pids, pids[0])
		}
		if got := sessions.SessionID("grok-none", "grok"); got != firstID {
			t.Fatalf("SessionID = %q, want %q", got, firstID)
		}
		methods := readGrokMethods(t, grokLog)
		newCount := 0
		for _, m := range methods {
			if m == "session/new" {
				newCount++
			}
		}
		if newCount != 1 {
			t.Fatalf("grok methods = %v, want exactly 1 session/new", methods)
		}
	})

	for _, tc := range []struct {
		caps       string
		wantMethod string
	}{
		{caps: "resume", wantMethod: "session/resume"},
		{caps: "load", wantMethod: "session/load"},
	} {
		t.Run("grok with MM_GROK_CAPS="+tc.caps+" sleeps and wakes via "+tc.wantMethod, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()

			now := base
			var clockMu sync.Mutex
			setNow := func(ts time.Time) {
				clockMu.Lock()
				now = ts
				clockMu.Unlock()
			}
			sessions.clock = func() time.Time {
				clockMu.Lock()
				defer clockMu.Unlock()
				return now
			}
			sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
			sessions.SetIdleSleepTimeout(30 * time.Minute)

			grokLog := filepath.Join(t.TempDir(), "grok-"+tc.caps+".jsonl")
			req := fakeRequest(t, "grok", "ok")
			req.Env = append(slices.Clone(req.Env),
				"MM_GROK_CAPS="+tc.caps,
				"MM_GROK_LOG="+grokLog,
			)
			var pids []int
			req.Process = func(pid int) { pids = append(pids, pid) }

			if out, err := sessions.Run(context.Background(), "grok-cap", req); err != nil || out != "done" {
				t.Fatalf("turn 1: out=%q err=%v", out, err)
			}
			firstID := sessions.SessionID("grok-cap", "grok")

			setNow(base.Add(45 * time.Minute))
			if slept := sessions.SweepIdle(base.Add(45 * time.Minute)); slept != 1 {
				t.Fatalf("SweepIdle with MM_GROK_CAPS=%s = %d, want 1", tc.caps, slept)
			}

			setNow(base.Add(46 * time.Minute))
			if out, err := sessions.Run(context.Background(), "grok-cap", req); err != nil || out != "done" {
				t.Fatalf("turn 2: out=%q err=%v", out, err)
			}
			if len(pids) != 2 || pids[1] == pids[0] {
				t.Fatalf("pids = %v, expected respawn on wake", pids)
			}
			if got := sessions.SessionID("grok-cap", "grok"); got != firstID {
				t.Fatalf("SessionID = %q, want %q", got, firstID)
			}
			methods := readGrokMethods(t, grokLog)
			newCount := 0
			reopenCount := 0
			for _, m := range methods {
				if m == "session/new" {
					newCount++
				}
				if m == tc.wantMethod {
					reopenCount++
				}
			}
			if newCount != 1 || reopenCount != 1 {
				t.Fatalf("grok methods = %v, want 1 session/new and 1 %s", methods, tc.wantMethod)
			}
		})
	}

	t.Run("agy ACP without reopen capability is never slept while with capability sleeps", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		sessions.clock = func() time.Time { return base }
		sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
		sessions.SetIdleSleepTimeout(30 * time.Minute)

		noCapReq := fakeRequest(t, "agy", "ok")
		noCapReq.agyACP = true
		noCapReq.Env = append(slices.Clone(noCapReq.Env), "MM_AGY_ACP_CAPS=none")
		if out, err := sessions.Run(context.Background(), "agy-acp-none", noCapReq); err != nil || out != "done" {
			t.Fatalf("agy-acp-none: out=%q err=%v", out, err)
		}

		capReq := fakeRequest(t, "agy", "ok")
		capReq.agyACP = true
		if out, err := sessions.Run(context.Background(), "agy-acp-resume", capReq); err != nil || out != "done" {
			t.Fatalf("agy-acp-resume: out=%q err=%v", out, err)
		}

		if slept := sessions.SweepIdle(base.Add(45 * time.Minute)); slept != 1 {
			t.Fatalf("SweepIdle = %d, want 1 (only agy-acp-resume)", slept)
		}
		sNoCap := testSession(t, &sessions, "agy-acp-none", "agy")
		sCap := testSession(t, &sessions, "agy-acp-resume", "agy")
		sessions.mu.Lock()
		noCapAlive := sNoCap.rpc != nil && !sNoCap.sleeping
		capSlept := sCap.rpc == nil && sCap.sleeping
		sessions.mu.Unlock()
		if !noCapAlive || !capSlept {
			t.Fatalf("noCapAlive=%v capSlept=%v, want true and true", noCapAlive, capSlept)
		}
	})
}

func TestSweepIdleGracefulEOFShutdownForZeroGraceBackends(t *testing.T) {
	base := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)

	for _, name := range []string{"codex", "claude", "agy", "agy-acp"} {
		t.Run(name, func(t *testing.T) {
			backend := name
			useACP := false
			if name == "agy-acp" {
				backend = "agy"
				useACP = true
			}

			var sessions Sessions
			defer sessions.Close()
			sessions.clock = func() time.Time { return base }
			sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
			sessions.SetIdleSleepTimeout(30 * time.Minute)

			cleanupFile := filepath.Join(t.TempDir(), "eof-cleanup.txt")
			req := fakeRequest(t, backend, "ok")
			req.agyACP = useACP
			req.Env = append(slices.Clone(req.Env),
				"MM_CODER_EOF_CLEANUP_FILE="+cleanupFile,
				"MM_CODER_EOF_CLEANUP_DELAY=120ms",
			)
			if out, err := sessions.Run(context.Background(), "eof-grace", req); err != nil || out != "done" {
				t.Fatalf("Run: out=%q err=%v", out, err)
			}

			s := testSession(t, &sessions, "eof-grace", backend)
			sessions.mu.Lock()
			origRPC := s.rpc
			origGrace := origRPC.grace
			sessions.mu.Unlock()
			if origGrace != 0 {
				t.Fatalf("%s rpc.grace = %v, want 0 to exercise zero-grace idle sleep", name, origGrace)
			}

			if slept := sessions.SweepIdle(base.Add(35 * time.Minute)); slept != 1 {
				t.Fatalf("SweepIdle = %d, want 1", slept)
			}

			data, err := os.ReadFile(cleanupFile)
			if err != nil || string(data) != "cleaned\n" {
				t.Fatalf("%s EOF cleanup marker = %q, err = %v; process was killed before completing EOF cleanup", name, string(data), err)
			}
			if state := origRPC.cmd.ProcessState; state == nil || !state.Exited() || state.ExitCode() != 0 {
				t.Fatalf("%s ProcessState = %v, want clean exit code 0", name, state)
			}
		})
	}

	t.Run("wedged process ignoring stdin EOF is forcefully killed after bounded grace", func(t *testing.T) {
		prevGrace := idleSleepExitGrace
		idleSleepExitGrace = 80 * time.Millisecond
		t.Cleanup(func() { idleSleepExitGrace = prevGrace })

		var sessions Sessions
		defer sessions.Close()
		sessions.clock = func() time.Time { return base }
		sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
		sessions.SetIdleSleepTimeout(30 * time.Minute)

		cleanupFile := filepath.Join(t.TempDir(), "never-written.txt")
		req := fakeRequest(t, "codex", "ok")
		req.Env = append(slices.Clone(req.Env),
			"MM_CODER_EOF_CLEANUP_FILE="+cleanupFile,
			"MM_CODER_EOF_CLEANUP_DELAY=5s",
		)
		if out, err := sessions.Run(context.Background(), "eof-hung", req); err != nil || out != "done" {
			t.Fatalf("Run: out=%q err=%v", out, err)
		}
		s := testSession(t, &sessions, "eof-hung", "codex")
		sessions.mu.Lock()
		origRPC := s.rpc
		sessions.mu.Unlock()

		start := time.Now()
		if slept := sessions.SweepIdle(base.Add(35 * time.Minute)); slept != 1 {
			t.Fatalf("SweepIdle = %d, want 1", slept)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("SweepIdle took %v, expected bounded kill after ~80ms grace", elapsed)
		}
		if _, err := os.Stat(cleanupFile); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cleanupFile unexpectedly written (%v)", err)
		}
		select {
		case <-origRPC.waited:
		default:
			t.Fatal("expected wedged process to be killed and reaped before SweepIdle returned")
		}
	})
}

func TestMuseServerProcessRecognition(t *testing.T) {
	museFlags := []string{"-c", "feature_config.enabled=false", "-c", "local_session_messaging.enabled=false", "-c", "tools.cua.enabled=false", "-c", "telemetry.enabled=false", "-c", "tui.feedback_enabled=false", "-c", "tui.diagnostic_upload_enabled=false"}
	acpArgs := append([]string{"acp"}, museFlags...)

	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{name: "acp then settings", args: acpArgs, want: true},
		{name: "settings then acp", args: append(slices.Clone(museFlags), "acp"), want: true},
		{name: "bare acp", args: []string{"acp"}, want: true},
		{name: "acp with provider and model", args: []string{"acp", "--provider", "echo", "--model", "m", "-c", "telemetry.enabled=false"}, want: true},
		{name: "long config flag", args: []string{"--config", "telemetry.enabled=false", "acp"}, want: true},
		{name: "a setting whose value is acp", args: []string{"-c", "acp"}, want: false},
		{name: "serve", args: []string{"serve", "--listen", "0.0.0.0:1"}, want: false},
		{name: "serve with settings naming acp later", args: []string{"serve", "-c", "telemetry.enabled=false", "acp"}, want: false},
		{name: "usage", args: []string{"usage", "--json"}, want: false},
		{name: "a prompt", args: []string{"-c", "telemetry.enabled=false", "fix the acp tests"}, want: false},
		{name: "acp after the end of options", args: []string{"--", "acp"}, want: false},
		{name: "none", args: nil, want: false},
	} {
		if got := hasCoderServerModeArgs("muse", tc.args); got != tc.want {
			t.Errorf("hasCoderServerModeArgs(muse, %q) [%s] = %v, want %v", tc.args, tc.name, got, tc.want)
		}
	}

	base := time.Date(2026, 12, 31, 7, 0, 0, 0, time.UTC)
	const root = 4000
	launcher := func(args ...string) proctrack.Proc {
		return proctrack.Proc{PID: root, PPID: 1, Start: base, Name: "bash", Args: args}
	}
	child := func(at time.Duration, args ...string) proctrack.Proc {
		return proctrack.Proc{PID: root + 1, PPID: root, Start: base.Add(at), Name: "muse-bin-1.5.5-", Args: args}
	}
	native := append([]string{"/home/u/.local/bin/muse-bin-1.5.5-R11585.1"}, acpArgs...)
	bashLauncher := launcher(append([]string{"bash", "/home/u/.local/bin/muse"}, acpArgs...)...)

	for _, tc := range []struct {
		name  string
		procs []proctrack.Proc
		busy  bool
	}{
		{
			// What the launcher's `exec` leaves: one process, nothing beneath it.
			name:  "the native binary alone",
			procs: []proctrack.Proc{{PID: root, PPID: 1, Start: base, Name: "muse-bin-1.5.5-", Args: native}},
		},
		{
			name:  "bash launcher with its native binary",
			procs: []proctrack.Proc{bashLauncher, child(time.Second, native...)},
		},
		{
			name:  "env-less launcher named muse with its native binary",
			procs: []proctrack.Proc{launcher(append([]string{"/home/u/.local/bin/muse"}, acpArgs...)...), child(time.Second, native...)},
		},
		{
			name:  "launcher and native binary with the settings first",
			procs: []proctrack.Proc{launcher(append(append([]string{"bash", "/home/u/.local/bin/muse"}, museFlags...), "acp")...), child(time.Second, append(append([]string{native[0]}, museFlags...), "acp")...)},
		},
		{
			// Long after the start too: the child is the server itself, not work it started.
			name:  "native binary started late by the launcher is still outside the window",
			procs: []proctrack.Proc{bashLauncher, child(2*time.Minute, native...)},
			busy:  true,
		},
		{
			name:  "a command the server runs",
			procs: []proctrack.Proc{{PID: root, PPID: 1, Start: base, Name: "muse-bin-1.5.5-", Args: native}, {PID: root + 1, PPID: root, Start: base.Add(2 * time.Minute), Name: "go", Args: []string{"go", "test", "./..."}}},
			busy:  true,
		},
		{
			name:  "a command the server runs at once",
			procs: []proctrack.Proc{{PID: root, PPID: 1, Start: base, Name: "muse-bin-1.5.5-", Args: native}, {PID: root + 1, PPID: root, Start: base.Add(time.Second), Name: "go", Args: []string{"go", "test", "./..."}}},
			busy:  true,
		},
		{
			name:  "work beneath the launched native binary",
			procs: []proctrack.Proc{bashLauncher, child(time.Second, native...), {PID: root + 2, PPID: root + 1, Start: base.Add(3 * time.Second), Name: "node", Args: []string{"node", "server.js"}}},
			busy:  true,
		},
		{
			// A `muse-` name alone exempts nothing, in the startup window either.
			name:  "a muse-named process the server starts at once",
			procs: []proctrack.Proc{{PID: root, PPID: 1, Start: base, Name: "muse-bin-1.5.5-", Args: native}, {PID: root + 1, PPID: root, Start: base.Add(time.Second), Name: "muse-task", Args: []string{"/x/muse-task", "build"}}},
			busy:  true,
		},
		{
			name:  "the native binary not serving ACP beneath the launcher",
			procs: []proctrack.Proc{bashLauncher, child(time.Second, native[0], "usage", "--json")},
			busy:  true,
		},
		{
			name:  "a shell command line that merely names muse",
			procs: []proctrack.Proc{launcher("bash", "-c", "muse acp"), {PID: root + 1, PPID: root, Start: base.Add(2 * time.Minute), Name: "muse-bin-1.5.5-", Args: native}},
			busy:  true,
		},
	} {
		if got := hasActiveChildWork(tc.procs, root, base, false); got != tc.busy {
			t.Errorf("%s: hasActiveChildWork = %v, want %v", tc.name, got, tc.busy)
		}
	}

	// The launcher relationship itself, apart from the startup window's name prefixes.
	for _, tc := range []struct {
		name  string
		root  proctrack.Proc
		child proctrack.Proc
		want  bool
	}{
		{name: "bash muse acp -> muse-bin acp", root: bashLauncher, child: child(time.Second, native...), want: true},
		{name: "sh muse acp -> muse acp", root: launcher("sh", "/opt/muse/muse", "acp"), child: child(time.Second, "/opt/muse/muse", "acp"), want: true},
		{name: "native child not serving ACP", root: bashLauncher, child: child(time.Second, native[0], "usage", "--json"), want: false},
		{name: "native child of a launcher not serving ACP", root: launcher("bash", "/home/u/.local/bin/muse", "usage", "--json"), child: child(time.Second, native...), want: false},
		{name: "native child serving remotely", root: bashLauncher, child: child(time.Second, native[0], "serve", "--listen", "0.0.0.0:1"), want: false},
		{name: "another script as the launcher", root: launcher("bash", "/home/u/run.sh", "acp"), child: child(time.Second, native...), want: false},
		{name: "bash -c as the launcher", root: launcher("bash", "-c", "muse acp"), child: child(time.Second, native...), want: false},
		{name: "node as the launcher of muse-bin", root: launcher("node", "/x/other.js", "acp"), child: child(time.Second, native...), want: false},
		{name: "a name that only starts like the binary", root: bashLauncher, child: child(time.Second, "/x/muse-bin-", "acp"), want: false},
		{name: "not the launcher's child", root: bashLauncher, child: proctrack.Proc{PID: root + 5, PPID: root + 1, Start: base, Args: native}, want: false},
	} {
		exeBase := cleanExecutableBase(tc.child.Args[0])
		if got := isLaunchedNativeCoderServer(exeBase, tc.child, tc.root); got != tc.want {
			t.Errorf("%s: isLaunchedNativeCoderServer = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A Muse Code session sleeps when idle and is woken by reopening its session, in the approval
// mode of the run that wakes it.
func TestSweepIdleSleepsAndWakesMuse(t *testing.T) {
	base := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	var sessions Sessions
	defer sessions.Close()
	now := base
	var clockMu sync.Mutex
	sessions.clock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	sessions.SetIdleSleepTimeout(30 * time.Minute)

	logPath := filepath.Join(t.TempDir(), "muse.log")
	req := museRequest(t, "mode", "MM_MUSE_LOG="+logPath)
	req.BypassApprovals = true
	var pids []int
	req.Process = func(pid int) { pids = append(pids, pid) }
	if out, err := sessions.Run(context.Background(), "muse-sleep", req); err != nil || out != "mode=allowAll" {
		t.Fatalf("turn 1: out=%q err=%v", out, err)
	}
	s := testSession(t, &sessions, "muse-sleep", "muse")

	// The process as the launcher leaves it, with a command still running: not slept.
	native := append([]string{"/home/u/.local/bin/muse-bin-1.5.5-R11585.1"}, museWantArgs...)
	tree := []proctrack.Proc{
		{PID: pids[0], PPID: 1, Start: base, Name: "muse-bin-1.5.5-", Args: native},
		{PID: pids[0] + 1, PPID: pids[0], Start: base.Add(time.Minute), Name: "sleep", Args: []string{"sleep", "600"}},
	}
	sessions.procSnapshot = func() ([]proctrack.Proc, error) { return slices.Clone(tree), nil }
	clockMu.Lock()
	now = base.Add(45 * time.Minute)
	clockMu.Unlock()
	if slept := sessions.SweepIdle(base.Add(45 * time.Minute)); slept != 0 {
		t.Fatalf("SweepIdle with a running command = %d, want 0", slept)
	}

	// Idle, nothing beneath it: slept.
	tree = tree[:1]
	later := base.Add(45*time.Minute + sleepChildBusyCooldown)
	clockMu.Lock()
	now = later
	clockMu.Unlock()
	if slept := sessions.SweepIdle(later); slept != 1 {
		t.Fatalf("SweepIdle on an idle muse session = %d, want 1", slept)
	}
	sessions.mu.Lock()
	asleep := s.rpc == nil && s.sleeping && s.sessionID() == "muse-s1"
	sessions.mu.Unlock()
	if !asleep {
		t.Fatal("the idle muse session did not sleep with its session id kept")
	}

	if out, err := sessions.Run(context.Background(), "muse-sleep", req); err != nil || out != "mode=allowAll" {
		t.Fatalf("turn 2: out=%q err=%v", out, err)
	}
	if len(pids) != 2 || pids[0] == pids[1] {
		t.Fatalf("pids = %v, want a new process after the sleep", pids)
	}
	methods := museLogMethods(readCopilotLog(t, logPath))
	want := []string{"initialize", "session/new", "session/set_mode", "session/prompt", "initialize", "session/resume", "session/set_mode", "session/prompt"}
	if !slices.Equal(methods, want) {
		t.Fatalf("methods = %v, want %v", methods, want)
	}
}
