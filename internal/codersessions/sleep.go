package codersessions

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/proctrack"
)

const (
	// IdleSleepTimeoutConfigKey is the config path controlling automatic idle coder CLI sleep.
	IdleSleepTimeoutConfigKey = "tools.coder.idle_sleep_timeout"

	// DefaultIdleSleepTimeout is the default inactivity window before an idle resumable coding CLI
	// process is closed to reclaim memory while retaining its session state for transparent wake.
	DefaultIdleSleepTimeout = 30 * time.Minute

	defaultIdleSweepInterval = time.Minute
	maxSleepPerSweep         = 4
	sleepChildBusyCooldown   = 10 * time.Minute
	helperStartupWindow      = 30 * time.Second
)

// ParseIdleSleepTimeout parses tools.coder.idle_sleep_timeout ("30m", "0", "0s", "off").
// Zero durations and "off" return 0 (disabled). Negative or malformed values return an error.
func ParseIdleSleepTimeout(raw string) (time.Duration, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, errInvalidIdleSleepTimeout
	}
	if strings.EqualFold(trimmed, "off") || trimmed == "0" {
		return 0, nil
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, errInvalidIdleSleepTimeout
	}
	if d < 0 {
		return 0, errNegativeIdleSleepTimeout
	}
	return d, nil
}

var (
	errInvalidIdleSleepTimeout  = &idleSleepTimeoutError{"must be a Go duration or \"off\""}
	errNegativeIdleSleepTimeout = &idleSleepTimeoutError{"must be a non-negative Go duration or \"off\""}
)

type idleSleepTimeoutError struct {
	msg string
}

func (e *idleSleepTimeoutError) Error() string { return e.msg }

// NormalizeIdleSleepTimeout validates and normalizes tools.coder.idle_sleep_timeout for settings
// writes and config_set.
func NormalizeIdleSleepTimeout(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if _, err := ParseIdleSleepTimeout(trimmed); err != nil {
		return "", err
	}
	if strings.EqualFold(trimmed, "off") {
		return "off", nil
	}
	return trimmed, nil
}

// IdleSleepTimeoutFromReader resolves tools.coder.idle_sleep_timeout from a config reader,
// defaulting to DefaultIdleSleepTimeout when unset and returning 0 when disabled ("0"/"0s"/"off").
func IdleSleepTimeoutFromReader(r interface{ Get(string) any }) time.Duration {
	if r == nil {
		return DefaultIdleSleepTimeout
	}
	raw := r.Get(IdleSleepTimeoutConfigKey)
	if raw == nil {
		return DefaultIdleSleepTimeout
	}
	switch v := raw.(type) {
	case time.Duration:
		if v <= 0 {
			return 0
		}
		return v
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return DefaultIdleSleepTimeout
		}
		d, err := ParseIdleSleepTimeout(trimmed)
		if err != nil {
			if err == errNegativeIdleSleepTimeout {
				return 0
			}
			return DefaultIdleSleepTimeout
		}
		return d
	case bool:
		if !v {
			return 0
		}
		return DefaultIdleSleepTimeout
	case int:
		if v <= 0 {
			return 0
		}
	case int64:
		if v <= 0 {
			return 0
		}
	case float64:
		if v <= 0 {
			return 0
		}
	}
	text := strings.TrimSpace(stringifyAny(raw))
	if text == "" {
		return DefaultIdleSleepTimeout
	}
	d, err := ParseIdleSleepTimeout(text)
	if err != nil {
		if err == errNegativeIdleSleepTimeout {
			return 0
		}
		return DefaultIdleSleepTimeout
	}
	return d
}

func stringifyAny(v any) string {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return ""
	}
}

// SetIdleSleepTimeout updates the inactivity duration after which idle resumable CLI processes
// are put to sleep. Values <= 0 disable automatic idle sleep and stop any running sweeper.
func (m *Sessions) SetIdleSleepTimeout(d time.Duration) {
	if d < 0 {
		d = 0
	}
	m.mu.Lock()
	m.idleSleepTimeout = d
	var sweepDone chan struct{}
	if d == 0 || m.closed {
		sweepDone = m.stopSweeperLocked()
	} else if len(m.items) > 0 {
		m.ensureSweeperLocked()
	}
	callerGID := currentGoroutineID()
	reentrant := callerGID != 0 && m.callbackGIDs[callerGID] > 0
	m.mu.Unlock()
	if !reentrant && sweepDone != nil {
		<-sweepDone
	}
}

// IdleSleepTimeout reports the currently configured idle sleep timeout (0 when disabled).
func (m *Sessions) IdleSleepTimeout() time.Duration {
	m.mu.Lock()
	d := m.idleSleepTimeout
	m.mu.Unlock()
	return d
}

func (m *Sessions) nowLocked() time.Time {
	if m.clock != nil {
		return m.clock()
	}
	return time.Now()
}

func (m *Sessions) now() time.Time {
	m.mu.Lock()
	fn := m.clock
	m.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func (m *Sessions) ensureSweeperLocked() {
	if m.closed || m.idleSleepTimeout <= 0 || m.sweepStop != nil {
		return
	}
	interval := m.sweepInterval
	if interval <= 0 {
		interval = defaultIdleSweepInterval
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	m.sweepStop = stopCh
	m.sweepDone = doneCh
	go m.runSweeper(interval, stopCh, doneCh)
}

func (m *Sessions) stopSweeperLocked() chan struct{} {
	if m.sweepStop == nil {
		return nil
	}
	stopCh := m.sweepStop
	doneCh := m.sweepDone
	m.sweepStop = nil
	m.sweepDone = nil
	close(stopCh)
	return doneCh
}

func (m *Sessions) runSweeper(interval time.Duration, stopCh <-chan struct{}, doneCh chan<- struct{}) {
	defer close(doneCh)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			m.SweepIdle(m.now())
		}
	}
}

func (s *session) isResumable(backend string) bool {
	if s == nil || s.sessionID() == "" {
		return false
	}
	switch backend {
	case "claude":
		return s.resumable
	case "agy":
		if s.useAgyACP {
			return true
		}
		return s.resumable
	default:
		// Codex (thread/resume) and Grok (session/resume | session/load) reopen by non-empty ID.
		return true
	}
}

type sweepCandidate struct {
	k          key
	s          *session
	rpc        *rpc
	pid        int
	lastUsedAt time.Time
}

// SweepIdle inspects idle sessions at now, cleans up already-ended idle RPC handles, and puts up
// to maxSleepPerSweep longest-idle resumable sessions to sleep while preserving session state.
// It returns the number of live sessions put to sleep during this sweep.
func (m *Sessions) SweepIdle(now time.Time) int {
	if now.IsZero() {
		now = m.now()
	}

	m.mu.Lock()
	if m.closed || m.idleSleepTimeout <= 0 {
		m.mu.Unlock()
		return 0
	}
	timeout := m.idleSleepTimeout
	var ended []*rpc
	var candidates []sweepCandidate
	for k, s := range m.items {
		if s == nil || s.busy || s.rpc == nil {
			continue
		}
		if s.rpc.ended() {
			ended = append(ended, s.rpc)
			s.rpc = nil
			s.sleeping = s.sessionID() != ""
			continue
		}
		if s.lastUsedAt.IsZero() || now.Sub(s.lastUsedAt) < timeout {
			continue
		}
		if !s.sleepBusyUntil.IsZero() && now.Before(s.sleepBusyUntil) {
			continue
		}
		if !s.isResumable(k.backend) {
			continue
		}
		candidates = append(candidates, sweepCandidate{
			k:          k,
			s:          s,
			rpc:        s.rpc,
			pid:        s.rpc.pid(),
			lastUsedAt: s.lastUsedAt,
		})
	}
	procSnapFn := m.procSnapshot
	m.mu.Unlock()

	for _, r := range ended {
		r.close()
	}
	if len(candidates) == 0 {
		return 0
	}

	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].lastUsedAt.Equal(candidates[j].lastUsedAt) {
			return candidates[i].lastUsedAt.Before(candidates[j].lastUsedAt)
		}
		if candidates[i].k.scope != candidates[j].k.scope {
			return candidates[i].k.scope < candidates[j].k.scope
		}
		if candidates[i].k.backend != candidates[j].k.backend {
			return candidates[i].k.backend < candidates[j].k.backend
		}
		return candidates[i].k.cwd < candidates[j].k.cwd
	})

	procs, hasSnapshot, checkOSZombie := takeSweepProcSnapshot(procSnapFn)

	slept := 0
	for _, cand := range candidates {
		if slept >= maxSleepPerSweep {
			break
		}
		if hasSnapshot && cand.pid > 0 && hasActiveChildWork(procs, cand.pid, cand.rpc.startedAt, checkOSZombie) {
			m.mu.Lock()
			if !m.closed && m.items[cand.k] == cand.s && !cand.s.busy && cand.s.rpc == cand.rpc {
				cand.s.sleepBusyUntil = now.Add(sleepChildBusyCooldown)
			}
			m.mu.Unlock()
			continue
		}

		m.mu.Lock()
		if m.closed || m.idleSleepTimeout <= 0 {
			m.mu.Unlock()
			break
		}
		if m.items[cand.k] != cand.s || cand.s.busy || cand.s.rpc != cand.rpc {
			m.mu.Unlock()
			continue
		}
		if cand.rpc.ended() {
			dead := cand.s.rpc
			cand.s.rpc = nil
			cand.s.sleeping = cand.s.sessionID() != ""
			m.mu.Unlock()
			dead.close()
			continue
		}
		if cand.s.lastUsedAt.IsZero() || now.Sub(cand.s.lastUsedAt) < m.idleSleepTimeout ||
			(!cand.s.sleepBusyUntil.IsZero() && now.Before(cand.s.sleepBusyUntil)) ||
			!cand.s.isResumable(cand.k.backend) {
			m.mu.Unlock()
			continue
		}

		toClose := cand.s.rpc
		cand.s.rpc = nil
		cand.s.sleeping = true
		cand.s.sleepClosing = true
		cand.s.busy = true
		cand.s.cancel = func() {}
		done := make(chan struct{})
		cand.s.finished = done
		m.mu.Unlock()

		toClose.close()

		m.mu.Lock()
		delete(m.draining, cand.s)
		cand.s.busy = false
		cand.s.sleepClosing = false
		if cand.s.finished == done {
			cand.s.finished = nil
		}
		close(done)
		m.mu.Unlock()

		slept++
	}
	return slept
}

func takeSweepProcSnapshot(custom func() ([]proctrack.Proc, error)) (procs []proctrack.Proc, ok bool, checkOSZombie bool) {
	if custom != nil {
		list, err := custom()
		if err != nil {
			return nil, false, false
		}
		return list, true, false
	}
	if !proctrack.Supported {
		return nil, false, false
	}
	list, err := proctrack.Snapshot()
	if err != nil {
		return nil, false, false
	}
	return list, true, true
}

// hasActiveChildWork reports whether rootPID has any live descendant process other than known
// long-lived CLI helpers (mcp, mcp-server, language-server, lsp, fsmonitor, gitstatusd) or
// startup helpers spawned within 30s of server start.
func hasActiveChildWork(procs []proctrack.Proc, rootPID int, fallbackStart time.Time, checkOSZombie bool) bool {
	if rootPID <= 0 || len(procs) == 0 {
		return false
	}
	byPID := make(map[int]proctrack.Proc, len(procs))
	children := make(map[int][]proctrack.Proc)
	for _, p := range procs {
		if p.PID <= 0 {
			continue
		}
		byPID[p.PID] = p
		if p.PPID > 0 && p.PPID != p.PID {
			children[p.PPID] = append(children[p.PPID], p)
		}
	}
	serverStart := fallbackStart
	if root, ok := byPID[rootPID]; ok && !root.Start.IsZero() {
		serverStart = root.Start
	}

	visited := map[int]bool{rootPID: true}
	queue := append([]proctrack.Proc(nil), children[rootPID]...)
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if visited[p.PID] {
			continue
		}
		visited[p.PID] = true
		if checkOSZombie && isOSZombie(p.PID) {
			continue
		}
		if isKnownCoderHelper(p) {
			// Known daemon helpers (MCP servers, language servers, fsmonitor, gitstatusd) and
			// their own internal worker children (e.g. tsserver under typescript-language-server)
			// are idle infrastructure, not user background tasks.
			continue
		}
		if !serverStart.IsZero() && !p.Start.IsZero() && p.Start.Sub(serverStart) <= helperStartupWindow {
			// Startup helper spawned within 30s of server launch; still inspect any later
			// children beneath it (e.g. a persistent shell that later runs a command).
			queue = append(queue, children[p.PID]...)
			continue
		}
		return true
	}
	return false
}

func isKnownCoderHelper(p proctrack.Proc) bool {
	exe := strings.TrimSpace(p.Name)
	if exe == "" && len(p.Args) > 0 {
		exe = filepath.Base(p.Args[0])
	}
	if matchesHelperToken(exe) {
		return true
	}
	if len(p.Args) > 0 && matchesHelperToken(p.Args[0]) {
		return true
	}
	if isShellCommandInvocation(exe, p.Args) {
		return false
	}
	for _, arg := range p.Args[1:] {
		if matchesHelperToken(arg) {
			return true
		}
	}
	return false
}

func isShellCommandInvocation(exe string, args []string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(exe)))
	switch base {
	case "sh", "bash", "zsh", "dash", "ksh", "fish":
	default:
		return false
	}
	for _, arg := range args[1:] {
		if arg == "-c" || arg == "-lc" || arg == "-ic" {
			return true
		}
	}
	return false
}

func matchesHelperToken(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" {
		return false
	}
	for _, sub := range []string{
		"mcp-server",
		"mcp_server",
		"modelcontextprotocol",
		"language-server",
		"language_server",
		"languageserver",
		"langserver",
		"fsmonitor",
		"gitstatusd",
	} {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	start := -1
	for i := 0; i <= len(lower); i++ {
		isAlnum := i < len(lower) && ((lower[i] >= 'a' && lower[i] <= 'z') || (lower[i] >= '0' && lower[i] <= '9'))
		if isAlnum {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			seg := lower[start:i]
			start = -1
			if seg == "mcp" || seg == "lsp" || seg == "pylsp" {
				return true
			}
		}
	}
	return false
}

func isOSZombie(pid int) bool {
	if runtime.GOOS != "linux" || pid <= 0 {
		return false
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(data)
	end := strings.LastIndexByte(s, ')')
	if end < 0 {
		return false
	}
	fields := strings.Fields(s[end+1:])
	return len(fields) > 0 && fields[0] == "Z"
}
