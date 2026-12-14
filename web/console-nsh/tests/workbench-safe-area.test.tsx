// The phone's workbench and the system's insets (components/frame/Workbench.tsx, lib/systemInsets.ts):
// on a phone the sheet runs to the bottom edge of the screen and takes the bottom inset (Android's
// gesture handle or navigation bar, a phone browser's home indicator) inside its own dark ink, so
// nothing of another colour shows under it and what it shows (Progress, also when it failed) stays
// above the system's controls. The inset is taken once: on Android the frame never takes the bottom
// on phones, the foot of the page's column does while the sheet is shut (`frame-foot-<pt>`) and
// gives it to the sheet while it is open, so the room above it stays the same; the frame keeps its
// top and side insets (the sheet takes none of them there), while a browser's side insets past the
// sheet's 8pt margin are the sheet's. Closing gives the bottom back to the column. Wide windows and
// phones without insets are as before. Headless runs report no frames, so the sheet's padding is in
// its testID (`workbench-sheet.bottom-<pt>.sides-<left>-<right>`); the keyboard (none headless) is
// checked on the numbers in tests/android.test.tsx.
import type { App, SafeArea } from "nsh/test";
import { expect, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const CHAT = "/e/default/chat/topic-1";
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } };
const NO_WORKSPACE = { body: { workspace: { workspace_dir: "", source: "none" } } };

const DONE = {
  id: "t1",
  task: "Clean the disk",
  topic_id: "topic-1",
  created_at: NOW,
  started_at: NOW,
  finished_at: NOW,
  status: "done",
  result: { final: { output: "All done." }, activity: { history: [{ id: "a1", kind: "tool", name: "bash", status: "done", args: { cmd: "du -sh" } }] } },
};
const FAILED = {
  ...DONE,
  status: "failed",
  error: "disk full",
  result: { activity: { history: [{ id: "a1", kind: "tool", name: "bash", status: "failed", args: { cmd: "rm -rf /tmp/x" }, error: "permission denied" }] } },
};

function api(task: unknown) {
  return {
    "GET /proxy:/topics": TOPICS,
    "GET /proxy:/tasks": (request: ApiRequest) => ({ body: { items: request.uri?.includes("topic_id=topic-1") ? [task] : [] } }),
    "GET /proxy:/topic/topic-1/metadata": NO_WORKSPACE,
  };
}

/** An Android phone with button navigation: a 24pt status bar, a 48pt bar. */
const BUTTONS = { top: 24, right: 0, bottom: 48, left: 0 };

/** The column's foot (0 tall, so never shown, when nothing is kept there). */
const foot = (app: App) => [16, 48].find((pt) => app.count(`id:frame-foot-${pt}`) > 0) ?? 0;

const sheet = (bottom: number, left = 0, right = 0) => `id:workbench-sheet.bottom-${bottom}.sides-${left}-${right}`;

async function openChat(options: { android: boolean; safeArea: SafeArea; width?: number; height?: number; task?: unknown }) {
  const { app } = await openConsole({
    ...(options.android ? { platform: "android" as const } : {}),
    safeArea: options.safeArea,
    width: options.width ?? 390,
    height: options.height ?? 844,
    location: CHAT,
    api: api(options.task ?? DONE),
  });
  await app.waitFor("id:chat-status-card");
  return app;
}

/** Opens Progress in the workbench; it shows inside the sheet with the given padding. */
async function openProgress(app: App, padding: string) {
  await app.press("id:chat-status-activity");
  await app.waitFor("id:workbench >> id:chat-detail-activity");
  expect(app.count(padding)).toBe(1);
  expect(app.shows(`id:workbench >> ${padding} >> id:chat-detail-panel`)).toBe(true);
}

test("on an Android phone failed progress shows in the same sheet, above the bar", async () => {
  const app = await openChat({ android: true, safeArea: BUTTONS, task: FAILED });
  await openProgress(app, sheet(48));
  expect(app.shows("id:chat-detail-panel >> text:rm -rf /tmp/x")).toBe(true);
  await app.waitUntil(() => foot(app) === 0);
});
