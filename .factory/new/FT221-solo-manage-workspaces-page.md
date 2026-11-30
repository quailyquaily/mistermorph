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
