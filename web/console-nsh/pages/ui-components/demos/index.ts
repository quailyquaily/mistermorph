// The gallery's demos (../inventory.js): one per card, made of its components' own (`PARTS`, by
// component id; a component drawn inside another's has none).
import { cardDemo, type DemoMap } from "../demo";
import { GALLERY_CARDS } from "../inventory.js";
import { CHAT_DEMOS } from "./chat";
import { CONTROL_DEMOS } from "./controls";
import { FRAME_DEMOS } from "./frame";
import { KNOWLEDGE_DEMOS } from "./knowledge";
import { MOTION_DEMOS } from "./motion";
import { OVERLAY_DEMOS } from "./overlays";
import { SETTINGS_DEMOS } from "./settings";

export const PARTS: DemoMap = {
  ...CONTROL_DEMOS,
  ...OVERLAY_DEMOS,
  ...MOTION_DEMOS,
  ...KNOWLEDGE_DEMOS,
  ...SETTINGS_DEMOS,
  ...CHAT_DEMOS,
  ...FRAME_DEMOS,
};

export const DEMOS: DemoMap = {};
for (const card of GALLERY_CARDS) {
  const demo = cardDemo(card, PARTS);
  if (demo) DEMOS[card.id] = demo;
}
