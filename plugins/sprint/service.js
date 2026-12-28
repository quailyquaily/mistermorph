// @ts-check
// The sprint harness's background service: the only part of the plugin that starts conversations.
// Every two seconds it asks the runtime about the missions' conversations and what they cost,
// applies what has ended (a plan, a build, an evaluation), pauses a mission that has spent its
// budget, and starts the one conversation a mission needs next: the Planner, the Generator of a
// round, or a fresh Evaluator for it. It spends no model tokens itself.
//
// All of it is lib/sprint.js `tick`; this file is the loop around it.

/** @typedef {import("../../assets/schema/morph-plugin-service").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-service").ServiceSignal} ServiceSignal */

import { tick, errorText, TIMES } from "./lib/sprint.js";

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
      // A round that fails (a state that does not read, a write that is refused) is tried again:
      // the service is never left stopped. The same failure is logged once.
      const message = errorText(err);
      if (message !== lastError) console.warn("sprint: round failed: " + message);
      lastError = message;
    }
    await host.sleep(TIMES.sweepMs);
  }
}
