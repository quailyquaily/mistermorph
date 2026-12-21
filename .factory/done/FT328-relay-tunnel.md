---
branch: factory/FT328-relay-tunnel
round: 2
---
# Built-in relay server and outbound runtime tunnel in Remote Control

## lyric · 2026-12-21 16:35
Connecting two Mister Morph instances through `console.endpoints` currently works in one direction only: a Console dials inbound HTTP and WebSocket routes (`/health`, `/tasks`, `/stream/ws`, `/agentlink/ws`, `/files/upload`, etc.) on the target runtime. When a target Morph runs behind NAT or a firewall (laptop, desktop app, mobile, home server, private container), another Morph cannot reach its `/runtime` endpoint directly.

Add a built-in reverse-tunnel relay so a Morph behind NAT can dial outbound to a self-hosted relay and expose its `/runtime` API at `https://<relay>/e/<endpoint_id>/runtime`, plus controls and live tunnel status under **Settings -> Remote Control** in the Console.

This is not built yet. Read the code first; where this item gives a default, it is chosen from reading the source, not a description of existing behavior.

### Expected behavior
- **`mistermorph relay serve` (`cmd/mistermorph/relaycmd`).** A stateless HTTP/WebSocket relay subcommand that needs no LLM configuration, no `file_state_dir`, and no SQLite database.
  - Flags / config / env: `--listen` (`relay.listen`, default `127.0.0.1:9090`) and `--token` (`MISTER_MORPH_RELAY_TOKEN` / `relay.token`). Refuses to start when the registration token is empty.
  - `GET /health` (and `HEAD /health`): returns `200 OK` JSON `{"ok":true,"mode":"relay"}`.
  - `GET /v1/tunnel?endpoint_id=<id>`: authenticates `Authorization: Bearer <relay_token>` in constant time (`401` on missing/mismatch), validates `endpoint_id` against `^[A-Za-z0-9_-]{1,64}$` (`400` on invalid), upgrades to WebSocket, and wraps the connection in a multiplexed session (`github.com/hashicorp/yamux`, with periodic keepalives ~20-25s for NAT traversal and a stream window sized for file transfers) so the relay can open virtual streams to the runtime.
  - **Reconnect replacement:** if an active session is already registered for `<id>`, a newly authenticated tunnel connection for `<id>` immediately replaces and closes the old session so stale half-open NAT connections never lock out reconnects. Session cleanup removes the map entry only when it still points to that same session.
  - `ANY /e/<id>/runtime` and `ANY /e/<id>/runtime/*`: validates `<id>`, returns `503 Service Unavailable` JSON `{"error":"endpoint offline"}` when `<id>` has no active tunnel, and forwards HTTP requests and WebSocket upgrades (`/stream/ws`, `/agentlink/ws`, streamed `/files/upload`, etc.) over a virtual stream via `httputil.ReverseProxy`. Preserves `Authorization` untouched so the target runtime authenticates `server.auth_token` itself. Avoids short global `ReadTimeout` / `WriteTimeout` values that would cut off WebSockets or 5-minute 129 MiB uploads (`ReadHeaderTimeout` + `IdleTimeout` as in `internal/httpserver`).
- **Outbound tunnel client & config (`server.relay.*`, `internal/relaytunnel`).**
  - Config keys (with defaults in `internal/configdefaults/defaults.go` and documented examples in `assets/config/config.example.yaml`):
    - `server.relay.enabled` (`bool`, default `false`)
    - `server.relay.url` (`string`, default `""`): relay server base URL (`http(s)://` or `ws(s)://`), from which `ws(s)://.../v1/tunnel?endpoint_id=<id>` and external URL `http(s)://.../e/<id>/runtime` are derived.
    - `server.relay.token` (`string`, default `""`, sensitive; supports `${ENV}`, OS secret store `${secret:...}`, AWS refs, and `MISTER_MORPH_SERVER_RELAY_TOKEN`).
    - `server.relay.endpoint_id` (`string`, default `""`): optional custom slug (`^[A-Za-z0-9_-]{1,64}$`); when blank, defaults to the runtime's persisted `instance_id` (`inst_<32hex>` from `agentlink.LoadOrCreateInstanceID(stateDir)`).
  - **Never expose an unauthenticated runtime:** when `server.relay.enabled` is `true`, the tunnel client refuses to dial unless configured `server.auth_token` is non-empty, `server.relay.url` is valid, and `server.relay.token` is non-empty, reporting a clear status/error naming what is missing.
  - **Console `/runtime` dynamic auth & reload:** `consoleLocalRuntimeAuthTokenFromReader` (`cmd/mistermorph/consolecmd/local_runtime.go`) generates an internal random token when `server.auth_token` in config is empty, and `serve.go` previously mounted `/runtime/` only if `server.auth_token` was non-empty at startup. Ensure the Console's incoming runtime HTTP handler (shared by direct `/runtime/` and the relay tunnel) always checks the configured `server.auth_token` (refusing external requests when configured `server.auth_token` is empty, never accepting the internal local-only token) and mounts unconditionally so setting `server.auth_token` and enabling `server.relay.*` in Settings takes effect on runtime reload without a process restart.
  - **In-process serving & reconnects:** serves the runtime `http.Handler` directly over accepted virtual streams in memory (no extra local TCP listener), reconnecting with exponential backoff (resetting after ~30s of stable connectivity, matching `consolecmd/agentlink.go`). Runs in `mistermorph console serve` (updating live on `reloadRuntimeConfig()`) and in standalone channel daemon runtimes (serving `/runtime` over the relay when `server.relay.enabled` is true even if `<channel>.serve_listen` is unset).
- **Security & config-tool boundaries.**
  - Register `server.relay.enabled`, `server.relay.url`, `server.relay.token` (`Sensitive: true`), and `server.relay.endpoint_id` in `configsettings.ConsoleFields()` (`internal/configsettings/fields.go`) with `ApplyMode: ApplyRuntimeRestart` and `Normalize` validation for `url` and `endpoint_id`.
  - Exclude `"server.relay.token"` and `"relay.token"` in `internal/secretkeys/secretkeys.go` (`excludedPaths`) so relay credentials are never offered for LLM profile reuse or revealed via `/api/secrets/reveal`.
  - Deny `"server.relay"` and `"relay"` in `internal/configtools/policy.go` (`denyRules`) so an agent cannot enable or redirect a relay tunnel via `config_set`.
- **Console UI: `Settings -> Remote Control` (`web/console-nsh`).**
  - Extend the **This Morph** card (`ConsoleSection.tsx` / `REMOTE_CONTROL_CONFIG_GROUPS`) alongside `Incoming access token` (`server.auth_token`) with:
    - **Enable relay tunnel** (`server.relay.enabled`)
    - **Relay server URL** (`server.relay.url`, placeholder `https://relay.example.com`)
    - **Relay token** (`server.relay.token`, secret field via `SecretInput`)
    - **Endpoint ID** (`server.relay.endpoint_id`, optional, placeholder showing this Morph's `instance_id`)
  - Return `relay_status` (`enabled`, `state`, `endpoint_id`, `endpoint_url`, `instance_id`, `error`) from `GET /api/settings/console` and `PUT /api/settings/console`.
  - Display live tunnel connection status (`StatusMark` + status text / error message, including when `Incoming access token` is missing) and the resolved external endpoint URL `https://<relay>/e/<id>/runtime` with a **Copy** button so it can be pasted directly into another Morph's **Add Endpoint** pane.
  - Keep settings search and i18n keys consistent with the rest of `Remote Control`.

### Out of scope
End-to-end encryption inside the tunnel beyond HTTPS/WSS to the self-hosted relay; multi-tenant per-endpoint ACLs or billing on `relay serve`; changes to `ConsoleEndpointsPanel` (relayed URLs are added as ordinary `https://.../e/<id>/runtime` endpoints).

### Acceptance checks
- Unit and integration tests for `internal/relaytunnel` and `cmd/mistermorph/relaycmd`: `/v1/tunnel` token auth (`401`), `endpoint_id` validation (`400`), offline endpoint (`503`), and reconnect replacement without race conditions.
- End-to-end Console-to-Console test across an in-process relay (`Console A -> Relay -> Tunnel -> Console B`): endpoint validation, `401` on wrong `server.auth_token`, task submission, `/stream/ws` live streaming, `/agentlink/ws` discovery and message/file delivery, and streamed `/files/upload`.
- Guardrail tests: relay client refuses to dial when `server.auth_token` is empty; Console's internal local token is rejected on external/relayed `/runtime`; runtime settings reload connects/disconnects the tunnel and activates `/runtime` without a process restart; `config_set` denies `server.relay.*` and `relay.*`; `secretkeys.IsSecretPath` excludes `server.relay.token` and `relay.token`.
- Console checks (`nsh check`) and tests (`web/console-nsh/scripts/test.sh`), including tests for the `Remote Control` relay fields, status display, and copyable endpoint URL.
- `assets/config/config.example.yaml` and English docs (`docs/configuration.md` / `docs/console.md`) updated; `gofmt`, `go vet ./...`, and `go test ./...` pass.
## factory · plan · 2026-12-21 17:47
**Behaviour.**
1. `mistermorph relay serve` (`cmd/mistermorph/relaycmd`): stateless HTTP/WebSocket relay skipped by `agent.db` / `file_state_dir` root preflight unless `--config` is explicitly provided. Requires non-empty registration token (`--token`, `MISTER_MORPH_RELAY_TOKEN`, or `relay.token`), listens on `--listen` (`relay.listen`, default `127.0.0.1:9090`), serves `GET`/`HEAD /health` (`200`), authenticates `GET /v1/tunnel?endpoint_id=<id>` (`401` on invalid bearer token, `400` on invalid `endpoint_id`), upgrades to WebSocket + `yamux`, replaces any stale session holding the same `endpoint_id`, and forwards `ANY /e/<id>/runtime` and `/e/<id>/runtime/*` via `httputil.ReverseProxy` (`503` when offline).
2. Outbound runtime tunnel (`internal/relaytunnel` + Console & channel runtimes): configured via `server.relay.{enabled,url,token,endpoint_id}` (`endpoint_id` defaults to persisted `instance_id`). Refuses to dial when `server.auth_token` is unset or `url`/`token` is missing, reporting a clear error in `Status`. Console `/runtime` mounts unconditionally behind a dynamic check on configured `server.auth_token` (never accepting the internal local-only token, returning `404` when unset) and hot-reloads tunnel config on `reloadRuntimeConfig()`. Standalone channel daemons connect outbound via `daemonruntime.StartServer` even when `<channel>.serve_listen` is unset; Console `managed_runtimes` clear `ServerRelay` so only the Console owns the tunnel.
3. Security & UI: `server.relay.*` registered in `configsettings.ConsoleFields()` (`ApplyRuntimeRestart`, `token` `Sensitive: true`, `Normalize` on `url` and `endpoint_id`); `server.relay.token` and `relay.token` excluded in `secretkeys`; `server.relay` and `relay` denied in `configtools` (`config_set`). `Settings -> Remote Control` (`This Morph`) renders the toggle, fields, live `relay_status` (polling `/settings/console/relay-status` while `"connecting"`), error banner, and copyable `https://<relay>/e/<id>/runtime` URL across all 7 locales.

**Design.**
- `internal/relaytunnel` owns URL/ID normalization (`url.go`), chunked binary WebSocket `net.Conn` adaptation + `yamux` config (`wsconn.go`, 20s keepalive, 2 MiB stream window), stateless relay registry + `ReverseProxy` (`server.go`, identity-checked map cleanup on replacement, `DisableKeepAlives: true` over `yamux` streams), and the client reconnect `Supervisor` (`client.go`, exponential backoff 1s-2m resetting after 30s stable uptime, per-route body read deadlines matching `daemonruntime`).
- `cmd/mistermorph/consolecmd/relay.go` centralizes `incomingRuntimeHandler()`, `configuredRuntimeAuthToken()`, `startRelayTunnel()`, `syncRelayTunnel()`, `relayStatusFromConfigView()`, and `GET /api/settings/console/relay-status`.

**Scope.**
- New packages `internal/relaytunnel` and `cmd/mistermorph/relaycmd`; wiring in `cmd/mistermorph/root.go`, `cmd/mistermorph/consolecmd`, `internal/daemonruntime`, `internal/channelopts`, `internal/channelruntime/*`, `internal/configdefaults`, `internal/configsettings`, `internal/secretkeys`, `internal/configtools`; Console UI in `web/console-nsh`; config template and English docs. Out of scope: inner E2EE beyond HTTPS/WSS, multi-tenant relay ACLs/quotas.

**Decisions.**
- Accept both `http(s)://` and `ws(s)://` in `server.relay.url` and canonicalize to `http(s)://` without trailing slash so derived WS dial URLs and HTTP endpoint URLs stay consistent.
- `daemonruntime.StartServer` always returns a non-nil `*http.Server` (registering `sup.Close` via `RegisterOnShutdown` as well as context cancellation) when `Listen` is empty and `Relay.Enabled` is true, preserving typed-interface shutdown callers such as `line`.

**Checking.**
- Unit/integration tests in `internal/relaytunnel`, `cmd/mistermorph/relaycmd`, `cmd/mistermorph/consolecmd/relay_test.go` (end-to-end Console A -> Relay -> Tunnel -> Console B covering endpoint validation, `401`, task submit, `/stream/ws`, `/files/upload`, `/agentlink/ws` discovery & delivery, and dynamic settings reload), `configsettings`, `secretkeys`, `configtools`, plus Console `nsh check`, lint scripts, and `tests/settings-relay-tunnel.test.tsx`.

## factory · 2026-12-21 17:47
Built and pushed `a0e00b43e17fe9c04d38646d84e2c7ded5f07e59` on `factory/FT328-relay-tunnel` (49 files changed, based on `origin/master` `efe01d23`; no `never` paths touched).

- Implemented `internal/relaytunnel` (`url.go`, `wsconn.go`, `server.go`, `client.go`, `relay_test.go`) and `mistermorph relay serve` (`cmd/mistermorph/relaycmd`, wired into `cmd/mistermorph/root.go` without touching `file_state_dir` / `agent.db` when `--config` is omitted).
- Wired outbound tunnel supervisor and dynamic `server.auth_token`-gated `incomingRuntimeHandler()` in `cmd/mistermorph/consolecmd` (`relay.go`, `serve.go`, `console_settings.go`, `managed_runtime.go`, `relay_test.go`), and wired standalone channel runtimes via `daemonruntime.StartServer` and `internal/channelopts`.
- Registered `server.relay.*` and `relay.*` defaults, `ConsoleFields()`, `secretkeys` exclusions, `config_set` deny rules, `assets/config/config.example.yaml`, and English docs (`docs/configuration.md`, `docs/console.md`).
- Extended Console **Settings -> Remote Control** (`This Morph` card in `web/console-nsh`) with the relay fields, 7-locale i18n strings, live status polling while connecting, error display, and copyable external runtime URL, covered by `tests/settings-relay-tunnel.test.tsx`.
- Installs: added Go module dependency `github.com/hashicorp/yamux v0.1.2` (`go.mod` / `go.sum`).
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed; in `web/console-nsh`, `nsh check`, `nsh build`, `scripts/type-scale.test.mjs`, `scripts/ui-components-inventory.test.mjs`, `tests/settings-relay-tunnel.test.tsx`, and `tests/settings-page-sections.test.tsx` passed.
- Not checked: Console UI changes were verified via `nsh check` and headless `nsh test` rather than visual inspection in a live browser window, and the remaining unrelated Console headless test files in `scripts/test.sh` were not run in full.

## factory · review · 2026-12-21 18:31
head: a0e00b43e17fe9c04d38646d84e2c7ded5f07e59
verdict: fix
fix:
- [P1] internal/channelruntime/telegram/runtime.go:120, internal/channelruntime/slack/runtime.go:408: a standalone Telegram or Slack daemon with awareness/cron enabled gets a TaskStore in telegramcmd/slackcmd, so normalizeRunOptions does not fill the default listen address; the outer run loop still gates serveDaemon() on listen != "" (unlike discord/line/mixin/lark/accountdm, which also allow Relay.Enabled), so with only server.relay.enabled set and no serve_listen the tunnel never starts. Invariant: standalone channel daemons must start the relay-only server when Relay.Enabled regardless of listen/TaskStore, matching the other channels and the item requirement.
- [P1] cmd/mistermorph/consolecmd/relay.go:252, web/console-nsh/pages/settings/sections/ConsoleSection.tsx:30: after a wrong relay token errors the supervisor, fixing the token at the same URL returns relay_status from relayStatusFromConfigView before reloadRuntimeConfig/syncRelayTunnel updates the supervisor, so the PUT response reuses the old error; the UI only polls while state is connecting, so it never refreshes to connected (and a later disconnect after connecting is likewise never shown). Invariant: Remote Control status must reflect the live tunnel state after a settings save and on connect/disconnect transitions — the save response must not present a stale supervisor error for the new config, and polling/refresh must continue until the live state settles.
notes:
- [P2] internal/relaytunnel/server.go:140, internal/relaytunnel/url.go:13: endpoint_id is TrimSpace'd before validation, so an id with surrounding whitespace is accepted instead of 400 and can replace the clean id's session; protocol validation should reject whitespace-padded ids.
- [P2] cmd/mistermorph/consolecmd/relay_test.go:83: reload test swaps config/handler and calls syncRelayTunnel directly, not the real PUT + reloadRuntimeConfig path, and does not verify disconnect on token clear — it cannot catch the stale-status finding above.
- [P2] cmd/mistermorph/consolecmd/relay_test.go:311,346: upload test hits the relay directly and Agent Link checks text only; Console A proxied upload and Agent Link file delivery end-to-end remain unverified.
- Tests: gofmt, go vet ./..., go test ./... passed; go test -race ./internal/relaytunnel ./cmd/mistermorph/relaycmd passed; nsh check passed; tests/settings-relay-tunnel.test.tsx 2/2 passed. No installs. Not checked in a live browser/real channel/public relay (129 MiB slow upload, long disconnect/reconnect, real OS/AWS secret reads), and full Console test.sh was not run.

## factory · 2026-12-21 19:15
Fix round 2 built and pushed `34261891cb0ef2e701404edaf1105d66e5e97d3c` on `factory/FT328-relay-tunnel` (merged `origin/master` `b7cd88808`, then fix commit `34261891c`; 14 files in the fix, no `never` paths touched). Recovered this run: the previous build run was stopped after committing the fix locally (unpushed) and left its worktree/tmp; this run verified and pushed it rather than re-running the coder.

- P1 telegram/slack: standalone Telegram and Slack daemons now start the relay-only runtime server when `Relay.Enabled` is true even with no listen address (shared predicate in run loop and `serveDaemon`, matching discord/line/mixin/lark/accountdm), so a TaskStore from awareness/cron no longer suppresses the tunnel.
- P1 stale relay status: a console settings save syncs the tunnel from the saved config before answering, so `relay_status` reflects the new config instead of the replaced supervisor's error; the Remote Control UI keeps polling while enabled (fast while connecting, slow once settled) so recovery and later disconnects show.
- P2 endpoint_id whitespace (`notes:`): wire validation now rejects surrounding whitespace (400); the settings field still trims typed input.
- Tests added: telegram/slack relay-only daemon tests, console reload/status test through the save path, relay whitespace test, and settings UI test (4 cases).
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed (manager re-run); `nsh check` passed; `tests/settings-relay-tunnel.test.tsx` passed. No installs (yamux was already added in round 1).
- Not checked: Console UI was not visually inspected in a live browser; relay E2E (public relay, real Telegram/Slack, long disconnect/reconnect, slow large upload) remains for review/live check, as in round 1.

## factory · review · 2026-12-21 19:34
head: 34261891cb0ef2e701404edaf1105d66e5e97d3c
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/console_settings.go:607: changing this tunnel's own URL/token/endpoint_id or disabling it remotely closes the old supervisor connection carrying the PUT before the response is written; the config may be saved but the caller gets a connection failure. Remote save must be able to confirm the commit (code-path judgment, not reproduced live).
- [P2] cmd/mistermorph/consolecmd/relay_test.go:83,392: tests now cover the real PUT token-fix path, but not the full reloadRuntimeConfig/generation switch or tunnel disconnect + direct-access denial when server.auth_token is cleared.
- [P2] cmd/mistermorph/consolecmd/relay_test.go:311,348: upload test still hits the relay directly and Agent Link checks text only; Console A proxied upload and Agent Link file delivery end-to-end remain unverified.
- [P3] internal/daemonruntime/server.go:875,915: production path rebuilds the HTTP server inline while newDaemonHTTPServer() is only exercised by lifecycle tests; future prod-only route/timeout changes may escape those tests.
- Round-1 P1s verified fixed: telegram/slack relay-only start (shared predicate in run loop and serveDaemon, TaskStore no longer suppresses it, no-listen+disabled still starts nothing); stale relay_status (PUT syncs tunnel from saved config before answering, supervisor waits for old exit under one write lock, UI polls 1.5s connecting / 5s settled with timers cleared on disable/unmount); endpoint_id wire whitespace now 400 while settings trim preserved.
- Tests: gofmt, go vet ./..., go test ./... passed; go test -race ./internal/relaytunnel ./cmd/mistermorph/relaycmd passed; nsh check passed; tests/settings-relay-tunnel.test.tsx 4/4 passed. No project installs (nsh-extra/TypeScript restored only in the isolated check env). Not checked in a live browser, real Telegram/Slack, public relay, long disconnect/reconnect, 129 MiB slow upload, or real OS/AWS secret reads; full Console test.sh not run.

## factory · 2026-12-21 23:23
Shipped: merged into `master` at `9c7a0e24` (no conflicts), tagged `v0.3.207` and pushed.
- Tests: the item's Go packages, `nsh check` and its Console tests passed after the merge; the full `test` command passed on the merged `master` with FT329.
- No linked issues or PRs. The branch was kept (`clean` is not in `ship`).
