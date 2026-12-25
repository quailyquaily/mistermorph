import assert from "node:assert/strict";
import test from "node:test";

import { activityWorkerLabel, normalizeActivity, taskListHistoryItems } from "./chat-task-history.js";
import {
  normalizeActivityWorkers,
  rosterWorkers,
  workerAsk,
  workerMessageList,
  workerMessageMode,
  workerProcessLabel,
  workerSections,
  workerState,
} from "./chat-workers.js";

const serverWorkers = [
  {
    id: "worker-1", name: "Milo", kind: "subagent", status: "failed", activity_id: "spawn-1",
    error: "gave up", summary: "partial", result: "partial answer\nwith detail", processes: [{ pid: 0, program: "x" }],
  },
  {
    id: "worker-2", name: "Nova", kind: "coder", status: "running", activity_id: "coder-1", stream: "codex",
    output: "  # not markdown\n<b>raw</b>\n", processes: [{ pid: 4242, program: "codex", activity_id: "coder-1" }],
  },
  { id: "worker-2", name: "Nova again" },
  { id: "", name: "nameless id" },
  { id: "worker-3", name: "" },
];

test("normalizeActivityWorkers keeps valid workers once and is stable when run again", () => {
  const once = normalizeActivityWorkers(serverWorkers);
  assert.deepEqual(once.map((worker) => worker.id), ["worker-1", "worker-2"]);
  assert.deepEqual(once[0].processes, []);
  assert.deepEqual(once[1].processes, [{ pid: 4242, program: "codex", activityId: "coder-1" }]);
  assert.equal(once[1].kind, "coder");
  assert.equal(once[1].activityId, "coder-1");
  assert.deepEqual(normalizeActivityWorkers(once), once);
  assert.deepEqual(normalizeActivityWorkers(undefined), []);
});

test("normalizeActivity carries the roster through repeated normalization and alone", () => {
  const activity = normalizeActivity({ history: [{ id: "a", kind: "tool", name: "read_file" }], workers: serverWorkers, workers_omitted: 2 });
  assert.equal(activity.workers.length, 2);
  assert.equal(activity.workersOmitted, 2);
  const again = normalizeActivity(activity);
  assert.deepEqual(again.workers, activity.workers);
  assert.equal(again.workersOmitted, 2);
  // Workers whose entries all scrolled out still make an activity.
  const onlyWorkers = normalizeActivity({ workers: serverWorkers });
  assert.equal(onlyWorkers.workers.length, 2);
  assert.equal(normalizeActivity({ history: [] }), null);
  assert.deepEqual(normalizeActivity({ history: [{ id: "a", kind: "tool" }] }).workers, []);
});

test("workerState shows running, done, failed or canceled, and a live worker takes the task's ending", () => {
  assert.equal(workerState({ status: "running" }, "running"), "running");
  assert.equal(workerState({ status: "queued" }, "queued"), "running");
  assert.equal(workerState({ status: "" }, ""), "running");
  assert.equal(workerState({ status: "done" }, "failed"), "done");
  assert.equal(workerState({ status: "failed" }, "done"), "failed");
  assert.equal(workerState({ status: "running" }, "done"), "done");
  assert.equal(workerState({ status: "running" }, "canceled"), "canceled");
  assert.equal(workerState({ status: "canceled" }, "running"), "canceled");
});

test("workerSections shows the error, the result and the output, with the summary as a fallback", () => {
  const kinds = (worker) => workerSections(worker).map((section) => section.kind);
  assert.deepEqual(workerSections({ error: " boom ", result: "first\nsecond: 42", output: "  keep\n spacing\n", summary: "sum" }), [
    { kind: "error", text: "boom" },
    { kind: "result", text: "first\nsecond: 42" },
    { kind: "output", text: "  keep\n spacing\n" },
  ]);
  assert.deepEqual(kinds({ result: "answer", summary: "answer" }), ["result"]);
  assert.deepEqual(workerSections({ output: " \n ", result: " ", summary: " sum " }), [{ kind: "summary", text: "sum" }]);
  assert.deepEqual(kinds({ error: "boom", summary: "boom" }), ["error"]);
  assert.deepEqual(workerSections({}), []);
  assert.equal(workerProcessLabel({ pid: 7, program: "bash" }), "bash PID 7");
  assert.equal(workerProcessLabel({ pid: 7, program: "" }), "PID 7");
});

test("rosterWorkers adds the state and note to show", () => {
  const activity = normalizeActivity({ workers: serverWorkers });
  const roster = rosterWorkers(activity, "done");
  assert.deepEqual(roster.map((worker) => [worker.name, worker.state, worker.sections.map((section) => section.kind)]), [
    ["Milo", "failed", ["error", "result"]],
    ["Nova", "done", ["output"]],
  ]);
  assert.equal(roster[0].sections[1].text, "partial answer\nwith detail");
  assert.deepEqual(rosterWorkers(null, "done"), []);
});

test("rosterWorkers names workers in the language and keeps their id and profile image", () => {
  const activity = normalizeActivity({
    workers: [
      { id: "worker-1", name: "Gus", name_index: 26, profile_image_index: 5, kind: "coder", status: "running", activity_id: "coder-1" },
      { id: "worker-2", name: "Milo-2", name_index: 32, profile_image_index: 0, kind: "subagent", status: "done" },
      // A record from before names and profile images were allocated.
      { id: "worker-3", name: "Cleo", kind: "subagent", status: "done" },
    ],
  });
  assert.deepEqual(activity.workers.map((worker) => [worker.nameIndex, worker.profileImageIndex]), [[26, 5], [32, 0], [undefined, undefined]]);
  assert.deepEqual(normalizeActivity(activity).workers, activity.workers);
  const view = (lang) => rosterWorkers(activity, "running", lang).map((worker) => [worker.id, worker.displayName, worker.profileImageStyle, worker.state]);
  const english = view("en");
  assert.deepEqual(english, [
    ["worker-1", "Gus", "bunko", "running"],
    ["worker-2", "Milo-2", "aojashin", "done"],
    ["worker-3", "Cleo", "paper", "done"],
  ]);
  const chinese = view("zh");
  assert.deepEqual(chinese.map((row) => row[1]), ["冯晨", "张伟-2", "李娜"]);
  assert.deepEqual(view("ja").map((row) => row[1]), ["山下航", "佐藤健-2", "田中陽菜"]);
  // Only the shown name changes; switching back restores it.
  for (const [i, row] of chinese.entries()) {
    assert.deepEqual([row[0], row[2], row[3]], [english[i][0], english[i][2], english[i][3]]);
  }
  assert.deepEqual(view("en"), english);
  // The stored name, used by older readers, is untouched.
  assert.deepEqual(rosterWorkers(activity, "running", "zh").map((worker) => worker.name), ["Gus", "Milo-2", "Cleo"]);
});

test("scientist names agree on every worker surface, for subagents, coders and nested workers", () => {
  // As the runtime records them: a subagent, a coder it started, a root coder after the pool ran
  // out, and a worker from a task that started before the scientist pool.
  const subagent = { id: "worker-1", name: "Noether", name_index: 4, profile_image_index: 2 };
  const nested = { id: "worker-2", name: "Curie", name_index: 1, profile_image_index: 6, processes: [{ pid: 77, program: "codex", activity_id: "coder-2" }] };
  const repeat = { id: "worker-33", name: "Darwin-2", name_index: 35, profile_image_index: 0 };
  const legacy = { id: "worker-34", name: "Hazel", name_index: 13, profile_image_index: 4 };
  const saved = {
    history: [
      { id: "spawn-1", kind: "tool", name: "spawn", status: "done", worker: subagent, children: [
        { id: "coder-2", kind: "tool", name: "coder", status: "done", worker: nested },
      ] },
      { id: "coder-33", kind: "tool", name: "coder", status: "done", worker: repeat },
      { id: "spawn-34", kind: "tool", name: "spawn", status: "done", worker: legacy },
    ],
    workers: [
      { ...subagent, kind: "subagent", status: "done", activity_id: "spawn-1" },
      { ...nested, kind: "coder", status: "done", activity_id: "coder-2" },
      { ...repeat, kind: "coder", status: "done", activity_id: "coder-33" },
      { ...legacy, kind: "subagent", status: "done", activity_id: "spawn-34" },
    ],
  };
  const live = normalizeActivity(saved);
  // A reload or replay reads the same record again; a reconnect normalizes it once more.
  const reloaded = normalizeActivity(JSON.parse(JSON.stringify(saved)));
  assert.deepEqual(normalizeActivity(live), reloaded);
  const surfaces = (activity, lang) => ({
    roster: rosterWorkers(activity, "done", lang).map((worker) => [worker.id, worker.displayName, worker.profileImageStyle]),
    labels: [
      activityWorkerLabel(activity.history[0], lang),
      activityWorkerLabel(activity.history[0].children[0], lang),
      activityWorkerLabel(activity.history[1], lang),
      activityWorkerLabel(activity.history[2], lang),
    ],
  });
  const want = {
    en: ["Noether", "Curie", "Darwin-2", "Hazel"],
    zh: ["诺特", "居里", "达尔文-2", "胡敏"],
    ja: ["ネーター", "キュリー", "ダーウィン-2", "山口凛"],
    fr: ["Noether", "Curie", "Darwin-2", "Hazel"],
  };
  const styles = ["paper", "denko", "aojashin", "rinko"];
  for (const lang of ["en", "zh", "ja", "fr", "en"]) {
    const names = want[lang];
    for (const activity of [live, reloaded]) {
      const seen = surfaces(activity, lang);
      assert.deepEqual(seen.roster, [
        ["worker-1", names[0], styles[0]],
        ["worker-2", names[1], styles[1]],
        ["worker-33", names[2], styles[2]],
        ["worker-34", names[3], styles[3]],
      ], lang);
      assert.deepEqual(seen.labels, [names[0], `${names[1]} · codex PID 77`, names[2], names[3]], lang);
    }
  }
  // The recorded English name stays as stored.
  assert.deepEqual(reloaded.workers.map((worker) => worker.name), ["Noether", "Curie", "Darwin-2", "Hazel"]);
});

test("coder output keeps line boundaries through live normalization and restored history", () => {
  for (const stream of ["codex", "claude"]) {
    for (const output of [
      "Codex is starting\nCodex is working\nCodex is working\n",
      "\n  par", "\n  partial\n\tline  \n", "\n", "", " \t",
      "Codex is startingCodex is working", // Old corrupt history is not repaired by guessing.
    ]) {
      const entry = { id: "coder", kind: "tool", name: "coder", stream, output };
      const raw = { current: entry, history: [entry], workers: [
        { id: "worker", name: "Milo", kind: "coder", stream, output },
      ] };
      const live = normalizeActivity(raw);
      const tasks = JSON.parse(JSON.stringify([
        { id: "task", status: "done", task: "code", result: { activity: raw, final: { output: "done" } } },
      ]));
      const restored = taskListHistoryItems(tasks, (key) => key).find((item) => item.activity).activity;
      for (const activity of [live, normalizeActivity(live), restored]) {
        assert.equal(activity.current.output, output);
        assert.equal(activity.history[0].output, output);
        assert.equal(activity.workers[0].output, output);
        if (output.trim()) {
          assert.deepEqual(workerSections(activity.workers[0]), [{ kind: "output", text: output }]);
        }
      }
    }
  }
});

test("workerAsk shows what the agent asked exactly, live and restored, and after the call scrolled out", () => {
  const spawnTask = "\n  Собери отчёт 📊\n" + "каждая строка — 每一行 ✓\n".repeat(600) + "  END-SPAWN-✅ \n";
  const coderTask = "\t修复解析器 🦀\n" + "x".repeat(9000) + "\nEND-CODER-🧪\n\n";
  assert.ok(spawnTask.length > 8000 && coderTask.length > 8000);
  const raw = {
    history: [
      { id: "spawn-1", kind: "tool", name: "spawn", args: { task: spawnTask, tools: ["bash"], model_profile: "fast" } },
      { id: "coder-1", kind: "tool", name: "coder", args: { task: coderTask, coder: "codex" } },
    ],
    workers: [
      { id: "w1", name: "Milo", kind: "subagent", activity_id: "spawn-1", task: spawnTask },
      { id: "w2", name: "Nova", kind: "coder", activity_id: "coder-1", task: coderTask },
    ],
  };
  const live = normalizeActivity(raw);
  const tasks = JSON.parse(JSON.stringify([{ id: "task", status: "done", task: "go", result: { activity: raw, final: { output: "done" } } }]));
  const restored = taskListHistoryItems(tasks, (key) => key).find((item) => item.activity).activity;
  for (const activity of [live, normalizeActivity(live), restored]) {
    const [milo, nova] = rosterWorkers(activity, "done", "en");
    assert.equal(milo.task, spawnTask);
    assert.equal(workerAsk(activity, milo).task, spawnTask);
    assert.deepEqual(workerAsk(activity, milo).settings, [{ key: "model_profile", value: "fast" }, { key: "tools", value: "bash" }]);
    assert.equal(workerAsk(activity, nova).task, coderTask);
    // The calls scrolled out of the history: the worker's own copy is left.
    const scrolled = { ...activity, history: [], current: null };
    assert.deepEqual(workerAsk(scrolled, milo), { task: spawnTask, settings: [], at: "", calls: [], callsOmitted: 0 });
    assert.equal(workerAsk(scrolled, nova).task, coderTask);
  }
});

test("workerAsk renders nothing for an empty, blank or missing task", () => {
  const activity = normalizeActivity({
    history: [
      { id: "blank", kind: "tool", name: "coder", args: { task: " \n\t ", coder: "codex" } },
      { id: "none", kind: "tool", name: "spawn", args: { tools: ["bash"] } },
      { id: "odd", kind: "tool", name: "spawn", args: { task: 42 } },
    ],
    workers: [
      { id: "w1", name: "A", activity_id: "blank", task: " \n\t " },
      { id: "w2", name: "B", activity_id: "none" },
      { id: "w3", name: "C", activity_id: "odd", task: 42 },
      { id: "w4", name: "D", activity_id: "gone" },
      { id: "w5", name: "E", activity_id: "gone", task: "\n " },
    ],
  });
  const [blank, none, odd, gone, goneBlank] = activity.workers;
  assert.equal(workerAsk(activity, blank).task, "");
  assert.deepEqual(workerAsk(activity, blank).settings, [{ key: "coder", value: "codex" }]);
  assert.equal(workerAsk(activity, none).task, "");
  assert.equal(workerAsk(activity, odd).task, "");
  assert.equal(odd.task, "");
  assert.equal(workerAsk(activity, gone), null);
  assert.equal(workerAsk(activity, goneBlank), null);
});

test("a worker's messages keep their status and step, and pending ones show queued until reported", () => {
  const [worker] = normalizeActivityWorkers([
    {
      id: "worker-1", name: "Curie", kind: "subagent", status: "running",
      messages: [
        { text: "use metric units", status: "applied", step: 3, at: "t1", applied_at: "t2" },
        { text: "and short", status: "weird" },
        { text: "   " },
      ],
    },
  ]);
  assert.deepEqual(worker.messages, [
    { text: "use metric units", status: "applied", step: 3, at: "t1", appliedAt: "t2" },
    { text: "and short", status: "queued", step: 0, at: "", appliedAt: "" },
  ]);
  assert.deepEqual(normalizeActivityWorkers([worker])[0].messages, worker.messages);

  const { list, settled } = workerMessageList(worker.messages, [
    { id: "p1", text: "and short" },
    { id: "p2", text: "one more" },
  ]);
  assert.deepEqual(settled, ["p1"]);
  assert.deepEqual(list.map((message) => [message.text, message.status, message.pending]), [
    ["use metric units", "applied", false],
    ["and short", "queued", false],
    ["one more", "queued", true],
  ]);
});

test("only a running subagent takes messages; a running coder says why not", () => {
  assert.equal(workerMessageMode({ kind: "subagent", state: "running" }), "open");
  assert.equal(workerMessageMode({ kind: "coder", state: "running" }), "coder");
  assert.equal(workerMessageMode({ kind: "subagent", state: "done" }), "closed");
  assert.equal(workerMessageMode({ kind: "coder", state: "failed" }), "closed");
  assert.equal(workerMessageMode(null), "closed");
});

test("rosterWorkers preserves a coder worker's backend, and falls back to the coder tool entry args for older records", () => {
  const activity = normalizeActivity({
    history: [
      { id: "c-legacy", kind: "tool", name: "coder", args: { task: "fix tests", coder: "CODEX" } },
    ],
    workers: [
      { id: "w-role", name: "Builder", role: "builder", role_set: "eng", kind: "coder", coder: "Claude", status: "running", activity_id: "c-role" },
      { id: "w-legacy", name: "Curie", kind: "coder", status: "done", activity_id: "c-legacy" },
      { id: "w-sub", name: "Newton", kind: "subagent", coder: "invalid", status: "done", activity_id: "s-1" },
    ],
  });
  const [roleCoder, legacyCoder, subagent] = rosterWorkers(activity, "running", "en");
  assert.equal(roleCoder.coder, "claude");
  assert.equal(legacyCoder.coder, "codex");
  assert.equal(subagent.coder, undefined);
});
