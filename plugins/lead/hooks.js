// @ts-check
// The Lead plugin's hooks. A conversation that is a Lead (lead_start, or the page's toggle) is a
// coordinator: it reads, plans and hands work to workers, and it is physically unable to change
// a file.
//
// - SessionStart: a Lead is not offered write_file and edit_file. Tools are offered when a
//   session starts, so in a conversation that became a Lead while it ran they go at its next
//   start; until then, and always, the PreToolUse gate below is what refuses the write.
// - PreToolUse: every tool call of a Lead goes through the gate (lib/gate.js): a file-writing
//   tool is refused, and a bash or powershell command passes only when all of it is on the
//   read-only list. A worker may run anything except a push to main (Standing Order
//   no_push_main). Any other conversation is not touched.
// - TurnEnd: a worker's stop is written down for the service's next report to the Lead.

/** @typedef {import("../../assets/schema/morph-plugin-hooks").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-hooks").HookInput} HookInput */

import { checkTool, refusalText, checkWorkerPush, pushRefusalText, DISABLED_TOOLS } from "./lib/gate.js";
import { shape, isLead, findChild, recordSettlement, mutate } from "./lib/lead.js";

/**
 * The state, and who is a Lead. The Leads are also kept in the hooks' own storage: when the
 * state cannot be read (a file over its limit, a broken write) a conversation that was a Lead
 * when it was last read is still held to the gate. The gate fails closed.
 * @param {Host} host
 */
async function readLeads(host) {
  let state = null;
  let ids = null;
  try {
    state = shape(await host.canvas.readState());
    ids = Object.keys(state.leads).filter((id) => isLead(state, id)).sort();
  } catch (err) {
    state = null;
  }
  let kept = [];
  try {
    const value = await host.storage.get("leads");
    kept = Array.isArray(value) ? value : [];
    if (ids && JSON.stringify(kept) !== JSON.stringify(ids)) await host.storage.set("leads", ids);
  } catch (err) {
    // The copy is a second line only.
  }
  return { state, leads: ids || kept };
}

/**
 * @param {Host} host
 * @param {HookInput} input
 */
export async function onSessionStart(host, input) {
  const { leads } = await readLeads(host);
  if (!leads.includes(input.session_id)) return null;
  return {
    disabledTools: DISABLED_TOOLS,
    hookSpecificOutput: {
      hookEventName: "SessionStart",
      disabledTools: DISABLED_TOOLS,
      additionalContext:
        "This conversation is a Lead (plugin lead): you coordinate workers and never change files yourself. " +
        "write_file and edit_file are off and shell commands must be read-only. Use the plugin_lead__lead_* tools; see the skill $lead:lead.",
    },
  };
}

/**
 * @param {Host} host
 * @param {HookInput} input
 */
export async function onPreToolUse(host, input) {
  const { state, leads } = await readLeads(host);
  const lead = leads.includes(input.session_id);
  if (!lead && !state) return null;
  let verdict;
  let reason;
  if (lead) {
    verdict = checkTool(String(input.tool_name || ""), input.tool_input);
    reason = verdict.allow ? "" : refusalText(verdict);
  } else {
    // A worker may do anything its brief asks, except push to main (Standing Order no_push_main).
    const worker = findChild(state, input.session_id);
    const name = String(input.tool_name || "").toLowerCase();
    if (!worker || !worker.op.orders.no_push_main || (name !== "bash" && name !== "powershell")) return null;
    const toolInput = input.tool_input || {};
    verdict = checkWorkerPush(typeof toolInput.command === "string" ? toolInput.command : toolInput.cmd);
    reason = verdict.allow ? "" : pushRefusalText(verdict);
  }
  if (verdict.allow) return null;
  return {
    decision: "block",
    reason,
    hookSpecificOutput: { hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: reason },
  };
}

/**
 * @param {Host} host
 * @param {HookInput & { outcome?: string, waiting_kind?: string, ask_summary?: string }} input
 */
export async function onTurnEnd(host, input) {
  const state = shape(await host.canvas.readState());
  if (!findChild(state, input.session_id)) return null;
  await mutate(host, (s, ctx) => recordSettlement(s, input, ctx.now));
  return null;
}
