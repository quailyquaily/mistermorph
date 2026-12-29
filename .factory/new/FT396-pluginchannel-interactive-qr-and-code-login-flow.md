---
branch: factory/FT396-pluginchannel-interactive-qr-and-code-login-flow
round: 1
---
# Add generic interactive QR and verification-code login flow for channel plugins

## factory · 2026-12-30 00:48
Add a reusable interactive login protocol (`channel.login` + `loginStart` / `loginPoll` / `loginLogout`) across `internal/plugins`, `cmd/mistermorph/consolecmd`, `cmd/mistermorph/pluginscmd`, and `web/console-nsh` so channel plugins requiring QR scanning, verification codes, or device-code sign-in (such as WeChat iLink and future QR/OAuth channels) can bind and save secret credentials without hardcoded per-channel Go endpoints or bespoke Console login panels.

### 1. Manifest Schema & JS Channel Login Contract
- Extend `"channel"` in `internal/plugins/channel.go`, `assets/schema/morph-plugin.schema.json`, and `assets/schema/morph-plugin.example.json` with an optional `"login"` object:
  - `mode`: `"qr" | "code"` (required when `login` is present; `"qr"` renders a QR code from `qrText`, `"code"` renders `authUrl` / `userCode`).
  - `account_key`?: `string` (optional config field key in `config[]`, e.g. `"bot_id"` or `"account"`, displaying the currently bound account identifier in Settings).
  - `secret_key`?: `string` (optional primary secret config key in `config[]`, e.g. `"bot_token"`, whose configured status indicates whether the plugin is currently signed in).
  - `title`?: `string` and `description`?: `string` (optional short UI guidance).
- Extend `assets/schema/morph-plugin-channel.d.ts` and `assets/schema/morph-plugin-channel.example.js` with optional module exports (invoked in a short-lived `jsvm` host instance with the plugin's current resolved `host.config`, `host.fetch`, `host.storage`, and `host.crypto`):
  - `loginStart(host: Host): MaybePromise<LoginStartResult>`
    - `LoginStartResult`: `{ state?: Record<string, unknown>; qrText?: string; authUrl?: string; userCode?: string; message?: string; expiresInSec?: number }`.
  - `loginPoll(host: Host, req: LoginPollRequest): MaybePromise<LoginPollResult>`
    - `LoginPollRequest`: `{ state: Record<string, unknown>; verifyCode?: string }`.
    - `LoginPollResult`: `{ status: "wait" | "scanned" | "need_code" | "confirmed" | "expired" | "error"; state?: Record<string, unknown>; message?: string; account?: string; values?: Record<string, string | number | boolean>; secrets?: Record<string, string> }`.
  - `loginLogout(host: Host): MaybePromise<void>` (optional remote sign-out hook before clearing credentials).

### 2. Server-Side Login Session Store & Secret Persistence (Zero Token Exposure to Browser)
- In `cmd/mistermorph/consolecmd/` (and shared helper in `internal/plugins/`):
  - Expose authenticated Console API routes (and support endpoint proxying under `/api/e/{ref}/...` just like `/api/plugins`):
    - `POST /api/plugins/{name}/login/start` -> runs `loginStart`, stores `state` in an in-memory TTL session store (10 min max, pruned automatically, capped active sessions), and returns `{ ok: true, session_id, mode, qr_text, auth_url, user_code, message, expires_in_sec }` (`state` stays server-side).
    - `POST /api/plugins/{name}/login/poll` (`{ session_id, verify_code? }`) -> runs `loginPoll` with stored `state` (updating `state` if returned). When `status === "confirmed"`, validates `values` and `secrets` against the plugin's declared `config[]` fields, atomically saves them via `plugins.Store` (encrypting secrets through the configured secret store / keyring just like `PUT /api/plugins/{name}/config`), deletes the login session, reloads managed runtimes if this channel is enabled, and returns `{ ok: true, status: "confirmed", done: true, connected: true, account, message }` **without sending raw `secrets` back in the HTTP response**.
    - `POST /api/plugins/{name}/login/logout` -> calls `loginLogout` best-effort if exported, clears `login.secret_key` (and `login.account_key` if set, or keys returned/declared for login) in `plugins.Store`, reloads managed runtimes if active, and returns `{ ok: true }`.
  - Expose `login` metadata (`mode`, `account_key`, `secret_key`, `title`, `description`) on plugin list/detail JSON payloads returned by `/api/plugins`.

### 3. CLI Command `morph plugins login`
- Add `morph plugins login <plugin-name | channel-id>` (with `--logout`) in `cmd/mistermorph/pluginscmd/`:
  - Calls `loginStart`, prints `authUrl` / `userCode` and renders `qrText` in the terminal (or prints the link/QR payload clearly), polls `loginPoll` until terminal status, prompts on stdin when `status === "need_code"`, and persists `values` + `secrets` into `plugins.Store`.

### 4. Generic Console UI Panel (`web/console-nsh`)
- Create a reusable `PluginLoginPanel` component in `web/console-nsh/components/settings/` (reusing `lib/vendor/qrcode.js` dark-on-light `<Canvas>` QR rendering from `ChannelLoginPanels.tsx`):
  - Automatically render `PluginLoginPanel` above `PluginConfigSection` whenever an installed/built-in channel plugin has `channel.login` metadata (both in `Settings › Channels` plugin drawer and `Settings › Plugins` detail view).
  - Show bound status (`account_key` value or configured `secret_key` status) with **Rebind** and **Sign Out** buttons when already signed in; otherwise show **Sign In / Scan QR**, live polling status (`wait`, `scanned`, `expired`, `error`), verification-code `<TextField>` + submit button on `need_code`, and refresh parent plugin config state once `confirmed`.

### 5. Tests & Documentation
- Update `docs/plugins.md` and `web/vitepress/docs/guide/plugins.md`.
- Add Go tests in `internal/plugins/` and `cmd/mistermorph/consolecmd/` testing the full `start -> poll (wait -> need_code -> confirmed) -> secret saved without leaking in HTTP response -> logout` lifecycle, plus `web/console-nsh` tests (`nsh check` and `web/console-nsh/scripts/test.sh`) covering `PluginLoginPanel` QR/code rendering and state transitions.

## factory · plan · 2026-12-30 03:18
Behaviour: channel.login absent => unchanged. Present => mode (qr|code) required; account_key must name a string config field, secret_key a secret field; invalid block fails the channel load with ChannelProblem. loginStart runs in a short-lived jsvm host with resolved config and redacted secrets, must export loginStart. Server stores its state in an in-memory session (never sent to the browser), TTL min(expiresInSec or 600, 600), one session per plugin, 64 kept (expired, then oldest, evicted); missing/expired session => 410. loginPoll(host, {state, verifyCode}) statuses wait|scanned|need_code|confirmed|expired|error (unknown => error, nothing saved). On confirmed: values must be declared non-secret fields, secrets declared secret fields, account auto-saved to account_key if declared and absent; with secret_key declared, confirmed must carry it non-empty; secrets containing ${ are refused (stored secrets are interpolated on resolve). Any violation refuses the whole sign-in (422), saves nothing, drops the session. A valid confirm saves via one Store.SetConfig call (secret-store handling inherited), fires OnChange (runtime reload), and the HTTP response never contains values/secrets/state. loginLogout: optional JS hook called best-effort (60s bound), then secret_key cleared and account_key unset in one SetConfig.
Design: internal/plugins owns manifest parsing (ChannelSpec.Login), the session store + runner (channel_login.go, jsvm directly as canvas.go does — internal/pluginjs imports internal/plugins, so no cycle the other way), and thin HTTP handlers. host.storage for login calls uses channel_login_state.json, separate from the running channel's channel_state.json. Routes are POST /settings/plugins/login/start|poll|logout with the plugin name in the body — the existing settings-prefix convention, served by both the Console and runtime registrations of Plugins Routes() behind their existing auth, and proxied like /settings/plugins/config; cmd/mistermorph/consolecmd needs no new code. Mutation handlers run under the handler mutex like Config. CLI `morph plugins login <name|channel-id> [--logout]` reuses the same runner, polls every 2s to the session deadline, prompts on stdin for need_code; go.mod has no QR library, so qrText is printed labelled with authUrl/userCode (no new dependency). Disabled plugins may sign in (as they may be configured); start/poll refused when plugins are globally off. Note: a login JS call is bounded at 60s but the Console remote-agent proxy times out at 20s — plugins should answer within about 15s; proxy left alone (out of scope).
Scope: manifest + JSON schema/example + channel .d.ts/example.js, internal/plugins runner+routes, pluginscmd login, PluginLoginPanel wired above config in both Settings Channels drawer and Plugins pane, docs. Out: any concrete channel plugin, migrating the hardcoded ChannelLoginPanels, new QR dependency, proxy changes.
Decisions: routes/name-in-body over the item's literal /api/plugins/{name}/login/*; direct runner shared by HTTP and CLI; account auto-save; per-plugin single session.
Checking: Go manifest cases and full start>wait>scanned>need_code>confirmed>logout lifecycle with secret-leak assertions on every response, refusal and expiry/cap cases (internal/plugins, consolecmd direct+proxy, pluginscmd); Console nsh check + PluginLoginPanel tests both modes/statuses/both surfaces; hand CLI run against a fixture plugin.


## factory · 2026-12-30 03:18
Built in 3 commits on factory/FT396-pluginchannel-interactive-qr-and-code-login-flow (149158575 feat(plugins), c36b26aca CLI, 700a2f42b Console+docs), pushed. Tests pass: gofmt clean, go vet clean, go test ./... (186 packages ok), nsh check clean, full Console suite 278 files 0 failed (one unrelated chat-solo-threads-popup flake passed on rerun). Decisions beyond the plan: authUrl must be http(s); CLI login takes installed plugins only (a sign-in saves settings). No installs; no dependency manifest changed. Not checked: the panel in a real browser (nsh test --target web refuses these fixtures; QR drawing reuses the existing WeChat component, checked headless only), a real QR/device-code service, a real OS keyring, and a remote agent over the network (proxy test is in-process). Written outside the worktree: the coder's own memory note under ~/.claude/projects/.../memory/ (ft396-pluginchannel-login.md + MEMORY.md line).

## factory · review · 2026-12-30 03:31
head: 700a2f42bf13ddd82b85c2c15b0e9259b3f381b8
verdict: fix
fix:
- [P1] internal/plugins/channel_login.go:160: a loginPoll (or loginStart/loginLogout) hook that builds its poll URL from the server-side login state (e.g. state.ticket) and lets a host.fetch connection failure throw reaches the browser/CLI through jsThrow.Message unredacted: refuse() redacts err.Error() at line 157 but then replaces it with the raw JSThrowError.Message at lines 159-161, and the host redactor only knows configured secret values, not login state. The login state must stay server-side on success and error paths alike, so every message returned from a login hook failure must go through redaction that also covers the sign-in state (or be dropped to a generic failure) before it can reach writeLoginError or the CLI.
notes:
- [P2] cmd/mistermorph/pluginscmd/login.go:167: need_code waits on stdin (ReadString) with no deadline check, so a code typed after the session deadline is still polled and can save credentials past expiry; the CLI poll loop must honour the login deadline at the prompt too. Verified in code; the server-side session has no equivalent TTL on this direct-store path.
- [P2] web/console-nsh/components/settings/PluginLoginPanel.tsx:289: the reused QRCode from ChannelLoginPanels.tsx draws modules with token("foreground") on a bg-primary-foreground ground; in the dark theme foreground is #e6e9ef on #1a1408, i.e. light modules on a dark ground, despite the component doc claiming dark-on-light in both themes. Some scanners may fail on the inverted code; QR modules must stay dark on light in every theme. Pre-existing component, newly reused by this panel; tests only assert the component appears, not its colours. Not checked with a real scan.
- Tests run by the reviewer: gofmt clean, go vet clean, go test ./... passes (186 packages); nsh check clean; web/console-nsh/scripts/test.sh passes (278 files, 0 failed). No never-path changed. Not checked: a real QR/device-code service, a real OS keyring, remote-agent network path, or a real browser scan.
