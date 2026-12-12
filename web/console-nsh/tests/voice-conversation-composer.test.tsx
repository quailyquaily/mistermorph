// The composer's part of a voice conversation: its button beside the mic, and, in a conversation,
// its bar (what it does now, and what a tap on it does) in place of the mic.
import { expect, open, test } from "nsh/test";

test("the conversation's button stands beside the mic; in a conversation its bar says what it does and takes the tap", async () => {
  const app = await open("./fixtures/talk-composer-app.tsx", { width: 800, height: 700, locale: "en-US", platform: "linux" } as any);
  await app.waitFor("id:chat-composer-talk");
  await app.waitFor("id:chat-composer-voice");
  await app.waitFor("label:Voice conversation");
  expect(app.count("id:chat-composer-talk-strip")).toBe(0);
  await app.press("id:chat-composer-talk");
  await app.waitFor("heard=talk");

  // Listening: the bar, the button now ends the conversation, and the mic is away.
  await app.press("id:next");
  await app.waitFor("id:chat-composer-talk-strip");
  await app.waitFor("Listening...");
  await app.waitFor("label:End voice conversation");
  expect(app.count("id:chat-composer-voice")).toBe(0);
  expect(app.count("id:chat-composer-talk-dot.listening")).toBe(1);

  await app.press("id:next");
  await app.waitFor("Hearing you...");
  await app.waitFor("Tap to send");
  await app.press("id:chat-composer-talk-strip");
  await app.waitFor("heard=talk,interrupt");

  await app.press("id:next");
  await app.waitFor("Thinking...");
  await app.press("id:next");
  await app.waitFor("Speaking...");
  await app.waitFor("Tap to interrupt");

  // Over: the bar goes and the mic is back.
  await app.press("id:next");
  await app.waitFor("id:chat-composer-talk-strip", { state: "gone" });
  await app.waitFor("id:chat-composer-voice");
});
