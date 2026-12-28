// @ts-check
// The swarm's tools, for the coordinator and for every worker that runs on the agent's own
// engine. Each is one change to (or one reading of) the swarm state through lib/swarm.js. A tools
// module has no host.topics: starting, ringing and stopping conversations is the service's work.
//
// The tools are the owner's. A swarm starts Console conversations that run with the owner's
// rights, and its board holds what those conversations say, so a run that answers anyone else (a
// contact's direct message, a group) gets none of them, whatever conversation it is.

/** @typedef {import("../../assets/schema/morph-plugin-tools").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-tools").ToolDefinition} ToolDefinition */
/** @typedef {import("../../assets/schema/morph-plugin-tools").ToolExecuteRequest} ToolExecuteRequest */

import * as swarm from "./lib/swarm.js";

const SWARM_ARG = { type: "string", description: "Swarm id. Default: the swarm this conversation is in." };

/** @type {ToolDefinition[]} */
export const tools = [
  {
    name: "swarm_add",
    description:
      "Adds a worker to this conversation's swarm (making the swarm on the first call): a conversation of its own that gets `task` as its brief, works in parallel and answers on the swarm's board. With `count` k it adds k workers name-1 … name-k that share the brief; `@name` then reaches all of them. End your turn afterwards: you are woken when a post mentions you.",
    schema: {
      type: "object",
      required: ["name", "task"],
      properties: {
        name: { type: "string", description: "Worker name: a lowercase letter, then a-z, 0-9, _ or -. Not coordinator, you, monitor, all or everyone." },
        task: { type: "string", description: "The worker's brief: everything it needs to start, since it sees nothing of this conversation." },
        count: { type: "integer", minimum: 1, maximum: swarm.LIMITS.shards, description: "Number of workers sharing this brief (name-1 … name-k). Default 1." },
        worktree: { type: "string", enum: ["inherit", "new"], description: '"inherit" (default) works in the swarm\'s workspace; "new" gives each worker a fresh Git worktree of it.' },
        coder: { type: "string", description: "Run the worker in a coding CLI (for example codex or claude) instead of the agent's engine. Its final reply of each turn becomes its board post." },
        model_profile: { type: "string", description: "LLM profile for a worker on the agent's engine. Not with coder." },
        role: { type: "string", description: "A role of a role set for the worker, as <set>/<role>." },
        parent: { type: "string", description: "The member the worker reports to. Default: the caller." },
        channels: { type: "array", items: { type: "string" }, maxItems: 8, description: "Channels to subscribe the new workers to." },
        title: { type: "string", description: "Title of a new swarm. Default: the first line of the task." },
        workspace_dir: { type: "string", description: "Workspace of a new swarm. Default: this conversation's workspace." },
        coordinator_session: { type: "string", description: "Output of `echo $MISTERMORPH_SESSION_ID` run in this conversation (console:<topic_id>). Lets @coordinator posts and stall notices wake this conversation." },
        swarm: SWARM_ARG,
      },
      additionalProperties: false,
    },
  },
  {
    name: "swarm_post",
    description:
      "Appends a post to the swarm's board. @name wakes a member, @group every member of a numbered group, @#channel a channel's subscribers, @all everyone, @coordinator the coordinator, @you is for the owner. #12 refers to post 12. Start the post with [done] when your work is finished (from the coordinator: the whole swarm is finished).",
    schema: {
      type: "object",
      required: ["text"],
      properties: {
        text: { type: "string", description: "The post, at most " + swarm.LIMITS.text + " characters." },
        channel: { type: "string", description: "Post in this channel: its subscribers are woken." },
        swarm: SWARM_ARG,
      },
      additionalProperties: false,
    },
  },
  {
    name: "swarm_read",
    description: "Reads the swarm's board: the posts after `since` (oldest first), or the newest posts without it. Marks what it returns as read by you, and nothing else.",
    schema: {
      type: "object",
      properties: {
        since: { type: "integer", minimum: 0, description: "Return posts with a sequence number above this." },
        limit: { type: "integer", minimum: 1, maximum: 200, description: "Most posts to return. Default 30." },
        channel: { type: "string", description: "Only posts of this channel." },
        swarm: SWARM_ARG,
      },
      additionalProperties: false,
    },
  },
  {
    name: "swarm_status",
    description: "Shows the swarm this conversation is in: its members, what each is doing (starting, running, waiting, done, idle), who is done, and unread posts. With `all`, lists every swarm.",
    schema: {
      type: "object",
      properties: { all: { type: "boolean", description: "List every swarm instead." }, swarm: SWARM_ARG },
      additionalProperties: false,
    },
  },
  {
    name: "swarm_plan",
    description: "Reads the swarm's plan overview, or, from the coordinator, replaces it when `overview` is given (a worker reads it and posts what it would change to @coordinator). Workers added afterwards get the plan with their brief, and the Console page shows it.",
    schema: {
      type: "object",
      properties: { overview: { type: "string", description: "The plan, as plain text, at most " + swarm.LIMITS.plan + " characters." }, swarm: SWARM_ARG },
      additionalProperties: false,
    },
  },
  {
    name: "swarm_channel",
    description: 'Lists the swarm\'s channels, or subscribes members to one ("join", which makes the channel) or takes them out ("leave"). A post to @#channel wakes its subscribers.',
    schema: {
      type: "object",
      properties: {
        action: { type: "string", enum: ["list", "join", "leave"], description: "Default: list." },
        channel: { type: "string", description: "Channel name, without the #." },
        members: { type: "array", items: { type: "string" }, maxItems: 64, description: "Members or groups to subscribe. Default: the caller. Only the coordinator subscribes others." },
        swarm: SWARM_ARG,
      },
      additionalProperties: false,
    },
  },
  {
    name: "swarm_kill",
    description: "Coordinator only: stops a worker's conversation and takes it out of the swarm (a group name kills each of its workers). With `all`, kills every worker. A swarm left with no live worker is settled.",
    schema: {
      type: "object",
      properties: {
        member: { type: "string", description: "Worker or group name." },
        all: { type: "boolean", description: "Kill every worker, which settles the swarm." },
        swarm: SWARM_ARG,
      },
      additionalProperties: false,
    },
  },
];

/**
 * Throws unless the run answers the owner. The runtime sets `audience` from where the message
 * came and the model cannot change it; a scheduled run (cron, poke) has none and is the owner's
 * own. A group is not the owner even when the owner is the one speaking in it: the others there
 * read the answer.
 * @param {ToolExecuteRequest} req
 */
export function checkAudience(req) {
  const audience = req.audience;
  if (!audience) return;
  if (audience.kind !== "owner") {
    throw new Error("the swarm tools are for the owner only: this conversation answers " + (audience.kind === "conversation" ? "a group" : "a contact") + ", so " + req.name + " is not available here");
  }
}

/**
 * @param {Host} host
 * @param {ToolExecuteRequest} req
 */
export async function execute(host, req) {
  checkAudience(req);
  const args = req.args || {};
  const session = req.session_id || "";
  const whoIn = (state) => {
    const who = swarm.resolve(state, args.swarm, session);
    return { swarm: who.swarm, member: who.member, agent: who.member.name };
  };
  switch (req.name) {
    case "swarm_add":
      return swarm.mutate(host, (state, ctx) => swarm.addWorkers(state, args, { session_id: session, cwd: req.cwd || "" }, ctx));
    case "swarm_post":
      return swarm.mutate(host, (state, ctx) => swarm.post(state, args, whoIn(state), ctx));
    case "swarm_read":
      return swarm.mutate(host, (state) => swarm.read(state, args, whoIn(state)));
    case "swarm_status":
      return swarm.status(await swarm.load(host), args, session);
    case "swarm_plan":
      return swarm.mutate(host, (state, ctx) => swarm.plan(state, args, whoIn(state), ctx));
    case "swarm_channel":
      return swarm.mutate(host, (state) => swarm.channel(state, args, whoIn(state)));
    case "swarm_kill":
      return swarm.mutate(host, (state, ctx) => swarm.kill(state, args, whoIn(state), ctx));
  }
  throw new Error("unknown tool: " + req.name);
}
