// A voice conversation (components/chat/voiceConversation.ts) on a recorder, a speaker and an agent
// the test plays: it hears the person begin and stop from the microphone's level, sends what they
// said, reads the reply aloud piece by piece while it is written, and listens again.
import { expect, test } from "nsh/test";
import { effect, signal, untracked } from "nsh";
import type { PickedFile } from "../lib/platform";
import {
  createVoiceConversation,
  type ConversationPlayer,
  type ConversationRecorder,
  type ConversationReply,
  type VoiceConversation,
} from "../components/chat/voiceConversation";
import { clipOf } from "./wavClip";

const settle = async () => {
  for (let i = 0; i < 8; i += 1) await new Promise((resolve) => setTimeout(resolve, 0));
};

interface SetupOptions {
  heard?: string[];
  levels?: boolean;
  newTopic?: boolean;
  /** Whether the host keeps its own speaker out of the recordings it starts, one after the other; all do without. */
  echoCancelled?: boolean[];
  /** How loud each clip is (`clipOf`); without, a clip says nothing of its loudness. */
  sound?: [ms: number, loud: number][];
}

function setup(options: SetupOptions = {}) {
  const log: string[] = [];
  const heard = options.heard ?? ["what time is it"];
  let onLevel: (level: number) => void = () => {};
  let onEnded: (ended: { reason: string; message: string }) => void = () => {};
  let clock = 1000;
  let recordings = 0;
  let starts = 0;
  const recorder: ConversationRecorder = {
    available: () => true,
    levels: () => options.levels !== false,
    start: async (args) => {
      log.push(`start${args.level ? " level" : ""}`);
      const cancelled = options.echoCancelled ?? [true];
      const echoCancelled = cancelled[Math.min(starts, cancelled.length - 1)];
      starts += 1;
      return { ok: true, echoCancelled };
    },
    stop: async () => {
      log.push("stop");
      recordings += 1;
      return { id: `rec-${recordings}`, name: "voice.webm", size: 10, type: "audio/webm", preview: "" } as PickedFile;
    },
    cancel: () => log.push("cancel"),
    onLevel: (listener) => {
      onLevel = listener;
      return () => {};
    },
    onEnded: (listener) => {
      onEnded = listener;
      return () => {};
    },
  };
  // What a clip says, by its data.
  const spoken = new Map<string, string>();
  // Clips end when the test says so.
  const playing: { clip: string; end: (answer?: { ok: boolean; error?: string }) => void }[] = [];
  const player: ConversationPlayer = {
    available: () => true,
    play: (clip) =>
      new Promise((resolve) => {
        const words = spoken.get(clip.data) ?? clip.data;
        log.push(`play ${words}`);
        playing.push({ clip: words, end: (answer = { ok: true }) => resolve(answer) });
      }),
    stop: () => {
      log.push("player stop");
      for (const item of playing.splice(0)) item.end({ ok: false, error: "stopped" });
    },
  };
  const reply = signal<ConversationReply | null>(null);
  const scope = signal("ep\ntopic");
  const errors: { code: string; message?: string }[] = [];
  const sent: string[] = [];
  let talk!: VoiceConversation;
  effect(() => {
    untracked(() => {
      talk = createVoiceConversation({
        recorder,
        player,
        now: () => clock,
        endpointRef: () => "ep",
        scope: () => scope(),
        canConverse: async () => true,
        transcribe: async (_ref, file) => {
          log.push(`transcribe ${file.id}`);
          return heard.shift() ?? "";
        },
        release: (file) => log.push(`release ${file.id}`),
        speak: async (_ref, text) => {
          log.push(`speak ${text}`);
          // Each clip is another file: the silence at its end is its own.
          const data = options.sound ? clipOf([...options.sound, [spoken.size + 1, 0]]) : text;
          spoken.set(data, text);
          return { data, type: "audio/wav" };
        },
        send: async (text) => {
          sent.push(text);
          reply.set(null);
          // The first message of a new topic gives the topic its id.
          if (options.newTopic && scope() === "ep\ntopic") scope.set("ep\ntopic-made");
          return true;
        },
        reply: () => reply(),
        onError: (error) => errors.push(error),
      });
    });
  });
  /** The microphone at `level`, or at each of several in turn, for `ms`, a tenth of a second at a time. */
  const mic = (level: number | number[], ms: number) => {
    const levels = [level].flat();
    for (let passed = 0; passed <= ms; passed += 100) {
      clock += 100;
      onLevel(levels[(passed / 100) % levels.length]);
    }
  };
  /** The person says something and stops. */
  const say = async () => {
    mic(0.01, 300);
    mic(0.4, 600);
    mic(0.01, 900);
    await settle();
  };
  const endClip = async () => {
    playing.shift()!.end();
    await settle();
  };
  return { talk, log, mic, say, reply, scope, errors, sent, playing, endClip, hostEnds: (reason: string) => onEnded({ reason, message: "" }) };
}

test("a turn: heard from the level, sent, the reply read aloud, then it listens again", async () => {
  const t = setup();
  await settle();
  expect(t.talk.available()).toBe(true);
  expect(t.talk.state()).toBe("off");
  t.talk.toggle();
  expect(t.talk.state()).toBe("starting");
  await settle();
  expect(t.talk.state()).toBe("listening");
  expect(t.log).toEqual(["start level"]);

  // A short noise is not speech, nor is the room's hum.
  t.mic(0.01, 500);
  t.mic(0.4, 0);
  t.mic(0.01, 300);
  expect(t.talk.state()).toBe("listening");

  t.mic(0.4, 300);
  expect(t.talk.state()).toBe("hearing");
  // A breath between words does not end the turn; a pause does.
  t.mic(0.01, 300);
  t.mic(0.4, 300);
  expect(t.talk.state()).toBe("hearing");
  t.mic(0.01, 900);
  expect(t.talk.state()).toBe("transcribing");
  await settle();
  expect(t.sent).toEqual(["what time is it"]);
  expect(t.talk.state()).toBe("thinking");
  // The microphone opens again, for the person to cut in.
  expect(t.log.slice(1)).toEqual(["stop", "transcribe rec-1", "release rec-1", "start level"]);

  // The first sentence is said as soon as it is whole, before the reply is.
  t.reply.set({ text: "It is ten", done: false, failed: false });
  await settle();
  expect(t.playing.length).toBe(0);
  t.reply.set({ text: "It is ten past nine. Your next", done: false, failed: false });
  await settle();
  expect(t.talk.state()).toBe("speaking");
  expect(t.playing.map((p) => p.clip)).toEqual(["It is ten past nine."]);

  // The rest is fetched while the first plays, and played after it.
  t.reply.set({ text: "It is ten past nine. Your next meeting is at ten.", done: true, failed: false });
  await settle();
  expect(t.log.includes("speak Your next meeting is at ten.")).toBe(true);
  expect(t.playing.length).toBe(1);
  await t.endClip();
  expect(t.playing.map((p) => p.clip)).toEqual(["Your next meeting is at ten."]);
  expect(t.talk.state()).toBe("speaking");
  await t.endClip();
  expect(t.talk.state()).toBe("listening");
  expect(t.log.at(-1)).toBe("start level");
  expect(t.errors).toEqual([]);
});

test("nothing understood, a failed reply and a reply without words all go back to listening", async () => {
  const t = setup({ heard: ["", "first", "second"] });
  await settle();
  t.talk.start();
  await settle();
  await t.say();
  expect(t.sent).toEqual([]);
  expect(t.talk.state()).toBe("listening");

  await t.say();
  expect(t.sent).toEqual(["first"]);
  t.reply.set({ text: "the model is unreachable", done: true, failed: true });
  await settle();
  expect(t.talk.state()).toBe("listening");
  expect(t.log.some((line) => line.startsWith("speak"))).toBe(false);

  await t.say();
  t.reply.set({ text: "```\ncode only\n```", done: true, failed: false });
  await settle();
  expect(t.talk.state()).toBe("listening");
  expect(t.log.some((line) => line.startsWith("play"))).toBe(false);
});

/** The agent speaks: its reply, of a few sentences, is under way. */
async function speaking(heard: string[], options: SetupOptions = {}) {
  const t = setup({ heard, ...options });
  await settle();
  t.talk.start();
  await settle();
  await t.say();
  t.reply.set({ text: "A long answer begins. And goes on. And on.", done: true, failed: false });
  await settle();
  expect(t.talk.state()).toBe("speaking");
  return t;
}

test("the person cuts in by speaking for long enough, while the agent thinks and while it speaks", async () => {
  const t = setup({ heard: ["one", "two"] });
  await settle();
  t.talk.start();
  await settle();
  await t.say();
  expect(t.talk.state()).toBe("thinking");
  // A cough, and words with a break between them, are not enough.
  t.mic(0.4, 500);
  t.mic(0.01, 0);
  t.mic(0.4, 500);
  t.mic(0.01, 0);
  expect(t.talk.state()).toBe("thinking");
  t.mic(0.4, 800);
  await settle();
  expect([t.talk.state(), t.log.slice(-3)]).toEqual(["listening", ["player stop", "cancel", "start level"]]);

  // Nobody begins to in a piece's first moment, which is the speaker's.
  const s = await speaking(["go on"]);
  s.mic(0.01, 500);
  s.mic(0.4, 600);
  expect(s.talk.state()).toBe("speaking");
  s.mic(0.4, 200);
  await settle();
  expect(s.talk.state()).toBe("listening");
  expect(s.playing.length).toBe(0);
  // Nothing more of that reply is said.
  expect(s.log.filter((line) => line.startsWith("play ")).length).toBe(1);
  // They go on, and that is their next utterance.
  s.mic(0.4, 300);
  expect(s.talk.state()).toBe("hearing");
});

test("the agent's own voice in the microphone does not cut it off; where it did once, it does not again", async () => {
  // Heard from the start of the piece, the echo is known, and is never loud enough.
  const t = await speaking(["go on"]);
  t.mic(0.2, 300);
  t.mic(0.19, 5000);
  expect(t.talk.state()).toBe("speaking");
  // Somebody louder than that still cuts in.
  t.mic(0.5, 900);
  await settle();
  expect(t.talk.state()).toBe("listening");

  // An echo that is louder later on cuts in once. Nobody goes on speaking, so it was the speaker.
  const s = await speaking(["go on", "what else"]);
  s.mic(0.01, 500);
  s.mic(0.3, 900);
  await settle();
  expect(s.talk.state()).toBe("listening");
  s.mic(0.01, 1500);
  await s.say();
  s.reply.set({ text: "Another answer. And more.", done: true, failed: false });
  await settle();
  expect(s.talk.state()).toBe("speaking");
  s.mic(0.01, 500);
  s.mic(0.29, 3000);
  expect(s.talk.state()).toBe("speaking");
});

// A person's levels, as speech has them: no two syllables alike, and none so quiet that it is a break.
const VOICE = [0.34, 0.5, 0.22, 0.41, 0.29, 0.47, 0.2, 0.38];
/** The agent's voice, a steady one, and after the silence a clip opens with. */
const CLIP: SetupOptions["sound"] = [[9000, 0.6]];
const LATE_CLIP: SetupOptions["sound"] = [[500, 0], ...CLIP];
// What the clips say of their loudness: nothing, or that.
const CLIPS = [
  ["clips of an unknown loudness", undefined],
  ["WAV clips", CLIP],
] as const;

for (const [name, sound] of CLIPS) {
  test(`${name}: whoever is talking already when a piece starts cuts in, as they would have without it`, async () => {
    const reply = { text: "A long answer begins. And goes on. And on.", done: true, failed: false };
    const thinking = async () => {
      const t = setup({ heard: ["one"], sound });
      await settle();
      t.talk.start();
      await settle();
      await t.say();
      t.mic(0.01, 200);
      return t;
    };
    // Loud for 400 ms when it starts, and 400 ms over it.
    const t = await thinking();
    t.mic(VOICE, 300);
    t.reply.set(reply);
    await settle();
    expect(t.talk.state()).toBe("speaking");
    t.mic(VOICE, 200);
    expect(t.talk.state()).toBe("speaking");
    t.mic(VOICE, 0);
    await settle();
    expect(t.talk.state()).toBe("listening");

    // With a breath in the piece's first moment they begin anew, and it was not their voice that was measured there.
    const s = await thinking();
    s.mic(VOICE, 300);
    s.reply.set(reply);
    await settle();
    s.mic([0.31, 0.01, ...VOICE], 900);
    expect(s.talk.state()).toBe("speaking");
    s.mic(VOICE, 1100);
    await settle();
    expect(s.talk.state()).toBe("listening");

    // Somebody who begins with the piece itself waits for its first moment to be over.
    const u = await thinking();
    u.reply.set(reply);
    await settle();
    u.mic(VOICE, 600);
    expect(u.talk.state()).toBe("speaking");
    u.mic(VOICE, 1700);
    await settle();
    expect(u.talk.state()).toBe("listening");
  });

  test(`${name}: whoever cut in and then paused cuts in on the next replies just the same`, async () => {
    const t = await speaking(["one", "two", "three", "four"], { sound });
    // Three times: the last one after two pauses were taken for the speaker cutting in on itself.
    for (let turn = 0; turn < 3; turn += 1) {
      t.mic([0.01, 0.02], 1200);
      t.mic(VOICE, 600);
      expect(t.talk.state()).toBe("speaking");
      t.mic(VOICE, 0);
      await settle();
      expect(t.talk.state()).toBe("listening");
      // They think about what to say, for longer than the second in which they are expected to go on.
      t.mic(0.01, 1500);
      await t.say();
      t.reply.set({ text: "Another answer. And more.", done: true, failed: false });
      await settle();
      expect(t.talk.state()).toBe("speaking");
    }
  });
}

test("the agent's voice is measured from the first sound of its clip, not from when the clip was given to the speaker", async () => {
  // Half a second of silence, and the speaker a tenth late: nothing is heard of it until then.
  const t = await speaking(["go on"], { sound: LATE_CLIP });
  t.mic(0.01, 500);
  t.mic([0.15, 0.11, 0.16, 0.13], 5000);
  expect(t.talk.state()).toBe("speaking");
  // As loud as it was measured is no louder.
  t.mic(0.16, 2000);
  expect(t.talk.state()).toBe("speaking");
  // Nor does its end cut in on the next piece, or on the pause before it.
  await t.endClip();
  t.mic([0.14, 0.12], 200);
  t.mic(0.01, 300);
  t.mic([0.15, 0.11, 0.16, 0.13], 5000);
  expect(t.talk.state()).toBe("speaking");
  t.mic(VOICE, 900);
  await settle();
  expect(t.talk.state()).toBe("listening");
});

test("an echo too loud for a host that cancels it cuts the agent off twice, not again", async () => {
  const t = await speaking(["one", "two", "three"], { sound: LATE_CLIP });
  const ECHO = [0.31, 0.36, 0.28, 0.34];
  for (const cutsIn of [true, true, false]) {
    t.mic(0.01, 500);
    t.mic(ECHO, 3000);
    await settle();
    expect(t.talk.state()).toBe(cutsIn ? "listening" : "speaking");
    if (!cutsIn) break;
    // The speaker is silent, and nobody goes on.
    t.mic(0.01, 1500);
    await t.say();
    t.reply.set({ text: "Another answer. And more.", done: true, failed: false });
    await settle();
  }
  // Louder than that echo still cuts in.
  t.mic([0.6, 0.75, 0.55], 900);
  await settle();
  expect(t.talk.state()).toBe("listening");
});

test("on a host that does not cancel the speaker's echo nobody cuts in: the microphone is closed until it listens", async () => {
  const t = await speaking(["go on"], { echoCancelled: [false], sound: CLIP });
  expect(t.log.filter((line) => line === "start level").length).toBe(1);
  // Nor do levels that come all the same.
  t.mic(VOICE, 5000);
  await settle();
  expect(t.talk.state()).toBe("speaking");
  while (t.playing.length > 0) await t.endClip();
  expect(t.talk.state()).toBe("listening");
  expect(t.log.filter((line) => line === "start level").length).toBe(2);
  t.mic(VOICE, 300);
  expect(t.talk.state()).toBe("hearing");

  // A phone that went over to its plain microphone meanwhile: what it opened to hear them cut in is closed again.
  const s = await speaking(["go on"], { echoCancelled: [true, false], sound: CLIP });
  expect(s.log.filter((line) => line === "start level" || line === "cancel")).toEqual(["start level", "start level", "cancel"]);
  s.mic(VOICE, 5000);
  expect(s.talk.state()).toBe("speaking");
});

test("the microphone is let go with the conversation while the agent speaks, and the host taking it ends nothing then", async () => {
  const t = await speaking(["go on"]);
  t.talk.stop();
  expect(t.log.slice(-2)).toEqual(["cancel", "player stop"]);

  const s = await speaking(["go on"]);
  s.hostEnds("background");
  expect([s.talk.state(), s.errors]).toEqual(["speaking", []]);
  s.talk.stop();
  expect(s.log.at(-1)).toBe("player stop");
  expect(s.log.includes("cancel")).toBe(false);
});

test("a reply that begins anew is read from its start", async () => {
  const t = setup();
  await settle();
  t.talk.start();
  await settle();
  await t.say();
  t.reply.set({ text: "Let me look that up. One", done: false, failed: false });
  await settle();
  // The step called tools: its text goes, and the reply itself comes.
  t.reply.set({ text: "", done: false, failed: false });
  await settle();
  t.reply.set({ text: "It is sunny.", done: true, failed: false });
  await settle();
  await t.endClip();
  expect(t.playing.map((p) => p.clip)).toEqual(["It is sunny."]);
  await t.endClip();
  expect(t.talk.state()).toBe("listening");
});

test("it ends with the topic, by the toggle, and when the host lets go of the microphone", async () => {
  const t = setup();
  await settle();
  t.talk.start();
  await settle();
  t.scope.set("ep\nother");
  await settle();
  expect(t.talk.state()).toBe("off");
  expect(t.log.at(-1)).toBe("cancel");

  t.talk.start();
  await settle();
  t.hostEnds("background");
  expect(t.talk.state()).toBe("off");

  t.talk.toggle();
  await settle();
  await t.say();
  t.reply.set({ text: "Hello there. More", done: false, failed: false });
  await settle();
  t.talk.toggle();
  expect(t.talk.state()).toBe("off");
  expect(t.log.at(-1)).toBe("player stop");
  // A level that comes late is not heard.
  t.mic(0.5, 500);
  expect(t.talk.state()).toBe("off");
});

test("a recording nobody speaks into is started anew, and a host without levels offers nothing", async () => {
  const t = setup();
  await settle();
  t.talk.start();
  await settle();
  t.mic(0.01, 31000);
  await settle();
  expect(t.log).toEqual(["start level", "cancel", "start level"]);
  expect(t.talk.state()).toBe("listening");

  const none = setup({ levels: false });
  await settle();
  expect(none.talk.available()).toBe(false);
  none.talk.start();
  expect(none.talk.state()).toBe("off");
});

test("the first message of a new topic names the topic, and the conversation goes on in it", async () => {
  const t = setup({ newTopic: true });
  await settle();
  t.talk.start();
  await settle();
  await t.say();
  expect(t.scope()).toBe("ep\ntopic-made");
  expect(t.talk.state()).toBe("thinking");
  t.reply.set({ text: "Hello.", done: true, failed: false });
  await settle();
  expect(t.talk.state()).toBe("speaking");
  // Leaving that topic still ends it.
  t.scope.set("ep\nelsewhere");
  await settle();
  expect(t.talk.state()).toBe("off");
});
