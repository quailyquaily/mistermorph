// An `Intl` formatter is made with `new`. A browser also takes the call without it
// (`Intl.DateTimeFormat()`), but the apps' engine (QuickJS) throws "must be called with new"; where
// that was caught, the device's time zone silently became UTC, and the job calendar's "today" was
// yesterday in the first hours of a day east of Greenwich.
//   node --test scripts/intl-new.test.mjs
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
        if (!entry.name.startsWith(".")) walk(rel);
      } else if (/\.(tsx|ts|js)$/.test(entry.name)) found.push(rel);
    }
  };
  for (const dir of ["components", "pages", "lib"]) walk(dir);
  found.push("App.tsx", "host.js");
  return found;
}

test("every Intl formatter is made with new", () => {
  const bare = [];
  for (const file of sources()) {
    const lines = fs.readFileSync(path.join(app, file), "utf8").split("\n");
    lines.forEach((line, index) => {
      // A comment may name the call it warns of.
      if (/^\s*(\/\/|\*)/.test(line)) return;
      for (const match of line.matchAll(/(new\s+)?Intl\.[A-Z][A-Za-z]+\(/g)) {
        if (!match[1]) bare.push(`${file}:${index + 1} ${match[0]}`);
      }
    });
  }
  assert.deepEqual(bare, [], "call these with `new`");
});
