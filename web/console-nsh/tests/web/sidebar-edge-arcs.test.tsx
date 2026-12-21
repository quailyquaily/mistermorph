// The sidebar's edge in a browser, where a press lands on what is drawn at that point: the edge's
// drawing reaches 12pt over the page (its bends around the page's top-left and bottom-left
// corners, components/motion/Sag.tsx BandEdge) and takes no press there, and the strip along the
// edge that folds the sidebar is pressed as before. And the edge while the sidebar folds, which
// only a browser draws: the fold eases the sidebar's width, and the drawing must stay on the
// sidebar's side, unstretched, the whole way. The rest: tests/sidebar-edge-arcs.test.tsx.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { pngPixels, type Pixels } from "../pngPixels";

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

// What is drawn beside the sidebar's right side in a screenshot: the edge's line and its bends
// around the page's corners at the window's top and bottom, and where the line above Usage meets it,
// each as a patch from 3pt inside the sidebar to 14pt into the page. `left` is the page's left
// side there, read off the black square the fixture's page has on that side (not off the edge's
// drawing, which is what is being checked).
function edgeDrawing(picture: Pixels, separatorY: number) {
  let left = 0;
  while (left < picture.width && picture.at(left, 106).reduce((sum, value) => sum + value, 0) > 120) left += 1;
  const patch = (top: number, bottom: number) => {
    const rows: [number, number, number][][] = [];
    for (let y = top; y < bottom; y += 1) {
      const row: [number, number, number][] = [];
      for (let x = left - 3; x < left + 14; x += 1) row.push(picture.at(x, y));
      rows.push(row);
    }
    return rows;
  };
  return { left, top: patch(0, 16), separator: patch(separatorY - 9, separatorY + 5), middle: patch(290, 300), bottom: patch(picture.height - 16, picture.height) };
}
type EdgeDrawing = ReturnType<typeof edgeDrawing>;

/** The first pixel of `drawing` that is not `settled`'s (a rounding step of 2 in 255 apart), or "". */
function differs(drawing: EdgeDrawing, settled: EdgeDrawing) {
  for (const part of ["top", "separator", "middle", "bottom"] as const) {
    for (let y = 0; y < settled[part].length; y += 1) {
      for (let x = 0; x < settled[part][y].length; x += 1) {
        const a = drawing[part][y][x];
        const b = settled[part][y][x];
        if (a.some((value, channel) => Math.abs(value - b[channel]) > 2)) return `${part} ${x - 3},${y}: ${a.join(" ")} for ${b.join(" ")} (the page's left side at ${drawing.left})`;
      }
    }
  }
  return "";
}

test("while the sidebar folds and unfolds, the edge's line stays on the sidebar's side and its bends keep their shape", async () => {
  const app = await open("../fixtures/sidebar-edge-app.tsx", { width: 1000, height: 600, locale: "en-US" });
  await app.waitFor("id:sidebar");
  await app.wait(400);
  const separatorY = app.layout("id:nav-separator")!.y;
  const look = async () => edgeDrawing(pngPixels(await app.screenshot()), separatorY);
  const settled = await look();
  expect(settled.left).toBe(200);
  // The edge's line is the sidebar's last point, the page's ground starts beside it, and the
  // line reaches 12pt over the page at the window's top (the bend) but not below the bend.
  const [fill, , line, ground] = settled.middle[0];
  expect(line).not.toEqual(fill);
  expect(ground).not.toEqual(line);
  expect(settled.top[0][3 + 11]).not.toEqual(ground);
  expect(settled.top[15][3 + 11]).toEqual(ground);
  let folded = false;
  // Slowly (the app's own fold, its easing stretched: the fixture's `fold slowly`), looked at
  // several times on the way: wherever the sidebar's side is then, what is drawn at it is what
  // is drawn there at rest. A drawing stretched with the sidebar's width (a canvas resized by
  // the fold) puts the line off that side and widens the bends.
  for (const direction of ["fold", "unfold"]) {
    await app.press("id:fold-slowly");
    folded = !folded;
    const rest = folded ? 52 : 200;
    const seen: number[] = [];
    for (let looks = 0; looks < 12; looks += 1) {
      const drawing = await look();
      expect(`${direction} at ${drawing.left}: ${differs(drawing, settled)}`).toBe(`${direction} at ${drawing.left}: `);
      if (drawing.left === rest) break;
      seen.push(drawing.left);
    }
    // It was looked at on the way, at more than one width.
    expect(new Set(seen.filter((left) => left > 52 && left < 200)).size).toBeGreaterThan(1);
    await app.wait(400);
    expect((await look()).left).toBe(rest);
  }
  // At the app's own pace (200 ms): whatever moment each look catches, the same holds.
  for (let round = 0; round < 4; round += 1) {
    await app.press("id:fold-soon");
    await new Promise((resolve) => setTimeout(resolve, round * 40));
    for (let looks = 0; looks < 3; looks += 1) {
      const drawing = await look();
      expect(`round ${round} at ${drawing.left}: ${differs(drawing, settled)}`).toBe(`round ${round} at ${drawing.left}: `);
    }
    await app.wait(400);
  }
// The slow folds take 9 s each, and a look at a moving app waits up to 2 s for it to rest.
}, 120_000);

test("the agent switcher's hover tint reaches round the edge's top bend, and goes with it", async () => {
  const app = await open("../fixtures/sidebar-edge-app.tsx", { width: 1000, height: 600, locale: "en-US" });
  await app.waitFor("id:agent-switcher-trigger");
  await app.wait(400);
  // A point in the switcher, and one beside the sidebar outside the top bend, clear of the edge's line.
  const look = async () => {
    const picture = pngPixels(await app.screenshot());
    return { inside: picture.at(180, 2), outside: picture.at(202, 1) };
  };
  const close = (a: number[], b: number[]) => a.every((value, channel) => Math.abs(value - b[channel]) <= 2);
  const rest = await look();
  expect(close(rest.outside, rest.inside)).toBe(true);
  await app.hover("id:agent-switcher-trigger");
  await app.wait(400);
  const lit = await look();
  expect(close(lit.inside, rest.inside)).toBe(false);
  expect(`${lit.outside}`).toBe(close(lit.outside, lit.inside) ? `${lit.outside}` : `${lit.inside}`);
  await app.hover("id:page");
  await app.wait(400);
  const out = await look();
  expect(close(out.outside, rest.outside) && close(out.inside, rest.inside)).toBe(true);
});
