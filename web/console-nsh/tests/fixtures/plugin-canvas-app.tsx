// A test entry for tests/web/plugin-canvas.test.tsx: a plugin's canvas page in a real web view, as
// PluginCanvasView shows one, with the document the agent gives it (its policy first, the same
// text as plugins.CanvasContentSecurityPolicy). The page tries what a canvas must not be
// able to do and reports what happened through its one declared action, read out below it. It
// also asks for `viewport-fit=cover`, in its text and from its script: neither stays.
import type { WebViewRef } from "nsh";
import { mount, signal, Text, View, WebView } from "nsh";
import { CANVAS_HOST, canvasBase, canvasViewportGuardScript, normalizeCanvas, openCanvasSession } from "../../lib/pluginCanvas";

const CSP =
  "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'; form-action 'none'";

const PAGE = `<!-- <head> --><!doctype html><title>Probe</title><meta name="viewport" content="width=device-width, viewport-fit=cover"><body><p id="out">probing</p><script>
(async function () {
  var report = { bridge: typeof (window.nsh && window.nsh.postMessage) === "function", init: null };
  window.addEventListener("message", function (event) {
    try { var m = JSON.parse(event.data); if (m.type === "init") report.init = m.state; } catch (e) {}
  });
  if (report.bridge) window.nsh.postMessage(JSON.stringify({ type: "ready" }));
  var made = document.createElement("meta");
  made.setAttribute("name", "viewport");
  made.setAttribute("content", "initial-scale=1, viewport-fit=cover");
  document.head.appendChild(made);
  async function tried(name, run) {
    try { await run(); report[name] = "allowed"; } catch (e) { report[name] = "blocked"; }
  }
  await tried("fetch", function () { return fetch("https://example.com/", { mode: "no-cors" }); });
  await tried("fetchConsole", function () { return fetch("/api/proxy"); });
  await tried("image", function () {
    return new Promise(function (ok, fail) { var i = new Image(); i.onload = ok; i.onerror = fail; i.src = "https://example.com/x.png?" + Date.now(); });
  });
  await tried("script", function () {
    return new Promise(function (ok, fail) { var s = document.createElement("script"); s.onload = ok; s.onerror = fail; s.src = "https://example.com/x.js"; document.head.appendChild(s); });
  });
  await tried("socket", function () {
    return new Promise(function (ok, fail) { var w = new WebSocket("wss://example.com/"); w.onopen = ok; w.onerror = fail; });
  });
  await tried("parent", function () { return Promise.resolve(parent.document.title); });
  await tried("storage", function () { return Promise.resolve(localStorage.getItem("x")); });
  await new Promise(function (ok) { setTimeout(ok, 300); });
  made.setAttribute("content", "viewport-fit=cover, initial-scale=2");
  await new Promise(function (ok) { setTimeout(ok, 50); });
  report.viewports = Array.prototype.map.call(document.querySelectorAll("meta[name=viewport]"), function (m) { return m.getAttribute("content"); });
  document.getElementById("out").textContent = JSON.stringify(report);
  window.nsh.postMessage(JSON.stringify({ action: "report", args: report }));
})();
</script></body>`;

const canvas = normalizeCanvas({
  id: "probe",
  name: "Probe",
  entry: "canvas/index.html",
  html: `<!doctype html><meta http-equiv="Content-Security-Policy" content="${CSP}">\n${PAGE}`,
  actions: [{ name: "report", confirm: false }],
  state: { hello: "from the console" },
  state_revision: "s1",
});

const report = signal("");
const locked = signal(false);
const session = openCanvasSession({
  canvas,
  confirm: async () => true,
  readState: async () => canvas,
  sendAction: async (_action, args) => {
    report.set(JSON.stringify(args));
    return { taskId: "task" };
  },
});

mount(() => (
  <View class="flex-1 bg-paper">
    <Text testID="report">{`report=${report()}`}</Text>
    <WebView
      ref={(node: WebViewRef) => session.attach((message) => node.postMessage(message))}
      html={canvas.html}
      baseUrl={canvasBase("default", "probe")}
      allowNavigation={locked() ? [] : [`*.${CANVAS_HOST}`]}
      injectedJavaScriptBeforeContentLoaded={canvasViewportGuardScript}
      incognito
      onLoadStart={() => locked.set(true)}
      onLoad={() => locked.set(true)}
      onMessage={(event) => {
        locked.set(true);
        session.receive(event.data);
      }}
      class="h-96 w-full"
      testID="web"
    />
  </View>
));
