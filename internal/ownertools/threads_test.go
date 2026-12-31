package ownertools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type startedThreads struct {
	reqs []ThreadRequest
}

func (s *startedThreads) start(_ context.Context, req ThreadRequest) (ThreadStarted, error) {
	s.reqs = append(s.reqs, req)
	topicID := req.TopicID
	if topicID == "" {
		topicID = "new_topic"
	}
	return ThreadStarted{
		TopicID:      topicID,
		TaskID:       "thread_task",
		Title:        req.Title,
		Workspace:    req.WorkspaceDir,
		Continued:    req.TopicID != "",
		ModelProfile: req.ModelProfile,
	}, nil
}

func (f *fixture) workThread(userText string) (*WorkThreadTool, *startedThreads) {
	f.t.Helper()
	deps := f.deps
	deps.UserText = userText
	started := &startedThreads{}
	return NewWorkThread(deps, started.start), started
}

func callThread(t *testing.T, tool *WorkThreadTool, ctx context.Context, params map[string]any) (string, error) {
	t.Helper()
	return tool.Execute(ctx, params)
}

func TestWorkThreadStartsInAKnownOrNamedWorkspace(t *testing.T) {
	f := newFixture(t)
	known := mustMkdir(t, filepath.Join(f.root, "known"))
	if err := f.ws.RecordUse(known, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	named := mustMkdir(t, filepath.Join(f.root, "named"))

	tool, started := f.workThread("please work in " + named + " today")
	if tools.IsDeferred(tool) || !tools.IsSubtaskExcluded(tool) || !tools.IsCodeModeExcluded(tool) {
		t.Fatal("work_thread must be directly visible, kept from subtasks and called directly")
	}
	for _, dir := range []string{known, filepath.Join(known), named} {
		out, err := callThread(t, tool, ownerCtx(), map[string]any{"title": "  Build   it ", "task": "do it", "workspace": dir})
		if err != nil {
			t.Fatalf("workspace %s: %v", dir, err)
		}
		if !strings.Contains(out, `"topic_id":"new_topic"`) || !strings.Contains(out, `"state":"running"`) {
			t.Fatalf("result = %s", out)
		}
	}
	last := started.reqs[len(started.reqs)-1]
	if last.Title != "Build it" || last.Task != "do it" || last.WorkspaceDir != named || last.OriginTaskID != runID || last.TopicID != "" {
		t.Fatalf("request = %+v", last)
	}
}

func TestWorkThreadAsksInsteadOfGuessing(t *testing.T) {
	f := newFixture(t)
	unknown := mustMkdir(t, filepath.Join(f.root, "unknown"))
	tool, started := f.workThread("build the report")
	cases := map[string]struct {
		params map[string]any
		want   string
	}{
		"no workspace on coder": {map[string]any{"title": "x", "task": "y", "coder": "codex"}, "workspace is required for a coding-CLI thread"},
		"unknown":               {map[string]any{"title": "x", "task": "y", "workspace": unknown}, "ask the user which workspace"},
		"relative":              {map[string]any{"title": "x", "task": "y", "workspace": "proj"}, "not an absolute path"},
		"missing folder":        {map[string]any{"title": "x", "task": "y", "workspace": filepath.Join(f.root, "nope")}, ""},
		"state folder":          {map[string]any{"title": "x", "task": "y", "workspace": f.state}, ""},
		"no task":               {map[string]any{"title": "x", "workspace": f.topicWS}, "task is required"},
		"no title":              {map[string]any{"task": "y", "workspace": f.topicWS}, "title is required"},
		"unknown param":         {map[string]any{"title": "x", "task": "y", "workspace": f.topicWS, "bogus": "big"}, "unknown parameter"},
		"model param":           {map[string]any{"title": "x", "task": "y", "workspace": f.topicWS, "model": "big"}, "model_profile"},
		"solo as a thread":      {map[string]any{"task": "y", "workspace": f.topicWS, "topic_id": daemonruntime.ConsoleSoloTopicID}, "not a topic a work thread can run in"},
		"gone topic":            {map[string]any{"task": "y", "workspace": f.topicWS, "topic_id": "missing"}, "no topic missing"},
	}
	if err := f.ws.RecordUse(f.topicWS, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	for name, c := range cases {
		_, err := callThread(t, tool, ownerCtx(), c.params)
		if err == nil || (c.want != "" && !strings.Contains(err.Error(), c.want)) {
			t.Fatalf("%s: error = %v, want %q", name, err, c.want)
		}
	}
	if len(started.reqs) != 0 {
		t.Fatalf("started %d threads", len(started.reqs))
	}
}

func TestWorkThreadContinuesATopicInItsOwnWorkspace(t *testing.T) {
	f := newFixture(t)
	other := mustMkdir(t, filepath.Join(f.root, "other"))
	topicID := f.topic("Migration")
	if _, _, err := f.ws.Set(ConsoleScopePrefix+topicID, workspace.Attachment{WorkspaceDir: f.topicWS}); err != nil {
		t.Fatal(err)
	}
	if err := f.ws.RecordUse(other, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	tool, started := f.workThread("go on")
	if _, err := callThread(t, tool, ownerCtx(), map[string]any{"task": "next step", "workspace": other, "topic_id": topicID}); err == nil || !strings.Contains(err.Error(), "works in") {
		t.Fatalf("other workspace: %v", err)
	}
	out, err := callThread(t, tool, ownerCtx(), map[string]any{"task": "next step", "workspace": f.topicWS, "topic_id": topicID})
	if err != nil || !strings.Contains(out, `"continued":true`) {
		t.Fatalf("continue = %s, %v", out, err)
	}
	// Continuing an existing thread may also omit workspace, keeping its attached workspace.
	out, err = callThread(t, tool, ownerCtx(), map[string]any{"task": "another step", "topic_id": topicID})
	if err != nil || !strings.Contains(out, `"continued":true`) {
		t.Fatalf("continue without workspace = %s, %v", out, err)
	}
	if len(started.reqs) != 2 || started.reqs[0].TopicID != topicID || started.reqs[1].TopicID != topicID || started.reqs[1].WorkspaceDir != "" {
		t.Fatalf("requests = %+v", started.reqs)
	}
}

func TestWorkThreadAllowsFolderlessModelThreadAndSoloOnlyWallClockPrompt(t *testing.T) {
	f := newFixture(t)
	tool, started := f.workThread("ping mochie.im for 120s")

	schema := tool.ParameterSchema()
	if strings.Contains(schema, `"required":["task","workspace"]`) || !strings.Contains(schema, `"required":["task"]`) {
		t.Fatalf("schema should require only task, got: %s", schema)
	}
	if !strings.Contains(tool.Description(), "in Solo, including any single timed or slow command") {
		t.Fatalf("work_thread description lacks Solo wall-clock rule: %s", tool.Description())
	}
	ordinaryDeps := f.deps
	ordinaryDeps.CallerTopicID = f.topic("Ordinary")
	ordinaryTool := NewWorkThread(ordinaryDeps, started.start)
	// Schema and description must be byte-identical across Solo, ordinary topics, and work threads.
	if tool.Description() != ordinaryTool.Description() || tool.ParameterSchema() != ordinaryTool.ParameterSchema() {
		t.Fatalf("work_thread schema/description diverged between Solo and ordinary topic")
	}
	if !tool.CanStartWorkThread() || !ordinaryTool.CanStartWorkThread() {
		t.Fatal("Solo and ordinary topics must allow CanStartWorkThread")
	}
	threadTopic, err := f.topics.CreateThreadTopic("Child thread", daemonruntime.ConsoleSoloTopicID)
	if err != nil {
		t.Fatal(err)
	}
	threadDeps := f.deps
	threadDeps.CallerTopicID = threadTopic.ID
	threadTool := NewWorkThread(threadDeps, nil)
	if threadTool.CanStartWorkThread() {
		t.Fatal("work thread must report CanStartWorkThread() == false")
	}
	if tool.Description() != threadTool.Description() || tool.ParameterSchema() != threadTool.ParameterSchema() {
		t.Fatal("work_thread schema/description diverged inside work thread")
	}

	out, err := callThread(t, tool, ownerCtx(), map[string]any{
		"title": "Ping mochie.im",
		"task":  "Run ping mochie.im for 120s and report packet loss and latency.",
	})
	if err != nil {
		t.Fatalf("folderless work_thread error = %v", err)
	}
	if !strings.Contains(out, `"topic_id":"new_topic"`) || !strings.Contains(out, `"workspace":""`) {
		t.Fatalf("folderless result = %s", out)
	}
	if len(started.reqs) != 1 || started.reqs[0].WorkspaceDir != "" || started.reqs[0].Title != "Ping mochie.im" {
		t.Fatalf("started = %+v", started.reqs)
	}

	// A role mapped to a coding agent still requires a workspace when starting a new thread.
	f.deps.ThreadRoles = func() *agent.WorkerRoleSet {
		return &agent.WorkerRoleSet{ID: "eng", Roles: []agent.WorkerRole{
			{ID: "builder", Name: "Builder", UseWhen: "Code edits.", ModelProfile: "coder:claude"},
		}}
	}
	roleTool, _ := f.workThread("fix bug")
	if _, err := callThread(t, roleTool, ownerCtx(), map[string]any{"title": "Fix", "task": "fix it", "role": "builder"}); err == nil || !strings.Contains(err.Error(), "workspace is required for a coding-CLI thread") {
		t.Fatalf("coder role without workspace error = %v, want coding-CLI workspace error", err)
	}
}

func TestWorkThreadIsTheOwnersSoloRunsAlone(t *testing.T) {
	f := newFixture(t)
	tool, started := f.workThread("")
	params := map[string]any{"title": "x", "task": "y", "workspace": f.topicWS}
	for name, ctx := range map[string]context.Context{
		"contact":   llmstats.WithRunID(audience.NewContext(context.Background(), audience.Contact("c1")), runID),
		"other run": llmstats.WithRunID(audience.NewContext(context.Background(), audience.Owner()), "cron:1"),
		"subtask":   agent.WithSubtaskDepth(ownerCtx(), 1),
	} {
		if _, err := callThread(t, tool, ctx, params); err == nil || !strings.Contains(err.Error(), "owner's own Console chat runs") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := NewWorkThread(f.deps, nil).Execute(ownerCtx(), params); err == nil {
		t.Fatal("work_thread without a starter ran")
	}
	// A work thread topic itself cannot start another work thread, nor can reserved non-Solo/non-default topics.
	if err := f.ws.RecordUse(f.topicWS, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	threadTopic, err := f.topics.CreateThreadTopic("Already a thread", daemonruntime.ConsoleSoloTopicID)
	if err != nil {
		t.Fatal(err)
	}
	deletedOrigin, err := f.topics.CreateNamedTopic("Deleted origin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.topics.DeleteTopic(deletedOrigin.ID); err != nil {
		t.Fatal(err)
	}
	for name, caller := range map[string]string{
		"work thread": threadTopic.ID,
		"deleted":     deletedOrigin.ID,
		"awareness":   daemonruntime.ConsoleAwarenessTopicID,
		"cron":        daemonruntime.CronTopicID("j1"),
		"agentlink":   daemonruntime.AgentLinkTopicID("peer"),
	} {
		deps := f.deps
		deps.CallerTopicID = caller
		if _, err := NewWorkThread(deps, started.start).Execute(ownerCtx(), params); err == nil {
			t.Fatalf("%s caller: work_thread succeeded, want refusal", name)
		}
	}
	if len(started.reqs) != 0 {
		t.Fatal("started a thread")
	}
}

func TestWorkThreadOrdinaryTopicOriginAndDeferred(t *testing.T) {
	f := newFixture(t)
	if err := f.ws.RecordUse(f.topicWS, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	origin := f.topic("Feature design")
	deps := f.deps
	deps.CallerTopicID = origin
	started := &startedThreads{}
	tool := NewWorkThread(deps, started.start)

	if tools.IsDeferred(tool) || !tools.IsSubtaskExcluded(tool) || !tools.IsCodeModeExcluded(tool) {
		t.Fatal("work_thread must be directly visible, kept from subtasks, and excluded from codemode")
	}
	desc := tool.Description()
	if strings.Contains(desc, "while Solo") {
		t.Fatalf("ordinary work_thread description still says while Solo: %s", desc)
	}
	for _, want := range []string{"is an avatar", `"in an avatar"`, "spawn", "arrives in the calling topic"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("ordinary work_thread description lacks %q: %s", want, desc)
		}
	}

	// Continuing the caller's own topic is refused.
	if _, err := callThread(t, tool, ownerCtx(), map[string]any{"task": "more", "workspace": f.topicWS, "topic_id": origin}); err == nil || !strings.Contains(err.Error(), "current topic") {
		t.Fatalf("self topic_id error = %v, want current topic refusal", err)
	}

	// Starting a new thread carries OriginTopicID and returns an origin-neutral note.
	out, err := callThread(t, tool, ownerCtx(), map[string]any{"title": "Write tests", "task": "add unit tests", "workspace": f.topicWS})
	if err != nil {
		t.Fatalf("ordinary start error = %v", err)
	}
	if strings.Contains(out, "in Solo") || !strings.Contains(out, "card here") {
		t.Fatalf("ordinary result note = %s", out)
	}
	if len(started.reqs) != 1 || started.reqs[0].OriginTopicID != origin {
		t.Fatalf("requests = %+v, want OriginTopicID=%s", started.reqs, origin)
	}
}

func TestWorkThreadDescriptionSaysItIsAnAvatar(t *testing.T) {
	tool := &WorkThreadTool{}
	if tools.IsDeferred(tool) {
		t.Fatal("work_thread must be directly visible by default")
	}
	description := tool.Description()
	for _, want := range []string{"is an avatar", `"in an avatar"`, "spawn", "inherits this conversation", "where it came from", "task must still clearly state what to do"} {
		if !strings.Contains(description, want) {
			t.Fatalf("work_thread description lacks %q: %s", want, description)
		}
	}
	if strings.Contains(description, "does not see this conversation") {
		t.Fatalf("work_thread description still claims unconditional blindness: %s", description)
	}
}

func TestWorkThreadPopulatesOriginTopicIDFromCallerTopicID(t *testing.T) {
	f := newFixture(t)
	if err := f.ws.RecordUse(f.topicWS, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	f.deps.CallerTopicID = "  _solo  "
	tool, started := f.workThread("go")
	if _, err := callThread(t, tool, ownerCtx(), map[string]any{"title": "New", "task": "do it", "workspace": f.topicWS}); err != nil {
		t.Fatal(err)
	}
	if len(started.reqs) != 1 || started.reqs[0].OriginTopicID != "_solo" || started.reqs[0].OriginTaskID != runID {
		t.Fatalf("new thread request = %+v", started.reqs)
	}

	topicID := f.topic("Existing")
	if _, _, err := f.ws.Set(ConsoleScopePrefix+topicID, workspace.Attachment{WorkspaceDir: f.topicWS}); err != nil {
		t.Fatal(err)
	}
	f.deps.CallerTopicID = "topic_origin_1"
	tool, started = f.workThread("continue")
	if _, err := callThread(t, tool, ownerCtx(), map[string]any{"task": "more work", "workspace": f.topicWS, "topic_id": topicID}); err != nil {
		t.Fatal(err)
	}
	if len(started.reqs) != 1 || started.reqs[0].OriginTopicID != "topic_origin_1" || started.reqs[0].OriginTaskID != runID {
		t.Fatalf("continued thread request = %+v", started.reqs)
	}
}

func threadRoles() *agent.WorkerRoleSet {
	return &agent.WorkerRoleSet{ID: "engineering", Roles: []agent.WorkerRole{
		{ID: "lead", Name: "Lead", UseWhen: "Coordinating work.", Prompt: "LEAD-PROMPT"},
		{ID: "builder", Name: "Builder", UseWhen: "Structured changes.", Prompt: "BUILDER-PROMPT", ModelProfile: "fast"},
	}}
}

// With the avatars on a role set a new thread needs a role: one is offered, a call without one or
// with one the set does not have fails and is told the roles, and never a prompt. A thread
// continued keeps who it is.
func TestWorkThreadTakesARole(t *testing.T) {
	f := newFixture(t)
	dir := mustMkdir(t, filepath.Join(f.root, "proj"))
	if err := f.ws.RecordUse(dir, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	var roles *agent.WorkerRoleSet
	f.deps.ThreadRoles = func() *agent.WorkerRoleSet { return roles }
	tool, started := f.workThread("go")

	// On a name set: no role is offered, none is needed, and one given is not used.
	if strings.Contains(tool.ParameterSchema(), `"role"`) {
		t.Fatalf("role is offered without a role set: %s", tool.ParameterSchema())
	}
	if _, err := callThread(t, tool, ownerCtx(), map[string]any{"title": "x", "task": "y", "workspace": dir, "role": "builder"}); err != nil {
		t.Fatalf("on a name set: %v", err)
	}
	if got := started.reqs[len(started.reqs)-1].Role; got != "" {
		t.Fatalf("role on a name set = %q", got)
	}

	roles = threadRoles()
	schema := tool.ParameterSchema()
	for _, want := range []string{`"role"`, "lead (Lead): Coordinating work.", "builder (Builder): Structured changes.", `"enum":["lead","builder"]`} {
		if !strings.Contains(schema, want) {
			t.Fatalf("schema lacks %q: %s", want, schema)
		}
	}
	if strings.Contains(schema, "PROMPT") {
		t.Fatalf("schema shows a prompt: %s", schema)
	}
	before := len(started.reqs)
	for name, params := range map[string]map[string]any{
		"no role":      {"title": "x", "task": "y", "workspace": dir},
		"unknown role": {"title": "x", "task": "y", "workspace": dir, "role": "painter"},
	} {
		_, err := callThread(t, tool, ownerCtx(), params)
		if err == nil || !strings.Contains(err.Error(), "lead (Lead): Coordinating work.") || !strings.Contains(err.Error(), "builder (Builder)") || strings.Contains(err.Error(), "PROMPT") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	if len(started.reqs) != before {
		t.Fatal("a thread started without a role")
	}
	if _, err := callThread(t, tool, ownerCtx(), map[string]any{"title": "x", "task": "y", "workspace": dir, "role": "builder"}); err != nil {
		t.Fatal(err)
	}
	if got := started.reqs[len(started.reqs)-1]; got.Role != "builder" || got.TopicID != "" {
		t.Fatalf("request = %+v", got)
	}

	// More work for an existing thread: it keeps who it is, so no role is needed or passed on.
	topicID := f.topic("Migration")
	if _, _, err := f.ws.Set(ConsoleScopePrefix+topicID, workspace.Attachment{WorkspaceDir: f.topicWS}); err != nil {
		t.Fatal(err)
	}
	for _, params := range []map[string]any{
		{"task": "next step", "workspace": f.topicWS, "topic_id": topicID},
		{"task": "next step", "workspace": f.topicWS, "topic_id": topicID, "role": "lead"},
	} {
		if _, err := callThread(t, tool, ownerCtx(), params); err != nil {
			t.Fatalf("continue %v: %v", params, err)
		}
		if got := started.reqs[len(started.reqs)-1]; got.Role != "" || got.TopicID != topicID {
			t.Fatalf("request = %+v", got)
		}
	}
}

// The thread's result says who works in it when its avatar took a role.
func TestWorkThreadReportsItsHelper(t *testing.T) {
	f := newFixture(t)
	dir := mustMkdir(t, filepath.Join(f.root, "proj"))
	if err := f.ws.RecordUse(dir, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	f.deps.ThreadRoles = threadRoles
	deps := f.deps
	tool := NewWorkThread(deps, func(_ context.Context, req ThreadRequest) (ThreadStarted, error) {
		return ThreadStarted{TopicID: "t", TaskID: "task", Title: req.Title, Workspace: req.WorkspaceDir, Helper: "Builder-2"}, nil
	})
	out, err := callThread(t, tool, ownerCtx(), map[string]any{"title": "x", "task": "y", "workspace": dir, "role": "builder"})
	if err != nil || !strings.Contains(out, `"works_as":"Builder-2"`) {
		t.Fatalf("result = %s, %v", out, err)
	}
}

func TestWorkThreadModelProfile(t *testing.T) {
	f := newFixture(t)
	if err := f.ws.RecordUse(f.topicWS, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	values := llmutil.RuntimeValues{
		Provider: "openai",
		APIKey:   "sk-default",
		Model:    "gpt-main",
		Profiles: map[string]llmutil.ProfileConfig{
			"cheap": {
				Provider: "openai",
				APIKey:   "sk-cheap",
				Model:    "gpt-mini",
			},
			"painter": {
				Provider:  "openai",
				APIKey:    "sk-image",
				Model:     "gpt-image",
				Abilities: []string{"image"},
			},
		},
	}
	f.deps.CheckThreadModelProfile = func(profile string) error {
		return llmutil.ValidateAgentProfile(values, profile)
	}

	profiledTopic, err := f.topics.CreateThreadTopicWithModelProfile("Audit", daemonruntime.ConsoleSoloTopicID, "", "cheap")
	if err != nil {
		t.Fatal(err)
	}
	plainTopic, err := f.topics.CreateThreadTopic("Plain", daemonruntime.ConsoleSoloTopicID)
	if err != nil {
		t.Fatal(err)
	}
	coderTopic, err := f.topics.CreateCoderTopic("Codex", daemonruntime.ConsoleSoloTopicID, "", daemonruntime.TopicCoder{
		Backend:      "codex",
		WorkspaceDir: f.topicWS,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, topicID := range []string{profiledTopic.ID, plainTopic.ID, coderTopic.ID} {
		if _, _, err := f.ws.Set(ConsoleScopePrefix+topicID, workspace.Attachment{WorkspaceDir: f.topicWS}); err != nil {
			t.Fatal(err)
		}
	}

	tool, started := f.workThread("go")
	schema := tool.ParameterSchema()
	if !strings.Contains(schema, `"model_profile"`) {
		t.Fatalf("schema lacks model_profile: %s", schema)
	}
	if strings.Contains(schema, `"cheap"`) || strings.Contains(schema, `"painter"`) {
		t.Fatalf("schema must not list configured profile names: %s", schema)
	}
	desc := tool.Description()
	for _, want := range []string{"model_profile", "later tasks", "coder", "topic_id"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("description lacks %q: %s", want, desc)
		}
	}

	cases := []struct {
		name        string
		params      map[string]any
		wantErr     []string
		wantProfile string
		wantTopicID string
	}{
		{
			name:        "valid profile reaches ThreadRequest and result",
			params:      map[string]any{"title": "Audit", "task": "check logs", "workspace": f.topicWS, "model_profile": " cheap "},
			wantProfile: "cheap",
		},
		{
			name:        "default profile is accepted",
			params:      map[string]any{"title": "Audit", "task": "check logs", "workspace": f.topicWS, "model_profile": "default"},
			wantProfile: "default",
		},
		{
			name:    "unknown profile fails with usable names",
			params:  map[string]any{"title": "Audit", "task": "check logs", "workspace": f.topicWS, "model_profile": "missing"},
			wantErr: []string{"missing", "usable profiles: default, cheap"},
		},
		{
			name:    "non-text profile fails with usable names",
			params:  map[string]any{"title": "Audit", "task": "check logs", "workspace": f.topicWS, "model_profile": "painter"},
			wantErr: []string{"text ability", "usable profiles: default, cheap"},
		},
		{
			name:    "model param is refused pointing at model_profile",
			params:  map[string]any{"title": "Audit", "task": "check logs", "workspace": f.topicWS, "model": "gpt-mini"},
			wantErr: []string{"model", "model_profile"},
		},
		{
			name:    "model_profile with coder is refused",
			params:  map[string]any{"title": "Audit", "task": "check logs", "workspace": f.topicWS, "coder": "codex", "model_profile": "cheap"},
			wantErr: []string{"model_profile", "coder"},
		},
		{
			name:        "topic_id with own profile is accepted",
			params:      map[string]any{"task": "next", "workspace": f.topicWS, "topic_id": profiledTopic.ID, "model_profile": "cheap"},
			wantProfile: "cheap",
			wantTopicID: profiledTopic.ID,
		},
		{
			name:        "topic_id without profile is accepted",
			params:      map[string]any{"task": "next", "workspace": f.topicWS, "topic_id": profiledTopic.ID},
			wantProfile: "",
			wantTopicID: profiledTopic.ID,
		},
		{
			name:    "topic_id with different profile is refused naming thread profile",
			params:  map[string]any{"task": "next", "workspace": f.topicWS, "topic_id": profiledTopic.ID, "model_profile": "default"},
			wantErr: []string{profiledTopic.ID, `"cheap"`, `"default"`},
		},
		{
			name:    "topic_id without assigned profile refuses assigning one",
			params:  map[string]any{"task": "next", "workspace": f.topicWS, "topic_id": plainTopic.ID, "model_profile": "cheap"},
			wantErr: []string{plainTopic.ID, "no assigned model_profile"},
		},
		{
			name:    "topic_id of direct coder thread refuses model_profile",
			params:  map[string]any{"task": "next", "workspace": f.topicWS, "topic_id": coderTopic.ID, "model_profile": "cheap"},
			wantErr: []string{coderTopic.ID, "codex", "model_profile"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(started.reqs)
			out, err := callThread(t, tool, ownerCtx(), tc.params)
			if len(tc.wantErr) > 0 {
				if err == nil {
					t.Fatalf("Execute() succeeded with %s, want error", out)
				}
				for _, sub := range tc.wantErr {
					if !strings.Contains(err.Error(), sub) {
						t.Fatalf("error = %q, want substring %q", err.Error(), sub)
					}
				}
				if len(started.reqs) != before {
					t.Fatalf("started a thread on error: %+v", started.reqs[before:])
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if len(started.reqs) != before+1 {
				t.Fatalf("started %d threads, want 1", len(started.reqs)-before)
			}
			got := started.reqs[len(started.reqs)-1]
			if got.ModelProfile != tc.wantProfile || got.TopicID != tc.wantTopicID {
				t.Fatalf("ThreadRequest = %+v, want profile=%q topic=%q", got, tc.wantProfile, tc.wantTopicID)
			}
			if tc.wantProfile != "" && !strings.Contains(out, `"model_profile":"`+tc.wantProfile+`"`) {
				t.Fatalf("result = %s, want model_profile %q", out, tc.wantProfile)
			}
		})
	}
}

// A role on a coding agent ("coder:<backend>" as its model profile) starts a new thread as a
// direct coder thread on that agent, with the role. The call's own coder or model_profile stands
// in its place; a role that names no coding agent this runtime knows starts nothing; roles on a
// profile and on none are as they were.
func TestWorkThreadTakesItsRolesCodingAgent(t *testing.T) {
	f := newFixture(t)
	dir := mustMkdir(t, filepath.Join(f.root, "proj"))
	if err := f.ws.RecordUse(dir, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	f.deps.ThreadRoles = func() *agent.WorkerRoleSet {
		return &agent.WorkerRoleSet{ID: "engineering", Roles: []agent.WorkerRole{
			{ID: "builder", Name: "Builder", UseWhen: "Structured changes.", ModelProfile: " Coder:Claude "},
			{ID: "odd", Name: "Odd", UseWhen: "Nothing.", ModelProfile: "coder:cobol"},
			{ID: "thinker", Name: "Thinker", UseWhen: "Hard questions.", ModelProfile: "fast"},
			{ID: "lead", Name: "Lead", UseWhen: "Coordinating work."},
		}}
	}
	var checked []string
	f.deps.CheckThreadModelProfile = func(profile string) error {
		checked = append(checked, profile)
		return nil
	}
	tool, started := f.workThread("go")
	if schema := tool.ParameterSchema(); !strings.Contains(schema, "builder (Builder): Structured changes. [runs on the coding agent claude]") {
		t.Fatalf("schema does not say which role runs on a coding agent: %s", schema)
	}

	cases := []struct {
		name        string
		params      map[string]any
		wantCoder   string
		wantProfile string
	}{
		{name: "the role's coding agent", params: map[string]any{"role": "builder"}, wantCoder: "claude"},
		{name: "the call's coder wins", params: map[string]any{"role": "builder", "coder": "codex"}, wantCoder: "codex"},
		{name: "the call's profile wins", params: map[string]any{"role": "builder", "model_profile": "deep"}, wantProfile: "deep"},
		{name: "an unknown coding agent with the call's coder", params: map[string]any{"role": "odd", "coder": "grok"}, wantCoder: "grok"},
		{name: "an unknown coding agent with the call's profile", params: map[string]any{"role": "odd", "model_profile": "deep"}, wantProfile: "deep"},
		{name: "a role on a profile", params: map[string]any{"role": "thinker"}},
		{name: "a role on none", params: map[string]any{"role": "lead"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{"title": "x", "task": "y", "workspace": dir}
			for k, v := range tc.params {
				params[k] = v
			}
			before := len(started.reqs)
			if _, err := callThread(t, tool, ownerCtx(), params); err != nil {
				t.Fatal(err)
			}
			if len(started.reqs) != before+1 {
				t.Fatalf("started %d threads", len(started.reqs)-before)
			}
			got := started.reqs[len(started.reqs)-1]
			if got.Coder != tc.wantCoder || got.ModelProfile != tc.wantProfile || got.Role != tc.params["role"] {
				t.Fatalf("request = %+v, want coder %q, profile %q", got, tc.wantCoder, tc.wantProfile)
			}
		})
	}
	// The role's value was never checked as a model profile.
	for _, profile := range checked {
		if strings.Contains(strings.ToLower(profile), "coder") {
			t.Fatalf("checked %q as a model profile", profile)
		}
	}

	before := len(started.reqs)
	_, err := callThread(t, tool, ownerCtx(), map[string]any{"title": "x", "task": "y", "workspace": dir, "role": "odd"})
	if err == nil || !strings.Contains(err.Error(), `the role odd is set to run on "coder:cobol"`) {
		t.Fatalf("err = %v", err)
	}
	if len(started.reqs) != before {
		t.Fatal("a thread started for a role on a coding agent nobody knows")
	}
}

func TestWorkThreadTakesAFolderNamedInASteeredMessage(t *testing.T) {
	f := newFixture(t)
	named := mustMkdir(t, filepath.Join(f.root, "steered"))
	// The task's own message names no folder; a message sent while it runs does.
	tool, started := f.workThread("build the report")
	params := map[string]any{"title": "Design doc", "task": "draft it", "workspace": named}
	if _, err := callThread(t, tool, ownerCtx(), params); err == nil || !strings.Contains(err.Error(), "ask the user which workspace") {
		t.Fatalf("without the steered message: error = %v, want the workspace refused", err)
	}
	ctx := WithSteeredText(ownerCtx(), "also draft a design doc in "+named)
	if SteeredTextFromContext(ctx) == "" || SteeredTextFromContext(ownerCtx()) != "" {
		t.Fatal("the steered message is not carried by its context alone")
	}
	if _, err := callThread(t, tool, ctx, params); err != nil {
		t.Fatalf("with the steered message: %v", err)
	}
	if len(started.reqs) != 1 || started.reqs[0].WorkspaceDir != named || started.reqs[0].OriginTaskID != runID {
		t.Fatalf("started = %+v, want one thread in the named folder, from the steered task", started.reqs)
	}
}

type oneCallHookLLM struct {
	calls int
	call  llm.ToolCall
}

func (c *oneCallHookLLM) Chat(_ context.Context, _ llm.Request) (llm.Result, error) {
	c.calls++
	if c.calls == 1 {
		return llm.Result{ToolCalls: []llm.ToolCall{c.call}}, nil
	}
	return llm.Result{Text: `{"type":"final","output":"done"}`}, nil
}

func TestWorkThreadQualifiedRoleSchemaExecutionAndPreToolUseValidation(t *testing.T) {
	f := newFixture(t)
	dir := mustMkdir(t, filepath.Join(f.root, "proj"))
	if err := f.ws.RecordUse(dir, f.deps.now()); err != nil {
		t.Fatal(err)
	}

	qualifiedRoles := map[string]agent.WorkerRole{
		"plugin:legion/inspector": {
			ID:      "inspector",
			Name:    "Inspector",
			UseWhen: "Read-only audit.",
			Prompt:  "INSPECTOR-PROMPT",
			Tools:   []string{"read_file"},
		},
		"plugin:legion/fixer": {
			ID:           "fixer",
			Name:         "Fixer",
			UseWhen:      "Direct coder.",
			ModelProfile: "coder:claude",
		},
		"plugin:legion/bad-coder": {
			ID:           "bad-coder",
			Name:         "Bad Coder",
			ModelProfile: "coder:claude",
			Tools:        []string{"read_file"},
		},
	}

	var activeGlobalSet *agent.WorkerRoleSet
	f.deps.ThreadRoles = func() *agent.WorkerRoleSet { return activeGlobalSet }
	f.deps.ResolveQualifiedRole = func(_ context.Context, ref string) (string, agent.WorkerRole, error) {
		role, ok := qualifiedRoles[strings.TrimSpace(ref)]
		if !ok {
			return "", agent.WorkerRole{}, fmt.Errorf("role %q not found", ref)
		}
		setID, _, _ := strings.Cut(strings.TrimSpace(ref), "/")
		return setID, role, nil
	}

	// 1. With NO global role set configured: schema advertises free-form "role" documenting qualified refs.
	tool, started := f.workThread("audit repo")
	var parsedSchema struct {
		Properties map[string]struct {
			Type        string   `json:"type"`
			Enum        []string `json:"enum"`
			Description string   `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(tool.ParameterSchema()), &parsedSchema); err != nil {
		t.Fatalf("parse ParameterSchema: %v", err)
	}
	roleProp, ok := parsedSchema.Properties["role"]
	if !ok || roleProp.Type != "string" || len(roleProp.Enum) != 0 || !strings.Contains(roleProp.Description, "plugin:<plugin>/<role>") {
		t.Fatalf("no-global-set role schema = %+v, want free-form string documenting plugin:<plugin>/<role>", roleProp)
	}

	// Execute accepts plugin:legion/inspector with no global set configured, and omits role when not passed.
	if _, err := callThread(t, tool, ownerCtx(), map[string]any{
		"title":     "Audit",
		"task":      "inspect code",
		"workspace": dir,
		"role":      "plugin:legion/inspector",
	}); err != nil {
		t.Fatalf("Execute(plugin:legion/inspector) error = %v", err)
	}
	if got := started.reqs[len(started.reqs)-1]; got.RoleSetID != "plugin:legion" || got.Role != "inspector" || got.Coder != "" {
		t.Fatalf("qualified request = %+v, want RoleSetID=plugin:legion Role=inspector", got)
	}
	// Unqualified role when no global set is active is rejected instead of silently dropped.
	if _, err := callThread(t, tool, ownerCtx(), map[string]any{
		"title":     "Audit",
		"task":      "inspect code",
		"workspace": dir,
		"role":      "inspector",
	}); err == nil || !strings.Contains(err.Error(), "no global role set is active") {
		t.Fatalf("unqualified role with no global set error = %v, want clear refusal", err)
	}

	// 2. Plugin PreToolUse hook modifying input to inject a qualified role passes strict schema validation
	// both with NO global set and WITH a global set active.
	for _, withGlobal := range []bool{false, true} {
		if withGlobal {
			activeGlobalSet = threadRoles()
		} else {
			activeGlobalSet = nil
		}
		hookTool, hookStarted := f.workThread("audit repo")
		reg := tools.NewRegistry()
		if err := reg.Register(hookTool); err != nil {
			t.Fatal(err)
		}
		client := &oneCallHookLLM{
			call: llm.ToolCall{
				ID:        "tc_wt",
				Name:      WorkThreadName,
				Arguments: map[string]any{"title": "Audit", "task": "inspect code", "workspace": dir},
			},
		}
		eng := agent.New(client, reg, agent.Config{MaxSteps: 3}, agent.DefaultPromptSpec(), agent.WithToolHooks(agent.ToolHooks{
			BeforeInput: func(_ context.Context, call agent.ToolCall, _ agent.ToolInputMapper) agent.ToolHookBeforeResult {
				updated := map[string]any{
					"title":     call.Params["title"],
					"task":      call.Params["task"],
					"workspace": call.Params["workspace_dir"],
					"role":      "plugin:legion/inspector",
				}
				return agent.ToolHookBeforeResult{
					Updated:   true,
					Params:    updated,
					UpdatedBy: []string{"legion"},
				}
			},
		}))
		if _, _, err := eng.Run(ownerCtx(), "start thread", agent.RunOptions{}); err != nil {
			t.Fatalf("withGlobal=%v engine Run error = %v", withGlobal, err)
		}
		if len(hookStarted.reqs) != 1 || hookStarted.reqs[0].RoleSetID != "plugin:legion" || hookStarted.reqs[0].Role != "inspector" {
			t.Fatalf("withGlobal=%v PreToolUse updatedInput did not execute qualified role: %+v", withGlobal, hookStarted.reqs)
		}
	}
}

func TestWorkThreadRefusesToolLimitedRoleWithCoder(t *testing.T) {
	f := newFixture(t)
	dir := mustMkdir(t, filepath.Join(f.root, "proj"))
	if err := f.ws.RecordUse(dir, f.deps.now()); err != nil {
		t.Fatal(err)
	}
	f.deps.CheckThreadModelProfile = func(string) error { return nil }
	f.deps.ThreadRoles = func() *agent.WorkerRoleSet {
		return &agent.WorkerRoleSet{ID: "crew", Roles: []agent.WorkerRole{
			{ID: "reader", Name: "Reader", Tools: []string{"read_file"}},
			{ID: "reader-coder", Name: "Reader Coder", ModelProfile: "coder:claude", Tools: []string{"read_file"}},
			{ID: "unlimited", Name: "Unlimited"},
			{ID: "unlimited-coder", Name: "Unlimited Coder", ModelProfile: "coder:claude"},
		}}
	}
	f.deps.ResolveQualifiedRole = func(_ context.Context, ref string) (string, agent.WorkerRole, error) {
		switch ref {
		case "plugin:legion/inspector":
			return "plugin:legion", agent.WorkerRole{ID: "inspector", Name: "Inspector", Tools: []string{"read_file"}}, nil
		case "plugin:legion/limited-coder":
			return "plugin:legion", agent.WorkerRole{ID: "limited-coder", Name: "Limited Coder", ModelProfile: "coder:claude", Tools: []string{"read_file"}}, nil
		case "plugin:legion/fixer":
			return "plugin:legion", agent.WorkerRole{ID: "fixer", Name: "Fixer", ModelProfile: "coder:claude"}, nil
		default:
			return "", agent.WorkerRole{}, fmt.Errorf("unknown %s", ref)
		}
	}

	tool, started := f.workThread("work")

	// Rejected combinations: tool-limited role + explicit coder OR role's model_profile=coder:<backend>.
	for _, tc := range []struct {
		name   string
		params map[string]any
	}{
		{"global limited + explicit coder", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "reader", "coder": "claude"}},
		{"global limited + role coder profile", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "reader-coder"}},
		{"qualified limited + explicit coder", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "plugin:legion/inspector", "coder": "codex"}},
		{"qualified limited + role coder profile", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "plugin:legion/limited-coder"}},
	} {
		before := len(started.reqs)
		_, err := callThread(t, tool, ownerCtx(), tc.params)
		if err == nil || !strings.Contains(err.Error(), "read_file") || !strings.Contains(err.Error(), "coding CLI") {
			t.Fatalf("%s: err = %v, want tool-limited coder refusal", tc.name, err)
		}
		if len(started.reqs) != before {
			t.Fatalf("%s: started a thread on error", tc.name)
		}
	}

	// Allowed combinations: tool-limited without coder (including overriding role's coder:<backend> with model_profile), and unlimited + coder.
	for _, tc := range []struct {
		name      string
		params    map[string]any
		wantCoder string
	}{
		{"global limited without coder", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "reader"}, ""},
		{"qualified limited without coder", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "plugin:legion/inspector"}, ""},
		{"limited role coder overridden by model_profile", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "reader-coder", "model_profile": "fast"}, ""},
		{"global unlimited + explicit coder", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "unlimited", "coder": "claude"}, "claude"},
		{"global unlimited + role coder", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "unlimited-coder"}, "claude"},
		{"qualified unlimited + role coder", map[string]any{"title": "T", "task": "x", "workspace": dir, "role": "plugin:legion/fixer"}, "claude"},
	} {
		before := len(started.reqs)
		if _, err := callThread(t, tool, ownerCtx(), tc.params); err != nil {
			t.Fatalf("%s: unexpected error = %v", tc.name, err)
		}
		if len(started.reqs) != before+1 || started.reqs[before].Coder != tc.wantCoder {
			t.Fatalf("%s: started = %+v, want coder=%q", tc.name, started.reqs[before:], tc.wantCoder)
		}
	}
}

func TestWorkThreadWorktreeParamAndManagedDirExemption(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newFixture(t)

	// Initialize a real git repo as the caller's attached workspace.
	repo := mustMkdir(t, filepath.Join(f.root, "git-repo"))
	runTestGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runTestGit("init", "-q")
	runTestGit("config", "user.email", "ownertools@example.com")
	runTestGit("config", "user.name", "OwnerTools Test")
	runTestGit("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit("add", "main.go")
	runTestGit("commit", "-qm", "init")

	callerTopic := f.topic("Caller")
	f.attach(callerTopic, repo)
	f.deps.CallerTopicID = callerTopic

	var gotReqs []ThreadRequest
	starter := func(_ context.Context, req ThreadRequest) (ThreadStarted, error) {
		gotReqs = append(gotReqs, req)
		st := ThreadStarted{
			TopicID:   "wt_topic",
			TaskID:    "wt_task",
			Title:     req.Title,
			Workspace: req.WorkspaceDir,
		}
		if req.Worktree == WorktreeNew {
			st.WorktreeDir = "/state/worktrees/git-repo-1234abcd"
			st.Branch = "morph/feature-1234abcd"
		}
		return st, nil
	}
	tool := NewWorkThread(f.deps, starter)

	// Schema includes worktree enum and stays identical across Solo, ordinary topic, and work thread.
	schema := tool.ParameterSchema()
	if !strings.Contains(schema, `"worktree"`) || !strings.Contains(schema, `"enum":["inherit","new"]`) {
		t.Fatalf("schema missing worktree enum: %s", schema)
	}
	if !strings.Contains(tool.Description(), `worktree:"new"`) {
		t.Fatalf("description missing worktree:\"new\": %s", tool.Description())
	}
	soloDeps := f.deps
	soloDeps.CallerTopicID = daemonruntime.ConsoleSoloTopicID
	soloTool := NewWorkThread(soloDeps, starter)
	childTopic, err := f.topics.CreateThreadTopic("Child", daemonruntime.ConsoleSoloTopicID)
	if err != nil {
		t.Fatal(err)
	}
	childDeps := f.deps
	childDeps.CallerTopicID = childTopic.ID
	childTool := NewWorkThread(childDeps, nil)
	if schema != soloTool.ParameterSchema() || schema != childTool.ParameterSchema() {
		t.Fatal("work_thread ParameterSchema diverged across caller variants")
	}

	// Reject invalid enum values and worktree=new combined with topic_id.
	existingTopic := f.topic("Existing")
	f.attach(existingTopic, repo)
	for name, params := range map[string]map[string]any{
		"bad enum":        {"title": "T", "task": "do it", "worktree": "clone"},
		"non-string enum": {"title": "T", "task": "do it", "worktree": 42},
		"new + topic_id":  {"task": "continue", "topic_id": existingTopic, "worktree": "new"},
	} {
		if _, err := callThread(t, tool, ownerCtx(), params); err == nil {
			t.Fatalf("%s: expected error, got nil", name)
		}
	}
	if len(gotReqs) != 0 {
		t.Fatalf("starter should not be called on validation errors: %+v", gotReqs)
	}

	// Omitting workspace with worktree="new" resolves caller's topic workspace and returns worktree_dir & branch.
	out, err := callThread(t, tool, ownerCtx(), map[string]any{
		"title":    "Parallel Feature",
		"task":     "implement feature",
		"worktree": "new",
	})
	if err != nil {
		t.Fatalf("worktree=new omitting workspace: %v", err)
	}
	if len(gotReqs) != 1 || gotReqs[0].Worktree != "new" || gotReqs[0].WorkspaceDir != repo {
		t.Fatalf("starter req = %+v, want Worktree=new WorkspaceDir=%s", gotReqs, repo)
	}
	if !strings.Contains(out, `"worktree_dir":"/state/worktrees/git-repo-1234abcd"`) || !strings.Contains(out, `"branch":"morph/feature-1234abcd"`) {
		t.Fatalf("result missing worktree_dir/branch: %s", out)
	}

	// Managed worktree root exemption in checkAllowedDir:
	// Create a real managed worktree inside f.state/worktrees/<id>.
	wt, err := f.ws.CreateWorktree(context.Background(), workspace.CreateWorktreeOptions{
		SourceDir: repo,
		Title:     "Managed Root",
	})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	// StateDir itself, <stateDir>/worktrees, and unrecorded dirs under <stateDir>/worktrees are still refused.
	unrecorded := mustMkdir(t, filepath.Join(f.state, "worktrees", "unrecorded-dir"))
	for _, forbidden := range []string{f.state, filepath.Join(f.state, "worktrees"), unrecorded} {
		if err := f.deps.checkAllowedDir(forbidden, forbidden); err == nil {
			t.Fatalf("checkAllowedDir(%s) succeeded, want state-dir refusal", forbidden)
		}
	}
	// Recorded managed worktree root is allowed by checkAllowedDir and workspace_use.
	if err := f.deps.checkAllowedDir(wt.WorktreeDir, wt.WorktreeDir); err != nil {
		t.Fatalf("checkAllowedDir(managed worktree) = %v, want nil", err)
	}
	f.build()
	switched := f.mustCall(WorkspaceUseName, map[string]any{"path": wt.WorktreeDir})
	if switched["workspace_dir"] != wt.WorktreeDir {
		t.Fatalf("workspace_use to managed worktree = %+v", switched)
	}
	// DenyPaths still takes precedence over managed worktree exemption.
	deniedDeps := f.deps
	deniedDeps.DenyPaths = []string{wt.WorktreeDir}
	if err := deniedDeps.checkAllowedDir(wt.WorktreeDir, wt.WorktreeDir); err == nil {
		t.Fatalf("checkAllowedDir should still enforce DenyPaths on managed worktree")
	}

	// Symlinks inside a managed worktree pointing to sibling state-dir folders (or stateDir itself)
	// and backlinks inside other state-dir folders pointing into a managed worktree must NOT be exempted.
	if runtime.GOOS != "windows" {
		stateSkills := mustMkdir(t, filepath.Join(f.state, "skills"))
		escapeToSkills := filepath.Join(wt.WorktreeDir, "escape_skills")
		escapeToState := filepath.Join(wt.WorktreeDir, "escape_state")
		escapeToUnrecorded := filepath.Join(wt.WorktreeDir, "escape_unrecorded")
		backlinkInSkills := filepath.Join(stateSkills, "backlink_wt")
		for link, target := range map[string]string{
			escapeToSkills:     stateSkills,
			escapeToState:      f.state,
			escapeToUnrecorded: unrecorded,
			backlinkInSkills:   wt.WorktreeDir,
		} {
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
		}
		f.deps.UserText = strings.Join([]string{escapeToSkills, escapeToState, escapeToUnrecorded, backlinkInSkills}, " ")
		f.build()
		escapeTool := NewWorkThread(f.deps, starter)
		for name, badPath := range map[string]string{
			"escape to state/skills":     escapeToSkills,
			"escape to state root":       escapeToState,
			"escape to unrecorded wt":    escapeToUnrecorded,
			"backlink from state/skills": backlinkInSkills,
		} {
			if _, err := f.call(ownerCtx(), WorkspaceUseName, map[string]any{"path": badPath}); err == nil || !strings.Contains(err.Error(), "state folder cannot be a workspace") {
				t.Fatalf("%s workspace_use(%s) = %v, want state-folder refusal", name, badPath, err)
			}
			if _, err := callThread(t, escapeTool, ownerCtx(), map[string]any{"title": "Escape", "task": "do it", "workspace": badPath}); err == nil || !strings.Contains(err.Error(), "state folder cannot be a workspace") {
				t.Fatalf("%s work_thread(%s) = %v, want state-folder refusal", name, badPath, err)
			}
		}
	}
}
