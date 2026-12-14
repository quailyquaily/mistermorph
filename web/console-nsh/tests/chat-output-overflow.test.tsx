// Progress and coder output in the detail panel: the empty states show no lines.
import { expect, open, test, type App } from "nsh/test";

type Line = { line: number; testID: string; viewport: number; content: number; offset: number; scrolls: boolean };
type Report = { panel: number; lines: Line[] };

function report(app: App): Report {
  return JSON.parse(app.texts().find((text) => text.startsWith('{"panel"')) ?? '{"panel":0,"lines":[]}') as Report;
}

async function settle(app: App, ids: string[]) {
  await app.waitUntil(() => {
    const all = report(app);
    return all.panel > 0 && ids.every((id) => all.lines.some((line) => line.testID === id && line.viewport > 0 && line.content > 0));
  });
  await app.wait(50);
}

async function openPanel(width: number, kind: "activity" | "worker") {
  const app = await open("./fixtures/output-overflow-app.tsx", { width, height: 800, platform: "linux", locale: "en-US" });
  if (kind === "worker") await app.press("id:show-worker");
  await settle(app, kind === "worker" ? ["chat-worker-process"] : ["chat-activity-title"]);
  return app;
}

test("the empty states show no lines", async () => {
  const app = await openPanel(360, "activity");
  await app.press("id:show-missing-worker");
  await app.waitFor("id:chat-detail-empty");
  expect(app.shows("text:No output yet.") || app.shows("id:chat-detail-empty")).toBe(true);
  expect(app.count("id:chat-worker-process")).toBe(0);
  await app.press("id:show-empty");
  await app.press("id:show-activity");
  await app.waitFor("id:chat-detail-empty");
  expect(app.count("id:chat-activity-param")).toBe(0);
  expect(app.count("id:chat-activity-title")).toBe(0);
  expect(report(app).lines.length).toBe(0);
});
