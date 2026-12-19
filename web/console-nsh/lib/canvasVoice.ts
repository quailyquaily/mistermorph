// Host-proxied button-driven voice turns for a plugin canvas declaring `"capabilities": ["voice"]`
// (docs/feat/feat_20261215_plugin_canvas_voice_bridge.md).
//
// The page stays inside its sandbox (`connect-src 'none'`, no bearer token, no raw audio bytes over
// `postMessage`). When the person taps to speak, the host opens its microphone (`voiceRecording`)
// and forwards level ticks; when they tap to finish their turn, the host transcribes the recording,
// submits it into the active topic, watches the reply stream, slices sentences (`nextSpeech`),
// reads each piece aloud (`audioPlayback`), and streams the clip's loudness (`clipLevels`) back to
// the page for lip-sync.
//
// A page that only wants to hear how a voice goes (a pitch drill, a loudness meter) starts a
// listen-only recording (`voice_start` with `meter`): the levels come, with the pitch where the
// host tells it, and the recording is thrown away. It needs no transcription route.
import { locale, untracked } from "nsh";
import { clipLevels } from "../components/chat/clipLevels";
import { nextSpeech, PIECE_TARGET, speakable } from "../components/chat/speakable";
import type { ConversationReply } from "../components/chat/voiceConversation";
import { audioPlayback, voiceRecording, type PickedFile } from "./platform";
import type { CanvasVoiceError, CanvasVoiceEvent, CanvasVoiceHost, CanvasVoiceSnapshot, CanvasVoiceState } from "./pluginCanvas";

export type CanvasVoiceRecorder = Pick<typeof voiceRecording, "available" | "support" | "levels" | "start" | "stop" | "cancel" | "onLevel" | "onEnded"> &
  Partial<Pick<typeof voiceRecording, "pitches">>;
export type CanvasVoicePlayer = Pick<typeof audioPlayback, "available" | "play" | "stop">;

export interface CanvasVoiceClip {
  data: string;
  type: string;
}

export interface CanvasVoiceOptions {
  endpointRef: () => string;
  canTranscribe: (endpointRef: string) => Promise<boolean>;
  canSpeak: (endpointRef: string) => Promise<boolean>;
  transcribe: (endpointRef: string, file: PickedFile) => Promise<string>;
  release?: (file: PickedFile) => void;
  speak: (endpointRef: string, text: string) => Promise<CanvasVoiceClip>;
  /** Submits the transcribed utterance to the conversation and returns the reply's `taskId`, or "" when refused. */
  send: (text: string) => Promise<string>;
  /** Reads the live streaming reply for `taskId`, or null before the row appears. */
  reply: (taskId: string) => ConversationReply | null;
  /** Called right before opening the microphone so other mic consumers (dictation) can let go. */
  onBeforeRecord?: () => void;
  recorder?: CanvasVoiceRecorder;
  player?: CanvasVoicePlayer;
  /** Loudness tick interval while a clip plays (default 60 ms). */
  stepMs?: number;
}

interface QueuedPiece {
  text: string;
  clip: Promise<CanvasVoiceClip>;
}

export interface CanvasVoiceController extends CanvasVoiceHost {
  state: () => CanvasVoiceState;
  /** Call whenever conversation history rows update so streaming sentences are queued immediately. */
  notifyReply: () => void;
  dispose: () => void;
}

function isPermissionError(code: string) {
  const lower = code.toLowerCase();
  return lower.includes("permission") || lower === "notallowederror" || lower === "securityerror";
}

export function createCanvasVoiceController(options: CanvasVoiceOptions): CanvasVoiceController {
  const recorder = options.recorder ?? voiceRecording;
  const player = options.player ?? audioPlayback;
  const stepMs = options.stepMs ?? 60;

  let disposed = false;
  let state: CanvasVoiceState = "idle";
  let canRecord = false;
  let canSpeak = false;
  let canMeter = false;
  let canPitch = false;
  // The recording that runs is a listen-only one.
  let metering = false;
  let probedEndpoint = "";
  let probeSeq = 0;

  // Bumped whenever a turn is cancelled, shushed, replaced or disposed.
  let turnSeq = 0;
  let turnNumber = 0;
  let recording = false;
  let playing = false;
  let levelTimer: ReturnType<typeof setInterval> | null = null;

  // Active reply tracking for the turn currently in `thinking` or `speaking`.
  let activeTaskId = "";
  let activeSeq = 0;
  let takenChars = 0;
  let spokenSoFar = "";
  let queue: QueuedPiece[] = [];
  let draining = false;

  const listeners = new Set<{ onVoice: (event: CanvasVoiceEvent) => void; onError: (err: CanvasVoiceError) => void }>();

  function emitVoice(event: CanvasVoiceEvent) {
    if (disposed) return;
    for (const listener of listeners) listener.onVoice(event);
  }

  function emitError(err: CanvasVoiceError) {
    if (disposed) return;
    for (const listener of listeners) listener.onError(err);
  }

  function clearLevelTimer() {
    if (levelTimer) clearInterval(levelTimer);
    levelTimer = null;
  }

  function resetReplyTracking() {
    activeTaskId = "";
    takenChars = 0;
    spokenSoFar = "";
    queue = [];
    draining = false;
  }

  async function probeAvailability() {
    const endpointRef = String(untracked(options.endpointRef) || "").trim();
    if (!endpointRef || disposed) return;
    if (endpointRef === probedEndpoint) return;
    probedEndpoint = endpointRef;
    const seq = ++probeSeq;
    const [hostSupport, hears, speaks] = await Promise.all([
      recorder.available() ? recorder.support().catch(() => "unsupported") : Promise.resolve("unsupported"),
      recorder.available() ? options.canTranscribe(endpointRef).catch(() => false) : Promise.resolve(false),
      player.available() ? options.canSpeak(endpointRef).catch(() => false) : Promise.resolve(false),
    ]);
    if (disposed || seq !== probeSeq) return;
    const nextRecord = hostSupport === "" && hears === true;
    const nextSpeak = player.available() && speaks === true;
    const nextMeter = hostSupport === "" && recorder.levels();
    const nextPitch = nextMeter && recorder.pitches?.() === true;
    if (nextRecord !== canRecord || nextSpeak !== canSpeak || nextMeter !== canMeter || nextPitch !== canPitch) {
      canRecord = nextRecord;
      canSpeak = nextSpeak;
      canMeter = nextMeter;
      canPitch = nextPitch;
      emitVoice({ state, level: 0, can_record: canRecord, can_speak: canSpeak, can_meter: canMeter, can_pitch: canPitch });
    }
  }

  const offLevel = recorder.onLevel((raw, rawPitch) => {
    if (disposed || !recording || state !== "recording") return;
    const level = Math.max(0, Math.min(1, Number(raw) || 0));
    const pitch = Number(rawPitch);
    emitVoice({
      state: "recording",
      level,
      ...(canPitch && rawPitch !== undefined && Number.isFinite(pitch) ? { pitch: Math.max(0, Math.round(pitch * 10) / 10) } : {}),
      ...(metering ? { meter: true } : {}),
    });
  });

  const offEnded = recorder.onEnded((ended) => {
    if (disposed || !recording) return;
    recording = false;
    metering = false;
    turnSeq += 1;
    state = "idle";
    if (ended.reason === "error") emitError({ code: "unsupported", ...(ended.message ? { error: ended.message } : {}) });
    emitVoice({ state: "idle", level: 0 });
  });

  function stopPlaybackOnly() {
    clearLevelTimer();
    queue = [];
    draining = false;
    if (playing) {
      playing = false;
      player.stop();
    }
  }

  async function playClipWithLevels(seq: number, clip: CanvasVoiceClip, textForTurn: string, turn: number): Promise<boolean> {
    if (disposed || seq !== turnSeq) return false;
    state = "speaking";
    playing = true;
    clearLevelTimer();
    const measured = clipLevels(clip.data, stepMs);
    let stepIndex = 0;
    const firstLevel = measured.levels[0] ?? 0.25;
    emitVoice({
      state: "speaking",
      level: firstLevel,
      ...(turn ? { turn } : {}),
      ...(textForTurn ? { agent_text: textForTurn } : {}),
    });
    if (measured.levels.length > 1) {
      levelTimer = setInterval(() => {
        if (disposed || seq !== turnSeq || state !== "speaking") {
          clearLevelTimer();
          return;
        }
        stepIndex += 1;
        const level = stepIndex < measured.levels.length ? measured.levels[stepIndex] : 0;
        emitVoice({
          state: "speaking",
          level,
          ...(turn ? { turn } : {}),
        });
      }, measured.stepMs);
    }
    try {
      const outcome = await player.play(clip);
      clearLevelTimer();
      if (seq === turnSeq) playing = false;
      if (disposed || seq !== turnSeq) return false;
      if (!outcome.ok && outcome.error !== "stopped") {
        emitError({ code: "speech_failed", ...(outcome.error ? { error: outcome.error } : {}) });
        return false;
      }
      return outcome.ok;
    } catch (error) {
      clearLevelTimer();
      if (seq === turnSeq) playing = false;
      if (!disposed && seq === turnSeq) {
        emitError({ code: "speech_failed", error: (error as Error)?.message || "playback failed" });
      }
      return false;
    }
  }

  async function drainQueue(seq: number, turn: number) {
    if (draining) return;
    draining = true;
    try {
      while (!disposed && seq === turnSeq && queue.length > 0) {
        const piece = queue.shift()!;
        spokenSoFar = spokenSoFar ? `${spokenSoFar} ${piece.text}` : piece.text;
        let clip: CanvasVoiceClip;
        try {
          clip = await piece.clip;
        } catch (error) {
          if (disposed || seq !== turnSeq) return;
          emitError({ code: "speech_failed", error: (error as Error)?.message || "speech synthesis failed" });
          queue = [];
          break;
        }
        if (disposed || seq !== turnSeq) return;
        const ok = await playClipWithLevels(seq, clip, spokenSoFar, turn);
        if (!ok) break;
        // More text may have arrived while this clip played.
        pumpReply();
      }
    } finally {
      if (seq === turnSeq) {
        draining = false;
        const reply = activeTaskId ? options.reply(activeTaskId) : null;
        if (!disposed && queue.length === 0 && (!activeTaskId || reply?.done)) {
          const finalText = reply ? speakable(reply.text) : spokenSoFar;
          resetReplyTracking();
          state = "idle";
          emitVoice({
            state: "idle",
            level: 0,
            ...(turn ? { turn } : {}),
            ...(finalText ? { agent_text: finalText } : {}),
          });
        }
      }
    }
  }

  function pumpReply() {
    if (disposed || !activeTaskId || activeSeq !== turnSeq) return;
    const reply = options.reply(activeTaskId);
    if (!reply) return;
    if (reply.failed) {
      const turn = turnNumber;
      turnSeq += 1;
      stopPlaybackOnly();
      resetReplyTracking();
      state = "idle";
      emitError({ code: "send_failed", ...(reply.text ? { error: reply.text } : {}) });
      emitVoice({ state: "idle", level: 0, ...(turn ? { turn } : {}) });
      return;
    }

    if (!canSpeak) {
      if (reply.done) {
        const finalText = speakable(reply.text);
        const turn = turnNumber;
        resetReplyTracking();
        state = "idle";
        emitVoice({
          state: "idle",
          level: 0,
          turn,
          ...(finalText ? { agent_text: finalText } : {}),
        });
      }
      return;
    }

    const endpointRef = String(untracked(options.endpointRef) || "").trim();
    if (!endpointRef) return;

    while (true) {
      const least = draining || queue.length > 0 ? PIECE_TARGET : 0;
      const next = nextSpeech(reply.text, takenChars, reply.done, least);
      if (!next) break;
      takenChars = next.taken;
      if (!next.text) continue;
      queue.push({
        text: next.text,
        clip: options.speak(endpointRef, next.text),
      });
    }

    if (queue.length > 0 && !draining) {
      void drainQueue(activeSeq, turnNumber);
    } else if (reply.done && !draining && queue.length === 0) {
      const finalText = speakable(reply.text);
      const turn = turnNumber;
      resetReplyTracking();
      state = "idle";
      emitVoice({
        state: "idle",
        level: 0,
        turn,
        ...(finalText ? { agent_text: finalText } : {}),
      });
    }
  }

  async function startRecording(meter = false) {
    if (disposed) return;
    await probeAvailability();
    if (disposed) return;
    if (state === "speaking") {
      shush();
    } else if (state !== "idle") {
      emitError({ code: "busy" });
      return;
    }
    const endpointRef = String(untracked(options.endpointRef) || "").trim();
    if (!endpointRef || !recorder.available() || !(meter ? canMeter : canRecord)) {
      emitError({ code: "unsupported" });
      return;
    }
    options.onBeforeRecord?.();
    const seq = ++turnSeq;
    const lang = String(untracked(locale) || "en");
    const started = await recorder.start({
      preview: false,
      lang,
      level: recorder.levels(),
      ...(meter ? { levelOnly: true } : {}),
      ...(canPitch ? { pitch: true } : {}),
    });
    if (disposed || seq !== turnSeq) {
      if (started.ok) recorder.cancel();
      return;
    }
    if (!started.ok) {
      const errCode = String(started.error || "");
      emitError({
        code: isPermissionError(errCode) ? "permission" : "unsupported",
        ...(started.message || errCode ? { error: String(started.message || errCode) } : {}),
      });
      state = "idle";
      emitVoice({ state: "idle", level: 0 });
      return;
    }
    recording = true;
    metering = meter;
    state = "recording";
    emitVoice({ state: "recording", level: 0, ...(meter ? { meter: true } : {}) });
  }

  async function stopRecording(send: boolean) {
    if (disposed || !recording || state !== "recording") return;
    // A listen-only recording holds nothing to transcribe: stopping it lets go of it.
    if (metering) return cancelRecording();
    recording = false;
    const seq = ++turnSeq;
    state = "transcribing";
    emitVoice({ state: "transcribing", level: 0 });

    let file: PickedFile | null = null;
    try {
      file = await recorder.stop();
    } catch (error) {
      if (disposed || seq !== turnSeq) return;
      state = "idle";
      emitError({ code: "transcribe_failed", error: (error as Error)?.message || "recording stop failed" });
      emitVoice({ state: "idle", level: 0 });
      return;
    }
    if (disposed || seq !== turnSeq) {
      if (file) options.release?.(file);
      return;
    }
    if (!file) {
      state = "idle";
      emitVoice({ state: "idle", level: 0, empty: true });
      return;
    }

    const endpointRef = String(untracked(options.endpointRef) || "").trim();
    let transcript = "";
    try {
      transcript = String((await options.transcribe(endpointRef, file)) || "").trim();
    } catch (error) {
      if (!disposed && seq === turnSeq) {
        state = "idle";
        emitError({ code: "transcribe_failed", error: (error as Error)?.message || "transcription failed" });
        emitVoice({ state: "idle", level: 0 });
      }
      return;
    } finally {
      options.release?.(file);
    }

    if (disposed || seq !== turnSeq) return;
    if (!transcript) {
      state = "idle";
      emitVoice({ state: "idle", level: 0, empty: true });
      return;
    }
    if (!send) {
      state = "idle";
      emitVoice({ state: "idle", level: 0, user_text: transcript });
      return;
    }

    const turn = ++turnNumber;
    state = "thinking";
    emitVoice({ state: "thinking", level: 0, turn, user_text: transcript });

    let taskId = "";
    try {
      taskId = String((await options.send(transcript)) || "").trim();
    } catch (error) {
      if (!disposed && seq === turnSeq) {
        state = "idle";
        emitError({ code: "send_failed", error: (error as Error)?.message || "send failed" });
        emitVoice({ state: "idle", level: 0, turn });
      }
      return;
    }
    if (disposed || seq !== turnSeq) return;
    if (!taskId) {
      state = "idle";
      emitError({ code: "send_failed" });
      emitVoice({ state: "idle", level: 0, turn });
      return;
    }
    resetReplyTracking();
    activeTaskId = taskId;
    activeSeq = seq;
    emitVoice({ state: "thinking", level: 0, turn, user_text: transcript, task_id: taskId });
    pumpReply();
  }

  function cancelRecording() {
    if (disposed) return;
    if (!recording && state !== "recording") return;
    recording = false;
    metering = false;
    turnSeq += 1;
    recorder.cancel();
    state = "idle";
    emitVoice({ state: "idle", level: 0 });
  }

  function shush() {
    if (disposed) return;
    const wasActive = playing || draining || queue.length > 0 || state === "speaking";
    turnSeq += 1;
    stopPlaybackOnly();
    resetReplyTracking();
    if (wasActive) {
      state = "idle";
      emitVoice({ state: "idle", level: 0 });
    }
  }

  async function speakDirect(rawText: string) {
    if (disposed) return;
    await probeAvailability();
    if (disposed) return;
    if (state === "recording" || state === "transcribing" || state === "thinking") {
      emitError({ code: "busy" });
      return;
    }
    if (state === "speaking") stopPlaybackOnly();
    const clean = speakable(rawText);
    if (!clean) return;
    const endpointRef = String(untracked(options.endpointRef) || "").trim();
    if (!endpointRef || !canSpeak) {
      emitVoice({ state: "idle", level: 0, agent_text: clean });
      return;
    }
    const seq = ++turnSeq;
    let clip: CanvasVoiceClip;
    try {
      clip = await options.speak(endpointRef, clean);
    } catch (error) {
      if (!disposed && seq === turnSeq) {
        emitError({ code: "speech_failed", error: (error as Error)?.message || "speech synthesis failed" });
        state = "idle";
        emitVoice({ state: "idle", level: 0 });
      }
      return;
    }
    if (disposed || seq !== turnSeq) return;
    await playClipWithLevels(seq, clip, clean, turnNumber);
    if (!disposed && seq === turnSeq) {
      state = "idle";
      emitVoice({ state: "idle", level: 0, agent_text: clean });
    }
  }

  return {
    state: () => state,
    snapshot(): CanvasVoiceSnapshot {
      void probeAvailability();
      return {
        available: canRecord || canSpeak,
        can_record: canRecord,
        can_speak: canSpeak,
        can_meter: canMeter,
        can_pitch: canPitch,
        state,
      };
    },
    subscribe(onVoice, onError) {
      const entry = { onVoice, onError };
      listeners.add(entry);
      void probeAvailability();
      return () => {
        listeners.delete(entry);
      };
    },
    start(meter?: boolean) {
      void startRecording(meter === true);
    },
    stop(send: boolean) {
      void stopRecording(send);
    },
    cancel: cancelRecording,
    speak(text: string) {
      void speakDirect(text);
    },
    shush,
    notifyReply: pumpReply,
    dispose() {
      if (disposed) return;
      disposed = true;
      turnSeq += 1;
      if (recording) {
        recording = false;
        metering = false;
        recorder.cancel();
      }
      stopPlaybackOnly();
      resetReplyTracking();
      offLevel();
      offEnded();
      listeners.clear();
    },
  };
}
