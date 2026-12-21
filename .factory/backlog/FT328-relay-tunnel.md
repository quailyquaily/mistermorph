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
