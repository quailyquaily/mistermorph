// The composer: commands as you type, the keys through sent messages, drafts per topic, attached
// files (upload, failure, retry, preview, removal), the model picker, and its add menu and model
// picker on phones, where they are sheets the software keyboard would cover, and the phone bar's
// back arrow, whose first tap with the keyboard up only lowers it.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { LayoutAnimation, signal } from "nsh";
import { COMPOSER_LINE_HEIGHT } from "../components/chat/composerField";
import { composerLayout, COMPOSER_HEIGHT_MS, COMPOSER_ROWS_MS, followComposerLayout, ONE_ROW, type ComposerHold, type ComposerLayout } from "../components/chat/composerRows";
import { softKeyboardUp } from "../lib/softKeyboard";
import { mobilePopupFrame } from "../lib/mobilePopup";
import { localEndpoint, openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = {
  body: {
    items: [
      { id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW },
      { id: "topic-2", title: "Notes", created_at: NOW, updated_at: NOW },
    ],
  },
};

function history(request: ApiRequest) {
  if (request.uri?.includes("topic_id=topic-1")) {
    return {
      body: {
        items: [{ id: "t1", task: "Check the logs", topic_id: "topic-1", status: "done", created_at: NOW, finished_at: NOW, result: { final: { output: "Logs are fine." } } }],
      },
    };
  }
  return { body: { items: [] } };
}

const PICKED = { id: "f1", name: "notes.txt", size: 12, type: "text/plain", preview: "" };

test("a slash shows the agent's commands, and Enter puts the chosen one in the field", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": history,
      "GET /commands": { body: { items: [{ value: "/compact", title: "/compact", description: "Compact the context" }] } },
    },
  });
  await app.waitFor("text:Logs are fine.");
  await app.type("id:chat-composer-input", "/co");
  await app.waitFor("id:chat-composer-suggestions");
  await app.waitFor("Compact the context");
  expect(calls.some((call) => call.path === "/commands")).toBe(true);
  await app.submit("id:chat-composer-input");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "/compact ");
  await app.waitFor("id:chat-composer-suggestions", { state: "gone" });
});

test("Up brings back what was sent, and a draft stays with its topic", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: { "GET /proxy:/topics": TOPICS, "GET /proxy:/tasks": history },
  });
  await app.waitFor("text:Logs are fine.");
  await app.press("id:chat-composer-input");
  await app.keyboard.press("up");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "Check the logs");
  await app.clear("id:chat-composer-input");
  await app.type("id:chat-composer-input", "half a thought");
  await app.press("id:chat-topic-topic-2");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "");
  await app.press("id:chat-topic-topic-1");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "half a thought");
});

test("files picked from the add menu upload, a failed one can be retried, and a ready one previews", async () => {
  let attempts = 0;
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": history,
      "GET /proxy/download:/files/download": { headers: { "content-type": "text/plain" }, body: "hello, file" },
    },
    host: {
      "morph.file.pick": [PICKED],
      "morph.file.upload": (data: any) => {
        attempts += 1;
        expect(data.field).toBe("files");
        expect(data.fields).toMatchObject({ topic_id: "topic-1" });
        return attempts === 1
          ? { ok: false, status: 500, statusText: "Internal Server Error", body: JSON.stringify({ error: "disk full" }) }
          : { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ files: [{ name: "notes.txt", dir_name: "workspace_dir", path: "notes.txt" }] }) };
      },
      "morph.file.release": null,
    },
  });
  await app.waitFor("text:Logs are fine.");
  await app.press("id:chat-composer-add");
  await app.press("Upload Files");
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("disk full")));
  // The send waits while a file is not ready.
  await app.type("id:chat-composer-input", "see attached");
  expect(app.enabled("id:chat-composer-send")).toBe(false);
  await app.press("role:button[Retry upload]");
  await app.waitUntil(() => !app.texts().some((text) => text.startsWith("disk full")));
  expect(app.enabled("id:chat-composer-send")).toBe(true);
  await app.press("label:Preview file: notes.txt");
  await app.waitFor("id:chat-file-preview-text");
  await app.waitFor("hello, file");
});

test("the add menu opens with no action highlighted; the arrow keys highlight one", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-2",
    api: { "GET /proxy:/topics": TOPICS, "GET /proxy:/tasks": history },
  });
  await app.waitFor("id:chat-composer-input");
  const highlighted = () =>
    ["chat-composer-upload-files", "chat-composer-add-workspace"].filter((id) => app.count(`id:chat-composer-add-highlighted-${id}`) > 0);
  await app.press("id:chat-composer-add");
  await app.waitFor("id:chat-composer-add-list");
  // Its rows are actions, not a choice: commands of a menu, none marked as it opens.
  expect(app.count("role:menuitem[Upload Files]")).toBe(1);
  expect(app.count("role:menuitem[Attach Workspace]")).toBe(1);
  expect(highlighted()).toEqual([]);
  await app.keyboard.press("down");
  expect(highlighted()).toEqual(["chat-composer-upload-files"]);
  await app.keyboard.press("down");
  expect(highlighted()).toEqual(["chat-composer-add-workspace"]);
  await app.keyboard.press("escape");
  await app.waitFor("id:chat-composer-add-list", { state: "gone" });
});

test("the model picker lists the agent's profiles and the choice goes with the task", async () => {
  let body: any = null;
  const { app } = await openConsole({
    location: "/e/default/chat/topic-2",
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": history,
      "GET /proxy:/llm/profiles": {
        body: { default: { model: "gpt-5.2", provider: "openai" }, items: [{ name: "cheap", model: "gpt-5-mini", provider: "openai" }] },
      },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        body = request.json;
        return { status: 500, body: { error: "queue full" } };
      },
    },
  });
  await app.waitFor("id:chat-composer-profile");
  await app.press("label:LLM profile: Default");
  await app.press("text:cheap");
  await app.type("id:chat-composer-input", "hello");
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => body !== null);
  expect(body.llm_profile).toBe("cheap");
  expect(body.topic_id).toBe("topic-2");
  // A send that fails keeps the text, and says why.
  await app.waitFor("queue full");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "hello");
});

test("the arrow keys move through the suggestions and Escape closes them", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-2",
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": history,
      "GET /commands": {
        body: {
          items: [
            { value: "/alpha", title: "/alpha", description: "First" },
            { value: "/beta", title: "/beta", description: "Second" },
          ],
        },
      },
    },
  });
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "/");
  await app.waitFor("Second");
  await app.keyboard.press("down");
  await app.keyboard.press("tab");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "/beta ");
  await app.type("id:chat-composer-input", "/");
  await app.waitFor("id:chat-composer-suggestions");
  await app.keyboard.press("escape");
  await app.waitFor("id:chat-composer-suggestions", { state: "gone" });
});

// Only an empty draft in a composer no one is at is one row. A field that moved as its text wrapped
// used to flip on every layout pass (the field's height decided the rows, the rows its width), until
// a phone's page ran out of memory: nothing the draft measures decides the rows now (composerRows.ts).
const LINE = COMPOSER_LINE_HEIGHT;
/** The copy's height for `text`; `settled`: it has surely laid it out (ComposerMeasure's two frames). */
const measured = (text: string, height: number, settled = true) => ({ height, text, settled });
const TWO = (height: number): ComposerLayout => ({ rows: "two", height });
const layoutOf = (text: string, height: number, expanded: boolean, current: ComposerLayout = ONE_ROW) => composerLayout(text, measured(text, height), current, LINE, expanded);

test("empty and unfocused is one row; empty and focused is two rows, one line tall", () => {
  for (const current of [ONE_ROW, TWO(2 * LINE), TWO(5 * LINE)]) {
    expect(layoutOf("", LINE, false, current)).toEqual(ONE_ROW);
    expect(layoutOf("", LINE, true, current)).toEqual(TWO(LINE));
    // Cleared or sent: at once, before the copy has measured the empty field.
    expect(composerLayout("", measured("a long draft", 4 * LINE), current, LINE, false)).toEqual(ONE_ROW);
    expect(composerLayout("", measured("a long draft", 4 * LINE), current, LINE, true)).toEqual(TWO(LINE));
  }
  // The line of the font size shown.
  expect(composerLayout("", measured("", 30), ONE_ROW, 30, true)).toEqual(TWO(30));
});

test("where a line measures taller than the line height, the focus and the first character take the same height", () => {
  const tall = Math.ceil(LINE) + 3;
  const focused = composerLayout("", measured("", tall), ONE_ROW, LINE, true);
  expect(focused).toEqual(TWO(tall));
  // The first character, before the copy has measured it and after.
  const typed = composerLayout("h", measured("", tall), focused, LINE, true);
  expect(typed).toEqual(focused);
  expect(composerLayout("h", measured("h", tall), typed, LINE, true)).toEqual(focused);
  // Before the copy has measured the empty field: one line.
  expect(composerLayout("", measured("a long draft", 4 * LINE), ONE_ROW, LINE, true)).toEqual(TWO(LINE));
});

test("a draft is two rows, focused or not, a line tall at least and a line more for each break", () => {
  for (const expanded of [true, false]) {
    for (const current of [ONE_ROW, TWO(2 * LINE), TWO(9 * LINE)]) {
      expect(layoutOf("h", LINE, expanded, current)).toEqual(TWO(LINE));
      expect(layoutOf(" ", LINE, expanded, current)).toEqual(TWO(LINE));
      // One line, as a report rounds it up: not a point taller than the line held already.
      expect(layoutOf("one line", Math.ceil(LINE), expanded, current)).toEqual(TWO(LINE));
      expect(layoutOf("two lines", 2 * LINE, expanded, current)).toEqual(TWO(2 * LINE));
      expect(layoutOf("a long draft", 3 * LINE, expanded, current)).toEqual(TWO(3 * LINE));
      expect(layoutOf("one\ntwo\nthree", 3 * LINE, expanded, current)).toEqual(TWO(3 * LINE));
      // Headless engines measure a break as no break.
      expect(layoutOf("hi\n", LINE, expanded, current)).toEqual(TWO(2 * LINE));
    }
  }
});

test("typing in the focused field, and clearing it, never change the rows", () => {
  let layout = composerLayout("", measured("", LINE), ONE_ROW, LINE, true);
  for (const [text, height] of [["h", LINE], ["hi", LINE], ["a long draft", 3 * LINE], ["hi", LINE], ["", LINE]] as const) {
    // First before the copy has measured the text, then after.
    layout = composerLayout(text, measured("something else", 2 * LINE), layout, LINE, true);
    expect(layout.rows).toBe("two");
    layout = composerLayout(text, measured(text, height), layout, LINE, true);
    expect(layout).toEqual(TWO(Math.max(height, LINE)));
    // Laid out again, the same.
    expect(composerLayout(text, measured(text, height), layout, LINE, true)).toEqual(layout);
  }
});

test("a draft the copy has not measured yet keeps the layout it has, so it moves once, when it has", () => {
  // Nothing measured yet (a draft restored on opening, unfocused): one row until the copy reports.
  expect(composerLayout("a restored draft", { height: LINE, text: null, settled: false }, ONE_ROW)).toEqual(ONE_ROW);
  expect(composerLayout("a restored draft", measured("a restored draft", 4 * LINE), ONE_ROW)).toEqual(TWO(4 * LINE));
  // A long draft replaced by a short one in one edit: the copy's height is the long draft's.
  expect(composerLayout("hi", measured("a long draft", 4 * LINE), TWO(4 * LINE))).toEqual(TWO(4 * LINE));
  // A line break, or the focus, is two rows at once, no shorter than before.
  expect(composerLayout("hi\n", measured("hi", LINE), ONE_ROW)).toEqual(TWO(2 * LINE));
  expect(composerLayout("a long draft\n", measured("a long draft", 3 * LINE), TWO(3 * LINE))).toEqual(TWO(3 * LINE));
  expect(composerLayout("hi", measured("", LINE), ONE_ROW, LINE, true)).toEqual(TWO(LINE));
});

/** followComposerLayout over a draft and its measures, with LayoutAnimation.configureNext counted
 *  and display frames and the clock run by hand (`frames`, `wait`), from the layout settled for `draft` (two
 *  rows, or one for none); unfocused until `expanded` says. */
function followed(draft: string, height: number) {
  const ease = LayoutAnimation.configureNext;
  const raf = globalThis.requestAnimationFrame;
  const caf = globalThis.cancelAnimationFrame;
  const now = Date.now;
  let clock = 1_000_000;
  let eased = 0;
  let duration = 0;
  let queued = new Map<number, () => void>();
  let id = 0;
  (LayoutAnimation as { configureNext: unknown }).configureNext = (config: { duration: number }) => {
    eased += 1;
    duration = config.duration;
  };
  Date.now = () => clock;
  globalThis.requestAnimationFrame = (run: (time: number) => void) => {
    id += 1;
    queued.set(id, () => run(0));
    return id;
  };
  globalThis.cancelAnimationFrame = (frame?: number) => void queued.delete(frame ?? 0);
  const layout = signal<ComposerLayout>(ONE_ROW);
  const text = signal(draft);
  const measures = signal(measured(draft, height));
  const expanded = signal(false);
  const held = signal<ComposerHold | null>(null);
  followComposerLayout(layout, text, measures, undefined, expanded, held);
  const frames = () => {
    for (let frame = 0; frame < 4; frame += 1) {
      const due = queued;
      queued = new Map();
      for (const run of due.values()) run();
    }
  };
  frames();
  expect(layout()).toEqual(draft ? TWO(height) : ONE_ROW);
  expect(held()).toBe(null);
  eased = 0;
  clock += 1000;
  return {
    held,
    duration: () => duration,
    wait: (ms: number) => void (clock += ms),
    layout,
    text,
    measures,
    expanded,
    frames,
    eased: () => eased,
    restore() {
      (LayoutAnimation as { configureNext: unknown }).configureNext = ease;
      Date.now = now;
      globalThis.requestAnimationFrame = raf;
      globalThis.cancelAnimationFrame = caf;
    },
  };
}

test("above the controls a resize snaps the height, even right after an edit that kept it", () => {
  const composer = followed("a long draft", 2 * LINE);
  try {
    // A character that leaves the height as it was, measured for the new draft.
    composer.text.set("a long draft!");
    composer.measures.set(measured("a long draft!", 2 * LINE));
    expect(composer.layout()).toEqual(TWO(2 * LINE));
    // The window narrows: the same draft is a line taller across the row. A new width, not an edit.
    composer.measures.set(measured("a long draft!", 3 * LINE));
    expect(composer.layout()).toEqual(TWO(3 * LINE));
    expect(composer.eased()).toBe(0);
  } finally {
    composer.restore();
  }
});

test("above the controls an edit's height eases once measured, past the earlier draft's measures", () => {
  const composer = followed("a long draft", 2 * LINE);
  try {
    // Typed: the copy's height is still the earlier draft's, so nothing moves yet.
    composer.text.set("a long draft that grows");
    expect(composer.measures().text).toBe("a long draft");
    expect(composer.layout()).toEqual(TWO(2 * LINE));
    // The copy reports the new draft a line taller: that height is the edit's, and eases.
    composer.measures.set(measured("a long draft that grows", 3 * LINE, false));
    expect(composer.layout()).toEqual(TWO(3 * LINE));
    expect(composer.eased()).toBe(1);
    // Settled, a resize after it snaps.
    composer.measures.set(measured("a long draft that grows", 3 * LINE));
    composer.measures.set(measured("a long draft that grows", 4 * LINE));
    expect(composer.layout()).toEqual(TWO(4 * LINE));
    expect(composer.eased()).toBe(1);
  } finally {
    composer.restore();
  }
});

test("cleared, the draft keeps two rows while focused, easing to one line, and eases to one row when the focus goes", () => {
  const composer = followed("a long draft", 4 * LINE);
  try {
    composer.expanded.set(true);
    // The focus alone changes nothing of a draft's layout, taken or lost.
    expect(composer.layout()).toEqual(TWO(4 * LINE));
    composer.expanded.set(false);
    expect(composer.layout()).toEqual(TWO(4 * LINE));
    composer.expanded.set(true);
    composer.text.set("");
    expect(composer.layout()).toEqual(TWO(LINE));
    expect([composer.eased(), composer.duration()]).toEqual([1, COMPOSER_HEIGHT_MS]);
    // While that ease is under way, as after a phone's Send: the collapse goes on from it, at once.
    composer.wait(100);
    composer.expanded.set(false);
    expect(composer.layout()).toEqual(ONE_ROW);
    expect(composer.held()).toBe(null);
    expect([composer.eased(), composer.duration()]).toEqual([2, COMPOSER_ROWS_MS]);
    composer.frames();
    expect(composer.eased()).toBe(2);
  } finally {
    composer.restore();
  }
});

test("the focus makes two rows at once, held in the one row's shape until drawn, and only then eases them", () => {
  const composer = followed("", LINE);
  try {
    expect(composer.eased()).toBe(0);
    composer.expanded.set(true);
    expect(composer.layout()).toEqual(TWO(LINE));
    expect(composer.held()).toBe("line");
    expect(composer.eased()).toBe(0);
    // A draft pasted meanwhile is in the shape it eases to; nothing eases on its own.
    composer.text.set("a paste");
    composer.measures.set(measured("a paste", 3 * LINE, false));
    expect(composer.layout()).toEqual(TWO(3 * LINE));
    expect(composer.held()).toBe("line");
    expect(composer.eased()).toBe(0);
    composer.frames();
    expect(composer.held()).toBe(null);
    expect(composer.layout()).toEqual(TWO(3 * LINE));
    expect([composer.eased(), composer.duration()]).toEqual([1, COMPOSER_ROWS_MS]);
    // After it a key eases its height as before.
    composer.text.set("a paste and a key");
    composer.measures.set(measured("a paste and a key", 4 * LINE, false));
    expect([composer.eased(), composer.duration()]).toEqual([2, COMPOSER_HEIGHT_MS]);
  } finally {
    composer.restore();
  }
});

test("a draft put in the one row is held from no height; rows taken back before they are drawn ease nothing", () => {
  const composer = followed("", LINE);
  try {
    composer.text.set("a restored draft");
    expect(composer.layout()).toEqual(ONE_ROW);
    composer.measures.set(measured("a restored draft", 3 * LINE));
    expect(composer.layout()).toEqual(TWO(3 * LINE));
    expect(composer.held()).toBe("draft");
    composer.text.set("");
    composer.measures.set(measured("", LINE));
    expect(composer.layout()).toEqual(ONE_ROW);
    expect(composer.held()).toBe(null);
    composer.frames();
    expect(composer.eased()).toBe(0);
  } finally {
    composer.restore();
  }
});

test("an empty composer taken up again while it still collapses turns back from where it is", () => {
  const composer = followed("", LINE);
  try {
    composer.expanded.set(true);
    composer.frames();
    composer.wait(1000);
    composer.expanded.set(false);
    expect(composer.layout()).toEqual(ONE_ROW);
    expect(composer.eased()).toBe(2);
    composer.frames();
    composer.wait(COMPOSER_ROWS_MS / 2);
    composer.expanded.set(true);
    // No hold: it would put the frame in the one row's shape before it has got there.
    expect(composer.layout()).toEqual(TWO(LINE));
    expect(composer.held()).toBe(null);
    expect(composer.eased()).toBe(3);
  } finally {
    composer.restore();
  }
});

// On phones the add menu and the model picker are sheets at the bottom of the screen, under the
// software keyboard the focused field keeps up (Android shrinks neither the surface nor an overlay
// for it). Headless engines draw no keyboard: it is up while the field has the focus, which a
// hardware key shows (it types into the focused field, and nowhere without one).
const PROFILES = {
  body: { default: { model: "gpt-5.2", provider: "openai" }, items: [{ name: "cheap", model: "gpt-5-mini", provider: "openai" }] },
};
/** A phone with gesture navigation: a 24pt status bar, a 16pt gesture handle. */
const BARS = { top: 24, right: 0, bottom: 16, left: 0 };

async function openPhoneChat(post?: (request: ApiRequest) => { status: number; body: unknown }) {
  return openConsole({
    platform: "android",
    safeArea: BARS,
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/todo/tasks": { body: { items: [] } },
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/llm/profiles": PROFILES,
      ...(post ? { "POST /proxy:/tasks": post } : {}),
    },
  });
}

/** Whether the field has the focus (the keyboard is up): a key typed lands in it. */
async function fieldFocused(app: App) {
  const before = app.value("id:chat-composer-input") ?? "";
  await app.keyboard.press("`");
  const after = app.value("id:chat-composer-input") ?? "";
  if (after === before) return false;
  // Take the probe back out.
  await app.keyboard.press("backspace");
  await app.waitUntil(() => app.value("id:chat-composer-input") === before);
  return true;
}

test("on a phone the add menu lowers the keyboard, and closing it gives the field back with its draft", async () => {
  const { app } = await openPhoneChat();
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "half a thought");
  expect(await fieldFocused(app)).toBe(true);

  await app.press("id:chat-composer-add");
  await app.waitFor("text:Upload Files");
  await app.waitFor("text:Attach Workspace");
  expect(await fieldFocused(app)).toBe(false);
  expect(app.value("id:chat-composer-input")).toBe("half a thought");

  // Closed without a choice (Back): the field has the focus again, the caret after the text.
  await app.back();
  await app.waitFor("text:Upload Files", { state: "gone" });
  await app.waitUntil(() => app.value("id:chat-composer-input") === "half a thought");
  await app.keyboard.press("shift+1");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "half a thought!");

  // Upload asks Gallery or File (a sheet), then goes on to that picker: the keyboard stays down,
  // the draft stays.
  await app.press("id:chat-composer-add");
  await app.press("text:Upload Files");
  await app.waitFor("id:chat-attach-source-gallery");
  expect(await fieldFocused(app)).toBe(false);
  await app.press("id:chat-attach-source-gallery");
  await app.waitUntil(() => app.picks().length === 1);
  expect(app.picks()[0].kind).toBe("images");
  await app.waitFor("id:chat-attach-source-gallery", { state: "gone" });
  expect(await fieldFocused(app)).toBe(false);
  expect(app.value("id:chat-composer-input")).toBe("half a thought!");
});

test("on a phone the model picker lowers the keyboard, and typing goes on after a model is chosen", async () => {
  let body: any = null;
  const { app } = await openPhoneChat((request) => {
    body = request.json;
    return { status: 500, body: { error: "queue full" } };
  });
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "hello");
  await app.waitFor("label:LLM profile: Default");

  await app.press("label:LLM profile: Default");
  await app.waitFor("text:gpt-5-mini");
  // The sheet's search field is not focused: nothing raises the keyboard over the sheet.
  expect(await fieldFocused(app)).toBe(false);
  expect(app.value("text:Filter")).toBe("");

  await app.press("text:cheap");
  await app.waitFor("text:gpt-5-mini", { state: "gone" });
  await app.keyboard.press("shift+1");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "hello!");
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => body !== null);
  expect(body.llm_profile).toBe("cheap");
  expect(body.task).toBe("hello!");

  // Send lowered the keyboard. A tap raises it again; then a cancelled (Back) picker also gives the
  // field back.
  await app.waitFor("queue full");
  expect(await fieldFocused(app)).toBe(false);
  await app.press("id:chat-composer-input");
  expect(await fieldFocused(app)).toBe(true);
  await app.press("label:LLM profile: cheap");
  await app.waitFor("text:gpt-5-mini");
  expect(await fieldFocused(app)).toBe(false);
  await app.back();
  await app.waitFor("text:gpt-5-mini", { state: "gone" });
  expect(await fieldFocused(app)).toBe(true);
});

test("on a phone with the keyboard down the sheets open and close as before, leaving it down", async () => {
  const { app } = await openPhoneChat();
  await app.waitFor("label:LLM profile: Default");
  expect(await fieldFocused(app)).toBe(false);

  await app.press("id:chat-composer-add");
  await app.waitFor("text:Attach Workspace");
  await app.back();
  await app.waitFor("text:Attach Workspace", { state: "gone" });
  expect(await fieldFocused(app)).toBe(false);

  await app.press("label:LLM profile: Default");
  await app.press("text:cheap");
  await app.waitFor("label:LLM profile: cheap");
  expect(await fieldFocused(app)).toBe(false);
  // The field takes a tap as before.
  await app.press("id:chat-composer-input");
  expect(await fieldFocused(app)).toBe(true);
});

// Headless runs have no software keyboard and report no keyboard frame: a headless Android phone
// whose field has the focus is one typing on a hardware keyboard, and the Android app trusts the
// frame from the start (lib/softKeyboard.ts). Nothing covers the view, so the first tap goes back.
// (The arrow's first tap lowering a keyboard the frame reports is the table's, below.)
test("on a phone with a hardware keyboard the back arrow goes to the topic list on the first tap", async () => {
  const { app } = await openPhoneChat();
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "half a thought");
  expect(await fieldFocused(app)).toBe(true);

  await app.press("id:chat-back");
  await app.waitFor("id:chat-topic-sidebar");
  // The conversation slides out with its bar, then goes.
  await app.waitFor("id:chat-back", { state: "gone" });

  // The topic keeps its draft, and opening it again does not focus the field.
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("id:chat-back");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "half a thought");
  expect(await fieldFocused(app)).toBe(false);
});

test("on a phone with the keyboard down the back arrow goes to the topic list at once", async () => {
  const { app } = await openPhoneChat();
  await app.waitFor("id:chat-composer-input");
  expect(await fieldFocused(app)).toBe(false);
  await app.press("id:chat-back");
  await app.waitFor("id:chat-topic-sidebar");
  // The conversation slides out with its bar, then goes.
  await app.waitFor("id:chat-back", { state: "gone" });
});

test("in a narrow desktop window the back arrow goes to the topic list with the field focused", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 390,
    height: 844,
    api: { "GET /proxy:/topics": TOPICS, "GET /proxy:/tasks": history, "GET /proxy:/llm/profiles": PROFILES },
  });
  await app.waitFor("text:Logs are fine.");
  await app.type("id:chat-composer-input", "draft");
  expect(await fieldFocused(app)).toBe(true);
  await app.press("id:chat-back");
  await app.waitFor("id:chat-topic-sidebar");
  // The conversation slides out with its bar, then goes.
  await app.waitFor("id:chat-back", { state: "gone" });
});

test("the software keyboard is up by its frame, or on the web by the focused field until a frame reports one", () => {
  const cases: {
    name: string;
    desktop?: boolean;
    frameNative?: boolean;
    height: number;
    frameReported: boolean;
    fieldFocused: boolean;
    up: boolean;
  }[] = [
    { name: "Android: a keyboard frame", frameNative: true, height: 300, frameReported: true, fieldFocused: true, up: true },
    { name: "Android: a keyboard frame before any reported", frameNative: true, height: 300, frameReported: false, fieldFocused: true, up: true },
    { name: "Android: a keyboard still going down", frameNative: true, height: 120, frameReported: true, fieldFocused: false, up: true },
    { name: "Android: a hardware keyboard from the start", frameNative: true, height: 0, frameReported: false, fieldFocused: true, up: false },
    { name: "Android: a hardware keyboard after a software one", frameNative: true, height: 0, frameReported: true, fieldFocused: true, up: false },
    { name: "Android: nothing focused", frameNative: true, height: 0, frameReported: false, fieldFocused: false, up: false },
    { name: "web: a keyboard frame", height: 300, frameReported: true, fieldFocused: true, up: true },
    { name: "web: a keyboard frame still going down, the field already unfocused", height: 120, frameReported: true, fieldFocused: false, up: true },
    { name: "web: no frame after frames reported: a hardware keyboard", height: 0, frameReported: true, fieldFocused: true, up: false },
    { name: "web: no frame reported yet, the field focused", height: 0, frameReported: false, fieldFocused: true, up: true },
    { name: "web: no frame reported yet, the field unfocused", height: 0, frameReported: false, fieldFocused: false, up: false },
    { name: "a desktop", desktop: true, height: 0, frameReported: false, fieldFocused: true, up: false },
  ];
  for (const item of cases) {
    const { name, up, desktop = false, frameNative = false, ...state } = item;
    expect({ name, up: softKeyboardUp({ desktop, frameNative, ...state }) }).toEqual({ name, up });
  }
});

test("on the desktop the add menu and the model picker leave the field focused", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: { "GET /proxy:/topics": TOPICS, "GET /proxy:/tasks": history, "GET /proxy:/llm/profiles": PROFILES },
  });
  await app.waitFor("text:Logs are fine.");
  await app.type("id:chat-composer-input", "draft");
  await app.press("id:chat-composer-add");
  await app.waitFor("text:Upload Files");
  expect(await fieldFocused(app)).toBe(true);
  await app.keyboard.press("escape");
  await app.waitFor("text:Upload Files", { state: "gone" });
  await app.press("label:LLM profile: Default");
  await app.press("text:cheap");
  await app.waitFor("label:LLM profile: cheap");
  expect(await fieldFocused(app)).toBe(true);
  expect(app.value("id:chat-composer-input")).toBe("draft");
});

// Send on a phone lowers the keyboard as the message goes, once, and keeps what a failed send keeps.
test("on a phone Send lowers the keyboard and sends once; a failed send keeps the draft", async () => {
  const bodies: any[] = [];
  const { app } = await openPhoneChat((request) => {
    bodies.push(request.json);
    return { status: 500, body: { error: "queue full" } };
  });
  await app.waitFor("id:chat-composer-input");
  // Nothing to send: Send is disabled, and the keyboard stays up.
  await app.press("id:chat-composer-input");
  expect(app.enabled("id:chat-composer-send")).toBe(false);
  expect(await fieldFocused(app)).toBe(true);

  await app.type("id:chat-composer-input", "hello");
  expect(await fieldFocused(app)).toBe(true);
  await app.press("id:chat-composer-send");
  await app.waitFor("queue full");
  expect(bodies.map((body) => body.task)).toEqual(["hello"]);
  await app.waitUntil(() => app.value("id:chat-composer-input") === "hello");
  expect(await fieldFocused(app)).toBe(false);

  // With the keyboard already down, Send sends again and leaves it down.
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => bodies.length === 2);
  expect(bodies[1].task).toBe("hello");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.waitUntil(() => app.value("id:chat-composer-input") === "hello");
  expect(await fieldFocused(app)).toBe(false);
});

test("on a phone a sent message clears the field with the keyboard down, and a follow-up while the reply runs does the same", async () => {
  const posts: string[] = [];
  const { app, calls } = await openConsole({
    platform: "android",
    safeArea: BARS,
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/todo/tasks": { body: { items: [] } },
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/llm/profiles": PROFILES,
      "POST /proxy:/tasks": (request: ApiRequest) => {
        posts.push(request.json.task);
        return posts.length === 1
          ? { body: { id: "task-1", status: "queued", topic_id: "topic-1" } }
          : { body: { id: "task-2", status: "running", topic_id: "topic-1", steer_target_task_id: "task-1" } };
      },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "Hello there", status: "running", topic_id: "topic-1", created_at: NOW } },
      "GET /proxy:/tasks/task-2": {
        body: { id: "task-2", task: "Shorter, please", status: "running", topic_id: "topic-1", steer_target_task_id: "task-1", created_at: NOW },
      },
    },
  });
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "Hello there");
  await app.press("id:chat-composer-send");
  await app.waitFor("Hello there");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "");
  expect(posts).toEqual(["Hello there"]);
  expect(await fieldFocused(app)).toBe(false);

  // While the reply runs Send is still Send: the follow-up goes as the first message did, and
  // lowers the keyboard the same way.
  await app.waitFor("id:chat-composer-beam");
  await app.press("id:chat-composer-input");
  expect(await fieldFocused(app)).toBe(true);
  await app.type("id:chat-composer-input", "Shorter, please");
  await app.waitFor("label:Send Task");
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => posts.length === 2);
  expect(posts).toEqual(["Hello there", "Shorter, please"]);
  await app.waitUntil(() => app.value("id:chat-composer-input") === "");
  expect(await fieldFocused(app)).toBe(false);
  expect(calls.some((call) => call.uri?.endsWith("/stop"))).toBe(false);
});

// A wide touch screen (a tablet, 1280 wide) lays the chat out as a desktop does, but Send still
// lowers the keyboard: the send that follows must not raise it again, whether it fails or succeeds.
test("on a wide touch screen Send lowers the keyboard and the send does not raise it again", async () => {
  const bodies: any[] = [];
  let fail = true;
  const { app } = await openConsole({
    platform: "android",
    width: 1280,
    height: 800,
    safeArea: BARS,
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/todo/tasks": { body: { items: [] } },
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/llm/profiles": PROFILES,
      "POST /proxy:/tasks": (request: ApiRequest) => {
        bodies.push(request.json);
        if (fail) return { status: 500, body: { error: "queue full" } };
        return { status: 200, body: { id: "task-1", status: "queued", topic_id: "topic-1" } };
      },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "hello", status: "running", topic_id: "topic-1", created_at: NOW } },
    },
  });
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "hello");
  expect(await fieldFocused(app)).toBe(true);
  await app.press("id:chat-composer-send");
  await app.waitFor("queue full");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  expect(bodies.map((body) => body.task)).toEqual(["hello"]);
  expect(app.value("id:chat-composer-input")).toBe("hello");
  expect(await fieldFocused(app)).toBe(false);

  fail = false;
  await app.press("id:chat-composer-input");
  expect(await fieldFocused(app)).toBe(true);
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "");
  // Sent: Send is no longer busy, and with nothing to send it is the empty Send (the reply runs).
  await app.waitUntil(() => app.count("id:chat-composer-send-icon.PhPaperPlaneTilt.empty") === 1);
  expect(bodies.map((body) => body.task)).toEqual(["hello", "hello"]);
  expect(await fieldFocused(app)).toBe(false);
});

test("on the desktop Send leaves the field focused", async () => {
  const bodies: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": history,
      "POST /proxy:/tasks": (request: ApiRequest) => {
        bodies.push(request.json);
        return { status: 500, body: { error: "queue full" } };
      },
    },
  });
  await app.waitFor("text:Logs are fine.");
  await app.type("id:chat-composer-input", "draft");
  await app.press("id:chat-composer-send");
  await app.waitFor("queue full");
  expect(bodies.map((body) => body.task)).toEqual(["draft"]);
  await app.waitUntil(() => app.value("id:chat-composer-input") === "draft");
  expect(await fieldFocused(app)).toBe(true);
});

// On a wide window the notices are at the bottom right, where an open conversation has Send: the one
// saying a message was not sent stays until it is dismissed, and Send is what sends it again. A press
// there is not enough to tell: nsh/test lets one through where the notice's own X is over the middle
// of the button (it did until the X moved by 6pt), so their places are compared.
test("on a wide window a notice stands above the composer, however tall it is and with the workbench open under it", async () => {
  let fail = true;
  const sent: string[] = [];
  const DONE = {
    id: "t1",
    task: "Check the logs",
    topic_id: "topic-1",
    status: "done",
    created_at: NOW,
    finished_at: NOW,
    result: { final: { output: "Logs are fine." }, activity: { history: [{ id: "a1", kind: "tool", name: "bash", status: "done", args: { cmd: "tail log" } }] } },
  };
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": (request: ApiRequest) => ({ body: { items: request.uri?.includes("topic_id=topic-1") ? [DONE] : [] } }),
      "GET /proxy:/topic/topic-1/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        sent.push(request.json.task);
        if (fail) return { status: 500, body: { error: "queue full" } };
        return { body: { id: "task-1", status: "queued", topic_id: "topic-1" } };
      },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "hello", status: "running", topic_id: "topic-1", created_at: NOW } },
    },
  });
  await app.waitFor("id:chat-status-card");
  const EDGE = 16;
  const frame = () => app.layout("id:chat-composer-frame")!;
  const above = () => {
    const notice = app.layout("id:notice-error")!;
    return frame().y - notice.y - notice.height;
  };
  await app.type("id:chat-composer-input", "hello");
  await app.press("id:chat-composer-send");
  await app.waitFor("id:notice-error >> text:queue full");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  expect(above()).toBe(EDGE);
  // Still at the right of the window, over the end of the composer Send is at.
  const notice = app.layout("id:notice-error")!;
  expect(notice.x + notice.width).toBe(1280 - EDGE);

  // A longer draft: the composer grows upwards, and the notice goes up with it.
  const before = frame().height;
  await app.type("id:chat-composer-input", "\nand\ngoodbye\nto\nall");
  await app.waitUntil(() => frame().height > before);
  await app.waitUntil(() => above() === EDGE);

  // The workbench raises the page's foot, and the composer with it.
  const shut = frame().y;
  await app.press("id:chat-status-activity");
  await app.waitFor("id:workbench >> id:chat-detail-panel");
  await app.waitUntil(() => frame().y < shut);
  await app.waitUntil(() => above() === EDGE);
  await app.press("id:chat-detail-close");
  await app.waitFor("id:workbench", { state: "gone" });
  await app.waitUntil(() => above() === EDGE && frame().y === shut);

  // Sent again, it goes.
  fail = false;
  await app.press("id:chat-composer-send");
  await app.waitFor("id:notice-error", { state: "gone" });
  expect(sent).toEqual(["hello", "hello\nand\ngoodbye\nto\nall"]);
});

// An agent with both voice routes, in a browser that records with levels and plays clips: Send's
// button is the way into a voice conversation while there is nothing to send, and only then.
async function openTalkConsole(options: { location?: string; clock?: boolean; reducedMotion?: boolean } = {}) {
  const sent: string[] = [];
  const started: unknown[] = [];
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    ...options,
    features: ["pickFile", "saveFile", "voiceRecord", "voiceLevel", "audioPlay"],
    host: {
      "morph.voice.support": "",
      "morph.voice.start": (data: unknown) => {
        started.push(data);
        return { ok: true };
      },
      "morph.voice.cancel": null,
    },
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/voice/transcribe": { body: { available: true, profile: "ears", model: "hears" } },
      "GET /proxy:/voice/speech": { body: { available: true, profile: "voice", model: "speaks" } },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        sent.push(request.json.task);
        return { body: { id: "task-1", status: "done", topic_id: "topic-1" } };
      },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "hello", status: "done", topic_id: "topic-1", created_at: NOW, finished_at: NOW, result: { final: { output: "Hi." } } } },
    },
  });
  await app.waitFor("id:chat-composer-talk");
  return { app, sent, started };
}

test("with nothing to send Send's button starts a voice conversation; Enter only ever sends", async () => {
  const { app, sent, started } = await openTalkConsole();
  expect(app.count("id:chat-composer-send")).toBe(0);
  expect(app.count("id:chat-composer-voice")).toBe(1);
  // Enter in the empty field sends nothing and starts nothing.
  await app.press("id:chat-composer-input");
  await app.submit("id:chat-composer-input");

  await app.type("id:chat-composer-input", "hello");
  await app.waitFor("id:chat-composer-send");
  expect(app.count("id:chat-composer-talk")).toBe(0);
  await app.submit("id:chat-composer-input");
  await app.waitFor("text:Hi.");
  expect(sent).toEqual(["hello"]);
  expect(started).toEqual([]);

  // Sent, the field is empty: the button is the conversation's again, and starts it.
  await app.waitFor("id:chat-composer-talk");
  expect(app.count("id:chat-composer-send")).toBe(0);
  expect(await fieldFocused(app)).toBe(true);
  await app.press("id:chat-composer-talk");
  await app.waitUntil(() => started.length === 1);
  await app.waitFor("label:End voice conversation");
  expect(sent).toEqual(["hello"]);
});

// The runtime takes a message within a few frames, and the button is the conversation's by the
// second press of a double-click on Send. On a manual clock, for the time between the presses, and
// with reduced motion: a press waits out the animations it starts, on that clock.
for (const [where, location] of [
  ["a topic", "/e/default/chat/topic-1"],
  ["a new topic", "/e/default/chat"],
] as const) {
  test(`${where}: a double press on Send sends once and starts no voice conversation; a press half a second later does`, async () => {
    const { app, sent, started } = await openTalkConsole({ location, clock: true, reducedMotion: true });
    await app.type("id:chat-composer-input", "hello");
    await app.press("id:chat-composer-send");
    await app.clock!.runFor(120);
    expect(sent).toEqual(["hello"]);
    expect(app.count("id:chat-composer-talk")).toBe(1);
    expect(app.enabled("id:chat-composer-talk")).toBe(true);
    await app.press("id:chat-composer-talk");
    await app.clock!.runFor(150);
    await app.press("id:chat-composer-talk");
    await app.clock!.runFor(100);
    await app.press("id:chat-composer-talk");
    expect(started).toEqual([]);
    expect(app.count("label:End voice conversation")).toBe(0);

    await app.clock!.runFor(200);
    await app.press("id:chat-composer-talk");
    await app.waitFor("label:End voice conversation");
    expect(started.length).toBe(1);
    expect(sent).toEqual(["hello"]);
  });
}

test("the model picker's paper stands on a keyboard its filter raised, within the screen", () => {
  // The composer's popups are the phone's floating paper (design/mobile-popups.md): lib/mobilePopup.ts
  // places it, the gap above whatever covers the foot of the screen.
  const place = (keyboard: number, area: { top: number; bottom: number }, height: number) => {
    const { bottom, maxHeight } = mobilePopupFrame({ width: 390, height, area, keyboard });
    return { bottom, maxHeight };
  };
  // Hidden, no bars: the gap alone under it.
  expect(place(0, { top: 24, bottom: 0 }, 844)).toEqual({ bottom: 12, maxHeight: 796 });
  expect(place(Number.NaN, { top: 24, bottom: 0 }, 844)).toEqual({ bottom: 12, maxHeight: 796 });
  // Hidden over a 16pt gesture handle: the gap above the handle.
  expect(place(0, { top: 24, bottom: 16 }, 844)).toEqual({ bottom: 28, maxHeight: 780 });
  // Up on a phone: the keyboard's height under the paper (it covers the navigation bar: not both).
  expect(place(300, { top: 24, bottom: 0 }, 844)).toEqual({ bottom: 312, maxHeight: 496 });
  expect(place(300, { top: 24, bottom: 16 }, 844)).toEqual({ bottom: 312, maxHeight: 496 });
  // A phone on its side: the list keeps to the room between the status bar and the keyboard.
  expect(place(200, { top: 24, bottom: 16 }, 390)).toEqual({ bottom: 212, maxHeight: 142 });
  // No room at all: a few rows' height rather than a negative one (the list scrolls).
  expect(place(500, { top: 24, bottom: 16 }, 390)).toEqual({ bottom: 512, maxHeight: 120 });
});

// The placeholder (components/chat/ComposerFieldSlot.tsx): the field draws none of its own, which
// wrapped at a phone's width, so a long one (a long agent name, and the Japanese and Chinese
// strings, which are longer) is the slot's one line. It shows while the draft is empty, goes as
// soon as something is typed, and comes back once a multiline draft is cleared or sent. The field
// keeps it as its accessibility label.
const LONG_AGENT = "Professor Bartholomew Montgomery-Fitzwilliam";
for (const [lang, placeholder] of [
  ["en", `Tell ${LONG_AGENT} anything`],
  ["ja", `${LONG_AGENT}に話しかける`],
  ["zh", `和${LONG_AGENT}说点什么`],
] as const) {
  test(`on a phone the ${lang} placeholder with a long agent name shows while the draft is empty, also after a multiline one`, async () => {
    const tasks: string[] = [];
    const { app } = await openConsole({
      platform: "android",
      safeArea: BARS,
      location: "/e/default/chat/topic-1",
      kv: { "quail-language": lang },
      endpoints: [localEndpoint({ agent_name: LONG_AGENT })],
      api: {
        "GET /proxy:/todo/tasks": { body: { items: [] } },
        "GET /proxy:/topics": TOPICS,
        "GET /proxy:/tasks": { body: { items: [] } },
        "GET /proxy:/llm/profiles": PROFILES,
        "POST /proxy:/tasks": (request) => {
          tasks.push(String(request.json?.task ?? ""));
          return { body: { id: "task-1", status: "queued", topic_id: "topic-1" } };
        },
        "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "one\ntwo", status: "running", topic_id: "topic-1", created_at: NOW } },
      },
    });
    await app.waitFor("id:chat-composer-placeholder");
    expect(app.texts().filter((text) => text === placeholder).length).toBe(1);
    expect(app.shows(`label:${placeholder}`)).toBe(true);
    await app.type("id:chat-composer-input", "L");
    await app.waitFor("id:chat-composer-placeholder", { state: "gone" });
    await app.paste("id:chat-composer-input", { text: "ine one\nline two\nline three" });
    await app.waitUntil(() => app.value("id:chat-composer-input") === "Line one\nline two\nline three");
    expect(app.shows("id:chat-composer-placeholder")).toBe(false);
    await app.clear("id:chat-composer-input");
    await app.waitFor("id:chat-composer-placeholder");
    expect(app.texts().filter((text) => text === placeholder).length).toBe(1);
    // Sent: the field empties and the placeholder is back.
    await app.paste("id:chat-composer-input", { text: "one\ntwo" });
    await app.waitFor("id:chat-composer-placeholder", { state: "gone" });
    await app.press("id:chat-composer-send");
    await app.waitUntil(() => tasks.length === 1);
    expect(tasks[0]).toBe("one\ntwo");
    await app.waitUntil(() => app.value("id:chat-composer-input") === "");
    await app.waitFor("id:chat-composer-placeholder");
    expect(app.texts().filter((text) => text === placeholder).length).toBe(1);
  });
}
