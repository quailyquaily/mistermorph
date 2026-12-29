---
branch: factory/FT388-canvas-tab-remove-blue-ring-unselected-grayscale
round: 1
---
# Console Canvas tabs: remove the selected blue ring and render unselected plugin logos in grayscale

## factory · 2026-12-29 21:56

Requested by the owner to refine the Canvas plugin tab bar introduced in `FT385`:

- Drop the `2pt` blue selection ring (`group-selected:border-blue`) around the selected Canvas tab's circular plugin logo.
- Distinguish active vs inactive Canvas plugin tabs by rendering **unselected** plugin tab logos in **grayscale** (and slightly dimmed so monochrome logos and no-logo puzzle fallbacks also remain clearly distinguishable), while the **selected** plugin tab renders in its natural full color at full opacity with no blue ring around it.

### Current behaviour on `origin/master` (`19f4f9bc1`)

1. `web/console-nsh/components/shared/HeadTabs.tsx:53-71` defines `HEAD_TAB_RING_CIRCLE_CLASS` (`headTabCircleClass("md", true)`) for `HeadTab.ringOnly` tabs:
   - `border-2 border-transparent group-hover:border-line group-active:border-line group-selected:border-blue group-focus-visible:border-foreground`
   - When a topic has only one attached plugin Canvas (or on whichever tab is active), `group-selected:border-blue` permanently draws a bright `2pt` blue border around the plugin's circular logo.
2. `web/console-nsh/pages/chat/WorkspacePanel.tsx:654-674` (`CanvasPanel`) renders each plugin tab with `ringOnly: true` and `CANVAS_TAB_LOGO_SIZE = 34` (`shape="circle"`), ignoring `selected` inside `renderIcon: ({ onLayout }) => (...)` so selected and unselected plugin logos look identical except for that outer blue border (and the subtle bottom hairline sag `HeadTabsRule`).
3. `web/console-nsh/.nsh/types/nsh/types.d.ts:357-358` confirms `nsh` (`0.10.1`) natively supports `ViewStyle.filter` (`"grayscale(1)"` / `"none"`) across Web and native targets alongside `opacity`.

### What to build

1. **Remove the blue selection ring on Canvas plugin tabs (`web/console-nsh/components/shared/HeadTabs.tsx`)**:
   - Update `HeadTab.ringOnly` / `HEAD_TAB_RING_CIRCLE_CLASS` (or rename/replace with a fill-free logo tab mode) so a selected Canvas plugin tab draws **no blue border** (`group-selected:border-blue` removed) and no background tint (`group-selected:bg-blue/12` stays omitted so nothing bleeds under the circular logo).
   - Keep the `38pt` tab circle geometry, subtle pointer feedback on unselected hover/press if appropriate (without adding a ring to the selected tab at rest), and keyboard `:focus-visible` ring (`group-focus-visible:border-blue`, matching `HEAD_TAB_CIRCLE_CLASS` now that `group-selected:border-blue` is gone) so WAI-ARIA keyboard navigation remains clearly visible.
   - Leave standard non-Canvas `HeadTabs` (`HEAD_TAB_CIRCLE_CLASS` used on Contacts, Jobs, etc.) completely unchanged.

2. **Render unselected Canvas plugin tab logos in grayscale (`web/console-nsh/pages/chat/WorkspacePanel.tsx` and/or `PluginLogo.tsx`)**:
   - Use `selected` in `CanvasPanel`'s `renderIcon: ({ selected, onLayout }) => ...`:
     - **Selected (`selected() === true`)**: natural full color (`filter: "none"` / no filter) and full opacity (`1`). Now that the `2pt` permanent selection ring is gone, check whether `CANVAS_TAB_LOGO_SIZE` stays `34` inside the `38pt` circle (preserving room for the `2pt` keyboard `group-focus-visible:border-blue` / hover ring without clipping) and keep `PluginLogo`'s subtle `border-line` inner hairline intact.
     - **Unselected (`selected() === false`)**: apply `filter: "grayscale(1)"` (via `nsh`'s `ViewStyle.filter` / class) paired with muted resting opacity (e.g. ~`0.55`–`0.65`, lifting slightly on `group-hover` / `group-active` so hovering an inactive tab feels responsive). Pairing `grayscale(1)` with muted opacity guarantees clear visual separation both for colorful plugin logos and for monochrome black-and-white logos or no-logo `PhPuzzlePiece` fallbacks.

3. **Update tests (`web/console-nsh/tests/canvas-tab-logo.test.tsx` and `tests/plugin-canvas.test.tsx`)**:
   - Update `tests/canvas-tab-logo.test.tsx` to assert:
     - Canvas plugin tab circles never include `group-selected:border-blue` or `group-selected:bg-blue/12`, while preserving `group-focus-visible:border-blue` for keyboard focus and leaving `HEAD_TAB_CIRCLE_CLASS` unchanged.
     - Selected vs unselected Canvas tab logo rendering applies `grayscale(1)` (and muted opacity) when unselected and full color / full opacity when selected.
   - Run `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`, plus the repository's `test` command.

## factory · plan · 2026-12-29 22:15

Behaviour: a selected Canvas plugin tab draws no blue ring at rest and its logo keeps natural colour at opacity 1; an unselected Canvas tab's logo — image and `PhPuzzlePiece` fallback alike — is `grayscale(1)` at opacity 0.6, so monochrome logos and no-logo fallbacks still read as unselected. Keyboard focus keeps a clear ring. Non-Canvas `HeadTabs` are unchanged. No plugins means no tabs (unchanged); a logo that has not decoded or has failed uses the same fallback, quieted the same way; a single plugin tab is the selected, full-colour, no-ring case.

Design: `HeadTabs.tsx` owns the ring-only circle: remove `group-selected:border-blue`, change `group-focus-visible:border-foreground` to `group-focus-visible:border-blue` (as requested, matching `HEAD_TAB_CIRCLE_CLASS`), keep the 2pt transparent geometry, hover/press line and no tint or fill in any state; `HEAD_TAB_CIRCLE_CLASS` is untouched. `WorkspacePanel.tsx`'s `CanvasPanel` owns selected state via `renderIcon`'s `selected` and passes a style to `PluginLogo`, which gains a minimal optional `style` prop merged into its root view in both branches so image and fallback are filtered together. `CANVAS_TAB_LOGO_SIZE` stays 34 inside the 38pt circle and `PluginLogo`'s `border-line` hairline stays. Invariants: no `group-selected:*` and no background on a ring-only circle; selection is told by the logo itself, not by the circle.

Scope: `HeadTabs.tsx`, `WorkspacePanel.tsx`, `PluginLogo.tsx`, `tests/canvas-tab-logo.test.tsx` and `tests/plugin-canvas.test.tsx` only. Out: standard `HeadTabs`, other `PluginLogo` callers, geometry, docs.

Decisions: resting unselected opacity 0.6 with `grayscale(1)` via root style (covers the fallback); hover opacity lift omitted because it would fight the style opacity; small pure helper `canvasTabLogoStyle(selected)` in `WorkspacePanel.tsx` so the selected/unselected styles are testable headlessly; logo size kept at 34.

Checking: `canvas-tab-logo.test.tsx` asserts no `group-selected:border-blue`/`group-selected:bg-blue/12`/`bg-*` on the ring circle, `group-focus-visible:border-blue` kept, `HEAD_TAB_CIRCLE_CLASS` unchanged, and both helper styles; `plugin-canvas.test.tsx` asserts rendered opacity swaps on tab change. Run `nsh check`, `web/console-nsh/scripts/test.sh`, and the repo test command. The UI was not looked at.

## factory · 2026-12-29 22:15

Built on `factory/FT388-canvas-tab-remove-blue-ring-unselected-grayscale` at `41971d5aa`: the ring-only circle lost `group-selected:border-blue` (keyboard focus is now `group-focus-visible:border-blue`); `PluginLogo` gained an optional `style` prop applied to its root in both branches; `CanvasPanel` passes `canvasTabLogoStyle(selected())` — selected: no filter, opacity 1; unselected: `grayscale(1)`, opacity 0.6 — covering image and fallback. Tests updated in `canvas-tab-logo.test.tsx` (ring classes, helper styles) and `plugin-canvas.test.tsx` (rendered opacity, swaps on tab change). Decisions: hover opacity lift omitted (would fight the style opacity); helper extracted for headless testing. Installs: none.

Tests: `nsh check` clean. Full `scripts/test.sh` ran 277 files with 1 failure, `tests/plugin-canvas.test.tsx › plugin logos render in TopicPluginsDialog and Canvas tabs with fallback, and logout clears the plugin logo cache` failing on `expected [1,0.6000000238418579] to equal [1,0.6]` (float32 opacity readback); fixed by rounding the readback, after which `plugin-canvas.test.tsx` (70 passed) and `canvas-tab-logo.test.tsx` (5 passed) pass singly — the full suite was not rerun after the one-line assertion fix. Repo gate passes: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0, re-verified by the manager after the commit.

Not checked: the UI was not looked at in a browser or on a device; the grayscale filter is asserted through the helper, not from rendered output (rendered tests assert opacity); ring colours are asserted as class names only.

## factory · review · 2026-12-29 22:27
head: 41971d5aac67896603a42c7130d7b4244d02eec1
verdict: pass
notes:
- No P0/P1/P2/P3 findings. The ring-only circle drops `group-selected:border-blue` (and any `group-selected:*`/fill), keeps hover/press line and `group-focus-visible:border-blue`; `HEAD_TAB_CIRCLE_CLASS` is unchanged. `canvasTabLogoStyle` gives selected no filter at opacity 1 and unselected `grayscale(1)` at opacity 0.6, applied via `PluginLogo`'s new optional root `style` in both branches so image and puzzle fallback are quieted together; `CANVAS_TAB_LOGO_SIZE` stays 34 and other `PluginLogo` callers are unaffected.
- Tests (reviewer, Codex): repo gate `gofmt`/`go vet`/`go test ./...` passes (186 Go packages); `nsh check` clean; `canvas-tab-logo.test.tsx` 5/5 and `plugin-canvas.test.tsx` 70/70 pass; full `scripts/test.sh` headless 277 files pass (first exit 1 was the reviewer's temp copy missing `vectors.json`; completed and rerun checks pass, no branch failure). Not checked: no visual pixel comparison or device look — grayscale is asserted via helper/rendered opacity, ring colours as class names. Installs: none non-pinned (project deps / pinned toolchain restored in temp HOME, since cleaned).


## factory · 2026-12-30 08:46
Shipped: merged into master as e564a3bc5 (merge commit), tagged v0.3.226, pushed to origin. No linked issue or PR to close. Branch left on origin (ship has no clean step).
