package consolecmd

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"github.com/quailyquaily/mistermorph/internal/solo"
	"github.com/spf13/viper"
)

// roleHarness is a Console runtime whose avatars are on the owner's role set "crew": Lead first,
// then Builder, whose model profile is "fast".
func roleHarness(t *testing.T, configure func(*viper.Viper)) soloHarness {
	t.Helper()
	stateDir := t.TempDir()
	if _, err := rolesets.ForStateDir(stateDir).Replace(context.Background(), append(rolesets.Templates(), rolesets.Set{
		ID: "crew", Name: "Crew", Roles: []rolesets.Role{
			{ID: "lead", Name: "Lead", UseWhen: "Deciding what to do.", Prompt: "LEAD-PROMPT: split the work."},
			{ID: "builder", Name: "Builder", UseWhen: "Writing code.", Prompt: "BUILDER-PROMPT: keep the tests green.", ModelProfile: "fast"},
		},
	})); err != nil {
		t.Fatal(err)
	}
	return startSoloHarness(t, stateDir, t.TempDir(), t.TempDir(), func(reader *viper.Viper) {
		reader.Set("avatars.role_set", "crew")
		reader.Set("llm.profiles", map[string]any{"fast": map[string]any{
			"model": "fast-model", "endpoint": reader.GetString("llm.endpoint"), "api_key": reader.GetString("llm.api_key"),
		}})
		if configure != nil {
			configure(reader)
		}
	})
}

// requestsFor is the model requests of one Console task, with the model each asked for.
func (p *soloProvider) requestsFor(taskID string) (requests, models []string) {
	// A task's own requests carry its ID as console_task_id; another task's may only mention it.
	own := regexp.MustCompile(`console_task_id[^A-Za-z0-9_]{1,8}` + regexp.QuoteMeta(taskID))
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, raw := range p.requests {
		if own.MatchString(raw) {
			requests = append(requests, raw)
			models = append(models, p.models[i])
		}
	}
	return requests, models
}

// With the avatars on a role set, Solo's work_thread names a role: the thread's avatar goes by the
// role's name, every task in the thread reads the role's prompt and runs on the role's model
// profile, and Solo is told who took the work. Solo itself never reads a prompt.
func TestSoloWorkThreadTakesARole(t *testing.T) {
	h := roleHarness(t, nil)
	h.provider.setThreadTask("thread-work write the report")
	h.provider.mu.Lock()
	h.provider.threadRole = "builder"
	h.provider.mu.Unlock()
	card := h.dispatch(t, t.TempDir())
	topic, ok := h.rt.store.GetTopic(card.TopicID)
	if !ok || topic.Avatar == nil || topic.Avatar.Name != "Builder" || topic.Avatar.Role != "builder" || topic.Avatar.RoleSet != "crew" {
		t.Fatalf("thread topic avatar = %+v", topic)
	}
	if card.Avatar == nil || card.Avatar.Name != "Builder" || card.Avatar.Role != "builder" {
		t.Fatalf("card avatar = %+v", card.Avatar)
	}
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	requests, models := h.provider.requestsFor(card.TaskID)
	if len(requests) == 0 {
		t.Fatal("the thread's task asked the model nothing")
	}
	for i, raw := range requests {
		if !strings.Contains(raw, "BUILDER-PROMPT: keep the tests green.") || !strings.Contains(raw, "Your role: Builder") || strings.Contains(raw, "LEAD-PROMPT") {
			t.Fatalf("thread request %d lacks its role's prompt: %s", i, raw)
		}
		if models[i] != "fast-model" {
			t.Fatalf("thread request %d ran on %q, want the role's profile", i, models[i])
		}
	}

	// Solo: offered the roles, told who works there, never shown a prompt. Solo's own topic took
	// no role's prompt for the thread's sake.
	var soloTaskID string
	for _, task := range h.soloTasks() {
		if rec, ok := solo.ThreadOf(task); ok && rec.TaskID == card.TaskID && rec.Kind == daemonruntime.SoloRecordCard {
			soloTaskID = rec.OriginTaskID
		}
	}
	soloRequests, soloModels := h.provider.requestsFor(soloTaskID)
	if len(soloRequests) < 2 {
		t.Fatalf("solo requests = %d", len(soloRequests))
	}
	for i, raw := range soloRequests {
		if strings.Contains(raw, "BUILDER-PROMPT") {
			t.Fatalf("Solo was shown a role's prompt: %s", raw)
		}
		if soloModels[i] != "test-model" {
			t.Fatalf("Solo ran on %q", soloModels[i])
		}
	}
	if last := soloRequests[len(soloRequests)-1]; !strings.Contains(last, `works_as`) || !strings.Contains(last, "Builder") {
		t.Fatalf("work_thread did not say who took the work: %s", last)
	}

	// More work in the thread, sent by a person: the same role, prompt and model.
	h.rt.soloSyncs.Wait()
	sent := h.chat(card.TopicID, "one more thing")
	h.client.wait(sent.ID, daemonruntime.TaskDone)
	requests, models = h.provider.requestsFor(sent.ID)
	if len(requests) != 1 || !strings.Contains(requests[0], "BUILDER-PROMPT") || models[0] != "fast-model" {
		t.Fatalf("follow-up = %v on %v", len(requests), models)
	}
	h.rt.soloSyncs.Wait()
}

// work_thread without a role, or with one the set does not have, starts nothing and lists the roles.
func TestSoloWorkThreadNeedsARole(t *testing.T) {
	for _, role := range []string{"", "painter"} {
		t.Run("role "+role, func(t *testing.T) {
			h := roleHarness(t, nil)
			h.provider.mu.Lock()
			h.provider.threadRole = role
			h.provider.mu.Unlock()
			sent := h.chat(daemonruntime.ConsoleSoloTopicID, "solo-dispatch "+t.TempDir()+" please do the work")
			h.client.wait(sent.ID, daemonruntime.TaskDone)
			for _, task := range h.soloTasks() {
				if rec, ok := solo.ThreadOf(task); ok {
					t.Fatalf("a thread started: %+v", rec)
				}
			}
			requests, _ := h.provider.requestsFor(sent.ID)
			last := requests[len(requests)-1]
			if !strings.Contains(last, "builder") || !strings.Contains(last, "lead") || !strings.Contains(last, "role") {
				t.Fatalf("the error does not list the roles: %s", last)
			}
			// The offer: ids, names and uses.
			if !strings.Contains(requests[0], "console_task_id") {
				t.Fatalf("request = %s", requests[0])
			}
		})
	}
}

// A topic nobody chose a role for takes the set's first: its tasks read that role's prompt, and
// keep the model their own trigger gives them (a role's model profile is for work threads). A
// role's profile the config no longer has leaves a thread on the model it would have had.
func TestTopicsTakeTheFirstRoleAndLostProfilesFallBack(t *testing.T) {
	h := roleHarness(t, func(reader *viper.Viper) {
		reader.Set("llm.profiles", map[string]any{"other": map[string]any{"model": "other-model"}})
	})
	sent := h.chat("", "hello there")
	h.client.wait(sent.ID, daemonruntime.TaskDone)
	var task daemonruntime.TaskInfo
	h.client.ok("GET", "/tasks/"+sent.ID, nil, &task)
	topic, ok := h.rt.store.GetTopic(task.TopicID)
	if !ok || topic.Avatar == nil || topic.Avatar.Role != "lead" || topic.Avatar.Name != "Lead" {
		t.Fatalf("topic avatar = %+v", topic)
	}
	requests, models := h.provider.requestsFor(sent.ID)
	if len(requests) != 1 || !strings.Contains(requests[0], "LEAD-PROMPT: split the work.") || models[0] != "test-model" {
		t.Fatalf("requests = %d on %v", len(requests), models)
	}

	h.provider.setThreadTask("thread-work write the report")
	h.provider.mu.Lock()
	h.provider.threadRole = "builder"
	h.provider.mu.Unlock()
	card := h.dispatch(t, t.TempDir())
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	requests, models = h.provider.requestsFor(card.TaskID)
	if len(requests) == 0 || !strings.Contains(requests[0], "BUILDER-PROMPT") || models[0] != "test-model" {
		t.Fatalf("thread requests = %d on %v", len(requests), models)
	}
	h.rt.soloSyncs.Wait()
}

// With no role set picked, work_thread offers no role and a thread is named as before.
func TestSoloWorkThreadWithoutARoleSet(t *testing.T) {
	h := newSoloHarness(t)
	h.provider.setThreadTask("thread-work write the report")
	card := h.dispatch(t, t.TempDir())
	topic, ok := h.rt.store.GetTopic(card.TopicID)
	if !ok || topic.Avatar == nil || topic.Avatar.HasRole() || topic.Avatar.Name != "" {
		t.Fatalf("thread topic avatar = %+v", topic)
	}
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	requests, _ := h.provider.requestsFor(card.TaskID)
	raw, _ := json.Marshal(requests)
	if strings.Contains(string(raw), "Your role:") {
		t.Fatalf("a thread without a role was given one: %s", raw)
	}
	h.rt.soloSyncs.Wait()
}

// A role on a coding agent ("coder:<backend>" as its model profile) names no model profile: a
// thread on it is never put on a profile of that name, even one the config has.
func TestThreadRoleCodingAgentIsNoModelProfile(t *testing.T) {
	h := roleHarness(t, func(reader *viper.Viper) {
		profiles := reader.GetStringMap("llm.profiles")
		profiles["coder:codex"] = map[string]any{"model": "trap-model", "endpoint": reader.GetString("llm.endpoint"), "api_key": reader.GetString("llm.api_key")}
		reader.Set("llm.profiles", profiles)
	})
	generation, err := h.rt.captureGeneration()
	if err != nil {
		t.Fatal(err)
	}
	defer generation.release()
	topic, err := h.rt.store.CreateThreadTopicWithRole("Report", daemonruntime.ConsoleSoloTopicID, "builder")
	if err != nil {
		t.Fatal(err)
	}
	if got := h.rt.threadModelProfile(generation, topic.ID); got != "fast" {
		t.Fatalf("thread profile = %q, want the role's", got)
	}
	for _, value := range []string{"coder:codex", " Coder:Codex ", "coder:cobol"} {
		if _, err := rolesets.ForStateDir(generation.paths.StateDir).Replace(context.Background(), append(rolesets.Templates(), rolesets.Set{
			ID: "crew", Name: "Crew", Roles: []rolesets.Role{
				{ID: "lead", Name: "Lead", UseWhen: "Deciding what to do.", Prompt: "LEAD-PROMPT: split the work."},
				{ID: "builder", Name: "Builder", UseWhen: "Writing code.", Prompt: "BUILDER-PROMPT: keep the tests green.", ModelProfile: value},
			},
		})); err != nil {
			t.Fatal(err)
		}
		if got := h.rt.threadModelProfile(generation, topic.ID); got != "" {
			t.Fatalf("thread profile for a role on %q = %q", value, got)
		}
	}
}
