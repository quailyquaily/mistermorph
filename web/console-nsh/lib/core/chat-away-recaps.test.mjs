import assert from "node:assert/strict";
import test from "node:test";
import {
  AWAY_RECAP_ROLE,
  clampAwayRecapQuietMinutes,
  classifyHistoryRecapState,
  normalizeTopicRecaps,
  spliceTopicRecaps,
} from "./chat-away-recaps.js";

test("clampAwayRecapQuietMinutes clamps values to [1, 1440] with default 5", () => {
  assert.equal(clampAwayRecapQuietMinutes(undefined), 5);
  assert.equal(clampAwayRecapQuietMinutes("not-a-number"), 5);
  assert.equal(clampAwayRecapQuietMinutes(0), 1);
  assert.equal(clampAwayRecapQuietMinutes(-10), 1);
  assert.equal(clampAwayRecapQuietMinutes(15), 15);
  assert.equal(clampAwayRecapQuietMinutes(2000), 1440);
});

test("spliceTopicRecaps inserts synthetic recap:<id> after matching task row without mutating inputs", () => {
  const original = [
    { id: "t1:user", role: "user", taskId: "t1", text: "First question" },
    { id: "t1:agent", role: "agent", taskId: "t1", status: "done", text: "First answer" },
    { id: "t2:user", role: "user", taskId: "t2", text: "Second question" },
    { id: "t2:agent", role: "agent", taskId: "t2", status: "done", text: "Second answer" },
  ];
  const snapshot = JSON.stringify(original);
  const recaps = normalizeTopicRecaps([
    {
      id: "recap-1111111111111111",
      topic_id: "topic-a",
      after_task_id: "t1",
      ask: "First question",
      recap: "I answered the first question.",
      created_at: "2026-12-26T10:00:00Z",
    },
    {
      id: "recap-missing",
      topic_id: "topic-a",
      after_task_id: "replaced-task",
      ask: "Gone",
      recap: "Should be omitted.",
      created_at: "2026-12-26T10:05:00Z",
    },
  ]);

  const spliced = spliceTopicRecaps(original, recaps);
  assert.equal(JSON.stringify(original), snapshot, "input items must never be mutated");
  assert.deepEqual(
    spliced.map((item) => item.id),
    ["t1:user", "t1:agent", "recap:recap-1111111111111111", "t2:user", "t2:agent"],
  );
  assert.equal(spliced[2].role, AWAY_RECAP_ROLE);
  assert.equal(spliced[2].ask, "First question");
  assert.equal(spliced[2].text, "I answered the first question.");
});

test("classifyHistoryRecapState distinguishes 1-turn tool-less, tool/multi-turn, running, and blocked", () => {
  const plainOneTurn = [
    { id: "t1:user", role: "user", taskId: "t1", text: "Hello" },
    { id: "t1:agent", role: "agent", taskId: "t1", status: "done", text: "Hi!" },
  ];
  assert.deepEqual(classifyHistoryRecapState(plainOneTurn), {
    streamingOrRunning: false,
    hasTasks: true,
    allQuietCron: false,
    trivial: true,
    userTurns: 1,
    toolSteps: 0,
  });

  const oneTurnWithTool = [
    { id: "t1:user", role: "user", taskId: "t1", text: "Run tests" },
    {
      id: "t1:agent",
      role: "agent",
      taskId: "t1",
      status: "done",
      text: "Passed.",
      activity: { history: [{ kind: "tool", name: "bash" }] },
    },
  ];
  assert.equal(classifyHistoryRecapState(oneTurnWithTool).trivial, false);

  const runningUnblocked = [
    { id: "t1:user", role: "user", taskId: "t1", text: "Run build" },
    { id: "t1:agent", role: "agent", taskId: "t1", status: "running", text: "" },
  ];
  assert.equal(classifyHistoryRecapState(runningUnblocked).streamingOrRunning, true);

  const blockedQuestion = [
    { id: "t1:user", role: "user", taskId: "t1", text: "Deploy" },
    { id: "t1:agent", role: "agent", taskId: "t1", status: "running", awaitingAnswer: true, text: "" },
  ];
  const blockedState = classifyHistoryRecapState(blockedQuestion);
  assert.equal(blockedState.streamingOrRunning, false);
  assert.equal(blockedState.trivial, false);
});
