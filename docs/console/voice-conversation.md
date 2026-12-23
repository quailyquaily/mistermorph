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

### Cutting in

The person cuts the agent off by speaking. The microphone stays open while the agent thinks and
speaks, for its level alone: that recording is never transcribed, and is thrown away. Once it was
loud for 800 ms without a break, the voice stops, the pieces not yet said are dropped, and it
listens. What the person said up to then is not in the next recording, so they say it again or go
on. The agent's task is not stopped.

The microphone hears the speaker too: the agent's own voice, its echo. What can be heard of it is
compared with how loud the clip is at that moment, which is read from the clip itself:

- Nobody begins to cut in over the first 500 ms of a piece, counted from the clip's first sound.
  Whoever was talking already goes on.
- The echo is the loudest of what was heard in the last six seconds of the agent's voice while nobody
  else was loud. So a mistake does not last: a quiet voice that began together with a piece cannot be
  told from the echo, but once it was silent that long it can cut in.
- The level must be above the loudness of speech by half of that echo (`CUT_IN_OVER_ECHO`), and
  always above the echo itself.
- Three things tell somebody from the echo, however quiet they are. What is louder than 30% of the
  clip (`ECHO_MOST`) is somebody, so the echo is never taken for a voice nobody can speak over. Where
  the clip is silent there is no echo: who was loud then is somebody for as long as they go on. And
  the echo begins with the piece: where a piece could be heard for 300 ms already, what is suddenly
  four times louder is somebody.

The agent may cut itself off once (at full volume, say), and never twice in a row. If nobody goes on
speaking within a second after it was cut off, it may have been the speaker, and from then on cutting
in takes half as much again as the loudest that was heard then (`SUSPECT_OVER`). An echo that loud is
there whenever the agent speaks. So after a second of the agent's voice with nothing near it
(`SUSPECT_NEAR`) it was somebody who stopped to think, and they cut in as before.

Full barge-in requires a host that removes speaker echo from the microphone stream beforehand. The
host reports whether echo cancellation is active when starting a recording (`echoCancelled`). Without
echo cancellation, the agent would cut itself off as soon as it spoke; on those hosts, the microphone
closes during clip playback (so each spoken piece finishes cleanly, or the user ends voice mode with
the close button) and re-opens while the agent thinks and between spoken pieces so the user can still
cut in there.

| Host | Microphone | Cutting in |
|---|---|---|
| Android app | `VOICE_COMMUNICATION`, which has the phone's echo cancellation. The mic's dictation records from the same source | yes |
| Android app on a phone without it | Where the phone refuses that source, `VOICE_RECOGNITION`, then `MIC`; or where that source is deaf, `MIC` (see below) | while the agent thinks |
| Web page | `getUserMedia` with `echoCancellation: true`; the track says whether the browser does it | yes; where the browser does not, while the agent thinks |
| Desktop app | The plain microphone, with no echo cancellation | while the agent thinks |

On some phones the echo-cancelled source records and reports no loudness at all. But it also takes
the noise out, so a quiet room sounds just the same. `DeafSource.java` tells the two apart. Where the
source says nothing for the first three seconds of the person's turn, and never said anything before,
the recording goes on from `MIC`. The next one begins with the better source again. Only after three
recordings in which `MIC` then heard somebody speak do the recordings begin with `MIC`, for as long as
the app runs. No source is judged by the recordings made to hear the person cut in.

The thresholds (the constants in `voiceConversation.ts`) have not been tuned on a phone yet. They
need to be: Android's source also suppresses noise and evens out the level.

The conversation ends by its cross, in every state; when the topic or the agent changes; and when
the host lets go of the microphone while it listens (the phone app left the foreground). Taken while
the agent thinks or speaks, the microphone is missed only for cutting in.

## The voice mode

While a conversation runs it takes the whole window. The screen is a quiet page with one old
visualization in the middle of it. There are three, and each device chooses its own in
**Settings › General › Voice screen visual** (kept under `mistermorph.voiceVisual`); the vector
scope is the default.

| Visual | Listening | Hearing and speaking | Sending and thinking |
|---|---|---|---|
| **Vector scope**: a closed glowing line over a circle with a cross | A ring, almost still | The voice shakes the ring out of round | A Lissajous figure (2:3) that turns once every 3.2 s |
| **Oscilloscope**: one glowing trace across a graticule | A flat line | The trace waves with the voice | A slow sine runs along it |
| **Ridgelines**: stacked traces, as in a 1970s pulsar chart | Flat lines moving up | Every 160 ms a new line rises, as high as the sound is loud then | The lines are born higher and lower, to and fro every 3.2 s |

The shape says whether there is sound or work; the colour says whose turn it is. While the person is
heard and while what they said is sent, a trace and its glow are the theme's `chart-5`, else its
accent (`blue`). The ridgelines also say it by their way: they rise at the front and move up, but
while the agent thinks and speaks they rise at the back and move down.

The oscilloscope and the ridgelines fade out at the left and the right. The graticules are the
page's faintest lines.

None of them draws the sound's wave: a host reports how loud the sound is and nothing more, so the
level only says how far the shapes go (at the level's root, since a voice's peaks are small). While
it listens only a quarter of that shows, so the room's noise does not look like speech.

Nothing in them jumps:

- The level comes in steps about ten times a second. It is followed twice over (a follower goes
  toward it, a second one toward the first), so neither the drawn level nor its speed jumps.
- A change of state takes about half a second, its colour and the ridgelines' turning round too.
- A ridgeline is born while it is still unseen and rises from flat to its height. Where it stands
  alone says how high and how strong it is drawn, so turning round moves none of them by a jump.
- Where the waves are comes from the time, so a frame that comes late moves nothing slower.

The visual goes up by the system's bar at the foot of a phone's screen, as the words do, so the two
stand as far apart with one as without.

Under the visual stand the state (a mono kicker in muted capitals, like a section's) and both sides'
last words: the person's at the right, two lines at most, and the agent's at the left, three lines
at most. Of longer words the newest lines show. They stay through every state, and a conversation
begins without any:

- The person's change when an utterance was understood. While they speak again, and while that is
  made text, the old ones are dimmed (to 45%).
- The agent's change when the new reply has its first words, and then grow as it is written. From
  the new utterance until then the old ones are dimmed.
- New words fade in over the old ones (260 ms), by the turn: a reply that only grows does not fade.

The cross that ends the conversation is an outlined round button, and all there is to press: a tap
on the visual does nothing. On a phone the keyboard goes down as the conversation starts.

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
| Both sides' last words on it | `web/console-nsh/components/frame/VoiceWords.tsx` |
| Its visuals, and which one this device chose | `web/console-nsh/components/frame/VoiceVisuals.tsx`, `web/console-nsh/lib/stores/voiceVisualStore.js` |
| How loud a clip is as it plays | `web/console-nsh/components/chat/clipLevels.ts` |
| The page's level meter and speaker | `web/console-nsh/host.js` (`startLevelMeter`, `createAudioPlayer`) |
| The host's interface | `web/console-nsh/lib/platform.ts` (`voiceRecording.onLevel`, `audioPlayback`) |

## Hosts

A host offers the conversation by naming two features and answering their calls:

- `voiceLevel`: a recording started with `level: true` sends `morph.voice.level` events,
  `{"level": 0..1}`, the largest sample since the last event, about ten a second. The start's answer
  says whether the host keeps what its own speaker plays out of the recording,
  `{"ok": true, "echoCancelled": true}`; without it, the person can cut in only while the agent
  thinks. A recording started with `levelOnly: true` as well is there for its level alone, and is
  thrown away: its silence says nothing about the microphone.
- `audioPlay`: `morph.audio.play {data, type}` plays a clip (`data` is the file in base64) and
  answers `{"ok": true}` when it ended, or `{"ok": false, "error"}` (`"stopped"` after
  `morph.audio.stop`).

A third feature is not needed for the conversation; a plugin's page uses it to draw the line a
voice sings (see `can_pitch` in [Plugins](../plugins.md)):

- `voicePitch`: a recording started with `level: true` and `pitch: true` sends its
  `morph.voice.level` events about twenty a second, each `{"level": 0..1, "pitch": Hz}`: the pitch
  of the voice in about the last 50 ms, between 60 and 800 Hz, or 0 where there is no voiced sound.
  The web page and the desktop app name it; the Android app does not yet.

The web page, the Android app and the desktop app have all of the first two. The desktop app records and
plays with the system's programs, on Linux only for now (`pw-record` and `pw-play`, else
PulseAudio's or ALSA's): it reads the level from the recording as it grows, and plays each clip
from a private temporary file (`desktop/nsh/src/voice.rs`, `desktop/nsh/src/speaker.rs`).
