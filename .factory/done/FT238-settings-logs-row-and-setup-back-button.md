---
branch: factory/FT238-settings-logs-row-and-setup-back-button
round: 1
---
# Settings → System: the logs button on one row, and a Setup circle back button

## lyric · 2026-12-02 00:22
some ui fix for morph:
1. mobile view, the system -> log, button should be placed on the same row.
2. run setup entry, no need to show "your saved settings are shown. A step...", remove the text. and the replace the back to settings button with a plain circle icon back button, move it above the panel, with margin bottom.
add to factory new/

Both points are small Settings/Setup UI fixes in the Console (`web/console-nsh`). Derived acceptance below; the owner's words are the request.

### Requested behaviour

**1. Settings → System → Logs row on mobile.**
- On a phone, the Logs row (`web/console-nsh/pages/settings/sections/SystemSection.tsx`, the `settings-open-logs` row) must keep the "Open Logs" button on the **same row** as the "Logs" title/note, not stacked below it.
- Today `SettingRow` (`components/settings-page/parts.tsx`) stacks its control under the copy whenever `isMobile()` and the row is not `inline`; the fix is to keep this row's control in the row on phones (the row already supports it: pass `inline`, or the coder's equivalent). Show the exact call site, since several Settings rows share `SettingRow`.

**2. Setup reentry: drop the note, replace the back button.**
- In the reopened-from-Settings Setup (`?reentry=`), the block `setup-reentry` in `web/console-nsh/pages/setup/SetupPage.tsx` (~L804) currently renders two things: an outlined "Back to Settings" button and the note `setup_reentry_note` ("Your saved settings are shown. A step is saved when you press Next or Save; going back keeps what is already saved.").
- Remove the note text entirely — no replacement copy.
- Replace the "Back to Settings" outlined button with a plain **circle icon** back button, the standard `BackButton` (`components/ui.tsx`, `PhArrowLeft`) already used for page bars.
- Move it **above the panel** (out of the card's inner copy block, above the boxed stage container / at the top of the reentry area) with a **bottom margin** so it reads as separate from the panel below it.
- Keep the same action (`s.backToSettings()`) and its `testID` (`setup-back-to-settings`), so tests and screen readers keep a handle.

### Current behaviour (for the coder)
- `SystemSection.tsx`: the Logs control is a `SettingRow` (title `settings_logs_title`, note `settings_logs_hint`) wrapping a `Button variant="outlined" size="md"` (`settings-open-logs`). No `inline`, so `SettingRow` stacks it on phones (`isMobile() && !props.inline ? "gap-4" : "flex-row items-center gap-4"`).
- `SetupPage.tsx` `setup-reentry` (~L804–813): `<View class="gap-1 px-2 pt-2" testID="setup-reentry">` holds the outlined button (`setup-back-to-settings`) then the note `<Text>{t("setup_reentry_note")}</Text>`, both inside the boxed stage container, before the kicker/progress/title block.
- `setup_reentry_note` and `setup_action_back_to_settings` are catalog strings in `lib/i18n/index.js` (en/zh/ja). Removing the note makes `setup_reentry_note` unused; `setup_action_back_to_settings` may become unused once the button is an icon (the icon needs a `title`/accessible name — reuse the string as the circle button's title, or the coder decides and notes it).

### Scope
- The Logs row's layout on mobile, and the Setup reentry block (note removal, back button form and position).
- Not the other Settings rows, not other Setup stages or the reentry save/skip logic (`setup-state.ts`, `setup-configured.ts`), not the picker dialog.
- Not the i18n change of FT237.

### Checks
1. On a phone, the Settings → System Logs row shows title/note and the "Open Logs" button on one row; the button opens Logs.
2. Reopened Setup shows a plain circle back-arrow button above the panel with bottom margin; it returns to Settings; the note text is gone in every language.
3. The circle button has an accessible name (the reused "Back to Settings" string or equivalent) and keeps a stable `testID`.
4. Update tests that assert the old row layout or the removed note (`setup-reentry`, `setup-reentry`/`setup-configured`/`setup-loading` files and any Settings-System test); `nsh check` in `web/console-nsh` and `web/console-nsh/scripts/test.sh` pass.

Intake only: no product code changed, nothing built or run.

## factory · plan · 2026-12-02 04:52
Behaviour: (1) Settings → System: the Logs row keeps its control beside the title on phones; (2) Setup reentry: the note text is removed, and the way back is the standard circle BackButton, above the panel with a bottom margin.
Scope: `web/console-nsh/pages/settings/sections/SystemSection.tsx` (pass `inline`) and `web/console-nsh/pages/setup/SetupPage.tsx` (reentry block), plus the now-unused `setup_reentry_note` string and the tests asserting the old layout.
Decisions: the Logs `SettingRow` gets `inline`; `BackButton` reuses `setup_action_back_to_settings` as its tooltip/accessible name and keeps `testID setup-back-to-settings` and `s.backToSettings()`; `setup_reentry_note` is dropped from en/zh/ja. Other Settings rows, other Setup stages and the reentry save logic are untouched.
Checking: `nsh check` in `web/console-nsh`; `tests/setup-reentry.test.tsx` and `tests/settings-page-sections.test.tsx`; manual look at both layouts on a 360pt phone.

## factory · 2026-12-02 04:52
Built on `factory/FT238-settings-logs-row-and-setup-back-button`, commit 72219dd8.
- Settings → System: the Logs row is `inline`, so title/note and the "Open Logs" button share one row on phones.
- Setup reentry: the note is gone; the outlined button becomes the circle `BackButton` (PhArrowLeft), moved out of the card and above the panel with `mb-3`. Same action and `testID`.
- i18n: `setup_reentry_note` removed in en/zh/ja; `setup_action_back_to_settings` kept as the button's accessible name.
- Tests updated in `tests/setup-reentry.test.tsx` to assert the icon button by label/testID and that no visible "Back to Settings"/note text remains.
Installs: none (nsh chose its own TypeScript inside $TMPDIR).
Test: factory `test` (gofmt/vet/go test) passes; `nsh check` passes; `setup-reentry` 31/31 and `settings-page-sections` 20/20 pass.
Decisions: the back row is capped at 640pt like the panel, so it reads as separate above it. `BackButton` is the plain variant, like the other page back arrows.
Not checked: the real pages in a browser (harness is headless); no automated test asserts the Logs row's on-phone layout. `web/console-nsh/scripts/test.sh` has 11 unrelated file failures on this machine (JST-vs-UTC todo-calendar tests and Chrome socket-path limits), the same on base where checked.

## factory · review · 2026-12-02 05:05
head: 72219dd8b8f87da8823941419b3f4541ec55c5f2
verdict: pass
notes:
- No P0/P1 (nor P2/P3) finding. Coder drove base and head in headless Chrome at 320/360/390/1280: the Logs button sits beside the title on phones (at 360, x=291 y=138, 44×44) instead of under it; reentry back is a round icon button at y=55–99 above the panel (panel starts y=111); the note text is gone with no leftover `setup_reentry_note` reference; the accessible name is "Back to Settings" (en/zh/ja); pressing Back on the `?reentry=settings` LLM step still goes to settings/agent; Setup without `?reentry=` is unchanged. No horizontal overflow; wide (1280) Logs row unchanged.
- Residual risk: no committed test checks the Logs row's on-phone layout; verified only by the Chrome run.
- Residual risk: at the largest font size with a wrapping Logs note, the button sits at the top of the row rather than centred — cosmetic, from the shared Button's existing `self-start`.
- Native apps not rendered; their headless tests passed.
- Tests: factory `test` (gofmt/vet/go test) exit 0, 173 packages ok; `nsh check` exit 0; `web/console-nsh/scripts/test.sh` exit 1 (220 files, 2 failed) — `tests/todo-calendar.test.tsx` (time-zone; `TZ=UTC` gives 9 passed 1 failed) and `tests/web/chat-composer-rows.test.tsx` in Chrome both fail the same on base; the changed `tests/setup-reentry.test.tsx` passes.

## factory · 2026-12-02 07:05
merged into `master` at `02b7735d` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
