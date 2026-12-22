// A code block's copy button in a reply (components/chat/ChatMarkdown.tsx, FT331): always shown in
// the phone layout (a narrow window on a desktop too) and on touch screens at any width, which
// have no hover; in a desktop's wide window it shows while the pointer is over the block or the
// button has the focus, as before. It copies the block's code and shows a check for 1.4 s
// everywhere, and sits in the room the block keeps for it, over no code, the block's code still
// scrolling sideways under a finger. tests/web/chat-code-copy.test.tsx looks at it in Chrome.
// Fixture: tests/fixtures/code-copy-app.tsx.
import { expect, open, test, type App } from "nsh/test";
import { MOBILE_BREAKPOINT } from "../lib/layout";
import { SHORT_CODE, WIDE_CODE } from "./fixtures/code-copy-app";

const BLOCK = "id:chat-code-block";
const COPY = "id:chat-code-copy";
const SHORT = `${BLOCK} >> nth=0`;
const WIDE = `${BLOCK} >> nth=1`;

async function openCode(options: Record<string, unknown> = {}) {
  const app = await open("./fixtures/code-copy-app.tsx", { width: 1200, height: 900, locale: "en-US", platform: "linux", ...options } as any);
  await app.waitFor("text:After the code.");
  return app;
}

/** How visible each block's copy button is, the short block's first. */
function shown(app: App) {
  return [SHORT, WIDE].map((block) => app.viewStyle(`${block} >> ${COPY}`)?.effectiveOpacity);
}

for (const [name, options] of [
  ["a phone", { width: 390, height: 844, platform: "android" }],
  ["an iPhone", { width: 390, height: 844, platform: "ios" }],
  ["a phone on its side", { width: 844, height: 390, platform: "android" }],
  ["a small phone", { width: 320, height: 568, platform: "ios" }],
  ["a tablet in the desktop layout", { width: 1200, height: 900, platform: "android" }],
  ["an iPad in the desktop layout", { width: 1200, height: 900, platform: "ios" }],
  ["a narrow desktop window", { width: 390, height: 844, platform: "linux" }],
  ["a desktop window at the breakpoint", { width: MOBILE_BREAKPOINT, height: 900, platform: "macos" }],
  ["a narrow browser window", { width: 600, height: 900, platform: "web" }],
] as const) {
  test(`${name}: the copy button shows without hover or focus`, async () => {
    const app = await openCode(options);
    expect(app.count(COPY)).toBe(2);
    expect(shown(app)).toEqual([1, 1]);
    expect(app.shows(`${SHORT} >> ${COPY}`)).toBe(true);
    // A button named for what it does, for assistive technologies too.
    expect(app.count(`${SHORT} >> role:button[Copy code]`)).toBe(1);
    expect(app.enabled(`${SHORT} >> ${COPY}`)).toBe(true);
  });
}

for (const platform of ["linux", "macos", "windows", "web"] as const) {
  test(`a wide ${platform} window: the copy button shows on hover and on focus only`, async () => {
    const app = await openCode({ platform, width: MOBILE_BREAKPOINT + 1 });
    expect(shown(app)).toEqual([0, 0]);
    // The pointer over a block shows that block's button alone.
    await app.hover(SHORT);
    expect(shown(app)).toEqual([1, 0]);
    await app.hover(WIDE);
    expect(shown(app)).toEqual([0, 1]);
    await app.hover("text:After the code.");
    expect(shown(app)).toEqual([0, 0]);
    // The keyboard reaches it, and the focus shows it.
    await app.keyboard.press("tab");
    expect(shown(app)).toEqual([1, 0]);
    await app.keyboard.press("tab");
    expect(shown(app)).toEqual([0, 1]);
  });
}

test("a desktop window resized across the breakpoint: the button follows the layout", async () => {
  const app = await openCode();
  expect(shown(app)).toEqual([0, 0]);
  await app.setViewport(MOBILE_BREAKPOINT, 900);
  expect(shown(app)).toEqual([1, 1]);
  await app.setViewport(MOBILE_BREAKPOINT + 1, 900);
  expect(shown(app)).toEqual([0, 0]);
  await app.setViewport(390, 844);
  expect(shown(app)).toEqual([1, 1]);
  // A touch screen shows it at every width.
  const tablet = await openCode({ platform: "android" });
  await tablet.setViewport(390, 844);
  expect(shown(tablet)).toEqual([1, 1]);
  await tablet.setViewport(1200, 900);
  expect(shown(tablet)).toEqual([1, 1]);
});

for (const [name, options] of [
  ["a phone", { width: 390, height: 844, platform: "android" }],
  ["a wide desktop window", {}],
] as const) {
  test(`${name}: copy copies the block's code and shows the check for 1.4 s`, async () => {
    const app = await openCode({ ...options, clock: {} });
    expect(app.count("id:chat-code-copied")).toBe(0);
    await app.press(`${SHORT} >> ${COPY}`);
    expect(app.clipboard()).toBe(SHORT_CODE);
    expect(app.count(`${SHORT} >> id:chat-code-copied`)).toBe(1);
    expect(app.count("id:chat-code-copied")).toBe(1);
    // The other block's code is its own; a second copy starts the 1.4 s over.
    await app.press(`${WIDE} >> ${COPY}`);
    expect(app.clipboard()).toBe(WIDE_CODE);
    await app.clock!.runFor(1000);
    await app.press(`${WIDE} >> ${COPY}`);
    expect(app.count(`${SHORT} >> id:chat-code-copied`)).toBe(1);
    await app.clock!.runFor(500);
    expect(app.count(`${SHORT} >> id:chat-code-copied`)).toBe(0);
    expect(app.count(`${WIDE} >> id:chat-code-copied`)).toBe(1);
    await app.clock!.runFor(1000);
    expect(app.count("id:chat-code-copied")).toBe(0);
    expect(app.count(COPY)).toBe(2);
  });
}

for (const [name, width] of [["a phone", 390], ["a small phone", 320]] as const) {
  test(`${name}: the button is in the block's corner, over no code, and the code scrolls under a finger`, async () => {
    const app = await openCode({ width, height: 844, platform: "android" });
    for (const [block, code] of [[SHORT, SHORT_CODE], [WIDE, "console.log(report.status);"]] as const) {
      const frame = app.layout(block)!;
      const button = app.layout(`${block} >> ${COPY}`)!;
      const text = app.layout(`${block} >> text:/${code.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&")}/`)!;
      // Inside the window and the block, at its top right corner, a 28pt square.
      expect(frame.x).toBeGreaterThanOrEqual(0);
      expect(frame.x + frame.width).toBeLessThanOrEqual(width);
      expect([button.width, button.height]).toEqual([28, 28]);
      expect(button.hidden || button.clipped).toBe(false);
      expect(Math.round(frame.x + frame.width - (button.x + button.width))).toBe(10);
      expect(Math.round(button.y - frame.y)).toBe(10);
      // The code starts below it.
      expect(text.y).toBeGreaterThanOrEqual(button.y + button.height);
    }
    // The wide block's code scrolls sideways under a finger, also one that lands on the button's
    // row; the button stays in the corner, and the block has not widened or moved.
    const code = `${WIDE} >> text:/console\\.log/`;
    const before = { block: app.layout(WIDE)!, button: app.layout(`${WIDE} >> ${COPY}`)!, code: app.layout(code)! };
    await app.scroll(code, 300);
    expect(app.layout(code)!.x).toBe(before.code.x - 300);
    await app.drag(code, { x: -120 });
    expect(app.layout(code)!.x).toBeLessThan(before.code.x - 300);
    expect(app.layout(WIDE)).toEqual(before.block);
    expect(app.layout(`${WIDE} >> ${COPY}`)).toEqual(before.button);
    // Still pressed where it is, over the code's reserved room.
    await app.press(`${WIDE} >> ${COPY}`);
    expect(app.clipboard()).toBe(WIDE_CODE);
    // The short block's code fits: nothing to scroll.
    await expect(app.scroll(`${SHORT} >> text:/go test/`, 40)).rejects.toThrow();
    // A finger that lands on the button and moves up scrolls the page, as anywhere on the block,
    // and presses nothing.
    await app.press(`${SHORT} >> ${COPY}`);
    await app.drag(`${WIDE} >> ${COPY}`, { y: -100 });
    expect(app.layout(WIDE)!.y).toBeLessThan(before.block.y);
    expect(app.clipboard()).toBe(SHORT_CODE);
  });
}
