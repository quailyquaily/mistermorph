// The software keyboard in a real browser (lib/softKeyboard.ts `keyboardCover`): nsh's web runtime
// runs the app in a hidden frame of the page (nsh-platform-web, browser/runtime.js), whose window is
// 0 tall and is never resized by a keyboard; the keyboard is read from the page's visual viewport.
// Before, it was read from the frame's, and every dialog layer on a phone's browser stood on no
// keyboard at all (tests/dialog-keyboard.test.tsx has the layers' frames).
import { expect, open, test } from "nsh/test";
import type { App } from "nsh/test";

type State = { os: string; framed: boolean; ownHeight: number; pageHeight: number; moved: number; cover: { keyboard: number; pan: number; layerAboveKeyboard: boolean } };
const state = (app: App) => JSON.parse(app.texts().find((text) => text.startsWith("state="))!.slice(6)) as State;

test("the keyboard is read from the page's visual viewport, past the hidden frame the app runs in", async () => {
  const app = await open("../fixtures/page-keyboard-app.tsx", { width: 400, height: 800, locale: "en-US" } as any);
  await app.waitFor("id:up");
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("state=")));
  const before = state(app);
  expect(before.os).toBe("web");
  // The app's own window is the hidden frame's: nothing to read there.
  expect(before.framed).toBe(true);
  expect(before.ownHeight).toBe(0);
  expect(before.pageHeight).toBeGreaterThan(300);
  expect(before.cover).toEqual({ keyboard: 0, pan: 0, layerAboveKeyboard: false });
  await app.press("id:up");
  await app.waitUntil(() => state(app).moved === 1);
  expect(state(app).cover).toEqual({ keyboard: 300, pan: 0, layerAboveKeyboard: false });
  await app.press("id:down");
  await app.waitUntil(() => state(app).moved === 2);
  expect(state(app).cover).toEqual({ keyboard: 0, pan: 0, layerAboveKeyboard: false });
  app.dispose();
});
