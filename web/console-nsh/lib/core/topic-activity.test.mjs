import assert from "node:assert/strict";
import test from "node:test";

import {
  canvasTopicSessionStatus,
  shownConversationTopic,
  createTopicActivityTracker,
  cronRunningCount,
  normalizeTopicActivity,
  rawTopicActivitySignature,
  topicActivitySignature,
  TOPIC_ACTIVITY_WAITING,
} from "./topic-activity.js";

test("normalizeTopicActivity keys running and pending topics by ID", () => {
  const activity = normalizeTopicActivity([
    { id: " alpha ", status: "running", running: 2, pending: 0 },
    { id: "beta", status: "pending", running: 1, pending: 1 },
    { id: "", status: "running" },
    { id: "gamma", status: "done" },
    { id: "delta", status: "running", running: "x", pending: -3 },
    null,
  ]);
  assert.deepEqual([...activity.keys()], ["alpha", "beta", "delta"]);
  assert.deepEqual(activity.get("alpha"), { status: "running", running: 2, pending: 0, waiting: 0, cronRunning: 0 });
  assert.deepEqual(activity.get("beta"), { status: "pending", running: 1, pending: 1, waiting: 0, cronRunning: 0 });
  assert.deepEqual(activity.get("delta"), { status: "running", running: 0, pending: 0, waiting: 0, cronRunning: 0 });
  assert.equal(normalizeTopicActivity(undefined).size, 0);
  assert.equal(normalizeTopicActivity({ topics: [] }).size, 0);
});

test("topicActivitySignature ignores order and changes with counts and status", () => {
  const a = normalizeTopicActivity([{ id: "x", status: "running", running: 1 }, { id: "y", status: "pending", pending: 1 }]);
  const b = normalizeTopicActivity([{ id: "y", status: "pending", pending: 1 }, { id: "x", status: "running", running: 1 }]);
  const c = normalizeTopicActivity([{ id: "x", status: "running", running: 2 }, { id: "y", status: "pending", pending: 1 }]);
  assert.equal(topicActivitySignature(a), topicActivitySignature(b));
  assert.notEqual(topicActivitySignature(a), topicActivitySignature(c));
  assert.equal(topicActivitySignature(new Map()), "");
});

test("normalizeTopicActivity keeps a topic whose task waits for an answer apart from running ones", () => {
  const activity = normalizeTopicActivity([
    { id: "ask", status: "waiting", running: 1, pending: 0, waiting: 1 },
    { id: "work", status: "running", running: 1, pending: 0 },
    { id: "odd", status: "waiting", running: 1, waiting: "x" },
  ]);
  assert.deepEqual(activity.get("ask"), { status: TOPIC_ACTIVITY_WAITING, running: 1, pending: 0, waiting: 1, cronRunning: 0 });
  assert.deepEqual(activity.get("work"), { status: "running", running: 1, pending: 0, waiting: 0, cronRunning: 0 });
  assert.equal(activity.get("odd").waiting, 0);
  // The answer came: the same topic runs again, and the list sees the change.
  const answered = normalizeTopicActivity([{ id: "ask", status: "running", running: 1, pending: 0 }]);
  assert.notEqual(topicActivitySignature(normalizeTopicActivity([{ id: "ask", status: "waiting", running: 1, waiting: 1 }])), topicActivitySignature(answered));
});

// Exercise the same tracker used by ChatView; acknowledgements never mutate API rows.
const done = (task = "a", at = "2026-11-05T09:00:00Z", id = "topic") => ({
  id, status: "", latest_done_task_id: task, latest_done_at: at,
});
const running = (id = "topic") => ({ id, status: "running", running: 1 });
function tracker(now) {
  const state = createTopicActivityTracker(now);
  state.setEndpoint("endpoint-a");
  return state;
}
function poll(state, rows, viewed = "") {
  state.apply(state.beginRequest(), rows, viewed);
  return state.snapshot().get("topic")?.status || "";
}

test("first load and newly discovered topics do not make old completions unread", () => {
  const state = tracker();
  assert.equal(poll(state, [done()]), "");
  assert.equal(poll(state, [done(), done("old", undefined, "other")]), "");
  assert.equal(state.snapshot().has("other"), false);
  assert.equal(poll(state, [done("b", "2026-11-05T10:00:00Z")]), "done");
  assert.equal(poll(state, []), "done");
});

test("a new thread that finished between polls is unread on its first appearance", () => {
  const state = tracker(() => Date.parse("2026-11-05T09:00:00Z"));
  poll(state, []);
  const fast = done("fast", "2026-11-05T09:00:01Z");
  assert.equal(poll(state, [fast]), "done");
  state.acknowledge("topic");
  assert.equal(poll(state, [fast]), "");
});

test("a reply finishing while the initial snapshot is in flight is only unread if not viewed", () => {
  let now = Date.parse("2026-11-05T09:00:00Z");
  const state = tracker(() => now);
  const first = state.beginRequest();
  const fast = done("fast", "2026-11-05T09:00:01Z");
  const viewed = done("viewed", "2026-11-05T09:00:01Z", "open");
  now += 5000;
  const answer = { serverNow: "2026-11-05T09:00:05Z", elapsed: state.elapsed() };
  assert.equal(state.apply(first, [fast, viewed], "open", answer), true);
  assert.equal(state.snapshot().get("topic")?.status, "done");
  assert.equal(state.snapshot().has("open"), false);
  assert.equal(poll(state, [fast, viewed]), "done");
  assert.equal(state.snapshot().has("open"), false);
});

test("the runtime's clock decides what is new, however far this device's is from it", () => {
  const serverNow = "2026-11-05T09:00:05.123456789Z";
  for (const minutes of [5, 90, -5, -90]) {
    // The runtime is ahead of this device by that much (behind it, below zero).
    let now = Date.parse(serverNow) - minutes * 60_000;
    const state = tracker(() => now);
    const unread = (id) => [minutes, id, state.snapshot().get(id)?.status || ""];
    const first = state.beginRequest();
    now += 200;
    const history = [
      done("a", "2026-11-05T09:00:04Z"),
      done("b", "2026-11-05T08:58:00Z", "recent"),
      done("c", "2026-11-04T09:00:00Z", "old"),
    ];
    // Finished while the runtime was still putting the answer together.
    const late = done("d", "2026-11-05T09:00:05.2Z", "late");
    assert.equal(state.apply(first, [...history, late], "", { serverNow, elapsed: state.elapsed() }), true);
    for (const id of ["topic", "recent", "old"]) assert.deepEqual(unread(id), [minutes, id, ""]);
    assert.deepEqual(unread("late"), [minutes, "late", "done"]);
    // The next look: a thread that started and finished since, and one whose history was not listed.
    now += 5000;
    const next = [...history, late, done("e", "2026-11-05T09:00:07Z", "new"), done("f", "2026-11-05T08:00:00Z", "restored")];
    state.apply(state.beginRequest(), next, "", { serverNow: "2026-11-05T09:00:10Z", elapsed: 0 });
    assert.deepEqual(unread("new"), [minutes, "new", "done"]);
    assert.deepEqual(unread("restored"), [minutes, "restored", ""]);
    assert.deepEqual(unread("topic"), [minutes, "topic", ""]);
  }
});

test("without the runtime's time, the newest completion of the first answer is where the history ends", () => {
  for (const serverNow of [undefined, "", "soon"]) {
    for (const now of ["2026-11-05T07:00:00Z", "2026-11-05T11:00:00Z"]) {
      const state = tracker(() => Date.parse(now));
      const history = [done("a", "2026-11-05T09:00:00Z"), done("b", "2026-11-05T08:00:00Z", "earlier"), done("", undefined, "none"), running("busy"), null];
      assert.equal(state.apply(state.beginRequest(), history, "", { serverNow, elapsed: 3000 }), true);
      assert.deepEqual([...state.snapshot().keys()], ["busy"]);
      state.apply(state.beginRequest(), [...history, done("c", "2026-11-05T08:30:00Z", "restored"), done("d", "2026-11-05T09:00:01Z", "new")]);
      assert.deepEqual([...state.snapshot().keys()], ["busy", "new"]);
    }
  }
});

test("successful running-to-done persists until entering the topic without altering history", () => {
  const state = tracker();
  assert.equal(poll(state, [running()]), "running");
  const response = Object.freeze([Object.freeze(done())]);
  assert.equal(poll(state, response), "done");
  assert.equal(poll(state, response), "done");
  state.acknowledge("other");
  assert.equal(state.snapshot().get("topic").status, "done");
  state.acknowledge("topic");
  assert.equal(state.snapshot().has("topic"), false);
  assert.equal(poll(state, response), "");
  assert.deepEqual(response, [done()]);
});

test("completion while actively viewed is acknowledged and cannot reappear", () => {
  const state = tracker();
  poll(state, [running()]);
  assert.equal(poll(state, [done()], "topic"), "");
  assert.equal(poll(state, [done()]), "");
});

test("an explicitly viewed reply stays read when a later activity snapshot first reports it", () => {
  const state = tracker();
  poll(state, [running(), running("other")]);
  state.acknowledgeCompletions("topic", ["a"]);
  assert.equal(poll(state, [done(), done("a", undefined, "other")]), "");
  assert.equal(state.snapshot().get("other")?.status, "done");
  assert.equal(poll(state, [done()]), "");
  assert.equal(poll(state, [done("b", "2026-11-05T10:00:00Z")]), "done");
  // A cached view of the old reply does not acknowledge the newer one.
  state.acknowledgeCompletions("topic", ["a"]);
  assert.equal(state.snapshot().get("topic")?.status, "done");
  state.acknowledgeCompletions("topic", ["b"]);
  assert.equal(state.snapshot().has("topic"), false);
});

test("explicitly viewed replies are not carried to a different endpoint", () => {
  const state = tracker();
  poll(state, [running()]);
  state.acknowledgeCompletions("topic", ["a"]);
  state.setEndpoint("endpoint-b");
  poll(state, [running()]);
  assert.equal(poll(state, [done()]), "done");
});

test("a selected topic is only shown on the actual chat pane, including mobile navigation", () => {
  const visible = { topicID: "topic", viewActive: true, showChatPane: true, creatingTopic: false };
  assert.equal(shownConversationTopic(visible), "topic");
  for (const hidden of [
    { showChatPane: false },
    { creatingTopic: true }, { viewActive: false },
  ]) {
    const state = tracker();
    poll(state, [running()]);
    const viewed = shownConversationTopic({ ...visible, ...hidden });
    assert.equal(viewed, "");
    assert.equal(poll(state, [done()], viewed), "done");
    state.acknowledge(shownConversationTopic(visible));
    assert.equal(state.snapshot().size, 0);
    assert.equal(poll(state, [done()]), "");
  }
});

test("running and pending take precedence and survive acknowledgement of an older completion", () => {
  for (const status of ["running", "pending"]) {
    const state = tracker();
    poll(state, [running()]);
    assert.equal(poll(state, [done()]), "done");
    const next = { ...done(), status, running: 1, pending: status === "pending" ? 1 : 0 };
    assert.equal(poll(state, [next]), status);
    state.acknowledge("topic");
    assert.equal(state.snapshot().get("topic").status, status);
    assert.equal(poll(state, [done("b", "2026-11-05T10:00:00Z")]), "done");
  }
});

test("disappearance, failed/cancelled tasks, malformed responses and errors do not imply success", () => {
  for (const rows of [[], [{ id: "topic", status: "" }], [{ id: "topic", status: "failed" }], [{ id: "topic", status: "canceled" }], [done("", undefined)], [done("a", "invalid")]]) {
    const state = tracker();
    poll(state, [running()]);
    assert.notEqual(poll(state, rows), "done");
  }
  const state = tracker();
  poll(state, [running()]);
  // A rejected request never calls apply; malformed success responses are also ignored.
  state.beginRequest();
  assert.equal(state.snapshot().get("topic").status, "running");
  assert.equal(poll(state, undefined), "running");
  assert.equal(poll(state, { topics: [] }), "running");
  assert.equal(poll(state, [done()]), "done");
  assert.equal(poll(state, undefined), "done");
});

test("stale responses and old endpoint requests cannot overwrite newer running state", () => {
  const state = tracker();
  poll(state, [running()]);
  const old = state.beginRequest();
  poll(state, [{ ...running(), running: 2 }]);
  state.apply(old, [done()], "topic");
  assert.equal(state.snapshot().get("topic").running, 2);
  const fromA = state.beginRequest();
  state.setEndpoint("endpoint-b");
  state.apply(fromA, [done()]);
  assert.equal(state.snapshot().size, 0);
  assert.equal(poll(state, [done()]), "");
  assert.equal(poll(state, [done("b", "2026-11-05T10:00:00Z")]), "done");
  state.setEndpoint("endpoint-a");
  assert.equal(state.snapshot().size, 0);
  assert.equal(poll(state, [done()]), "");
});

test("same endpoint remount preserves unread state; old completions never become unread again", () => {
  const state = tracker();
  poll(state, [done()]);
  assert.equal(poll(state, [done("b", "2026-11-05T10:00:00Z")]), "done");
  state.setEndpoint("endpoint-a");
  assert.equal(state.snapshot().get("topic").status, "done");
  state.acknowledge("topic");
  assert.equal(poll(state, [done("older", "2026-11-05T08:00:00Z")]), "");
  assert.equal(poll(state, [done()]), "");
  assert.equal(poll(state, [done("b", "2026-11-05T10:00:00Z")]), "");
});

// The TODO toggle's running count: the TODO runs the server counts as running, summed
// over the whole activity snapshot, whatever the sidebar lists.
const cronRow = (id, cronRunning, extra = {}) => ({ id, status: "running", running: cronRunning, cron_running: cronRunning, ...extra });
function cronCount(state, rows) {
  if (rows !== undefined) state.apply(state.beginRequest(), rows);
  return cronRunningCount(state.snapshot());
}

test("the TODO running count sums every topic's TODO runs and ignores the rest", () => {
  const state = tracker();
  assert.equal(cronCount(state), 0);
  assert.equal(cronCount(state, []), 0);
  // Chat tasks, queued work and pending questions bring no cron_running.
  assert.equal(cronCount(state, [running("chat"), { id: "_cron_a", status: "running", running: 1 }, { id: "_cron_b", status: "pending", running: 0, pending: 1 }]), 0);
  assert.equal(cronCount(state, [cronRow("_cron_a", 1)]), 1);
  // Topics the sidebar does not list (or has not loaded) count too, and so does a pending topic's
  // running TODO run.
  assert.equal(cronCount(state, [cronRow("_cron_a", 1), cronRow("_cron_b", 2), cronRow("_cron_c", 1, { status: "pending", pending: 1 }), running("chat")]), 4);
  for (const bad of [{ cron_running: -2 }, { cron_running: "x" }, { cron_running: null }]) {
    assert.equal(cronCount(state, [{ ...cronRow("_cron_a", 1), ...bad }]), 0);
  }
  assert.equal(cronRunningCount(undefined), 0);
  assert.equal(cronRunningCount(new Map()), 0);
});

test("the TODO running count follows runs as they end, whatever they end as", () => {
  for (const ending of [done("s1", "2026-11-06T09:00:00Z", "_cron_a"), { id: "_cron_a", status: "" }]) {
    const state = tracker();
    assert.equal(cronCount(state, [cronRow("_cron_a", 2)]), 2);
    // One of several ends: the mark stays.
    assert.equal(cronCount(state, [cronRow("_cron_a", 1)]), 1);
    // The last one ends (done, or failed/cancelled which leave no completion): it clears.
    assert.equal(cronCount(state, [ending]), 0);
    assert.equal(cronCount(state, []), 0);
  }
});

test("replayed and duplicate activity never inflates the TODO running count", () => {
  const state = tracker();
  const rows = Object.freeze([cronRow("_cron_a", 1), cronRow("_cron_b", 1)]);
  for (let i = 0; i < 3; i++) assert.equal(cronCount(state, rows), 2);
  // A topic listed twice counts once, as its last row says.
  assert.equal(cronCount(state, [cronRow("_cron_a", 1), cronRow("_cron_a", 1)]), 1);
  assert.equal(topicActivitySignature(state.snapshot()), "_cron_a:running:1:0:0:1");
});

test("the TODO running count survives errors and stale replies, and clears with the endpoint", () => {
  const state = tracker();
  assert.equal(cronCount(state, [cronRow("_cron_a", 2)]), 2);
  // A failed request never applies; a malformed reply is no evidence that runs ended.
  state.beginRequest();
  assert.equal(cronCount(state), 2);
  assert.equal(cronCount(state, undefined), 2);
  assert.equal(cronCount(state, { topics: [] }), 2);
  // An older request answering after a newer one is dropped, in both directions.
  const older = state.beginRequest();
  const newer = state.beginRequest();
  state.apply(newer, [cronRow("_cron_a", 1)]);
  state.apply(older, [cronRow("_cron_a", 3)]);
  assert.equal(cronCount(state), 1);
  const slow = state.beginRequest();
  state.apply(state.beginRequest(), []);
  state.apply(slow, [cronRow("_cron_a", 1)]);
  assert.equal(cronCount(state), 0);
  // Another endpoint starts from nothing, and a reply meant for the old one cannot land.
  assert.equal(cronCount(state, [cronRow("_cron_a", 1)]), 1);
  const fromA = state.beginRequest();
  state.setEndpoint("endpoint-b");
  assert.equal(cronCount(state), 0);
  state.apply(fromA, [cronRow("_cron_a", 1)]);
  assert.equal(cronCount(state), 0);
  assert.equal(cronCount(state, [cronRow("_cron_x", 1)]), 1);
  // Topics turned off (no endpoint) show nothing.
  state.setEndpoint("");
  assert.equal(cronCount(state), 0);
});

test("the TODO running count changes the activity signature, so the view republishes it", () => {
  const one = normalizeTopicActivity([cronRow("_cron_a", 1)]);
  const plain = normalizeTopicActivity([{ id: "_cron_a", status: "running", running: 1 }]);
  assert.notEqual(topicActivitySignature(one), topicActivitySignature(plain));
  assert.equal(one.get("_cron_a").cronRunning, 1);
});

test("latest_outcome flows through raw entries and canvasTopicSessionStatus without changing snapshot semantics", () => {
  const state = tracker();
  const rows = [
    { id: "t_run", status: "running", running: 1, latest_outcome: "error" },
    { id: "t_wait", status: "waiting", running: 1, waiting: 1, latest_outcome: "done" },
    { id: "t_pend", status: "pending", pending: 1 },
    { id: "t_done", status: "", latest_done_task_id: "d1", latest_done_at: "2026-11-05T09:00:00Z", latest_outcome: "done" },
    { id: "t_err", status: "", latest_outcome: "error" },
    { id: "t_quiet", status: "", latest_outcome: "ignored_unknown" },
  ];
  state.apply(state.beginRequest(), rows);
  // First-look terminal topics do not become unread in snapshot().
  assert.deepEqual([...state.snapshot().keys()].sort(), ["t_pend", "t_run", "t_wait"]);

  const raw = state.entries();
  assert.equal(canvasTopicSessionStatus(raw.get("t_run")), "running");
  assert.equal(canvasTopicSessionStatus(raw.get("t_wait")), "waiting");
  assert.equal(canvasTopicSessionStatus(raw.get("t_pend")), "waiting");
  assert.equal(canvasTopicSessionStatus(raw.get("t_done")), "done");
  assert.equal(canvasTopicSessionStatus(raw.get("t_err")), "error");
  assert.equal(canvasTopicSessionStatus(raw.get("t_quiet")), "idle");
  assert.equal(canvasTopicSessionStatus(raw.get("t_listed_empty"), true), "idle");
  assert.equal(canvasTopicSessionStatus(raw.get("t_nonexistent"), false), "");

  const nextErr = normalizeTopicActivity([{ id: "t_done", status: "", latest_outcome: "error" }]);
  const nextDone = normalizeTopicActivity([{ id: "t_done", status: "", latest_outcome: "done" }]);
  assert.notEqual(rawTopicActivitySignature(nextErr), rawTopicActivitySignature(nextDone));
});
