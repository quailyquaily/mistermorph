// The artifact card in a browser: full screen stays the dialog it was (Android alone shows it in
// the window, tests/artifact-preview.test.tsx), with the page in the dialog's own frame and the
// card's preview back when it closes.
import { expect, open, test } from "nsh/test";

test("in a browser full screen is a dialog with the page in it, and closing gives the card its preview back", async () => {
  const app = await open("../fixtures/artifact-preview-app.tsx", { width: 1000, height: 800, locale: "en-US" });
  await app.waitUntil(() => app.texts().includes("tickets=1"));
  await app.press("id:ticket-ok");
  await app.waitFor("id:chat-artifact-frame");
  expect(app.count("id:chat-artifact-inline")).toBe(0);

  await app.press("label:Fullscreen preview");
  await app.waitFor("id:chat-artifact-fullscreen-frame");
  expect(app.shows("id:chat-artifact-fullscreen-dialog-close")).toBe(true);
  expect(app.count("id:chat-artifact-fullscreen-cover")).toBe(0);
  expect(app.count("id:chat-artifact-frame")).toBe(0);
  // The dialog's frame is most of the window.
  const frame = app.layout("id:chat-artifact-fullscreen-frame")!;
  expect(frame.width).toBeGreaterThan(900);
  expect(frame.height).toBeGreaterThan(600);

  await app.press("id:chat-artifact-fullscreen-dialog-close");
  await app.waitFor("id:chat-artifact-frame");
  await app.waitUntil(() => app.count("id:chat-artifact-fullscreen-frame") === 0);
  expect(app.texts()).toContain("tickets=1");
});
