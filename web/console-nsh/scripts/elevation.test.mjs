// Elevation drop shadows go through `components/elevation.ts` (E1–E3 and `elevPress`), never
// ad-hoc `shadowColor(...)` calls scattered across components, pages or tests. Control-state
// shadows on buttons live in `components/solidLook.ts` alongside the `shadowColor` definition.
//   node --test scripts/elevation.test.mjs
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const app = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

function sources() {
  const found = [];
  const walk = (dir) => {
    for (const entry of fs.readdirSync(path.join(app, dir), { withFileTypes: true })) {
      const rel = `${dir}/${entry.name}`;
      if (entry.isDirectory()) {
        if (entry.name !== "vendor" && !entry.name.startsWith(".")) walk(rel);
      } else if (/\.(tsx|ts|js)$/.test(entry.name)) found.push(rel);
    }
  };
  for (const dir of ["components", "pages", "lib", "tests"]) walk(dir);
  found.push("App.tsx", "host.js");
  return found;
}

test("shadowColor( is only called inside components/elevation.ts", () => {
  const stray = [];
  let elevationCalls = 0;
  for (const file of sources()) {
    const lines = fs.readFileSync(path.join(app, file), "utf8").split("\n");
    lines.forEach((line, index) => {
      if (/^\s*(\/\/|\*)/.test(line)) return;
      // Ignore the definition in components/solidLook.ts.
      if (file === "components/solidLook.ts" && /^\s*export\s+function\s+shadowColor\(/.test(line)) return;
      for (const match of line.matchAll(/\bshadowColor\(/g)) {
        if (file === "components/elevation.ts") elevationCalls++;
        else stray.push(`${file}:${index + 1} ${match[0]}`);
      }
    });
  }
  assert.ok(elevationCalls >= 4, `expected at least 4 shadowColor( calls in components/elevation.ts, found ${elevationCalls}`);
  assert.deepEqual(stray, [], "use elev1()/elev2()/elev3()/elevPress() from components/elevation.ts instead of calling shadowColor( directly");
});
