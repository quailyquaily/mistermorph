// Package gitexec runs server-managed Git commands with hardened flags, a sanitized environment,
// and a bounded priority semaphore. User- and agent-invoked shell commands do not go through this
// package.
package gitexec

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// DefaultMaxConcurrent is the process-wide concurrency cap for server-managed git subprocesses.
const DefaultMaxConcurrent = 6

// Priority orders waiting git commands when all semaphore slots are busy.
type Priority int

const (
	// PriorityBackground is for background scans and polling (ListWorktrees inspections, Canvas git context).
	PriorityBackground Priority = 1
	// PriorityNormal is the default tier for single interactive reads.
	PriorityNormal Priority = 2
	// PriorityHigh is for user-facing mutations and lifecycle steps (worktree create/remove/trust,
	// orchestration worktree provisioning, plugin clone/install/update/preview).
	PriorityHigh Priority = 3
)

type priorityContextKey struct{}

// WithPriority attaches a default git execution priority to ctx for downstream calls that do not
// specify Options.Priority explicitly.
func WithPriority(ctx context.Context, p Priority) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if !validPriority(p) {
		return ctx
	}
	return context.WithValue(ctx, priorityContextKey{}, p)
}

// PriorityFromContext returns the Priority stored on ctx, or PriorityNormal if none is set.
func PriorityFromContext(ctx context.Context) Priority {
	if ctx != nil {
		if p, ok := ctx.Value(priorityContextKey{}).(Priority); ok && validPriority(p) {
			return p
		}
	}
	return PriorityNormal
}

func validPriority(p Priority) bool {
	switch p {
	case PriorityBackground, PriorityNormal, PriorityHigh:
		return true
	default:
		return false
	}
}

func resolvePriority(ctx context.Context, explicit Priority) Priority {
	if validPriority(explicit) {
		return explicit
	}
	return PriorityFromContext(ctx)
}

// Options configures one git subprocess invocation.
type Options struct {
	// Dir sets cmd.Dir when non-empty.
	Dir string
	// Env overrides the child environment when non-nil. When nil, DefaultEnv() is used (stripping
	// ambient GIT_* repository/worktree overrides from os.Environ()). In both cases
	// GIT_TERMINAL_PROMPT=0 is enforced.
	Env []string
	// Args are passed after the mandatory "-c core.quotepath=false -c core.fsmonitor=false" prefix.
	Args []string
	// Priority selects the semaphore queue tier; 0 falls back to PriorityFromContext(ctx)
	// (defaulting to PriorityNormal).
	Priority Priority
	// Combined merges stdout and stderr into Result.Combined in execution order, matching
	// exec.Cmd.CombinedOutput.
	Combined bool
}

// Result holds captured output and exit status from a git command.
type Result struct {
	Stdout   string
	Stderr   string
	Combined string
	ExitCode int
}

var strippedAmbientGitVars = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_INDEX_FILE":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_COMMON_DIR":                   true,
	"GIT_CEILING_DIRECTORIES":          true,
	"GIT_DISCOVERY_ACROSS_FILESYSTEM":  true,
	"GIT_PREFIX":                       true,
	"GIT_SUPER_PREFIX":                 true,
	"GIT_NAMESPACE":                    true,
	"GIT_QUARANTINE_PATH":              true,
}

// HardenedArgs prepends mandatory safety configuration overrides before subcommand arguments.
func HardenedArgs(args []string) []string {
	out := make([]string, 0, 4+len(args))
	out = append(out, "-c", "core.quotepath=false", "-c", "core.fsmonitor=false")
	out = append(out, args...)
	return out
}

// DefaultEnv returns os.Environ() with ambient GIT_* repository/discovery overrides stripped and
// GIT_TERMINAL_PROMPT=0 enforced.
func DefaultEnv() []string {
	return SanitizeEnv(os.Environ())
}

// SanitizeEnv returns base with ambient GIT_* repository/discovery overrides stripped and
// GIT_TERMINAL_PROMPT=0 enforced.
func SanitizeEnv(base []string) []string {
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(k)
		if strippedAmbientGitVars[upper] || upper == "GIT_TERMINAL_PROMPT" {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0")
}

// EnforceNonInteractiveEnv preserves an explicit caller environment while guaranteeing
// GIT_TERMINAL_PROMPT=0.
func EnforceNonInteractiveEnv(custom []string) []string {
	out := make([]string, 0, len(custom)+1)
	for _, kv := range custom {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(k, "GIT_TERMINAL_PROMPT") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0")
}

// Runner executes git commands under a bounded priority semaphore.
//
// Each Run call acquires one slot exclusively for the lifetime of a single git child process and
// releases it before returning, avoiding re-entrant acquisition deadlocks.
type Runner struct {
	sem    *prioritySemaphore
	binary string
}

// NewRunner creates a Runner with the given concurrency limit (defaulting to DefaultMaxConcurrent
// when maxConcurrent <= 0).
func NewRunner(maxConcurrent int) *Runner {
	if maxConcurrent <= 0 {
		maxConcurrent = DefaultMaxConcurrent
	}
	return &Runner{
		sem:    newPrioritySemaphore(maxConcurrent),
		binary: "git",
	}
}

var defaultRunner = NewRunner(DefaultMaxConcurrent)

// Run executes a git command using the process-wide default Runner.
func Run(ctx context.Context, opts Options) (Result, error) {
	return defaultRunner.Run(ctx, opts)
}

// Run executes a single git command once a priority semaphore slot is acquired.
func (r *Runner) Run(ctx context.Context, opts Options) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if r == nil {
		r = defaultRunner
	}

	prio := resolvePriority(ctx, opts.Priority)
	release, err := r.sem.acquire(ctx, prio)
	if err != nil {
		return Result{}, err
	}
	defer release()

	bin := r.binary
	if bin == "" {
		bin = "git"
	}
	cmd := exec.CommandContext(ctx, bin, HardenedArgs(opts.Args)...)
	cmd.Dir = opts.Dir
	if opts.Env == nil {
		cmd.Env = DefaultEnv()
	} else {
		cmd.Env = EnforceNonInteractiveEnv(opts.Env)
	}

	var res Result
	if opts.Combined {
		var combined bytes.Buffer
		cmd.Stdout = &combined
		cmd.Stderr = &combined
		err = cmd.Run()
		res.Combined = combined.String()
		res.Stdout = res.Combined
	} else {
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err = cmd.Run()
		res.Stdout = stdout.String()
		res.Stderr = stderr.String()
	}

	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		}
		return res, err
	}
	return res, nil
}

type waiter struct {
	ch        chan struct{}
	cancelled bool
}

type prioritySemaphore struct {
	mu       sync.Mutex
	limit    int
	inFlight int
	high     []*waiter
	normal   []*waiter
	bg       []*waiter
}

func newPrioritySemaphore(limit int) *prioritySemaphore {
	return &prioritySemaphore{limit: limit}
}

func (s *prioritySemaphore) acquire(ctx context.Context, p Priority) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if s.inFlight < s.limit {
		s.inFlight++
		s.mu.Unlock()
		return s.releaseFunc(), nil
	}

	w := &waiter{ch: make(chan struct{}, 1)}
	s.enqueueLocked(p, w)
	s.mu.Unlock()

	select {
	case <-w.ch:
		if err := ctx.Err(); err != nil {
			s.release()
			return nil, err
		}
		return s.releaseFunc(), nil
	case <-ctx.Done():
		s.mu.Lock()
		select {
		case <-w.ch:
			// A concurrent release() already handed its slot to w; return the slot immediately.
			s.mu.Unlock()
			s.release()
			return nil, ctx.Err()
		default:
			w.cancelled = true
			s.removeLocked(p, w)
			s.mu.Unlock()
			return nil, ctx.Err()
		}
	}
}

func (s *prioritySemaphore) releaseFunc() func() {
	var once sync.Once
	return func() {
		once.Do(s.release)
	}
}

func (s *prioritySemaphore) release() {
	s.mu.Lock()
	for {
		w := s.popNextLocked()
		if w == nil {
			s.inFlight--
			s.mu.Unlock()
			return
		}
		if w.cancelled {
			continue
		}
		w.ch <- struct{}{}
		s.mu.Unlock()
		return
	}
}

func (s *prioritySemaphore) enqueueLocked(p Priority, w *waiter) {
	switch p {
	case PriorityHigh:
		s.high = append(s.high, w)
	case PriorityBackground:
		s.bg = append(s.bg, w)
	default:
		s.normal = append(s.normal, w)
	}
}

func (s *prioritySemaphore) popNextLocked() *waiter {
	if len(s.high) > 0 {
		w := s.high[0]
		s.high[0] = nil
		s.high = s.high[1:]
		return w
	}
	if len(s.normal) > 0 {
		w := s.normal[0]
		s.normal[0] = nil
		s.normal = s.normal[1:]
		return w
	}
	if len(s.bg) > 0 {
		w := s.bg[0]
		s.bg[0] = nil
		s.bg = s.bg[1:]
		return w
	}
	return nil
}

func (s *prioritySemaphore) removeLocked(p Priority, target *waiter) {
	removeFrom := func(q []*waiter) []*waiter {
		for i, w := range q {
			if w == target {
				copy(q[i:], q[i+1:])
				q[len(q)-1] = nil
				return q[:len(q)-1]
			}
		}
		return q
	}
	switch p {
	case PriorityHigh:
		s.high = removeFrom(s.high)
	case PriorityBackground:
		s.bg = removeFrom(s.bg)
	default:
		s.normal = removeFrom(s.normal)
	}
}

func (r *Runner) stats() (inFlight, waiting int) {
	r.sem.mu.Lock()
	defer r.sem.mu.Unlock()
	return r.sem.inFlight, len(r.sem.high) + len(r.sem.normal) + len(r.sem.bg)
}
