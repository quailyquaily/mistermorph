// The time above a reply and the progress beside it (ChatStatusMark, ChatStatusCard): on a reply's
// summary line the time or duration is centred with the plan, activity and reasoning columns,
// whatever the reply's state; alone it keeps to its side, a sent message's at the right.
import { expect, open, test } from "nsh/test";

type Frame = { x: number; y: number; w: number; h: number };

async function openGallery() {
  const app = await open("./fixtures/chat-status-line-app.tsx", { width: 900, height: 900, platform: "linux", locale: "en-US" });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  await app.waitUntil(() => Boolean(frames()["sent-mark"] && frames()["running-mark"]));
  return { app, frames };
}

test("a reply with no time still shows its details trigger", async () => {
  const { app, frames } = await openGallery();
  expect(frames()["timeless-mark"]).toBeUndefined();
  expect(app.shows("id:line-timeless >> id:chat-status-details")).toBe(true);
  expect(app.shows("id:line-timeless >> id:chat-status-plan")).toBe(false);
  expect(app.count("id:line-timeless >> id:chat-history-status")).toBe(0);
});
