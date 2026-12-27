// Solo "While you were away" digest banner (FT369): zero-LLM digest shown at the top of
// SoloDashboard after returning from >= quiet_minutes away when work threads or non-quiet
// scheduled jobs transitioned to Wait-for-you (pending / awaiting_answer / unviewed done / failed).
import { expect, test } from "nsh/test";
import { approving, asking, idle, jobTopic, lastURL, openSoloWork, poll, running, settle, thread, world } from "./soloWorkStub";

test("Solo away banner stays hidden after short absence, respects configured quiet_minutes, shows counts + 1-tap links + dismiss, zero LLM", async () => {
  const w = world({
    topics: [
      thread("th-ask", "Database migration", 10),
      thread("th-already", "Already waiting", 20),
      jobTopic("nightly", "Nightly sync", 15),
    ],
    activity: [
      running("th-ask"),
      approving("th-already"),
      running("_cron_nightly", { cron_running: 1 }),
    ],
    runs: [{ id: "nightly", run_id: "run-1", state: "running", started_at: new Date().toISOString() }],
  });

  const { app, calls } = await openSoloWork(w, {
    api: {
      "GET /topics/_solo/recaps": {
        body: { enabled: true, quiet_minutes: 3, recaps: [] },
      },
    },
  });
  await app.waitFor("id:chat-solo-dashboard");
  expect(app.count("id:solo-away-banner")).toBe(0);

  // Away for only 2 minutes (< configured 3m quiet_minutes) -> no banner.
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.clock!.runFor(2 * 60_000);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await settle(app);
  expect(app.count("id:solo-away-banner")).toBe(0);

  // Away for >= 3 minutes (configured quiet_minutes = 3, < default 5m so proves configured threshold!):
  // - th-ask transitions from running -> awaiting_answer (counted)
  // - th-already was ALREADY waiting before leaving (not counted)
  // - nightly job transitions from running -> failed (counted)
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.clock!.runFor(3 * 60_000 + 5_000);

  w.activity = [asking("th-ask"), approving("th-already"), idle("_cron_nightly")];
  w.runs = [];
  w.finished = [{ id: "nightly", run_id: "run-1", status: "failed" }];

  await app.host.send("morph.visibility", { visible: true, focused: true });
  await poll(app);

  await app.waitFor("id:solo-away-banner");
  expect(app.count("text:While you were away")).toBe(1);
  expect(app.count("text:2 waiting for you")).toBe(1);
  expect(app.count("id:solo-away-link-th-ask")).toBe(1);
  expect(app.count("id:solo-away-link-_cron_nightly")).toBe(1);
  expect(app.count("id:solo-away-link-th-already")).toBe(0);

  // 1-tap link navigates directly to the work thread.
  await app.press("id:solo-away-link-th-ask");
  await settle(app);
  expect(lastURL(app)).toBe("/e/default/chat/th-ask");

  // Dismiss closes the banner cleanly.
  await app.press("id:solo-away-banner-dismiss");
  await settle(app, 200);
  expect(app.count("id:solo-away-banner")).toBe(0);

  // Zero LLM / recap POSTs triggered for Solo's 1-turn stub + Solo away digest.
  expect(calls.filter((call) => call.method.toUpperCase() === "POST" && call.path.includes("/recaps")).length).toBe(0);
});

test("Solo away banner falls back to 5m threshold when server does not expose quiet_minutes and triggers after leaving Solo route", async () => {
  const w = world({
    topics: [thread("th-done", "Weekly summary", 10)],
    activity: [running("th-done")],
  });

  const { app } = await openSoloWork(w);
  await app.waitFor("id:chat-solo-dashboard");

  // Navigate away from Solo to Contacts (< 5m -> no banner; >= 5m -> banner on return!).
  await app.press("text:Contacts");
  await settle(app);
  await app.clock!.runFor(5 * 60_000 + 5_000);
  w.activity = [idle("th-done", "task-done-1", 0)];

  await app.press("text:Solo");
  await poll(app);
  await app.waitFor("id:solo-away-banner");
  expect(app.count("text:1 waiting for you")).toBe(1);
  expect(app.count("id:solo-away-link-th-done")).toBe(1);
});

test("Solo away banner requires actual failed evidence, ignores post-return completions, and exposes direct links for >4 items", async () => {
  const w = world({
    topics: [
      thread("th-canceled", "Canceled run", 10),
      thread("th-failed", "Broken migration", 11),
      thread("th-post-return", "Finishes after return", 12),
      thread("th-extra-1", "Extra thread 1", 13),
      thread("th-extra-2", "Extra thread 2", 14),
      thread("th-extra-3", "Extra thread 3", 15),
      jobTopic("sync-job", "Hourly sync", 16),
    ],
    activity: [
      running("th-canceled"),
      running("th-failed"),
      running("th-post-return"),
      running("th-extra-1"),
      running("th-extra-2"),
      running("th-extra-3"),
      running("_cron_sync-job", { cron_running: 1 }),
    ],
    runs: [{ id: "sync-job", run_id: "run-sync-1", state: "running", started_at: new Date().toISOString() }],
  });

  let threadTaskStatus: Record<string, string> = {};
  const { app } = await openSoloWork(w, {
    api: {
      "GET /proxy:/tasks": (req) => {
        const id = /topic_id=([^&]+)/.exec(req.uri || "")?.[1] || "";
        const st = threadTaskStatus[id] || "done";
        return {
          body: {
            items: id
              ? [
                  {
                    id: `t-${id}`,
                    task: `ask ${id}`,
                    topic_id: id,
                    status: st,
                    created_at: new Date(Date.now() - 60_000).toISOString(),
                    finished_at: new Date(Date.now() - 30_000).toISOString(),
                    ...(st === "failed" ? { error: "migration failed" } : { result: { final: { output: "ok" } } }),
                  },
                ]
              : [],
          },
        };
      },
    },
  });
  await app.waitFor("id:chat-solo-dashboard");

  // Step 1: Go away >= 5m, return while th-post-return is STILL running and th-canceled settled to "" (canceled, not failed):
  // -> neither th-canceled nor th-post-return triggers the banner;
  //    AND when th-post-return finishes AFTER return, the away banner STILL does not appear!
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.clock!.runFor(5 * 60_000 + 5_000);

  threadTaskStatus = { "th-canceled": "canceled" };
  w.activity = [
    idle("th-canceled"),
    running("th-failed"),
    running("th-post-return"),
    running("th-extra-1"),
    running("th-extra-2"),
    running("th-extra-3"),
    running("_cron_sync-job", { cron_running: 1 }),
  ];

  await app.host.send("morph.visibility", { visible: true, focused: true });
  await poll(app);
  expect(app.count("id:solo-away-banner")).toBe(0);

  // Now th-post-return finishes AFTER the user has already returned to Solo -> must NOT trigger away banner!
  w.activity = [
    idle("th-canceled"),
    running("th-failed"),
    asking("th-post-return"),
    running("th-extra-1"),
    running("th-extra-2"),
    running("th-extra-3"),
    running("_cron_sync-job", { cron_running: 1 }),
  ];
  await poll(app);
  expect(app.count("id:solo-away-banner")).toBe(0);

  // Step 2: Go away again >= 5m; while away:
  // - th-failed settles to "" WITH actual failed task status in GET /tasks (counted as failed)
  // - th-extra-1..3 transition to approval/answer/done (counted)
  // - sync-job transitions to failed (counted -> 5 items total, > 4!)
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.clock!.runFor(5 * 60_000 + 5_000);

  threadTaskStatus = { "th-canceled": "canceled", "th-failed": "failed" };
  w.activity = [
    idle("th-canceled"),
    idle("th-failed"),
    asking("th-post-return"), // was ALREADY asking before leaving on Step 2 -> not counted!
    approving("th-extra-1"),
    asking("th-extra-2"),
    idle("th-extra-3", "done-extra-3", 0),
    idle("_cron_sync-job"),
  ];
  w.runs = [];
  w.finished = [{ id: "sync-job", run_id: "run-sync-1", status: "failed" }];

  await app.host.send("morph.visibility", { visible: true, focused: true });
  await poll(app);

  await app.waitFor("id:solo-away-banner");
  expect(app.count("text:5 waiting for you")).toBe(1);
  // Every one of the 5 affected items (4 threads + 1 job) has a direct 1-tap link, and neither th-canceled nor pre-waiting th-post-return is listed.
  expect(app.count("id:solo-away-link-th-failed")).toBe(1);
  expect(app.count("id:solo-away-link-th-extra-1")).toBe(1);
  expect(app.count("id:solo-away-link-th-extra-2")).toBe(1);
  expect(app.count("id:solo-away-link-th-extra-3")).toBe(1);
  expect(app.count("id:solo-away-link-_cron_sync-job")).toBe(1);
  expect(app.count("id:solo-away-link-th-canceled")).toBe(0);
  expect(app.count("id:solo-away-link-th-post-return")).toBe(0);
});

test("phone Solo tracks lastSoloSeenAt before the SoloDashboard sheet is ever mounted, and excludes transitions occurring after returnedAt during a slow return refresh", async () => {
  const w = world({
    topics: [
      thread("th-mobile-ask", "Mobile migration", 10),
      thread("th-mobile-pre", "Already waiting on phone", 20),
      thread("th-during-refresh", "Finishes during slow refresh", 12),
      jobTopic("mobile-job", "Mobile sync", 15),
    ],
    activity: [
      running("th-mobile-ask"),
      approving("th-mobile-pre"),
      running("th-during-refresh"),
      running("_cron_mobile-job", { cron_running: 1 }),
    ],
    runs: [{ id: "mobile-job", run_id: "mrun-1", state: "running", started_at: new Date().toISOString() }],
  });

  const t0 = Date.now();
  const { app } = await openSoloWork(w, { width: 390, height: 844, platform: "android" });
  await app.waitFor("label:Solo dashboard");
  // On a phone, SoloDashboard is inside a sheet and MUST NOT be mounted before pressing the button.
  expect(app.count("id:chat-solo-dashboard")).toBe(0);

  // Background the phone app for >= 5m without ever opening the SoloDashboard sheet!
  await app.setLifecycle("background");
  await app.clock!.runFor(5 * 60_000 + 5_000);

  // Slow the return refresh by 2.5s; th-mobile-ask and mobile-job finished BEFORE return (returnedAt - 30s),
  // while th-during-refresh finishes 1.5s AFTER return (returnedAt + 1.5s) while the 2.5s return refresh is in flight!
  const approxReturnedAt = t0 + 800 + 5 * 60_000 + 5_000;
  const beforeReturnISO = new Date(approxReturnedAt - 30_000).toISOString();
  const afterReturnISO = new Date(approxReturnedAt + 1_500).toISOString();
  w.topics = [
    thread("th-mobile-ask", "Mobile migration", 10, { updated_at: beforeReturnISO }),
    thread("th-mobile-pre", "Already waiting on phone", 20),
    thread("th-during-refresh", "Finishes during slow refresh", 12, { updated_at: afterReturnISO }),
    jobTopic("mobile-job", "Mobile sync", 15, { updated_at: beforeReturnISO }),
  ];
  w.activity = [
    asking("th-mobile-ask"),
    approving("th-mobile-pre"),
    { ...idle("th-during-refresh"), latest_done_task_id: "late-done-1", latest_done_at: afterReturnISO },
    idle("_cron_mobile-job"),
  ];
  w.runs = [];
  w.finished = [{ id: "mobile-job", run_id: "mrun-1", status: "failed" }];
  w.slow.set("/topics/activity", 2500);
  w.slow.set("/topics", 2500);

  // User brings the phone app back to the foreground at returnedAt; let the slow 2.5s return refresh finish before ever opening the sheet.
  await app.setLifecycle("active");
  await poll(app);
  expect(app.count("id:chat-solo-dashboard")).toBe(0);
  await app.press("label:Solo dashboard");
  await settle(app);

  await app.waitFor("id:solo-away-banner");
  expect(app.count("text:2 waiting for you")).toBe(1);
  expect(app.count("id:solo-away-link-th-mobile-ask")).toBe(1);
  expect(app.count("id:solo-away-link-_cron_mobile-job")).toBe(1);
  expect(app.count("id:solo-away-link-th-mobile-pre")).toBe(0);
  expect(app.count("id:solo-away-link-th-during-refresh")).toBe(0);
});
