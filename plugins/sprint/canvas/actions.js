// @ts-check
// The Sprint page's actions: the owner's side of a mission. Each is one change to the missions'
// state through lib/sprint.js; what follows from it (starting the next conversation, stopping the
// one that runs) is the background service's work.

import * as sprint from "../lib/sprint.js";

// The page is the owner's: its calls carry no audience.
const OWNER = { session_id: "" };

const changes = {
  pause: (state, args, ctx) => sprint.pauseMission(state, args, OWNER, ctx),
  resume: (state, args, ctx) => sprint.resume(state, args, OWNER, ctx),
  confirm: (state, args, ctx) => sprint.confirm(state, args, OWNER, ctx),
  forget: (state, args) => sprint.forgetMission(state, args, OWNER),
};

/**
 * @param {import("../../../assets/schema/morph-plugin-host").Host} host
 * @param {{ plugin: string, action: string, args: Record<string, unknown> }} input
 */
export async function onAction(host, input) {
  const change = changes[input.action];
  if (!change) throw new Error("unknown action: " + input.action);
  await sprint.mutate(host, (state, ctx) => change(state, input.args || {}, ctx));
}
