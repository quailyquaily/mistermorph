// The scroll edges' fade (components/motion/ScrollEdges.tsx) on iOS: none. A mask on a scroller
// scrolls away with its content there, and a page scrolled down lost its lower part.
import { expect, test } from "nsh/test";
import { scrollEdgesMasked } from "../components/motion/ScrollEdges";

test("a scroller's hidden edges take the fade's mask everywhere but on iOS", () => {
  expect(scrollEdgesMasked("ios")).toBe(false);
  for (const os of ["web", "linux", "macos", "windows", "android"]) expect(scrollEdgesMasked(os)).toBe(true);
});
