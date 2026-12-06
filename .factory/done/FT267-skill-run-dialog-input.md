---
branch: factory/FT267-skill-run-dialog-input
round: 1
---
# Skill run dialog: show the input as rows

## lyric · 2026-12-06 23:02

Build the dialog designed in `docs/feat/feat_20261206_skill_run_dialog_input.html` (on master, with the dialog drawn in four states). That file is the spec: read it whole first.

### What it is

When a skill's page asks to start a task in the chat, the Console asks first ("Run “build”?") and shows the arguments the page wants to pass. Today they are JSON appended to the dialog's sentence: centred, in the body font. Show them as rows in an inset under the sentence instead.

- One row for each argument, in the page's order: the name on the left (mono, `muted-foreground`, as the page wrote it, not in capitals), the value on the right (mono, `foreground`), both aligned left.
- The inset is as wide as the buttons: the `background` colour, 8px corners, a soft hairline between rows. Sizes are in the spec's "Sizes" section.
- A value by its kind: text as it is, without quotes; a number, true, false or null as JSON writes it; a list of text or numbers as its items with ", " between them; anything nested as JSON with two spaces of indent, in its row.
- A long value wraps, and breaks inside a word where it must. It does not fade on one line: the whole value has to be read here.
- No arguments: no inset, and the dialog is as it is today.
- On a narrow phone or with enlarged text a row stacks, the name above its value, as `PropertyRow` does.
- The icon, title, sentence and buttons do not change.

### Open choices, settled

- A very long input: keep today's 600-character cut with "…", for each value. Once the inset is taller than about 240px it scrolls, with the Console's fading scroll edges (`EdgeScroll`), so the buttons stay on screen.
- The rows are a general, optional part of `confirm()`. Only the skill run dialog uses them in this change; no other confirm changes.

### Where

- `web/console-nsh/components/ui.tsx`: `confirm()` takes an optional list of rows (a name, a value's text, and whether the value is JSON); `ConfirmHost` draws them as `MessageDialog`'s children, between the sentence and the buttons.
- `web/console-nsh/components/skills/SkillCanvasView.tsx`: `canvasArgsText` becomes a function that returns those rows by the rules above; the sentence is passed alone.
- Follow the look of `PropertyRow` and `PropertyText` (`components/knowledge/parts.tsx`) with the two differences the spec names. No new kind of element.
- The arguments come from the skill's page: show them as text only, never as Markdown, links or anything that can be pressed. A value can be selected.

### Check

- Tests for the rows function: each kind of value, the order, the cut at 600 characters, no arguments. Update the tests that use `canvasArgsText`.
- A dialog test: the rows are drawn, and no inset when there are none.
- `nsh check` and `web/console-nsh/scripts/test.sh` pass.
- Before reporting, screenshot the dialog in light and dark, on desktop and at phone width, with one input, with several (a long one and a nested one) and with none, and compare each with the spec's drawings. Say what differs.

### Docs

- Set the spec's status to implemented when it is built, and correct it where the build differs.
- If a doc describes the skill canvas's confirm question, update it.

## factory · plan · 2026-12-06 23:52
Behaviour: a skill page's confirm shows its arguments as an inset of name/value rows under the
sentence when it has any, and the sentence alone when it has none; one row per argument in the
page's order (name mono muted-foreground as written, value mono foreground, both left aligned); a
value by its kind (text as is, scalars as JSON, a list of text or numbers joined by ", ", nested
values as indented JSON), each cut at 600 characters with "…"; the inset is as wide as the buttons
(background colour, 8px corners, a soft hairline between rows), scrolling past about 240px with
fading edges; a row stacks on a phone with enlarged text. Scope: `confirm()` takes optional rows
({name, value, json}) drawn by `ConfirmHost` as MessageDialog children; `canvasArgRows` replaces
`canvasArgsText`; tests for the rows and the dialog; docs. Decisions: the cut is per value after
formatting; values are text only, selectable; stacking follows `PropertyRow`.

## factory · 2026-12-06 23:52
Built on `factory/FT267-skill-run-dialog-input`.

What was built:
- `components/ui.tsx`: `confirm()` takes an optional `rows: ConfirmRow[]` ({name, value, json});
  `ConfirmHost` draws them via a new `ConfirmRows` inset under the sentence — paper, 8px corners,
  a hairline between rows, name mono muted / value mono foreground at 88px / 16px gap, scrolling
  past 240pt with `EdgeScroll`, stacked on a phone with enlarged text.
- `components/skills/SkillCanvasView.tsx`: `canvasArgsText` → `canvasArgRows`, returning the rows
  by the value rules; the sentence is passed alone.
- Tests: updated `tests/skill-canvas.test.tsx` (each value kind, order, 600 cut, none) and a new
  `tests/confirm-rows.test.tsx` + fixture (rows drawn, no inset when none, sizes, the 240pt scroll
  cap, a short window, a long word breaking, stacking with enlarged text).
- Docs: the spec's status set to implemented with an "As built" section; `docs/skills.md` a
  paragraph on the confirm question; `docs/console/corners.md` lists the inset.

Decisions:
- Stacking follows `PropertyRow` (a phone with enlarged text), which the build corrected the spec to
  say; the spec's drawing stacked at every ≤420px width, kept as the code's rule instead.
- An empty list or object shows as `[]` / `{}`.
- `json` marks nested values but changes nothing on screen (nsh keeps any text's breaks/indent).
- Order is the page's, except that whole-number keys ("2") sort first — a JSON object's own order.

Commits: f4c12bfa (base fix: ChatModeMenu's art plate uses the Console's `bg-paper` name, since
`bg-background` failed `scripts/color-steps.test.mjs` on master), 33513737 (the feature),
617c73f2 (docs).

Installs: none.

Tests: `nsh check` pass; `scripts/test.sh` on the affected files (confirm-rows, skill-canvas) pass;
`scripts/color-steps.test.mjs` pass; `gofmt`/`go vet`/`go test ./...` pass.

Not checked: the real Console in a browser with a real skill page, and the Android and desktop apps
(only the headless fixture and Chrome were run). The dialog's UI was screenshotted in light/dark,
desktop/phone, one/several/none by the coder and compared with the spec (differences reported:
phone-width rows stay side by side with normal text; enlarged text shows ~3 rows before the inset
scrolls; dark not drawn in the spec).

## factory · review · 2026-12-07 00:01
head: 617c73f21b2a7c273dac361db9068a19981e2294
verdict: pass
notes:
- Reviewed `origin/master...HEAD` (30f844fd → 617c73f2). `confirm()` takes optional `rows` and `ConfirmHost` draws them only when there is at least one; `canvasArgRows` formats each value by its kind, cuts each at 600 chars after formatting (never inside an emoji), keeps the page's order, and passes the sentence alone. Rows are selectable text with no Markdown, links or press handlers; stacking follows `PropertyRow` (`textEnlarged() && isMobile()`). No P0/P1/P2/P3 findings.
- Validation: `nsh check` pass; `nsh test tests/confirm-rows.test.tsx` 5 pass; `scripts/test.sh tests/confirm-rows.test.tsx tests/skill-canvas.test.tsx` 2 files 0 failed; probe runs in a `git archive` scratch copy (a 32-char name in the 88px column, 6,000 args opening in ~0.6s, leading spaces and breaks kept); Chrome screenshots light/dark, desktop/phone, one/several/long/nested/none/300-char word/16 rows matched the spec's drawings.
- The same branch carries one base fix outside the item: `ChatModeMenu`'s art plate `bg-background` → `bg-paper` (same value in `theme.json`, so nothing on screen changes; fixes a `scripts/color-steps.test.mjs` failure on master).
- Residual (not the review's own): a stacked row with enlarged text was not screenshotted in Chrome; the desktop and Android apps were not checked; no cap on name length or row count (spec asks for none).

## factory · 2026-12-07 07:04
Shipped: merged into `master` at e064101b, tagged `v0.3.174`.
No linked issue or PR.
Branch `factory/FT267-skill-run-dialog-input` left in place (ship has no clean action).
