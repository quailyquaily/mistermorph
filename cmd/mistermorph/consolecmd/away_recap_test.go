package consolecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/viper"
)

type stubAwayRecapLLM struct {
	mu           sync.Mutex
	calls        int
	evaluateOnly bool
	provider     string
	requests     []llm.Request
	reply        func(req llm.Request) (llm.Result, error)
}

func (s *stubAwayRecapLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	s.mu.Lock()
	s.calls++
	s.requests = append(s.requests, req)
	evaluateOnly := s.evaluateOnly
	provider := s.provider
	reply := s.reply
	s.mu.Unlock()
	if provider == "typesafe" {
		return llm.Result{}, fmt.Errorf("typesafe supports Evaluate, not Chat")
	}
	if evaluateOnly {
		return llm.Result{}, fmt.Errorf("a decision-only profile supports Evaluate, not Chat")
	}
	if reply != nil {
		return reply(req)
	}
	return llm.Result{
		Text:  `{"ask":"Refactor the auth session store","recap":"I updated the session store and verified the migration tests."}`,
		Usage: llm.Usage{InputTokens: 120, OutputTokens: 28, TotalTokens: 148},
	}, nil
}

func (s *stubAwayRecapLLM) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type awayRecapTestEnv struct {
	t            *testing.T
	stateDir     string
	reader       *viper.Viper
	store        *daemonruntime.ConsoleFileStore
	rt           *consoleLocalRuntime
	srv          *server
	now          time.Time
	nowMu        sync.Mutex
	decisionLLM  *stubAwayRecapLLM
	mainLLM      *stubAwayRecapLLM
	routesCalled []string
	routesMu     sync.Mutex
}

func newAwayRecapTestEnv(t *testing.T, decisionEvaluateOnly bool) *awayRecapTestEnv {
	t.Helper()
	stateDir := t.TempDir()
	reader := viper.New()
	configdefaults.Apply(reader)
	reader.Set("file_state_dir", stateDir)
	reader.Set("file_cache_dir", filepath.Join(stateDir, "cache"))
	paths := runtimepaths.FromReader(reader)

	store, err := daemonruntime.NewConsoleFileStore(daemonruntime.ConsoleFileStoreOptions{
		RootDir:    paths.TaskTargetDir("console"),
		JournalDir: paths.JournalDir,
	})
	if err != nil {
		t.Fatalf("NewConsoleFileStore() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	env := &awayRecapTestEnv{
		t:           t,
		stateDir:    stateDir,
		reader:      reader,
		store:       store,
		now:         time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC),
		decisionLLM: &stubAwayRecapLLM{evaluateOnly: decisionEvaluateOnly},
		mainLLM:     &stubAwayRecapLLM{},
	}

	gen := &consoleLocalRuntimeGeneration{
		reader: reader,
		paths:  paths,
		commonDeps: depsutil.CommonDependencies{
			ResolveLLMRoute: func(purpose string) (llmutil.ResolvedRoute, error) {
				env.routesMu.Lock()
				env.routesCalled = append(env.routesCalled, purpose)
				env.routesMu.Unlock()
				if purpose == llmutil.RoutePurposeDecision {
					provider := "openai"
					if decisionEvaluateOnly {
						provider = "typesafe"
					}
					return llmutil.ResolvedRoute{
						Purpose: purpose,
						Profile: "judge",
						ClientConfig: llmconfig.ClientConfig{
							Provider:     provider,
							Model:        "judge-mini",
							EvaluateOnly: decisionEvaluateOnly,
						},
					}, nil
				}
				return llmutil.ResolvedRoute{
					Purpose: purpose,
					Profile: "default",
					ClientConfig: llmconfig.ClientConfig{
						Provider: "openai",
						Model:    "main-gpt",
					},
				}, nil
			},
			CreateLLMClient: func(route llmutil.ResolvedRoute) (llm.Client, error) {
				var base llm.Client = env.mainLLM
				if route.Purpose == llmutil.RoutePurposeDecision {
					base = env.decisionLLM
				}
				return llmstats.WrapClient(base, llmstats.ClientOptions{
					Provider:     route.ClientConfig.Provider,
					DefaultModel: route.ClientConfig.Model,
					UsageDBPath:  paths.UsageDBPath,
				}), nil
			},
		},
	}

	rt := &consoleLocalRuntime{
		store:                 store,
		consoleExecutionState: &consoleExecutionState{runControl: runtimecontrol.New()},
		streamHub:             newConsoleStreamHub(),
		runtimePaths:          paths,
		runtimePathsSet:       true,
		generation:            gen,
		awayRecapNow: func() time.Time {
			env.nowMu.Lock()
			defer env.nowMu.Unlock()
			return env.now
		},
	}
	runtimeMux := http.NewServeMux()
	daemonruntime.RegisterRoutes(runtimeMux, rt.routesOptions("runtime-token"))
	rt.handler = runtimeMux
	env.rt = rt
	env.srv = &server{
		cfg: serveConfig{
			basePath: "/",
			stateDir: stateDir,
		},
		sessions:     newSessionStore(stateDir),
		localRuntime: rt,
	}
	return env
}

func (e *awayRecapTestEnv) setNow(ts time.Time) {
	e.nowMu.Lock()
	e.now = ts.UTC()
	e.nowMu.Unlock()
}

func (e *awayRecapTestEnv) callAPI(method, topicID string) awayRecapResponse {
	e.t.Helper()
	req := httptest.NewRequest(method, "/api/topics/"+topicID+"/recaps", nil)
	rec := httptest.NewRecorder()
	e.srv.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("%s /api/topics/%s/recaps status = %d, body = %s", method, topicID, rec.Code, rec.Body.String())
	}
	var out awayRecapResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	return out
}

func toolResultWithSteps(output string, toolName string) map[string]any {
	return map[string]any{
		"final":   &agent.Final{Output: output},
		"metrics": map[string]any{"tool_calls": 1},
		"activity": map[string]any{
			"history": []map[string]any{
				{"kind": "tool", "name": toolName, "status": "done", "summary": "ran " + toolName},
			},
		},
	}
}

func plainResult(output string) map[string]any {
	return map[string]any{
		"final": &agent.Final{Output: output},
	}
}

func TestAwayRecapGETZeroLLMAndPOSTEligibilityGates(t *testing.T) {
	env := newAwayRecapTestEnv(t, false)
	topic, err := env.store.CreateNamedTopic("Auth work")
	if err != nil {
		t.Fatal(err)
	}
	t0 := env.now.Add(-20 * time.Minute)
	doneAt := t0.Add(time.Minute)

	// 1. Single-turn plain Q&A with 0 tools -> trivial (zero LLM on both GET and POST).
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "t1",
		TopicID:    topic.ID,
		Task:       "What is 2 + 2?",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  t0,
		StartedAt:  &t0,
		FinishedAt: &doneAt,
		Result:     plainResult("4"),
	}); err != nil {
		t.Fatal(err)
	}

	getResp := env.callAPI(http.MethodGet, topic.ID)
	if !getResp.Enabled || getResp.QuietMinutes != 5 || len(getResp.Recaps) != 0 {
		t.Fatalf("GET = %+v", getResp)
	}
	postTrivial := env.callAPI(http.MethodPost, topic.ID)
	if postTrivial.Status != awayRecapStatusSkipped || postTrivial.Reason != awayRecapReasonTrivial {
		t.Fatalf("POST trivial = %+v", postTrivial)
	}
	if env.decisionLLM.callCount()+env.mainLLM.callCount() != 0 {
		t.Fatalf("LLM calls on GET + trivial POST = %d, want 0", env.decisionLLM.callCount()+env.mainLLM.callCount())
	}

	// 2. Disabled config -> skipped/disabled, zero LLM even with tool work.
	t2At := env.now.Add(-10 * time.Minute)
	t2Done := t2At.Add(30 * time.Second)
	beforeTask2, _ := env.store.Get("t1")
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "t2",
		TopicID:    topic.ID,
		Task:       "Run the session store tests",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  t2At,
		StartedAt:  &t2At,
		FinishedAt: &t2Done,
		Result:     toolResultWithSteps("All tests pass.", "bash"),
	}); err != nil {
		t.Fatal(err)
	}
	env.reader.Set("console.away_recap.enabled", false)
	postDisabled := env.callAPI(http.MethodPost, topic.ID)
	if postDisabled.Enabled || postDisabled.Status != awayRecapStatusSkipped || postDisabled.Reason != awayRecapReasonDisabled {
		t.Fatalf("POST disabled = %+v", postDisabled)
	}
	if env.decisionLLM.callCount() != 0 {
		t.Fatalf("LLM calls while disabled = %d", env.decisionLLM.callCount())
	}
	env.reader.Set("console.away_recap.enabled", true)

	// 3. Not quiet yet (now - latestActivityAt < 5m) -> skipped/not_quiet, zero LLM.
	env.setNow(t2Done.Add(3 * time.Minute))
	postNotQuiet := env.callAPI(http.MethodPost, topic.ID)
	if postNotQuiet.Status != awayRecapStatusSkipped || postNotQuiet.Reason != awayRecapReasonNotQuiet {
		t.Fatalf("POST not_quiet = %+v", postNotQuiet)
	}
	if env.decisionLLM.callCount() != 0 {
		t.Fatalf("LLM calls while not quiet = %d", env.decisionLLM.callCount())
	}

	// 4. Busy (running without awaiting_answer, or queued) -> skipped/busy, zero LLM.
	env.setNow(t2Done.Add(15 * time.Minute))
	runStart := t2Done.Add(2 * time.Minute)
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:        "t3",
		TopicID:   topic.ID,
		Task:      "Deploy staging",
		Status:    daemonruntime.TaskRunning,
		CreatedAt: runStart,
		StartedAt: &runStart,
	}); err != nil {
		t.Fatal(err)
	}
	postBusy := env.callAPI(http.MethodPost, topic.ID)
	if postBusy.Status != awayRecapStatusSkipped || postBusy.Reason != awayRecapReasonBusy {
		t.Fatalf("POST busy(running) = %+v", postBusy)
	}

	// 5. Blocked-settled (pending approval with >= quiet_minutes zero activity) -> ALLOWED!
	pendingAt := runStart.Add(time.Minute)
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:                "t3",
		TopicID:           topic.ID,
		Task:              "Deploy staging",
		Status:            daemonruntime.TaskPending,
		CreatedAt:         runStart,
		StartedAt:         &runStart,
		PendingAt:         &pendingAt,
		ApprovalRequestID: "ap-1",
	}); err != nil {
		t.Fatal(err)
	}
	env.decisionLLM.reply = func(req llm.Request) (llm.Result, error) {
		return llm.Result{
			Text:  `{"ask":"Deploy staging after running tests","recap":"I ran the tests and am waiting for your approval to deploy staging."}`,
			Usage: llm.Usage{InputTokens: 90, OutputTokens: 25, TotalTokens: 115},
		}, nil
	}
	postBlocked := env.callAPI(http.MethodPost, topic.ID)
	if postBlocked.Status != awayRecapStatusGenerated || postBlocked.Recap == nil || postBlocked.Recap.AfterTaskID != "t3" {
		t.Fatalf("POST blocked(pending) = %+v", postBlocked)
	}
	if postBlocked.Recap.ID != agentdb.TopicRecapID(topic.ID, "t3") {
		t.Fatalf("recap ID = %q, want %q", postBlocked.Recap.ID, agentdb.TopicRecapID(topic.ID, "t3"))
	}
	if env.decisionLLM.callCount() != 1 || env.mainLLM.callCount() != 0 {
		t.Fatalf("decision calls = %d, main calls = %d", env.decisionLLM.callCount(), env.mainLLM.callCount())
	}

	// Journal task records must never be mutated by recap generation.
	afterTask1, _ := env.store.Get("t1")
	if !reflect.DeepEqual(beforeTask2, afterTask1) {
		t.Fatalf("journal task t1 mutated: before=%+v after=%+v", beforeTask2, afterTask1)
	}

	// 6. Calling POST again at the same anchor and same state -> cached / already_covered, zero LLM.
	postCached := env.callAPI(http.MethodPost, topic.ID)
	if postCached.Status != awayRecapStatusCached || postCached.Reason != awayRecapReasonAlreadyCovered {
		t.Fatalf("POST already_covered = %+v", postCached)
	}
	if env.decisionLLM.callCount() != 1 {
		t.Fatalf("LLM calls increased on cached POST: %d", env.decisionLLM.callCount())
	}

	// 7. Task t3 finishes later (state changed at same anchor!) and goes quiet -> updates recap at t3!
	finishAt := env.now.Add(2 * time.Minute)
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "t3",
		TopicID:    topic.ID,
		Task:       "Deploy staging",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  runStart,
		StartedAt:  &runStart,
		PendingAt:  &pendingAt,
		ResumedAt:  &finishAt,
		FinishedAt: &finishAt,
		Result:     toolResultWithSteps("Staging deployed.", "bash"),
	}); err != nil {
		t.Fatal(err)
	}
	env.setNow(finishAt.Add(6 * time.Minute))
	env.decisionLLM.reply = func(req llm.Request) (llm.Result, error) {
		return llm.Result{
			Text:  `{"ask":"Deploy staging after running tests","recap":"I completed the staging deployment after your approval."}`,
			Usage: llm.Usage{InputTokens: 95, OutputTokens: 20, TotalTokens: 115},
		}, nil
	}
	postSettled := env.callAPI(http.MethodPost, topic.ID)
	if postSettled.Status != awayRecapStatusGenerated || len(postSettled.Recaps) != 1 || !strings.Contains(postSettled.Recaps[0].Recap, "completed the staging deployment") {
		t.Fatalf("POST settled update = %+v", postSettled)
	}

	// 8. Incognito topic, awareness topic, and quiet cron topic -> skipped, zero extra LLM calls.
	beforeCalls := env.decisionLLM.callCount()
	incTopicID := "inc-1"
	if ok, err := env.store.ReserveIncognitoTopic(incTopicID); err != nil || !ok {
		t.Fatalf("ReserveIncognitoTopic() = %v, %v", ok, err)
	}
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "inc-task-1",
		TopicID:    incTopicID,
		Task:       "Secret work",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  t0,
		FinishedAt: &doneAt,
		Result:     toolResultWithSteps("Done.", "bash"),
	}); err != nil {
		t.Fatal(err)
	}
	if res := env.callAPI(http.MethodPost, incTopicID); res.Status != awayRecapStatusSkipped || res.Reason != awayRecapReasonIncognito || len(res.Recaps) != 0 {
		t.Fatalf("incognito POST = %+v", res)
	}

	cronID := "_cron_nightly"
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "cron-1",
		TopicID:    cronID,
		Task:       "Check backups",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  t0,
		FinishedAt: &doneAt,
		Result:     map[string]any{"final": &agent.Final{Output: "Nothing to do."}, daemonruntime.TaskResultOutcomeKey: daemonruntime.TaskOutcomeNothing},
	}); err != nil {
		t.Fatal(err)
	}
	if res := env.callAPI(http.MethodPost, cronID); res.Status != awayRecapStatusSkipped || res.Reason != awayRecapReasonQuietTopic {
		t.Fatalf("quiet cron POST = %+v", res)
	}

	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "aw-1",
		TopicID:    daemonruntime.ConsoleAwarenessTopicID,
		Task:       "Heartbeat",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  t0,
		FinishedAt: &doneAt,
		Result:     toolResultWithSteps("Checked.", "bash"),
	}); err != nil {
		t.Fatal(err)
	}
	if res := env.callAPI(http.MethodPost, daemonruntime.ConsoleAwarenessTopicID); res.Status != awayRecapStatusSkipped || res.Reason != awayRecapReasonAwareness {
		t.Fatalf("awareness POST = %+v", res)
	}
	if env.decisionLLM.callCount() != beforeCalls {
		t.Fatalf("LLM called on incognito/quiet-cron/awareness: got %d, want %d", env.decisionLLM.callCount(), beforeCalls)
	}
}

func TestAwayRecapAwaitingAnswerBlockedAllowedAndSingleflight(t *testing.T) {
	env := newAwayRecapTestEnv(t, false)
	topic, err := env.store.CreateNamedTopic("Migration")
	if err != nil {
		t.Fatal(err)
	}
	t0 := env.now.Add(-12 * time.Minute)
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:        "ask-task",
		TopicID:   topic.ID,
		Task:      "Migrate the users table",
		Status:    daemonruntime.TaskRunning,
		CreatedAt: t0,
		StartedAt: &t0,
	}); err != nil {
		t.Fatal(err)
	}
	// Register an open question on RunControl so AwaitingAnswer("console", "ask-task") is true.
	lease, err := env.rt.runControl.StartLease(context.Background(), 0, runtimecontrol.ActiveRun{
		Runtime:         "console",
		ConversationKey: "console:" + topic.ID,
		TaskID:          "ask-task",
	})
	if err != nil {
		t.Fatalf("StartLease() error = %v", err)
	}
	defer lease.Finish()
	openQ, err := lease.OpenQuestion("q-1", []string{"Drop legacy column", "Keep legacy column"}, true)
	if err != nil {
		t.Fatalf("OpenQuestion() error = %v", err)
	}
	defer openQ.Close()
	if !env.rt.runControl.AwaitingAnswer("console", "ask-task") {
		t.Fatal("AwaitingAnswer did not become true")
	}

	var inFlight atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	env.decisionLLM.reply = func(req llm.Request) (llm.Result, error) {
		inFlight.Add(1)
		once.Do(func() { close(started) })
		<-gate
		return llm.Result{
			Text: `{"ask":"Migrate the users table","recap":"I prepared the users table migration and am waiting for your answer on the legacy column."}`,
		}, nil
	}

	const callers = 5
	results := make([]awayRecapResponse, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = env.callAPI(http.MethodPost, topic.ID)
		}(i)
	}
	<-started
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()

	if got := inFlight.Load(); got != 1 {
		t.Fatalf("singleflight LLM calls = %d, want 1", got)
	}
	for i, res := range results {
		if res.Status != awayRecapStatusGenerated || len(res.Recaps) != 1 || res.Recaps[0].AfterTaskID != "ask-task" {
			t.Fatalf("caller %d result = %+v", i, res)
		}
	}
}

func TestAwayRecapDecisionEvaluateOnlyFallbackUsageSceneAndLifecyclePrune(t *testing.T) {
	// Configure decision route as EvaluateOnly / typesafe -> must fall back to RoutePurposeMainLoop
	// and record scene "console.away_recap" in usage.db.
	env := newAwayRecapTestEnv(t, true)
	topic, err := env.store.CreateNamedTopic("API Gateway")
	if err != nil {
		t.Fatal(err)
	}
	t1At := env.now.Add(-30 * time.Minute)
	t1Done := t1At.Add(time.Minute)
	t2At := env.now.Add(-20 * time.Minute)
	t2Done := t2At.Add(time.Minute)

	for _, task := range []daemonruntime.TaskInfo{
		{ID: "m1", TopicID: topic.ID, Task: "Inspect gateway routes", Status: daemonruntime.TaskDone, CreatedAt: t1At, FinishedAt: &t1Done, Result: plainResult("Found 4 routes.")},
		{ID: "m2", TopicID: topic.ID, Task: "Add rate limit middleware", Status: daemonruntime.TaskDone, CreatedAt: t2At, FinishedAt: &t2Done, Result: plainResult("Added middleware.")},
	} {
		if err := env.store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}

	resp := env.callAPI(http.MethodPost, topic.ID)
	if resp.Status != awayRecapStatusGenerated || resp.Recap == nil || resp.Recap.Model != "main-gpt" {
		t.Fatalf("fallback POST = %+v", resp)
	}
	if env.decisionLLM.callCount() != 0 || env.mainLLM.callCount() != 1 {
		t.Fatalf("decision calls = %d, main calls = %d; want 0, 1", env.decisionLLM.callCount(), env.mainLLM.callCount())
	}

	// Verify usage.db recorded scene = "console.away_recap".
	usagePath := filepath.Join(env.stateDir, "usage.db")
	records, err := llmstats.ReadUsageRecords(context.Background(), usagePath)
	if err != nil {
		t.Fatalf("ReadUsageRecords() error = %v", err)
	}
	if len(records) != 1 || records[0].Scene != awayRecapScene {
		t.Fatalf("usage.db records = %+v, want 1 record with scene %q", records, awayRecapScene)
	}

	// Replace task m2 via store.ReplaceTopicTasks -> GET is pure read-only (filters out orphan m2
	// in response while leaving DB rows untouched until a write path runs!).
	t3At := env.now.Add(-10 * time.Minute)
	t3Done := t3At.Add(time.Minute)
	replacement := daemonruntime.TaskInfo{
		ID:         "m2_edited",
		TopicID:    topic.ID,
		Task:       "Add token bucket rate limit",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  t3At,
		FinishedAt: &t3Done,
		Result:     plainResult("Added token bucket."),
	}
	removed, err := env.store.ReplaceTopicTasks("m2", replacement, daemonruntime.TaskTrigger{Source: "ui"})
	if err != nil || !reflect.DeepEqual(removed, []string{"m2"}) {
		t.Fatalf("ReplaceTopicTasks() = %v, %v", removed, err)
	}
	afterReplace := env.callAPI(http.MethodGet, topic.ID)
	if len(afterReplace.Recaps) != 0 {
		t.Fatalf("recaps after replace = %+v, want empty (filtered on GET)", afterReplace.Recaps)
	}
	dbCheck, err := env.rt.openTopicRecapsDB(context.Background(), env.rt.generation)
	if err != nil {
		t.Fatal(err)
	}
	rawBeforeWritePrune, err := dbCheck.ListTopicRecaps(context.Background(), topic.ID)
	if err != nil || len(rawBeforeWritePrune) != 1 {
		t.Fatalf("GET must not mutate DB: raw stored rows = %+v, err = %v; want 1", rawBeforeWritePrune, err)
	}
	// Explicit write-path prune (matching local_runtime_edit.go) removes the replaced task's recap from DB.
	env.rt.pruneReplacedTopicRecaps(topic.ID, removed)
	if rawAfterWritePrune, err := dbCheck.ListTopicRecaps(context.Background(), topic.ID); err != nil || len(rawAfterWritePrune) != 0 {
		t.Fatalf("stored rows after pruneReplacedTopicRecaps = %+v, err = %v; want 0", rawAfterWritePrune, err)
	}

	// Generate a new recap at m2_edited, then verify a refused/failed /clear does NOT truncate
	// earlier tasks or delete stored recaps, whereas a finished (TaskDone) /clear does!
	regen := env.callAPI(http.MethodPost, topic.ID)
	if regen.Status != awayRecapStatusGenerated || len(regen.Recaps) != 1 || regen.Recaps[0].AfterTaskID != "m2_edited" {
		t.Fatalf("regen after replace = %+v", regen)
	}

	failedClearAt := env.now.Add(-9*time.Minute - 30*time.Second)
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "clear-refused",
		TopicID:    topic.ID,
		Task:       "/clear",
		Status:     daemonruntime.TaskFailed,
		Error:      "clear refused while busy",
		CreatedAt:  failedClearAt,
		FinishedAt: &failedClearAt,
	}); err != nil {
		t.Fatal(err)
	}
	if afterFailedClear := env.callAPI(http.MethodGet, topic.ID); len(afterFailedClear.Recaps) != 1 || afterFailedClear.Recaps[0].AfterTaskID != "m2_edited" {
		t.Fatalf("failed /clear hid earlier recap on GET: %+v", afterFailedClear)
	}
	if postAfterFailedClear := env.callAPI(http.MethodPost, topic.ID); postAfterFailedClear.Status != awayRecapStatusCached || len(postAfterFailedClear.Recaps) != 1 {
		t.Fatalf("failed /clear altered recap state on POST: %+v", postAfterFailedClear)
	}

	clearAt := env.now.Add(-9 * time.Minute)
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "clear-1",
		TopicID:    topic.ID,
		Task:       "/clear",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  clearAt,
		FinishedAt: &clearAt,
		Result:     plainResult("Session reset."),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.ClearTopicTasks("clear-1"); err != nil {
		t.Fatal(err)
	}
	env.rt.clearTopicRecaps(topic.ID)
	if cleared := env.callAPI(http.MethodGet, topic.ID); len(cleared.Recaps) != 0 {
		t.Fatalf("recaps after /clear = %+v, want empty", cleared.Recaps)
	}

	// Re-add work after /clear and recap, then delete topic -> recaps cleared.
	t4At := env.now.Add(-7 * time.Minute)
	t4Done := t4At.Add(30 * time.Second)
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "m4",
		TopicID:    topic.ID,
		Task:       "Check metrics",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  t4At,
		FinishedAt: &t4Done,
		Result:     toolResultWithSteps("Metrics look healthy.", "bash"),
	}); err != nil {
		t.Fatal(err)
	}
	if post4 := env.callAPI(http.MethodPost, topic.ID); post4.Status != awayRecapStatusGenerated {
		t.Fatalf("post4 = %+v", post4)
	}
	if deleted, err := env.rt.deleteTopic(topic.ID); err != nil || !deleted {
		t.Fatalf("deleteTopic() = %v, %v", deleted, err)
	}
	db, err := env.rt.openTopicRecapsDB(context.Background(), env.rt.generation)
	if err != nil {
		t.Fatal(err)
	}
	if left, err := db.ListTopicRecaps(context.Background(), topic.ID); err != nil || len(left) != 0 {
		t.Fatalf("stored recaps after deleteTopic = %+v, %v", left, err)
	}
}

func TestAwayRecapCondensationCapsRedactionAndOutputLimits(t *testing.T) {
	env := newAwayRecapTestEnv(t, false)
	redactor := guard.NewRedactor(guard.RedactionConfig{
		Enabled:  true,
		Patterns: []guard.RegexPattern{{Name: "custom_tok", Re: `SECRET_TOKEN_[0-9]+`}},
	})

	secretBearer := "Bearer supersecret_token_value_123456"
	secretCustom := "SECRET_TOKEN_998877"
	longAsk := strings.Repeat("Investigate database latency ", 120) + " " + secretBearer
	longReply := strings.Repeat("Measured query plans across shards. ", 120) + " " + secretCustom

	var tasks []daemonruntime.TaskInfo
	base := env.now.Add(-2 * time.Hour)
	for i := 0; i < 9; i++ {
		at := base.Add(time.Duration(i) * 5 * time.Minute)
		done := at.Add(time.Minute)
		status := daemonruntime.TaskDone
		errMsg := ""
		if i == 8 {
			status = daemonruntime.TaskFailed
			errMsg = "connection refused with " + secretBearer
		}
		tasks = append(tasks, daemonruntime.TaskInfo{
			ID:         fmt.Sprintf("k%d", i),
			TopicID:    "topic-caps",
			Task:       fmt.Sprintf("Turn %d: %s", i, longAsk),
			Status:     status,
			Error:      errMsg,
			CreatedAt:  at,
			FinishedAt: &done,
			Result:     toolResultWithSteps(longReply, "bash"),
		})
	}

	opening, tail := env.rt.condenseTopicRecapInput(tasks, "I checked the earlier shard logs using "+secretCustom+".", redactor)
	if n := len([]rune(opening)); n == 0 || n > awayRecapOpeningMaxRunes {
		t.Fatalf("opening runes = %d, want (0, %d]", n, awayRecapOpeningMaxRunes)
	}
	if n := len([]rune(tail)); n == 0 || n > awayRecapTailMaxRunes {
		t.Fatalf("tail runes = %d, want (0, %d]", n, awayRecapTailMaxRunes)
	}
	if !strings.HasPrefix(tail, "Earlier recap: ") {
		t.Fatalf("tail missing Earlier recap prefix: %q", tail[:min(len(tail), 80)])
	}
	if !strings.Contains(tail, "Status: failed") {
		t.Fatalf("tail missing latest task failure note: %q", tail)
	}
	for _, leaked := range []string{"supersecret_token_value_123456", secretCustom} {
		if strings.Contains(opening, leaked) || strings.Contains(tail, leaked) {
			t.Fatalf("secret %q leaked into opening/tail", leaked)
		}
	}

	// Ask limits: <= 20 words, ~40 CJK, max 200 runes, empty when ungrounded.
	if got := sanitizeAwayRecapAsk("Build a dashboard", false, redactor); got != "" {
		t.Fatalf("ungrounded ask = %q, want empty", got)
	}
	manyWordsAsk := "**Please** [build](https://example.com) <b>one</b> two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty twentyone twentytwo"
	gotAsk := sanitizeAwayRecapAsk(manyWordsAsk, true, redactor)
	if strings.ContainsAny(gotAsk, "*<>[]") {
		t.Fatalf("ask still has markup: %q", gotAsk)
	}
	if words := len(strings.Fields(gotAsk)); words > awayRecapAskMaxWords || len([]rune(gotAsk)) > awayRecapAskMaxRunes {
		t.Fatalf("ask words=%d runes=%d (%q)", words, len([]rune(gotAsk)), gotAsk)
	}
	cjkAsk := strings.Repeat("重构数据库会话存储并修复迁移测试", 5)
	gotCJKAsk := sanitizeAwayRecapAsk(cjkAsk, true, redactor)
	if cjkCount := countCJKRunes(gotCJKAsk); cjkCount > awayRecapAskMaxCJK || len([]rune(gotCJKAsk)) > awayRecapAskMaxRunes {
		t.Fatalf("CJK ask cjk=%d runes=%d (%q)", cjkCount, len([]rune(gotCJKAsk)), gotCJKAsk)
	}

	// Recap limits: <= 40 words, ~80 CJK, max 600 runes, 1-2 plain sentences, stripped markdown/HTML.
	rawRecap := "### Summary\n- I **updated** `auth.go` and <script>x</script> ran tests. I also fixed the flaky timeout. I then started a third sentence that should be dropped."
	gotRecap := sanitizeAwayRecapText(rawRecap, redactor)
	if strings.ContainsAny(gotRecap, "#`<>") || strings.Contains(gotRecap, "third sentence") {
		t.Fatalf("recap markup/sentence cap failed: %q", gotRecap)
	}
	longWordRecap := "I " + strings.Repeat("checked ", 55) + "everything."
	cappedWordRecap := sanitizeAwayRecapText(longWordRecap, redactor)
	if words := len(strings.Fields(cappedWordRecap)); words > awayRecapTextMaxWords || len([]rune(cappedWordRecap)) > awayRecapTextMaxRunes {
		t.Fatalf("recap words=%d runes=%d", words, len([]rune(cappedWordRecap)))
	}
	cjkRecap := "我" + strings.Repeat("已经完成了数据库迁移脚本的检查并且正在等待你的批准", 6)
	cappedCJKRecap := sanitizeAwayRecapText(cjkRecap, redactor)
	if cjkCount := countCJKRunes(cappedCJKRecap); cjkCount > awayRecapTextMaxCJK || len([]rune(cappedCJKRecap)) > awayRecapTextMaxRunes {
		t.Fatalf("CJK recap cjk=%d runes=%d", cjkCount, len([]rune(cappedCJKRecap)))
	}
}

func countCJKRunes(s string) int {
	n := 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			n++
		}
	}
	return n
}

func TestAwayRecapGETReadOnlyAndComplexitySeparatedFromNewWork(t *testing.T) {
	env := newAwayRecapTestEnv(t, false)
	db, err := env.rt.openTopicRecapsDB(context.Background(), env.rt.generation)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Seed recaps directly in DB for an unknown topic and an incognito topic:
	//    GET must return empty recaps WITHOUT deleting rows from agent.db.
	if _, err := db.PutTopicRecap(context.Background(), agentdb.TopicRecap{
		TopicID:     "unknown-topic",
		AfterTaskID: "ghost-1",
		Ask:         "Ghost",
		Recap:       "I ran ghost work.",
		CreatedAt:   agentdb.FormatTimePrecise(env.now.Add(-15 * time.Minute)),
	}); err != nil {
		t.Fatal(err)
	}
	if ok, err := env.store.ReserveIncognitoTopic("inc-readonly"); err != nil || !ok {
		t.Fatalf("ReserveIncognitoTopic() = %v, %v", ok, err)
	}
	if _, err := db.PutTopicRecap(context.Background(), agentdb.TopicRecap{
		TopicID:     "inc-readonly",
		AfterTaskID: "inc-t1",
		Ask:         "Private",
		Recap:       "I ran private work.",
		CreatedAt:   agentdb.FormatTimePrecise(env.now.Add(-15 * time.Minute)),
	}); err != nil {
		t.Fatal(err)
	}

	if got := env.callAPI(http.MethodGet, "unknown-topic"); len(got.Recaps) != 0 {
		t.Fatalf("GET unknown-topic = %+v, want empty", got)
	}
	if got := env.callAPI(http.MethodGet, "inc-readonly"); len(got.Recaps) != 0 {
		t.Fatalf("GET inc-readonly = %+v, want empty", got)
	}
	for _, tid := range []string{"unknown-topic", "inc-readonly"} {
		rows, listErr := db.ListTopicRecaps(context.Background(), tid)
		if listErr != nil || len(rows) != 1 {
			t.Fatalf("GET mutated DB for %s: rows=%+v err=%v, want 1 untouched row", tid, rows, listErr)
		}
	}

	// 2. Two failed no-output requests (0 tools, nil Result) must NOT trigger LLM generation.
	failTopic, err := env.store.CreateNamedTopic("Empty failures")
	if err != nil {
		t.Fatal(err)
	}
	f1At := env.now.Add(-25 * time.Minute)
	f2At := env.now.Add(-20 * time.Minute)
	for _, ft := range []daemonruntime.TaskInfo{
		{ID: "f1", TopicID: failTopic.ID, Task: "Try first request", Status: daemonruntime.TaskFailed, Error: "upstream timeout", CreatedAt: f1At, FinishedAt: &f1At},
		{ID: "f2", TopicID: failTopic.ID, Task: "Try second request", Status: daemonruntime.TaskFailed, Error: "upstream timeout", CreatedAt: f2At, FinishedAt: &f2At},
	} {
		if err := env.store.Upsert(ft); err != nil {
			t.Fatal(err)
		}
	}
	postEmptyFails := env.callAPI(http.MethodPost, failTopic.ID)
	if postEmptyFails.Status != awayRecapStatusSkipped || postEmptyFails.Reason != awayRecapReasonNoNewWork {
		t.Fatalf("POST on 2 failed no-output turns = %+v, want skipped/no_new_work", postEmptyFails)
	}
	if env.decisionLLM.callCount()+env.mainLLM.callCount() != 0 {
		t.Fatalf("LLM called on failed no-output turns: %d", env.decisionLLM.callCount()+env.mainLLM.callCount())
	}

	// 3. Multi-turn topic with an existing recap followed by ONE plain-text answer (0 tools):
	//    topic complexity since /clear is >= 2 user turns (non-trivial), and newTasks has
	//    new agent output, so POST MUST generate a new recap rather than skipping as trivial!
	multiTopic, err := env.store.CreateNamedTopic("Multi-turn follow-up")
	if err != nil {
		t.Fatal(err)
	}
	u1At := env.now.Add(-40 * time.Minute)
	u1Done := u1At.Add(time.Minute)
	u2At := env.now.Add(-30 * time.Minute)
	u2Done := u2At.Add(time.Minute)
	for _, task := range []daemonruntime.TaskInfo{
		{ID: "u1", TopicID: multiTopic.ID, Task: "Explain the auth flow", Status: daemonruntime.TaskDone, CreatedAt: u1At, FinishedAt: &u1Done, Result: plainResult("Auth uses bearer tokens.")},
		{ID: "u2", TopicID: multiTopic.ID, Task: "Where are tokens validated?", Status: daemonruntime.TaskDone, CreatedAt: u2At, FinishedAt: &u2Done, Result: plainResult("Tokens are validated in middleware.go.")},
	} {
		if err := env.store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}
	firstRecap := env.callAPI(http.MethodPost, multiTopic.ID)
	if firstRecap.Status != awayRecapStatusGenerated || len(firstRecap.Recaps) != 1 || firstRecap.Recaps[0].AfterTaskID != "u2" {
		t.Fatalf("first multi-turn POST = %+v", firstRecap)
	}

	// Add 1 plain-text follow-up turn u3 (0 tools) and wait >= quiet_minutes.
	u3At := env.now.Add(-8 * time.Minute)
	u3Done := u3At.Add(30 * time.Second)
	if err := env.store.Upsert(daemonruntime.TaskInfo{
		ID:         "u3",
		TopicID:    multiTopic.ID,
		Task:       "How long do sessions last?",
		Status:     daemonruntime.TaskDone,
		CreatedAt:  u3At,
		FinishedAt: &u3Done,
		Result:     plainResult("Sessions last 24 hours by default."),
	}); err != nil {
		t.Fatal(err)
	}
	secondRecap := env.callAPI(http.MethodPost, multiTopic.ID)
	if secondRecap.Status != awayRecapStatusGenerated || len(secondRecap.Recaps) != 2 || secondRecap.Recaps[1].AfterTaskID != "u3" {
		t.Fatalf("follow-up plain turn after earlier recap = %+v, want generated at u3", secondRecap)
	}
}
