---
date: 2026-12-15
title: "Plugin canvas: 1 MB entry limit, voice turn bridge, and maximized view"
status: implemented
---

# Plugin canvas: 1 MB entry limit, voice turn bridge, and maximized view

## Problem

A plugin can ship an interactive page (`canvas` in `.morph-plugin/plugin.json`) shown in a sandboxed web view beside a conversation. That page has no origin, no session token, and a strict Content-Security-Policy (`connect-src 'none'`, `worker-src 'none'`), talking to the Console only through `window.nsh.postMessage`.

While that model works well for visual boards and inspectors (such as the built-in `achievements` medal wall), an interactive spoken-conversation plugin—such as a button-driven character video call where the person speaks a turn, taps a button in the canvas to hand the turn over, watches an animated character think and answer aloud with real-time lip-sync, and reviews feedback after hanging up—hits three architectural boundaries:

| Gap | Where | Why it blocks |
|---|---|---|
| 1. Controls split across two surfaces | `pages/chat/ChatPage.tsx`, `pages/chat/WorkspacePanel.tsx` | Recording lives in the chat composer while the character lives in the canvas sidebar (or an 88% drawer on phones), exposing streaming text bubbles that spoil listening practice. |
| 2. No host voice bridge for a canvas | `lib/pluginCanvas.ts`, `components/plugins/PluginCanvasView.tsx` | A sandboxed web view cannot reach `/voice/transcribe` or `/voice/speech`, should never receive API keys, and has inconsistent microphone/autoplay behavior across browser, Android, and desktop GPUI web views. |
| 3. 256 KB page limit | `internal/plugins/canvas.go` | `maxCanvasBytes` (256 KB) bounds both `canvas.entry` HTML and `state.json`, leaving too little room for rich multi-layer SVG rigs or inline 3D engines. |

## Goals

1. **Keep the sandbox and core content pipeline pure:** the canvas page still gets `connect-src 'none'`, no bearer token, and no direct network or raw audio file access; core Markdown and TTS pipelines never parse plugin-specific content tags.
2. **Explicit capability declaration:** a plugin must declare `"capabilities": ["voice"]` under `canvas` in `.morph-plugin/plugin.json` (shown in CLI and Console install previews) before the Console accepts any voice bridge messages from its page.
3. **Host-proxied button-driven voice turns:** the Console records through `lib/platform.ts` (`voiceRecording`), transcribes via `/voice/transcribe`, submits the turn into the active topic, streams spoken reply sentences via `nextSpeech` + `/voice/speech` + `audioPlayback`, and pushes lightweight `{ state, level, turn, user_text, agent_text }` frames (~16–20 Hz while speaking, host rate while recording) to the canvas for 60 fps local interpolation, facial reactions, and lip-sync.
4. **1 MB HTML limit, 256 KB state limit:** split `maxCanvasHTMLBytes` (`1024 * 1024`) from `maxCanvasStateBytes` (`256 * 1024`).
5. **Immersive canvas layout:** add a maximize/restore toggle on the desktop canvas panel (expanding the mounted `PluginCanvasView` over the conversation column without unmounting or reloading the web view) and full-width presentation on phones.

Not goals: open-mic full-duplex VAD inside a plugin canvas (the Console's built-in `VoiceMode` already serves hands-free conversation), streaming raw audio bytes across `postMessage` (which stays capped at `CANVAS_MESSAGE_MAX = 64 KB`), or relaxing `connect-src` / `worker-src` in `CanvasContentSecurityPolicy`.

## Design

### 1. Manifest claim and limits (`internal/plugins`)

`.morph-plugin/plugin.json` gains an optional `capabilities` list on `canvas`:

```json
{
  "name": "lingo-call",
  "version": "0.2.0",
  "canvas": {
    "entry": "canvas/index.html",
    "title": "Lingo Call",
    "capabilities": ["voice"],
    "actions": []
  }
}
```

- **Limits (`internal/plugins/canvas.go`):**
  - `maxCanvasHTMLBytes = 1024 * 1024` (1 MB) for `canvas.entry`.
  - `maxCanvasStateBytes = 256 * 1024` (256 KB) for `state.json` (both seed and runtime `MORPH_PLUGIN_DATA/state.json`), keeping state polling cheap.
- **Validation (`internal/plugins/canvas_claim.go`):**
  - `capabilities` must be a list of unique capability names. Currently `"voice"` is the only valid value; any other value or type fails the canvas claim (`CanvasProblem`) while leaving the rest of the plugin functional, matching existing claim error behavior.
- **Visibility (`internal/plugins/canvas.go`, `cmd/mistermorph/pluginscmd/plugins.go`, Console preview):**
  - `Canvas` and `CanvasView` serialize `capabilities` (`[]string`, `omitempty`).
  - `mistermorph plugins install` preview, Settings › Plugins, and `ChatPluginInstallPreview` display declared canvas capabilities so the person sees microphone/speech access before approving.

### 2. Canvas voice JS bridge (`web/console-nsh/lib/pluginCanvas.ts`, `lib/canvasVoice.ts`)

```
Canvas WebView (sandboxed)                 Console Host (PluginCanvasView + canvasVoice)
──────────────────────────                 ─────────────────────────────────────────────
{"type":"ready"}              ──────────▶  checks canvas.capabilities.includes("voice")
                              ◀──────────  {"type":"init", ..., "capabilities":["voice"],
                                            "voice":{"available":true,"can_record":true,"can_speak":true,"state":"idle"}}

[Person taps Talk]
{"type":"voice_start"}        ──────────▶  voiceRecording.start({ level: true })
                              ◀──────────  {"type":"voice","state":"recording","level":0.34} (streamed)

[Person taps Done / Send]
{"type":"voice_stop"}         ──────────▶  voiceRecording.stop() → POST /voice/transcribe
                              ◀──────────  {"type":"voice","state":"transcribing","level":0}
                                           submits transcribed text to topicId
                              ◀──────────  {"type":"voice","state":"thinking","level":0,
                                            "user_text":"...","task_id":"...","turn":1}

[Agent streams reply]                      nextSpeech() slices sentences
                                           POST /voice/speech → clipLevels(wav, 60)
                                           audioPlayback.play() + 60 ms level ticker
                              ◀──────────  {"type":"voice","state":"speaking","level":0.61,
                                            "agent_text":"...","turn":1} (streamed)
                              ◀──────────  {"type":"voice","state":"idle","level":0,
                                            "agent_text":"...","turn":1}
```

#### Page → Console messages

| Message | Effect |
|---|---|
| `{"type":"voice_start"}` | Starts recording via the host microphone (cancelling any active playback first). Refused with `{"type":"voice_error","code":...}` if `"voice"` capability is not declared, `chat` is false (no topic), or the microphone/transcription route is unavailable. |
| `{"type":"voice_stop","send"?:true}` | Stops recording, transcribes via `/voice/transcribe`, and—when `send` is not `false` and the transcript is non-empty—submits the text as a message in the active topic and tracks its reply for streaming TTS playback. An empty transcript returns to `idle` with `"empty": true`. If `send: false`, returns the transcript in `user_text` without submitting a task. |
| `{"type":"voice_cancel"}` | Drops an in-progress recording without transcribing or sending, returning to `idle`. |
| `{"type":"voice_speak","text":"..."}` | Reads a short line aloud (up to 600 characters) through `/voice/speech` and `audioPlayback` with real-time `speaking` level events—used for opening call greetings or replaying corrected phrases during post-call review without starting an LLM run. |
| `{"type":"voice_shush"}` | Stops active TTS playback and clears queued speech pieces (for example, when hanging up). |

#### Console → Page messages

- `init` adds:
  - `capabilities: string[]` (the manifest's declared canvas capabilities).
  - `voice?: { available: boolean; can_record: boolean; can_speak: boolean; state: CanvasVoiceState }` when `"voice"` is declared.
- `{"type":"voice", "state": "idle"|"recording"|"transcribing"|"thinking"|"speaking", "level": number, "turn"?: number, "user_text"?: string, "agent_text"?: string, "task_id"?: string, "empty"?: boolean, "can_record"?: boolean, "can_speak"?: boolean}`:
  - Emitted on every state or availability transition, on host microphone level ticks while `recording`, and every ~60 ms from `clipLevels` while `speaking`.
- `{"type":"voice_error", "code": "capability_not_declared"|"no_topic"|"busy"|"unsupported"|"permission"|"transcribe_failed"|"send_failed"|"speech_failed", "error"?: string}`:
  - Emitted when a voice operation cannot proceed; state also settles cleanly back to `idle` when appropriate.

#### Lifecycle and cleanup

- Closing the canvas panel, unloading the plugin from the topic, switching topics or agents, or unmounting `PluginCanvasView` immediately cancels any active canvas recording and stops any active canvas playback.
- Starting the Console's full-window `VoiceMode` or composer dictation cancels any active canvas recording so only one consumer owns the host microphone.

### 3. Maximized / immersive canvas view (`ChatPage.tsx`, `WorkspacePanel.tsx`)

- **Desktop:** `CanvasPanel`'s tab bar gains an expand/restore icon button (`PhCornersOut` / `PhSidebarSimple`, `testID="chat-canvas-maximize"`). When maximized:
  - `chat-right-panel` takes `flex-1` across `canvasRoom()` (everything to the right of the topic list) while the conversation pane beside it is hidden in place.
  - Because `CanvasPanel` and `PluginCanvasView` remain mounted in the exact same tree slot, toggling between sidebar and maximized view **never reloads the `<WebView>`** or interrupts an ongoing call.
  - Closing or unloading the canvas resets `canvasMaximized` to `false`.
- **Phone:** `WorkspaceSheet` accepts `wide?: boolean` (`w-full` instead of `w-[88%] max-w-md`), and the canvas sheet uses `wide` so a mobile video call fills the screen edge-to-edge under safe-area insets.

## Where the code lives

| Area | Files |
|---|---|
| Canvas limits & capability claim | `internal/plugins/canvas.go`, `internal/plugins/canvas_claim.go`, `internal/plugins/canvas_test.go` |
| CLI & Console install preview | `cmd/mistermorph/pluginscmd/plugins.go`, `web/console-nsh/lib/core/chat-approvals.js`, `web/console-nsh/components/chat/ChatPluginInstallPreview.tsx`, `web/console-nsh/components/settings/PluginsPanel.tsx` |
| Canvas voice bridge | `web/console-nsh/lib/pluginCanvas.ts`, `web/console-nsh/lib/canvasVoice.ts`, `web/console-nsh/components/plugins/PluginCanvasView.tsx`, `web/console-nsh/pages/chat/chatController.ts` |
| Maximized canvas & phone full-width sheet | `web/console-nsh/pages/chat/ChatPage.tsx`, `web/console-nsh/pages/chat/WorkspacePanel.tsx`, `web/console-nsh/lib/i18n/index.js` |
| Plugin documentation | `docs/plugins.md` |
