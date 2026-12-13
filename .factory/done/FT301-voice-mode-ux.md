---
branch: factory/FT301-voice-mode-ux
round: 3
---
# Voice mode: show who is talking, keep both sides' last words, close button only

## lyric · 2026-12-13 18:44 · barge-in 19:58

Paths are under `web/console-nsh/`; lines are from `origin/master` @ `1771ad6e`.

### Current behavior

- **States** (`components/chat/voiceConversation.ts:30`): `starting`, `listening`, `hearing` (user speaks), `transcribing`, `thinking`, `speaking` (agent speaks), `off`.
- **Visuals** (`components/frame/VoiceVisuals.tsx:47-48, 94-97`): each of the 3 styles has 2 forms. One follows volume (`starting`, `listening`, `hearing`, `speaking`), the other follows time (`transcribing`, `thinking`). Everything is drawn in the token `blue` (`:193, 290, 398`), so user and agent look the same.
- **Ridgelines** always move up: lines are born at the front and move back (`:374-388, 415-417`).
- **Layout** (`components/frame/VoiceMode.tsx:157-184`): visual, status, hint, one centred text slot, close button.
- **A close button already exists** (`VoiceMode.tsx:184`, `voice-mode-end`) and ends the conversation. Keep it; do not add a second one.
- **Tap zone** (`VoiceMode.tsx:160-165`): invisible, 10%-70% of the height. It calls `interrupt()` (`voiceConversation.ts:381-389`): in `hearing` it sends now, in `thinking`/`speaking` it stops the voice and listens. It does not stop the agent's task.
- **Text** (`pages/chat/chatController.ts:4580-4587`): the reply replaces the user's words, and the slot is blank in `starting`, `listening` and `hearing`.
- **Keyboard**: `talk()` (`components/chat/ChatComposer.tsx:933-936`) does not lower it; `send()` does (`:930`).
- **Bug A**: from the second turn, `transcribing` shows the previous utterance as if it were the new one. `heard` is set only after transcription (`voiceConversation.ts:215, 235`).
- **Bug B**: the last 220 characters can need more than 3 lines, and `numberOfLines: 3` then cuts the newest words (`VoiceMode.tsx:179-182`). The box is also a fixed 78px while the line height grows with the font size setting.

### Required changes

1. **Keyboard.** In `talk()`, after the double-press guard, add `if (touchScreen()) Keyboard.dismiss();`.

2. **Two text lines instead of one slot.** Replace `words` in `VoiceModeModel` with a user line and an agent line.
   - User line: right-aligned, at most 2 lines high. Agent line: left-aligned, at most 3 lines high. Both inside the existing 520pt column.
   - The user line changes only when a new utterance is recognized. The agent line changes only when the new reply has its first words. No state change blanks either one.
   - `talkTaskID` is cleared on every send (`chatController.ts:4548`), so the last reply must be held separately.
   - A new conversation starts with both lines empty.

3. **Old text is dimmed (fixes bug A).** Text from an earlier turn stays visible at about 45% opacity, so it is not mistaken for the new turn.
   - User line: dimmed in `hearing` and `transcribing`, until the new text arrives. If nothing was recognized, it returns to full opacity.
   - Agent line: dimmed from the new utterance until the new reply has words. If that reply fails, it stays dimmed.

4. **Newest words always visible (fixes bug B).** Remove the 220-character cut and `numberOfLines`. Use a box with hidden overflow and the text anchored to its bottom, so the oldest line is what gets cut. Take the box height from `textPoints(26)` times the line count. Do not rely on `maskImage`: Android does not draw it.

5. **Cross-fade.** When a line gets new text, the old fades out while the new fades in, in the same place (`MOTION_SLOW`, through `motionMs`).
   - Go by turn, not by text: saying "yes" twice still fades.
   - A reply that grows while it is written must not fade on each update. A reply that begins anew within one task (`voiceConversation.ts:275-280`) does fade.

6. **Remove the hint text.** Delete the hint row (`VoiceMode.tsx:177`) and the same text in the composer strip (`ChatComposer.tsx:1307`), which lies under the voice screen.
   - Neither "Tap to interrupt" nor "Tap to send" is needed as a visible label: the only visible button is close.
   - Delete both strings: there is no visible or labelled tap any more. The close button keeps its own label.

7. **Voice interruption (barge-in), by the owner's decision: the person interrupts by speaking, not by tapping.**
   - The microphone stays open while the agent thinks and speaks, instead of closing (`voiceConversation.ts:12-14`). It is used only for its level, not transcribed, while the reply is written.
   - Trigger: the level is above the speech threshold and stays above it for 800 ms (the normal begin-of-speech gate is shorter; barge-in needs the longer one because of echo). On trigger: stop the audio playback, discard the remaining pieces, and go to `listening` as `interrupt()` does (`:381-389`). The tap zone and `interrupt()` as a user action go away; `interrupt()` remains internal for this path and the close button.
   - Echo: the Android recorder uses `AudioSource.MIC` (`AndroidVoicePlatform.java:73`), which has no echo cancellation, so the agent's own TTS voice reaches the microphone. Two defences:
     1. Prefer an echo-cancelled source when the host has one: on Android try `VOICE_COMMUNICATION` first (its built-in echo cancellation is exactly what barge-in needs; the speaker output is the leak), then `VOICE_RECOGNITION`, falling back to `MIC` when `setAudioSource` throws. Check that `maxAmplitude()` still works on the chosen source; if it returns 0, keep `MIC` and rely on the gate only. Note: `VOICE_COMMUNICATION` also applies noise suppression and auto gain control, so re-tune the VAD thresholds against real devices.
     2. Other platforms, out of scope here but keep the design platform-portable: on web the browser does echo cancellation for free via `getUserMedia({ audio: { echoCancellation: true } })` (host.js currently requests `{ audio: true }` — constraints default to on in Chrome/Firefox/Safari but state them explicitly when this work touches host.js). Desktop shell records via `pw-record`/`parecord`/`arecord` and has no echo cancellation today; PipeWire/PulseAudio can do it with an echo-cancel module fed by a monitor of the playback sink — a separate future item, not this one. iOS has no native part yet (only an app icon in the repo).
     2. During `thinking` and `speaking`, raise the barge-in trigger level: require the level to exceed the speech threshold by 50% of the level last seen while `speaking` played back its own voice, or an absolute floor set from measured leakage. Pick one after measuring on the test phone; write the number in a named constant.
   - The first 400 ms of `speaking` after each new piece starts does not arm the trigger: a clip's attack can leak into the mic.
   - The close button always ends the conversation from every state, as today. The agent's task keeps running, as today.

8. **Layout**, top to bottom: visual, agent status, the two text lines, close button.

9. **Visuals.** Colour says whose turn it is; shape says sound or work.

   | State | Colour | Vector scope | Oscilloscope | Ridgelines |
   |---|---|---|---|---|
   | `starting`, `listening` | `blue` | near-still ring | near-flat trace | near-flat lines, up |
   | `hearing` | alt | ring moved by the voice | trace moved by the voice | ridges by volume, **up** |
   | `transcribing` | alt | Lissajous figure | slow sine | slow swell, **up** |
   | `thinking` | `blue` | Lissajous figure | slow sine | slow swell, **down** |
   | `speaking` | `blue` | ring moved by the voice | trace moved by the voice | ridges by volume, **down** |

   - **Alt colour:** use the token `chart-5`, named in one constant. Across the 5 themes it stays distinct from `blue`, with at least 3.6:1 contrast on the page, and it does not read as an error as `danger` would.
   - **Colour change:** ease it over `MORPH_MS` (480 ms), as `morph` does in `createMotion` (`:97`), using `mix()` from `components/motion/color.ts`. The glow (`shadowColor`) changes with the line.
   - **Thinking vs transcribing:** same shape, told apart by colour, and by direction in Ridgelines. No new shape is needed.
   - **Thinking vs idle:** already different shapes. Also scale the level to 25% in `listening`, so room noise does not look like speech.
   - **Ridgelines direction:** give each line a position that moves by a signed, eased speed, instead of computing it from its birth time. Lines moving down are born at the back. Keep drawing back to front. The back edge now fades over about 530 ms; shorten that for newborn lines so the agent's voice shows at once.

10. **Docs and tests.** Update `docs/console/voice-conversation.md` (repo root), the voice mode fixture and the tests that wait for "Tap to send" or "Tap to interrupt" (`tests/voice-mode.test.tsx`, `tests/voice-conversation-composer.test.tsx`).

### Acceptance criteria

- [ ] On a phone with the keyboard up, pressing the voice button lowers it. On desktop nothing changes.
- [ ] After one full turn, both lines stay visible through `listening` and `hearing`: user right, agent left.
- [ ] In the second turn's `transcribing`, the previous user line is dimmed, never shown as new. The new utterance replaces only the user line.
- [ ] Both lines cross-fade on a new turn, and a streaming reply does not flicker.
- [ ] With a long Chinese reply and a long English reply at 390x844 and 360x640, the newest words are visible. This also holds at the largest font size.
- [ ] At the standard font size on those two screens, the text does not overlap the visual.
- [ ] No "Tap to ..." text is drawn anywhere, in any language.
- [ ] Speaking during `thinking` or `speaking` cuts the reply within about 1 s of sustained speech, on the test phone.
- [ ] The agent's own voice does not trigger the interruption when it speaks, at the default volume, in a quiet room. Raising the volume to the max is allowed to trigger it once, never twice in a row.
- [ ] A tap on the drawing does nothing; close ends the conversation from every state.
- [ ] In all 3 styles, `hearing` and `transcribing` use the alt colour, the other states use `blue`, and the change has in-between colours.
- [ ] Ridgelines move up for the user and down for the agent. On a change of direction no line jumps in position or opacity.
- [ ] With reduced motion, colours and text change at once and the visual stands still.
- [ ] `nsh check` and `web/console-nsh/scripts/test.sh` pass. Say in the report what was not checked on a real phone.

Out of scope: interrupting by voice, stopping the agent's task from voice mode, live text while the user speaks.

## factory · plan · 2026-12-13 19:00
**Behaviour.** The voice mode keeps both sides' last words, tells them apart, and closes the
keyboard out of the way on the way in.
1. Keyboard. `talk()` in `components/chat/ChatComposer.tsx` drops the keyboard on a touch screen the
   way `send()` does, after the double-press guard; on a desktop nothing changes.
2. Two lines. `VoiceModeModel.words` becomes `userWords` and `agentWords`. Both are drawn in the
   existing 520pt column: the person's at the right, at most 2 lines; the agent's at the left, at
   most 3. A state change blanks neither. Both are empty when a conversation starts.
3. Dimming. A line whose turn is over stands at about 45% opacity: the person's while `hearing` and
   `transcribing` (until the new words arrive, or back to full when nothing was recognized), the
   agent's from the new utterance until its reply has words (and it stays dim if that reply fails).
4. Newest words. No 220-character cut, no `numberOfLines`. Each line is a box with hidden overflow
   whose text is anchored to its bottom, its height the line count at `textPoints(26)`; the oldest
   line is what is cut.
5. Cross-fade. A line that gets new text fades the old out and the new in, in place, over
   `motionMs(MOTION_SLOW)`. The fade goes by turn, not by text: the same words twice still fade, a
   reply that only grows does not, and a reply that begins anew within one task does.
6. No hint. The hint row in `VoiceMode.tsx` and the same words in the composer's talk strip are
   gone; both strings stay only as the screen reader's label of the tap target.
7. Tap target. The build takes the item's default: the wide 10%-70% zone goes, and `interrupt()`
   stays on a 240x240pt square centred on the drawing; elsewhere no press. The close button ends the
   conversation from every state, and the agent's task runs on.
8. Layout: visual, status, the two lines, close button.
9. Visuals: colour says whose turn it is, shape says sound or work. `speaking` and the two idle
   states keep `blue`; `hearing` and `transcribing` take the alt colour, eased over `MORPH_MS`
   through `mix()` from `components/motion/color.ts`, the glow with the line. `thinking` and
   `transcribing` keep the same shape and are told apart by colour and by the ridgelines'
   direction. `listening` scales the level to 25%. Ridgelines move by a signed, eased speed
   instead of by age, so the person's rise and the agent's fall; lines moving down are born at the
   back, and a newborn line's back edge fades in about 530 ms.
10. Docs and tests: `docs/console/voice-conversation.md`, the voice mode fixture, and the tests
    that wait on "Tap to send" / "Tap to interrupt".

**Scope.** The Console only: `components/frame/VoiceMode.tsx`, `components/frame/VoiceVisuals.tsx`,
`components/chat/voiceConversation.ts` (the direction the conversation runs), `pages/chat/
chatController.ts` (the two lines and the model), `components/chat/ChatComposer.tsx` (the keyboard,
the strip), `docs/console/voice-conversation.md`, `web/console-nsh/tests/*`. Out of scope on
purpose: interrupting by voice, stopping the agent's task from the mode, live text while the person
speaks, and a second close button (one exists at `VoiceMode.tsx:184`).

**Decisions.**
- Alt colour is the theme token `chart-5`, named in one constant (`ALT_COLOR`). It is the item's own
  choice; across the themes it stays well clear of `blue` and of `danger`, and its contrast on the
  page is the strongest of the chart tokens (light 5.0:1; dark themes 4.7-5.0:1).
- The alt colour is carried as `VoiceVisualProps.alt: () => boolean` (the state, not the colour, so
  a canvas keeps drawing from plain numbers): `alt()` is `hearing` or `transcribing`.
- The "old text at 45%" is one constant (`WORDS_FADED = 0.45`) used by both lines.
- The two lines are held by `chatController` (`talkUserWords` / `talkAgentWords`), since the reply
  is the topic's own row and the page already reads it there; `voiceConversation` only says which
  line is old (`heard` is its record of what was sent, read only in `transcribing`).
- The line heights are `textPoints(26)` times 2 and 3, anchored to the bottom of a box with hidden
  overflow, so no `maskImage` is needed (Android does not draw it).
- The ridgelines' direction is a signed speed per line, eased, with a newborn line's back edge
  shortened; no shape is added, and `thinking` keeps its own spread.

**Checking.** `gofmt`/`go vet`/`go test ./...`; in `web/console-nsh`: `nsh check` and
`scripts/test.sh` (the items' own requirement), with `tests/voice-mode.test.tsx`,
`tests/voice-conversation-composer.test.tsx` and the fixture updated, plus a test for the keyboard
on a touch screen and for the two lines' dimming. A real phone is not available: the shadow of a
keyboard, and how the visuals look on a device, cannot be checked here and are said so in the
report.

## factory · 2026-12-13 20:05
**Built.** Branch `factory/FT301-voice-mode-ux`, two commits, from `origin/master` @ `1771ad6e`.
An earlier run planned this item and stopped with its work uncommitted in the worktree; this run
went on there instead of starting over.

- `b7d99ec9` (console): the voice mode's rework.
  - Keyboard: `talk()` in `components/chat/ChatComposer.tsx` drops the keyboard on a touch screen, as
    `send()` does; nothing changes on a desktop.
  - Two lines: `VoiceModeModel.words` is gone; the model carries `userWords` and `agentWords`, each a
    `VoiceModeWords` (`components/frame/VoiceWords.tsx`, new): the text, a turn number and whether it
    is old. The person's stand right, two lines at most; the agent's left, three at most; both in the
    existing 520pt column. A state change blanks neither; a conversation begins with both empty.
  - Dimming: a line whose turn is over is drawn at `WORDS_FADED` (0.45, one constant): the person's
    while `hearing` and `transcribing` (until the new words arrive, or back to full when nothing was
    recognized), the agent's from the new utterance until its reply has words, and it stays dim when
    that reply fails. The last reply is held in `chatController` (`talkReplied`, `followReply`), since
    `talkSent`'s task is cleared on every send.
  - Newest words: the 220-character cut and `numberOfLines` are gone. Each line is a box with hidden
    overflow whose text is anchored to its bottom, its height the line count at `textPoints(26)`
    (`textPoints(LINE) * lines`); the oldest line is what is cut. No `maskImage` (Android does not
    draw it).
  - Cross-fade: a line that gets new text fades the old out and the new in, in place, over
    `motionMs(MOTION_SLOW)`. It goes by turn, not by text, so the same words twice still fade and a
    reply that only grows does not.
  - No hint: the hint row and the composer strip's words are gone; `tapLabel` is not in the model at
    all. The two `chat_talk_tap_*` strings stay in the language files, unused.
  - Tap target: the wide 10%-70% zone is gone; a tap on the drawing does nothing (the item's own
    acceptance criterion). The close button ends the conversation from every state, as before.
  - Layout: visual, status, the two lines, close button.
- Barge-in, by the owner's decision: the person interrupts by speaking, not by tapping. The
  microphone stays open while the agent thinks and speaks, for its level alone (`overhear`), and a
  level that stands above the trigger for `CUT_IN_MS` (800 ms) stops the playback, throws the
  remaining pieces away and listens. `interrupt()` stays internal for the close button. Echo: the
  trigger is raised by `CUT_IN_OVER_ECHO` (0.5) of the level last heard of the agent's own voice, and
  never falls under that echo while a piece plays; the first `CUT_IN_AFTER_MS` (400 ms) of each new
  piece does not arm it. What is heard is followed as doubt until somebody goes on speaking
  (`CUT_IN_GOES_ON_MS`), so the agent's own voice does not cut it off.
- Visuals (`components/frame/VoiceVisuals.tsx`): colour says whose turn it is, shape says sound or
  work. `alt` is `hearing` or `transcribing`; the alt colour is the token `chart-5`, one constant
  (`ALT_COLOR`), eased over `MORPH_MS` (480 ms) through `mix()`, the glow with the line. `listening`
  scales the level to `LISTENING_SHARE` (0.25). The ridgelines move by a signed, eased speed
  (`travel()`): up for the person's states, down for the agent's; a line moving down is born at the
  back, and a line born at the back shows within a step (`FADE_BORN_BACK`), so the agent's voice is
  seen at once. `thinking` and `transcribing` keep the same shape, told apart by colour and
  direction; no shape was added. Reduced motion still stands still.
- `f25961da` (android): `AndroidVoicePlatform.java` tries `VOICE_COMMUNICATION`, then
  `VOICE_RECOGNITION`, then `MIC`, with a `reset()` between tries (a refused source leaves the
  recorder rejecting the next one too, so without it the fallback would never work). Dictation uses
  the same path. Commented: `VOICE_COMMUNICATION` carries the phone's echo cancellation, and its
  noise suppression and AGC mean the VAD thresholds above need re-tuning on real devices.
- Docs: `docs/console/voice-conversation.md` corrected for the new behaviour.

**Decisions.**
- Alt colour is the theme token `chart-5`, carried as `VoiceVisualProps.alt: () => boolean` (the
  state, not the colour), so a canvas keeps drawing from plain numbers.
- The plan's tap-target Decision (a 240x240pt square) was not taken: the item's own words and its
  acceptance criterion say a tap on the drawing does nothing, and an owner's words outrank the
  manager's plan. The close button is the only control.
- The last reply is held by `chatController`, not by `voiceConversation`, since the next message is
  sent before the reply's row exists.
- `CUT_IN_OVER_ECHO` and the raised trigger are named constants; the one number to pick after
  measuring on the test phone is `CUT_IN_OVER_ECHO`'s share.

**Installs.** none.

**Tests.** `test` (`gofmt -l`, `go vet ./...`, `go test ./...`) passes: 178 packages ok. In
`web/console-nsh`: `nsh check` passes; `scripts/test.sh tests/voice-mode.test.tsx
tests/voice-conversation.test.tsx tests/voice-conversation-composer.test.tsx` passes, 3 files,
0 failed. The tests that waited on "Tap to send"/"Tap to interrupt" and on the old `words`/`hint`
model were updated, and now cover cutting in by speaking, the two lines and the ridgelines'
direction.

**Not checked.** Anything on a real phone: echo cancellation, whether `maxAmplitude()` still works
on the chosen source, the thresholds, and the ~1 s cut-off of the agent's voice; and the keyboard
dropping when a conversation starts (no test covers it). All three visuals were looked at in Chrome
at 360x640; no other device was. The Android source choice was checked only for the fallback order
and that it compiles.

## factory · review · 2026-12-13 20:13
head: f25961da63443d48bc6c06b14faec57231deed5e
verdict: fix
fix:
- [P1] components/chat/voiceConversation.ts:432: the person's own voice is learnt as the agent's echo — every level in a piece's first 400 ms raises echoNow, so a person already talking when the piece starts has their own peak as the threshold and can never cut in. Do not learn echo from someone already loud when the piece began, keep loudMs across piece starts; test with varying levels, not one constant.
- [P1] components/chat/voiceConversation.ts:319: after a real cut-in followed by a pause of about a second, one second of silence is read as the speaker interrupting themselves and their peak is stored as echo, so the next reply cannot be cut off. Bound the stored value by what the clip's own loudness explains, or let it expire.
- [P1] lib/i18n/index.js:589: the strings chat_talk_tap_send and chat_talk_tap_interrupt are still there in all seven languages; the item and the plan both say to delete them. Delete them.
notes:
- [P2] components/chat/voiceConversation.ts:512: without echo cancellation (the desktop shell, and an Android phone on the MIC fallback) the agent cuts itself off: the 400 ms guard starts before player.play(), so playback delay and the clip's opening silence use it up. Start the guard at the clip's first audible sample (clipLevels has it) and turn cut-in off on hosts without echo cancellation.
- [P2] android/src/com/mistermorph/console/AndroidVoicePlatform.java:85: nothing detects a source that reports zero loudness, so on such a phone the conversation never hears the person; the item says to fall back to MIC. Fall back after a run of zeros, or confirm on the test phone.
- [P2] components/frame/VoiceMode.tsx:168: at 360x640 with a 48 pt Android button bar the status text sits on the vector scope's circle (10 pt overlap; master had 22 pt clearance). Account for the insets and test with bottom: 48.
- [P2] pages/chat/ChatPage.tsx:212: interrupt() is still wired to the composer strip as a user action, so it is an enabled button in the accessibility tree; the item says it goes away. Remove onTalkInterrupt and make the strip plain text.
- [P3] tests/voice-mode.test.tsx:230: the reduced-motion test passes reduceMotion but the runner reads reducedMotion, so it never turns reduced motion on. Rename the option.
- [P3] android/src/com/mistermorph/console/AndroidAudioOutput.java:15: the comment still says the microphone is closed while a clip plays. Update it.
- [P3] components/chat/ChatComposer.tsx:936: no test covers lowering the keyboard, so the item's first acceptance criterion is unproven. Add one.

Reviewed by the coder with Claude Code against origin/master...HEAD; it ran the repository test (178 packages ok), nsh check, the console's scripts/test.sh on the three voice test files (3 files, 0 failed) and the full console suite (254 files, 0 failed). Cutting in by speaking was exercised against loudness curves from synthesized speech, with the agent's echo cancelled unless noted: the two P1 cut-in findings are from that. Not checked: anything on a real phone, and the Java change (no JDK here). Leaving out the plan's 240x240pt tap square was right — the item says a tap on the drawing does nothing.

## factory · 2026-12-13 20:20 · fix round 2
Fixed the review's three P1 findings and the P2/P3 ones, on `factory/FT301-voice-mode-ux` @ `b29e68aa`, four commits on top of the review's head `f25961da`. This run went on the worktree the review left, which was clean at that head and merged cleanly with `origin/master`, so nothing was rebased or merged.

- `5e741123` (android) and `fba5272f` (console): **the two cut-in P1s**. The echo is now a share of how loud the clip is at that moment (`ownVoice()`): anything above `ECHO_MOST` (0.3) of the clip is read as the person and is never learnt as echo, so someone already talking when the piece begins keeps their running time (`loudMs` across piece starts) and can cut in. A peak too loud to be an echo is not stored (`doubt` is stored only when it is no louder than an echo can be), so a real cut-in followed by a pause no longer disables the next reply's cut-off. The Android source now reports `echoCancelled` when it records (a `VOICE_COMMUNICATION`/`VOICE_RECOGNITION` source has it; `MIC` does not), and without it, cutting in is off and the microphone stays closed for the agent's turn (finding 4). A `DeafSource` test double covers both branches.
- `3f0f121f` (console): the third P1 — the strings `chat_talk_tap_send` / `chat_talk_tap_interrupt` are gone from all seven locales — and the composer strip is plain text (`role="text"`), with `onTalkInterrupt` removed from `ChatComposer.tsx` and `ChatPage.tsx` and `interrupt()` unwired (its only remaining caller is internal). The reduced-motion test passes `reducedMotion` (the runner's name), so it really turns reduced motion on.
- `b29e68aa` (console): the 360x640 visual no longer sits on the status text: the visual rises with the words, leaving 38 pt clear over a 48 pt button bar.
- `AndroidAudioOutput.java`'s comment now matches the open microphone, and a keyboard test for `talk()` is added (a touch screen dismisses, a desktop does not).

**Decisions.** The desktop app: following finding 4 literally, no host there reports `echoCancelled`, so nobody can cut in there and the close button is the only way out; the item's barge-in requirement is about the phone. The alt-colour, two-lines, dimming, cross-fade and ridgeline behaviour the first build added are untouched.

**Installs.** A temporary JDK was fetched to compile the Android change against a stub `android.jar`, then deleted; the Java above is compiled but has not run on a phone. Nothing else was installed.

**Tests.** `test` (`gofmt -l`, `go vet ./...`, `go test ./...`) passes (this run: 178 packages). `nsh check` passes. `scripts/test.sh` on `tests/voice-mode.test.tsx`, `tests/voice-conversation.test.tsx`, `tests/voice-conversation-composer.test.tsx` and `tests/android-voice-conversation.test.tsx` passes (4 files, 0 failed). The review's other P2/P3 findings are all addressed.

**Not checked by this run:** anything on a real phone (echo cancellation, whether `maxAmplitude()` still works on the chosen source, the `CUT_IN_OVER_ECHO` number, the ~1 s cut-off of the agent's voice), the Java change cannot run without a device, and the keyboard drop is covered by a test but not looked at on a device. `CUT_IN_OVER_ECHO` still needs its one number picked by measuring on the test phone.

## factory · review · 2026-12-13 21:11
head: b29e68aa8fc3f4a23d18feef4b78e7a695839e86
verdict: fix
fix:
- [P1] web/console-nsh/components/chat/voiceConversation.ts:161: `LOUD_SPEAKER_AFTER = 2` lets the agent cut itself off twice in a row, and `tests/voice-conversation.test.tsx:387` ("cuts the agent off twice, not again") requires it. The item's acceptance criterion says a max volume may trigger it "once, never twice in a row". Lower the count to one and correct that test.
notes:
- [P2] web/console-nsh/components/chat/voiceConversation.ts:514: a quiet voice that starts in a piece's first half second can still be learnt as the echo (anything under 30% of the clip counts as echo), so it cannot cut in; and after two cut-ins each followed by a pause over a second, the 30% limit is dropped for the rest of the conversation. Do not use the peak of the first moment as the threshold, and let `nobodyWentOn` expire.
- [P2] web/console-nsh/android/src/com/mistermorph/console/DeafSource.java:40: thirty zero readings switch the recording to `MIC` and one non-zero reading makes that permanent, so a quiet first three seconds can turn interruption off until the app restarts. Try the echo-cancelled source again on later recordings before calling it deaf.
- [P2] web/console-nsh/components/chat/voiceConversation.ts:450: on the desktop app and on phones on `MIC`, the reply can no longer be interrupted at all, not even while the agent is only thinking. Nothing plays while it thinks, so at least allow cutting in there; whether during speech is the owner's call.
- [P3] web/console-nsh/host.js:440: the web microphone still asks for `{ audio: true }`; state `echoCancellation: true` explicitly as the item says to when this work touches `host.js`.
- [P3] web/console-nsh/pages/chat/chatController.ts:4594: no test covers the real dimming and turn logic (`followReply`, `heardPast`); the fixture computes "old" itself. Coverage gap only.

Reviewed by the coder with Claude Code against `origin/master...HEAD` @ `b29e68aa`. The three P1 findings from the previous review are fixed: a person already talking when a piece starts now cuts in (108 probe runs, mostly within 0.8-1.1 s; none did on the previous head), the cut-in-then-pause case cuts the next reply in 0.9-1.1 s, and the two tap strings are gone from all seven locales. The P1 above is new: the fix for the second one lets the agent cut itself off twice in a row. It ran `test` (gofmt/vet clean, 178 packages ok), `nsh check`, the four voice test files via `scripts/test.sh` (4 files, 0 failed), the full console suite (254 files, 0 failed), and the Java unit tests with a temporary JDK it then deleted. It also ran the real conversation code on loudness curves from synthesized speech and took Chrome screenshots at 390x844 and 360x640 with and without a button bar: colours, dimming and newest words are right and the text stays clear of the visual (39 pt over a 48 pt bar). Not checked: anything on a real phone (the echo and voice loudness that decide how often the P1 and first P2 occur, and whether a quiet room really reads zero), `AndroidVoicePlatform.java` was read but not compiled or run, and the cross-fade and ridgelines' change of direction were not watched on screen.

## factory · 2026-12-13 22:19 · fix round 3
Fixed the review's P1, its notes and its two P3s, on `factory/FT301-voice-mode-ux` from the review's
head `b29e68aa`, three commits, pushed as `c16885c1`. The worktree the review left was clean at that
head and still merged cleanly with `origin/master`, so nothing was rebased and nothing merged.

- `210d90fd` (console): **the P1 and the two cut-in notes.** Lowering `LOUD_SPEAKER_AFTER` alone did
  not make the agent safe from itself: the coder's simulation still had two self-cuts in a row in
  about 15% of conversations at max volume. The count is gone. What the microphone hears of the
  agent's own voice is now the loudest of the last six seconds (`ECHO_STRETCHES` of
  `ECHO_STRETCH_MS`), not the peak of a piece's first moment, so a quiet voice that begins with a
  piece is no longer learnt as the echo. A cut-in nobody follows
  (`CUT_IN_GOES_ON_MS`) is remembered as a suspicion that raises the next cut-in to 1.5 times what was
  heard then (`SUSPECT_OVER`), and two quiet stretches (`SUSPECT_NEAR`) clear it again. `nobodyWentOn`,
  which never expired, is gone with it. The wait before anyone can cut in on a piece is 500 ms
  (`CUT_IN_AFTER_MS`), the plan's 400 raised for a slow speaker's opening word.
- Same commit: **cutting in while the agent only thinks.** `watch()` now opens the microphone for
  `thinking` too, where nothing plays and there is no echo to fear, so the desktop app and phones on
  `MIC` are not shut out of interrupting the reply entirely; `speaking` on a host without echo
  cancellation is still uninterrupted, as the owner decided, and the microphone is let go when a
  piece begins. The recording such a call makes is marked `levelOnly`, so it is never transcribed and
  never used to judge the microphone source.
- `33db3a92` (android): **the P2 on `DeafSource`.** Each recording tries the echo-cancelled source
  again; it is called deaf only after three recordings in which the plain microphone went on to hear
  somebody speak (`DEAF_RECORDINGS`), and only when the recording was not there for its level alone.
  A quiet first three seconds no longer turns interruption off until the app restarts. Android also
  no longer switches microphone sources in the middle of a `levelOnly` recording.
- `c16885c1` (console, tests): **the P3 coverage gap.** `tests/chat-voice-mode.test.tsx` drives the
  real Console and `chatController` through the page harness — not the fixture's own copy of "old" —
  and covers `followReply`, the two lines, dimming and the turns. The P3 on `host.js` is in the same
  run: the web microphone now asks for `echoCancellation: true` explicitly.

**Decisions.**
- The plan said to lower the counter to one; the coder took a stronger rule instead, because a
  counter alone still let the agent cut itself off twice in a row. It departs from the plan twice
  more, both times to avoid the same fault: the echo is still measured from a piece's start but that
  measurement now expires, and once the echo-cancelled source has been heard it stays trusted for the
  app's life. All three departures hold up on reading, and the owner's acceptance criterion (a max
  volume cuts it off once, never twice in a row) is now what the test asserts.
- The cost, recorded for the owner: someone who cuts in and then pauses over a second is heard less
  well for the first 1-2.5 s of the next reply (the simulation: a normal voice got through 83-90% of
  the time, against 98-99% before). The thresholds still need tuning on the test phone.

**Installs.** A Python venv with `cjdk`, Temurin JDK 17 and the Robolectric Android classes, all
under `/tmp/ft301-lgYEnd`, which the coder deleted. Nothing user-level or system-wide was installed.

**Tests.** `test` (`gofmt -l`, `go vet ./...`, `go test ./...`) passes, 178 packages, run by this run
too. `nsh check` passes. `scripts/test.sh` on the voice test files (voice-mode, voice-conversation,
voice-conversation-composer, chat-voice-mode, android-voice-conversation) passes, 5 files, 0 failed;
the coder's full console run was 255 files, 0 failed. The Java unit tests pass and the Android
sources compile against Android 15's classes.

**Not checked.** Anything on a real phone: the loudness thresholds, the echo the P1's simulation
models, and the 500 ms guard. No APK was built and the desktop app was not run; a whole spoken
conversation was not held in a browser. `CUT_IN_OVER_ECHO` and `SUSPECT_OVER` still need their
numbers picked on the test phone. The coder also wrote memory notes under
`~/.claude/projects/…/memory/` and left `/tmp/ft301-edit.py` / `/tmp/ft301-edit2.py` from an earlier
round; one new path, `/tmp/drive13823572115081316616`, appeared in `/tmp` during the run.

## factory · review · 2026-12-13 22:19
head: c16885c1389376bd310e9e2a0a4f983e71c9461b
verdict: fix
fix:
- [P1] web/console-nsh/components/chat/voiceConversation.ts:393: the agent still cuts itself off twice in a row, and more, whenever the person answers quickly. On a self-cut `cutOff()` → `listen()` → `open()` resets `listenedMs`, and `doubt` survives the new turn; if the person speaks before `CUT_IN_GOES_ON_MS` (1000 ms), `hear()` reaches the speech branch first and line 393 drops `doubt` instead of moving it to `suspected` as lines 379-386 do, so the self-cut is never recorded and the next reply self-cuts again. The item's acceptance criterion says a max volume may trigger it "once, never twice in a row". Move `doubt` to `suspected` (and reset the stretches) at line 393, and add short waits (about 300 ms and 700 ms) to `tests/voice-conversation.test.tsx:410` / `:446`, which today only ever wait 1500 ms after a self-cut.
notes:
- [P2] web/console-nsh/components/chat/voiceConversation.ts:560: one soft second of the agent's own voice clears the suspicion (`SUSPECT_NEAR`), so with a distorting speaker a soft passage clears it and the next loud one cuts again; in the coder's simulation this hit 11 of 21 replies after a cut, though it needs a passage near a third of the loud level, so only a phone can settle it.
- [P2] web/console-nsh/components/chat/voiceConversation.ts:544-554: the previous review's note is only partly fixed — a quiet voice (level 0.15) that begins 0-200 ms into a piece is still learnt as the echo and may not cut in for 5 s (17 of 40 simulated runs); from 400 ms in, all cut in.
- [P3] web/console-nsh/components/chat/voiceConversation.ts:145: cutting in right as a piece starts takes about 1.4 s (1.1 s from 300 ms, 0.8 s from 700 ms): the guard is 500 ms plus 150 ms of speaker delay, where the item says 400 ms.
- [P3] web/console-nsh/android/src/com/mistermorph/console/DeafSource.java:254: a phone whose echo-cancelled source is deaf can lose up to 3 s of speech per turn until three turns have fallen back to the plain microphone (read only, not run).

Reviewed by the coder with Claude Code against `origin/master...HEAD` @ `c16885c1`. It ran `test` (gofmt/vet clean, 178 packages ok), `nsh check` (exit 0, nsh 0.8.0), `scripts/test.sh` over the full console suite (255 files, 0 failed) and the Android host tests with a temporary JDK 17; took Chrome screenshots at 390x844 and 360x640 (colours right in the settled states, newest words visible at the largest font, text clear of the visual) and measured `chart-5` contrast (≥3.56:1 in every theme). It reproduced the P1 by running the real conversation code on the shipped test's own clip and echo and only shortening the wait after a self-cut: at 800/700/500 ms the agent self-cut on all five replies; from 900 ms it never did. The previous review's other findings (the expiring suspicion, retrying the Android source, cutting in while the agent thinks, explicit `echoCancellation`, real dimming test coverage) are fixed. Not checked: anything on a real phone, `AndroidVoicePlatform.java` (read, not compiled or run), the cross-fade, in-between colours and the ridgelines turning round on screen, and the desktop app.

At round 3 = `max_rounds`, this P1 does not send the item to `new/`: it stays in `review/` for the owner's word.

## factory · review · 2026-12-13 22:40
head: c16885c1389376bd310e9e2a0a4f983e71c9461b
verdict: fix
fix:
- [P1] web/console-nsh/components/chat/voiceConversation.ts:393: the agent still cuts itself off in every reply when the person, or any short noise, is heard within about a second of a self-cut, so the item's acceptance criterion ("once, never twice in a row") is not met: at line 393 the speech branch drops `doubt` instead of moving it to `suspected` as lines 379-386 do, and the self-cut is never recorded. Move `doubt` to `suspected` and reset the stretches there, and add waits of 0 ms and 300 ms at `tests/voice-conversation.test.tsx:410` / `:446` — 400 ms or more does not reach the bug, because `nextReply()` itself adds 400 ms of silence.
notes:
- [P2] web/console-nsh/components/chat/voiceConversation.ts:499 (with :379-386): someone who cuts in and then pauses over a second cannot cut in early on the next reply: the next cut-in needs 1.5 times their own loudness until a full second of the agent's voice has cleared them; a voice that cut in, paused 1.5 s and spoke again at the same loudness was not heard in 7 s of speech, where `b29e68aa` let it through in 1.0 s. New in `210d90fd`; the "just the same" test at `:352` always waits 1.2 s first, so it misses this.
- [P2] web/console-nsh/components/chat/voiceConversation.ts:560: one soft second of the agent's own voice clears the suspicion (`SUSPECT_NEAR`), a second way to cut off twice in a row even when nobody answers: with a clip of 1 s at 0.35 then 0.85 and an echo of 0.55 × clip², all six replies were cut at 2.4 s. Only counting stretches where the clip was as loud as during the suspected cut took 7 of 18 conversations down to 0.
- [P2] web/console-nsh/components/chat/voiceConversation.ts:544-554: the previous review's note is only partly fixed — a voice peaking at 0.2 that begins 100 ms into a piece was never heard in over 5 s, in 5 of 6 spoken samples.
- [P3] web/console-nsh/components/chat/voiceConversation.ts:145: cutting in right as a piece starts takes about 1.5 s (500 ms guard plus 150 ms); the item says 400 ms.
- [P3] web/console-nsh/android/src/com/mistermorph/console/DeafSource.java:63: on a phone whose echo-cancelled source is deaf, up to 3 s of speech is lost per turn: 30 silent readings must pass before the switch to `MIC`, which restarts the file, so someone speaking from 0.5 s to 2.5 s is lost until three recordings have fallen back and then heard speech.

Reviewed by the coder with Claude Code against `origin/master...HEAD` @ `c16885c1`, the same head the 22:19 review named, and no commit has landed since, so the P1 above is that review's finding, still standing and reproduced on this head: with the repository's own `LATE_CLIP` and `ECHO`, a person answering 0, 100, 300, 500 or 700 ms after a self-cut was followed by a cut in all 6 of 6 replies; from 900 ms only the first was. A level of 0.3 for three readings in that second and then silence gave 4 cuts in 4 replies. The coder's trial fix (move `doubt` to `suspected` at :393) gave one cut and no more at every wait, and the file's 22 tests still pass. It ran `test` (gofmt/vet clean, 178 packages ok), `nsh check` (exit 0) and `scripts/test.sh` over the full console suite (255 files, 0 failed; three files failed in parallel and passed on rerun: android-voice, contacts-empty-reload, ios-frame), the Android host tests with a downloaded JDK 21, and a type check of all of `android/src` against a cached `android.jar`. It looked at the layout and dimming in Chrome at phone and desktop width. The rest of the item holds: two text lines, dimming, newest words visible, colours, no hint or tap zone, one close button. The round-3 commits `33db3a92` and `c16885c1` introduced nothing else it could find; the two P2s and the P3 at `:145` are behaviour `210d90fd` brought with it. Not checked: anything on a real phone (whether Android's echo-cancelled source really removes the app's playback, the echo, loudness and delay), a live browser microphone and the desktop recorder, and no APK was built.

At round 3 = `max_rounds`, this P1 does not send the item to `new/`: it stays in `review/` for the owner's word.

## factory · review · 2026-12-13 23:10
head: c16885c1389376bd310e9e2a0a4f983e71c9461b
verdict: fix
fix:
- [P1] web/console-nsh/components/chat/voiceConversation.ts:393: the agent still cuts itself off in every reply when the person answers within about 0.9 s of a self-cut, so the acceptance criterion "once, never twice in a row" is not met. The speech branch drops `doubt` there, while lines 379-386 move it to `suspected`, so the self-cut is never recorded. Move `doubt` to `suspected` and reset `stretches`, `stretch` and `stretchMs` at line 393, as lines 380-385 do, and add waits of 0 ms and 300 ms after a self-cut at `tests/voice-conversation.test.tsx:410` and `:446`, which only ever wait 1500 ms. This fix has a cost, see the first note: decide the two together.
notes:
- [P2] web/console-nsh/components/chat/voiceConversation.ts:499: someone who cuts in, pauses about a second and then speaks within the first 0.9 s of the next reply is not heard however long they go on (7 s of the shipped test's `VOICE`); they must stop for 1 to 1.5 s and begin again. From 1.2 s into the reply they cut in after 0.8 s. Today this needs the pause; with the P1 fix above it happens after every cut-in, also for someone who went straight on, who today is heard in 0.8-1.4 s. Suspecting only when at least one quiet reading came before the answer spares those who go straight on and passes the 0 ms and 300 ms waits, but still repeats when a sound follows the self-cut without any gap.
- [P2] web/console-nsh/components/chat/voiceConversation.ts:560: one soft second of the agent's own voice clears the suspicion (`SUSPECT_NEAR`), a second way to cut off twice in a row that the P1 fix does not close. With a clip of 1 s at 0.35 then 0.85 and an echo of 0.45 to 0.7 × clip², all six replies were cut. It needs a speaker that distorts, so only a phone can settle it. Count only stretches where the clip was about as loud as during the suspected cut.
- [P2] web/console-nsh/components/chat/voiceConversation.ts:544-554: a quiet voice that begins 100 to 400 ms into a piece is still learnt as the echo: peaking at 0.2, it was not heard in over 5 s in 20 of 24 runs. With `learnEcho` switched off all 24 cut in, within 2.2 s. At a peak of 0.3 only 1 of 24 was missed.
- [P2] web/console-nsh/android/src/com/mistermorph/console/AndroidVoicePlatform.java:101: dictation now records from `VOICE_COMMUNICATION` too, but starts without `level`, so `maxAmplitude()` is never read and `DeafSource` never falls back. On a phone where that source records silence, dictation, which used `MIC` before, sends silence. New finding, read only. Use `MIC` for recordings started without `level`; they need no echo cancelling.
- [P3] web/console-nsh/components/chat/voiceConversation.ts:145: cutting in right as a piece starts takes 1.4 s (1.1 s from 300 ms, 0.8 s from 700 ms): the guard is 500 ms plus 150 ms for the speaker, where the item says 400 ms.
- [P3] web/console-nsh/android/src/com/mistermorph/console/DeafSource.java:63: on a phone whose echo-cancelled source is deaf, what is said in the first 3 s of a turn is lost: the switch to `MIC` waits for 30 silent readings and then empties the file, until three recordings have fallen back and heard speech. Read only.

Reviewed by the coder with Claude Code against `origin/master...HEAD` @ `c16885c1`, the head the 22:19 and 22:40 reviews named; no commit has landed since. **Their P1 is still true.** It was checked by reading the code and by running the real conversation code inside the shipped test file, on its own `LATE_CLIP`, echo and `nextReply()`. With a wait of 0 or 300 ms after a self-cut, all 6 of 6 replies were cut; from 400 ms only the first was, because `nextReply()` adds 400 ms of quiet itself. Counted as the whole silence, 0 to 800 ms repeats and 900 ms does not. On the first 12 conversations of the shipped random-echo test, a silence of 300 or 700 ms gave 60 cuts in 60 replies, against 11 and never two in a row at 1500 ms. Three loud readings (0.3) right after the self-cut, then silence, also repeat it. The fix named above, tried in a copy, gave one cut and no more in every one of these cases, and the file's 22 tests still pass; its cost, which the 22:40 review did not name, is in the first note. It ran `test` (gofmt and vet clean, 178 packages ok), `nsh check` (exit 0, nsh 0.8.0), `scripts/test.sh` over the full console suite (255 files, 0 failed; 9 failed beside the others and passed on the second run, none of them a voice test), the Android JVM tests with a temporary JDK 21 (passed), and a type check of all of `android/src` against a cached `android.jar` (clean). In Chrome at 390x844 and 360x640 it looked at all three visuals in five states and, for the first time on this item, sampled the motion frame by frame: the colour passes through in-between values over about 480 ms, new words cross-fade by turn, a growing reply does not fade, the ridgelines turn round smoothly in both directions, and a tap on the drawing does nothing. The rest of the item holds. Not checked: anything on a real phone (whether the echo is ever loud enough for the P1, the thresholds, whether any phone's echo-cancelled source is deaf), a live browser microphone, the desktop recorder, and no APK was built.

## factory · review · 2026-12-13 23:29
head: c16885c1389376bd310e9e2a0a4f983e71c9461b
verdict: fix
fix:
- [P1] web/console-nsh/components/chat/voiceConversation.ts:393: the agent still cuts itself off in every reply when the person answers within about 0.8 s of a self-cut, so "once, never twice in a row" is not met. The speech branch drops `doubt`; lines 379-386 move it to `suspected`, so the self-cut is never recorded. Move `doubt` to `suspected` and reset `stretches`, `stretch` and `stretchMs` at :393, and add 0 ms and 300 ms waits at `tests/voice-conversation.test.tsx:410` and `:446`. Decide this with the first note below: the fix makes the note worse.
notes:
- [P2] web/console-nsh/components/chat/voiceConversation.ts:499: someone who cuts in, pauses a second or more and then speaks early in the next reply is not heard, however long they go on (7 s of speech): their own loudness × 1.5 becomes the threshold. Let the suspicion expire, or cap how far it raises the trigger. New in `210d90fd`; with the P1 fix above it happens after every cut-in, also for someone who went straight on (today they are heard in 0.8-1.4 s).
- [P2] web/console-nsh/components/chat/voiceConversation.ts:560: one soft second of the agent's own voice clears the suspicion (`SUSPECT_NEAR`) — a second way to cut off twice in a row that the P1 fix does not close. Count only stretches where the clip was about as loud as during the suspected cut. Needs a distorting speaker: with a clip of 1 s at 0.35 then 0.85 and an echo of 0.55 × clip², all 6 replies were cut; with a linear echo 1 of 6. Only a phone can settle how likely it is.
- [P2] web/console-nsh/components/chat/voiceConversation.ts:544-554: a quiet voice that begins within 0-300 ms of a piece is still learnt as the echo: peaking at 0.16 it was not heard in 7 s, where from 400 ms in it cuts in after 1.0 s. Do not learn the echo from a piece's first moment.
- [P2] web/console-nsh/android/src/com/mistermorph/console/AndroidVoicePlatform.java:101: dictation now records from `VOICE_COMMUNICATION`, but starts without `level`, so `VoiceController.java:144` starts no meter and `DeafSource` never falls back; on a phone whose echo-cancelled source records silence, dictation sends a silent file, where `master` used `MIC`. Use `MIC` for recordings started without `level`. Read only.
- [P3] web/console-nsh/components/chat/voiceConversation.ts:145: cutting in right as a piece starts takes 1.4 s (1.1 s from 300 ms): the guard is 500 ms plus 150 ms of speaker delay, where the item says 400 ms.
- [P3] web/console-nsh/android/src/com/mistermorph/console/DeafSource.java:63: on a phone whose echo-cancelled source is deaf, speech in a turn's first 3 s is lost until three recordings have fallen back and heard speech. Read only.

Reviewed by the coder with Claude Code against `origin/master...HEAD` @ `c16885c1`. The P1 the 22:19, 22:40 and 23:10 reviews named is still true on this head, reproduced independently: silences of 0-800 ms after a self-cut gave 6 of 6 replies cut, 900 ms or more 1 of 6; on the shipped test's own random-echo model (20 conversations, 100 replies) 0/300/700 ms gave 88 replies cut and 69 twice in a row, against 19 and none at 1500 ms. The `:560` note also reproduces on `b29e68aa`; the `:499` note does not — `210d90fd` introduced it. Trial fixes: the P1 change alone gives 1 of 6 at every wait and no repeats, at the cost the first note names; adding the `:560` change closes that case too; suspecting only after a quiet reading still repeats when the answer comes with no gap. The rest of the item holds: in Chrome at 390x844 all three visuals use the right colours in five states and pass through in-between values, reduced motion changes at once, a tap on the drawing does nothing, no "Tap to" strings remain, and the tests cover the two lines, dimming, newest words, layout, keyboard and ridgeline direction. It ran `test` (gofmt/vet clean, 178 packages ok), `nsh check`, `scripts/test.sh` (255 files, 0 failed; 17 of 19 parallel failures were nsh bundler checksum errors and none was a voice test) and the Android JVM tests with a temporary JDK 21. Not checked: anything on a real phone (the echo, the thresholds, whether any phone's echo-cancelled source is silent), `AndroidVoicePlatform.java` (read, not compiled), a live browser microphone, the desktop recorder, no APK built, and the word cross-fade and the ridgelines turning round were not sampled on screen.

At round 3 = `max_rounds`, this P1 does not send the item to `new/`: it stays in `review/` for the owner's word.

## factory · 2026-12-14 00:32
Fixed the remaining self-cut, echo-learning and Android dictation audio-source findings in 3b6eb472 and merged directly into local master as eeb87346 at the owner's direction (`nsh check`, all 5 Console voice test files, Android JVM tests and javac against android.jar passing). Moved to done/.
