package codersessions

import (
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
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

// idleSleepExitGrace is the bounded grace window given after closing stdin when putting a
// zero-grace CLI process (Codex, Claude, Agy) to sleep so EOF-aware servers finish flushing state
// and exit cleanly before forced termination.
var idleSleepExitGrace = grokExitGrace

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
			return s.acpCanReopen
		}
		return s.resumable
	case "grok", "copilot", "muse":
		return s.acpCanReopen
	case "codex":
		// Codex app-server reopens threads via thread/resume by non-empty thread ID.
		return true
	default:
		return false
	}
}

type sweepCandidate struct {
	k          key
	s          *session
	rpc        *rpc
	onQuota    func(coderusage.Quota)
	pid        int
	lastUsedAt time.Time
}

type endedIdleRPC struct {
	rpc     *rpc
	onQuota func(coderusage.Quota)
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
	var ended []endedIdleRPC
	var candidates []sweepCandidate
	for k, s := range m.items {
		if s == nil || s.busy || s.rpc == nil {
			continue
		}
		if s.rpc.ended() {
			ended = append(ended, endedIdleRPC{rpc: s.rpc, onQuota: s.onQuota})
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
			onQuota:    s.onQuota,
			pid:        s.rpc.pid(),
			lastUsedAt: s.lastUsedAt,
		})
	}
	procSnapFn := m.procSnapshot
	m.mu.Unlock()

	for _, item := range ended {
		closeRPCWithClaudeDrainGrace(item.rpc, idleSleepExitGrace, nil, item.onQuota)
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

	procs, snapSupported, snapErr, checkOSZombie := takeSweepProcSnapshot(procSnapFn)

	slept := 0
	for _, cand := range candidates {
		if slept >= maxSleepPerSweep {
			break
		}
		if cand.pid > 0 && snapSupported && (snapErr != nil || hasActiveChildWork(procs, cand.pid, cand.rpc.startedAt, checkOSZombie)) {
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
			onQuota := cand.s.onQuota
			cand.s.rpc = nil
			cand.s.sleeping = cand.s.sessionID() != ""
			m.mu.Unlock()
			closeRPCWithClaudeDrainGrace(dead, idleSleepExitGrace, nil, onQuota)
			continue
		}
		if cand.s.lastUsedAt.IsZero() || now.Sub(cand.s.lastUsedAt) < m.idleSleepTimeout ||
			(!cand.s.sleepBusyUntil.IsZero() && now.Before(cand.s.sleepBusyUntil)) ||
			!cand.s.isResumable(cand.k.backend) {
			m.mu.Unlock()
			continue
		}

		toClose := cand.s.rpc
		onQuota := cand.s.onQuota
		cand.s.rpc = nil
		cand.s.sleeping = true
		cand.s.sleepClosing = true
		cand.s.busy = true
		cancelGrace := make(chan struct{})
		var cancelOnce sync.Once
		cand.s.cancel = func() {
			cancelOnce.Do(func() { close(cancelGrace) })
		}
		done := make(chan struct{})
		cand.s.finished = done
		m.mu.Unlock()

		closeRPCWithClaudeDrainGrace(toClose, idleSleepExitGrace, cancelGrace, onQuota)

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

func takeSweepProcSnapshot(custom func() ([]proctrack.Proc, error)) (procs []proctrack.Proc, supported bool, snapErr error, checkOSZombie bool) {
	if custom != nil {
		list, err := custom()
		return list, true, err, false
	}
	if !proctrack.Supported {
		return nil, false, nil, false
	}
	list, err := proctrack.Snapshot()
	return list, true, err, true
}

// hasActiveChildWork reports whether rootPID has any live descendant process other than
// identifiable long-lived CLI helpers (mcp, mcp-server, language-server, lsp, fsmonitor,
// gitstatusd) or internal coder-CLI startup helpers spawned within 30s of server start.
// Helper descendants are always traversed too so user work spawned under an MCP/helper
// server still blocks sleeping, and any descendant with unreadable/empty Args blocks sleep.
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
	rootProc := byPID[rootPID]
	serverStart := fallbackStart
	if !rootProc.Start.IsZero() {
		serverStart = rootProc.Start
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
		if isKnownCoderHelper(p) || isStartupCoderHelper(p, rootProc, serverStart) {
			// Only the identifiable helper node itself is exempted; inspect all descendants
			// beneath it so user tasks spawned by an MCP server or startup worker block sleep.
			queue = append(queue, children[p.PID]...)
			continue
		}
		return true
	}
	return false
}

func isKnownCoderHelper(p proctrack.Proc) bool {
	// If command-line arguments could not be read, identity cannot be verified safely.
	if len(p.Args) == 0 {
		return false
	}
	exeBase := cleanExecutableBase(p.Args[0])
	if exeBase == "" || isShellExecutableBase(exeBase) {
		return false
	}
	if matchesHelperBinaryBase(exeBase) {
		return true
	}
	if exeBase == "git" {
		return gitSubcommand(p.Args) == "fsmonitor--daemon"
	}
	if target, ok := helperLauncherTarget(exeBase, p.Args); ok {
		return matchesHelperEntrypoint(target)
	}
	return false
}

func isStartupCoderHelper(p, rootProc proctrack.Proc, serverStart time.Time) bool {
	if len(p.Args) == 0 || serverStart.IsZero() || p.Start.IsZero() {
		return false
	}
	delta := p.Start.Sub(serverStart)
	if delta < -2*time.Second || delta > helperStartupWindow {
		return false
	}
	exeBase := cleanExecutableBase(p.Args[0])
	if exeBase == "" || isShellExecutableBase(exeBase) {
		return false
	}
	if isLaunchedNativeCoderServer(exeBase, p, rootProc) {
		return true
	}
	if strings.HasSuffix(exeBase, "-helper") || strings.HasSuffix(exeBase, "_helper") {
		return true
	}
	// No "muse-" here: Muse Code starts no helper of that name, and the one `muse-*` process there
	// is, the launcher's `muse-bin-<version> acp`, is exempted above by its verified relationship.
	for _, prefix := range []string{"codex-", "claude-", "agy-", "grok-", "copilot-"} {
		if strings.HasPrefix(exeBase, prefix) {
			return true
		}
	}
	return false
}

// isLaunchedNativeCoderServer recognizes the narrow launcher -> native-server relationship (for
// example `node codex.js app-server` directly spawning native `codex app-server`, or Muse Code's
// shell launcher `muse acp ...` starting its versioned `muse-bin-<version> acp ...`), without
// exempting descendants merely because they share an interpreter or executable basename.
func isLaunchedNativeCoderServer(exeBase string, p, rootProc proctrack.Proc) bool {
	backend := exeBase
	switch {
	case exeBase == "codex", exeBase == "claude", exeBase == "agy", exeBase == "grok", exeBase == "copilot", exeBase == "muse":
	case isMuseNativeBinaryBase(exeBase):
		backend = "muse"
	default:
		return false
	}
	if rootProc.PID <= 0 || p.PPID != rootProc.PID || len(rootProc.Args) == 0 {
		return false
	}
	rootExe := cleanExecutableBase(rootProc.Args[0])
	var (
		target        string
		rootCoderArgs []string
		ok            bool
	)
	switch {
	case rootExe == "node" || rootExe == "nodejs" || rootExe == "bun" || rootExe == "deno":
		target, rootCoderArgs, ok = launcherTargetAndArgs(rootExe, rootProc.Args)
		ok = ok && matchesCoderLauncherScript(target, backend)
	case backend == "muse":
		rootCoderArgs, ok = museLauncherArgs(rootExe, rootProc.Args)
	}
	if !ok {
		return false
	}
	return hasCoderServerModeArgs(backend, p.Args[1:]) && hasCoderServerModeArgs(backend, rootCoderArgs)
}

// isMuseNativeBinaryBase recognizes the binary Muse Code's launcher installs beside itself and
// starts: `muse-bin-<version>` (seen as muse-bin-1.5.5-R11585.1).
func isMuseNativeBinaryBase(exeBase string) bool {
	return len(exeBase) > len("muse-bin-") && strings.HasPrefix(exeBase, "muse-bin-")
}

// museLauncherArgs returns the arguments Muse Code's launcher was started with: the launcher is
// a bash script named `muse`, so its process is `muse <args>` or `bash [options] <path>/muse
// <args>`. A shell that runs anything else (`bash -c ...`, another script) is not it.
func museLauncherArgs(rootExe string, rootArgs []string) ([]string, bool) {
	if rootExe == "muse" {
		return rootArgs[1:], true
	}
	if !isShellExecutableBase(rootExe) {
		return nil, false
	}
	for i := 1; i < len(rootArgs); i++ {
		a := strings.TrimSpace(rootArgs[i])
		if a == "" {
			continue
		}
		if strings.HasPrefix(a, "-") {
			// A shell given its commands (`-c`) or reading them from its input (`-s`) runs no
			// launcher script; neither is assumed after `--`.
			if a == "--" || (!strings.HasPrefix(a, "--") && strings.ContainsAny(a, "cs")) {
				return nil, false
			}
			continue
		}
		if cleanExecutableBase(a) != "muse" {
			return nil, false
		}
		return rootArgs[i+1:], true
	}
	return nil, false
}

func launcherTargetAndArgs(exeBase string, args []string) (target string, rest []string, ok bool) {
	if len(args) < 2 {
		return "", nil, false
	}
	switch exeBase {
	case "node", "nodejs", "bun":
		for i := 1; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "" {
				continue
			}
			if a == "--" {
				if i+1 < len(args) {
					return strings.TrimSpace(args[i+1]), args[i+2:], true
				}
				return "", nil, false
			}
			if strings.HasPrefix(a, "-") {
				switch a {
				case "-e", "--eval", "-p", "--print":
					return "", nil, false
				case "-r", "--require", "--import", "--loader", "--experimental-loader", "-C", "--conditions":
					i++
				}
				continue
			}
			return a, args[i+1:], true
		}
	case "deno":
		for i := 1; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "" || strings.HasPrefix(a, "-") {
				continue
			}
			if a == "run" {
				for j := i + 1; j < len(args); j++ {
					b := strings.TrimSpace(args[j])
					if b == "" || strings.HasPrefix(b, "-") {
						continue
					}
					return b, args[j+1:], true
				}
			}
			return "", nil, false
		}
	}
	return "", nil, false
}

func matchesCoderLauncherScript(target, backend string) bool {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(target), `\`, "/"))
	if norm == "" {
		return false
	}
	base := norm
	if idx := strings.LastIndexByte(base, '/'); idx >= 0 {
		base = base[idx+1:]
	}
	for _, ext := range []string{".mjs", ".cjs", ".js", ".ts"} {
		base = strings.TrimSuffix(base, ext)
	}
	if base == backend {
		return true
	}
	switch base {
	case "cli", "index", "main", "bin":
		for _, seg := range strings.Split(norm, "/") {
			switch backend {
			case "codex":
				if seg == "codex" {
					return true
				}
			case "claude":
				if seg == "claude" || seg == "claude-code" {
					return true
				}
			case "agy":
				if seg == "agy" || seg == "antigravity" || seg == "antigravity-cli" {
					return true
				}
			case "grok":
				if seg == "grok" {
					return true
				}
			case "copilot":
				if seg == "copilot" {
					return true
				}
			}
		}
	}
	return false
}

func hasCoderServerModeArgs(backend string, args []string) bool {
	switch backend {
	case "codex":
		return firstCoderPositional(args, "-c", "--config", "-m", "--model", "-p", "--profile", "-C", "--cd", "-i", "--image", "--enable", "--disable") == "app-server"
	case "grok":
		pos := coderPositionals(args, 2, "-m", "--model", "-C", "--cd", "--cwd")
		return len(pos) == 2 && pos[0] == "agent" && pos[1] == "stdio"
	case "copilot":
		for _, a := range args {
			t := strings.TrimSpace(a)
			if t == "--" {
				break
			}
			if t == "--acp" {
				return true
			}
		}
		return false
	case "muse":
		// `muse acp -c key=value ...` is the form the CLI takes; the settings before the subcommand
		// (`muse -c key=value acp`) are read the same way. `serve` and the other subcommands are not
		// the stdio server.
		return firstCoderPositional(args, "-c", "--config", "--preset", "--provider", "--model", "--contributor-mode", "--sandbox-network") == "acp"
	case "agy":
		if firstCoderPositional(args, "-m", "--model", "--cwd") == "acp" {
			return true
		}
		return hasFlagValue(args, "--input-format", "stream-json") && hasFlagValue(args, "--output-format", "stream-json")
	case "claude":
		return hasFlagValue(args, "--input-format", "stream-json") && hasFlagValue(args, "--output-format", "stream-json")
	default:
		return false
	}
}

func firstCoderPositional(args []string, valueFlags ...string) string {
	pos := coderPositionals(args, 1, valueFlags...)
	if len(pos) == 0 {
		return ""
	}
	return pos[0]
}

func coderPositionals(args []string, limit int, valueFlags ...string) []string {
	var out []string
	for i := 0; i < len(args) && len(out) < limit; i++ {
		a := strings.TrimSpace(args[i])
		if a == "" {
			continue
		}
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") {
			for _, vf := range valueFlags {
				if a == vf {
					i++
					break
				}
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

func hasFlagValue(args []string, flag, want string) bool {
	prefix := flag + "="
	for i := 0; i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		if a == "--" {
			return false
		}
		if a == flag {
			return i+1 < len(args) && strings.TrimSpace(args[i+1]) == want
		}
		if strings.HasPrefix(a, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(a, prefix)) == want
		}
	}
	return false
}

func cleanExecutableBase(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.LastIndexAny(s, `/\`); idx >= 0 {
		s = s[idx+1:]
	}
	s = strings.ToLower(strings.TrimSpace(s))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		s = strings.TrimSuffix(s, ext)
	}
	return s
}

func isShellExecutableBase(exeBase string) bool {
	switch exeBase {
	case "sh", "bash", "zsh", "dash", "ksh", "fish", "csh", "tcsh", "pwsh", "powershell", "cmd":
		return true
	default:
		return false
	}
}

func gitSubcommand(args []string) string {
	for i := 1; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if arg == "" {
			continue
		}
		if arg == "--" {
			if i+1 < len(args) {
				return strings.ToLower(strings.TrimSpace(args[i+1]))
			}
			return ""
		}
		if strings.HasPrefix(arg, "-") {
			switch arg {
			case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env":
				i++
			}
			continue
		}
		return strings.ToLower(arg)
	}
	return ""
}

func helperLauncherTarget(exeBase string, args []string) (string, bool) {
	if len(args) < 2 {
		return "", false
	}
	switch {
	case exeBase == "node" || exeBase == "nodejs" || exeBase == "bun":
		for i := 1; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "" {
				continue
			}
			if a == "--" {
				if i+1 < len(args) {
					return strings.TrimSpace(args[i+1]), true
				}
				return "", false
			}
			if strings.HasPrefix(a, "-") {
				switch a {
				case "-e", "--eval", "-p", "--print":
					return "", false
				case "-r", "--require", "--import", "--loader", "--experimental-loader", "-C", "--conditions":
					i++
				}
				continue
			}
			return a, true
		}
	case exeBase == "deno":
		for i := 1; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "" || strings.HasPrefix(a, "-") {
				continue
			}
			if a == "lsp" {
				return "deno-lsp", true
			}
			if a == "run" {
				for j := i + 1; j < len(args); j++ {
					b := strings.TrimSpace(args[j])
					if b == "" || strings.HasPrefix(b, "-") {
						continue
					}
					return b, true
				}
			}
			return "", false
		}
	case exeBase == "npx" || exeBase == "bunx" || exeBase == "uvx" || exeBase == "pipx":
		for i := 1; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "" {
				continue
			}
			if a == "--" {
				if i+1 < len(args) {
					return strings.TrimSpace(args[i+1]), true
				}
				return "", false
			}
			if strings.HasPrefix(a, "-") {
				switch a {
				case "-p", "--package", "--from":
					if i+1 < len(args) {
						pkg := strings.TrimSpace(args[i+1])
						if matchesHelperEntrypoint(pkg) {
							return pkg, true
						}
						i++
					}
				}
				continue
			}
			return a, true
		}
	case exeBase == "python" || exeBase == "python3" || strings.HasPrefix(exeBase, "python3."):
		for i := 1; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "" {
				continue
			}
			if a == "--" {
				if i+1 < len(args) {
					return strings.TrimSpace(args[i+1]), true
				}
				return "", false
			}
			if a == "-c" {
				return "", false
			}
			if a == "-m" {
				if i+1 < len(args) {
					return strings.TrimSpace(args[i+1]), true
				}
				return "", false
			}
			if strings.HasPrefix(a, "-") {
				if a == "-W" || a == "-X" {
					i++
				}
				continue
			}
			return a, true
		}
	}
	return "", false
}

func matchesHelperEntrypoint(target string) bool {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(target), `\`, "/"))
	if norm == "" {
		return false
	}
	base := norm
	if idx := strings.LastIndexByte(base, '/'); idx >= 0 {
		base = base[idx+1:]
	}
	for _, ext := range []string{".mjs", ".cjs", ".js", ".ts", ".py", ".exe"} {
		base = strings.TrimSuffix(base, ext)
	}
	if base == "" ||
		strings.HasPrefix(base, "test_") || strings.HasPrefix(base, "test-") ||
		strings.HasSuffix(base, "_test") || strings.HasSuffix(base, "-test") ||
		strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".spec") {
		return false
	}
	if matchesExplicitHelperServerName(base) {
		return true
	}
	if strings.HasPrefix(norm, "@modelcontextprotocol/") || strings.Contains(norm, "/@modelcontextprotocol/") {
		return true
	}
	switch base {
	case "index", "main", "cli", "server", "stdio", "bin":
		parts := strings.Split(norm, "/")
		for i := len(parts) - 2; i >= 0 && i >= len(parts)-4; i-- {
			if matchesExplicitHelperServerName(parts[i]) {
				return true
			}
		}
	}
	return false
}

func matchesExplicitHelperServerName(lower string) bool {
	tokens := tokenizeAlnumSegments(lower)
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		switch tok {
		case "modelcontextprotocol",
			"languageserver",
			"langserver",
			"tsserver",
			"gopls",
			"clangd",
			"pylsp",
			"pyright",
			"gitstatusd",
			"lsp":
			return true
		}
	}
	return hasContiguousTokens(tokens, "mcp", "server") ||
		hasContiguousTokens(tokens, "language", "server") ||
		hasContiguousTokens(tokens, "rust", "analyzer") ||
		hasContiguousTokens(tokens, "fsmonitor", "daemon")
}

func matchesHelperBinaryBase(exeBase string) bool {
	if matchesExplicitHelperServerName(exeBase) {
		return true
	}
	if exeBase == "fsmonitor" || strings.HasPrefix(exeBase, "fsmonitor-") || strings.HasPrefix(exeBase, "fsmonitor_") {
		return true
	}
	return hasExactTokenSegment(exeBase, "mcp")
}

func tokenizeAlnumSegments(lower string) []string {
	var tokens []string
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
			tokens = append(tokens, lower[start:i])
			start = -1
		}
	}
	return tokens
}

func hasContiguousTokens(tokens []string, first, second string) bool {
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] == first && tokens[i+1] == second {
			return true
		}
	}
	return false
}

func hasExactTokenSegment(lower, want string) bool {
	for _, tok := range tokenizeAlnumSegments(lower) {
		if tok == want {
			return true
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
