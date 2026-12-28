// @ts-check
// The Console page's actions: the owner's side of the board. Each is one change to the swarm
// state through lib/swarm.js; the owner posts as @you. Stopping a killed worker's conversation
// is left to the service, as for the tools.

import * as swarm from "../lib/swarm.js";

const changes = {
  post: (state, args, ctx) => swarm.post(state, args, swarm.ownerIn(state, args.swarm), ctx),
  kill: (state, args, ctx) => swarm.kill(state, { member: args.member, all: !args.member }, swarm.ownerIn(state, args.swarm), ctx),
  forget: (state, args) => swarm.forgetSwarm(state, args),
};

/**
 * @param {import("../../../assets/schema/morph-plugin-host").Host} host
 * @param {{ plugin: string, action: string, args: Record<string, unknown> }} input
 */
export async function onAction(host, input) {
  const change = changes[input.action];
  if (!change) throw new Error("unknown action: " + input.action);
  await swarm.mutate(host, (state, ctx) => change(state, input.args || {}, ctx));
}
