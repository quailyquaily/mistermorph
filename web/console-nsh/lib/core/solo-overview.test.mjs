import assert from "node:assert/strict";
import test from "node:test";
import {
  attentionGroup,
  groupSoloJobs,
  groupSoloThreads,
  isPinnedTopic,
  SOLO_JOB_GROUPS,
  SOLO_THREAD_GROUPS,
  soloCount,
  soloJobRows as jobRows,
  soloPinnedRows,
  soloShownGroup,
  soloThreadRows as threadRows,
  topicAttention,
  unlistedTopicIDs,
} from "./solo-overview.js";
import { todoRunList } from "./todo-runs.js";
import { createTopicActivityTracker, normalizeTopicActivity } from "./topic-activity.js";

const at = (minutes) => new Date(Date.UTC(2026, 10, 30, 9, minutes)).toISOString();
const thread = (id, minutes, more = {}) => ({ id, title: id, updated_at: at(minutes), started_from: "_solo", ...more });
const job = (id, jobID, minutes) => ({ id, title: id, updated_at: at(minutes), ...(jobID ? { job_id: jobID } : {}) });
const activity = (raw) => normalizeTopicActivity(raw);
const ids = (rows) => rows.map((row) => row.id);
/** A group's rows, or every group's. */
const soloThreadRows = (topics, now, group) => (group === "all" ? threadRows(topics, now) : groupSoloThreads(threadRows(topics, now))[group]);
const soloJobRows = (topics, now, runs, group) => (group === "all" ? jobRows(topics, now, runs) : groupSoloJobs(jobRows(topics, now, runs))[group]);

test("the groups and their order; an address leads to a group, and to the top where it names none", () => {
  assert.deepEqual(SOLO_THREAD_GROUPS, ["waiting", "working", "other"]);
  assert.deepEqual(SOLO_JOB_GROUPS, ["working", "other"]);
  const threads = (show) => soloShownGroup(show, SOLO_THREAD_GROUPS);
  // The first group, All and what does not exist are the page from its top.
  assert.deepEqual(["working", " working ", "waiting", "all", "", "nonsense", undefined, null].map(threads), ["working", "working", "", "", "", "", "", ""]);
  assert.deepEqual(["working", "all", "waiting"].map((show) => soloShownGroup(show, SOLO_JOB_GROUPS)), ["", "", ""]);
});

test("a count is said as far as it is known", () => {
  const whole = { complete: true, failed: false };
  assert.deepEqual([soloCount(0, whole), soloCount(3, whole)], ["0", "3"]);
  // Not all was read, or a look failed: no zero is made up.
  assert.deepEqual([soloCount(0, { complete: false, failed: false }), soloCount(3, { complete: false, failed: false })], ["", "3+"]);
  assert.deepEqual([soloCount(0, { complete: true, failed: true }), soloCount(3, { complete: true, failed: true })], ["", "3"]);
});

test("what a topic asks of the reader is read from the runtime's counts alone", () => {
  const cases = [
    ["nothing", { status: "" }, ""],
    ["an approval", { status: "pending", pending: 1, approvals: 1 }, "approval"],
    ["an approval beside work", { status: "pending", running: 2, queued: 0, pending: 1, approvals: 1 }, "approval"],
    ["pending without an approval", { status: "pending", running: 0, queued: 0, pending: 1, approvals: 0 }, "pending"],
    ["pending without an approval, beside work", { status: "pending", running: 1, queued: 0, pending: 1, approvals: 0 }, "running"],
    ["pending without an approval, beside a question", { status: "pending", running: 1, queued: 0, pending: 1, approvals: 0, waiting: 1 }, "answer"],
    ["a question", { status: "waiting", running: 1, queued: 0, pending: 0, approvals: 0, waiting: 1 }, "answer"],
    ["a question beside work", { status: "waiting", running: 3, queued: 1, pending: 0, approvals: 0, waiting: 1 }, "answer"],
    ["work", { status: "running", running: 1, queued: 0, pending: 0, approvals: 0 }, "running"],
    ["work and more queued", { status: "running", running: 2, queued: 1, pending: 0, approvals: 0 }, "running"],
    ["queued work alone", { status: "running", running: 2, queued: 2, pending: 0, approvals: 0 }, "queued"],
    // An earlier runtime: `pending` is an approval there, and queued tasks are among the running ones.
    ["pending, an earlier runtime", { status: "pending", pending: 1 }, "approval"],
    ["running, an earlier runtime", { status: "running", running: 1 }, "running"],
  ];
  for (const [name, raw, want] of cases) {
    assert.equal(topicAttention(activity([{ id: "t", ...raw }]).get("t")), want, name);
  }
  assert.equal(topicAttention(undefined), "");
});

test("every state is in one group: waiting before working, the rest in Other", () => {
  const states = ["approval", "answer", "done", "running", "queued", "pending", ""];
  const of = (group) => states.filter((state) => attentionGroup(state) === group);
  assert.deepEqual(SOLO_THREAD_GROUPS.map(of), [["approval", "answer", "done"], ["running"], ["queued", "pending", ""]]);
});

test("the groups hold every row once, in the order of the whole list", () => {
  const states = [
    [],
    [{ status: "waiting", running: 1, queued: 0, pending: 0, approvals: 0, waiting: 1 }],
    [{ status: "pending", running: 2, queued: 0, pending: 1, approvals: 1 }],
    [{ status: "running", running: 1, queued: 0, pending: 0, approvals: 0 }],
    [{ status: "running", running: 1, queued: 1, pending: 0, approvals: 0 }],
    [{ status: "pending", running: 0, queued: 0, pending: 1, approvals: 0 }],
  ];
  const topics = Array.from({ length: 30 }, (_, n) => thread(`t${n}`, Math.floor(n / 4)));
  const all = threadRows(topics, activity(topics.flatMap((topic, n) => states[n % 6].map((item) => ({ id: topic.id, ...item })))));
  const groups = groupSoloThreads(all);
  assert.deepEqual(SOLO_THREAD_GROUPS.map((id) => groups[id].length), [10, 5, 15]);
  assert.deepEqual(SOLO_THREAD_GROUPS.flatMap((id) => ids(groups[id])).sort(), ids(all).sort());
  for (const id of SOLO_THREAD_GROUPS) assert.deepEqual(groups[id], all.filter((row) => groups[id].includes(row)));
  const jobs = Array.from({ length: 9 }, (_, n) => job(`_cron_${n}`, `${n}`, n));
  const runs = todoRunList([{ id: "4", state: "running", run_id: "r4" }, { id: "5", state: "queued", run_id: "r5" }, { id: "x", state: "running", run_id: "rx" }]);
  const everyJob = jobRows(jobs, activity([]), runs);
  const apart = groupSoloJobs(everyJob);
  assert.deepEqual(SOLO_JOB_GROUPS.map((id) => apart[id].map((row) => row.jobID)), [["x", "4"], ["8", "7", "6", "5", "3", "2", "1", "0"]]);
  assert.equal(apart.working.length + apart.other.length, everyJob.length);
});

test("threads are Solo's only, each once, latest update first and then by ID", () => {
  const topics = [
    thread("b", 5),
    thread("a", 5),
    thread("new", 9),
    thread("old", 1),
    thread("a", 5),
    { id: "_solo", title: "Solo", updated_at: at(10) },
    { id: "plain", title: "Plain", updated_at: at(10) },
    { id: "_agentlink_x", updated_at: at(10) },
    { id: "_awareness", updated_at: at(10) },
    job("_cron_j", "", 10),
    // A job's topic stays a job's, whoever started it.
    thread("_cron_k", 10, { job_id: "k" }),
    thread("", 10),
  ];
  const all = soloThreadRows(topics, activity([{ id: "plain", status: "waiting", running: 1, waiting: 1 }]), "all");
  assert.deepEqual(ids(all), ["new", "a", "b", "old"]);
  assert.deepEqual(ids(soloThreadRows(topics, activity([]), "waiting")), []);
  // The order does not depend on the order they came in.
  assert.deepEqual(ids(soloThreadRows([...topics].reverse(), activity([]), "all")), ["new", "a", "b", "old"]);
});

test("a thread is in its group by what it does now, and always in the whole", () => {
  const topics = ["ask", "approve", "run", "queue", "idle", "failed"].map((id, index) => thread(id, 30 - index));
  const now = activity([
    { id: "ask", status: "waiting", running: 1, queued: 0, pending: 0, approvals: 0, waiting: 1 },
    { id: "approve", status: "pending", running: 1, queued: 0, pending: 1, approvals: 1 },
    { id: "run", status: "running", running: 1, queued: 0, pending: 0, approvals: 0 },
    { id: "queue", status: "running", running: 1, queued: 1, pending: 0, approvals: 0 },
    { id: "failed", status: "", running: 0, queued: 0, pending: 0, approvals: 0 },
  ]);
  assert.deepEqual(ids(soloThreadRows(topics, now, "waiting")), ["ask", "approve"]);
  assert.deepEqual(ids(soloThreadRows(topics, now, "working")), ["run"]);
  assert.deepEqual(ids(soloThreadRows(topics, now, "other")), ["queue", "idle", "failed"]);
  assert.deepEqual(ids(soloThreadRows(topics, now, "all")), ["ask", "approve", "run", "queue", "idle", "failed"]);
});

test("a new completion waits until its topic is viewed; a run under way comes before it, and a waiting topic stays", () => {
  const tracker = createTopicActivityTracker();
  tracker.setEndpoint("e");
  const topics = [thread("t", 5), thread("w", 4)];
  const look = (raw, viewed = "") => {
    tracker.apply(tracker.beginRequest(), raw, viewed);
    return tracker.snapshot();
  };
  const waiting = (map) => ids(soloThreadRows(topics, map, "waiting"));
  const working = (map) => ids(soloThreadRows(topics, map, "working"));
  const doneAt = (task, minutes) => ({ latest_done_task_id: task, latest_done_at: at(minutes) });
  const asks = { id: "w", status: "waiting", running: 1, queued: 0, pending: 0, approvals: 0, waiting: 1 };
  // The first look is the baseline: what had ended before is not new.
  assert.deepEqual(waiting(look([{ id: "t", status: "", ...doneAt("1", 1) }])), []);
  // The next one is.
  assert.deepEqual(waiting(look([{ id: "t", status: "", ...doneAt("2", 2) }, { ...asks, ...doneAt("8", 1) }])), ["t", "w"]);
  // It runs again: working, with no completion shown over it.
  const running = look([{ id: "t", status: "running", running: 1, queued: 0, pending: 0, approvals: 0, ...doneAt("2", 2) }, asks]);
  assert.deepEqual([waiting(running), working(running)], [["w"], ["t"]]);
  // Queued alone is neither.
  const queued = look([{ id: "t", status: "running", running: 1, queued: 1, pending: 0, approvals: 0, ...doneAt("2", 2) }, asks]);
  assert.deepEqual([waiting(queued), working(queued)], [["w"], []]);
  // Failed: no new completion, the earlier one is still not viewed.
  assert.deepEqual(waiting(look([{ id: "t", status: "", ...doneAt("2", 2) }, asks])), ["t", "w"]);
  // Viewing the topic acknowledges it; viewing the one that asks does not answer its question.
  tracker.acknowledge("t");
  tracker.acknowledge("w");
  assert.deepEqual(waiting(tracker.snapshot()), ["w"]);
  // An older completion that a deletion exposes is not new, nor is the same one again.
  assert.deepEqual(waiting(look([{ id: "t", status: "", ...doneAt("1", 1) }, asks])), ["w"]);
  assert.deepEqual(waiting(look([{ id: "t", status: "", ...doneAt("0", 0) }, asks])), ["w"]);
  // The next success is.
  assert.deepEqual(waiting(look([{ id: "t", status: "", ...doneAt("3", 6) }])), ["t"]);
});

test("a job at work is one with a run running now, by its runs or by its topic's count", () => {
  const topics = [job("_cron_a", "a", 1), job("custom-topic", "b", 2), job("_cron_c", "", 3), job("_cron_d", "d", 4), thread("t", 9)];
  const runs = todoRunList([
    { id: "a", state: "running", run_id: "run_1", started_at: at(5) },
    { id: "b", state: "running", run_id: "run_2", manual: true, stopping: true, started_at: at(6) },
    { id: "d", state: "queued", run_id: "run_3" },
  ]);
  const now = activity([
    { id: "_cron_c", status: "running", running: 1, queued: 0, cron_running: 1 },
    { id: "custom-topic", status: "waiting", running: 1, queued: 0, pending: 0, approvals: 0, waiting: 1, cron_running: 1 },
  ]);
  const rows = soloJobRows(topics, now, runs, "working");
  assert.deepEqual(
    rows.map((row) => [row.jobID, row.topicID, row.running, row.stopping, row.waiting, row.runIDs]),
    [
      ["c", "_cron_c", 1, false, "", []],
      ["b", "custom-topic", 1, true, "answer", ["run_2"]],
      ["a", "_cron_a", 1, false, "", ["run_1"]],
    ],
  );
  // All has the others too, queued told from finished.
  const all = soloJobRows(topics, now, runs, "all");
  assert.deepEqual(all.map((row) => [row.jobID, row.state]), [["d", "queued"], ["c", "running"], ["b", "running"], ["a", "running"]]);
  // Nothing runs any more: the compact list is empty, the topics stay.
  assert.deepEqual(soloJobRows(topics, activity([]), [], "working"), []);
  assert.deepEqual(soloJobRows(topics, activity([]), [], "all").map((row) => row.state), ["", "", "", ""]);
});

test("executions of one job are one row that counts them; a run listed twice is one", () => {
  const topics = [job("_cron_a", "a", 1)];
  const runs = todoRunList([
    { id: "a", state: "running", run_id: "run_1", stopping: true },
    { id: "a", state: "running", run_id: "run_2" },
    { id: "a", state: "running", run_id: "run_2" },
    { id: "a", state: "queued", run_id: "run_3" },
    { id: "a", state: "unknown", run_id: "run_4" },
    { state: "running", run_id: "run_5" },
  ]);
  const [row, ...rest] = soloJobRows(topics, activity([{ id: "_cron_a", status: "running", running: 2, cron_running: 2 }]), runs, "working");
  assert.equal(rest.length, 0);
  assert.deepEqual([row.running, row.queued, row.runIDs, row.stopping], [2, 1, ["run_1", "run_2"], false]);
});

test("a live run without its topic is a row with nowhere to go, until the topic is there", () => {
  const runs = todoRunList([{ id: "gone", state: "running", run_id: "run_1" }, { id: "later", state: "queued", run_id: "run_2" }]);
  for (const filter of ["working", "all"]) {
    const rows = soloJobRows([], activity([]), runs, filter);
    assert.deepEqual(rows.map((row) => [row.jobID, row.topicID, row.topic]), [["gone", "", null]], filter);
  }
  const rows = soloJobRows([job("_cron_gone", "gone", 1)], activity([]), runs, "working");
  assert.deepEqual(rows.map((row) => row.topicID), ["_cron_gone"]);
  // Known by the topic's activity alone, with the topic not read yet.
  const counted = soloJobRows([], activity([{ id: "_cron_x", status: "running", running: 1, cron_running: 1 }]), [], "working");
  assert.deepEqual(counted.map((row) => [row.jobID, row.topicID, row.running]), [["x", "", 1]]);
});

test("the awareness conversation is no job, and a topic is never joined by its title or a run", () => {
  const topics = [
    { id: "_awareness", title: "a", updated_at: at(9), job_id: "a" },
    { id: "plain", title: "a", updated_at: at(8) },
    thread("run_1", 7),
  ];
  const now = activity([{ id: "_awareness", status: "running", running: 1, cron_running: 1 }]);
  assert.deepEqual(soloJobRows(topics, now, [], "working"), []);
  assert.deepEqual(soloJobRows(topics, now, [], "all"), []);
  const rows = soloJobRows(topics, now, todoRunList([{ id: "a", state: "running", run_id: "run_1" }]), "working");
  assert.deepEqual(rows.map((row) => [row.jobID, row.topicID]), [["a", ""]]);
});

test("a job topic that waits or has a new result says so with nothing running", () => {
  const topics = [job("_cron_a", "a", 2), job("_cron_b", "b", 1)];
  const now = new Map([
    ["_cron_a", { status: "pending", running: 0, queued: 0, pending: 1, approvals: 1, waiting: 0, cronRunning: 0 }],
    ["_cron_b", { status: "done", running: 0, pending: 0, waiting: 0, cronRunning: 0 }],
  ]);
  assert.deepEqual(soloJobRows(topics, now, [], "working"), []);
  assert.deepEqual(soloJobRows(topics, now, [], "all").map((row) => [row.jobID, row.state, row.waiting, row.unread]), [["a", "", "approval", false], ["b", "", "", true]]);
});

test("the topics to ask for are the live or new ones that are not known, the system's own left out", () => {
  const now = activity([
    { id: "known", status: "running", running: 1 },
    { id: "far", status: "waiting", running: 1, waiting: 1 },
    { id: "idle", status: "" },
    { id: "_cron_a", status: "running", running: 1, cron_running: 1 },
    { id: "_solo", status: "running", running: 1 },
    { id: "_awareness", status: "running", running: 1, cron_running: 1 },
    { id: "_agentlink_x", status: "pending", pending: 1 },
    { id: "default", status: "running", running: 1 },
  ]);
  now.set("new", { status: "done", running: 0, pending: 0, waiting: 0, cronRunning: 0 });
  assert.deepEqual(unlistedTopicIDs(now, (id) => id === "known"), ["far", "_cron_a", "new"]);
});

test("the pinned topics: the threads and the ordinary ones with the tag, each once, latest update first; nothing of the system's", () => {
  const pin = (id, minutes, more = {}) => ({ id, title: id, updated_at: at(minutes), tags: ["pinned"], ...more });
  const topics = [
    pin("plain", 3),
    pin("thread", 5, { started_from: "_solo", tags: ["work", " Pinned "] }),
    pin("b", 4),
    pin("a", 4),
    pin("plain", 3),
    pin("old", 1),
    { id: "untagged", updated_at: at(9) },
    thread("loose", 9, { tags: ["work", "pinned-later"] }),
    ...["_solo", "_awareness", "default", "_agentlink_x", "_cron_j", " ", ""].map((id) => pin(id, 10)),
    null,
  ];
  const rows = soloPinnedRows(topics, activity([{ id: "plain", status: "waiting", running: 1, queued: 0, pending: 0, approvals: 0, waiting: 1 }]));
  assert.deepEqual(ids(rows), ["thread", "a", "b", "plain", "old"]);
  // What it does is said, and is no condition.
  assert.deepEqual(rows.map((row) => row.state), ["", "", "", "answer", ""]);
  assert.equal(rows[0].topic, topics[1]);
  assert.deepEqual([soloPinnedRows(undefined, undefined), soloPinnedRows([], activity([]))], [[], []]);
  assert.deepEqual([isPinnedTopic(topics[0]), isPinnedTopic(null), isPinnedTopic(pin("_agentlink_y", 1))], [true, false, false]);
  // A pinned thread is in its own group as before.
  assert.deepEqual(ids(soloThreadRows(topics, activity([]), "all")), ["loose", "thread"]);
});
