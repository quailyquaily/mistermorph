// @ts-check
// The Lead plugin's background service: the only part of the plugin that reaches other
// conversations (`host.topics`). It spends no model tokens. Every second it
//
// - starts the workers lead_spawn wrote down (each in a worktree of its own unless the Standing
//   Orders say otherwise) and answers what lead_read and lead_stop asked for;
// - reads where every worker stands, and gathers the workers that stopped (done, waiting, error)
//   within eight seconds into ONE report of at most 3000 characters, delivered to the Lead only
//   when it has been idle for two seconds, and kept for the next round when it is not;
// - lists what only the owner can answer (Needs you): the service answers none of it;
// - every thirty seconds sums what the Lead and its workers have cost and, over the budget, stops
//   the running workers and pauses the operation until the owner raises the budget or ends it;
// - sends a worker the failed checks of its pull request, three times at most.
//
// All of it is lib/lead.js `tick`; this file is the loop around it.

/** @typedef {import("../../assets/schema/morph-plugin-service").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-service").ServiceSignal} ServiceSignal */

import { tick, errorText, TIMES } from "./lib/lead.js";

export { tick, coalesceDue, clipDigest, buildDigest, pendingReport, budgetExceeded, budgetCheck, sumCost, ciStep, needsYou } from "./lib/lead.js";

/**
 * @param {Host} host
 * @param {ServiceSignal} signal
 */
export async function run(host, signal) {
  let lastError = "";
  while (!signal.aborted) {
    try {
      await tick(host);
      lastError = "";
    } catch (err) {
      // A round that fails is tried again: the service is never left stopped.
      const message = errorText(err);
      if (message !== lastError) console.warn("lead: round failed: " + message);
      lastError = message;
    }
    await host.sleep(TIMES.sweepMs);
  }
}
