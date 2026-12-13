package daemonruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/chatinfo"
	cronstore "github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/spf13/viper"
)

func TestTodoTasksRouteRoundTrip(t *testing.T) {
	stateDir := t.TempDir()
	chatStore := chatinfo.NewStore(stateDir + "/contacts")
	if err := chatStore.Write(context.Background(), []chatinfo.Info{
		{
			ChatID:    "tg:-100",
			Platform:  "telegram",
			Type:      "supergroup",
			Name:      "Project Room",
			FetchedAt: time.Date(2026, 7, 3, 1, 0, 0, 0, time.UTC),
			ExpiresAt: time.Date(2026, 7, 10, 1, 0, 0, 0, time.UTC),
		},
		{
			ChatID:    "tg:-200",
			Platform:  "telegram",
			Type:      "supergroup",
			Name:      "",
			FetchedAt: time.Date(2026, 7, 3, 1, 0, 0, 0, time.UTC),
			ExpiresAt: time.Date(2026, 7, 10, 1, 0, 0, 0, time.UTC),
		},
	}); err != nil {
		t.Fatalf("seed chat profile: %v", err)
	}

	mux := http.NewServeMux()
	settings := viper.New()
	settings.Set("file_state_dir", stateDir)
	settings.Set("llm.inference_provider", "openai")
	settings.Set("llm.model", "default-model")
	settings.Set("llm.routes.main_loop.profile", "batch")
	settings.Set("llm.routes.awareness.profile", "reasoning")
	settings.Set("llm.profiles", map[string]any{
		"reasoning": map[string]any{"inference_provider": "xai", "model": "reasoning-model"},
		"batch":     map[string]any{"model": "batch-model"},
		"custom":    map[string]any{"inference_provider": "future_provider", "model": "future-model"},
	})
	RegisterRoutes(mux, RoutesOptions{
		Mode:                "serve",
		AuthToken:           "token",
		AgentSettingsReader: settings,
		RuntimePaths:        testRuntimePaths(stateDir),
	})

	body := strings.NewReader(`{"tasks":[{"id":"one-off","title":"Queue review","at":"2026-05-18 09:30","tz":"Asia/Tokyo","content":"Check the queue"},{"id":"weekly","enabled":false,"cron":"0 10 * * 1","tz":"UTC","content":"Prepare weekly report","chat_id":"tg:-100","mention":"[Alice](tg:alice)","llm_profile":"batch"}]}`)
	putReq := httptest.NewRequest(http.MethodPut, "/todo/tasks", body)
	putReq.Header.Set("Authorization", "Bearer token")
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("expected PUT status 200, got %d (%s)", putRec.Code, putRec.Body.String())
	}

	getReq := httptest.NewRequest(http.MethodGet, "/todo/tasks", nil)
	getReq.Header.Set("Authorization", "Bearer token")
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected GET status 200, got %d (%s)", getRec.Code, getRec.Body.String())
	}

	var payload struct {
		Version   int `json:"version"`
		TaskCount int `json:"task_count"`
		Tasks     []struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			At         string `json:"at"`
			Cron       string `json:"cron"`
			TZ         string `json:"tz"`
			Content    string `json:"content"`
			ChatID     string `json:"chat_id"`
			Mention    string `json:"mention"`
			LLMProfile string `json:"llm_profile"`
			Enabled    *bool  `json:"enabled"`
		} `json:"tasks"`
		LLMProfiles []struct {
			Name              string `json:"name"`
			InferenceProvider string `json:"inference_provider"`
			Model             string `json:"model"`
		} `json:"llm_profiles"`
		LLMDefaultRoute struct {
			Name              string `json:"name"`
			InferenceProvider string `json:"inference_provider"`
			Model             string `json:"model"`
		} `json:"llm_default_route"`
		JobsDefaultRoute *struct {
			Name              string `json:"name"`
			InferenceProvider string `json:"inference_provider"`
			Model             string `json:"model"`
		} `json:"jobs_default_route"`
		ChatOptions []struct {
			ChatID   string `json:"chat_id"`
			Platform string `json:"platform"`
			Type     string `json:"type"`
			Name     string `json:"name"`
		} `json:"chat_options"`
	}
	var putPayload struct {
		LLMDefaultRoute struct {
			Name              string `json:"name"`
			InferenceProvider string `json:"inference_provider"`
			Model             string `json:"model"`
		} `json:"llm_default_route"`
		JobsDefaultRoute *struct {
			Name              string `json:"name"`
			InferenceProvider string `json:"inference_provider"`
			Model             string `json:"model"`
		} `json:"jobs_default_route"`
	}
	if err := json.Unmarshal(putRec.Body.Bytes(), &putPayload); err != nil {
		t.Fatalf("invalid PUT json: %v", err)
	}
	if putPayload.LLMDefaultRoute.Name != "default" || putPayload.LLMDefaultRoute.InferenceProvider != "openai" || putPayload.LLMDefaultRoute.Model != "default-model" {
		t.Fatalf("unexpected PUT default llm route: %#v", putPayload.LLMDefaultRoute)
	}
	if putPayload.JobsDefaultRoute == nil || putPayload.JobsDefaultRoute.Name != "reasoning" || putPayload.JobsDefaultRoute.InferenceProvider != "xai" || putPayload.JobsDefaultRoute.Model != "reasoning-model" {
		t.Fatalf("unexpected PUT jobs default llm route: %#v", putPayload.JobsDefaultRoute)
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if payload.Version != 1 || payload.TaskCount != 2 || len(payload.Tasks) != 2 {
		t.Fatalf("unexpected payload: %#v", payload)
	}
	if payload.Tasks[0].ID != "one-off" || payload.Tasks[1].Cron != "0 10 * * 1" {
		t.Fatalf("unexpected tasks: %#v", payload.Tasks)
	}
	if payload.Tasks[0].Title != "Queue review" || payload.Tasks[1].Title != cronstore.DefaultTaskTitle {
		t.Fatalf("unexpected task titles: %#v", payload.Tasks)
	}
	if payload.Tasks[1].Mention != "[Alice](tg:alice)" {
		t.Fatalf("unexpected mention: %#v", payload.Tasks[1])
	}
	if payload.Tasks[1].LLMProfile != "batch" {
		t.Fatalf("unexpected llm profile: %#v", payload.Tasks[1])
	}
	if payload.Tasks[1].Enabled == nil || *payload.Tasks[1].Enabled {
		t.Fatalf("expected weekly task to round-trip enabled=false, got %#v", payload.Tasks[1].Enabled)
	}
	if len(payload.LLMProfiles) != 3 ||
		payload.LLMProfiles[0].Name != "batch" || payload.LLMProfiles[0].InferenceProvider != "openai" || payload.LLMProfiles[0].Model != "batch-model" ||
		payload.LLMProfiles[1].Name != "custom" || payload.LLMProfiles[1].InferenceProvider != "future_provider" || payload.LLMProfiles[1].Model != "future-model" ||
		payload.LLMProfiles[2].Name != "reasoning" || payload.LLMProfiles[2].InferenceProvider != "xai" || payload.LLMProfiles[2].Model != "reasoning-model" {
		t.Fatalf("unexpected llm profiles: %#v", payload.LLMProfiles)
	}
	if payload.LLMDefaultRoute.Name != "default" || payload.LLMDefaultRoute.InferenceProvider != "openai" || payload.LLMDefaultRoute.Model != "default-model" {
		t.Fatalf("unexpected default llm route: %#v", payload.LLMDefaultRoute)
	}
	if payload.JobsDefaultRoute == nil || payload.JobsDefaultRoute.Name != "reasoning" || payload.JobsDefaultRoute.InferenceProvider != "xai" || payload.JobsDefaultRoute.Model != "reasoning-model" {
		t.Fatalf("unexpected jobs default llm route: %#v", payload.JobsDefaultRoute)
	}
	if len(payload.ChatOptions) != 2 || payload.ChatOptions[0].ChatID != "tg:-100" || payload.ChatOptions[0].Name != "Project Room" || payload.ChatOptions[1].Name != "tg:-200" {
		t.Fatalf("unexpected chat options: %#v", payload.ChatOptions)
	}
}

func TestTodoTasksRouteJobsDefaultRouteFallback(t *testing.T) {
	t.Run("heartbeat fallback when awareness is unset", func(t *testing.T) {
		stateDir := t.TempDir()
		settings := viper.New()
		settings.Set("file_state_dir", stateDir)
		settings.Set("llm.inference_provider", "openai")
		settings.Set("llm.model", "default-model")
		settings.Set("llm.routes.main_loop.profile", "privacy")
		settings.Set("llm.routes.heartbeat.profile", "ds")
		settings.Set("llm.profiles", map[string]any{
			"privacy": map[string]any{"inference_provider": "ollama", "model": "qwen4-35b-a3b-ultra"},
			"ds":      map[string]any{"inference_provider": "deepseek", "model": "deepseek-ai/DeepSeek-V4.1-Flash"},
		})

		mux := http.NewServeMux()
		RegisterRoutes(mux, RoutesOptions{
			Mode:                "serve",
			AuthToken:           "token",
			AgentSettingsReader: settings,
			RuntimePaths:        testRuntimePaths(stateDir),
		})

		for _, method := range []string{http.MethodGet, http.MethodPut} {
			var body *strings.Reader
			if method == http.MethodPut {
				body = strings.NewReader(`{"tasks":[]}`)
			}
			var req *http.Request
			if body != nil {
				req = httptest.NewRequest(method, "/todo/tasks", body)
			} else {
				req = httptest.NewRequest(method, "/todo/tasks", nil)
			}
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d, want 200 (%s)", method, rec.Code, rec.Body.String())
			}
			var payload struct {
				LLMDefaultRoute  runtimeLLMProfileOption  `json:"llm_default_route"`
				JobsDefaultRoute *runtimeLLMProfileOption `json:"jobs_default_route"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("%s invalid json: %v", method, err)
			}
			if payload.LLMDefaultRoute.Name != "default" || payload.LLMDefaultRoute.InferenceProvider != "openai" || payload.LLMDefaultRoute.Model != "default-model" {
				t.Fatalf("%s llm_default_route = %#v, want built-in default openai/default-model", method, payload.LLMDefaultRoute)
			}
			if payload.JobsDefaultRoute == nil || payload.JobsDefaultRoute.Name != "ds" || payload.JobsDefaultRoute.InferenceProvider != "deepseek" || payload.JobsDefaultRoute.Model != "deepseek-ai/DeepSeek-V4.1-Flash" {
				t.Fatalf("%s jobs_default_route = %#v, want heartbeat profile ds", method, payload.JobsDefaultRoute)
			}
		}
	})

	t.Run("omitted when neither awareness nor heartbeat is configured", func(t *testing.T) {
		stateDir := t.TempDir()
		settings := viper.New()
		settings.Set("file_state_dir", stateDir)
		settings.Set("llm.inference_provider", "openai")
		settings.Set("llm.model", "default-model")
		settings.Set("llm.routes.main_loop.profile", "privacy")
		settings.Set("llm.profiles", map[string]any{
			"privacy": map[string]any{"inference_provider": "ollama", "model": "qwen4-35b-a3b-ultra"},
		})

		mux := http.NewServeMux()
		RegisterRoutes(mux, RoutesOptions{
			Mode:                "serve",
			AuthToken:           "token",
			AgentSettingsReader: settings,
			RuntimePaths:        testRuntimePaths(stateDir),
		})

		for _, method := range []string{http.MethodGet, http.MethodPut} {
			var req *http.Request
			if method == http.MethodPut {
				req = httptest.NewRequest(method, "/todo/tasks", strings.NewReader(`{"tasks":[]}`))
			} else {
				req = httptest.NewRequest(method, "/todo/tasks", nil)
			}
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d, want 200 (%s)", method, rec.Code, rec.Body.String())
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("%s invalid json: %v", method, err)
			}
			if _, exists := raw["jobs_default_route"]; exists {
				t.Fatalf("%s jobs_default_route should be omitted when awareness and heartbeat are unconfigured, got %s", method, string(raw["jobs_default_route"]))
			}
			var defaultRoute runtimeLLMProfileOption
			if err := json.Unmarshal(raw["llm_default_route"], &defaultRoute); err != nil {
				t.Fatalf("%s invalid llm_default_route: %v", method, err)
			}
			if defaultRoute.Name != "default" || defaultRoute.InferenceProvider != "openai" || defaultRoute.Model != "default-model" {
				t.Fatalf("%s llm_default_route = %#v, want built-in default openai/default-model", method, defaultRoute)
			}
		}
	})
}

func TestTodoTasksRouteIncludesContactChatsWithoutExternalFetch(t *testing.T) {
	stateDir := t.TempDir()

	var fetchCount atomic.Int32
	slackServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetchCount.Add(1)
		if r.URL.Path != "/conversations.info" {
			t.Fatalf("unexpected slack path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer xoxb-test" {
			t.Fatalf("unexpected slack authorization: %q", got)
		}
		if got := r.URL.Query().Get("channel"); got != "C999" {
			t.Fatalf("unexpected slack channel: %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"channel": map[string]any{
				"id":         "C999",
				"name":       "ops-room",
				"is_channel": true,
			},
		})
	}))
	defer slackServer.Close()
	if err := contacts.NewStore(stateDir+"/contacts").PutContact(context.Background(), contacts.Contact{
		ContactID:       "slack:T111:U222",
		Kind:            contacts.KindHuman,
		Channel:         contacts.ChannelSlack,
		SlackTeamID:     "T111",
		SlackChannelIDs: []string{"C999"},
	}); err != nil {
		t.Fatalf("seed active contact: %v", err)
	}

	settings := viper.New()
	settings.Set("file_state_dir", stateDir)
	settings.Set("slack.bot_token", "xoxb-test")
	settings.Set("slack.base_url", slackServer.URL)

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{
		Mode:                "serve",
		AuthToken:           "token",
		AgentSettingsReader: settings,
		RuntimePaths:        testRuntimePaths(stateDir),
	})

	req := httptest.NewRequest(http.MethodGet, "/todo/tasks", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected GET status 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	var payload struct {
		ChatOptions []struct {
			ChatID   string `json:"chat_id"`
			Platform string `json:"platform"`
			Type     string `json:"type"`
			Name     string `json:"name"`
		} `json:"chat_options"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if got := fetchCount.Load(); got != 0 {
		t.Fatalf("external chat profile fetch count = %d, want 0", got)
	}
	if len(payload.ChatOptions) != 1 || payload.ChatOptions[0].ChatID != "slack:T111:C999" || payload.ChatOptions[0].Name != "slack:T111:C999" || payload.ChatOptions[0].Platform != "slack" {
		t.Fatalf("unexpected contact chat options: %#v", payload.ChatOptions)
	}
}

func TestTodoChatOptionsIncludeNewSlackChatsAndNamelessCachedDM(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := chatinfo.NewStore(dir)
	if err := store.Write(ctx, []chatinfo.Info{
		{ChatID: "slack:T111:C222", Platform: "slack", Type: "channel", Name: "Project Room"},
		{ChatID: "slack:T111:D333", Platform: "slack", Type: "im"},
	}); err != nil {
		t.Fatal(err)
	}
	before := todoChatOptions(ctx, "", dir, "console")
	if len(before) != 3 {
		t.Fatalf("options before new contact = %#v, want console, channel and nameless DM", before)
	}
	if err := contacts.NewStore(dir).PutContact(ctx, contacts.Contact{
		ContactID: "slack:T111:U444", Channel: contacts.ChannelSlack, Kind: contacts.KindHuman,
		SlackTeamID: "T111", SlackUserID: "U444", SlackDMChannelID: "D555", SlackChannelIDs: []string{"C222", "C666"},
	}); err != nil {
		t.Fatal(err)
	}
	options := todoChatOptions(ctx, "", dir, "console")
	if len(options) != 5 {
		t.Fatalf("options after new contact = %#v, want five deduplicated options", options)
	}
	names := map[string]string{}
	for _, option := range options {
		names[option.ChatID] = option.Name
	}
	for id, name := range map[string]string{
		"slack:T111:C222": "Project Room",
		"slack:T111:D333": "slack:T111:D333",
		"slack:T111:D555": "slack:T111:D555",
		"slack:T111:C666": "slack:T111:C666",
	} {
		if names[id] != name {
			t.Errorf("name for %s = %q, want %q", id, names[id], name)
		}
	}
}

func TestTodoTasksRouteIncludesConsoleNotificationTargetForConsoleMode(t *testing.T) {
	stateDir := t.TempDir()

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{
		Mode:         "console",
		AuthToken:    "token",
		RuntimePaths: testRuntimePaths(stateDir),
	})

	req := httptest.NewRequest(http.MethodGet, "/todo/tasks", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected GET status 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	var payload struct {
		ChatOptions []todoChatOption `json:"chat_options"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if len(payload.ChatOptions) != 1 {
		t.Fatalf("chat_options len = %d, want 1: %#v", len(payload.ChatOptions), payload.ChatOptions)
	}
	got := payload.ChatOptions[0]
	if got.ChatID != cronstore.ConsoleNotificationChatID || got.Platform != "console" || got.Type != "user" || got.Name != "Console User" {
		t.Fatalf("unexpected console chat option: %#v", got)
	}
}

func TestTodoTasksRouteRunTriggersTaskByID(t *testing.T) {
	stateDir := t.TempDir()

	var got cronstore.Task
	var gotCause cronstore.RunCause
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{
		Mode:         "serve",
		AuthToken:    "token",
		RuntimePaths: testRuntimePaths(stateDir),
		CronRun: func(_ context.Context, run cronstore.RunRequest) (string, error) {
			got = run.Task
			gotCause = run.Cause
			return "run_1", nil
		},
	})

	body := strings.NewReader(`{"tasks":[{"id":"weekly","cron":"0 10 * * 1","content":"Prepare weekly report"}]}`)
	putReq := httptest.NewRequest(http.MethodPut, "/todo/tasks", body)
	putReq.Header.Set("Authorization", "Bearer token")
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("expected PUT status 200, got %d (%s)", putRec.Code, putRec.Body.String())
	}

	runReq := httptest.NewRequest(http.MethodPost, "/todo/tasks/weekly/run", nil)
	runReq.Header.Set("Authorization", "Bearer token")
	runRec := httptest.NewRecorder()
	mux.ServeHTTP(runRec, runReq)
	if runRec.Code != http.StatusAccepted {
		t.Fatalf("expected POST status 202, got %d (%s)", runRec.Code, runRec.Body.String())
	}
	if got.ID != "weekly" || got.Content != "Prepare weekly report" || gotCause.Kind != cronstore.CauseManual {
		t.Fatalf("CronRun got %#v, cause %+v", got, gotCause)
	}
	if !strings.Contains(runRec.Body.String(), `"run_id":"run_1"`) {
		t.Fatalf("run answer = %s", runRec.Body.String())
	}
}

func TestTodoTasksRouteRunReturnsNotFound(t *testing.T) {
	stateDir := t.TempDir()

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{
		Mode:         "serve",
		AuthToken:    "token",
		RuntimePaths: testRuntimePaths(stateDir),
		CronRun: func(_ context.Context, _ cronstore.RunRequest) (string, error) {
			t.Fatal("CronRun should not be called")
			return "", nil
		},
	})

	runReq := httptest.NewRequest(http.MethodPost, "/todo/tasks/missing/run", nil)
	runReq.Header.Set("Authorization", "Bearer token")
	runRec := httptest.NewRecorder()
	mux.ServeHTTP(runRec, runReq)
	if runRec.Code != http.StatusNotFound {
		t.Fatalf("expected POST status 404, got %d (%s)", runRec.Code, runRec.Body.String())
	}
}

func TestTodoTasksRouteRejectsInvalidSchedule(t *testing.T) {
	stateDir := t.TempDir()

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{
		Mode:         "serve",
		AuthToken:    "token",
		RuntimePaths: testRuntimePaths(stateDir),
	})

	body := strings.NewReader(`{"tasks":[{"id":"bad","at":"2026-05-18 09:30","cron":"0 10 * * 1","content":"Bad task"}]}`)
	req := httptest.NewRequest(http.MethodPut, "/todo/tasks", body)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "must use exactly one of at or cron") {
		t.Fatalf("expected schedule validation error, got %q", rec.Body.String())
	}
}

func TestTodoTasksRouteReturnsHeartbeatSystemTask(t *testing.T) {
	stateDir := t.TempDir()

	settings := viper.New()
	settings.Set("cron.enabled", true)
	settings.Set("heartbeat.enabled", true)
	settings.Set("heartbeat.interval", 30*time.Minute)

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{
		Mode:                "serve",
		AuthToken:           "token",
		AgentSettingsReader: settings,
		RuntimePaths:        testRuntimePaths(stateDir),
	})

	req := httptest.NewRequest(http.MethodGet, "/todo/tasks", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected GET status 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	var payload struct {
		HeartbeatEnabled bool `json:"heartbeat_enabled"`
		SystemTasks      []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Cron  string `json:"cron"`
		} `json:"system_tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if !payload.HeartbeatEnabled {
		t.Fatalf("heartbeat_enabled = false, want true")
	}
	if len(payload.SystemTasks) != 1 {
		t.Fatalf("system_tasks len = %d, want 1", len(payload.SystemTasks))
	}
	got := payload.SystemTasks[0]
	if got.ID != cronstore.HeartbeatTaskID || got.Title != "Heartbeat" || got.Cron != "*/30 * * * *" {
		t.Fatalf("unexpected heartbeat system task: %#v", got)
	}
}

func TestTodoTasksRouteReturnsHeartbeatDisabled(t *testing.T) {
	stateDir := t.TempDir()

	settings := viper.New()
	settings.Set("cron.enabled", true)
	settings.Set("heartbeat.enabled", false)

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{
		Mode:                "serve",
		AuthToken:           "token",
		AgentSettingsReader: settings,
		RuntimePaths:        testRuntimePaths(stateDir),
	})

	req := httptest.NewRequest(http.MethodGet, "/todo/tasks", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected GET status 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	var payload struct {
		HeartbeatEnabled bool             `json:"heartbeat_enabled"`
		SystemTasks      []cronstore.Task `json:"system_tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if payload.HeartbeatEnabled {
		t.Fatalf("heartbeat_enabled = true, want false")
	}
	if len(payload.SystemTasks) != 0 {
		t.Fatalf("system_tasks len = %d, want 0", len(payload.SystemTasks))
	}
}

func TestTodoRunsRouteListsQueuedAndRunningItems(t *testing.T) {
	stateDir := t.TempDir()
	paths := testRuntimePaths(stateDir)
	board := &cronstore.RunBoard{}
	defer cronstore.RegisterRunBoard(paths.CronPath, board)()
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	board.Queue("long", false, now)
	board.Start("long", "", now, nil)
	board.Queue("next", true, now)

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: paths})
	for _, path := range []string{"/todo/runs", "/todo/tasks"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d (%s)", path, rec.Code, rec.Body.String())
		}
		var payload struct {
			Runs []cronstore.TaskRun `json:"runs"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if len(payload.Runs) != 2 || payload.Runs[0].ID != "long" || payload.Runs[0].State != cronstore.RunRunning ||
			payload.Runs[1].ID != "next" || payload.Runs[1].State != cronstore.RunQueued || !payload.Runs[1].Manual {
			t.Fatalf("%s: runs = %+v", path, payload.Runs)
		}
	}
}

func TestTodoTaskStopRouteStopsOneExecution(t *testing.T) {
	stateDir := t.TempDir()
	paths := testRuntimePaths(stateDir)
	board := &cronstore.RunBoard{}
	defer cronstore.RegisterRunBoard(paths.CronPath, board)()
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	runID := board.Queue("long", false, now)
	runCtx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	board.Start("long", runID, now, cancel)
	finishedID := board.Queue("quick", false, now)
	board.Start("quick", finishedID, now, nil)
	board.Finish("quick", finishedID, cronstore.RunStatusDone, now)

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: paths})
	post := func(path, body string, auth bool) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if auth {
			req.Header.Set("Authorization", "Bearer token")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var payload map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &payload)
		return rec.Code, payload
	}

	if code, _ := post("/todo/tasks/long/stop", `{"run_id":"`+runID+`"}`, false); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated stop: %d", code)
	}
	if runCtx.Err() != nil {
		t.Fatal("an unauthenticated stop cancelled the run")
	}
	if code, payload := post("/todo/tasks/long/stop", `{}`, true); code != http.StatusBadRequest || payload["error"] != "run_id is required" {
		t.Fatalf("stop without run_id: %d %v", code, payload)
	}
	if code, payload := post("/todo/tasks/long/stop", `{"run_id":"run_old"}`, true); code != http.StatusNotFound || payload["status"] != cronstore.StopNotFound {
		t.Fatalf("stop of another execution: %d %v", code, payload)
	}
	if runCtx.Err() != nil {
		t.Fatal("a stop for another execution cancelled the run")
	}
	if code, payload := post("/todo/tasks/quick/stop", `{"run_id":"`+finishedID+`"}`, true); code != http.StatusOK || payload["status"] != cronstore.RunStatusDone {
		t.Fatalf("stop of a finished run: %d %v", code, payload)
	}
	for i := 0; i < 2; i++ {
		code, payload := post("/todo/tasks/long/stop", `{"run_id":"`+runID+`"}`, true)
		if code != http.StatusAccepted || payload["status"] != cronstore.StopStopping || payload["run_id"] != runID {
			t.Fatalf("stop #%d: %d %v", i+1, code, payload)
		}
	}
	if !errors.Is(context.Cause(runCtx), cronstore.ErrRunStopped) {
		t.Fatalf("run cause = %v", context.Cause(runCtx))
	}

	req := httptest.NewRequest(http.MethodGet, "/todo/tasks/long/stop", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET stop: %d", rec.Code)
	}

	// The runs list marks the stopping run and reports how recent runs ended.
	board.Finish("long", runID, cronstore.RunStatusCanceled, now.Add(time.Second))
	req = httptest.NewRequest(http.MethodGet, "/todo/runs", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var runs struct {
		Runs     []cronstore.TaskRun     `json:"runs"`
		Finished []cronstore.FinishedRun `json:"finished"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs.Runs) != 0 || len(runs.Finished) != 2 || runs.Finished[1].RunID != runID ||
		runs.Finished[1].Status != cronstore.RunStatusCanceled || !runs.Finished[1].Stopping {
		t.Fatalf("runs = %+v", runs)
	}
}
