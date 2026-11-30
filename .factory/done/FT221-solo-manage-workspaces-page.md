---
branch: factory/FT221-solo-manage-workspaces-page
round: 1
---
# Solo: replace Attach Workspace with a dedicated Manage workspaces page

## factory · 2026-11-30 17:24

Owner request, quoted verbatim:
> In Solo mode, remove 'Attach workspace' from the composer '+' popup. Replace it with 'Manage workspaces', which opens a new dedicated page for managing current workspaces.

The following requirements and acceptance checks clarify that request; they are not additional owner quotes.

### Requested behavior and scope
- In the Solo composer '+' popup, replace the Attach Workspace item with Manage workspaces (English label; translate through the existing localization system). It opens a dedicated navigable page, not the existing attachment picker relabeled as management. Preserve file upload and other unrelated menu actions.
- The page lists the selected runtime endpoint's currently known workspaces and offers focused management of that list. A known workspace is not the same thing as the directory attached to the current topic or selected for its next message. Simply opening the page, selecting a row or returning must not attach/detach a topic workspace, change the pending message workspace, switch a running task's directory, or submit a message.
- Reuse existing workspace knowledge: live topic attachments, the configured default and runtime recent uses, deduplicated by the existing path rules. Show a readable name and identifiable path; distinguish default/attached/recent sources and unavailable directories using existing data. Do not invent a durable global 'current workspace' from task-local workspace_use state. Reuse existing ordering and make the full list reachable rather than silently truncating it at a tool's default limit.
- Provide an explicit Add workspace action using the existing directory-selection capabilities and validation to remember a selected directory for future workspace discovery, without attaching it to Solo or creating a dummy topic. Reuse the picker, including its supported remote/runtime browsing behavior; do not substitute the client machine's filesystem for a remote runtime's.
- Allow forgetting a remembered/recent entry, with wording that makes clear this removes a list/history reference, not files. An attached/default workspace remains discoverable from those sources: do not offer misleading 'remove workspace' behavior that silently detaches topics or changes configuration. Limit mutations to list membership/recent records; do not add filesystem deletion/moving, workspace renaming, Git/repository creation, default-workspace editing, or task migration.
- Reuse existing storage and workspace services where possible. If a small authenticated endpoint/service extension is necessary to expose the existing known-workspace list or remember/forget recent entries, scope it to that capability and keep existing path/access checks. Browser-local picker recents alone are not the runtime's complete known-workspace list and must not be presented as such; do not leak or merge paths across runtime endpoints.
- Preserve ordinary non-Solo composer attachment behavior and topic workspace controls. Use the application's actual Solo-mode/topic distinction, including the Solo landing state; do not accidentally replace menus in ordinary topics merely because Solo navigation is available.

### Navigation and state
- Use the existing endpoint-scoped routing/page conventions; the page supports refresh/direct navigation under normal setup/auth/endpoint guards. Provide a clear Back action to the originating Solo conversation/dashboard. Browser/native history back should behave normally, with a Solo fallback when there is no in-app history.
- Preserve the Solo draft text, files, pending workspace and selected endpoint across the round trip. Close the '+' popup on navigation. Switching endpoint or leaving the page must not let a late response overwrite another endpoint's workspace list or apply a mutation there.
- Show initial loading explicitly, not as an empty list. Show a useful empty state with Add workspace available after a successful empty response. Failed list loads show a visible error and Retry. Unavailable directories remain identifiable rather than silently vanishing.
- While a list mutation is pending, prevent duplicate/conflicting submissions. Failed add/forget operations display an actionable error and do not falsely report success or discard the valid list/selection; successful operations refresh/update the authoritative list and survive reopening the page. Returning/back does not depend on a successful network request.

### Evidence to recheck on the implementation base
Read-only inspection of origin/master f170616e:
- web/console-nsh/pages/chat/ChatPage.tsx passes chat_composer_add_workspace and onAttach -> openWorkspaceBrowser({ pending: true }) into the shared ChatComposer. ChatComposer.tsx constructs the '+' menu. chatController.ts attachWorkspace either sets pendingWorkspaceDir or writes a topic attachment through PUT /workspace; DELETE /workspace detaches a topic. These are not list-management operations.
- components/shared/WorkspaceDirPickerDialog.tsx browses the selected runtime, supports directory creation and conditionally a native local picker. lib/core/recent-workspace-dirs.js keeps a browser-local, shared Chat/TODO picker history capped at 32; this is distinct from runtime known workspaces.
- internal/ownertools/workspaces.go knownWorkspaces gathers live Console topic attachments, runtime recent uses and the configured default; its workspace_list tool is read-only, defaults to 20 and caps at 50, and includes task-local flags only when a run switch exists. Do not assume this is already a public list-management HTTP API.
- lib/router.ts has endpoint-scoped chat and Solo overview routes, but no dedicated workspace-management page found. Recheck current routing and data services before implementation rather than hard-coding these line numbers.
- Checked existing board items across all lifecycle folders. FT154 concerns picker/tabs, FT185 cross-topic/workspace agent tools, FT194/FT196 approval behavior and FT195 attachment drops; none requests this dedicated management page. Keep those delivered capabilities intact.

### Acceptance / regression coverage
- Solo '+' contains Manage workspaces and no Attach Workspace; activating it opens the dedicated page. Cover Solo landing and established Solo conversation, and verify ordinary non-Solo attachment menus and unrelated upload actions remain unchanged.
- Seed default, attached and recently used workspaces, overlapping paths, unavailable directories and enough entries to exceed default list limits. Check correct endpoint, deduplication, paths/source information, ordering and access to all entries. Do not fabricate task-local current flags.
- Add a valid directory and reopen: it is discoverable without any topic attachment or submitted message. Check duplicate add, invalid/inaccessible path, pending mutation, failure/retry and persistence. Forget a recent-only entry without deleting files; forgetting recent metadata must not remove an independently attached/default entry or alter its source.
- Check loading, empty, failed list load/retry, mutation errors, endpoint changes and stale responses. Verify draft/files/pending workspace and topic attachments remain unchanged after entry, list actions and back navigation; cover page refresh/direct entry and no-history fallback.
- Check desktop and narrow mobile layouts, readable long paths, keyboard access/focus and accessible action labels using existing UI conventions. These are future acceptance requirements, not a claim of manual testing during request creation.

Request only now: no product implementation, build, review, ship or deploy in this task.

## factory · plan · 2026-11-30 21:07

Behaviour: Solo landing and established Solo conversations replace + Attach workspace with Manage workspaces; ordinary attachment/upload stay unchanged. Dedicated endpoint-scoped management page supports auth/setup guards, direct navigation/refresh, history back and Solo fallback. Preserve drafts/files/pending workspace/endpoint without attaching or submitting. Load authoritative runtime known list (live attachments/default/runtime recents), deduplicated/sorted by existing rules, all entries not tool limit; identify sources and missing directories, omit task-local flags. Explicit Add reuses existing remote-aware picker/validation and persists recent knowledge only. Forget removes recent metadata only, leaving files/default/attachments intact. Distinguish loading/empty/error/retry; serialize mutations, preserve valid data on failure, reject stale responses across endpoints. Back never depends on network.
Scope: Shared aggregation/storage where practical; narrow authenticated runtime HTTP/service/proxy extensions; dedicated nsh page/router/composer/localization and tests. No filesystem deletion/rename/default editing/topic migration/dummy topics. Browser picker recents are not the runtime known list.
Decisions: Reuse SQLite workspace recent store; share existing aggregation/path normalization/order rather than duplicate divergent implementations. Allow forget only for recent metadata, explain retained attached/default sources. Preserve controller drafts explicitly if routing unmounts them. Use existing page/picker/layout conventions.
Checking: Backend list/auth/>50 entries/dedup/order/sources/unavailable/persistence/forget/invalid path tests; UI Solo landing/conversation/ordinary menus, endpoint isolation/stale responses, loading/empty/error/retry/pending failures, direct navigation/back/draft/files/pending workspace tests. Required Go checks plus nsh check and Console parallel test script; report unperformed desktop/mobile/keyboard checks honestly.

## factory · 2026-11-30 21:07

Implemented and pushed dedicated endpoint-scoped Solo workspace management page, authenticated runtime known-workspace list/add/forget API, shared aggregation/recent persistence, localization, draft retention, routing and regression tests. Ordinary topic attachments preserved. Head: 93feec7c; three focused commits.

Decisions: actual _solo topic distinction; existing 100-record recent cap; duplicate add preserves last-used timestamp; forget removes recent metadata only, retaining attached/default sources. Browser-local history is not authoritative.

Checks: manager independently passed gofmt, go vet ./... and go test ./... at final head. Coder passed nsh check (0.6.0), Console scripts/test.sh (204 files, zero final failures). chat-attachments and memories initially failed concurrently, passed isolated reruns and 3 additional isolated runs; memories not checked on base. Chrome stub API manual checks: desktop/mobile/320pt layouts, back/direct entry/reload, text drafts, add/forget dialog, desktop keyboard order. Not checked against real runtime/remote runtime/devices/desktop app/screen reader/dark theme. Files/pending workspace round trip automated only. Focus after forgetting unverified; phone dialog Escape left focus on body; largest-font narrow title fades.

Install: playwright-core 1.56.1 task-local browser-test tool, removed with temporary folder. Written outside dir: coder CLI persistent memory files (ft221-manage-workspaces.md, MEMORY.md); harness /tmp/claude-995 plus any observed candidates tracked for owner-confirmed clean. No external paths deleted. No ship/tag/deploy.

## factory · review · 2026-11-30 21:24
head: 93feec7c8c17bb7aeb67a82d647a03672a90fe4a
verdict: pass
notes:
- [P3] web/console-nsh/lib/logout.ts:25 (composerDrafts.ts:47 / pages/login/ServerDialog.tsx): a retained Solo draft is keyed only by endpoint ref. On phone, upload console/report.pdf on server A, open Manage workspaces, expire session, switch server on login, log in and Back/Send: the reference is submitted to server B with the same ep_console_local ref. Clear kept drafts when server changes or include server origin in the key; same-server login should retain drafts. Pending workspace shares the object but was checked by code reading only.
- [P3] web/console-nsh/pages/chat/chatController.ts:571: shared files/workspace outlive a controller but sending state does not. With POST 1 pending for f1.png and a workspace, browser Forward to management then Back enables a new composer that can send the same attachment/workspace again; if f2 is attached before POST 1 completes, its completion clears f2 too. Retain the in-flight claim and remove only submitted item IDs/workspace on success.

Claude Code reviewed all 26 changed files/hunks against master f170616e. No P0/P1/P2 findings; no worktree changes or commits. Required gofmt, go vet ./... and go test ./... passed (172 packages); nsh check 0.6.0 passed; Console scripts/test.sh passed all 204 files without retries (including 6 Chrome files). Extra node lib tests: 349/350; a task's thread record also fails on base and is pre-existing, not a new P1. Scripted tests used isolated HOME/cache directories; Chrome used a relative TMPDIR pointing to the same run directory due to socket path length.

No unpinned installs. Auth, path checks, bounded input, SQL, recent-only forget, endpoint/stale response isolation and source aggregation reviewed. Not checked on real/remote runtimes, devices, desktop app, screen reader, dark theme, race detector or concurrent add/forget; focus after Forget/Escape remains unverified. Paste/drop in progress while navigating may be dropped (code reading only). CLI harness writes outside run directory to its session results and /tmp/claude-995; tracked for owner-confirmed clean, not deleted. Moved review/ → ready/ under factory policy (only P0/P1 block); nothing merged, tagged or deployed.

## factory · 2026-12-01 00:03
Shipped on the owner's word ("ship the ready/ items").
- Merge commit 9c92d764 on master; tag v0.3.155, pushed with master (head 1a2bffe5).
- One conflict, in web/console-nsh/pages/chat/chatController.ts: FT221 adds soloConversation and openSoloWorkspaces beside openSoloOverview, whose comment FT218 had changed. Resolved in the merge commit keeping both: FT221's two additions, and FT218's comment (the overview no longer takes a selection). Its own tests passed after the merge (tests/solo-workspaces.test.tsx; go vet and go test of consolecmd, daemonruntime, ownertools, workspace).
- On the merged master with all six items (FT217, FT218, FT219, FT220, FT221, FT223): gofmt, go vet ./... and go test ./... passed (172 packages); nsh check passed; the Console's scripts/test.sh passed, Chrome included (214 files, 0 failed, 500s).
- Linked issues and PRs: none, so nothing to close. Branch kept (clean is not in ship). No installs.
- The review's two P3 notes stay open (a retained Solo draft keyed only by endpoint ref; shared files outliving a controller's sending state).
- Moved ready/ → done/.
