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
