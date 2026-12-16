// The TODO page: the list, the editor, save, duplicate, delete, run now and its dialog, the topic
// entry, stopping runs, saving against a list that moved, triggers and uses, each row's buttons
// and the run history.
import { expect, test } from "nsh/test";
import { type ApiRequest, openConsole } from "./harness";

const LOCATION = "/e/default/todo";
// The form of a job ID the Console and the agent make (internal/cron/jobid.go).
const JOB_ID = /^job-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

function tasksBody(extra: Record<string, unknown> = {}) {
  return {
    tasks: [
      { id: "task-1", title: "Review", content: "Original content", cron: "15 9 * * 1,3", tz: "UTC+9" },
      { id: "task-2", title: "Report", content: "Write it", at: "2030-01-02 12:30", tz: "UTC" },
    ],
    system_tasks: [{ id: "__heartbeat__", cron: "*/30 * * * *" }],
    chat_options: [],
    llm_profiles: [],
    heartbeat_enabled: true,
    runs: [],
    ...extra,
  };
}

function api(overrides: Record<string, unknown> = {}) {
  return {
    "GET /proxy:/todo/tasks": { body: tasksBody() },
    "GET /proxy:/todo/runs": { body: { runs: [] } },
    "GET /proxy:/heartbeat/workflows": {
      body: { items: [{ id: "hb-1", title: "Inbox", instructions: "Check the inbox.", enabled: true }] },
    },
    "PUT /proxy:/todo/tasks": (request: ApiRequest) => ({ body: { ...tasksBody(), tasks: request.json?.tasks } }),
    ...overrides,
  } as Record<string, any>;
}


type Shown = { count(selector: string): number; waitUntil(check: () => boolean): Promise<unknown> };

/**
 * Waits until the page has nothing on its way to the agent: its changes are saved, or its form is
 * not valid and so is not sent (the page's unseen `todo-save-<state>` mark, todo-state's saveState).
 */
async function still(app: Shown) {
  await app.waitUntil(() => app.count("id:todo-save-saved") + app.count("id:todo-save-invalid") > 0);
}

/**
 * A job has no Save: its form is saved once it has been still for a moment. Waits for at least
 * `count` saves and for nothing to be left to save, and gives what the last save sent.
 */
async function saved(app: Shown, calls: ApiRequest[], count = 1) {
  await app.waitUntil(() => proxied(calls, "PUT", "/todo/tasks").length >= count && app.count("id:todo-save-saved") > 0);
  return proxied(calls, "PUT", "/todo/tasks").at(-1)!.json;
}

function proxied(calls: ApiRequest[], method: string, uri: string) {
  return calls.filter((call) => call.method === method && (call.uri || "").split("?")[0] === uri);
}

/** What the page asked the agent to change (not reads, not the console's own routes). */
function agentWrites(calls: ApiRequest[]) {
  return calls.filter((call) => call.uri !== undefined && call.method !== "GET");
}

async function openTodo(overrides: Record<string, unknown> = {}, options: Record<string, unknown> = {}) {
  const opened = await openConsole({ location: LOCATION, api: api(overrides), ...options });
  return opened;
}

test("the list shows Heartbeat and the items with their schedules, and no item is open", async () => {
  const { app } = await openTodo();
  await app.waitFor("id:todo-item-task-1");
  expect(app.texts()).toContain("Heartbeat");
  expect(app.texts()).toContain("Every 30 minutes");
  expect(app.texts()).toContain("Every Monday and Wednesday at 9:15 AM");
  expect(app.texts()).toContain("On Jan 2 at 12:30 PM");
  // The list is the page: an item opens in its place, so none is open and there is no way back.
  expect(app.shows("id:todo-task-editor")).toBe(false);
  expect(app.shows("id:todo-back")).toBe(false);
});

test("an item opens in the list's place, and the back arrow returns to the list", async () => {
  const { app } = await openTodo();
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");
  expect(app.shows("id:todo-index")).toBe(false);
  await app.press("id:todo-back");
  await app.waitFor("id:todo-item-task-2");
  expect(app.shows("id:todo-task-editor")).toBe(false);
});

test("an edit is saved by itself once the form is still: no Save, every item sent with the edit, and nothing said", async () => {
  const { app, calls } = await openTodo();
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");
  // A job has no Save button; opening it sends nothing.
  expect(app.count("id:todo-save")).toBe(0);
  await still(app);
  expect(proxied(calls, "PUT", "/todo/tasks").length).toBe(0);
  await app.clear("id:todo-title");
  await app.type("id:todo-title", "Weekly review");
  const sent = await saved(app, calls);
  expect(sent.tasks).toEqual([
    { id: "task-1", title: "Weekly review", content: "Original content", cron: "15 9 * * 1,3", tz: "UTC+9" },
    { id: "task-2", title: "Report", content: "Write it", at: "2030-01-02 12:30", tz: "UTC" },
  ]);
  // The save is the page's own: no "Saved" each time, and the form stayed open to typing.
  expect(app.texts()).not.toContain("Saved");
  expect(app.value("id:todo-title")).toBe("Weekly review");
  // Saved, the form sends nothing more.
  const count = proxied(calls, "PUT", "/todo/tasks").length;
  await still(app);
  expect(proxied(calls, "PUT", "/todo/tasks").length).toBe(count);
  // Back on the list, the item has its new name.
  await app.press("id:todo-back");
  await app.waitFor("id:todo-item-task-1 >> text:Weekly review");
});

test("a job's bar holds back, its switch and its toolbar, and no title; a phone floats the toolbar at the page's foot", async () => {
  const { app } = await openTodo();
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");
  for (const id of ["todo-back", "todo-enabled", "todo-toolbar"]) expect(app.shows(`id:todo-bar-row >> id:${id}`)).toBe(true);
  expect(app.shows("id:todo-bar-row >> id:todo-run")).toBe(true);
  // The job is named by its title field alone, and the form has neither the switch nor the toolbar.
  expect(app.count("id:todo-bar-row >> text:Review")).toBe(0);
  expect(app.count("id:todo-task-editor >> id:todo-enabled")).toBe(0);
  expect(app.count("id:todo-task-editor >> id:todo-toolbar")).toBe(0);
  expect(app.count("id:todo-save")).toBe(0);
  // The fields say what they are; no note under the directory.
  expect(app.shows("id:todo-llm-profile")).toBe(true);
  expect(app.shows("id:todo-workspace-dir")).toBe(true);
  expect(app.count("text:Absolute directory this job runs in. Leave empty to use the default workspace.")).toBe(0);

  // A phone: the same bar without the toolbar, which floats at the page's foot as the bottom navigation does.
  const phone = await openTodo({}, { width: 390, height: 844 });
  await phone.app.press("id:todo-item-task-1");
  await phone.app.waitFor("id:todo-task-editor");
  for (const id of ["todo-back", "todo-enabled"]) expect(phone.app.shows(`id:todo-bar-row >> id:${id}`)).toBe(true);
  expect(phone.app.count("id:todo-bar-row >> id:todo-toolbar")).toBe(0);
  expect(phone.app.count("id:todo-bar-row >> text:Review")).toBe(0);
  expect(phone.app.count("id:todo-task-editor >> id:todo-toolbar")).toBe(0);
  expect(phone.app.shows("id:todo-foot-bar >> role:toolbar")).toBe(true);
  expect(phone.app.shows("id:todo-foot-bar >> id:todo-run")).toBe(true);
  expect(phone.app.count("id:todo-save")).toBe(0);
  expect(phone.app.count("text:Absolute directory this job runs in. Leave empty to use the default workspace.")).toBe(0);
  // Heartbeat has no title field: the bar names it.
  await phone.app.press("id:todo-back");
  await phone.app.press("id:todo-heartbeat-item");
  await phone.app.waitFor("id:todo-bar-row >> text:Heartbeat");
});

test("the editor shows when the item last ran and how it ended; saves never send it back", async () => {
  const { app, calls } = await openTodo({
    "GET /proxy:/todo/tasks": {
      body: tasksBody({
        tasks: [
          { id: "task-1", title: "Review", content: "Original content", cron: "15 9 * * 1,3", tz: "UTC+9", last_run_at: "2030-01-01T09:15:00Z", last_run_status: "failed" },
          { id: "task-2", title: "Report", content: "Write it", at: "2030-01-02 12:30", tz: "UTC" },
          { id: "task-3", title: "Digest", content: "Sum it up", cron: "0 8 * * *", tz: "UTC", last_run_at: "2030-01-01T08:00:00Z", last_run_status: "done" },
        ],
      }),
    },
  });
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-last-run");
  await app.waitFor("text:/^Last run .+ · Failed$/");
  await app.press("id:todo-back");
  await app.press("id:todo-item-task-3");
  await app.waitFor("text:/^Last run .+ · Done$/");
  await app.press("id:todo-back");
  await app.press("id:todo-item-task-2");
  await app.waitFor("text:Not run yet");
  expect(app.shows("text:/· Failed$/")).toBe(false);

  await app.clear("id:todo-title");
  await app.type("id:todo-title", "Report v2");
  await saved(app, calls);
  const sent = proxied(calls, "PUT", "/todo/tasks").at(-1)!.json.tasks;
  expect(sent.some((task: any) => "last_run_at" in task || "last_run_status" in task)).toBe(false);
});

test("a failed save shows the error and keeps the edit, which the next change saves", async () => {
  let fail = true;
  const { app, calls } = await openTodo({
    "PUT /proxy:/todo/tasks": (request: ApiRequest) =>
      fail ? { status: 500, body: { error: "disk full" } } : { body: { ...tasksBody(), tasks: request.json?.tasks } },
  });
  await app.press("id:todo-item-task-2");
  await app.type("id:todo-title", " now");
  await app.waitFor("disk full");
  expect(app.value("id:todo-title")).toBe("Report now");
  // The edit is kept: the next change saves it with the rest.
  fail = false;
  const failed = proxied(calls, "PUT", "/todo/tasks").length;
  await app.type("id:todo-title", "!");
  const sent = await saved(app, calls, failed + 1);
  expect(sent.tasks[1].title).toBe("Report now!");
});

test("a failed load says so and the list offers to add the first item", async () => {
  const { app } = await openTodo({ "GET /proxy:/todo/tasks": { status: 500, body: { error: "agent offline" } } });
  await app.waitFor("agent offline");
  await app.waitFor("No jobs yet");
});

test("an empty list adds a new item that is saved once it has content", async () => {
  const { app, calls } = await openTodo({ "GET /proxy:/todo/tasks": { body: tasksBody({ tasks: [] }) } });
  await app.waitFor("No jobs yet");
  await app.press("id:todo-empty-add");
  await app.waitFor("id:todo-task-editor");
  expect(app.value("id:todo-title")).toBe("Untitled job");
  // Content is required, but its absence is not shouted at; without it nothing is sent.
  await still(app);
  expect(proxied(calls, "PUT", "/todo/tasks").length).toBe(0);
  expect(app.texts()).not.toContain("The job needs to say what to do.");
  await app.type("id:todo-content-source", "Water the plants");
  await saved(app, calls);
  const body = proxied(calls, "PUT", "/todo/tasks").at(-1)!.json;
  expect(body.tasks.length).toBe(1);
  expect(body.tasks[0]).toMatchObject({ title: "Untitled job", content: "Water the plants" });
  // A new item's ID is a job ID, as the agent makes them: job-<uuid v4>.
  expect(body.tasks[0].id).toMatch(JOB_ID);
  expect(body.tasks[0].at).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
  // A new item runs in the browser's UTC offset.
  expect(body.tasks[0].tz).toMatch(/^UTC([+-]\d{1,2})?$/);
});

test("Duplicate copies the item below it under a new id", async () => {
  const { app, calls } = await openTodo();
  await app.press("id:todo-item-task-1");
  await app.press("id:todo-task-actions");
  await app.press("text:Duplicate");
  await app.waitUntil(() => app.value("id:todo-title") === "Review (copy)");
  await saved(app, calls);
  const tasks = proxied(calls, "PUT", "/todo/tasks").at(-1)!.json.tasks;
  expect(tasks.length).toBe(3);
  expect([tasks[0].id, tasks[2].id]).toEqual(["task-1", "task-2"]);
  // The copy is a new job with an ID of its own; the items it sits between keep theirs.
  expect(tasks[1].id).toMatch(JOB_ID);
  await app.press("id:todo-back");
  await app.waitFor(`id:todo-item-${tasks[1].id}`);
  expect(tasks[1]).toMatchObject({ title: "Review (copy)", content: "Original content", cron: "15 9 * * 1,3" });
});

test("Delete asks first, then saves the list without the item", async () => {
  const { app, calls } = await openTodo();
  await app.press("id:todo-item-task-2");
  await app.press("id:todo-task-actions");
  await app.press("text:Delete");
  await app.waitFor('Delete job "Report"? This takes effect immediately.');
  await app.press("id:dialog-action-cancel");
  await app.waitFor("id:todo-delete-dialog", { state: "gone" });
  expect(proxied(calls, "PUT", "/todo/tasks").length).toBe(0);
  await app.press("id:todo-task-actions");
  await app.press("text:Delete");
  await app.press("id:dialog-action-delete");
  await app.waitFor("Deleted");
  await app.waitFor("id:todo-item-task-2", { state: "gone" });
  expect(proxied(calls, "PUT", "/todo/tasks").at(-1)!.json.tasks.map((task: { id: string }) => task.id)).toEqual(["task-1"]);
  // The deleted item's page closes: the list is back, without it.
  expect(app.shows("id:todo-item-task-1")).toBe(true);
  expect(app.shows("id:todo-task-editor")).toBe(false);
});

test("a failed delete keeps the item", async () => {
  const { app } = await openTodo({ "PUT /proxy:/todo/tasks": { status: 500, body: { error: "locked" } } });
  await app.press("id:todo-item-task-2");
  await app.press("id:todo-task-actions");
  await app.press("text:Delete");
  await app.press("id:dialog-action-delete");
  await app.waitFor("locked");
  // Its page stays open with the item, and the list still has it.
  expect(app.value("id:todo-title")).toBe("Report");
  await app.press("id:todo-back");
  expect(app.shows("id:todo-item-task-2")).toBe(true);
});

function lastLocation(app: { host: { calls(): { name: string; data: unknown }[] } }) {
  const history = app.host.calls().filter((call) => call.name === "morph.history");
  return String((history.at(-1)?.data as { url?: string })?.url || "");
}

test("Run manually runs a saved item once and confirms it; the topic opens once it is there", async () => {
  let created = false;
  const { app, calls } = await openTodo({
    "POST /proxy:/todo/tasks/task-1/run": { body: { ok: true } },
    "GET /proxy:/topics/_cron_task-1": () =>
      created ? { body: { id: "_cron_task-1", title: "Review" } } : { status: 404, body: { error: "not found" } },
  });
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-toolbar");
  // No topic yet: the way to it is there but takes no press.
  await expect(app.press("id:todo-open-topic")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  await app.press("id:todo-run");
  await app.waitFor("id:todo-run-dialog");
  await app.waitFor('"Review" will start soon; it may wait for a free slot first. Preparing its topic…');
  // While it looks, Open topic waits.
  await expect(app.press("id:dialog-action-open")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  expect(proxied(calls, "POST", "/todo/tasks/task-1/run").length).toBe(1);
  created = true;
  await app.waitFor('"Review" will start soon; it may wait for a free slot first. Its topic shows the run.', { timeout: 4000 });
  await app.press("id:dialog-action-open");
  await app.waitFor("id:todo-run-dialog", { state: "gone" });
  await app.waitUntil(() => lastLocation(app).endsWith("/chat/_cron_task-1"));
  expect(proxied(calls, "POST", "/todo/tasks/task-1/run").length).toBe(1);
  // Looking the topic up only ever reads.
  expect(calls.filter((call) => (call.uri || "").startsWith("/topics/")).every((call) => call.method === "GET")).toBe(true);
});

test("an unsaved edit is saved before the run, and a failed run says so with no dialog", async () => {
  const { app, calls } = await openTodo({
    "POST /proxy:/todo/tasks/task-1/run": { status: 500, body: { error: "queue is full" } },
  });
  await app.press("id:todo-item-task-1");
  await app.type("id:todo-title", "!");
  await app.press("id:todo-run");
  await app.waitFor("queue is full");
  expect(app.shows("id:todo-run-dialog")).toBe(false);
  const order = agentWrites(calls)
    .map((call) => `${call.method} ${(call.uri || "").split("?")[0]}`);
  expect(order).toEqual(["PUT /todo/tasks", "POST /todo/tasks/task-1/run"]);
  expect(proxied(calls, "PUT", "/todo/tasks").at(-1)!.json.tasks[0].title).toBe("Review!");
});

test("an invalid item is not run: the validation error shows and nothing is sent", async () => {
  const { app, calls } = await openTodo({ "GET /proxy:/todo/tasks": { body: tasksBody({ tasks: [] }) } });
  await app.press("id:todo-empty-add");
  await app.waitFor("id:todo-task-editor");
  // A new item has no content yet.
  await app.press("id:todo-run");
  await app.waitFor("The job needs to say what to do.");
  expect(agentWrites(calls).length).toBe(0);
});

test("an item whose topic exists opens it from its toolbar; the menu keeps the other actions", async () => {
  const { app, calls } = await openTodo({
    "GET /proxy:/topics/_cron_task-1": { body: { id: "_cron_task-1", title: "Review" } },
  });
  await app.press("id:todo-item-task-1");
  await app.waitUntil(() => calls.some((call) => call.uri === "/topics/_cron_task-1"));
  // Start and the topic are the toolbar's own; the menu no longer repeats them.
  await app.press("id:todo-task-actions");
  await app.waitFor("text:Duplicate");
  expect(app.shows("text:Run manually")).toBe(false);
  expect(app.shows("text:Open topic")).toBe(false);
  await app.press("text:Duplicate");
  await app.waitUntil(() => app.value("id:todo-title") === "Review (copy)");
  await app.press("id:todo-back");
  await app.press("id:todo-item-task-1");
  await app.waitUntil(() => app.enabled("id:todo-open-topic"));
  await app.press("id:todo-open-topic");
  await app.waitUntil(() => lastLocation(app).endsWith("/chat/_cron_task-1"));
  // The copy is saved by the page; nothing was run.
  expect(agentWrites(calls).every((call) => call.method === "PUT" && call.uri === "/todo/tasks")).toBe(true);
});

test("a topic that does not come offers a lookup-only retry; closing the dialog keeps the run", async () => {
  const { app, calls } = await openTodo({
    "POST /proxy:/todo/tasks/task-2/run": { body: { ok: true } },
    "GET /proxy:/topics/_cron_task-2": { status: 500, body: { error: "topics unavailable" } },
  });
  await app.press("id:todo-item-task-2");
  await app.press("id:todo-run");
  await app.waitFor('"Report" will start soon; it may wait for a free slot first. Could not look up its topic: topics unavailable', { timeout: 4000 });
  const lookups = () => calls.filter((call) => call.uri === "/topics/_cron_task-2").length;
  const before = lookups();
  await app.press("id:dialog-action-retry");
  await app.waitUntil(() => lookups() > before);
  await app.press("id:dialog-action-dismiss");
  await app.waitFor("id:todo-run-dialog", { state: "gone" });
  expect(proxied(calls, "POST", "/todo/tasks/task-2/run").length).toBe(1);
});

test("running and waiting items say so, and a running item cannot be run again", async () => {
  const { app } = await openTodo({
    "GET /proxy:/todo/tasks": {
      body: tasksBody({
        runs: [
          { id: "task-1", state: "running", started_at: "2026-11-04T03:00:00Z" },
          { id: "task-2", state: "queued" },
          { id: "__heartbeat__", state: "running" },
        ],
      }),
    },
  });
  await app.waitFor("id:todo-item-task-1");
  // A running item has the turning ring and no word for it; its state is in its name for screen
  // readers. A waiting one says so.
  expect(app.texts()).toContain("Every 30 minutes");
  expect(app.texts().some((text) => /Running/.test(text))).toBe(false);
  expect(app.shows("label:Review, Running")).toBe(true);
  expect(app.shows("label:Heartbeat, Running")).toBe(true);
  expect(app.texts()).toContain("Waiting · On Jan 2 at 12:30 PM");
  await app.press("id:todo-item-task-1");
  await app.press("id:todo-task-actions");
  await expect(app.press("id:todo-run")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
});

/** A runtime whose Job runs the test changes: `state.runs` and `state.finished` as /todo/runs lists them. */
function liveRuns(initial: any[]) {
  const state = { runs: initial, finished: [] as any[] };
  return {
    state,
    api: {
      "GET /proxy:/todo/tasks": () => ({ body: tasksBody({ runs: state.runs }) }),
      "GET /proxy:/todo/runs": () => ({ body: { runs: state.runs, finished: state.finished } }),
    } as Record<string, unknown>,
  };
}

const RUN_A = { id: "task-1", run_id: "run_a", state: "running", started_at: "2030-01-01T09:15:00Z" };

test("Stop stops the item's running run once, and says so only when the run has ended", async () => {
  const live = liveRuns([RUN_A]);
  const { app, calls } = await openTodo({
    ...live.api,
    "POST /proxy:/todo/tasks/task-1/stop": () => ({ status: 202, body: { status: "stopping", id: "task-1", run_id: "run_a" } }),
  });
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-stop");
  // Stop is an icon button: named, its label not drawn.
  expect(app.count("label:Stop")).toBe(1);
  expect(app.texts()).not.toContain("Stop");
  await app.press("id:todo-stop");
  await app.waitFor("label:Stopping…");
  // Pending: a second press sends nothing.
  await expect(app.press("id:todo-stop")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  const stops = proxied(calls, "POST", "/todo/tasks/task-1/stop");
  expect(stops.length).toBe(1);
  expect(stops[0].json).toEqual({ run_id: "run_a" });

  // Taken but still winding down: no word of success yet.
  live.state.runs = [{ ...RUN_A, stopping: true }];
  const polls = () => proxied(calls, "GET", "/todo/runs").length;
  const before = polls();
  await app.waitUntil(() => polls() > before, { timeout: 4000 });
  expect(app.shows("text:/^Stopped/")).toBe(false);
  expect(app.count("label:Stopping…")).toBe(1);

  live.state.runs = [];
  live.state.finished = [{ id: "task-1", run_id: "run_a", status: "canceled", stopping: true, finished_at: "2030-01-01T09:16:00Z" }];
  await app.waitFor('Stopped "Review". What it already did is not undone.', { timeout: 4000 });
  await app.waitFor("id:todo-stop", { state: "gone" });
  await app.waitFor("text:/^Last run .+ · Stopped$/");
  // The item itself was left alone: the stop is all the page sent.
  expect(agentWrites(calls).map((call) => `${call.method} ${call.uri}`)).toEqual(["POST /todo/tasks/task-1/stop"]);
});

test("a run that finishes before it stops says so, and the next run has a Stop of its own", async () => {
  const live = liveRuns([RUN_A]);
  const { app, calls } = await openTodo({
    ...live.api,
    "POST /proxy:/todo/tasks/task-1/stop": (request: ApiRequest) => ({
      status: 202,
      body: { status: "stopping", id: "task-1", run_id: request.json?.run_id },
    }),
  });
  await app.press("id:todo-item-task-1");
  await app.press("id:todo-stop");
  await app.waitFor("label:Stopping…");
  // The run completed anyway, and the item's schedule started its next run.
  live.state.runs = [{ ...RUN_A, run_id: "run_b", started_at: "2030-01-01T09:20:00Z" }];
  live.state.finished = [{ id: "task-1", run_id: "run_a", status: "done", stopping: true, finished_at: "2030-01-01T09:16:00Z" }];
  await app.waitFor('"Review" finished before it could stop.', { timeout: 4000 });
  expect(app.shows("text:/^Stopped/")).toBe(false);
  await app.waitFor("text:/^Last run .+ · Done$/");
  // The new run is not being stopped: its Stop is ready, and names it.
  await app.waitFor("label:Stop");
  await app.press("id:todo-stop");
  await app.waitFor("label:Stopping…");
  expect(proxied(calls, "POST", "/todo/tasks/task-1/stop").map((call) => call.json?.run_id)).toEqual(["run_a", "run_b"]);
});

test("a stop answered with the run's end needs no wait", async () => {
  const live = liveRuns([RUN_A]);
  const { app } = await openTodo({
    ...live.api,
    "POST /proxy:/todo/tasks/task-1/stop": () => {
      live.state.runs = [];
      return { body: { status: "failed", id: "task-1", run_id: "run_a" } };
    },
  });
  await app.press("id:todo-item-task-1");
  await app.press("id:todo-stop");
  await app.waitFor('"Review" failed before it could stop.');
  await app.waitFor("text:/^Last run .+ · Failed$/");
  await app.waitFor("id:todo-stop", { state: "gone" });
});

test("a failed stop says why and can be tried again; a run that is gone says so", async () => {
  const live = liveRuns([RUN_A]);
  let answers = 0;
  const { app, calls } = await openTodo({
    ...live.api,
    "POST /proxy:/todo/tasks/task-1/stop": () => {
      answers += 1;
      return answers === 1
        ? { status: 503, body: { error: "runtime busy" } }
        : { status: 404, body: { error: "this run is not running", status: "not_found" } };
    },
  });
  await app.press("id:todo-item-task-1");
  await app.press("id:todo-stop");
  await app.waitFor("Could not stop the run: runtime busy");
  // Still running: Stop is offered again, not stuck pending.
  await app.waitFor("label:Stop");
  expect(app.shows("label:Stopping…")).toBe(false);
  await app.press("id:todo-stop");
  await app.waitFor('"Review" is no longer running.');
  expect(proxied(calls, "POST", "/todo/tasks/task-1/stop").length).toBe(2);
  expect(app.shows("text:/^Stopped/")).toBe(false);
});

test("idle and waiting items and Heartbeat offer no Stop", async () => {
  const { app, calls } = await openTodo(
    liveRuns([
      { id: "task-2", run_id: "run_q", state: "queued" },
      { id: "__heartbeat__", run_id: "run_h", state: "running" },
    ]).api,
  );
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");
  expect(app.shows("id:todo-stop")).toBe(false);
  await app.press("id:todo-back");
  await app.press("id:todo-item-task-2");
  await app.waitFor("text:Report");
  expect(app.shows("id:todo-stop")).toBe(false);
  await app.press("id:todo-back");
  await app.press("id:todo-heartbeat-item");
  await app.waitFor("text:Inbox");
  expect(app.shows("id:todo-stop")).toBe(false);
  expect(agentWrites(calls).length).toBe(0);
});

test("a run someone else is stopping shows Stopping… and sends nothing", async () => {
  const { app, calls } = await openTodo(liveRuns([{ ...RUN_A, stopping: true }]).api);
  await app.press("id:todo-item-task-1");
  await app.waitFor("label:Stopping…");
  await expect(app.press("id:todo-stop")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  expect(agentWrites(calls).length).toBe(0);
});

test("on a phone the open item's editor offers Stop while it runs", async () => {
  const live = liveRuns([RUN_A]);
  const { app, calls } = await openTodo(
    {
      ...live.api,
      "POST /proxy:/todo/tasks/task-1/stop": () => ({ status: 202, body: { status: "stopping", id: "task-1", run_id: "run_a" } }),
    },
    { width: 390, height: 844 },
  );
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");
  await app.press("id:todo-stop");
  await app.waitFor("label:Stopping…");
  live.state.runs = [];
  live.state.finished = [{ id: "task-1", run_id: "run_a", status: "canceled", stopping: true, finished_at: "2030-01-01T09:16:00Z" }];
  await app.waitFor('Stopped "Review". What it already did is not undone.', { timeout: 4000 });
  expect(proxied(calls, "POST", "/todo/tasks/task-1/stop").length).toBe(1);
});

test("a save sends the revision the list was read at, and one the list has moved past is refused without losing the edit", async () => {
  let revision = 7;
  let stale = false;
  const { app, calls } = await openTodo({
    "GET /proxy:/todo/tasks": () => ({ body: tasksBody({ revision }) }),
    "PUT /proxy:/todo/tasks": (request: ApiRequest) => {
      if (stale || request.json?.revision !== revision) {
        return { status: 409, body: { error: "the job list changed since it was read; nothing was saved, reload it and try again (read at revision 7, now 8)" } };
      }
      revision += 1;
      return { body: { ...tasksBody({ revision }), tasks: request.json?.tasks } };
    },
  });
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");
  await app.clear("id:todo-title");
  await app.type("id:todo-title", "Weekly review");
  await saved(app, calls);
  // Each save sends the revision the one before it returned.
  const first = proxied(calls, "PUT", "/todo/tasks").length;
  await app.type("id:todo-title", "!");
  await saved(app, calls, first + 1);
  expect(proxied(calls, "PUT", "/todo/tasks").map((call) => call.json.revision)).toEqual(
    proxied(calls, "PUT", "/todo/tasks").map((_, index) => 7 + index),
  );
  // The agent adds a job meanwhile: the next save is refused and says why; the edit stays.
  stale = true;
  await app.type("id:todo-title", " again");
  await app.waitUntil(() => app.texts().some((text: string) => text.startsWith("The list of jobs changed since this page loaded it")));
  expect(app.value("id:todo-title")).toBe("Weekly review! again");
});

test("a TODO list that could not be imported shows the agent's report of each rejected record", async () => {
  const report = "cron.yaml was not imported into agent.db (nothing was imported; fix or remove the records named here and the import runs again): record 2: task id is missing";
  const { app } = await openTodo({ "GET /proxy:/todo/tasks": { status: 409, body: { error: report } } });
  await app.waitFor(report);
});

/* ---------- triggers and the jobs a job uses ---------- */

// A runtime that knows triggers lists them on every job (and the jobs a job uses, and its join rule).
function linkedTasks() {
  return [
    { id: "report", title: "Morning report", content: "Summarize", cron: "0 9 * * *", tz: "UTC", triggers: [{ id: "trg-schedule", kind: "schedule", cron: "0 9 * * *", tz: "UTC" }] },
    {
      id: "digest",
      title: "Team digest",
      content: "Rewrite it",
      triggers: [],
      uses: [{ job_id: "report" }],
    },
    { id: "notes", title: "Release notes", content: "Draft", triggers: [{ id: "hook", kind: "poke" }] },
  ];
}

function openLinked(overrides: Record<string, unknown> = {}, options: Record<string, unknown> = {}) {
  return openTodo({
    "GET /proxy:/todo/tasks": {
      body: tasksBody({ tasks: linkedTasks(), chat_options: [{ chat_id: "tg:-100", platform: "telegram", type: "group", name: "Family" }] }),
    },
    "PUT /proxy:/todo/tasks": (request: ApiRequest) => ({ body: { ...tasksBody(), tasks: request.json?.tasks } }),
    ...overrides,
  }, options);
}

test("the list says what starts a job with no schedule, and its page offers no schedule controls", async () => {
  const { app } = await openLinked();
  await app.waitFor("id:todo-item-digest");
  // The list says what starts each job: another job finishing, a poke, or a schedule and more.
  expect(app.shows("id:todo-item-digest >> text:Each time Morning report finishes")).toBe(true);
  expect(app.shows("id:todo-item-notes >> text:When its URL is poked")).toBe(true);
  await app.press("id:todo-item-digest");
  await app.waitFor("id:todo-task-editor");
  expect(app.shows("text:No schedule")).toBe(true);
  expect(app.shows("id:todo-preview")).toBe(false);
  expect(app.shows("id:todo-timezone")).toBe(false);
});

test("the page offers no poke or message trigger to add; one a job already has is shown, kept by a save and can be removed", async () => {
  const { app, calls } = await openLinked({
    "GET /proxy:/todo/tasks": {
      body: tasksBody({
        tasks: linkedTasks().map((task) =>
          task.id === "notes" ? { ...task, triggers: [...task.triggers, { id: "chat", kind: "message", channel: "telegram", chat_id: "tg:-100" }] } : task,
        ),
        chat_options: [{ chat_id: "tg:-100", platform: "telegram", type: "group", name: "Family" }],
      }),
    },
  });
  // A job with a schedule only: nothing about pokes or messages.
  await app.press("id:todo-item-report");
  await app.waitFor("id:todo-task-editor");
  for (const id of ["todo-triggers", "todo-trigger-poke", "todo-trigger-message-add"]) expect(app.count(`id:${id}`)).toBe(0);
  expect(app.texts()).not.toContain("When its URL is poked");
  expect(app.texts()).not.toContain("Message from");
  // A job that has such triggers (set through the agent or the API) lists them.
  await app.press("id:todo-back");
  await app.press("id:todo-item-notes");
  await app.waitFor("id:todo-triggers");
  expect(app.shows("id:todo-trigger-0 >> text:When its URL is poked")).toBe(true);
  expect(app.shows("id:todo-trigger-1 >> text:When a message arrives in Family")).toBe(true);
  for (const id of ["todo-trigger-poke", "todo-trigger-message-add"]) expect(app.count(`id:${id}`)).toBe(0);
  await app.press("id:todo-trigger-1-remove");
  await app.waitFor("text:When a message arrives in Family", { state: "gone" });
  await saved(app, calls);
  const sent = proxied(calls, "PUT", "/todo/tasks").at(-1)!.json.tasks;
  // The poke trigger is sent as it was; the others are untouched.
  expect(sent[2].triggers).toEqual([{ kind: "poke", id: "hook" }]);
  expect(sent[0]).toMatchObject({ id: "report", cron: "0 9 * * *", tz: "UTC" });
  expect(sent[0].triggers).toEqual([{ kind: "schedule", id: "trg-schedule", cron: "0 9 * * *", tz: "UTC" }]);
  expect(sent[1]).toEqual({ id: "digest", title: "Team digest", content: "Rewrite it", triggers: [], uses: [{ job_id: "report" }] });
});

test("a job's page lists what it uses and what uses it, and each name opens that job", async () => {
  const { app } = await openLinked();
  await app.press("id:todo-item-digest");
  await app.waitFor("id:todo-uses");
  expect(app.shows("id:todo-use-report >> text:Morning report")).toBe(true);
  // One behaviour, nothing to choose per job; the block's label says it, with no note under it.
  expect(app.count("id:todo-uses-note")).toBe(0);
  expect(app.count("id:todo-use-report-mode")).toBe(0);
  await app.press("label:Morning report");
  await app.waitUntil(() => app.value("id:todo-title") === "Morning report");
  expect(app.shows("id:todo-used-by-digest >> text:Team digest")).toBe(true);
  expect(app.count("id:todo-used-by-note")).toBe(0);
});

test("a use is added and removed; a job that depends on this one is not offered", async () => {
  const { app, calls } = await openLinked();
  await app.press("id:todo-item-digest");
  await app.waitFor("id:todo-uses");
  await app.press("id:todo-use-add");
  await app.press("text:Release notes");
  await app.waitFor("id:todo-use-notes");
  await saved(app, calls);
  expect(proxied(calls, "PUT", "/todo/tasks").at(-1)!.json.tasks[1].uses).toEqual([
    { job_id: "report" },
    { job_id: "notes" },
  ]);
  await app.press("id:todo-use-notes-remove");
  await app.waitFor("id:todo-use-notes", { state: "gone" });
  // Morning report is used by Team digest, so it cannot use Team digest in turn.
  await app.press("id:todo-back");
  await app.press("id:todo-item-report");
  await app.waitFor("id:todo-uses");
  // (Team digest is named once on the page, under "Used by"; the list of jobs to use adds no second.)
  const before = app.count("text:Team digest");
  await app.press("id:todo-use-add");
  await app.waitFor("text:Release notes");
  expect(app.count("text:Team digest")).toBe(before);
});

test("a runtime that knows no triggers gets the form as before, with nothing about triggers or uses", async () => {
  const { app, calls } = await openTodo();
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");
  expect(app.shows("id:todo-triggers")).toBe(false);
  expect(app.shows("id:todo-uses")).toBe(false);
  await app.press("id:todo-schedule-mode");
  expect(app.shows("text:No schedule")).toBe(false);
  expect(calls.length).toBeGreaterThan(0);
});

/* ---------- the list: each row's buttons ---------- */

// Seven jobs in every state the list groups by. "archive logs" and "summarize inbox" are written
// small: the name order takes no notice of letter case.
const LIST_JOBS = [
  { id: "j-uptime", title: "Site uptime check", content: "Fetch the status page.", cron: "0 10 * * *", tz: "UTC" },
  { id: "j-sync", title: "Sync contacts", content: "Sync the address book, then mail a report.", cron: "0 2 * * *", tz: "UTC", enabled: false },
  { id: "j-notes", title: "Release notes draft", content: "Draft release notes from merged pull requests.", cron: "0 16 * * *", tz: "UTC" },
  { id: "j-brief", title: "Morning briefing", content: "Read the calendar and unread mail.", cron: "0 8 * * *", tz: "UTC" },
  { id: "j-inbox", title: "summarize inbox", content: "Summarize new mail by sender.", cron: "30 9 * * *", tz: "UTC" },
  { id: "j-invoice", title: "Invoice reminder", content: "Say which invoices are not sent yet.", cron: "0 12 * * *", tz: "UTC", enabled: false },
  { id: "j-pr", title: "Check PR reviews", content: "List open pull requests.", cron: "0 11 * * *", tz: "UTC" },
  { id: "j-logs", title: "archive logs", content: "Move old logs away.", cron: "0 3 * * *", tz: "UTC" },
];
const LIST_RUNS = [
  { id: "j-pr", run_id: "run_pr", state: "running", started_at: "2030-01-02T11:00:00Z" },
  { id: "j-notes", run_id: "run_notes", state: "queued" },
];
const LIST_CAUSE = { kind: "schedule", trigger_id: "", from_job_id: "", origin_run_id: "", note: "" };
const listRun = (run_id: string, job_id: string, status: string, queued_at: string) => ({ run_id, job_id, status, queued_at, cause: LIST_CAUSE });
// Newest first, as the runtime answers. A job's last run is its newest that ended: a skipped one
// never started. An Off job and a running one stay in their groups whatever their last run was.
const LIST_HISTORY = [
  listRun("h8", "j-pr", "running", "2030-01-02T11:00:00Z"),
  listRun("h7", "j-uptime", "skipped", "2030-01-02T10:00:00Z"),
  listRun("h6", "j-inbox", "failed", "2030-01-02T09:30:00Z"),
  listRun("h5", "j-brief", "done", "2030-01-02T08:00:00Z"),
  listRun("h4", "j-invoice", "failed", "2030-01-01T12:00:00Z"),
  listRun("h3", "j-pr", "failed", "2030-01-01T11:00:00Z"),
  listRun("h2", "j-uptime", "done", "2030-01-01T10:00:00Z"),
  listRun("h1", "j-brief", "failed", "2030-01-01T08:00:00Z"),
];

function listApi(extra: Record<string, unknown> = {}, history = true) {
  return {
    "GET /proxy:/todo/tasks": { body: tasksBody({ tasks: LIST_JOBS, runs: LIST_RUNS }) },
    "GET /proxy:/todo/runs": { body: { runs: LIST_RUNS, finished: [] } },
    ...(history ? { "GET /proxy:/todo/runs/history": { body: { items: LIST_HISTORY, limit: 500 } } } : {}),
    ...extra,
  };
}

test("a row's Start runs its job from the list, and Stop stops one that runs or waits; neither opens the job", async () => {
  const { app, calls } = await openTodo(
    listApi({
      "POST /proxy:/todo/tasks/j-uptime/run": { body: { ok: true } },
      "POST /proxy:/todo/tasks/j-pr/stop": () => ({ status: 202, body: { status: "stopping", id: "j-pr", run_id: "run_pr" } }),
      "POST /proxy:/todo/tasks/j-notes/stop": () => ({ status: 202, body: { status: "stopping", id: "j-notes", run_id: "run_notes" } }),
    }),
  );
  await app.waitFor("id:todo-index-failed");
  // A job that runs or waits has Stop in Start's place; the others have Start.
  expect(app.shows("id:todo-row-stop-j-pr")).toBe(true);
  expect(app.shows("id:todo-row-stop-j-notes")).toBe(true);
  expect(app.shows("id:todo-row-start-j-pr")).toBe(false);
  expect(app.shows("id:todo-row-stop-j-uptime")).toBe(false);
  expect(app.shows("label:Start, Site uptime check")).toBe(true);

  await app.press("id:todo-row-start-j-uptime");
  await app.waitFor("id:todo-run-dialog");
  await app.waitFor('text:/^"Site uptime check" will start soon/');
  expect(proxied(calls, "POST", "/todo/tasks/j-uptime/run").length).toBe(1);
  await app.press("id:dialog-action-dismiss");
  await app.waitFor("id:todo-run-dialog", { state: "gone" });
  expect(app.shows("id:todo-task-editor")).toBe(false);
  expect(app.shows("id:todo-index")).toBe(true);

  await app.press("id:todo-row-stop-j-pr");
  await app.waitFor("label:Stopping…, Check PR reviews");
  await expect(app.press("id:todo-row-stop-j-pr")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  // A job that waits for its turn is stopped by its run's name too: the runtime never starts it.
  await app.press("id:todo-row-stop-j-notes");
  await app.waitFor("label:Stopping…, Release notes draft");
  expect(proxied(calls, "POST", "/todo/tasks/j-pr/stop").map((call) => call.json)).toEqual([{ run_id: "run_pr" }]);
  expect(proxied(calls, "POST", "/todo/tasks/j-notes/stop").map((call) => call.json)).toEqual([{ run_id: "run_notes" }]);
  expect(app.shows("id:todo-task-editor")).toBe(false);
  expect(agentWrites(calls).map((call) => `${call.method} ${call.uri}`)).toEqual([
    "POST /todo/tasks/j-uptime/run",
    "POST /todo/tasks/j-pr/stop",
    "POST /todo/tasks/j-notes/stop",
  ]);
});

test("a job stopped from its row leaves Running when its run has ended, and the list says how", async () => {
  const live = { runs: LIST_RUNS as any[], finished: [] as any[] };
  const { app } = await openTodo(
    listApi({
      "GET /proxy:/todo/runs": () => ({ body: { runs: live.runs, finished: live.finished } }),
      "POST /proxy:/todo/tasks/j-notes/stop": () => ({ status: 202, body: { status: "stopping", id: "j-notes", run_id: "run_notes" } }),
    }),
  );
  await app.waitFor("id:todo-index-running >> id:todo-item-j-notes");
  await app.press("id:todo-row-stop-j-notes");
  await app.waitFor("label:Stopping…, Release notes draft");
  live.runs = [LIST_RUNS[0]];
  live.finished = [{ id: "j-notes", run_id: "run_notes", status: "canceled", stopping: true, finished_at: "2030-01-02T11:01:00Z" }];
  await app.waitFor('Stopped "Release notes draft". What it already did is not undone.', { timeout: 4000 });
  await app.waitFor("id:todo-index-on >> id:todo-item-j-notes");
  expect(app.shows("id:todo-row-start-j-notes")).toBe(true);
});

test("a row's Open topic opens the job's topic once it has one, and takes no press until then; the rest of the row opens the job", async () => {
  const { app, calls } = await openTodo(
    listApi({ "GET /proxy:/topics/_cron_j-brief": { body: { id: "_cron_j-brief", title: "Morning briefing" } } }),
  );
  await app.waitFor("id:todo-index-failed");
  await app.waitUntil(() => app.enabled("id:todo-row-topic-j-brief"));
  // Every job on the list was asked for once, each with a read.
  await app.waitUntil(() => ["j-uptime", "j-notes", "j-inbox", "j-pr", "j-logs"].every((id) => calls.some((call) => call.uri === `/topics/_cron_${id}`)));
  expect(calls.filter((call) => (call.uri || "").startsWith("/topics/_cron_")).every((call) => call.method === "GET")).toBe(true);
  expect(calls.filter((call) => call.uri === "/topics/_cron_j-uptime").length).toBe(1);
  // No topic yet: the button is off, and a press on it does not fall through to the row.
  await expect(app.press("id:todo-row-topic-j-uptime")).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  expect(app.shows("id:todo-task-editor")).toBe(false);
  await app.press("id:todo-item-j-uptime");
  await app.waitUntil(() => app.value("id:todo-title") === "Site uptime check");
  await app.press("id:todo-back");
  await app.waitFor("id:todo-row-topic-j-brief");
  await app.press("id:todo-row-topic-j-brief");
  await app.waitUntil(() => lastLocation(app).endsWith("/chat/_cron_j-brief"));
  expect(agentWrites(calls).length).toBe(0);
});

test("a job goes to Failed when its run ends in a failure: the history is read again as the live runs change", async () => {
  const live = { runs: [LIST_RUNS[0]] as any[], history: LIST_HISTORY as any[] };
  const { app, calls } = await openTodo(
    listApi({
      "GET /proxy:/todo/tasks": { body: tasksBody({ tasks: LIST_JOBS, runs: [LIST_RUNS[0]] }) },
      "GET /proxy:/todo/runs": () => ({ body: { runs: live.runs, finished: [] } }),
      "GET /proxy:/todo/runs/history": () => ({ body: { items: live.history, limit: 500 } }),
    }),
  );
  await app.waitFor("id:todo-index-running >> id:todo-item-j-pr");
  const reads = () => proxied(calls, "GET", "/todo/runs/history").filter((call) => (call.uri || "").includes("limit=500")).length;
  const before = reads();
  live.history = [listRun("h9", "j-pr", "failed", "2030-01-02T11:00:00Z"), ...LIST_HISTORY.slice(1)];
  live.runs = [];
  await app.waitFor("id:todo-index-failed >> id:todo-item-j-pr", { timeout: 8000 });
  expect(reads()).toBeGreaterThan(before);
  expect(app.shows("id:todo-index-running")).toBe(false);
  expect(app.shows("id:todo-row-start-j-pr")).toBe(true);
});

test("the list has no composer: on a desktop Add is in the head, beside the search", async () => {
  const { app, calls } = await openTodo();
  await app.waitFor("id:todo-item-task-1");
  expect(app.shows("id:todo-compose")).toBe(false);
  expect(app.count("id:chat-composer-input")).toBe(0);
  expect(app.shows("id:todo-search")).toBe(true);
  expect(app.shows("label:Search jobs")).toBe(true);
  expect(app.shows("id:todo-add-glyph.subtle")).toBe(true);
  expect(app.shows("id:todo-add >> text:Add")).toBe(false);
  await app.press("id:todo-add");
  await app.waitFor("id:todo-task-editor");
  expect(app.value("id:todo-title")).toBe("Untitled job");
  expect(proxied(calls, "POST", "/tasks").length).toBe(0);
});

/* ---------- run history ---------- */

const CAUSE = { trigger_id: "", from_job_id: "", origin_run_id: "r1", note: "" };
const HISTORY = [
  { run_id: "r3", job_id: "digest", status: "skipped", queued_at: "2030-01-02T09:01:00Z", finished_at: "2030-01-02T09:01:00Z", cause: { ...CAUSE, kind: "job", from_job_id: "report", note: "input job report failed" } },
  { run_id: "r2", job_id: "report", status: "failed", queued_at: "2030-01-02T09:00:00Z", started_at: "2030-01-02T09:00:01Z", finished_at: "2030-01-02T09:05:00Z", error: "the model timed out", cause: { ...CAUSE, kind: "schedule" } },
  { run_id: "r1", job_id: "report", status: "done", queued_at: "2030-01-01T17:42:00Z", started_at: "2030-01-01T17:42:00Z", finished_at: "2030-01-01T17:42:41Z", cause: { ...CAUSE, kind: "poke" } },
];

function runsApi(calls: string[] = []) {
  return {
    "GET /proxy:/todo/runs/history": (request: ApiRequest) => {
      calls.push(request.uri || "");
      const jobID = new URL(`http://x${request.uri}`).searchParams.get("job_id");
      return { body: { items: jobID ? HISTORY.filter((run) => run.job_id === jobID) : HISTORY, limit: 50 } };
    },
  };
}

test("a job's page lists its runs with why each started and how a failed one ended, in place of the last-run line", async () => {
  const asked: string[] = [];
  const { app } = await openLinked(runsApi(asked));
  await app.press("id:todo-item-report");
  await app.waitFor("id:todo-runs");
  expect(asked.some((uri) => uri.includes("job_id=report"))).toBe(true);
  expect(app.shows("id:todo-run-row-r2 >> text:By schedule")).toBe(true);
  expect(app.shows("id:todo-run-row-r2 >> text:Failed: the model timed out")).toBe(true);
  expect(app.shows("id:todo-run-row-r1 >> text:By a poke")).toBe(true);
  // A finished run's mark says so: only its duration is written.
  expect(app.shows("id:todo-run-row-r1 >> text:41 s")).toBe(true);
  expect(app.shows("id:todo-run-row-r1 >> text:Finished")).toBe(false);
  expect(app.shows("id:todo-run-row-r3")).toBe(false);
  expect(app.shows("id:todo-last-run")).toBe(false);
});

test("beside the list, Today names each run's job and cause, and a run opens its job", async () => {
  const { app } = await openLinked(runsApi());
  await app.waitFor("id:todo-today");
  expect(app.shows("id:todo-today >> text:Today")).toBe(true);
  expect(app.shows("id:todo-run-row-r3 >> text:Team digest")).toBe(true);
  expect(app.shows("id:todo-run-row-r3 >> text:By Morning report · Skipped: input job report failed")).toBe(true);
  await app.press("id:todo-run-row-r2");
  await app.waitUntil(() => app.value("id:todo-title") === "Morning report");
});

test("a runtime without the run history shows no Today and keeps the last-run line", async () => {
  const { app } = await openLinked();
  await app.waitFor("id:todo-item-report");
  expect(app.shows("id:todo-today")).toBe(false);
  await app.press("id:todo-item-report");
  await app.waitFor("id:todo-last-run");
  expect(app.shows("id:todo-runs")).toBe(false);
});

test("a job can pick an installed direct coding CLI and switch back to an LLM profile", async () => {
  const initialBody = tasksBody({
    llm_profiles: [{ name: "fast", inference_provider: "openai", model: "gpt-5.2" }],
    available_coders: { claude: true, codex: true, agy: false, grok: false },
  });
  const { app, calls } = await openTodo({
    "GET /proxy:/todo/tasks": { body: initialBody },
    "PUT /proxy:/todo/tasks": (request: ApiRequest) => ({
      body: { ...initialBody, tasks: request.json?.tasks },
    }),
  });
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");

  await app.press("id:todo-llm-profile");
  await app.waitFor("id:todo-llm-profile-tabs");
  expect(app.shows("text:Models")).toBe(true);
  expect(app.shows("text:Coding agents")).toBe(true);
  expect(app.shows("text:fast")).toBe(true);
  expect(app.shows("text:Claude Code")).toBe(false);

  await app.press("text:Coding agents");
  await app.waitFor("text:Claude Code");
  expect(app.shows("text:Codex")).toBe(true);
  expect(app.shows("text:Antigravity CLI")).toBe(false);
  expect(app.shows("text:Grok Build")).toBe(false);
  expect(app.shows("text:fast")).toBe(false);

  await app.press("text:Claude Code");
  const sentCoder = await saved(app, calls, 1);
  expect(sentCoder.tasks[0].coder).toBe("claude");
  expect(sentCoder.tasks[0].llm_profile).toBeUndefined();
  expect(app.shows("id:todo-profile-logo-coder:claude.circle")).toBe(true);

  // Back on the index, the job row shows the direct coder's circular logo mark.
  await app.press("id:todo-back");
  await app.waitFor("id:todo-item-task-1-coder.circle");

  // Re-opening the picker starts on the Coding agents tab; switching to Models picks an LLM profile.
  await app.press("id:todo-item-task-1");
  await app.waitFor("id:todo-task-editor");
  await app.press("id:todo-llm-profile");
  await app.waitFor("text:Codex");
  await app.press("text:Models");
  await app.waitFor("text:fast");
  await app.press("text:fast");
  const sentProfile = await saved(app, calls, 2);
  expect(sentProfile.tasks[0].coder).toBeUndefined();
  expect(sentProfile.tasks[0].llm_profile).toBe("fast");
});
