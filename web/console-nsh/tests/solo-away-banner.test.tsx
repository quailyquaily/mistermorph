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
