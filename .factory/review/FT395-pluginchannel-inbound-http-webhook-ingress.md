# Add inbound HTTP webhook ingress for JavaScript channel plugins

## factory · 2026-12-30 00:48
Enable JavaScript channel plugins (such as LINE and other webhook-driven platforms) to receive inbound HTTP webhook requests (`POST` / `GET`) through both `morph console` (managed runtimes) and standalone `morph plugins channel`, verifying platform signatures in `channel.js` and delivering normalized messages via `host.deliver(...)`.

### 1. Manifest Capability & `onWebhook` JS Module Contract
- Add `"webhook"` (`ChannelCapWebhook = "webhook"`) to `validChannelCapabilities` in `internal/plugins/channel.go`, and update `assets/schema/morph-plugin.schema.json` and `assets/schema/morph-plugin.example.json` (`internal/plugins/schema_test.go`).
- Extend the JS channel contract (`internal/channelruntime/pluginchannel`, `assets/schema/morph-plugin-channel.d.ts`, `assets/schema/morph-plugin-channel.example.js`):
  - Optional module export:
    `export function onWebhook(host: ChannelHost, req: WebhookRequest): MaybePromise<WebhookResponse | void>;`
  - `WebhookRequest`:
    - `method: string` (`"GET"`, `"POST"`, etc.)
    - `path: string` (subpath after `/webhooks/channel/<id>`, e.g. `""` or `"/events"`)
    - `query: string` (raw URL query string without leading `?`)
    - `headers: Record<string, string>` (lowercased header names)
    - `body: string` (request body as UTF-8 text)
    - `bodyBase64: string` (exact raw request body bytes in standard base64 so HMAC verification over raw bytes never suffers UTF-8 replacement corruption)
  - `WebhookResponse`:
    - `status?: number` (defaults to `200`)
    - `headers?: Record<string, string>` (defaults `content-type` to `"application/json"` when `body` is omitted or looks like JSON, else `"text/plain; charset=utf-8"`)
    - `body?: string` (defaults to `"{}"` when `status` is 2xx and `body` is omitted; empty for `204`).
- Note on `run(host)` lifecycle for webhook-only plugins:
  - A channel plugin with `"webhook"` capability may still export `run(host)` (for startup account check / `host.setStatus({ state: "online" })` and waiting until shutdown), OR if a `"webhook"`-capable plugin does not export `run(host)`, `pluginchannel` sets status `"online"` and keeps the host alive waiting on `<-ctx.Done()` instead of rejecting at startup or tight-looping!

### 2. Webhook Dispatch Registry & HTTP Surfaces
- In `internal/channelruntime/pluginchannel`:
  - Enforce a `1 << 20` (1 MB) max webhook request body limit (`http.StatusRequestEntityTooLarge` / `413` when exceeded) and a per-webhook call timeout (e.g. `30s`) bound to the request context.
  - Provide an in-process registry or `RunOptions.OnWebhookHandler func(http.Handler)` callback (and clean unregistration on runtime shutdown) mapping `channelID -> http.Handler` while the plugin channel runtime is active, declares `"webhook"`, and exports `onWebhook`.
- **Console HTTP Server (`cmd/mistermorph/consolecmd/`)**:
  - Mount `/webhooks/channel/{id}` and `/webhooks/channel/{id}/...` on the Console HTTP mux **outside** `withAuth` (external webhook senders like LINE do not carry Console session tokens; signature verification happens inside `onWebhook`, and unknown/inactive/non-webhook channels immediately return `404 Not Found`).
- **Standalone CLI (`cmd/mistermorph/pluginscmd/channel.go`)**:
  - Add `--webhook-listen <addr>` (e.g. `127.0.0.1:8788`) to `morph plugins channel` to serve `/webhooks/channel/<id>` (and also mount `/webhooks/channel/<id>` on the daemon `--server-listen` HTTP server when `--server-listen` is configured without Console auth blocking that path, or via `--webhook-listen`).

### 3. Contract Tests, Documentation & Verification
- Update `assets/schema/morph-plugin.schema.json`, `assets/schema/morph-plugin.example.json`, `assets/schema/morph-plugin-channel.d.ts`, `assets/schema/morph-plugin-channel.example.js`, `docs/plugins.md`, and `web/vitepress/docs/guide/plugins.md` so `internal/plugins/schema_test.go` and `internal/channelruntime/pluginchannel/example_module_test.go` pass.
- Add offline unit/integration tests covering:
  1. Webhook-only JS channel plugin receiving a signed `POST /webhooks/channel/testchan` payload, verifying `headers` and `bodyBase64`, returning `401` on bad signature and `200` + `host.deliver(...)` -> `sendText` reply (with `interactionToken` / `replyToken` round-trip) on valid signature.
  2. `413 Request Entity Too Large` when body exceeds 1 MB, and `404` when the channel is stopped or lacks `"webhook"` capability.
  3. Console HTTP server forwarding `/webhooks/channel/{id}` without requiring Console login password while keeping `/api/*` auth intact.
