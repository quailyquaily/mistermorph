// An approval being decided stays busy until its request is answered: Approve and Deny take no
// second press meanwhile. Which decisions are under way is the controller's own state
// (`approvalDecisions`, pages/chat/chatController.ts), not a field of the history row, so the
// task's polls (every 1.2 s) and a reload of the conversation, which rewrite the row, leave it be.
import { expect, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } };
const CHAT = "/e/default/chat/topic-1";
const APPROVE = "role:button[Approve]";
const DENY = "role:button[Deny]";

test("Approve and Deny stay disabled while the decision's request is under way, whatever the task's polls answer", async () => {
  const pending = {
    id: "t1",
    task: "Clean the disk",
    topic_id: "topic-1",
    created_at: NOW,
    started_at: NOW,
    status: "pending",
    approval_request_id: "ap-1",
    result: { final: { output: { approval_request_id: "ap-1", message: "Needs your OK" } } },
  };
  let decisions = 0;
  const { app, calls } = await openConsole({
    location: CHAT,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": (request: ApiRequest) => (request.uri?.includes("topic_id=topic-1") ? { body: { items: [pending] } } : { body: { items: [] } }),
      // The task still waits on the approval while the decision travels.
      "GET /proxy:/tasks/t1": { body: pending },
      "GET /proxy:/approvals": {
        body: { items: [{ approval_request_id: "ap-1", status: "pending", tool_name: "bash", reasons: [], tool_params: { cmd: "rm -rf /tmp/cache" } }] },
      },
      // A slow runtime (or a slow network): the decision takes six seconds to be answered.
      "POST /proxy:/approvals/ap-1/approve": () => {
        decisions += 1;
        return { delay: 6000, body: { resumed: true } };
      },
    },
  });
  await app.waitFor(APPROVE);
  await app.waitUntil(() => app.enabled(APPROVE));
  const pollsBefore = calls.filter((call) => call.uri === "/tasks/t1").length;
  await app.press(APPROVE);
  await app.waitUntil(() => decisions === 1);
  // Under way: both buttons are off.
  expect(app.enabled(APPROVE)).toBe(false);
  expect(app.enabled(DENY)).toBe(false);

  // The task's own polling goes on meanwhile (two polls at least in this time).
  await app.wait(3000);
  expect(calls.filter((call) => call.uri === "/tasks/t1").length).toBeGreaterThan(pollsBefore);
  // The decision is still out (it is answered after six seconds): still one request, still busy.
  expect(decisions).toBe(1);
  expect(app.enabled(APPROVE)).toBe(false);
  expect(app.enabled(DENY)).toBe(false);
});
