package consolecmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

func initConsoleTestGitRepo(t *testing.T, dir string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if dir == "" {
		dir = t.TempDir()
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
		}
	}
	run("init", "-q")
	run("config", "user.email", "console-test@example.com")
	run("config", "user.name", "Console Test")
	run("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Console Repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-qm", "initial commit")
	return dir
}

func TestStartSoloThreadParallelManagedWorktreesIsolateEdits(t *testing.T) {
	h := newSoloHarness(t)
	repo := initConsoleTestGitRepo(t, h.soloWS)

	// Provisioning failure on a non-git folder returns an error and does not create a thread topic.
	h.rt.ensureSoloTopic()
	nonGitDir := t.TempDir()
	topicsBefore := h.rt.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 50, IncludeIncognito: true})
	if _, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
		Title:        "Bad Non-Git Thread",
		Task:         "do work",
		WorkspaceDir: nonGitDir,
		Worktree:     ownertools.WorktreeNew,
	}); err == nil {
		t.Fatal("expected startSoloThread with Worktree=new on non-git folder to fail")
	}
	topicsAfterFail := h.rt.store.ListTopicsPage(daemonruntime.TopicListOptions{Limit: 50, IncludeIncognito: true})
	if len(topicsAfterFail) != len(topicsBefore) {
		t.Fatalf("failed worktree provisioning created a topic: before=%d after=%d", len(topicsBefore), len(topicsAfterFail))
	}

	// Start two parallel threads concurrently with Worktree="new" against the same git repo:
	// first passes explicit WorkspaceDir, second inherits Solo's attached/default workspace.
	var (
		first, second    ownertools.ThreadStarted
		firstErr, secErr error
		startWG          sync.WaitGroup
	)
	startWG.Add(2)
	go func() {
		defer startWG.Done()
		first, firstErr = h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
			Title:        "Alpha Feature",
			Task:         "thread-parallel-work alpha",
			WorkspaceDir: repo,
			Worktree:     ownertools.WorktreeNew,
		})
	}()
	go func() {
		defer startWG.Done()
		second, secErr = h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
			Title:    "Beta Feature",
			Task:     "thread-parallel-work beta",
			Worktree: ownertools.WorktreeNew,
		})
	}()
	startWG.Wait()
	if firstErr != nil {
		t.Fatalf("first startSoloThread: %v", firstErr)
	}
	if secErr != nil {
		t.Fatalf("second startSoloThread: %v", secErr)
	}

	// Wait until BOTH threads have entered their live LLM run concurrently before releasing them to
	// write shared.txt, out.txt, and pwd.txt simultaneously in their isolated worktrees.
	<-h.provider.entered
	<-h.provider.entered
	close(h.provider.release)

	worktreesPrefix := filepath.Join(h.stateDir, "worktrees") + string(os.PathSeparator)
	if !strings.HasPrefix(first.WorktreeDir, worktreesPrefix) || !strings.HasPrefix(second.WorktreeDir, worktreesPrefix) {
		t.Fatalf("worktrees not under stateDir/worktrees: first=%q second=%q (want prefix %q)", first.WorktreeDir, second.WorktreeDir, worktreesPrefix)
	}
	if first.WorktreeDir == second.WorktreeDir || first.Branch == second.Branch {
		t.Fatalf("expected distinct worktrees and branches: first=%+v second=%+v", first, second)
	}
	if !strings.HasPrefix(first.Branch, "morph/") || !strings.HasPrefix(second.Branch, "morph/") {
		t.Fatalf("unexpected branch names: first=%q second=%q", first.Branch, second.Branch)
	}

	// Verify task text in both topics has [Worktree: <dir> on branch <branch>] prepended,
	// and origin_scope was updated to console:<topicID>.
	for _, st := range []ownertools.ThreadStarted{first, second} {
		taskInfo := h.neverPending(t, st.TaskID)
		wantHeader := "[Worktree: " + st.WorktreeDir + " on branch " + st.Branch + "]"
		if !strings.Contains(taskInfo.Task, wantHeader) {
			t.Fatalf("task %s text = %q, missing %q", st.TaskID, taskInfo.Task, wantHeader)
		}
		threadWorkDone(t, st.WorktreeDir)

		wtRow, ok, err := h.rt.currentWorkspaceStore().GetWorktree(st.WorktreeDir)
		if err != nil || !ok {
			t.Fatalf("GetWorktree(%s) = %+v, %v, %v", st.WorktreeDir, wtRow, ok, err)
		}
		if wtRow.OriginScope != buildConsoleConversationKey(st.TopicID) {
			t.Fatalf("OriginScope = %q, want %q", wtRow.OriginScope, buildConsoleConversationKey(st.TopicID))
		}
	}

	// Concurrent agent writes to shared.txt in each worktree did not collide or touch primary repo.
	if b, err := os.ReadFile(filepath.Join(first.WorktreeDir, "shared.txt")); err != nil || string(b) != "alpha-version" {
		t.Fatalf("first shared.txt = %q, %v", string(b), err)
	}
	if b, err := os.ReadFile(filepath.Join(second.WorktreeDir, "shared.txt")); err != nil || string(b) != "beta-version" {
		t.Fatalf("second shared.txt = %q, %v", string(b), err)
	}
	if _, err := os.Stat(filepath.Join(repo, "shared.txt")); !os.IsNotExist(err) {
		t.Fatalf("primary repo should not have shared.txt: %v", err)
	}
	h.rt.soloSyncs.Wait()
}

func TestManagedWorktreesHTTPRoundTripAndActiveBlocker(t *testing.T) {
	h := newSoloHarness(t)
	repo := initConsoleTestGitRepo(t, "")

	// Invalid / non-git folder returns 400.
	if status := h.client.request("POST", "/workspace/worktrees", map[string]string{
		"workspace_dir": filepath.Join(repo, "missing"),
	}, nil); status != 400 {
		t.Fatalf("missing workspace_dir status = %d, want 400", status)
	}

	var created daemonruntime.ManagedWorktree
	if status := h.client.request("POST", "/workspace/worktrees", map[string]string{
		"workspace_dir": repo,
		"title":         "HTTP Provisioned",
	}, &created); status != 201 {
		t.Fatalf("POST /workspace/worktrees status = %d, want 201", status)
	}
	if created.ID == "" || created.OriginScope != "runtime:http" || !strings.HasPrefix(created.Branch, "morph/") {
		t.Fatalf("created = %+v", created)
	}

	var listResp struct {
		Worktrees []daemonruntime.ManagedWorktree `json:"worktrees"`
	}
	h.client.ok("GET", "/workspace/worktrees", nil, &listResp)
	if len(listResp.Worktrees) != 1 || listResp.Worktrees[0].ID != created.ID || listResp.Worktrees[0].Inspection == nil {
		t.Fatalf("listed = %+v", listResp.Worktrees)
	}

	// Make worktree dirty -> DELETE without force returns 409; GET reports dirty blocker.
	if err := os.WriteFile(filepath.Join(created.WorktreeDir, "local.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.client.ok("GET", "/workspace/worktrees", nil, &listResp)
	if len(listResp.Worktrees[0].Blockers) == 0 || listResp.Worktrees[0].Blockers[0] != "dirty" {
		t.Fatalf("expected dirty blocker in list, got %+v", listResp.Worktrees[0])
	}
	if status := h.client.request("DELETE", "/workspace/worktrees/"+created.ID, nil, nil); status != 409 {
		t.Fatalf("DELETE dirty worktree status = %d, want 409", status)
	}

	// Active running task in a managed worktree also blocks DELETE with 409 (active_session).
	activeThread, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
		Title:        "Blocking Thread",
		Task:         "thread-block hold worktree",
		WorkspaceDir: repo,
		Worktree:     ownertools.WorktreeNew,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-h.provider.entered
	activeWT, ok, err := h.rt.currentWorkspaceStore().GetWorktree(activeThread.WorktreeDir)
	if err != nil || !ok {
		t.Fatalf("GetWorktree(active) = %+v, %v, %v", activeWT, ok, err)
	}
	if status := h.client.request("DELETE", "/workspace/worktrees/"+activeWT.ID, nil, nil); status != 409 {
		t.Fatalf("DELETE active_session worktree status = %d, want 409", status)
	}
	close(h.provider.release)
	h.client.wait(activeThread.TaskID, daemonruntime.TaskDone)
	h.rt.soloSyncs.Wait()

	// Once task finishes, clean activeWT removes without force (200), and dirty created removes with force=true (200).
	h.client.ok("DELETE", "/workspace/worktrees/"+activeWT.ID, nil, nil)
	h.client.ok("DELETE", "/workspace/worktrees/"+created.ID+"?force=true", nil, nil)

	h.client.ok("GET", "/workspace/worktrees", nil, &listResp)
	if len(listResp.Worktrees) != 0 {
		t.Fatalf("expected 0 worktrees left, got %+v", listResp.Worktrees)
	}
}

func TestManagedWorktreesActiveCheckCoversIncognitoAndPaginatedTasks(t *testing.T) {
	h := newSoloHarness(t)
	repo := initConsoleTestGitRepo(t, "")

	// 1. Stealth (incognito) topic running inside a clean managed worktree must block DELETE (409).
	var wtStealth daemonruntime.ManagedWorktree
	if status := h.client.request("POST", "/workspace/worktrees", map[string]string{
		"workspace_dir": repo,
		"title":         "Stealth Active Check",
	}, &wtStealth); status != 201 {
		t.Fatalf("POST /workspace/worktrees (stealth) = %d, want 201", status)
	}

	var stealthSubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:         "thread-block hold stealth worktree",
		WorkspaceDir: wtStealth.WorktreeDir,
		Incognito:    true,
		Trigger:      &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &stealthSubmit)
	<-h.provider.entered

	if !h.rt.store.TopicIncognito(stealthSubmit.TopicID) {
		t.Fatalf("expected topic %s to be incognito", stealthSubmit.TopicID)
	}
	// Confirm ConsoleFileStore.List across topics omits incognito tasks, proving worktreeActive does not rely on List.
	for _, listed := range h.rt.store.List(daemonruntime.TaskListOptions{Status: daemonruntime.TaskRunning, AllTopics: true}) {
		if listed.ID == stealthSubmit.ID {
			t.Fatalf("expected cross-topic List to omit incognito task %s", stealthSubmit.ID)
		}
	}

	if status := h.client.request("DELETE", "/workspace/worktrees/"+wtStealth.ID, nil, nil); status != 409 {
		t.Fatalf("DELETE stealth-active worktree status = %d, want 409", status)
	}
	close(h.provider.release)
	h.client.wait(stealthSubmit.ID, daemonruntime.TaskDone)
	h.client.ok("DELETE", "/workspace/worktrees/"+wtStealth.ID, nil, nil)

	// 2. Active queued/pending task pushed past both default List limit (20) and internal max limit (201) must still block DELETE (409).
	var wtPaged daemonruntime.ManagedWorktree
	if status := h.client.request("POST", "/workspace/worktrees", map[string]string{
		"workspace_dir": repo,
		"title":         "Paginated Active Check",
	}, &wtPaged); status != 201 {
		t.Fatalf("POST /workspace/worktrees (paged) = %d, want 201", status)
	}

	pagedTopic, err := h.rt.store.CreateNamedTopic("Older Active Worktree Topic")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.rt.currentWorkspaceStore().Set(buildConsoleConversationKey(pagedTopic.ID), workspace.Attachment{
		WorkspaceDir: wtPaged.WorktreeDir,
	}); err != nil {
		t.Fatal(err)
	}

	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	pagedTaskID := "paged_wt_task_0"
	if err := h.rt.store.Upsert(daemonruntime.TaskInfo{
		ID:        pagedTaskID,
		TopicID:   pagedTopic.ID,
		Status:    daemonruntime.TaskPending,
		Task:      "waiting on approval in managed worktree",
		CreatedAt: baseTime,
	}); err != nil {
		t.Fatal(err)
	}

	otherDir := t.TempDir()
	noiseTopic, err := h.rt.store.CreateNamedTopic("Noise Topic")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.rt.currentWorkspaceStore().Set(buildConsoleConversationKey(noiseTopic.ID), workspace.Attachment{
		WorkspaceDir: otherDir,
	}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 215; i++ {
		if err := h.rt.store.Upsert(daemonruntime.TaskInfo{
			ID:        fmt.Sprintf("noise_task_%03d", i),
			TopicID:   noiseTopic.ID,
			Status:    daemonruntime.TaskPending,
			Task:      "unrelated pending task",
			CreatedAt: baseTime.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Confirm paginated List(Status=pending, AllTopics=true) does NOT reach pagedTaskID.
	firstPage := h.rt.store.List(daemonruntime.TaskListOptions{Status: daemonruntime.TaskPending, AllTopics: true})
	if len(firstPage) != 20 {
		t.Fatalf("default List len = %d, want 20", len(firstPage))
	}
	for _, item := range h.rt.store.List(daemonruntime.TaskListOptions{Status: daemonruntime.TaskPending, AllTopics: true, Limit: 500}) {
		if item.ID == pagedTaskID {
			t.Fatalf("pagedTaskID %s should be past List internal cap", pagedTaskID)
		}
	}

	if status := h.client.request("DELETE", "/workspace/worktrees/"+wtPaged.ID, nil, nil); status != 409 {
		t.Fatalf("DELETE paginated-active worktree status = %d, want 409", status)
	}

	// Mark the older task done -> clean worktree now removes cleanly without force.
	finishedAt := time.Now().UTC()
	if err := h.rt.store.Update(pagedTaskID, func(info *daemonruntime.TaskInfo) {
		info.Status = daemonruntime.TaskDone
		info.FinishedAt = &finishedAt
	}); err != nil {
		t.Fatal(err)
	}
	h.client.ok("DELETE", "/workspace/worktrees/"+wtPaged.ID, nil, nil)
}

func TestManagedWorktreesUntrustedCreateInheritAndTrustHTTP(t *testing.T) {
	h := newSoloHarness(t)
	repo := initConsoleTestGitRepo(t, "")

	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n.env.local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".worktreeinclude"), []byte(".env\n.env.local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", ".gitignore", ".worktreeinclude"},
		{"commit", "-qm", "add worktreeinclude"},
	} {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("REPO_ENV=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".env.local"), []byte("REPO_LOCAL=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Unknown ID returns 404 NotFound.
	if status := h.client.request("POST", "/workspace/worktrees/does-not-exist/trust", nil, nil); status != 404 {
		t.Fatalf("POST /workspace/worktrees/does-not-exist/trust = %d, want 404", status)
	}

	// Create untrusted worktree via HTTP: skips .worktreeinclude and emits warning.
	var created daemonruntime.ManagedWorktree
	if status := h.client.request("POST", "/workspace/worktrees", map[string]any{
		"workspace_dir":    repo,
		"title":            "Untrusted HTTP",
		"untrusted":        true,
		"untrusted_source": "github:pr/101",
	}, &created); status != 201 {
		t.Fatalf("POST /workspace/worktrees (untrusted) = %d, want 201", status)
	}
	if !created.Untrusted || created.UntrustedSource != "github:pr/101" {
		t.Fatalf("created = %+v, want Untrusted=true UntrustedSource=github:pr/101", created)
	}
	if !strings.Contains(strings.Join(created.Warnings, "\n"), "untrusted") {
		t.Fatalf("expected untrusted warning on create, got %v", created.Warnings)
	}
	if _, err := os.Lstat(filepath.Join(created.WorktreeDir, ".env")); !os.IsNotExist(err) {
		t.Fatalf("expected .env skipped while untrusted, got err=%v", err)
	}

	// Child worktree created from untrusted branch inherits untrusted state over HTTP.
	var inherited daemonruntime.ManagedWorktree
	if status := h.client.request("POST", "/workspace/worktrees", map[string]any{
		"workspace_dir": repo,
		"base_ref":      created.Branch,
		"title":         "Inherited HTTP",
	}, &inherited); status != 201 {
		t.Fatalf("POST /workspace/worktrees (inherited) = %d, want 201", status)
	}
	if !inherited.Untrusted || inherited.UntrustedSource != "github:pr/101" {
		t.Fatalf("inherited = %+v, want Untrusted=true UntrustedSource=github:pr/101", inherited)
	}

	// GET /workspace/worktrees exposes untrusted fields and warning on both ManagedWorktree and Inspection.
	var listResp struct {
		Worktrees []daemonruntime.ManagedWorktree `json:"worktrees"`
	}
	h.client.ok("GET", "/workspace/worktrees", nil, &listResp)
	var listed *daemonruntime.ManagedWorktree
	for i := range listResp.Worktrees {
		if listResp.Worktrees[i].ID == created.ID {
			listed = &listResp.Worktrees[i]
			break
		}
	}
	if listed == nil || !listed.Untrusted || listed.UntrustedSource != "github:pr/101" || listed.Inspection == nil {
		t.Fatalf("listed entry = %+v", listed)
	}
	if !listed.Inspection.Untrusted || listed.Inspection.UntrustedSource != "github:pr/101" {
		t.Fatalf("listed inspection = %+v", listed.Inspection)
	}
	if !strings.Contains(strings.Join(listed.Inspection.Warnings, "\n"), "untrusted") {
		t.Fatalf("expected untrusted warning on listed inspection, got %v", listed.Inspection.Warnings)
	}

	// Pre-create .env in the worktree to confirm POST .../trust never overwrites existing files.
	if err := os.WriteFile(filepath.Join(created.WorktreeDir, ".env"), []byte("KEEP_MINE=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var trusted daemonruntime.ManagedWorktree
	if status := h.client.request("POST", "/workspace/worktrees/"+created.ID+"/trust", nil, &trusted); status != 200 {
		t.Fatalf("POST /workspace/worktrees/%s/trust = %d, want 200", created.ID, status)
	}
	if trusted.Untrusted || trusted.UntrustedSource != "" {
		t.Fatalf("trusted = %+v, want Untrusted=false UntrustedSource=\"\"", trusted)
	}
	if data, err := os.ReadFile(filepath.Join(created.WorktreeDir, ".env")); err != nil || string(data) != "KEEP_MINE=1\n" {
		t.Fatalf(".env after trust = %q, %v; want preserved existing file", string(data), err)
	}
	if data, err := os.ReadFile(filepath.Join(created.WorktreeDir, ".env.local")); err != nil || string(data) != "REPO_LOCAL=1\n" {
		t.Fatalf(".env.local after trust = %q, %v; want materialized missing file", string(data), err)
	}

	// Repeated POST .../trust is idempotent (200).
	var trustedAgain daemonruntime.ManagedWorktree
	if status := h.client.request("POST", "/workspace/worktrees/"+created.ID+"/trust", nil, &trustedAgain); status != 200 {
		t.Fatalf("repeat POST /workspace/worktrees/%s/trust = %d, want 200", created.ID, status)
	}
	if trustedAgain.Untrusted || trustedAgain.UntrustedSource != "" {
		t.Fatalf("trustedAgain = %+v", trustedAgain)
	}
}
