// A skill_install approval card keeps its long values inside it (FT178). Its rows put several texts
// side by side in a wrapping row, and a text wider than the row kept its whole width, so a GitHub
// source (its link carries the whole commit), a finding's title or file:line, a note's evidence and
// a coverage gap's path ran past the card's right border on a phone. Now every such text may shrink
// to the row and wraps inside, breaking inside a long unbroken run; short values still sit on one
// line, the source is still one link to the whole URL, and folds still open and close.
// The fixture: tests/fixtures/skill-install-preview-app.tsx.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { EVIDENCE } from "./fixtures/skillPreviewValues";

type Frame = { x: number; y: number; w: number; h: number };
type Report = { width: number; case: string; frames: Record<string, Frame> };

const report = (app: App): Report => {
  const text = app.texts().find((line) => line.startsWith("frames:"));
  return JSON.parse(text ? text.slice("frames:".length) : '{"width":0,"case":"","frames":{}}');
};

// The parts each case must report: every long value, and a short finding for comparison.
const LONG_PARTS: Record<string, string[]> = {
  complete: [
    "source",
    "finding:0",
    "finding-title:0",
    "finding-place:0",
    "finding-evidence:0",
    "finding:1",
    "finding-title:1",
    "finding-place:1",
    "finding:3",
    "finding-title:3",
    "finding-place:3",
    "note:4",
    "note-title:4",
    "note-place:4",
    "note-evidence:4",
    "note:5",
    "note-title:5",
    "caret:r-complete:skill:finding:0",
    "caret:r-complete:skill:finding:2",
  ],
};

async function openCase(width: number, platform: "android" | undefined, name: string, parts: string[]) {
  const app = await open("./fixtures/skill-install-preview-app.tsx", { width, height: 4000, locale: "en-US", platform });
  await app.press(`id:case-${name}`);
  await settle(app, name, ["preview", ...parts]);
  return app;
}

async function settle(app: App, name: string, parts: string[]) {
  await app.waitUntil(() => {
    const now = report(app);
    return now.case === name && parts.every((part) => Boolean(now.frames[part]));
  });
  // Let a second layout pass report too.
  await app.wait(100);
}

const right = (frame: Frame) => frame.x + frame.w;

/** Every reported part lies within the card's content box, which lies within the window. */
function expectInsideCard(now: Report) {
  const card = now.frames.preview;
  expect(right(card) <= now.width + 0.5).toBe(true);
  for (const [name, frame] of Object.entries(now.frames)) {
    const where = `${now.case} ${name}: ${JSON.stringify(frame)} in ${JSON.stringify(card)}`;
    const ok = frame.x >= card.x - 0.5 && right(frame) <= right(card) + 0.5;
    expect({ where, ok }).toEqual({ where, ok: true });
  }
}

test("on a phone, folds still open and close, and an empty review and an expired preview stay inside", async () => {
  const app = await openCase(360, undefined, "complete", LONG_PARTS.complete);
  await app.press("role:button[Notes (2)]");
  expect(app.texts().includes(EVIDENCE)).toBe(true); // still in the critical finding's evidence box
  expect(app.shows("text:Long evidence note")).toBe(false);
  await app.press("role:button[Notes (2)]");
  await app.waitFor("text:Long evidence note");

  await app.press("id:case-empty");
  await settle(app, "empty", []);
  await app.waitFor("text:No issues detected within the reviewed scope.");
  expectInsideCard(report(app));

  await app.press("id:case-expired");
  await app.waitFor("text:/preview has expired/");
  await settle(app, "expired", ["error:PhInfo"]);
  expectInsideCard(report(app));
});
