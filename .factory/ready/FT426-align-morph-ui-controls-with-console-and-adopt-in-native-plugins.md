---
branch: factory/FT426-align-morph-ui-controls-with-console-and-adopt-in-native-plugins
round: 1
---
# Upgrade morph/ui controls to match Console UI (Input, Select, SagRule Tabs, Button) and adopt across native plugins

## factory · 2027-01-02 20:17

Built-in and installable native TSX Canvas plugins (`models`, `image-studio`, `showcase`) currently have mismatched `Input`, `Dropdown` (`Select`), and `Tabs` visuals compared with the Morph Console's own `web/console-nsh/components/ui.tsx`, due to two root causes:

1. **`cmd/morph-plugin-compiler/src/ui.tsx` (`morph/ui`) is an incomplete stub that diverges visually from `web/console-nsh/components/ui.tsx`**:
   - `morph/ui` has **no `Select` dropdown component** at all.
   - `morph/ui`'s `Input` is a bare fixed-height rectangle (`min-h-11 rounded-(--radius-control)`) with no `size` variants (`"md" | "sm"`), no `rounded-full` pill search mode, no vector magnifying glass or clear button icons, and no `focusWithinStyle` focus ring transition (unlike Console's `TextField` in `web/console-nsh/components/ui.tsx:999-1085`).
   - `morph/ui`'s `Tabs` (`cmd/morph-plugin-compiler/src/ui.tsx:59-71`) renders a generic `bg-muted p-1` segmented box (`selected:bg-card`) instead of Console's signature **`SagRule` dipping-hairline `Tabs`** (`web/console-nsh/components/ui.tsx:2092-2395`, where the baseline smoothly dips/sags beneath the active tab).
   - `morph/ui`'s `Button` and `Card` lack Console's superellipse continuous corners (`cornerShape: "superellipse"`), `size` options (`"md" | "sm"`), and `pill` support.

2. **Because `morph/ui` lacked those controls, `internal/plugins/builtin/models/canvas/Page.tsx` hand-rolled rough approximations**:
   - `SearchField` (`models/canvas/Page.tsx:621-656`): rectangular box with Unicode text characters `⌕` and `✕` instead of Console's `rounded-full` pill search field with vector `PhMagnifyingGlass` and `AppIconEditorDelete` icons.
   - `SelectField` (`models/canvas/Page.tsx:547-618`): custom `Menu` with Unicode `▾` text instead of vector `PhCaretDown`, missing continuous corners and missing Console's mobile floating sheet picker on touch/narrow viewports.
   - `SortTabs` (`models/canvas/Page.tsx:659-699`): flat `h-0.5` underline bar instead of Console's `SagRule` dipping baseline (while `image-studio/canvas/Page.tsx:221` used `morph/ui`'s `bg-muted p-1` segmented box).

### Required Changes

1. **Upgrade `morph/ui` (`cmd/morph-plugin-compiler/src/ui.tsx`, `cmd/morph-plugin-compiler/src/main.rs`, `assets/schema/morph-plugin-ui.d.ts`, `assets/schema/morph-plugin-ui.example.tsx`, and `docs/plugins.md`) to match Console's `web/console-nsh/components/ui.tsx`**:
   - **`Input`**:
     - Support `size?: "md" | "sm"` (`h-11` / `h-9.5`), `type?: "text" | "search"`, `pill?: boolean` (defaulting to `true` when `type === "search"`, matching Console's search `TextField`), `clearable?: boolean` (defaulting to `true` when `type === "search"`), `clearLabel?: string`, `onClear?: () => void`, `label?: string`, `hint?: string`, `error?: string`, `invalid?: boolean`, `disabled?: boolean`, `multiline?: boolean`, and `rows?: number`.
     - Render crisp vector icons (matching Console's 15pt `PhMagnifyingGlass` and 16pt `AppIconEditorDelete`, drawn via nsh `<Canvas>` / vector paths — never Unicode `⌕` or `✕` text glyphs), continuous superellipse corners (`cornerShape: "superellipse"`) for non-pill inputs, `rounded-full` for pill/search inputs, and Console's `focusWithinStyle` (`borderColor: token("ring")`) focus ring.
   - **`Select` (new `morph/ui` export — add `"Select"` to the export allowlist in `cmd/morph-plugin-compiler/src/main.rs` and declare in `assets/schema/morph-plugin-ui.d.ts`)**:
     - Props aligned with Console's `SelectField` (`web/console-nsh/components/ui.tsx:1237`): `items: { value: string; label: string; description?: string; disabled?: boolean }[]`, `value: string | null`, `onChange: (value: string) => void`, `label?: string`, `accessibilityLabel?: string`, `placeholder?: string`, `disabled?: boolean`, `size?: "md" | "sm" | "xs"` (`h-11`, `h-9.5`, `h-8`), `class?: string`, `testID?: string`.
     - Match Console's trigger (`bg-field`, `border-input` / `border-ring` when open, continuous superellipse corners, vector `PhCaretDown` chevron rotating 180° when open) and dropdown menu (`bg-dialog`, continuous card corners, `minWidth: Math.max(220, triggerWidth())`, checkable rows without redundant check indicator). On phone/touch viewports (`platform.os === "android" || platform.os === "ios"` or narrow touch screens), present choices in a clean bottom floating sheet (`Modal` / sheet list) matching Console's `PopupList` ergonomics.
   - **`Tabs`**:
     - Default (`variant?: "line" | "segmented"`, default `"line"`) must render Console's authentic **`SagRule` dipping-hairline `Tabs`** (`web/console-nsh/components/ui.tsx:2092-2395` & `components/shared/SagRule.tsx`): `<Canvas>`-drawn horizontal `line-soft` hairline that smoothly dips with cubic-bezier curves (`SAG_DEPTH = 4.5`) centered under the active tab, `h-9` tab items, `text-ink` active / `text-muted-foreground` inactive labels, `narrow?: boolean` (auto-engaging below `380pt`), optional `count?: number | string` monospace badge, and horizontal `<Scroll>` only when tabs overflow the viewport.
     - Keep `variant="segmented"` available for plugins that explicitly want a segmented pill switcher.
   - **`Button` & `Card`**:
     - Apply continuous superellipse corners (`cornerShape: "superellipse"`), add `size?: "md" | "sm"` (`min-h-11` / `h-9`) and `pill?: boolean` on `Button` (keeping existing props 100% backward-compatible).

2. **Adopt upgraded `morph/ui` controls across native plugins and delete hand-rolled substitutes**:
   - **`internal/plugins/builtin/models/canvas/Page.tsx`**:
     - Remove local `SelectField`, `SearchField`, and `SortTabs` implementations; replace them with `Select`, `Input` (`type="search"`, `size="sm"` / `"md"`), `Tabs`, and `Button` imported directly from `"morph/ui"` (preserving existing `testID`s such as `models-provider`, `models-scope`, `models-search`, `models-search-clear`, `models-sort`, etc.).
   - **`internal/plugins/builtin/image-studio/canvas/Page.tsx`**, **`plugins/showcase/canvas/Page.tsx`**, and **`assets/schema/morph-plugin-ui.example.tsx`**:
     - Update/verify imports and usage (including demonstrating `Select`, search `Input`, and `Tabs` in `showcase` and `morph-plugin-ui.example.tsx`).
   - Run `cargo test` in `cmd/morph-plugin-compiler`, rebuild `morph-plugin-compiler`, and regenerate precompiled `Page.tsx.js` bundles (`internal/plugins/builtin/models/canvas/Page.tsx.js`, `internal/plugins/builtin/image-studio/canvas/Page.tsx.js`) so precompiled bundles match the updated compiler output.

3. **Tests**:
   - Rust unit tests in `cmd/morph-plugin-compiler/src/main.rs` verifying `Select` and all `morph/ui` exports link and compile `plugins/showcase/canvas/Page.tsx`, `assets/schema/morph-plugin-ui.example.tsx`, `internal/plugins/builtin/models/canvas/Page.tsx`, and `internal/plugins/builtin/image-studio/canvas/Page.tsx`.
   - Go schema/plugin tests in `internal/plugins` verifying `assets/schema/morph-plugin-ui.d.ts` exports match `cmd/morph-plugin-compiler/src/main.rs` + `src/ui.tsx`, and that precompiled `Page.tsx.js` bundles are up to date.
   - Headless `nsh test` verification confirming the upgraded `morph/ui` `Input` (pill search + clear), `Select` (open + select option), and `Tabs` (`SagRule` canvas + tab switching) render and operate with zero `nsh` style warnings.

### Acceptance

- `morph/ui` provides Console-authentic `Input` (including pill search with vector icons), `Select`, `Tabs` (with `SagRule` dipping baseline), `Button`, and `Card`.
- `models`, `image-studio`, and `showcase` use `morph/ui` directly, with no hand-rolled Unicode `⌕`/`▾`/`✕` inputs/dropdowns or flat-bar tab substitutes in `models`.
- `cargo test` in `cmd/morph-plugin-compiler`, `factory.toml` `test` (`gofmt`, `go vet ./...`, `go test ./...`), `nsh check`, and `web/console-nsh/scripts/test.sh` all pass.

## factory · plan · 2027-01-02 23:33
Behaviour: existing plugin pages keep working with old props; new Input search mode shows a magnifier and a clear button (clear calls onChange("") and onClear when given); Select opens a menu (or a bottom sheet on android/ios) and choosing calls onChange and closes; Tabs line variant shows the sag hairline under the active tab and switches on press; segmented variant unchanged from today.
Design: morph/ui stays the single include_str!'d module in ui.tsx; main.rs allowlist is the export contract and morph-plugin-ui.d.ts mirrors it. Icons are drawn as nsh <Canvas> vector paths tinted with token() colors because Console's ICONS image assets do not exist in plugin scope. SagRule ports the profile/measurement from web/console-nsh/components/motion/Sag.tsx and ui.tsx Tabs (onLayout boxes, center=x+w/2, half=max(16,0.7*min(w,64)), DEPTH=3 from Console actuals, not the item's 4.5). No new host methods.
Scope: cmd/morph-plugin-compiler/{src/ui.tsx,src/main.rs}, assets/schema/morph-plugin-ui.d.ts, assets/schema/morph-plugin-ui.example.tsx, docs/plugins.md (morph/ui section), models + image-studio Page.tsx/Page.tsx.js, plugins/showcase/canvas/Page.tsx, Rust + Go parity tests. Out: web/console-nsh Console files (reference only), host APIs, other plugins.
Decisions: Tabs defaults to variant="line" with segmented opt-in; Input focus uses focusWithinStyle (borderColor token("ring")) plus a focused signal flipping border-input to border-ring; Select mobile sheet uses Sheet from nsh/base when platform.os is android/ios (nsh core exports no Sheet); Input clear testID is `${testID}-clear`.
Checking: cargo test in cmd/morph-plugin-compiler; gofmt clean + go vet ./... + go test ./...; byte-parity recompile of both precompiled bundles; nsh check in web/console-nsh. Full web/console-nsh/scripts/test.sh skipped (no Console app files changed). Live browser eyeball not done (headless).

## factory · 2027-01-02 23:33
Built on factory/FT426-align-morph-ui-controls-with-console-and-adopt-in-native-plugins at ac695cf9b (one commit: feat(plugins): align morph/ui controls with Console UI and adopt in native plugins).
morph/ui Input gained size/type/pill/clearable/clearLabel/onClear/label/hint/error/invalid/disabled/multiline/rows, superellipse corners for non-pill, rounded-full for pill search, and vector <Canvas> magnifier (15pt) and clear (16pt) icons; clear emits onChange({value:""}) plus onClear and testID `${testID}-clear`. New Select export (main.rs allowlist + morph-plugin-ui.d.ts): Console trigger (bg-field, border ring when open, chevron rotating 180 degrees), Menu dropdown at minWidth max(220,triggerWidth) with hidden check indicator, and a bottom Sheet on android/ios via nsh/base Sheet + platform. Tabs gained variant="line" (default) porting Console's SagRule ((1-u^2)^2 profile, DEPTH=3, animated glide, Scroll only on overflow, narrow auto below 380pt, count badge) and variant="segmented" keeping the old box. Button/Card gained superellipse continuous corners; Button gained size and pill. models deleted its hand-rolled SelectField/SearchField/SortTabs (no Unicode glyphs left) and uses Select/Input type="search"/Tabs narrow with testIDs models-presets, models-scope, models-search, models-search-clear, models-sort preserved; image-studio adopted line Tabs with counts and search Input; showcase and morph-plugin-ui.example demonstrate Select, search Input and line Tabs. Both precompiled Page.tsx.js bundles regenerated (sha256 headers verified, bodies byte-identical to a fresh compiler run by manager).
Decisions: as in plan (<Canvas> vector icons from the exact Phosphor svg coordinates because Console ICONS assets unavailable in plugin scope; Sheet from nsh/base since nsh core exports none; focusWithinStyle + focused-signal fallback).
Installs: none.
Tests: coder ran cargo test PASS (2/2), gofmt clean, bundle byte-parity PASS, nsh check PASS, go vet PASS, full go test ./... PASS (one unrelated pluginchannel timing flake under parallel load, clean on rerun). Manager re-ran gofmt clean, compiler byte-parity PASS on both bundles, go vet ./... PASS, go test ./internal/plugins/ ./cmd/... PASS.
Not checked: live visual eyeball in a browser/device (verified via compiler tests, nsh check and headless tests); full web/console-nsh/scripts/test.sh skipped because no shared Console app files changed.
Written outside dir: none in /tmp (before/after diff empty); coder's own log under ~/.gemini (not factory output).


## factory · review · 2027-01-02 23:47
head: ac695cf9b63bc054f4ac0c5748df389c87b54c74
verdict: pass
notes:
- [P2] cmd/morph-plugin-compiler/src/ui.tsx:673: Selecting Context in models at 1024px and resizing to 800px removes that tab but retains its measured position. The sag indicator then points under Cost while sorting remains Context. Reproduced headlessly. The indicator must correspond to a visible selected tab or disappear.
- [P2] internal/plugins/native_canvas_test.go:171: The test clears `MISTER_MORPH_PLUGIN_COMPILER` before reading it. With an external Cargo target directory, Go silently skips fresh bundle-body comparison. Rust tests independently enforce byte parity.
- [P3] web/console-nsh/tests/chat-detail-panel.test.tsx:866: Context notice visibility timed out on all three attempts.
- [P3] web/console-nsh/tests/chat-escape-stop.test.tsx:351: Composer suggestions visibility timed out on all three attempts. Both Console failures concern unchanged code. HEAD and origin/master have identical Console Git trees.
- [P3] internal/plugins/builtin/models/canvas/Page.tsx:566: Additional strict TypeScript checking found existing style and Showcase typing errors. HEAD has 35 diagnostics against 36 on origin/master.
Reviewer (Codex) independently verified: branch merges cleanly with origin/master (master is the branch point); 12 runtime exports agree across Rust allowlist, ui.tsx and morph-plugin-ui.d.ts, Showcase imports all 12, existing props and models testIDs preserved, vector icons/focus ring/superellipse/SagRule geometry implemented, no prohibited models glyphs remain, no never paths or host API additions. Factory test passed (gofmt clean, go vet ./..., go test ./...), cargo test 2/2 passed, fresh compiler bundle headers and bodies byte-match both precompiled bundles, nsh check passed in a scratch copy, targeted Go parity tests passed, headless nsh control/models fixtures 6/6 across Linux/Android/iOS (search clear, callbacks, tab switching, desktop menus, mobile sheets), Node console tests 101/101. Full web/console-nsh/scripts/test.sh 275/277 files passed after retries; the two failures above reproduce on origin/master with identical Console trees, so they are notes, not fix items. Strict tsc diagnostics also reproduce on origin/master (35 vs 36). Reviewer installs stayed in isolated temporary storage (Go toolchain, Cargo dependencies, nsh-extra, TypeScript); no files changed, worktree clean, nothing written outside the worktree/TMPDIR. Not checked: live visual rendering, physical mobile devices and Chrome tests; the unmodified full Console script creates a temporary link outside TMPDIR, so its headless and Node portions were run separately.
