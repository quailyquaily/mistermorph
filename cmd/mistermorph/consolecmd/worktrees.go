package consolecmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/gitexec"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

// worktreeActive reports whether any busy coder session or queued/running/pending Console task is
// operating inside worktreeDir (a recorded managed worktree root).
func (r *consoleLocalRuntime) worktreeActive(worktreeDir string) bool {
	if r == nil {
		return false
	}
	root := filepath.Clean(strings.TrimSpace(worktreeDir))
	if root == "" || root == "." {
		return false
	}
	rootReal := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		rootReal = filepath.Clean(resolved)
	}

	withinWorktree := func(candidate string) bool {
		cand := filepath.Clean(strings.TrimSpace(candidate))
		if cand == "" || cand == "." {
			return false
		}
		if cand == root || pathutil.IsWithinDir(root, cand) {
			return true
		}
		if candReal, err := filepath.EvalSymlinks(cand); err == nil {
			candReal = filepath.Clean(candReal)
			if candReal == rootReal || pathutil.IsWithinDir(rootReal, candReal) {
				return true
			}
		}
		return false
	}

	for _, cwd := range r.coderSessions.ActiveCWDs() {
		if withinWorktree(cwd) {
			return true
		}
	}
	gen := r.currentGeneration()
	if gen != nil && gen.bundle != nil && gen.bundle.taskRuntime != nil {
		for _, cwd := range gen.bundle.taskRuntime.CoderSessions.ActiveCWDs() {
			if withinWorktree(cwd) {
				return true
			}
		}
	}
	for _, wsDir := range r.activeTaskWorkspaces() {
		if withinWorktree(wsDir) {
			return true
		}
	}

	if r.store == nil {
		return false
	}
	activeTasks, err := r.store.ActiveTasks()
	if err != nil {
		// Fail closed if the shared task store cannot be read.
		return true
	}
	if len(activeTasks) == 0 {
		return false
	}

	wsStore := r.currentWorkspaceStore()
	defaultWorkspaceDir := ""
	if gen != nil && gen.reader != nil {
		defaultWorkspaceDir = strings.TrimSpace(gen.reader.GetString("workspace_dir"))
	}

	checkedTopics := map[string]bool{}
	for _, task := range activeTasks {
		topicID := strings.TrimSpace(task.TopicID)
		if topicID == "" {
			if defaultWorkspaceDir != "" && withinWorktree(defaultWorkspaceDir) {
				return true
			}
			continue
		}
		if checkedTopics[topicID] {
			continue
		}
		checkedTopics[topicID] = true
		if coder := r.topicCoderOf(topicID); coder != nil && withinWorktree(coder.WorkspaceDir) {
			return true
		}
		if wsStore != nil {
			if attached, lookErr := workspace.LookupWorkspaceDir(wsStore, buildConsoleConversationKey(topicID)); lookErr == nil && withinWorktree(attached) {
				return true
			}
		}
		if res, wsErr := r.workspaceForTopic(context.Background(), topicID, defaultWorkspaceDir); wsErr == nil && withinWorktree(res.WorkspaceDir) {
			return true
		}
	}
	return false
}

func (r *consoleLocalRuntime) listManagedWorktrees(ctx context.Context) ([]daemonruntime.ManagedWorktree, error) {
	ctx = gitexec.WithPriority(ctx, gitexec.PriorityBackground)
	store := r.currentWorkspaceStore()
	if store == nil {
		return nil, fmt.Errorf("workspace store is not configured")
	}
	items, err := store.ListWorktrees()
	if err != nil {
		return nil, err
	}
	out := make([]daemonruntime.ManagedWorktree, 0, len(items))
	for _, wt := range items {
		entry := daemonruntimeManagedWorktree(wt)
		insp, inspErr := store.InspectWorktree(ctx, wt.ID)
		if inspErr != nil {
			entry.Warnings = append(entry.Warnings, inspErr.Error())
			entry.Blockers = []string{workspace.BlockerGitUnknown}
		} else {
			converted := daemonruntimeWorktreeInspection(insp)
			entry.Inspection = &converted
			if len(insp.Blockers) > 0 {
				entry.Blockers = append([]string(nil), insp.Blockers...)
			}
			if len(insp.Warnings) > 0 {
				entry.Warnings = append(entry.Warnings, insp.Warnings...)
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

func (r *consoleLocalRuntime) createManagedWorktree(ctx context.Context, req daemonruntime.CreateWorktreeRequest) (daemonruntime.ManagedWorktree, error) {
	store := r.currentWorkspaceStore()
	if store == nil {
		return daemonruntime.ManagedWorktree{}, fmt.Errorf("workspace store is not configured")
	}
	dir, err := workspace.ValidateDir(req.WorkspaceDir, nil)
	if err != nil {
		return daemonruntime.ManagedWorktree{}, daemonruntime.BadRequest(strings.TrimSpace(err.Error()))
	}
	created, err := store.CreateWorktree(ctx, workspace.CreateWorktreeOptions{
		SourceDir:       dir,
		BaseRef:         req.BaseRef,
		OriginScope:     "runtime:http",
		Title:           req.Title,
		Untrusted:       req.Untrusted,
		UntrustedSource: req.UntrustedSource,
	})
	if err != nil {
		if isClientWorktreeCreateError(err) {
			return daemonruntime.ManagedWorktree{}, daemonruntime.BadRequest(strings.TrimSpace(err.Error()))
		}
		return daemonruntime.ManagedWorktree{}, err
	}
	return daemonruntimeManagedWorktree(created), nil
}

func (r *consoleLocalRuntime) trustManagedWorktree(ctx context.Context, id string) (daemonruntime.ManagedWorktree, error) {
	store := r.currentWorkspaceStore()
	if store == nil {
		return daemonruntime.ManagedWorktree{}, fmt.Errorf("workspace store is not configured")
	}
	updated, err := store.TrustWorktree(ctx, id)
	if err != nil {
		var blockerErr *workspace.WorktreeBlockerError
		if errors.As(err, &blockerErr) {
			if blockerErr.NotFound {
				return daemonruntime.ManagedWorktree{}, daemonruntime.NotFound(strings.TrimSpace(blockerErr.Error()))
			}
			return daemonruntime.ManagedWorktree{}, fmt.Errorf("%w: %s", daemonruntime.ErrWorktreeBlocked, strings.TrimSpace(blockerErr.Error()))
		}
		return daemonruntime.ManagedWorktree{}, err
	}
	return daemonruntimeManagedWorktree(updated), nil
}

func (r *consoleLocalRuntime) removeManagedWorktree(ctx context.Context, id string, force bool) error {
	store := r.currentWorkspaceStore()
	if store == nil {
		return fmt.Errorf("workspace store is not configured")
	}
	err := store.RemoveWorktree(ctx, id, workspace.RemoveWorktreeOptions{
		Force:       force,
		ActiveCheck: r.worktreeActive,
	})
	if err == nil {
		return nil
	}
	var blockerErr *workspace.WorktreeBlockerError
	if errors.As(err, &blockerErr) {
		if blockerErr.NotFound {
			return daemonruntime.BadRequest(strings.TrimSpace(blockerErr.Error()))
		}
		return fmt.Errorf("%w: %s", daemonruntime.ErrWorktreeBlocked, strings.TrimSpace(blockerErr.Error()))
	}
	return err
}

func isClientWorktreeCreateError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "not inside a git working tree") ||
		strings.Contains(msg, "resolve base ref") ||
		strings.Contains(msg, "invalid base ref") ||
		strings.Contains(msg, "invalid branch") ||
		strings.Contains(msg, "workspace dir")
}

func daemonruntimeManagedWorktree(wt workspace.ManagedWorktree) daemonruntime.ManagedWorktree {
	formatTS := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	var warnings []string
	if len(wt.Warnings) > 0 {
		warnings = append([]string(nil), wt.Warnings...)
	}
	return daemonruntime.ManagedWorktree{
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
		CreatedAt:       formatTS(wt.CreatedAt),
		LastUsedAt:      formatTS(wt.LastUsedAt),
		Warnings:        warnings,
	}
}

func daemonruntimeWorktreeInspection(insp workspace.WorktreeInspection) daemonruntime.WorktreeInspection {
	nonNil := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return append([]string(nil), s...)
	}
	var warnings []string
	if len(insp.Warnings) > 0 {
		warnings = append([]string(nil), insp.Warnings...)
	}
	return daemonruntime.WorktreeInspection{
		ID:              insp.ID,
		RepoRoot:        insp.RepoRoot,
		WorktreeDir:     insp.WorktreeDir,
		WorkspaceDir:    insp.WorkspaceDir,
		RelSubdir:       insp.RelSubdir,
		Branch:          insp.Branch,
		BaseRef:         insp.BaseRef,
		BaseSHA:         insp.BaseSHA,
		OriginScope:     insp.OriginScope,
		Untrusted:       insp.Untrusted,
		UntrustedSource: insp.UntrustedSource,
		DirtyFiles:      nonNil(insp.DirtyFiles),
		DirtyCount:      insp.DirtyCount,
		UnpushedCount:   insp.UnpushedCount,
		UnpushedCommits: nonNil(insp.UnpushedCommits),
		BehindBaseCount: insp.BehindBaseCount,
		BaseSubjects:    nonNil(insp.BaseSubjects),
		GitLocked:       insp.GitLocked,
		Blockers:        nonNil(insp.Blockers),
		Warnings:        warnings,
	}
}
