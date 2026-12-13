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
