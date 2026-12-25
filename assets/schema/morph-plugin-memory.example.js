// @ts-check
// A memory module to start from: every function of the interface (morph-plugin-memory.d.ts),
// against a made-up HTTP service. Copy it to your plugin as memory.js, name it in the manifest
// with "memory": { "entry": "memory.js" }, and put your service's requests in place of these.
//
// It reads two settings, which the plugin's manifest declares under "config":
//   server_url  (string)  where the service is
//   api_key     (secret)  its key

/** @typedef {import("./morph-plugin-memory").Host} Host */
/** @typedef {import("./morph-plugin-memory").SearchRequest} SearchRequest */
/** @typedef {import("./morph-plugin-memory").AddRequest} AddRequest */
/** @typedef {import("./morph-plugin-memory").IngestRequest} IngestRequest */
/** @typedef {import("./morph-plugin-memory").ForgetRequest} ForgetRequest */

/**
 * One request to the service. A status outside 200-299 is an error: it fails the call, and the
 * model is shown its message.
 * @param {Host} host
 * @param {string} method
 * @param {string} path
 * @param {unknown} [body]
 */
async function call(host, method, path, body) {
  const base = String(host.config.server_url || "").replace(/\/+$/, "");
  const res = await host.fetch(base + path, {
    method,
    headers: { "Content-Type": "application/json", Authorization: "Bearer " + String(host.config.api_key || "") },
    body: body === undefined ? "" : JSON.stringify(body),
    timeoutMs: 20000,
  });
  if (!res.ok) throw new Error("the memory service answered " + res.status);
  return res.text ? res.json() : null;
}

/**
 * Required. The memories that bear on req.query, best first, at most req.limit of them.
 * @param {Host} host
 * @param {SearchRequest} req
 */
export async function search(host, req) {
  // req.scope says whose memories these are. Send it with every request, so that one person's
  // memories never reach another.
  const data = await call(host, "POST", "/search", { scope: req.scope, query: req.query, limit: req.limit });
  return ((data && data.results) || []).map((/** @type {any} */ m) => ({ id: String(m.id), text: String(m.text) }));
}

/**
 * Optional. Keeps one fact as it is written. Leave it out and the model cannot save.
 * @param {Host} host
 * @param {AddRequest} req
 */
export async function add(host, req) {
  const data = await call(host, "POST", "/memories", { scope: req.scope, text: req.text });
  return { id: data && data.id ? String(data.id) : "" };
}

/**
 * Optional. A finished exchange, for the service to pick what is worth keeping. It runs in the
 * background after the reply is sent.
 * @param {Host} host
 * @param {IngestRequest} req
 */
export async function ingest(host, req) {
  await call(host, "POST", "/exchanges", { scope: req.scope, session: req.session, messages: req.messages });
  // host.storage keeps values between calls and restarts.
  await host.storage.set("last_ingest", new Date().toISOString());
}

/**
 * Optional. Deletes one memory. Leave it out and the model cannot delete.
 * @param {Host} host
 * @param {ForgetRequest} req
 */
export async function forget(host, req) {
  await call(host, "DELETE", "/memories/" + encodeURIComponent(req.id) + "?scope=" + encodeURIComponent(req.scope));
}
