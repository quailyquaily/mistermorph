---
source: pr #103
---
# Share opt-in workspace context with canvas pages and commands

## lyric · 2026-12-18 07:20
Copied from GitHub PR #103 (quailyquaily/mistermorph), author linhui0813-byte, head branch
`feat/factory-project-board`, latest head `f49153cf3c9419f74770024f4ecd7dd49c375463`, base `master`.

The branch reworks plugin canvas context sharing to be plugin-agnostic: a manifest declares
`"capabilities": ["workspace"]` at the root, and the host passes the current topic's workspace
metadata (name/dir/source + optional local git host/repo/branch) to canvas pages through `init`,
a new `GET .../canvas/context`, and action command stdin JSON. The page matches plugins by
`git.repo` itself. This replaces the earlier hardcoded `"factory"` / `initial_repo` / `state.repos`
matching.

Build on this PR's branch (`feat/factory-project-board`), not on master: fetch the branch and do the
fix rounds there. The earlier findings below were verified against head `f49153cf3` in review.

## lyric · 2026-12-18 07:20 · fix list from review of head f49153cf3
A1 [P1] `web/console-nsh/lib/pluginCanvas.ts`: `generation` is bumped in `changeContext` for every
plugin (only early-returns when the topic is unchanged), but the two post-dispatch checks at ~438/439
(and the pre-dispatch one at 421) test `request !== generation` without a `hasWorkspace` gate. A
plugin that did not declare the `workspace` capability now gets an unfamiliar
`ok:false, code:"context_changed"` when the topic changes mid-action (master returned `ok:true` with
the new state). Gate the post-dispatch checks with `hasWorkspace && request !== generation`; keep the
pre-dispatch check for all plugins.

A2 [P2] `internal/daemonruntime/plugin_workspace.go:68-70`: when `git symbolic-ref --quiet HEAD`
fails (detached HEAD) the function returns `nil`, dropping the whole `git` field including the
already-resolved host/repo. Verified: a normal checkout returns `{github.com Group/Alpha master}`,
a detached worktree returns nil. The requirement is to omit only when it is not a git checkout or has
no unique origin. Return an empty branch string but keep host/repo.

A3 [P2] `internal/daemonruntime/plugin_workspace.go:25`: a failed query and "no workspace" both
collapse to nil; front-end `pluginCanvas.ts:~373` `.catch(() => null)` turns a transient network
error into `workspace:null`, which flows to the action stdin so the script cannot tell failure from
absence. Distinguish them.

A4 [P2] No test covers the key wiring: removing `workspaceKey`/`workspaceSaving` at
`web/console-nsh/.../WorkspacePanel.tsx:695-696` leaves the test result unchanged (verified by
mutation). Add a test that fails when this wiring is removed.

A5 [P2] `GIT_CONFIG_GLOBAL=/dev/null` also discards the user's configured `safe.directory`, so
container-mounted directories report dubious ownership. Preserve safe.directory.

P3 (notes, not blocking): a page-initiated `refresh` on topic change may get no reply; `http://` /
`git://` origins are not recognized; SSH alias hosts do not match.

Checked and found OK: command injection, credential leakage, multi-origin returning nil, out-of-order
A→B→A responses, unauthorized `/context` returning 401.
