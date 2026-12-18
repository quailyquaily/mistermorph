// Voice mode on the chat page (docs/feat/feat_20261218_console_composer_voice_mode.md): with
// Composer mode set to Voice on this device (`mistermorph.composerMode`), an agent that transcribes
// and a device that records, an empty composer is the speak bar. The words go into the draft and
// nothing is sent by them; the page's own focus (after a send, on opening a topic) goes to the bar
// and never brings the field back. Without the route, or where the device cannot record, the
// composer is the text one and the saved choice is left as it is.
// tests/chat-composer-speak.test.tsx has the composer's own states.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { SPEAK_GUARD_MS } from "../components/chat/ChatComposer";
import { openConsole, type ApiHandler, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = {
  body: {
    items: [
      { id: "topic-1", title: "Voice", created_at: NOW, updated_at: NOW },
      { id: "topic-2", title: "Other", created_at: NOW, updated_at: NOW },
    ],
  },
};
const EMPTY = { body: { items: [] } };
const CHAT: Record<string, ApiHandler> = { "GET /proxy:/topics": TOPICS, "GET /proxy:/tasks": EMPTY, "GET /proxy:/todo/tasks": EMPTY };
const READY = { body: { available: true, profile: "ears", model: "gpt-4o-mini-transcribe" } };
const UNSET = { body: { available: false } };
const VOICE = { "mistermorph.composerMode": "voice" };
const RECORDING = { id: "rec-1", name: "voice.webm", size: 1200, type: "audio/webm", preview: "" };
const SAID = (text: string) => ({ ok: true, status: 200, statusText: "OK", body: JSON.stringify({ text }) });

const BAR = "id:chat-composer-speak";
const INPUT = "id:chat-composer-input";
const KEYBOARD = "id:chat-composer-keyboard";

/** A host that records, as host.js does in a browser. */
function recordingHost(overrides: Record<string, unknown> = {}) {
  return {
    "morph.voice.support": "",
    "morph.voice.start": { ok: true },
    "morph.voice.stop": RECORDING,
    "morph.voice.cancel": null,
    "morph.file.upload": () => SAID("book a table"),
    "morph.file.release": null,
    ...overrides,
  };
}

interface Options {
  route?: ApiHandler;
  kv?: Record<string, string>;
  host?: Record<string, unknown>;
  api?: Record<string, ApiHandler>;
  location?: string;
  width?: number;
}

async function openChat(options: Options = {}) {
  const opened = await openConsole({
    location: options.location ?? "/e/default/chat/topic-1",
    width: options.width,
    kv: options.kv ?? VOICE,
    features: ["pickFile", "saveFile", "voiceRecord", "voicePreview"],
    host: recordingHost(options.host),
    api: { ...CHAT, "GET /proxy:/voice/transcribe": options.route ?? READY, ...(options.api || {}) },
  });
  return opened;
}

const named = (app: App, name: string) => app.host.calls().filter((call) => call.name === name);
const posts = (calls: ApiRequest[]) => calls.filter((call) => call.method === "POST" && String(call.uri || "").split("?")[0] === "/tasks");
/** What the device was told to keep for the composer's mode: nothing, on a fallback. */
const modeWrites = (app: App) => named(app, "morph.kv.set").filter((call) => (call.data as any)?.key === "mistermorph.composerMode");
const barFocused = (app: App) => app.count("id:chat-composer-speak-focused") === 1;
const surface = (app: App) => `${app.count(BAR) ? "bar" : ""}${app.count(INPUT) ? "field" : ""}`;
/** A key typed lands in the field only while it has the focus. */
async function keyLands(app: App) {
  const before = app.count(INPUT) ? (app.value(INPUT) ?? "") : null;
  await app.keyboard.press("`");
  await app.wait(40);
  if (!app.count(INPUT)) return false;
  const after = app.value(INPUT) ?? "";
  if (before === null || after === before) return false;
  await app.keyboard.press("backspace");
  await app.waitUntil(() => (app.value(INPUT) ?? "") === before);
  return true;
}
const settle = (app: App) => app.wait(SPEAK_GUARD_MS + 50);

test("in Voice mode the empty composer is the speak bar: a tap records, a tap transcribes, the words fill the draft and no task is posted", async () => {
  const { app, calls } = await openChat();
  await app.waitFor(BAR);
  expect(surface(app)).toBe("bar");
  // Opening the topic opened no microphone.
  expect(named(app, "morph.voice.start")).toHaveLength(0);
  await settle(app);
  expect(named(app, "morph.voice.start")).toHaveLength(0);

  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.recording");
  expect(named(app, "morph.voice.start")).toHaveLength(1);
  // The time and the discard are in the bar: no strip above it.
  expect(app.count("id:chat-composer-voice-strip")).toBe(0);
  expect(app.count("label:Discard recording")).toBe(1);
  await app.press("label:Stop and transcribe");
  await app.waitUntil(() => app.count(INPUT) === 1 && app.value(INPUT) === "book a table");
  // The draft waits to be read: with it the composer is the text one, the mic back beside Send.
  expect(surface(app)).toBe("field");
  expect([app.count(KEYBOARD), app.count("id:chat-composer-voice"), app.count("id:chat-composer-send")]).toEqual([0, 1, 1]);
  await app.wait(300);
  expect(posts(calls)).toHaveLength(0);
  // On a desktop the field has the focus with the words, so Enter sends.
  expect(await keyLands(app)).toBe(true);
  // The choice was read, never written.
  expect(modeWrites(app)).toHaveLength(0);
});

test("after a send on a desktop the bar is back with the focus, and the field does not return", async () => {
  const { app, calls } = await openChat({
    api: {
      "POST /proxy:/tasks": { body: { id: "task-1", status: "queued", topic_id: "topic-1" } },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", status: "done", topic_id: "topic-1", result: { final: { output: "Booked." } } } },
    },
  });
  await app.waitFor(BAR);
  await settle(app);
  await app.press(BAR);
  await app.press("label:Stop and transcribe");
  await app.waitUntil(() => app.count(INPUT) === 1 && app.value(INPUT) === "book a table");
  // The person checks the words and sends them: manually, with Enter, pressed twice as it happens.
  await app.submit(INPUT);
  await app.keyboard.press("enter");
  await app.waitUntil(() => posts(calls).length === 1);
  expect(posts(calls)[0].json).toMatchObject({ task: "book a table", topic_id: "topic-1" });
  await app.waitFor(BAR);
  await app.waitUntil(() => barFocused(app));
  await app.wait(400);
  expect([surface(app), barFocused(app)]).toEqual(["bar", true]);
  expect(await keyLands(app)).toBe(false);
  expect(surface(app)).toBe("bar");
  // Neither the focus by itself nor the second Enter recorded anything, or sent anything more.
  expect(named(app, "morph.voice.start")).toHaveLength(1);
  expect(app.count("id:chat-composer-speak-state.idle")).toBe(1);
  expect(posts(calls)).toHaveLength(1);
});

test("cancelling a sent-message edit returns to the focused speak bar, even after clearing the edit box", async () => {
  const { app } = await openChat({
    api: {
      "GET /proxy:/tasks": {
        body: {
          items: [
            {
              id: "task-1",
              topic_id: "topic-1",
              status: "done",
              task: "book a table",
              created_at: NOW,
              updated_at: NOW,
              result: { final: { output: "Booked." } },
            },
          ],
        },
      },
    },
  });
  await app.waitFor(BAR);
  await app.waitFor("id:chat-edit");
  await app.press("id:chat-edit");
  await app.waitFor("id:chat-composer-edit-quote");
  await app.waitFor(INPUT);
  expect(app.value(INPUT)).toBe("book a table");
  await app.clear(INPUT);
  await app.press("id:chat-composer-edit-cancel");
  await app.waitFor(BAR);
  await app.waitUntil(() => barFocused(app));
  expect([surface(app), barFocused(app)]).toEqual(["bar", true]);
  expect(await keyLands(app)).toBe(false);
  expect(named(app, "morph.voice.start")).toHaveLength(0);
});

test("the keyboard button and the composer shortcut open the field; left empty and alone, it gives way to the bar", async () => {
  const { app } = await openChat();
  await app.waitFor(BAR);
  await app.press(KEYBOARD);
  await app.waitFor(INPUT);
  expect(await keyLands(app)).toBe(true);
  expect(named(app, "morph.voice.start")).toHaveLength(0);
  // Another topic: the typing was the one before's.
  await app.press("text:Other");
  await app.waitFor(BAR);
  await app.wait(300);
  expect(surface(app)).toBe("bar");
  // The shortcut asks for the field too.
  await app.keyboard.press("mod+i");
  await app.waitFor(INPUT);
  expect(await keyLands(app)).toBe(true);
});

test("a late answer about transcription replaces an untouched field, focus and all, but not one typed in", async () => {
  const late = { ...READY, delay: 900 };
  // Untouched: the page focused it by itself as the topic opened.
  const untouched = await openChat({ route: late });
  await untouched.app.waitFor(INPUT);
  expect(surface(untouched.app)).toBe("field");
  await untouched.app.waitFor(BAR, { timeout: 4000 });
  await untouched.app.waitUntil(() => barFocused(untouched.app));
  expect(surface(untouched.app)).toBe("bar");
  expect(await keyLands(untouched.app)).toBe(false);

  // Typed in, and emptied again: the person is at the field, and it stays.
  const typed = await openChat({ route: late });
  await typed.app.waitFor(INPUT);
  await typed.app.type(INPUT, "h");
  await typed.app.clear(INPUT);
  // The mic shows once the answer has come.
  await typed.app.waitFor("id:chat-composer-voice", { timeout: 4000 });
  await typed.app.wait(300);
  expect(surface(typed.app)).toBe("field");
  expect(await keyLands(typed.app)).toBe(true);
});

for (const [name, options] of [
  ["no transcription route", { route: UNSET }],
  ["a failed route check", { route: { status: 500, body: { error: "boom" } } }],
  ["an insecure page", { host: { "morph.voice.support": "insecure" } }],
  ["a browser without a recorder", { host: { "morph.voice.support": "unsupported" } }],
  ["a desktop without a recorder program", { host: { "morph.voice.support": "recorder" } }],
  ["a device without a microphone", { host: { "morph.voice.support": "no_mic" } }],
] as [string, Options][]) {
  test(`${name}: the composer is the text one, and the saved choice stays Voice`, async () => {
    const { app } = await openChat(options);
    await app.waitFor(INPUT);
    // Past the route's answer and the host's.
    await app.wait(500);
    expect(surface(app)).toBe("field");
    expect(app.count(KEYBOARD)).toBe(0);
    // The mic is as today: none without a route, and one that explains itself where the device cannot record.
    expect(app.count("id:chat-composer-voice")).toBe(options.host ? 1 : 0);
    expect(modeWrites(app)).toHaveLength(0);
    // Settings still shows what was chosen.
    const settings = await openConsole({ location: "/e/default/settings/general", kv: VOICE });
    await settings.app.waitFor("id:settings-composer-mode-row");
    expect(settings.app.shows("id:settings-composer-mode-row >> text:/^Voice$/")).toBe(true);
  });
}

test("Text mode is today's composer, whatever the agent and the device can do", async () => {
  for (const kv of [{}, { "mistermorph.composerMode": "text" }, { "mistermorph.composerMode": "speech" }] as Record<string, string>[]) {
    const { app } = await openChat({ kv });
    await app.waitFor("id:chat-composer-voice");
    await app.wait(300);
    expect(surface(app)).toBe("field");
    expect(app.count(KEYBOARD)).toBe(0);
  }
});

test("another topic discards the recording, and its bar is idle", async () => {
  const { app, calls } = await openChat();
  await app.waitFor(BAR);
  await settle(app);
  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.recording");
  await app.press("text:Other");
  await app.waitFor("id:chat-composer-speak-state.idle");
  expect(named(app, "morph.voice.cancel").length).toBeGreaterThan(0);
  expect(named(app, "morph.file.upload")).toHaveLength(0);
  expect(surface(app)).toBe("bar");
  await app.wait(300);
  expect(posts(calls)).toHaveLength(0);
});

test("a route that goes away while it records does not interrupt the recording", async () => {
  let ready = true;
  const { app } = await openChat({ route: () => (ready ? READY : UNSET) });
  await app.waitFor(BAR);
  await settle(app);
  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.recording");
  // The app comes back to the front and asks again: the route is gone.
  ready = false;
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.wait(300);
  expect(app.count("id:chat-composer-speak-state.recording")).toBe(1);
  await app.press("label:Stop and transcribe");
  await app.waitUntil(() => app.count(INPUT) === 1 && app.value(INPUT) === "book a table");
});

/* ---------- the phone ---------- */

/** The Android app's native part, as the APK's MorphApplication answers it. */
function nativeHost() {
  return {
    "morph.voice.support": "",
    "morph.voice.start": { ok: true },
    "morph.voice.stop": { id: "voice-1", name: "voice.m4a", size: 2048, type: "audio/mp4", preview: "" },
    "morph.voice.cancel": null,
    "morph.voice.upload": () => SAID("book a table"),
    "morph.voice.release": null,
  };
}

async function openPhone(location: string, kv: Record<string, string> = VOICE) {
  return openConsole({
    platform: "android",
    location,
    kv,
    host: nativeHost(),
    api: { ...CHAT, "GET /proxy:/llm/profiles": EMPTY, "GET /proxy:/voice/transcribe": READY },
  });
}

test("on a phone the words go into the draft without focusing the field, and the narrow bar says Stop", async () => {
  const { app, calls } = await openPhone("/e/default/chat/topic-1");
  await app.waitFor(BAR);
  await settle(app);
  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.recording");
  expect(app.shows(`${BAR} >> text:/^Stop$/`)).toBe(true);
  await app.press("label:Stop and transcribe");
  await app.waitUntil(() => app.count(INPUT) === 1 && app.value(INPUT) === "book a table");
  await app.wait(300);
  // The keyboard stays down: no key lands in the field.
  expect(await keyLands(app)).toBe(false);
  expect(app.value(INPUT)).toBe("book a table");
  expect(posts(calls)).toHaveLength(0);
});

test("on a phone a new topic in Voice mode opens with the bar and raises no keyboard; in Text mode it still focuses the field", async () => {
  const voice = await openPhone("/e/default/chat");
  await voice.app.waitFor("id:chat-topic-new-fab");
  await voice.app.wait(600);
  await voice.app.press("id:chat-topic-new-fab");
  await voice.app.waitFor(BAR);
  await voice.app.waitFor("id:chat-topic-sidebar", { state: "gone" });
  await voice.app.wait(400);
  expect(surface(voice.app)).toBe("bar");
  expect(await keyLands(voice.app)).toBe(false);
  expect(surface(voice.app)).toBe("bar");
  expect(voice.app.host.calls().filter((call) => call.name === "morph.voice.start")).toHaveLength(0);

  const text = await openPhone("/e/default/chat", {});
  await text.app.waitFor("id:chat-topic-new-fab");
  await text.app.wait(600);
  await text.app.press("id:chat-topic-new-fab");
  await text.app.waitFor(INPUT);
  await text.app.waitFor("id:chat-topic-sidebar", { state: "gone" });
  await text.app.wait(400);
  expect(await keyLands(text.app)).toBe(true);
});
