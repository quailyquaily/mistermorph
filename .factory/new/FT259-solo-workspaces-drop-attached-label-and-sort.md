# Solo › Manage Workspaces: drop the "attached" source label, list alphabetically

## lyric · 2026-12-04 07:29

Two fixes to the Manage Workspaces list (FT221). Owner-facing wording:

1. The row's source label must never say "attached": drop the `attached` source
   from what a row shows. `default` and `recent` labels stay.
2. The list must be in alphabetical order.

Both are display-only. Neither changes the backend, what the runtime reports, nor
the Forget button.

### Verified code map (`origin/master` at `1219f9bc`)

The request's paths are approximations. The real files, with the exact spots to change:

- **The page.** `web/console-nsh/pages/solo/SoloWorkspacesPage.tsx` (not
  `pages/settings/sections/...`; there is no such file — Manage Workspaces lives under
  `pages/solo/`). It is reached from the composer's menu, not from Settings.
- **`sourcesOf`.** `SoloWorkspacesPage.tsx:25-30`. It builds the label list in priority
  order:
  ```ts
  function sourcesOf(item: KnownWorkspace) {
    const sources: string[] = [];
    if (item.isDefault) sources.push(t("solo_workspaces_source_default"));
    if (item.attached) sources.push(t("solo_workspaces_source_attached"));
    if (item.recent) sources.push(t("solo_workspaces_source_recent"));
    return sources;
  }
  ```
  A row shows only `sources()[0]` (`SoloWorkspacesPage.tsx:62`), the accessible name and
  tooltip show all of them (`:58`, `:59`), and the source view is
  `testID="solo-workspace-source-${path}"` (`:60`).
- **The item's kinds.** `web/console-nsh/pages/solo/knownWorkspaces.ts`: the
  `KnownWorkspace` interface (`:13-35`) has `attached` / `recent` / `isDefault` booleans;
  `normalizeKnownWorkspaces` (`:31-51`) sets them from `item.kinds` (`:44-46`). The list
  the runtime sends is used **in the runtime's order** (`:76`, no sort in the frontend).
- **The runtime's list.** `internal/ownertools/workspaces.go` `knownWorkspaces()`. Kinds are
  added in gather order — attached (`w.addKind(daemonruntime.KnownWorkspaceAttached)`), then
  recent, then default — and the result is sorted (about line 150):
  ```go
  sort.SliceStable(order, func(i, j int) bool {
      a, b := order[i], order[j]
      if !a.lastUsed.Equal(b.lastUsed) { return a.lastUsed.After(b.lastUsed) }
      return a.Path < b.Path
  })
  ```
  so it is most-recently-used first, path as the tie-break — **not** alphabetical by name.
- **Kinds constants.** `internal/daemonruntime/server.go:91-93`:
  `KnownWorkspaceAttached = "attached"`, `KnownWorkspaceRecent = "recent"`,
  `KnownWorkspaceDefault = "default"`.
- **Forget button.** `SoloWorkspacesPage.tsx:83-96`: it is shown only when
  `props.item.recent` (`:84`), and the confirm text uses `stays = item.isDefault ||
  item.attached` (`:97`). Neither reads the source label; do not touch them.
- **The `KnownWorkspace` fields it uses.** `knownWorkspaces.ts:13-35`:
  `path`, `display`, `exists`, `attached`, `recent`, `isDefault`, `topics`, `topicsMore`.

### Fix 1 — drop the `attached` source label

- In `sourcesOf` (`SoloWorkspacesPage.tsx:25-30`), remove only the `attached` push (`:28`).
  Keep `default` and `recent`, and keep their priority order.
- Effect: a row whose kinds include `attached` no longer shows "Attached"/"已绑定", in the
  row text, the tooltip or the accessible name.
- **Edge case — `attached` is the only source.** With the `attached` line gone, a
  workspace whose kinds are `["attached"]` alone yields an empty `sources` array, so
  `sources()[0]` is `undefined` and the `If when={sources().length > 0}` guard
  (`SoloWorkspacesPage.tsx:57`) hides the whole label view. **Chosen behaviour: show no
  label at all** — do not fall back to or substitute `recent` (that would be a lie: the
  workspace is not recent). No fallback branch, no new i18n key.
- `attached` stays on the `KnownWorkspace` object (the Forgot confirm still reads it); only
  the row's *display* changes.

### Fix 2 — alphabetical order

- Decided: **sort in the frontend**, in `normalizeKnownWorkspaces`
  (`knownWorkspaces.ts:31-51`), so the list is alphabetical wherever it is shown and the
  backend, its JSON and `workspace_list` keep their current order. Do not change
  `knownWorkspaces()` in Go: its order is a documented contract ("the same way" the agent
  gathers them, most recent first) and the `workspace_list` tool, the JSON API and its Go
  tests depend on it. Re-sorting in the page is the smaller, local change.
- **Sort key: the displayed name**, `workspaceName(item.display)` (the path's last part),
  not the raw path. Two reasons: it matches what the user sees and reads, and sorting by
  the full path would order by parent folders, which is not what "alphabetical" means to
  someone looking at the list. Tie-break identical names by the full `path` so the order is
  stable.
- **Comparison:** `Intl.Collator` with `sensitivity: "base"` and the Console's current
  locale (`currentLocale()` from `lib/i18n`), so case is ignored (`"apple"` and
  `"Apple"` sit together) and non-Latin names order by that language's rules. Build the
  collator once, not per item.
- Keep it a pure re-ordering: same items, same fields, no de-duplication added or removed.

### Language coverage

The label strings live in `web/console-nsh/lib/i18n/index.js`, all languages:
`solo_workspaces_source_attached` — en `:897`, zh `:3468`, ja `:6038`, zh-tw `:8603`,
es `:11161`, ko `:13719`, fr `:16277`. Fix 1 removes the only use of that key, so the key
becomes dead in **every** language.

- Leave the key in place (removing a key is a separate concern; `i18n-languages.test.tsx`
  requires every language to have exactly the English keys, and deleting it from only some
  tables would fail that test). If the implementer prefers to delete it, it must be
  deleted from **all seven** tables at once.
- `solo_workspaces_source_default` and `solo_workspaces_source_recent` stay, in every
  language.
- No new key is added for either fix (Fix 1's edge case shows nothing; Fix 2 is logic only).

### Acceptance criteria

Fix 1:
- No row ever shows the `attached` text: for every language, a kinds-`["attached"]`,
  `["attached","recent"]`, `["attached","default"]` or `["recent","attached","default"]`
  workspace shows "Default" / "Recent" (the highest remaining) and never "Attached"/"已绑定".
- A kinds-`["attached"]`-only workspace shows **no** source label view at all (the
  `solo-workspace-source-<path>` view is absent).
- The Forgot button still appears exactly when kinds include `recent`, and the confirm text
  is unchanged.

Fix 2:
- With workspaces `~/zebra`, `~/Apple`, `~/mango`, the printed order is `Apple`, `mango`,
  `zebra`.
- Case is ignored: `Apple` and `apple` order next to each other.
- Non-Latin names order by the active language's collation, not by code point.
- The same items, with the same `attached`/`recent`/`isDefault`/`topics` values, just
  re-ordered.

### Tests to update

- `web/console-nsh/tests/solo-workspaces.test.tsx`:
  - The "sources" expectations around lines 163-194 hard-code `["Attached"]`,
    `"Attached, Recent"`, `"Default, Attached, Recent"` and `"Attached"` for
    `/home/u/api`, `/home/u/all`, `/home/u/site`. Update them to the new behaviour
    (`api` → `Recent`; `all` → `Default`; `site` → no source view); the `forget` counts and
    the `label:` (accessible name) assertions move with them.
  - Around line 361, `["/home/u/api", "Attached"]` and `["/home/u/default", "Default"]`
    (and the `label:${stays}, Recent` checks) — update to the new top label.
  - Add one assertion that the list is alphabetical for a fixed set (e.g. the entries above
    come back `default`, `all`, … by display name), and one that a kinds-`["attached"]`-only
    entry has no `solo-workspace-source-*` view.
- `web/console-nsh/tests/soloWorkStub.ts` / fixtures: any entry used only to assert an
  "Attached" label — update, do not keep a second vocabulary.
- Run the Console's required test run `web/console-nsh/scripts/test.sh` and `nsh check`
  (the repo `test` gate has no Console step; the `rules` in `factory.toml` require the nsh
  ones).

### Out of scope

- No change to the backend ordering or to `internal/ownertools/workspaces.go`.
- No change to the Forgot behaviour, `knownWorkspaces.ts`'s `normalizeKnownWorkspaces`
  output fields, the `/workspace/known` API, or `workspace_list`.
- No removal of the `attached` kind or its constant.

### Risks / boundaries

- The only visual regression risk is the `attached`-only row: it must end **with no label**,
  not with a leftover empty view and not with `recent`.
- `Intl.Collator` with `sensitivity: "base"` can tie (`"apple"` vs `"Apple"`); the path
  tie-break keeps the order deterministic.
- Verify against `origin/master`, not a stale local branch — the file moved from
  `pages/settings/sections/` to `pages/solo/` (this item is written against `1219f9bc`).

## factory · 2026-12-04 07:31
Numbered FT259: a concurrent run had already taken FT258 for this same feature
(`.factory/new/FT258-solo-manage-workspaces-attached-label-and-alphabetical-items.md`,
pushed 07:30). Kept both; this one carries the deeper verification (exact line numbers,
the i18n keys in all seven languages, the `attached`-only edge case) and the FT258 sibling
covers the same request more briefly. The owner may drop this one if FT258 suffices.
