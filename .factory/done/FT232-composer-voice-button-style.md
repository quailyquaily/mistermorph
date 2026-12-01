---
branch: factory/FT232-composer-voice-button-style
round: 1
---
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

## factory · plan · 2026-12-02 01:13
**Behaviour**: idle, the composer's voice (microphone) button is the **outlined** circle button (a hairline ring, transparent fill) instead of the filled primary circle; its mic glyph takes that variant's own colour (`circleIconColor("outlined")` → `subtle`), legible in both themes. Recording stays the filled danger circle (red, an `on-accent` glyph); transcribing keeps the busy look (plain variant + BusyBeam, an `ink` glyph); after stopping it returns to the outlined idle look. Send is untouched; the add button and the voice bar's own buttons are out of scope.
**Scope**: `web/console-nsh/components/chat/ChatComposer.tsx` `voiceButtonLook`'s idle branch (variant, tint, and the `look` name carried in the glyph's testID), plus the tests that assert the idle look. Not Send, not the recording/transcribing states' look.
**Decisions**: `outlined`, not `plain` — closest to the composer's other controls, and a visible ring so the mic still reads as a button beside Send. The glyph colour follows the variant (idle → `subtle`), so it is not left invisible white. The idle `look` field was renamed so its testID no longer claims `primary`; the recording and busy names stay.
**Checking**: `nsh check` in `web/console-nsh`; `web/console-nsh/scripts/test.sh` with `chat-voice-icon.test.tsx` updated to the new idle look and testID; the factory `test` (`gofmt`, `go vet`, `go test`).

## factory · 2026-12-02 01:13
Built on `factory/FT232-composer-voice-button-style` (commit `046e58fe`): idle voice button is now the outlined circle with its `subtle` glyph; recording and transcribing unchanged; testIDs and the voice tests updated (`chat-voice-icon`, `chat-voice`, `android-voice`, and the `voice-control-app` fixture gained a `set-dark` control so the icon test can check both themes).

Decisions: outlined over plain (see the plan). The icon test's dark runs now set the scheme themselves.

Installs: none (all tooling already present).

Tests: `nsh check` clean. Console tests via `scripts/test.sh`: `chat-voice-icon` 9/9, `chat-voice` and `android-voice` pass. Factory `test` (gofmt, go vet, go test ./...) passes. A handful of Console files fail for environment reasons unrelated to this item — `Socket path too long` when Chrome starts under the run's long TMPDIR (10 web tests), and `todo-calendar.test.tsx` whose 6 failures reproduce identically on `origin/master` (a time-of-day assumption). None touch the voice button.

Not checked: the button was not viewed in the real app by hand; the look is asserted through the variant classes and the glyph's tint.

## factory · review · 2026-12-02 01:26
head: 046e58feb8a2481df4433cf7e34e501c4bd97953
verdict: pass

## factory · 2026-12-02 07:05
merged into `master` at `c6789e0f` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
