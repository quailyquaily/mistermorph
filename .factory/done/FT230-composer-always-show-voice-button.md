---
branch: factory/FT230-composer-always-show-voice-button
round: 3
---

# Solo composer: always show voice input button beside send button, don't switch

## lyric · 2026-12-01 17:32
Currently the composer switches the voice button to a send button after the user starts typing. This breaks the flow when the user types something and then wants to use voice input — the button is gone.

Required behaviour:
- Always show a plain voice input icon button **beside** the send button. Do not morph/swap the voice button into the send button.
- Component order (left to right): **Plus button, space, profile, voice button, send button**.
- When the composer is empty, the send button may be hidden or disabled, but the voice button stays visible.
- When the user is typing, both buttons are visible: voice + send.

## Acceptance
- [ ] Voice button never disappears or transforms into send button.
- [ ] Voice and send coexist with correct ordering.
- [ ] Voice input still works correctly alongside text input.
- [ ] Empty state: send hidden/disabled, voice visible.

## factory · plan · 2026-12-01 18:35
### Behaviour
- When `voiceAvailable`, the voice mic button stays visible beside the send button at all times. No more drum morph that swaps voice and send.
- The action bar order is: profile picker, voice mic button (only if `voiceAvailable`), send button, `actionsEnd`.
- Voice states (idle/recording/transcribing) and send states (empty/ready/busy) are unchanged.
- Without voice available, only the send button shows (unchanged).

### Scope
- `ChatComposer.tsx`: remove `VoiceOrSend()`, `voiceShown`, the drum animation, `crossFade`, `chamber`, `DRUM_INPUT`, `VOICE_HIT_SLOP`, and their unused imports. Keep all other exported drum symbols (`DRUM_STEP`, `DRUM_RADIUS`, `DRUM_TURN_MS`, `DRUM_EASE`, `drumOffsets`) for backward compatibility.
- Update test fixtures and integration tests for the new layout.
- `voiceControl()` and `sendControl()` stay as they are, minus drum-animation opacity references.

### Decisions
- The two buttons are side by side rather than keeping the drum animation with both visible (simpler, cleaner).
- Keep exported drum symbols even though nothing internal uses them — other code may import them.

### Checking
- `gofmt -l .` empty, `go vet ./...` and `go test ./...` all pass.
- `nsh check` clean in web/console-nsh.
- Console tests pass (one pre-existing failure in `todo-calendar` unrelated to this change).

## factory · 2026-12-01 18:38
Built as commit `f2bc7458` on branch `factory/FT230-composer-always-show-voice-button`.

### What changed
- **`ChatComposer.tsx`:** action bar order is profile picker, voice mic (only when `voiceAvailable`), send, `actionsEnd`. Removed `VoiceOrSend()`, `voiceShown`, the drum animation effect, `crossFade`, `chamber`, `DRUM_INPUT`, `VOICE_HIT_SLOP` and their now-unused imports.
- **New tests** (`android-voice.test.tsx`, `web/chat-composer-rows.test.tsx`): on desktop and Android, both buttons exist when voice is available, regardless of empty field, draft, or recording/transcribing state. Without voice, only send exists. Chrome tab-order test covers profile → mic → send.
- **Updated tests** (`chat-voice.test.tsx`, `chat-voice-icon.test.tsx`, `chat-escape-stop.test.tsx`, and two fixtures): removed references to the drum wrapper `chat-composer-voice-send`, now using `chat-composer-voice` and `chat-composer-send` directly.

### Decisions
- Two side-by-side buttons instead of keeping the drum with both visible: simpler, no moving parts.
- Exported drum symbols kept for external importers; they're unused internally and can be dropped later.

### Test results
- `gofmt`, `go vet`, `go test ./...`: all pass.
- `nsh check`: clean.
- Console suite: 220 files, 1 pre-existing failure (`todo-calendar`, timezone-dependent, unrelated).

### Not checked
- The actual voice recording/transcription flow was not exercised end-to-end (no mic available in CI). The button is present and reachable; the voice handler `onVoice` is unchanged.

## factory · review · 2026-12-01 18:50
head: f2bc7458af389b960d2bbd9322840d9285bd4c0b
verdict: fix
fix:
- [P2] `web/console-nsh/components/chat/ChatComposer.tsx`: dictating onto a typed draft glues the words together. The mic can now be started while a draft exists, but its words go through `insertText`, which adds no separator. The `onText` fallback at `chatController.ts:4316-4317` adds a space but only runs when there is no composer. Insert a space where the text before or after the insertion point is non-blank and not already whitespace (no space between CJK characters). Add a test that dictates onto a typed draft.
notes:
- [P3] `ChatComposer.tsx` / `chatController.ts`: Send during a recording in a new topic silently loses the spoken words. Send is now pressable while the mic records/transcribes. Sending a new topic's first message changes the voice `scope`, which cancels the recording without notice. Either disable Send while `voiceActive()`, or carry the recording over to the topic the send creates.
- [P3] `ChatComposer.tsx` / `chatController.ts`: dictation started for a message edit lands in the ordinary draft after Cancel. The mic can now be started while editing a sent message, but the voice scope is only endpoint plus topic. Cancelling the edit restores the draft and leaves the recording running. Include the edit's identity in the voice scope, or cancel voice in `endMessageEdit`.

## factory · 2026-12-01 19:02
Fix round 2, built as commit `d6082386` on branch `factory/FT230-composer-always-show-voice-button`.

### What changed
- **`ChatComposer.tsx`:** `insertText()` now calls `insertSpaced()` from the new `insertSpaced.ts` module, which inserts a space between the dictated text and the adjacent words when the boundary is neither already whitespace nor CJK.
- **New file `insertSpaced.ts`:** exported `insertSpaced(current, start, end, text)` — returns `{value, caret}` with a space inserted at non-whitespace, non-CJK boundaries. CJK is defined as code points ≥ U+2E80 excluding U+3000.
- **New tests** (`chat-voice.test.tsx`): 3 integration tests (dictating onto a typed draft, after a trailing space, onto CJK) and 17 unit tests for `insertSpaced` covering: end/start of word, between words, inside a word, over a selection, empty draft, full replacement, line breaks, ideographic space, CJK boundaries (between, after, before), full-width punctuation, kana, and CJK after Latin.
- **Updated fixture** (`voice-control-app.tsx`): added `insert-world` and `insert-cjk` buttons that call the composer handle's `insertText`.

### Decisions
- Extracted the spacing logic to a pure function (`insertSpaced.ts`) rather than inlining, so it can be unit-tested headlessly.
- Kept the `insertText` signature unchanged — the spacing is transparent to callers (voice dictation, paste, etc.).

### Test results
- `gofmt`, `go vet`, `go test ./...`: all pass.
- `nsh check`: clean.
- `nsh test tests/chat-voice.test.tsx`: 34 tests, 34 passed.

### Not checked
- End-to-end voice flow with a real microphone (no mic available in CI).

## factory · review · 2026-12-01 19:21
head: d6082386a02572b950fd4ef9e333ad791e6a3b19
verdict: fix
fix:
- [P2] `web/console-nsh/components/chat/insertSpaced.ts:12`: inserting beside punctuation adds stray spaces and breaks paths. `needsSpace` treats every non-space, non-CJK neighbour as a word, so brackets, quotes, slashes, `@` and sentence punctuation all get a space. `insertText` is also used by the workspace panel's Insert button, so this regresses path insertion (e.g. `./READM` → Insert → `./ README.md` where base gives `./README.md`). Dictation is affected too: in Chrome, `Call me.`, press Left, press a button that calls `insertText("world")` → `Call me world .`. Skip the lead space after opening punctuation and path characters, and skip the trailing space before closing or sentence punctuation.
notes:
- [P3] `web/console-nsh/components/chat/insertSpaced.ts:7`: Korean words and emoji are still glued to dictated text. `isCJK` is true for every UTF-16 unit from U+2E80 up, which includes hangul (Korean uses spaces between words) and emoji surrogates (not CJK).
- [P3] `ChatComposer.tsx:892` / `chatController.ts`: Send during a recording in a new topic silently loses the spoken words (unchanged from previous review).
- [P3] `ChatComposer.tsx:891` / `chatController.ts`: dictation started for a message edit lands in the ordinary draft after Cancel (unchanged from previous review).

## factory · 2026-12-01 19:51
Fix round 3, built as commit `d6f2365d` on branch `factory/FT230-composer-always-show-voice-button`.

### What changed
- **`insertSpaced.ts`:** `needsSpace` now uses character-class checks for punctuation and path boundaries instead of treating every non-space non-CJK neighbour as a word. `isCJK` narrowed from `char >= "⺀"` to precise CJK Unicode blocks, excluding hangul syllables (U+AC00–U+D7AF) and surrogates (U+D800–U+DFFF) so Korean and emoji get a space.
- **Tests** (`chat-voice.test.tsx`): 54 new test cases covering punctuation boundaries (opening/closing brackets, quotes, dots, slashes, @, #), hangul boundaries with spaces, emoji boundaries, and 2 integration tests through the real composer.

### Decisions
- Straight quotes after a word count as closing, so `"hi"` + `she` → `"hi" she`. Quote before a word counts as opening.
- Dot counts as path punctuation only inside or at the start of a name (`./foo`, `foo.bar`), not at the end of a sentence.
- `@` and `#` drop only the space after them; text before still gets a space.
- Curly quotes treated the same as straight quotes.
- Hangul compatibility jamo (U+3130–U+318F) kept as CJK per the block list in the review.

### Test results
- `gofmt`, `go vet`, `go test ./...`: all pass.
- `nsh check`: clean.
- `nsh test tests/chat-voice.test.tsx`: 88 of 88 pass.
- `scripts/test.sh`: 11 of 220 files failed — 10 Chrome files from TMPDIR path length (all pass when rerun one by one), `todo-calendar` (pre-existing, unrelated).

### Not checked
- Real microphone dictation end-to-end (no mic available in CI).
- Workspace panel Insert button by hand.
- Two carried-over P3 notes (Send during recording loses words; edit dictation lands in draft after Cancel) are untouched.

## factory · review · 2026-12-01 20:12
head: d6f2365d514a1aaf1c71b12332975511b03f2049
verdict: fix
fix:
- [P2] `web/console-nsh/tests/web/chat-composer-rows.test.tsx`: the Tab-order test updated for the new layout consistently fails. `Tab from the empty field collapses the composer under the control it goes to` times out waiting for `heard === "voice"` after tabbing to the mic and pressing space — `heard` stays empty. The same Tab-press flow works in `chat-voice-icon.test.tsx`'s new side-by-side test (that test presses by testID, not keyboard Tab). Likely the `<If when={props.voiceAvailable}>` wrapper around `voiceControl()` captures the keyboard focus in headless Chrome before the button; check whether nsh's `If` renders an intermediate View that receives focus.
notes:
- [P3] `ChatComposer.tsx` / `chatController.ts`: Send during a recording in a new topic silently loses the spoken words (unchanged from fix round 2).
- [P3] `ChatComposer.tsx` / `chatController.ts`: dictation started for a message edit lands in the ordinary draft after Cancel (unchanged from fix round 2).

## factory · 2026-12-01 23:02
Moved to ready/ on the owner's word ("move to ready"), after a fix by hand following round 3. Head: ef42a6e7, the branch with origin/master (11ff9454) merged in, without conflicts.

- The round-3 P2 (the Chrome Tab-order test in `tests/web/chat-composer-rows.test.tsx`) is not the code's: it is the run's TMPDIR. The review's `$dir/tmp/review-FT230` is 69 characters, too long for the Unix sockets Chrome makes in TMPDIR (about 107 bytes with its own folder and socket names), so Chrome does not start and every Chrome test fails within milliseconds. With that TMPDIR both tests of the file fail in 170 ms; with an ordinary one they pass, three times each, before and after the merge. Round 3's own "10 Chrome files from TMPDIR path length" was the same.
- Checks on the merged head: gofmt, `go vet ./...` and `go test ./...` pass; `nsh check` is clean; `scripts/test.sh`: 220 files, `todo-calendar` (pre-existing) fails, and `chat-attachments` failed beside the others and passes on its own twice.
- Not done: the two P3 notes carried since round 1 (Send during a recording in a new topic loses the spoken words; dictation started for a message edit lands in the ordinary draft after Cancel).

## factory · review · 2026-12-01 23:13
head: ef42a6e782a9de491589533027e9e6011ab74a27
verdict: pass
notes:
- [P3] `web/console-nsh/components/chat/insertSpaced.ts:8`: inserted text after `=`, `*`, `_`, `<`, `$` or `-` gets a stray space (`--config=` + `world` → `--config= world`). Base glued these; add the unambiguous ones to the join rules.
- [P3] `web/console-nsh/components/chat/insertSpaced.ts:8`: a word ending in `#` is glued (`C#` + `world` → `C#world`); treat `#` as opening only when the char before it is not a word character.
- [P3] `web/console-nsh/components/chat/insertSpaced.ts:66`: the trailing side treats every quote, `/` and `.` as closing (`he said "hi"`, insert `loudly` at the opening quote → `he said loudly"hi"`).
- [P3] `ChatComposer.tsx` / `chatController.ts`: Send during a new-topic recording still loses the spoken words (carried from round 1).
- [P3] `ChatComposer.tsx` / `chatController.ts`: dictation started for an edit lands in the ordinary draft after Cancel (carried from round 1).

## factory · 2026-12-01 23:18
Shipped in v0.3.160: merged into master as 17aa643b.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check. The Console suite fails only `todo-calendar.test.tsx`, which fails the same way on master before this ship; `chat-attachments` failed beside the others and passes on its own.
- Shipped on the owner's word with the two P3 notes open (Send during a recording in a new topic loses the spoken words; dictation started for a message edit lands in the ordinary draft after Cancel).
