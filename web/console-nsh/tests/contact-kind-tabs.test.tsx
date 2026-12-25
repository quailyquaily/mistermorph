// The Contacts head's kind tabs (ContactKindTabs) in the column's real head (IndexColumn): two icon
// tabs drawn as the Topics head's view toggles are, the standard round 44pt button with a 16pt icon,
// the current tab a blue icon on a blue tint, the other quiet; each a 44pt target, on a desktop and on a
// phone (the 44pt circle is the whole of it), down to a 320pt window, the last circle
// ending at the head's gutter; nothing drawn in the head's middle: the head's bottom hairline dips
// under the current tab; a press (or an arrow key) chooses the other tab, a press on the current one
// changes nothing; the selected state and the dip follow. Headless runs read neither a canvas nor a
// fill or an icon's tint, so the dip is where the page places it (contactKindSagCenter) against the
// measured tabs, and the fills, colours and the focus ring are the constants they are drawn with.
// The page's behaviour: tests/contacts-kinds.test.tsx.
import { expect, open, test } from "nsh/test";
import { CIRCLE_BUTTON_ON_FILL, circleButtonClass } from "../components/ui";
import {
  CONTACT_KIND_TAB_CIRCLE_CLASS,
  CONTACT_KIND_TAB_ICON,
  CONTACT_KIND_TAB_SIZE,
  CONTACT_KIND_TAB_TOUCH,
} from "../pages/contacts/ContactKindTabs";

type Frame = { x: number; y: number; w: number; h: number };
const TABS = ["tab-human", "tab-human-box", "tab-human-icon", "tab-agent", "tab-agent-box", "tab-agent-icon"];
const NAMES = [...TABS, "head", "head-row", "head-title", "head-actions", "head-rule"];

async function openTabs(width: number, platform: "linux" | "android" = "linux") {
  const app = await open("./fixtures/contact-kind-tabs-app.tsx", { width, height: 600, platform, locale: "en-US" });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  await app.waitUntil(() => NAMES.every((name) => Boolean(frames()[name])));
  await app.wait(100);
  return { app, frames };
}

test("the tabs are drawn as a capsule pill's round buttons: 38pt circles in a 44pt pill, a blue tint and a blue icon on the current one, a ring for the keyboard", () => {
  const classes = CONTACT_KIND_TAB_CIRCLE_CLASS.split(/\s+/);
  // Every class of the pill's 38pt round button, its hover and press fills following the tab.
  for (const cls of circleButtonClass({ size: "md" }).split(/\s+/)) {
    const mine = /^(hover|active):/.test(cls) ? `group-${cls}` : cls;
    expect([mine, classes.includes(mine)]).toEqual([mine, true]);
  }
  for (const cls of ["size-[38px]", "rounded-full", "items-center", "justify-center", "group-hover:bg-hover", "group-active:bg-press"]) {
    expect([cls, classes.includes(cls)]).toEqual([cls, true]);
  }
  // The circle is filled only while its tab is selected, with the Topics toggle's tint.
  expect(CIRCLE_BUTTON_ON_FILL).toBe("bg-blue/12");
  expect(classes.includes(`group-selected:${CIRCLE_BUTTON_ON_FILL}`)).toBe(true);
  expect(classes.some((cls) => /^bg-/.test(cls))).toBe(false);
  // The keyboard's ring, round the circle; no ring otherwise.
  expect(classes.includes("border-transparent") && classes.includes("group-focus-visible:border-blue")).toBe(true);
  // The square tab look is gone.
  expect(classes.includes("size-9") || classes.includes("rounded-md")).toBe(false);
  expect(CONTACT_KIND_TAB_ICON).toEqual({ selected: "blue", idle: "subtle" });
  expect(CONTACT_KIND_TAB_SIZE).toBe(44);
  expect(CONTACT_KIND_TAB_TOUCH).toBe(44);
});

test("a press chooses the other tab; the current one's press changes nothing; the selected state follows", async () => {
  const { app } = await openTabs(1280);
  expect(app.shows("id:contacts-tab-human-selected")).toBe(true);
  expect(app.shows("id:contacts-tab-agent-idle")).toBe(true);
  await app.press("id:contacts-tab-human");
  expect(app.shows("text:presses=0")).toBe(true);
  await app.press("label:Agents");
  await app.waitFor("text:kind=agent");
  expect(app.shows("text:presses=1")).toBe(true);
  expect(app.shows("id:contacts-tab-agent-selected")).toBe(true);
  expect(app.shows("id:contacts-tab-human-idle")).toBe(true);
  await app.press("id:contacts-tab-agent");
  expect(app.shows("text:presses=1")).toBe(true);
  await app.press("label:Humans");
  await app.waitFor("text:kind=human");
  expect(app.shows("text:presses=2")).toBe(true);
});

test("the keyboard: the list is one Tab stop at the current tab; the arrows, Home and End choose the other tab", async () => {
  const { app } = await openTabs(1280);
  // Tab: the button before the tabs, then the list, at the current tab.
  await app.keyboard.press("tab");
  await app.keyboard.press("tab");
  // Space presses the current tab, which changes nothing.
  await app.keyboard.press("space");
  expect(app.shows("text:presses=0")).toBe(true);
  expect(app.shows("text:before=0")).toBe(true);
  await app.keyboard.press("right");
  await app.waitFor("text:kind=agent");
  expect(app.shows("text:presses=1")).toBe(true);
  expect(app.shows("id:contacts-tab-agent-selected") && app.shows("id:contacts-tab-human-idle")).toBe(true);
  // Around the end, back to the first.
  await app.keyboard.press("right");
  await app.waitFor("text:kind=human");
  await app.keyboard.press("left");
  await app.waitFor("text:kind=agent");
  await app.keyboard.press("home");
  await app.waitFor("text:kind=human");
  await app.keyboard.press("end");
  await app.waitFor("text:kind=agent");
  expect(app.shows("text:presses=5")).toBe(true);
  // One stop: Tab leaves the list (round to the button) rather than going to the other tab.
  await app.keyboard.press("tab");
  await app.keyboard.press("space");
  await app.waitFor("text:before=1");
  expect(app.shows("text:presses=5")).toBe(true);
  // And comes back in at the current tab, now Agents: Left chooses Humans.
  await app.keyboard.press("tab");
  await app.keyboard.press("left");
  await app.waitFor("text:kind=human");
  expect(app.shows("text:presses=6")).toBe(true);
});
