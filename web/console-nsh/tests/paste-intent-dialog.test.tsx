// FT223: the question a pasted path asks (components/chat/PasteIntentDialog.tsx) as it lies on the
// page: two cards beside each other, as wide and as tall as one another, at every width; their words
// in the console's languages; the keyboard; a card that cannot be chosen; nothing else to press.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";

type Frame = { x: number; y: number; w: number; h: number };
const TAKE = "id:chat-paste-intent-take";
const TEXT = "id:chat-paste-intent-text";

async function openQuestion(width: number, ask: string, options: { language?: string; first?: string[]; height?: number } = {}) {
  const app = await open("./fixtures/paste-intent-app.tsx", {
    width,
    height: options.height ?? 780,
    platform: "linux",
    locale: "en-US",
    reducedMotion: true,
    host: {
      handlers: {
        "morph.boot": { runtime: "web", origin: "http://console.test", basePath: "/", location: "/", kv: { "quail-language": options.language ?? "en" }, session: {}, languages: ["en-US"], desktopVersion: "", features: [] },
        "morph.kv.set": null,
        "morph.themeColor": null,
      },
    },
  });
  await app.waitFor("id:field");
  for (const step of [...(options.first ?? []), ask]) await app.press(`id:do-${step}`);
  await app.waitFor(TEXT);
  return app;
}

const frames = (app: App) => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
const answers = (app: App) => app.texts().find((text) => text.startsWith("answers=")) ?? "";

for (const width of [320, 390, 760, 1280]) {
  for (const ask of ["file", "image", "directory"]) {
    test(`${ask}, ${width}pt: two equal cards beside each other, inside the window`, async () => {
      const app = await openQuestion(width, ask);
      await app.waitUntil(() => !!frames(app).take && !!frames(app).text && frames(app).take.h > 100);
      const { take, text } = frames(app);
      const at = JSON.stringify({ take, text });
      expect([at, take.x + take.w <= text.x && Math.abs(take.y - text.y) <= 1]).toEqual([at, true]);
      expect([at, Math.abs(take.w - text.w) <= 1 && Math.abs(take.h - text.h) <= 1]).toEqual([at, true]);
      expect([at, take.x >= 0 && text.x + text.w <= width && take.w >= 120]).toEqual([at, true]);
      expect(app.texts()).toContain(ask === "directory" ? "Add workspace" : "Upload file");
      expect(app.texts()).toContain("Insert text");
      // The cards and the close button: nothing else is pressed here.
      expect(app.count("id:chat-paste-intent-footer")).toBe(0);
    });
  }
}

test("a card is the whole answer; the keyboard reaches both and Escape is neither", async () => {
  const app = await openQuestion(760, "file");
  await app.press(TAKE);
  await app.waitUntil(() => answers(app) === 'answers=["take"] closed=1');
  await app.press("id:do-file");
  await app.waitFor(TEXT);
  await app.press(TEXT);
  await app.waitUntil(() => answers(app) === 'answers=["take","text"] closed=2');
  await app.press("id:do-file");
  await app.waitFor(TEXT);
  await app.keyboard.press("escape");
  await app.waitUntil(() => answers(app) === 'answers=["take","text","cancel"] closed=3');
  // Tab goes round the dialog alone: the close button, then the cards in their order. Since nsh
  // 0.7 the dialog opens with its first control, the close button, focused.
  for (const [tabs, key] of [[1, "enter"], [2, "space"]] as const) {
    await app.press("id:do-file");
    await app.waitFor(TEXT);
    for (let i = 0; i < tabs; i++) await app.keyboard.press("tab");
    await app.keyboard.press(key);
    await app.waitFor(TEXT, { state: "gone" });
  }
  expect(answers(app)).toContain('"cancel","take","text"]');
});

test("a directory that cannot be had: its card says why and takes no press, the text can still go in", async () => {
  const app = await openQuestion(390, "directory", { first: ["refuse"] });
  expect(app.enabled(TAKE)).toBe(false);
  expect(app.texts().some((text) => text.startsWith("Atlas runs on another machine"))).toBe(true);
  await app.press(TAKE).catch(() => {});
  expect(answers(app)).toBe("answers=[] closed=0");
  await app.press(TEXT);
  await app.waitUntil(() => answers(app).startsWith('answers=["text"]'));
});

for (const [language, words] of [
  ["zh", ["粘贴这个路径", "添加 Workspace", "插入文本"]],
  ["ja", ["このパスを貼り付け", "Workspace を追加", "テキストを挿入"]],
] as const) {
  test(`the words are the console's language's: ${language}`, async () => {
    const app = await openQuestion(760, "directory", { language });
    for (const word of words) expect(app.texts()).toContain(word);
  });
}
