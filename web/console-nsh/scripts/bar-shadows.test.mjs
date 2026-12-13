// The phone's floating bars are drawn with the one shadow on every platform, Android included: the
// page bar's islands, a toolbar's capsule and the bottom navigation's panel. `nsh/test` has no query
// for a shadow, so this runs tests/bar-shadows.test.tsx with `--trace`, which prints each view's
// props and style as mounted, and reads the shadows there.
//   node --test scripts/bar-shadows.test.mjs
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const app = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const PLATFORMS = ["android", "ios", "linux"];
// By test id, without the `.glass` an id gains where the window draws glass.
const BARS = ["bars-back-island", "bars-island", "bars-pill", "bars-toolbar", "mobile-nav-capsule"];
// `barShadow()` (components/frame/mobileBar.tsx): each layer's offset, blur and spread.
const CAPSULE = ["0pt 6pt 20pt 0pt", "0pt 1pt 3pt 0pt"];

/** The shadows each bar is mounted with on `platform`, by test id: that platform's one test, its trace alone on the output. */
function mounted(platform) {
  const run = spawnSync("nsh", ["test", "--trace", "--filter", `(${platform})`, "--web-host", "tests/noHost.js", "tests/bar-shadows.test.tsx"], {
    cwd: app,
    encoding: "utf8",
    maxBuffer: 64 << 20,
  });
  assert.equal(run.status, 0, run.error?.message ?? run.stderr.slice(-4000));
  const opened = run.stdout.split("\n").filter((line) => line.startsWith("── open(")).length;
  assert.equal(opened, 1, `${opened} apps opened on ${platform}, not one`);
  const ids = new Map();
  const styles = new Map();
  for (const line of run.stdout.split("\n")) {
    const props = /^\s+ViewProps \{ id: (\d+),.*? test_id: Some\("([^"]+)"\)/.exec(line);
    if (props) ids.set(props[2].replace(/\.glass$/, ""), props[1]);
    const style = /^\s+ViewStyle \{ id: (\d+),/.exec(line);
    if (style && !styles.has(style[1])) {
      const layers = line.matchAll(/BoxShadow \{ offset_x: (\S+), offset_y: (\S+), blur: (\S+), spread: (\S+), color: Color\((\d+)\), inset: (\w+) \}/g);
      styles.set(style[1], [...layers].map(([, x, y, blur, spread, color, inset]) => ({ size: `${x} ${y} ${blur} ${spread}`, color, inset })));
    }
  }
  return Object.fromEntries(BARS.map((bar) => [bar, styles.get(ids.get(bar))]));
}

test("the islands, a toolbar's capsule and the navigation cast the capsule's shadow on every platform", () => {
  const drawn = Object.fromEntries(PLATFORMS.map((platform) => [platform, mounted(platform)]));
  const shadow = drawn.ios["mobile-nav-capsule"];
  for (const platform of PLATFORMS) {
    for (const bar of BARS) {
      const layers = drawn[platform][bar];
      assert.ok(layers, `${bar} is not in the trace on ${platform}: its format changed, or the bar is gone`);
      assert.deepEqual(layers.map((layer) => layer.size), CAPSULE, `${bar}'s shadow on ${platform}`);
      // The same colours as well, and outer ones: one shadow, not one a platform or a bar.
      assert.ok(layers.every((layer) => layer.inset === "false"), `${bar}'s shadow on ${platform} is an outer one`);
      assert.deepEqual(layers, shadow, `${bar}'s shadow on ${platform} and the navigation's on iOS`);
    }
  }
});
