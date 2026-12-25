// Long continuous tokens in a sent message (ASCII runs, URLs, base64, editing state, canvas action
// titles and bubbles carrying files) must stay inside the mobile viewport and available width,
// wrapping instead of pushing the bubble past the left edge, while desktop bubbles still cap at
// 557pt and short bubbles stay compact.
// The fixture: tests/fixtures/chat-user-bubble-wrap-app.tsx.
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
const bottom = (frame: Frame) => frame.y + frame.h;
const near = (a: number, b: number, within = 1) => Math.abs(a - b) <= within;

async function openFixture(width: number, platform: "linux" | "android") {
  const app = await open("./fixtures/chat-user-bubble-wrap-app.tsx", { width, height: 2400, platform, locale: "en-US" });
  await app.waitUntil(() => REQUIRED_PARTS.every((name) => Boolean(frames(app)[name])));
  await app.wait(100);
  return app;
}

for (const width of [320, 390] as const) {
  test(`at ${width}pt phone width, long unbroken user bubbles stay within the viewport and available width`, async () => {
    const app = await openFixture(width, "android");
    const all = frames(app);
    const { gutter } = meta(app);
    const sideRoom = Math.min(144, Math.max(48, width * 0.1));
    const rightInset = 8;
    const minLeft = gutter + sideRoom;
    const maxRight = width - gutter - rightInset;
    const available = maxRight - minLeft;

    const short = all["short:bubble"];
    expect(short.w).toBeLessThan(available - 40);
    expect(near(right(short), maxRight)).toBe(true);

    for (const region of LONG_REGIONS) {
      const bubble = all[`${region}:bubble`];
      const text = all[`${region}:text`];
      const actions = all[`${region}:actions`];
      const diag = { region, width, available, minLeft, maxRight, bubble, text, actions };

      expect({ ...diag, inViewportLeft: bubble.x >= 0 }).toEqual({ ...diag, inViewportLeft: true });
      expect({ ...diag, respectsSideRoom: bubble.x >= minLeft - 0.5 }).toEqual({ ...diag, respectsSideRoom: true });
      expect({ ...diag, inViewportRight: right(bubble) <= maxRight + 0.5 }).toEqual({ ...diag, inViewportRight: true });
      expect({ ...diag, withinAvailable: bubble.w <= available + 0.5 }).toEqual({ ...diag, withinAvailable: true });
      expect({ ...diag, textInsideBubble: text.x >= bubble.x - 0.5 && right(text) <= right(bubble) + 0.5 }).toEqual({
        ...diag,
        textInsideBubble: true,
      });
      expect({ ...diag, wrappedMultiline: bubble.h > short.h }).toEqual({ ...diag, wrappedMultiline: true });
      expect({ ...diag, actionsAligned: near(right(actions), right(bubble)) }).toEqual({ ...diag, actionsAligned: true });
    }

    // The reaction badge still hangs on the constrained bubble's bottom-left corner.
    const reacted = all["reacted:bubble"];
    const reaction = all["reacted:reaction"];
    expect(near(reaction.x, reacted.x - 8)).toBe(true);
    expect(near(bottom(reaction), bottom(reacted) + 6)).toBe(true);

    // The editing bubble keeps its editing testID, and canvas action keeps its structure.
    expect(app.count("id:v-editing >> id:chat-user-bubble.editing")).toBe(1);
    expect(app.count("id:v-canvas-action >> id:chat-canvas-action")).toBe(1);

    // A system message still spans the full conversation column (not constrained by user sideRoom).
    // Its dashed box has 1pt border + 14pt horizontal padding (px-3.5) on each side.
    const systemText = all["system:text"];
    expect(near(systemText.x, gutter + 15)).toBe(true);
    expect(near(systemText.w, width - 2 * gutter - 30)).toBe(true);
  });
}

test("at 1280pt desktop width, long user bubbles cap at 557pt and short bubbles stay compact", async () => {
  const app = await openFixture(1280, "linux");
  const all = frames(app);
  expect(all["short:bubble"].w).toBeLessThan(120);
  for (const region of LONG_REGIONS) {
    const bubble = all[`${region}:bubble`];
    expect({ region, w: bubble.w, capped: bubble.w <= 557 + 0.5 }).toEqual({ region, w: bubble.w, capped: true });
  }
  const systemText = all["system:text"];
  expect(near(systemText.w, 612 - 30)).toBe(true);
});
