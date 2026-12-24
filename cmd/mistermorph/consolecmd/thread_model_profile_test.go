package consolecmd

import (
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"github.com/quailyquaily/mistermorph/internal/solo"
	"github.com/spf13/viper"
)

func (h soloHarness) chatWithProfile(topicID, text, profile string) daemonruntime.SubmitTaskResponse {
	h.client.t.Helper()
	var out daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID:    topicID,
		Task:       text,
		LLMProfile: profile,
		Trigger:    &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &out)
	if out.ID == "" {
		h.client.t.Fatalf("missing task id: %+v", out)
	}
	return out
}

func (p *soloProvider) toolsFor(taskID string) [][]string {
	own := regexp.MustCompile(`console_task_id[^A-Za-z0-9_]{1,8}` + regexp.QuoteMeta(taskID))
	p.mu.Lock()
	defer p.mu.Unlock()
	var out [][]string
	for i, raw := range p.requests {
		if own.MatchString(raw) && i < len(p.toolNames) {
			out = append(out, append([]string(nil), p.toolNames[i]...))
		}
	}
	return out
}

func configureThreadProfiles(reader *viper.Viper) {
	endpoint := reader.GetString("llm.endpoint")
	apiKey := reader.GetString("llm.api_key")
	reader.Set("llm.profiles", map[string]any{
		"cheap": map[string]any{
			"model": "cheap-model", "endpoint": endpoint, "api_key": apiKey,
		},
		"deep": map[string]any{
			"model": "deep-model", "endpoint": endpoint, "api_key": apiKey,
		},
		"fast": map[string]any{
			"model": "fast-model", "endpoint": endpoint, "api_key": apiKey,
		},
		"painter": map[string]any{
			"model": "image-model", "endpoint": endpoint, "api_key": apiKey, "abilities": []string{"image"},
		},
	})
}

type captureWarnHandler struct {
	mu      sync.Mutex
	records []string
}

func (h *captureWarnHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *captureWarnHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		h.mu.Lock()
		h.records = append(h.records, r.Message)
		h.mu.Unlock()
	}
	return nil
}
func (h *captureWarnHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureWarnHandler) WithGroup(string) slog.Handler      { return h }

func (h *captureWarnHandler) has(msg string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.records, msg)
}

func TestSoloWorkThreadAssignedModelProfile(t *testing.T) {
	h := newSoloHarnessWith(t, configureThreadProfiles)
	dir := t.TempDir()
	h.provider.setThreadTask("thread-work write the report")
	h.provider.mu.Lock()
	h.provider.threadModelProfile = "cheap"
	h.provider.mu.Unlock()

	card := h.dispatch(t, dir)
	if card.ModelProfile != "cheap" {
		t.Fatalf("card.ModelProfile = %q, want cheap", card.ModelProfile)
	}
	topic, ok := h.rt.store.GetTopic(card.TopicID)
	if !ok || topic.ModelProfile != "cheap" {
		t.Fatalf("topic = %+v, want ModelProfile=cheap", topic)
	}
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	h.rt.soloSyncs.Wait()

	// The first task ran on the assigned profile, and Solo itself ran on default and saw model_profile in the result.
	_, models := h.provider.requestsFor(card.TaskID)
	if len(models) == 0 || models[0] != "cheap-model" {
		t.Fatalf("first thread task models = %v, want cheap-model", models)
	}
	var firstTask daemonruntime.TaskInfo
	h.client.ok("GET", "/tasks/"+card.TaskID, nil, &firstTask)
	if firstTask.LLMProfile != "cheap" || firstTask.Model != "cheap-model" {
		t.Fatalf("first task = profile %q model %q, want cheap/cheap-model", firstTask.LLMProfile, firstTask.Model)
	}
	summary := h.waitRecord(t, daemonruntime.SoloThreadSummaryID(card.TaskID), daemonruntime.SoloThreadDone)
	if summary.ModelProfile != "cheap" {
		t.Fatalf("summary.ModelProfile = %q, want cheap", summary.ModelProfile)
	}
	soloReqs, soloModels := h.provider.requestsFor(card.OriginTaskID)
	if len(soloReqs) < 2 || soloModels[0] != "test-model" {
		t.Fatalf("solo requests=%d models=%v", len(soloReqs), soloModels)
	}
	if !strings.Contains(soloReqs[len(soloReqs)-1], `\"model_profile\":\"cheap\"`) {
		t.Fatalf("work_thread result did not report model_profile: %s", soloReqs[len(soloReqs)-1])
	}

	// Follow-up from the Console with no profile runs on the thread's assigned profile.
	followUp := h.chat(card.TopicID, "follow up without profile")
	h.client.wait(followUp.ID, daemonruntime.TaskDone)
	_, models = h.provider.requestsFor(followUp.ID)
	if len(models) != 1 || models[0] != "cheap-model" {
		t.Fatalf("follow-up models = %v, want [cheap-model]", models)
	}

	// Follow-up from the Console naming its own profile wins over the thread's assigned profile.
	override := h.chatWithProfile(card.TopicID, "use deep for this turn", "deep")
	h.client.wait(override.ID, daemonruntime.TaskDone)
	_, models = h.provider.requestsFor(override.ID)
	if len(models) != 1 || models[0] != "deep-model" {
		t.Fatalf("override models = %v, want [deep-model]", models)
	}
	var overrideTask daemonruntime.TaskInfo
	h.client.ok("GET", "/tasks/"+override.ID, nil, &overrideTask)
	if overrideTask.LLMProfile != "deep" || overrideTask.Model != "deep-model" {
		t.Fatalf("override task = profile %q model %q, want deep/deep-model", overrideTask.LLMProfile, overrideTask.Model)
	}

	// Continuation via work_thread (with topic_id and no profile) keeps running on cheap.
	cont, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
		TopicID:      card.TopicID,
		Task:         "continue on assigned profile",
		WorkspaceDir: dir,
	})
	if err != nil {
		t.Fatalf("continue without profile: %v", err)
	}
	if cont.ModelProfile != "cheap" {
		t.Fatalf("continued.ModelProfile = %q, want cheap", cont.ModelProfile)
	}
	h.client.wait(cont.TaskID, daemonruntime.TaskDone)
	_, models = h.provider.requestsFor(cont.TaskID)
	if len(models) != 1 || models[0] != "cheap-model" {
		t.Fatalf("continued task models = %v, want [cheap-model]", models)
	}

	// Continuation via startSoloThread with a different profile is refused.
	if _, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
		TopicID:      card.TopicID,
		Task:         "switch profile",
		WorkspaceDir: dir,
		ModelProfile: "deep",
	}); err == nil || !strings.Contains(err.Error(), `"cheap"`) {
		t.Fatalf("mismatched continue error = %v, want error naming cheap", err)
	}

	// A thread started without a model_profile behaves as before (default model, empty card profile).
	h.provider.mu.Lock()
	h.provider.threadModelProfile = ""
	h.provider.mu.Unlock()
	plainCard := h.dispatch(t, t.TempDir())
	if plainCard.ModelProfile != "" {
		t.Fatalf("plainCard.ModelProfile = %q, want empty", plainCard.ModelProfile)
	}
	h.client.wait(plainCard.TaskID, daemonruntime.TaskDone)
	_, models = h.provider.requestsFor(plainCard.TaskID)
	if len(models) == 0 || models[0] != "test-model" {
		t.Fatalf("plain thread models = %v, want test-model", models)
	}
	h.rt.soloSyncs.Wait()
}

func TestSoloWorkThreadAssignedProfileWinsOverRoleProfile(t *testing.T) {
	h := roleHarness(t, configureThreadProfiles)
	h.provider.setThreadTask("thread-work build it")
	h.provider.mu.Lock()
	h.provider.threadRole = "builder"
	h.provider.threadModelProfile = "cheap"
	h.provider.mu.Unlock()

	card := h.dispatch(t, t.TempDir())
	if card.ModelProfile != "cheap" {
		t.Fatalf("card.ModelProfile = %q, want cheap", card.ModelProfile)
	}
	if card.Avatar == nil || card.Avatar.Role != "builder" || card.Avatar.Name != "Builder" {
		t.Fatalf("card.Avatar = %+v, want Builder role", card.Avatar)
	}
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	requests, models := h.provider.requestsFor(card.TaskID)
	if len(requests) == 0 {
		t.Fatal("thread made no model requests")
	}
	for i, raw := range requests {
		if !strings.Contains(raw, "BUILDER-PROMPT: keep the tests green.") || !strings.Contains(raw, "Your role: Builder") {
			t.Fatalf("request %d lost role prompt: %s", i, raw)
		}
		if models[i] != "cheap-model" {
			t.Fatalf("request %d ran on %q, want cheap-model (assigned profile over role's fast)", i, models[i])
		}
	}

	// Follow-up in that topic also keeps Builder's prompt and runs on cheap-model.
	followUp := h.chat(card.TopicID, "follow up")
	h.client.wait(followUp.ID, daemonruntime.TaskDone)
	requests, models = h.provider.requestsFor(followUp.ID)
	if len(requests) != 1 || !strings.Contains(requests[0], "BUILDER-PROMPT") || models[0] != "cheap-model" {
		t.Fatalf("follow-up = %d reqs on %v, want BUILDER-PROMPT on cheap-model", len(requests), models)
	}
	h.rt.soloSyncs.Wait()
}

func TestSoloWorkThreadAssignedProfilePersistsAndFallsBackWhenRemoved(t *testing.T) {
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	soloWS := t.TempDir()
	workDir := t.TempDir()

	// Boot 1: start a work thread with model_profile "cheap" (with a role set where builder has "fast")
	// and another without a role (using "lead" which has no role profile).
	h1 := roleHarnessAt(t, stateDir, cacheDir, soloWS, configureThreadProfiles)
	h1.provider.setThreadTask("thread-work first run")
	h1.provider.mu.Lock()
	h1.provider.threadRole = "builder"
	h1.provider.threadModelProfile = "cheap"
	h1.provider.mu.Unlock()
	builderCard := h1.dispatch(t, workDir)
	h1.client.wait(builderCard.TaskID, daemonruntime.TaskDone)

	h1.provider.mu.Lock()
	h1.provider.threadRole = "lead"
	h1.provider.threadModelProfile = "cheap"
	h1.provider.mu.Unlock()
	leadCard := h1.dispatch(t, workDir)
	h1.client.wait(leadCard.TaskID, daemonruntime.TaskDone)
	h1.rt.soloSyncs.Wait()
	h1.rt.Close()

	// Boot 2: reopen store with "cheap" still present -> assigned profile still there and used.
	h2 := startSoloHarness(t, stateDir, cacheDir, soloWS, func(reader *viper.Viper) {
		reader.Set("avatars.role_set", "crew")
		configureThreadProfiles(reader)
	})
	for _, id := range []string{builderCard.TopicID, leadCard.TopicID} {
		topic, ok := h2.rt.store.GetTopic(id)
		if !ok || topic.ModelProfile != "cheap" {
			t.Fatalf("reopened topic %s = %+v, want ModelProfile=cheap", id, topic)
		}
	}
	afterRestart := h2.chat(leadCard.TopicID, "still on cheap after restart")
	h2.client.wait(afterRestart.ID, daemonruntime.TaskDone)
	_, models := h2.provider.requestsFor(afterRestart.ID)
	if len(models) != 1 || models[0] != "cheap-model" {
		t.Fatalf("after restart models = %v, want [cheap-model]", models)
	}
	h2.rt.Close()

	// Boot 3: "cheap" is removed from config -> builder falls back to role's "fast", lead falls
	// back to default "test-model", and a warning is logged.
	h3 := startSoloHarness(t, stateDir, cacheDir, soloWS, func(reader *viper.Viper) {
		reader.Set("avatars.role_set", "crew")
		endpoint := reader.GetString("llm.endpoint")
		apiKey := reader.GetString("llm.api_key")
		reader.Set("llm.profiles", map[string]any{
			"fast": map[string]any{"model": "fast-model", "endpoint": endpoint, "api_key": apiKey},
		})
	})
	warns := &captureWarnHandler{}
	gen := h3.rt.currentGeneration()
	gen.logger = slog.New(warns)

	builderFallback := h3.chat(builderCard.TopicID, "fallback to role profile")
	h3.client.wait(builderFallback.ID, daemonruntime.TaskDone)
	_, models = h3.provider.requestsFor(builderFallback.ID)
	if len(models) != 1 || models[0] != "fast-model" {
		t.Fatalf("builder fallback models = %v, want [fast-model]", models)
	}
	if !warns.has("console_thread_model_profile_unavailable") {
		t.Fatal("missing warning console_thread_model_profile_unavailable for removed profile")
	}

	leadFallback := h3.chat(leadCard.TopicID, "fallback to default profile")
	h3.client.wait(leadFallback.ID, daemonruntime.TaskDone)
	_, models = h3.provider.requestsFor(leadFallback.ID)
	if len(models) != 1 || models[0] != "test-model" {
		t.Fatalf("lead fallback models = %v, want [test-model]", models)
	}
	h3.rt.Close()

	// Boot 4: "cheap" exists again, but can no longer do text (abilities: ["image"]) -> falls back and warns.
	h4 := startSoloHarness(t, stateDir, cacheDir, soloWS, func(reader *viper.Viper) {
		reader.Set("avatars.role_set", "crew")
		endpoint := reader.GetString("llm.endpoint")
		apiKey := reader.GetString("llm.api_key")
		reader.Set("llm.profiles", map[string]any{
			"cheap": map[string]any{"model": "image-model", "endpoint": endpoint, "api_key": apiKey, "abilities": []string{"image"}},
		})
	})
	warns4 := &captureWarnHandler{}
	h4.rt.currentGeneration().logger = slog.New(warns4)

	nonTextFallback := h4.chat(leadCard.TopicID, "fallback on non-text stored profile")
	h4.client.wait(nonTextFallback.ID, daemonruntime.TaskDone)
	_, models = h4.provider.requestsFor(nonTextFallback.ID)
	if len(models) != 1 || models[0] != "test-model" {
		t.Fatalf("non-text fallback models = %v, want [test-model]", models)
	}
	if !warns4.has("console_thread_model_profile_unavailable") {
		t.Fatal("missing warning console_thread_model_profile_unavailable for non-text stored profile")
	}
}

func roleHarnessAt(t *testing.T, stateDir, cacheDir, soloWS string, configure func(*viper.Viper)) soloHarness {
	t.Helper()
	if _, err := rolesets.ForStateDir(stateDir).Replace(context.Background(), append(rolesets.Templates(), rolesets.Set{
		ID: "crew", Name: "Crew", Roles: []rolesets.Role{
			{ID: "lead", Name: "Lead", UseWhen: "Deciding what to do.", Prompt: "LEAD-PROMPT: split the work."},
			{ID: "builder", Name: "Builder", UseWhen: "Writing code.", Prompt: "BUILDER-PROMPT: keep the tests green.", ModelProfile: "fast"},
		},
	})); err != nil {
		t.Fatal(err)
	}
	return startSoloHarness(t, stateDir, cacheDir, soloWS, func(reader *viper.Viper) {
		reader.Set("avatars.role_set", "crew")
		if configure != nil {
			configure(reader)
		}
	})
}

func TestSoloWorkThreadInvalidProfileCreatesNothing(t *testing.T) {
	for _, bad := range []string{"missing", "painter"} {
		t.Run(bad, func(t *testing.T) {
			h := newSoloHarnessWith(t, configureThreadProfiles)
			h.provider.mu.Lock()
			h.provider.threadModelProfile = bad
			h.provider.mu.Unlock()
			sent := h.chat(daemonruntime.ConsoleSoloTopicID, "solo-dispatch "+t.TempDir()+" do it")
			h.client.wait(sent.ID, daemonruntime.TaskDone)
			for _, task := range h.soloTasks() {
				if rec, ok := solo.ThreadOf(task); ok {
					t.Fatalf("a thread card was created for invalid profile %q: %+v", bad, rec)
				}
			}
			for _, topic := range h.rt.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 50}) {
				if topic.StartedFrom == daemonruntime.ConsoleSoloTopicID {
					t.Fatalf("a thread topic was created for invalid profile %q: %+v", bad, topic)
				}
			}
			reqs, _ := h.provider.requestsFor(sent.ID)
			if len(reqs) < 2 {
				t.Fatalf("solo requests = %d", len(reqs))
			}
			last := reqs[len(reqs)-1]
			if !strings.Contains(last, "usable profiles:") || !strings.Contains(last, "cheap") || !strings.Contains(last, "default") {
				t.Fatalf("tool error did not list usable profiles: %s", last)
			}
		})
	}
}

func TestSoloRunWithWorkThreadOffersListModelProfiles(t *testing.T) {
	for _, spawnEnabled := range []bool{true, false} {
		name := "spawn_enabled"
		if !spawnEnabled {
			name = "spawn_disabled"
		}
		t.Run(name, func(t *testing.T) {
			h := newSoloHarnessWith(t, func(reader *viper.Viper) {
				configureThreadProfiles(reader)
				reader.Set("tools.spawn.enabled", spawnEnabled)
			})
			sent := h.chat(daemonruntime.ConsoleSoloTopicID, "hello solo")
			h.client.wait(sent.ID, daemonruntime.TaskDone)
			toolBatches := h.provider.toolsFor(sent.ID)
			if len(toolBatches) == 0 {
				t.Fatal("Solo made no model requests")
			}
			if !slices.Contains(toolBatches[0], "work_thread") {
				t.Fatalf("Solo tools = %v, want work_thread listed directly", toolBatches[0])
			}
			if !slices.Contains(toolBatches[0], "list_model_profiles") {
				t.Fatalf("Solo tools = %v, want list_model_profiles", toolBatches[0])
			}
		})
	}
}

// The starter refuses on its own what the tool refuses, so a caller that skips the tool's checks
// still starts nothing.
func TestStartSoloThreadRefusesUnusableModelProfile(t *testing.T) {
	h := newSoloHarnessWith(t, configureThreadProfiles)
	dir := t.TempDir()
	plain, err := h.rt.store.CreateThreadTopic("Plain", daemonruntime.ConsoleSoloTopicID)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		req  ownertools.ThreadRequest
		want []string
	}{
		{
			name: "with coder",
			req:  ownertools.ThreadRequest{Title: "Audit", Task: "check logs", WorkspaceDir: dir, Coder: "codex", ModelProfile: "cheap"},
			want: []string{"model_profile", "coder"},
		},
		{
			name: "unknown profile",
			req:  ownertools.ThreadRequest{Title: "Audit", Task: "check logs", WorkspaceDir: dir, ModelProfile: "missing"},
			want: []string{`"missing"`, "usable profiles: default, cheap, deep, fast"},
		},
		{
			name: "profile without text",
			req:  ownertools.ThreadRequest{Title: "Audit", Task: "check logs", WorkspaceDir: dir, ModelProfile: "painter"},
			want: []string{"text ability", "usable profiles: default, cheap, deep, fast"},
		},
		{
			name: "thread without an assigned profile",
			req:  ownertools.ThreadRequest{TopicID: plain.ID, Task: "more", WorkspaceDir: dir, ModelProfile: "cheap"},
			want: []string{plain.ID, "no assigned model_profile"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.rt.startSoloThread(context.Background(), tc.req)
			if err == nil {
				t.Fatal("startSoloThread() succeeded, want error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want %q", err.Error(), want)
				}
			}
			for _, task := range h.soloTasks() {
				if rec, ok := solo.ThreadOf(task); ok {
					t.Fatalf("a thread card was written: %+v", rec)
				}
			}
			for _, topic := range h.rt.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 50}) {
				if topic.StartedFrom == daemonruntime.ConsoleSoloTopicID && topic.ID != plain.ID {
					t.Fatalf("a thread topic was created: %+v", topic)
				}
			}
			if got, ok := h.rt.store.GetTopic(plain.ID); !ok || got.ModelProfile != "" {
				t.Fatalf("plain thread = %+v, want no model profile", got)
			}
		})
	}
}

// dispatchOn sends topicID (Solo or an ordinary topic of the owner's) a message, submitted with
// profile, that starts a thread in dir, and returns the message's task ID and the thread's card.
func (h soloHarness) dispatchOn(t *testing.T, topicID, dir, profile string) (string, daemonruntime.SoloThread) {
	t.Helper()
	keyword := "ordinary-dispatch"
	if daemonruntime.IsSoloTopicID(topicID) {
		keyword = "solo-dispatch"
	}
	sent := h.chatWithProfile(topicID, keyword+" "+dir+" please do the work", profile)
	h.client.wait(sent.ID, daemonruntime.TaskDone)
	for _, task := range h.topicTasks(topicID) {
		if rec, ok := solo.ThreadOf(task); ok && rec.Kind == daemonruntime.SoloRecordCard && rec.OriginTaskID == sent.ID {
			return sent.ID, rec
		}
	}
	t.Fatalf("no thread card for the dispatch %s", sent.ID)
	return "", daemonruntime.SoloThread{}
}

// A new thread's profile, in order: the call's model_profile, its role's, the calling run's, the
// default route. Only the call's and the calling run's are stored with the thread's topic.
func TestWorkThreadModelProfilePrecedenceOverCallingRunProfile(t *testing.T) {
	cases := []struct {
		name         string
		role         string
		modelProfile string
		runProfile   string
		wantModel    string
		wantStored   string
		wantCard     string
	}{
		{name: "explicit model_profile wins over the run's", role: "lead", modelProfile: "deep", runProfile: "cheap", wantModel: "deep-model", wantStored: "deep", wantCard: "deep"},
		{name: "role's profile wins over the run's and is not stored", role: "builder", runProfile: "cheap", wantModel: "fast-model", wantStored: "", wantCard: "fast"},
		{name: "role without a profile takes the run's", role: "lead", runProfile: "cheap", wantModel: "cheap-model", wantStored: "cheap", wantCard: "cheap"},
		{name: "no profile anywhere runs on the default route", role: "lead", wantModel: "test-model", wantStored: "", wantCard: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := roleHarness(t, configureThreadProfiles)
			h.provider.setThreadTask("thread-work build it")
			h.provider.mu.Lock()
			h.provider.threadRole = tc.role
			h.provider.threadModelProfile = tc.modelProfile
			h.provider.mu.Unlock()

			dispatchID, card := h.dispatchOn(t, daemonruntime.ConsoleSoloTopicID, t.TempDir(), tc.runProfile)
			if card.ModelProfile != tc.wantCard {
				t.Fatalf("card.ModelProfile = %q, want %q", card.ModelProfile, tc.wantCard)
			}
			topic, ok := h.rt.store.GetTopic(card.TopicID)
			if !ok || topic.ModelProfile != tc.wantStored {
				t.Fatalf("topic.ModelProfile = %q, want %q", topic.ModelProfile, tc.wantStored)
			}
			h.client.wait(card.TaskID, daemonruntime.TaskDone)
			_, models := h.provider.requestsFor(card.TaskID)
			if len(models) == 0 || models[0] != tc.wantModel {
				t.Fatalf("thread models = %v, want %s first", models, tc.wantModel)
			}
			if tc.runProfile != "" {
				_, originModels := h.provider.requestsFor(dispatchID)
				if len(originModels) == 0 || originModels[0] != tc.runProfile+"-model" {
					t.Fatalf("calling run models = %v, want %s-model", originModels, tc.runProfile)
				}
			}
			// A later message in the thread that names no profile stays on the thread's.
			followUp := h.chat(card.TopicID, "follow up without profile")
			h.client.wait(followUp.ID, daemonruntime.TaskDone)
			_, models = h.provider.requestsFor(followUp.ID)
			if len(models) != 1 || models[0] != tc.wantModel {
				t.Fatalf("follow-up models = %v, want [%s]", models, tc.wantModel)
			}
			h.rt.soloSyncs.Wait()
		})
	}
}

// A role whose profile the config no longer has does not hold the thread: it takes the calling
// run's profile, and the role's is reported.
func TestWorkThreadUnavailableRoleProfileFallsToCallingRunProfile(t *testing.T) {
	h := roleHarness(t, func(reader *viper.Viper) {
		endpoint := reader.GetString("llm.endpoint")
		apiKey := reader.GetString("llm.api_key")
		// The role "builder" names "fast", which this config leaves out.
		reader.Set("llm.profiles", map[string]any{
			"cheap": map[string]any{"model": "cheap-model", "endpoint": endpoint, "api_key": apiKey},
		})
	})
	warns := &captureWarnHandler{}
	h.rt.currentGeneration().logger = slog.New(warns)
	h.provider.setThreadTask("thread-work build it")
	h.provider.mu.Lock()
	h.provider.threadRole = "builder"
	h.provider.mu.Unlock()

	_, card := h.dispatchOn(t, daemonruntime.ConsoleSoloTopicID, t.TempDir(), "cheap")
	topic, ok := h.rt.store.GetTopic(card.TopicID)
	if !ok || topic.ModelProfile != "cheap" || card.ModelProfile != "cheap" {
		t.Fatalf("topic.ModelProfile = %q card.ModelProfile = %q, want cheap", topic.ModelProfile, card.ModelProfile)
	}
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	_, models := h.provider.requestsFor(card.TaskID)
	if len(models) == 0 || models[0] != "cheap-model" {
		t.Fatalf("thread models = %v, want cheap-model first", models)
	}
	if !warns.has("console_thread_role_model_profile_unavailable") {
		t.Fatal("missing warning console_thread_role_model_profile_unavailable")
	}
	h.rt.soloSyncs.Wait()
}

// A calling run's profile that cannot run a text agent is not inherited: the thread starts on the
// default route, with a warning, and work_thread does not fail.
func TestStartSoloThreadSkipsUnusableInheritedProfile(t *testing.T) {
	h := newSoloHarnessWith(t, configureThreadProfiles)
	warns := &captureWarnHandler{}
	h.rt.currentGeneration().logger = slog.New(warns)
	for _, profile := range []string{"painter", "gone"} {
		started, err := h.rt.startSoloThreadWithOrigin(context.Background(), ownertools.ThreadRequest{
			Title:        "Report " + profile,
			Task:         "thread-work write the report",
			WorkspaceDir: t.TempDir(),
		}, &workThreadOriginSnapshot{TopicID: daemonruntime.ConsoleSoloTopicID, LLMProfile: profile})
		if err != nil {
			t.Fatalf("start with unusable inherited profile %q: %v", profile, err)
		}
		if started.ModelProfile != "" {
			t.Fatalf("started.ModelProfile = %q, want empty", started.ModelProfile)
		}
		topic, ok := h.rt.store.GetTopic(started.TopicID)
		if !ok || topic.ModelProfile != "" {
			t.Fatalf("topic.ModelProfile = %q, want empty", topic.ModelProfile)
		}
		h.client.wait(started.TaskID, daemonruntime.TaskDone)
		_, models := h.provider.requestsFor(started.TaskID)
		if len(models) == 0 || models[0] != "test-model" {
			t.Fatalf("thread models = %v, want test-model first", models)
		}
	}
	if !warns.has("console_thread_inherited_model_profile_unavailable") {
		t.Fatal("missing warning console_thread_inherited_model_profile_unavailable")
	}
	h.rt.soloSyncs.Wait()
}

// A thread started with POST /tasks (started_from) on a profile keeps it for its later tasks.
func TestBusStartedThreadKeepsSubmittedProfile(t *testing.T) {
	h := newSoloHarnessWith(t, configureThreadProfiles)
	origin, err := h.rt.store.CreateNamedTopic("Design")
	if err != nil {
		t.Fatal(err)
	}
	submit := func(profile string) daemonruntime.SubmitTaskResponse {
		var created daemonruntime.SubmitTaskResponse
		h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
			Task:        "hello from bus thread",
			StartedFrom: origin.ID,
			LLMProfile:  profile,
			Trigger:     &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
		}, &created)
		h.client.wait(created.ID, daemonruntime.TaskDone)
		return created
	}

	created := submit("cheap")
	topic, ok := h.rt.store.GetTopic(created.TopicID)
	if !ok || topic.StartedFrom != origin.ID || topic.ModelProfile != "cheap" {
		t.Fatalf("thread topic = %+v, want StartedFrom=%s ModelProfile=cheap", topic, origin.ID)
	}
	card, ok := h.rt.store.Get(daemonruntime.SoloThreadCardID(created.ID))
	if !ok {
		t.Fatal("missing thread card")
	}
	if rec, ok := solo.ThreadOf(*card); !ok || rec.ModelProfile != "cheap" {
		t.Fatalf("card = %+v, want ModelProfile=cheap", rec)
	}
	_, models := h.provider.requestsFor(created.ID)
	if len(models) == 0 || models[0] != "cheap-model" {
		t.Fatalf("first task models = %v, want cheap-model", models)
	}
	followUp := h.chat(created.TopicID, "follow up without profile")
	h.client.wait(followUp.ID, daemonruntime.TaskDone)
	_, models = h.provider.requestsFor(followUp.ID)
	if len(models) != 1 || models[0] != "cheap-model" {
		t.Fatalf("follow-up models = %v, want [cheap-model]", models)
	}

	// Submitted without a profile, the thread has none and runs on the default route.
	plain := submit("")
	topic, ok = h.rt.store.GetTopic(plain.TopicID)
	if !ok || topic.ModelProfile != "" {
		t.Fatalf("plain thread topic.ModelProfile = %q, want empty", topic.ModelProfile)
	}
	_, models = h.provider.requestsFor(plain.ID)
	if len(models) == 0 || models[0] != "test-model" {
		t.Fatalf("plain first task models = %v, want test-model", models)
	}
	h.rt.soloSyncs.Wait()
}
