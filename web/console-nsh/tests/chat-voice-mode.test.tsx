// The voice mode in the Console itself, on a host and an agent the test plays: whose words the chat
// (pages/chat/chatController.ts) keeps on the screen through a conversation, and which of them are
// old. tests/voice-mode.test.tsx has how the mode shows them, on a fixture that says itself which
// are old; tests/voice-conversation.test.tsx has the turns.
import { expect, test, type App } from "nsh/test";
import { followReply, NOTHING_REPLIED } from "../components/chat/voiceConversation";
import { openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const USER = "voice-mode-user-words";
const AGENT = "voice-mode-agent-words";

/** A topic in which a conversation can be held; the person says `heard` one after the other. */
async function openTalk(heard: string[]) {
  // Each message's task; without `output` or `error` it runs on.
  const tasks: { id: string; task: string; output?: string; error?: string }[] = [];
  const said = [...heard];
  const taskOf = ({ id, task, output, error }: (typeof tasks)[number]) => ({
    id,
    task,
    topic_id: "topic-1",
    created_at: NOW,
    started_at: NOW,
    ...(error ? { status: "failed", finished_at: NOW, error } : output ? { status: "done", finished_at: NOW, result: { final: { output } } } : { status: "running" }),
  });
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    clock: true,
    reducedMotion: true,
    features: ["pickFile", "saveFile", "voiceRecord", "voiceLevel", "audioPlay"],
    host: {
      "morph.voice.support": "",
      "morph.voice.start": { ok: true, echoCancelled: true },
      "morph.voice.stop": { id: "rec-1", name: "voice.webm", size: 1200, type: "audio/webm", preview: "" },
      "morph.voice.cancel": null,
      "morph.file.upload": () => ({ ok: true, status: 200, statusText: "OK", body: JSON.stringify({ text: said.shift() ?? "" }) }),
      "morph.file.release": null,
      "morph.audio.play": { ok: true },
      "morph.audio.stop": null,
    },
    api: {
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Voice", created_at: NOW, updated_at: NOW }] } },
      "GET /proxy:/tasks": () => ({ body: { items: tasks.map(taskOf).reverse() } }),
      "GET /proxy:/voice/transcribe": { body: { available: true, profile: "ears", model: "hears" } },
      "GET /proxy:/voice/speech": { body: { available: true, profile: "voice", model: "speaks" } },
      "POST /proxy:/voice/speech": { body: { audio: "c3BlZWNo", mime_type: "audio/wav" } },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        tasks.push({ id: `task-${tasks.length + 1}`, task: request.json.task });
        return { body: { id: tasks.at(-1)!.id, status: "queued", topic_id: "topic-1" } };
      },
    },
    otherwise: (request) => {
      const task = tasks.find(({ id }) => request.uri?.split("?")[0] === `/tasks/${id}`);
      return task && { body: taskOf(task) };
    },
  });
  /** The microphone at `level` for `ms`. */
  const mic = async (level: number, ms: number) => {
    for (let passed = 0; passed < ms; passed += 100) {
      await app.clock!.runFor(100);
      await app.host.send("morph.voice.level", { level });
    }
  };
  /** Time goes on until the mode says `status`. */
  const until = async (status: string) => {
    for (let i = 0; i < 60 && app.count(`id:voice-mode >> text:${status}`) === 0; i += 1) await app.clock!.runFor(100);
    expect(app.count(`id:voice-mode >> text:${status}`)).toBe(1);
  };
  await app.waitFor("id:chat-composer-talk");
  await app.press("id:chat-composer-talk");
  await app.waitFor("id:voice-mode");
  await until("LISTENING");
  return { app, tasks, mic, until };
}

/** How `side` says `text`: "full", "faded" (old); "" when it does not say it. */
const says = (app: App, side: string, text: string) =>
  ["full", "faded"].filter((look) => app.count(`id:${side} >> text:${text}`) === 1 && app.count(`id:${side}.${look}`) === 1).join(",");

test("the Console keeps both sides' last words through the turns, and dims the ones that are old", async () => {
  const { app, tasks, mic, until } = await openTalk(["What is on today?", "And tomorrow?", "Cancel it"]);
  await mic(0.01, 300);
  await mic(0.4, 500);
  await mic(0.01, 1000);
  await until("THINKING");
  expect(tasks.map(({ task }) => task)).toEqual(["What is on today?"]);
  expect(says(app, USER, "What is on today?")).toBe("full");

  // Answered, said aloud, and listening again: both stay as they are.
  tasks[0].output = "It is ten past nine.";
  await until("LISTENING");
  const both = () => [says(app, USER, "What is on today?"), says(app, AGENT, "It is ten past nine.")];
  expect(both()).toEqual(["full", "full"]);

  // They speak again: what they said before is old, the answer to it is not.
  await mic(0.4, 500);
  await until("HEARING YOU");
  expect(both()).toEqual(["faded", "full"]);

  // Understood: their new words stand in place of the old, and now the answer is the old one, until
  // there is another.
  await mic(0.01, 1000);
  await until("THINKING");
  expect([says(app, USER, "And tomorrow?"), ...both()]).toEqual(["full", "", "faded"]);
  await app.clock!.runFor(3000);
  expect(says(app, AGENT, "It is ten past nine.")).toBe("faded");
  tasks[1].output = "Nothing yet.";
  await until("LISTENING");
  expect([says(app, USER, "And tomorrow?"), says(app, AGENT, "Nothing yet."), says(app, AGENT, "It is ten past nine.")]).toEqual(["full", "full", ""]);

  // A reply that fails has no words: the last ones stay, and stay old.
  await mic(0.4, 500);
  await mic(0.01, 1000);
  await until("THINKING");
  tasks[2].error = "the model is unreachable";
  await until("LISTENING");
  expect([says(app, USER, "Cancel it"), says(app, AGENT, "Nothing yet.")]).toEqual(["full", "faded"]);

  // A new conversation begins without any.
  await app.press("id:voice-mode-end");
  await app.waitFor("id:voice-mode", { state: "gone" });
  await app.clock!.runFor(1000);
  await app.press("id:chat-composer-talk");
  await until("LISTENING");
  expect([says(app, USER, "Cancel it"), says(app, AGENT, "Nothing yet.")]).toEqual(["", ""]);
});

test("a reply that grows is one turn; one that begins anew, or answers the next thing said, is another", () => {
  const reply = (text: string, failed = false) => ({ text, done: failed, failed });
  const first = followReply(NOTHING_REPLIED, reply("Let me"), 1);
  expect([first.words, first.turn, first.utterance]).toEqual(["Let me", 1, 1]);
  const grown = followReply(first, reply("Let me **look**"), 1);
  expect([grown.words, grown.turn]).toEqual(["Let me look", 1]);
  // The poll beside its stream is a little behind: nothing is taken back.
  expect(followReply(grown, reply("Let me"), 1)).toBe(grown);

  // The step called tools: its text is taken back and its words stay, until the reply has its own.
  const taken = followReply(grown, reply(""), 1);
  expect([taken.words, taken.turn]).toEqual(["Let me look", 1]);
  const anew = followReply(taken, reply("Let me look: it is sunny."), 1);
  expect([anew.words, anew.turn]).toEqual(["Let me look: it is sunny.", 2]);

  // The next thing said has no reply yet, one without words to read, or a failed one: the last stays,
  // and stays the answer to what was said before.
  for (const none of [null, reply(""), reply("```\ncode only\n```"), reply("the model is unreachable", true)]) {
    expect([followReply(anew, none, 2).words, followReply(anew, none, 2).utterance]).toEqual([anew.words, 1]);
  }
  // The same words again are another turn.
  const next = followReply(anew, reply("Let me look: it is sunny."), 2);
  expect([next.turn, next.utterance]).toEqual([3, 2]);
});
