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
