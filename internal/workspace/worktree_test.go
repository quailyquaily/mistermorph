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

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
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

func TestWorktreeIncludeCOWEntryBudgetAndFactoredAccounting(t *testing.T) {
	// 1. Direct unit test of factored includeCopyBudget & measureCopyCostBounded.
	budget := newIncludeCopyBudget(64, 5)
	if cb, ce := budget.candidateCost(1024, 3, true); cb != 0 || ce != 3 {
		t.Fatalf("COW candidateCost = (%d, %d), want (0, 3)", cb, ce)
	}
	if cb, ce := budget.candidateCost(1024, 3, false); cb != 1024 || ce != 3 {
		t.Fatalf("plain candidateCost = (%d, %d), want (1024, 3)", cb, ce)
	}
	if !budget.fits(0, 3) {
		t.Fatal("expected (0, 3) to fit in (64, 5)")
	}
	budget.charge(0, 3)
	if budget.fits(0, 3) {
		t.Fatal("expected second (0, 3) to exceed 5-entry budget")
	}
	if !budget.fits(64, 2) {
		t.Fatal("expected (64, 2) to fit remaining (64, 2) after 0-byte COW charge")
	}

	sampleTree := t.TempDir()
	for _, rel := range []string{"a.txt", "sub/b.txt", "sub/c.txt", "sub/deep/d.txt"} {
		mustWriteFile(t, filepath.Join(sampleTree, filepath.FromSlash(rel)), "1234", 0o644)
	}
	treeInfo, err := os.Lstat(sampleTree)
	if err != nil {
		t.Fatal(err)
	}
	// sampleTree has: root dir (1) + a.txt (1) + sub (1) + b.txt (1) + c.txt (1) + deep (1) + d.txt (1) = 7 entries, 16 bytes.
	if b, e, err := measureCopyCost(sampleTree, treeInfo); err != nil || b != 16 || e != 7 {
		t.Fatalf("measureCopyCost = (%d, %d, %v), want (16, 7, nil)", b, e, err)
	}
	if _, eBounded, err := measureCopyCostBounded(sampleTree, treeInfo, 3); err != nil || eBounded < 3 || eBounded >= 7 {
		t.Fatalf("measureCopyCostBounded(max=3) entries = %d, err=%v; want short-circuit in [3, 6]", eBounded, err)
	}

	// 2. End-to-end CreateWorktree with simulated COW cloner (runs identically whether or not host FS supports FICLONE/clonefile).
	repo := initTestGitRepo(t)
	mustWriteFile(t, filepath.Join(repo, ".gitignore"), strings.Join([]string{
		"01_big_cow.bin",
		"02_fit_dir/",
		"03_over_cow_dir/",
		"04_last_slot.env",
		"05_sixth_entry.env",
	}, "\n")+"\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, ".worktreeinclude"), strings.Join([]string{
		"01_big_cow.bin",
		"02_fit_dir/",
		"03_over_cow_dir/",
		"04_last_slot.env",
		"05_sixth_entry.env",
	}, "\n")+"\n", 0o644)
	mustGit(t, repo, "add", ".gitignore", ".worktreeinclude")
	mustGit(t, repo, "commit", "-qm", "cow entry budget fixtures")

	// 01_big_cow.bin exceeds CopyBudgetBytes (256 > 32), proving COW charges 0 bytes (1 entry -> total 1).
	mustWriteFile(t, filepath.Join(repo, "01_big_cow.bin"), strings.Repeat("C", 256), 0o640)
	// 02_fit_dir/ has dir + 2 files = 3 entries (total 1 + 3 = 4 <= 5).
	mustWriteFile(t, filepath.Join(repo, "02_fit_dir", "f1.txt"), strings.Repeat("D", 128), 0o640)
	mustWriteFile(t, filepath.Join(repo, "02_fit_dir", "f2.txt"), strings.Repeat("E", 128), 0o640)
	// 03_over_cow_dir/ has dir + 2 files = 3 entries (4 + 3 = 7 > 5 -> must be skipped!).
	mustWriteFile(t, filepath.Join(repo, "03_over_cow_dir", "o1.txt"), "over1", 0o640)
	mustWriteFile(t, filepath.Join(repo, "03_over_cow_dir", "o2.txt"), "over2", 0o640)
	// 04_last_slot.env has 1 entry (4 + 1 = 5 <= 5 -> must fit!).
	mustWriteFile(t, filepath.Join(repo, "04_last_slot.env"), "LAST=1\n", 0o600)
	// 05_sixth_entry.env has 1 entry (5 + 1 = 6 > 5 -> must be skipped!).
	mustWriteFile(t, filepath.Join(repo, "05_sixth_entry.env"), "SIXTH=1\n", 0o600)

	cowCalls := 0
	store, _ := newTestWorkspaceStore(t)
	wt, err := store.CreateWorktree(context.Background(), CreateWorktreeOptions{
		SourceDir:       repo,
		CopyBudgetBytes: 32,
		CopyMaxEntries:  5,
		cowCloneFunc: func(src, dst string, mode os.FileMode) error {
			cowCalls++
			return copyRegularFile(src, dst, mode)
		},
	})
	if err != nil {
		t.Fatalf("CreateWorktree with COW entry budget: %v", err)
	}
	if cowCalls != 4 {
		t.Fatalf("cowCloneFunc calls = %d, want 4 (over-budget patterns must not stage COW clones)", cowCalls)
	}
	for _, materialized := range []string{
		"01_big_cow.bin",
		filepath.Join("02_fit_dir", "f1.txt"),
		filepath.Join("02_fit_dir", "f2.txt"),
		"04_last_slot.env",
	} {
		if _, err := os.Stat(filepath.Join(wt.WorktreeDir, materialized)); err != nil {
			t.Fatalf("expected %s to be materialized via COW: %v", materialized, err)
		}
	}
	for _, skipped := range []string{"03_over_cow_dir", "05_sixth_entry.env"} {
		if _, err := os.Lstat(filepath.Join(wt.WorktreeDir, skipped)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be skipped by COW entry budget, got err=%v", skipped, err)
		}
	}
	joinedWarns := strings.Join(wt.Warnings, "\n")
	for _, wantWarn := range []string{"03_over_cow_dir", "05_sixth_entry.env"} {
		if !strings.Contains(joinedWarns, wantWarn) {
			t.Fatalf("warnings missing %q:\n%s", wantWarn, joinedWarns)
		}
	}
}

func TestCreateWorktreeRollbackOnFailingHookAndExistingBranchSafety(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell hook test")
	}
	repo := initTestGitRepo(t)
	store, stateDir := newTestWorkspaceStore(t)
	ctx := context.Background()

	// Pre-existing morph/* branch must NOT be deleted when CreateWorktree rejects duplicate branch name.
	mustGit(t, repo, "branch", "morph/keep_existing")
	if _, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir:    repo,
		BranchSuffix: "keep_existing",
	}); err == nil {
		t.Fatal("expected duplicate BranchSuffix to fail")
	}
	if out := mustGit(t, repo, "branch", "--list", "morph/keep_existing"); !strings.Contains(out, "morph/keep_existing") {
		t.Fatalf("pre-existing branch morph/keep_existing was wrongly deleted: %q", out)
	}

	// Install a post-checkout hook that fails after git worktree add creates the branch and directory.
	hookPath := filepath.Join(repo, ".git", "hooks", "post-checkout")
	mustWriteFile(t, hookPath, "#!/bin/sh\nexit 1\n", 0o755)

	if _, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: repo,
		Title:     "Hook Failure Rollback",
	}); err == nil {
		t.Fatal("expected CreateWorktree to fail when post-checkout hook exits 1")
	}

	// Partial worktree directory, git worktree registration, newly created morph/* branch, DB row, and recent uses must all be rolled back.
	worktreesRoot := filepath.Join(stateDir, "worktrees")
	if entries, err := os.ReadDir(worktreesRoot); err == nil && len(entries) != 0 {
		t.Fatalf("expected no leftover worktree dirs under %s, found %d", worktreesRoot, len(entries))
	}
	wtList := mustGit(t, repo, "worktree", "list", "--porcelain")
	if strings.Count(wtList, "worktree ") != 1 {
		t.Fatalf("expected only primary worktree registered after rollback, got:\n%s", wtList)
	}
	if leakedBranch := mustGit(t, repo, "branch", "--list", "morph/hook-failure-rollback-*"); leakedBranch != "" {
		t.Fatalf("leaked branch after failed git worktree add: %q", leakedBranch)
	}
	if listed, err := store.ListWorktrees(); err != nil || len(listed) != 0 {
		t.Fatalf("ListWorktrees after failed create = %+v, %v", listed, err)
	}
	if uses, err := store.RecentUses(10); err != nil || len(uses) != 0 {
		t.Fatalf("RecentUses after failed create = %+v, %v", uses, err)
	}
}

func TestRemoveWorktreeTrackedAndIgnoredTopLevelSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires non-windows")
	}
	repo := initTestGitRepo(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "survivor.txt")
	mustWriteFile(t, outsideFile, "intact-outside", 0o644)

	mustWriteFile(t, filepath.Join(repo, ".gitignore"), "ignored_top_link\n", 0o644)
	if err := os.Symlink("README.md", filepath.Join(repo, "tracked_readme_link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(repo, "tracked_ext_link")); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repo, "add", ".gitignore", "tracked_readme_link", "tracked_ext_link")
	mustGit(t, repo, "commit", "-qm", "commit tracked top-level symlinks")

	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()

	// 1. Clean worktree with git-tracked top-level symlinks AND an ignored untracked top-level symlink removes cleanly without Force.
	wtClean, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Clean Symlink Remove"})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(wtClean.WorktreeDir, "ignored_top_link")); err != nil {
		t.Fatal(err)
	}
	insp, err := store.InspectWorktree(ctx, wtClean.ID)
	if err != nil || len(insp.Blockers) != 0 || insp.DirtyCount != 0 {
		t.Fatalf("clean symlink worktree inspection = %+v, %v", insp, err)
	}
	if err := store.RemoveWorktree(ctx, wtClean.ID, RemoveWorktreeOptions{Force: false}); err != nil {
		t.Fatalf("non-force RemoveWorktree on clean worktree with tracked top-level symlinks failed: %v", err)
	}
	if _, err := os.Lstat(wtClean.WorktreeDir); !os.IsNotExist(err) {
		t.Fatalf("wtClean still exists: %v", err)
	}
	if got, err := os.ReadFile(outsideFile); err != nil || string(got) != "intact-outside" {
		t.Fatalf("outside symlink target harmed: %q, %v", string(got), err)
	}

	// 2. Failed non-force removal (e.g. unpushed commit) must NOT destroy tracked symlinks.
	wtBlocked, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Blocked Symlink Keep"})
	if err != nil {
		t.Fatalf("CreateWorktree(blocked): %v", err)
	}
	mustWriteFile(t, filepath.Join(wtBlocked.WorktreeDir, "note.txt"), "committed\n", 0o644)
	mustGit(t, wtBlocked.WorktreeDir, "add", "note.txt")
	mustGit(t, wtBlocked.WorktreeDir, "commit", "-qm", "local commit")

	if err := store.RemoveWorktree(ctx, wtBlocked.ID, RemoveWorktreeOptions{Force: false}); err == nil {
		t.Fatal("expected unpushed worktree removal to be blocked")
	}
	for _, name := range []string{"tracked_readme_link", "tracked_ext_link"} {
		info, lerr := os.Lstat(filepath.Join(wtBlocked.WorktreeDir, name))
		if lerr != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("tracked symlink %s missing or altered after blocked RemoveWorktree: %v, %v", name, info, lerr)
		}
	}
	if status := mustGit(t, wtBlocked.WorktreeDir, "status", "--porcelain=v1"); status != "" {
		t.Fatalf("expected clean git status after blocked RemoveWorktree, got %q", status)
	}
}

func TestInspectAndRemoveWorktreeGitUnknownBlocker(t *testing.T) {
	repo := initTestGitRepo(t)
	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()

	wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Broken Git Metadata"})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	// Corrupt the worktree's .git file so git status / rev-list inside wt.WorktreeDir fail.
	mustWriteFile(t, filepath.Join(wt.WorktreeDir, ".git"), "gitdir: "+filepath.Join(t.TempDir(), "nonexistent-gitdir")+"\n", 0o644)

	insp, err := store.InspectWorktree(ctx, wt.ID)
	if err != nil {
		t.Fatalf("InspectWorktree: %v", err)
	}
	hasUnknown := false
	for _, b := range insp.Blockers {
		if b == BlockerGitUnknown {
			hasUnknown = true
		}
	}
	if !hasUnknown || len(insp.Warnings) == 0 {
		t.Fatalf("expected %s blocker with warnings, got %+v", BlockerGitUnknown, insp)
	}

	var bErr *WorktreeBlockerError
	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{Force: false}); !errors.As(err, &bErr) || bErr.Code != BlockerGitUnknown {
		t.Fatalf("non-force RemoveWorktree = %v, want %s", err, BlockerGitUnknown)
	}
	if _, err := os.Stat(wt.WorktreeDir); err != nil {
		t.Fatalf("worktree dir should survive fail-closed %s refusal: %v", BlockerGitUnknown, err)
	}

	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{Force: true}); err != nil {
		t.Fatalf("force RemoveWorktree after %s: %v", BlockerGitUnknown, err)
	}
	if _, err := os.Lstat(wt.WorktreeDir); !os.IsNotExist(err) {
		t.Fatalf("worktree dir still exists after force remove: %v", err)
	}
	if _, ok, err := store.GetWorktree(wt.ID); err != nil || ok {
		t.Fatalf("DB row still exists after force remove: ok=%v err=%v", ok, err)
	}
}

func TestCreateWorktreeRejectsEscapingRelSubdirSymlinkAndResolvesAtBaseRef(t *testing.T) {
	repo := initTestGitRepo(t)
	store, stateDir := newTestWorkspaceStore(t)
	ctx := context.Background()

	// 1. BaseRef "@" must resolve drift against repo_root, never the new worktree's own HEAD.
	wtAt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: repo,
		BaseRef:   "@",
		Title:     "At Base Ref",
	})
	if err != nil {
		t.Fatalf("CreateWorktree(BaseRef=@): %v", err)
	}
	mustWriteFile(t, filepath.Join(wtAt.WorktreeDir, "local.txt"), "unpushed\n", 0o644)
	mustGit(t, wtAt.WorktreeDir, "add", "local.txt")
	mustGit(t, wtAt.WorktreeDir, "commit", "-qm", "worktree commit on @ base")

	insp, err := store.InspectWorktree(ctx, wtAt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if insp.UnpushedCount != 1 {
		t.Fatalf("BaseRef=@ UnpushedCount = %d, want 1 (inspection=%+v)", insp.UnpushedCount, insp)
	}
	var bErr *WorktreeBlockerError
	if err := store.RemoveWorktree(ctx, wtAt.ID, RemoveWorktreeOptions{Force: false}); !errors.As(err, &bErr) || bErr.Code != BlockerUnpushedCommits {
		t.Fatalf("RemoveWorktree(BaseRef=@) = %v, want %s", err, BlockerUnpushedCommits)
	}
	if err := store.RemoveWorktree(ctx, wtAt.ID, RemoveWorktreeOptions{Force: true}); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS == "windows" {
		return
	}

	// 2. relSubdir replaced by an escaping symlink on BaseRef must be rejected without MkdirAll outside worktree.
	defaultBranch := mustGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	realSubdir := filepath.Join(repo, "packages", "web")
	mustWriteFile(t, filepath.Join(realSubdir, "index.js"), "console.log(1);\n", 0o644)
	mustGit(t, repo, "add", "packages/web/index.js")
	mustGit(t, repo, "commit", "-qm", "add packages/web")

	outsideDir := t.TempDir()
	mustGit(t, repo, "checkout", "-qb", "symlink-subdir-ref")
	mustGit(t, repo, "rm", "-rf", "-q", "packages")
	if err := os.Symlink(outsideDir, filepath.Join(repo, "packages")); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repo, "add", "packages")
	mustGit(t, repo, "commit", "-qm", "replace packages with escaping symlink")
	mustGit(t, repo, "checkout", "-q", defaultBranch)

	if _, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: realSubdir,
		BaseRef:   "symlink-subdir-ref",
		Title:     "Escaping Subdir",
	}); err == nil {
		t.Fatal("expected CreateWorktree to reject BaseRef that replaces relSubdir ancestor with escaping symlink")
	}
	if _, err := os.Lstat(filepath.Join(outsideDir, "web")); !os.IsNotExist(err) {
		t.Fatalf("MkdirAll followed escaping symlink into outsideDir/web: err=%v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(stateDir, "worktrees")); err == nil && len(entries) != 0 {
		t.Fatalf("expected rolled-back worktrees dir to be empty, found %d entries", len(entries))
	}
	if listed, err := store.ListWorktrees(); err != nil || len(listed) != 0 {
		t.Fatalf("expected 0 recorded worktrees after subdir rollback, got %+v, %v", listed, err)
	}
}

func TestIsManagedWorktreeDirRejectsSymlinkEscapes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires non-windows")
	}
	repo := initTestGitRepo(t)
	store, stateDir := newTestWorkspaceStore(t)
	wt, err := store.CreateWorktree(context.Background(), CreateWorktreeOptions{
		SourceDir: repo,
		Title:     "Exemption Boundary",
	})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}

	skillsDir := filepath.Join(stateDir, "skills")
	unrecordedWT := filepath.Join(stateDir, "worktrees", "unrecorded-escape")
	outsideDir := t.TempDir()
	inTreeSub := filepath.Join(wt.WorktreeDir, "real_sub")
	for _, d := range []string{skillsDir, unrecordedWT, inTreeSub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	escapeSkills := filepath.Join(wt.WorktreeDir, "escape_skills")
	escapeState := filepath.Join(wt.WorktreeDir, "escape_state")
	escapeUnrecorded := filepath.Join(wt.WorktreeDir, "escape_unrecorded")
	escapeOutside := filepath.Join(wt.WorktreeDir, "escape_outside")
	inTreeLink := filepath.Join(wt.WorktreeDir, "in_tree_link")
	backlinkFromState := filepath.Join(skillsDir, "backlink_wt")

	for link, target := range map[string]string{
		escapeSkills:      skillsDir,
		escapeState:       stateDir,
		escapeUnrecorded:  unrecordedWT,
		escapeOutside:     outsideDir,
		inTreeLink:        inTreeSub,
		backlinkFromState: wt.WorktreeDir,
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}

	for _, denied := range []string{escapeSkills, escapeState, escapeUnrecorded, escapeOutside, backlinkFromState} {
		if store.IsManagedWorktreeDir(denied) {
			t.Fatalf("IsManagedWorktreeDir(%s) = true, want false for symlink escape", denied)
		}
	}
	for _, allowed := range []string{wt.WorktreeDir, inTreeSub, inTreeLink} {
		if !store.IsManagedWorktreeDir(allowed) {
			t.Fatalf("IsManagedWorktreeDir(%s) = false, want true", allowed)
		}
	}
}

// The dirty check must not depend on the repository's display config: with
// status.showUntrackedFiles=no a plain `git status` hides untracked files, and `git worktree
// remove` would delete them.
func TestRemoveWorktreeBlocksUntrackedFilesHiddenByStatusConfig(t *testing.T) {
	for _, scope := range []string{"local", "worktree", "global"} {
		t.Run(scope, func(t *testing.T) {
			repo := initTestGitRepo(t)
			store, _ := newTestWorkspaceStore(t)
			ctx := context.Background()

			wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Hidden Untracked"})
			if err != nil {
				t.Fatalf("CreateWorktree: %v", err)
			}
			switch scope {
			case "local":
				mustGit(t, repo, "config", "status.showUntrackedFiles", "no")
			case "worktree":
				mustGit(t, repo, "config", "extensions.worktreeConfig", "true")
				mustGit(t, wt.WorktreeDir, "config", "--worktree", "status.showUntrackedFiles", "no")
			case "global":
				mustGit(t, repo, "config", "--global", "status.showUntrackedFiles", "no")
			}
			newFile := filepath.Join(wt.WorktreeDir, "pkg", "new.go")
			mustWriteFile(t, newFile, "package pkg\n", 0o644)
			if plain := mustGit(t, wt.WorktreeDir, "status", "--porcelain=v1"); plain != "" {
				t.Fatalf("precondition: plain status should hide the untracked file, got %q", plain)
			}

			insp, err := store.InspectWorktree(ctx, wt.ID)
			if err != nil {
				t.Fatalf("InspectWorktree: %v", err)
			}
			if insp.DirtyCount != 1 || !containsString(insp.Blockers, BlockerDirty) {
				t.Fatalf("inspection = %+v, want one dirty file and the dirty blocker", insp)
			}
			if len(insp.DirtyFiles) != 1 || !strings.Contains(insp.DirtyFiles[0], "pkg/new.go") {
				t.Fatalf("DirtyFiles = %v, want the untracked file itself", insp.DirtyFiles)
			}

			err = store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{})
			var blocker *WorktreeBlockerError
			if !errors.As(err, &blocker) || !containsString(blocker.Blockers, BlockerDirty) {
				t.Fatalf("RemoveWorktree = %v, want dirty blocker", err)
			}
			if data, rerr := os.ReadFile(newFile); rerr != nil || string(data) != "package pkg\n" {
				t.Fatalf("untracked file did not survive blocked removal: %q, %v", string(data), rerr)
			}
			if _, found, gerr := store.GetWorktree(wt.ID); gerr != nil || !found {
				t.Fatalf("managed row lost after blocked removal: found=%v err=%v", found, gerr)
			}
			if !strings.Contains(mustGit(t, repo, "worktree", "list", "--porcelain"), filepath.Base(wt.WorktreeDir)) {
				t.Fatal("git registration lost after blocked removal")
			}
		})
	}
}

// .worktreeinclude restores source directory modes, including read-only ones. A plain (non-Force)
// removal of such a clean worktree must finish: directory, git registration, branch and row all
// gone, and the source checkout untouched.
func TestRemoveWorktreeNonForceHandlesReadOnlyIncludedDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permission test requires non-windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("read-only directories do not stop root")
	}
	repo := initTestGitRepo(t)
	mustWriteFile(t, filepath.Join(repo, ".gitignore"), "ro_cache/\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, ".worktreeinclude"), "ro_cache/\n", 0o644)
	mustGit(t, repo, "add", ".gitignore", ".worktreeinclude")
	mustGit(t, repo, "commit", "-qm", "include a read-only cache")
	mustWriteFile(t, filepath.Join(repo, "ro_cache", "sub", "data.bin"), "payload", 0o444)
	roDirs := []string{filepath.Join(repo, "ro_cache", "sub"), filepath.Join(repo, "ro_cache")}
	for _, dir := range roDirs {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for i := len(roDirs) - 1; i >= 0; i-- {
			_ = os.Chmod(roDirs[i], 0o755)
		}
	})

	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()
	wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Read Only Cache"})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	t.Cleanup(func() { makeTreeWritable(wt.WorktreeDir) })
	copied := filepath.Join(wt.WorktreeDir, "ro_cache", "sub")
	if info, serr := os.Stat(copied); serr != nil || info.Mode().Perm() != 0o555 {
		t.Fatalf("precondition: included dir should keep mode 0555, got %v, %v", info, serr)
	}

	insp, err := store.InspectWorktree(ctx, wt.ID)
	if err != nil || len(insp.Blockers) != 0 {
		t.Fatalf("clean read-only worktree inspection = %+v, %v", insp, err)
	}
	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{}); err != nil {
		t.Fatalf("non-force RemoveWorktree with read-only included dirs: %v", err)
	}
	if _, lerr := os.Lstat(wt.WorktreeDir); !os.IsNotExist(lerr) {
		t.Fatalf("worktree dir still present after removal: %v", lerr)
	}
	if _, found, gerr := store.GetWorktree(wt.ID); gerr != nil || found {
		t.Fatalf("managed row still present: found=%v err=%v", found, gerr)
	}
	if list := mustGit(t, repo, "worktree", "list", "--porcelain"); strings.Contains(list, filepath.Base(wt.WorktreeDir)) {
		t.Fatalf("git registration still present:\n%s", list)
	}
	if branches := mustGit(t, repo, "branch", "--list", wt.Branch); branches != "" {
		t.Fatalf("merged worktree branch still present: %q", branches)
	}
	if data, rerr := os.ReadFile(filepath.Join(repo, "ro_cache", "sub", "data.bin")); rerr != nil || string(data) != "payload" {
		t.Fatalf("source cache harmed: %q, %v", string(data), rerr)
	}
	if info, serr := os.Stat(filepath.Join(repo, "ro_cache")); serr != nil || info.Mode().Perm() != 0o555 {
		t.Fatalf("source cache mode changed: %v, %v", info, serr)
	}
}

// When git itself refuses a non-Force removal after the inspection passed, nothing may change:
// the directory, its read-only modes, the git registration and the row all stay. The refusal is
// staged with a `git` on PATH that fails `worktree remove` and passes everything else through.
func TestRemoveWorktreeRefusedByGitKeepsTreeModesAndRow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permission test requires non-windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("read-only directories do not stop root")
	}
	repo := initTestGitRepo(t)
	mustWriteFile(t, filepath.Join(repo, ".gitignore"), "ro/\n", 0o644)
	mustGit(t, repo, "add", ".gitignore")
	mustGit(t, repo, "commit", "-qm", "ignore ro")

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	mustWriteFile(t, filepath.Join(binDir, "git"), "#!/bin/sh\n"+
		"case \" $* \" in\n"+
		"  *\" worktree remove \"*) echo 'fatal: staged refusal' >&2; exit 128 ;;\n"+
		"esac\n"+
		"exec '"+realGit+"' \"$@\"\n", 0o755)

	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()
	wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Refused Remove"})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	roDir := filepath.Join(wt.WorktreeDir, "ro")
	mustWriteFile(t, filepath.Join(roDir, "inner", "keep.txt"), "keep", 0o644)
	for _, dir := range []string{filepath.Join(roDir, "inner"), roDir} {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { makeTreeWritable(wt.WorktreeDir) })

	insp, err := store.InspectWorktree(ctx, wt.ID)
	if err != nil || len(insp.Blockers) != 0 {
		t.Fatalf("inspection = %+v, %v, want no blockers", insp, err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	err = store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{})
	if err == nil || !strings.Contains(err.Error(), "staged refusal") {
		t.Fatalf("RemoveWorktree = %v, want the staged git refusal", err)
	}
	var blocker *WorktreeBlockerError
	if errors.As(err, &blocker) {
		t.Fatalf("RemoveWorktree = %v, want a plain git failure after a clean inspection", err)
	}
	for _, dir := range []string{roDir, filepath.Join(roDir, "inner")} {
		if info, serr := os.Stat(dir); serr != nil || info.Mode().Perm() != 0o555 {
			t.Fatalf("mode of %s changed by the refused removal: %v, %v", dir, info, serr)
		}
	}
	if err := os.Chmod(roDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(roDir, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if data, rerr := os.ReadFile(filepath.Join(roDir, "inner", "keep.txt")); rerr != nil || string(data) != "keep" {
		t.Fatalf("ignored file harmed by the refused removal: %q, %v", string(data), rerr)
	}
	if _, found, gerr := store.GetWorktree(wt.ID); gerr != nil || !found {
		t.Fatalf("managed row lost: found=%v err=%v", found, gerr)
	}
	if !strings.Contains(mustGit(t, repo, "worktree", "list", "--porcelain"), filepath.Base(wt.WorktreeDir)) {
		t.Fatal("git registration lost after the refused removal")
	}
	if status := mustGit(t, wt.WorktreeDir, "status", "--porcelain=v1", "--untracked-files=all"); status != "" {
		t.Fatalf("worktree changed by the refused removal: %q", status)
	}
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// `git worktree remove` does not roll back: when it fails after dropping the registration, the
// row must not outlive it. The failure is staged with a `git` on PATH that drops the registration
// and the worktree's .git file, leaves the other files, and exits as git does (255).
func TestRemoveWorktreeFinishesRemovalGitAbandonedPartWay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell wrapper test requires non-windows")
	}
	repo := initTestGitRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	mustWriteFile(t, filepath.Join(binDir, "git"), "#!/bin/sh\n"+
		"case \" $* \" in\n"+
		"  *\" worktree remove \"*)\n"+
		"    for last in \"$@\"; do :; done\n"+
		"    admin=$('"+realGit+"' -C \"$last\" rev-parse --absolute-git-dir) || exit 99\n"+
		"    rm -rf \"$admin\" \"$last/.git\"\n"+
		"    echo \"error: failed to delete '$last': Permission denied\" >&2; exit 255 ;;\n"+
		"esac\n"+
		"exec '"+realGit+"' \"$@\"\n", 0o755)

	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()
	wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "Abandoned Remove"})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := store.RemoveWorktree(ctx, wt.ID, RemoveWorktreeOptions{}); err != nil {
		t.Fatalf("RemoveWorktree after git abandoned the removal: %v", err)
	}
	if _, lerr := os.Lstat(wt.WorktreeDir); !os.IsNotExist(lerr) {
		t.Fatalf("worktree dir still present: %v", lerr)
	}
	if _, found, gerr := store.GetWorktree(wt.ID); gerr != nil || found {
		t.Fatalf("managed row still present: found=%v err=%v", found, gerr)
	}
	if list := mustGit(t, repo, "worktree", "list", "--porcelain"); strings.Contains(list, filepath.Base(wt.WorktreeDir)) {
		t.Fatalf("git registration still present:\n%s", list)
	}
	if branches := mustGit(t, repo, "branch", "--list", wt.Branch); branches != "" {
		t.Fatalf("merged worktree branch still present: %q", branches)
	}
	if _, serr := os.Stat(filepath.Join(repo, "README.md")); serr != nil {
		t.Fatalf("primary checkout harmed: %v", serr)
	}
}

// A worktree made from another managed worktree records the repository's main checkout, not the
// source worktree, so it can still be inspected and removed after the source is gone.
func TestCreateWorktreeFromManagedWorktreeRecordsMainRepo(t *testing.T) {
	repo := initTestGitRepo(t)
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, filepath.Join(repo, ".gitignore"), ".env\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, ".worktreeinclude"), ".env\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, "packages", "web", "index.ts"), "export {};\n", 0o644)
	mustGit(t, repo, "add", ".")
	mustGit(t, repo, "commit", "-qm", "add packages/web and includes")
	mustWriteFile(t, filepath.Join(repo, ".env"), "FROM=main\n", 0o600)

	store, _ := newTestWorkspaceStore(t)
	ctx := context.Background()
	a, err := store.CreateWorktree(ctx, CreateWorktreeOptions{SourceDir: repo, Title: "First"})
	if err != nil {
		t.Fatalf("CreateWorktree A: %v", err)
	}
	if a.RepoRoot != repoReal || a.BaseRef != "HEAD" {
		t.Fatalf("A RepoRoot=%q BaseRef=%q, want %q and HEAD", a.RepoRoot, a.BaseRef, repoReal)
	}
	// A moves ahead of the main checkout and has its own ignored file.
	mustWriteFile(t, filepath.Join(a.WorktreeDir, "a.txt"), "from a\n", 0o644)
	mustGit(t, a.WorktreeDir, "add", "a.txt")
	mustGit(t, a.WorktreeDir, "commit", "-qm", "work in a")
	aHead := mustGit(t, a.WorktreeDir, "rev-parse", "HEAD")
	mustWriteFile(t, filepath.Join(a.WorktreeDir, ".env"), "FROM=a\n", 0o600)

	b, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: filepath.Join(a.WorktreeDir, "packages", "web"),
		Title:     "Second",
	})
	if err != nil {
		t.Fatalf("CreateWorktree B: %v", err)
	}
	if b.RepoRoot != repoReal {
		t.Fatalf("B RepoRoot = %q, want the main checkout %q, not the source worktree", b.RepoRoot, repoReal)
	}
	if b.BaseSHA != aHead || b.BaseRef != a.Branch {
		t.Fatalf("B BaseSHA=%q BaseRef=%q, want the source worktree's HEAD %q on its branch %q", b.BaseSHA, b.BaseRef, aHead, a.Branch)
	}
	if got := mustGit(t, b.WorktreeDir, "rev-parse", "HEAD"); got != aHead {
		t.Fatalf("B HEAD = %q, want the source worktree's HEAD %q", got, aHead)
	}
	if b.WorkspaceDir != filepath.Join(b.WorktreeDir, "packages", "web") {
		t.Fatalf("B WorkspaceDir = %q, want the source's subdir offset", b.WorkspaceDir)
	}
	if data, rerr := os.ReadFile(filepath.Join(b.WorktreeDir, ".env")); rerr != nil || string(data) != "FROM=a\n" {
		t.Fatalf("B .env = %q, %v, want the source worktree's copy", string(data), rerr)
	}
	if strings.HasPrefix(b.ID, a.ID) {
		t.Fatalf("B id %q is named after the source worktree %q, want the repository", b.ID, a.ID)
	}
	got, found, err := store.GetWorktree(b.ID)
	if err != nil || !found || got.RepoRoot != repoReal || got.BaseRef != a.Branch {
		t.Fatalf("persisted B = %+v, %v, %v", got, found, err)
	}

	// B is clean and holds nothing A's branch lacks: it can go without Force while A lives...
	insp, err := store.InspectWorktree(ctx, b.ID)
	if err != nil || len(insp.Blockers) != 0 {
		t.Fatalf("B inspection with A alive = %+v, %v", insp, err)
	}

	// ...and after A is removed (its unmerged branch is deleted by the forced removal).
	if err := store.RemoveWorktree(ctx, a.ID, RemoveWorktreeOptions{Force: true}); err != nil {
		t.Fatalf("force RemoveWorktree A: %v", err)
	}
	if _, lerr := os.Lstat(a.WorktreeDir); !os.IsNotExist(lerr) {
		t.Fatalf("A dir still present: %v", lerr)
	}
	insp, err = store.InspectWorktree(ctx, b.ID)
	if err != nil {
		t.Fatalf("InspectWorktree B after A removed: %v", err)
	}
	if containsString(insp.Blockers, BlockerGitUnknown) || len(insp.Blockers) != 0 {
		t.Fatalf("B inspection after A removed = %+v, want no blockers", insp)
	}
	if err := store.RemoveWorktree(ctx, b.ID, RemoveWorktreeOptions{}); err != nil {
		t.Fatalf("RemoveWorktree B after A removed: %v", err)
	}
	if _, lerr := os.Lstat(b.WorktreeDir); !os.IsNotExist(lerr) {
		t.Fatalf("B dir still present: %v", lerr)
	}
	if _, found, gerr := store.GetWorktree(b.ID); gerr != nil || found {
		t.Fatalf("B row still present: found=%v err=%v", found, gerr)
	}
	if list := mustGit(t, repo, "worktree", "list", "--porcelain"); strings.Contains(list, filepath.Base(b.WorktreeDir)) {
		t.Fatalf("B registration still present:\n%s", list)
	}
	if _, serr := os.Stat(filepath.Join(repo, ".git")); serr != nil {
		t.Fatalf("primary checkout harmed: %v", serr)
	}
}

// Symlinks inside a directory copied by .worktreeinclude: links that stay inside the copied
// directory are recreated as links; links that leave it, or cannot be resolved, are left out with
// a warning and never followed.
func TestWorktreeIncludeDirectorySymlinkContract(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires non-windows")
	}
	repo := initTestGitRepo(t)
	outsideDir := t.TempDir()
	mustWriteFile(t, filepath.Join(outsideDir, "secret.txt"), "outside-secret", 0o600)
	mustWriteFile(t, filepath.Join(repo, ".gitignore"), "deps/\nother/\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, ".worktreeinclude"), "deps/\n", 0o644)
	mustGit(t, repo, "add", ".gitignore", ".worktreeinclude")
	mustGit(t, repo, "commit", "-qm", "include deps")
	mustWriteFile(t, filepath.Join(repo, "deps", "pkg", "tool.sh"), "#!/bin/sh\n", 0o755)
	mustWriteFile(t, filepath.Join(repo, "other", "sibling.txt"), "sibling", 0o644)

	links := []struct {
		name, target string
		kept         bool
	}{
		{"deps/.bin/tool", "../pkg/tool.sh", true},          // file inside the tree
		{"deps/pkg-link", "pkg", true},                      // directory inside the tree
		{"deps/chain", ".bin/tool", true},                   // link to a link, ending inside
		{"deps/abs-inside", "", false},                      // absolute, even though inside (set below)
		{"deps/abs-outside", outsideDir, false},             // absolute, outside
		{"deps/rel-sibling", "../other/sibling.txt", false}, // relative, leaves the tree
		{"deps/dangling", "pkg/missing.txt", false},         // stays inside as written, resolves nowhere
		{"deps/loop-a", "loop-b", false},                    // loop
		{"deps/loop-b", "loop-a", false},
		{"deps/via-outside", "abs-outside/secret.txt", false}, // inside as written, outside once resolved
	}
	for i := range links {
		if links[i].name == "deps/abs-inside" {
			links[i].target = filepath.Join(repo, "deps", "pkg", "tool.sh")
		}
		link := filepath.Join(repo, filepath.FromSlash(links[i].name))
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(links[i].target, link); err != nil {
			t.Fatal(err)
		}
	}

	store, _ := newTestWorkspaceStore(t)
	wt, err := store.CreateWorktree(context.Background(), CreateWorktreeOptions{SourceDir: repo})
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	warnings := strings.Join(wt.Warnings, "\n")
	for _, l := range links {
		t.Run(l.name, func(t *testing.T) {
			copied := filepath.Join(wt.WorktreeDir, filepath.FromSlash(l.name))
			info, lerr := os.Lstat(copied)
			if !l.kept {
				if !os.IsNotExist(lerr) {
					t.Fatalf("%s was materialised (%v), want it left out", l.name, info)
				}
				if !strings.Contains(warnings, "skipped symlink "+l.name+" ") {
					t.Fatalf("no warning for %s in:\n%s", l.name, warnings)
				}
				return
			}
			if lerr != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("%s not recreated as a symlink: %v, %v", l.name, info, lerr)
			}
			if got, _ := os.Readlink(copied); got != l.target {
				t.Fatalf("%s target = %q, want %q unchanged", l.name, got, l.target)
			}
			resolved, rerr := filepath.EvalSymlinks(copied)
			wtReal, _ := filepath.EvalSymlinks(wt.WorktreeDir)
			if rerr != nil || !strings.HasPrefix(resolved, filepath.Join(wtReal, "deps")+string(os.PathSeparator)) {
				t.Fatalf("%s resolves to %q (%v), want inside the copied directory", l.name, resolved, rerr)
			}
			if strings.Contains(warnings, "symlink "+l.name+" ") {
				t.Fatalf("unexpected warning for kept link %s:\n%s", l.name, warnings)
			}
		})
	}
	// Nothing from outside the copied directory came along.
	_ = filepath.WalkDir(wt.WorktreeDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && (d.Name() == "secret.txt" || d.Name() == "sibling.txt") {
			t.Errorf("file from outside the copied directory was materialised: %s", p)
		}
		return nil
	})
}

func TestWorktreeLegacyMigrationDefaultsTrusted(t *testing.T) {
	repo := initTestGitRepo(t)
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(stateDir, "agent.db")
	all := agentdb.Migrations()
	raw, err := sqlitedb.OpenWithOptions(context.Background(), dbPath, all[:len(all)-1], sqlitedb.Options{Durable: true})
	if err != nil {
		t.Fatalf("open legacy schema: %v", err)
	}
	wtDir := filepath.Join(stateDir, "worktrees", "repo-legacy99")
	if _, err := raw.Exec(`INSERT INTO managed_worktrees (
		id, repo_root, worktree_dir, branch, base_ref, base_sha, origin_scope, rel_subdir, created_at, last_used_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"repo-legacy99", repo, wtDir, "morph/legacy-99", "HEAD", "deadbeef", "console:_solo", "", "2026-12-30T00:00:00Z", "2026-12-30T00:00:00Z",
	); err != nil {
		_ = raw.Close()
		t.Fatalf("insert legacy row: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	store := NewStore(filepath.Join(stateDir, "workspace_attachments.json"))
	list, err := store.ListWorktrees()
	if err != nil {
		t.Fatalf("ListWorktrees after migration: %v", err)
	}
	if len(list) != 1 || list[0].Untrusted || list[0].UntrustedSource != "" {
		t.Fatalf("migrated row = %+v, want Untrusted=false UntrustedSource=\"\"", list)
	}
}

func TestUntrustedWorktreeGateInheritanceAndTrust(t *testing.T) {
	repo := initTestGitRepo(t)
	mustWriteFile(t, filepath.Join(repo, ".gitignore"), ".env\n.env.extra\ncache/\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, ".worktreeinclude"), ".env\n.env.extra\ncache/\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, "sub", "app.go"), "package sub\n", 0o644)
	mustGit(t, repo, "add", ".gitignore", ".worktreeinclude", "sub/app.go")
	mustGit(t, repo, "commit", "-qm", "add worktreeinclude and sub")

	mustWriteFile(t, filepath.Join(repo, ".env"), "SECRET=from-repo\n", 0o600)
	mustWriteFile(t, filepath.Join(repo, ".env.extra"), "EXTRA=from-repo\n", 0o600)
	mustWriteFile(t, filepath.Join(repo, "cache", "existing.txt"), "repo-existing\n", 0o644)
	mustWriteFile(t, filepath.Join(repo, "cache", "missing.txt"), "repo-missing\n", 0o644)

	store, stateDir := newTestWorkspaceStore(t)
	ctx := context.Background()

	// 1. Create untrusted worktree: skips .worktreeinclude, persists, emits warning on create & inspect.
	wt, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir:       repo,
		Title:           "Untrusted PR",
		Untrusted:       true,
		UntrustedSource: "github:pr/42",
	})
	if err != nil {
		t.Fatalf("CreateWorktree untrusted: %v", err)
	}
	if !wt.Untrusted || wt.UntrustedSource != "github:pr/42" {
		t.Fatalf("created wt = %+v, want Untrusted=true UntrustedSource=github:pr/42", wt)
	}
	if !strings.Contains(strings.Join(wt.Warnings, "\n"), "untrusted") {
		t.Fatalf("expected untrusted skip warning on create, got %v", wt.Warnings)
	}
	for _, rel := range []string{".env", ".env.extra", "cache"} {
		if _, lerr := os.Lstat(filepath.Join(wt.WorktreeDir, rel)); !os.IsNotExist(lerr) {
			t.Fatalf("expected %s not materialized while untrusted, got err=%v", rel, lerr)
		}
	}

	// Verify persistence across a fresh Store instance.
	reloaded := NewStore(filepath.Join(stateDir, "workspace_attachments.json"))
	persisted, found, err := reloaded.GetWorktree(wt.ID)
	if err != nil || !found || !persisted.Untrusted || persisted.UntrustedSource != "github:pr/42" {
		t.Fatalf("reloaded GetWorktree = %+v, found=%v, err=%v", persisted, found, err)
	}
	insp, err := reloaded.InspectWorktree(ctx, wt.ID)
	if err != nil {
		t.Fatalf("InspectWorktree untrusted: %v", err)
	}
	if !insp.Untrusted || insp.UntrustedSource != "github:pr/42" {
		t.Fatalf("InspectWorktree = %+v, want Untrusted=true UntrustedSource=github:pr/42", insp)
	}
	if !strings.Contains(strings.Join(insp.Warnings, "\n"), "untrusted") {
		t.Fatalf("expected untrusted warning on InspectWorktree, got %v", insp.Warnings)
	}

	// 2. Sibling created from trusted main checkout (even at same commit SHA) stays trusted.
	trustedSibling, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: repo,
		Title:     "Trusted Sibling",
	})
	if err != nil {
		t.Fatalf("CreateWorktree trusted sibling: %v", err)
	}
	if trustedSibling.Untrusted || trustedSibling.UntrustedSource != "" {
		t.Fatalf("trustedSibling unexpectedly inherited untrusted: %+v", trustedSibling)
	}
	if data, rerr := os.ReadFile(filepath.Join(trustedSibling.WorktreeDir, ".env")); rerr != nil || string(data) != "SECRET=from-repo\n" {
		t.Fatalf("trustedSibling .env = %q, %v", string(data), rerr)
	}

	// 3. Child created with SourceDir inside untrusted worktree inherits Untrusted and source.
	mustWriteFile(t, filepath.Join(wt.WorktreeDir, ".env"), "LOCAL_UNTRUSTED=keep\n", 0o600)
	childByDir, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: filepath.Join(wt.WorktreeDir, "sub"),
		Title:     "Child By Dir",
	})
	if err != nil {
		t.Fatalf("CreateWorktree childByDir: %v", err)
	}
	if !childByDir.Untrusted || childByDir.UntrustedSource != "github:pr/42" {
		t.Fatalf("childByDir = %+v, want inherited Untrusted=true UntrustedSource=github:pr/42", childByDir)
	}
	if _, lerr := os.Lstat(filepath.Join(childByDir.WorktreeDir, ".env")); !os.IsNotExist(lerr) {
		t.Fatalf("childByDir materialized .env while untrusted: %v", lerr)
	}

	// 4. Child created from trusted SourceDir but BaseRef resolving to untrusted worktree branch inherits Untrusted.
	childByBranch, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: repo,
		BaseRef:   wt.Branch,
		Title:     "Child By Branch",
	})
	if err != nil {
		t.Fatalf("CreateWorktree childByBranch: %v", err)
	}
	if !childByBranch.Untrusted || childByBranch.UntrustedSource != "github:pr/42" {
		t.Fatalf("childByBranch = %+v, want inherited Untrusted=true UntrustedSource=github:pr/42", childByBranch)
	}
	if _, lerr := os.Lstat(filepath.Join(childByBranch.WorktreeDir, ".env")); !os.IsNotExist(lerr) {
		t.Fatalf("childByBranch materialized .env while untrusted: %v", lerr)
	}

	// Also verify fallback source format when parent has empty UntrustedSource.
	sourcelessParent, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: repo,
		Untrusted: true,
		Title:     "Sourceless Parent",
	})
	if err != nil {
		t.Fatalf("CreateWorktree sourcelessParent: %v", err)
	}
	childFromSourceless, err := store.CreateWorktree(ctx, CreateWorktreeOptions{
		SourceDir: repo,
		BaseRef:   "refs/heads/" + sourcelessParent.Branch,
		Title:     "Child From Sourceless",
	})
	if err != nil {
		t.Fatalf("CreateWorktree childFromSourceless: %v", err)
	}
	if !childFromSourceless.Untrusted || childFromSourceless.UntrustedSource != "worktree:"+sourcelessParent.ID {
		t.Fatalf("childFromSourceless = %+v, want Untrusted=true UntrustedSource=worktree:%s", childFromSourceless, sourcelessParent.ID)
	}

	// 5. TrustWorktree unknown ID returns *WorktreeBlockerError with BlockerNotManaged & NotFound.
	if _, err := store.TrustWorktree(ctx, "nonexistent-wt"); err == nil {
		t.Fatal("expected error trusting nonexistent worktree")
	} else {
		var blocker *WorktreeBlockerError
		if !errors.As(err, &blocker) || blocker.Code != BlockerNotManaged || !blocker.NotFound {
			t.Fatalf("TrustWorktree nonexistent err = %#v, want BlockerNotManaged NotFound=true", err)
		}
	}

	// 6. TrustWorktree clears untrusted state, materializes missing .worktreeinclude entries without
	// overwriting existing files or directories, and is idempotent.
	mustWriteFile(t, filepath.Join(wt.WorktreeDir, "cache", "existing.txt"), "wt-existing-keep\n", 0o644)
	trusted, err := store.TrustWorktree(ctx, wt.ID)
	if err != nil {
		t.Fatalf("TrustWorktree: %v", err)
	}
	if trusted.Untrusted || trusted.UntrustedSource != "" {
		t.Fatalf("TrustWorktree returned %+v, want Untrusted=false UntrustedSource=\"\"", trusted)
	}
	if strings.Contains(strings.Join(trusted.Warnings, "\n"), "while worktree is untrusted") {
		t.Fatalf("unexpected untrusted warning after trust: %v", trusted.Warnings)
	}

	// Existing files were NOT overwritten; missing files WERE materialized.
	if data, rerr := os.ReadFile(filepath.Join(wt.WorktreeDir, ".env")); rerr != nil || string(data) != "LOCAL_UNTRUSTED=keep\n" {
		t.Fatalf(".env after trust = %q, %v; want preserved existing file", string(data), rerr)
	}
	if data, rerr := os.ReadFile(filepath.Join(wt.WorktreeDir, ".env.extra")); rerr != nil || string(data) != "EXTRA=from-repo\n" {
		t.Fatalf(".env.extra after trust = %q, %v; want materialized missing file", string(data), rerr)
	}
	if data, rerr := os.ReadFile(filepath.Join(wt.WorktreeDir, "cache", "existing.txt")); rerr != nil || string(data) != "wt-existing-keep\n" {
		t.Fatalf("cache/existing.txt after trust = %q, %v; want preserved existing file in dir", string(data), rerr)
	}
	if data, rerr := os.ReadFile(filepath.Join(wt.WorktreeDir, "cache", "missing.txt")); rerr != nil || string(data) != "repo-missing\n" {
		t.Fatalf("cache/missing.txt after trust = %q, %v; want materialized missing file in dir", string(data), rerr)
	}

	// DB state and InspectWorktree reflect trusted status.
	afterGet, found, err := reloaded.GetWorktree(wt.ID)
	if err != nil || !found || afterGet.Untrusted || afterGet.UntrustedSource != "" {
		t.Fatalf("GetWorktree after trust = %+v, found=%v, err=%v", afterGet, found, err)
	}
	afterInsp, err := reloaded.InspectWorktree(ctx, wt.ID)
	if err != nil || afterInsp.Untrusted || afterInsp.UntrustedSource != "" {
		t.Fatalf("InspectWorktree after trust = %+v, %v", afterInsp, err)
	}
	if strings.Contains(strings.Join(afterInsp.Warnings, "\n"), "while worktree is untrusted") {
		t.Fatalf("unexpected untrusted warning on InspectWorktree after trust: %v", afterInsp.Warnings)
	}

	// Second TrustWorktree call is idempotent and does not re-materialize updated repo files.
	mustWriteFile(t, filepath.Join(repo, ".env.extra"), "EXTRA=changed-later\n", 0o600)
	if err := os.Remove(filepath.Join(wt.WorktreeDir, ".env.extra")); err != nil {
		t.Fatal(err)
	}
	trustedAgain, err := store.TrustWorktree(ctx, wt.WorktreeDir)
	if err != nil {
		t.Fatalf("idempotent TrustWorktree: %v", err)
	}
	if trustedAgain.Untrusted || trustedAgain.UntrustedSource != "" {
		t.Fatalf("idempotent TrustWorktree = %+v", trustedAgain)
	}
	if _, lerr := os.Lstat(filepath.Join(wt.WorktreeDir, ".env.extra")); !os.IsNotExist(lerr) {
		t.Fatalf("idempotent TrustWorktree re-materialized .env.extra on already-trusted worktree")
	}
}
