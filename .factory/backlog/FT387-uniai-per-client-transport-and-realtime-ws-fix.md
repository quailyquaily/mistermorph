# Replace global DefaultTransport/AWS monkey-patches with per-client uniai HTTPClient and fix Realtime WebSocket TTS

## factory · 2026-12-29 18:50

Requested by the owner as step 2 of a two-repository cleanup (`quailyquaily/uniai` `FT10` first, then `quailyquaily/mistermorph`):

- **Upstream dependency (keep in `backlog/` until released)**: depends on `quailyquaily/uniai` shipping **`FT10`** (`Config.HTTPClient`, `Config.MaxRetries`, and HTTP/1.1-only WebSocket handshake in `internal/providers/openai/realtime_speech.go`) in a new tagged `uniai` version (`v0.1.94` or newer). Move this item from `backlog/` to `new/` once that `uniai` tag is published.

### Root cause on `origin/master` (`98c07a07a`)

1. When `FT364` (`providers/uniai/transport.go`) implemented single-attempt outer retry governance, `429` `Retry-After` metadata capture, bare-`400` fast-path handling, and wire-JSON optional-parameter healing, `uniai@v0.1.92` had neither `Config.HTTPClient` nor `Config.MaxRetries`.
2. To intercept every provider's wire requests and neutralize inner SDK retries without changing `uniai`, `providers/uniai/transport.go` had to mutate two process-wide globals in `init()` / `prepareTransportForChat()` (`:192-346`):
   - `awsretry.DefaultRetryables` (`prepareBedrockSingleAttemptRetryerLocked`, `:218-227`) to force single-attempt Bedrock calls.
   - `http.DefaultTransport` (`installOnStdTransportLocked`, `:279-345`), replacing it with a cloned `*http.Transport` that installed custom `Proxy`, `DialContext`, `DialTLSContext` (`dialStandardTLS`, `:359-413`), and `RegisterProtocol("http"/"https", alt)`.
3. Installing a non-nil `DialTLSContext` on `http.DefaultTransport` made Go's `net/http` (`t.hasCustomTLSDialer() == true`) bypass `pconn.addTLS(..., onlyH1, ...)` on `Upgrade: websocket` requests (`cm.onlyH1 == true`). `dialStandardTLS` unconditionally advertised `tlsCfg.NextProtos = []string{"h2", "http/1.1"}` (`:394-399`), so `api.openai.com` negotiated `h2` over TLS ALPN and OpenAI Realtime TTS (`wss://api.openai.com/v1/realtime?model=gpt-realtime-2.1-mini` via `providers/uniai/speech.go` -> `uniai.Client.Speech`) failed with:
   `openai realtime connection failed: failed to WebSocket dial: failed to send handshake request: Get "https://api.openai.com/v1/realtime?model=gpt-realtime-2.1-mini": http2: invalid Upgrade request header: ["websocket"]`.

### What to build once `uniai` `FT10` is tagged

1. **Bump `github.com/quailyquaily/uniai`**:
   - Upgrade `github.com/quailyquaily/uniai` in `go.mod` and `go.sum` to the release containing `uniai` `FT10`.
   - Follow the **Model Catalogs** rules in `AGENTS.md`: check whether the bumped `uniai` release adds or changes any priced models in `uniai.DefaultPricingCatalog()`, and if so update `llm/model_context_windows.yaml`, `llm/model_context_window_catalog_test.go`, and `llm/model_latest.yaml` from official provider docs with `checked_at` dates.

2. **Refactor `providers/uniai` to per-client `HTTPClient` + `MaxRetries = 0` and delete all global monkey-patches**:
   - In `providers/uniai/client.go` (`New`, `Chat`, `CountTokens`) and `providers/uniai/evaluate.go`:
     - Configure `uCfg.HTTPClient = &http.Client{Transport: &uniaiRoundTripper{}}` and `maxRetries := 0; uCfg.MaxRetries = &maxRetries` (removing the separate `SubscriptionHTTPClient` field or letting `uniai` inherit `uCfg.HTTPClient`).
     - Remove all `prepareTransportForChat()` calls and `init()` side effects.
   - In `providers/uniai/transport.go`:
     - Implement a clean, lightweight `uniaiRoundTripper` that resolves `base := http.DefaultTransport` at `RoundTrip` time:
       - When `state := activeChatAttemptForIntercept(req.Context()); state != nil`, delegate to `executeAttemptRoundTrip(req, state, base)` (preserving wire-JSON healed-parameter stripping via `stripDroppedParamsFromWireJSON`, `4xx`/`5xx` `Retry-After` + body capture on `chatAttemptState`, and mid-stream read error capture when wrapping `resp.Body` if needed).
       - When `activeChatAttemptForIntercept(req.Context()) == nil` (`CountTokens`, `Evaluate`, `Image`, `Transcribe`, `Speech`, etc.), call `base.RoundTrip(req)` directly without wrapping `resp.Body` (preserving HTTP/2 on normal HTTPS requests, Go stdlib `onlyH1` HTTP/1.1 ALPN and writable `101 Switching Protocols` bodies on WebSocket upgrades, macOS `systemproxy` on `http.DefaultTransport`, and dynamic `testhttp.WithDefaultTransport` overrides in existing unit tests).
     - Delete all global mutation and `net.Pipe` interception code: `init()`, `prepareTransportForChat()`, `installOnStdTransportLocked()`, `hookedStdTransport`, `transportHookMu`, `uniaiAltRoundTripper`, `dialStandardTLS()`, `stdTransportAllowsHTTP2()`, `dialAttemptPipe()`, `serveAttemptPipeConn()`, `prepareBedrockSingleAttemptRetryerLocked()`, `bedrockRetryHookInstalled`, `uniaiBedrockSingleAttemptRetryable`, `activeBedrockChatAttempts`, and `isBedrockInvokeURL()`.
     - Note: in `executeAttemptRoundTrip`, verify that streaming `2xx` responses still record mid-stream `resp.Body.Read` transport errors onto `state.setTransportErr(rerr)` (previously recorded in `serveAttemptPipeConn:546` when `resp.Body.Read` failed mid-stream with a non-`io.EOF` error) by wrapping `2xx` `resp.Body` in a small `io.ReadCloser` on active `Chat` attempts only.

3. **Regression and compatibility checks**:
   - Keep every `FT364` guarantee and test in `providers/uniai/param_heal_test.go`, `providers/uniai/client_test.go`, `providers/uniai/reasoning_stream_test.go`, `providers/codex`, `providers/xaioauth`, and `cmd/mistermorph/consolecmd` passing without modification to external behavior:
     - Single upstream attempt per outer `Chat` loop iteration across OpenAI, Responses, Anthropic, Gemini, Azure, Codex, xAI OAuth, and Bedrock.
     - `429` `Retry-After` / `Retry-After-Ms` propagation, bare-`400` fast-path handling, and `400` unsupported-parameter healing + wire-JSON stripping.
     - Mid-stream SSE read error classification on `2xx` streaming responses.
   - Add dedicated regression tests in `providers/uniai/`:
     1. **Zero global mutation**: assert `http.DefaultTransport` pointer identity (and `DialTLSContext == nil`, `DialTLS == nil` when `*http.Transport`) and `len(awsretry.DefaultRetryables)` are completely unchanged after importing `providers/uniai`, calling `New(...)`, and running `Chat(...)` (including `provider: "bedrock"`).
     2. **HTTP/2 preserved for normal HTTPS LLM calls**: start a local `httptest.NewUnstartedServer` with `EnableHTTP2 = true` and `StartTLS()`, route `Client.Chat` to it via a client/transport trusting `srv.TLS`, and assert the server receives `r.ProtoMajor == 2`.
     3. **OpenAI Realtime WebSocket TTS over HTTP/2-capable TLS server**: against an `httptest.NewUnstartedServer` with `EnableHTTP2 = true` and `StartTLS()`, run `Client.Chat` (confirming `ProtoMajor == 2`) and `Client.Speech` (`gpt-realtime-2.1-mini`) in the same test, verifying `Client.Speech` upgrades cleanly via HTTP/1.1 WebSocket (`101 Switching Protocols`) and returns synthesized audio bytes without `http2: invalid Upgrade request header: ["websocket"]`.
