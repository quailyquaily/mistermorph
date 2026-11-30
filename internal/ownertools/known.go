package ownertools

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

// KnownWorkspaces is the whole list workspace_list shows the agent, for the owner to manage: every
// entry, gathered, deduplicated and ordered the same way, and nothing of any one run.
func KnownWorkspaces(d Deps) ([]daemonruntime.KnownWorkspace, error) {
	d.Switch = nil
	known, err := d.knownWorkspaces()
	if err != nil {
		return nil, err
	}
	out := make([]daemonruntime.KnownWorkspace, 0, len(known))
	for _, w := range known {
		item := daemonruntime.KnownWorkspace{
			Path:       w.Path,
			Display:    w.Display,
			Exists:     w.Exists,
			LastUsed:   w.LastUsed,
			Kinds:      w.Kinds,
			TopicsMore: w.TopicsMore,
		}
		for _, topic := range w.Topics {
			item.Topics = append(item.Topics, daemonruntime.KnownWorkspaceTopic(topic))
		}
		out = append(out, item)
	}
	return out, nil
}

// RememberWorkspace adds a folder to the known workspaces, as one used now: an existing folder the
// agent may work in (the checks of workspace_use). No topic is attached to it.
func RememberWorkspace(d Deps, raw string) (daemonruntime.KnownWorkspaceChange, error) {
	var none daemonruntime.KnownWorkspaceChange
	if d.Workspaces == nil {
		return none, fmt.Errorf("workspace store is not configured")
	}
	target, err := absoluteDir(raw)
	if err != nil {
		return none, err
	}
	dir, err := workspace.ValidateDir(target, nil)
	if err != nil {
		return none, daemonruntime.BadRequest(strings.TrimSpace(err.Error()))
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return none, daemonruntime.BadRequest("workspace dir is not readable: " + dir)
	}
	if err := d.checkAllowedDir(dir, real); err != nil {
		return none, daemonruntime.BadRequest(strings.TrimSpace(err.Error()))
	}
	before, err := KnownWorkspaces(d)
	if err != nil {
		return none, err
	}
	// Known from a recent use already: it stays where it is, with the time it was really used.
	wasKnown, wasRecent := false, false
	for _, w := range before {
		if w.Path != dir {
			continue
		}
		wasKnown = true
		for _, kind := range w.Kinds {
			wasRecent = wasRecent || kind == daemonruntime.KnownWorkspaceRecent
		}
	}
	if wasRecent {
		return daemonruntime.KnownWorkspaceChange{Path: dir, Workspaces: before}, nil
	}
	if err := d.Workspaces.RecordUse(dir, d.now()); err != nil {
		return none, err
	}
	after, err := KnownWorkspaces(d)
	if err != nil {
		return none, err
	}
	return daemonruntime.KnownWorkspaceChange{Path: dir, Changed: !wasKnown, Workspaces: after}, nil
}

// ForgetWorkspace drops the recent-use record of a folder, which need not exist any more. One that is
// attached to a topic or the default stays known from there.
func ForgetWorkspace(d Deps, raw string) (daemonruntime.KnownWorkspaceChange, error) {
	var none daemonruntime.KnownWorkspaceChange
	if d.Workspaces == nil {
		return none, fmt.Errorf("workspace store is not configured")
	}
	dir, err := absoluteDir(raw)
	if err != nil {
		return none, err
	}
	dir = cleanDir(dir)
	uses, err := d.Workspaces.RecentUses(workspace.MaxRecentUses)
	if err != nil {
		return none, err
	}
	// The same folder may have been recorded in other words (a trailing slash, ~).
	var stored []string
	for _, use := range uses {
		if cleanDir(use.WorkspaceDir) == dir {
			stored = append(stored, use.WorkspaceDir)
		}
	}
	if err := d.Workspaces.ForgetUses(stored...); err != nil {
		return none, err
	}
	after, err := KnownWorkspaces(d)
	if err != nil {
		return none, err
	}
	return daemonruntime.KnownWorkspaceChange{Path: dir, Changed: len(stored) > 0, Workspaces: after}, nil
}

// absoluteDir is a path the owner named, with ~ for home: a relative one has nothing to be taken from.
func absoluteDir(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", daemonruntime.BadRequest("path is required")
	}
	dir := pathutil.ExpandHomePath(raw)
	if !filepath.IsAbs(dir) {
		return "", daemonruntime.BadRequest(fmt.Sprintf("path %q is not absolute; give the full path", raw))
	}
	return dir, nil
}
