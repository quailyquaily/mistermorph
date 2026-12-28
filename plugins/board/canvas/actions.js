// @ts-check
// The Console page's actions (canvas.actions with this entry): each is one change to the board
// state through lib/board.js. What needs a file or a program (the shared boards.json, gh and tea,
// git worktree) is put in the outbox here and done by the `flush` command action.

import * as board from "../lib/board.js";

const changes = {
  board_save: (state, args, ctx) => board.saveBoard(state, args, ctx),
  board_delete: (state, args) => board.deleteBoard(state, args),
  card_save: (state, args, ctx) => board.saveCard(state, args, ctx),
  card_move: (state, args, ctx) => board.moveCard(state, args, ctx),
  card_delete: (state, args) => board.deleteCard(state, args),
  card_followup: (state, args, ctx) => board.queueFollowup(state, args, ctx),
  issue_sync: (state, args) => board.requestIssueSync(state, args),
  project_sync: (state, args) => board.requestProjectSync(state, args),
  worktree_cleanup: (state, args) => board.requestWorktreeCleanup(state, args),
  // Reads what the flush command left in the state; mutate does it before any change.
  ingest: () => null,
};

/**
 * @param {import("../../../assets/schema/morph-plugin-host").Host} host
 * @param {{ plugin: string, action: string, args: Record<string, unknown>, workspace?: unknown }} input
 */
export async function onAction(host, input) {
  const change = changes[input.action];
  if (!change) throw new Error("unknown action: " + input.action);
  await board.mutate(host, (state, ctx) => change(state, input.args || {}, ctx));
}
