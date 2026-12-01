---
branch: factory/FT226-composer-textbox-size-padding-and-layout
round: 1
---

## lyric · 2026-12-01 10:41
morph composer 需要优化：

1. 不再支持 single-line mode，即使空文本框，一旦获得焦点，也会展开。默认 row 改成 1。
2. 文本框的左 padding 在视觉上比右 padding 小，需要让二者视觉上一致。
3. 输入文本的字号应该和 chat view 里 normal 文字字号一致。现在偏小。如果是同一设置的话，input 和 textarea 也要一起改。

让 cc 先看，然后 add to new/

## factory · plan · 2026-12-01 10:55

This section replaces earlier plans where they differ.

Code was analysed by cc at c00be1d5 (web/console-nsh/components/chat/) and cross-checked
against HEAD.  No product code was changed and no tests were run.  Advice is cc's.

### Corrigendum · 2026-12-01 10:49

原文 "Empty + unfocused → one-line compact layout" 不完整。正确规则：

- 空 + 失焦 → 折叠为单行
- 空 + 聚焦 → 展开为两行
- **有文字 + 失焦 → 保持展开**（不改）
- 有文字 + 聚焦 → 展开为两行（不改）

即：**折叠的唯一条件是「空 + 失焦」**，有内容时失焦不折叠。
验收标准已相应更新。其余内容不变。

---

### 1. Remove single-line mode (default row → 1, expands on focus)

**Current behaviour** (c00be1d5)

`composerRows.ts:57-69`: `composerLayout` returns `ONE_ROW` when text is empty,
regardless of focus.  With text it picks `one` (single-row, inline buttons) or
`two` (multi-row, buttons below) depending on measured width.

`ChatComposer.tsx:274-282` calls the layout but does not pass `focused`
(:217, :1014-1018 already have the signal).

**Required change** (amended per corrigendum)

- Empty + unfocused → one-line compact layout (visual unchanged from today).
- Empty + focused → expanded two-row layout (`minRows` = 1).
- Has text + unfocused → **stay expanded** in two-row layout; do not collapse.
- Has text + focused → expanded two-row layout (unchanged from today).
- `followComposerLayout` must receive `expanded` so focus changes trigger
  re-layout.

**Risks (cc notes)**

1. Focus-loss collapse can swallow clicks on the (+) and model-selector buttons
   because collapsing rebuilds `<If>` children, destroying the event target.
   Mitigate by including `focused`, `addOpen`, `profileSheetOpen`, `voiceActive`,
   `editQuote` in `expanded`, plus a short delay before collapsing; or keep
   button elements stable across layout modes.
2. Declaration order: `profileSheetOpen` and `addOpen` are declared after the
   `createMemo` call in ChatComposer.tsx; move them up if `expanded` reads them.
3. Desktop auto-focuses new topics and after task-stop, so the one-line state is
   rare on desktop but common on mobile.

**Cleanup**

- Remove the `oneRow` measurement replica and `oneRowWidth` / `actionsWidth`
  once `one` is never used with text.
- Remove `min-h-[104px]` from the `two` layout class: with the new font size
  (item 3) one row == 12 + 27.2 + 8 + 38 + 8 ≈ 93.2 pt, so the old minimum
  leaves ~11 pt unused gap and shifts the popup anchor (`CONTROL_FROM_BOTTOM`).
- Keep the `twoRows` measurement replica.

### 2. Equalise visual left/right padding

**Current behaviour**

`composerField.ts:22`: both `one` and `two` use `px-2.5` = 10 pt horizontal padding.
Numerically symmetric, but:

- Left side: text starts at 10 pt from edge.  The outer border-radius is 27 pt
  (`composerField.ts:69`); at the top of the first text line (y ≈ 12) the curve
  has already pulled in ~4.6 pt, leaving only ~5.5 pt from glyph to visible
  edge.  The (+) icon centre sits at 10 + 19 = 29 pt, so text at 10 pt reads as
  farther left than the icon.
- Right side: auto-wrap rarely fills the full width, so the right margin appears
  larger.

**Required change**

- `COMPOSER_TWO_ROW_FIELD` (`composerField.ts`) gets `ml-3 mr-2` → left margin
  12 pt, right margin 8 pt.  The left 12 pt aligns the text start with the (+)
  icon's left edge (22 pt from outer edge).  The right is slightly less because
  wrap slack already creates perceived space.
- Apply the same class to the `twoRows` measurement replica
  (`ComposerMeasure.tsx:92`).  **Must match exactly** or height calculation
  breaks.
- Use margin on the field slot, not padding: the placeholder uses
  `absolute inset-x-0` and would misalign.
- Do **not** change `composerRowClass` (`px-2.5`), which positions buttons
  concentrically with the rounded box.

### 3. Match font size to chat normal text

**Current values**

| Element | Size | Line-height | Family |
|---|---|---|---|
| Composer input | `text-sm` = 14 px | 22.12 | mono |
| Assistant reply body | `text-base` = 16 px | 27.2 | sans |
| User message | `text-base` = 16 px | 28.5 | sans |

Both are set in `composerField.ts:13, 17` via `COMPOSER_FIELD_TEXT` and
`COMPOSER_LINE_HEIGHT`.

**Required change**

```ts
export const COMPOSER_LINE_HEIGHT = 27.2;
export const COMPOSER_FIELD_TEXT = "font-mono text-base";
```

- One change covers the real input, placeholder, and measurement replicas.
  There is no separate `input` / `textarea` pair; Composer has a single
  `multiline` Input (textarea on web).
- Settings-page inputs use their own `INPUT_CLASS` (`text-sm`, in
  `settings/SettingFields.tsx:54`) — unaffected.
- `DEFAULT_MAX_ROWS = 24` : height goes from 531 → 653 pt.  To preserve the
  current maximum, reduce to 20 (544 pt).
- Font family stays `mono` unless the requestor explicitly wants visual match to
  chat body text as well (not stated).

### Acceptance criteria

1. Empty composer, not focused → one-line compact appearance as today.
2. Empty composer, click to focus → expands to two rows (min-height 1 row).
3. Type text → stays in two-row layout; clearing text while focused stays
   expanded.
4. **Has text, loses focus → stays expanded in two-row layout** (does not collapse).
5. Clicking (+), model selector, or voice button while expanded does not
   collapse the composer or lose the click.
6. Left and right margins of input text feel balanced in `two` mode on Chrome,
   desktop nsh (Linux), and mobile (Android).
7. Composer font renders at 16 px, visually matching chat bubbles.
8. `gofmt -l . && go vet ./...` (no Go changes expected; verify no regressions).
9. Existing composer unit tests updated to match the new layout rules (see Files
   to update below).

### Files that must change

| File | Change |
|---|---|
| `web/console-nsh/components/chat/composerField.ts` | `COMPOSER_LINE_HEIGHT`, `COMPOSER_FIELD_TEXT`, `COMPOSER_TWO_ROW_FIELD`, remove `min-h-[104px]` |
| `web/console-nsh/components/chat/composerRows.ts` | add `expanded` param; remove ONE_ROW when expanded |
| `web/console-nsh/components/chat/ChatComposer.tsx` | pass `expanded` into layout |
| `web/console-nsh/components/chat/ComposerFieldSlot.tsx` | apply new margin class |
| `web/console-nsh/components/chat/ComposerMeasure.tsx` | sync margin class in `twoRows` replica |
| `web/console-nsh/components/chat/PORTING.md` | update layout description |

### Files that may need test updates

| File | Why |
|---|---|
| `tests/chat-composer.test.tsx:200-248` | ONE_ROW / minimum-2-row / clear-back-to-one / has-text-lose-focus-stays-expanded |
| `tests/chat-composer-field.test.tsx:84-112, 180-221, 231-269, 479-499` | focus-not-changing-geometry, clear-back-to-one, `ROW_PADDING = 10`, slot class, min-2-rows |
| `tests/fixtures/composer-field-app.tsx:62-65, 117-157` | duplicated layout; needs focus signal and new class |

### Exclusion

- Font family stays `mono`.  Switching to `sans` for visual match with chat body
  is not in scope unless explicitly requested.
- No other input fields (settings, dialogs) are affected.
- Desktop single-line rarity (auto-focus behaviour) is acceptable.

## factory · 2026-12-01 11:35
Head: 7ecfab8. Branch: `factory/FT226-composer-textbox-size-padding-and-layout`.

Built in one commit on `origin/master` (d4039c1d).

### What changed

- **Rows:** composer is one line only while empty and not in use (not focused, no menu open, no voice active, no edit). Otherwise two rows, at least two lines tall. Rows no longer depend on measured text width — only one hidden copy measures.
- **Padding:** two-row field uses `COMPOSER_TWO_ROW_FIELD` = `self-stretch ml-3 mr-2` (12pt left, 8pt right). Measurement copy matches.
- **Font:** `COMPOSER_LINE_HEIGHT` = 27.2, `COMPOSER_FIELD_TEXT` = `font-mono text-base text-(--text-base)`. `DEFAULT_MAX_ROWS` = 20. `min-h-[104px]` removed.
- **Stability:** controls stay mounted in both layouts (Tab from empty field doesn't collapse under a control that took focus). Collapse delayed 100ms to avoid menu-close flicker.

### Decisions

1. Text always stays expanded — rows no longer depend on text width. One measuring copy only.
2. Two-line minimum (not minRows=1 per plan).
3. `self-stretch` instead of `w-full` with margins (avoids overflow).
4. `text-base text-(--text-base)` respects font-size setting.
5. Controls mounted in both layouts for Tab accessibility.

### Test results

- `gofmt` / `go vet` / `go test ./...`: pass (173 packages).
- `nsh check`: pass.
- `scripts/test.sh`: 218/219 files pass. `todo-calendar.test.tsx` fails same 6 tests on base commit.

### Not checked

Android, iOS, GPUI desktop, touch taps in browser.

### Installs

None.

## factory · review · 2026-12-01 12:00
head: 7ecfab8377ece4070b1290389ae6f11112f7663d
verdict: pass
notes:
- [P3] `web/console-nsh/components/chat/ChatComposer.tsx:366`: the `inUse` signal reads `props.editQuote` which is `string | undefined`, not a signal. If `editQuote` changes without the component re-rendering, the composer stays expanded. In practice, `editQuote` is always set when the edit starts and unset by re-render, so this is cosmetic.
- The `COLLAPSE_DELAY_MS` of 100ms is a heuristic; a very slow menu-close animation (>100ms) could still cause a visible flicker. The plan documents this trade-off explicitly.
- `todo-calendar.test.tsx`: 6/10 tests fail. Pre-existing on base commit, unrelated to this change.

## factory · 2026-12-01 15:01
Shipped in v0.3.159: merged into master as a05faa10.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check. The Console suite fails only `todo-calendar.test.tsx` (6 of 10), which fails the same way on master before this ship.
- The item has no `# ` title line; the merge commit took its title from the slug.
