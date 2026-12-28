// @ts-check
// The board's background service: once a second it settles the cards in doing from the state of
// their conversations, starts a conversation for each card that entered doing (or that a free
// slot lets in), and sends the follow-ups that wait. It spends no model tokens.
//
// All of it is lib/board.js `tick`; this file is the loop around it.

/** @typedef {import("../../assets/schema/morph-plugin-service").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-service").ServiceSignal} ServiceSignal */

import { tick, errorText } from "./lib/board.js";

const ROUND_MS = 1000;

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
      if (message !== lastError) console.warn("board: round failed: " + message);
      lastError = message;
    }
    await host.sleep(ROUND_MS);
  }
}
