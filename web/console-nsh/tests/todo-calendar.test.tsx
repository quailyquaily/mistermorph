// The job calendar (TodoCalendar) and the chosen day's list (TodoDayList), on a clock that stands
// still and a runtime made in the fixture (tests/fixtures/todo-calendar-app.tsx: its jobs and what
// ran are listed there). Today is Monday, 23 November 2026, 09:02.
//
// Past days show what ran and future days what is planned. A repeating run that went as usual is
// a mark beside the day number; a cell's text is only what differs. The strip names the repeating
// jobs once and unfolds the cells; the day's list is complete, a chained run under the run that
// started it. On a phone the cells are marks alone and the list follows the grid.
//
// Headless runs draw nothing to look at: these check what is shown, in which order, and where the
// parts lie (frames), not colours, type or the marks' shapes. The grouping and folding rules are
// tested without the framework in components/todo/calendar-runs.test.mjs.
import { expect, open, test } from "nsh/test";

type Frame = { x: number; y: number; w: number; h: number };
type App = Awaited<ReturnType<typeof open>>;

async function openCalendar(width = 1280, height = 900) {
  const app = await open("./fixtures/todo-calendar-app.tsx", { width, height, platform: "linux", locale: "en-US" });
  await app.waitFor("text:history=1");
  await app.waitFor("id:todo-calendar-day-2026-11-17");
  return app;
}

const day = (date: number) => `id:todo-calendar-day-2026-11-${String(date).padStart(2, "0")}`;
const marks = (app: App, date: number, kind: string) => app.count(`${day(date)} >> id:todo-calendar-mark-${kind}`);
const writes = (app: App, date: number, text: string) => app.shows(`${day(date)} >> text:${text}`);
const frames = (app: App) => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
/** The day list's texts, in order (from its title to the fixture's controls). */
function listed(app: App, title: string) {
  const texts = app.texts();
  return texts.slice(texts.lastIndexOf(title), texts.indexOf("fx-hold"));
}

test("no strip above the grid and no unfolding: the repeats that went as usual stay marks in the cells", async () => {
  const app = await openCalendar();
  expect(app.texts()).not.toContain("REPEATING");
  expect(app.count("id:todo-calendar-repeating")).toBe(0);
  expect(app.count("id:todo-calendar-fold")).toBe(0);
  expect(app.count("label:Show in days")).toBe(0);
  // Today's usual repeats are marks; what differs is written.
  expect(marks(app, 24, "off")).toBe(4);
  expect(writes(app, 24, "Sweep ×48")).toBe(false);
});

test("another month asks for its own days and shows as loading until its answer comes; an older answer is not taken for it", async () => {
  const app = await openCalendar();
  expect(app.texts().some((text) => /^range=2026-10-3[01]\.\.2026-12-1[23]$/.test(text))).toBe(true);
  await app.press("id:fx-hold");
  await app.press("id:fx-next");
  await app.waitFor("text:held=1");
  await app.waitFor("December 2026");
  await app.waitFor("text:sel=2026-12-01");
  await app.waitFor("id:todo-calendar-loading");
  // December's six weeks, with a day to spare at each end.
  expect(app.texts().some((text) => /^range=2026-11-2[78]\.\.2027-01-1[01]$/.test(text))).toBe(true);
  // The plan does not wait for the history.
  expect(app.count("id:todo-calendar-day-2026-12-02 >> id:todo-calendar-mark-off")).toBe(4);
  // The chosen day says nothing yet rather than "nothing".
  expect(app.texts().includes("No jobs scheduled for this day.")).toBe(false);

  // A live run changes while the month is being read: a second request, the first now stale.
  await app.press("id:fx-live");
  await app.waitFor("text:held=2");
  await app.press("id:fx-release");
  await app.waitFor("text:held=1");
  await app.wait(100);
  expect(app.shows("id:todo-calendar-loading")).toBe(true);
  await app.press("id:fx-release-last");
  await app.waitFor("id:todo-calendar-loading", { state: "gone" });
  expect(app.texts()).toContain("history=3");
});

// Headless frames snap to whole points.
const within = (inner: Frame, outer: Frame) =>
  inner.x >= outer.x - 0.5 && inner.y >= outer.y - 0.5 && inner.x + inner.w <= outer.x + outer.w + 0.5 && inner.y + inner.h <= outer.y + outer.h + 0.5;

test("on a desktop the marks stay on the day number's line, above the cell's text", async () => {
  const app = await openCalendar();
  await app.waitUntil(() => Boolean(frames(app)["lines-2026-11-23"] && frames(app)["marks-2026-11-24"] && frames(app)["view-tab-calendar"]));
  const all = frames(app);
  for (const date of ["2026-11-17", "2026-11-19", "2026-11-23", "2026-11-24"]) {
    const cell = all[`day-${date}`];
    const number = all[`number-${date}`];
    const row = all[`marks-${date}`];
    // One line of marks, 9pt high, right of the number and inside the cell's 8pt inset.
    expect(row.h).toBe(9);
    expect(within(row, cell)).toBe(true);
    expect(row.x >= number.x + number.w).toBe(true);
    expect(row.x + row.w <= cell.x + cell.w - 7.5).toBe(true);
    // On the number's line.
    expect(Math.abs(row.y + row.h / 2 - (number.y + number.h / 2)) <= 1).toBe(true);
    const lines = all[`lines-${date}`];
    if (lines) {
      expect(lines.y >= row.y + row.h).toBe(true);
      expect(within(lines, cell)).toBe(true);
      // The text starts where the number does.
      expect(lines.x).toBe(number.x);
    }
  }
  // The 24th has marks only: no text block at all.
  expect(all["lines-2026-11-24"]).toBe(undefined);
  // Seven equal days across.
  expect(Math.abs(all["day-2026-11-17"].w - all["day-2026-11-19"].w) <= 1).toBe(true);
  // The head: the list's 57pt row, the toggle a 44pt circle in its middle.
  expect(all.head.h).toBe(57);
  expect(all["view-tab-calendar"].w).toBe(44);
  expect(Math.abs(all["view-tab-calendar"].y + 22 - 28.5) <= 0.5).toBe(true);
  expect(app.shows("id:todo-calendar-add")).toBe(true);
});

test("on a phone the cells are marks alone, and the chosen day's list follows the grid", async () => {
  const app = await openCalendar(390, 844);
  expect(app.texts()).toContain("Nov 2026");
  expect(app.shows("id:todo-calendar-repeating")).toBe(false);
  expect(app.shows("id:todo-calendar-add")).toBe(false);
  // One small mark for the repeats that went as usual, a full one per run that differs.
  expect(marks(app, 17, "on-small")).toBe(1);
  expect(marks(app, 17, "on")).toBe(2);
  expect(writes(app, 17, "Morning report")).toBe(false);
  // The 19th: Backup as usual, the failure, the skipped digest.
  expect(marks(app, 19, "on-small")).toBe(1);
  expect(marks(app, 19, "error")).toBe(1);
  expect(marks(app, 19, "off")).toBe(1);
  // Tomorrow: planned only, one small hollow mark.
  expect(marks(app, 24, "off-small")).toBe(1);
  expect(marks(app, 24, "off") + marks(app, 24, "on")).toBe(0);
  // Today: the repeats so far, and the running report.
  expect(marks(app, 23, "on-small")).toBe(1);
  expect(marks(app, 23, "running")).toBe(1);

  // The list under the grid is today's, in full.
  expect(app.shows("id:todo-calendar-agenda >> text:Today")).toBe(true);
  expect(app.shows("id:todo-calendar-agenda >> text:Sweep ×19")).toBe(true);
  expect(app.shows("id:todo-calendar-agenda >> text:As soon as Morning report finishes")).toBe(true);
  expect(app.count("id:todo-calendar-agenda >> id:todo-day-now")).toBe(1);

  await app.press(day(17));
  await app.waitFor("text:sel=2026-11-17");
  await app.waitFor("id:todo-calendar-agenda >> text:Tue, Nov 17");
  expect(app.count("id:todo-calendar-agenda >> id:todo-day-row-d0")).toBe(3);
  expect(app.count("id:todo-calendar-agenda >> id:todo-day-row-d1 >> text:Team digest")).toBe(2);
  expect(app.shows("id:todo-calendar-agenda >> text:Started by hand")).toBe(true);
  await app.press("id:todo-day-item-report >> nth=1");
  await app.waitFor("text:open=report");

  // A day is 52pt high, its marks inside it under the number; the list starts below the grid.
  await app.waitUntil(() => Boolean(frames(app)["marks-2026-11-24"] && frames(app)["day-2026-11-24"]));
  const all = frames(app);
  for (const date of ["2026-11-17", "2026-11-23", "2026-11-24"]) {
    expect(all[`day-${date}`].h).toBe(52);
    expect(all[`marks-${date}`].h).toBe(8);
    expect(within(all[`marks-${date}`], all[`day-${date}`])).toBe(true);
  }
  // Seven days fill the width between the 12pt margins.
  expect(Math.abs(all["day-2026-11-17"].w - (390 - 24) / 7) <= 1).toBe(true);
});
