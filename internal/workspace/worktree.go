package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/gitexec"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
)

const (
	defaultGitTimeout      = 60 * time.Second
	worktreesSubdir        = "worktrees"
	worktreeBranchPrefix   = "morph/"
	maxDirtyFilesInspected = 100
	maxCommitsInspected    = 5

	BlockerNotManaged      = "not_managed"
	BlockerGitLocked       = "git_locked"
	BlockerActiveSession   = "active_session"
	BlockerDirty           = "dirty"
	BlockerUnpushedCommits = "unpushed_commits"
	BlockerGitUnknown      = "git_unknown"

	untrustedWorktreeIncludeWarning = ".worktreeinclude: skipped materializing include files while worktree is untrusted"
)

var branchSuffixRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,60}$`)

// ManagedWorktree describes one isolated Git worktree managed under <stateDir>/worktrees/.
type ManagedWorktree struct {
	ID string `json:"id"`
	// RepoRoot is the repository's main working tree (or the bare repository), where git runs for
	// inspection and cleanup. When the worktree was made from another linked worktree, it is that
	// worktree's repository, not the worktree, so it stays valid after the source is removed.
	RepoRoot        string    `json:"repo_root"`
	WorktreeDir     string    `json:"worktree_dir"`
	WorkspaceDir    string    `json:"workspace_dir"`
	RelSubdir       string    `json:"rel_subdir,omitempty"`
	Branch          string    `json:"branch"`
	BaseRef         string    `json:"base_ref"`
	BaseSHA         string    `json:"base_sha"`
	OriginScope     string    `json:"origin_scope,omitempty"`
	Untrusted       bool      `json:"untrusted,omitempty"`
	UntrustedSource string    `json:"untrusted_source,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	LastUsedAt      time.Time `json:"last_used_at"`
	Warnings        []string  `json:"warnings,omitempty"`
}

// CreateWorktreeOptions configures Store.CreateWorktree.
type CreateWorktreeOptions struct {
	SourceDir       string
	BaseRef         string
	BranchSuffix    string
	OriginScope     string
	Title           string
	Untrusted       bool   `json:"untrusted,omitempty"`
	UntrustedSource string `json:"untrusted_source,omitempty"`
	CopyBudgetBytes int64
	CopyMaxEntries  int

	// disableCOW forces the plain-copy path in unit tests even on COW-capable filesystems.
	disableCOW bool
	// cowCloneFunc overrides COW availability and file cloning in unit tests so COW entry/byte
	// budget accounting is testable even on filesystems without reflink/clonefile support.
	cowCloneFunc func(src, dst string, mode os.FileMode) error
}

// WorktreeInspection reports live git cleanliness, unpushed/behind commit state, lock status, and
// fail-closed removal blockers for a managed worktree.
type WorktreeInspection struct {
	ID              string   `json:"id"`
	RepoRoot        string   `json:"repo_root,omitempty"`
	WorktreeDir     string   `json:"worktree_dir"`
	WorkspaceDir    string   `json:"workspace_dir"`
	RelSubdir       string   `json:"rel_subdir,omitempty"`
	Branch          string   `json:"branch"`
	BaseRef         string   `json:"base_ref"`
	BaseSHA         string   `json:"base_sha"`
	OriginScope     string   `json:"origin_scope,omitempty"`
	Untrusted       bool     `json:"untrusted,omitempty"`
	UntrustedSource string   `json:"untrusted_source,omitempty"`
	DirtyFiles      []string `json:"dirty_files"`
	DirtyCount      int      `json:"dirty_count"`
	UnpushedCount   int      `json:"unpushed_count"`
	UnpushedCommits []string `json:"unpushed_commits"`
	BehindBaseCount int      `json:"behind_base_count"`
	BaseSubjects    []string `json:"base_subjects"`
	GitLocked       bool     `json:"git_locked"`
	Blockers        []string `json:"blockers"`
	Warnings        []string `json:"warnings,omitempty"`
}

// RemoveWorktreeOptions configures Store.RemoveWorktree.
type RemoveWorktreeOptions struct {
	Force       bool
	ActiveCheck func(worktreeDir string) bool
}

// WorktreeBlockerError is returned when a fail-closed safety invariant refuses removing or
// operating on a worktree.
type WorktreeBlockerError struct {
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Blockers []string `json:"blockers"`
	NotFound bool     `json:"-"`
}

func (e *WorktreeBlockerError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Message) != "" {
		return e.Message
	}
	return fmt.Sprintf("worktree removal blocked (%s)", e.Code)
}

func (s *Store) worktreesRoot() string {
	if s == nil || strings.TrimSpace(s.stateDir) == "" {
		return ""
	}
	abs, err := filepath.Abs(filepath.Clean(s.stateDir))
	if err != nil {
		abs = filepath.Clean(s.stateDir)
	}
	return filepath.Join(abs, worktreesSubdir)
}

// CreateWorktree provisions a new managed Git worktree under <stateDir>/worktrees/, materializes
// .worktreeinclude entries via COW or bounded copy, persists its metadata in agent.db, and records
// a recent workspace use on the returned WorkspaceDir.
func (s *Store) CreateWorktree(ctx context.Context, opts CreateWorktreeOptions) (ManagedWorktree, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = gitexec.WithPriority(ctx, gitexec.PriorityHigh)
	if s == nil || strings.TrimSpace(s.stateDir) == "" || s.db == nil {
		return ManagedWorktree{}, fmt.Errorf("workspace store is not configured")
	}
	db, err := s.db.Get(ctx)
	if err != nil {
		return ManagedWorktree{}, err
	}

	sourceDir, err := ValidateDir(opts.SourceDir, nil)
	if err != nil {
		return ManagedWorktree{}, err
	}

	topRaw, err := runGit(ctx, sourceDir, defaultGitTimeout, "rev-parse", "--show-toplevel")
	if err != nil {
		return ManagedWorktree{}, fmt.Errorf("source dir %s is not inside a git working tree: %w", sourceDir, err)
	}
	commonRaw, err := runGit(ctx, sourceDir, defaultGitTimeout, "rev-parse", "--git-common-dir")
	if err != nil {
		return ManagedWorktree{}, fmt.Errorf("resolve git common dir for %s: %w", sourceDir, err)
	}

	// sourceRoot is the checkout the worktree is made from: relSubdir, the base ref and
	// .worktreeinclude are read there. It may itself be a (managed) linked worktree that is removed
	// later, so it is not what gets recorded; see repoRoot below.
	sourceRoot := filepath.Clean(strings.TrimSpace(topRaw))
	if resolvedRoot, evalErr := filepath.EvalSymlinks(sourceRoot); evalErr == nil {
		sourceRoot = filepath.Clean(resolvedRoot)
	}
	sourceReal := filepath.Clean(sourceDir)
	if resolvedSrc, evalErr := filepath.EvalSymlinks(sourceDir); evalErr == nil {
		sourceReal = filepath.Clean(resolvedSrc)
	}

	gitCommonDir := strings.TrimSpace(commonRaw)
	if !filepath.IsAbs(gitCommonDir) {
		gitCommonDir = filepath.Join(sourceReal, gitCommonDir)
	}
	gitCommonDir = filepath.Clean(gitCommonDir)

	relSubdir, err := filepath.Rel(sourceRoot, sourceReal)
	if err != nil || relEscapesRoot(relSubdir) {
		return ManagedWorktree{}, fmt.Errorf("source dir %s is outside git repository root %s", sourceDir, sourceRoot)
	}
	if relSubdir == "." {
		relSubdir = ""
	}

	baseRef := strings.TrimSpace(opts.BaseRef)
	if baseRef == "" {
		baseRef = "HEAD"
	}
	if strings.HasPrefix(baseRef, "-") {
		return ManagedWorktree{}, fmt.Errorf("invalid base ref %q", baseRef)
	}
	baseSHARaw, err := runGit(ctx, sourceRoot, defaultGitTimeout, "rev-parse", "--verify", baseRef+"^{commit}")
	if err != nil {
		return ManagedWorktree{}, fmt.Errorf("resolve base ref %q: %w", baseRef, err)
	}
	baseSHA := strings.TrimSpace(baseSHARaw)

	rawBaseRef := baseRef

	// repoRoot is the path recorded for later inspection and cleanup, where git runs once the
	// source may be gone: the repository's main working tree (or the bare repository). It equals
	// sourceRoot unless the source is a linked worktree.
	repoRoot := resolvePersistentRepoRoot(ctx, sourceRoot, gitCommonDir)
	untrusted, untrustedSource, err := s.resolveUntrustedWorktreeState(ctx, opts, sourceDir, sourceReal, sourceRoot, repoRoot, rawBaseRef)
	if err != nil {
		return ManagedWorktree{}, err
	}
	if repoRoot != sourceRoot {
		// git runs in repoRoot from here on, where per-checkout names such as "HEAD" mean another
		// checkout. Record what the source's HEAD stands for (its branch), and fall back to the
		// commit itself whenever the name does not resolve to the same commit from repoRoot.
		if baseRef == "HEAD" {
			if branchRaw, symErr := runGit(ctx, sourceRoot, defaultGitTimeout, "symbolic-ref", "--quiet", "--short", "HEAD"); symErr == nil {
				if name := strings.TrimSpace(branchRaw); name != "" && !strings.HasPrefix(name, "-") {
					baseRef = name
				}
			}
		}
		out, vErr := runGit(ctx, repoRoot, defaultGitTimeout, "rev-parse", "--verify", baseRef+"^{commit}")
		if vErr != nil || strings.TrimSpace(out) != baseSHA {
			baseRef = baseSHA
		}
	}

	shortID, err := randomHexID(4)
	if err != nil {
		return ManagedWorktree{}, fmt.Errorf("generate worktree id: %w", err)
	}
	repoSlug := resolveRepoSlug(repoRoot, gitCommonDir)
	id := repoSlug + "-" + shortID

	branch, err := buildWorktreeBranch(repoRoot, ctx, repoSlug, shortID, opts.Title, opts.BranchSuffix)
	if err != nil {
		return ManagedWorktree{}, err
	}

	worktreesRoot := s.worktreesRoot()
	if err := os.MkdirAll(worktreesRoot, 0o700); err != nil {
		return ManagedWorktree{}, fmt.Errorf("prepare worktrees dir: %w", err)
	}
	worktreeDir := filepath.Join(worktreesRoot, id)
	if _, lerr := os.Lstat(worktreeDir); lerr == nil {
		return ManagedWorktree{}, fmt.Errorf("worktree dir %s already exists", worktreeDir)
	} else if !os.IsNotExist(lerr) {
		return ManagedWorktree{}, fmt.Errorf("stat worktree dir %s: %w", worktreeDir, lerr)
	}
	if _, refErr := runGit(ctx, repoRoot, defaultGitTimeout, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); refErr == nil {
		return ManagedWorktree{}, fmt.Errorf("worktree branch %q already exists", branch)
	}

	committed := false
	rowInserted := false
	defer func() {
		if committed {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(gitexec.WithPriority(context.Background(), gitexec.PriorityHigh), defaultGitTimeout)
		defer cancel()
		if rowInserted {
			_, _ = db.ExecContext(cleanupCtx, `DELETE FROM managed_worktrees WHERE id = ?`, id)
		}
		if _, lerr := os.Lstat(worktreeDir); lerr == nil {
			makeTreeWritable(worktreeDir)
		}
		_, _ = runGit(cleanupCtx, repoRoot, defaultGitTimeout, "worktree", "remove", "--force", "--force", worktreeDir)
		_ = os.RemoveAll(worktreeDir)
		_, _ = runGit(cleanupCtx, repoRoot, defaultGitTimeout, "worktree", "prune")
		if strings.HasPrefix(branch, worktreeBranchPrefix) {
			_, _ = runGit(cleanupCtx, repoRoot, defaultGitTimeout, "branch", "-D", branch)
		}
	}()

	if _, err := runGit(ctx, repoRoot, defaultGitTimeout, "worktree", "add", "-b", branch, worktreeDir, baseRef); err != nil {
		return ManagedWorktree{}, fmt.Errorf("git worktree add: %w", err)
	}

	var warnings []string
	if untrusted {
		warnings = []string{untrustedWorktreeIncludeWarning}
	} else {
		warnings, err = materializeWorktreeInclude(ctx, sourceRoot, worktreeDir, worktreesRoot, opts)
		if err != nil {
			return ManagedWorktree{}, err
		}
	}

	workspaceDir := worktreeDir
	if relSubdir != "" {
		workspaceDir, err = prepareWorktreeSubdir(worktreeDir, relSubdir)
		if err != nil {
			return ManagedWorktree{}, err
		}
	}

	now := time.Now().UTC()
	nowStr := agentdb.FormatTime(now)
	originScope := strings.TrimSpace(opts.OriginScope)

	if _, err := db.ExecContext(ctx, `INSERT INTO managed_worktrees (
		id, repo_root, worktree_dir, branch, base_ref, base_sha, origin_scope, rel_subdir, untrusted, untrusted_source, created_at, last_used_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, repoRoot, worktreeDir, branch, baseRef, baseSHA, originScope, relSubdir, agentdb.Bool(untrusted), untrustedSource, nowStr, nowStr,
	); err != nil {
		return ManagedWorktree{}, fmt.Errorf("persist managed worktree: %w", err)
	}
	rowInserted = true

	if err := s.RecordUse(workspaceDir, now); err != nil {
		return ManagedWorktree{}, fmt.Errorf("record worktree use: %w", err)
	}

	committed = true
	return ManagedWorktree{
		ID:              id,
		RepoRoot:        repoRoot,
		WorktreeDir:     worktreeDir,
		WorkspaceDir:    workspaceDir,
		RelSubdir:       relSubdir,
		Branch:          branch,
		BaseRef:         baseRef,
		BaseSHA:         baseSHA,
		OriginScope:     originScope,
		Untrusted:       untrusted,
		UntrustedSource: untrustedSource,
		CreatedAt:       now,
		LastUsedAt:      now,
		Warnings:        warnings,
	}, nil
}

// TrustWorktree promotes an untrusted managed worktree to trusted, materializing missing
// .worktreeinclude entries from RepoRoot into WorktreeDir without overwriting existing files or
// directories, and clearing the untrusted flags in agent.db. Already-trusted worktrees return
// idempotently.
func (s *Store) TrustWorktree(ctx context.Context, idOrDir string) (ManagedWorktree, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = gitexec.WithPriority(ctx, gitexec.PriorityHigh)
	if s == nil || strings.TrimSpace(s.stateDir) == "" || s.db == nil {
		return ManagedWorktree{}, fmt.Errorf("workspace store is not configured")
	}
	db, err := s.db.Get(ctx)
	if err != nil {
		return ManagedWorktree{}, err
	}

	wt, found, err := s.GetWorktree(idOrDir)
	if err != nil {
		return ManagedWorktree{}, err
	}
	if !found {
		return ManagedWorktree{}, &WorktreeBlockerError{
			Code:     BlockerNotManaged,
			Message:  fmt.Sprintf("worktree %q is not a managed worktree", strings.TrimSpace(idOrDir)),
			Blockers: []string{BlockerNotManaged},
			NotFound: true,
		}
	}
	if safetyErr := s.verifyManagedSafety(wt); safetyErr != nil {
		return ManagedWorktree{}, &WorktreeBlockerError{
			Code:     BlockerNotManaged,
			Message:  safetyErr.Error(),
			Blockers: []string{BlockerNotManaged},
		}
	}
	if !wt.Untrusted {
		return wt, nil
	}

	if info, lerr := os.Lstat(wt.WorktreeDir); lerr != nil {
		return ManagedWorktree{}, fmt.Errorf("stat worktree dir %s: %w", wt.WorktreeDir, lerr)
	} else if !info.IsDir() {
		return ManagedWorktree{}, fmt.Errorf("worktree dir %s is not a directory", wt.WorktreeDir)
	}

	warnings, err := materializeWorktreeInclude(ctx, wt.RepoRoot, wt.WorktreeDir, s.worktreesRoot(), CreateWorktreeOptions{})
	if err != nil {
		return ManagedWorktree{}, err
	}

	now := time.Now().UTC()
	nowStr := agentdb.FormatTime(now)
	res, err := db.ExecContext(ctx,
		`UPDATE managed_worktrees SET untrusted = 0, untrusted_source = '', last_used_at = ? WHERE id = ?`,
		nowStr, wt.ID,
	)
	if err != nil {
		return ManagedWorktree{}, fmt.Errorf("trust managed worktree %s: %w", wt.ID, err)
	}
	if n, nErr := res.RowsAffected(); nErr == nil && n == 0 {
		return ManagedWorktree{}, &WorktreeBlockerError{
			Code:     BlockerNotManaged,
			Message:  fmt.Sprintf("worktree %q is not a managed worktree", wt.ID),
			Blockers: []string{BlockerNotManaged},
			NotFound: true,
		}
	}

	wt.Untrusted = false
	wt.UntrustedSource = ""
	wt.LastUsedAt = now
	wt.Warnings = warnings
	return wt, nil
}

func (s *Store) resolveUntrustedWorktreeState(
	ctx context.Context,
	opts CreateWorktreeOptions,
	sourceDir, sourceReal, sourceRoot, repoRoot, rawBaseRef string,
) (bool, string, error) {
	untrusted := opts.Untrusted
	untrustedSource := strings.TrimSpace(opts.UntrustedSource)

	existing, err := s.ListWorktrees()
	if err != nil {
		return false, "", err
	}

	var inheritedFrom *ManagedWorktree
	sourceClean := filepath.Clean(sourceDir)
	for i := range existing {
		wt := &existing[i]
		if !wt.Untrusted {
			continue
		}
		if isDirInsideManagedWorktree(sourceClean, sourceReal, wt.WorktreeDir) {
			inheritedFrom = wt
			break
		}
	}
	if inheritedFrom == nil {
		resolvedBranch := resolveLocalBranchName(ctx, sourceRoot, repoRoot, rawBaseRef)
		for i := range existing {
			wt := &existing[i]
			if !wt.Untrusted || strings.TrimSpace(wt.Branch) == "" {
				continue
			}
			if !sameRealPath(wt.RepoRoot, repoRoot) {
				continue
			}
			if rawBaseRef == wt.Branch || rawBaseRef == "refs/heads/"+wt.Branch ||
				(resolvedBranch != "" && resolvedBranch == wt.Branch) {
				inheritedFrom = wt
				break
			}
		}
	}

	if inheritedFrom != nil {
		untrusted = true
		if untrustedSource == "" {
			if inheritedSrc := strings.TrimSpace(inheritedFrom.UntrustedSource); inheritedSrc != "" {
				untrustedSource = inheritedSrc
			} else {
				untrustedSource = "worktree:" + inheritedFrom.ID
			}
		}
	}
	if !untrusted {
		untrustedSource = ""
	}
	return untrusted, untrustedSource, nil
}

func isDirInsideManagedWorktree(sourceClean, sourceReal, worktreeDir string) bool {
	wtClean := filepath.Clean(strings.TrimSpace(worktreeDir))
	if wtClean == "" || wtClean == "." {
		return false
	}
	wtReal := wtClean
	if resolved, err := filepath.EvalSymlinks(wtClean); err == nil {
		wtReal = filepath.Clean(resolved)
	}
	if sourceReal != "" {
		return sourceReal == wtReal || pathutil.IsWithinDir(wtReal, sourceReal)
	}
	return sourceClean == wtClean || pathutil.IsWithinDir(wtClean, sourceClean)
}

func resolveLocalBranchName(ctx context.Context, sourceRoot, repoRoot, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "-") {
		return ""
	}
	if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok && branch != "" {
		return branch
	}
	dirs := []string{sourceRoot}
	if repoRoot != "" && repoRoot != sourceRoot {
		dirs = append(dirs, repoRoot)
	}
	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		out, err := runGit(ctx, dir, defaultGitTimeout, "rev-parse", "--symbolic-full-name", ref)
		if err != nil {
			continue
		}
		if branch, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/heads/"); ok && branch != "" {
			return branch
		}
	}
	return ""
}

// ListWorktrees lists all recorded managed worktrees ordered by created_at, id.
func (s *Store) ListWorktrees() ([]ManagedWorktree, error) {
	if s == nil || strings.TrimSpace(s.stateDir) == "" || s.db == nil {
		return nil, nil
	}
	ctx := context.Background()
	db, err := s.db.Get(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT
		id, repo_root, worktree_dir, branch, base_ref, base_sha, origin_scope, rel_subdir, untrusted, untrusted_source, created_at, last_used_at
		FROM managed_worktrees ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ManagedWorktree
	for rows.Next() {
		wt, err := scanManagedWorktree(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, wt)
	}
	return out, rows.Err()
}

// GetWorktree resolves a managed worktree by ID, worktree root dir, workspace subdir, or basename.
func (s *Store) GetWorktree(idOrDir string) (ManagedWorktree, bool, error) {
	key := strings.TrimSpace(idOrDir)
	if s == nil || strings.TrimSpace(s.stateDir) == "" || s.db == nil || key == "" {
		return ManagedWorktree{}, false, nil
	}
	list, err := s.ListWorktrees()
	if err != nil {
		return ManagedWorktree{}, false, err
	}
	for _, wt := range list {
		if wt.ID == key {
			return wt, true, nil
		}
	}

	expanded := pathutil.ExpandHomePath(key)
	var candClean, candReal string
	if abs, absErr := filepath.Abs(expanded); absErr == nil {
		candClean = filepath.Clean(abs)
		if eval, evalErr := filepath.EvalSymlinks(candClean); evalErr == nil {
			candReal = filepath.Clean(eval)
		}
	}
	if candClean != "" {
		for _, wt := range list {
			if sameOrRealMatch(candClean, candReal, wt.WorktreeDir) {
				return wt, true, nil
			}
			if wt.WorkspaceDir != wt.WorktreeDir && isResolvedSubdirWithinWorktree(wt.WorktreeDir, wt.WorkspaceDir) && sameOrRealMatch(candClean, candReal, wt.WorkspaceDir) {
				return wt, true, nil
			}
		}
	}

	if !strings.ContainsAny(key, `/\`) {
		var matched []ManagedWorktree
		for _, wt := range list {
			if filepath.Base(wt.WorktreeDir) == key {
				matched = append(matched, wt)
			}
		}
		if len(matched) == 1 {
			return matched[0], true, nil
		}
	}

	return ManagedWorktree{}, false, nil
}

// SetWorktreeOriginScope updates origin_scope (and last_used_at) for a recorded managed worktree.
func (s *Store) SetWorktreeOriginScope(id, scope string) error {
	id = strings.TrimSpace(id)
	scope = strings.TrimSpace(scope)
	if s == nil || strings.TrimSpace(s.stateDir) == "" || s.db == nil || id == "" {
		return nil
	}
	ctx := context.Background()
	db, err := s.db.Get(ctx)
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx,
		`UPDATE managed_worktrees SET origin_scope = ?, last_used_at = ? WHERE id = ?`,
		scope, agentdb.Now(), id,
	)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("managed worktree %q not found", id)
	}
	return nil
}

// IsManagedWorktreeDir reports whether dir is a recorded managed worktree root under
// <stateDir>/worktrees/ or a directory inside one whose resolved real path stays inside that
// recorded worktree. Neither <stateDir>, <stateDir>/worktrees itself, unrecorded directories, nor
// symlinks inside a worktree escaping to another directory ever match.
func (s *Store) IsManagedWorktreeDir(dir string) bool {
	dir = strings.TrimSpace(dir)
	if s == nil || strings.TrimSpace(s.stateDir) == "" || dir == "" {
		return false
	}
	worktreesRoot := s.worktreesRoot()
	if worktreesRoot == "" {
		return false
	}
	worktreesReal := worktreesRoot
	if resolved, err := filepath.EvalSymlinks(worktreesRoot); err == nil {
		worktreesReal = filepath.Clean(resolved)
	}

	expanded := pathutil.ExpandHomePath(dir)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return false
	}
	candClean := filepath.Clean(abs)
	resolvedCand, err := filepath.EvalSymlinks(candClean)
	if err != nil {
		return false
	}
	candReal := filepath.Clean(resolvedCand)
	if info, statErr := os.Stat(candReal); statErr != nil || !info.IsDir() {
		return false
	}

	if !pathutil.IsWithinDir(worktreesRoot, candClean) && !pathutil.IsWithinDir(worktreesReal, candClean) {
		return false
	}
	if !pathutil.IsWithinDir(worktreesReal, candReal) {
		return false
	}

	list, err := s.ListWorktrees()
	if err != nil {
		return false
	}
	for _, wt := range list {
		wtClean := filepath.Clean(wt.WorktreeDir)
		if !pathutil.IsWithinDir(worktreesRoot, wtClean) {
			continue
		}
		linfo, lerr := os.Lstat(wtClean)
		if lerr != nil || !linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		wtReal, evalErr := filepath.EvalSymlinks(wtClean)
		if evalErr != nil {
			continue
		}
		wtReal = filepath.Clean(wtReal)
		if !pathutil.IsWithinDir(worktreesReal, wtReal) {
			continue
		}
		lexicalWithin := candClean == wtClean || pathutil.IsWithinDir(wtClean, candClean) ||
			candClean == wtReal || pathutil.IsWithinDir(wtReal, candClean)
		realWithin := candReal == wtReal || pathutil.IsWithinDir(wtReal, candReal)
		if lexicalWithin && realWithin {
			return true
		}
	}
	return false
}

// InspectWorktree inspects a managed worktree's git status, commit divergence, lock state, and
// removal blockers.
func (s *Store) InspectWorktree(ctx context.Context, idOrDir string) (WorktreeInspection, error) {
	return s.inspectWorktreeWithCheck(ctx, idOrDir, nil)
}

func (s *Store) inspectWorktreeWithCheck(ctx context.Context, idOrDir string, activeOverride func(worktreeDir string) bool) (WorktreeInspection, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || strings.TrimSpace(s.stateDir) == "" || s.db == nil {
		return WorktreeInspection{}, fmt.Errorf("workspace store is not configured")
	}

	wt, found, err := s.GetWorktree(idOrDir)
	if err != nil {
		return WorktreeInspection{}, err
	}
	if !found {
		return WorktreeInspection{}, &WorktreeBlockerError{
			Code:     BlockerNotManaged,
			Message:  fmt.Sprintf("worktree %q is not a managed worktree", strings.TrimSpace(idOrDir)),
			Blockers: []string{BlockerNotManaged},
			NotFound: true,
		}
	}

	insp := WorktreeInspection{
		ID:              wt.ID,
		RepoRoot:        wt.RepoRoot,
		WorktreeDir:     wt.WorktreeDir,
		WorkspaceDir:    wt.WorkspaceDir,
		RelSubdir:       wt.RelSubdir,
		Branch:          wt.Branch,
		BaseRef:         wt.BaseRef,
		BaseSHA:         wt.BaseSHA,
		OriginScope:     wt.OriginScope,
		Untrusted:       wt.Untrusted,
		UntrustedSource: wt.UntrustedSource,
		DirtyFiles:      []string{},
		UnpushedCommits: []string{},
		BaseSubjects:    []string{},
		Blockers:        []string{},
	}
	if wt.Untrusted {
		insp.Warnings = append(insp.Warnings, untrustedWorktreeIncludeWarning)
	}

	if err := s.verifyManagedSafety(wt); err != nil {
		insp.Blockers = appendUniqueBlocker(insp.Blockers, BlockerNotManaged)
		insp.Warnings = append(insp.Warnings, err.Error())
		return insp, nil
	}

	activeCheck := activeOverride
	if activeCheck == nil {
		activeCheck = s.ActiveWorktreeCheck
	}
	if activeCheck != nil && activeCheck(wt.WorktreeDir) {
		insp.Blockers = appendUniqueBlocker(insp.Blockers, BlockerActiveSession)
	}

	gitFailed := false

	locked, lockErr := isWorktreeGitLocked(ctx, wt.RepoRoot, wt.WorktreeDir)
	if lockErr != nil {
		gitFailed = true
		insp.Warnings = append(insp.Warnings, fmt.Sprintf("git worktree list failed: %v", lockErr))
	} else if locked {
		insp.GitLocked = true
		insp.Blockers = appendUniqueBlocker(insp.Blockers, BlockerGitLocked)
	}

	statusRaw, statusErr := runGit(ctx, wt.WorktreeDir, defaultGitTimeout, worktreeDirtyStatusArgs()...)
	if statusErr != nil {
		gitFailed = true
		insp.Warnings = append(insp.Warnings, fmt.Sprintf("git status failed: %v", statusErr))
	} else {
		dirtyLines := nonEmptyLines(statusRaw)
		insp.DirtyCount = len(dirtyLines)
		if len(dirtyLines) > maxDirtyFilesInspected {
			insp.DirtyFiles = dirtyLines[:maxDirtyFilesInspected]
		} else if len(dirtyLines) > 0 {
			insp.DirtyFiles = dirtyLines
		}
		if insp.DirtyCount > 0 {
			insp.Blockers = appendUniqueBlocker(insp.Blockers, BlockerDirty)
		}
	}

	baseCommit := resolveTargetBaseCommit(ctx, wt)
	if baseCommit == "" {
		gitFailed = true
		insp.Warnings = append(insp.Warnings, "unable to resolve base commit")
	} else {
		// Note: git's --not is a toggle flag, so a single --not negates both baseCommit and --remotes.
		unpushedCount, unpushedSubjects, uErr := gitCountAndSubjects(ctx, wt.WorktreeDir, maxCommitsInspected, "HEAD", "--not", baseCommit, "--remotes")
		if uErr != nil {
			gitFailed = true
			insp.Warnings = append(insp.Warnings, fmt.Sprintf("git log unpushed check failed: %v", uErr))
		} else {
			insp.UnpushedCount = unpushedCount
			if len(unpushedSubjects) > 0 {
				insp.UnpushedCommits = unpushedSubjects
			}
			if unpushedCount > 0 {
				insp.Blockers = appendUniqueBlocker(insp.Blockers, BlockerUnpushedCommits)
			}
		}

		behindCount, baseSubjects, bErr := gitCountAndSubjects(ctx, wt.WorktreeDir, maxCommitsInspected, "HEAD.."+baseCommit)
		if bErr != nil {
			gitFailed = true
			insp.Warnings = append(insp.Warnings, fmt.Sprintf("git log behind-base check failed: %v", bErr))
		} else {
			insp.BehindBaseCount = behindCount
			if len(baseSubjects) > 0 {
				insp.BaseSubjects = baseSubjects
			}
		}
	}

	if gitFailed {
		insp.Blockers = appendUniqueBlocker(insp.Blockers, BlockerGitUnknown)
	}

	return insp, nil
}

// RemoveWorktree removes a managed worktree, failing closed with *WorktreeBlockerError unless
// opts.Force is set. Even with Force, non-managed directories and primary checkouts are never
// touched.
func (s *Store) RemoveWorktree(ctx context.Context, idOrDir string, opts RemoveWorktreeOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = gitexec.WithPriority(ctx, gitexec.PriorityHigh)
	if s == nil || strings.TrimSpace(s.stateDir) == "" || s.db == nil {
		return fmt.Errorf("workspace store is not configured")
	}
	db, err := s.db.Get(ctx)
	if err != nil {
		return err
	}

	wt, found, err := s.GetWorktree(idOrDir)
	if err != nil {
		return err
	}
	if !found {
		return &WorktreeBlockerError{
			Code:     BlockerNotManaged,
			Message:  fmt.Sprintf("worktree %q is not a managed worktree", strings.TrimSpace(idOrDir)),
			Blockers: []string{BlockerNotManaged},
			NotFound: true,
		}
	}

	// Never touch a non-managed directory or a primary checkout, regardless of Force.
	if safetyErr := s.verifyManagedSafety(wt); safetyErr != nil {
		return &WorktreeBlockerError{
			Code:     BlockerNotManaged,
			Message:  safetyErr.Error(),
			Blockers: []string{BlockerNotManaged},
		}
	}

	insp, err := s.inspectWorktreeWithCheck(ctx, wt.ID, opts.ActiveCheck)
	if err != nil {
		return err
	}
	for _, b := range insp.Blockers {
		if b == BlockerNotManaged {
			return &WorktreeBlockerError{
				Code:     BlockerNotManaged,
				Message:  fmt.Sprintf("worktree %s failed managed-root verification", wt.ID),
				Blockers: insp.Blockers,
			}
		}
	}
	if !opts.Force && len(insp.Blockers) > 0 {
		return &WorktreeBlockerError{
			Code:     insp.Blockers[0],
			Message:  fmt.Sprintf("cannot remove worktree %s: blocked by %s", wt.ID, strings.Join(insp.Blockers, ", ")),
			Blockers: insp.Blockers,
		}
	}

	// Remove untracked+ignored top-level symlinks (or all top-level symlinks when Force is true) via
	// Lstat without following them so outside targets survive. Git-tracked symlinks are never
	// pre-unlinked in non-Force mode so git worktree remove sees a clean checkout and a failed
	// removal never destroys tracked files.
	if linfo, lerr := os.Lstat(wt.WorktreeDir); lerr == nil && linfo.IsDir() && linfo.Mode()&os.ModeSymlink == 0 {
		type savedSymlink struct {
			path   string
			target string
		}
		var removedLinks []savedSymlink
		restoreLinks := func() {
			for i := len(removedLinks) - 1; i >= 0; i-- {
				_ = os.Symlink(removedLinks[i].target, removedLinks[i].path)
			}
		}

		entries, readErr := os.ReadDir(wt.WorktreeDir)
		if readErr != nil && !opts.Force {
			return fmt.Errorf("read worktree dir %s: %w", wt.WorktreeDir, readErr)
		}
		for _, entry := range entries {
			entryPath := filepath.Join(wt.WorktreeDir, entry.Name())
			eInfo, eErr := os.Lstat(entryPath)
			if eErr != nil || eInfo.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if !opts.Force {
				tracked, trErr := isGitTrackedInWorktree(ctx, wt.WorktreeDir, entry.Name())
				if trErr != nil || tracked {
					continue
				}
				ignored, igErr := isGitIgnored(ctx, wt.WorktreeDir, entry.Name())
				if igErr != nil || !ignored {
					continue
				}
			}
			linkTarget, targetErr := os.Readlink(entryPath)
			if rmErr := os.Remove(entryPath); rmErr != nil {
				if !opts.Force {
					restoreLinks()
					return fmt.Errorf("remove top-level symlink %s: %w", entryPath, rmErr)
				}
				continue
			}
			if targetErr == nil && !opts.Force {
				removedLinks = append(removedLinks, savedSymlink{path: entryPath, target: linkTarget})
			}
		}

		if opts.Force {
			removeArgs := []string{"worktree", "remove", "--force", "--force", wt.WorktreeDir}
			if _, rmErr := runGit(ctx, wt.RepoRoot, defaultGitTimeout, removeArgs...); rmErr != nil {
				makeTreeWritable(wt.WorktreeDir)
				if _, retryErr := runGit(ctx, wt.RepoRoot, defaultGitTimeout, removeArgs...); retryErr != nil {
					if rmAllErr := os.RemoveAll(wt.WorktreeDir); rmAllErr != nil {
						return fmt.Errorf("remove worktree dir %s: %w", wt.WorktreeDir, retryErr)
					}
				}
			}
		} else {
			// `git worktree remove` deletes the checkout and its registration in one go and does not
			// roll back: a directory it cannot write to (.worktreeinclude restores read-only modes
			// such as 0555) would stop it part-way, with the registration already gone. So give the
			// owner write access to every directory first; directory modes are not tracked by git,
			// so the checkout stays clean, and they are put back when git refuses the removal.
			restoreModes := makeTreeWritableForRemoval(wt.WorktreeDir)
			// git's own safety check reads `git status` through the repository's display config;
			// pin it so that check sees untracked files exactly as the inspection above did.
			removeArgs := []string{"-c", "status.showUntrackedFiles=all", "worktree", "remove", wt.WorktreeDir}
			if _, rmErr := runGit(ctx, wt.RepoRoot, defaultGitTimeout, removeArgs...); rmErr != nil {
				registered, regErr := isWorktreeGitRegistered(ctx, wt.RepoRoot, wt.WorktreeDir)
				if regErr != nil || registered {
					// git refused before deleting anything (or we cannot tell): leave the worktree
					// exactly as it was, with its row.
					restoreModes()
					restoreLinks()
					return fmt.Errorf("git worktree remove %s: %w", wt.WorktreeDir, rmErr)
				}
				// git passed its own checks, dropped the registration and then failed while
				// deleting files. The checkout was verified clean, so what is left is a remnant of
				// a removal already under way: finish it rather than keep a row for a directory git
				// no longer knows.
				makeTreeWritable(wt.WorktreeDir)
				if rmAllErr := os.RemoveAll(wt.WorktreeDir); rmAllErr != nil {
					return fmt.Errorf("finish removing worktree dir %s after git worktree remove failed (%v): %w", wt.WorktreeDir, rmErr, rmAllErr)
				}
			}
		}
	} else if lerr != nil && !os.IsNotExist(lerr) {
		return fmt.Errorf("stat worktree dir %s: %w", wt.WorktreeDir, lerr)
	}

	if _, pruneErr := runGit(ctx, wt.RepoRoot, defaultGitTimeout, "worktree", "prune"); pruneErr != nil && !opts.Force {
		return fmt.Errorf("git worktree prune: %w", pruneErr)
	}

	if strings.HasPrefix(wt.Branch, worktreeBranchPrefix) {
		if _, refErr := runGit(ctx, wt.RepoRoot, defaultGitTimeout, "show-ref", "--verify", "--quiet", "refs/heads/"+wt.Branch); refErr == nil {
			shouldDeleteBranch := opts.Force
			if !shouldDeleteBranch {
				baseCommit := resolveTargetBaseCommit(ctx, wt)
				if baseCommit != "" {
					if _, ancErr := runGit(ctx, wt.RepoRoot, defaultGitTimeout, "merge-base", "--is-ancestor", wt.Branch, baseCommit); ancErr == nil {
						shouldDeleteBranch = true
					}
				}
			}
			if shouldDeleteBranch {
				if _, brErr := runGit(ctx, wt.RepoRoot, defaultGitTimeout, "branch", "-D", wt.Branch); brErr != nil && !opts.Force {
					return fmt.Errorf("delete worktree branch %s: %w", wt.Branch, brErr)
				}
			}
		}
	}

	if _, err := db.ExecContext(ctx, `DELETE FROM managed_worktrees WHERE id = ?`, wt.ID); err != nil {
		return fmt.Errorf("delete managed worktree row %s: %w", wt.ID, err)
	}
	return nil
}

func (s *Store) verifyManagedSafety(wt ManagedWorktree) error {
	worktreesRoot := s.worktreesRoot()
	if worktreesRoot == "" {
		return fmt.Errorf("worktrees root is not configured")
	}
	wtClean := filepath.Clean(wt.WorktreeDir)
	repoClean := filepath.Clean(wt.RepoRoot)
	if !pathutil.IsWithinDir(worktreesRoot, wtClean) {
		return fmt.Errorf("worktree dir %s is outside managed worktrees root %s", wtClean, worktreesRoot)
	}
	if wtClean == repoClean {
		return fmt.Errorf("worktree dir %s equals primary repository root", wtClean)
	}

	worktreesReal := worktreesRoot
	if resolved, err := filepath.EvalSymlinks(worktreesRoot); err == nil {
		worktreesReal = filepath.Clean(resolved)
	}
	repoReal := repoClean
	if resolved, err := filepath.EvalSymlinks(repoClean); err == nil {
		repoReal = filepath.Clean(resolved)
	}

	linfo, err := os.Lstat(wtClean)
	if err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("worktree dir %s is a symlink", wtClean)
		}
		if wtReal, evalErr := filepath.EvalSymlinks(wtClean); evalErr == nil {
			wtReal = filepath.Clean(wtReal)
			if wtReal == repoReal {
				return fmt.Errorf("worktree dir %s resolves to primary repository root", wtClean)
			}
			if !pathutil.IsWithinDir(worktreesReal, wtReal) {
				return fmt.Errorf("worktree dir %s resolves outside managed worktrees root", wtClean)
			}
		}
		// Linked git worktrees always have a regular ".git" file, never a ".git" directory.
		if gitInfo, gitErr := os.Lstat(filepath.Join(wtClean, ".git")); gitErr == nil && gitInfo.IsDir() {
			return fmt.Errorf("worktree dir %s is a primary git repository checkout", wtClean)
		}
	}
	return nil
}

func prepareWorktreeSubdir(worktreeDir, relSubdir string) (string, error) {
	wtClean := filepath.Clean(worktreeDir)
	relClean := filepath.Clean(relSubdir)
	if relClean == "" || relClean == "." {
		return wtClean, nil
	}
	if filepath.IsAbs(relClean) || relEscapesRoot(relClean) {
		return "", fmt.Errorf("worktree subdir %q escapes worktree %s", relSubdir, wtClean)
	}
	workspaceDir := filepath.Join(wtClean, relClean)
	if !pathutil.IsWithinDir(wtClean, workspaceDir) {
		return "", fmt.Errorf("resolved workspace dir %s escapes worktree %s", workspaceDir, wtClean)
	}
	wtReal, err := filepath.EvalSymlinks(wtClean)
	if err != nil {
		return "", fmt.Errorf("resolve worktree root %s: %w", wtClean, err)
	}
	wtReal = filepath.Clean(wtReal)

	cur := wtClean
	for _, seg := range strings.Split(relClean, string(os.PathSeparator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		linfo, lerr := os.Lstat(cur)
		if os.IsNotExist(lerr) {
			if mkErr := os.Mkdir(cur, 0o755); mkErr != nil {
				return "", fmt.Errorf("prepare worktree subdir %s: %w", relSubdir, mkErr)
			}
			continue
		}
		if lerr != nil {
			return "", fmt.Errorf("stat worktree subdir %s: %w", relSubdir, lerr)
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			resolvedCur, rErr := filepath.EvalSymlinks(cur)
			if rErr != nil {
				return "", fmt.Errorf("worktree subdir %s contains broken symlink %s: %w", relSubdir, cur, rErr)
			}
			resolvedCur = filepath.Clean(resolvedCur)
			if !pathutil.IsWithinDir(wtReal, resolvedCur) {
				return "", fmt.Errorf("resolved workspace dir %s (%s) escapes worktree %s", workspaceDir, resolvedCur, wtClean)
			}
			stInfo, stErr := os.Stat(resolvedCur)
			if stErr != nil || !stInfo.IsDir() {
				return "", fmt.Errorf("worktree subdir %s symlink target %s is not a directory", relSubdir, resolvedCur)
			}
			continue
		}
		if !linfo.IsDir() {
			return "", fmt.Errorf("worktree subdir %s component %s is not a directory", relSubdir, cur)
		}
	}

	wsReal, err := filepath.EvalSymlinks(workspaceDir)
	if err != nil {
		return "", fmt.Errorf("resolve worktree subdir %s: %w", relSubdir, err)
	}
	wsReal = filepath.Clean(wsReal)
	if !pathutil.IsWithinDir(wtReal, wsReal) {
		return "", fmt.Errorf("resolved workspace dir %s (%s) escapes worktree %s", workspaceDir, wsReal, wtClean)
	}
	wsInfo, err := os.Stat(wsReal)
	if err != nil || !wsInfo.IsDir() {
		return "", fmt.Errorf("worktree subdir %s is not a directory", relSubdir)
	}
	return workspaceDir, nil
}

func isResolvedSubdirWithinWorktree(worktreeDir, workspaceDir string) bool {
	wtClean := filepath.Clean(worktreeDir)
	wsClean := filepath.Clean(workspaceDir)
	if !pathutil.IsWithinDir(wtClean, wsClean) {
		return false
	}
	wtReal, err := filepath.EvalSymlinks(wtClean)
	if err != nil {
		return false
	}
	wsReal, err := filepath.EvalSymlinks(wsClean)
	if err != nil {
		return false
	}
	return pathutil.IsWithinDir(filepath.Clean(wtReal), filepath.Clean(wsReal))
}

func isGitTrackedInWorktree(ctx context.Context, worktreeDir, rel string) (bool, error) {
	_, err := runGit(ctx, worktreeDir, defaultGitTimeout, "ls-files", "--error-unmatch", "--", filepath.ToSlash(rel))
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func resolveTargetBaseCommit(ctx context.Context, wt ManagedWorktree) string {
	baseRef := strings.TrimSpace(wt.BaseRef)
	if baseRef == "" {
		baseRef = "HEAD"
	}
	if strings.TrimSpace(wt.RepoRoot) != "" && !strings.HasPrefix(baseRef, "-") {
		if out, err := runGit(ctx, wt.RepoRoot, defaultGitTimeout, "rev-parse", "--verify", baseRef+"^{commit}"); err == nil {
			if sha := strings.TrimSpace(out); sha != "" {
				return sha
			}
		}
	}
	return strings.TrimSpace(wt.BaseSHA)
}

// worktreeDirtyStatusArgs is the `git status` call that decides whether a worktree holds
// uncommitted work. Every option that could hide a change is given explicitly, so the answer does
// not depend on the display config of the repository, the worktree or the user
// (status.showUntrackedFiles=no would otherwise hide untracked files, which a removal deletes).
// Ignored files stay out: they are disposable by the user's own .gitignore.
func worktreeDirtyStatusArgs() []string {
	return []string{
		"-c", "status.showUntrackedFiles=all",
		"status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=none",
	}
}

// makeTreeWritableForRemoval gives the owner read, write and search access to every directory under
// root that lacks it, without following symlinks, and returns a function that puts the previous
// modes back (for directories that still exist).
func makeTreeWritableForRemoval(root string) (restore func()) {
	type savedMode struct {
		path string
		perm os.FileMode
	}
	var saved []savedMode
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if d == nil || !d.IsDir() {
			return nil
		}
		info, statErr := os.Lstat(p)
		if statErr != nil || !info.IsDir() {
			return nil
		}
		perm := info.Mode().Perm()
		if perm&0o700 == 0o700 {
			return nil
		}
		// WalkDir reports a directory before reading it, so opening it up here lets the walk go on
		// into it. When the first read already failed (err != nil), nothing below it is visited.
		if chmodErr := os.Chmod(p, perm|0o700); chmodErr == nil {
			saved = append(saved, savedMode{path: p, perm: perm})
		}
		return nil
	})
	return func() {
		for i := len(saved) - 1; i >= 0; i-- {
			if info, err := os.Lstat(saved[i].path); err == nil && info.IsDir() {
				_ = os.Chmod(saved[i].path, saved[i].perm)
			}
		}
	}
}

// isWorktreeGitRegistered reports whether git still lists worktreeDir as a working tree of the
// repository.
func isWorktreeGitRegistered(ctx context.Context, repoRoot, worktreeDir string) (bool, error) {
	out, err := runGit(ctx, repoRoot, defaultGitTimeout, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	targetClean := filepath.Clean(worktreeDir)
	targetReal := targetClean
	if resolved, evalErr := filepath.EvalSymlinks(targetClean); evalErr == nil {
		targetReal = filepath.Clean(resolved)
	}
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if !strings.HasPrefix(line, "worktree ") {
			continue
		}
		if sameOrRealMatch(targetClean, targetReal, strings.TrimSpace(strings.TrimPrefix(line, "worktree "))) {
			return true, nil
		}
	}
	return false, nil
}

func isWorktreeGitLocked(ctx context.Context, repoRoot, worktreeDir string) (bool, error) {
	out, err := runGit(ctx, repoRoot, defaultGitTimeout, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	targetClean := filepath.Clean(worktreeDir)
	targetReal := targetClean
	if resolved, evalErr := filepath.EvalSymlinks(targetClean); evalErr == nil {
		targetReal = filepath.Clean(resolved)
	}

	inTarget := false
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			inTarget = false
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
			inTarget = sameOrRealMatch(targetClean, targetReal, p)
			continue
		}
		if inTarget && (line == "locked" || strings.HasPrefix(line, "locked ")) {
			return true, nil
		}
	}
	return false, nil
}

func gitCountAndSubjects(ctx context.Context, dir string, limit int, revArgs ...string) (int, []string, error) {
	countArgs := append([]string{"rev-list", "--count"}, revArgs...)
	countRaw, err := runGit(ctx, dir, defaultGitTimeout, countArgs...)
	if err != nil {
		return 0, nil, err
	}
	var count int
	if _, err := fmt.Sscanf(strings.TrimSpace(countRaw), "%d", &count); err != nil {
		return 0, nil, fmt.Errorf("parse rev-list count %q: %w", strings.TrimSpace(countRaw), err)
	}
	if count == 0 || limit <= 0 {
		return count, nil, nil
	}
	logArgs := append([]string{"log", fmt.Sprintf("-n%d", limit), "--format=%s"}, revArgs...)
	logRaw, err := runGit(ctx, dir, defaultGitTimeout, logArgs...)
	if err != nil {
		return 0, nil, err
	}
	return count, nonEmptyLines(logRaw), nil
}

func buildWorktreeBranch(repoRoot string, ctx context.Context, repoSlug, shortID, title, suffix string) (string, error) {
	var branch string
	if suffix != "" {
		if !branchSuffixRe.MatchString(suffix) || strings.Contains(suffix, "..") || strings.HasSuffix(suffix, "-") || strings.HasSuffix(suffix, "_") {
			return "", fmt.Errorf("invalid branch suffix %q", suffix)
		}
		branch = worktreeBranchPrefix + suffix
	} else {
		slug := sanitizeWorktreeSlug(title)
		if slug == "" {
			slug = repoSlug
		}
		branch = fmt.Sprintf("%s%s-%s", worktreeBranchPrefix, slug, shortID)
	}
	if _, err := runGit(ctx, repoRoot, defaultGitTimeout, "check-ref-format", "refs/heads/"+branch); err != nil {
		return "", fmt.Errorf("invalid branch name %q: %w", branch, err)
	}
	return branch, nil
}

// resolvePersistentRepoRoot returns the directory git commands for a worktree's later inspection
// and cleanup run in. That is sourceRoot itself when it is the repository's main working tree. When
// sourceRoot is a linked worktree (for one, another managed worktree), it is the main working tree
// (or the bare repository) the common git dir belongs to, which outlives any linked worktree. If
// that cannot be established, sourceRoot is kept.
func resolvePersistentRepoRoot(ctx context.Context, sourceRoot, gitCommonDir string) string {
	gitDirRaw, err := runGit(ctx, sourceRoot, defaultGitTimeout, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return sourceRoot
	}
	if sameRealPath(strings.TrimSpace(gitDirRaw), gitCommonDir) {
		return sourceRoot // not a linked worktree
	}
	// `git worktree list` always names the main working tree (or the bare repository) first.
	listRaw, err := runGit(ctx, sourceRoot, defaultGitTimeout, "worktree", "list", "--porcelain")
	if err != nil {
		return sourceRoot
	}
	firstLine, _, _ := strings.Cut(listRaw, "\n")
	firstLine = strings.TrimRight(firstLine, "\r")
	if !strings.HasPrefix(firstLine, "worktree ") {
		return sourceRoot
	}
	mainRoot := filepath.Clean(strings.TrimSpace(strings.TrimPrefix(firstLine, "worktree ")))
	if !filepath.IsAbs(mainRoot) {
		return sourceRoot
	}
	if resolved, evalErr := filepath.EvalSymlinks(mainRoot); evalErr == nil {
		mainRoot = filepath.Clean(resolved)
	}
	if info, statErr := os.Stat(mainRoot); statErr != nil || !info.IsDir() {
		return sourceRoot
	}
	// Only trust it when git, run there, reports the very same repository.
	mainCommonRaw, err := runGit(ctx, mainRoot, defaultGitTimeout, "rev-parse", "--git-common-dir")
	if err != nil {
		return sourceRoot
	}
	mainCommon := strings.TrimSpace(mainCommonRaw)
	if !filepath.IsAbs(mainCommon) {
		mainCommon = filepath.Join(mainRoot, mainCommon)
	}
	if !sameRealPath(mainCommon, gitCommonDir) {
		return sourceRoot
	}
	return mainRoot
}

func sameRealPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if resolved, err := filepath.EvalSymlinks(a); err == nil {
		a = filepath.Clean(resolved)
	}
	if resolved, err := filepath.EvalSymlinks(b); err == nil {
		b = filepath.Clean(resolved)
	}
	return a == b
}

func resolveRepoSlug(repoRoot, gitCommonDir string) string {
	if slug := sanitizeWorktreeSlug(filepath.Base(repoRoot)); slug != "" {
		return slug
	}
	commonBase := filepath.Base(gitCommonDir)
	if commonBase == ".git" || commonBase == "." {
		commonBase = filepath.Base(filepath.Dir(gitCommonDir))
	}
	if slug := sanitizeWorktreeSlug(commonBase); slug != "" && slug != "git" {
		return slug
	}
	return "repo"
}

func sanitizeWorktreeSlug(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	lastDash := true
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	return out
}

func randomHexID(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanManagedWorktree(scanner rowScanner) (ManagedWorktree, error) {
	var (
		wt                  ManagedWorktree
		untrustedInt        int
		createdAt, lastUsed string
	)
	if err := scanner.Scan(
		&wt.ID,
		&wt.RepoRoot,
		&wt.WorktreeDir,
		&wt.Branch,
		&wt.BaseRef,
		&wt.BaseSHA,
		&wt.OriginScope,
		&wt.RelSubdir,
		&untrustedInt,
		&wt.UntrustedSource,
		&createdAt,
		&lastUsed,
	); err != nil {
		return ManagedWorktree{}, err
	}
	wt.Untrusted = untrustedInt != 0
	wt.UntrustedSource = strings.TrimSpace(wt.UntrustedSource)
	if !wt.Untrusted {
		wt.UntrustedSource = ""
	}
	wt.RepoRoot = filepath.Clean(strings.TrimSpace(wt.RepoRoot))
	wt.WorktreeDir = filepath.Clean(strings.TrimSpace(wt.WorktreeDir))
	wt.RelSubdir = strings.TrimSpace(wt.RelSubdir)
	if wt.RelSubdir != "" && wt.RelSubdir != "." {
		wt.WorkspaceDir = filepath.Join(wt.WorktreeDir, wt.RelSubdir)
	} else {
		wt.RelSubdir = ""
		wt.WorkspaceDir = wt.WorktreeDir
	}
	wt.CreatedAt, _ = agentdb.ParseTime(createdAt)
	wt.LastUsedAt, _ = agentdb.ParseTime(lastUsed)
	return wt, nil
}

func sameOrRealMatch(candClean, candReal, target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return false
	}
	targetClean := filepath.Clean(target)
	if candClean == targetClean {
		return true
	}
	if candReal != "" && candReal == targetClean {
		return true
	}
	if targetReal, err := filepath.EvalSymlinks(targetClean); err == nil {
		targetReal = filepath.Clean(targetReal)
		if targetReal == candClean || (candReal != "" && targetReal == candReal) {
			return true
		}
	}
	return false
}

func appendUniqueBlocker(list []string, code string) []string {
	for _, item := range list {
		if item == code {
			return list
		}
	}
	return append(list, code)
}

func nonEmptyLines(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

func runGit(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = defaultGitTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	fullArgs := args
	if strings.TrimSpace(dir) != "" {
		fullArgs = append([]string{"-C", dir}, args...)
	}
	res, err := gitexec.Run(runCtx, gitexec.Options{
		Args: fullArgs,
	})
	if err != nil {
		errMsg := strings.TrimSpace(res.Stderr)
		if errMsg == "" {
			errMsg = strings.TrimSpace(res.Stdout)
		}
		if errMsg != "" {
			return res.Stdout, fmt.Errorf("%w: %s", err, errMsg)
		}
		return res.Stdout, err
	}
	return res.Stdout, nil
}

// sanitizedGitEnv strips ambient GIT_* repository overrides so parent hook/worktree environments
// cannot redirect managed worktree operations, while preserving HOME/PATH and disabling prompts.
func sanitizedGitEnv() []string {
	out := make([]string, 0, len(os.Environ())+2)
	for _, kv := range gitexec.DefaultEnv() {
		k, _, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, "GIT_CONFIG_NOSYSTEM") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_CONFIG_NOSYSTEM=1")
}
