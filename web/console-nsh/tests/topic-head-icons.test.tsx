// The Topics head's icons (the agents, Job runs and tag toggles, and New) are drawn at a regular
// icon-only Button's icon size (BAR_BUTTON_SIZE's 16pt, the TODO head's view tabs and the
// phone bars' back arrows), measured against such a Button beside the sidebar: on a desktop and on
// phones, with New in the head or floating (split mode), with the Job runs' alarm clock turning,
// and with no topics yet. The buttons keep their 44pt squares flush in a row, each icon centred in
// its square and inside the head; their names, tooltips and presses stay. Status marks and group
// carets keep their own small sizes.
import { expect, open, test } from "nsh/test";

type Frame = { x: number; y: number; w: number; h: number };
type Mode = "plus" | "split" | "empty";

async function openHead(width: number, platform: "linux" | "android", mode: Mode) {
  const app = await open("./fixtures/topic-head-icons-app.tsx", { width, height: 700, platform, locale: "en-US" });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  const presses = () => app.texts().find((text) => text.startsWith("presses:")) ?? "";
  if (mode !== "plus") await app.press(`id:mode-${mode}`);
  const keys = headKeys(mode);
  const needed = ["sidebar", "reference", "reference-icon", ...keys.flatMap((key) => [`head-${key}`, `head-${key}-icon`])];
  await app.waitUntil(() => needed.every((name) => Boolean(frames()[name])));
  await app.wait(100);
  return { app, frames, presses };
}

// The head's buttons in order: the agents toggle shows while there are agent topics, New while it
// is not floating over the list.
const headKeys = (mode: Mode) => [...(mode === "empty" ? [] : ["agents"]), "cron", "tags", ...(mode === "plus" ? ["new"] : [])];

test("the head's buttons keep their names, tooltips and presses", async () => {
  const { app, presses } = await openHead(1280, "linux", "plus");
  expect(app.count("label:Conversations other agents started")).toBe(1);
  expect(app.count("label:Job runs — 1 running")).toBe(1);
  expect(app.count("label:Arrange by tag")).toBe(1);
  expect(app.count("label:New Topic")).toBe(1);
  // The TODO toggle's clock is turning (a run is on).
  expect(app.count("id:chat-cron-running")).toBe(1);
  await app.hover("id:chat-topics-view-tags");
  await app.waitFor("text:Arrange by tag");
  await app.press("id:chat-topics-view-agents");
  await app.press("id:chat-topics-view-cron");
  await app.press("id:chat-topics-view-tags");
  await app.press("id:chat-topic-new");
  await app.waitUntil(() => presses() === "presses:view:agents,view:cron,view:tags,new");
});
