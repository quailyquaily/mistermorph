// @ts-check
// A JavaScript hook and Canvas action module to start from (morph-plugin-hooks.d.ts).
// Copy it to your plugin as hooks.js, reference it with {"type": "js", "entry": "hooks.js"} in
// hooks (and optionally {"name": "clear", "entry": "hooks.js", "export": "onAction"} in
// canvas.actions), and adapt the event checks below.

/** @typedef {import("./morph-plugin-hooks").Host} Host */
/** @typedef {import("./morph-plugin-hooks").HookInput} HookInput */
/** @typedef {import("./morph-plugin-hooks").HookOutput} HookOutput */
/** @typedef {import("./morph-plugin-hooks").CanvasActionInput} CanvasActionInput */

/**
 * Default hook entrypoint (`"export": "onHook"`).
 * @param {Host} host
 * @param {HookInput} input
 * @returns {Promise<HookOutput | string | null>}
 */
export async function onHook(host, input) {
  if (input.hook_event_name === "UserPromptSubmit") {
    const seen = Number((await host.storage.get("prompts_seen")) || 0) + 1;
    await host.storage.set("prompts_seen", seen);
    await host.canvas.writeState({ prompts_seen: seen, last_cwd: input.cwd });
    return "Prompts seen in this plugin: " + seen;
  }

  if (input.hook_event_name === "PreToolUse" && input.tool_input) {
    const cmd = String(input.tool_input.command || "");
    if (cmd.includes("rm -rf /")) {
      throw new Error("destructive root removal is blocked");
    }
  }

  return null;
}

/**
 * Optional zero-bash Canvas action handler (`"export": "onAction"`).
 * @param {Host} host
 * @param {CanvasActionInput} input
 */
export async function onAction(host, input) {
  if (input.action === "reset") {
    await host.storage.set("prompts_seen", 0);
    await host.canvas.writeState({ prompts_seen: 0, reset_by: input.plugin });
  }
}
