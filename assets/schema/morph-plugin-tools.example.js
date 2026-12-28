// @ts-check
// A JavaScript tools module to start from (morph-plugin-tools.d.ts).
// Copy it to your plugin as tools.js and declare `"tools": { "entry": "tools.js" }` in
// .morph-plugin/plugin.json.

/** @typedef {import("./morph-plugin-tools").Host} Host */
/** @typedef {import("./morph-plugin-tools").ToolDefinition} ToolDefinition */
/** @typedef {import("./morph-plugin-tools").ToolExecuteRequest} ToolExecuteRequest */

/** @type {ToolDefinition[]} */
export const tools = [
  {
    name: "save_note",
    description: "Saves a short note under a tag in the plugin's local storage.",
    schema: {
      type: "object",
      required: ["tag", "text"],
      properties: {
        tag: { type: "string", description: "Short tag key." },
        text: { type: "string", description: "Note body." },
      },
      additionalProperties: false,
    },
  },
  {
    name: "list_notes",
    description: "Lists all saved notes by tag.",
  },
];

/**
 * @param {Host} host
 * @param {ToolExecuteRequest} req
 */
export async function execute(host, req) {
  const scope = req.audience ? req.audience.kind + ":" + (req.audience.id || "self") : "default";
  const key = "notes:" + scope;
  const current = /** @type {Record<string, string>} */ ((await host.storage.get(key)) || {});

  if (req.name === "save_note") {
    const tag = String(req.args.tag || "").trim();
    const text = String(req.args.text || "").trim();
    current[tag] = text;
    await host.storage.set(key, current);
    return { saved: true, tag, count: Object.keys(current).length };
  }

  if (req.name === "list_notes") {
    return current;
  }

  throw new Error("unknown tool: " + req.name);
}
