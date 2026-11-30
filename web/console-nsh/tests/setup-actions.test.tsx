// A Setup step's last row: Previous at its left and Next at its right, on one row at every width and
// font size; Next alone, or Save alone, at the right.
import { expect, open, test } from "nsh/test";
import type { App } from "nsh/test";

type Frame = { x: number; y: number; w: number; h: number };

function frames(app: App) {
  const all: Record<string, Frame> = {};
  const text = app.texts().find((item) => item.includes(" row=")) || "";
  for (const item of text.split(";")) {
    const [name, frame] = item.split("=");
    const [x, y, w, h] = (frame || "").split(",").map(Number);
    all[name] = { x, y, w, h };
  }
  return all;
}

const WIDTHS = [568, 316, 286, 246];

for (const level of ["standard", "largest"]) {
  test(`at the ${level} font size the row's two ends are its buttons', whatever its width`, async () => {
    const app = await open("./fixtures/setup-actions-app.tsx", { width: 700, height: 1200, platform: "linux", locale: "en-US" });
    if (level === "largest") {
      await app.press("id:largest");
      await app.waitFor("text:level 5");
    }
    await app.waitUntil(() => Object.keys(frames(app)).length === 28);
    await app.wait(200);
    const all = frames(app);
    for (const width of WIDTHS) {
      const row = all[`middle ${width} row`];
      const previous = all[`middle ${width} previous`];
      const next = all[`middle ${width} submit`];
      const end = row.x + width;
      expect([width, Math.abs(row.w - width) < 1]).toEqual([width, true]);
      // At the two ends of one row, apart, inside it, and no smaller than a finger.
      expect([width, Math.abs(previous.x - row.x) < 1, Math.abs(next.x + next.w - end) < 1]).toEqual([width, true, true]);
      expect([width, next.x - (previous.x + previous.w) >= 12]).toEqual([width, true]);
      expect([width, Math.abs(previous.y + previous.h / 2 - (next.y + next.h / 2)) < 1]).toEqual([width, true]);
      for (const button of [previous, next]) expect([width, button.h >= 44, button.w >= 44]).toEqual([width, true, true]);
      for (const kind of ["first", "edit"]) {
        const alone = all[`${kind} ${width} submit`];
        const box = all[`${kind} ${width} row`];
        expect([kind, width, Math.abs(alone.x + alone.w - (box.x + width)) < 1]).toEqual([kind, width, true]);
        // Not stretched over the row.
        expect([kind, width, alone.w < width / 1.5]).toEqual([kind, width, true]);
      }
      expect(app.count(`id:middle-${width} >> role:button`)).toBe(2);
      expect(app.count(`id:edit-${width} >> text:Save`)).toBe(1);
      expect(app.count(`id:edit-${width} >> role:button`)).toBe(1);
    }
  });
}
