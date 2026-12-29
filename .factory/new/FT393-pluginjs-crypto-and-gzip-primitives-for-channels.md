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
