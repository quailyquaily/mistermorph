// @ts-check
// The swarm's background service: the doorbell and the stall monitor. Every three seconds it
// asks the runtime about the members' conversations, starts the workers that wait for one, stops
// the killed ones, rings each member that has unread posts for it, reminds a worker whose turn
// ended without a post, and posts a stall when nobody has moved for three minutes. No member
// polls the board, and the service spends no model tokens.
//
// All of it is lib/swarm.js `tick`; this file is the loop around it.

/** @typedef {import("../../assets/schema/morph-plugin-service").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-service").ServiceSignal} ServiceSignal */

import { tick, errorText, TIMES } from "./lib/swarm.js";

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
      if (message !== lastError) console.warn("swarm: round failed: " + message);
      lastError = message;
    }
    await host.sleep(TIMES.sweepMs);
  }
}
