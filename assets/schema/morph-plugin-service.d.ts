// The interface of a managed background JavaScript service module.
//
// A plugin's manifest names the module: "service": { "entry": "service.js" }. While the plugin is
// enabled and its required config settings are present, Mister Morph runs `run(host, signal)` in a
// dedicated moejs runtime without consuming LLM tokens, supervises restarts with bounded backoff,
// and tears the worker down when the plugin is disabled, updated, reconfigured, or removed.
//
// See docs/plugins.md, "Background JavaScript service", and morph-plugin-service.example.js beside
// this file.

export interface ServiceSignal {
  /**
   * Flips to `true` when the runtime is tearing down the service (plugin disabled, updated,
   * reconfigured, removed, or agent shutting down). In-flight `host.sleep` and `host.fetch` calls
   * wake automatically when `aborted` flips.
   */
  readonly aborted: boolean;
}

export interface ServiceRunResult {
  /**
   * Optional delay in milliseconds (clamped to 100 ms .. 1 hour) before the supervisor calls `run`
   * again after a clean return. When omitted, bounded exponential backoff (1 s .. 60 s) is used.
   */
  retryAfterMs?: number;
}

/**
 * Main background worker entrypoint. May loop until `signal.aborted` becomes true, or perform one
 * polling cycle and return `{ retryAfterMs }` to schedule the next cycle.
 */
export function run(host: Host, signal: ServiceSignal): Promise<ServiceRunResult | void> | ServiceRunResult | void;

export type { Host, FetchInit, FetchResponse } from "./morph-plugin-host";
import type { Host } from "./morph-plugin-host";
