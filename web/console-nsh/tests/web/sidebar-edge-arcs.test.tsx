// The sidebar's edge in a browser, where a press lands on what is drawn at that point: the edge's
// drawing reaches 12pt over the page (its bends around the page's top-left and bottom-left
// corners, components/motion/Sag.tsx BandEdge) and takes no press there, and the strip along the
// edge that folds the sidebar is pressed as before. The rest: tests/sidebar-edge-arcs.test.tsx.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";

const readout = (app: App) => app.texts().find((text) => text.startsWith("presses=")) ?? "";

test("a press in the page's top-left and bottom-left corners reaches the page, and the edge still folds the sidebar", async () => {
  const app = await open("../fixtures/sidebar-edge-app.tsx", { width: 1000, height: 600, locale: "en-US" });
  await app.waitFor("id:sidebar");
  let presses = 0;
  const corners = [{ x: 1, y: 1 }, { x: 3, y: 8 }, { x: 8, y: 3 }, { x: 11, y: 11 }, { x: 1, y: 598 }, { x: 3, y: 591 }, { x: 8, y: 596 }, { x: 11, y: 588 }];
  for (const position of corners) {
    await app.press("id:page", { position });
    await app.waitUntil(() => readout(app).startsWith(`presses=${presses + 1} `));
    presses += 1;
  }
  // The strip on the edge is the sidebar's: a press folds it and the page takes none of it.
  await app.press("id:sidebar-edge");
  await app.waitUntil(() => readout(app).includes("width=52 folded=true"));
  expect(readout(app).startsWith(`presses=${presses} `)).toBe(true);
  await app.wait(400);
  for (const position of corners.slice(0, 2).concat(corners.slice(4, 6))) {
    await app.press("id:page", { position });
    await app.waitUntil(() => readout(app).startsWith(`presses=${presses + 1} `));
    presses += 1;
  }
  await app.press("id:sidebar-edge");
  await app.waitUntil(() => readout(app).includes("width=200 folded=false"));
  // A drag of the edge folds it too.
  await app.wait(400);
  await app.drag("id:sidebar-edge", { x: -120, y: 0 });
  await app.waitUntil(() => readout(app).includes("width=52 folded=true"));
});
