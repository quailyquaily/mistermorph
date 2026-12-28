// The interface of an in-process JavaScript hook handler (`"type": "js"` in a plugin's hooks) and
// a JavaScript Console Canvas action handler (`"entry"` in `canvas.actions[]`).
//
// See docs/plugins.md, "JavaScript hooks", and morph-plugin-hooks.example.js beside this file.
//
// To have an editor check a module against this file, start it with:
//
//   // @ts-check
//   /** @typedef {import("./morph-plugin-hooks").Host} Host */
//   /** @typedef {import("./morph-plugin-hooks").HookInput} HookInput */
//   /** @typedef {import("./morph-plugin-hooks").HookOutput} HookOutput */

export interface HookAudience {
  kind: "owner" | "contact" | "conversation";
  id?: string;
  speaker?: string;
  speaker_is_owner?: boolean;
}

/**
 * The event payload passed to a JS hook handler, identical in shape to what command hooks read on
 * standard input (morph-plugin-hook-input.schema.json).
 */
export interface HookInput {
  session_id: string;
  transcript_path: string;
  cwd: string;
  permission_mode: string;
  hook_event_name:
    | "SessionStart"
    | "UserPromptSubmit"
    | "PreToolUse"
    | "PostToolUse"
    | "PostToolUseFailure"
    | "Stop"
    | "TurnEnd";
  audience?: HookAudience;
  source?: string;
  prompt?: string;
  steer?: boolean;
  tool_name?: string;
  tool_input?: Record<string, unknown>;
  tool_use_id?: string;
  tool_response?: string;
  error?: string;
  agent_id?: string;
  agent_type?: string;
  stop_hook_active?: boolean;
  last_assistant_message?: string;
  steers?: Array<{ prompt: string; reply: string }>;
}

export interface HookSpecificOutput {
  hookEventName?: string;
  additionalContext?: string;
  permissionDecision?: "allow" | "deny" | "ask";
  permissionDecisionReason?: string;
  updatedInput?: Record<string, unknown>;
}

/**
 * What a JS hook handler may return (morph-plugin-hook-output.schema.json):
 * - An object in HookOutput shape (or a JSON string encoding one)
 * - A plain string (added as additionalContext text)
 * - null or undefined (no-op)
 * Throwing an Error blocks on PreToolUse and Stop with the error's message (with plugin secrets
 * redacted) and is logged as a non-fatal no-op on other events.
 */
export interface HookOutput {
  decision?: "block" | "approve";
  reason?: string;
  systemMessage?: string;
  additionalContext?: string;
  additional_context?: string;
  hookSpecificOutput?: HookSpecificOutput;
}

export interface CanvasActionWorkspace {
  name: string;
  dir: string;
  source: string;
  git: { host: string; repo: string; branch: string } | null;
}

export interface CanvasActionInput {
  plugin: string;
  action: string;
  args: Record<string, unknown>;
  workspace?: CanvasActionWorkspace | null;
}

/**
 * Default export name called when a `"type": "js"` hook omits `"export"`. Each invocation runs in
 * a short-lived VM; persist state across calls with `host.storage` (`js_hooks_state.json`) or
 * `host.canvas`.
 */
export function onHook(host: Host, input: HookInput): Promise<HookOutput | string | null | void> | HookOutput | string | null | void;

/**
 * Default export name called when a Canvas action with `"entry"` omits `"export"`. Throwing an
 * Error fails the action and surfaces the redacted error message to the page.
 */
export function onAction(host: Host, input: CanvasActionInput): Promise<unknown> | unknown;

export type { Host, FetchInit, FetchResponse } from "./morph-plugin-host";
import type { Host } from "./morph-plugin-host";
