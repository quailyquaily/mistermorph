# Voice conversation

In a topic, the person talks and the agent answers aloud, hands free. The messages are the topic's
own: what was said is transcribed and sent as a message, the reply is written into the topic as
usual and read aloud while it is written.

## What it needs

| Part | Setting |
|---|---|
| A model that hears | `llm.routes.transcription`: a profile with a speech-to-text model |
| A model that speaks | `llm.routes.speech`: a profile with the `speech` ability and a text-to-speech model |
| A host that records with levels and plays clips | the web Console's page (features `voiceLevel`, `audioPlay`) |

The way in is the composer's Send button: with nothing to send (no text and no file) its paper
plane turns into a waveform, and a press starts the conversation. It does so only when all three are
there, and not while the mic records. For half a second after a press that sent, a press there starts
nothing: it is the second one of a double press on Send. Voice input alone (the mic) needs only the
transcription route.

### The speech ability and route

`speech` is a profile ability beside `text`, `image`, `decision` and `transcription`. A profile
with only `speech` cannot chat or run tasks; it is offered for the speech route alone.

```yaml
llm:
  speech:
    request_timeout: "60s"
    voice: "marin"        # the provider's voice name; empty uses its default
    instructions: ""      # how to speak: tone, pace, accent
  profiles:
    voice:
      abilities: ["speech"]
      inference_provider: openai
      model: "gpt-realtime-2.1-mini"
      api_key: "${OPENAI_API_KEY}"
  routes:
    speech: voice         # one profile; no candidates or fallbacks
```

The route takes one profile, and that profile must have the `speech` ability. Unset, nothing is
spoken: a chat model is never used in its place. Speech goes through OpenAI's Realtime API, so the
profile's provider must be OpenAI (or an API that serves Realtime at its base URL).

In Settings: the ability is a checkbox of the profile, the route is **Speech** in Model Routes,
and voice, manner and timeout are the **Speech** group of the advanced settings. A profile's
connection test runs a speech benchmark for a profile with the ability: it has one sentence read
and looks for audio.

### The endpoint

`/voice/speech` on the runtime API, with the usual bearer token:

- `GET` answers `{"available": bool, "profile", "model", "error"}`: whether the route is set and
  can speak, and why not.
- `POST {"text": "..."}` answers `{"audio": "<base64>", "mime_type", "format", "sample_rate"}`:
  the text read aloud, as one clip (WAV, 24 kHz, from OpenAI). The text is at most 1200
  characters: a caller with more sends it piece by piece, which is also what lets the first piece
  be heard early. `409` when the route is unset, `413` for longer text, `502` when the model
  fails.

Each request is one row in usage (operation `speak`, scene `console.speech`).

## How a turn goes

1. **Listening.** The host records and reports how loud the microphone is, about ten times a
   second. The person began once it was loud for 120 ms, and stopped once it was quiet for 800 ms
   after. Loud is three times the room's own noise, learnt while nobody speaks.
2. **Sending.** The recording is transcribed and sent as a message. A recording with no words in
   it (a noise) is dropped, and it listens on.
3. **Speaking.** The reply is read while it is written. The first whole sentence is made into a
   clip and played at once; the following sentences are gathered a few at a time, and the next
   clip is fetched while one plays. Markdown is read as its words; code blocks, images and bare
   links are left out.
4. When all of the reply was said, it listens again.

The microphone is closed while the agent thinks and speaks, since it would hear the speaker. A tap
on the field cuts the agent off and listens; a tap while the person speaks ends their turn at once
instead of after the pause.

The conversation ends by its cross, when the topic or the agent changes, and when the host lets go
of the microphone (the phone app left the foreground).

## The voice mode

While a conversation runs it takes the whole window. The screen shows the brand's mark at work
(`design/DESIGN.md` §3 and §6): a field of pixel rows bent by a ghost that is never drawn. Each
state is a way the ghost disturbs the field:

| State | Motion |
|---|---|
| Listening | The bend holds still, shallow. |
| Hearing | The person's voice runs along the pixel rows as waves, in toward the ghost. |
| Thinking | The bend deepens and relaxes, 0.2 to 0.6 every 3.2 s (Kangae). |
| Speaking | The ghost's pull reaches further with the agent's voice, and its rows pulse one after another from the middle outward. |

Under the field stand the state (the square status mark and a mono label in brackets), what a tap
does, and the words: what the person said while the agent thinks, then the reply as it is said.

The field is one Canvas drawing whose coordinates are animated values, so it moves natively
without JavaScript per frame; the conversation only sets where the values go, about ten times a
second. How loud the person is comes from the host's level events. How loud the agent is comes
from the clip itself: its samples are read in the app, since no host reports its speaker. With
reduced motion the field is drawn still.

## Where the code is

| Part | File |
|---|---|
| Route, ability, client | `internal/llmutil` (`SpeechRouteValues`, `SpeechClientFromValues`), `llm/speech.go`, `providers/uniai/speech.go` |
| Reading a clip, the endpoint | `internal/voiceoutput`, `internal/daemonruntime/server_routes_voice.go` |
| Usage rows | `internal/llmstats/speech.go` |
| The turn-taking | `web/console-nsh/components/chat/voiceConversation.ts` |
| What of a reply is read, in which pieces | `web/console-nsh/components/chat/speakable.ts` |
| The voice mode's screen | `web/console-nsh/components/frame/VoiceMode.tsx` |
| How loud a clip is as it plays | `web/console-nsh/components/chat/clipLevels.ts` |
| The page's level meter and speaker | `web/console-nsh/host.js` (`startLevelMeter`, `createAudioPlayer`) |
| The host's interface | `web/console-nsh/lib/platform.ts` (`voiceRecording.onLevel`, `audioPlayback`) |

## Hosts

A host offers the conversation by naming two features and answering their calls:

- `voiceLevel`: a recording started with `level: true` sends `morph.voice.level` events,
  `{"level": 0..1}`, the largest sample since the last event, about ten a second.
- `audioPlay`: `morph.audio.play {data, type}` plays a clip (`data` is the file in base64) and
  answers `{"ok": true}` when it ended, or `{"ok": false, "error"}` (`"stopped"` after
  `morph.audio.stop`).

The web page, the Android app and the desktop app have all of them. The desktop app records and
plays with the system's programs, on Linux only for now (`pw-record` and `pw-play`, else
PulseAudio's or ALSA's): it reads the level from the recording as it grows, and plays each clip
from a private temporary file (`desktop/nsh/src/voice.rs`, `desktop/nsh/src/speaker.rs`).
