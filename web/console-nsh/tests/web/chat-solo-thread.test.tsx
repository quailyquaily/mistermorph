// FT203, in Chrome, where a press goes to what is drawn there: a work thread's card opens its thread
// once from its text and from the summary's plain text (selectable, so the press is on text), while
// the summary's link, inline code, copy button and artifact card keep their presses, disabled ones
// too; Tab reaches the card's link, Enter opens it. Run: `nsh test --target web
// tests/web/chat-solo-thread.test.tsx` (scripts/test.sh does with the whole suite).
import { expect, open, test, type App } from "nsh/test";

const CARD = "id:chat-solo-thread.card";
const SUMMARY = "id:chat-solo-thread.summary.done";

async function openCards(options: Record<string, unknown> = {}) {
  const app = await open("../fixtures/solo-thread-app.tsx", { width: 1000, height: 1500, locale: "en-US", ...options } as any);
  await app.waitFor(`${CARD}.running`);
  return app;
}

async function pressed(app: App, selector: string) {
  await app.press(selector);
  await app.wait(50);
  const line = app.texts().find((text) => text.startsWith("opened: ")) || "";
  await app.press("id:before");
  return line.slice("opened: ".length).split(";")[0];
}

for (const [name, size] of [["desktop", { width: 1000, height: 1500 }], ["phone", { width: 390, height: 1700 }]] as const) {
  test(`${name}: a press on any part of the card opens it once; the summary's controls act alone`, async () => {
    const app = await openCards(size);
    for (const region of ["id:chat-solo-thread-title", "id:chat-solo-thread-workspace", "text:Work thread started", "id:chat-solo-participant-name"]) {
      expect(await pressed(app, `${CARD}.running >> ${region}`)).toBe("card");
      expect(await pressed(app, `${SUMMARY} >> ${region.replace("started", "done")}`)).toBe("summary");
    }
    expect(await pressed(app, `${SUMMARY} >> id:chat-solo-thread-state.done`)).toBe("summary");
    expect(await pressed(app, `${SUMMARY} >> text:/plain words/`)).toBe("summary");
    expect(await pressed(app, `${SUMMARY} >> id:chat-code-block`)).toBe("summary");
    expect(await pressed(app, `${SUMMARY} >> id:chat-code-copy`)).toBe("none");
    expect(await pressed(app, `${SUMMARY} >> text:report.html`)).toBe("none");
    expect(await pressed(app, `${SUMMARY} >> id:chat-artifact >> nth=0 >> label:Expand preview`)).toBe("none");
    await app.waitFor("text:/tickets: 1$/");
    // The link in the text, not the text around it.
    expect(await pressed(app, `${SUMMARY} >> text:the source >> nth=1`)).toBe("none");
    expect(app.openedUrls()).toEqual(["https://example.com/report"]);
    for (const state of ["waiting", "done", "failed", "canceled"]) {
      await app.press(`id:state-${state}`);
      await app.waitFor(`${CARD}.${state} >> id:chat-solo-thread-state.${state}`);
      expect(app.count("id:chat-solo-thread-beam")).toBe(0);
      expect(await pressed(app, `${CARD}.${state} >> id:chat-solo-thread-state.${state}`)).toBe("card");
    }
  });
}

test("Tab reaches the card's link, which shows the focus; Enter opens the thread once", async () => {
  const app = await openCards();
  const link = `${CARD}.running >> id:chat-solo-thread-link`;
  const rest = app.viewStyle(link)?.backgroundColor;
  for (let i = 0; i < 30 && app.viewStyle(link)?.backgroundColor === rest; i++) await app.keyboard.press("tab");
  expect(app.viewStyle(link)?.backgroundColor).not.toBe(rest);
  await app.keyboard.press("enter");
  await app.waitFor("text:/^opened: card;/");
  await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  await app.waitFor("text:/^opened: card summary;/");
});

test("model profile metadata renders and pressing it opens the thread once", async () => {
  const app = await openCards();
  await app.press("id:avatar");
  await app.press("id:model-profile");
  await app.waitFor(`${CARD}.running >> id:chat-solo-thread-model-profile`);
  expect(await pressed(app, `${CARD}.running >> id:chat-solo-thread-model-profile`)).toBe("card");
  expect(await pressed(app, `${SUMMARY} >> id:chat-solo-thread-model-profile`)).toBe("summary");
});
