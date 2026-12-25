// In Chrome, long continuous tokens in a sent message (ASCII runs, URLs, base64, editing state,
// canvas action titles and bubbles with files) must stay inside the mobile viewport and available
// width, while desktop bubbles still cap at 557pt.
// Run: `nsh test --target web tests/web/chat-user-bubble-wrap.test.tsx`.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";

type Frame = { x: number; y: number; w: number; h: number };

const LONG_REGIONS = ["ascii", "url", "base64", "editing", "canvas-action", "canvas-action-title", "with-files", "reacted"] as const;
const REQUIRED_PARTS = [
  "short:bubble",
  "short:actions",
  "system:text",
  ...LONG_REGIONS.flatMap((region) => [`${region}:bubble`, `${region}:text`, `${region}:actions`]),
  "reacted:reaction",
  "with-files:file-0",
];

const prefixed = (app: App, prefix: string) => (app.texts().find((text) => text.startsWith(prefix)) ?? prefix).slice(prefix.length);
const frames = (app: App) => JSON.parse(prefixed(app, "frames:") || "{}") as Record<string, Frame>;
const meta = (app: App) => JSON.parse(prefixed(app, "meta:") || "{}") as { width: number; gutter: number };

const right = (frame: Frame) => frame.x + frame.w;
const near = (a: number, b: number, within = 1.5) => Math.abs(a - b) <= within;

async function openFixture(width: number) {
  const app = await open("../fixtures/chat-user-bubble-wrap-app.tsx", { width, height: 2600, locale: "en-US" });
  await app.waitUntil(() => REQUIRED_PARTS.every((name) => Boolean(frames(app)[name])));
  await app.wait(100);
  return app;
}

for (const width of [320, 390] as const) {
  test(`Chrome at ${width}pt: long unbroken user bubbles stay within viewport and available width`, async () => {
    const app = await openFixture(width);
    const all = frames(app);
    const { gutter } = meta(app);
    const sideRoom = Math.min(144, Math.max(48, width * 0.1));
    const rightInset = 8;
    const minLeft = gutter + sideRoom;
    const maxRight = width - gutter - rightInset;
    const available = maxRight - minLeft;

    const short = all["short:bubble"];
    expect(short.w).toBeLessThan(available - 40);

    for (const region of LONG_REGIONS) {
      const bubble = all[`${region}:bubble`];
      const text = all[`${region}:text`];
      const actions = all[`${region}:actions`];
      const diag = { region, width, available, minLeft, maxRight, bubble, text, actions };

      expect({ ...diag, inViewportLeft: bubble.x >= 0 }).toEqual({ ...diag, inViewportLeft: true });
      expect({ ...diag, respectsSideRoom: bubble.x >= minLeft - 1 }).toEqual({ ...diag, respectsSideRoom: true });
      expect({ ...diag, inViewportRight: right(bubble) <= maxRight + 1 }).toEqual({ ...diag, inViewportRight: true });
      expect({ ...diag, withinAvailable: bubble.w <= available + 1 }).toEqual({ ...diag, withinAvailable: true });
      expect({ ...diag, textInsideBubble: text.x >= bubble.x - 1 && right(text) <= right(bubble) + 1 }).toEqual({
        ...diag,
        textInsideBubble: true,
      });
      expect({ ...diag, wrappedMultiline: bubble.h > short.h }).toEqual({ ...diag, wrappedMultiline: true });
      expect({ ...diag, actionsAligned: near(right(actions), right(bubble)) }).toEqual({ ...diag, actionsAligned: true });
    }
  });
}

test("Chrome at 1280pt: long user bubbles cap at 557pt and short bubbles stay compact", async () => {
  const app = await openFixture(1280);
  const all = frames(app);
  expect(all["short:bubble"].w).toBeLessThan(120);
  for (const region of LONG_REGIONS) {
    const bubble = all[`${region}:bubble`];
    expect({ region, w: bubble.w, capped: bubble.w <= 557 + 1 }).toEqual({ region, w: bubble.w, capped: true });
  }
});
