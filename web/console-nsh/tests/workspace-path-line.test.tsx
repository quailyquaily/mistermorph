// The workspace panel's path line (components/chat/WorkspacePathLine.tsx): what it writes for the
// home, a folder in it and a path elsewhere, whole while it fits, else cut keeping its beginning.
import { expect, open, test, type App } from "nsh/test";

type Line = {
  testID: string;
  room: number;
  fullWidth: number;
  shownWidth: number;
  shownHeight: number;
  fullHeight: number;
  text: string;
  truncated: boolean;
};
type Report = { box: number; path: string; line: Line | null };

function report(app: App): Report {
  return JSON.parse(app.texts().find((text) => text.startsWith('{"box"')) ?? '{"box":0,"path":"","line":null}') as Report;
}

/** Waits for the line to be laid out for the box, and for its cut to settle. */
async function settled(app: App) {
  await app.waitUntil(() => {
    const now = report(app);
    const line = now.line;
    return !!line && now.box > 0 && line.room > 0 && line.fullWidth > 0 && line.shownWidth > 0 && line.room <= now.box;
  });
  await app.wait(50);
  return report(app);
}

async function show(app: App, path: string, width: number) {
  await app.press(`id:path-${path}`);
  await app.press(`id:width-${width}`);
  return settled(app);
}

test("the home is ~, a folder in it ~/…, and a path elsewhere is written in full", async () => {
  const app = await open("./fixtures/workspace-path-app.tsx", { width: 1100, height: 600, platform: "linux", locale: "en-US" });
  expect((await show(app, "home", 480)).line!.text).toBe("~");
  expect((await show(app, "short", 480)).line!.text).toBe("~/notes");
  expect((await show(app, "long", 960)).line!.text).toBe(
    "~/code/clients/acme/monorepo/services/billing-gateway/internal/reconciliation-worker",
  );
  expect((await show(app, "outside", 960)).line!.text).toBe("/srv/data/projects/archive/2026/quarterly-reports/finance-department-final");
  // Short paths fit even the narrowest box.
  expect((await show(app, "home", 80)).line!.truncated).toBe(false);
  expect((await show(app, "short", 80)).line!.truncated).toBe(false);
  // A path outside the home keeps its own beginning when cut.
  const outside = await show(app, "outside", 240);
  expect(outside.line!.truncated).toBe(true);
  expect(outside.line!.text.startsWith("/srv/")).toBe(true);
  expect(outside.line!.text.endsWith("final")).toBe(true);
});
