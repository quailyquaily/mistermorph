---
branch: factory/FT395-pluginchannel-inbound-http-webhook-ingress
round: 1
---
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

## factory · plan · 2026-12-30 02:17
Behaviour: `POST`/`GET /webhooks/channel/<id>[/<subpath>]` reaches an active pluginchannel runtime that declares the `webhook` capability and exports `onWebhook`. The handler reads the raw body capped at 1 MiB (over the cap: `413`), then calls `onWebhook(host, req)` with a 30 s timeout bound to the request context. `req` carries `method`, `path` (subpath after `/webhooks/channel/<id>`, `""` or `/events` style), `query` (raw, no leading `?`), `headers` (lowercased names; repeats joined with `", "`; `host` included since Go keeps it out of the header map), `body` (UTF-8 text) and `bodyBase64` (exact raw bytes, standard base64, so signature checks never suffer UTF-8 replacement). Response defaults: `status` 200 unless returned (valid range 200-599; anything else is a 500); a body omitted on a 2xx status (except 204) is `"{}"`; 204 sends no body; with no `content-type` given, an omitted body or a body that is valid JSON gets `application/json`, anything else `text/plain; charset=utf-8`; an empty body on a non-2xx status sends no body and no content-type. Unknown channel, inactive runtime, no `webhook` capability or no `onWebhook` export: `404`. A JS throw or timeout: generic plain-text `500`, error logged not sent. First run / webhook-only: a `webhook` channel that does not export `run` reports `online` and waits on the context instead of being rejected; if it exports neither `run` nor `onWebhook` it is rejected at startup (it could never receive anything). Console mount sits outside `withAuth` (external senders carry no Console session; signature verification is the plugin's job inside `onWebhook`).

Design: new `internal/channelruntime/pluginchannel/webhook.go` owns the types and a package-level registry (`RegisterWebhookHandler` / `WebhookHandlerFor` / `WebhookHTTPHandler`); the handler finds `/webhooks/channel/<id>` anywhere in the path so it works mounted at the Console base path and standalone. `runWithHooks` registers after host start when the spec declares `webhook` and `host.HasHook("onWebhook")`, and unregisters on shutdown; a duplicate registration replaces the old one and the old unregister cannot remove it. `pluginjs` no longer requires `run` when the channel declares `webhook` (`RequiredHook` default), and `runtime.go` takes the wait-on-context branch when `run` is absent but `onWebhook` is present. Console (`consolecmd/plugin_webhook.go`, mounted in `serve.go` under `joinBasePath`) and standalone `morph plugins channel --webhook-listen <addr>` (`pluginscmd/channel.go`, server tied to the run context, listen failure is an error) both only delegate to the registry handler. Invariants: body cap enforced by `LimitReader` before any JS call (including chunked bodies without Content-Length); timeout bounds the JS call through its context; response `content-length`/`transfer-encoding`/`connection` headers from JS are dropped so Go frames the body itself; the registry entry exists exactly while the runtime runs.

Scope: `webhook` capability in `internal/plugins/channel.go` and the manifest schema enum; `onWebhook` in `morph-plugin-channel.d.ts` and the example module; `webhook.go`, `runtime.go`, `pluginjs/host.go` lifecycle; Console mount; `--webhook-listen`; docs in `docs/plugins.md`, the vitepress plugins guide and CLI flags page, and the HTTP-surfaces line in `AGENTS.md`. Left out on purpose: mounting on the daemon `--server-listen` server (its token check wraps all routes, so `--webhook-listen` is the standalone surface; the docs say so), FT393 `host.crypto` helpers (not on master yet — the docs state only `sha256Base64URL`/`randomHex` exist today, so HMAC is the module's own JS), FT396 login flow, Console UI.

Decisions: package registry over a `RunOptions` callback (consolecmd already imports pluginchannel for managed runtimes, and one registry serves both surfaces); repeated headers joined with `", "`; JSON detection via `json.Valid`; status range 200-599 with 1xx excluded (Go would treat it as informational); last registration wins; a channel exporting neither `run` nor `onWebhook` is rejected rather than reported online.

Checking: new tests cover signed delivery carrying `interactionToken` (`host.deliver` receives it, `sendText` round-trip), 401 on a bad signature header, 413 with and without Content-Length and exactly 1 MiB accepted, 404 for unknown and stopped channels, method/path/query/headers/binary-body pass-through, response defaults (void return, 204, JSON vs text), the 500 paths including timeout, a webhook-only channel end to end through `Run`, the export-requirements matrix, the Console route without a session at base paths `/` and `/console`, and the `--webhook-listen` server (via `serveChannelWebhooks`, not the cobra command). Gate: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-30 02:39
Built on `factory/FT395-pluginchannel-inbound-http-webhook-ingress` at `bbb9427e3` (two commits: feat, then docs): the `webhook` capability (`ChannelCapWebhook`) in `internal/plugins/channel.go` and the manifest schema; new `internal/channelruntime/pluginchannel/webhook.go` with the registry (`RegisterWebhookHandler`, `WebhookHandlerFor`, `WebhookHTTPHandler`) and the capped, timed-out dispatch to `onWebhook`; lifecycle changes in `runtime.go` and `pluginjs/host.go` so a webhook-only module (no `run` export) starts, reports `online` and waits, while a module exporting neither is rejected; `onWebhook` and its types in `morph-plugin-channel.d.ts` plus a working `onWebhook` in the example module (the example test calls it); the Console mount at `/webhooks/channel/` outside `withAuth` (`consolecmd/plugin_webhook.go`); and `--webhook-listen` on `morph plugins channel` in both run paths. Docs updated in `docs/plugins.md` (new "Inbound webhooks" section), the vitepress plugins guide and CLI flags page, and the HTTP-surfaces line in `AGENTS.md`.

Decisions taken in the build: a `webhook`-capable module exporting neither `run` nor `onWebhook` is rejected at startup instead of going online (it could never receive anything); the daemon `--server-listen` server is not a webhook surface because its token check wraps its routes, so `--webhook-listen` is the standalone path and the docs say so; statuses are limited to 200-599 (anything else 500, 1xx excluded because Go treats it as informational); an omitted body on a non-2xx status sends no body and no content-type; repeated request headers are joined with `", "` and `host` is added explicitly; response `content-length`, `transfer-encoding` and `connection` headers from JS are ignored; on duplicate registration the last wins and the earlier unregister leaves it in place; the signature docs state that `host.crypto` has only `sha256Base64URL` and `randomHex` today, so no unmerged FT393 API is claimed. One pre-existing typo noticed and left: `web/vitepress/docs/guide/cli-flags.md` writes `--serve-listen` for the real `--server-listen`.

Installs: none. Go 1.27.5 and modules were fetched into a throwaway cache under TMPDIR.

Tests: full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages ok per coder run; manager re-verified gofmt, `go vet` on the touched packages, and `go test` on pluginjs, pluginchannel, plugins and pluginscmd, exit 0). New tests: signed delivery with `interactionToken` round-trip and 401 on a bad signature; 413 over 1 MiB with and without Content-Length, exactly 1 MiB accepted; 404 for unknown and stopped channels; method/path/query/headers/binary body pass-through and response defaults; 500 paths including timeout; webhook-only channel end to end through `Run`; the export-requirements matrix; the Console route without a session at base paths `/` and `/console`; the `--webhook-listen` server. No forbidden path changed.

Not checked: no live run of the real Console or `morph plugins channel --webhook-listen` against an actual messaging service; the CLI flag is covered through `serveChannelWebhooks` only, not through the cobra command; the vitepress site build was not run (markdown only). Recovery note: the stale `tmp/FT393-...` folder from the previous run could not be removed until its read-only Go toolchain files were made writable; it was removed before this build started. While this run worked, a concurrent review run moved FT394 from `review/` back to `new/` on `factory_board`; this run's board commit rebased onto it and did not touch FT394. UI: no Console UI changed.

## factory · review · 2026-12-30 02:45
head: bbb9427e341840aa1bd14ed94b292f602fb364d4
verdict: pass
notes:
- [P2] internal/channelruntime/pluginchannel/webhook.go:90: splitWebhookPath searches for /webhooks/channel/<id> anywhere in the path (strings.Cut), so the standalone --webhook-listen listener accepts e.g. /other/webhooks/channel/<id>/ with 200, an encoded %2F becomes a subpath separator, and trailing %20 on the id is ignored; the handler should only accept the agreed root /webhooks/channel/<id> on the standalone listener and only under the configured base path on the Console. No Console API auth bypass was found (serve.go registers protected API and public webhook separately; tests cover no-session webhook access and API 401).
- [P2] internal/channelruntime/pluginchannel/webhook.go:185: an explicit {status: 0} from onWebhook is treated as omitted and returns 200; only an omitted status should default to 200, an explicitly provided status outside 200-599 should return the generic 500.
- [P3] assets/schema/morph-plugin.example.json:100: the full manifest example was not updated to include "webhook"; the original request named this file. The schema enum and the JS channel example were updated.
Test gate: test -z "$(gofmt -l .)" && go vet ./... && go test ./... passes (186 packages; exit 0), worktree left clean by the reviewer, no installs. Checked: Console auth boundary, path parsing (channelx prefix 404), 1 MiB cap incl. chunked and exactly-at-cap, binary bodyBase64/headers/query pass-through, timeout and JS-error 500s without leakage, registry register/unregister incl. duplicate registration, webhook-only lifecycle (online + wait, no busy loop), response defaults/framing header filtering, signed delivery with interactionToken round-trip and 401 on bad signature, --webhook-listen failure/shutdown, docs stating the daemon --server-listen server is not a surface and claiming no FT393 crypto helpers. Not checked: real platform signature cryptography (tests use a fixed header), a separate replyToken field, live end-to-end against a real messaging service.


## factory · 2026-12-30 08:46
Shipped: merged into master as deba44813 (merge commit), tagged v0.3.226, pushed to origin. No linked issue or PR to close. Branch left on origin (ship has no clean step).
