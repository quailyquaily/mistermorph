// @ts-check
// The sprint harness's tools. Each is one change to (or one reading of) the missions' state
// through lib/sprint.js. A tool starts no conversation: it writes down what is wanted, and the
// background service (service.js) does the rest.
//
// Who may call what is decided in lib/sprint.js: starting, pausing, resuming and reading missions
// is the owner's (a call with no audience, such as a scheduled job's, counts as the owner's);
// sprint_write_artifact is also open to the mission's own Planner and Evaluator conversations,
// told by the session of the call.

/** @typedef {import("../../assets/schema/morph-plugin-tools").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-tools").ToolDefinition} ToolDefinition */
/** @typedef {import("../../assets/schema/morph-plugin-tools").ToolExecuteRequest} ToolExecuteRequest */

import * as sprint from "./lib/sprint.js";

const MISSION_ARG = { type: "string", description: "Mission id. Default: the mission this conversation works for, else the newest." };

const CRITERION = {
  type: "object",
  required: ["description"],
  properties: {
    id: { type: "string", description: "Short id (letters, digits, dashes). Default: u1, u2, …" },
    description: { type: "string", description: "What must be true of the finished work, and how it is checked." },
    threshold: { type: "number", minimum: 0, maximum: 100, description: "The score from 0 to 100 it must reach. Default 70." },
    weight: { type: "number", minimum: 0, description: "How much it counts in the weighted score. Default 1." },
  },
};

const ROLE_ARGS = {};
for (const role of sprint.ROLES) {
  ROLE_ARGS[role + "_coder"] = { type: "string", description: "Run the " + role + " in a coding CLI (for example codex or claude) instead of the agent's engine. Default: the plugin's setting (on resume: as it was)." };
  ROLE_ARGS[role + "_model_profile"] = { type: "string", description: "LLM profile for the " + role + " on the agent's engine. Default: the plugin's setting (on resume: as it was)." };
}

/** @type {ToolDefinition[]} */
export const tools = [
  {
    name: "sprint_start",
    description:
      "Starts a sprint mission: a Planner writes a specification and splits the goal into sprints with acceptance criteria, then for each sprint a Generator builds and a separate, blind Evaluator runs real checks and grades every criterion, round after round until all pass. Runs in conversations of its own, in the background; returns at once with the mission id. Follow it with sprint_status or on the Sprint page.",
    schema: {
      type: "object",
      required: ["goal"],
      properties: {
        goal: { type: "string", description: "What is to be built, in full: the conversations of the mission see nothing of this one." },
        title: { type: "string", description: "Short title. Default: the first line of the goal." },
        workspace_dir: { type: "string", description: "The project's folder. Default: this conversation's workspace." },
        criteria: { type: "array", maxItems: sprint.LIMITS.criteria, items: CRITERION, description: "Your acceptance criteria for the mission. They are kept as written (source: user) whatever the Planner plans." },
        sprints: {
          type: "array",
          maxItems: sprint.LIMITS.sprints,
          items: { type: "object" },
          description: "Sprints you already have in mind: [{ title, description, criteria: [...] }]. The Planner refines them; they are used as they are when it produces no plan.",
        },
        worktree: { type: "string", enum: ["inherit", "new"], description: '"new" builds in a fresh Git worktree of the workspace; "inherit" builds in the workspace itself. Default: the plugin\'s setting.' },
        max_iterations: { type: "integer", minimum: 1, maximum: sprint.LIMITS.maxIterations, description: "Most Generator rounds for one sprint. Default: the plugin's setting (5)." },
        budget_usd: { type: "number", minimum: 0, description: "Pause the mission once its conversations have cost this much, in USD. 0: no limit. Default: the plugin's setting." },
        confirm_contract: { type: "boolean", description: "Wait for your confirmation of each sprint's criteria before building. Default: the plugin's setting." },
        ...ROLE_ARGS,
      },
      additionalProperties: false,
    },
  },
  {
    name: "sprint_status",
    description: "Shows a sprint mission: its phase, the sprint and round it is at, every criterion's latest score against its threshold with the Evaluator's evidence, what it has cost, and its conversations. Lists the other missions in a line each.",
    schema: {
      type: "object",
      properties: { mission: MISSION_ARG, spec: { type: "boolean", description: "Include the specification's text." } },
      additionalProperties: false,
    },
  },
  {
    name: "sprint_pause",
    description: "Pauses a sprint mission: nothing new is started. The conversation that runs finishes its turn unless `stop` is true.",
    schema: {
      type: "object",
      properties: { mission: MISSION_ARG, stop: { type: "boolean", description: "Also stop the conversation that is running now." } },
      additionalProperties: false,
    },
  },
  {
    name: "sprint_resume",
    description: "Resumes a paused sprint mission, confirms the contract a mission waits on, or gives a mission that ran out of rounds or budget more of them. Can move a role to another coding CLI or model profile for the conversations still to come.",
    schema: {
      type: "object",
      properties: {
        mission: MISSION_ARG,
        budget_usd: { type: "number", minimum: 0, description: "A new budget in USD (0: no limit)." },
        max_iterations: { type: "integer", minimum: 1, maximum: sprint.LIMITS.maxIterations, description: "A new limit of rounds for a sprint." },
        ...ROLE_ARGS,
      },
      additionalProperties: false,
    },
  },
  {
    name: "sprint_write_artifact",
    description:
      'Records an artifact of a sprint mission. The Planner writes kind "spec" (the specification, markdown) and kind "sprints" (the sprint plan, JSON); the Evaluator of a round writes kind "evaluation" (its grades, JSON) for that sprint and iteration. Writing again replaces what was written.',
    schema: {
      type: "object",
      required: ["kind", "content"],
      properties: {
        mission: MISSION_ARG,
        kind: { type: "string", enum: sprint.KINDS },
        sprint: { type: "integer", minimum: 1, description: "For an evaluation: the sprint's number. Default: the one being graded." },
        iteration: { type: "integer", minimum: 1, description: "For an evaluation: the round. Default: the one being graded." },
        content: {
          type: "string",
          description:
            'The artifact, as text: markdown for a spec; for sprints the JSON {"sprints":[{"title","description","criteria":[{"id","description","threshold","weight"}]}]}; for an evaluation the JSON {"grades":[{"criterion_id","score","passed","evidence"}],"overall_passed","feedback_summary"}.',
        },
      },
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
    case "sprint_start":
      return sprint.mutate(host, (state, ctx) => sprint.start(state, args, req, ctx));
    case "sprint_status":
      return sprint.status(await sprint.load(host), args, req);
    case "sprint_pause":
      return sprint.mutate(host, (state, ctx) => sprint.pauseMission(state, args, req, ctx));
    case "sprint_resume":
      return sprint.mutate(host, (state, ctx) => sprint.resume(state, args, req, ctx));
    case "sprint_write_artifact":
      return sprint.mutate(host, (state, ctx) => sprint.writeArtifact(state, args, req, ctx));
  }
  throw new Error("unknown tool: " + req.name);
}
