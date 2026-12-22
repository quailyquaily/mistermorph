package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
)

type fakeTool func(ctx context.Context, args map[string]any) (string, error)

type fakeHost struct {
	tools     map[string]fakeTool
	safe      map[string]bool
	decisions map[string]Decision
	check     func(op Op)
	finish    func(op Op, result string, err error) (string, error)

	mu       sync.Mutex
	calls    []Op
	finished []string
	running  int32
	peak     int32
}

func (h *fakeHost) Check(_ context.Context, op Op) Decision {
	if h.check != nil {
		h.check(op)
	}
	if d, ok := h.decisions[op.Tool]; ok {
		return d
	}
	if op.Kind == OpCall {
		if _, ok := h.tools[op.Tool]; !ok {
			return Decision{Kind: Reject, Message: "unknown tool " + op.Tool}
		}
	}
	return Decision{Kind: Allow}
}

func (h *fakeHost) ParallelSafe(op Op) bool { return h.safe[op.Tool] }

func (h *fakeHost) Run(ctx context.Context, op Op) (string, error) {
	n := atomic.AddInt32(&h.running, 1)
	defer atomic.AddInt32(&h.running, -1)
	for {
		peak := atomic.LoadInt32(&h.peak)
		if n <= peak || atomic.CompareAndSwapInt32(&h.peak, peak, n) {
			break
		}
	}
	h.mu.Lock()
	h.calls = append(h.calls, op)
	h.mu.Unlock()
	switch op.Kind {
	case OpSearch:
		return fmt.Sprintf(`{"query":%q,"server":%q,"limit":%d}`, op.Query, op.Server, op.Limit), nil
	case OpDescribe:
		return fmt.Sprintf(`{"name":%q}`, op.Tool), nil
	}
	return h.tools[op.Tool](ctx, op.Args)
}

func (h *fakeHost) Finish(_ context.Context, op Op, result string, err error) (string, error) {
	h.mu.Lock()
	h.finished = append(h.finished, op.Tool)
	h.mu.Unlock()
	if h.finish != nil {
		return h.finish(op, result, err)
	}
	return result, err
}

func echo(ctx context.Context, args map[string]any) (string, error) {
	raw, _ := json.Marshal(args)
	return string(raw), nil
}

func sleepy(d time.Duration, result string) fakeTool {
	return func(ctx context.Context, _ map[string]any) (string, error) {
		select {
		case <-time.After(d):
			return result, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

var defaultLimits = Limits{Timeout: 5 * time.Second, MaxToolCalls: 32, MaxParallel: 4, MaxMemoryBytes: 64 << 20}

func run(t *testing.T, host *fakeHost, code string) Result {
	t.Helper()
	return Run(context.Background(), code, host, defaultLimits, nil)
}

func outcomes(r Result) string {
	parts := make([]string, 0, len(r.Ops))
	for _, op := range r.Ops {
		parts = append(parts, fmt.Sprintf("%d:%s:%s", op.Index, op.Tool, op.Outcome))
	}
	return strings.Join(parts, ",")
}

func TestRunCompletes(t *testing.T) {
	tests := []struct {
		name   string
		code   string
		output []string
	}{
		{name: "sequential calls", code: `const a = await tools.echo({n: 1}); const b = await tools.echo({prev: JSON.parse(a).n + 1}); text(b);`, output: []string{`{"prev":2}`}},
		{name: "return value", code: `return {ok: true, list: [1, "a"]}`, output: []string{`{"ok":true,"list":[1,"a"]}`}},
		{name: "return string", code: `return "plain"`, output: []string{"plain"}},
		{name: "undefined return adds nothing", code: `text("x"); return undefined`, output: []string{"x"}},
		{name: "console log", code: `console.log("a", 1, {b: 2})`, output: []string{`a 1 {"b":2}`}},
		{name: "hyphenated name", code: `return await tools["mcp_gh-work__issue"]({id: 3})`, output: []string{`{"id":3}`}},
		{name: "catch tool error", code: `try { await tools.fail({}) } catch (e) { return e.name + "/" + e.tool + "/" + e.message }`, output: []string{"ToolError/fail/boom"}},
		{name: "allSettled", code: `const r = await Promise.allSettled([tools.echo({}), tools.missing({})]); return r.map(x => x.status)`, output: []string{`["fulfilled","rejected"]`}},
		{name: "search and describe", code: `const s = await searchTools("issues", {server: "github", limit: 3}); const d = await describeTool("echo"); return [s, d]`, output: []string{`[{"query":"issues","server":"github","limit":3},{"name":"echo"}]`}},
		{name: "top-level await of nothing", code: `await null; return 1`, output: []string{"1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := &fakeHost{tools: map[string]fakeTool{
				"echo":               echo,
				"mcp_gh-work__issue": echo,
				"fail":               func(context.Context, map[string]any) (string, error) { return "", errors.New("boom") },
			}}
			r := run(t, host, tt.code)
			if r.Status != StatusCompleted {
				t.Fatalf("status = %s (%s)", r.Status, r.Error)
			}
			if strings.Join(r.Output, "\n") != strings.Join(tt.output, "\n") {
				t.Fatalf("output = %q, want %q", r.Output, tt.output)
			}
		})
	}
}

func TestRunFails(t *testing.T) {
	tests := []struct {
		name    string
		code    string
		status  Status
		wantErr string
	}{
		{name: "empty", code: "  ", status: StatusFailed, wantErr: "code is required"},
		{name: "too long", code: strings.Repeat("a", MaxSourceBytes+1), status: StatusFailed, wantErr: "longer than"},
		{name: "syntax error position", code: "const a = 1;\nconst x = ;", status: StatusFailed, wantErr: "(line 2, column 11)"},
		{name: "syntax error on first line", code: "const x = ;", status: StatusFailed, wantErr: "(line 1, column 11)"},
		{name: "markdown fence", code: "```js\nreturn 1\n```", status: StatusFailed, wantErr: "SyntaxError"},
		{name: "static import", code: "import fs from 'fs'", status: StatusFailed, wantErr: "SyntaxError"},
		{name: "runtime error line", code: "const a = 1;\nnull.x;", status: StatusFailed, wantErr: "(line 2)"},
		{name: "uncaught tool error", code: "await tools.fail({})", status: StatusFailed, wantErr: "ToolError: boom"},
		{name: "eval disabled", code: "return eval('1')", status: StatusFailed, wantErr: "EvalError"},
		{name: "Function disabled", code: "return Function('return 1')()", status: StatusFailed, wantErr: "EvalError"},
		{name: "dynamic import", code: "await import('fs')", status: StatusFailed, wantErr: "TypeError"},
		{name: "no require", code: "require('fs')", status: StatusFailed, wantErr: "ReferenceError"},
		{name: "no process", code: "process.exit(1)", status: StatusFailed, wantErr: "ReferenceError"},
		{name: "no timers", code: "setTimeout(() => {}, 1)", status: StatusFailed, wantErr: "ReferenceError"},
		{name: "frozen builtins", code: "'use strict'; Array.prototype.x = 1", status: StatusFailed, wantErr: "TypeError"},
		{name: "never settles", code: "await new Promise(() => {})", status: StatusFailed, wantErr: "nothing will settle"},
		{name: "unhandled rejection", code: "const p = tools.fail({}); await tools.echo({}); return 1", status: StatusFailed, wantErr: "unhandled promise rejection: ToolError: boom"},
		{name: "function argument", code: "await tools.echo({f: () => 1})", status: StatusFailed, wantErr: "cannot pass a function"},
		{name: "bigint argument", code: "await tools.echo({n: 1n})", status: StatusFailed, wantErr: "cannot pass a bigint"},
		{name: "non-finite argument", code: "await tools.echo({n: NaN})", status: StatusFailed, wantErr: "non-finite"},
		{name: "cyclic argument", code: "const a = {}; a.self = a; await tools.echo(a)", status: StatusFailed, wantErr: "contains itself"},
		{name: "array argument", code: "await tools.echo([1])", status: StatusFailed, wantErr: "must be an object"},
		{name: "deep argument", code: "let v = {}; for (let i = 0; i < 70; i++) v = {v}; await tools.echo(v)", status: StatusFailed, wantErr: "deeper than 64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := &fakeHost{tools: map[string]fakeTool{
				"echo": echo,
				"fail": func(context.Context, map[string]any) (string, error) { return "", errors.New("boom") },
			}}
			r := run(t, host, tt.code)
			if r.Status != tt.status || !strings.Contains(r.Error, tt.wantErr) {
				t.Fatalf("result = %s %q, want %s containing %q", r.Status, r.Error, tt.status, tt.wantErr)
			}
		})
	}
}

func TestRunFreezesArguments(t *testing.T) {
	host := &fakeHost{tools: map[string]fakeTool{"echo": echo}}
	r := run(t, host, `const args = {v: 1}; const p = tools.echo(args); args.v = 2; return await p`)
	if r.Status != StatusCompleted || r.Output[0] != `{"v":1}` {
		t.Fatalf("result = %+v", r)
	}
}

func TestRunParallelSafeCallsOverlapUpToTheLimit(t *testing.T) {
	host := &fakeHost{
		tools: map[string]fakeTool{"read": sleepy(50*time.Millisecond, "r")},
		safe:  map[string]bool{"read": true},
	}
	r := run(t, host, `const r = await Promise.all([0,1,2,3,4,5].map(i => tools.read({i}))); return r.length`)
	if r.Status != StatusCompleted || r.Output[0] != "6" {
		t.Fatalf("result = %+v", r)
	}
	if peak := atomic.LoadInt32(&host.peak); peak != int32(defaultLimits.MaxParallel) {
		t.Fatalf("peak concurrency = %d, want %d", peak, defaultLimits.MaxParallel)
	}
}

func TestRunKeepsOrderOfUnsafeCalls(t *testing.T) {
	host := &fakeHost{
		tools: map[string]fakeTool{"write": sleepy(10*time.Millisecond, "w"), "read": sleepy(10*time.Millisecond, "r")},
		safe:  map[string]bool{"read": true},
	}
	r := run(t, host, `await Promise.all([tools.read({i: 0}), tools.write({i: 1}), tools.read({i: 2}), tools.read({i: 3})])`)
	if r.Status != StatusCompleted {
		t.Fatalf("result = %+v", r)
	}
	if peak := atomic.LoadInt32(&host.peak); peak != 2 {
		t.Fatalf("peak concurrency = %d, want 2 (the reads after the write)", peak)
	}
	order := make([]string, 0, len(host.calls))
	for _, op := range host.calls {
		order = append(order, fmt.Sprint(op.Args["i"]))
	}
	if order[0] != "0" || order[1] != "1" {
		t.Fatalf("start order = %v; the write must start after the first read and before later ones", order)
	}
}

func TestRunDecisions(t *testing.T) {
	host := &fakeHost{
		tools:     map[string]fakeTool{"echo": echo, "bash": echo, "denied": echo, "slow": sleepy(50*time.Millisecond, "done")},
		safe:      map[string]bool{"slow": true, "echo": true},
		decisions: map[string]Decision{"denied": {Kind: Reject, Message: "blocked by guard"}, "bash": {Kind: RequireApproval}},
	}

	r := run(t, host, `try { await tools.denied({}) } catch (e) { return e.message }`)
	if r.Status != StatusCompleted || r.Output[0] != "blocked by guard" || r.Ops[0].Outcome != OutcomeDenied {
		t.Fatalf("deny = %+v", r)
	}

	host.calls = nil
	r = run(t, host, `const s = tools.slow({}); await tools.echo({first: true}); try { await tools.bash({cmd: "ls"}) } catch (e) { text("caught") } await tools.echo({after: true})`)
	if r.Status != StatusRequiresDirectCall || r.Pending == nil || r.Pending.Tool != "bash" || r.Pending.Args["cmd"] != "ls" {
		t.Fatalf("handoff = %+v", r)
	}
	if len(r.Output) != 0 {
		t.Fatalf("the script kept running after the handoff: %q", r.Output)
	}
	if got := outcomes(r); got != "1:echo:succeeded,0:slow:succeeded,2:bash:requires_approval" {
		t.Fatalf("outcomes = %s", got)
	}
}

func TestRunCallBudget(t *testing.T) {
	host := &fakeHost{tools: map[string]fakeTool{"echo": echo}}
	r := Run(context.Background(), `const out = []; for (let i = 0; i < 3; i++) { try { await tools.echo({i}) ; out.push("ok") } catch (e) { out.push(e.message) } } return out`, host, Limits{Timeout: time.Second, MaxToolCalls: 2, MaxParallel: 1, MaxMemoryBytes: 64 << 20}, nil)
	if r.Status != StatusCompleted || !strings.Contains(r.Output[0], `"ok","ok","this script already made 2 tool operations`) {
		t.Fatalf("result = %+v", r)
	}
	if len(host.calls) != 2 {
		t.Fatalf("host calls = %d, want 2", len(host.calls))
	}
}

func TestRunEnding(t *testing.T) {
	t.Run("unawaited started call finishes", func(t *testing.T) {
		host := &fakeHost{tools: map[string]fakeTool{"slow": sleepy(50*time.Millisecond, "s"), "fast": echo}, safe: map[string]bool{"slow": true, "fast": true}}
		r := run(t, host, `tools.slow({}); await tools.fast({}); return 1`)
		if r.Status != StatusCompleted || outcomes(r) != "1:fast:succeeded,0:slow:succeeded" {
			t.Fatalf("result = %s %s", r.Status, outcomes(r))
		}
	})
	t.Run("unawaited queued call is dropped", func(t *testing.T) {
		host := &fakeHost{tools: map[string]fakeTool{"write": echo}}
		r := run(t, host, `tools.write({}); return 1`)
		if r.Status != StatusCompleted || outcomes(r) != "0:write:not_started" || len(host.calls) != 0 {
			t.Fatalf("result = %s %s calls %d", r.Status, outcomes(r), len(host.calls))
		}
	})
	t.Run("timeout interrupts a loop", func(t *testing.T) {
		host := &fakeHost{tools: map[string]fakeTool{}}
		start := time.Now()
		r := Run(context.Background(), `while (true) {}`, host, Limits{Timeout: 100 * time.Millisecond, MaxToolCalls: 1, MaxParallel: 1, MaxMemoryBytes: 64 << 20}, nil)
		if r.Status != StatusTimedOut || time.Since(start) > 2*time.Second {
			t.Fatalf("result = %+v after %v", r, time.Since(start))
		}
	})
	t.Run("timeout cancels a started call", func(t *testing.T) {
		host := &fakeHost{tools: map[string]fakeTool{"slow": sleepy(10*time.Second, "s")}}
		r := Run(context.Background(), `await tools.slow({})`, host, Limits{Timeout: 100 * time.Millisecond, MaxToolCalls: 1, MaxParallel: 1, MaxMemoryBytes: 64 << 20}, nil)
		if r.Status != StatusTimedOut || outcomes(r) != "0:slow:cancelled" {
			t.Fatalf("result = %s %s", r.Status, outcomes(r))
		}
		if len(host.finished) != 1 {
			t.Fatalf("host did not see the cancelled call finish: %v", host.finished)
		}
	})
	t.Run("task cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		host := &fakeHost{tools: map[string]fakeTool{"slow": sleepy(10*time.Second, "s")}}
		time.AfterFunc(50*time.Millisecond, cancel)
		r := Run(ctx, `await tools.slow({})`, host, defaultLimits, nil)
		if r.Status != StatusCancelled || outcomes(r) != "0:slow:cancelled" {
			t.Fatalf("result = %s %s", r.Status, outcomes(r))
		}
	})
	t.Run("output limit keeps earlier output and lets calls finish", func(t *testing.T) {
		host := &fakeHost{tools: map[string]fakeTool{"slow": sleepy(50*time.Millisecond, "s"), "fast": echo}, safe: map[string]bool{"slow": true, "fast": true}}
		r := run(t, host, `tools.slow({}); await tools.fast({}); for (let i = 0; ; i++) text("line " + i)`)
		if r.Status != StatusOutputLimit || len(r.Output) != MaxOutputItems || r.Output[0] != "line 0" {
			t.Fatalf("result = %s, %d items", r.Status, len(r.Output))
		}
		if outcomes(r) != "1:fast:succeeded,0:slow:succeeded" {
			t.Fatalf("outcomes = %s", outcomes(r))
		}
	})
	t.Run("output bytes limit", func(t *testing.T) {
		host := &fakeHost{}
		r := run(t, host, `const s = "x".repeat(40000); text(s); text(s); text("never")`)
		if r.Status != StatusOutputLimit || len(r.Output) != 1 {
			t.Fatalf("result = %s, %d items", r.Status, len(r.Output))
		}
	})
}

func TestRunResultLimits(t *testing.T) {
	big := strings.Repeat("x", MaxResultBytes+1)
	host := &fakeHost{tools: map[string]fakeTool{"big": func(context.Context, map[string]any) (string, error) { return big, nil }}}
	r := run(t, host, `try { await tools.big({}) } catch (e) { return e.message }`)
	if r.Status != StatusCompleted || !strings.Contains(r.Output[0], "the operation ran") || r.Ops[0].Outcome != OutcomeSucceeded {
		t.Fatalf("result = %+v", r)
	}
}

// hog keeps everything it allocates, so no measurement of the runtime's heap can save it.
const hog = `const keep = []; for (;;) keep.push({i: keep.length, s: "abc" + keep.length});`

func memoryLimits(maxMemory int64) Limits {
	limits := defaultLimits
	limits.MaxMemoryBytes = maxMemory
	return limits
}

func TestRunMemoryLimit(t *testing.T) {
	t.Run("a script that keeps too much stops with memory_limit", func(t *testing.T) {
		r := Run(context.Background(), hog, &fakeHost{}, memoryLimits(4<<20), nil)
		if r.Status != StatusMemoryLimit || !strings.Contains(r.Error, "the script passed its memory limit of 4194304 bytes") {
			t.Fatalf("result = %s %q", r.Status, r.Error)
		}
	})
	t.Run("the script cannot catch the stop", func(t *testing.T) {
		code := `const keep = []; try { for (;;) keep.push({i: keep.length, s: "abc" + keep.length}); } catch (e) { text("caught") } finally { text("finally") } return "survived"`
		r := Run(context.Background(), code, &fakeHost{}, memoryLimits(4<<20), nil)
		if r.Status != StatusMemoryLimit || len(r.Output) != 0 {
			t.Fatalf("result = %s %v %q", r.Status, r.Output, r.Error)
		}
	})
	t.Run("garbage the script does not keep is not counted against it", func(t *testing.T) {
		code := `let n = 0; for (let i = 0; i < 300000; i++) { const o = {i, s: "k" + i, a: [i, i + 1]}; n += o.a.length; } return n`
		r := Run(context.Background(), code, &fakeHost{}, memoryLimits(1<<20), nil)
		if r.Status != StatusCompleted || r.Output[0] != "600000" {
			t.Fatalf("result = %+v", r)
		}
	})
	t.Run("an allocation of a known size fails as an error the script can catch", func(t *testing.T) {
		r := Run(context.Background(), `try { "y".repeat(8 << 20) } catch (e) { return e.name }`, &fakeHost{}, memoryLimits(4<<20), nil)
		if r.Status != StatusCompleted || r.Output[0] != "RangeError" {
			t.Fatalf("result = %+v", r)
		}
	})
	t.Run("tool results are not counted until the script copies them", func(t *testing.T) {
		big := strings.Repeat("x", MaxResultBytes)
		host := &fakeHost{tools: map[string]fakeTool{"big": func(context.Context, map[string]any) (string, error) { return big, nil }}}
		code := `let n = 0; const keep = []; for (let i = 0; i < 6; i++) { const r = await tools.big({}); keep.push(r); n += r.length } return n`
		r := Run(context.Background(), code, host, memoryLimits(2<<20), nil)
		if r.Status != StatusCompleted || r.Output[0] != fmt.Sprint(6*MaxResultBytes) {
			t.Fatalf("result = %s %v %q", r.Status, r.Output, r.Error)
		}
	})
	t.Run("the default limit has room to parse and keep the largest results", func(t *testing.T) {
		row := `{"id":123456,"name":"some name here","tags":["a","b","c"],"score":1.25},`
		rows := (MaxResultBytes - 16) / len(row)
		page := "[" + strings.Repeat(row, rows) + `{"id":0}]`
		host := &fakeHost{tools: map[string]fakeTool{"page": func(context.Context, map[string]any) (string, error) { return page, nil }}}
		// Seven results of about 1 MiB each: all the results one script may read (MaxTotalResultBytes).
		code := `const all = []; for (let i = 0; i < 7; i++) all.push(JSON.parse(await tools.page({}))); return all.reduce((n, rows) => n + rows.length, 0)`
		r := Run(context.Background(), code, host, defaultLimits, nil)
		if r.Status != StatusCompleted || r.Output[0] != fmt.Sprint(7*(rows+1)) {
			t.Fatalf("result = %s %v %q", r.Status, r.Output, r.Error)
		}
	})
	t.Run("what the script keeps across tool calls counts", func(t *testing.T) {
		host := &fakeHost{tools: map[string]fakeTool{"echo": echo}}
		code := `const keep = []; for (let i = 0; i < 30; i++) { await tools.echo({i}); for (let j = 0; j < 5000; j++) keep.push({i, j, s: "abc" + j}); } return keep.length`
		r := Run(context.Background(), code, host, memoryLimits(4<<20), nil)
		if r.Status != StatusMemoryLimit || !strings.Contains(r.Error, "the script passed its memory limit of 4194304 bytes") {
			t.Fatalf("result = %s %v %q", r.Status, r.Output, r.Error)
		}
		// The same work without keeping it completes under the same limit.
		code = `let n = 0; for (let i = 0; i < 30; i++) { await tools.echo({i}); const rows = []; for (let j = 0; j < 5000; j++) rows.push({i, j, s: "abc" + j}); n += rows.length } return n`
		if r := Run(context.Background(), code, host, memoryLimits(4<<20), nil); r.Status != StatusCompleted || r.Output[0] != "150000" {
			t.Fatalf("result = %s %v %q", r.Status, r.Output, r.Error)
		}
	})
	t.Run("a limit that is not positive is refused", func(t *testing.T) {
		for _, limit := range []int64{0, -1} {
			r := Run(context.Background(), `return 1`, &fakeHost{}, memoryLimits(limit), nil)
			if r.Status != StatusFailed || !strings.Contains(r.Error, "must be positive") {
				t.Fatalf("limit %d: result = %+v", limit, r)
			}
		}
	})
}

// The runtime stops itself at its limit, which cancels nothing by itself: the invocation must
// stop the operations the script left running instead of waiting for them.
func TestRunMemoryLimitStopsRunningOperations(t *testing.T) {
	host := &fakeHost{
		tools: map[string]fakeTool{"slow": sleepy(30*time.Second, "s"), "quick": echo},
		safe:  map[string]bool{"slow": true, "quick": true},
	}
	started := time.Now()
	r := Run(context.Background(), `const pending = tools.slow({}); await tools.quick({}); `+hog, host, memoryLimits(4<<20), nil)
	if r.Status != StatusMemoryLimit || outcomes(r) != "1:quick:succeeded,0:slow:cancelled" {
		t.Fatalf("result = %s %q %s", r.Status, r.Error, outcomes(r))
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("the invocation waited %s for an operation it should have cancelled", elapsed)
	}
}

// A hit of one invocation's limit is that invocation's alone.
func TestRunMemoryLimitLeavesOtherInvocationsAlone(t *testing.T) {
	host := &fakeHost{tools: map[string]fakeTool{"wait": sleepy(300*time.Millisecond, "waited")}}
	other := make(chan Result, 1)
	go func() {
		other <- Run(context.Background(), `const r = await tools.wait({}); const rows = []; for (let i = 0; i < 1000; i++) rows.push({i}); return r + rows.length`, host, defaultLimits, nil)
	}()
	for i := 0; i < 3; i++ {
		if r := Run(context.Background(), hog, &fakeHost{}, memoryLimits(4<<20), nil); r.Status != StatusMemoryLimit {
			t.Fatalf("hog %d: result = %s %q", i, r.Status, r.Error)
		}
	}
	if r := <-other; r.Status != StatusCompleted || r.Output[0] != "waited1000" {
		t.Fatalf("other invocation = %+v", r)
	}
}

// The limit's interrupt is the runtime's only pending one: a deadline or a cancellation that comes
// between the hit and the script's return replaces it, and the runtime's error then names that
// one. The invocation still reports the limit, and an interrupt without a hit keeps its own status.
func TestRunMemoryLimitSurvivesAReplacedInterrupt(t *testing.T) {
	hit := func(t *testing.T, code string) *moejs.Runtime {
		t.Helper()
		rt := moejs.NewRuntime(moejs.Options{MemoryLimit: 4 << 20})
		mod, err := moejs.Compile("hit.js", "export function main() {"+code+"}")
		if err != nil {
			t.Fatal(err)
		}
		if err := rt.Load(mod); err != nil {
			t.Fatal(err)
		}
		main, _ := mod.Hook("main")
		_, err = rt.Call(main)
		if wantHit := code == hog; errors.Is(err, moejs.ErrMemoryLimit) != wantHit || (rt.Stats().MemoryLimitHits > 0) != wantHit {
			t.Fatalf("call error = %v, hits = %d, want a hit: %v", err, rt.Stats().MemoryLimitHits, wantHit)
		}
		return rt
	}
	cases := []struct {
		name       string
		code       string
		end        func(cancelParent context.CancelFunc, inv *invocation)
		replaced   error
		wantStatus Status
		wantError  string
	}{
		{name: "deadline after a hit", code: hog, replaced: context.DeadlineExceeded,
			end:        func(_ context.CancelFunc, inv *invocation) { <-inv.ctx.Done() },
			wantStatus: StatusMemoryLimit, wantError: "the script passed its memory limit of 4194304 bytes"},
		{name: "cancellation after a hit", code: hog, replaced: context.Canceled,
			end:        func(cancelParent context.CancelFunc, _ *invocation) { cancelParent() },
			wantStatus: StatusMemoryLimit, wantError: "the script passed its memory limit of 4194304 bytes"},
		{name: "watcher after a hit", code: hog, replaced: errMemoryLimit,
			end:        func(_ context.CancelFunc, inv *invocation) { inv.cancelOps(errMemoryLimit) },
			wantStatus: StatusMemoryLimit, wantError: "the script passed its memory limit of 4194304 bytes"},
		{name: "deadline without a hit", code: `return 1`, replaced: context.DeadlineExceeded,
			end:        func(_ context.CancelFunc, inv *invocation) { <-inv.ctx.Done() },
			wantStatus: StatusTimedOut, wantError: "deadline"},
		{name: "cancellation without a hit", code: `return 1`, replaced: context.Canceled,
			end:        func(cancelParent context.CancelFunc, _ *invocation) { cancelParent() },
			wantStatus: StatusCancelled, wantError: "cancelled"},
		{name: "watcher without a hit", code: `return 1`, replaced: errMemoryLimit,
			end:        func(_ context.CancelFunc, inv *invocation) { inv.cancelOps(errMemoryLimit) },
			wantStatus: StatusMemoryLimit, wantError: "the process passed its memory ceiling"},
		{name: "a caught RangeError is not a hit", code: `try { "y".repeat(8 << 20) } catch (e) {} return 1`, replaced: context.DeadlineExceeded,
			end:        func(_ context.CancelFunc, inv *invocation) { <-inv.ctx.Done() },
			wantStatus: StatusTimedOut, wantError: "deadline"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent, cancelParent := context.WithCancel(context.Background())
			defer cancelParent()
			timeoutCtx, cancelTimeout := context.WithTimeout(parent, 20*time.Millisecond)
			defer cancelTimeout()
			inv := &invocation{limits: memoryLimits(4 << 20), rt: hit(t, tc.code), running: map[int]*pendingOp{}}
			inv.opsCtx, inv.cancelOps = context.WithCancelCause(timeoutCtx)
			inv.ctx, inv.cancel = context.WithCancelCause(inv.opsCtx)
			defer inv.cancel(nil)
			tc.end(cancelParent, inv)
			inv.endWithError(&moejs.InterruptedError{Value: tc.replaced})
			if inv.result.Status != tc.wantStatus || !strings.Contains(inv.result.Error, tc.wantError) {
				t.Fatalf("result = %s %q, want %s %q", inv.result.Status, inv.result.Error, tc.wantStatus, tc.wantError)
			}
			if inv.opsCtx.Err() == nil {
				t.Fatal("the invocation's operations were not cancelled")
			}
		})
	}
}

// The watcher's stop keeps its own message: it is the process, not the script, that ran out.
func TestRunMemoryLimitMessagesDiffer(t *testing.T) {
	watcher := &MemoryWatcher{
		interval: 5 * time.Millisecond,
		ceiling:  func() uint64 { return 1000 },
		read:     func() (uint64, uint64) { return 5000, 5000 },
	}
	host := &fakeHost{tools: map[string]fakeTool{"slow": sleepy(10*time.Second, "s")}}
	r := Run(context.Background(), `await tools.slow({})`, host, defaultLimits, watcher)
	if r.Status != StatusMemoryLimit || !strings.Contains(r.Error, "the process passed its memory ceiling") {
		t.Fatalf("result = %s %q", r.Status, r.Error)
	}
}

func TestRunFinishRedactsBeforeTheScriptSees(t *testing.T) {
	host := &fakeHost{
		tools: map[string]fakeTool{"secret": func(context.Context, map[string]any) (string, error) { return "token=abc", nil }},
		finish: func(_ Op, result string, err error) (string, error) {
			return strings.ReplaceAll(result, "abc", "[redacted]"), err
		},
	}
	r := run(t, host, `return await tools.secret({})`)
	if r.Output[0] != "token=[redacted]" {
		t.Fatalf("output = %q", r.Output)
	}
}

func TestRunConcurrentInvocations(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			host := &fakeHost{tools: map[string]fakeTool{"echo": echo}, safe: map[string]bool{"echo": true}}
			r := Run(context.Background(), fmt.Sprintf(`globalThis.mark = %d; const r = await Promise.all([tools.echo({i: %d}), tools.echo({})]); return [globalThis.mark, r[0]]`, i, i), host, defaultLimits, nil)
			want := fmt.Sprintf(`[%d,"{\"i\":%d}"]`, i, i)
			if r.Status != StatusCompleted || r.Output[0] != want {
				t.Errorf("invocation %d = %s %q, want %s", i, r.Status, r.Output, want)
			}
		}(i)
	}
	wg.Wait()
}

// A cancelled operation's return and the end of the invocation's context can both be ready when
// the loop next waits. Whichever it sees first, the invocation ends as cancelled.
func TestRunCancellationWinsOverACancelledOperationsReturn(t *testing.T) {
	for i := range 20 {
		ctx, cancel := context.WithCancel(context.Background())
		returned := make(chan struct{})
		slow := func(ctx context.Context, args map[string]any) (string, error) {
			defer close(returned)
			return sleepy(10*time.Second, "s")(ctx, args)
		}
		host := &fakeHost{
			tools: map[string]fakeTool{"slow": slow, "gate": sleepy(10*time.Second, "g")},
			safe:  map[string]bool{"slow": true, "gate": true},
		}
		// The loop is held in the check of the second operation while the task is cancelled and
		// the first operation returns, so both are ready when it waits again.
		host.check = func(op Op) {
			if op.Tool != "gate" {
				return
			}
			cancel()
			<-returned
			time.Sleep(10 * time.Millisecond)
		}
		r := Run(ctx, `await Promise.all([tools.slow({}), tools.gate({})])`, host, defaultLimits, nil)
		cancel()
		if r.Status != StatusCancelled || outcomes(r) != "0:slow:cancelled,1:gate:cancelled" {
			t.Fatalf("run %d: result = %s %s", i, r.Status, outcomes(r))
		}
	}
}

func TestMemoryWatcherStopsInvocations(t *testing.T) {
	var heap atomic.Uint64
	heap.Store(100)
	watcher := &MemoryWatcher{
		interval: 5 * time.Millisecond,
		ceiling:  func() uint64 { return 1000 },
		read:     func() (uint64, uint64) { return heap.Load(), heap.Load() },
	}
	host := &fakeHost{tools: map[string]fakeTool{"slow": sleepy(10*time.Second, "s")}}
	time.AfterFunc(50*time.Millisecond, func() { heap.Store(5000) })
	r := Run(context.Background(), `await tools.slow({})`, host, defaultLimits, watcher)
	if r.Status != StatusMemoryLimit || outcomes(r) != "0:slow:cancelled" {
		t.Fatalf("result = %s %s", r.Status, outcomes(r))
	}
	if r.Memory.PeakHeapGrowthBytes != 4900 {
		t.Fatalf("memory = %+v", r.Memory)
	}
	watcher.mu.Lock()
	defer watcher.mu.Unlock()
	if len(watcher.watching) != 0 || watcher.stop != nil {
		t.Fatalf("watcher still running after the invocation")
	}
}
