// The composer's text on one row (empty, unfocused: its placeholder, one line whatever its length)
// shares the centre line of the add button and Send beside it, on a desktop and a phone, read-only
// too. Focused, or with a draft, the field stands above the controls, across the row between its
// margins, one line tall at least and a line more for each break: typing, deleting, pasting, a line
// break, a draft put in at once and resizing never change that, and each moves the field once. Cleared while focused it stays; once
// the focus has gone too, the one row is back with the same geometry. The boxes come from
// components/chat/composerField.ts and composerRows.ts; the frames from
// tests/fixtures/composer-field-app.tsx, which lays the row out as ChatComposer does.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { COMPOSER_CONTROL_SIZE, COMPOSER_LINE_HEIGHT, COMPOSER_RADIUS, COMPOSER_RADIUS_CLASS, COMPOSER_TWO_ROW_FIELD, COMPOSER_VOICE_BAR_CLASS, composerFieldBox, composerFrameBorder, composerFrameClass, composerHeldBox, composerHeldShape, composerRowClass } from "../components/chat/composerField";
import { COMPOSER_INPUT_CLASS, COMPOSER_PLACEHOLDER_STYLE, composerPlaceholderShown, composerSlotClass } from "../components/chat/ComposerFieldSlot";

type Frame = { x: number; y: number; w: number; h: number };
type State = {
  value: string;
  rows: "one" | "two";
  /** The shape two rows are held in before they ease to their own. */
  held: "line" | "draft" | null;
  multi: boolean;
  /** The text's height at the field's width above the controls, from the hidden copy. */
  height: number;
  /** The hidden copy's height, the draft it measured and whether it has laid it out, and its width. */
  measures: { height: number; text: string | null; settled: boolean };
  copyWidth: number;
  focused: boolean;
  /** How late the fixture delivers the measures, in milliseconds. */
  late: number;
  /** What the field itself reports for its text at the width it has. */
  shown: number;
  box: { height: number; paddingTop: number; paddingBottom: number };
  /** How many frames changed what the user sees (rows, the field's height or laid-out width), and the last four. */
  changes: number;
  history: string;
};

// Frames are on whole points, and the line is 27.2.
const near = (actual: number, expected: number, within = 1) => expect(Math.abs(actual - expected)).toBeLessThan(within);

async function openRow(options: { width: number; platform?: "linux" | "android" }) {
  const app = await open("./fixtures/composer-field-app.tsx", { height: 2400, locale: "en-US", ...options });
  const report = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, any>;
  await app.waitUntil(() => ["live", "readonly", "tools"].every((name) => report()[`${name}-field`] && report()[`${name}-actions`] && report()[`${name}-state`]));
  return { app, report };
}

/** The field's first line and the controls on one centre line, and nothing smaller than before. */
function expectAligned(report: Record<string, any>, name: string) {
  const state = report[`${name}-state`] as State;
  const field = report[`${name}-field`] as Frame;
  const row = report[`${name}-row`] as Frame;
  expect(state.multi).toBe(false);
  // The line box: from the content box's top, LINE_HEIGHT tall.
  const lineCentre = field.y + state.box.paddingTop + COMPOSER_LINE_HEIGHT / 2;
  // The actions (Send alone on this row) sit in the row as the add button does.
  for (const part of ["add", "actions"]) {
    const control = report[`${name}-${part}`] as Frame;
    near(control.h, COMPOSER_CONTROL_SIZE);
    near(lineCentre, control.y + control.h / 2);
    near(field.y + field.h / 2, control.y + control.h / 2);
  }
  // As tall as the controls (the old field was 35pt), with room for the whole measured line.
  near(field.h, COMPOSER_CONTROL_SIZE);
  expect(field.h - state.box.paddingTop - state.box.paddingBottom).toBeGreaterThanOrEqual(state.height - 0.01);
  expect(state.box.paddingBottom).toBeGreaterThanOrEqual(0);
  // The row keeps its 54pt (8 + 38 + 8).
  near(row.h, 54);
  // The frame is the row and its 1pt border all round, on a phone as on a desktop.
  const shell = report[`${name}-shell`] as Frame;
  near(shell.h - row.h, 2);
  near(shell.w - row.w, 2);
}

/** A few frames for the layout to settle. */
async function frames(app: App) {
  await app.wait(50);
}

/** Takes the focus away, as when the user leaves the field. */
async function blur(app: App, report: () => Record<string, any>) {
  await app.press("id:live-blur");
  await app.waitUntil(() => !(report()["live-state"] as State).focused);
  await frames(app);
}

/** The two-row layout's room beside the field: the row's `px-2.5` and the field's `ml-3 mr-2`. */
const ROW_PADDING = 10;
const FIELD_LEFT = ROW_PADDING + 12;
const FIELD_RIGHT = ROW_PADDING + 8;
/** The row above, between and below the field and the controls (`pt-3 gap-2 pb-2`). */
const ROW_AROUND = 12 + 8 + 8;
const MAX_LINES = 20;

/** The field above the controls: between its margins, as tall as its text there, a line at least,
 *  the controls at the row's foot. */
function expectExpanded(report: Record<string, any>, name: string, step = "") {
  const state = report[`${name}-state`] as State;
  const field = report[`${name}-field`] as Frame;
  const row = report[`${name}-row`] as Frame;
  const add = report[`${name}-add`] as Frame;
  const actions = report[`${name}-actions`] as Frame;
  const where = `${name} ${step} (${state.value.length} chars, ${state.rows})`;
  if (state.rows !== "two") throw new Error(`${where}: not two rows`);
  if (state.value !== "" && state.measures.text !== state.value) throw new Error(`${where}: measured ${JSON.stringify(state.measures.text)}`);
  near(field.x, FIELD_LEFT);
  near(field.w, row.w - FIELD_LEFT - FIELD_RIGHT);
  // The hidden copy is exactly as wide as the field it stands for.
  near(state.copyWidth, field.w);
  // Headless engines measure a line break as no break at all: a draft is held at a line for each line
  // it has.
  const shown = Math.max(state.shown, state.value.split("\n").length * COMPOSER_LINE_HEIGHT);
  near(state.height, shown);
  // A whole point either way: the field's frame is on whole points (27.2 is 27), and since nsh 0.7
  // one line's content size is too, upwards (28).
  near(field.h, Math.min(shown, MAX_LINES * COMPOSER_LINE_HEIGHT), 1.01);
  near(state.box.paddingTop, 0);
  // The add button and the actions in one line under it, at the row's ends.
  near(row.h, ROW_AROUND + field.h + COMPOSER_CONTROL_SIZE);
  for (const control of [add, actions]) {
    near(control.h, COMPOSER_CONTROL_SIZE);
    near(control.y, field.y + field.h + 8);
  }
  near(add.x, ROW_PADDING);
  near(actions.x + actions.w, row.w - ROW_PADDING);
}

// The placeholder (components/chat/ComposerFieldSlot.tsx) is one line laid over the field's first
// line box, cut with an ellipsis when it does not fit: long English, Japanese and Chinese ones at
// phone widths take no more room than none at all, and leave the rows, the field's box and the
// draft's measure as they are. (Headless runs lay a text out on one line whatever its width, so
// the ellipsis itself is checked in a browser; here, its place, its box and its single line.)
function expectPlaceholderLine(report: Record<string, any>, name: string) {
  const state = report[`${name}-state`] as State;
  const field = report[`${name}-field`] as Frame;
  const placeholder = report[`${name}-placeholder`] as Frame;
  // Across the field, on the line the draft's first line takes, one line tall.
  near(placeholder.x, 0);
  near(placeholder.w, field.w);
  near(placeholder.y, state.box.paddingTop);
  near(placeholder.h, COMPOSER_LINE_HEIGHT);
  const lines = report[`${name}-placeholder-lines`] as { text: string; w: number }[];
  expect(lines.length).toBe(1);
  expect(lines[0].w).toBeLessThanOrEqual(field.w + 0.5);
  // The input fills its slot: the slot's frame is the field's.
  const input = report[`${name}-input-box`] as Frame;
  near(input.x, 0);
  near(input.y, 0);
  near(input.w, field.w);
  near(input.h, field.h);
}

for (const [device, options] of [
  ["a desktop", { width: 760, platform: "linux" as const }],
  ["a narrow desktop window", { width: 480, platform: "linux" as const }],
  ["a phone", { width: 390 }],
  ["a small phone", { width: 320 }],
] as const) {
  test(`on ${device} typing hides the placeholder, and clearing a multiline draft brings it back on one line`, async () => {
    const { app, report } = await openRow(options);
    const state = () => report()["live-state"] as State;
    await app.waitUntil(() => app.shows("id:live-placeholder"));
    await app.type("id:live-input", "H");
    await app.waitUntil(() => state().value === "H");
    await frames(app);
    expect(app.shows("id:live-placeholder")).toBe(false);
    expectExpanded(report(), "live");
    await app.type("id:live-input", LATIN);
    await app.waitUntil(() => state().value === `H${LATIN}`);
    expect(app.shows("id:live-placeholder")).toBe(false);
    // Back on the field's first line while it is focused, and on the one row once it is left.
    const placeholderBack = async () => {
      await app.waitUntil(() => state().value === "" && app.shows("id:live-placeholder"));
      await frames(app);
      expectExpanded(report(), "live");
      expectPlaceholderLine(report(), "live");
      await blur(app, report);
      expectAligned(report(), "live");
      expectPlaceholderLine(report(), "live");
    };
    await app.clear("id:live-input");
    await placeholderBack();
    // A draft of several lines, pasted, then cleared.
    await app.paste("id:live-input", { text: "one\ntwo\nthree" });
    await app.waitUntil(() => state().value !== "" && state().rows === "two");
    expect(app.shows("id:live-placeholder")).toBe(false);
    await app.clear("id:live-input");
    await placeholderBack();
    // A read-only field keeps its placeholder, as before.
    expect(app.shows("id:readonly-placeholder")).toBe(true);
  }, 60000);
}

test("the placeholder is one line cut with an ellipsis, shown for an empty draft with nothing composed", () => {
  expect(COMPOSER_PLACEHOLDER_STYLE).toEqual({ numberOfLines: 1, textOverflow: "ellipsis", lineHeight: COMPOSER_LINE_HEIGHT });
  expect(composerPlaceholderShown("Tell Morph anything", "", false)).toBe(true);
  expect(composerPlaceholderShown("Tell Morph anything", "h", false)).toBe(false);
  expect(composerPlaceholderShown("Tell Morph anything", "\n", false)).toBe(false);
  // An input method composing in an empty field: its text is not in the draft yet everywhere.
  expect(composerPlaceholderShown("Tell Morph anything", "", true)).toBe(false);
  for (const none of ["", null, undefined]) expect(composerPlaceholderShown(none, "", false)).toBe(false);
  // The field keeps a placeholder of its own for screen readers (on the web, its textarea's only
  // accessible name), but draws it transparent: what wraps there is never seen.
  expect(COMPOSER_INPUT_CLASS.split(" ")).toContain("placeholder:text-transparent");
  // The slot's place in each layout: beside the controls, or across the row between its margins
  // (12pt and 8pt; no full width, which would run past the row's end with them).
  expect(composerSlotClass("one")).toBe("flex-1");
  expect(composerSlotClass("two")).toBe(COMPOSER_TWO_ROW_FIELD);
  for (const part of ["ml-3", "mr-2"]) expect(COMPOSER_TWO_ROW_FIELD.split(" ")).toContain(part);
  expect(COMPOSER_TWO_ROW_FIELD.split(" ")).not.toContain("w-full");
});

const LATIN = "The quick brown fox jumps over the lazy dog and keeps running across the wide green field until the sun goes down behind the hills";

test("two rows held in the one row's shape: its height, the empty field's line where it was, a draft from nothing", () => {
  expect(composerHeldShape("line")).toEqual({ height: 54, left: 36, top: (54 - COMPOSER_LINE_HEIGHT) / 2 - 12 });
  // Without the add button the one row's field starts further left.
  expect(composerHeldShape("line", 8).left).toBe(6);
  expect(composerHeldShape("draft")).toEqual({ height: 54, left: 0, top: 0 });
  expect(composerHeldBox("line")).toEqual(composerFieldBox(true, COMPOSER_LINE_HEIGHT));
  expect(composerHeldBox("draft").height).toBe(1);
  // A line taller than the controls (a large font): the row grows with it, as it does itself.
  expect(composerHeldShape("line", 38, 44)).toEqual({ height: 60, left: 36, top: -4 });
});

test("the one-row box centres a LINE_HEIGHT line in the controls' height whatever the field measures", () => {
  const top = (COMPOSER_CONTROL_SIZE - COMPOSER_LINE_HEIGHT) / 2;
  for (const measured of [0, NaN, COMPOSER_LINE_HEIGHT, 23, 28, 31, 33]) {
    const box = composerFieldBox(false, measured);
    near(box.paddingTop, top, 0.001);
    near(box.paddingTop + COMPOSER_LINE_HEIGHT / 2, COMPOSER_CONTROL_SIZE / 2, 0.001);
    expect(box.height).toBeGreaterThanOrEqual(COMPOSER_CONTROL_SIZE);
    expect(box.paddingBottom).toBeGreaterThanOrEqual(0);
    // The content box holds the measured line: nothing scrolls or clips.
    const content = box.height - box.paddingTop - box.paddingBottom;
    expect(content).toBeGreaterThanOrEqual(Math.max(COMPOSER_LINE_HEIGHT, Number.isFinite(measured) ? measured : 0) - 0.001);
  }
  near(composerFieldBox(false, 23).height, COMPOSER_CONTROL_SIZE, 0.001);
});

test("above the controls the field grows with its text up to 20 lines, unpadded", () => {
  expect(composerFieldBox(true, 3 * COMPOSER_LINE_HEIGHT)).toEqual({ height: 3 * COMPOSER_LINE_HEIGHT, paddingTop: 0, paddingBottom: 0, lineHeight: COMPOSER_LINE_HEIGHT });
  expect(composerFieldBox(true, 100 * COMPOSER_LINE_HEIGHT).height).toBe(MAX_LINES * COMPOSER_LINE_HEIGHT);
  expect(composerRowClass(false)).toContain("items-center");
  expect(composerRowClass(true)).not.toContain("flex-row");
  // The conversation's normal text (ChatMarkdown.tsx), at the font size level shown.
  expect(COMPOSER_LINE_HEIGHT).toBe(27.2);
  expect(COMPOSER_INPUT_CLASS.split(" ")).toContain("text-(--text-base)");
  // Its height is the text's and the controls': no height of its own.
  expect(composerRowClass(true)).not.toContain("min-h");
});

test("the composer's frame differs between a phone and a desktop only in its border's colour", () => {
  const phone = composerFrameClass(true);
  const desktop = composerFrameClass(false);
  // The desktop's frame: its resting `input` border in every state, the shadow for focus.
  expect(desktop).toBe("relative rounded-[27px] border border-input bg-field transition-shadow duration-[260ms] focus-within:shadow-md");
  expect(phone.replace("border-line", "border-input")).toBe(desktop);
  for (const frame of [phone, desktop]) {
    const classes = frame.split(" ");
    // One 1pt border, the same radius, and the focus look over the resting colour.
    expect(classes).toContain("border");
    expect(classes.filter((name) => /^border-\d/.test(name))).toEqual([]);
    expect(classes).toContain("rounded-[27px]");
    expect(classes).toContain("focus-within:shadow-md");
    expect(classes).toContain("bg-field");
  }
});

// The voice bar (the strip above the field while it records or transcribes) lies in the frame, and
// is rounded as the frame is: the frame's own radius class, clipping what it holds. One class for
// the landing composer, a conversation's and a phone's, where the frame's radius is the same.
test("the voice bar takes the composer frame's radius, and clips to it", () => {
  const bar = COMPOSER_VOICE_BAR_CLASS.split(" ");
  expect(COMPOSER_RADIUS_CLASS).toBe(`rounded-[${COMPOSER_RADIUS}px]`);
  expect(bar.filter((name) => name.startsWith("rounded"))).toEqual([COMPOSER_RADIUS_CLASS]);
  expect(bar).toContain("overflow-hidden");
  for (const mobile of [true, false]) {
    for (const glass of [true, false]) {
      expect(composerFrameClass(mobile, glass).split(" ").filter((name) => name.startsWith("rounded"))).toEqual([COMPOSER_RADIUS_CLASS]);
    }
  }
  // No state or width variant changes its shape.
  expect(bar.filter((name) => name.includes(":"))).toEqual([]);
});

// The light border stays while the field has the focus, while typing, sending and running, and after
// a send (the keyboard lowered or not): the frame's class depends on the window's width alone, and
// none of its parts changes the border in a state or eases its colour. Focus was
// `focus-within:border-blue/45`, which took the light border away until the field lost the focus.
test("the composer's frame keeps its light border in every state; focus shows as the shadow alone", () => {
  for (const mobile of [true, false]) {
    const classes = composerFrameClass(mobile).split(" ");
    const border = composerFrameBorder(mobile);
    expect(classes.filter((name) => name.startsWith("border-"))).toEqual([border]);
    // No state variant (focus-within, focus, hover, pressed, disabled...) touches the border.
    expect(classes.filter((name) => name.includes(":") && /:border(-|$)/.test(name))).toEqual([]);
    expect(classes.filter((name) => name.includes(":"))).toEqual(["focus-within:shadow-md"]);
    // Only the shadow eases: a colour transition would animate the border (and the fill).
    expect(classes.filter((name) => name === "transition" || name.startsWith("transition-"))).toEqual(["transition-shadow"]);
  }
});
