// Package codersessions owns the coding CLIs' sessions: one process per session, talking JSON
// lines over stdin and stdout (`codex app-server`, `agy acp`, `grok agent stdio`, `claude -p` with
// JSON streams).
// It reads no screen: only what the CLIs report over an interface made for a host program, and
// Codex's rollout files for its usage.
package codersessions

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
)

// ErrScopeBusy is returned when a scope already has a turn running for the requested backend.
var ErrScopeBusy = errors.New("coder is already handling a task in this scope")

type key struct{ scope, backend string }
type session struct {
	rpc            *rpc
	idMu           sync.Mutex
	id, cwd, model string
	command        string
	env            []string
	bypass, busy   bool
	cancel         context.CancelFunc
	finished       chan struct{}
	// Codex's usage reader survives a server restart and counts only new responses.
	usage         *CodexUsageReader
	protocolUsage bool
	tokenTotal    int64
	// Claude Code: whether the session is on disk (reopened with --resume).
	resumable bool
	// seeded is true when s.id was seeded from Request.SessionID on a cold start for this turn.
	seeded bool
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
	mu     sync.Mutex
	items  map[key]*session
	closed bool
}

// SessionID returns the active backend session/thread ID for (scope, backend), or "" if none.
func (m *Sessions) SessionID(scope, backend string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.items[key{scope, backend}]; s != nil {
		return s.sessionID()
	}
	return ""
}

func (m *Sessions) Run(ctx context.Context, scope string, req Request) (output string, err error) {
	switch req.Backend {
	case "codex", "claude", "agy", "grok":
	default:
		return "", fmt.Errorf("unsupported coder: %s", req.Backend)
	}
	if scope == "" {
		return "", fmt.Errorf("coder session requires a scope")
	}
	k := key{scope, req.Backend}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return "", fmt.Errorf("coder runtime is closed")
	}
	if m.items == nil {
		m.items = map[key]*session{}
	}
	s := m.items[k]
	if s != nil && s.busy {
		m.mu.Unlock()
		return "", ErrScopeBusy
	}
	envKey := canonicalEnv(req.Env)
	// A server this task does not go on with is closed once the lock is released: closing waits
	// for the process, and the other scopes' sessions must not wait with it. The session is busy
	// by then, so nothing else starts in it meanwhile.
	var old *rpc
	if s != nil && s.cwd != req.CWD {
		old = s.rpc
		delete(m.items, k)
		s = nil
	}
	if s == nil {
		s = &session{
			cwd:     req.CWD,
			command: req.Command,
			env:     envKey,
			bypass:  req.BypassApprovals,
		}
		m.items[k] = s
	}
	if s.rpc != nil && (s.rpc.ended() || s.bypass != req.BypassApprovals || s.command != req.Command || !slices.Equal(s.env, envKey)) {
		old = s.rpc
		s.rpc = nil
	}
	if s.sessionID() == "" && s.rpc == nil {
		if seededID := strings.TrimSpace(req.SessionID); seededID != "" {
			s.setID(seededID)
			s.seeded = true
			if req.Backend == "claude" {
				s.resumable = true
			}
		}
	}
	s.bypass = req.BypassApprovals
	s.command = req.Command
	s.env = envKey
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.finished = make(chan struct{})
	s.busy = true
	m.mu.Unlock()
	if old != nil {
		old.close()
	}
	started := time.Now()
	run := coderusage.Run{Backend: req.Backend}
	var quota *coderusage.Quota
	keepWarm := false
	defer func() {
		if id := s.sessionID(); id != "" {
			reportSession(req, id)
		}
		if req.Report != nil {
			run.DurationMs = time.Since(started).Milliseconds()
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
		s.seeded = false
		cancel()
		close(s.finished)
		s.busy = false
		m.mu.Unlock()
	}()
	switch req.Backend {
	case "codex":
		output, run, quota, keepWarm, err = s.codex(ctx, req)
	case "claude":
		output, run, quota, err = s.claude(ctx, req)
	case "agy":
		output, run, keepWarm, err = s.agy(ctx, req)
	case "grok":
		output, run, keepWarm, err = s.grok(ctx, req)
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
	if all {
		m.closed = true
	}
	var wait []chan struct{}
	// The idle servers are closed once the lock is released (see Run), all at once: each close
	// waits for its process.
	var idle []*rpc
	for k, s := range m.items {
		if all || k.scope == scope {
			if s.busy {
				s.cancel()
				wait = append(wait, s.finished)
			} else if s.rpc != nil {
				idle = append(idle, s.rpc)
			}
			delete(m.items, k)
		}
	}
	m.mu.Unlock()
	var closing sync.WaitGroup
	for _, r := range idle {
		closing.Add(1)
		go func(r *rpc) {
			defer closing.Done()
			r.close()
		}(r)
	}
	closing.Wait()
	for _, done := range wait {
		<-done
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
	return req.Ask(ctx, q)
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
