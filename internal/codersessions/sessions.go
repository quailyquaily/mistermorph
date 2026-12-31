// Package codersessions owns the coding CLIs' sessions: one process per session, talking JSON
// lines over stdin and stdout (`codex app-server`, `agy` with `stream-json` streams, `grok agent stdio`,
// `copilot --acp --disable-builtin-mcps`, `muse acp`, `claude -p` with JSON streams; `agy acp` is retained in code).
// It reads no screen: only what the CLIs report over an interface made for a host program, and
// Codex's rollout files for its usage.
package codersessions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
)

// ErrScopeBusy is returned when a scope already has a turn running for the requested backend
// and working directory.
var ErrScopeBusy = errors.New("coder is already handling a task in this scope")

type key struct{ scope, backend, cwd string }
type session struct {
	rpc            *rpc
	idMu           sync.Mutex
	id, cwd, model string
	cwdInfo        os.FileInfo
	command        string
	env            []string
	bypass, busy   bool
	useAgyACP      bool
	// agy stream-json: the model asked of the CLI when the stream names none (agy_stream.go).
	agyModels agyModelProbes
	cancel    context.CancelFunc
	finished  chan struct{}
	// Codex's usage reader survives a server restart and counts only new responses.
	usage         *CodexUsageReader
	protocolUsage bool
	tokenTotal    int64
	// Claude Code / headless Agy: whether the session is on disk (reopened with --resume / --conversation).
	resumable bool
	// Grok / Agy ACP: whether initialize advertised session/resume or session/load.
	acpCanReopen   bool
	lastUsedAt     time.Time
	sleeping       bool
	sleepClosing   bool
	waking         bool
	sleepBusyUntil time.Time
	// onQuota is the most recent wrapped Quota callback for a warm Claude process so trailing
	// rate_limit_event frames buffered between tasks are still emitted if the idle process closes.
	onQuota func(coderusage.Quota)
}

func (s *session) setID(id string) {
	s.idMu.Lock()
	s.id = id
	s.idMu.Unlock()
}

func (s *session) sessionID() string {
	s.idMu.Lock()
	id := s.id
	s.idMu.Unlock()
	return id
}

func (s *session) resetCodexThread() {
	s.setID("")
	s.model = ""
	s.usage = nil
	s.tokenTotal = 0
	s.protocolUsage = false
}

type Sessions struct {
	mu               sync.Mutex
	items            map[key]*session
	draining         map[*session]string
	callbackGIDs     map[int64]int
	closed           bool
	idleSleepTimeout time.Duration
	sweepInterval    time.Duration
	sweepStop        chan struct{}
	sweepDone        chan struct{}
	clock            func() time.Time
	procSnapshot     func() ([]proctrack.Proc, error)
}

// IsClosed reports whether Close has been called on m.
func (m *Sessions) IsClosed() bool {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	return closed
}

// ActiveCWDs returns the deduplicated, sorted working directories of currently busy sessions.
func (m *Sessions) ActiveCWDs() []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	add := func(s *session) {
		if s == nil || !s.busy {
			return
		}
		cwd := strings.TrimSpace(s.cwd)
		if cwd == "" || seen[cwd] {
			return
		}
		seen[cwd] = true
		out = append(out, cwd)
	}
	for _, s := range m.items {
		add(s)
	}
	for s := range m.draining {
		add(s)
	}
	sort.Strings(out)
	return out
}

func (m *Sessions) enterCallback() int64 {
	gid := currentGoroutineID()
	if gid == 0 {
		return 0
	}
	m.mu.Lock()
	if m.callbackGIDs == nil {
		m.callbackGIDs = map[int64]int{}
	}
	m.callbackGIDs[gid]++
	m.mu.Unlock()
	return gid
}

func (m *Sessions) leaveCallback(gid int64) {
	if gid == 0 {
		return
	}
	m.mu.Lock()
	if n := m.callbackGIDs[gid] - 1; n > 0 {
		m.callbackGIDs[gid] = n
	} else {
		delete(m.callbackGIDs, gid)
	}
	m.mu.Unlock()
}

func (m *Sessions) noteProcessStarted(s *session) {
	if m == nil || s == nil {
		return
	}
	m.mu.Lock()
	s.sleeping = false
	s.sleepBusyUntil = time.Time{}
	s.lastUsedAt = m.nowLocked()
	m.mu.Unlock()
}

func (m *Sessions) wrapCallbacksForSession(req Request, s *session) Request {
	origProcess := req.Process
	req.Process = func(pid int) {
		m.noteProcessStarted(s)
		if origProcess != nil {
			origProcess(pid)
		}
	}
	return m.wrapCallbacks(req)
}

func (m *Sessions) wrapCallbacks(req Request) Request {
	if req.Stream != nil {
		orig := req.Stream
		req.Stream = func(ev Event) {
			gid := m.enterCallback()
			defer m.leaveCallback(gid)
			orig(ev)
		}
	}
	if req.Process != nil {
		orig := req.Process
		req.Process = func(pid int) {
			gid := m.enterCallback()
			defer m.leaveCallback(gid)
			orig(pid)
		}
	}
	if req.Session != nil {
		orig := req.Session
		req.Session = func(id string) {
			gid := m.enterCallback()
			defer m.leaveCallback(gid)
			orig(id)
		}
	}
	if req.Quota != nil {
		orig := req.Quota
		req.Quota = func(quota coderusage.Quota) {
			gid := m.enterCallback()
			defer m.leaveCallback(gid)
			orig(quota)
		}
	}
	if req.Report != nil {
		orig := req.Report
		req.Report = func(run coderusage.Run, quota *coderusage.Quota) {
			gid := m.enterCallback()
			defer m.leaveCallback(gid)
			orig(run, quota)
		}
	}
	if req.Progress != nil {
		orig := req.Progress
		req.Progress = func(step string) {
			gid := m.enterCallback()
			defer m.leaveCallback(gid)
			orig(step)
		}
	}
	if req.Note != nil {
		orig := req.Note
		req.Note = func(text string) {
			gid := m.enterCallback()
			defer m.leaveCallback(gid)
			orig(text)
		}
	}
	if req.Ask != nil {
		orig := req.Ask
		req.Ask = func(ctx context.Context, q Question) (Answer, error) {
			gid := m.enterCallback()
			defer m.leaveCallback(gid)
			return orig(ctx, q)
		}
	}
	return req
}

// SessionID returns the active backend session/thread ID for (scope, backend), or "" if none.
func (m *Sessions) SessionID(scope, backend string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.items {
		if k.scope == scope && k.backend == backend && s != nil {
			if id := s.sessionID(); id != "" {
				return id
			}
		}
	}
	return ""
}

func (m *Sessions) Run(ctx context.Context, scope string, req Request) (output string, err error) {
	switch req.Backend {
	case "codex", "claude", "agy", "grok", "copilot", "muse":
	default:
		return "", fmt.Errorf("unsupported coder: %s", req.Backend)
	}
	if scope == "" {
		return "", fmt.Errorf("coder session requires a scope")
	}
	cwdInfo, err := prepareSessionCWD(&req)
	if err != nil {
		return "", err
	}
	keyCWD := ""
	if req.PerCWD {
		keyCWD = req.CWD
	}
	k := key{scope, req.Backend, keyCWD}
	m.mu.Lock()
	var s *session
	queuedOnWake := false
	for {
		if m.closed {
			m.mu.Unlock()
			return "", fmt.Errorf("coder runtime is closed")
		}
		if m.items == nil {
			m.items = map[key]*session{}
		}
		s = m.items[k]
		if s != nil && s.busy {
			if s.sleepClosing || s.waking || queuedOnWake {
				queuedOnWake = true
				wait := s.finished
				m.mu.Unlock()
				if wait != nil {
					select {
					case <-wait:
					case <-ctx.Done():
						return "", ctx.Err()
					}
				}
				m.mu.Lock()
				continue
			}
			m.mu.Unlock()
			return "", ErrScopeBusy
		}
		break
	}
	envKey := canonicalEnv(req.Env)
	// A server this task does not go on with is closed once the lock is released: closing waits
	// for the process, and the other scopes' sessions must not wait with it. The session is busy
	// by then, so nothing else starts in it meanwhile.
	var old *rpc
	var oldQuota func(coderusage.Quota)
	if s != nil && req.Backend == "claude" {
		oldQuota = s.onQuota
	}
	if s != nil && !sameCWD(s.cwd, s.cwdInfo, req.CWD, cwdInfo) {
		old = s.rpc
		delete(m.items, k)
		s = nil
	}
	if s == nil {
		s = &session{
			cwd:       req.CWD,
			cwdInfo:   cwdInfo,
			command:   req.Command,
			env:       envKey,
			bypass:    req.BypassApprovals,
			useAgyACP: req.agyACP,
		}
		m.items[k] = s
	}
	if s.rpc != nil && (s.rpc.ended() || s.bypass != req.BypassApprovals || s.useAgyACP != req.agyACP || s.command != req.Command || !slices.Equal(s.env, envKey)) {
		old = s.rpc
		s.rpc = nil
		s.acpCanReopen = false
	} else if s.useAgyACP != req.agyACP {
		s.acpCanReopen = false
	}
	s.bypass = req.BypassApprovals
	s.useAgyACP = req.agyACP
	s.command = req.Command
	s.env = envKey
	req = m.wrapCallbacksForSession(req, s)
	if req.Backend == "claude" && req.Quota != nil {
		s.onQuota = req.Quota
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.finished = make(chan struct{})
	s.waking = s.sleeping
	s.lastUsedAt = m.nowLocked()
	s.busy = true
	m.ensureSweeperLocked()
	m.mu.Unlock()
	if old != nil {
		closeRPCWithClaudeDrain(old, oldQuota)
	}
	started := m.now()
	run := coderusage.Run{Backend: req.Backend}
	var quota *coderusage.Quota
	keepWarm := false
	defer func() {
		if id := s.sessionID(); id != "" {
			reportSession(req, id)
		}
		if req.Report != nil {
			run.DurationMs = m.now().Sub(started).Milliseconds()
			req.Report(run, quota)
		}
		var toClose *rpc
		if s.rpc != nil && (((err != nil || ctx.Err() != nil) && !keepWarm) || s.rpc.ended()) {
			toClose = s.rpc
			s.rpc = nil
		}
		if toClose != nil {
			toClose.close()
		}
		// Final check under lock: if Reset/Close removed this session while it was finishing,
		// close the warm process outside m.mu before signaling s.finished so stop() waits for it.
		m.mu.Lock()
		var extraClose *rpc
		if s.rpc != nil && (m.closed || m.items[k] != s || s.rpc.ended()) {
			extraClose = s.rpc
			s.rpc = nil
		}
		if extraClose != nil {
			m.mu.Unlock()
			extraClose.close()
			m.mu.Lock()
		}
		s.lastUsedAt = m.nowLocked()
		if s.rpc != nil {
			s.sleeping = false
		}
		s.waking = false
		delete(m.draining, s)
		cancel()
		done := s.finished
		s.finished = nil
		if done != nil {
			close(done)
		}
		s.busy = false
		m.mu.Unlock()
	}()
	switch req.Backend {
	case "codex":
		output, run, quota, keepWarm, err = s.codex(ctx, req)
	case "claude":
		output, run, quota, err = s.claude(ctx, req)
	case "agy":
		if req.agyACP {
			output, run, keepWarm, err = s.agyACP(ctx, req)
		} else {
			output, run, err = s.agyStream(ctx, req)
		}
	case "grok":
		output, run, keepWarm, err = s.grok(ctx, req)
	case "copilot":
		output, run, keepWarm, err = s.copilot(ctx, req)
	case "muse":
		output, run, keepWarm, err = s.muse(ctx, req)
	default:
		// Checked above: a backend this switch does not know never runs as another one.
		err = fmt.Errorf("unsupported coder: %s", req.Backend)
	}
	return
}
func (m *Sessions) Reset(scope string) {
	m.stop(scope, false)
}
func (m *Sessions) Close() {
	m.stop("", true)
}
func (m *Sessions) stop(scope string, all bool) {
	m.mu.Lock()
	var sweepDone chan struct{}
	if all {
		m.closed = true
		sweepDone = m.stopSweeperLocked()
	}
	var wait []chan struct{}
	// The idle servers are closed once the lock is released (see Run), all at once: each close
	// waits for its process. When stop is called re-entrantly from inside any active turn
	// callback (Stream/OnEvent, Process/OnProcess, Ask, etc.), cancel and detach targeted
	// sessions without waiting on any busy session's finished channel: waiting would deadlock
	// either on the caller's own turn or across two concurrent callbacks closing each other.
	// Each busy turn's Run defer still reaps its server, and external callers still wait.
	type idleRPC struct {
		rpc     *rpc
		onQuota func(coderusage.Quota)
	}
	var idle []idleRPC
	callerGID := currentGoroutineID()
	reentrant := callerGID != 0 && m.callbackGIDs[callerGID] > 0
	for s, sScope := range m.draining {
		if all || sScope == scope {
			if !reentrant && s.finished != nil {
				wait = append(wait, s.finished)
			}
		}
	}
	for k, s := range m.items {
		if all || k.scope == scope {
			if s.busy {
				if s.cancel != nil {
					s.cancel()
				}
				if m.draining == nil {
					m.draining = map[*session]string{}
				}
				m.draining[s] = k.scope
				if !reentrant && s.finished != nil {
					wait = append(wait, s.finished)
				}
			} else if s.rpc != nil {
				idle = append(idle, idleRPC{rpc: s.rpc, onQuota: s.onQuota})
			}
			delete(m.items, k)
		}
	}
	if len(m.items) == 0 && sweepDone == nil {
		sweepDone = m.stopSweeperLocked()
	}
	m.mu.Unlock()
	var closing sync.WaitGroup
	for _, item := range idle {
		closing.Add(1)
		go func(item idleRPC) {
			defer closing.Done()
			closeRPCWithClaudeDrain(item.rpc, item.onQuota)
		}(item)
	}
	closing.Wait()
	for _, done := range wait {
		<-done
	}
	if !reentrant && sweepDone != nil {
		<-sweepDone
	}
}
func ask(ctx context.Context, req Request, q Question) (Answer, error) {
	if !req.CanAsk || req.Ask == nil {
		text := q.Text
		if len(q.Options) > 0 && !q.ChoicesOnly {
			text += " (options: " + strings.Join(q.Options, "; ") + ")"
		}
		return Answer{}, fmt.Errorf("coder needs a user answer: %s", text)
	}
	ans, err := req.Ask(ctx, q)
	if err == nil && ctx.Err() != nil {
		return ans, ctx.Err()
	}
	return ans, err
}

func currentGoroutineID() int64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	rest, ok := bytes.CutPrefix(buf[:n], []byte("goroutine "))
	if !ok {
		return 0
	}
	end := bytes.IndexByte(rest, ' ')
	if end <= 0 {
		return 0
	}
	id, err := strconv.ParseInt(string(rest[:end]), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}
func note(req Request, text string) {
	if req.Note != nil && text != "" {
		req.Note(text)
	}
}
func progress(req Request, text string) {
	if req.Progress != nil {
		req.Progress(text)
	}
}

// canonicalEnv normalizes the effective child environment (after stripping per-run proctrack
// tags) into a sorted KEY=VALUE slice so ordering or tag differences do not force restarts
// while any real variable change does.
func canonicalEnv(env []string) []string {
	effective := proctrack.WithoutTags(envOrProcess(env))
	values := make(map[string]string, len(effective))
	canonicalKey := make(map[string]string, len(effective))
	var raw []string
	for _, entry := range effective {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			raw = append(raw, entry)
			continue
		}
		nk := k
		if runtime.GOOS == "windows" {
			nk = strings.ToUpper(k)
		}
		values[nk] = v
		canonicalKey[nk] = k
	}
	keys := make([]string, 0, len(values))
	for nk := range values {
		keys = append(keys, nk)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys)+len(raw))
	for _, nk := range keys {
		out = append(out, canonicalKey[nk]+"="+values[nk])
	}
	if len(raw) > 0 {
		sort.Strings(raw)
		out = append(out, raw...)
	}
	return out
}

// prepareSessionCWD binds req.CWD to a single verified directory identity without re-resolving
// a caller-validated CWD to a different target. When req.CWDInfo is provided (e.g. from
// PathRoots validation), req.CWD must still resolve to itself and match req.CWDInfo via
// os.SameFile. Otherwise, req.CWD is resolved once and bound to its stat identity for start.
func prepareSessionCWD(req *Request) (os.FileInfo, error) {
	if req.CWD == "" {
		return nil, nil
	}
	if req.CWDInfo != nil {
		abs, err := filepath.Abs(filepath.Clean(req.CWD))
		if err != nil {
			return nil, fmt.Errorf("resolve coder cwd: %w", err)
		}
		if err := verifyBoundCWD(abs, req.CWDInfo); err != nil {
			return nil, err
		}
		req.CWD = abs
		return req.CWDInfo, nil
	}
	resolved, err := filepath.EvalSymlinks(req.CWD)
	if err != nil {
		return nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	abs, err := filepath.Abs(filepath.Clean(resolved))
	if err != nil {
		abs = filepath.Clean(resolved)
	}
	linfo, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("coder cwd %q changed during resolution", abs)
	}
	if !linfo.IsDir() {
		return nil, fmt.Errorf("coder cwd %q is not a directory", abs)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("resolve coder cwd: %w", err)
	}
	if !info.IsDir() || !os.SameFile(linfo, info) {
		return nil, fmt.Errorf("coder cwd %q changed during resolution", abs)
	}
	req.CWD = abs
	req.CWDInfo = info
	return info, nil
}

func verifyBoundCWD(abs string, expected os.FileInfo) error {
	linfo, err := os.Lstat(abs)
	if err != nil {
		return fmt.Errorf("verify coder cwd %q: %w", abs, err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("coder cwd %q is now a symlink", abs)
	}
	if !linfo.IsDir() {
		return fmt.Errorf("coder cwd %q is not a directory", abs)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("verify coder cwd %q: %w", abs, err)
	}
	resolvedAbs, err := filepath.Abs(filepath.Clean(resolved))
	if err != nil {
		resolvedAbs = filepath.Clean(resolved)
	}
	if resolvedAbs != abs {
		return fmt.Errorf("coder cwd %q changed realpath to %q", abs, resolvedAbs)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("verify coder cwd %q: %w", abs, err)
	}
	if !info.IsDir() || !os.SameFile(expected, info) || !os.SameFile(linfo, info) {
		return fmt.Errorf("coder cwd %q changed directory identity", abs)
	}
	return nil
}

func sameCWD(sessionCWD string, sessionInfo os.FileInfo, reqCWD string, reqInfo os.FileInfo) bool {
	if sessionCWD != reqCWD {
		return false
	}
	if reqCWD == "" {
		return sessionInfo == nil && reqInfo == nil
	}
	if sessionInfo == nil || reqInfo == nil {
		return false
	}
	return os.SameFile(sessionInfo, reqInfo)
}
