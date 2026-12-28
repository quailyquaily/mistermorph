// @ts-check
// The Lead page's actions that need no shell: the owner's side of an operation. Each is one
// change to the state through lib/lead.js; what follows from it (stopping workers, telling the
// Lead) is the background service's work. Scanning the project, running the objectives and
// reading CI are command actions (hooks/lead.sh).
//
// There is deliberately no action that answers a worker's question or approval: the page opens
// the worker's conversation, and the owner answers there.

import * as lead from "../lib/lead.js";

function opOf(state, args) {
  const id = lead.str(args.op);
  const op = id ? state.ops[id] : lead.liveOps(state).pop();
  if (!op || !lead.live(op)) throw new Error(id ? "no running operation " + id : "there is no operation yet");
  return op;
}

const changes = {
  // Lead mode on. Beside a conversation the page knows its key and that conversation is the
  // Lead from this moment; opened alone, the operation is prepared for the workspace and the
  // conversation that calls lead_start there takes it over.
  lead_start: (state, args, ctx, input) => {
    const workspace = lead.str(args.workspace_dir) || (input.workspace && input.workspace.dir) || "";
    if (lead.str(args.session)) return lead.startLead(state, { session_id: "", cwd: workspace }, { ...args, workspace_dir: workspace }, ctx);
    if (!workspace) throw new Error("open the page beside a conversation with a workspace, or call lead_start in the conversation");
    return lead.prepareOp(state, { ...args, workspace_dir: workspace }, ctx);
  },
  lead_end: (state, args, ctx) => lead.endOp(state, opOf(state, args), ctx),
  end_operation: (state, args, ctx) => lead.endOp(state, opOf(state, args), ctx),
  confirm_plan: (state, args, ctx) => lead.confirmPlan(state, opOf(state, args), ctx),
  raise_budget: (state, args, ctx) => lead.raiseBudget(state, opOf(state, args), args.amount, ctx),
  set_orders: (state, args, ctx) => lead.setOrders(state, opOf(state, args), args, ctx),
};

/**
 * @param {import("../../../assets/schema/morph-plugin-host").Host} host
 * @param {{ plugin: string, action: string, args: Record<string, unknown>, workspace?: { dir: string } | null }} input
 */
export async function onAction(host, input) {
  const change = changes[input.action];
  if (!change) throw new Error("unknown action: " + input.action);
  await lead.mutate(host, (state, ctx) => {
    change(state, input.args || {}, ctx, input);
    state.needs_you = lead.needsYou(state);
  });
}
