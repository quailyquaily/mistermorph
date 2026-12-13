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
on the visual cuts the agent off and listens; a tap while the person speaks ends their turn at once
instead of after the pause.

The conversation ends by its cross, when the topic or the agent changes, and when the host lets go
of the microphone (the phone app left the foreground).

## The voice mode

While a conversation runs it takes the whole window. The screen is a quiet page with one old
visualization in the middle of it. There are three, and each device chooses its own in
**Settings › General › Voice screen visual** (kept under `mistermorph.voiceVisual`); the vector
scope is the default.

| Visual | Listening | Hearing and speaking | Thinking |
|---|---|---|---|
| **Vector scope**: a closed glowing line over a circle with a cross | A ring, almost still | The voice shakes the ring out of round | A Lissajous figure (2:3) that turns once every 3.2 s |
| **Oscilloscope**: one glowing trace across a graticule | A flat line | The trace waves with the voice | A slow sine runs along it |
| **Ridgelines**: stacked traces, as in a 1970s pulsar chart | Flat lines moving back | Every 160 ms a new line rises at the front, as high as the sound is loud then | The lines are born higher and lower, to and fro every 3.2 s |

The oscilloscope and the ridgelines fade out at the left and the right. The graticules are the
page's faintest lines; the traces and their glow are the theme's accent.

None of them draws the sound's wave: a host reports how loud the sound is and nothing more, so the
level only says how far the shapes go (at the level's root, since a voice's peaks are small).

Nothing in them jumps:

- The level comes in steps about ten times a second. It is followed twice over (a follower goes
  toward it, a second one toward the first), so neither the drawn level nor its speed jumps.
- A change of state takes about half a second.
- A ridgeline is born at the front while it is still unseen and rises from flat to its height.
- Where the waves are comes from the time, so a frame that comes late moves nothing slower.

Under the visual stand the state (a mono kicker in muted capitals, like a section's), what a tap
does, and the words: what the person said while the agent thinks, then the reply as it is said.
The cross that ends the conversation is an outlined round button.

The mode comes in and goes out as one motion. Coming in (360 ms), the page fades in over the
Console while the visual grows the last of its way into place (from 94% of its size, about its own
centre) and the words rise 14 points. Going out (220 ms, on the exit easing) is the same motion
backwards: the layer stays drawn with what it said last, takes no press, and is taken away when it
is out. A conversation that starts again on the way out turns the layer back from where it is. With
reduced motion the mode is there, and gone, at once.

Each visual is a Canvas drawn again every frame from plain numbers; what does not move (a
graticule) is a canvas of its own, drawn once. Opening the mode therefore makes nothing but the
canvases, and it is on screen in the next frame. (The visuals were first paths with an animated
value per point, which move without JavaScript; making a thousand and more of those blocked the
page for one to two seconds on the web: see `web/console-nsh/PORTING.md`.) How loud the person is
comes from the host's level events. How loud the
agent is comes from the clip itself: its samples are read in the app, since no host reports its
speaker. With reduced motion a visual stands still in each state's shape.

## Where the code is

| Part | File |
|---|---|
| Route, ability, client | `internal/llmutil` (`SpeechRouteValues`, `SpeechClientFromValues`), `llm/speech.go`, `providers/uniai/speech.go` |
| Reading a clip, the endpoint | `internal/voiceoutput`, `internal/daemonruntime/server_routes_voice.go` |
| Usage rows | `internal/llmstats/speech.go` |
| The turn-taking | `web/console-nsh/components/chat/voiceConversation.ts` |
| What of a reply is read, in which pieces | `web/console-nsh/components/chat/speakable.ts` |
| The voice mode's screen | `web/console-nsh/components/frame/VoiceMode.tsx` |
| Its visuals, and which one this device chose | `web/console-nsh/components/frame/VoiceVisuals.tsx`, `web/console-nsh/lib/stores/voiceVisualStore.js` |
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
