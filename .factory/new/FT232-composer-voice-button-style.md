# Composer: voice button is not a primary-styled button

## lyric · 2026-12-02 00:02
OK some ui fix for morph: the voice button, do not use primary style, use outlined or plain.

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- The composer's voice (microphone) button must not use the filled primary style in its idle
  state. Use **outlined** or **plain** instead (the coder picks one and notes why; outlined is the
  closest to the rest of the composer's controls).
- The recording and transcribing states keep their meaning: recording may stay a filled danger
  button; transcribing keeps its busy look. Only the idle primary fill is what the owner is
  rejecting.

### Current behaviour (for the coder)
- `web/console-nsh/components/chat/ChatComposer.tsx`, `voiceButtonLook`: idle returns
  `{ look: "primary", variant: "primary", tint: "primary-foreground" }`; recording returns
  `{ variant: "danger", tint: "on-accent" }`; transcribing returns `{ variant: "plain", busy: true }`.
- The variant names live in `web/console-nsh/components/ui.tsx`
  (`"plain" | "outlined" | "primary" | "danger" | "close" | "outlined-danger"`). The glyph colour
  follows the variant (`circleIconColor`): a plain/outlined button's glyph is `subtle`, not
  `primary-foreground`, so the icon colour must move with the variant or the mic goes invisible.
- Voice and Send share the row's end (`VoiceOrSend`); the voice button is the mic while there is
  nothing to send. Send is untouched by this request.

### Scope
- The voice button's idle look and its glyph colour. Not Send, not the add button, not the voice
  bar's own buttons.

### Checks
1. Idle, empty composer: the mic is outlined or plain, not a filled primary circle; the mic glyph
   is legible in light and dark themes.
2. Press and record: the recording look (red / danger) still shows; transcribing still shows its
   busy look; after stopping it returns to the new idle look.
3. `nsh check` in `web/console-nsh` and the Console tests (`scripts/test.sh`) pass; update the
   voice-control test that asserts the idle variant/look if it hard-codes "primary".

Intake only: no product code changed, nothing built or run.
