# Composer: empty input turns the send button into the talk (voice conversation) entry; icons morph

## lyric · 2026-12-13 12:21
AI composer 的按钮 ux 调整一下：
内容不为空才会出现发送按钮。如果内容为空，发送按钮改成进入 voice conversation mode 的按钮。两个按钮的切换，其实只需要直接让图标转化过去，小飞机形变为波形，波形形变为小飞机。

## notes · 2026-12-13 12:25 (scope hints, not the plan)

Current state in `web/console-nsh/components/chat/ChatComposer.tsx`: send, the mic (`voiceControl`,
`voiceAvailable`) and the talk/voice-conversation entry (`talkControl`, `talkAvailable`) are three
separate controls; the old voice/Send "drum" (`DRUM_STEP`/`drumOffsets`, a glyph-rotation motion) is
already in the file as precedent for swapping glyphs in one button.

What the owner wants:

- One button slot. Non-empty input → Send (paper-plane glyph). Empty input → talk entry
  (voice conversation mode), waveform glyph.
- The switch is an icon morph in place, not a slide/rotate: paper plane ⇄ waveform, deforming into
  each other. Reduced motion: swap without the morph.
- Decide what happens to the separate mic control and the old talk button once the send slot carries
  the talk entry — do not leave two ways to enter the same mode; flag any reading you keep.
- Sending while the button is a talk button must be impossible; focus/Enter behavior unchanged.

Scope: `components/chat/ChatComposer.tsx` and its tests; touch `chatController.ts` only if the
button's affordance depends on composer state there.

## factory · plan · 2026-12-13 12:55
Behaviour:
- One 38pt circle slot at the composer's right edge, where Send is today. It carries Send while the draft has content and a file is attached or the draft is non-empty; it carries the talk (voice-conversation) entry while the draft is empty and there are no file items.
- The two states swap in place: the glyph morphs paper-plane ⇄ waveform, the same circle, no slide and no rotation of the whole button. Reduced motion: the glyph is swapped without the morph.
- Tapping while empty starts a voice conversation (the talk control's press). Tapping while non-empty sends (the send control's press): a talk state that is not "on" never changes what a press does while the draft has content.
- While a voice conversation is on (`talkState !== "off"`), or the mic is recording/transcribing, the slot keeps its own meaning: send is impossible then, as today.
- Busy sending: the slot is the busy primary button (BusyBeam), never the talk glyph.
- No duplicate talk entry: with the send slot carrying the talk entry, the separate talk circle is not rendered. The mic (`voiceControl`) is kept only while it is actually recording/transcribing or about to (`voiceAvailable && !talkOn()`), so there is exactly one way into talk and the mic stays only where it is not the same affordance.
- Enter/focus behaviour unchanged.
Scope:
- `components/chat/ChatComposer.tsx` (the actions row and the send/talk controls, the shared slot), its tests (`tests/chat-composer.test.tsx`, `tests/voice-conversation-composer.test.tsx`), and `components/chat/composerField.ts` only if a class is needed.
- Out on purpose: `chatController.ts` unless the button's affordance depends on composer state there (it does not: `talkAvailable`, `talkState`, `voiceAvailable`, `voiceState` are props).
Decisions:
- Default: keep `voiceControl` rendered only while `voiceAvailable` and there is no live talk; drop the standalone `talkControl` (its press moves onto the send slot's empty state). Rationale: one way into talk, the owner's "do not leave two ways to enter the same mode".
- The slot's press while empty calls `onTalk`; the disabled/label/testIDs follow the talk state. Send's `onSubmit` path (keyboard dismiss on touch) is unchanged for the non-empty press.
- Glyph morph: reuse the existing single-button glyph transition (`transition duration-[260ms]` already on Send's Image) with the paper-plane and waveform cross-fading/deforming in the one slot; guard with `reduceMotion()`.
Checking:
- Tests: draft empty → slot is the talk entry (waveform, press starts talk); draft non-empty → slot is Send (plane, press sends); no standalone talk button; recording keeps the mic and hides talk entry; sending shows the busy state.
- Manual: on a phone width and a desktop width, the morph looks in place and does not move the row.
