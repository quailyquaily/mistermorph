import assert from "node:assert/strict";
import test from "node:test";

import {
  isTerminalStatus,
  keepHistoryItemIDs,
  mergeRefreshedHistoryItems,
  normalizeTaskStatus,
  normalizeActivity,
  activityWorkerLabel,
  normalizePlan,
  normalizeElevations,
  normalizeQuestions,
  keepLiveTaskState,
  taskAgentText,
  taskListHistoryItems,
  taskWaitingForAnswer,
  planStepMessages,
  agentLinkMessages,
} from "./chat-task-history.js";

test("normalizeActivity retains separate retry notices with their reasons", () => {
  const activity = normalizeActivity({ history: [
    { id: "retry:1", kind: "retry", name: "model", status: "done", summary: "HTTP 504 · retry 1/5" },
    { id: "retry:2", kind: "retry", name: "model", status: "done", summary: "HTTP 504 · retry 2/5" },
  ] });
  assert.equal(activity?.history.length, 2);
  assert.equal(activity.current.id, "retry:2");
  assert.equal(activity.current.summary, "HTTP 504 · retry 2/5");
});

test("normalizeActivity keeps a failed shell call's exit code and output, empty streams included", () => {
  const activity = normalizeActivity({ history: [
    {
      id: "c1", kind: "tool", name: "bash", status: "failed", error: "bash exited with code 128",
      shell: { exit_code: 128, stdout: "", stderr: "fatal: bad\n", stderr_omitted: 12, stdout_truncated: true },
    },
    { id: "c2", kind: "tool", name: "bash", status: "failed", shell: { exit_code: 0, stdout: "", stderr: "", reason: " timed out " } },
    { id: "c3", kind: "tool", name: "bash", status: "done", shell: { stdout: "no exit code" } },
    { id: "c4", kind: "tool", name: "codemode", status: "failed", children: [{ id: "c4.0", kind: "tool", name: "bash", shell: { exit_code: 2 } }] },
  ] });
  assert.deepEqual(activity.history[0].shell, {
    exitCode: 128, stdout: "", stderr: "fatal: bad\n", stdoutTruncated: true, stderrTruncated: false, stdoutOmitted: 0, stderrOmitted: 12, reason: "",
  });
  assert.equal(activity.history[1].shell.reason, "timed out");
  assert.equal(activity.history[2].shell, null);
  assert.equal(activity.history[3].children[0].shell.exitCode, 2);
  assert.equal(activity.history[3].children[0].shell.stdout, "");
});

function t(key, vars = {}) {
  const messages = {
    chat_approval_waiting_text: "Waiting for approval.",
    chat_approval_denied: "Denied.",
    chat_approval_expired: "Expired.",
    chat_result_empty: "No output.",
    chat_polling_hint: `${vars.name || "Agent"} is working...`,
    chat_agent_name_fallback: "Agent",
  };
  return messages[key] || key;
}

test("taskListHistoryItems builds reusable endpoint-scoped chat items", () => {
  const items = taskListHistoryItems(
    [
      {
        id: "task_2",
        topic_id: "topic_b",
        task: "Second",
        status: "done",
        created_at: "2026-08-14T02:00:00Z",
        started_at: "2026-08-14T02:00:01Z",
        finished_at: "2026-08-14T02:00:03Z",
        result: {
          final: { output: "Done" },
          reasoning: "Checked both sources.",
          plan: { steps: [{ step: "Check", status: "completed" }] },
          activity: {
            history: [{ id: "tool_1", kind: "tool", name: "read_file", status: "done" }],
          },
        },
      },
      {
        id: "task_1",
        topic_id: "topic_b",
        task: "First",
        status: "done",
        created_at: "2026-08-14T01:00:00Z",
        result: { final: { output: "Earlier" } },
      },
    ],
    t,
    {
      endpointRef: "ep_remote",
      agentName: "Momo",
      locale: "en-US",
      now: new Date("2026-08-14T03:00:00Z"),
    }
  );

  assert.deepEqual(
    items.map((item) => item.id),
    ["task_1:user", "task_1:agent", "task_2:user", "task_2:agent"]
  );
  assert.equal(items[2].endpointRef, "ep_remote");
  assert.equal(items[2].topicID, "topic_b");
  assert.equal(items[3].text, "Done");
  assert.equal(items[3].reasoning, "Checked both sources.");
  assert.deepEqual(items[3].plan, {
    steps: [{ step: "Check", status: "completed" }],
  });
  assert.equal(items[3].activity.current.name, "read_file");
});

test("task status helpers and taskAgentText keep runtime semantics", () => {
  assert.equal(normalizeTaskStatus("RUNNING"), "running");
  assert.equal(normalizeTaskStatus("unknown"), "queued");
  assert.equal(isTerminalStatus("done"), true);
  assert.equal(isTerminalStatus("pending"), false);
  assert.equal(
    taskAgentText(
      {
        id: "task_pending",
        status: "running",
      },
      t,
      { agentName: "Momo", pendingText: "Keep the streamed text." }
    ),
    "Keep the streamed text."
  );
  assert.equal(
    taskAgentText({ id: "task_program", status: "done", result: { output: " From the program. " } }, t),
    "From the program."
  );
  assert.equal(taskAgentText({ id: "task_empty", status: "done", result: {} }, t), "No output.");
});

test("finished plan steps with a note become the agent's messages", () => {
  const plan = normalizePlan({
    steps: [
      { step: "read", status: "completed", note: " 6 sections. " },
      { step: "write", status: "completed" },
      { step: "check", status: "in_progress", note: "not yet" },
    ],
  });
  assert.deepEqual(planStepMessages(plan), [{ key: "step:0", text: "6 sections." }]);
  assert.deepEqual(planStepMessages(null), []);
});

test("insights become the agent's messages, from the task result or a stream frame", async () => {
  const { insightMessages, normalizeInsights, taskInsights } = await import("./chat-task-history.js");
  const task = { id: "t", status: "done", result: { insights: [" The timeout is 0. ", "", "Retrying."] } };
  assert.deepEqual(taskInsights(task), ["The timeout is 0.", "Retrying."]);
  assert.deepEqual(insightMessages(taskInsights(task)), [
    { key: "insight:0", text: "The timeout is 0." },
    { key: "insight:1", text: "Retrying." },
  ]);
  assert.equal(taskInsights({ id: "t", result: {} }), null);
  assert.equal(normalizeInsights([" "]), null);
  assert.deepEqual(insightMessages(null), []);
  const [, agent] = taskListHistoryItems([{ ...task, task: "check", created_at: "2026-10-22T00:00:00Z" }], (key) => key);
  assert.deepEqual(agent.insights, ["The timeout is 0.", "Retrying."]);
});

test("a reply awaits until it has words, an error, an approval, or an end", async () => {
  const { taskAwaitingReply } = await import("./chat-task-history.js");
  assert.equal(taskAwaitingReply({ id: "t", status: "running" }), true);
  assert.equal(taskAwaitingReply({ id: "t", status: "queued" }), true);
  assert.equal(taskAwaitingReply({ id: "t", status: "running", result: { final: { output: "hi" } } }), false);
  assert.equal(taskAwaitingReply({ id: "t", status: "running", error: "boom" }), false);
  assert.equal(taskAwaitingReply({ id: "t", status: "done" }), false);
  assert.equal(taskAwaitingReply({ id: "t", status: "pending", approval_request_id: "a" }), false);
});

test("mergeRefreshedHistoryItems adds tasks from another device and keeps older pages", () => {
  const item = (taskId, role, text = "") => ({ id: `${taskId}:${role}`, taskId, role, text });
  const current = [
    item("t0", "user"),
    item("t0", "agent"),
    item("t1", "user"),
    item("t1", "agent", "partial"),
  ];
  const fresh = [
    item("t1", "user"),
    item("t2", "user", "steered from another device"),
    item("t1", "agent", "final"),
  ];
  const merged = mergeRefreshedHistoryItems(current, fresh);
  assert.equal(merged.overlap, true);
  assert.deepEqual(
    merged.items.map((entry) => entry.id),
    ["t0:user", "t0:agent", "t1:user", "t2:user", "t1:agent"]
  );
  assert.equal(merged.items[4].text, "final");
});

test("mergeRefreshedHistoryItems drops static and unconnected items", () => {
  const fresh = [{ id: "t5:user", taskId: "t5", role: "user" }];
  assert.deepEqual(
    mergeRefreshedHistoryItems([{ id: "chat-intro", role: "agent" }], fresh),
    { items: fresh, overlap: false }
  );
  assert.deepEqual(
    mergeRefreshedHistoryItems([{ id: "t1:user", taskId: "t1", role: "user" }], fresh),
    { items: fresh, overlap: false }
  );
});

test("agentLinkMessages lists the Agent Link exchange and drops a pending note once answered", () => {
  const activity = normalizeActivity({ history: [
    { id: "call_1", kind: "tool", name: "agent_send", status: "done", messages: [
      { direction: "sent", peer: "墨墨", text: "what is your name?" },
      { direction: "pending", peer: "墨墨" },
      { direction: "bogus", peer: "墨墨" },
    ] },
    { id: "call_2", kind: "tool", name: "agent_send", status: "done", messages: [
      { direction: "reply", peer: "墨墨", text: "I am 墨墨." },
    ] },
    { id: "call_3", kind: "tool", name: "agent_send", status: "running", messages: [
      { direction: "sent", peer: "Emma", text: "hi" },
      { direction: "pending", peer: "Emma" },
    ] },
  ] });
  const got = agentLinkMessages(activity).map((m) => `${m.direction}:${m.peer}`);
  assert.deepEqual(got, ["sent:墨墨", "reply:墨墨", "sent:Emma", "pending:Emma"]);
});

test("agentLinkMessages includes the sends a codemode script made", () => {
  const activity = normalizeActivity({ history: [
    { id: "cm", kind: "tool", name: "codemode", status: "done", children: [
      { id: "cm.0", kind: "tool", name: "agent_send", status: "done", messages: [
        { direction: "sent", peer: "墨墨", text: "hi" },
        { direction: "reply", peer: "墨墨", text: "hello" },
      ] },
      { id: "cm.1", kind: "tool", name: "agent_send", status: "done", messages: [
        { direction: "sent", peer: "Emma", text: "hi" },
      ] },
    ] },
  ] });
  const got = agentLinkMessages(activity).map((m) => `${m.key}:${m.direction}:${m.peer}`);
  assert.deepEqual(got, ["cm.0:agentlink:0:sent:墨墨", "cm.0:agentlink:1:reply:墨墨", "cm.1:agentlink:0:sent:Emma"]);
});

test("a reload keeps what the page shows for a running task until the task stores it", async () => {
  const { keepLiveTaskState } = await import("./chat-task-history.js");
  const current = [
    { id: "a", role: "agent", taskId: "run", status: "running", awaiting: false, text: "Streaming…", insights: ["Found a bug."] },
    { id: "b", role: "agent", taskId: "old", status: "done", text: "Old reply", insights: ["Old insight."] },
  ];
  const fresh = [
    { id: "run:agent", role: "agent", taskId: "run", status: "running", awaiting: true, text: "Thinking", insights: null },
    { id: "old:agent", role: "agent", taskId: "old", status: "done", text: "Old reply", insights: null },
    { id: "new:agent", role: "agent", taskId: "new", status: "running", awaiting: true, text: "Thinking", insights: null },
  ];
  const [running, finished, other] = keepLiveTaskState(current, fresh);
  assert.deepEqual(running.insights, ["Found a bug."]);
  assert.equal(running.text, "Streaming…");
  assert.equal(running.awaiting, false);
  assert.equal(running.id, "run:agent");
  assert.equal(finished.insights, null);
  assert.equal(other.text, "Thinking");

  // What the task list has wins.
  const [stored] = keepLiveTaskState(current, [{ ...fresh[0], insights: ["Stored."] }]);
  assert.deepEqual(stored.insights, ["Stored."]);
});

test("questions from the task result or a stream frame keep their choices and answer", () => {
  assert.equal(normalizeQuestions(undefined), null);
  assert.equal(normalizeQuestions([{ id: "", text: "x" }, { id: "q", text: " " }]), null);
  const questions = normalizeQuestions([
    {
      id: "q1",
      text: " Which account? ",
      choices_only: true,
      options: [{ label: "Personal", description: "lyric@example.com" }, { label: " " }, { label: "Company" }],
      status: "answered",
      answer: "Company",
      option: 1,
    },
    { id: "q2", text: "Why?", status: "weird" },
  ]);
  assert.deepEqual(questions, [
    {
      id: "q1",
      text: "Which account?",
      choices_only: true,
      options: [
        { label: "Personal", description: "lyric@example.com" },
        { label: "Company", description: "" },
      ],
      status: "answered",
      answer: "Company",
      option: 1,
    },
    { id: "q2", text: "Why?", options: [], choices_only: false, status: "expired", answer: "", option: null },
  ]);

  const item = taskListHistoryItems(
    [{ id: "t1", status: "done", task: "send it", result: { final: { output: "sent" }, questions: [{ id: "q1", text: "Which?", status: "expired" }] } }],
    (key) => key
  ).find((entry) => entry.role === "agent");
  assert.equal(item.questions[0].status, "expired");

  const live = { id: "t2:agent", role: "agent", taskId: "t2", status: "running", questions: [{ id: "q3", text: "Now?", status: "open" }] };
  const [kept] = keepLiveTaskState([live], [{ ...live, questions: null }]);
  assert.equal(kept.questions[0].id, "q3");

  const withWorker = normalizeQuestions([
    {
      id: "qw",
      text: "Allow echo?",
      choices_only: true,
      worker: { id: "worker-2", name: "Curie", name_set: "scientists", name_index: 1, profile_image_index: 3 },
      options: [{ label: "Allow" }],
      status: "open",
    },
  ]);
  assert.deepEqual(withWorker[0].worker, {
    id: "worker-2",
    name: "Curie",
    nameSet: "scientists",
    nameIndex: 1,
    profileImageIndex: 3,
  });
});

test("elevations from the task result or a stream frame keep their exact command", () => {
  assert.equal(normalizeElevations(undefined), null);
  assert.equal(normalizeElevations([{ id: "", command: "ls" }, { id: "e", command: " " }]), null);
  const elevations = normalizeElevations([
    {
      id: "el_1",
      command: " apt-get install -y jq ",
      cwd: "/srv/app",
      host: "box",
      deadline: 1800000120,
      attempt: 2,
      status: "open",
      insecure: "deny",
    },
    { id: "el_2", command: "reboot", deadline: 1800000200, status: "allowed" },
    { id: "el_3", command: "ls", status: "weird" },
  ]);
  assert.deepEqual(elevations, [
    {
      id: "el_1",
      // The command and directory are what the person approves, so neither is trimmed.
      command: " apt-get install -y jq ",
      cwd: "/srv/app",
      host: "box",
      deadline: 1800000120,
      attempt: 2,
      status: "open",
    },
    { id: "el_2", command: "reboot", cwd: "", host: "", deadline: 1800000200, attempt: 0, status: "allowed" },
    { id: "el_3", command: "ls", cwd: "", host: "", deadline: 0, attempt: 0, status: "expired" },
  ]);

  const item = taskListHistoryItems(
    [{ id: "t1", status: "done", task: "install jq", result: { final: { output: "done" }, elevations: [{ id: "el_1", command: "apt-get install -y jq", status: "declined" }] } }],
    (key) => key
  ).find((entry) => entry.role === "agent");
  assert.equal(item.elevations[0].status, "declined");

  const live = { id: "t2:agent", role: "agent", taskId: "t2", status: "running", elevations: [{ id: "el_4", command: "ls", status: "open" }] };
  const [kept] = keepLiveTaskState([live], [{ ...live, elevations: null }]);
  assert.equal(kept.elevations[0].id, "el_4");
});

test("keepHistoryItemIDs keeps the ids of messages sent from the page when their task loads", () => {
  const onScreen = [
    { id: "t0:user", role: "user", taskId: "", text: "earlier" },
    { id: "t0:agent", role: "agent", taskId: "t0", text: "earlier reply" },
    { id: "h-17", role: "user", taskId: "t1", text: "sent here" },
    { id: "h-18", role: "agent", taskId: "t1", text: "the reply", status: "done" },
    { id: "h-19", role: "user", taskId: "", text: "not created yet" },
  ];
  const loaded = [
    { id: "t0:user", role: "user", taskId: "", text: "earlier" },
    { id: "t0:agent", role: "agent", taskId: "t0", text: "earlier reply" },
    { id: "t1:user", role: "user", taskId: "", text: "sent here" },
    { id: "t1:agent", role: "agent", taskId: "t1", text: "the reply", status: "done" },
    { id: "t2:agent", role: "agent", taskId: "t2", text: "from another device" },
  ];
  const cases = [
    { name: "sent here and loaded", current: onScreen, want: ["t0:user", "t0:agent", "h-17", "h-18", "t2:agent"] },
    { name: "nothing on screen", current: [], want: ["t0:user", "t0:agent", "t1:user", "t1:agent", "t2:agent"] },
    { name: "not an array", current: null, want: ["t0:user", "t0:agent", "t1:user", "t1:agent", "t2:agent"] },
  ];
  for (const { name, current, want } of cases) {
    const got = keepHistoryItemIDs(current, loaded);
    assert.deepEqual(got.map((item) => item.id), want, name);
    assert.equal(got[3].text, "the reply", `${name}: the loaded item's content is kept`);
  }
  // An id already used by another loaded item is not taken twice.
  const clash = keepHistoryItemIDs([{ id: "t9:agent", role: "agent", taskId: "t1" }], loaded.concat([{ id: "t9:agent", role: "agent", taskId: "t9" }]));
  assert.deepEqual(clash.map((item) => item.id), ["t0:user", "t0:agent", "t1:user", "t1:agent", "t2:agent", "t9:agent"]);
  assert.deepEqual(keepHistoryItemIDs(onScreen, null), []);
});

test("worker names and historical PIDs survive finished task reload, including nested entries", () => {
  const worker = { id: "worker-1", name: "Milo", processes: [
    { pid: 123, program: "codex", activity_id: "coder" },
    { pid: 456, program: "bash", activity_id: "command" },
  ] };
  const saved = { history: [
    { id: "code", kind: "tool", name: "codemode", status: "done", children: [
      { id: "coder", kind: "tool", name: "coder", status: "done", worker },
    ] },
    { id: "spawn", kind: "tool", name: "spawn", status: "done", worker: { id: "worker-2", name: "Luna" } },
    { id: "old", kind: "tool", name: "coder", status: "done" },
  ] };
  const live = normalizeActivity(saved);
  const reloaded = normalizeActivity(JSON.parse(JSON.stringify(saved)));
  assert.deepEqual(live, reloaded);
  assert.equal(activityWorkerLabel(reloaded.history[0].children[0]), "Milo · codex PID 123 · bash PID 456");
  assert.equal(activityWorkerLabel(reloaded.history[1]), "Luna");
  assert.equal(activityWorkerLabel(reloaded.history[2]), "");
  assert.equal(reloaded.history[0].children[0].worker.id, "worker-1");
  const savedWorker = reloaded.history[0].children[0].worker;
  assert.equal(activityWorkerLabel({ id: "read", name: "read_file", kind: "tool", worker: savedWorker }), "Milo");
  assert.equal(activityWorkerLabel({ id: "command", name: "bash", kind: "tool", worker: savedWorker }), "Milo · bash PID 456");
});

test("worker labels follow the language from the recorded name index, and legacy names", () => {
  const saved = { history: [
    { id: "spawn", kind: "tool", name: "spawn", status: "done", worker: { id: "worker-1", name: "Hazel", name_index: 13, profile_image_index: 4 } },
    { id: "old", kind: "tool", name: "spawn", status: "done", worker: { id: "worker-2", name: "Luna" } },
    { id: "odd", kind: "tool", name: "spawn", status: "done", worker: { id: "w", name: "Custom" } },
  ] };
  const reloaded = normalizeActivity(JSON.parse(JSON.stringify(saved)));
  assert.deepEqual(normalizeActivity(reloaded), reloaded);
  assert.deepEqual(reloaded.history[0].worker, { id: "worker-1", name: "Hazel", nameIndex: 13, profileImageIndex: 4, processes: [] });
  const labels = (lang) => reloaded.history.map((entry) => activityWorkerLabel(entry, lang));
  assert.deepEqual(labels("en"), ["Hazel", "Luna", "Custom"]);
  assert.deepEqual(labels("zh"), ["胡敏", "林悦", "Custom"]);
  assert.deepEqual(labels("ja"), ["山口凛", "鈴木葵", "Custom"]);
  assert.deepEqual(labels(undefined), labels("en"));
});

test("normalizing an already normalized activity keeps each process with its activity", () => {
  const raw = { history: [{ id: "command", kind: "tool", name: "bash", status: "done", worker: {
    id: "worker-1", name: "Milo", processes: [{ pid: 12345, program: "bash", activity_id: "command" }],
  } }] };
  const once = normalizeActivity(raw);
  const twice = normalizeActivity(once);
  assert.equal(activityWorkerLabel(once.history[0]), "Milo · bash PID 12345");
  assert.equal(activityWorkerLabel(twice.history[0]), "Milo · bash PID 12345");
  assert.deepEqual(twice, once);
});

// A running task's activity comes from its stream; a poll in between brings none (the server stores
// it only when the task ends), so the page normalizes what it already shows again. Each subtask
// keeps its own task_id through those polls and its completion, and an entry not given one yet
// gets none.
test("a coder subtask's task_id survives normalizing the shown activity again, per subtask", () => {
  const coder = (id, status) => ({ id, kind: "tool", name: "coder", status, args: { task: `fix ${id}` } });
  const subtask = (id, status, extra = {}) => ({
    id, kind: "subtask", name: id, status, task_id: id, mode: "direct", profile: "default", ...extra,
  });
  const frames = [
    // The coder call started; its subtask has no task_id yet.
    { history: [coder("call-a", "running")] },
    // Its subtask started, and another coder with its own subtask beside it.
    { history: [coder("call-a", "running"), subtask("sub_a", "running"), coder("call-b", "running"), subtask("sub_b", "running")] },
    // A status update: running again, nothing new about the subtasks.
    { history: [coder("call-a", "running"), subtask("sub_a", "running"), coder("call-b", "running"), subtask("sub_b", "running")] },
  ];
  const taskIDs = (activity) => activity.history.map((entry) => [entry.id, entry.taskId]);
  let shown = null;
  for (const frame of frames) {
    shown = normalizeActivity(frame);
    // Polls between stream frames: the shown activity again, as often as they come.
    for (let poll = 0; poll < 3; poll++) {
      const again = normalizeActivity(shown);
      assert.deepEqual(again, shown);
      shown = again;
    }
  }
  assert.deepEqual(taskIDs(shown), [["call-a", ""], ["sub_a", "sub_a"], ["call-b", ""], ["sub_b", "sub_b"]]);
  assert.deepEqual(shown.history.map((entry) => entry.outputKind), ["", "", "", ""]);

  // Before its subtask started, a coder call shows no task_id.
  assert.deepEqual(taskIDs(normalizeActivity(normalizeActivity(frames[0]))), [["call-a", ""]]);

  // Done: each subtask still has its own, with its output kind, normalized once or again.
  const done = { history: [
    coder("call-a", "done"), subtask("sub_a", "done", { output_kind: "text" }),
    coder("call-b", "failed"), subtask("sub_b", "failed", { output_kind: "text", error: "exit 1" }),
  ] };
  for (const activity of [normalizeActivity(done), normalizeActivity(normalizeActivity(done))]) {
    assert.deepEqual(taskIDs(activity), [["call-a", ""], ["sub_a", "sub_a"], ["call-b", ""], ["sub_b", "sub_b"]]);
    assert.deepEqual(activity.history.map((entry) => entry.status), ["done", "done", "failed", "failed"]);
    assert.equal(activity.history[1].outputKind, "text");
    assert.equal(activity.current.taskId, "sub_b");
  }

  // The next coder call (a new task, or after a reset) starts from its own entries: no task_id of
  // the earlier ones carries over to it.
  const next = normalizeActivity(normalizeActivity({ history: [coder("call-c", "running")] }));
  assert.deepEqual(taskIDs(next), [["call-c", ""]]);
  assert.equal(next.current.taskId, "");
});

test("normalizing an already normalized activity keeps every field of its entries", () => {
  const raw = { history: [
    {
      id: "c1", kind: "tool", name: "bash", status: "failed", error: "bash exited with code 1",
      input_updated_by: ["alpha", "beta"],
      shell: { exit_code: 1, stdout: "out\n", stderr: "", stdout_omitted: 7, stderr_truncated: true, reason: "timed out" },
    },
    { id: "code", kind: "tool", name: "codemode", status: "running", children_omitted: 3, children: [
      { id: "code.0", kind: "subtask", name: "sub_c", status: "running", task_id: "sub_c", output_kind: "json" },
    ] },
    { id: "sub_d", kind: "subtask", name: "sub_d", status: "done", task_id: "sub_d", mode: "agent", profile: "long", output_kind: "text" },
  ] };
  const once = normalizeActivity(raw);
  assert.deepEqual(normalizeActivity(once), once);
  assert.deepEqual(normalizeActivity(normalizeActivity(once)), normalizeActivity(JSON.parse(JSON.stringify(raw))));
  assert.equal(once.history[0].shell.exitCode, 1);
  assert.deepEqual(once.history[0].inputUpdatedBy, ["alpha", "beta"]);
  assert.equal(once.history[1].childrenOmitted, 3);
  assert.equal(once.history[1].children[0].taskId, "sub_c");
});

test("worker labels omit invalid PIDs", () => {
  const activity = normalizeActivity({ history: [{ id: "spawn", kind: "tool", worker: {
    id: "worker-1", name: "Milo", processes: [{ pid: 0 }, { pid: -1 }, { pid: "123" }, { pid: 1.5 }],
  } }] });
  assert.equal(activityWorkerLabel(activity.current), "Milo");
});

test("taskWaitingForAnswer follows the open question of a running task", () => {
  const open = { id: "q1", text: "Which?", status: "open" };
  const answered = { ...open, status: "answered", answer: "A" };
  const expired = { ...open, status: "expired" };
  // The question opened: waiting, the first one or a later one.
  assert.equal(taskWaitingForAnswer({ status: "running", questions: [open] }), true);
  assert.equal(taskWaitingForAnswer({ status: "running", questions: [answered, { ...open, id: "q2" }] }), true);
  // Answered or expired: running again.
  assert.equal(taskWaitingForAnswer({ status: "running", questions: [answered] }), false);
  assert.equal(taskWaitingForAnswer({ status: "running", questions: [expired] }), false);
  // The questions the chat holds win over the server's flag polled a moment before.
  assert.equal(taskWaitingForAnswer({ status: "running", questions: [answered], awaitingAnswer: true }), false);
  // A finished task keeps its own status, whatever its last question says.
  for (const status of ["done", "failed", "canceled"]) {
    assert.equal(taskWaitingForAnswer({ status, questions: [open], awaitingAnswer: true }), false, status);
  }
  // Queued work, an approval and a task without questions are not waiting for an answer.
  assert.equal(taskWaitingForAnswer({ status: "queued", awaitingAnswer: true }), false);
  assert.equal(taskWaitingForAnswer({ status: "pending", questions: [open] }), false);
  assert.equal(taskWaitingForAnswer({ status: "running", questions: [] }), false);
  assert.equal(taskWaitingForAnswer({ status: "running" }), false);
  assert.equal(taskWaitingForAnswer(null), false);
  // Without questions (a reload before the stream's), the server's view of the run decides.
  assert.equal(taskWaitingForAnswer({ status: "running", questions: null, awaitingAnswer: true }), true);
  assert.equal(taskWaitingForAnswer({ status: "running", awaiting_answer: true }), true);
});

test("taskListHistoryItems carries a running task's awaiting_answer after a reload", () => {
  const t = (key) => key;
  const [, agent] = taskListHistoryItems(
    [{ id: "task_1", task: "go", status: "running", awaiting_answer: true, created_at: "2026-11-10T09:00:00Z" }],
    t,
    { agentName: "Morph" },
  );
  assert.equal(agent.awaitingAnswer, true);
  assert.equal(taskWaitingForAnswer(agent), true);
  const [, plain] = taskListHistoryItems([{ id: "task_2", task: "go", status: "queued", created_at: "2026-11-10T09:00:00Z" }], t, {});
  assert.equal(plain.awaitingAnswer, false);
  assert.equal(taskWaitingForAnswer(plain), false);
});

test("taskListHistoryItems shows a steered message's reply before the steered task's answer", () => {
  const t = (key) => key;
  const items = taskListHistoryItems(
    [
      { id: "target", task: "write a story", status: "running", created_at: "2026-11-11T09:00:00Z" },
      {
        id: "legacy",
        task: "older steer",
        status: "done",
        steer_target_task_id: "target",
        created_at: "2026-11-11T09:00:30Z",
        result: { final: { output: "👌" } },
      },
      {
        id: "steer",
        task: "make it shorter",
        status: "done",
        steer_target_task_id: "target",
        created_at: "2026-11-11T09:01:00Z",
        result: { final: { output: "Understood, I'll keep it short." }, steer_reply_status: "replied" },
      },
      { id: "pending", task: "and funnier", status: "running", steer_target_task_id: "target", created_at: "2026-11-11T09:02:00Z" },
    ],
    t,
    { agentName: "Morph" },
  );
  assert.deepEqual(
    items.map((item) => item.id),
    ["target:user", "legacy:user", "steer:user", "steer:agent", "pending:user", "pending:agent", "target:agent"],
  );
  assert.equal(items.find((item) => item.id === "steer:agent").text, "Understood, I'll keep it short.");
});

/* ---------- the live snapshot (FT342) ---------- */

// The conversation the rows below are of, and each row saying so.
const TRIP = { endpointRef: "ep1", topicID: "trip" };
const inTrip = (row) => ({ ...row, ...TRIP });

const liveRows = () => [
  { id: "t1:user", role: "user", text: "Where to go?", taskId: "", status: "" },
  { id: "t1:agent", role: "agent", taskId: "t1", status: "done", text: "Try Lisbon." },
  { id: "sent-1", role: "user", text: "And where to stay?", taskId: "t2", status: "", files: [{ name: "map.png", sourceFile: new (class File {})(), bytes: new Uint8Array(2) }] },
  {
    id: "sent-2",
    role: "agent",
    taskId: "t2",
    status: "running",
    awaiting: false,
    text: "Looking at ho",
    insights: ["Found the hotel list."],
    plan: { steps: [{ step: "Search", status: "completed", note: "Three hotels fit." }] },
    approvalBusy: true,
    approvalError: "busy",
    onPress: () => {},
  },
  { id: "sent-3", role: "user", text: "Not yet sent", taskId: "", status: "" },
  { id: "sent-4", role: "agent", taskId: "", status: "queued", awaiting: true, text: "Thinking" },
  { id: "empty", role: "system", text: "Nothing here", taskId: "", status: "" },
].map(inTrip);

test("the live snapshot holds the runs under way: their message and reply, as plain data", async () => {
  const { liveHistoryRows, liveHistorySnapshot } = await import("./chat-task-history.js");
  const rows = liveRows();
  assert.deepEqual(liveHistoryRows(rows, TRIP).map((item) => item.id), ["sent-1", "sent-2"]);
  // The rows themselves, so the same rows are known to be the same snapshot.
  assert.equal(liveHistoryRows(rows, TRIP)[1], rows[3]);

  const snapshot = liveHistorySnapshot(rows, TRIP);
  assert.deepEqual(snapshot.map((item) => item.id), ["sent-1", "sent-2"]);
  // No browser File, no host object, no function; and a copy, not the row.
  assert.deepEqual(snapshot[0].files, [{ name: "map.png", sourceFile: null, bytes: null }]);
  assert.equal("onPress" in snapshot[1], false);
  assert.notEqual(snapshot[1], rows[3]);
  assert.notEqual(snapshot[1].plan, rows[3].plan);
  assert.deepEqual(snapshot[1].plan, rows[3].plan);
  assert.deepEqual(snapshot[1].insights, ["Found the hotel list."]);
  assert.equal(snapshot[1].text, "Looking at ho");
  assert.equal(snapshot[1].status, "running");
  assert.equal(snapshot[1].approvalBusy, false);
  assert.equal(snapshot[1].approvalError, "");
  assert.doesNotThrow(() => JSON.stringify(snapshot));

  // A message the runtime has not taken yet (no task id) is not kept; nor is a finished run.
  assert.deepEqual(liveHistorySnapshot(rows.slice(0, 2).concat(rows.slice(4)), TRIP), []);
  assert.deepEqual(liveHistorySnapshot(undefined, TRIP), []);
});

test("the live snapshot keeps the messages steered into a run under way, with their replies", async () => {
  const { liveHistorySnapshot, withoutLiveHistoryTasks } = await import("./chat-task-history.js");
  const rows = [
    { id: "run:user", role: "user", text: "Write it", taskId: "", status: "" },
    { id: "steer:user", role: "user", text: "Shorter", taskId: "", status: "", steerTargetTaskID: "run" },
    { id: "steer:agent", role: "agent", taskId: "steer", status: "done", steeredInto: "run", text: "Will do." },
    { id: "run:agent", role: "agent", taskId: "run", status: "running", text: "Writing" },
  ].map(inTrip);
  const snapshot = liveHistorySnapshot(rows, TRIP);
  assert.deepEqual(snapshot.map((item) => item.id), ["run:user", "steer:user", "steer:agent", "run:agent"]);
  // The run ended: what was only beside it goes with it.
  assert.deepEqual(withoutLiveHistoryTasks(snapshot, ["run"]), []);
  // Another task ended: nothing changes, and the same array says so.
  assert.equal(withoutLiveHistoryTasks(snapshot, ["other"]), snapshot);
  assert.equal(withoutLiveHistoryTasks(snapshot, []), snapshot);
});

test("the first frame is the finished runs, then the snapshot; a finished run is never replaced by it", async () => {
  const { liveHistorySnapshot, mergeLiveHistoryItems } = await import("./chat-task-history.js");
  const snapshot = liveHistorySnapshot(liveRows(), TRIP);
  const finished = [
    { id: "t1:user", role: "user", text: "Where to go?", taskId: "", status: "" },
    { id: "t1:agent", role: "agent", taskId: "t1", status: "done", text: "Try Lisbon." },
  ];
  const merged = mergeLiveHistoryItems(finished, snapshot);
  assert.deepEqual(merged.map((item) => item.id), ["t1:user", "t1:agent", "sent-1", "sent-2"]);
  assert.equal(merged[3].status, "running");

  // No finished run yet (a new topic): the snapshot alone.
  assert.deepEqual(mergeLiveHistoryItems([], snapshot).map((item) => item.id), ["sent-1", "sent-2"]);
  // No snapshot: the history as it is.
  assert.equal(mergeLiveHistoryItems(finished, []), finished);

  // The task ended meanwhile and the kept history has it: both its rows are the history's.
  const ended = [
    ...finished,
    { id: "t2:user", role: "user", text: "And where to stay?", taskId: "", status: "" },
    { id: "t2:agent", role: "agent", taskId: "t2", status: "done", text: "Stay in Alfama." },
  ];
  const settled = mergeLiveHistoryItems(ended, snapshot);
  assert.equal(settled, ended);
  assert.equal(settled[3].text, "Stay in Alfama.");
});

test("the first frame puts a steered message's reply and its run's answer in their places", async () => {
  const { mergeLiveHistoryItems } = await import("./chat-task-history.js");
  const snapshot = [
    { id: "run:user", role: "user", text: "Write it", taskId: "", status: "" },
    { id: "run:agent", role: "agent", taskId: "run", status: "running", text: "Writing" },
    { id: "steer:user", role: "user", text: "Shorter", taskId: "", status: "", steerTargetTaskID: "run" },
    { id: "steer:agent", role: "agent", taskId: "steer", status: "running", steeredInto: "run", text: "Thinking" },
  ];
  assert.deepEqual(mergeLiveHistoryItems([], snapshot).map((item) => item.id), ["run:user", "steer:user", "steer:agent", "run:agent"]);
});

test("the first frame keeps the conversation's order when a steered message's task ended before the run it went into", async () => {
  const { mergeLiveHistoryItems } = await import("./chat-task-history.js");
  // The kept history holds finished runs only: the steered message's task, not its target.
  const history = [
    { id: "old:user", role: "user", text: "Earlier", taskId: "", status: "" },
    { id: "old:agent", role: "agent", taskId: "old", status: "done", text: "Done." },
    { id: "steer:user", role: "user", text: "Shorter", taskId: "", status: "", steerTargetTaskID: "run" },
    { id: "steer:agent", role: "agent", taskId: "steer", status: "done", steeredInto: "run", text: "Will do." },
  ];
  const order = ["old:user", "old:agent", "run:user", "steer:user", "steer:agent", "run:agent"];
  // The snapshot as the page kept it: the steered exchange inside the run.
  const snapshot = [
    { id: "run:user", role: "user", text: "Write it", taskId: "", status: "" },
    { id: "steer:user", role: "user", text: "Shorter", taskId: "", status: "", steerTargetTaskID: "run" },
    { id: "steer:agent", role: "agent", taskId: "steer", status: "running", steeredInto: "run", text: "Thinking" },
    { id: "run:agent", role: "agent", taskId: "run", status: "running", text: "Writing" },
  ];
  const merged = mergeLiveHistoryItems(history, snapshot);
  assert.deepEqual(merged.map((item) => item.id), order);
  // The finished steered reply is the history's.
  assert.equal(merged[4].text, "Will do.");
  // The snapshot after the steered task left it (it ended): the run's message still goes before
  // the message steered into it.
  assert.deepEqual(mergeLiveHistoryItems(history, [snapshot[0], snapshot[3]]).map((item) => item.id), order);

  // Two runs under way around a finished one keep their sides of it.
  const around = mergeLiveHistoryItems(
    [
      { id: "b:user", role: "user", text: "B", taskId: "", status: "" },
      { id: "b:agent", role: "agent", taskId: "b", status: "done", text: "B done" },
    ],
    [
      { id: "a:user", role: "user", text: "A", taskId: "", status: "" },
      { id: "a:agent", role: "agent", taskId: "a", status: "running", text: "A runs" },
      { id: "b:user", role: "user", text: "B", taskId: "", status: "" },
      { id: "b:agent", role: "agent", taskId: "b", status: "running", text: "B runs" },
      { id: "c:user", role: "user", text: "C", taskId: "", status: "" },
      { id: "c:agent", role: "agent", taskId: "c", status: "running", text: "C runs" },
    ],
  );
  assert.deepEqual(around.map((item) => item.id), ["a:user", "a:agent", "b:user", "b:agent", "c:user", "c:agent"]);
  assert.equal(around[3].text, "B done");
});

test("a snapshot is one conversation's rows: a list that holds two conversations' rows is never kept whole", async () => {
  const { liveHistoryRows, liveHistorySnapshot } = await import("./chat-task-history.js");
  const row = (id, role, taskId, endpointRef, topicID, more = {}) => ({ id, role, taskId, endpointRef, topicID, status: role === "agent" ? "running" : "", text: id, ...more });
  // Topic A's run is still on screen when a message is sent to topic B.
  const screen = [
    row("a:user", "user", "", "ep1", "topic-a"),
    row("a:agent", "agent", "a", "ep1", "topic-a"),
    row("sent-1", "user", "b", "ep1", "topic-b"),
    row("sent-2", "agent", "b", "ep1", "topic-b"),
    // A row that names no topic is of no topic; one of another agent's topic of the same name is not this one's.
    row("x:user", "user", "", "ep1", ""),
    row("x:agent", "agent", "x", "ep1", ""),
    row("y:user", "user", "", "ep2", "topic-b"),
    row("y:agent", "agent", "y", "ep2", "topic-b"),
  ];
  const ids = (conversation) => liveHistorySnapshot(screen, conversation).map((item) => item.id);
  assert.deepEqual(ids({ endpointRef: "ep1", topicID: "topic-b" }), ["sent-1", "sent-2"]);
  assert.deepEqual(ids({ endpointRef: "ep1", topicID: "topic-a" }), ["a:user", "a:agent"]);
  assert.deepEqual(ids({ endpointRef: "ep2", topicID: "topic-b" }), ["y:user", "y:agent"]);
  assert.deepEqual(ids({ endpointRef: "ep1", topicID: "topic-c" }), []);
  // The legacy name of the awareness topic is the same topic.
  assert.deepEqual(
    liveHistoryRows([row("h:user", "user", "", "ep1", "_heartbeat"), row("h:agent", "agent", "h", "ep1", "_heartbeat")], { endpointRef: "ep1", topicID: "_awareness" }).length,
    2,
  );

  // A console without topics: the agent's one conversation, whatever topic its tasks name; another
  // agent's rows are not its own, nor are rows that name no agent.
  assert.deepEqual(ids({ endpointRef: "ep1", topicID: "" }), ["a:user", "a:agent", "sent-1", "sent-2", "x:user", "x:agent"]);
  assert.deepEqual(ids({ endpointRef: "ep2", topicID: "" }), ["y:user", "y:agent"]);
  assert.deepEqual(liveHistorySnapshot([row("n:user", "user", "", "", ""), row("n:agent", "agent", "n", "", "")], { endpointRef: "ep1", topicID: "" }), []);
  // No conversation named: nothing is kept.
  assert.deepEqual(liveHistorySnapshot(screen), []);
  assert.deepEqual(liveHistorySnapshot(screen, { endpointRef: "", topicID: "topic-a" }), []);

  // A message steered into a run is of the run's conversation, and is kept with it.
  const steered = [
    row("run:user", "user", "", "ep1", "topic-a"),
    row("steer:user", "user", "", "ep1", "topic-a", { steerTargetTaskID: "run" }),
    row("steer:agent", "agent", "steer", "ep1", "topic-a", { status: "done", steeredInto: "run" }),
    row("run:agent", "agent", "run", "ep1", "topic-a"),
    row("sent-1", "user", "b", "ep1", "topic-b"),
    row("sent-2", "agent", "b", "ep1", "topic-b"),
  ];
  assert.deepEqual(liveHistorySnapshot(steered, { endpointRef: "ep1", topicID: "topic-a" }).map((item) => item.id), ["run:user", "steer:user", "steer:agent", "run:agent"]);
});

test("the rows the runtime lists name their conversation: the agent they were asked of, the topic of their task", async () => {
  const { liveHistoryRows, taskListHistoryItems } = await import("./chat-task-history.js");
  const items = taskListHistoryItems([{ id: "run", task: "Write it", status: "running", topic_id: "topic-a", created_at: "2026-11-11T09:00:00Z" }], (key) => key, { endpointRef: "ep1" });
  assert.deepEqual(items.map((item) => [item.id, item.endpointRef, item.topicID]), [["run:user", "ep1", "topic-a"], ["run:agent", "ep1", "topic-a"]]);
  assert.equal(liveHistoryRows(items, { endpointRef: "ep1", topicID: "topic-a" }).length, 2);
  assert.equal(liveHistoryRows(items, { endpointRef: "ep1", topicID: "topic-b" }).length, 0);
});

test("the runtime's answer takes out of the snapshot the tasks it shows ended and the ones it no longer has, not one sent since", async () => {
  const { liveHistoryTasksGone, withoutLiveHistoryTasks } = await import("./chat-task-history.js");
  const snapshot = [
    { id: "a:user", role: "user", taskId: "", status: "", text: "A" },
    { id: "a:agent", role: "agent", taskId: "a", status: "running", text: "A runs" },
    { id: "b:user", role: "user", taskId: "", status: "", text: "B" },
    { id: "b:agent", role: "agent", taskId: "b", status: "running", text: "B runs" },
    { id: "sent-1", role: "user", taskId: "c", status: "", text: "C" },
    { id: "sent-2", role: "agent", taskId: "c", status: "queued", text: "C waits" },
  ];
  const sentSince = (taskID) => taskID === "c";
  // `a` still runs, `b` ended, `c` is not listed.
  const answer = [{ id: "a", status: "running" }, { id: "b", status: "done" }];
  assert.deepEqual(liveHistoryTasksGone(snapshot, answer), ["b", "c"]);
  assert.deepEqual(liveHistoryTasksGone(snapshot, answer, sentSince), ["b"]);
  // An answer with no task at all: none of them is under way any more.
  assert.deepEqual(liveHistoryTasksGone(snapshot, []), ["a", "b", "c"]);
  assert.deepEqual(liveHistoryTasksGone(snapshot, [], sentSince), ["a", "b"]);
  assert.deepEqual(withoutLiveHistoryTasks(snapshot, liveHistoryTasksGone(snapshot, [], sentSince)).map((item) => item.id), ["sent-1", "sent-2"]);
  assert.deepEqual(withoutLiveHistoryTasks(snapshot, liveHistoryTasksGone(snapshot, [])), []);
  assert.deepEqual(liveHistoryTasksGone([], answer), []);
});

test("a reload takes from the snapshot what the rows on screen do not have", async () => {
  const { keepLiveTaskState } = await import("./chat-task-history.js");
  const snapshot = [
    { id: "sent-2", role: "agent", taskId: "run", status: "running", awaiting: false, text: "Kept words", insights: ["Kept insight."], plan: { steps: [{ step: "Search", status: "completed", note: "Kept note." }] } },
    { id: "x", role: "agent", taskId: "old", status: "running", awaiting: false, text: "Was running", insights: ["Stale."] },
  ];
  const fresh = [
    { id: "run:agent", role: "agent", taskId: "run", status: "running", awaiting: true, text: "Thinking", insights: null, plan: null },
    { id: "old:agent", role: "agent", taskId: "old", status: "done", text: "Finished", insights: null },
  ];
  // The page was opened again: nothing on screen has the task's live state, the snapshot does.
  const [running, finished] = keepLiveTaskState([], fresh, snapshot);
  assert.deepEqual(running.insights, ["Kept insight."]);
  assert.equal(running.plan.steps[0].note, "Kept note.");
  assert.equal(running.text, "Kept words");
  assert.equal(running.awaiting, false);
  // The runtime says the task ended: the snapshot gives it nothing.
  assert.equal(finished.insights, null);
  assert.equal(finished.text, "Finished");

  // The row on screen is newer than the snapshot, field by field.
  const current = [{ id: "sent-2", role: "agent", taskId: "run", status: "running", awaiting: false, text: "Newer words", insights: ["Newer insight."] }];
  const [mixed] = keepLiveTaskState(current, fresh, snapshot);
  assert.deepEqual(mixed.insights, ["Newer insight."]);
  assert.equal(mixed.text, "Newer words");
  assert.equal(mixed.plan.steps[0].note, "Kept note.");

  // What the task list has wins over both.
  const [stored] = keepLiveTaskState(current, [{ ...fresh[0], insights: ["Stored."] }], snapshot);
  assert.deepEqual(stored.insights, ["Stored."]);
});

test("attachment-only tasks keep their user row with empty text and normalized files", async () => {
  const { taskListHistoryItems } = await import("./chat-task-history.js");
  const rows = taskListHistoryItems(
    [
      {
        id: "task-files",
        task: "",
        status: "done",
        topic_id: "topic-1",
        created_at: "2026-12-01T10:00:00Z",
        finished_at: "2026-12-01T10:00:05Z",
        file_references: [{ dir_name: "file_cache_dir", path: "shared/screenshot.png" }],
        result: { final: { output: "Looks good." } },
      },
      {
        id: "task-synthetic",
        task: "",
        status: "done",
        topic_id: "topic-1",
        created_at: "2026-12-01T10:01:00Z",
        finished_at: "2026-12-01T10:01:02Z",
        result: { final: { output: "Background output." } },
      },
    ],
    (key) => key,
    { endpointRef: "ep_local" },
  );
  assert.deepEqual(
    rows.map((row) => [row.id, row.role, row.text, (row.files ?? []).map((f) => f.name)]),
    [
      ["task-files:user", "user", "", ["screenshot.png"]],
      ["task-files:agent", "agent", "Looks good.", []],
      ["task-synthetic:agent", "agent", "Background output.", []],
    ],
  );
});
