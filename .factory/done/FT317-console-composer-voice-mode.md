---
source: console design review
branch: factory/FT317-console-composer-voice-mode
round: 1
---
# Console composer mode: Text | Voice — a device-level composer preference with a voice input bar

## lyric · 2026-12-18 07:15
Add a device-level preference, **Composer mode: Text | Voice**, to Settings › General. In Voice mode an **empty** composer shows a "Tap to speak" bar in place of its text field: a tap records, a second tap transcribes, and the words land in the draft for the person to check and send.

The full design is `docs/feat/feat_20261218_console_composer_voice_mode.md` on `master`. This card is enough to build from. Paths are under `web/console-nsh/` unless they start with `docs/`.

**Locked by the owner:**
- No auto-send. Transcribed words stay in the draft; sending is always manual.
- The mode is chosen in Settings only: no entry in the chat mode menu, none in Setup.
- This is not the full-screen voice conversation (`components/frame/VoiceMode.tsx`). That keeps its own composer button, and the mode never starts it.

**Out of scope:** the backend, `components/chat/voice.ts`, and any change to Text mode.

### 1. The preference

- New `lib/stores/composerModeStore.js`, modelled on `chatModeStore.js`: a `reactiveRecord` `composerModeState` with `{ mode: "text" | "voice" }`, `setMode`, `hydrateMode`, and `normalizeComposerMode`. Anything but `"voice"` reads as `"text"`.
- Stored in `localStore` under `mistermorph.composerMode`.
- Export it from `lib/stores/index.js`, and hydrate it in `App.tsx` beside `chatModeState.hydrateMode()`.

### 2. Settings › General

- New `components/settings/ComposerModeSetting.tsx`, mirroring `ChatModeSetting.tsx`: a quiet row (title, current mode, its line, its drawing, a caret) that opens a `Modal` with two radio cards. A choice applies at once. Put it directly under `<ChatModeSetting />` in `GeneralSection.tsx`.
- Extract the card (`ModeCardBody`, `cardClass`, `halo`, now private in `components/chat/ChatModeMenu.tsx`) into `components/shared/ModeCard.tsx`, and use it in both. Chat mode must look and behave exactly as before.
- Both cards always show, whatever the device can do.
- Add the title's key to `general` in `lib/core/settings-search.js`.

### 3. The speak bar

New `components/chat/ComposerSpeakBar.tsx`, presentation only. `ChatComposer` gets `voiceFirst?: boolean` (already gated, section 5) and the labels it needs, and does not read the store.

The bar shows when `voiceFirst` is true, the draft is empty, nothing is being composed, `typing` is false, and no sent message is being edited. Otherwise the field shows. A draft is never hidden by the bar.

| State | Bar | What ends it |
|---|---|---|
| Idle | Mic glyph, "Tap to speak" | Tap: record |
| Recording | Pulsing dot, elapsed time, "Stop and transcribe", a cross | Tap: transcribe. Cross: discard. Existing five-minute limit: transcribe |
| Transcribing | Busy, takes no tap | Words arrive: the field shows with the draft |

- It drives the existing `onVoice` and `onVoiceCancel`. Nothing heard, a discard or an error leaves the bar idle; errors use the existing notices.
- While the bar shows, a keyboard button takes the mic's place. With a draft the mic is back and adds more words.
- The add menu, model picker, file pills, and the last button (conversation or Send, by `talkAvailable` as today) are unchanged.
- **One line in every state** (54pt frame, 38pt controls). Today `inUse` includes `voiceActive()`, which makes two rows: while the bar shows it must not expand the composer. The strip above the field does not show with the bar, which has the time and discard itself.
- When live preview is on, its words replace "Stop and transcribe" on the one line. Its on/off button stays in the field's strip.
- Narrow screens: hide the model picker while the bar shows, and shorten "Stop and transcribe" to "Stop". The accessible name stays in full.
- While a voice conversation runs, the bar takes no press.
- Accessibility: one button, the same element through every state, so it keeps the focus; `selected` while recording and busy while transcribing, as the mic is. No pulse under reduced motion.

### 4. The mic and the focus

**The mic opens only on an explicit tap.** Never on choosing the mode, opening a topic or focusing. The bar ignores presses for 500 ms after it appears or is focused automatically.

**Focus is the main risk.** The controller focuses the composer after every send, on opening a topic and after a cancelled edit. That must not bring the text field back:

- `ComposerHandle.focus()` lands on the surface that shows, decided inside its existing timeout. With the bar showing, the bar is focused.
- `focus({ typing: true })` is new and opens the field. Only the keyboard button and the `chat.focusComposer` shortcut (`ChatPage.tsx`) ask for it.
- Automatic focus never sets `typing`. Besides the line above, only a press on the field or input in it does; `onFocus` alone does not.
- `typing` is local and never stored. It ends on a send, on a change of topic or agent, and when the empty field is no longer in use (the existing `COLLAPSE_DELAY_MS`).
- `ComposerHandle.focused()` still means the text field: `mobileBack` uses it to lower the keyboard.
- At startup the field shows until the agent has answered about transcription. An untouched field then gives way to the bar, even with the automatic focus, which moves to the bar. One the person pressed or typed in stays.
- On touch screens in Voice mode, transcribed words go into the draft without focusing the field (`insertText` focuses it today), and a new topic skips `focusComposerOnEntry`. On desktop the field takes the focus when the words arrive, so Enter sends.
- Keep the `Input` mounted under the bar, out of reach of touch, Tab and screen readers.

### 5. The capability gate

In `pages/chat/chatController.ts`, `voiceFirst` is true when the preference is `"voice"`, `voice.available()` is true and `voice.unsupported()` is empty. It does not depend on `talk.available()`, so iOS qualifies through its recognizer.

Otherwise the composer is today's text composer. **Never write the stored preference on a fallback**: the bar returns when the agent and device allow it. A route lost during a recording does not interrupt it.

### 6. Strings

Add to all seven languages in `lib/i18n/index.js` (en, zh, zh-tw, ja, es, ko, fr). Reuse `chat_composer_voice_stop`, `chat_composer_voice_transcribing` and `chat_composer_voice_discard`.

| For | English | 简体中文 |
|---|---|---|
| Setting title | Composer mode | 输入框模式 |
| Text card | Text: "Type your message." | 文字：“打字输入消息。” |
| Voice card | Voice: "Speak first, then check the words and send. Needs a transcription model." | 语音：“先说话，确认文字后再发送。需要配置转写模型。” |
| Bar, idle | Tap to speak | 点击说话 |
| Bar, recording, narrow | Stop | 停止 |
| Keyboard button | Type instead | 改用键盘 |

### 7. Files

- New: `lib/stores/composerModeStore.js`, `components/chat/ComposerSpeakBar.tsx`, `components/settings/ComposerModeSetting.tsx`, `components/shared/ModeCard.tsx`.
- Changed: `components/chat/ChatComposer.tsx`, `pages/chat/chatController.ts`, `pages/chat/ChatPage.tsx`, `pages/settings/sections/GeneralSection.tsx`, `lib/core/settings-search.js`, `lib/i18n/index.js`.
- Wiring: `App.tsx`, `lib/stores/index.js`, `components/chat/ChatModeMenu.tsx`.

### 8. Verify while building

1. The hidden field lets go of the focus on web, Android, iOS and desktop, and takes no Tab stop. Do this first: section 4 depends on it.
2. On mobile web the keyboard button raises the keyboard. A browser may allow that only for a focus made during the tap, so it may have to focus directly, not after a timeout.
3. The iOS refusal message: the existing one says to allow access "in the browser". Check which error code a refusal gives in the app.
4. Desktop records on Linux only (`pw-record`, `parecord`, `arecord`). Without one it falls back to text.
5. Arriving words are announced where the focus does not move. `accessibilityLiveRegion` is Android's; an iOS equivalent is unconfirmed.

Say in the build notes which of these could not be checked on a real device.

### 9. Tests

- The store: default, unknown value, hydration, the saved key.
- The composer, with a fixture like `tests/fixtures/talk-composer-app.tsx`: when each surface shows, every bar state, one row while recording, the 500 ms guard, the keyboard button, `focus()` against `focus({ typing: true })`.
- The chat page, with `openConsole` and `kv: { "mistermorph.composerMode": "voice" }`: a transcript fills the draft and posts no task; the bar is back and focused after a send on desktop; a late route answer replaces an untouched field but not one typed in; no route and each `unsupported` reason give the text field and leave the stored value alone; a change of topic discards the recording; on a phone the words do not focus the field.
- `tests/settings-page-sections.test.tsx`: the row, the popup, the saved choice, the search.
- The existing composer, voice, conversation and chat mode tests pass unchanged.
- Run `nsh check` in `web/console-nsh`, then `web/console-nsh/scripts/test.sh`.

### 10. Open with the owner

Build the defaults above unless a later section here says otherwise: the time and discard inside the bar (with the live preview in its label), the narrow-screen changes, and the three wiring files.

## factory · plan · 2026-12-18 09:26

**Behaviour:** Persist a device-local Text/Voice choice. When the voice capability is available and the empty composer is not being edited or typed in, show a single-line speak bar; recording, cancellation, transcription and manual sending retain existing voice semantics. Fall back to text without changing the saved preference. Preserve drafts, automatic focus and topic transitions.

**Design:** The preference store owns persistent mode; the controller gates capability; the composer owns transient typing and focus, and the speak bar only presents voice state. Keep the input mounted but inaccessible while hidden; never start recording without an explicit guarded press.

**Scope:** Settings, shared mode card, composer/controller wiring, translations and tests; backend, voice implementation and full-screen voice conversation remain outside scope.

**Decisions:** Use the owner-specified time/discard/preview bar, narrow-screen layout and wiring defaults. Touch transcription does not focus the field; desktop does.

**Checking:** Store, composer, chat integration and settings tests; configured Go checks, nsh check and full Console suite. Real-device focus, keyboard, refusal, recorder and accessibility checks require devices.

## factory · 2026-12-18 09:26

Built and pushed `factory/FT317-console-composer-voice-mode` at `d1d01c10`. Implemented local preference, Settings, capability-gated speak bar, focus lifecycle, translations and tests. Recovered and committed unfinished work from a stopped build. No unpinned installs.

Configured Go checks and `nsh check` pass. Full Console suite with pinned nsh 0.8.0: 247/248 files pass; `tests/chat-solo-mode.test.tsx:191: expected [] to equal ["false"]` and a second assertion at line 202 also fail on the base commit `22d6a452`.

UI was checked in headless tests and Linux Chrome, not on real Android/iOS or desktop apps. Physical keyboard opening, iOS microphone refusal, desktop recorder detection, screen-reader announcements and native hidden-input focus remain unchecked.

## factory · review · 2026-12-18 09:36
head: d1d01c103fab764b4348fcd5bb4147c786cb3a6e
verdict: pass
notes:
- [P3] web/console-nsh/lib/stores/composerModeStore.js:9: normalization accepts uppercase and whitespace-padded voice values, whereas the request specifies only the exact value "voice" enables voice mode.
- Go checks and nsh check passed. Console suite: 247/248 files passed; chat-solo-mode.test.tsx failures reproduce on base. An artifact-preview failure passed on retry. Real-device focus, keyboard, microphone refusal, recorder detection and screen-reader behavior were not checked.


## factory · 2026-12-18 10:06
Merged into `master` at `11fde644b936a4b12414b44a654f878d041ac7cc`. Tagged `v0.3.199`. No linked issues or PRs. Branch retained (clean not configured).
