---
branch: factory/FT239-solo-manage-workspaces-quieter-rework
round: 1
---
# Solo Manage workspaces page: quieter, and a rework of its design

## lyric · 2026-12-02 00:28
new UI request:
Manage workspaces page, should be quieter. 
And the design needs to rework. Please add to new/

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- The Solo **Manage workspaces** page (`web/console-nsh/pages/solo/SoloWorkspacesPage.tsx`, shipped as FT221) should read **quieter**: less visual noise per row and around the list, fewer competing tones/labels, so the list itself is what the eye lands on.
- Its **design needs a rework**, not just a tweak. "rework" lets the coder restructure the page's layout and row composition rather than restyle in place; the concrete arrangement is the coder's to decide and to note. Keep it consistent with the console's existing conventions (`Page` / `PageTitle` / `BackButton` / `Badge` / `Button` / `EmptyState` in `components/ui.tsx`, list rows as other console pages build them).

### What reads as noisy today (for the coder)
- Each row (`WorkspaceRow`) carries: a `PhCube` icon, the workspace name, up to several source `Badge`s (`Default` / `Attached` / `Recent` / `Unavailable`) all shown at once, the full path on its own line in mono, a "Attached to …" topics line, and a `Forget` plain button — often four or five signals stacked in one row.
- Above the list: `solo_workspaces_note` (a two-sentence paragraph), then status blocks (`loading` spinner + text, error + retry, empty state). The note and the badges do a lot of explaining.
- The header pairs a `BackButton` + title with a primary "Add workspace" action; on mobile the action becomes icon-only.
- Rework candidates the coder may choose among (not a mandate): collapse the badge set to a single source indicator, move path/topics into a secondary/tooltip or a reveal, drop or shorten the standing note, use lighter row separators/smaller type, and let the primary `Add` action own the top. The coder decides and records the choice.

### Scope
- The Manage workspaces page's presentation: header, standing note, row composition, badge/source treatment, and the list/empty/loading/error states as they read.
- Keep all existing behaviour intact: the endpoint-scoped list, load/retry, add via the existing `WorkspaceDirPickerDialog`, forget-recent-only semantics and its wording, the "unsupported" state, direct navigation/refresh, history back and Solo fallback, draft/endpoint preservation (FT221's review notes on drafts and in-flight sending are out of scope here).
- Not the composer's "Manage workspaces" menu entry (`ChatComposer.tsx`), not FT233/FT234 (Models page), not this task's own no-op states.

### Checks
1. The page reads quieter: fewer simultaneous signals per row, one clear place for the workspace name and one for its source; no information required by FT221 (name, path, source, availability, topics, forget-recent affordance, add) is lost, only its presentation changes.
2. Loading, empty (`solo-workspaces-empty`), failed/unsupported + retry (`solo-workspaces-retry`) and ready states still render; `testID`s used by `tests/solo-workspaces.test.tsx` keep working or are updated with the tests.
3. Add and forget still work end to end; the confirm dialogs keep their wording.
4. Desktop and narrow mobile both look intentional and nothing overflows or overlaps; long paths stay readable.
5. `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass; update the affected tests.

Intake only: no product code changed, nothing built or run.

## factory · plan · 2026-12-02 05:33
**Behaviour.** The page keeps every fact FT221 shows, restructured so one row carries few signals:
- Header: `BackButton` + `PageTitle`; the primary Add action keeps the top-right (icon-only on mobile), unchanged.
- The standing note (`solo_workspaces_note`, the two-sentence paragraph) is dropped from the body. The page must not lean on a paragraph to explain badges.
- Each row shows, in one place: the workspace name (primary text) and a single source indicator (one word, not up to four), the path quietly on its own line, and the attached-topics as a quiet secondary line only when present; the Forget affordance stays on recent rows only.
- Status blocks (loading/empty/error+retry) stay as they are in behaviour and read quieter.

**Scope.** Only `web/console-nsh/pages/solo/SoloWorkspacesPage.tsx` (plus i18n and tests). No behaviour change: the endpoint-scoped list, load/retry, add via `WorkspaceDirPickerDialog`, forget-recent-only semantics and wording, unsupported state, direct navigation/refresh, history back and Solo fallback all stay.

**Decisions.** Keep every existing `testID`. Collapse the source set to one word (Default > Attached > Recent), the full set in its tooltip/accessible name. Keep the list in the runtime's order.

## factory · 2026-12-02 05:33
Built `f32ec9b4` on `factory/FT239-solo-manage-workspaces-quieter-rework` (pushed).

What changed (only `web/console-nsh/pages/solo/SoloWorkspacesPage.tsx`, `lib/i18n/index.js`, `tests/solo-workspaces.test.tsx`):
- A row: the workspace name, with one muted word for its source across from it (all sources in the word's tooltip and accessible name). The full path below, wrapping as needed. A third line only where there is any: "Unavailable" in the warning colour and the topics.
- Removed: the row's cube icon, all badges, and the standing note.
- The Forget affordance is an icon button (PhX) on recent rows only; its tooltip/accessible name is still `solo_workspaces_forget_label`.
- Loading now shows only the spinner (its text is the accessible name). Topics wording changed from "Attached to X" to "Topics: X" (en/zh/ja) so it does not repeat the source word.
- Unchanged: header, Add, confirm dialogs, list order, load/retry and Back behaviour, and every existing `testID`.

Decisions: source word picks Default > Attached > Recent; "Unavailable" stays visible as text (phones have no hover); the standing note was dropped in all three languages.

Installs: none.

Tests: `gofmt`, `go vet`, `go test ./...` pass; `nsh check` passes; `tests/solo-workspaces.test.tsx` passes 24/24. `web/console-nsh/scripts/test.sh`: 11 of 220 files fail, all on this machine without the change too (`todo-calendar` fails in JST; several `tests/web/*` Chrome files fail to open Chrome, a socket-path/abort issue). `chat-attachments` fails only on the deep `TMPDIR` path and passes on a short one, on base as well.

Not checked: a real Android/iOS device or the desktop app; the page against a live agent.

## factory · review · 2026-12-02 05:44
head: f32ec9b4844248924f3d82b1abd8aa638e585aca
verdict: pass
notes:
- [P3] the row's source word (and the loading label) is an accessible name on a role-less, un-tabbable view (same pattern as ChatSoloThread/SoloRows); a real screen reader was not tested, and the tooltip is unreachable by keyboard.

## factory · 2026-12-02 07:05
merged into `master` at `61d78e09` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
