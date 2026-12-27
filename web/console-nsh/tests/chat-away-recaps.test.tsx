// Console inline away recaps in ChatPage (FT369): trigger on enter/switch and visibility/focus
// regain, GET-once + wantRecapOnSettle while running, 60s per-topic POST throttle when settled or
// blocked, synthetic `recap:<id>` row splicing without mutating history caches, and skipping
// incognito and 1-turn tool-less topics.
import { expect, test } from "nsh/test";
import { resetAwayRecapClientConfig } from "../lib/awayRecapConfig";
import { openConsole, type ApiRequest } from "./harness";

const recapCalls = (calls: ApiRequest[], method?: string) =>
  calls.filter(
    (call) =>
      /^\/topics\/[^/]+\/recaps$/.test(call.path) &&
      (!method || call.method.toUpperCase() === method.toUpperCase()),
  );

test("settled non-trivial topic POSTs once per 60s, renders Recap card with or without Original request, and omits missing anchors", async () => {
  resetAwayRecapClientConfig();
  const topics = [
    { id: "work-1", title: "Auth refactor", created_at: "2026-12-26T10:00:00Z", updated_at: "2026-12-26T10:10:00Z" },
    { id: "plain-1", title: "Quick Q&A", created_at: "2026-12-26T09:00:00Z", updated_at: "2026-12-26T09:01:00Z" },
    { id: "inc-1", title: "Private", incognito: true, created_at: "2026-12-26T09:30:00Z", updated_at: "2026-12-26T09:31:00Z" },
  ];
  let askField = "Refactor the session store";
  const { app, calls } = await openConsole({
    location: "/e/default/chat/work-1",
    clock: true,
    api: {
      "GET /proxy:/topics": { body: { items: topics } },
      "GET /proxy:/tasks": (req) => {
        const topicID = new URLSearchParams((req.uri || "").split("?")[1] || "").get("topic_id");
        if (topicID === "work-1") {
          return {
            body: {
              items: [
                {
                  id: "t2",
                  topic_id: "work-1",
                  task: "Run the migration tests",
                  status: "done",
                  created_at: "2026-12-26T10:05:00Z",
                  finished_at: "2026-12-26T10:06:00Z",
                  result: {
                    final: { output: "Migration tests passed." },
                    activity: { history: [{ id: "a1", kind: "tool", name: "bash", status: "done" }] },
                  },
                },
                {
                  id: "t1",
                  topic_id: "work-1",
                  task: "Refactor the session store",
                  status: "done",
                  created_at: "2026-12-26T10:00:00Z",
                  finished_at: "2026-12-26T10:01:00Z",
                  result: { final: { output: "Updated store." } },
                },
              ],
            },
          };
        }
        if (topicID === "plain-1") {
          return {
            body: {
              items: [
                {
                  id: "p1",
                  topic_id: "plain-1",
                  task: "What is 2 + 2?",
                  status: "done",
                  created_at: "2026-12-26T09:00:00Z",
                  finished_at: "2026-12-26T09:00:05Z",
                  result: { final: { output: "4." } },
                },
              ],
            },
          };
        }
        return {
          body: {
            items: [
              {
                id: "i1",
                topic_id: "inc-1",
                task: "Secret check",
                status: "done",
                created_at: "2026-12-26T09:30:00Z",
                finished_at: "2026-12-26T09:30:10Z",
                result: {
                  final: { output: "Done." },
                  activity: { history: [{ id: "a2", kind: "tool", name: "bash", status: "done" }] },
                },
              },
            ],
          },
        };
      },
      "POST /topics/work-1/recaps": () => ({
        body: {
          enabled: true,
          quiet_minutes: 5,
          status: "generated",
          recaps: [
            {
              id: "recap-work1t2",
              topic_id: "work-1",
              after_task_id: "t2",
              ask: askField,
              recap: "I refactored the session store and verified the migration tests.",
              created_at: "2026-12-26T10:15:00Z",
            },
            {
              id: "recap-orphan",
              topic_id: "work-1",
              after_task_id: "deleted-task",
              ask: "Orphaned",
              recap: "This orphaned recap must never render.",
              created_at: "2026-12-26T10:16:00Z",
            },
          ],
        },
      }),
    },
  });

  await app.clock!.runFor(500);
  await app.waitFor("id:chat-away-recap-card");
  expect(app.count("id:chat-away-recap-card")).toBe(1);
  expect(app.count("text:Recap")).toBe(1);
  expect(app.count("text:Original request: Refactor the session store")).toBe(1);
  expect(app.count("text:I refactored the session store and verified the migration tests.")).toBe(1);
  expect(app.count("text:This orphaned recap must never render.")).toBe(0);
  expect(recapCalls(calls, "POST").length).toBe(1);

  // Regaining focus within 60s is throttled (no second POST).
  await app.host.send("morph.visibility", { visible: true, focused: false });
  await app.clock!.runFor(10_000);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.clock!.runFor(300);
  expect(recapCalls(calls, "POST").length).toBe(1);

  // After >= 60s away, regaining focus triggers POST again; empty ask hides "Original request:".
  askField = "";
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.clock!.runFor(61_000);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.clock!.runFor(500);
  expect(recapCalls(calls, "POST").length).toBe(2);
  expect(app.count("id:chat-away-recap-ask")).toBe(0);
  expect(app.count("text:I refactored the session store and verified the migration tests.")).toBe(1);

  // Switching to 1-turn tool-less topic and incognito topic makes zero recap POSTs.
  await app.press("text:Quick Q&A");
  await app.clock!.runFor(500);
  await app.waitFor("text:What is 2 + 2?");
  expect(app.count("id:chat-away-recap-card")).toBe(0);
  expect(calls.some((call) => call.method.toUpperCase() === "POST" && call.path === "/topics/plain-1/recaps")).toBe(false);

  await app.press("text:Private");
  await app.clock!.runFor(500);
  await app.waitFor("text:Secret check");
  expect(app.count("id:chat-away-recap-card")).toBe(0);
  expect(calls.some((call) => call.path === "/topics/inc-1/recaps")).toBe(false);
});

test("running topic GETs existing recaps once and POSTs on settle (wantRecapOnSettle)", async () => {
  resetAwayRecapClientConfig();
  let taskStatus = "running";
  const { app, calls } = await openConsole({
    location: "/e/default/chat/run-topic",
    clock: true,
    api: {
      "GET /proxy:/topics": {
        body: {
          items: [{ id: "run-topic", title: "Live deploy", created_at: "2026-12-26T11:00:00Z", updated_at: "2026-12-26T11:05:00Z" }],
        },
      },
      "GET /proxy:/tasks": () => ({
        body: {
          items: [
            {
              id: "r2",
              topic_id: "run-topic",
              task: "Deploy canary",
              status: taskStatus,
              created_at: "2026-12-26T11:05:00Z",
              started_at: "2026-12-26T11:05:01Z",
              ...(taskStatus === "done"
                ? {
                    finished_at: "2026-12-26T11:06:00Z",
                    result: {
                      final: { output: "Canary healthy." },
                      activity: { history: [{ id: "act-2", kind: "tool", name: "bash", status: "done" }] },
                    },
                  }
                : {}),
            },
            {
              id: "r1",
              topic_id: "run-topic",
              task: "Prepare release bundle",
              status: "done",
              created_at: "2026-12-26T11:00:00Z",
              finished_at: "2026-12-26T11:01:00Z",
              result: {
                final: { output: "Bundle ready." },
                activity: { history: [{ id: "act-1", kind: "tool", name: "bash", status: "done" }] },
              },
            },
          ],
        },
      }),
      "GET /proxy:/tasks/r2": () => ({
        body: {
          id: "r2",
          topic_id: "run-topic",
          task: "Deploy canary",
          status: taskStatus,
          created_at: "2026-12-26T11:05:00Z",
          started_at: "2026-12-26T11:05:01Z",
          ...(taskStatus === "done"
            ? {
                finished_at: "2026-12-26T11:06:00Z",
                result: {
                  final: { output: "Canary healthy." },
                  activity: { history: [{ id: "act-2", kind: "tool", name: "bash", status: "done" }] },
                },
              }
            : {}),
        },
      }),
      "GET /topics/run-topic/recaps": {
        body: {
          enabled: true,
          quiet_minutes: 5,
          recaps: [
            {
              id: "recap-r1",
              topic_id: "run-topic",
              after_task_id: "r1",
              ask: "Prepare release bundle",
              recap: "I built and verified the release bundle.",
              created_at: "2026-12-26T11:04:00Z",
            },
          ],
        },
      },
      "POST /topics/run-topic/recaps": {
        body: {
          enabled: true,
          quiet_minutes: 5,
          status: "generated",
          recaps: [
            {
              id: "recap-r1",
              topic_id: "run-topic",
              after_task_id: "r1",
              ask: "Prepare release bundle",
              recap: "I built and verified the release bundle.",
              created_at: "2026-12-26T11:04:00Z",
            },
            {
              id: "recap-r2",
              topic_id: "run-topic",
              after_task_id: "r2",
              ask: "Prepare release bundle",
              recap: "I deployed the canary release and confirmed health checks passed.",
              created_at: "2026-12-26T11:12:00Z",
            },
          ],
        },
      },
    },
  });

  await app.clock!.runFor(600);
  // While r2 is running: GET once, render existing recap for r1, zero POSTs.
  expect(recapCalls(calls, "GET").length).toBe(1);
  expect(recapCalls(calls, "POST").length).toBe(0);
  expect(app.count("text:I built and verified the release bundle.")).toBe(1);

  // Task r2 settles -> wantRecapOnSettle triggers POST and renders new recap after r2.
  taskStatus = "done";
  await app.clock!.runFor(4_000);
  await app.waitFor("text:I deployed the canary release and confirmed health checks passed.");
  expect(recapCalls(calls, "POST").length).toBe(1);
  expect(app.count("id:chat-away-recap-card")).toBe(2);
});

test("POST returning busy re-arms settle check while strictly obeying the 60s per-topic POST cap", async () => {
  resetAwayRecapClientConfig();
  let firstPostSeen = false;
  let serverBusy = true;
  let includeFinishedTaskInHistory = false;
  const { app, calls } = await openConsole({
    location: "/e/default/chat/busy-cap",
    clock: true,
    api: {
      "GET /proxy:/topics": {
        body: {
          items: [{ id: "busy-cap", title: "Busy throttle test", created_at: "2026-12-26T12:00:00Z", updated_at: "2026-12-26T12:05:00Z" }],
        },
      },
      "GET /proxy:/topics/activity": () => ({
        body: {
          topics: !firstPostSeen
            ? [{ id: "busy-cap", status: "", running: 0, pending: 0 }]
            : serverBusy
              ? [{ id: "busy-cap", status: "running", running: 1, pending: 0 }]
              : [{ id: "busy-cap", status: "", running: 0, pending: 0, latest_done_task_id: "b2", latest_done_at: "2026-12-26T12:06:00Z" }],
        },
      }),
      "GET /proxy:/tasks": () => ({
        body: {
          items: [
            ...(includeFinishedTaskInHistory
              ? [
                  {
                    id: "b2",
                    topic_id: "busy-cap",
                    task: "Verify rollout",
                    status: "done",
                    created_at: "2026-12-26T12:05:00Z",
                    finished_at: "2026-12-26T12:06:00Z",
                    result: {
                      final: { output: "Rollout verified." },
                      activity: { history: [{ id: "ba2", kind: "tool", name: "bash", status: "done" }] },
                    },
                  },
                ]
              : []),
            {
              id: "b1",
              topic_id: "busy-cap",
              task: "Build rollout",
              status: "done",
              created_at: "2026-12-26T12:00:00Z",
              finished_at: "2026-12-26T12:01:00Z",
              result: {
                final: { output: "Built." },
                activity: { history: [{ id: "ba1", kind: "tool", name: "bash", status: "done" }] },
              },
            },
          ],
        },
      }),
      "POST /topics/busy-cap/recaps": () => {
        firstPostSeen = true;
        return serverBusy
          ? {
              body: {
                enabled: true,
                quiet_minutes: 5,
                status: "skipped",
                reason: "busy",
                recaps: [],
              },
            }
          : {
              body: {
                enabled: true,
                quiet_minutes: 5,
                status: "generated",
                recaps: [
                  {
                    id: "recap-b2",
                    topic_id: "busy-cap",
                    after_task_id: "b2",
                    ask: "Build rollout",
                    recap: "I built and verified the rollout.",
                    created_at: "2026-12-26T12:12:00Z",
                  },
                ],
              },
            };
      },
    },
  });

  // First POST fires at t ~ 0 and receives { status: "skipped", reason: "busy" }, arming wantRecapOnSettle.
  await app.clock!.runFor(600);
  expect(recapCalls(calls, "POST").length).toBe(1);

  // Task settles at t ~ 10s (well within 60s of the first POST).
  await app.clock!.runFor(9_400);
  serverBusy = false;
  includeFinishedTaskInHistory = true;
  await app.host.send("morph.visibility", { visible: true, focused: false });
  await app.clock!.runFor(200);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.clock!.runFor(6_000);

  // At t ~ 16s (< 60s): MUST NEVER exceed 1 POST inside any 60s window!
  expect(recapCalls(calls, "POST").length).toBe(1);

  // Advance past the 60s throttle window: deferred settle timer fires cleanly once 60s has elapsed.
  await app.clock!.runFor(50_000);
  await app.waitFor("text:I built and verified the rollout.");
  expect(recapCalls(calls, "POST").length).toBe(2);
});
