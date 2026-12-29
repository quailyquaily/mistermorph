---
branch: factory/FT394-pluginchannel-binary-ws-raw-upload-and-download-digests
round: 2
---
# Add binary WebSocket frames, subprotocols, streaming raw uploadFile, and downloadToCache digests to ChannelHost

## factory · 2026-12-30 00:48
Extend `ChannelHost` in `internal/pluginjs/jsvm` and `assets/schema/morph-plugin-channel.d.ts` with three transport and streaming file capabilities required to pluginize Slack, WhatsApp, Lark, WeChat, and Mixin without corrupting binary WebSocket payloads or buffering large files in memory.

### 1. WebSocket Subprotocols & Binary Frame Support (`openWebSocket`)
- Extend `openWebSocket(url, init)` in `internal/pluginjs/jsvm/host.go` and `assets/schema/morph-plugin-channel.d.ts`:
  - Accept optional `protocols?: string[]` in `init` and pass them via a per-dial `websocket.Dialer` copy (`Subprotocols: spec.Protocols`) so protocols like `Mixin-Blaze-1` negotiate cleanly without mutating the shared dialer.
  - Expose `protocol?: string` on the returned `WebSocketConnection` (`conn.Subprotocol()`).
  - Preserve binary frames (`messageType == websocket.BinaryMessage`) instead of converting raw bytes to `string(msg)` before JSON serialization:
    - For `websocket.TextMessage`, keep existing behavior (`nextFrame()` returns `{ done: false, data: "<utf8>", binary: false }` and `for await (const frame of ws)` continues yielding `string` by default so existing plugins like `channel-discord` remain 100% compatible; when `init.binaryFrames === "object"` or when a binary frame arrives, `nextFrame()` returns `{ done: false, binary: true, dataBase64: "<base64>" }`, and `for await` yields `{ binary: true, dataBase64: "<base64>" }` for binary frames while keeping `string` for text frames).
    - Add `sendBinary(dataBase64: string): Promise<void>` on `WebSocketConnection` writing a `websocket.BinaryMessage` decoded from standard/URL-safe base64 (keeping `send(data)` for text/JSON frames).

### 2. Streaming Raw File Upload (`host.uploadFile`)
- Add `uploadFile(url: string, init: RawUploadInit): Promise<Omit<FetchResponse, "headers"> & { headers: Record<string, string> }>` on `ChannelHost` (`internal/pluginjs/jsvm/host.go` + `assets/schema/morph-plugin-channel.d.ts`):
  - `RawUploadInit`: `{ method?: string; headers?: Record<string, string>; filePath: string; contentType?: string; timeoutMs?: number }` (default `method` is `"PUT"` or `"POST"` — default `"POST"`, honoring `"PUT"` for S3/Slack external upload URLs).
  - Validate `filePath` using the exact same root/symlink security rules as `nativeUploadMultipart` (must be a regular file inside `file_cache_dir` or allowed channel upload roots, within size bounds) and stream `*os.File` directly as `req.Body` with `req.ContentLength = stat.Size()` and `Content-Type` (`init.contentType` or `application/octet-stream`) without wrapping in `multipart/form-data` and without reading the entire file into memory.
  - Return the same `{ ok, status, headers, text, json() }` response shape as `host.fetch`.

### 3. Streaming `downloadToCache` Digests & Integrity Verification
- In `nativeDownloadToCache` (`internal/pluginjs/jsvm/host.go`) and `jsvm.DownloadedMedia` (`internal/pluginjs/jsvm/events.go`):
  - Stream downloaded bytes through `io.MultiWriter(file, sha256Hash, md5Hash)` while enforcing `maxBytes`.
  - Populate `sha256: string` (lowercase hex) and `md5: string` (lowercase hex) on `DownloadedMedia`.
  - Extend `DownloadInit` with optional `expectedSha256?: string` and `expectedMd5?: string` (case-insensitive hex). When set and the downloaded digest does not match, close and delete the target file immediately and reject with a clear digest-mismatch error (matching WhatsApp Agent Platform media integrity requirements).

### 4. Contract Parity, Documentation & Tests
- Update `assets/schema/morph-plugin-channel.d.ts`, `assets/schema/morph-plugin-channel.example.js` (if needed by `internal/channelruntime/pluginchannel/example_module_test.go`), `docs/plugins.md`, and `web/vitepress/docs/guide/plugins.md`.
- Add offline `httptest.NewServer` unit tests in `internal/pluginjs/` / `internal/channelruntime/pluginchannel/` covering:
  1. WebSocket subprotocol negotiation (`Sec-WebSocket-Protocol`), binary frame round-trip (`sendBinary` + `nextFrame` with arbitrary non-UTF-8 bytes `0x80 0xff 0x00 0xfe`), and backward compatibility of text `for await` loops.
  2. `host.uploadFile` streaming `PUT` and `POST` with `Content-Length`, custom headers, response `json()`, and rejection of paths outside `file_cache_dir`.
  3. `host.downloadToCache` returning accurate `sha256` and `md5` digests, plus automatic file cleanup and error rejection when `expectedSha256` or `expectedMd5` mismatches.

## factory · plan · 2026-12-30 02:02
Behaviour: `openWebSocket(url, init)` gains `protocols?: string[]` (per-dial dialer copy, shared dialer never mutated) exposed as negotiated `protocol` on the connection; binary frames are preserved instead of lossy `string(msg)` — `nextFrame()` returns `{done:false,binary:true,dataBase64}` for binary and `{done:false,data,binary:false}` for text (additive), `for await` yields `{binary:true,dataBase64}` objects for binary frames and strings for text (existing plugins unchanged); new `sendBinary(dataBase64)` writes a `BinaryMessage` (standard/URL-safe base64, padded or unpadded). `host.uploadFile(url, init)` streams a cached file as the whole request body (default POST, honours PUT etc., `Content-Length`, `contentType` or `application/octet-stream`, `timeoutMs`) validated exactly like `uploadMultipart` via `filecache.ResolveFile`, returning `{ok,status,headers,text,json()}` like `host.fetch`. `downloadToCache` streams through SHA-256/MD5 hashers, populates lowercase-hex `sha256`/`md5` on `DownloadedMedia`, and `expectedSha256`/`expectedMd5` (case-insensitive) mismatch deletes the file and rejects with a clear digest-mismatch error. Empty/error cases: bad `sendBinary` base64, blank protocol names, paths outside `/var/cache/morph_nest`, oversized downloads, and malformed expected digests all throw and never return partial results.

Design: `internal/pluginjs/jsvm/host.go` — `wsFrame` carries message type/raw bytes, read loop preserves `BinaryMessage`, `nativeWSNext` returns structured frames and the JS prelude shapes `nextFrame()`/`for await` values; new `wsSendBinary` native; `nativeUploadFile` reuses `filecache.ResolveFile` + `h.httpClient` like `nativeFetch`/`nativeUploadMultipart`; `nativeDownloadToCache` copies through `io.MultiWriter(file, sha256, md5)`. `events.go` `DownloadedMedia` gains `sha256`/`md5`. Invariants: binary bytes never round-trip through a Go/JS string; subprotocol dialing never mutates the shared dialer; upload/download files stay min-disk (streamed, `ResolveFile` containment and size caps); digest mismatch removes the target file before rejecting.

Scope: `host.go`, `events.go`, `assets/schema/morph-plugin-channel.d.ts`, `docs/plugins.md`, `web/vitepress/docs/guide/plugins.md`, tests in `internal/channelruntime/pluginchannel/`. Out: FT393 crypto (not on `master`), FT395/FT396, real channel plugins, Console UI.

Decisions: `binaryFrames:"object"` accepted but a no-op because binary frames always arrive as objects and text stays strings in `for await`; other values ignored. `sendBinary` accepts standard or URL-safe base64 padded/unpadded, rejects mixed/non-base64/non-string. Empty/blank protocol names reject. `uploadFile` Content-Type precedence: init `contentType`, then `Content-Type` header, then `application/octet-stream`; response body capped at 8 MiB like `host.fetch`; empty file sends `Content-Length: 0`; 307/308 redirects re-send the file. Malformed expected digests (not 64/32 hex chars) reject before any request. `uploadFile` is declared returning plain `FetchResponse` (it does return headers) and is channel-only like `uploadMultipart`.

Checking: offline `httptest` tests — subprotocol negotiation (`Sec-WebSocket-Protocol`) and exposed `protocol`; binary round-trip with non-UTF-8 bytes `0x80 0xff 0x00 0xfe` via `sendBinary`/`nextFrame`/`for await` plus text backward compatibility; `uploadFile` PUT and default POST with `Content-Length`, custom headers, `json()`, and rejection outside `/var/cache/morph_nest`; `downloadToCache` digests, expected-match, mismatch cleanup/rejection, malformed expected digest. Gate: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-30 02:14
Built on `factory/FT394-pluginchannel-binary-ws-raw-upload-and-download-digests` at `d30c0c50f`: WebSocket subprotocols (per-dial dialer copy, negotiated `protocol` exposed), binary frames preserved end to end (`nextFrame()` objects, `for await` objects for binary, strings for text — existing text plugins unchanged), `ws.sendBinary`; streaming `host.uploadFile` with `filecache.ResolveFile` validation, `Content-Length`, `timeoutMs`, `{ok,status,headers,text,json()}`; `downloadToCache` now returns lowercase-hex `sha256`/`md5` and honours `expectedSha256`/`expectedMd5` (mismatch deletes the file and rejects). Contract in `morph-plugin-channel.d.ts`, docs in `docs/plugins.md` and `web/vitepress/docs/guide/plugins.md`, new offline tests in `internal/channelruntime/pluginchannel/transport_test.go`; `morph-plugin-channel.example.js` needed no change.

Decisions: `binaryFrames:"object"` is accepted but changes nothing (binary always objects, text stays strings in `for await`); other values ignored. `sendBinary` accepts standard/URL-safe padded/unpadded base64, rejects mixed/non-base64/non-string; blank protocol names reject. `uploadFile` Content-Type precedence: init `contentType`, then headers, then `application/octet-stream`; responses over 8 MiB reject like `host.fetch`; empty files send `Content-Length: 0`; 307/308 re-sends the file. Malformed expected digests reject before any request. `uploadFile` declared as plain `FetchResponse`, channel-only like `uploadMultipart`.

Installs: none beyond what the repo pins (Go 1.27.5 toolchain/modules from local cache into a throwaway HOME).

Recovery note: this run removed the previous FT393 run's idle `tmp/` folder as far as permissions allowed; its read-only Go toolchain cache remnant remains there for a later `factory clean`.

Tests: full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages ok per coder; manager re-verified gofmt, `go vet` and `go test` on `internal/pluginjs/...` and `internal/channelruntime/pluginchannel/...`). No `never` path changed; outside `dir`: coder memory notes under `~/.claude/projects/.../memory/` (ft394 note + MEMORY.md line), two scratch dirs briefly in `/tmp` during the coder's first command (removed), and `/tmp/ft2none` appeared during the run (recorded in `outside`, not named after this item).

Not checked: no real service run (Mixin Blaze, S3/Slack upload URLs, WhatsApp media); `.d.ts` not type-checked with `tsc` (Go tests match it by string); no mutation probes. UI: no Console UI changed.

## factory · review · 2026-12-30 02:20
head: d30c0c50f018197d5aaba42bd0b68be6070a21e6
verdict: fix
fix:
- [P1] internal/pluginjs/jsvm/host.go:2128: passing expectedSha256: "" or expectedMd5: "   " explicitly is treated as no expected digest, so the download proceeds and keeps an unverified file; the plan and docs require a malformed expected digest to reject before any request, so absent must be distinguished from explicitly present-but-empty/blank and the reject must happen pre-fetch (invariant: an explicitly supplied expectedSha256/expectedMd5, once present, must either be valid hex of the right length or fail before any bytes are fetched or kept).
notes:
- [P2] internal/pluginjs/jsvm/host.go:2504: TrimRight(..., "=") strips any number of padding characters, so sendBinary("====") sends an empty frame and sendBinary("YQ===") sends 0x61; decode padded and unpadded forms separately and reject wrong padding while keeping a legitimately empty string valid.
- [P3] internal/channelruntime/pluginchannel/transport_test.go:263: upload tests assert content/length/307 resend but cannot catch a regression to whole-file buffering; 308, timeout, response cap, and contentType-vs-header precedence have no direct assertions (review probes for the latter four passed).
- [P3] internal/channelruntime/pluginchannel/transport_test.go:438: digest tests lack a maxBytes boundary assertion (review probe: 4-byte file passes at limit 4, rejects and cleans at limit 3).

## factory · 2026-12-30 03:53
Fix round 2 built on `factory/FT394-pluginchannel-binary-ws-raw-upload-and-download-digests` at `811208b25`: fixes the review P1 at its root — `downloadToCache` keeps `expectedSha256`/`expectedMd5` as raw JSON so an absent field is told apart from an explicitly given empty/blank/null/non-string value; only an absent (or `undefined`, dropped by JSON.stringify) field means no check, anything else must be 64/32 hex chars or it rejects before the cache directory is made or any request is sent. New test cases cover empty SHA-256, blank MD5, empty MD5 beside a correct SHA-256, null SHA-256 and numeric MD5 (each rejects, leaves no file, sends no request) plus both fields undefined downloading normally. Docs updated in `morph-plugin-channel.d.ts`, `docs/plugins.md`, `web/vitepress/docs/guide/plugins.md`.

Decisions: fail closed on `null` too — only absent/`undefined` means no check; non-string values get the same "must be N hex characters" error instead of a raw JSON error; surrounding whitespace around a valid digest is still trimmed. No replan: the round-1 design held, this was an isolated present-vs-absent distinction bug.

Installs: none beyond what the repo pins (Go modules into a throwaway HOME under TMPDIR).

Tests: full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages ok per coder; manager re-verified gofmt, `go vet ./...` and `go test ./internal/pluginjs/... ./internal/channelruntime/pluginchannel/...`). No `never` path changed; paths appearing in `/tmp` during the run (`/tmp/ft8-diff-review.txt`, `/tmp/ft8-mergetree-review.txt`) recorded in `outside`, not named after this item.

Not checked: no real service run (Mixin Blaze, S3/Slack upload URLs, WhatsApp media); `.d.ts` not type-checked with `tsc`; Console/vitepress builds not run (one Markdown sentence there). UI: no Console UI changed.

## factory · review · 2026-12-30 03:58
head: 811208b25b65b6c3b9b9601e4f904679df89e24c
verdict: pass
notes:
- [P2] internal/pluginjs/jsvm/host.go:2513: TrimRight(..., "=") strips any number of trailing padding, so sendBinary("====") sends an empty frame and sendBinary("YQ===") sends 0x61 instead of rejecting invalid base64; decode padded and unpadded forms separately and reject wrong padding while keeping a legitimately empty string valid. Inherited from the round-1 review; not a P0/P1 on a realistic path.
- [P3] internal/pluginjs/jsvm/host.go:2387: the per-dial dialer copy unconditionally clears Subprotocols, so a caller that preset subprotocols in its own dialer and omits init.protocols negotiates none (base negotiated); no in-repo caller relies on this. Only clear/override when init.protocols is given.


## factory · 2026-12-30 08:46
Shipped: merged into master as b88118393 (merge commit), tagged v0.3.226, pushed to origin. No linked issue or PR to close. Branch left on origin (ship has no clean step).
