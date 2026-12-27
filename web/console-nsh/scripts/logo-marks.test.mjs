// The provider and model marks against their artwork and the themes (docs/console/logo-marks.md):
// - Anthropic has one mark, whose artwork is orange, for its provider, its compatible ones and its
//   models, and no source shows another;
// - every theme's plate (`logo`) sets off every mark the console shows, and the fallback's ink.
//   node --test scripts/logo-marks.test.mjs
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { THEMES } from "../lib/core/themes.js";

const app = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const read = (rel) => fs.readFileSync(path.join(app, rel), "utf8");
const MAPPINGS = ["lib/core/inference-provider-logos.js", "lib/core/model-vendor.js"];

/** A mapping's imported artwork: `{ name: "claude.svg" }`. */
function imports(rel) {
  return Object.fromEntries([...read(rel).matchAll(/^import (\w+) from "\.\.\/\.\.\/assets\/model-vendors\/([^"]+)";$/gm)].map(([, name, file]) => [name, file]));
}

/** The artwork a mapping's `key` shows. */
function artwork(rel, key) {
  const found = read(rel).match(new RegExp(`^  ${key}: (?:\\{ src: )?(\\w+)\\b`, "m"));
  return found && imports(rel)[found[1]];
}

function channels(hex) {
  const full = hex.length === 4 ? `#${[...hex.slice(1)].map((c) => c + c).join("")}` : hex;
  return [1, 3, 5].map((i) => parseInt(full.slice(i, i + 2), 16));
}

function luminance(hex) {
  const [r, g, b] = channels(hex).map((value) => {
    const c = value / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a, b) {
  const [low, high] = [luminance(a), luminance(b)].sort((x, y) => x - y);
  return (high + 0.05) / (low + 0.05);
}

/** The colours an SVG paints with: what it names, and black where it names none (or the text's). */
function paints(svg) {
  const named = [...svg.matchAll(/(?:fill|stroke|stop-color)(?:="|:\s*)(#[0-9a-fA-F]{6}\b|#[0-9a-fA-F]{3}\b)/g)].map(([, hex]) => hex);
  return /currentColor/.test(svg) || named.length === 0 ? [...named, "#000000"] : named;
}

test("Anthropic's one mark is the orange artwork, for its providers and its models", () => {
  for (const key of ["anthropic", "anthropic_compatible", "claude_compatible", "claude_ai_compatible"]) {
    assert.equal(artwork(MAPPINGS[0], key), "claude.svg", key);
  }
  assert.equal(artwork(MAPPINGS[1], "anthropic"), "claude.svg");
  const svg = read("assets/model-vendors/claude.svg");
  const colours = paints(svg);
  assert.deepEqual(colours, ["#D97757"]);
  const [r, g, b] = channels(colours[0]);
  assert.ok(r > 200 && r > g + 80 && g > b, `not orange: ${colours[0]}`);
  // The mark is all it paints: no black or cream plate of its own.
  assert.equal(svg.match(/<(path|rect|circle|g|image)\b/g).length, 1);
});

test("no source shows the other Anthropic artwork", () => {
  const found = [];
  const walk = (dir) => {
    for (const entry of fs.readdirSync(path.join(app, dir), { withFileTypes: true })) {
      const rel = `${dir}/${entry.name}`;
      if (entry.isDirectory()) {
        if (!entry.name.startsWith(".")) walk(rel);
      } else if (/\.(tsx|ts|js)$/.test(entry.name) && /anthropic\.(png|svg)/.test(read(rel))) found.push(rel);
    }
  };
  for (const dir of ["components", "pages", "lib"]) walk(dir);
  assert.deepEqual(found, []);
});

test("every theme's plate sets off every mark, the near-black ones most", () => {
  const files = [...new Set([...MAPPINGS, "pages/coders/CodersPage.tsx"].flatMap((rel) => Object.values(imports(rel))))].filter((file) => file.endsWith(".svg"));
  assert.ok(files.length > 15, `found only ${files.length} marks`);
  for (const theme of THEMES) {
    const plate = theme.vars.logo;
    assert.ok(luminance(plate) > 0.75, `${theme.id}: a dark plate ${plate}`);
    for (const file of files) {
      const best = Math.max(...paints(read(`assets/model-vendors/${file}`)).map((colour) => contrast(colour, plate)));
      assert.ok(best >= 2, `${theme.id}: ${file} at ${best.toFixed(2)} on ${plate}`);
    }
    for (const black of ["#000000", "#111111", "#1E1E1E"]) assert.ok(contrast(black, plate) > 12, `${theme.id}: ${black}`);
    assert.ok(contrast(theme.vars["logo-foreground"], plate) >= 4.5, `${theme.id}: the fallback's ink`);
    // In a dark theme the plate stands off everything a mark sits on.
    if (theme.scheme === "dark") {
      for (const ground of ["background", "card", "popover", "dialog", "float"]) {
        assert.ok(contrast(plate, theme.vars[ground]) > 10, `${theme.id}: the plate on ${ground}`);
      }
    }
  }
});
