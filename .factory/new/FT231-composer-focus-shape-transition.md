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
