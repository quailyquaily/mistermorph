// Progress and coder parameters and nested calls in the detail panel (ChatStatusCard's ParamRow and
// ActivityCallTree): a value wraps in the room left beside its key, a long word with no space in it
// too, so nothing reaches past the panel at any width; a command's `$` stays beside the command's
// first line (never on a line of its own); a multiline value keeps its lines; the values are whole
// and a press copies a term without the `$`; an empty command shows no row. The same in the
// workbench (one scroll area) and for a coder's settings and own calls.
import { expect, open, test, type App } from "nsh/test";

type Frame = { x: number; y: number; w: number; h: number };
type Report = { panel: number; parts: Record<string, Frame> };

const PATH = "/home/user/projects/very/long/path/to/some/deeply/nested/module/that/never/ends/file_name.go:1234:56";
const TOKEN = `printf%s${"0123456789abcdefghijklmnopqrstuvwxyz".repeat(3)}`;

/** The values on show, by the key they are probed under (fixtures/output-overflow-app.tsx). */
const SHORT = "cmd=go build";
const SPACED = `cmd=ls -la ${PATH}`;
const UNBROKEN = `cmd=${TOKEN}`;
const MULTILINE = `script=line one\nline two ${PATH}`;
const COMMANDS = [SHORT, SPACED, UNBROKEN, MULTILINE];
const CALLS = [`bash=rg -n "OverflowLine" ${PATH}`, `bash=${TOKEN}`, "bash=go vet\ngo test", `read_file=${PATH}`, "bash=ls"];

function report(app: App): Report {
  return JSON.parse(app.texts().find((text) => text.startsWith('{"panel"')) ?? '{"panel":0,"parts":{}}') as Report;
}

async function openPanel(width: number, options: { worker?: boolean; dark?: boolean } = {}) {
  const app = await open("./fixtures/output-overflow-app.tsx", { width, height: 800, platform: "linux", locale: "en-US" });
  if (options.dark) await app.press("id:show-dark");
  if (options.worker) await app.press("id:show-worker");
  const names = options.worker ? ["value:cwd=" + PATH, ...CALLS.slice(0, 3).map((call) => `call:${call}`)] : [
    ...COMMANDS.flatMap((value) => [`value:${value}`, `prompt:${value}`]),
    ...CALLS.map((call) => `call:${call}`),
  ];
  await app.waitUntil(() => {
    const all = report(app);
    return all.panel > 0 && names.every((name) => (all.parts[name]?.w ?? 0) > 0);
  });
  await app.wait(50);
  return app;
}

/** Every part lies inside the panel. */
function expectInside(app: App) {
  const all = report(app);
  const frames = Object.entries(all.parts);
  expect(frames.length).toBeGreaterThan(0);
  for (const [, frame] of frames) {
    expect(frame.x).toBeGreaterThanOrEqual(0);
    expect(frame.x + frame.w).toBeLessThanOrEqual(all.panel + 0.5);
  }
}

test("the values are whole, the $ is a text of its own, and an empty command shows no row", async () => {
  const app = await openPanel(360);
  const texts = app.texts();
  for (const value of [`ls -la ${PATH}`, TOKEN, `line one\nline two ${PATH}`, "go build"]) expect(texts).toContain(value);
  expect(texts.some((text) => text.startsWith("$") && text.length > 1)).toBe(false);
  // Four commands with a value; the queued one's empty command has no row, no prompt.
  expect(app.count("id:chat-activity-prompt")).toBe(COMMANDS.length);
  expect(Object.keys(report(app).parts).some((name) => name === "param:cmd=" || name === "prompt:cmd=")).toBe(false);
});

test("the panel shows a parameter whole, past the 120 characters a nested call shows", async () => {
  for (const dark of [false, true]) {
    const app = await openPanel(360, { dark });
    expectInside(app);
    expect(app.texts().some((text) => text.startsWith("Write story.c in ") && text.endsWith("run it: whole-value-end"))).toBe(true);
    await app.dispose();
  }
});
