# Solo Manage workspaces: drop the `attached` source label, and put the items in alphabetical order

## lyric · 2026-12-04 07:30

Two small changes to the Manage workspaces page (`web/console-nsh/pages/solo/SoloWorkspacesPage.tsx`),
and nowhere else.

### Current state (verified against `origin/master` at `1219f9bc`)

Every row draws one source word — the one that says most — from `sourcesOf(item)`:

- `pages/solo/SoloWorkspacesPage.tsx:25-31` — `sourcesOf` pushes `default`, then `attached`,
  then `recent`, in that order.
- `pages/solo/SoloWorkspacesPage.tsx:54-64` — the row shows `sources()[0]` (with the whole set in the
  tooltip/accessible name). So an `attached`-only workspace reads "Attached".
- The X (Forget) button is drawn only on a recent row: `pages/solo/SoloWorkspacesPage.tsx:80-92`
  (`<If when={props.item.recent}>`). It never looks at `attached`.

The list itself is the runtime's order, kept as sent:

- `pages/solo/knownWorkspaces.ts:31-52` — `normalizeKnownWorkspaces` dedups by path and preserves the
  raw order (`// The list as the runtime sends it: in its order`).
- Backend order: `internal/ownertools/workspaces.go:141-147` — `sort.SliceStable` by last use desc,
  then path. The page renders `known.items()` unchanged (`SoloWorkspacesPage.tsx:247`).
- kinds constants: `internal/daemonruntime/server.go:91-93` (`attached` / `recent` / `default`).
- The zh label: `lib/i18n/index.js:3468` — `solo_workspaces_source_attached: "已绑定"` (en `:897`).

### Expected

**(a) No `attached` source word.** A row's displayed source is no longer "Attached". Drop `attached`
from the set `sourcesOf` builds, so only `default` and `recent` remain; the row keeps its existing
behavior (first word shown, full set in tooltip/accessible name). An `attached`-only workspace then
shows no source word at all — that is the point. This is a display change only:

- Do **not** touch the runtime, `KnownWorkspace`, `normalizeKnownWorkspaces` parsing, `kinds`, or the
  `kinds.includes("attached")` mapping.
- Do **not** touch the X (Forget) button: whether it shows stays keyed on `recent` alone
  (`SoloWorkspacesPage.tsx:80`), which already ignores `attached`. No change to `known.forget`.
- The `solo_workspaces_source_attached` key may stay in `lib/i18n/index.js` (now unused) — do not
  churn the other languages for it.

**(b) Items in alphabetical order.** The list is sorted by display name, case-insensitive and
locale-aware: `a.display.localeCompare(b.display, ..., { sensitivity: "base" })` (or the repo's
equivalent). Do it at display time (a sorted view of `known.items()` in the page), keeping
`normalizeKnownWorkspaces` as the runtime order; do not change the backend sort. Two workspaces whose
names differ only in case treat as equal, then fall back to the path so the order is stable.

### Acceptance criteria

- A row whose only source is `attached` shows no source word; a `default` or `recent` row still shows
  its word as today; a `default`+`recent` row shows "Default".
- The X button still appears exactly on rows whose `kinds` include `recent` — no change with this work.
- Rows are in alphabetical order of the display name regardless of the runtime order; the order is
  locale-aware and case-insensitive ("`~/api`" and "`~/Api`" are adjacent); the same list renders the
  same order on every open.
- Nothing outside `web/console-nsh` changes; the backend order and payload are untouched.

### Regression / visual tests

- Update `web/console-nsh/tests/solo-workspaces.test.tsx`:
  - the test at :160-195 asserts "every entry in the runtime's order" and expects `Attached` for
    attached rows — rewrite it to the alphabetical order, and drop the `Attached` expectation so an
    attached-only row asserts no source word;
  - the hover/label assertions at :189-190 ("Attached, Recent") need the new set.
- Add a test for the sort: a runtime list in non-alphabetical order renders alphabetically, and
  case-insensitive equality falls back to path.
- Run the Console's required run `web/console-nsh/scripts/test.sh` and `nsh check`; the repo `test`
  gate is unaffected (no Go change below the UI).

### Risks / boundaries

- Only the display layer. If a row's source word is also used as an accessible name/tooltip, keep those
  consistent with what is now shown so a reader is not told "Attached" when no word is drawn.
- No i18n churn beyond what is already there: if `solo_workspaces_source_attached` becomes unused, its
  removal is out of scope unless the owner asks.
- Do not reorder or dedup in `normalizeKnownWorkspaces`; the sort is the page's, not the data's.
