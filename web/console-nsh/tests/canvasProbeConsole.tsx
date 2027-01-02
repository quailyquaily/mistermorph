// A test entry (tests/harness.ts `openConsole({ canvasProbe: true })`): the console, standing in
// for an inline plugin canvas page so headless tests can drive `session.receive(...)` on the real
// `PluginCanvasView` (for example, triggering a `confirm()` modal to verify inline `<WebView>`
// z-order hiding), and telling the test of every message the page is sent
// (`morph.fixture.canvas.posted`).
import { host } from "nsh";
import { type CanvasSession, watchCanvasSessions } from "../lib/pluginCanvas";
import { fontSizeState, themeState } from "../lib/stores/index.js";
import "../App";

host.on("morph.fixture.theme", (data) => themeState.setTheme(String((data as { theme: string }).theme)));
host.on("morph.fixture.fontSize", (data) => fontSizeState.setLevel(Number((data as { level: number }).level)));

const sessions: CanvasSession[] = [];

watchCanvasSessions((session) => {
  sessions.push(session);
  // What the page is sent goes to the test as well (`canvasPosts(app)`).
  const attach = session.attach.bind(session);
  session.attach = (post) =>
    attach((message) => {
      host.post("morph.fixture.canvas.posted", JSON.parse(message));
      post(message);
    });
});

host.on("morph.fixture.canvas.say", (data) => {
  const { message } = (data || {}) as { message?: unknown };
  const active = sessions[sessions.length - 1];
  active?.receive(typeof message === "string" ? message : JSON.stringify(message));
});

host.on("morph.fixture.canvas.error", (data) => {
  const { message = "", code, url } = (data || {}) as { message?: string; code?: string; url?: string };
  const active = sessions[sessions.length - 1];
  active?.reportWebError({ message, code, url });
});
