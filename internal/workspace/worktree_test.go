package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	mustGit(t, repo, "init", "-q")
	mustGit(t, repo, "config", "user.email", "morph-test@example.com")
	mustGit(t, repo, "config", "user.name", "Morph Test")
	mustGit(t, repo, "config", "commit.gpgsign", "false")
	mustWriteFile(t, filepath.Join(repo, "README.md"), "# Test Repo\n", 0o644)
	mustGit(t, repo, "add", "README.md")
	mustGit(t, repo, "commit", "-qm", "initial commit")
	return repo
}

func newTestWorkspaceStore(t *testing.T) (*Store, string) {
	t.Helper()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return NewStore(filepath.Join(stateDir, "workspace_attachments.json")), stateDir
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = sanitizedGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func mustWriteFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func TestCreateWorktreeSubdirOffsetPersistenceAndLookup(t *testing.T) {
	repo := initTestGitRepo(t)
	subdir := filepath.Join(repo, "packages", "web")
	mustWriteFile(t, filepath.Join(subdir, "index.ts"), "export const ok = true;\n", 0o644)
	mustGit(t, repo, "add", "packages/web/index.ts")
	mustGit(t, repo, "commit", "-qm", "add packages/web")

	store, stateDir := newTestWorkspaceStore(t)
	ctx := context.Background()

	wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir:   subdir,
		OriginScope: "console:_solo",
		Title:       "Refactor Web UI!",
	})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	wantRootPrefix := filepath.Join(stateDir, "worktrees") + string(os.PathSeparator)
	if !strings.HasPrefix(wt.WorktreeDir, wantRootPrefix) {
		t.Fatalf("WorktreeDir = %q, want under %q", wt.WorktreeDir, wantRootPrefix)
	}
	if wt.RelSubdir != filepath.Join("packages", "web") {
		t.Fatalf("RelSubdir = %q, want %q", wt.RelSubdir, filepath.Join("packages", "web"))
	}
	wantWS := filepath.Join(wt.WorktreeDir, "packages", "web")
	if wt.WorkspaceDir != wantWS {
		t.Fatalf("WorkspaceDir = %q, want %q", wt.WorkspaceDir, wantWS)
	}
	if !strings.HasPrefix(wt.Branch, "morph/refactor-web-ui-") {
		t.Fatalf("Branch = %q, want morph/refactor-web-ui-<shortid>", wt.Branch)
	}
	if wt.BaseRef != "HEAD" || len(wt.BaseSHA) < 7 {
		t.Fatalf("BaseRef=%q BaseSHA=%q", wt.BaseRef, wt.BaseSHA)
	}
	if data, err := os.ReadFile(filepath.Join(wt.WorkspaceDir, "index.ts")); err != nil || !strings.Contains(string(data), "ok = true") {
		t.Fatalf("checked out subdir file = %q, %v", string(data), err)
	}

	// Lookup works by ID, WorktreeDir, WorkspaceDir (with relSubdir), and basename.
	for _, key := range []string{wt.ID, wt.WorktreeDir, wt.WorkspaceDir, filepath.Base(wt.WorktreeDir)} {
		got, ok, err := store.GetWorktree(key)
		if err != nil || !ok || got.ID != wt.ID || got.WorkspaceDir != wantWS {
			t.Fatalf("GetWorktree(%q) = %+v, %v, %v", key, got, ok, err)
		}
	}

	if err := store.SetWorktreeOriginScope(wt.ID, "console:topic_42"); err != nil {
		t.Fatalf("SetWorktreeOriginScope: %v", err)
	}
	listed, err := store.ListWorktrees()
	if err != nil || len(listed) != 1 || listed[0].OriginScope != "console:topic_42" {
		t.Fatalf("ListWorktrees = %+v, %v", listed, err)
	}

	// RecordUse was called for WorkspaceDir.
	uses, err := store.RecentUses(10)
	if err != nil || len(uses) == 0 || uses[0].WorkspaceDir != wt.WorkspaceDir {
		t.Fatalf("RecentUses = %+v, %v", uses, err)
	}

	// IsManagedWorktreeDir allows the recorded root and subdirs inside it, never stateDir or worktrees root.
	if !store.IsManagedWorktreeDir(wt.WorktreeDir) || !store.IsManagedWorktreeDir(wt.WorkspaceDir) {
		t.Fatalf("IsManagedWorktreeDir returned false for managed paths")
	}
	if store.IsManagedWorktreeDir(stateDir) ||
		store.IsManagedWorktreeDir(filepath.Join(stateDir, "worktrees")) ||
		store.IsManagedWorktreeDir(filepath.Join(stateDir, "worktrees", "unrecorded-1234")) {
		t.Fatalf("IsManagedWorktreeDir matched non-recorded state dir path")
	}
}

func TestCreateWorktreeBranchSuffixValidation(t *testing.T) {
	repo := initTestGitRepo(t)
	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()

	for _, bad := range []string{
		"UPPER",
		"trailing-",
		"trailing_",
		"-leading",
		"a..b",
		"has/slash",
		"has space",
		strings.Repeat("a", 65),
	} {
		if _, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, BranchSuffix: bad}); err == nil {
			t.Fatalf("expected invalid BranchSuffix %q to fail", bad)
		}
	}

	wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir:    repo,
		BranchSuffix: "feat_375-alpha",
	})
	if err != nil {
		t.Fatalf("valid BranchSuffix failed: %v", err)
	}
	if wt.Branch != "morph/feat_375-alpha" {
		t.Fatalf("Branch = %q, want morph/feat_375-alpha", wt.Branch)
	}
}

func TestWorktreeIncludeMaterializationAndSafety(t *testing.T) {
	repo := initTestGitRepo(t)
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	mustWriteFile(t, outsideFile, "outside-secret", 0o600)

	mustWriteFile(t, filepath.Join(repo, ".gitignore"), strings.Join([]string{
		".env",
		".env.*",
		"cache_dir/",
		"linked_secret",
	}, "\n")+"\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, "tracked.txt"), "tracked-v1\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, ".worktreeinclude"), strings.Join([]string{
		"# Copy local ignored assets",
		"",
		".env",
		".env.*",
		"cache_dir/",
		"tracked.txt",
		"linked_secret",
		"../escape_secret",
		"/etc/passwd",
	}, "\n")+"\n", 0o644)
	mustGit(t, repo, "add", ".gitignore", "tracked.txt", ".worktreeinclude")
	mustGit(t, repo, "commit", "-qm", "add gitignore and worktreeinclude")

	// Create gitignored files and directories in primary checkout.
	mustWriteFile(t, filepath.Join(repo, ".env"), "API_KEY=local\n", 0o640)
	mustWriteFile(t, filepath.Join(repo, ".env.dev"), "MODE=dev\n", 0o600)
	mustWriteFile(t, filepath.Join(repo, ".env.test"), "MODE=test\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, "cache_dir", "sub", "data.bin"), "binary-payload", 0o750)
	if runtime.GOOS != "windows" {
		// Top-level symlink (must be skipped).
		if err := os.Symlink(outsideFile, filepath.Join(repo, "linked_secret")); err != nil {
			t.Fatal(err)
		}
		// Internal symlink staying within cache_dir (must be copied as symlink).
		if err := os.Symlink(filepath.Join("sub", "data.bin"), filepath.Join(repo, "cache_dir", "current.bin")); err != nil {
			t.Fatal(err)
		}
		// Internal symlink escaping cache_dir (must be skipped with warning).
		if err := os.Symlink(outsideFile, filepath.Join(repo, "cache_dir", "escape.bin")); err != nil {
			t.Fatal(err)
		}
	}
	// Modify tracked.txt locally in primary checkout so we can verify .worktreeinclude did NOT overwrite git checkout with dirty non-ignored file.
	mustWriteFile(t, filepath.Join(repo, "tracked.txt"), "dirty-primary-tracked\n", 0o644)

	store, _ := newTestWorkspaceStore(t)
	wt, err := store.CreateWorktree(context.Background(), CreateWorktreeOptions{SourceDir: repo})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	// Verify ignored files & modes were materialized.
	envBytes, err := os.ReadFile(filepath.Join(wt.WorktreeDir, ".env"))
	if err != nil || string(envBytes) != "API_KEY=local\n" {
		t.Fatalf(".env = %q, %v", string(envBytes), err)
	}
	if runtime.GOOS != "windows" {
		envInfo, err := os.Lstat(filepath.Join(wt.WorktreeDir, ".env"))
		if err != nil || envInfo.Mode().Perm() != 0o640 {
			t.Fatalf(".env perm = %o, want 0640 (%v)", envInfo.Mode().Perm(), err)
		}
		binInfo, err := os.Lstat(filepath.Join(wt.WorktreeDir, "cache_dir", "sub", "data.bin"))
		if err != nil || binInfo.Mode().Perm() != 0o750 {
			t.Fatalf("data.bin perm = %o, want 0750 (%v)", binInfo.Mode().Perm(), err)
		}
	}
	for _, name := range []string{".env.dev", ".env.test"} {
		if _, err := os.Stat(filepath.Join(wt.WorktreeDir, name)); err != nil {
			t.Fatalf("wildcard match %s not materialized: %v", name, err)
		}
	}

	// Tracked file was NOT overwritten from primary checkout's dirty copy (stays committed v1).
	trackedBytes, err := os.ReadFile(filepath.Join(wt.WorktreeDir, "tracked.txt"))
	if err != nil || string(trackedBytes) != "tracked-v1\n" {
		t.Fatalf("tracked.txt = %q, want tracked-v1", string(trackedBytes))
	}

	if runtime.GOOS != "windows" {
		// Top-level symlink skipped.
		if _, err := os.Lstat(filepath.Join(wt.WorktreeDir, "linked_secret")); !os.IsNotExist(err) {
			t.Fatalf("top-level symlink linked_secret should have been skipped, got err=%v", err)
		}
		// Internal in-tree symlink preserved as symlink.
		linkInfo, err := os.Lstat(filepath.Join(wt.WorktreeDir, "cache_dir", "current.bin"))
		if err != nil || linkInfo.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("internal symlink current.bin not preserved: %v, %v", linkInfo, err)
		}
		// Internal escaping symlink skipped.
		if _, err := os.Lstat(filepath.Join(wt.WorktreeDir, "cache_dir", "escape.bin")); !os.IsNotExist(err) {
			t.Fatalf("escaping internal symlink should have been skipped, got err=%v", err)
		}
	}

	joinedWarnings := strings.Join(wt.Warnings, "\n")
	for _, expectedSub := range []string{"../escape_secret", "/etc/passwd", "tracked.txt"} {
		if !strings.Contains(joinedWarnings, expectedSub) {
			t.Fatalf("warnings missing %q:\n%s", expectedSub, joinedWarnings)
		}
	}
	if runtime.GOOS != "windows" && !strings.Contains(joinedWarnings, "linked_secret") {
		t.Fatalf("warnings missing symlink warning:\n%s", joinedWarnings)
	}
}

func TestWorktreeIncludeCopyBudgetSkipsOversizedPattern(t *testing.T) {
	repo := initTestGitRepo(t)
	mustWriteFile(t, filepath.Join(repo, ".gitignore"), "small.cache\nhuge.cache\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, ".worktreeinclude"), "small.cache\nhuge.cache\n", 0o644)
	mustGit(t, repo, "add", ".gitignore", ".worktreeinclude")
	mustGit(t, repo, "commit", "-qm", "add budget fixtures")

	mustWriteFile(t, filepath.Join(repo, "small.cache"), "12345", 0o600)
	mustWriteFile(t, filepath.Join(repo, "huge.cache"), strings.Repeat("X", 256), 0o600)

	store, _ := newTestWorkspaceStore(t)
	wt, err := store.CreateWorktree(context.Background(), CreateWorktreeOptions{
		SourceDir:       repo,
		CopyBudgetBytes: 32,
		disableCOW:      true,
	})
	if err != nil {
		t.Fatalf("CreateWorktree should succeed even when a pattern exceeds copy budget: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wt.WorktreeDir, "small.cache")); err != nil {
		t.Fatalf("small.cache should have been copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wt.WorktreeDir, "huge.cache")); !os.IsNotExist(err) {
		t.Fatalf("huge.cache should have been skipped by budget, stat err = %v", err)
	}
	if !strings.Contains(strings.Join(wt.Warnings, "\n"), "huge.cache") {
		t.Fatalf("expected budget warning for huge.cache, got: %v", wt.Warnings)
	}
}

func TestCOWProbeAndCloneHelpers(t *testing.T) {
	worktreesRoot := filepath.Join(t.TempDir(), "worktrees")
	supported := probeCOW(worktreesRoot)
	// A second call hits the per-device probe cache cleanly.
	if again := probeCOW(worktreesRoot); again != supported {
		t.Fatalf("cached probeCOW = %v, first = %v", again, supported)
	}
	// Verify no leftover .cow-probe-* directory remains.
	entries, err := os.ReadDir(worktreesRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".cow-probe-") {
			t.Fatalf("leftover probe dir: %s", e.Name())
		}
	}

	src := filepath.Join(worktreesRoot, "src.txt")
	dst := filepath.Join(worktreesRoot, "dst.txt")
	mustWriteFile(t, src, "cow-or-fallback-payload", 0o640)
	srcInfo, err := os.Lstat(src)
	if err != nil {
		t.Fatal(err)
	}

	cand := includeCandidate{rel: "dst.txt", src: src, dst: dst, info: srcInfo}
	if supported && canTryCOW(worktreesRoot, src) {
		if _, err := stageAndCommitEntry(cand, true); err != nil {
			t.Fatalf("COW stageAndCommitEntry on supported fs failed: %v", err)
		}
	} else {
		if err := cloneRegularFileCOW(src, filepath.Join(worktreesRoot, "direct-cow"), 0o640); err == nil {
			// Some filesystems could allow clone despite probe; remove if so.
			_ = os.Remove(filepath.Join(worktreesRoot, "direct-cow"))
		}
		if _, err := stageAndCommitEntry(cand, false); err != nil {
			t.Fatalf("fallback stageAndCommitEntry failed: %v", err)
		}
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "cow-or-fallback-payload" {
		t.Fatalf("materialized dst = %q, %v", string(got), err)
	}
}

func TestInspectAndRemoveWorktreeBlockersAndCleanup(t *testing.T) {
	repo := initTestGitRepo(t)
	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()

	// 1. Primary checkout refusal (even with Force).
	for _, force := range []bool{false, true} {
		err := store.RemoveWorktree(ctx, repo, RemoveWorktreeOptions{Force: force})
		var bErr *WorktreeBlockerError
		if !errors.As(err, &bErr) || bErr.Code != BlockerNotManaged {
			t.Fatalf("RemoveWorktree(primary, force=%v) = %v, want BlockerNotManaged", force, err)
		}
		if _, statErr := os.Stat(filepath.Join(repo, "README.md")); statErr != nil {
			t.Fatalf("primary repo was modified: %v", statErr)
		}
	}

	wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Inspect Check"})
	if err != nil {
		t.Fatal(err)
	}

	// Clean right after creation.
	insp, err := store.InspectWorktree(ctx, wt.ID)
	if err != nil {
		t.Fatalf("InspectWorktree: %v", err)
	}
	if len(insp.Blockers) != 0 || insp.DirtyCount != 0 || insp.UnpushedCount != 0 || insp.BehindBaseCount != 0 || insp.GitLocked {
		t.Fatalf("clean inspection = %+v", insp)
	}

	// 2. Active session blocker (both option-level and store-level).
	store.ActiveWorktreeCheck = func(dir string) bool { return dir == wt.WorktreeDir }
	insp, err = store.InspectWorktree(ctx, wt.ID)
	if err != nil || len(insp.Blockers) != 1 || insp.Blockers[0] != BlockerActiveSession {
		t.Fatalf("active inspection = %+v, %v", insp, err)
	}
	var bErr *WorktreeBlockerError
	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{}); !errors.As(err, &bErr) || bErr.Code != BlockerActiveSession {
		t.Fatalf("expected active_session blocker, got %v", err)
	}
	store.ActiveWorktreeCheck = nil
	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{
		ActiveCheck: func(dir string) bool { return dir == wt.WorktreeDir },
	}); !errors.As(err, &bErr) || bErr.Code != BlockerActiveSession {
		t.Fatalf("expected option active_session blocker, got %v", err)
	}

	// 3. Git locked blocker.
	mustGit(t, repo, "worktree", "lock", wt.WorktreeDir)
	insp, err = store.InspectWorktree(ctx, wt.ID)
	if err != nil || !insp.GitLocked {
		t.Fatalf("locked inspection = %+v, %v", insp, err)
	}
	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{}); !errors.As(err, &bErr) || bErr.Code != BlockerGitLocked {
		t.Fatalf("expected git_locked blocker, got %v", err)
	}
	mustGit(t, repo, "worktree", "unlock", wt.WorktreeDir)

	// 4. Dirty blocker.
	mustWriteFile(t, filepath.Join(wt.WorktreeDir, "untracked.txt"), "dirty\n", 0o644)
	insp, err = store.InspectWorktree(ctx, wt.ID)
	if err != nil || insp.DirtyCount != 1 {
		t.Fatalf("dirty inspection = %+v, %v", insp, err)
	}
	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{}); !errors.As(err, &bErr) || bErr.Code != BlockerDirty {
		t.Fatalf("expected dirty blocker, got %v", err)
	}

	// 5. Unpushed commits + behind base counts.
	mustGit(t, wt.WorktreeDir, "add", "untracked.txt")
	mustGit(t, wt.WorktreeDir, "commit", "-qm", "worktree local commit")
	mustWriteFile(t, filepath.Join(repo, "upstream.txt"), "base moved ahead\n", 0o644)
	mustGit(t, repo, "add", "upstream.txt")
	mustGit(t, repo, "commit", "-qm", "advance primary base")

	insp, err = store.InspectWorktree(ctx, wt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if insp.DirtyCount != 0 || insp.UnpushedCount != 1 || len(insp.UnpushedCommits) != 1 || insp.UnpushedCommits[0] != "worktree local commit" {
		t.Fatalf("unpushed inspection = %+v", insp)
	}
	if insp.BehindBaseCount != 1 || len(insp.BaseSubjects) != 1 || insp.BaseSubjects[0] != "advance primary base" {
		t.Fatalf("behind-base inspection = %+v", insp)
	}
	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{}); !errors.As(err, &bErr) || bErr.Code != BlockerUnpushedCommits {
		t.Fatalf("expected unpushed_commits blocker, got %v", err)
	}

	// 6. Force override removes dirty + unpushed + locked worktree, without following top-level symlinks.
	outsideTargetDir := t.TempDir()
	outsideSurvivor := filepath.Join(outsideTargetDir, "survivor.txt")
	mustWriteFile(t, outsideSurvivor, "must-survive", 0o644)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideTargetDir, filepath.Join(wt.WorktreeDir, "top_symlink")); err != nil {
			t.Fatal(err)
		}
	}
	mustWriteFile(t, filepath.Join(wt.WorktreeDir, "dirty_again.txt"), "dirty\n", 0o644)
	mustGit(t, repo, "worktree", "lock", wt.WorktreeDir)

	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{Force: true}); err != nil {
		t.Fatalf("Force RemoveWorktree: %v", err)
	}
	if _, err := os.Stat(wt.WorktreeDir); !os.IsNotExist(err) {
		t.Fatalf("worktree dir still exists after remove: %v", err)
	}
	if data, err := os.ReadFile(outsideSurvivor); err != nil || string(data) != "must-survive" {
		t.Fatalf("outside symlink target was harmed: %q, %v", string(data), err)
	}
	if _, ok, err := store.GetWorktree(wt.ID); err != nil || ok {
		t.Fatalf("DB row still exists after remove: ok=%v err=%v", ok, err)
	}
	if out := mustGit(t, repo, "branch", "--list", wt.Branch); out != "" {
		t.Fatalf("forced remove should delete morph/* branch, still found %q", out)
	}
}

func TestRemoveWorktreeDeletesMergedBranchAndKeepsPushedUnmergedBranch(t *testing.T) {
	repo := initTestGitRepo(t)
	bareRemote := t.TempDir()
	mustGit(t, bareRemote, "init", "--bare", "-q")
	mustGit(t, repo, "remote", "add", "origin", bareRemote)

	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()

	// Case A: worktree commits are merged into base -> non-force RemoveWorktree succeeds & deletes morph/* branch.
	wtMerged, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Merged Feature"})
	if err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, filepath.Join(wtMerged.WorktreeDir, "feature.txt"), "feature\n", 0o644)
	mustGit(t, wtMerged.WorktreeDir, "add", "feature.txt")
	mustGit(t, wtMerged.WorktreeDir, "commit", "-qm", "feature commit")
	mustGit(t, repo, "merge", "--ff-only", wtMerged.Branch)

	if err := store.RemoveWorktree(ctx, wtMerged.ID, RemoveWorktreeOptions{}); err != nil {
		t.Fatalf("RemoveWorktree(merged): %v", err)
	}
	if out := mustGit(t, repo, "branch", "--list", wtMerged.Branch); out != "" {
		t.Fatalf("merged branch %s should have been deleted, got %q", wtMerged.Branch, out)
	}

	// Case B: worktree commits are pushed to remote (so 0 unpushed commits) but NOT merged into base ->
	// non-force RemoveWorktree succeeds and preserves local morph/* branch.
	wtPushed, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Pushed Unmerged"})
	if err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, filepath.Join(wtPushed.WorktreeDir, "pushed.txt"), "pushed\n", 0o644)
	mustGit(t, wtPushed.WorktreeDir, "add", "pushed.txt")
	mustGit(t, wtPushed.WorktreeDir, "commit", "-qm", "pushed commit")
	mustGit(t, wtPushed.WorktreeDir, "push", "-q", "-u", "origin", wtPushed.Branch)

	if err := store.RemoveWorktree(ctx, wtPushed.ID, RemoveWorktreeOptions{}); err != nil {
		t.Fatalf("RemoveWorktree(pushed): %v", err)
	}
	if out := mustGit(t, repo, "branch", "--list", wtPushed.Branch); !strings.Contains(out, wtPushed.Branch) {
		t.Fatalf("unmerged pushed branch %s should be kept on non-force remove, got %q", wtPushed.Branch, out)
	}
}
