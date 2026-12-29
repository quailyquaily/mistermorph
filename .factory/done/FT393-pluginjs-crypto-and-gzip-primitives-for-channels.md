---
branch: factory/FT393-pluginjs-crypto-and-gzip-primitives-for-channels
round: 2
---
# Extend pluginjs host.crypto with HMAC, digests, bounded Gzip, AES buffer/cache-file ciphers, Ed25519, and X25519

## factory · 2026-12-30 00:48
Extend `host.crypto` in `internal/pluginjs/jsvm` (`assets/schema/morph-plugin-host.d.ts`) using Go's `crypto/*`, `compress/gzip`, and `golang.org/x/crypto/curve25519` so JavaScript channel plugins (such as LINE, WeChat iLink CDN, and Mixin Blaze/E2EE) can verify webhook signatures, compress/decompress binary frames, encrypt/decrypt large media attachments on disk without loading tens of megabytes into QuickJS memory, and sign/derive Ed25519 & X25519 keys natively.

### 1. Binary Input Convention & Digest / HMAC Helpers
Implement in a dedicated `internal/pluginjs/jsvm/crypto.go` bound onto `host.crypto` in `host.go`:
- Support `CryptoInput = string | { base64: string }` across digest/HMAC/gzip/signing inputs: a plain `string` is UTF-8 bytes; `{ base64: string }` decodes standard or URL-safe base64 (padded or unpadded) to raw bytes.
- Add synchronous methods on `host.crypto` (keeping existing `sha256Base64URL(text)` and `randomHex(bytes?)` unchanged):
  - `sha256Hex(data: CryptoInput): string`
  - `md5Hex(data: CryptoInput): string`
  - `hmacSha256Hex(key: CryptoInput, data: CryptoInput): string`
  - `hmacSha256Base64(key: CryptoInput, data: CryptoInput): string` (standard base64 with padding, matching HTTP webhook headers such as `X-Line-Signature`).

### 2. Bounded Gzip Compression & Decompression
- Add synchronous or async methods on `host.crypto`:
  - `gzipBase64(data: CryptoInput): string` — returns standard base64 of gzipped bytes.
  - `gunzipBase64(base64: string, maxBytes?: number): string` — decompresses standard/URL-safe base64 gzip input with a strict `io.LimitReader` cap (default and hard maximum `8 << 20` bytes / 8 MB, throwing a clear error when exceeded to prevent zip-bomb memory exhaustion) and returns standard base64 of the decompressed bytes, plus `gunzipText(base64: string, maxBytes?: number): string` for UTF-8 JSON payloads (such as Mixin Blaze frames).

### 3. Symmetric AES Ciphers (In-Memory Base64 + Streaming `file_cache_dir` Files)
Support algorithms `"aes-128-ecb"`, `"aes-256-ecb"`, `"aes-128-cbc"`, `"aes-256-cbc"`, `"aes-128-gcm"`, and `"aes-256-gcm"` (with PKCS#7 padding for ECB and CBC; 12-byte default or caller-supplied `ivBase64` and optional `aadBase64` for GCM; ciphertext includes appended GCM tag):
- In-memory small buffers:
  - `aesEncryptBase64(req: AESBufferRequest): string`
  - `aesDecryptBase64(req: AESBufferRequest): string`
  where `AESBufferRequest` is `{ algorithm: AESAlgorithm; keyBase64: string; ivBase64?: string; aadBase64?: string; data: CryptoInput }` (cap buffer size to `8 << 20` bytes).
- Streaming cache-file encryption/decryption (available to channel modules with `file_cache_dir` configured, bounded by the channel's `maxFileBytes` or 100 MB ceiling, so large WeChat CDN media never enters QuickJS memory):
  - `aesEncryptCacheFile(req: AESCacheFileRequest): Promise<ProcessedCacheFile>`
  - `aesDecryptCacheFile(req: AESCacheFileRequest): Promise<ProcessedCacheFile>`
  where `AESCacheFileRequest` is `{ algorithm: AESAlgorithm; keyBase64: string; ivBase64?: string; aadBase64?: string; inputPath: string; fileName?: string }` and `ProcessedCacheFile` returns `{ path: string; fileName: string; size: number; md5Hex: string; sha256Hex: string }`.
  - **Path containment invariant**: `inputPath` must resolve (after `filepath.EvalSymlinks`) strictly inside `file_cache_dir` (rejecting escapes or symlinks outside `file_cache_dir`), and the output file must be newly created inside `<file_cache_dir>/<channel_id>/` with mode `0600` using a random hex prefix and sanitized filename (cleaning up partial output on cipher/padding/auth failure).

### 4. Ed25519 Signing & Curve25519 / X25519 Key Agreement
- `ed25519SignBase64(req: { privateKeyBase64: string; data: CryptoInput; urlSafe?: boolean }): string` — accepts either a 32-byte Ed25519 seed or 64-byte Ed25519 private key (standard or URL-safe base64), signs `data`, and returns standard base64 (or unpadded base64url when `urlSafe: true`, directly usable for EdDSA JWTs).
- `ed25519PrivateToX25519Base64(privateKeyBase64: string): string` — SHA-512 clamp conversion of a 32-byte seed / 64-byte Ed25519 private key to a 32-byte X25519 private scalar (standard base64).
- `ed25519PublicToX25519Base64(publicKeyBase64: string): string` — birational Edwards-to-Montgomery conversion `(1 + y) / (1 - y) mod p` (`filippo.io/edwards25519` or equivalent validated curve conversion matching `internal/mixinapi/encrypted_message.go`) returning a 32-byte X25519 public key in standard base64 (rejecting invalid curve points).
- `x25519SharedKeyBase64(req: { privateKeyBase64: string; publicKeyBase64: string }): string` — `curve25519.X25519` scalar multiplication returning the 32-byte shared secret in standard base64.

### 5. Declarations, Documentation & Tests
- Update `assets/schema/morph-plugin-host.d.ts`, `docs/plugins.md`, and `web/vitepress/docs/guide/plugins.md`, and update/extend `internal/pluginjs/host_test.go` declaration parity assertions.
- Add thorough table-driven unit tests in `internal/pluginjs/` covering:
  - Known test vectors for `hmacSha256Base64`/`hmacSha256Hex`, `sha256Hex`, and `md5Hex` on both UTF-8 text and `{ base64 }` binary inputs.
  - `gzipBase64` / `gunzipBase64` / `gunzipText` round-trips and rejection when decompressed output exceeds `maxBytes`.
  - `aes-128-ecb`, `aes-256-cbc`, and `aes-128-gcm` round-trips for both `aesEncryptBase64`/`aesDecryptBase64` and `aesEncryptCacheFile`/`aesDecryptCacheFile`, including tampered ciphertext rejection and symlink/path-traversal rejection outside `file_cache_dir`.
  - Ed25519 signing, Ed25519-to-X25519 key conversion (cross-checked against `internal/mixinapi` vectors), and two-party X25519 ECDH shared secret agreement.

## factory · plan · 2026-12-30 01:51
Behaviour: `CryptoInput = string | { base64 }` (string = UTF-8, object = standard/URL-safe base64 padded or unpadded) for digest/HMAC/gzip/signing inputs. Sync: `sha256Hex`, `md5Hex`, `hmacSha256Hex`, `hmacSha256Base64` (standard padded base64), keeping `sha256Base64URL`/`randomHex` unchanged. Bounded gzip: `gzipBase64`; `gunzipBase64`/`gunzipText` with `io.LimitReader` cap, default and hard maximum 8 MiB, clear error over cap. AES for `aes-128-ecb`, `aes-256-ecb`, `aes-128-cbc`, `aes-256-cbc`, `aes-128-gcm`, `aes-256-gcm`: in-memory `aesEncryptBase64`/`aesDecryptBase64` capped at 8 MiB decoded (PKCS#7 for ECB/CBC, tag appended for GCM); streaming `aesEncryptCacheFile`/`aesDecryptCacheFile` returning `{ path, fileName, size, md5Hex, sha256Hex }`. Ed25519: `ed25519SignBase64` (32-byte seed or 64-byte key, `urlSafe` = unpadded base64url), `ed25519PrivateToX25519Base64` (SHA-512 clamp, matching `internal/mixinapi` `curveKeyPair`), `ed25519PublicToX25519Base64` (validated Edwards-to-Montgomery), `x25519SharedKeyBase64`. Empty-string inputs hash/gzip/encrypt as empty bytes; bad keys/IV lengths/base64/algorithms, truncated ciphertext, bad padding, GCM auth failure, gunzip over cap, and invalid curve points all throw and never return partial results. First-run/cache-file: reject when `file_cache_dir` is unset or the module has no channel.

Design: new `internal/pluginjs/jsvm/crypto.go` (pure helpers + natives), registered in `host.go`. Sync natives follow `sha256Base64URL`; cache-file methods are async via `asyncJSONPromiseForCall` + JS `unwrap` like `nativeDownloadToCache`, so call cancellation applies. Host owns `FileCacheDir`, channel ID, `MaxFileBytes`. Invariants: input resolved only via `filecache.ResolveFile` (EvalSymlinks containment, regular file, size cap = channel `maxFileBytes` or 100 MB); output newly created `O_EXCL` 0600 in `<file_cache_dir>/<channel_id>/` with random hex prefix + sanitized filename; partial output removed on any cipher/padding/auth failure; `md5Hex`/`sha256Hex`/`size` describe the output file (tee while writing). Buffer IV convention: omitted GCM nonce (12 B) / CBC IV (16 B) is generated and prepended; supplied IV is not prepended and must be supplied again to decrypt; ECB takes no IV (non-empty `ivBase64` rejected); AAD is GCM-only. Cache-file ECB/CBC stream blockwise (decrypt holds back the last block to validate padding before writing it; CBC generated IV is a file header). Cache-file GCM is a documented chunked-AEAD on-disk format (12 B base-nonce header, length-framed ≤64 KiB chunks, counter-xored nonces, final-chunk flag in AAD) because stdlib GCM cannot stream single-shot; buffer GCM stays single-shot `nonce||ct||tag`.

Scope: `crypto.go`, `host.go` prelude/registration, `morph-plugin-host.d.ts`, `docs/plugins.md`, `web/vitepress/docs/guide/plugins.md`, `host_test.go` parity + new tests. Out: FT394–FT396, `mixinapi` changes, real channel plugins, Console UI.

Decisions: IV-prepend and chunked cache-file GCM formats above; ECB rejects `ivBase64`; AAD GCM-only; digests over output bytes; gunzip hard cap 8 MiB; new dependency `filippo.io/edwards25519` for validated public-key conversion.

Checking: known vectors (SHA-256 of empty, MD5 of "abc", RFC 4231 HMAC) on UTF-8 and `{base64}` inputs; gzip round-trips + cap rejection; AES buffer and cache-file round-trips for ECB/CBC/GCM incl. tamper rejection, traversal/symlink rejection, 0600 output, digest recomputation; Ed25519 sign verified with stdlib, private conversion cross-checked against `mixinapi`, public conversion == X25519(converted private, basepoint), two-party X25519 agreement. Gate: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-30 01:51
Built on `factory/FT393-pluginjs-crypto-and-gzip-primitives-for-channels` at `547c4c05e`: new `internal/pluginjs/jsvm/crypto.go` with all digest/HMAC, bounded gzip, AES buffer + streaming cache-file, Ed25519 and X25519 natives; `host.go` prelude now builds the crypto object per call (`makeCrypto(callId)`) so cache-file ops bind to their call, root and per-call hosts expose the same frozen 17 methods; `HostCrypto` and request types in `morph-plugin-host.d.ts`; docs in `docs/plugins.md` and `web/vitepress/docs/guide/plugins.md`; new `internal/pluginjs/crypto_test.go` (incl. a both-directions parity check between runtime methods and the declaration) and extended parity list in `host_test.go`.

Decisions taken in the build: the prelude tags a `CryptoInput` as one string (`"s"`+text / `"b"`+base64) instead of unmarshalling a JS value in Go, and non-string/non-`{base64}` inputs throw `TypeError`; `ProcessedCacheFile.fileName` is the sanitized name without the random prefix (`path` has the full path), matching `DownloadedMedia`; cache-file GCM decrypt treats the header nonce as authoritative and rejects a differing supplied `ivBase64`; 64-byte Ed25519 keys whose public half does not match the seed are rejected; `gunzipText` rejects non-UTF-8 output; GCM nonces must be exactly 12 bytes; an encrypt output can exceed the input limit slightly (pinned by a test).

Installs: `filippo.io/edwards25519 v1.1.1` via `go get` (from the local module cache) for validated Edwards-to-Montgomery conversion.

Tests: full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages ok per coder run; manager re-verified gofmt, `go vet ./internal/pluginjs/...`, `go test ./internal/pluginjs/... ./internal/mixinapi/...` and full `go test ./...`, exit 0). No forbidden path changed.

Not checked: cancelling a call mid cache-file cipher (context is checked per read, no test); the 0600 assertion is insensitive under this machine's umask 077 (verified separately under umask 022); private-key conversion cross-checked against a recomputation of `mixinapi`'s unexported `curveKeyPair`, not the function itself; no real LINE/WeChat/Mixin plugin run; vitepress site not built. UI: no Console UI changed (vitepress markdown only).

## factory · review · 2026-12-30 01:57
head: 547c4c05e4b2ffdc83590785a4270d26dc2c6eca
verdict: fix
fix:
- [P1] internal/pluginjs/jsvm/crypto.go:743: when `</var/cache/morph_nest>/<channel_id>` is already a symlink pointing outside the cache, `MkdirAll` and `OpenFile` follow it and create the output file (including decrypted plaintext) outside `/var/cache/morph_nest`; the output directory must be re-checked after resolving symlinks so it still satisfies the cache containment invariant, as `filecache.ResolveFile` does for input (existing tests only cover input traversal).
notes:
- [P2] internal/pluginjs/jsvm/crypto.go:397: buffer decrypt caps ciphertext at 8 MiB + 32 but does not cap the resulting plaintext; with externally produced valid GCM ciphertext and an explicitly supplied nonce, plaintext can exceed 8 MiB. Cap plaintext while allowing ciphertext overhead.
- [P2] internal/pluginjs/jsvm/crypto.go:884: the Ed25519 identity encoding (`01` followed by 31 zero bytes) passes `SetBytes`, but the conversion denominator is zero and `BytesMontgomery` returns an all-zero public key instead of rejecting it. Reject inputs that cannot yield a valid X25519 public key.
- [P2] internal/pluginjs/jsvm/crypto.go:65: `TrimRight(..., "=")` accepts any number of trailing `=`, so `{base64: "==="}` is treated as empty input. Accept valid padded/unpadded forms and reject bad padding.
- [P2] internal/pluginjs/jsvm/crypto.go:751: with a relative cache dir (`cache`), the returned `path` is also relative (`cache/<channel_id>/...`), so feeding it back as `inputPath` double-joins the cache root. Return an absolute path as the type promises.
- [P3] assets/schema/morph-plugin-host.d.ts:146: the comment promises decryption rejects wrong keys or tampered files in general; ECB/CBC only check length and padding. Limit the integrity promise to GCM.

## factory · 2026-12-30 03:41
Fix round 2 built on `factory/FT393-pluginjs-crypto-and-gzip-primitives-for-channels` at `5bbb08ac3`: fixed all six findings from the 2026-12-30 01:57 review. P1: cache-file output now goes through an `os.Root` on `/var/cache/morph_nest`, so a `</var/cache/morph_nest>/<channel_id>` symlink pointing outside is refused and nothing is written there; cleanup uses the same root. P2s: buffer decrypt now caps plaintext at 8 MiB (ciphertext overhead still allowed); `ed25519PublicToX25519Base64` rejects all eight small-order/invalid X25519-yielding encodings; base64 padding is optional but must be correct (`===`, `QQ=`, `YWJj=` rejected); returned cache-file `path` is always absolute. P3: host declaration and `docs/plugins.md` now limit wrong-key/tamper detection to GCM and note ECB/CBC can return wrong bytes without error.

Decisions taken: an in-cache channel symlink is still accepted (matching `filecache.ResolveFile` for input, covered by a test); returned path is built from the absolute cache dir without resolving symlinks; output step also refuses empty/non-local channel id; unpadded non-zero trailing bits remain lenient (finding was padding only).

Installs: none outside the pinned set (Go 1.27.5 toolchain/modules from local cache into a throwaway HOME under TMPDIR).

Tests: full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages ok per coder; manager re-verified gofmt, `go vet ./internal/pluginjs/...`, `go test ./internal/pluginjs/... ./internal/mixinapi/...` and full `go test ./...`, exit 0). New regression tests in `internal/pluginjs/crypto_test.go` cover symlinked-output escape (encrypt+decrypt+dangling), plaintext cap in GCM/CBC/ECB with exactly 8 MiB round-tripping, eight low-order public keys, bad padding on data/keys, and relative-cache absolute path fed back as input; coder confirmed they fail against the old code (except a padding-inside case already rejected). No forbidden path changed.

Not checked: Windows/macOS `os.Root` behaviour (Linux only); mid-call channel-folder swap has no test (relies on `os.Root`); Console/vitepress not built (vitepress line still accurate). UI: no Console UI changed.

## factory · review · 2026-12-30 03:48
head: 5bbb08ac32cce739db61c10dcfeaaaf1be338e9b
verdict: pass
notes:
- [P2] internal/pluginjs/jsvm/crypto.go:759: an absolute channel-directory symlink pointing inside the cache is rejected because `os.Root` refuses absolute symlink targets, while relative in-cache symlinks work; the compatibility with `filecache.ResolveFile` claimed for in-cache symlinks is therefore narrower. Cache containment remains intact. The invariant for any follow-up: cache-file output must stay inside the cache root (external targets stay refused) without claiming absolute in-cache symlinks are accepted.
- [P3] docs/plugins.md:571: the webhook example computes `ok` but proceeds to download and decrypt even when verification fails; an example demonstrating signature verification should stop processing on mismatch.


## factory · 2026-12-30 08:46
Shipped: merged into master as bb2dd41b2 (merge commit), tagged v0.3.226, pushed to origin. No linked issue or PR to close. Branch left on origin (ship has no clean step).
