// A test entry for tests/web/plugin-canvas.test.tsx: mounts real 390×844 full-height HTML WebViews
// with canvasViewportGuardScript and openCanvasSession appearance updates (bottomInset = 118 and 0),
// exercising the exact CSS rules of plugins/swarm/canvas/index.html (flex main scroller + #composer
// bottom bar + composer-hidden tab) and plugins/rearview/canvas/index.html (document main scroller
// + .more button + .veil/.sheet modal). lib/pluginCanvasGuard.test.mjs asserts these CSS rules match
// the real plugin files verbatim so the fixture cannot drift.
import type { WebViewRef } from "nsh";
import { Button as Pressable } from "nsh/base";
import { mount, signal, Text, View, WebView } from "nsh";
import {
  CANVAS_HOST,
  canvasBase,
  canvasViewportGuardScript,
  normalizeCanvas,
  openCanvasSession,
  type CanvasAppearance,
} from "../../lib/pluginCanvas";

const CSP =
  "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'; form-action 'none'";

function makeAppearance(bottomInset: number): CanvasAppearance {
  return {
    id: "aojashin",
    scheme: "light",
    fontLevel: 2,
    fontScale: 1,
    bottomInset,
    cssVars: {
      theme: { "text-sm": "14px", "bottom-inset": `${bottomInset}px` },
      light: { background: "#f3f7fb", primary: "#39587b" },
      dark: { background: "#0f141c", primary: "#cfa35a" },
    },
  };
}

const SWARM_PAGE = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><style>
  :root { --bg: #f5f4f1; --card: #ffffff; --ink: #1f1e1c; --soft: #6b6862; --line: #d9d6cf; --accent: #3b6fd4; --accent-ink: #ffffff; }
  * { box-sizing: border-box; }
  html, body { margin: 0; height: 100%; }
  body { background: var(--bg); color: var(--ink); font: 14px/1.45 system-ui, -apple-system, "Segoe UI", sans-serif; display: flex; flex-direction: column; }
  button, select, textarea { font: inherit; color: inherit; }
  button { background: var(--card); border: 1px solid var(--line); border-radius: 7px; padding: 4px 10px; cursor: pointer; min-height: 30px; }
  button.primary { background: var(--accent); border-color: var(--accent); color: var(--accent-ink); }
  select, textarea { background: var(--card); border: 1px solid var(--line); border-radius: 7px; padding: 5px 8px; }
  header { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; padding: 10px 12px 8px; }
  #tabs { display: flex; gap: 4px; padding: 0 12px; border-bottom: 1px solid var(--line); }
  main { flex: 1 1 auto; min-height: 0; overflow: auto; padding: 12px 12px calc(12px + var(--morph-bottom-inset, 0px)); }
  .post { background: var(--card); border: 1px solid var(--line); border-radius: 9px; padding: 7px 10px; margin-bottom: 7px; }
  #composer { display: none; gap: 8px; align-items: flex-end; padding: 8px 12px calc(10px + var(--morph-bottom-inset, 0px)); border-top: 1px solid var(--line); background: var(--bg); }
  #composer textarea { flex: 1 1 auto; resize: none; height: 54px; }
  #composer .as { color: var(--soft); font-size: 12px; padding-bottom: 8px; white-space: nowrap; }
</style></head><body>
<header><span id="title" style="font-weight:600">Swarm</span></header>
<div id="tabs"><button type="button">Board</button></div>
<main id="main"></main>
<div id="composer">
  <span class="as" id="as">as @you</span>
  <textarea id="text" aria-label="Post to the board"></textarea>
  <button class="primary" id="send">Post</button>
</div>
<script>
(function () {
  var main = document.getElementById("main");
  var composer = document.getElementById("composer");
  function measure() {
    var html = "";
    for (var i = 1; i <= 30; i++) html += '<div class="post" data-seq="' + i + '">Post #' + i + ' on the swarm board</div>';
    main.innerHTML = html;
    composer.style.display = "flex";
    main.scrollTop = main.scrollHeight;
    var rootVar = getComputedStyle(document.documentElement).getPropertyValue("--morph-bottom-inset").trim();
    var mainPad = getComputedStyle(main).paddingBottom;
    var compPad = getComputedStyle(composer).paddingBottom;
    var compRect = composer.getBoundingClientRect();
    var textRect = document.getElementById("text").getBoundingClientRect();
    var sendRect = document.getElementById("send").getBoundingClientRect();
    var lastPostRect = main.querySelector(".post:last-child").getBoundingClientRect();

    // Members / Overview tab mode: #composer hidden, bottom button inside <main>.
    composer.style.display = "none";
    main.innerHTML = html + '<p style="margin:0"><button id="settle">Kill all workers and settle</button></p>';
    main.scrollTop = main.scrollHeight;
    var settleRect = document.getElementById("settle").getBoundingClientRect();
    composer.style.display = "flex";

    window.nsh.postMessage(JSON.stringify({
      action: "report",
      args: {
        viewportHeight: window.innerHeight,
        rootVar: rootVar,
        mainPaddingBottom: mainPad,
        composerPaddingBottom: compPad,
        composerTop: Math.round(compRect.top),
        composerBottom: Math.round(compRect.bottom),
        textBottom: Math.round(textRect.bottom),
        sendBottom: Math.round(sendRect.bottom),
        lastPostBottom: Math.round(lastPostRect.bottom),
        settleBottom: Math.round(settleRect.bottom),
      },
    }));
  }
  window.addEventListener("message", function (event) {
    try {
      var m = JSON.parse(event.data);
      if (m.type === "init" || m.type === "appearance") setTimeout(measure, 20);
    } catch (e) {}
  });
  window.nsh.postMessage(JSON.stringify({ type: "ready" }));
})();
</script></body></html>`;

const REARVIEW_PAGE = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><style>
  :root { --paper: #fbfbfa; --ink: #161616; --dim: #6b6b68; --line: #dcdcd8; --fill: #efefec; --mono: ui-monospace, Menlo, Consolas, monospace; }
  * { box-sizing: border-box; }
  html, body { margin: 0; background: var(--paper); color: var(--ink); }
  body { font: 13px/1.45 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; min-width: 280px; }
  main { max-width: 860px; margin: 0 auto; padding: 12px 12px calc(12px + var(--morph-bottom-inset, 0px)); }
  button { font: inherit; color: inherit; background: transparent; border: 1px solid var(--line); border-radius: 6px; padding: 6px 10px; cursor: pointer; }
  .list { border-top: 1px solid var(--line); margin-top: 8px; }
  .row { display: block; width: 100%; padding: 7px 2px; border-bottom: 1px solid var(--line); font-family: var(--mono); font-size: 12px; }
  .more { width: 100%; margin-top: 10px; }
  .veil { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.5); display: none; align-items: center; justify-content: center; padding: 10px 10px calc(10px + var(--morph-bottom-inset, 0px)); }
  .veil.open { display: flex; }
  .sheet { background: var(--paper); border: 1px solid var(--line); border-radius: 10px; width: 100%; max-width: 760px; max-height: 100%; display: flex; flex-direction: column; padding: 12px; gap: 8px; }
  .sheet textarea { width: 100%; flex: 1 1 auto; min-height: 180px; height: 70vh; resize: none; }
  .sheet .bar { display: flex; gap: 6px; margin: 0; }
</style></head><body>
<main>
  <h1>Rearview</h1>
  <div class="list" id="list"></div>
  <button type="button" class="more" id="more">Show more (10)</button>
</main>
<div class="veil" id="veil">
  <div class="sheet">
    <textarea readonly>frozen</textarea>
    <div class="bar"><button type="button" id="copy">Copy</button><button type="button" id="close">Close</button></div>
  </div>
</div>
<script>
(function () {
  var list = document.getElementById("list");
  var veil = document.getElementById("veil");
  var rows = "";
  for (var i = 1; i <= 40; i++) rows += '<div class="row">2027-01-02T12:00Z  rv_000000' + (i < 10 ? "0" + i : i) + '  turn>read  ✓</div>';
  list.innerHTML = rows;
  function measure() {
    var scroller = document.scrollingElement || document.documentElement;
    scroller.scrollTop = scroller.scrollHeight;
    var mainEl = document.querySelector("main");
    var rootVar = getComputedStyle(document.documentElement).getPropertyValue("--morph-bottom-inset").trim();
    var mainPad = getComputedStyle(mainEl).paddingBottom;
    var moreRect = document.getElementById("more").getBoundingClientRect();

    veil.classList.add("open");
    var veilPad = getComputedStyle(veil).paddingBottom;
    var copyRect = document.getElementById("copy").getBoundingClientRect();
    var closeRect = document.getElementById("close").getBoundingClientRect();
    veil.classList.remove("open");

    window.nsh.postMessage(JSON.stringify({
      action: "report",
      args: {
        viewportHeight: window.innerHeight,
        rootVar: rootVar,
        mainPaddingBottom: mainPad,
        veilPaddingBottom: veilPad,
        moreBottom: Math.round(moreRect.bottom),
        copyBottom: Math.round(copyRect.bottom),
        closeBottom: Math.round(closeRect.bottom),
      },
    }));
  }
  window.addEventListener("message", function (event) {
    try {
      var m = JSON.parse(event.data);
      if (m.type === "init" || m.type === "appearance") setTimeout(measure, 20);
    } catch (e) {}
  });
  window.nsh.postMessage(JSON.stringify({ type: "ready" }));
})();
</script></body></html>`;

function buildSession(id: string, html: string, onReport: (json: string) => void) {
  const canvas = normalizeCanvas({
    id,
    name: id,
    entry: "canvas/index.html",
    html: `<!doctype html><meta http-equiv="Content-Security-Policy" content="${CSP}">\n${html}`,
    actions: [{ name: "report", confirm: false, has_command: true }],
    state: {},
    state_revision: "s1",
  });
  const session = openCanvasSession({
    canvas,
    chat: false,
    confirm: async () => true,
    readState: async () => canvas,
    sendAction: async (_action, args) => {
      onReport(JSON.stringify(args));
      return { taskId: "" };
    },
  });
  session.setAppearance(makeAppearance(118));
  return { canvas, session };
}

const swarmReport = signal("");
const rearviewReport = signal("");
const activePage = signal<"swarm" | "rearview">("swarm");
const swarmLocked = signal(false);
const rearviewLocked = signal(false);

const swarm = buildSession("swarm", SWARM_PAGE, (r) => swarmReport.set(r));
const rearview = buildSession("rearview", REARVIEW_PAGE, (r) => rearviewReport.set(r));

mount(() => (
  <View class="relative flex-1 bg-paper">
    <If
      when={activePage() === "swarm"}
      else={
        <WebView
          ref={(node: WebViewRef) => rearview.session.attach((message) => node.postMessage(message))}
          html={rearview.canvas.html}
          baseUrl={canvasBase("default", "rearview")}
          allowNavigation={rearviewLocked() ? [] : [`*.${CANVAS_HOST}`]}
          injectedJavaScriptBeforeContentLoaded={canvasViewportGuardScript}
          incognito
          onLoadStart={() => rearviewLocked.set(true)}
          onLoad={() => rearviewLocked.set(true)}
          onMessage={(event) => {
            rearviewLocked.set(true);
            rearview.session.receive(event.data);
          }}
          class="h-full w-full"
          testID="web-rearview"
        />
      }
    >
      <WebView
        ref={(node: WebViewRef) => swarm.session.attach((message) => node.postMessage(message))}
        html={swarm.canvas.html}
        baseUrl={canvasBase("default", "swarm")}
        allowNavigation={swarmLocked() ? [] : [`*.${CANVAS_HOST}`]}
        injectedJavaScriptBeforeContentLoaded={canvasViewportGuardScript}
        incognito
        onLoadStart={() => swarmLocked.set(true)}
        onLoad={() => swarmLocked.set(true)}
        onMessage={(event) => {
          swarmLocked.set(true);
          swarm.session.receive(event.data);
        }}
        class="h-full w-full"
        testID="web-swarm"
      />
    </If>
    <View class="absolute left-0 top-0 z-10 max-w-full gap-1">
      <View class="flex-row gap-1">
        <Pressable
          testID="zero-swarm"
          onPress={() => {
            swarmReport.set("");
            swarm.session.setAppearance(makeAppearance(0));
          }}
        >
          <Text>0</Text>
        </Pressable>
        <Pressable
          testID="show-rearview"
          onPress={() => {
            swarmReport.set("");
            activePage.set("rearview");
          }}
        >
          <Text>rv</Text>
        </Pressable>
        <Pressable
          testID="zero-rearview"
          onPress={() => {
            rearviewReport.set("");
            rearview.session.setAppearance(makeAppearance(0));
          }}
        >
          <Text>rv0</Text>
        </Pressable>
      </View>
      <Text testID="active-report">
        {activePage() === "swarm" ? `swarm=${swarmReport()}` : `rearview=${rearviewReport()}`}
      </Text>
    </View>
  </View>
));
