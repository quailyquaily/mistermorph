// FT331, in Chrome, where a press goes to what is drawn there: in the phone layout's widths a code
// block's copy button shows without hover or focus, in the block's corner, and a press on it
// copies and shows the check; in a wide window with a mouse (what `nsh test`'s Chrome reports, so
// the page is a desktop's) it waits for the pointer or the focus, and follows a resize. A touch
// screen's page (`platform.desktop` false) is tests/chat-code-copy.test.tsx's, headless. Run:
// `nsh test --target web tests/web/chat-code-copy.test.tsx` (scripts/test.sh does with the whole
// suite). Fixture: tests/fixtures/code-copy-app.tsx.
import { expect, open, test, type App } from "nsh/test";
import { SHORT_CODE, WIDE_CODE } from "../fixtures/code-copy-app";

const COPY = "id:chat-code-copy";
const SHORT = "id:chat-code-block >> nth=0";
const WIDE = "id:chat-code-block >> nth=1";

async function openCode(options: Record<string, unknown> = {}) {
  const app = await open("../fixtures/code-copy-app.tsx", { width: 1200, height: 900, locale: "en-US", ...options } as any);
  await app.waitFor("text:After the code.");
  return app;
}

/** How visible each block's copy button is once its fade has ended, the short block's first. */
async function shown(app: App) {
  await app.wait(250);
  return [SHORT, WIDE].map((block) => app.viewStyle(`${block} >> ${COPY}`)?.effectiveOpacity);
}

for (const [name, size] of [["phone", { width: 390, height: 844 }], ["small phone", { width: 320, height: 568 }], ["phone on its side", { width: 844, height: 390 }]] as const) {
  test(`${name}: the copy button shows, and a press on it copies`, async () => {
    const app = await openCode(size);
    expect(await shown(app)).toEqual([1, 1]);
    for (const [block, code] of [[SHORT, SHORT_CODE], [WIDE, WIDE_CODE]] as const) {
      const frame = app.layout(block)!;
      const button = app.layout(`${block} >> ${COPY}`)!;
      expect(frame.x + frame.width).toBeLessThanOrEqual(size.width);
      expect([button.width, button.height]).toEqual([28, 28]);
      expect(Math.round(frame.x + frame.width - (button.x + button.width))).toBe(10);
      await app.press(`${block} >> ${COPY}`);
      await app.waitFor(`${block} >> id:chat-code-copied`);
      expect(app.clipboard()).toBe(code);
    }
    // The check goes after 1.4 s.
    await app.waitFor("id:chat-code-copied", { state: "gone", timeout: 4000 });
    expect(await shown(app)).toEqual([1, 1]);
  });
}

test("a wide window with a mouse: hidden until hover or focus, and shown once the window is narrow", async () => {
  const app = await openCode();
  expect(app.texts()).toContain("desktop: true");
  expect(await shown(app)).toEqual([0, 0]);
  await app.hover(SHORT);
  expect(await shown(app)).toEqual([1, 0]);
  await app.hover(WIDE);
  expect(await shown(app)).toEqual([0, 1]);
  await app.hover("id:code-screen");
  expect(await shown(app)).toEqual([0, 0]);
  await app.keyboard.press("tab");
  expect(await shown(app)).toEqual([1, 0]);
  // Shown, it copies as on a phone.
  await app.press(`${SHORT} >> ${COPY}`);
  await app.waitFor(`${SHORT} >> id:chat-code-copied`);
  expect(app.clipboard()).toBe(SHORT_CODE);
  await app.setViewport(390, 844);
  expect(await shown(app)).toEqual([1, 1]);
});
