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
     1. Prefer an echo-cancelled source when the host has one: on Android use `VOICE_RECOGNITION` (or `VOICE_COMMUNICATION`), falling back to `MIC` when `setAudioSource` throws. Check that `maxAmplitude()` still works on the chosen source; if it returns 0, keep `MIC` and rely on the gate only.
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
