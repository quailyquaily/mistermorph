// A test entry (tests/harness.ts `openConsole({ canvasProbe: true })`): the console, standing in
// for an inline plugin canvas page so headless tests can drive `session.receive(...)` on the real
// `PluginCanvasView` (for example, triggering a `confirm()` modal to verify inline `<WebView>`
// z-order hiding).
import { host } from "nsh";
import { type CanvasSession, watchCanvasSessions } from "../lib/pluginCanvas";
import "../App";

const sessions: CanvasSession[] = [];

watchCanvasSessions((session) => {
  sessions.push(session);
});

host.on("morph.fixture.canvas.say", (data) => {
  const { message } = (data || {}) as { message?: unknown };
  const active = sessions[sessions.length - 1];
  active?.receive(typeof message === "string" ? message : JSON.stringify(message));
});
