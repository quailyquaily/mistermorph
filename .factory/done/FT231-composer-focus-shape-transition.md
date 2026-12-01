---
branch: factory/FT231-composer-focus-shape-transition
round: 1
---
# Composer: smooth the shape change on focus and state change

## lyric · 2026-12-02 00:02
OK some ui fix for morph: the composer, when it gets focus and changes state, the shape changing needs to be smooth. So please add a transition to it.

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- When the composer changes shape as it takes or loses focus (and on any other state change of the
  frame), the change of shape must be smooth, not a snap. Add a transition so the frame eases
  between its states instead of jumping.
- This is about the composer frame the user sees. Keep the field's focus, caret, selection and
  in-progress composition intact across the change.

### Current behaviour (for the coder)
- `web/console-nsh/components/chat/composerRows.ts` (`followComposerLayout`): a change of rows
  (`one` ↔ `two`) deliberately **snaps** — it runs two frames and animates nothing — while only a
  change of height eases (`LayoutAnimation.configureNext`, 180ms easeInEaseOut). The comment there
  says an eased change of rows was avoided because the field's frame would sweep from the one-row
  width to the full width and the text would reflow on the way.
- The frame itself (`composerField.ts`, `composerFrameClass`) already eases its shadow
  (`transition-shadow duration-[260ms]`) but the border and radius are constant, so nothing else
  animates. The one-row ↔ two-row change is the shape change the user sees.
- Reconciling "smooth" with the reflow concern is the coder's decision; note the default taken and
  why. Do not regress the focus/caret behaviour the snap was protecting (a native move of a focused
  field drops its focus on some phones while the keyboard stays up).

### Scope
- The composer's own frame/row layout transition. Not the voice bar, not the quote bar beyond what
  they share with the frame, not unrelated animations elsewhere.
- No change to when the rows change (FT226's rule: empty + unfocused collapses, otherwise two rows).

### Checks
1. Empty, unfocused composer → tap the field: the frame eases from the collapsed shape to the
   expanded shape; no visible snap; the field keeps focus and the caret.
2. Expanded composer → clear it and let it lose focus: the frame eases back to the collapsed shape.
3. Typing, pasting a multi-line draft and a restored draft still land on the right rows, and the
   existing height easing is not broken.
4. `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass;
   update the composer-rows tests if the transition contract changes.

Intake only: no product code changed, nothing built or run.

## factory · plan · 2026-12-02 00:20
Behaviour: with an empty, unfocused composer, tapping the field eases the frame from the collapsed
one-row shape to the expanded two-row shape instead of snapping; clearing and blurring eases it back;
the field keeps its focus, caret and composition. reduceMotion() still snaps. Scope: the composer
frame's own geometry (`composerField.ts`, `composerRows.ts`); no change to *when* rows change (FT226),
not the voice/quote bars. Decisions: the frame's geometry eases while the field's width still snaps at
the row change (a width ease reflows the text — the documented reason the rows snap today), so the
frame gets its own transition; ~200ms easeInEaseOut, in step with the frame's existing 260ms shadow.
Checking: `nsh check` and the Console composer tests.

## factory · 2026-12-02 00:34
Built on `factory/FT231-composer-focus-shape-transition` at `e318025b`. The composer now eases
between its collapsed and expanded shapes on focus and state change.

What changed (all under `web/console-nsh`): `composerRows.ts` and `composerField.ts` ease the frame's
geometry; `ComposerFieldSlot.tsx` clips the field's slot so a multi-line draft cannot draw over the
controls while easing; `ChatComposer.tsx` wires it; `PORTING.md` records the traps; the
chat-composer, chat-composer-rows and chat-composer-field tests and the composer-field fixture updated.

Decisions: nsh cannot transition a height by class and the web runtime cannot animate a single view,
so the plan's fallback was used — `LayoutAnimation.configureNext` at the row change. The field's width
snaps when expanding (as planned); the exceptions are collapsing and re-focusing mid-ease, both only
with an empty draft, so no text reflows. Drafts put in from outside now ease too, revealed from the
top. Quote and voice bars still appear at once, as scoped; reduced motion snaps as before.

Installs: none.
Test result: `nsh check` passes; the three composer console test files pass (`test.sh`, 3 files, 0
failed); the repository gate (`gofmt -l`, `go vet ./...`, `go test ./...`) passes.

Not checked: real Android, iOS and desktop (including a soft keyboard rising with the ease), and an
IME composition in progress during the ease — only read, not run. The Console suite as a whole has two
files failing the same way on the base commit (`todo-calendar`, `tests/web/chat-composer-rows`), not
from this change.

Also: paths written outside the worktree and $TMPDIR were the coder's own memory notes under
`~/.claude/projects/…/memory/`; some suite logs and the Go run's temporary HOME were left in `/tmp`.

## factory · review · 2026-12-02 01:11
head: e318025b
verdict: pass
notes:
- The coder review (Claude Code) found no P0/P1/P2/P3 in origin/master...HEAD. Verified in the worktree: `gofmt -l` clean and `go vet ./...`/`go test ./...` pass; `nsh check` passes; the three composer Console test files pass.
- Two Console test files fail on head — `tests/todo-calendar.test.tsx` (JST zone) and the Chrome-only `tests/web/chat-composer-rows.test.tsx` test 1 — but both fail identically on base 17aa643b, so they are not from this change.
- A Chrome frame probe confirmed the focus/blur/refocus/draft/paste cases ease with no snap, the field keeps focus and selection, and reduced motion still snaps; resize still snaps by design.
- Not checked: real iOS/Android/desktop with a rising soft keyboard, and an IME composition during the ease.

## factory · 2026-12-02 07:05
merged into `master` at `b9f03243` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
