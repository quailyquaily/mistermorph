package consolecmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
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

	// Start two parallel threads with Worktree="new" against the same git repo:
	// first passes explicit WorkspaceDir, second inherits Solo's attached/default workspace.
	first, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
		Title:        "Alpha Feature",
		Task:         "thread-work write alpha",
		WorkspaceDir: repo,
		Worktree:     ownertools.WorktreeNew,
	})
	if err != nil {
		t.Fatalf("first startSoloThread: %v", err)
	}
	second, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
		Title:    "Beta Feature",
		Task:     "thread-work write beta",
		Worktree: ownertools.WorktreeNew,
	})
	if err != nil {
		t.Fatalf("second startSoloThread: %v", err)
	}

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

	// Distinct file edits in each worktree do not collide with each other or with primary repo.
	if err := os.WriteFile(filepath.Join(first.WorktreeDir, "shared.txt"), []byte("alpha-version"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(second.WorktreeDir, "shared.txt"), []byte("beta-version"), 0o644); err != nil {
		t.Fatal(err)
	}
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
