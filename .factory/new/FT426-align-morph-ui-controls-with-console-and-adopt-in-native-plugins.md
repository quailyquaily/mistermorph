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
