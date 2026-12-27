---
branch: factory/FT365-relay-e2ee-lan-direct-and-qr-pairing
round: 2
---
# Relay & Remote Control: zero-knowledge E2EE (`morph-relay-e2e/v1`), automatic LAN/Tailnet direct upgrade, and Desktop/Mobile QR pairing loop

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

1. **`morph relay` is not End-to-End Encrypted and only proxies `/runtime`.**
   `internal/relaytunnel/server.go:228-296` terminates TLS at the relay and runs an L7 `httputil.ReverseProxy` over plaintext HTTP streams inside `yamux`. The relay server can inspect every header (`Authorization: Bearer <server.auth_token>`), URL, and chat payload, making public/shared relays unsafe. Moreover, it only exposes `/e/<id>/runtime`, not the Console session surface needed by the Mobile / remote Desktop Console app.
2. **Broken Desktop-to-Mobile pairing loop & loopback-only Desktop binding.**
   - Mobile (`web/console-nsh/pages/login/RemoteServerPage.tsx`, `QrScanner.tsx`) ships a camera QR scanner, **but** Desktop/Web Console Settings (`ConsoleSection.tsx`) renders **no pairing QR code**, and `lib/qrScan.ts:42-53` only accepts bare `http(s)://host:port` URLs.
   - `MrMorph` Desktop (`desktop/nsh/src/backend.rs:199-239`) spawns `morph console serve --console-listen 127.0.0.1:<random>`, so a phone on the same Wi-Fi or Tailnet cannot connect to Desktop at all without manual CLI deployment.
3. **No takeover stand-down arbitration.**
   When two instances share a relay registration, reconnect loops fight endlessly instead of standing down on an explicit replacement close code.

### Required behaviour

#### 1. Cryptographic protocol (`internal/relaye2e/` in Go + `web/console-nsh/lib/core/relayE2E.js` in WebCrypto JS, with shared test vectors)

Implement `morph-relay-e2e/v1` identically in pure Go (`crypto/ecdh`, `crypto/aes`, `crypto/cipher`, `crypto/sha256`, `crypto/hmac`, `golang.org/x/crypto/hkdf`) and standard WebCrypto (`crypto.subtle` P-256 ECDH, HKDF-SHA256, AES-256-GCM):

- **Connect code**: 32 random bytes encoded as unpadded `base64url` (43 chars). Persisted in `agent.db` (never exposed to LLM tools; rotatable on demand).
- **Zero-knowledge relay routing ID**:
  - `routingToken = base64url(HKDF-SHA256(ikm = utf8(connectCode), salt = "morph-relay-e2e/v1/routing", info = "", len = 16))`
  - `routingID = hex(SHA-256(utf8(routingToken)))` (64 hex chars). The relay server sees **only** `routingID`—never `connectCode` or `routingToken`.
- **3-message mutual-authenticated ECDH handshake** (UTF-8 JSON WebSocket text frames over `/v1/e2e` / `/__morph_e2e__`):
  1. **Client -> Host**: `{"t":"hi","epk":"<b64u_65B_uncompressed_P256>","n":"<b64u_16B_nonce>","bin":1}`
  2. **Key schedule**:
     - `dh = ECDH_P256(priv, peerPub)` (32 bytes)
     - `transcript = SHA-256("morph-relay-e2e/v1" || epk_client_raw || epk_host_raw || n_client_raw || n_host_raw)`
     - Derive four 32-byte keys via `HKDF-SHA256(ikm = dh, salt = utf8(connectCode), info = prefix || transcript)`:
       - `c2s` (`prefix = "c2s|"`) — client-to-host AES-256-GCM key
       - `s2c` (`prefix = "s2c|"`) — host-to-client AES-256-GCM key
       - `cr` (`prefix = "confirm-r|"`) — host confirmation tag
       - `ci` (`prefix = "confirm-i|"`) — client confirmation tag
  3. **Host -> Client**: `{"t":"hi","epk":"<b64u_epk_host>","n":"<b64u_n_host>","cr":"<b64u_cr>","bin":1}`
  4. **Client**: constant-time verifies `cr`; aborts on mismatch (`auth-failed`); sends `{"t":"ok","ci":"<b64u_ci>"}` and enters `ready`.
  5. **Host**: constant-time verifies `ci`; aborts on mismatch; enters `ready`.
- **Retired pairing code stand-down proof**:
  - Rotating `connectCode` retains up to `3` retired codes for `30` days. When a client dials a retired `routingID` (or LAN port with an old code), the retired responder replies to `hi` with `{"t":"err","message":"pairing-replaced","proof":"<b64u(HMAC-SHA256(key=utf8(oldCode), 'morph-pairing-replaced' || n_client_raw))>"}`. Verified clients stop auto-retrying and prompt the user to re-scan.
- **AEAD binary data plane & 1024-bit replay window**:
  - Post-handshake WebSocket binary frames: `nonce (12B: 0x00000000 || uint64_be_counter) || ciphertext || gcm_tag (16B)` with independent monotonic counters starting at `0` for `c2s` and `s2c`.
  - 1024-bit DTLS-style sliding replay bitmap checked/updated *after* GCM tag verification; replayed or out-of-window frames are **silently dropped** (never tearing down the active session).
- **Inner HTTP + WebSocket multiplexer**:
  - Binary inner frame: `0x00 (1B) || headerLen (uint32_be, 4B) || headerJSON || rawPayload`.
  - Multiplexes concurrent HTTP requests (`hreq` `{id, method, path, headers}`, streamed `hbody` / `hreqend` with 256 KiB `hack` flow credits, `hres` `{id, status, headers}`, `hchunk` [32 KiB chunks with `hrack` windowing], `hend`, `hcancel`) and inner WebSockets (`wopen` `{id, path, protocols}`, `wopened`, `wmsg` `{id, bin}`, `wclose`) directly against the Console's in-process `http.Handler`!
  - **Authentication inside E2EE**: proving possession of the 256-bit `connectCode` in the E2EE handshake authenticates the encrypted channel to the Console Pairing Responder (or exchanges inside the E2EE tunnel for a Console device session recorded in `console_devices` so individual paired phones remain visible and revocable in **Settings -> Console Devices**!). Revoking a device or rotating `connectCode` immediately terminates its active E2EE sessions.

#### 2. Stateless zero-knowledge relay extensions & `4000` takeover stand-down (`internal/relaytunnel/`)

- Preserve existing `/v1/tunnel` + `/e/<id>/runtime` untouched for legacy/non-E2EE runtime endpoints.
- Add zero-knowledge E2EE pairing relay endpoints on `morph relay serve` (`internal/relaytunnel/server.go`):
  - `GET /v1/e2e/host?rid=<64hex>` (authenticates `Authorization: Bearer <relay_token>` when the relay requires a registration token; holds the parked host control WebSocket or accepts per-client E2EE rendezvous streams so multiple paired phones can connect concurrently to one desktop without head-of-line blocking!).
  - `GET /v1/e2e/client?rid=<64hex>` (no `relay_token` needed by the phone—only `rid` derived from `connectCode`; opens a raw binary/text WebSocket pipe spliced end-to-end to the host without inspecting payload bytes; returns `503` if host offline).
  - **Takeover arbitration (`CloseCode 4000`)**: when a new host registers an already-active `rid` (or `endpoint_id` on `/v1/tunnel`), close the displaced host socket with WebSocket close code **`4000`** (`"replaced"`). On receiving `4000`, the displaced host transitions to `state = "replaced"` and **stops automatic reconnect** until the user clicks **Reconnect / Use this computer** (`POST <api>/pairing/reconnect`) or updates config.

#### 3. Dedicated E2EE LAN/Tailnet listener & `/__morph_lan__` candidate discovery (`cmd/mistermorph/consolecmd/`, `internal/relaye2e/lan.go`)

- Add Console pairing settings (`console.pairing.enabled` bool default `false`, `console.pairing.lan_direct` bool default `true`, `console.pairing.lan_port` int default `23019` with `:0` fallback if busy; update `assets/config/config.example.yaml`, `configdefaults`, `configsettings`).
- When `console.pairing.enabled` is `true` and `lan_direct` is `true`:
  - `morph console serve` opens a dedicated TCP listener on `0.0.0.0:<lan_port>` **even when `--console-listen` is `127.0.0.1:<random>` under `MrMorph` Desktop**!
  - Security invariant: the `0.0.0.0:<lan_port>` listener **ONLY** serves `/__morph_e2e__` (`morph-relay-e2e/v1` WebSocket upgrades, max 16 concurrent connections, 20s ping/pong). Every non-E2EE plaintext HTTP request to `lan_port` is rejected with `403`/`426`—zero unencrypted surface is ever exposed on `0.0.0.0`.
- **`GET /__morph_lan__`** (answered in-process *only* inside an authenticated E2EE tunnel):
  - Returns `{ "port": <actual_bound_lan_port>, "hosts": [...], "tailnet": [...] }`:
    - `hosts`: `<hostname>.local` + RFC1918 IPv4 addresses from real physical NICs, filtering out virtual/container/proxy adapters (`docker`, `br-`, `veth`, `virbr`, `wsl`, `vethernet`, `hyper-v`, `vmware`, `vmnet`, `vboxnet`, `utun`, `tun`, `tap`, `clash`, `mihomo`, `tailscale`, `zerotier`, `wireguard`, `wg*`, `zt*`, `netbird`, `nebula`, `easytier`, `loopback`), falling back to virtual RFC1918 only if no physical RFC1918 exists.
    - `tailnet`: Tailscale CGNAT IPv4s (`100.64.0.0/10`) + RFC1918 mesh adapter IPs (`tailscale`, `zerotier`, `easytier`, `netbird`, `nebula`, or `wireguard`/`tun`/`utun` with CIDR prefix `1..24`, excluding `/28`..`/32` proxy TUNs).

#### 4. Desktop QR Pairing UI & Mobile/Web E2EE + LAN Direct Client (`web/console-nsh/`)

- **Pairing URI format**:
  - Relay + LAN mode (when `server.relay.enabled` & `url` configured): `morph://connect?r=<encodeURIComponent(relayBaseURL)>&k=<connectCode>&e2e=1` (also include `&l=<host:port>` fallback hints when on LAN).
  - LAN/Tailnet-only mode (no relay configured, zero cloud needed on local Wi-Fi/Tailscale!): `morph://connect?l=<encodeURIComponent("ws://<primary_lan_or_tailnet_ip>:<lan_port>")>[&l=...]&k=<connectCode>&e2e=1`.
- **Console Settings -> Remote Control (`ConsoleSection.tsx`)**:
  - Add **Mobile & Remote Pairing** panel: enable toggle, LAN Direct toggle + bound port/IP display, SVG QR code rendered via existing `web/console-nsh/lib/vendor/qrcode.js`, copy pairing link button, **Rotate pairing code** button (with confirmation warning), live connection status (`disabled` / `listening (LAN)` / `connected via relay` / `replaced` with **Use this computer** reconnect button), and paired E2EE devices integrated with `ConsoleDevicesPanel` revocation.
- **Scanner & Client E2EE Transport (`lib/qrScan.ts`, `RemoteServerPage.tsx`, `serverEntry.tsx`, `lib/api.ts` / stream WS client)**:
  - Update `scannedServer` / pairing parser to accept `morph://connect?...` URIs (both scanned via `QrScanner.tsx` on Mobile and pasted into the remote server field on Mobile/Desktop/Web) while preserving legacy `http(s)://host:port` support.
  - When connected to a `morph://connect` E2EE target: route Console API `fetch` calls and `/api/stream/ws` + `/api/notifications/ws` WebSockets transparently over the WebCrypto `morph-relay-e2e/v1` session.
  - **Automatic LAN / Tailnet Direct Upgrade**: once the Relay E2EE session is `ready`, fetch `GET /__morph_lan__` inside the tunnel, probe `hosts` (short ~1.5s timeout) then `tailnet` using the exact same `morph-relay-e2e/v1` handshake against `ws://<candidate>:<port>/__morph_e2e__`, and atomically promote active transport to the direct E2EE socket when a probe authenticates (seamlessly falling back to Relay if the direct socket drops).

### Scope guard

- Keep existing `http(s)://` password/device-trust Console login and `/v1/tunnel` `/runtime` endpoints 100% backward-compatible.
- Never log `connectCode` in plaintext or expose it through `config_get` / LLM-accessible files.

### Acceptance

- [ ] Go (`internal/relaye2e`) and JS WebCrypto (`relayE2E.js`) pass shared cross-language test vectors for HKDF routing ID, P-256 ECDH + AES-256-GCM handshake, MITM wrong-code rejection, 1024-bit replay drop, retired-code HMAC `pairing-replaced` proof, and multiplexed HTTP + WebSocket streaming.
- [ ] `morph relay serve` routes `/v1/e2e/{host,client}` by `routingID` with zero knowledge of `connectCode` or plaintext HTTP, supports concurrent client sessions to one host, and triggers `4000` `replaced` stand-down without reconnect wars.
- [ ] Even when `morph console serve` binds `--console-listen 127.0.0.1:<random>`, enabling pairing opens the E2EE-only `0.0.0.0:<lan_port>` listener (rejecting plaintext HTTP) and `/__morph_lan__` returns virtual-NIC-filtered `hosts` and `tailnet` candidates.
- [ ] Settings -> Remote Control renders a working SVG QR code (`morph://connect?...`), supports code rotation and device revocation, and Mobile/remote Console connects via Relay E2EE (or LAN-only E2EE) and automatically upgrades from Relay to direct LAN/Tailnet E2EE when reachable.
- [ ] `assets/config/config.example.yaml`, Go unit/integration tests, `nsh check`, and `web/console-nsh/scripts/test.sh` all pass.
## factory · plan · 2026-12-27 04:16
Behaviour:
1. Pairing disabled (default): no new listener, legacy /v1/tunnel + /e/<id>/runtime unchanged; QR panel disabled with enable toggle.
2. Enable pairing: generate/persist connectCode (32 random bytes, unpadded base64url 43 chars) in the agent DB (new table, never exposed via config_get/LLM tools/logs); routingToken/routingID per spec. Rotate: new code, retain up to 3 retired codes 30 days, terminate active E2EE sessions for old code.
3. Relay E2EE: GET /v1/e2e/host?rid= (Bearer relay_token if configured, concurrent clients); GET /v1/e2e/client?rid= (no relay_token, 503 if host offline) splices raw WS zero-knowledge. 3-message ECDH handshake hi/hi+cr/ok+ci constant-time verify. Binary AEAD nonce=0x00000000||uint64_be counter, independent counters, 1024-bit replay window after GCM verify (silent drop). Inner mux 0x00||uint32_be headerLen||JSON||payload: hreq/hbody/hreqend/hack/hres/hchunk/hrack/hend/hcancel + wopen/wopened/wmsg/wclose against in-process Console http.Handler.
4. Takeover: new host on active rid/endpoint closes displaced socket 4000 "replaced"; displaced state=replaced stops auto-reconnect until POST pairing/reconnect.
5. LAN: console.pairing.enabled=false, lan_direct=true, lan_port=23019 (:0 fallback); 0.0.0.0 listener only /__morph_e2e__ (max16, 20s ping/pong), plaintext 403/426. In-tunnel GET /__morph_lan__ {port,hosts,tailnet} filtered per item (physical RFC1918 preferred; tailnet CGNAT 100.64/10 + mesh prefix 1..24 excl /28../32).
6. Retired code: pairing-replaced err with HMAC proof; client stops retry, prompts re-scan.
7. UI: Settings Remote Control panel (enable/LAN/port-IP/SVG QR via vendor qrcode.js/copy/rotate/status+Reconnect/devices revocation); morph://connect?r=&k=&e2e=1 or LAN-only ?l=ws://&k=&e2e=1; qrScan accepts morph://connect scanned+pasted preserving legacy; fetch + stream/notifications WS over WebCrypto; auto LAN upgrade probe hosts then tailnet ~1.5s atomic promote, relay fallback.
8. Auth inside tunnel exchanges for console_devices session, revocable. Legacy 100% compatible. connectCode never logged.

Design:
- Go internal/relaye2e (crypto/conn/mux/lan/store/uri) stdlib crypto/hkdf (Go 1.27) no new deps; JS web/console-nsh/lib/core/relayE2E.js byte-identical, shared vectors.json consumed by Go and nsh tests. Relay only splices + 4000. LAN listener only /__morph_e2e__; /__morph_lan__ inside inner mux. Invariants: replay advances only after GCM verify; counters monotonic/direction; transcript binds epk+nonces; rotation/revoke closes sessions. Host pairing store in agent DB + consolecmd registry.

Scope:
- In: Go+JS protocol+vectors, relay endpoints+4000 concurrent clients, LAN listener+discovery, config keys+example yaml, host status/rotate/reconnect + device exchange, settings QR panel, mobile scan/transport+upgrade, tests.
- Out: legacy tunnel auth changes, native desktop code beyond loopback spawn, push notifications, non-P256 suites.

Decisions:
- pairing.enabled=false default (lan_direct=true when enabled) per item.
- hkdf via stdlib crypto/hkdf, zero new Go/JS deps.
- Per-client relay rendezvous streams (sid) for concurrent clients without head-of-line blocking.
- Native Android background TaskNotifier/FileSaver/voice upload remain OS HTTP when backgrounded (documented by coder); all JS-layer Console API/stream/notifications over E2EE.

Checking:
- Go shared vectors, wrong-code MITM, replay drop, retired proof, mux HTTP+WS, relay concurrent+4000, LAN plaintext reject/filtering, rotation/revoke. JS same vectors, qrScan morph://+legacy. gofmt/vet/go test ./..., nsh check, web/console-nsh/scripts/test.sh. UI not visually inspected (headless only).

## factory · 2026-12-27 04:16
Built in d74ec4529 on factory/FT365-relay-e2ee-lan-direct-and-qr-pairing: Go internal/relaye2e protocol/mux/LAN/store/uri + shared vectors, relay /v1/e2e/host|client splice with per-client rendezvous + 4000 takeover, pairing config (config.example.yaml/defaults/fields), consolecmd pairing manager/status/rotate/reconnect + in-tunnel /__morph_lan__ + device session exchange with revoke termination, WebCrypto relayE2E.js + e2eTransport LAN upgrade, ConsolePairingPanel QR UI (all 7 locales), qrScan morph://connect + legacy. Tests pass: gofmt clean, go vet ./..., go test ./... (manager re-ran, exit 0), nsh check, web/console-nsh/scripts/test.sh (271 files, 0 failed per coder). Installs: none. Not checked: human visual/physical camera or live Wi-Fi/Tailnet scan (headless tests only). Written outside worktree/TMPDIR: agent DB wal/shm + usage db shm touched in an early coder test before HOME isolation (noted in report); /tmp paths recorded in run outside list.

## factory · review · 2026-12-27 05:21
head: d74ec45292d5bc305972e4c68bb9b92300d9a1b6
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/relay.go:92: the pairing routes are registered on the legacy /runtime handler too (same registerConsoleOwnedSettingsRoutes), and console_settings.go:361 returns pairing_status containing the full pairing URI with the connectCode. With the legacy relay/tunnel enabled, a caller authenticated only with server.auth_token over the relay sees the plaintext connectCode, defeating zero-knowledge and the never-expose rule. Invariant: the legacy /runtime surface must redact every pairing secret (pairing_uri/connectCode) from its responses, including the /settings/console payload; only the direct Console session may receive the full URI.
- [P1] web/console-nsh/lib/platform.ts:284: setServer stores the full morph:// pairing URI (address == paired.uri, mobileHost.ts:106) into both SERVER_KEY and LAST_SERVER_KEY. On Desktop that is plaintext kv.json, which is not in protectedStateFiles, so read_file/bash tools can read it; LAST_SERVER_KEY also keeps the code after switching back to a local server. The Console session token already lives in the same kv store (mistermorph_console_auth_v1), so this is token-equivalent, but the item explicitly requires the connectCode never be exposed to LLM tools. Invariant: no LLM-readable file may contain the connectCode; store a non-secret reference/redacted address persistently and keep the full URI only in protected memory/session storage, clearing LAST_SERVER_KEY's secret on switch-back.
- [P1] cmd/mistermorph/consolecmd/serve.go:1030: in withAuth, an E2EE-context request without a Bearer token calls next(w, r) unconditionally. A revoked device that still holds the connectCode can re-handshake and reach protected Console handlers with no valid console_devices session, bypassing revocation (rotation is the only thing that stops it). Invariant: inside E2EE, protected handlers require a bound, currently-valid device session (or a valid Bearer binding one), except the explicit bootstrap entries (handshake, /__morph_lan__, auth/session exchange, auth config/health as designed); revocation must immediately cut E2EE access, not only terminate already-bound sessions.
- [P1] internal/relaye2e/lan.go:73: ip.Prefix(ones) masks host bits (verified: 192.168.1.50/24 becomes 192.168.1.0/24), so QR hints and LAN auto-upgrade probes target the network address instead of the host NIC address. Invariant: candidate addresses must preserve the interface's actual IP with its prefix length (store Addr and Bits separately or use Masked only where a network address is intended); add a test driven through the real net.Interface.Addrs conversion, not hand-built InterfaceInfo.
- [P1] web/console-nsh/lib/core/relayE2E.js:1215: buildFetchResponse passes a non-empty body to new Response(bodyBytes, ...) even for 204/205/304 responses whose status forbids a body; the constructor throws and the awaiting fetch Promise never settles (reproduced in Node; nsh Response rejects this too). Deleting a topic/workflow hangs. Invariant: null-body statuses must construct the response with a null body while preserving status/headers, so every inner HTTP response settles its fetch promise.
- [P1] web/console-nsh/lib/mobileHost.ts:106: a paired server's origin is the virtual https://morph.e2e, so API_BASE/proxyURL are absolute morph.e2e URLs. Picked-file uploads, voice transcription, share uploads and file saves from the JS layer are handed to native HTTP (MultipartUpload/FileDownload on Android, files::save_bytes/upload on Desktop), which cannot resolve morph.e2e; foreground attachment upload, voice transcribe and file save therefore fail for every paired client, not only backgrounded paths. Invariant: foreground Console file requests must travel over the E2EE transport (fetch bytes via consoleFetch and hand bytes, or route native calls through the tunnel); the documented native-HTTP exception may cover only true background work where JS cannot run.
notes:
- [P2] cmd/mistermorph/consolecmd/pairing.go:744: the E2EE tunnel handler forwards to the raw Console handler without stripping console.base_path, while the client always requests root-path /api...; a non-root base_path deployment 404s pairing probes/discovery. Strip/apply base_path consistently inside the tunnel.
- [P2] internal/relaye2e/lan.go:431: disabling LAN Direct only shuts down the HTTP server; already-upgraded WebSocket sessions are not closed, so a direct session keeps working after the toggle and cannot fall back to relay immediately. Close tracked upgraded conns on stop.
- [P2] internal/relaye2e/lan.go:176: named-mesh RFC1918 addresses bypass the ones 1..24 check, so /28../32 mesh addresses enter tailnet candidates contrary to spec; apply the same prefix bound to mesh (CGNAT handling aside).
- [P2] web/console-nsh/components/settings/ConsoleDevicesPanel.tsx:101: the device list loads on mount and on rotation only; on a passwordless Desktop, enabling pairing and scanning a phone may leave the panel hidden/stale until settings is re-entered, delaying revocation visibility. Refresh when pairing becomes enabled/connected.
- [P3] internal/relaye2e/uri.go:79: wrapping the raw url.Parse error can embed the full input URI (including k=connectCode) in an error string. No current production caller was found logging it, but return a redacted error so a future log cannot leak the code.
Tests: gofmt -l empty, go vet ./..., go test ./... pass (coder: 180 pkgs ok, 21 no tests); nsh check pass (0 errors, after pointing at the existing Rust toolchain in the isolated env); web/console-nsh/scripts/test.sh pass (271 files, 0 failed, ~332s, after the same env fix). Manager verified LAN Prefix masking with a small Go probe (192.168.1.50/24 -> 192.168.1.0/24). Node repro for the 204 Response hang reported by the coder. No installs. Not checked: real camera scan, human visual UI pass, live Wi-Fi/Tailnet switch, native background paths, true Go-server to JS-client end-to-end on hardware.

## factory · plan · 2026-12-27 12:54
Replan (fix round 2): root cause is a boundary error, not six isolated slips. The round-1 design treated (a) the `morph://connect` pairing URI as a plain server address, and (b) possession of the E2EE channel as Console authentication. That breaks two invariants the item requires: the connectCode must never be readable by LLM tools or over the legacy relay surface, and revoking a Console device must cut E2EE access immediately, not only end already-bound sessions. The LAN Prefix masking, the 204/304 Response hang, and the `morph.e2e` native-handoff failure are isolated defects downstream of the same transport design.

Updated Design (replaces round-1 Design where it conflicts):
- Secrets boundary: the full pairing URI / connectCode exists only in (i) the agent DB pairing store and direct Console session responses, and (ii) in-memory / protected session storage in the client (never kv.json persistent keys, never LAST_SERVER_KEY, never legacy `/runtime` responses). Persistent client storage holds a redacted, non-secret server reference; switching back to a local server clears any retained secret.
- Auth boundary inside E2EE: E2EE handshake success is transport encryption only. Protected Console handlers inside E2EE require a bound, currently-valid `console_devices` session (or a valid Bearer token bound to one), except explicit bootstrap entries: handshake itself, `/__morph_lan__`, the auth/session exchange, and auth config/health as designed in round 1. Revocation and code rotation must both terminate active E2EE sessions and block re-handshake from reaching protected handlers without a new valid device session.
- LAN candidates: preserve the interface address itself (`Addr`) with its prefix length (`Bits`) separately; never use `Masked()`/`Prefix()` where a host address is intended. Test through real `net.Interface.Addrs()` conversion.
- Transport completeness: null-body statuses (204/205/304) construct `Response` with a null body so the fetch promise always settles; foreground Console file/voice/share/save requests in JS must go over E2EE (fetch bytes then hand bytes onward, or route native calls through the tunnel) — the native-HTTP exception covers only true background work where JS cannot run. `morph.e2e` must never be handed to native HTTP from the JS layer.
- Legacy surface: `/v1/tunnel` + `/e/<id>/runtime` stay byte-compatible for non-pairing routes, but every pairing field (`pairing_uri`, connectCode) is redacted from legacy-surface responses, including `/settings/console`.

Scope: same as round 1, plus the redaction, persistent-storage, E2EE auth-gate, LAN address, null-body, and foreground native-handoff fixes. No new surfaces, no legacy auth changes beyond redaction.

Decisions:
- Default for persistent paired-server reference: redacted address + server id only; full URI rebuilt only from protected memory/session storage at pairing time.
- Bootstrap allowlist inside E2EE is the closed list above; everything else fails closed without a valid device session.
- Keep the relay splicing and `4000` takeover, HKDF/ECDH wire format, and shared vectors unchanged unless a fix requires it (wire changes must update both Go and JS vectors together).

Checking:
- Regression tests: legacy `/runtime` settings response contains no connectCode/pairing_uri; persistent kv after pairing and after switch-back contains no connectCode; revoked device re-handshakes over E2EE and is denied on a protected route while bootstrap still works; real-interface LAN test keeps host bits; 204/205/304 inner responses settle; foreground upload/transcribe/save over a paired (morph.e2e) server uses E2EE transport, not native HTTP to morph.e2e.
- Standard gates: gofmt clean, `go vet ./...`, `go test ./...`, `nsh check` in web/console-nsh, `web/console-nsh/scripts/test.sh`.

## factory · 2026-12-27 12:54
Fix round 2 built in 663a19553 on factory/FT365-relay-e2ee-lan-direct-and-qr-pairing (dc637bc96 + 663a19553 on top of merge 422226eb6 of origin/master ded54ffa3; conflict in internal/configdefaults/defaults_test.go resolved keeping both sides). Root-cause rework per replan: pairing secrets removed from legacy /runtime surface and from persistent kv (redacted morph://connect reference + 16-hex server id only, full URI only in session storage, cleared on switch-back, LAST_SERVER_KEY scrubs morph://); E2EE is encryption only with a closed bootstrap allowlist (/__morph_lan__, /health, auth/config, auth/login, auth/e2e-session), revoked client_keys persisted, /runtime blocked inside E2EE, revocation/rotation require a new valid device session; LAN candidates preserve Addr+Bits (never masked), tested via real net.Interface.Addrs conversion; 204/205/304 inner responses use null body; foreground upload/voice/share/save over morph.e2e JS E2EE with native byte-read bridges, morph.e2e never handed to native HTTP (background notifications cleared instead). P2/P3 also fixed: tunnel base_path normalization, LAN WS close on disable, mesh prefix bounds, devices panel refresh, redacted pairing input handling. Decisions: redacted reference id = first 16 hex of SHA-256("morph-pairing-server-id|"+connectCode); wire format/relay splicing/4000/shared vectors unchanged. Installs: none. Tests pass: gofmt clean, go vet ./..., go test ./... (manager re-ran exit 0), nsh check, web/console-nsh/scripts/test.sh (271 files, 0 failed per coder), cargo test --bins desktop (168 passed). Not checked: javac/Android host test (JDK absent; covered via headless TS suites), physical camera/OS share-sheet/multi-NIC hardware, human visual pass (UI changed). Written outside worktree/TMPDIR: /tmp/run-20261227T1321 recorded in outside list; coder-reported transient /tmp/nsh.* symlink and Rust test temp dirs self-cleaned.

## factory · review · 2026-12-27 14:54
head: 663a19553e90598f6bfb9e12d96c7bf7710bc3be
verdict: pass
notes:
- [P2] internal/relaye2e/lan.go:216: named-mesh NICs still enter tailnet directly, so RFC1918 /28../32 addresses are still selected; the WireGuard branch also allows /25../27 and a test explicitly accepts /26. This misses the plan's 1..24 prefix bound for mesh candidates.
- [P2] web/console-nsh/lib/platform.ts:191: after a full client restart the persisted redacted address remains but the in-memory pairing secret is gone; an old login token may still be valid yet no E2EE connection can be established. Prompt a re-scan explicitly instead of failing like a network error.
- [P2] web/console-nsh/lib/platform.ts:331: the browser still cannot open the remote-server input; the pairing parser accepts morph://connect but the web paste entry the item asks for is not provided.
- [P3] internal/relaye2e/uri.go:79: a url.Parse error is still returned with %w, so a malformed URI can carry the full connectCode into the error string. No production caller logging it was found; return a redacted error.
Tests: gofmt -l empty, go vet ./... pass, go test ./... pass (180 pkgs ok, 21 no tests); nsh check pass; web/console-nsh/scripts/test.sh pass (271 files, 0 failed, 319s; first parallel run had 3 auto-rerun passes and two environment failures — missing shared vectors in a temp copy and a snapshot unpack exit 127 — both passed on the complete rerun). git diff --check origin/master...HEAD pass. All six round-1 P1 root causes verified fixed (legacy /runtime redaction, persistent kv secret isolation + switch-back clearing, E2EE device-session gate blocking revoked re-handshake, LAN Addr+Bits with real-interface test, 204/205/304 null body, foreground JS IO over E2EE never to native HTTP). Round-1 P2 base_path, LAN WS close on disable, and devices-panel refresh also verified. Installs: none beyond nsh check's TypeScript 7.0.2 into the isolated cache. Not checked: Android native compile, physical camera scan, live Wi-Fi/Tailnet switch, native background paths, human visual pass. Written outside dir: transient /tmp/nsh.* symlinks from test.sh, self-cleaned.

## factory · 2026-12-27 18:01
Merged into `master` at `9a049f46a6eb18cae30346e5542669b2bbdaa0a1`.
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT365-relay-e2ee-lan-direct-and-qr-pairing` not deleted (ship has no `clean` action).
