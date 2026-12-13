---
branch: factory/FT300-composer-send-morphs-to-talk
round: 2
---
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

## factory · 2026-12-13 13:35
built: one circle in the composer's last slot. With a draft or an attached file it is Send (paper plane); with neither it is the voice conversation's entry (waveform), and the plane's strokes morph into the waveform's bars in place (reduced motion: swap at once). The separate talk button is gone; the mic stays beside it as dictation.
decisions: (1) `talkControl` dropped, its press moved onto the send slot's empty state — one way into talk; (2) the mic kept while `voiceAvailable && !talkOn()`, since dictation is not the same as a conversation; (3) a draft may still be sent while the mic records, as before and as an existing test requires; (4) with no voice conversation offered, Send keeps its plain icon and nothing morphs; (5) no guard against a double-click's second press starting a conversation once a send is accepted quickly.
commit: 528649a3
installs: none.
test: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (all packages). `nsh check` in web/console-nsh passes. Console tests `tests/chat-composer.test.tsx` and `tests/voice-conversation-composer.test.tsx` pass.
not checked: how the morph draws in the real Android, iOS and desktop apps; a live voice conversation with a real microphone. The UI changed and was looked at only in a headless Chrome at 900 and 390 wide (the button's position did not move), not on a device.

## factory · review · 2026-12-13 14:25
head: 528649a33b9354b0c74a4808ac536406993bdc95
verdict: fix
fix:
- [P1] web/console-nsh/components/chat/ChatComposer.tsx:927: a second press of the same slot that just sent starts a live voice conversation. A double-click or double-tap on Send sends the draft, the POST answers in 10–150 ms, the draft clears and `sending` ends, and the second press (120–300 ms later) lands on the now-empty slot, which opens the full-window voice mode that then transcribes and sends what it hears. On base the same presses do nothing the second time. Ignore a talk press for about 500 ms after a press that sent, and add a double-press test to `tests/chat-composer.test.tsx`.
notes:
- [P2] web/console-nsh/components/chat/ChatComposer.tsx:956: no test checks which glyph the composer draws. The tests read a name `sendIconID()` works out separately from the `wave`/`tone` passed to the drawing, so flipping the glyph (`wave={!talks()}`) still passes all 49 composer/voice tests. Build the testID inside `SendTalkGlyph` from its own `wave`, or assert the drawn shape.
- [P3] web/console-nsh/components/chat/ChatComposer.tsx:350: when the draft changes back mid-morph the glyph's colour jumps in one frame, while the comment at :324 says it returns from where it is.
checked:
- repository test command: gofmt clean, `go vet` exit 0, `go test ./...` 178 packages ok (umask 022). `nsh check` exit 0; `web/console-nsh/scripts/test.sh` 254 files, 0 failed.
- morph in Chrome at 900 and 390 wide, frame by frame: strokes deform in place over ~260 ms, button stays 38×38 at the same position; reduced motion has no in-between shapes.
- one way into talk only; the mic stays beside it; Enter never starts a conversation; a file, a send in progress or a recording keeps the slot as Send.
- not verified: the morph in the real Android, iOS and desktop apps, the dark theme, or a conversation with a real microphone.

## factory · 2026-12-13 14:45
fix round 2: fixed the P1 from the last review. A press that sent records its time; a talk press within 500 ms of it is ignored, so a double press on Send sends once and starts no conversation. Window counts from the sending press and ignored presses do not extend it; pressing Enter does not open it. The window is shared by all composers, so a new topic's first message does not reopen the landing's slot to talk.
also fixed: (P2) `SendTalkGlyph` builds its testID from its own `wave`, so the glyph drawn and the name agree (flipping `wave` now fails four tests); (P3) the glyph's colour turns back from where it is instead of jumping a frame.
decisions: no disabled look while the window holds; the double press is only tested headless.
commit: 5c57868a, 92b46ea1
base: branch is on top of `origin/master` (45bdef3e); no merge needed.
installs: none.
test: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (178 packages). `nsh check` passes. `web/console-nsh/scripts/test.sh` 254 files, 0 failed (two files failed once with an nsh bundling error, passed on the script's own rerun).
not checked: a real double-click or double-tap in a browser or on a phone; a backend that answers slower than 500 ms — a press just after the window closes would still start a conversation.

## factory · review · 2026-12-13 15:17
head: 92b46ea16543b6831041ca9d41ddd2422271cd49
verdict: pass
notes:
- [P3] web/console-nsh/components/chat/ChatComposer.tsx:319 (also :384, :370): the new tests miss wrong glyph colours and an inverted drawing. The glyph's testID names `wave` and `look` but not `tone`, and the shape test reads the animation value, not what is drawn. Each of these alone still passes both changed test files: passing `tone="muted-foreground"` always (a ready Send loses its light glyph on the filled circle); swapping `outputRange: [plane, bar]` to `[bar, plane]` (Send draws the waveform, talk the plane); removing the colour turn-back, which undoes this round's own P3 fix. Add the tone to the testID, as the mic already does, and check the stroke points at shape 0 and 1. Today's result is correct in Chrome.
checked:
- repo test command: gofmt clean, `go vet` exit 0, `go test ./...` 178 packages ok (umask 022). `nsh check` exit 0; `web/console-nsh/scripts/test.sh` on tests/chat-composer.test.tsx and tests/voice-conversation-composer.test.tsx: 2 files, 0 failed, 27 s. Outside the required run: 75 further chat/voice/composer/gallery files, 0 failed in the end (16 needed the script's own rerun; the three logs opened failed with `bundle failed: checksum error`), and 6 `node --test` source checks exit 0.
- the P1 of the last review (a double press on Send starting a live voice conversation) is fixed: in Chrome with both voice routes on, second presses up to about 450 ms after Send start nothing, by mouse or by touch, with the POST taking 10–400 ms; Enter or Space pressed twice, or held, on the focused button starts nothing either; a new topic's composer has moved by the second press; no path around the guard was found.
- the P2 fixed for `wave`: flipping it at the composer now fails the tests. The colour and the drawing direction stay untested (the P3 above).
- the P3 of the last review fixed: frame by frame the colour turns back with no jump in the light and midnight themes; reduced motion swaps the glyph at once.
- over-blocking is as asked for: a deliberate talk press 200 ms after Send is dropped while the button looks enabled, and a press at about 520 ms works.
- the plan's other points hold: one slot that keeps its place, one way into talk, no sending from the talk state, Enter unchanged.
- reactor: the branch was merged with `origin/master` (`bd18d72e`) before the review, without conflicts; the review ran on the merge `9228918f`, whose tree is the branch's own.
not checked: the morph on real Android, iOS and desktop windows, and the rest of the console suite. The branch's head on origin stays `92b46ea1`; the merge the review ran on is local to the review worktree.

## factory · 2026-12-13 16:02
Shipped. Merged as 80daa60a "Merge FT300: Composer: empty input turns the send button into the talk entry" into master; tag v0.3.186; pushed atomically. Clean merge. No linked issue or PR; nothing to close. Branch factory/FT300-composer-send-morphs-to-talk kept.
