// The interface of a plugin that keeps the agent's memories.
//
// A plugin's manifest names the module: "memory": { "entry": "memory.js" }. The module is an ES
// module that exports the functions below. Mister Morph calls them; the module talks to the
// service the memories are kept in. See docs/plugins.md, "A plugin that keeps the memories",
// and morph-plugin-memory.example.js beside this file.
//
// To have an editor check a module against this file, start it with:
//
//   // @ts-check
//   /** @typedef {import("./morph-plugin-memory").Host} Host */

/**
 * Whose memories a call is for: "owner", "contact-<contact id>" or "group-<conversation key>".
 * The runtime sets it from who the run answers; the model never writes it. A module that keeps
 * every call under its scope keeps people's memories apart.
 */
export type Scope = string;

/** One memory. */
export interface Memory {
  /** What the service calls it. `forget` is given it back. */
  id: string;
  /** The memory as the model reads it: one fact, in plain text. */
  text: string;
}

export interface SearchRequest {
  scope: Scope;
  /** What to look for: the person's message before a run, or the model's own words. */
  query: string;
  /** How many memories to return at most, from 1 to 50. */
  limit: number;
}

export interface AddRequest {
  scope: Scope;
  /** One fact, to be kept as it is written. */
  text: string;
}

/** One message of an exchange. */
export interface ExchangeMessage {
  role: "user" | "assistant";
  content: string;
}

export interface IngestRequest {
  scope: Scope;
  /** Names the conversation; the same for every exchange of it. */
  session: string;
  /**
   * A finished exchange, in order: the person's message, what they sent while the agent worked
   * with the reply each got, and the final reply.
   */
  messages: ExchangeMessage[];
}

export interface ForgetRequest {
  scope: Scope;
  /** The id of a memory that `search` returned. */
  id: string;
}

/**
 * Looks for the memories that bear on a query, best first. Required.
 * Called before a run, with the person's message, and for the model's `memory_search` tool.
 */
export function search(host: Host, req: SearchRequest): Promise<Memory[]> | Memory[];

/**
 * Keeps one fact. Optional: without it the model has no `memory_save` tool.
 * May return the new memory's id.
 */
export function add(host: Host, req: AddRequest): Promise<{ id?: string } | void> | { id?: string } | void;

/**
 * Takes a finished exchange for the service to pick what is worth keeping. Optional.
 * Called in the background after a run's reply is final; the model does not wait for it.
 */
export function ingest(host: Host, req: IngestRequest): Promise<void> | void;

/**
 * Deletes one memory. Optional: without it the model has no `memory_forget` tool.
 */
export function forget(host: Host, req: ForgetRequest): Promise<void> | void;

// A function that throws fails the call. The model is shown the error's message, with the
// plugin's secret settings taken out.

export type { Host, FetchInit, FetchResponse } from "./morph-plugin-host";
import type { Host } from "./morph-plugin-host";

// The module also has `console` (log, info, warn, error: written to the agent's log) and
// setTimeout, clearTimeout, setInterval and clearInterval.
