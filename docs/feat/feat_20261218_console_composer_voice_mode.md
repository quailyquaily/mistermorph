---
date: 2026-12-18
title: "Console composer mode: Text | Voice"
status: implemented (headless and Chrome checked; no phone, tablet, iOS, macOS, Windows or desktop app run)
---

# Console composer mode: Text | Voice

## Summary

Composer mode is a device-level preference, **Text** (the default) or **Voice**, in Settings › General,
next to Chat mode. Its UI is the Chat mode setting's: one quiet row that opens a popup with two cards.

In Voice mode an **empty** composer shows a **Tap to speak** bar in place of the text field. A tap
records, a second tap transcribes, and the words land in the draft. Nothing is sent automatically: the
person checks or edits the draft and presses Send. A composer with a draft is the same in both modes.

Paths below are under `web/console-nsh/` unless they start with `docs/`.

## Locked decisions

These are the owner's, and are not open in the build:

1. **No auto-send.** After transcription the words stay in the draft. Sending is always manual.
2. **Settings is the only place to choose the mode.** There is no entry in the chat mode menu, and none
   in Setup.
3. **This is not the full-screen voice conversation.** That conversation
   (`components/frame/VoiceMode.tsx`, `docs/console/voice-conversation.md`) stays a separate feature
   with its own button on the composer. The mode never starts it.

Not goals: any change to how Text mode behaves, to the backend, or to `components/chat/voice.ts`.

## The preference

| | |
|---|---|
| Store | `lib/stores/composerModeStore.js`, a `reactiveRecord` like `chatModeStore.js` |
| Storage | `localStore`, key `mistermorph.composerMode` (the web host reads back only keys with this prefix) |
| Shape | `{ mode: "text" \| "voice" }`; a missing or unknown value reads as `"text"` |
| Hydration | `App.tsx`, beside `chatModeState.hydrateMode()` |

It belongs to the device, not to an agent, so `lib/core/settings-save.js` has no part in it.

The row sits directly under Chat mode: title, current mode, one line on it, its drawing and a caret. It
opens a `Modal` with two radio cards, as `ChatModeSetting.tsx` does. A choice applies at once. Both
cards always show, whatever this device can do; the Voice card says it needs a transcription model.

## The composer

| | Empty, Voice mode | With a draft, either mode |
|---|---|---|
| Field's place | Speak bar | Text field |
| Mic's place | Keyboard button | Mic, which adds more words |
| Last button | Voice conversation if offered, else Send | Send |
| Add menu, model picker, file pills | As today | As today |

### Which surface shows

The bar shows when all of these hold; otherwise the field does:

- the mode is Voice and the capability gate below is open;
- the draft is empty, and no input method is composing text;
- the person has not asked to type (`typing`, below);
- no sent message is being edited.

### States

| State | Bar | What ends it |
|---|---|---|
| Idle | "Tap to speak"; the mic is closed | A tap starts recording |
| Recording | Pulsing dot, elapsed time, "Stop and transcribe", a cross to discard | A tap transcribes; the cross discards; five minutes transcribes |
| Transcribing | Busy, takes no tap | The words arrive |
| Draft | Replaced by the text field with the words in it | Send, or clearing the draft |

After a send, a discarded recording, or one with no words in it, the empty composer is the bar again.
Errors use the existing voice notices.

### One line while it records

The bar stays on the composer's one-row shape (54pt frame, 38pt controls) in every state. Today
recording counts as use of the composer and expands it to two rows (`inUse` in `ChatComposer.tsx`), so
that must not apply while the bar shows.

## The mic opens only on an explicit tap

Choosing the mode, opening a topic, or focusing the composer never opens the mic. The bar also ignores
presses for **500 ms** after it appears or receives focus automatically. A tap meant for the field the
bar just replaced, or the second press of a double Enter, therefore records nothing.

## Focus and typing

This is the main risk. The controller focuses the composer by itself after every send, on opening a
topic and after a cancelled edit. If that counted as typing, Voice mode would fall back to the text
field on desktop after every message.

1. **`focus()` lands on the current surface.** With the bar showing, the bar takes the focus. The choice
   is made when the focus is applied, after the draft has settled.
2. **`focus({ typing: true })` opens the field.** It is a new option of `ComposerHandle.focus`. Only the
   keyboard button and the `chat.focusComposer` keyboard shortcut ask for it.
3. **Automatic focus never sets `typing`.** Besides rule 2, only a press on the field or input in it
   does. `onFocus` alone does not.

`typing` is local to the composer and is never stored. It ends on a send, on a change of topic or agent,
and when the empty field is no longer in use.

Two cases follow:

- **Startup.** The field shows until the agent has said whether it transcribes, and may already have
  the automatic focus. When the answer comes, an untouched field gives way to the bar, and the focus
  moves with it. A field the person has pressed or typed in stays.
- **Phones.** The keyboard must not rise by itself. In Voice mode a new topic skips its entry focus, and
  on touch screens transcribed words go into the draft without focusing the field. On desktop the field
  does take the focus then, so Enter sends.

## Capability gate

The bar shows only when the agent has a working transcription route **and** this platform can record or
recognize speech: `voice.available()` is true and `voice.unsupported()` is empty. It does not depend on
the voice conversation's `talk.available()`.

| Transcription route | Device can record | Empty composer in Voice mode |
|---|---|---|
| Yes | Yes | Speak bar |
| Yes | No (`insecure`, `unsupported`, `recorder`, `no_mic`) | Text field; the mic explains why when pressed, as today |
| No | Either | Text field, no mic, as today |

**Falling back never rewrites the stored preference.** The bar returns when the agent and the device
allow it. A route that goes away during a recording does not interrupt it.

iOS qualifies through the platform's recognizer, although it has no voice conversation. The desktop's
lack of echo cancellation does not matter here, since nothing plays while the bar records.

## Files

New:

| File | What |
|---|---|
| `lib/stores/composerModeStore.js` | The preference |
| `components/chat/ComposerSpeakBar.tsx` | The bar, presentation only |
| `components/settings/ComposerModeSetting.tsx` | The row, its popup and the two drawings |
| `components/shared/ModeCard.tsx` | The card, extracted from `ChatModeMenu.tsx` and used by both settings |

Changed:

| File | What |
|---|---|
| `components/chat/ChatComposer.tsx` | Which surface shows, `typing`, the keyboard button, focus |
| `pages/chat/chatController.ts` | The capability gate, focus for typing, entry focus on phones |
| `pages/chat/ChatPage.tsx` | The new props; the shortcut asks for typing |
| `pages/settings/sections/GeneralSection.tsx` | The row |
| `lib/core/settings-search.js` | The row in the settings search |
| `lib/i18n/index.js` | Strings in seven languages: en, zh, zh-tw, ja, es, ko, fr |

Wiring, not in the first file list:

| File | What |
|---|---|
| `App.tsx` | Hydrate the preference at start |
| `lib/stores/index.js` | Export the store |
| `components/chat/ChatModeMenu.tsx` | Use the extracted `ModeCard`; it looks and behaves as before |

## To verify while building

1. **The hidden field lets go of the focus**, on web, Android, iOS and desktop. It stays mounted under
   the bar, since the composer relies on it being the same element, and must take no touch, Tab stop or
   screen reader focus. Check this first: the focus rules depend on it.
2. **The keyboard button on mobile web.** A browser may raise its keyboard only for a focus made during
   the tap. Today's `focus()` waits for a timeout, so this button may have to focus directly.
3. **The iOS microphone wording.** The existing refusal message says to allow access "in the browser",
   which is wrong in the app. Check which error code a refusal gives there.
4. **Desktop recording is Linux only.** It needs `pw-record`, `parecord` or `arecord`. Other desktops,
   and a Linux one without them, must fall back to text.
5. **Announcing the transcript.** Where the focus does not move, a screen reader needs a live region.
   The Console uses Android's `accessibilityLiveRegion`; an iOS equivalent is unconfirmed.

## Build notes

What the build found for the five points above. "Chrome" is headless Chrome on Linux through
`nsh test --target web`; nothing was run on a phone, a tablet, iOS, macOS, Windows or the desktop app.

1. **The hidden field.** Under the bar the field's slot is `visibility: hidden`, one point in the
   row's corner, with no accessible name. In Chrome that takes it out of the Tab order
   (`tests/web/chat-composer-speak.test.tsx`). A transparent field with `focusable={false}` did not:
   Chrome still stopped at it. As the bar takes its place a focused field is blurred first, and the
   focus goes to the bar. Not checked on Android, iOS or the desktop app, where a hidden view is
   expected to take no touch, focus or screen reader, but was not seen to.
2. **The keyboard button on mobile web.** nsh gives a view the focus with its next commit, never inside
   the press that asked: `ref.focus()` called in the press leaves the focus where it was, for a field in
   plain view too (seen in Chrome). So the button cannot focus "directly"; it shows the field at once
   and focuses it a moment later, as a new topic's entry focus does on the web. In desktop Chrome the
   field ends up focused. Whether a phone's browser raises its keyboard for it was not checked on a
   device.
3. **The iOS microphone wording.** Not checked: no iOS build was run, so the error code of a refusal in
   the app is still unknown, and `chat_composer_voice_denied` is unchanged.
4. **Desktop recording.** The gate reads `voice.unsupported()`: a desktop without a recorder program
   reports `recorder` and gets the text composer (`tests/chat-voice-first.test.tsx`, with the host
   played by the test). No desktop app was run, on Linux or elsewhere.
5. **Announcing the transcript.** Words put into the draft without moving the focus are also the text
   of a polite live region in the composer (`accessibilityLiveRegion`, with Android's). Not heard with
   a screen reader on any platform; an iOS equivalent is still unconfirmed.

The three defaults under "Still to decide" were built as written.

## Still to decide

The review mock departs from the agreed design in three places. The build uses the defaults below unless
the owner says otherwise.

1. **Where the recording's time and discard go.** Today they are in a strip above the field, which would
   add a second line. Default: both are in the bar. The live transcript preview has no place of its own
   then: when it is on, its words take the place of "Stop and transcribe" on the one line, and it is
   turned on or off from the field's strip as today.
2. **Narrow screens.** Default: the model picker is hidden while the bar shows, and "Stop and transcribe"
   is shortened to "Stop". The accessible name stays in full.
3. **The three wiring files** above were missing from the first file list. Default: they are in scope,
   as the preference cannot load, and the card cannot be shared, without them.
