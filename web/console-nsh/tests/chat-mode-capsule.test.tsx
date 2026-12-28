// The chat mode menu's capsule trigger (components/chat/ChatModeMenu.tsx) keeps its fill: the
// card's, or the glass one on a phone's bar, at rest, under the pointer, pressed and while its
// menu is open. Those states are a wash over the fill (a layer under the icons, which takes no
// press), so the page never shows through a capsule that floats over it; the keyboard's focus is a
// ring on the same layer. Headless nsh has no style query: the classes are read from
// `modeCapsuleLook`, and the wash's test id says whether it is drawn as open.
import { expect, test } from "nsh/test";
import { capsuleClass } from "../components/capsuleLook";
import { MODE_TRIGGER_CLASS, modeCapsuleLook } from "../components/chat/ChatModeMenu";
import { forceGlass, glassClass } from "../lib/glass";
import { openConsole, type ApiHandler } from "./harness";

const classes = (value: string) => value.split(/\s+/).filter(Boolean);
const SOLO = { "mistermorph.chatMode": "solo" };
const NOW = new Date().toISOString();
const api: Record<string, ApiHandler> = {
  "GET /proxy:/topics": { body: { items: [{ id: "_solo", title: "Solo", created_at: NOW, updated_at: NOW }] } },
  "GET /proxy:/tasks": { body: { items: [] } },
};

test("the capsule holds its fill at rest and while open, glass or not; the wash holds the states", () => {
  try {
    for (const drawn of [false, true]) {
      forceGlass(drawn);
      for (const glass of [false, true]) {
        const fill = glass ? glassClass("nav") : "bg-card";
        for (const open of [false, true]) {
          const look = modeCapsuleLook(glass, open);
          const box = classes(look.box);
          const wash = classes(look.wash);
          // The capsule: the shared capsule's classes whole, one fill, and no state of its own.
          for (const c of classes(capsuleClass(glass))) expect(box).toContain(c);
          expect(box.filter((c) => /^bg-/.test(c))).toEqual([fill]);
          expect(box.filter((c) => /(^|:)bg-(hover|press)/.test(c) || /^(hover|active|focus|group-)/.test(c))).toEqual([]);
          expect(box).toContain("relative");
          // The wash: over the whole capsule, round as it, clear at rest.
          for (const c of ["absolute", "inset-0", "rounded-full", "transition-colors"]) expect(wash).toContain(c);
          for (const c of ["group-hover:bg-hover", "group-active:bg-press"]) expect(wash).toContain(c);
          expect(wash.filter((c) => /^bg-/.test(c))).toEqual(open ? ["bg-hover"] : []);
          // The keyboard's focus: a ring inside the pill.
          for (const c of ["border-2", "border-transparent", "group-focus-visible:border-blue"]) expect(wash).toContain(c);
        }
      }
    }
    // With glass drawn the floating capsule's fill is see-through, which is why it may not change.
    forceGlass(true);
    expect(glassClass("nav")).toMatch(/^bg-card\/\d+$/);
  } finally {
    forceGlass(null);
  }
  // The wash answers to the trigger itself: the view that is hovered, pressed and focused.
  expect(classes(MODE_TRIGGER_CLASS)).toEqual(["group"]);
});

test("the trigger draws the wash under its icons, as open while the menu is", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api });
  await app.waitFor("id:chat-mode-menu-trigger");
  expect(app.count("id:chat-mode-menu-trigger >> id:chat-mode-menu-wash.rest")).toBe(1);
  expect(app.count("id:chat-mode-menu-wash.open")).toBe(0);
  // The wash is as large as the capsule, and takes nothing from it.
  const trigger = app.layout("id:chat-mode-menu-trigger")!;
  const wash = app.layout("id:chat-mode-menu-wash.rest")!;
  expect(Math.abs(wash.width - trigger.width) <= 2 && Math.abs(wash.height - trigger.height) <= 2).toBe(true);
  expect(app.shows("id:chat-mode-menu-trigger >> id:chat-mode-menu-icon.PhUserCircle")).toBe(true);
  expect(app.shows("id:chat-mode-menu-trigger >> id:chat-mode-menu-caret")).toBe(true);

  await app.press("id:chat-mode-menu-trigger");
  await app.waitFor("id:chat-mode-menu-option-topics");
  expect(app.count("id:chat-mode-menu-trigger >> id:chat-mode-menu-wash.open")).toBe(1);
  expect(app.count("id:chat-mode-menu-wash.rest")).toBe(0);
});

test("a phone's glass capsule draws the same wash, and its press still opens the paper", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api, width: 390, height: 844 });
  await app.waitFor("id:chat-mode-menu-trigger");
  expect(app.count("id:chat-mode-menu-trigger >> id:chat-mode-menu-wash.rest")).toBe(1);
  await app.press("id:chat-mode-menu-trigger");
  await app.waitFor("id:chat-mode-menu-popup-option-topics");
  expect(app.count("id:chat-mode-menu-trigger >> id:chat-mode-menu-wash.open")).toBe(1);
});
