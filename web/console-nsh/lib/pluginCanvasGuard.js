// The script a plugin canvas's web view runs before its page (components/plugins/PluginCanvasView.tsx
// passes it as `injectedJavaScriptBeforeContentLoaded`). It takes `viewport-fit=cover` out of
// every viewport meta the document has or gets, also one a script of the page makes or changes:
// the canvas sits inside a container that already keeps clear of the system's bars, and Android
// would give the page the window's insets a second time (lib/pluginCanvas.ts says more). A content
// is read as `stripViewportFitCover` there reads it.
//
// It watches the document itself (there is no root element yet at the document's start) and writes
// only a content that differs, so its own writes end there. It is the web view's script, not the
// page's: the page's policy does not apply to it, and nothing of the page is given more.
//
// Plain JavaScript in a string, in a module of its own, so that lib/pluginCanvasGuard.test.mjs can
// run it against a document made of fakes (`nsh test` runs no code from strings).
export const canvasViewportGuardScript = `(function () {
  function sep(c) { return c === " " || c === "\\t" || c === "\\n" || c === "\\r" || c === "=" || c === "," || c === ";"; }
  function strip(s) {
    var n = s.length, out = "", kept = 0, i = 0, cut = false;
    while (i < n) {
      while (i < n && sep(s.charAt(i))) i++;
      var keyFrom = i;
      while (i < n && !sep(s.charAt(i))) i++;
      var key = s.slice(keyFrom, i);
      while (i < n && s.charAt(i) !== "=" && s.charAt(i) !== ",") i++;
      while (i < n && sep(s.charAt(i)) && s.charAt(i) !== ",") i++;
      var valueFrom = i;
      while (i < n && !sep(s.charAt(i))) i++;
      if (key.toLowerCase() !== "viewport-fit" || s.slice(valueFrom, i).toLowerCase() !== "cover") continue;
      out += s.slice(kept, keyFrom);
      while (i < n && sep(s.charAt(i)) && s.charAt(i) !== "=") i++;
      kept = i;
      cut = true;
    }
    if (!cut) return s;
    return kept === n ? out.replace(/[ \\t\\n\\r,;]+$/, "") : out + s.slice(kept);
  }
  function fix(node) {
    if (!node || node.nodeType !== 1 || String(node.localName).toLowerCase() !== "meta") return;
    if (String(node.getAttribute("name")).toLowerCase() !== "viewport") return;
    var content = node.getAttribute("content");
    if (typeof content !== "string") return;
    var next = strip(content);
    if (next !== content) node.setAttribute("content", next);
  }
  function sweep(root) {
    if (!root) return;
    fix(root);
    if (!root.querySelectorAll) return;
    var metas = root.querySelectorAll("meta");
    for (var i = 0; i < metas.length; i++) fix(metas[i]);
  }
  var appliedVars = [];
  function safeKey(k) { return typeof k === "string" && /^[a-z0-9-]+$/i.test(k); }
  function safeVal(v) {
    if (typeof v === "number") return isFinite(v) ? String(v) : "";
    if (typeof v !== "string") return "";
    if (/[;{}\\r\\n]|url\\s*\\(/i.test(v)) return "";
    return v.trim();
  }
  function applyAppearance(next) {
    if (!next || typeof next !== "object") return;
    var scheme = next.scheme === "dark" ? "dark" : next.scheme === "light" ? "light" : "";
    if (!scheme) return;
    var root = typeof document !== "undefined" && document ? document.documentElement : null;
    if (!root) return;
    if (typeof root.setAttribute === "function") {
      root.setAttribute("data-scheme", scheme);
      if (typeof next.id === "string" && /^[a-z0-9_.-]{1,64}$/i.test(next.id)) {
        root.setAttribute("data-theme", next.id);
      }
      if (typeof next.fontLevel === "number" && isFinite(next.fontLevel)) {
        root.setAttribute("data-font-level", String(next.fontLevel));
      }
    }
    var style = root.style;
    if (!style) return;
    style.colorScheme = scheme;
    if (typeof style.setProperty !== "function" || typeof style.removeProperty !== "function") return;
    var merged = Object.create(null);
    var vars = next.cssVars;
    if (vars && typeof vars === "object") {
      var groups = [vars.theme, vars[scheme]];
      for (var g = 0; g < groups.length; g++) {
        var group = groups[g];
        if (!group || typeof group !== "object") continue;
        var keys = Object.keys(group);
        for (var i = 0; i < keys.length; i++) {
          var k = keys[i];
          if (!safeKey(k)) continue;
          var val = safeVal(group[k]);
          if (val) merged[k] = val;
        }
      }
    }
    if (typeof next.fontScale === "number" && isFinite(next.fontScale)) {
      merged["font-scale"] = String(next.fontScale);
    }
    if (typeof next.bottomInset === "number") {
      if (isFinite(next.bottomInset) && next.bottomInset >= 0) {
        merged["bottom-inset"] = (next.bottomInset || 0) + "px";
      } else {
        delete merged["bottom-inset"];
      }
    }
    for (var r = 0; r < appliedVars.length; r++) {
      if (!(appliedVars[r] in merged)) style.removeProperty("--morph-" + appliedVars[r]);
    }
    var nextKeys = Object.keys(merged);
    for (var n = 0; n < nextKeys.length; n++) {
      style.setProperty("--morph-" + nextKeys[n], merged[nextKeys[n]]);
    }
    appliedVars = nextKeys;
  }
  try {
    if (typeof addEventListener === "function") {
      addEventListener("message", function (event) {
        try {
          var raw = event && event.data;
          var msg = typeof raw === "string" ? JSON.parse(raw) : raw;
          if (msg && (msg.type === "init" || msg.type === "appearance") && msg.appearance) {
            applyAppearance(msg.appearance);
          }
        } catch (e) {}
      });
    }
  } catch (e) {}
  try {
    sweep(document);
    if (typeof MutationObserver !== "function") return;
    new MutationObserver(function (records) {
      for (var i = 0; i < records.length; i++) {
        var record = records[i];
        if (record.type === "attributes") fix(record.target);
        else for (var j = 0; j < record.addedNodes.length; j++) sweep(record.addedNodes[j]);
      }
    }).observe(document, { childList: true, subtree: true, attributes: true, attributeFilter: ["name", "content"] });
  } catch (e) {}
})();`;

