// @ts-check
// The model's tools for the boards (plugin_board__board_*). Each reads or changes the board state
// through lib/board.js; starting a card's conversation and sending a follow-up are left to the
// service, which does them within a second.

/** @typedef {import("../../assets/schema/morph-plugin-tools").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-tools").ToolDefinition} ToolDefinition */
/** @typedef {import("../../assets/schema/morph-plugin-tools").ToolExecuteRequest} ToolExecuteRequest */

import * as board from "./lib/board.js";

const boardId = { type: "string", description: "Board id or name. Leave out for the board of the current workspace, or the only board." };
const cardId = { type: "string", description: "Card id, as board_show lists it (c_…)." };

/** @type {ToolDefinition[]} */
export const tools = [
  {
    name: "board_list",
    description: "Lists the Kanban boards: id, name, workspace, parallel slots, and how many cards each column (todo, doing, review, done) holds.",
    schema: { type: "object", properties: {}, additionalProperties: false },
  },
  {
    name: "board_show",
    description: "Shows one Kanban board with its cards by column, or, with card_id, one card in full (text, last reply, history).",
    schema: { type: "object", properties: { board_id: boardId, card_id: cardId }, additionalProperties: false },
  },
  {
    name: "board_add_card",
    description:
      "Adds a card to a Kanban board. It goes to todo, where the board starts it when a slot is free; column \"doing\" starts it now. Without any board, one is made for the current workspace.",
    schema: {
      type: "object",
      required: ["title"],
      properties: {
        board_id: boardId,
        title: { type: "string", description: "One line that names the work." },
        body: { type: "string", description: "The task as the worker should read it." },
        column: { type: "string", enum: ["todo", "doing"], description: "todo (default) or doing." },
        coder: { type: "string", description: "Coding CLI for this card, in place of the board's." },
        model_profile: { type: "string", description: "Model profile for this card, in place of the board's." },
      },
      additionalProperties: false,
    },
  },
  {
    name: "board_move_card",
    description:
      "Moves a card to a column: todo, doing (starts or resumes its conversation), review, or done. The board itself moves a card from doing to review when its work settles.",
    schema: {
      type: "object",
      required: ["card_id", "column"],
      properties: { card_id: cardId, column: { type: "string", enum: board.COLUMNS } },
      additionalProperties: false,
    },
  },
  {
    name: "board_send_followup",
    description: "Sends a follow-up message to a card's conversation and moves the card back to doing. The card must have been started once.",
    schema: {
      type: "object",
      required: ["card_id", "text"],
      properties: { card_id: cardId, text: { type: "string", description: "The message for the card's worker." } },
      additionalProperties: false,
    },
  },
];

/**
 * @param {Host} host
 * @param {ToolExecuteRequest} req
 */
export async function execute(host, req) {
  const args = req.args || {};
  switch (req.name) {
    case "board_list": {
      const state = await board.load(host);
      board.drainInbox(state, board.contextFor(host));
      return { boards: state.boards.map((b) => board.boardView(b, false)) };
    }
    case "board_show": {
      const state = await board.load(host);
      board.drainInbox(state, board.contextFor(host));
      if (args.card_id) {
        const found = board.findCard(state, String(args.card_id));
        if (!found) throw new Error("no card with id " + JSON.stringify(args.card_id));
        return { board: { id: found.board.id, name: found.board.name }, card: board.cardView(found.card, true) };
      }
      const target = board.resolveBoard(state, args.board_id, req.cwd);
      if (!target) return { boards: [], note: "There is no board yet: board_add_card makes one." };
      return board.boardView(target, true);
    }
    case "board_add_card":
      return board.mutate(host, (state, ctx) => {
        let target = board.resolveBoard(state, args.board_id, req.cwd);
        if (!target) {
          const dir = String(req.cwd || "");
          const name = dir.split("/").filter(Boolean).pop() || "Board";
          target = board.saveBoard(state, { name, workspace_dir: dir }, ctx);
        }
        const made = board.saveCard(
          state,
          { board_id: target.id, title: args.title, body: args.body || "", coder: args.coder || "", model_profile: args.model_profile || "", column: args.column },
          ctx,
        );
        return { board: { id: target.id, name: target.name }, card: board.cardView(made.card, false) };
      });
    case "board_move_card":
      return board.mutate(host, (state, ctx) => {
        const moved = board.moveCard(state, { card_id: args.card_id, column: args.column, note: "by a tool" }, ctx);
        return { board: { id: moved.board.id, name: moved.board.name }, card: board.cardView(moved.card, false) };
      });
    case "board_send_followup":
      return board.mutate(host, (state, ctx) => {
        const queued = board.queueFollowup(state, { card_id: args.card_id, text: args.text }, ctx);
        return { queued: true, card: board.cardView(queued.card, false) };
      });
  }
  throw new Error("unknown tool: " + req.name);
}
