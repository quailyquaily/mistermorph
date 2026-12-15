// The agent's reaction to a sent message (ChatHistoryItem, userBubble.ts REACTION_CLASS): its emoji
// hangs on the bubble's bottom left corner, half over it, where it used to be a line of its own
// between the bubble and the time. It is out of the row's layout: a reaction that comes later moves
// neither the bubble nor the time and buttons under it, and it ends above that row. Only a sent
// message shows one, and a message nobody reacted to shows none.
// The fixture: tests/fixtures/chat-reaction-app.tsx.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { REACTION_CLASS } from "../components/chat/userBubble";

type Frame = { x: number; y: number; w: number; h: number };

const WIDTHS = [
  { name: "a desktop", width: 1280, platform: "linux" as const },
  { name: "a phone", width: 390, platform: "android" as const },
];

const prefixed = (app: App, prefix: string) => (app.texts().find((text) => text.startsWith(prefix)) ?? prefix).slice(prefix.length);
const frames = (app: App) => JSON.parse(prefixed(app, "frames:") || "{}") as Record<string, Frame>;

async function waitParts(app: App, names: string[]) {
  await app.waitUntil(() => names.every((name) => Boolean(frames(app)[name])));
  // Let a second layout pass (fonts) report too.
  await app.wait(100);
}

async function openReactions(width: number, platform: "linux" | "android") {
  const app = await open("./fixtures/chat-reaction-app.tsx", { width, height: 1200, platform, locale: "en-US" });
  await waitParts(app, ["plain:bubble", "plain:actions", "reacted:reaction", "short:reaction", "file-only:reaction", "late:bubble", "late:actions"]);
  return app;
}

const right = (frame: Frame) => frame.x + frame.w;
const bottom = (frame: Frame) => frame.y + frame.h;
const near = (a: number, b: number, within = 0.5) => Math.abs(a - b) <= within;

/** The reaction hangs on the bubble's bottom left corner: 8pt out, 6pt below, the rest over the bubble. */
function expectOnCorner(reaction: Frame, bubble: Frame, actions: Frame, what: string) {
  const where = `${what}: reaction ${JSON.stringify(reaction)} on bubble ${JSON.stringify(bubble)}, actions ${JSON.stringify(actions)}`;
  const ok =
    reaction.w >= 20 &&
    near(reaction.h, 20) &&
    near(reaction.x, bubble.x - 8) &&
    near(bottom(reaction), bottom(bubble) + 6) &&
    // Over the corner itself: it reaches into the bubble both ways, and stays in its left half and
    // under its top.
    right(reaction) > bubble.x + 4 &&
    reaction.y < bottom(bubble) - 4 &&
    reaction.y >= bubble.y - 0.5 &&
    // Short of the time and buttons under the bubble.
    bottom(reaction) < actions.y;
  expect({ where, ok }).toEqual({ where, ok: true });
}

test("the reaction is absolute on the bubble's bottom left", () => {
  expect(REACTION_CLASS).toBe("absolute -bottom-[6px] -left-2 h-5 min-w-5 items-center justify-center");
});

for (const item of WIDTHS) {
  test(`on ${item.name} a reaction hangs on its bubble's bottom left corner; a message without one shows none`, async () => {
    const app = await openReactions(item.width, item.platform);
    const all = frames(app);
    for (const region of ["reacted", "short", "file-only"]) {
      expect({ region, shown: app.count(`id:v-${region} >> id:chat-message-reaction`) }).toEqual({ region, shown: 1 });
      expectOnCorner(all[`${region}:reaction`], all[`${region}:bubble`], all[`${region}:actions`], region);
    }
    expect(app.count("id:v-reacted >> label:Agent reaction")).toBe(1);
    expect(app.texts().includes("👍")).toBe(true);
    // No reaction, no badge; and a reply never shows one.
    for (const region of ["plain", "late", "reply"]) {
      expect({ region, shown: app.count(`id:v-${region} >> id:chat-message-reaction`) }).toEqual({ region, shown: 0 });
      expect(all[`${region}:reaction`]).toBe(undefined);
    }
    expect(app.count("label:Agent reaction")).toBe(3);
  });
}
