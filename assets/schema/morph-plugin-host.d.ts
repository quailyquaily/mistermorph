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
   * 1 MB). `readState()` falls back to the optional seed `state.json` beside `canvas.entry`, or
   * `null` when neither exists; `writeState(value)` writes via temporary-file + atomic rename and
   * returns the new SHA-256 `revision`.
   */
  readonly canvas: {
    readState(): Promise<unknown>;
    writeState(value: unknown): Promise<{ revision: string }>;
  };

  /**
   * Digests, HMAC, gzip, AES, Ed25519 and X25519, done by the runtime: what a channel needs to
   * check a webhook's signature, read a compressed frame, or encrypt and decrypt media.
   */
  readonly crypto: HostCrypto;

  /**
   * Image generation, editing, route status, and studio gallery lineage backed by the runtime's
   * configured LLM image route (`llm.routes.image` / `llm.profiles`). Resolves only when the
   * calling plugin declares `"capabilities": ["image"]` in `.morph-plugin/plugin.json`; otherwise
   * every method rejects with `capability_not_declared` (status 403).
   */
  readonly image: ImageHost;

  /**
   * Read-only priced LLM model catalog (per-million token prices, context tiers, context windows,
   * and latest-generation flags). Resolves only when the calling plugin declares
   * `"capabilities": ["models"]` in `.morph-plugin/plugin.json`; otherwise `catalog()` rejects with
   * `capability_not_declared` (status 403).
   */
  readonly models: ModelsHost;

  /**
   * Multi-topic Console conversation orchestration. Resolves only when the calling plugin declares
   * `"capabilities": ["orchestration"]` in `.morph-plugin/plugin.json`; otherwise every method
   * rejects with `capability_not_declared` (status 403).
   */
  readonly topics: TopicsHost;

  /** Waits for a number of milliseconds. */
  sleep(ms: number): Promise<void>;
}

/**
 * Bytes given to a `host.crypto` method: a string stands for its UTF-8 bytes, and
 * `{ base64 }` for the bytes it encodes (standard or URL-safe base64, with or without padding).
 */
export type CryptoInput = string | { base64: string };

/**
 * An AES cipher by key size and mode. ECB and CBC pad with PKCS#7. GCM puts its 16-byte tag
 * after the ciphertext.
 */
export type AESAlgorithm =
  | "aes-128-ecb"
  | "aes-256-ecb"
  | "aes-128-cbc"
  | "aes-256-cbc"
  | "aes-128-gcm"
  | "aes-256-gcm";

/**
 * Every method but the two cache-file ones returns at once, and throws an Error when it is given
 * something it cannot use (a key of the wrong size, text that is not base64, data that fails its
 * check): none returns a partial result. Keys, IVs and binary results are base64; a base64
 * argument may be standard or URL-safe, with or without padding, and a result is standard base64
 * with padding unless said otherwise.
 */
export interface HostCrypto {
  /** The SHA-256 of a text, in base64url without padding. */
  sha256Base64URL(text: string): string;
  /** Random bytes as hex: 16 bytes unless told otherwise. */
  randomHex(bytes?: number): string;

  /** The SHA-256 of the data, as lower-case hex. */
  sha256Hex(data: CryptoInput): string;
  /** The MD5 of the data, as lower-case hex. For protocols that ask for it; not for security. */
  md5Hex(data: CryptoInput): string;
  /** The HMAC-SHA256 of the data under a key, as lower-case hex. */
  hmacSha256Hex(key: CryptoInput, data: CryptoInput): string;
  /**
   * The HMAC-SHA256 of the data under a key, as standard base64 with padding: the form of a
   * webhook signature header such as `X-Line-Signature`.
   */
  hmacSha256Base64(key: CryptoInput, data: CryptoInput): string;

  /** Gzips the data (up to 8 MB) and returns the result as base64. */
  gzipBase64(data: CryptoInput): string;
  /**
   * Decompresses gzip data given as base64 and returns the bytes as base64. Throws when they
   * come to more than `maxBytes`: 8 MB (8388608) unless given, and never more than that.
   */
  gunzipBase64(base64: string, maxBytes?: number): string;
  /** As `gunzipBase64`, returning the bytes as UTF-8 text; throws when they are not UTF-8. */
  gunzipText(base64: string, maxBytes?: number): string;

  /**
   * Encrypts up to 8 MB of data in memory and returns the ciphertext as base64. With no
   * `ivBase64`, CBC and GCM make a random IV and put it before the ciphertext (16 bytes for
   * CBC, 12 for GCM); with one, the result is the ciphertext alone.
   */
  aesEncryptBase64(req: AESBufferRequest): string;
  /**
   * Decrypts what `aesEncryptBase64` returned and returns the plain bytes as base64. With no
   * `ivBase64`, CBC and GCM read the IV from the start of the data. Throws when the plain bytes
   * come to more than 8 MB. Only GCM checks the data: it throws on a wrong key, IV or AAD and
   * on data that was changed. ECB and CBC throw only on a length that is not whole blocks or on
   * bad padding, which a wrong key usually but not always gives; they may return wrong bytes.
   */
  aesDecryptBase64(req: AESBufferRequest): string;

  /**
   * Channel modules only, with `file_cache_dir` set. Encrypts a file of the cache into a new
   * file of the cache, a block at a time, so the file's bytes never enter the module's memory.
   * The input may be as large as the channel's `max_file_bytes`. Rejects, leaving no file, when
   * `inputPath` is not a file inside the cache or the cipher fails.
   *
   * The file ECB and CBC write is what `aesEncryptBase64` returns for the same bytes. The file
   * GCM writes is in a format of its own, which only `aesDecryptCacheFile` reads: the 12-byte
   * nonce, then the file in chunks of up to 64 KiB of plaintext, each a 4-byte big-endian length
   * followed by its ciphertext and tag, sealed with its number and whether it is the last.
   */
  aesEncryptCacheFile(req: AESCacheFileRequest): Promise<ProcessedCacheFile>;
  /**
   * Channel modules only, with `file_cache_dir` set. Decrypts a file of the cache into a new
   * file of the cache, as `aesEncryptCacheFile` encrypts one. With no `ivBase64`, CBC reads the
   * IV from the start of the file. Only GCM checks the file: it rejects, leaving no file, on a
   * wrong key or AAD and on a file that was changed or cut short. ECB and CBC reject only on a
   * length that is not whole blocks or on bad padding, which a wrong key usually but not always
   * gives; for a changed file they may write wrong bytes.
   */
  aesDecryptCacheFile(req: AESCacheFileRequest): Promise<ProcessedCacheFile>;

  /**
   * Signs the data with an Ed25519 key and returns the 64-byte signature as base64, or as
   * base64url without padding with `urlSafe`: the third part of an EdDSA JWT.
   */
  ed25519SignBase64(req: Ed25519SignRequest): string;
  /**
   * The X25519 private key of an Ed25519 key (a 32-byte seed or the 64-byte private key): the
   * first half of the SHA-512 of its seed, clamped.
   */
  ed25519PrivateToX25519Base64(privateKeyBase64: string): string;
  /**
   * The X25519 public key of a 32-byte Ed25519 public key; throws when it is not on the curve or
   * is a low-order point, which has no usable X25519 key.
   */
  ed25519PublicToX25519Base64(publicKeyBase64: string): string;
  /** The 32-byte secret two parties share: X25519 of one's private key and the other's public key. */
  x25519SharedKeyBase64(req: X25519SharedKeyRequest): string;
}

export interface AESBufferRequest {
  algorithm: AESAlgorithm;
  /** 16 bytes for an aes-128 algorithm, 32 for an aes-256 one. */
  keyBase64: string;
  /** CBC: 16 bytes. GCM: the 12-byte nonce. Not for ECB. */
  ivBase64?: string;
  /** GCM only: data the tag covers besides the ciphertext. */
  aadBase64?: string;
  /** What to encrypt, or the ciphertext to decrypt. */
  data: CryptoInput;
}

export interface AESCacheFileRequest {
  algorithm: AESAlgorithm;
  /** 16 bytes for an aes-128 algorithm, 32 for an aes-256 one. */
  keyBase64: string;
  /**
   * CBC: 16 bytes; a file encrypted with one has no IV at its start. GCM: the 12-byte nonce to
   * encrypt with; the encrypted file always starts with its nonce. Not for ECB.
   */
  ivBase64?: string;
  /** GCM only: data the tags cover besides the ciphertext. */
  aadBase64?: string;
  /** A file in `file_cache_dir`: an absolute path, or one relative to that folder. */
  inputPath: string;
  /** A name for the new file; the input's name unless given. */
  fileName?: string;
}

/** The file an AES cache-file method wrote, in the channel's folder of `file_cache_dir`. */
export interface ProcessedCacheFile {
  /** The absolute path of the new file: a random prefix and `fileName`. */
  path: string;
  /** The file's name, made safe, without the prefix. */
  fileName: string;
  /** The size of the new file, in bytes. */
  size: number;
  /** The MD5 of the new file, as lower-case hex. */
  md5Hex: string;
  /** The SHA-256 of the new file, as lower-case hex. */
  sha256Hex: string;
}

export interface Ed25519SignRequest {
  /** A 32-byte seed or the 64-byte private key. */
  privateKeyBase64: string;
  data: CryptoInput;
  /** Return the signature as base64url without padding. */
  urlSafe?: boolean;
}

export interface X25519SharedKeyRequest {
  /** A 32-byte X25519 private key. */
  privateKeyBase64: string;
  /** The other party's 32-byte X25519 public key. */
  publicKeyBase64: string;
}

export interface FetchInit {
  /** GET unless given. */
  method?: string;
  headers?: Record<string, string>;
  /** The request's body, as text. Send JSON with JSON.stringify. */
  body?: string;
  /**
   * How long the request may take, in milliseconds. Without it a request is given 45 seconds; a
   * long poll that waits longer says so here.
   */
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

export interface TopicsHost {
  /** Creates a new Console topic (optionally in a fresh git worktree and/or submitting an initial task). */
  create(req: TopicCreateRequest): Promise<TopicCreateResult>;
  /** Sends a message to a Console session, optionally holding delivery unless idle past `only_if_idle_ms`. */
  send(req: TopicSendRequest): Promise<TopicSendResult>;
  /** Inspects state, waiting prompts, latest reply, workspace, and token spend for up to 128 sessions. */
  status(req: TopicStatusRequest | string[]): Promise<TopicStatusResult>;
  /** Reads recent secret-redacted user/assistant messages (newest last; default 20, max 100). */
  read(req: TopicReadRequest | string, limit?: number): Promise<TopicReadResult>;
  /** Cancels any active run or direct-coder turn in the target Console session. */
  stop(req: TopicStopRequest | string): Promise<TopicStopResult>;
}

export interface TopicCreateRequest {
  title: string;
  task?: string;
  workspace?: string;
  worktree?: "inherit" | "new";
  coder?: string;
  role?: string;
  model_profile?: string;
  origin_session?: string;
  attach_plugins?: string[];
}

export interface TopicCreateResult {
  topic_id: string;
  session_id: string;
  task_id?: string;
  workspace_dir?: string;
}

export interface TopicSendRequest {
  session_id: string;
  text: string;
  only_if_idle_ms?: number;
}

export interface TopicSendResult {
  delivered: boolean;
  reason?: "running" | "waiting" | "settling";
  state?: string;
  task_id?: string;
  session_id?: string;
}

export interface TopicStatusRequest {
  sessions: string[];
}

export interface TopicUsage {
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  cost_usd: number;
}

export interface TopicSessionStatus {
  exists: boolean;
  state?: "idle" | "running" | "waiting" | "done" | "error";
  updated_at?: string;
  settled_at?: string;
  waiting_kind?: "approval" | "question";
  ask_summary?: string;
  last_reply?: string;
  workspace_dir?: string;
  coder?: string;
  usage?: TopicUsage;
}

export interface TopicStatusResult {
  sessions: Record<string, TopicSessionStatus>;
}

export interface TopicReadRequest {
  session_id: string;
  limit?: number;
}

export interface TopicMessage {
  role: "user" | "assistant";
  text: string;
  created_at: string;
}

export interface TopicReadResult {
  session_id: string;
  messages: TopicMessage[];
}

export interface TopicStopRequest {
  session_id: string;
}

export interface TopicStopResult {
  stopped: boolean;
}

export interface ModelsHost {
  /** Reads the active priced LLM model catalog (including custom `llm.pricing_file` overrides). */
  catalog(): Promise<ModelsCatalog>;
}

export interface PricedModelRates {
  input: number;
  output: number;
  cached_input?: number;
  cache_write?: number;
}

export interface PricedModelTier extends PricedModelRates {
  max_input_tokens?: number;
}

export interface PricedModel extends PricedModelRates {
  provider: string;
  model: string;
  tiers?: PricedModelTier[];
  context_window_tokens?: number;
  max_output_tokens?: number;
  latest: boolean;
}

export interface ModelsCatalog {
  models: PricedModel[];
  latest_checked_at?: string;
}

export interface ImageHost {
  /** Inspects whether an LLM image route/profile is configured and ready. */
  status(): Promise<ImageRouteStatus>;
  /** Generates an image via the active LLM image route and writes it inside `file_cache_dir` or `workspace_dir`. */
  generate(req: ImageGenerateRequest): Promise<ImageOperationResult>;
  /** Edits a local or active session image via the active LLM image route. */
  edit(req: ImageEditRequest): Promise<ImageOperationResult>;
  /** Lists recent generated and edited images recorded in the studio gallery (with bounded thumbnails, plus an optional larger preview for `preview_id`). */
  history(req?: { limit?: number; preview_id?: string }): Promise<ImageHistoryResult>;
  /** Clears the studio gallery history list (leaves generated image files on disk untouched). */
  clearHistory(): Promise<{ cleared: boolean }>;
}

export interface ImageRouteStatus {
  configured: boolean;
  profile?: string;
  provider?: string;
  model?: string;
  error?: string;
}

export interface ImageGenerateRequest {
  prompt: string;
  output_path?: string;
}

export interface ImageEditRequest {
  prompt: string;
  input_path?: string;
  use_active_image?: boolean;
  output_path?: string;
}

export interface ImageOutputMeta {
  path: string;
  mime_type: string;
  bytes: number;
  revised_prompt?: string;
}

export interface ImageOperationResult {
  image: ImageOutputMeta;
  model?: string;
  provider?: string;
  entry_id?: string;
  active_image_id?: string;
  usage?: Record<string, unknown>;
}

export interface ImageGalleryEntry {
  id: string;
  path: string;
  mime_type: string;
  bytes: number;
  width?: number;
  height?: number;
  missing?: boolean;
  thumbnail_data_url?: string;
  preview_data_url?: string;
  source: "image_generate" | "image_edit" | string;
  parent_ids?: string[];
  prompt?: string;
  revised_prompt?: string;
  provider?: string;
  model?: string;
  session_id?: string;
  created_at: string;
}

export interface ImageHistoryResult {
  status: ImageRouteStatus;
  items: ImageGalleryEntry[];
}
