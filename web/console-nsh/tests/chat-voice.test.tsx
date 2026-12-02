// Voice input. Where nsh-extra's Speech module recognizes speech (the iPhone app), the mic listens, the
// live words show while it does, and the final text goes into the draft; discarding throws it away.
// Where the host records instead (a browser, the desktop app), the agent transcribes the recording
// into the draft, spaced from the words typed there. Either way the mic shows only while the agent's
// transcription route is ready.
import { expect, open, test, type App } from "nsh/test";
import { insertSpaced } from "../components/chat/insertSpaced";
import { openConsole, type ApiHandler } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Voice", created_at: NOW, updated_at: NOW }] } };
const CHAT = { "GET /proxy:/topics": TOPICS, "GET /proxy:/tasks": { body: { items: [] } } };
const READY = { body: { available: true, profile: "ears", model: "gpt-4o-mini-transcribe" } };
const UNSET = { body: { available: false } };
// The user speaks (nsh-extra's headless recognizer, its fake since nsh 0.7): `text` is the whole
// transcript so far.
const hear = (app: App, text: string) => app.fake("nsh-extra/speech", "hear", [text]);

const RECORDING = { id: "rec-1", name: "voice.webm", size: 1200, type: "audio/webm", preview: "" };

// A host that records, as host.js does in a browser (or the desktop app, with `runtime: "desktop"`).
function recordingHost(overrides: Record<string, unknown> = {}) {
  return {
    "morph.voice.support": "",
    "morph.voice.start": { ok: true },
    "morph.voice.stop": RECORDING,
    "morph.voice.cancel": null,
    "morph.file.upload": (data: any) => {
      expect(data.field).toBe("audio");
      expect(String(data.url)).toContain("voice%2Ftranscribe");
      return { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ text: "book a table" }) };
    },
    "morph.file.release": null,
    ...overrides,
  };
}

async function openRecording(route: ApiHandler, options: { runtime?: "web" | "desktop"; features?: string[]; host?: Record<string, unknown> } = {}) {
  const opened = await openConsole({
    location: "/e/default/chat/topic-1",
    runtime: options.runtime,
    features: options.features ?? ["pickFile", "saveFile", "voiceRecord", "voicePreview"],
    host: recordingHost(options.host),
    api: { ...CHAT, "GET /proxy:/voice/transcribe": route },
  });
  await opened.app.waitFor("id:chat-composer-input");
  return opened;
}

const transcribeChecks = (calls: { uri?: string }[]) => calls.filter((call) => call.uri === "/voice/transcribe").length;

// Needs `"speech": true` in nsh.json's capabilities (the integrator adds it); until then the
// platform refuses the session, which the next test covers.
test("speaking fills the draft, and discarding keeps it as it was", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: { ...CHAT, "GET /proxy:/voice/transcribe": READY },
  });
  await app.waitFor("id:chat-composer-voice");
  await app.press("id:chat-composer-voice");
  await app.waitFor("id:chat-composer-voice-strip");
  await hear(app, "book a table");
  await app.waitFor("book a table");
  // Stopping ends the session with the words heard as its final text.
  await app.press("id:chat-composer-voice");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "book a table");
  await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  // The mic stays beside Send with a draft too. A discarded recording leaves the draft as it was.
  await app.clear("id:chat-composer-input");
  await app.waitFor("label:Voice input");
  await app.press("id:chat-composer-voice");
  await hear(app, "never mind");
  await app.press("label:Discard recording");
  await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  expect(app.value("id:chat-composer-input")).toBe("");
});

test("a voice input error says why: no secure connection, no recorder, blocked, refused on the phone, no microphone, busy", async () => {
  const { voiceErrorKey } = await import("../components/chat/voice");
  expect(voiceErrorKey({ code: "insecure" })).toBe("chat_composer_voice_insecure");
  expect(voiceErrorKey({ code: "unsupported" })).toBe("chat_composer_voice_unsupported");
  expect(voiceErrorKey({ code: "recorder" })).toBe("chat_composer_voice_recorder");
  expect(voiceErrorKey({ code: "NotAllowedError" })).toBe("chat_composer_voice_denied");
  expect(voiceErrorKey({ code: "not-allowed" })).toBe("chat_composer_voice_denied");
  expect(voiceErrorKey({ code: "permission-denied" })).toBe("chat_composer_voice_permission_denied");
  expect(voiceErrorKey({ code: "permission-blocked" })).toBe("chat_composer_voice_permission_blocked");
  expect(voiceErrorKey({ code: "no_mic" })).toBe("chat_composer_voice_no_mic");
  expect(voiceErrorKey({ code: "busy", message: "start failed" })).toBe("chat_composer_voice_mic_busy");
  expect(voiceErrorKey({ code: "NotFoundError" })).toBe("chat_composer_voice_no_mic");
  expect(voiceErrorKey({ code: "audio-capture" })).toBe("chat_composer_voice_no_mic");
  expect(voiceErrorKey({ code: "NotReadableError" })).toBe("chat_composer_voice_mic_busy");
  expect(voiceErrorKey({ code: "failed", message: "HTTP 502" })).toBe("chat_composer_voice_failed_detail");
  expect(voiceErrorKey({ code: "failed" })).toBe("chat_composer_voice_failed");
});

test("with a ready transcription route the mic is an icon button that records into the draft", async () => {
  const { app } = await openRecording(READY);
  await app.waitFor("id:chat-composer-voice");
  // Named for screen readers: the icon says nothing by itself.
  await app.press("label:Voice input");
  await app.waitFor("id:chat-composer-voice-strip");
  // The browser shows the words as it hears them, and the preview can be turned off.
  await app.waitFor("label:Hide live text");
  expect(app.host.calls().find((call) => call.name === "morph.voice.start")?.data).toMatchObject({ preview: true });
  await app.press("label:Stop and transcribe");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "book a table");
  await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  // The recording goes once it was sent.
  expect(app.host.calls().some((call) => call.name === "morph.file.release" && (call.data as any)?.id === "rec-1")).toBe(true);
  // A discarded recording is never sent (the draft emptied first).
  await app.clear("id:chat-composer-input");
  await app.press("label:Voice input");
  await app.waitFor("id:chat-composer-voice-strip");
  await app.press("label:Discard recording");
  await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  expect(app.host.calls().some((call) => call.name === "morph.voice.cancel")).toBe(true);
  expect(app.host.calls().filter((call) => call.name === "morph.file.upload").length).toBe(1);
  expect(app.value("id:chat-composer-input")).toBe("");
});

// The mic is there with a draft too (FT230): the words go in beside the ones typed, not glued to them.
test("dictating onto a typed draft puts a space between its words and the dictated ones", async () => {
  const { app } = await openRecording(READY);
  const dictate = async (expected: string) => {
    await app.press("label:Voice input");
    await app.waitFor("id:chat-composer-voice-strip");
    await app.press("label:Stop and transcribe");
    await app.waitUntil(() => app.value("id:chat-composer-input") === expected);
    await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  };
  await app.type("id:chat-composer-input", "please");
  await dictate("please book a table");
  // Again, onto what was dictated.
  await dictate("please book a table book a table");
  // A space typed already is the only one.
  await app.clear("id:chat-composer-input");
  await app.type("id:chat-composer-input", "please ");
  await dictate("please book a table");
  // An empty draft gets the words alone.
  await app.clear("id:chat-composer-input");
  await dictate("book a table");
});

for (const [draft, button, value] of [
  ["hello", "insert-world", "hello world"],
  ["hello ", "insert-world", "hello world"],
  ["你好", "insert-cjk", "你好世界"],
  ["./", "insert-world", "./world"],
  ["Call me.", "insert-world", "Call me. world"],
] as const) {
  test(`the composer's insertText after "${draft}" gives "${value}"`, async () => {
    const app = await open("./fixtures/voice-control-app.tsx", { width: 1200, height: 600, locale: "en-US" });
    // Typed, the caret is at the end.
    await app.type("id:chat-composer-input", draft);
    await app.press(`id:${button}`);
    await app.waitUntil(() => app.value("id:chat-composer-input") !== draft);
    expect(app.value("id:chat-composer-input")).toBe(value);
  });
}

// Headless `nsh test` ignores setSelection, so a caret inside the text is checked on what insertText
// runs for it.
for (const [name, text, start, end, words, value, caret] of [
  ["at the end of a word", "hello", 5, 5, "world", "hello world", 11],
  ["at the start of a word", "world", 0, 0, "hello", "hello world", 5],
  ["between two words, after the space", "hello there", 6, 6, "you", "hello you there", 9],
  ["between two words, before the space", "hello there", 5, 5, "you", "hello you there", 9],
  ["inside a word", "helloworld", 5, 5, "big", "hello big world", 9],
  ["over a selection", "say this now", 4, 8, "that", "say that now", 8],
  ["over a selection with its spaces", "say this now", 3, 9, "that", "say that now", 8],
  ["into nothing", "", 0, 0, "hello", "hello", 5],
  ["over the whole draft", "old", 0, 3, "new", "new", 3],
  ["after a line break", "hello\n", 6, 6, "world", "hello\nworld", 11],
  ["beside an ideographic space", "你\u3000", 2, 2, "world", "你\u3000world", 7],
  ["words with their own spaces", "ab", 1, 1, " and ", "a and b", 6],
  ["between CJK characters", "你好", 1, 1, "世界", "你世界好", 3],
  ["after a CJK character", "你好", 2, 2, "世界", "你好世界", 4],
  ["before a CJK character", "你好", 0, 0, "世界", "世界你好", 2],
  ["after full-width punctuation", "你好，", 3, 3, "世界", "你好，世界", 5],
  ["after kana", "こんにちは", 5, 5, "世界", "こんにちは世界", 7],
  ["CJK words after a Latin one", "hello", 5, 5, "世界", "hello 世界", 8],
  // Opening punctuation joins what follows it.
  ["after an opening bracket", "see (", 5, 5, "this", "see (this", 9],
  ["inside brackets", "see []", 5, 5, "this", "see [this]", 9],
  ["inside braces", "{}", 1, 1, "this", "{this}", 5],
  ["inside double quotes", 'say ""', 5, 5, "hi", 'say "hi"', 7],
  ["inside single quotes", "say ''", 5, 5, "hi", "say 'hi'", 7],
  ["inside backticks", "run ``", 5, 5, "ls", "run `ls`", 7],
  ["inside quotes in brackets", '("")', 2, 2, "hi", '("hi")', 4],
  ["inside curly quotes", "say “”", 5, 5, "hi", "say “hi”", 7],
  ["after a closing quote", '"hi"', 4, 4, "she", '"hi" she', 8],
  ["after a quoted sentence", '"Hi."', 5, 5, "she", '"Hi." she', 9],
  ["after a closing curly quote", "“hi”", 4, 4, "she", "“hi” she", 8],
  ["over what follows an apostrophe", "it's", 3, 4, "d", "it'd", 4],
  ["over what precedes an apostrophe", "it's", 0, 2, "that", "that's", 4],
  ["before an opening bracket", "(now)", 0, 0, "do", "do (now)", 2],
  // Closing and sentence punctuation joins what precedes it.
  ["before the full stop, after a word", "Call me.", 7, 7, "world", "Call me world.", 13],
  ["before the full stop, over a word", "Call me.", 5, 7, "them", "Call them.", 9],
  ["before a comma", "well, then", 4, 4, "now", "well now, then", 8],
  ["before an exclamation mark", "go!", 2, 2, "now", "go now!", 6],
  ["before a question mark", "go?", 2, 2, "now", "go now?", 6],
  ["before a colon", "note:", 4, 4, "this", "note this:", 9],
  ["before a semicolon", "a;", 1, 1, "b", "a b;", 3],
  ["before a closing bracket", "(go)", 3, 3, "now", "(go now)", 7],
  ["after a full stop", "Call me.", 8, 8, "world", "Call me. world", 14],
  ["between two sentences", "One. Two.", 4, 4, "more", "One. more Two.", 9],
  ["after an ellipsis", "wait...", 7, 7, "what", "wait... what", 12],
  ["after a comma", "well,", 5, 5, "then", "well, then", 10],
  ["after a question mark", "Why?", 4, 4, "so", "Why? so", 7],
  ["after a closing bracket", "(go)", 4, 4, "now", "(go) now", 8],
  // Paths, mentions and hashtags.
  ["a path over a name after ./", "./READM", 2, 7, "README.md", "./README.md", 11],
  ["a path after ./", "./", 2, 2, "README.md", "./README.md", 11],
  ["a path after a folder", "open src/", 9, 9, "main.ts", "open src/main.ts", 16],
  ["a path after a backslash", "C:\\", 3, 3, "dir", "C:\\dir", 6],
  ["a folder before a slash", "/main.ts", 0, 0, "src", "src/main.ts", 3],
  ["over an extension", "README.md", 7, 9, "txt", "README.txt", 10],
  ["over a name with an extension", "README.md", 0, 6, "INDEX", "INDEX.md", 5],
  ["over a dotfile's name", "open .env", 6, 9, "npmrc", "open .npmrc", 11],
  ["after a dot that starts a name", "open .", 6, 6, "env", "open .env", 9],
  ["after a dot in a folder", "a/.", 3, 3, "env", "a/.env", 6],
  ["after an at sign", "ask @", 5, 5, "bob", "ask @bob", 8],
  ["after a hash", "see #", 5, 5, "todo", "see #todo", 9],
  ["before a mention", "@bob", 0, 0, "ask", "ask @bob", 3],
  // Korean has spaces between its words; emoji are no letters.
  ["after hangul", "안녕", 2, 2, "세계", "안녕 세계", 5],
  ["before hangul", "세계", 0, 0, "안녕", "안녕 세계", 2],
  ["Latin words after hangul", "안녕", 2, 2, "world", "안녕 world", 8],
  ["after hangul jamo extended", "\ud7b0", 1, 1, "world", "\ud7b0 world", 7],
  ["after an emoji", "hi 😀", 5, 5, "world", "hi 😀 world", 11],
  ["before an emoji", "😀", 0, 0, "hello", "hello 😀", 5],
  ["after an emoji with a variation selector", "❤\ufe0f", 2, 2, "you", "❤\ufe0f you", 6],
  ["after a joined emoji", "👩\u200d💻", 5, 5, "world", "👩\u200d💻 world", 11],
  // Ideographs above U+FFFF are CJK as the others.
  ["after an Extension B ideograph", "𠮷", 2, 2, "世界", "𠮷世界", 4],
  ["before an Extension B ideograph", "𠮷", 0, 0, "世界", "世界𠮷", 2],
  ["after a compatibility ideograph", "\uf900", 1, 1, "世界", "\uf900世界", 3],
] as const) {
  test(`dictated words ${name}`, () => {
    expect(insertSpaced(text, start, end, words)).toEqual({ value, caret });
  });
}

// The voice bar is one strip (COMPOSER_VOICE_BAR_CLASS, rounded as the composer's frame; its class is
// checked in chat-composer-field.test.tsx) wherever the composer is: on the landing page, in a
// conversation and on a phone.
test("the voice bar shows in the landing composer, a conversation's and a phone's", async () => {
  for (const variant of [
    { location: "/e/default/chat", width: 1200, height: 800 },
    { location: "/e/default/chat/topic-1", width: 1200, height: 800 },
    { location: "/e/default/chat/topic-1", width: 390, height: 844 },
  ]) {
    const { app } = await openConsole({
      ...variant,
      features: ["pickFile", "saveFile", "voiceRecord", "voicePreview"],
      host: recordingHost(),
      api: { ...CHAT, "GET /proxy:/voice/transcribe": READY },
    });
    await app.waitFor("id:chat-composer-input");
    await app.press("label:Voice input");
    await app.waitFor("id:chat-composer-voice-strip");
    expect(app.count("id:chat-composer-voice-strip")).toBe(1);
    // Its two buttons are in it, named.
    expect(app.count("id:chat-composer-voice-strip >> label:Discard recording")).toBe(1);
    expect(app.count("id:chat-composer-voice-strip >> label:Hide live text")).toBe(1);
    await app.press("label:Stop and transcribe");
    await app.waitUntil(() => app.value("id:chat-composer-input") === "book a table");
    await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  }
});

test("where the platform recognizes speech, the mic still waits for the agent's transcription route", async () => {
  let ready = false;
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: { ...CHAT, "GET /proxy:/voice/transcribe": () => (ready ? READY : UNSET) },
  });
  await app.waitFor("id:chat-composer-input");
  await app.waitUntil(() => transcribeChecks(calls) === 1);
  await app.wait(50);
  expect(app.count("id:chat-composer-voice")).toBe(0);
  // The route was set meanwhile: the mic shows once the app comes back to the front.
  ready = true;
  await app.host.send("morph.visibility", { visible: true, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.waitFor("id:chat-composer-voice");
});

test("without a ready transcription route there is no mic: unset or failed", async () => {
  for (const route of [UNSET, { status: 500, body: { error: "boom" } }]) {
    const { app, calls } = await openRecording(route);
    await app.waitUntil(() => transcribeChecks(calls) > 0);
    await app.wait(50);
    expect(app.count("id:chat-composer-voice")).toBe(0);
  }
});

test("the mic follows the route when the app comes back to the front", async () => {
  let ready = false;
  const { app, calls } = await openRecording(() => (ready ? READY : UNSET));
  await app.waitUntil(() => transcribeChecks(calls) === 1);
  await app.wait(50);
  expect(app.count("id:chat-composer-voice")).toBe(0);
  // The route was set in another window.
  ready = true;
  await app.host.send("morph.visibility", { visible: true, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.waitFor("id:chat-composer-voice");
  expect(transcribeChecks(calls)).toBe(2);
  // And cleared again, while the window was hidden.
  ready = false;
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.waitFor("id:chat-composer-voice", { state: "gone" });
});

test("transcription readiness: nothing until answered, per agent, the newest answer wins", async () => {
  const { trackTranscription } = await import("../components/chat/voice");
  const { signal } = await import("nsh");
  const settle = () => new Promise((resolve) => setTimeout(resolve, 0));
  const asked: { ref: string; resolve: (ok: boolean) => void; reject: (error: Error) => void }[] = [];
  const ref = signal("");
  const active = signal(true);
  const ready = signal(true);
  trackTranscription({
    endpointRef: () => ref(),
    active: () => active(),
    check: (endpointRef) => new Promise<boolean>((resolve, reject) => asked.push({ ref: endpointRef, resolve, reject })),
    ready,
  });
  // No agent: nothing to ask, no mic.
  expect(ready()).toBe(false);
  expect(asked.length).toBe(0);
  // Asked, not answered yet: still no mic.
  ref.set("ep-a");
  expect(asked.map((a) => a.ref)).toEqual(["ep-a"]);
  expect(ready()).toBe(false);
  asked[0].resolve(true);
  await settle();
  expect(ready()).toBe(true);
  // Another agent: no mic until it answers, and the first agent's late answer is dropped.
  active.set(false);
  active.set(true);
  ref.set("ep-b");
  expect(ready()).toBe(false);
  expect(asked.map((a) => a.ref)).toEqual(["ep-a", "ep-a", "ep-b"]);
  asked[1].resolve(true);
  await settle();
  expect(ready()).toBe(false);
  asked[2].resolve(true);
  await settle();
  expect(ready()).toBe(true);
  // Coming back to the front asks again and keeps the mic until the answer; a failure removes it.
  active.set(false);
  active.set(true);
  expect(asked.length).toBe(4);
  expect(ready()).toBe(true);
  asked[3].reject(new Error("HTTP 502"));
  await settle();
  expect(ready()).toBe(false);
  // An older check answering after a newer one does not win.
  active.set(false);
  active.set(true);
  active.set(false);
  active.set(true);
  expect(asked.length).toBe(6);
  asked[5].resolve(false);
  asked[4].resolve(true);
  await settle();
  expect(ready()).toBe(false);
});

test("the desktop app records with the system's recorder, and says so when it has none", async () => {
  const desktop = await openRecording(READY, { runtime: "desktop", features: ["pickFile", "saveFile", "voiceRecord"] });
  await desktop.app.press("label:Voice input");
  await desktop.app.waitFor("id:chat-composer-voice-strip");
  // No live words to show or hide.
  expect(desktop.app.count("label:Hide live text") + desktop.app.count("label:Show live text")).toBe(0);
  expect(desktop.app.host.calls().find((call) => call.name === "morph.voice.start")?.data).toMatchObject({ preview: false });
  await desktop.app.press("label:Stop and transcribe");
  await desktop.app.waitUntil(() => desktop.app.value("id:chat-composer-input") === "book a table");

  const bare = await openRecording(READY, {
    runtime: "desktop",
    features: ["pickFile", "saveFile", "voiceRecord"],
    host: { "morph.voice.support": "recorder" },
  });
  // The route is ready, so the mic shows; a tap explains instead of recording.
  await bare.app.press("label:Voice input (no audio recorder)");
  await bare.app.waitUntil(() => bare.app.texts().some((text) => text.startsWith("Voice input needs an audio recorder")));
  expect(bare.app.host.calls().some((call) => call.name === "morph.voice.start")).toBe(false);
  expect(bare.app.count("id:chat-composer-voice-strip")).toBe(0);

  // A recorder that cannot open the microphone says why.
  const deaf = await openRecording(READY, {
    runtime: "desktop",
    features: ["pickFile", "saveFile", "voiceRecord"],
    host: { "morph.voice.start": { ok: false, error: "audio-capture", message: "pw-record: no target" } },
  });
  await deaf.app.press("label:Voice input");
  await deaf.app.waitUntil(() => deaf.app.texts().some((text) => text.startsWith("No microphone was found")));
  expect(deaf.app.count("id:chat-composer-voice-strip")).toBe(0);
});

test("a recording under way keeps its stop when the route check fails; a new one needs a ready route", async () => {
  let route: unknown = READY;
  const { app, calls } = await openRecording(() => route as any);
  const starts = () => app.host.calls().filter((call) => call.name === "morph.voice.start").length;
  await app.press("label:Voice input");
  await app.waitFor("id:chat-composer-voice-strip");
  // Away and back while recording, and the agent cannot say whether it transcribes.
  route = { status: 500, body: { error: "boom" } };
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.waitUntil(() => transcribeChecks(calls) === 2);
  await app.wait(50);
  // Still recording, and it can still be stopped and transcribed, not only discarded.
  expect(app.count("id:chat-composer-voice-strip")).toBe(1);
  expect(app.count("label:Discard recording")).toBe(1);
  await app.press("label:Stop and transcribe");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "book a table");
  await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  // Done: with the route unavailable there is no mic to start another.
  await app.waitFor("id:chat-composer-voice", { state: "gone" });
  expect(starts()).toBe(1);
  // The same while the route is unset rather than failing.
  route = READY;
  await app.clear("id:chat-composer-input");
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.waitFor("id:chat-composer-voice");
  await app.press("label:Voice input");
  await app.waitFor("id:chat-composer-voice-strip");
  route = UNSET;
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.waitUntil(() => transcribeChecks(calls) === 4);
  await app.wait(50);
  await app.press("label:Stop and transcribe");
  await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  await app.waitFor("id:chat-composer-voice", { state: "gone" });
  expect(starts()).toBe(2);
});

// The mic's glyph carries a testID naming its icon, look and tint (tests/chat-voice-icon.test.tsx):
// MIC, the outlined button's subtle microphone; RED_MIC, the white microphone on red.
const MIC = "id:chat-composer-voice-icon.PhMicrophone.idle.subtle";
const RED_MIC = "id:chat-composer-voice-icon.PhMicrophone.recording.on-accent";

test("the mic button turns red while it records and back once the recording ends, is discarded or fails", async () => {
  let upload: unknown = { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ text: "book a table" }) };
  const { app } = await openRecording(READY, { host: { "morph.file.upload": () => upload } });
  await app.waitFor(MIC);
  expect(app.count(RED_MIC)).toBe(0);
  // Recording: the button turns red (its microphone white) and still stops it.
  await app.press("label:Voice input");
  await app.waitFor(RED_MIC);
  expect(app.count(MIC)).toBe(0);
  expect(app.count("id:chat-composer-voice-icon.PhStop.ink")).toBe(0);
  expect(app.enabled("label:Stop and transcribe")).toBe(true);
  // Stopped and transcribed.
  await app.press("label:Stop and transcribe");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "book a table");
  await app.waitFor(MIC);
  expect(app.count(RED_MIC)).toBe(0);
  // The draft emptied, and a new recording discarded.
  await app.clear("id:chat-composer-input");
  await app.press("label:Voice input");
  await app.waitFor(RED_MIC);
  await app.press("label:Discard recording");
  await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  await app.waitFor(MIC);
  expect(app.count(RED_MIC)).toBe(0);
  // A transcription that fails.
  upload = { ok: false, status: 502, statusText: "Bad Gateway", body: JSON.stringify({ error: "upstream down" }) };
  await app.press("label:Voice input");
  await app.waitFor(RED_MIC);
  await app.press("label:Stop and transcribe");
  await app.waitFor("id:chat-composer-voice-strip", { state: "gone" });
  await app.waitFor(MIC);
  expect(app.count(RED_MIC)).toBe(0);
  expect(app.count("label:Voice input")).toBe(1);
  expect(app.value("id:chat-composer-input")).toBe("");
});

test("a recorder that cannot start never turns the mic button red", async () => {
  const { app } = await openRecording(READY, {
    runtime: "desktop",
    features: ["pickFile", "saveFile", "voiceRecord"],
    host: { "morph.voice.start": { ok: false, error: "audio-capture", message: "pw-record: no target" } },
  });
  await app.press("label:Voice input");
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("No microphone was found")));
  expect(app.count(RED_MIC)).toBe(0);
  expect(app.count(MIC)).toBe(1);
  expect(app.count("label:Voice input")).toBe(1);
});
