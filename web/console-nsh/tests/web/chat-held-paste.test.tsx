// FT223, in Chrome: the text of a paste the composer's field holds goes into a real field where it was
// pasted, over its selection, around what was typed meanwhile, as one step of its undo
// (components/chat/heldPaste.ts). A browser's Console never holds text (nothing there can look at a
// path); the field here does, as the desktop app's does, so that a real caret is what is tested. A
// pasted ClipboardEvent, not the system's clipboard.
// Run: `nsh test --target web tests/web/chat-held-paste.test.tsx` (scripts/test.sh does with the whole suite).
import { expect, open, test, type App } from "nsh/test";

const INPUT = "id:chat-composer-input";
const shown = (app: App, name: string) => JSON.parse((app.texts().find((text) => text.startsWith(`${name}=`)) ?? `${name}=null`).slice(name.length + 1));

async function openHolding(draft: string) {
  const app = await open("../fixtures/composer-paste-app.tsx", { width: 800, height: 600, locale: "en-US", platform: "linux" });
  await app.waitFor(INPUT);
  await app.press("id:desktop");
  await app.press("id:hold");
  await app.waitFor(INPUT);
  await app.type(INPUT, draft);
  await app.waitUntil(() => shown(app, "draft") === draft);
  return app;
}

async function keys(app: App, ...pressed: string[]) {
  for (const key of pressed) await app.keyboard.press(key);
}

test("text goes in at the caret, at once when it is words and when it is answered when it is a path", async () => {
  const app = await openHolding("ab");
  await keys(app, "left");
  await app.paste(INPUT, { text: "-words-" });
  await app.waitUntil(() => shown(app, "draft") === "a-words-b");
  await app.paste(INPUT, { text: "/tmp/a" });
  await app.waitUntil(() => shown(app, "asked").length === 1);
  expect(shown(app, "draft")).toBe("a-words-b");
  // Typed on while it is looked at: after it, and the caret stays there.
  await keys(app, "x");
  await app.waitUntil(() => shown(app, "draft") === "a-words-xb");
  await app.press("id:none");
  await app.waitUntil(() => shown(app, "draft") === "a-words-/tmp/axb");
  await keys(app, "y");
  await app.waitUntil(() => shown(app, "draft") === "a-words-/tmp/axyb");
});

test("a path over a selection replaces it when it goes in as text, and nothing when it does not", async () => {
  const app = await openHolding("one two");
  await keys(app, "shift+left", "shift+left", "shift+left");
  await app.paste(INPUT, { text: "'/tmp/a b'" });
  await app.waitUntil(() => shown(app, "asked").length === 1);
  await app.press("id:answer");
  await app.waitUntil(() => shown(app, "question") === "/tmp/a b");
  expect(shown(app, "draft")).toBe("one two");
  await app.press("id:cancel");
  await app.waitUntil(() => shown(app, "released").length === 1);
  expect(shown(app, "draft")).toBe("one two");
  // Since nsh 0.7 a press outside the field (the buttons) ends its editing, and the field takes
  // the next paste with its caret at the end: back in it, the same word is selected again.
  await app.press(INPUT);
  await keys(app, "end", "shift+left", "shift+left", "shift+left");
  await app.paste(INPUT, { text: "'/tmp/a b'" });
  await app.press("id:answer");
  await app.waitUntil(() => shown(app, "question") === "/tmp/a b");
  await app.press("id:text");
  // The selection was still there, though the field had lost the focus to the buttons.
  await app.waitUntil(() => shown(app, "draft") === "one '/tmp/a b'");
  expect([shown(app, "attached"), shown(app, "sent")]).toEqual([[], 0]);
});

test("a delivered file beside its own path: once, as a file, and the other text stays", async () => {
  const app = await openHolding("see ");
  await app.paste(INPUT, { text: "/tmp/report.pdf", files: ["tests/fixtures/paste/report.pdf"] });
  await app.waitUntil(() => shown(app, "attached").length === 1);
  await app.paste(INPUT, { text: "words", files: ["tests/fixtures/paste/report.pdf"] });
  await app.waitUntil(() => shown(app, "attached").length === 2 && shown(app, "draft") === "see words");
  expect([shown(app, "question"), shown(app, "asked")]).toEqual(["", []]);
});
