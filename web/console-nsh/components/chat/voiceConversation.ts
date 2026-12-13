// A voice conversation in a topic: the person talks, the agent answers aloud, hands free.
//
// One turn: the host records (lib/platform `voiceRecording`) and says how loud the microphone is;
// from that this hears the person begin and, after a pause, stop. The recording is transcribed
// (the agent's llm.routes.transcription model) and sent as a message of the topic. While the reply
// is written it is read aloud piece by piece (components/chat/speakable.ts): each piece is made
// into a clip by the agent's llm.routes.speech model (POST /voice/speech) and played by the host
// (lib/platform `audioPlayback`), the next one fetched while one plays, so the voice starts after
// the first sentence and does not wait for the whole reply. When the reply was said, it listens
// again.
//
// To cut in, the person speaks: the microphone stays open while the agent thinks and speaks, for its
// level alone (that recording is thrown away), and when they were loud for long enough (`overhear`)
// the voice stops and it listens. The microphone hears the speaker too, so there they must be louder,
// and for longer, than where nothing plays. That only works where the host takes most of the agent's
// own voice out of the recording before, which it says when it starts one (`echoCancelled`). Where it
// does not, nobody can cut in, and the microphone is closed until it listens again:
//
//   Android   records from the phone's echo-cancelled source (AndroidVoicePlatform.java); not on a
//             phone where only the plain microphone works
//   web       browsers cancel the echo of `getUserMedia({ audio: true })` unless told otherwise
//   desktop   does not: pw-record, parecord and arecord record the plain microphone, echo and all
//   iOS       has no native part, so no conversation
//
// The messages are the topic's own, so the conversation can be read afterwards, and typed into
// meanwhile. It is offered where the host records with levels and plays clips, and the agent has
// both routes; it ends when the topic or the agent changes, or the host lets go of the microphone.
import { batch, cleanup, effect, locale, signal, untracked } from "nsh";
import { audioPlayback, hasFocus, isVisible, onVisibilityChange, voiceRecording, type PickedFile } from "../../lib/platform";
import { clipLevels, type ClipLevels } from "./clipLevels";
import { nextSpeech, PIECE_TARGET, speakable } from "./speakable";
import { trackTranscription } from "./voice";

/**
 * off: not in a conversation. starting: the microphone is being opened. listening: open, nothing
 * heard yet. hearing: the person speaks. transcribing: their words are made text and sent.
 * thinking: the agent has not said anything yet. speaking: its reply is heard.
 */
export type ConversationState = "off" | "starting" | "listening" | "hearing" | "transcribing" | "thinking" | "speaking";

/** The reply to the message the conversation last sent, as far as it is written. */
export interface ConversationReply {
  text: string;
  /** Nothing more will come. */
  done: boolean;
  /** It ended in an error (`text` is then the error, which is not read aloud). */
  failed: boolean;
}

/** What the person last said, and which utterance of the conversations that was (0: none yet). */
export interface Heard {
  words: string;
  utterance: number;
}

/** The agent's last words, as the voice mode keeps them on screen (`followReply`). */
export interface Replied {
  /** As they are read aloud; "" while the agent has said nothing. */
  words: string;
  /** Another number for each reply, and for a reply that begins anew. */
  turn: number;
  /** The utterance they answer. */
  utterance: number;
  /** The reply as it was written then; "" once its text was taken back: what comes next begins anew. */
  written: string;
}

export const NOTHING_REPLIED: Replied = { words: "", turn: 0, utterance: 0, written: "" };

/**
 * The agent's last words once the reply to `utterance` stands at `reply` (null: none yet). They stay
 * until that reply has words of its own, and as they are when it fails. A reply that only grows is
 * the same turn; one that begins anew (what stood there belonged to a step that called tools) is
 * another, whatever its words.
 */
export function followReply(last: Replied, reply: ConversationReply | null, utterance: number): Replied {
  if (!reply || reply.failed) return last;
  const mine = last.utterance === utterance;
  if (!reply.text) return mine && last.written ? { ...last, written: "" } : last;
  const words = speakable(reply.text);
  if (!words) return last;
  if (mine && last.written) {
    // The same again, or a copy a little behind (the task is polled beside its stream).
    if (last.written.startsWith(reply.text)) return last;
    // Written on; what ended the text before may have been trimmed.
    if (reply.text.startsWith(last.written.trimEnd())) return { ...last, words, written: reply.text };
  }
  return { words, turn: last.turn + 1, utterance, written: reply.text };
}

export interface Clip {
  /** The audio file's bytes in base64. */
  data: string;
  type: string;
}

export type ConversationRecorder = Pick<typeof voiceRecording, "available" | "levels" | "start" | "stop" | "cancel" | "onLevel" | "onEnded">;
export type ConversationPlayer = typeof audioPlayback;

/** A piece of the reply on the speaker: its loudness, when it was given to the host, and when it ended. */
interface Piece extends ClipLevels {
  at: number;
  over: number;
}

export interface VoiceConversationOptions {
  endpointRef: () => string;
  /** The agent and the topic: a change ends the conversation. */
  scope: () => string;
  /** Whether the agent can both transcribe and speak. */
  canConverse: (endpointRef: string) => Promise<boolean>;
  transcribe: (endpointRef: string, file: PickedFile) => Promise<string>;
  release?: (file: PickedFile) => void;
  speak: (endpointRef: string, text: string) => Promise<Clip>;
  /** Sends what was said as a message; false when it was not taken. */
  send: (text: string) => Promise<boolean>;
  /** The reply to what `send` last sent; null while there is none. */
  reply: () => ConversationReply | null;
  onError: (error: { code: string; message?: string }) => void;
  recorder?: ConversationRecorder;
  player?: ConversationPlayer;
  now?: () => number;
}

// The person began once the microphone was loud for this long, and stopped once it was quiet for
// that long after. Loud is above the room's own noise (LOUD_OVER_ROOM times what is heard while
// nobody speaks) and never below LOUD_LEAST of full scale.
const BEGIN_MS = 120;
const END_MS = 800;
const LOUD_LEAST = 0.035;
const LOUD_MOST = 0.3;
const LOUD_OVER_ROOM = 3;
// Cutting in, while the agent thinks or speaks: the microphone was loud for this long without a
// break (an echo comes and goes with the words). Over the first moment of a piece of the reply,
// counted from its first sound, nobody begins to: what is heard then is the speaker, and is measured.
// Whoever was talking already goes on.
const CUT_IN_MS = 800;
const CUT_IN_AFTER_MS = 400;
// The agent's own voice in the microphone (its echo) is a share of how loud the clip is. Loud, while
// it sounds, is above the loudness of speech by this much of that echo, and always above the echo
// itself. To be tuned on a phone, and the thresholds above with it where the microphone's echo
// cancelling also takes noise out and evens the level (Android's does).
const CUT_IN_OVER_ECHO = 0.5;
// Past this share of the clip's loudness it is not the echo but somebody, as the host cancels echoes.
// So what is taken for the echo never grows to a voice nobody can speak over. (A clip whose loudness
// is unknown counts as full scale.)
const ECHO_MOST = 0.3;
// Where a clip is quieter than this (of full scale), the agent is silent.
const VOICE_SILENT = 0.02;
// Where it is quieter than this, the room's noise would pass for a large share of it: no echo is
// measured there.
const VOICE_MEASURED = 0.1;
// A clip is heard about this long after the host was told to play it.
const SPEAKER_LATE_MS = 150;
// Whoever cut in goes on speaking: heard again this soon after it listens. If nobody is, the speaker
// may have cut in on itself. No louder than an echo can be (ECHO_MOST), what was heard counts as the
// echo. Louder, it was somebody who stopped to think, the first times: after this many in one
// conversation the host is taken to cancel little of the echo, and what is heard over a piece's first
// moment is the echo however loud.
const CUT_IN_GOES_ON_MS = 1000;
const LOUD_SPEAKER_AFTER = 2;
// A level stands for at most this long (the host sends about ten a second).
const LEVEL_MS = 250;
// A turn is sent after this long even without a pause, and a recording nobody spoke into is
// started anew after that long, so it does not grow.
const TURN_MAX_MS = 90 * 1000;
const IDLE_RESTART_MS = 30 * 1000;
// How many clips are fetched or wait to be played beyond the one that plays.
const CLIPS_AHEAD = 2;

export function createVoiceConversation(options: VoiceConversationOptions) {
  const recorder = options.recorder ?? voiceRecording;
  const player = options.player ?? audioPlayback;
  const now = options.now ?? (() => Date.now());
  const hostCan = recorder.available() && recorder.levels() && player.available();
  const agentCan = signal(false);
  const state = signal<ConversationState>("off");
  // How loud the conversation is, 0 to 1, for the mark that moves with it: the microphone while it
  // listens, the agent's voice while a clip plays.
  const level = signal(0);
  // What the person last said, as it was sent. The utterances are counted on from one conversation to
  // the next, so a count names one for good.
  const heard = signal<Heard>({ words: "", utterance: 0 });
  // That is over: they speak again, or what they said since is being made text.
  const heardPast = () => state() === "hearing" || state() === "transcribing";
  const available = () => (hostCan && agentCan()) || state() !== "off";
  let disposed = false;
  // Bumped whenever what is under way is given up: its late answers are dropped.
  let turn = 0;
  // The turn being heard.
  let room = 0;
  let loudMs = 0;
  let quietMs = 0;
  let heardMs = 0;
  let listenedMs = 0;
  let lastLevelAt = 0;
  // The microphone. Bumped whenever it is asked for or let go of: a start answered later than that is
  // given up. `held`: it is open, or being opened.
  let mic = 0;
  let held = false;
  let opening: Promise<unknown> | null = null;
  // Whether the host keeps the agent's own voice out of the recording (the last one it started).
  let echoCancelled = false;
  // The pieces that can be heard now: the one that plays, and the one before it for its end.
  let pieces: Piece[] = [];
  // Until then nobody begins to cut in: the first moment of the piece that plays.
  let guardedUntil = 0;
  // How much of the agent's own voice the microphone hears at most, as a share of the clip's loudness:
  // in the piece before, and in the one that plays.
  let echo = 0;
  let echoNow = 0;
  // When somebody was last loud while the agent thinks or speaks.
  let spokeAt = Number.NEGATIVE_INFINITY;
  // The largest share of the clip's loudness since they are loud; the one they cut in with, until it
  // is known who that was (0: somebody, surely); and how often nobody went on after one too large for
  // an echo.
  let cutInShare = 0;
  let doubt = 0;
  let nobodyWentOn = 0;
  // The reply being read: how much of it was taken, and the clips on their way to the speaker.
  let taken = 0;
  let takenText = "";
  let clips: Promise<Clip | null>[] = [];
  let playing = false;
  let replying = false;
  // The agent and topic the conversation is in, and whether a message of it is being sent: the
  // first message of a new topic gives the topic its id, which is the same conversation going on.
  let scope = untracked(options.scope);
  let sending = false;

  if (hostCan) {
    const inFront = () => isVisible() && hasFocus();
    const front = signal(inFront());
    cleanup(
      onVisibilityChange(() => {
        front.set(inFront());
        // The phone took the microphone when the app left the foreground: back in it, the person can cut in again.
        if (inFront() && agentsTurn() && !held) void watch();
      }),
    );
    trackTranscription({
      endpointRef: () => options.endpointRef(),
      active: () => front(),
      check: (ref) => options.canConverse(ref),
      ready: agentCan,
      disposed: () => disposed,
    });
    cleanup(recorder.onLevel((value) => (agentsTurn() ? overhear(value) : hear(value))));
    // The host let go of the microphone by itself (the phone app left the foreground).
    cleanup(
      recorder.onEnded((ended) => {
        held = false;
        const current = untracked(state);
        // While the agent thinks or speaks, its turn goes on: only nobody can cut in.
        if (disposed || (current !== "listening" && current !== "hearing" && current !== "starting")) return;
        stop();
        if (ended.reason === "error") options.onError({ code: "failed", message: ended.message });
      }),
    );
  }

  const live = (mine: number) => !disposed && mine === turn;
  const agentsTurn = () => {
    const current = untracked(state);
    return current === "thinking" || current === "speaking";
  };

  /* ---------- the microphone ---------- */

  type Started = { ok: boolean; echoCancelled?: boolean; error?: string; message?: string };

  /** Throws the recording under way away. */
  function letGo() {
    mic += 1;
    if (!held) return;
    held = false;
    recorder.cancel();
  }

  /** Starts a new recording in place of the one under way; null when it was let go of meanwhile. */
  async function open(): Promise<Started | null> {
    letGo();
    const mine = mic;
    loudMs = 0;
    cutInShare = 0;
    quietMs = 0;
    heardMs = 0;
    listenedMs = 0;
    lastLevelAt = 0;
    // One start at a time: a browser refuses another while it still opens the microphone for the last.
    while (opening) await opening;
    if (mine !== mic) return null;
    held = true;
    const asked = recorder
      .start({ preview: false, lang: locale() || "", level: true })
      .catch((error: Error): Started => ({ ok: false, error: "failed", message: String(error?.message || "") }))
      .then((started: Started) => {
        opening = null;
        if (mine === mic) held = started.ok;
        // Given up while the microphone was being opened: it is let go.
        else if (started.ok) recorder.cancel();
        return started;
      });
    opening = asked;
    const started = await asked;
    if (mine !== mic) return null;
    if (started.ok) echoCancelled = started.echoCancelled === true;
    return started;
  }

  /** How loud the microphone is when somebody speaks. */
  const speechFrom = () => Math.min(Math.max(LOUD_LEAST, room * LOUD_OVER_ROOM), LOUD_MOST);

  /** The room's own noise, learnt from what is heard while nobody speaks. */
  function learnRoom(loud: number) {
    room = room ? room * 0.9 + loud * 0.1 : loud;
  }

  /** How long the level that comes now stands for: the time since the last one. */
  function sinceLast() {
    const at = now();
    const dt = lastLevelAt ? Math.min(Math.max(at - lastLevelAt, 0), LEVEL_MS) : 0;
    lastLevelAt = at;
    return dt;
  }

  /* ---------- the person's turn ---------- */

  async function listen() {
    turn += 1;
    replying = false;
    clips = [];
    room = 0;
    pieces = [];
    level.set(0);
    // A recording started anew because nobody spoke is still listening; anything else opens it.
    if (untracked(state) !== "listening") state.set("starting");
    const started = await open();
    if (!started) return;
    if (!started.ok) {
      stop();
      if (started.error !== "cancelled") options.onError({ code: String(started.error || "failed"), message: started.message });
      return;
    }
    state.set("listening");
  }

  function hear(value: number) {
    const current = untracked(state);
    if (current !== "listening" && current !== "hearing") return;
    const dt = sinceLast();
    const loud = Math.min(Math.max(Number(value) || 0, 0), 1);
    level.set(loud);
    listenedMs += dt;
    if (doubt && listenedMs >= CUT_IN_GOES_ON_MS) {
      if (doubt <= ECHO_MOST) {
        echo = Math.max(echo, doubt);
        echoNow = 0;
      } else nobodyWentOn += 1;
      doubt = 0;
    }
    if (loud >= speechFrom()) {
      loudMs += dt;
      quietMs = 0;
      if (current === "hearing") heardMs += dt;
      else if (loudMs >= BEGIN_MS) {
        heardMs = loudMs;
        doubt = 0;
        state.set("hearing");
      }
    } else {
      quietMs += dt;
      learnRoom(loud);
      if (current === "listening") loudMs = 0;
    }
    if (current === "hearing" && (quietMs >= END_MS || listenedMs >= TURN_MAX_MS)) {
      void endTurn();
    } else if (current === "listening" && listenedMs >= IDLE_RESTART_MS) {
      // Nobody spoke: the recording is thrown away and a new one started.
      void listen();
    }
  }

  async function endTurn() {
    if (untracked(state) !== "hearing") return;
    const mine = turn;
    state.set("transcribing");
    level.set(0);
    const ref = String(options.endpointRef() || "").trim();
    let file: PickedFile | null = null;
    let text = "";
    try {
      held = false;
      file = await recorder.stop();
      if (!live(mine)) return;
      if (file && ref) text = String((await options.transcribe(ref, file)) || "").trim();
    } catch (error) {
      if (live(mine)) options.onError({ code: "failed", message: (error as Error)?.message });
    } finally {
      if (file) options.release?.(file);
    }
    if (!live(mine)) return;
    // Nothing was said after all (a noise): it listens on.
    if (!text) {
      void listen();
      return;
    }
    batch(() => {
      heard.update((last) => ({ words: text, utterance: last.utterance + 1 }));
      state.set("thinking");
    });
    void watch();
    taken = 0;
    takenText = "";
    playing = false;
    clips = [];
    let sent = false;
    sending = true;
    try {
      sent = await options.send(text);
    } catch (error) {
      if (live(mine)) options.onError({ code: "failed", message: (error as Error)?.message });
    } finally {
      sending = false;
    }
    const landed = untracked(options.scope);
    if (!live(mine)) {
      // Cut in on while it was being sent: the conversation goes on in the topic it made.
      if (sent && untracked(state) !== "off") scope = landed;
      return;
    }
    if (!sent) {
      // Not taken; and if the person went elsewhere meanwhile, the conversation is over.
      if (landed !== scope) stop();
      else void listen();
      return;
    }
    scope = landed;
    replying = true;
    read();
  }

  /* ---------- the agent's turn ---------- */

  /**
   * Opens the microphone to hear the person cut in, where that can be told from the agent's own voice.
   * One that does not open leaves the reply to be heard out: it is asked for again when it listens.
   */
  async function watch() {
    if (!echoCancelled) return;
    const started = await open();
    // The host has gone over to the plain microphone since.
    if (started?.ok && !echoCancelled) letGo();
  }

  /** How loud the agent's own voice can be in what the microphone hears now, 0 (it is silent) to 1. */
  function ownVoice() {
    const to = now();
    const from = to - SPEAKER_LATE_MS - LEVEL_MS;
    let most = 0;
    for (const { at, over, levels, stepMs } of pieces) {
      const end = Math.min(to, over);
      if (end < from) continue;
      if (levels.length === 0) return 1;
      for (let i = Math.max(0, Math.floor((from - at) / stepMs)); i <= Math.floor((end - at) / stepMs); i += 1) most = Math.max(most, levels[i] ?? 0);
    }
    return most < VOICE_SILENT ? 0 : most;
  }

  /** The microphone while the agent thinks or speaks: somebody who is loud for long enough cuts it off. */
  function overhear(value: number) {
    // A level that was on its way when the microphone was closed.
    if (!held || !echoCancelled) return;
    const at = now();
    const dt = sinceLast();
    const loud = Math.min(Math.max(Number(value) || 0, 0), 1);
    listenedMs += dt;
    const voice = ownVoice();
    const share = voice ? loud / voice : Number.POSITIVE_INFINITY;
    const known = Math.max(echo, echoNow);
    const guarded = voice > 0 && at < guardedUntil;
    if (share > known && loud >= speechFrom() + CUT_IN_OVER_ECHO * known * voice && (!guarded || loudMs > 0)) {
      loudMs += dt;
      spokeAt = at;
      cutInShare = Math.max(cutInShare, share);
      if (loudMs < CUT_IN_MS) return;
      // It may have been the agent's voice, unless they were loud while that was silent: `doubt` says
      // so until somebody goes on.
      doubt = Number.isFinite(cutInShare) ? cutInShare : 0;
      cutOff();
      return;
    }
    loudMs = 0;
    cutInShare = 0;
    if (!voice) {
      if (loud < speechFrom()) learnRoom(loud);
    } else if (voice >= VOICE_MEASURED) learnEcho(loud, share, guarded);
    // As while it listens: thrown away now and then, so it does not grow.
    if (listenedMs >= IDLE_RESTART_MS) void watch();
  }

  /** The agent's own voice as the microphone hears it, learnt from what is heard while nobody else speaks. */
  function learnEcho(loud: number, share: number, guarded: boolean) {
    const at = now();
    // Somebody was loud just now, and has not stopped (a breath between two words).
    if (at - spokeAt < END_MS) return;
    const believed = guarded && nobodyWentOn >= LOUD_SPEAKER_AFTER;
    if (guarded && !believed && share > ECHO_MOST && loud >= speechFrom()) {
      // Somebody began with the piece: what was measured of it was them.
      spokeAt = at;
      echoNow = 0;
      return;
    }
    echoNow = Math.max(echoNow, believed ? share : Math.min(share, ECHO_MOST));
  }

  /** The agent is cut off, and the conversation listens. */
  function cutOff() {
    player.stop();
    void listen();
  }

  // Takes what of the reply is ready, has it made into clips, and listens again once all was said.
  function read() {
    if (!replying || disposed) return;
    const mine = turn;
    const reply = untracked(options.reply);
    if (!reply) return;
    if (reply.failed) {
      void listen();
      return;
    }
    // The reply began anew (what stood there belonged to a step that called tools): what was said
    // was said, the new text is read from its start.
    if (!reply.text.startsWith(takenText)) {
      taken = 0;
      takenText = "";
    }
    const ref = String(options.endpointRef() || "").trim();
    while (clips.length < CLIPS_AHEAD) {
      // The next clip should be ready when the one that plays ends, so with none waiting the
      // next whole sentence is taken at once; behind a waiting one, a few sentences are gathered.
      const piece = nextSpeech(reply.text, taken, reply.done, clips.length === 0 ? 0 : PIECE_TARGET);
      if (!piece) break;
      taken = piece.taken;
      takenText = reply.text.slice(0, taken);
      if (!piece.text) continue;
      clips.push(
        options.speak(ref, piece.text).catch((error: Error) => {
          // One piece that cannot be said is skipped; the conversation goes on.
          if (live(mine)) options.onError({ code: "speech", message: String(error?.message || "") });
          return null;
        }),
      );
    }
    if (!playing && clips.length > 0) {
      void play(mine);
      return;
    }
    if (!playing && reply.done && taken >= reply.text.length) void listen();
  }

  /** Says how loud the clip is while it plays (`level`); the function it returns ends that. */
  function follow({ levels, stepMs }: ClipLevels) {
    if (levels.length === 0) return () => {};
    const began = now();
    const timer = setInterval(() => level.set(levels[Math.floor((now() - began) / stepMs)] ?? 0), stepMs);
    return () => {
      clearInterval(timer);
      level.set(0);
    };
  }

  async function play(mine: number) {
    playing = true;
    try {
      const clip = await clips[0];
      if (!live(mine)) return;
      clips.shift();
      // The next piece is fetched while this one is heard.
      read();
      if (clip?.data) {
        state.set("speaking");
        const sound = clipLevels(clip.data);
        const quiet = follow(sound);
        if (echoNow) echo = echoNow;
        echoNow = 0;
        const piece: Piece = { ...sound, at: now(), over: Number.POSITIVE_INFINITY };
        pieces = [...pieces.slice(-1), piece];
        // The silence a clip opens with, and the speaker's delay, are not yet its first moment.
        const opening = Math.max(0, sound.levels.findIndex((loud) => loud >= VOICE_SILENT)) * sound.stepMs;
        guardedUntil = piece.at + opening + SPEAKER_LATE_MS + CUT_IN_AFTER_MS;
        let played;
        try {
          played = await player.play(clip);
        } finally {
          quiet();
          piece.over = now();
        }
        if (!live(mine)) return;
        if (!played?.ok && played?.error && played.error !== "stopped") options.onError({ code: "playback", message: played.error });
      }
    } finally {
      if (live(mine)) playing = false;
    }
    if (!live(mine)) return;
    if (clips.length === 0 && untracked(state) === "speaking") {
      const reply = untracked(options.reply);
      // Between two pieces of a reply still being written, it is thinking again.
      if (reply && !reply.done) state.set("thinking");
    }
    read();
  }

  // The reply grows: more of it may be ready.
  effect(() => {
    options.reply();
    untracked(read);
  });

  /* ---------- the controls ---------- */

  function start() {
    if (untracked(state) !== "off" || !hostCan || !untracked(agentCan)) return;
    heard.update((last) => ({ words: "", utterance: last.utterance + 1 }));
    echo = 0;
    echoNow = 0;
    doubt = 0;
    nobodyWentOn = 0;
    void listen();
  }

  /** Ends the conversation. */
  function stop() {
    const current = untracked(state);
    if (current === "off") return;
    turn += 1;
    replying = false;
    clips = [];
    playing = false;
    pieces = [];
    letGo();
    if (current === "speaking" || current === "thinking") player.stop();
    level.set(0);
    state.set("off");
  }

  function toggle() {
    if (untracked(state) === "off") start();
    else stop();
  }

  // Another agent or topic: the conversation was with that one.
  effect(() => {
    const next = options.scope();
    if (next === scope || sending) return;
    scope = next;
    untracked(() => stop());
  });

  cleanup(() => {
    stop();
    disposed = true;
  });

  return { available, state, level, heard, heardPast, start, stop, toggle };
}

export type VoiceConversation = ReturnType<typeof createVoiceConversation>;
