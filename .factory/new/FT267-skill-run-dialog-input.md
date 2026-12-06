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
