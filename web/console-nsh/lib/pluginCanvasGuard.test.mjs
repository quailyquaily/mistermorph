// The canvas web view's guard (lib/pluginCanvasGuard.js) against a document made of fakes: which
// metas it changes, when, and that it writes only what differs.
//   node --test lib/pluginCanvasGuard.test.mjs
import assert from "node:assert/strict";
import test from "node:test";
import vm from "node:vm";
import { canvasViewportGuardScript } from "./pluginCanvasGuard.js";

function meta(attributes, localName = "meta") {
  return {
    nodeType: 1,
    localName,
    attributes,
    writes: 0,
    getAttribute(name) {
      return this.attributes[name] ?? null;
    },
    setAttribute(name, value) {
      this.attributes[name] = value;
      this.writes++;
    },
  };
}

/** Runs the guard on a document with these metas; `heard` is what its observer was given to call. */
function guarded(metas, { observer = true } = {}) {
  const watch = {};
  class MutationObserver {
    constructor(heard) {
      watch.heard = heard;
    }
    observe(target, options) {
      watch.target = target;
      watch.options = options;
    }
  }
  // The document's start: no root element yet.
  const document = { nodeType: 9, documentElement: null, querySelectorAll: (selector) => (selector === "meta" ? metas : []) };
  vm.runInNewContext(canvasViewportGuardScript, observer ? { document, MutationObserver } : { document });
  return { document, watch };
}

test("the metas the document already has lose viewport-fit=cover, and only the viewport's", () => {
  const metas = [
    meta({ name: "Viewport", content: "width=device-width, VIEWPORT-FIT = COVER" }),
    meta({ name: "viewport", content: "width=device-width" }),
    meta({ name: "theme-color", content: "viewport-fit=cover" }),
    meta({ name: "viewport" }),
    meta({ charset: "utf-8" }),
  ];
  const { document, watch } = guarded(metas);
  assert.deepEqual(
    metas.map((node) => [node.attributes.content, node.writes]),
    [
      ["width=device-width", 1],
      ["width=device-width", 0],
      ["viewport-fit=cover", 0],
      [undefined, 0],
      [undefined, 0],
    ],
  );
  // The document itself is watched, for new nodes and for the two attributes that matter.
  assert.equal(watch.target, document);
  assert.deepEqual({ ...watch.options, attributeFilter: [...watch.options.attributeFilter] }, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ["name", "content"],
  });
});

test("a content is read as lib/pluginCanvas.ts reads it", () => {
  const cases = [
    ["width=device-width, initial-scale=1, viewport-fit=cover", "width=device-width, initial-scale=1"],
    ["viewport-fit=cover, width=device-width", "width=device-width"],
    ["width=device-width, viewport-fit=cover, initial-scale=1", "width=device-width, initial-scale=1"],
    ["viewport-fit=cover", ""],
    ["width=device-width,\n\tViewport-Fit\t=\ncover ,initial-scale=1", "width=device-width,\n\tinitial-scale=1"],
    ["width=device-width viewport-fit=cover initial-scale=1", "width=device-width initial-scale=1"],
    ["width=device-width; viewport-fit=cover; initial-scale=1", "width=device-width; initial-scale=1"],
    ["viewport-fit=cover, width=1, viewport-fit=cover", "width=1"],
    ["width=device-width, viewport-fit=contain", "width=device-width, viewport-fit=contain"],
    ["width=device-width, my-viewport-fit=cover", "width=device-width, my-viewport-fit=cover"],
    ["viewport-fit=covers", "viewport-fit=covers"],
    ["viewport-fit, cover", "viewport-fit, cover"],
    ["", ""],
  ];
  const metas = cases.map(([content]) => meta({ name: "viewport", content }));
  guarded(metas);
  assert.deepEqual(
    metas.map((node) => [node.attributes.content, node.writes]),
    cases.map(([content, want]) => [want, content === want ? 0 : 1]),
  );
});

test("a meta the page's script adds or changes loses it too, and the guard's own write is not written again", () => {
  const theme = meta({ name: "theme-color", content: "viewport-fit=cover" });
  const { watch } = guarded([theme]);
  // Added on its own, and inside what is added.
  const added = meta({ name: "viewport", content: "viewport-fit=cover, initial-scale=1" });
  const inside = meta({ name: "viewport", content: "viewport-fit=cover" });
  const head = { ...meta({}, "head"), querySelectorAll: () => [inside] };
  watch.heard([{ type: "childList", addedNodes: [added, { nodeType: 3 }, head] }]);
  assert.deepEqual([added.attributes.content, added.writes, inside.attributes.content, inside.writes, head.writes], ["initial-scale=1", 1, "", 1, 0]);

  // Changed afterwards; then the guard's own write is heard back.
  added.attributes.content = "initial-scale=1,viewport-fit=cover";
  watch.heard([{ type: "attributes", target: added }]);
  watch.heard([{ type: "attributes", target: added }]);
  assert.deepEqual([added.attributes.content, added.writes], ["initial-scale=1", 2]);

  // A meta that becomes the viewport's by its name.
  theme.attributes.name = "VIEWPORT";
  watch.heard([{ type: "attributes", target: theme }]);
  assert.deepEqual([theme.attributes.content, theme.writes], ["", 1]);
});

test("a document that cannot be watched is still swept, and nothing is thrown into the page", () => {
  const metas = [meta({ name: "viewport", content: "viewport-fit=cover" })];
  guarded(metas, { observer: false });
  assert.equal(metas[0].attributes.content, "");
  vm.runInNewContext(canvasViewportGuardScript, {});
});

test("appearance messages mirror Console theme, light/dark scheme and --morph-* tokens onto :root", () => {
  const attrs = {};
  const props = {};
  const style = {
    colorScheme: "",
    setProperty(k, v) {
      props[k] = v;
    },
    removeProperty(k) {
      delete props[k];
    },
  };
  const root = {
    setAttribute(k, v) {
      attrs[k] = v;
    },
    style,
  };
  let onMessage = null;
  const document = { nodeType: 9, documentElement: root, querySelectorAll: () => [] };
  vm.runInNewContext(canvasViewportGuardScript, {
    document,
    addEventListener(type, fn) {
      if (type === "message") onMessage = fn;
    },
  });
  assert.equal(typeof onMessage, "function");

  onMessage({
    data: JSON.stringify({
      type: "init",
      appearance: {
        id: "aojashin",
        scheme: "light",
        fontLevel: 2,
        fontScale: 1,
        cssVars: {
          theme: { "text-sm": "14px", "only-light": "1px", "bad;key": "1px" },
          light: { background: "#f3f7fb", primary: "#39587b", evil: "url(https://evil.invalid)" },
          dark: { background: "#0f141c", primary: "#cfa35a" },
        },
      },
    }),
  });
  assert.deepEqual(attrs, { "data-scheme": "light", "data-theme": "aojashin", "data-font-level": "2" });
  assert.equal(style.colorScheme, "light");
  assert.deepEqual(props, {
    "--morph-text-sm": "14px",
    "--morph-only-light": "1px",
    "--morph-background": "#f3f7fb",
    "--morph-primary": "#39587b",
    "--morph-font-scale": "1",
  });

  onMessage({
    data: JSON.stringify({
      type: "appearance",
      appearance: {
        id: "midnight",
        scheme: "dark",
        fontLevel: 4,
        fontScale: 1.25,
        bottomInset: 84,
        cssVars: {
          theme: { "text-sm": "16px" },
          light: { background: "#f3f7fb" },
          dark: { background: "#0f141c", primary: "#cfa35a" },
        },
      },
    }),
  });
  assert.deepEqual(attrs, { "data-scheme": "dark", "data-theme": "midnight", "data-font-level": "4" });
  assert.equal(style.colorScheme, "dark");
  assert.deepEqual(props, {
    "--morph-text-sm": "16px",
    "--morph-background": "#0f141c",
    "--morph-primary": "#cfa35a",
    "--morph-font-scale": "1.25",
    "--morph-bottom-inset": "84px",
  });

  // Zero bottomInset writes 0px; absent or negative bottomInset removes --morph-bottom-inset via appliedVars.
  onMessage({
    data: JSON.stringify({
      type: "appearance",
      appearance: {
        id: "midnight",
        scheme: "dark",
        fontLevel: 4,
        fontScale: 1.25,
        bottomInset: 0,
        cssVars: { theme: { "text-sm": "16px" }, dark: { background: "#0f141c" } },
      },
    }),
  });
  assert.equal(props["--morph-bottom-inset"], "0px");

  onMessage({
    data: JSON.stringify({
      type: "appearance",
      appearance: {
        id: "midnight",
        scheme: "dark",
        fontLevel: 4,
        fontScale: 1.25,
        bottomInset: -12,
        cssVars: { theme: { "text-sm": "16px", "bottom-inset": "99px" }, dark: { background: "#0f141c" } },
      },
    }),
  });
  assert.equal("--morph-bottom-inset" in props, false);
});
