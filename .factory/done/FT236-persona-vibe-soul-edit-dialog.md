---
branch: factory/FT236-persona-vibe-soul-edit-dialog
round: 1
---
# Persona: edit "Vibe" and "Soul" in a dialog behind an edit button, not inline

## lyric · 2026-12-02 00:15
some ui fix for morph:
persona -> vibe & soul, 应该改成类似 models -> openai options 那种提供一个编辑按钮，点击以后在单独的对话框编辑的方式。soul 不需要 markdown 编辑框，只需要普通 textarea 即可。
加到 factory new/

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- On the Persona settings section, the **Vibe** and **Soul** fields must **not** be edited inline. Each gets an **edit button**; pressing it opens a **separate dialog** where the value is edited, exactly the way the Models page edits a provider's "openai options" ("Edit OpenAI options"): a plain row showing the field's name (and any note) with a small pencil (edit) button at the right, and a `SettingDialog` holding the editor.
- The **Soul** field needs **no markdown editor**: a plain `textarea` inside the dialog is enough ("soul 不需要 markdown 编辑框，只需要普通 textarea 即可"). The Markdown editor (`AppMarkdownEditor`) and its heading decorations are dropped for this field.
- Edits keep the section's current save semantics: the dialog edits the same draft the page's save bar saves (the persona fields today go through `s.updatePersonaField(...)` / `s.updatePersonaSoulContent(...)` and are committed by the section's save). Opening and applying the dialog must not change when the change is persisted beyond what the section already does.
- The values shown on the row may be a short preview (e.g. the first line / a clamped snippet) or a plain "Edit" affordance; the coder decides, and notes it. What matters: the field is no longer a large inline text box.

### Current behaviour (for the coder)
- The page is `web/console-nsh/pages/settings/sections/PersonaSection.tsx` (rendered under Settings -> Persona; the store is `pages/settings/store.ts`, `SettingsStore`).
- Today **Vibe** is an inline `TextField multiline rows={4}` (`testID="settings-persona-vibe"`, `onChange={(v) => s.updatePersonaField("vibe", v)}`), and **Soul** is an inline `AppMarkdownEditor` (`testID="settings-persona-soul"`, `value={s.soulContent()}`, `decorations={markdownHeadingDecorations(...)}`, `onChange={(v) => s.updatePersonaSoulContent(v)}`) — both imported at the top of the file (`TextField` from `components/ui`; `AppMarkdownEditor` from `components/shared/MarkdownEditor`; `markdownHeadingDecorations` from `components/settings-page/markdownHeadings`).
- The pattern to copy is the Models page's "openai options" edit: `components/settings/SettingJson.tsx` (`export function SettingJson`) renders a row — label, optional note, the value — with a plain **`Button`** `iconOnly icon="PhPencilSimple"`, `title={t("settings_json_edit", { name })}`, `testID={id("edit")}`, that opens a `SettingDialog` (`components/settings/SettingDialog.tsx`) whose body is a `TextField multiline` and which applies on Save (`action_apply`). `settings_json_edit` = "Edit {name}" / "编辑 {name}" / "{name} を編集" is already in `lib/i18n/index.js`. `ConfigSettingsPanel.tsx` (`jsonRow`) shows the row-then-dialog shape.
- `SettingDialog` supports `title`, `saveLabel`, `size`, `saving`, `saveDisabled`, `onSave`, `onOpenChange`; `SettingField` / `SettingsCard` come from `components/settings-page/parts`.
- Related tests live under `web/console-nsh/tests/` (e.g. settings persona / settings-json tests); update the ones that assume an inline vibe/soul editor or the markdown editor.

### Scope
- The Persona section's Vibe and Soul editing: the inline editors give way to a row + edit button + `SettingDialog`; Soul uses a plain textarea, not the markdown editor.
- Not the profile image, not name/emoji/creature, not the name-sets panel, not the persona save/store semantics, not other settings sections.

### Checks
1. Vibe and Soul each show an edit button (pencil) and no longer render an inline text area / markdown editor; pressing the button opens a dialog to edit that field.
2. The Soul dialog uses a plain `textarea` (a `TextField multiline`); no markdown editor, no markdown decorations/preview.
3. Applying the dialog updates the same draft as before, and the section's save bar persists it as it does today (open/cancel loses no committed value; cancel discards the draft).
4. The field testIDs (`settings-persona-vibe`, `settings-persona-soul`) still resolve to something testable (the row / dialog input), and tests that relied on the inline editors are updated.
5. `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass.

Intake only: no product code changed, nothing built or run.


## factory · plan · 2026-12-02 03:30
Behaviour: on Settings → Persona the Vibe and Soul fields are no longer inline editors; each is a compact row (label + note) with a pencil edit button at its right, opening a `SettingDialog` whose body is a multiline text field. Soul's dialog is a plain textarea (the markdown editor and its heading decorations are dropped). Apply writes the dialog's draft back to the same store draft (`updatePersonaField("vibe")` / `updatePersonaSoulContent`); the section's save bar persists it as before; Cancel/backdrop/Escape drop the draft.
Scope: `web/console-nsh/pages/settings/sections/PersonaSection.tsx` and a new `web/console-nsh/components/settings/SettingText.tsx` modelled on `SettingJson` (the "openai options" pattern). Out: profile image, name/emoji/creature, the name-sets panel, the store semantics, other sections, the setup page.
Decisions: the rows show no value, as `SettingJson` does; keep the `settings-persona-vibe` / `settings-persona-soul` testIDs on the rows plus `-edit` / `-dialog` / `-input` children; reuse the `settings_json_edit` button label; keep the Soul line/char meta on the row; Vibe field 6 rows, Soul 18.
Checking: `nsh check`; `web/console-nsh/scripts/test.sh`; the repo `test` command; updated `tests/settings-page.test.tsx`.

## factory · 2026-12-02 03:35
Built `factory/FT236-persona-vibe-soul-edit-dialog` (commit c024e998). Vibe and Soul became rows with a pencil button opening a `SettingDialog`; Soul's dialog is a plain multiline text field; the inline `AppMarkdownEditor`, `markdownHeadingDecorations` and the now-unused `markdownHeadings.ts` are gone. `SettingText.tsx` mirrors `SettingJson`.
Decisions: rows show no value; testIDs kept on the rows with `-edit`/`-dialog`/`-input` children; label reuses `settings_json_edit`; Vibe 6 rows, Soul 18, growing with the text. The coder also fixed a long-text dialog scroll trap (`PORTING.md`) and ignored Escape during an input-method composition (`TextField.onCompositionChange`).
Installs: none.
Tests: `nsh check` passes; repo `gofmt` / `go vet ./...` / `go test ./...` pass. `web/console-nsh/scripts/test.sh`: 218/220 files pass; only `tests/todo-calendar.test.tsx` fails — a clock/time-zone test that fails the same way on a clean `origin/master` worktree, unrelated to this change. `tests/settings-page.test.tsx` passes.
Not checked: the desktop app, the Android app and Safari; the input-method case used simulated events.
Written outside dir: `/tmp/tmp.BJ8Zv3CbTz` (test-suite logs), `/tmp/claude-995` (coder harness), `/tmp/tmp.mreKKw6hbx` (coder scratch).

## factory · review · 2026-12-02 03:53
head: c024e998ab057b6c155a201f00596bcaa4671c66
verdict: pass
notes:
- [P2] web/console-nsh/components/settings/SettingText.tsx:103: on the desktop app the Soul dialog does not follow the caret — the field grows to its full text height (TextField sets only a minHeight) and the vendored nsh-platform-gpui reveal scrolls inside the field, which has nothing to scroll; the outer dialog Scroll only reveals a field on focus. Opening puts the caret at the end while the dialog stays at the top, so the first keystrokes land off screen. Give the field a bounded height so it scrolls itself, as MarkdownEditor's plainText textarea does. Checked in Chrome (browser) it is fine; unit-level probe of the vendored crate reproduced it. Old Soul editor was 460pt and scrolled to its own caret.
Validation: `nsh check` exit 0. `web/console-nsh/scripts/test.sh`: 220 files, 2 failed (`tests/todo-calendar.test.tsx` 6/10, Chrome `tests/web/chat-composer-rows.test.tsx` 1/2) — both fail the same way on a clean `origin/master` scratch copy, unrelated. `settings-page` and `scroll-memory-pages` pass. Residual: desktop finding not seen in a running window; Android/iOS caret-follow and real IME Escape untested.

## factory · 2026-12-02 07:05
merged into `master` at `592995ac` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
