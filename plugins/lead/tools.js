// @ts-check
// The Lead's tools. A tool has no `host.topics`: it writes down what is wanted in the shared
// state, and the background service (service.js) starts the conversation, reads the excerpt or
// stops the worker. lead_spawn, lead_read and lead_stop wait a short while for the service's
// answer so that the Lead gets it in the same call.
//
// What is not here, on purpose:
// - no tool answers a worker's question or approval (there is no lead_answer): a waiting worker
//   is the owner's to answer, in that worker's conversation;
// - no tool confirms the plan, raises the budget, or runs a command: those are the owner's
//   clicks on the Lead page. While the budget pause holds, lead_end is refused too: ending a
//   paused operation is the owner's decision.

/** @typedef {import("../../assets/schema/morph-plugin-tools").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-tools").ToolDefinition} ToolDefinition */
/** @typedef {import("../../assets/schema/morph-plugin-tools").ToolExecuteRequest} ToolExecuteRequest */

import * as lead from "./lib/lead.js";

const CHILD_ARG = { type: "string", description: 'The worker: "#1", "2", or its session id.' };
const WAIT_ARG = { type: "integer", minimum: 0, maximum: 30000, description: "How long to wait for the background service, in milliseconds. Default 15000." };

/** @type {ToolDefinition[]} */
export const tools = [
  {
    name: "lead_start",
    description:
      "Makes this conversation a Lead: a coordinator that plans, hands work to worker conversations and reads their reports, and that cannot change files itself (write_file and edit_file are refused, shell commands must be read-only). Returns the operation and its Standing Orders. First run `echo $MISTERMORPH_SESSION_ID` and pass its output as `session`.",
    schema: {
      type: "object",
      properties: {
        session: { type: "string", description: "This conversation's key, the output of `echo $MISTERMORPH_SESSION_ID` (for example console:abc123). Worker reports are delivered to it." },
        title: { type: "string", description: "A short name for the operation." },
        budget_usd: { type: "number", minimum: 0, description: "Budget of the Lead and all its workers, in USD. 0: no limit. Default: the plugin's setting (20)." },
        formation: { type: "string", enum: lead.FORMATIONS, description: "pincer: workers in parallel, one per area. relay: one after another in the same folder. race: several workers on the same brief. Default pincer." },
        fix_ci: { type: "boolean", description: "Send a worker the failed checks of its pull request, three times at most. Default: the plugin's setting (on)." },
      },
      additionalProperties: false,
    },
  },
  {
    name: "lead_plan",
    description:
      "Proposes the plan of the operation during the briefing: the areas to work on, each with a brief and, when there is one, the test command that proves it (the objective). The owner sees it on the Lead page and confirms it there; no tool can. Replaces the plan the page's scan proposed.",
    schema: {
      type: "object",
      required: ["areas"],
      properties: {
        areas: {
          type: "array",
          minItems: 1,
          maxItems: 24,
          items: {
            type: "object",
            required: ["name"],
            properties: {
              name: { type: "string", description: "The area: a package or a folder, for example internal/api." },
              brief: { type: "string", description: "What is to be done there." },
              objective_cmd: { type: "string", description: "The test command that proves the area's work, for example `go test ./internal/api/...`." },
              objective_dir: { type: "string", description: "The folder to run it in, relative to the workspace. Default `.`. No `..`." },
            },
            additionalProperties: false,
          },
        },
        formation: { type: "string", enum: lead.FORMATIONS },
      },
      additionalProperties: false,
    },
  },
  {
    name: "lead_spawn",
    description:
      "Starts a worker conversation (#1, #2, …) with a brief, in a Git worktree of its own. Returns a reference (number and session id), never the worker's transcript: its stop is reported to you, and lead_read gives an excerpt. An engineer changes code; a reviewer is paired with a different backend from Engineer #1's unless you name one. Refused until the owner has confirmed the plan, and while the budget pause holds.",
    schema: {
      type: "object",
      required: ["brief"],
      properties: {
        brief: { type: "string", description: "The whole task: the worker sees nothing of this conversation." },
        area: { type: "string", description: "The area the worker owns (a package or folder), so that workers do not collide." },
        kind: { type: "string", enum: lead.KINDS, description: "Default engineer." },
        title: { type: "string", description: "Short title. Default: the brief's first line." },
        coder: { type: "string", enum: lead.CODERS, description: "Run the worker in this coding CLI instead of the agent's engine." },
        model_profile: { type: "string", description: "LLM profile for a worker on the agent's engine. Not with `coder`." },
        role: { type: "string", description: "A role for the worker: a native role id, or a plugin's as plugin:<plugin>/<role>." },
        formation: { type: "string", enum: lead.FORMATIONS, description: "Default: the operation's formation." },
        count: { type: "integer", minimum: 1, maximum: lead.LIMITS.raceMax, description: "race only: how many workers get this brief. Default 2." },
        after: { type: "string", description: 'relay only: the worker to follow, for example "#1". Default: the last engineer.' },
        wait_ms: WAIT_ARG,
      },
      additionalProperties: false,
    },
  },
  {
    name: "lead_read",
    description: "Reads a bounded excerpt of a worker's conversation (newest last; default 20 messages, at most 100, long messages cut). Use it when a report is not enough; do not copy whole transcripts into this conversation.",
    schema: {
      type: "object",
      required: ["child"],
      properties: { child: CHILD_ARG, limit: { type: "integer", minimum: 1, maximum: lead.LIMITS.readMax }, wait_ms: WAIT_ARG },
      additionalProperties: false,
    },
  },
  {
    name: "lead_status",
    description: "The operation's board: the Standing Orders, the plan, every worker with its state, backend, cost and CI tries, what waits for the owner (Needs you), the spend against the budget, and the last debrief.",
    schema: { type: "object", properties: {}, additionalProperties: false },
  },
  {
    name: "lead_stop",
    description: "Stops a worker's running turn.",
    schema: { type: "object", required: ["child"], properties: { child: CHILD_ARG, wait_ms: WAIT_ARG }, additionalProperties: false },
  },
  {
    name: "lead_debrief",
    description:
      "Asks for the debrief: the objectives' test commands are run in the workspace (or in one worker's worktree) and only their exit codes decide whether the operation is won. Returns the last results at once; the new ones arrive with a report. Commands the owner confirmed run by themselves after this turn; otherwise the owner runs the debrief from the Lead page.",
    schema: { type: "object", properties: { child: { type: "string", description: 'Run the objectives in this worker\'s worktree instead of the workspace, for example "#1".' } }, additionalProperties: false },
  },
  {
    name: "lead_check_ci",
    description: "Asks for a look at the checks of a worker's pull request (`gh pr checks`, read-only), after this turn. A fresh failure is sent back to the worker, three times at most, then it goes to the owner.",
    schema: { type: "object", properties: { child: CHILD_ARG }, additionalProperties: false },
  },
  {
    name: "lead_end",
    description: "Ends the operation and Lead mode: this conversation can change files again, and workers that still run are stopped. Refused while the budget pause holds: then only the owner can end the operation, on the Lead page.",
    schema: { type: "object", properties: {}, additionalProperties: false },
  },
];

function ownerOnly(req) {
  if (req.audience && req.audience.kind !== "owner") throw new Error("only the owner's conversations can lead an operation");
}

function need(state, req) {
  const op = lead.opOfLead(state, req.session_id);
  if (!op) throw new Error("this conversation is not a Lead: call lead_start first");
  return op;
}

function needChild(op, ref) {
  const child = lead.childOf(op, ref);
  if (!child) throw new Error("no worker " + ref + " in this operation (workers: " + (op.children.map((c) => "#" + c.n).join(", ") || "none") + ")");
  return child;
}

const SERVICE_SILENT = "the background service did not answer in time (it runs with the Console runtime); the request is kept and lead_status shows the outcome";

function waitMs(args) {
  const n = Number(args.wait_ms);
  return isFinite(n) && args.wait_ms != null ? Math.min(30000, Math.max(0, n)) : 15000;
}

function reference(child) {
  return {
    child: "#" + child.n,
    kind: child.kind,
    state: child.state,
    session_id: child.session_id || undefined,
    workspace_dir: child.workspace_dir || undefined,
    backend: child.coder ? "coder:" + child.coder : child.model_profile ? "profile:" + child.model_profile : "agent engine",
    paired_with_other_backend: child.kind === "reviewer" ? child.paired : undefined,
    area: child.area || undefined,
    error: child.error || undefined,
  };
}

/**
 * @param {Host} host
 * @param {ToolExecuteRequest} req
 */
export async function execute(host, req) {
  ownerOnly(req);
  const args = req.args || {};
  switch (req.name) {
    case "lead_start":
      return lead.mutate(host, (state, ctx) => {
        const op = lead.startLead(state, req, args, ctx);
        state.needs_you = lead.needsYou(state);
        return {
          op: op.id,
          title: op.title,
          phase: op.phase,
          lead_mode: "on: you cannot change files. write_file, edit_file and every shell command that is not read-only are refused. Hand every change to a worker.",
          standing_orders: op.orders,
          summary: lead.ordersText(op.orders),
          session: op.lead_key || "missing: run `echo $MISTERMORPH_SESSION_ID` and call lead_start again with `session`, or worker reports cannot reach you",
          next: op.orders.confirm_brief && !op.plan_confirmed
            ? "Briefing: propose the plan with lead_plan (or let the owner scan the project on the Lead page), then ask the owner to click Confirm Plan. Workers cannot start before that."
            : "Start workers with lead_spawn.",
        };
      });

    case "lead_end":
      return lead.mutate(host, (state, ctx) => {
        const op = need(state, req);
        lead.endByLead(state, op, ctx);
        return { op: op.id, phase: op.phase, lead_mode: "off" };
      });

    case "lead_plan":
      return lead.mutate(host, (state, ctx) => {
        const op = need(state, req);
        const plan = lead.proposePlan(state, op, args, ctx);
        state.needs_you = lead.needsYou(state);
        return { op: op.id, plan, confirmed: false, next: "Tell the owner the plan and ask them to click Confirm Plan on the Lead page. You cannot confirm it." };
      });

    case "lead_status": {
      const state = shape(await host.canvas.readState());
      return lead.board(state, need(state, req));
    }

    case "lead_spawn": {
      const made = await lead.mutate(host, (state, ctx) => {
        const op = need(state, req);
        return { op: op.id, numbers: lead.requestSpawn(state, op, args, ctx).map((c) => c.n) };
      });
      const deadline = Date.now() + waitMs(args);
      for (;;) {
        const op = shape(await host.canvas.readState()).ops[made.op];
        const children = op ? op.children.filter((c) => made.numbers.includes(c.n)) : [];
        const waiting = children.some((c) => c.state === "queued" && !c.after);
        if (!waiting || Date.now() >= deadline) {
          return {
            workers: children.map(reference),
            note: waiting
              ? SERVICE_SILENT
              : "References only. Each worker's stop is reported to you in one batched report; a worker that waits for an answer is the owner's to answer.",
          };
        }
        await host.sleep(250);
      }
    }

    case "lead_read":
    case "lead_stop": {
      const type = req.name === "lead_read" ? "read" : "stop";
      const asked = await lead.mutate(host, (state, ctx) => {
        const op = need(state, req);
        const child = needChild(op, args.child);
        if (!child.session_id) throw new Error("worker #" + child.n + " has not started yet");
        return { id: lead.addRequest(state, host, { type, session_id: child.session_id, limit: args.limit }, ctx.now), child: "#" + child.n, session_id: child.session_id };
      });
      const reply = await lead.awaitReply(host, asked.id, waitMs(args));
      if (!reply) return { child: asked.child, note: SERVICE_SILENT };
      if (!reply.ok) throw new Error(reply.error || "the request failed");
      return type === "read"
        ? { child: asked.child, session_id: asked.session_id, messages: reply.messages, note: "An excerpt: long messages are cut in the middle." }
        : { child: asked.child, stopped: reply.stopped };
    }

    case "lead_debrief":
      return lead.mutate(host, (state, ctx) => {
        const op = need(state, req);
        const child = args.child ? needChild(op, args.child) : null;
        if (!op.objectives.length && !(op.proposal && (op.proposal.areas || []).some((a) => a.objective))) {
          throw new Error("the operation has no objective to run: give the areas of the plan an objective_cmd (lead_plan), or have the owner scan the project on the Lead page");
        }
        op.debrief_requested = ctx.now;
        op.debrief_target = child ? child.n : 0;
        state.needs_you = lead.needsYou(state);
        return {
          requested: true,
          runs: op.objectives_confirmed
            ? "after this turn, by itself: the owner confirmed these commands. The results arrive with a report."
            : "when the owner clicks Debrief on the Lead page: these commands were not confirmed by the owner.",
          objectives: op.objectives,
          last: op.debrief || null,
        };
      });

    case "lead_check_ci":
      return lead.mutate(host, (state, ctx) => {
        const op = need(state, req);
        const targets = args.child ? [needChild(op, args.child)] : op.children.filter((c) => c.session_id);
        for (const child of targets) {
          child.ci = child.ci || {};
          child.ci.check_requested = ctx.now;
        }
        return {
          requested: targets.map((c) => "#" + c.n),
          runs: "after this turn; lead_status shows each worker's CI status and tries",
          ci: targets.map((c) => ({ child: "#" + c.n, status: c.ci.status || "unknown", tries: c.ci.tries || 0 })),
        };
      });
  }
  throw new Error("unknown tool: " + req.name);
}

function shape(raw) {
  return lead.shape(raw);
}
