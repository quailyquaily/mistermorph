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
// The microphone is closed while the agent thinks and speaks: it would hear the speaker. To cut in,
// the person taps (`interrupt`): the voice stops and it listens. A tap while they speak ends their
// turn at once instead of after the pause.
//
// The messages are the topic's own, so the conversation can be read afterwards, and typed into
// meanwhile. It is offered where the host records with levels and plays clips, and the agent has
// both routes; it ends when the topic or the agent changes, or the host lets go of the microphone.
import { cleanup, effect, locale, signal, untracked } from "nsh";
import { audioPlayback, hasFocus, isVisible, onVisibilityChange, voiceRecording, type PickedFile } from "../../lib/platform";
import { clipLevels } from "./clipLevels";
import { nextSpeech, PIECE_TARGET } from "./speakable";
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

export interface Clip {
  /** The audio file's bytes in base64. */
  data: string;
  type: string;
}

export type ConversationRecorder = Pick<typeof voiceRecording, "available" | "levels" | "start" | "stop" | "cancel" | "onLevel" | "onEnded">;
export type ConversationPlayer = typeof audioPlayback;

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
  // What the person last said, as it was sent.
  const heard = signal("");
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
    cleanup(onVisibilityChange(() => front.set(inFront())));
    trackTranscription({
      endpointRef: () => options.endpointRef(),
      active: () => front(),
      check: (ref) => options.canConverse(ref),
      ready: agentCan,
      disposed: () => disposed,
    });
    cleanup(recorder.onLevel((value) => hear(value)));
    // The host let go of the microphone by itself (the phone app left the foreground).
    cleanup(
      recorder.onEnded((ended) => {
        const current = untracked(state);
        if (disposed || (current !== "listening" && current !== "hearing" && current !== "starting")) return;
        stop(false);
        if (ended.reason === "error") options.onError({ code: "failed", message: ended.message });
      }),
    );
  }

  const live = (mine: number) => !disposed && mine === turn;

  /* ---------- the person's turn ---------- */

  async function listen() {
    const mine = ++turn;
    replying = false;
    clips = [];
    room = 0;
    loudMs = 0;
    quietMs = 0;
    heardMs = 0;
    listenedMs = 0;
    lastLevelAt = 0;
    level.set(0);
    // A recording started anew because nobody spoke is still listening; anything else opens it.
    if (untracked(state) !== "listening") state.set("starting");
    let started: { ok: boolean; error?: string; message?: string };
    try {
      started = await recorder.start({ preview: false, lang: locale() || "", level: true });
    } catch (error) {
      started = { ok: false, error: "failed", message: String((error as Error)?.message || "") };
    }
    if (!live(mine)) {
      // Given up while the microphone was being opened: it is let go.
      if (started.ok) recorder.cancel();
      return;
    }
    if (!started.ok) {
      stop(false);
      if (started.error !== "cancelled") options.onError({ code: String(started.error || "failed"), message: started.message });
      return;
    }
    state.set("listening");
  }

  function hear(value: number) {
    const current = untracked(state);
    if (current !== "listening" && current !== "hearing") return;
    const at = now();
    const dt = lastLevelAt ? Math.min(Math.max(at - lastLevelAt, 0), LEVEL_MS) : 0;
    lastLevelAt = at;
    const loud = Math.min(Math.max(Number(value) || 0, 0), 1);
    level.set(loud);
    listenedMs += dt;
    const threshold = Math.min(Math.max(LOUD_LEAST, room * LOUD_OVER_ROOM), LOUD_MOST);
    if (loud >= threshold) {
      loudMs += dt;
      quietMs = 0;
      if (current === "hearing") heardMs += dt;
      else if (loudMs >= BEGIN_MS) {
        heardMs = loudMs;
        state.set("hearing");
      }
    } else {
      quietMs += dt;
      // The room's own noise, learnt from what is heard while nobody speaks.
      room = room ? room * 0.9 + loud * 0.1 : loud;
      if (current === "listening") loudMs = 0;
    }
    if (current === "hearing" && (quietMs >= END_MS || listenedMs >= TURN_MAX_MS)) {
      void endTurn();
    } else if (current === "listening" && listenedMs >= IDLE_RESTART_MS) {
      // Nobody spoke: the recording is thrown away and a new one started.
      recorder.cancel();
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
    heard.set(text);
    state.set("thinking");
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
    if (!live(mine)) return;
    const landed = untracked(options.scope);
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
  function follow(data: string) {
    const { levels, stepMs } = clipLevels(data);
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
        const quiet = follow(clip.data);
        let played;
        try {
          played = await player.play(clip);
        } finally {
          quiet();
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
    heard.set("");
    void listen();
  }

  /** Ends the conversation. */
  function stop(letGo = true) {
    const current = untracked(state);
    if (current === "off") return;
    turn += 1;
    replying = false;
    clips = [];
    playing = false;
    if (letGo && (current === "starting" || current === "listening" || current === "hearing")) recorder.cancel();
    if (current === "speaking" || current === "thinking") player.stop();
    level.set(0);
    state.set("off");
  }

  /**
   * The person's tap on the conversation: while they speak, their turn ends now; while the agent
   * thinks or speaks, it is cut off and the conversation listens.
   */
  function interrupt() {
    const current = untracked(state);
    if (current === "hearing") {
      void endTurn();
    } else if (current === "thinking" || current === "speaking") {
      player.stop();
      void listen();
    }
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

  return { available, state, level, heard, start, stop: () => stop(), interrupt, toggle };
}

export type VoiceConversation = ReturnType<typeof createVoiceConversation>;
