// The `host` object that Mister Morph gives a plugin's JavaScript module as the first argument of
// every function it calls. The module runs in an embedded JavaScript runtime (QuickJS), not in
// Node.js or a browser: there is no `fetch`, `require`, `process` or `window`, only this object,
// `console` (log, info, warn, error: written to the agent's log with the plugin's secrets taken
// out) and setTimeout, clearTimeout, setInterval and clearInterval.

/**
 * What the runtime gives a module to work with: a memory module (morph-plugin-memory.d.ts), a
 * hook module (morph-plugin-hooks.d.ts), a tools module (morph-plugin-tools.d.ts), a background
 * service module (morph-plugin-service.d.ts), a Canvas action module, and a channel module
 * (morph-plugin-channel.d.ts, which adds channel delivery helpers to it). There is no other
 * network or file access.
 */
export interface Host {
  /**
   * The plugin's settings (the manifest's `config`), by key, as the owner set them or their
   * defaults. Secrets are here in clear.
   */
  readonly config: Readonly<Record<string, string | number | boolean | undefined>>;

  /**
   * An HTTP request. A response of any status resolves (see `ok`); a request that gets no
   * response rejects.
   */
  fetch(url: string, init?: FetchInit): Promise<FetchResponse>;

  /** Values the module keeps between calls and restarts, as JSON, in the plugin's data folder. */
  readonly storage: {
    /** The value under a key; null when there is none. */
    get(key: string): Promise<unknown>;
    set(key: string, value: unknown): Promise<void>;
    delete(key: string): Promise<void>;
    /** Every key with its value. */
    all(): Promise<Record<string, unknown>>;
  };

  /**
   * Atomic bridge to the plugin's Console Canvas state (`<MORPH_PLUGIN_DATA>/state.json`, up to
   * 256 KB). `readState()` falls back to the optional seed `state.json` beside `canvas.entry`, or
   * `null` when neither exists; `writeState(value)` writes via temporary-file + atomic rename and
   * returns the new SHA-256 `revision`.
   */
  readonly canvas: {
    readState(): Promise<unknown>;
    writeState(value: unknown): Promise<{ revision: string }>;
  };

  readonly crypto: {
    /** The SHA-256 of a text, in base64url without padding. */
    sha256Base64URL(text: string): string;
    /** Random bytes as hex: 16 bytes unless told otherwise. */
    randomHex(bytes?: number): string;
  };

  /** Waits for a number of milliseconds. */
  sleep(ms: number): Promise<void>;
}

export interface FetchInit {
  /** GET unless given. */
  method?: string;
  headers?: Record<string, string>;
  /** The request's body, as text. Send JSON with JSON.stringify. */
  body?: string;
  /** How long the request may take, in milliseconds. */
  timeoutMs?: number;
}

export interface FetchResponse {
  /** True for a status from 200 to 299. */
  ok: boolean;
  status: number;
  /** The response's headers, with names in lower case. */
  headers: Record<string, string>;
  /** The body, as text. */
  text: string;
  /** The body, parsed as JSON; throws when it is not JSON. */
  json(): any;
}
