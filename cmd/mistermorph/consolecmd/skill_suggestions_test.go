package consolecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/skillextract"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/viper"
)

func newSkillExtractTestEnv(t *testing.T, autoExtractEnabled bool, llmHandler func(context.Context, llm.Request) (llm.Result, error)) (*server, *consoleLocalRuntime, *consoleLocalRuntimeGeneration, string) {
	t.Helper()
	stateDir := t.TempDir()
	configPath := filepath.Join(stateDir, "config.yaml")
	initialYAML := "skills:\n  enabled: true\n  load:\n    - existing-only\n  auto_extract:\n    enabled: " +
		map[bool]string{true: "true", false: "false"}[autoExtractEnabled] + "\n    min_tool_calls: 3\n"
	if err := os.WriteFile(configPath, []byte(initialYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	prevConfig := viper.GetString("config")
	viper.Set("config", configPath)
	t.Cleanup(func() {
		viper.Set("config", prevConfig)
	})

	reader := viper.New()
	configdefaults.Apply(reader)
	reader.Set("file_state_dir", stateDir)
	reader.Set("skills.enabled", true)
	reader.Set("skills.load", []string{"existing-only"})
	reader.Set("skills.auto_extract.enabled", autoExtractEnabled)
	reader.Set("skills.auto_extract.min_tool_calls", 3)

	store, err := daemonruntime.NewConsoleFileStore(daemonruntime.ConsoleFileStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	paths := runtimepaths.FromReader(reader)
	gen := &consoleLocalRuntimeGeneration{
		reader: reader,
		paths:  paths,
		commonDeps: depsutil.CommonDependencies{
			ResolveLLMRoute: func(purpose string) (llmutil.ResolvedRoute, error) {
				if purpose == llmutil.RoutePurposeDecision {
					return llmutil.ResolvedRoute{
						Purpose:      llmutil.RoutePurposeDecision,
						Profile:      "judge",
						ClientConfig: llmconfig.ClientConfig{Provider: "typesafe", Model: "jev-1.13.0", EvaluateOnly: true},
					}, nil
				}
				return llmutil.ResolvedRoute{
					Purpose:      llmutil.RoutePurposeMainLoop,
					Profile:      "default",
					ClientConfig: llmconfig.ClientConfig{Provider: "openai_resp", Model: "gpt-test"},
				}, nil
			},
			CreateLLMClient: func(route llmutil.ResolvedRoute) (llm.Client, error) {
				if route.ClientConfig.Provider == "typesafe" {
					return topicNamingClientFunc(func(context.Context, llm.Request) (llm.Result, error) {
						return llm.Result{}, errors.New("typesafe supports Evaluate, not Chat")
					}), nil
				}
				return topicNamingClientFunc(llmHandler), nil
			},
		},
	}

	rt := &consoleLocalRuntime{
		store:                 store,
		consoleExecutionState: newConsoleExecutionState(nil, nil),
		streamHub:             newConsoleStreamHub(),
		notificationHub:       newConsoleNotificationHub(),
		generation:            gen,
		runtimePaths:          paths,
		runtimePathsSet:       true,
	}
	t.Cleanup(func() {
		rt.consoleExecutionState.close()
		_ = agentdb.CachedStateDir(stateDir).Close()
	})

	srv := &server{
		cfg: serveConfig{
			basePath:   "/",
			configPath: configPath,
			stateDir:   stateDir,
		},
		localRuntime:  rt,
		streamTickets: newSessionStore(""),
		configSaved:   make(chan struct{}, 1),
	}
	return srv, rt, gen, stateDir
}

func upsertCompletedTaskWithTools(t *testing.T, store *daemonruntime.ConsoleFileStore, topicID, taskID, prompt, reply string, toolNames []string) {
	t.Helper()
	entries := make([]map[string]any, 0, len(toolNames))
	for i, name := range toolNames {
		entries = append(entries, map[string]any{
			"seq": i + 1,
			"event": map[string]any{
				"kind":      "tool_done",
				"tool_name": name,
				"args":      map[string]any{"step": i + 1},
				"text":      "done",
			},
		})
	}
	now := time.Now().UTC()
	err := store.Upsert(daemonruntime.TaskInfo{
		ID:         taskID,
		TopicID:    topicID,
		Task:       prompt,
		Status:     daemonruntime.TaskDone,
		CreatedAt:  now,
		FinishedAt: &now,
		Result: map[string]any{
			"final":   map[string]any{"output": reply},
			"metrics": map[string]any{"tool_calls": len(toolNames)},
			"trace":   map[string]any{"entries": entries},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestConsoleSkillSuggestions_DisabledMakesZeroLLMCalls(t *testing.T) {
	var llmCalls atomic.Int32
	_, rt, gen, _ := newSkillExtractTestEnv(t, false, func(context.Context, llm.Request) (llm.Result, error) {
		llmCalls.Add(1)
		return llm.Result{}, nil
	})
	upsertCompletedTaskWithTools(t, rt.store, "topic_1", "task_1", "Automate release", "Done.", []string{"bash", "read_file", "write_file", "bash"})

	prep, ok := rt.preparePostTurnSkillExtraction(consoleLocalTaskJob{
		TaskID:     "task_1",
		TopicID:    "topic_1",
		Task:       "Automate release",
		Trigger:    daemonruntime.TaskTrigger{Source: "ui"},
		Generation: gen,
	})
	if ok || prep.store != nil {
		t.Fatalf("expected disabled auto_extract to short-circuit, got ok=%v", ok)
	}
	if llmCalls.Load() != 0 {
		t.Fatalf("llmCalls = %d, want 0", llmCalls.Load())
	}
}

func TestConsoleSkillSuggestions_EndToEndStreamAcceptEditAndDismiss(t *testing.T) {
	var llmCalls atomic.Int32
	srv, rt, gen, stateDir := newSkillExtractTestEnv(t, true, func(_ context.Context, req llm.Request) (llm.Result, error) {
		if req.Scene != skillextract.UsageScene {
			t.Errorf("scene = %q, want %q", req.Scene, skillextract.UsageScene)
		}
		n := llmCalls.Add(1)
		if n%2 == 1 {
			return llm.Result{Text: `{"worthy":true,"skill_id":"db-migration-check","description":"Verify SQLite migrations safely","reasoning":"reusable multi-step check","existing_skill_to_update":null}`}, nil
		}
		return llm.Result{Text: "---\nname: DB Migration Check\ndescription: Verify SQLite migrations: schema and rollback\n---\n\n# DB Migration Check\n\n1. Inspect migrations.\n2. Run test suite.\n"}, nil
	})

	upsertCompletedTaskWithTools(t, rt.store, "topic_dev", "task_1", "Check SQLite migrations", "All migrations verified.", []string{"read_file", "bash", "bash"})

	taskFrames, unsubTask := rt.streamHub.Subscribe("task_1")
	defer unsubTask()
	topicFrames, unsubTopic := rt.streamHub.SubscribeTopic("topic_dev")
	defer unsubTopic()

	job := consoleLocalTaskJob{
		TaskID:     "task_1",
		TopicID:    "topic_dev",
		Task:       "Check SQLite migrations",
		Trigger:    daemonruntime.TaskTrigger{Source: "ui"},
		Generation: gen,
	}
	prep, ok := rt.preparePostTurnSkillExtraction(job)
	if !ok {
		t.Fatal("expected preparePostTurnSkillExtraction to succeed")
	}
	rt.streamHub.PublishFinalWithSkillExtract("task_1", "All migrations verified.", true)
	rt.launchPostTurnSkillExtraction(job, prep)

	var pushed *skillextract.Suggestion
	deadline := time.After(3 * time.Second)
	for pushed == nil {
		select {
		case frame := <-taskFrames:
			if frame.SkillSuggestion != nil {
				pushed = frame.SkillSuggestion
			}
		case <-deadline:
			t.Fatal("timed out waiting for skill_suggestion frame on task stream")
		}
	}
	select {
	case topicFrame := <-topicFrames:
		if topicFrame.SkillSuggestion == nil || topicFrame.SkillSuggestion.ID != pushed.ID {
			t.Fatalf("topic stream frame = %+v, want suggestion %s", topicFrame, pushed.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("expected suggestion frame on topic stream")
	}

	// Scope guard: SKILL.md must NOT exist on disk before explicit accept!
	skillsRoot := filepath.Join(stateDir, "skills")
	if _, err := os.Stat(filepath.Join(skillsRoot, "db-migration-check", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("SKILL.md written before accept: %v", err)
	}

	handler := srv.handler()

	// 1. GET /api/topics/{topic_id}/skill-suggestions returns the pending suggestion.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/topics/topic_dev/skill-suggestions", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET skill-suggestions status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Suggestions []skillextract.Suggestion `json:"suggestions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Suggestions) != 1 || listResp.Suggestions[0].ID != pushed.ID || listResp.Suggestions[0].Status != skillextract.StatusPending {
		t.Fatalf("listed suggestions = %+v", listResp.Suggestions)
	}

	// Explicit empty skill_id in edited accept body is rejected with 400 and keeps suggestion pending.
	emptyIDBody, _ := json.Marshal(map[string]any{"skill_id": "   "})
	badAcceptRec := httptest.NewRecorder()
	handler.ServeHTTP(badAcceptRec, httptest.NewRequest(http.MethodPost, "/api/skill-suggestions/"+pushed.ID+"/accept", bytes.NewReader(emptyIDBody)))
	if badAcceptRec.Code != http.StatusBadRequest {
		t.Fatalf("POST accept with empty skill_id status = %d, want 400", badAcceptRec.Code)
	}

	// 2. POST /api/skill-suggestions/{id}/accept with edited skill_id & content writes SKILL.md,
	//    enables skill in config.yaml, and marks accepted.
	editedBody, _ := json.Marshal(map[string]any{
		"skill_id": "sqlite-migration-audit",
		"content":  "---\nname: SQLite Migration Audit\ndescription: Audit SQLite schema migrations: dry-run and verify\n---\n\n# SQLite Migration Audit\n\nEdited reusable instructions.\n",
	})
	acceptRec := httptest.NewRecorder()
	handler.ServeHTTP(acceptRec, httptest.NewRequest(http.MethodPost, "/api/skill-suggestions/"+pushed.ID+"/accept", bytes.NewReader(editedBody)))
	if acceptRec.Code != http.StatusOK {
		t.Fatalf("POST accept status = %d, body = %s", acceptRec.Code, acceptRec.Body.String())
	}
	writtenBytes, err := os.ReadFile(filepath.Join(skillsRoot, "sqlite-migration-audit", "SKILL.md"))
	if err != nil {
		t.Fatalf("expected SKILL.md written after accept: %v", err)
	}
	if !strings.Contains(string(writtenBytes), "Edited reusable instructions.") {
		t.Fatalf("written SKILL.md = %q", string(writtenBytes))
	}
	cfgBytes, err := os.ReadFile(filepath.Join(stateDir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgBytes), "sqlite-migration-audit") {
		t.Fatalf("expected accepted skill added to skills.load in config.yaml:\n%s", string(cfgBytes))
	}

	// Duplicate accept returns 409 Conflict.
	dupAccept := httptest.NewRecorder()
	handler.ServeHTTP(dupAccept, httptest.NewRequest(http.MethodPost, "/api/skill-suggestions/"+pushed.ID+"/accept", nil))
	if dupAccept.Code != http.StatusConflict {
		t.Fatalf("duplicate accept status = %d, want 409", dupAccept.Code)
	}

	// 3. Create a second suggestion in another topic and POST /api/skill-suggestions/{id}/dismiss:
	//    marks dismissed, mutes topic, increments backoff once (duplicate dismiss is 409 without double increment),
	//    and broadcasts dismissal frame.
	store, _ := srv.skillExtractStore()
	sug2, err := store.CreateSuggestion(context.Background(), skillextract.Suggestion{
		TopicID:     "topic_two",
		AfterTaskID: "task_9",
		SkillID:     "docker-clean",
		Name:        "Docker Clean",
		Description: "Prune stale test containers",
		Content:     "---\nname: Docker Clean\ndescription: Prune stale test containers\n---\n\n# Docker Clean\n",
		Action:      skillextract.ActionCreate,
	}, "", 4)
	if err != nil {
		t.Fatal(err)
	}
	topicTwoFrames, unsubTopicTwo := rt.streamHub.SubscribeTopic("topic_two")
	defer unsubTopicTwo()

	dismissRec := httptest.NewRecorder()
	handler.ServeHTTP(dismissRec, httptest.NewRequest(http.MethodPost, "/api/skill-suggestions/"+sug2.ID+"/dismiss", nil))
	if dismissRec.Code != http.StatusOK {
		t.Fatalf("POST dismiss status = %d, body = %s", dismissRec.Code, dismissRec.Body.String())
	}
	select {
	case broadcast := <-topicTwoFrames:
		if broadcast.SkillSuggestion == nil || broadcast.SkillSuggestion.Status != skillextract.StatusDismissed {
			t.Fatalf("dismiss broadcast frame = %+v", broadcast)
		}
	case <-time.After(time.Second):
		t.Fatal("expected dismiss broadcast on topic stream")
	}

	dupDismiss := httptest.NewRecorder()
	handler.ServeHTTP(dupDismiss, httptest.NewRequest(http.MethodPost, "/api/skill-suggestions/"+sug2.ID+"/dismiss", nil))
	if dupDismiss.Code != http.StatusConflict {
		t.Fatalf("duplicate dismiss status = %d, want 409", dupDismiss.Code)
	}
	gs, err := store.GlobalState(context.Background())
	if err != nil || gs.ConsecutiveDismissals != 1 {
		t.Fatalf("GlobalState after dismiss + dup dismiss = %+v, %v; want ConsecutiveDismissals=1", gs, err)
	}
	ts, err := store.TopicState(context.Background(), "topic_two")
	if err != nil || !ts.Muted {
		t.Fatalf("TopicState after dismiss = %+v, %v; want Muted=true", ts, err)
	}
}

func TestConsoleSkillSuggestions_HookErrorDoesNotFailCompletedTask(t *testing.T) {
	_, rt, gen, _ := newSkillExtractTestEnv(t, true, func(context.Context, llm.Request) (llm.Result, error) {
		return llm.Result{}, errors.New("upstream llm 503")
	})
	upsertCompletedTaskWithTools(t, rt.store, "topic_err", "task_err", "Complex task", "Task succeeded.", []string{"bash", "bash", "bash"})
	frames, unsub := rt.streamHub.Subscribe("task_err")
	defer unsub()

	job := consoleLocalTaskJob{
		TaskID:     "task_err",
		TopicID:    "topic_err",
		Task:       "Complex task",
		Trigger:    daemonruntime.TaskTrigger{Source: "ui"},
		Generation: gen,
	}
	prep, ok := rt.preparePostTurnSkillExtraction(job)
	if !ok {
		t.Fatal("expected gate pass")
	}
	rt.streamHub.PublishFinalWithSkillExtract("task_err", "Task succeeded.", true)
	rt.launchPostTurnSkillExtraction(job, prep)

	gotExtractDone := false
	deadline := time.After(2 * time.Second)
	for !gotExtractDone {
		select {
		case f := <-frames:
			if f.SkillExtractDone {
				gotExtractDone = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for SkillExtractDone on LLM error")
		}
	}
	stored, exists := rt.store.Get("task_err")
	if !exists || stored.Status != daemonruntime.TaskDone {
		t.Fatalf("completed task status changed after hook failure: %+v", stored)
	}
}

func TestConsoleSkillSuggestions_LateStreamSubscriberAndClearReset(t *testing.T) {
	_, rt, gen, _ := newSkillExtractTestEnv(t, true, func(_ context.Context, _ llm.Request) (llm.Result, error) {
		return llm.Result{Text: `{"worthy":false,"skill_id":"","description":"","reasoning":"trivial","existing_skill_to_update":null}`}, nil
	})

	// 1. Late subscriber connecting after PublishFinalWithSkillExtract(..., true) still receives
	//    the pending final frame and subsequent suggestion/extract-done frame.
	rt.streamHub.PublishFinalWithSkillExtract("task_late", "Completed answer.", true)
	frames, unsub := rt.streamHub.Subscribe("task_late")
	defer unsub()

	select {
	case initial := <-frames:
		if !initial.Done || !initial.SkillExtractPending || initial.Text != "Completed answer." {
			t.Fatalf("late subscriber initial frame = %+v", initial)
		}
	case <-time.After(time.Second):
		t.Fatal("expected cached pending final frame for late subscriber")
	}

	rt.streamHub.PublishSkillExtractDone("topic_late", "task_late")
	select {
	case doneFrame := <-frames:
		if !doneFrame.SkillExtractDone || doneFrame.SkillExtractPending || doneFrame.Text != "Completed answer." {
			t.Fatalf("late subscriber extract-done frame = %+v", doneFrame)
		}
	case <-time.After(time.Second):
		t.Fatal("expected extract-done frame for late subscriber")
	}

	// 2. Dismissing a suggestion mutes the topic, and resetTopicSkillExtractionOnClear unmutes it.
	store := rt.skillExtractStore(gen)
	sug, err := store.CreateSuggestion(context.Background(), skillextract.Suggestion{
		TopicID:     "topic_clear_test",
		AfterTaskID: "t1",
		SkillID:     "test-skill",
		Name:        "Test Skill",
		Description: "Test",
		Content:     "---\nname: Test Skill\ndescription: Test\n---\n# Test\n",
		Action:      skillextract.ActionCreate,
	}, "ep0", 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Dismiss(context.Background(), sug.ID, "ep0"); err != nil {
		t.Fatal(err)
	}
	tsBefore, err := store.TopicState(context.Background(), "topic_clear_test")
	if err != nil || !tsBefore.Muted {
		t.Fatalf("TopicState before /clear = %+v, %v; want Muted=true", tsBefore, err)
	}
	rt.resetTopicSkillExtractionOnClear(context.Background(), gen, "topic_clear_test", "clear_task_2")
	tsAfter, err := store.TopicState(context.Background(), "topic_clear_test")
	if err != nil || tsAfter.Muted || tsAfter.LastAnalyzedToolCalls != 0 || tsAfter.ClearEpoch != "clear_task_2" {
		t.Fatalf("TopicState after /clear = %+v, %v; want unmuted with epoch clear_task_2", tsAfter, err)
	}
}
