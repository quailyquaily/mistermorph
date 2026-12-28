// @ts-check
// A background JavaScript service module to start from (morph-plugin-service.d.ts).
// Copy it to your plugin as service.js and declare `"service": { "entry": "service.js" }` in
// .morph-plugin/plugin.json.

/** @typedef {import("./morph-plugin-service").Host} Host */
/** @typedef {import("./morph-plugin-service").ServiceSignal} ServiceSignal */
/** @typedef {import("./morph-plugin-service").ServiceRunResult} ServiceRunResult */

/**
 * Polls an HTTP status endpoint while the plugin is enabled and mirrors the latest snapshot into
 * the plugin's Console Canvas state (`<MORPH_PLUGIN_DATA>/state.json`).
 * @param {Host} host
 * @param {ServiceSignal} signal
 * @returns {Promise<ServiceRunResult | void>}
 */
export async function run(host, signal) {
  const url = String(host.config.server_url || "").replace(/\/+$/, "");
  const pollMs = Math.max(1000, Number(host.config.poll_ms) || 15000);

  while (!signal.aborted) {
    if (url) {
      const res = await host.fetch(url + "/status", {
        headers: host.config.api_key ? { Authorization: "Bearer " + String(host.config.api_key) } : {},
        timeoutMs: 10000,
      });
      if (res.ok) {
        const payload = res.json();
        await host.storage.set("last_ok_at", payload.updated_at || "");
        await host.canvas.writeState({ ok: true, status: payload });
      }
    }
    await host.sleep(pollMs);
  }
}
