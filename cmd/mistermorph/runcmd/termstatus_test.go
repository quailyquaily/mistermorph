package runcmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/termstatus"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

type runSyncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *runSyncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *runSyncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

type scriptedRunClient struct {
	mu      sync.Mutex
	results []llm.Result
	err     error
}

func (c *scriptedRunClient) Chat(ctx context.Context, _ llm.Request) (llm.Result, error) {
	if err := ctx.Err(); err != nil {
		return llm.Result{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return llm.Result{}, c.err
	}
	if len(c.results) == 0 {
		return llm.Result{Text: `{"type":"final","output":"done"}`}, nil
	}
	next := c.results[0]
	c.results = c.results[1:]
	return next, nil
}

type echoTestTool struct{}

func (echoTestTool) Name() string            { return "echo_test" }
func (echoTestTool) Description() string     { return "Echo test tool" }
func (echoTestTool) ParameterSchema() string { return `{"type":"object","properties":{}}` }
func (echoTestTool) Execute(_ context.Context, _ map[string]any) (string, error) {
	return "echoed", nil
}

type planStubTestTool struct{}

func (planStubTestTool) Name() string            { return "plan_create" }
func (planStubTestTool) Description() string     { return "Stub plan_create tool" }
func (planStubTestTool) ParameterSchema() string { return `{"type":"object","properties":{}}` }
func (planStubTestTool) Execute(_ context.Context, _ map[string]any) (string, error) {
	return `{"plan":{"thought":"plan steps","steps":[{"step":"run echo","status":"completed"},{"step":"finish","status":"in_progress"}]}}`, nil
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = orig })

	var out bytes.Buffer
	done := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(&out, r)
		done <- copyErr
	}()

	fn()

	_ = w.Close()
	os.Stdout = orig
	if copyErr := <-done; copyErr != nil {
		t.Fatalf("read captured stdout: %v", copyErr)
	}
	_ = r.Close()
	return out.String()
}

func TestRunCommandStdoutJSONPurityWithOSC7501AndNoOSC7577(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	configdefaults.Apply(viper.GetViper())
	viper.Set("file_state_dir", t.TempDir())
	viper.Set("llm.provider", "openai")
	viper.Set("llm.model", "test-model")

	var tty runSyncBuffer
	reporter := termstatus.New(termstatus.Options{
		Getenv: func(k string) string {
			switch k {
			case "TERM":
				return "xterm-256color"
			case "OSC7577_TOKEN":
				return "tok-should-never-emit-in-run"
			default:
				return ""
			}
		},
		TTY: &tty,
	})

	client := &scriptedRunClient{
		results: []llm.Result{
			{
				ToolCalls: []llm.ToolCall{{
					ID:   "call_plan",
					Name: "plan_create",
					Arguments: map[string]any{
						"thought": "plan steps",
						"steps":   []any{"run echo", "finish"},
					},
				}},
			},
			{
				ToolCalls: []llm.ToolCall{{
					ID:        "call_1",
					Name:      "echo_test",
					Arguments: map[string]any{},
				}},
			},
			{Text: `{"type":"final","output":"pure json result"}`},
		},
	}

	cmd := New(Dependencies{
		RegistryFromViper: func() *tools.Registry {
			reg := tools.NewRegistry()
			reg.Register(planStubTestTool{})
			reg.Register(echoTestTool{})
			return reg
		},
		newTermReporter: func() *termstatus.Reporter { return reporter },
		createLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
	})
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--task", "verify json stdout purity", "--no-workspace", "--skills-enabled=false"})

	var execErr error
	stdout := captureStdout(t, func() {
		execErr = cmd.Execute()
	})
	if execErr != nil {
		t.Fatalf("Execute() error = %v", execErr)
	}

	// 1. Stdout MUST contain zero escape bytes and parse cleanly as pure JSON value(s).
	if strings.Contains(stdout, "\x1b") {
		t.Fatalf("stdout contaminated with escape sequences: %q", stdout)
	}
	dec := json.NewDecoder(strings.NewReader(stdout))
	var (
		parsed    agent.Final
		jsonCount int
	)
	for {
		var raw json.RawMessage
		err := dec.Decode(&raw)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("stdout contains invalid JSON value #%d (%v): %q", jsonCount+1, err, stdout)
		}
		jsonCount++
		_ = json.Unmarshal(raw, &parsed)
	}
	if jsonCount < 2 {
		t.Fatalf("expected plan_step + final JSON objects on stdout, got %d in %q", jsonCount, stdout)
	}
	if parsed.Output != "pure json result" {
		t.Fatalf("parsed final output = %q, want %q", parsed.Output, "pure json result")
	}

	// 2. Controlling TTY received working ("Thinking..."), working ("echo_test"), and clear,
	//    and ZERO OSC 7577 sequences even though OSC7577_TOKEN was set.
	ttyOut := tty.String()
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	if strings.Contains(ttyOut, "\x1b]7577;") {
		t.Fatalf("one-shot morph run emitted OSC 7577 resume sequence: %q", ttyOut)
	}
	if !strings.Contains(ttyOut, "\x1b]7501;state=working:app=morph:msg="+b64("Thinking...")+"\x1b\\") {
		t.Fatalf("missing initial working Thinking... sequence in %q", ttyOut)
	}
	if !strings.Contains(ttyOut, "state=working:app=morph:progress=") {
		t.Fatalf("missing plan progress working sequence in %q", ttyOut)
	}
	if !strings.Contains(ttyOut, ":msg="+b64("echo_test")+"\x1b\\") {
		t.Fatalf("missing active tool working sequence in %q", ttyOut)
	}
	if !strings.HasSuffix(ttyOut, "\x1b]7501;state=clear\x1b\\") {
		t.Fatalf("missing trailing state=clear on exit in %q", ttyOut)
	}
}

func TestRunCommandErrorVsCanceledTermStatus(t *testing.T) {
	t.Run("unrecovered error emits state=error then clear", func(t *testing.T) {
		viper.Reset()
		t.Cleanup(viper.Reset)
		configdefaults.Apply(viper.GetViper())
		viper.Set("file_state_dir", t.TempDir())
		viper.Set("llm.provider", "openai")
		viper.Set("llm.model", "test-model")

		var tty runSyncBuffer
		reporter := termstatus.New(termstatus.Options{
			Getenv: func(k string) string {
				if k == "TERM" {
					return "xterm-256color"
				}
				return ""
			},
			TTY: &tty,
		})
		cmd := New(Dependencies{
			newTermReporter: func() *termstatus.Reporter { return reporter },
			createLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) {
				return &scriptedRunClient{err: errors.New("provider quota exhausted")}, nil
			},
		})
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"--task", "trigger error", "--no-workspace", "--skills-enabled=false"})

		var runErr error
		errStdout := captureStdout(t, func() {
			runErr = cmd.Execute()
		})
		if runErr == nil {
			t.Fatal("expected Execute() error")
		}
		if strings.Contains(errStdout, "\x1b") {
			t.Fatalf("error path contaminated stdout with escape bytes: %q", errStdout)
		}
		ttyOut := tty.String()
		if !strings.Contains(ttyOut, "\x1b]7501;state=error:app=morph:msg=") {
			t.Fatalf("expected state=error in %q", ttyOut)
		}
		if !strings.HasSuffix(ttyOut, "\x1b]7501;state=clear\x1b\\") {
			t.Fatalf("expected trailing state=clear in %q", ttyOut)
		}
	})

	t.Run("context.Canceled excludes state=error and emits clear", func(t *testing.T) {
		viper.Reset()
		t.Cleanup(viper.Reset)
		configdefaults.Apply(viper.GetViper())
		viper.Set("file_state_dir", t.TempDir())
		viper.Set("llm.provider", "openai")
		viper.Set("llm.model", "test-model")

		var tty runSyncBuffer
		reporter := termstatus.New(termstatus.Options{
			Getenv: func(k string) string {
				if k == "TERM" {
					return "xterm-256color"
				}
				return ""
			},
			TTY: &tty,
		})
		cmd := New(Dependencies{
			newTermReporter: func() *termstatus.Reporter { return reporter },
			createLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) {
				return &scriptedRunClient{err: context.Canceled}, nil
			},
		})
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"--task", "trigger cancel", "--no-workspace", "--skills-enabled=false"})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = cmd.ExecuteContext(ctx)

		ttyOut := tty.String()
		if strings.Contains(ttyOut, "state=error") {
			t.Fatalf("context.Canceled unexpectedly emitted state=error: %q", ttyOut)
		}
		if !strings.HasSuffix(ttyOut, "\x1b]7501;state=clear\x1b\\") {
			t.Fatalf("expected trailing state=clear in %q", ttyOut)
		}
	})
}

func TestRunInteractiveHookEmitsBlockedQuestionAndResumesWorking(t *testing.T) {
	var tty runSyncBuffer
	reporter := termstatus.New(termstatus.Options{
		Getenv: func(k string) string {
			if k == "TERM" {
				return "xterm-256color"
			}
			return ""
		},
		TTY: &tty,
	})

	interrupts := make(chan os.Signal, 2)
	interrupts <- os.Interrupt
	reader := bufio.NewReader(strings.NewReader("focus on unit tests\n\n/abort\n\n"))
	hook := buildInteractiveHook(reader, interrupts, io.Discard, reporter)

	runCtx := &agent.Context{
		Plan: &agent.Plan{
			Steps: []agent.PlanStep{
				{Step: "one", Status: agent.PlanStatusCompleted},
				{Step: "two", Status: agent.PlanStatusInProgress},
			},
		},
	}
	var msgs []llm.Message
	if err := hook(context.Background(), 2, runCtx, &msgs); err != nil {
		t.Fatalf("hook() inject error = %v", err)
	}
	if len(msgs) != 1 || !strings.Contains(msgs[0].Content, "focus on unit tests") {
		t.Fatalf("injected messages = %#v", msgs)
	}

	ttyOut := tty.String()
	if !strings.Contains(ttyOut, "\x1b]7501;state=blocked:kind=question:app=morph:msg=") {
		t.Fatalf("expected blocked:kind=question during interactive pause, got %q", ttyOut)
	}
	if !strings.Contains(ttyOut, "\x1b]7501;state=working:app=morph:progress=50:msg=") {
		t.Fatalf("expected resume to working with plan progress=50, got %q", ttyOut)
	}

	// Second interrupt with /abort returns errAbortedByUser cleanly.
	interrupts <- os.Interrupt
	if err := hook(context.Background(), 3, runCtx, &msgs); !errors.Is(err, errAbortedByUser) {
		t.Fatalf("hook() /abort error = %v, want errAbortedByUser", err)
	}
}
