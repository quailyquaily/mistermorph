// The interface of an embedded JavaScript tools module.
//
// A plugin's manifest names the module: "tools": { "entry": "tools.js", "on_demand": true }.
// The module exports `tools` (up to 32 tool definitions) and `execute(host, req)`. Each tool is
// registered in the agent's tool registry as `plugin_<plugin>__<tool>` and runs through normal
// PreToolUse and PostToolUse hooks, JSON Schema argument validation, and secret redaction.
//
// See docs/plugins.md, "JavaScript tools", and morph-plugin-tools.example.js beside this file.

export interface ToolDefinition {
  /** Lowercase tool name matching `^[a-z][a-z0-9_]{0,63}$`. Registered as `plugin_<plugin>__<name>`. */
  name: string;
  /** Shown to the model (and searched by `tool_search`). */
  description: string;
  /** Optional JSON Schema object validating `req.args` before `execute` is called. */
  schema?: Record<string, unknown>;
}

export interface ToolAudience {
  kind: "owner" | "contact" | "conversation";
  id?: string;
  speaker?: string;
  speaker_is_owner?: boolean;
}

export interface ToolExecuteRequest {
  /** The tool's declared short `name` (without the `plugin_<plugin>__` prefix). */
  name: string;
  /** Validated JSON object arguments supplied by the model (after any PreToolUse rewrites). */
  args: Record<string, unknown>;
  /** Stable UUID of the active conversation session (empty when run outside a conversation). */
  session_id: string;
  /** Active workspace directory (or user home directory). */
  cwd: string;
  /** Who the active run answers, omitted on scheduled cron/poke runs without an audience. */
  audience?: ToolAudience;
}

/** Up to 32 tools exported by this plugin. */
export const tools: ReadonlyArray<ToolDefinition>;

/**
 * Executes one of the declared `tools`. Returning a string passes that text to the model;
 * returning an object or array serializes it as JSON; returning null or undefined produces empty
 * output. Throwing an Error fails the tool call with secrets redacted from the message.
 */
export function execute(host: Host, req: ToolExecuteRequest): Promise<unknown> | unknown;

export type { Host, FetchInit, FetchResponse } from "./morph-plugin-host";
import type { Host } from "./morph-plugin-host";
