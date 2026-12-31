package awareness

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	awarenessdomain "github.com/quailyquaily/mistermorph/internal/awareness"
	"github.com/quailyquaily/mistermorph/internal/awarenessutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	cronstore "github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
)

func TestHelperAwarenessCoderCLI(t *testing.T) {
	if os.Getenv("MM_AWARENESS_CODER_HELPER") != "1" {
		return
	}
	idx := slices.Index(os.Args, "--")
	if idx < 0 || idx+1 >= len(os.Args) {
		os.Exit(2)
	}
	args := os.Args[idx+1:]
	bypass := slices.Contains(args, "--dangerously-skip-permissions")
	cwd, _ := os.Getwd()
	write := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Println(string(b))
	}

	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var line struct {
			Type    string `json:"type"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(scan.Bytes(), &line) != nil || line.Type != "user" {
			continue
		}
		reply := fmt.Sprintf(
			"cwd=%s bypass=%v mode=%s sess=%s has_upstream=%v has_poke=%v",
			cwd,
			bypass,
			os.Getenv("REPORT_MODE"),
			os.Getenv("MISTERMORPH_SESSION_ID"),
			strings.Contains(line.Message.Content, "upstream-build-ok"),
			strings.Contains(line.Message.Content, "webhook-payload-42"),
		)
		write(map[string]any{
			"type": "stream_event",
			"event": map[string]any{
				"type":  "content_block_delta",
				"delta": map[string]any{"type": "text_delta", "text": reply},
			},
		})
		write(map[string]any{
			"type":       "result",
			"subtype":    "success",
			"is_error":   false,
			"result":     reply,
			"num_turns":  1,
			"session_id": "claude-job-sess-1",
			"model_usage_since_last_result": map[string]any{
				"claude-sonnet-4-6": map[string]any{
					"inputTokens":  120,
					"outputTokens": 30,
					"costUSD":      0.012,
				},
			},
		})
		return
	}
	os.Exit(0)
}

type panicAwarenessLLMClient struct {
	t *testing.T
}

func (c *panicAwarenessLLMClient) Chat(context.Context, llm.Request) (llm.Result, error) {
	c.t.Helper()
	c.t.Fatalf("unexpected outer LLM call during direct-coder job execution")
	return llm.Result{}, fmt.Errorf("unexpected outer LLM call")
}

type recordingDirectProgress struct {
	mu        sync.Mutex
	snapshots []string
	closedOut string
	closedErr error
}

func (p *recordingDirectProgress) Context(ctx context.Context) context.Context { return ctx }
func (p *recordingDirectProgress) OnStream(llm.StreamEvent) error              { return nil }
func (p *recordingDirectProgress) PlanStepUpdate(*agent.Context, agent.PlanStepUpdate) {
}
func (p *recordingDirectProgress) Result(*agent.Final, *agent.Context) map[string]any {
	return map[string]any{"progress_recorded": true}
}
func (p *recordingDirectProgress) DirectTextSnapshot(text string) {
	p.mu.Lock()
	p.snapshots = append(p.snapshots, text)
	p.mu.Unlock()
}
func (p *recordingDirectProgress) Close(output string, runErr error) {
	p.mu.Lock()
	p.closedOut = output
	p.closedErr = runErr
	p.mu.Unlock()
}

func TestDirectCoderJobRunsUnattendedWithFallbackUsesEnvAndUsage(t *testing.T) {
	stateDir := t.TempDir()
	resolvedStateDir, err := filepath.EvalSymlinks(stateDir)
	if err != nil {
		resolvedStateDir = stateDir
	}
	cronPath := filepath.Join(stateDir, "cron.yaml")
	usageDBPath := filepath.Join(stateDir, "usage.db")

	prevResolve := resolveAwarenessCoderCommand
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapperPath := filepath.Join(t.TempDir(), "fake-claude")
	wrapperScript := fmt.Sprintf("#!/bin/sh\nexport MM_AWARENESS_CODER_HELPER=1\nexec %q -test.run=^TestHelperAwarenessCoderCLI$ -- \"$@\"\n", exe)
	if err := os.WriteFile(wrapperPath, []byte(wrapperScript), 0o755); err != nil {
		t.Fatal(err)
	}
	resolveAwarenessCoderCommand = func(_ shellenv.CoderEnv, backend string) (string, []string, error) {
		if backend != "claude" {
			return "", nil, fmt.Errorf("unexpected backend %s", backend)
		}
		return wrapperPath, os.Environ(), nil
	}
	t.Cleanup(func() { resolveAwarenessCoderCommand = prevResolve })

	// Store an upstream job and its finished run record so `uses` is resolved into the coder prompt.
	cstore := cronstore.NewStore(cronPath)
	upstream := cronstore.Task{ID: "job-upstream", Title: "Build", Cron: "0 1 * * *", Content: "Build artifacts"}
	downstream := cronstore.Task{
		ID:      "job-coder",
		Title:   "Deploy with Claude",
		Cron:    "0 2 * * *",
		Content: "Inspect upstream and deploy",
		Coder:   "claude",
		Uses:    []cronstore.Use{{JobID: "job-upstream"}},
		BashEnv: []cronstore.BashEnvRef{{Name: "REPORT_MODE", Value: "nightly"}},
	}
	if err := cstore.Write(cronstore.File{Tasks: []cronstore.Task{upstream, downstream}}); err != nil {
		t.Fatal(err)
	}

	taskStore := daemonruntime.NewMemoryStore(20)
	now := time.Now().UTC()
	if err := taskStore.Upsert(daemonruntime.TaskInfo{
		ID:         "cron:upstream-1",
		TopicID:    daemonruntime.CronTopicID("job-upstream"),
		Status:     daemonruntime.TaskDone,
		Task:       "Build artifacts",
		CreatedAt:  now.Add(-time.Minute),
		FinishedAt: &now,
		Result: map[string]any{
			"final": map[string]any{"output": "upstream-build-ok"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	progress := &recordingDirectProgress{}
	var startedRun TopicRun
	topicID := daemonruntime.CronTopicID("job-coder")
	scope := topiccontext.Scope{Runtime: "console", ConversationKey: "console:" + topicID, TopicID: topicID}

	panicLLM := &panicAwarenessLLMClient{t: t}
	deps := depsutil.CommonDependencies{
		RuntimePaths: runtimepaths.Paths{
			StateDir:    stateDir,
			UsageDBPath: usageDBPath,
		},
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			t.Fatalf("unexpected PromptSpec call during direct-coder job")
			return agent.PromptSpec{}, nil, nil
		},
	}

	summary, err := runAwarenessTask(context.Background(), deps, awarenessTaskOptions{
		Behavior:       awarenessutil.BehaviorCron,
		Client:         panicLLM,
		DecisionClient: panicLLM,
		DecisionModel:  "panic-decision",
		Task:           downstream.Content,
		TaskRunID:      "cron:direct-coder-1",
		Coder:          "claude",
		BashEnv:        downstream.BashEnv,
		TaskStore:      taskStore,
		TaskProgress: func(string, string, *slog.Logger) TaskProgress {
			return progress
		},
		TopicID:      topicID,
		TopicTitle:   downstream.Title,
		ContextScope: scope,
		ToolEnv: func(s topiccontext.Scope) map[string]string {
			return map[string]string{"MISTERMORPH_SESSION_ID": s.ConversationKey}
		},
		TopicRunStarted: func(r TopicRun) {
			startedRun = r
		},
		Job:        &downstream,
		JobCause:   cronstore.RunCause{Kind: cronstore.CausePoke, TriggerID: "trg-poke"},
		SourceData: awarenessdomain.PokeInput{HasBody: true, ContentType: "text/plain", BodyText: "webhook-payload-42"},
		CronPath:   cronPath,
	})
	if err != nil {
		t.Fatalf("runAwarenessTask(direct coder) error = %v", err)
	}

	for _, want := range []string{
		"cwd=" + resolvedStateDir,
		"bypass=true",
		"mode=nightly",
		"sess=console:_cron_job-coder",
		"has_upstream=true",
		"has_poke=true",
	} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary = %q, missing %q", summary, want)
		}
	}

	if startedRun.Coder != "claude" || startedRun.Model != "Claude Code" || startedRun.Provider != "" {
		t.Fatalf("startedRun = %+v, want Coder=claude Model='Claude Code'", startedRun)
	}
	recorded, ok := taskStore.Get("cron:direct-coder-1")
	if !ok || recorded.Status != daemonruntime.TaskDone || recorded.Model != "Claude Code" {
		t.Fatalf("recorded task = %+v, ok=%v", recorded, ok)
	}
	if len(progress.snapshots) == 0 || progress.closedErr != nil || !strings.Contains(progress.closedOut, "mode=nightly") {
		t.Fatalf("progress snapshots=%v closedOut=%q closedErr=%v", progress.snapshots, progress.closedOut, progress.closedErr)
	}

	usageStore, err := llmstats.OpenUsageStore(context.Background(), usageDBPath, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore() error = %v", err)
	}
	defer func() { _ = usageStore.Close() }()
	records, err := usageStore.Records(context.Background(), 10)
	if err != nil {
		t.Fatalf("Records() error = %v", err)
	}
	if len(records) != 1 || records[0].Provider != "claude-code" || records[0].Operation != "coder" || records[0].RunID != "cron:direct-coder-1" || records[0].InputTokens != 120 || records[0].OutputTokens != 30 {
		t.Fatalf("usage records = %+v, want 1 claude-code coder record (120 in / 30 out)", records)
	}
}

func TestCoderBackendDisplayNameCopilot(t *testing.T) {
	if got := coderBackendDisplayName(taskdomain.TopicCoderCopilot); got != "GitHub Copilot CLI" {
		t.Fatalf("coderBackendDisplayName(copilot) = %q, want GitHub Copilot CLI", got)
	}
}

func TestCoderBackendDisplayNameMuse(t *testing.T) {
	if got := coderBackendDisplayName(taskdomain.TopicCoderMuse); got != "Muse Code" {
		t.Fatalf("coderBackendDisplayName(muse) = %q, want Muse Code", got)
	}
}
