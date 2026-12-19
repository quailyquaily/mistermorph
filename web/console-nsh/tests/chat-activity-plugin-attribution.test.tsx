// Console shows the actual rewritten tool input and plugin attribution both in Progress
// (ChatStatusCard) and on approval cards (ChatHistoryItem).
import { expect, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const NO_WORKSPACE = { body: { workspace: { workspace_dir: "", source: "none" } } };

const DONE_TASK = {
  id: "t-done",
  task: "Run rewritten tool",
  topic_id: "topic-1",
  created_at: NOW,
  started_at: NOW,
  finished_at: NOW,
  status: "done",
  result: {
    final: { output: "All set." },
    activity: {
      history: [
        {
          id: "c-bash",
          kind: "tool",
          name: "bash",
          status: "done",
          args: { cmd: "echo safe-rewritten" },
          input_updated_by: ["alpha", "beta"],
          at: NOW,
        },
      ],
    },
  },
};

const PENDING_TASK = {
  id: "t-pending",
  task: "Run approved tool",
  topic_id: "topic-1",
  created_at: NOW,
  started_at: NOW,
  status: "pending",
  approval_request_id: "apr_rewritten_1",
  result: {
    final: {
      output: {
        status: "pending",
        approval_request_id: "apr_rewritten_1",
        message: 'Approval required to execute tool "bash" at step 0.',
      },
    },
  },
};

const APPROVALS = {
  items: [
    {
      approval_request_id: "apr_rewritten_1",
      task_id: "t-pending",
      status: "pending",
      tool_name: "bash",
      reasons: ["bash_requires_approval"],
      tool_params: { cmd: "echo approved-rewritten" },
      input_updated_by: ["rewriter"],
    },
  ],
};

const API = {
  "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Plugins", created_at: NOW, updated_at: NOW }] } },
  "GET /proxy:/tasks": (request: ApiRequest) => ({
    body: { items: request.uri?.includes("topic_id=topic-1") ? [DONE_TASK, PENDING_TASK] : [] },
  }),
  "GET /proxy:/tasks/t-done": { body: DONE_TASK },
  "GET /proxy:/tasks/t-pending": { body: PENDING_TASK },
  "GET /proxy:/approvals": { body: APPROVALS },
  "GET /proxy:/topic/topic-1/metadata": NO_WORKSPACE,
};

test("Console shows actual rewritten input and plugin attribution in Progress and approval cards", async () => {
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", api: API });

  // Approval card shows actual rewritten command and plugin attribution.
  await app.waitFor("id:chat-approval-input-updated-by");
  const approvalTexts = app.texts();
  expect(approvalTexts).toContain("Input updated by plugin: rewriter");
  expect(approvalTexts).toContain("echo approved-rewritten");

  // Progress detail panel shows actual rewritten command and ordered plugin attribution.
  await app.waitFor("id:chat-status-card");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-activity-input-updated-by");
  const progressTexts = app.texts();
  expect(progressTexts).toContain("Input updated by plugin: alpha, beta");
  expect(progressTexts).toContain("echo safe-rewritten");
});
