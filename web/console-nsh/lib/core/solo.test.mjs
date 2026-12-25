import assert from "node:assert/strict";
import test from "node:test";
import { firstTopicsPageWithSolo, isSoloTopicID, liveSoloThreads, soloSourcesOf, soloThreadEnded, soloThreadOf, topicIsWorkThread, topicStartedFromSolo } from "./solo.js";

test("Solo's topic and the threads it started", () => {
  assert.equal(isSoloTopicID(" _solo "), true);
  assert.equal(isSoloTopicID("_solo2"), false);
  assert.equal(topicStartedFromSolo({ started_from: "_solo" }), true);
  assert.equal(topicStartedFromSolo({ started_from: "topic-1" }), false);
  assert.equal(topicStartedFromSolo({ id: "t1" }), false);
  assert.equal(topicIsWorkThread({ started_from: "_solo" }), true);
  assert.equal(topicIsWorkThread({ started_from: "topic-1" }), true);
  assert.equal(topicIsWorkThread({ startedFrom: "topic-2" }), true);
  assert.equal(topicIsWorkThread({ started_from: "   " }), false);
  assert.equal(topicIsWorkThread({ id: "t1" }), false);
});

test("a task's thread record", () => {
  assert.equal(soloThreadOf({ result: { final: { output: "x" } } }), null);
  assert.equal(soloThreadOf({ result: { solo_thread: { topic_id: "t1" } } }), null);
  const card = soloThreadOf({ result: { solo_thread: { kind: "card", topic_id: "t1", task_id: "k1", title: " Build ", workspace: "~/p", state: "bogus" } } });
  assert.deepEqual(card, { kind: "card", topicID: "t1", taskID: "k1", title: "Build", workspace: "~/p", modelProfile: "", state: "running", summary: "", finishedAt: "", continued: false, participants: [], participantsOmitted: 0, avatar: null });
  const profiled = soloThreadOf({ result: { solo_thread: { kind: "card", topic_id: "t1", task_id: "k1", title: "Audit", workspace: "~/p", model_profile: " cheap ", state: "running" } } });
  assert.equal(profiled.modelProfile, "cheap");
  const summary = soloThreadOf({ result: { solo_thread: { kind: "summary", topic_id: "t1", task_id: "k1", state: "failed", summary: "boom", continued: true } } });
  assert.equal(summary.kind, "summary");
  assert.equal(summary.state, "failed");
  assert.equal(summary.continued, true);
  // A history item already read reads the same.
  const reread = soloThreadOf({ soloThread: { topic_id: "t1", task_id: "k1", modelProfile: "fast", state: "done" } });
  assert.equal(reread.state, "done");
  assert.equal(reread.modelProfile, "fast");
  assert.equal(reread.coder, undefined);

  const directCoder = soloThreadOf({ result: { solo_thread: { kind: "card", topic_id: "t2", task_id: "k2", coder: " Claude ", state: "running" } } });
  assert.equal(directCoder.coder, "claude");
  const profileCoder = soloThreadOf({ result: { solo_thread: { kind: "card", topic_id: "t3", task_id: "k3", model_profile: "coder:agy", state: "running" } } });
  assert.equal(profileCoder.coder, "agy");
});

test("a reply's sources: known kinds, once each, in order", () => {
  assert.deepEqual(soloSourcesOf({}), []);
  assert.deepEqual(
    soloSourcesOf({ result: { solo_sources: [{ kind: "topic", id: "t1", label: "A" }, { kind: "bogus" }, { kind: "topic", id: "t1" }, { kind: "memory" }] } }),
    [
      { kind: "topic", id: "t1", label: "A", uses: [] },
      { kind: "memory", id: "", label: "", uses: [] },
    ],
  );
});

test("the threads still running in a history", () => {
  assert.equal(soloThreadEnded("waiting"), false);
  assert.equal(soloThreadEnded("canceled"), true);
  const items = [
    { soloThread: { kind: "card", topicID: "a", state: "running" } },
    { soloThread: { kind: "card", topicID: "b", state: "done" } },
    { soloThread: { kind: "summary", topicID: "c", state: "running" } },
    { soloThread: { kind: "card", topicID: "d", state: "waiting" } },
    { role: "user" },
  ];
  assert.deepEqual(liveSoloThreads(items), ["a", "d"]);
});

test("the kept topics page keeps Solo however old it is", () => {
  const topics = Array.from({ length: 5 }, (_, i) => ({ id: `t${i}` }));
  assert.deepEqual(firstTopicsPageWithSolo([...topics, { id: "_solo" }], 3).map((t) => t.id), ["t0", "t1", "_solo"]);
  assert.deepEqual(firstTopicsPageWithSolo([{ id: "_solo" }, ...topics], 3).map((t) => t.id), ["_solo", "t0", "t1"]);
  assert.deepEqual(firstTopicsPageWithSolo(topics, 3).map((t) => t.id), ["t0", "t1", "t2"]);
  assert.deepEqual(firstTopicsPageWithSolo([...topics, { id: "_solo" }], 10).length, 6);
});
