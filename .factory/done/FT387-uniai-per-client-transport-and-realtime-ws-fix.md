---
branch: factory/FT387-uniai-per-client-transport-and-realtime-ws-fix
round: 1
---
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

## factory · 2026-12-29 20:05

`quailyquaily/uniai` shipped `FT10` as **`v0.1.94`** (`560d1a9`). Moving `FT387` from `backlog/` to `new/` with three concrete refinements verified against `uniai@v0.1.94`:

1. **Exact `uniai` target version (`v0.1.94`) and zero catalog churn**:
   - Bump `github.com/quailyquaily/uniai` in `go.mod` / `go.sum` directly to **`v0.1.94`** (`560d1a9`).
   - Verified `v0.1.92..v0.1.94` has zero changes to `uniai.DefaultPricingCatalog()` or model IDs (`v0.1.93` only raised `uniai`'s `go` floor to `1.26.10`, already satisfied by `mistermorph`'s `go 1.27.5`), so `llm/model_context_windows.yaml` and `llm/model_latest.yaml` require no edits unless a newer `uniai` tag is pulled.

2. **Preserve HTTP/1.1-only WebSocket handshake cloning behind `uniaiRoundTripper`**:
   - In `uniai@v0.1.94`, `realtimeHandshakeClient` (`internal/providers/openai/realtime_speech.go:238-273`) clones an HTTP/1.1-only transport only when `client.Transport` (or `nil` -> `http.DefaultTransport`) is directly an `*http.Transport`, and preserves custom non-`*http.Transport` `http.RoundTripper` implementations as-is so caller interceptors/mocks keep working.
   - Because `mistermorph` sets `uCfg.HTTPClient = &http.Client{Transport: &uniaiRoundTripper{}}`, `client.Transport` is `*uniaiRoundTripper` rather than `*http.Transport`, which would otherwise skip `uniai`'s `*http.Transport` HTTP/1.1 clone path.
   - Therefore, in `uniaiRoundTripper.RoundTrip(req)`:
     - When `activeChatAttemptForIntercept(req.Context()) == nil`, `req` is an RFC 6455 WebSocket upgrade (`Connection` includes `Upgrade` and `strings.EqualFold(req.Header.Get("Upgrade"), "websocket")`), and `base` (`http.DefaultTransport`) is a non-nil `*http.Transport`, perform the round-trip on an HTTP/1.1-only clone of `base` (`cloned := httpTr.Clone()`, `cloned.ForceAttemptHTTP2 = false`, `cloned.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)`, `var p http.Protocols; p.SetHTTP1(true); cloned.Protocols = &p`, and filter `"h2"` case-insensitively out of `cloned.TLSClientConfig.NextProtos`, falling back to `[]string{"http/1.1"}` when empty; call `cloned.CloseIdleConnections()` once `cloned.RoundTrip(req)` returns — `101 Switching Protocols` connections never enter `idleConn`, while non-`101` responses release any idle socket).
     - When `base` is a custom non-`*http.Transport` `http.RoundTripper` (such as `testhttp.WithDefaultTransport`), delegate directly to `base.RoundTrip(req)`.

3. **Method name clarification in regression test #3**:
   - On `mistermorph/providers/uniai.Client` (`providers/uniai/speech.go:16`), the speech synthesis entrypoint is **`Client.Speak(ctx, llm.SpeechRequest{...})`** (wrapping `uniai`'s `Client.Speech`). Run `Client.Chat` (confirming `r.ProtoMajor == 2`) and **`Client.Speak`** (`gpt-realtime-2.1-mini`, confirming `r.ProtoMajor == 1` and `101 Switching Protocols`) against the HTTP/2-enabled TLS `httptest` server, including a subcase where `http.DefaultTransport` is a `*http.Transport` configured with `TLSClientConfig.NextProtos = []string{"H2"}` or `[]string{"h2", "http/1.1"}` so the `uniaiRoundTripper` HTTP/1.1-only WebSocket clone is exercised directly.

## factory · plan · 2026-12-29 20:27
## Behaviour
- Importing providers/uniai, calling New(), Chat() (incl. bedrock) must not change http.DefaultTransport identity / DialTLSContext / DialTLS, nor len(awsretry.DefaultRetryables).
- Chat attempts: single upstream attempt per outer loop iteration (via uniai MaxRetries=0); mistermorph outer loop still does FT364 healing/Retry-After/bare-400 etc. Wire JSON param stripping still happens on Chat attempts.
- Non-Chat calls (CountTokens, Evaluate, Image, Transcribe, Speech/Speak): delegate to http.DefaultTransport resolved at RoundTrip time, no body wrapping, preserving HTTP/2, systemproxy, testhttp.WithDefaultTransport overrides.
- WebSocket upgrade to OpenAI Realtime (via Speak -> uniai Speech) must succeed even when DefaultTransport is HTTP/2-capable *http.Transport with h2 in TLS NextProtos: uniaiRoundTripper clones HTTP/1.1-only transport for that request only (see factory refinement 2026-12-29 20:05). Normal HTTPS Chat must keep HTTP/2 (ProtoMajor==2).
- Mid-stream Read errors on 2xx streaming Chat responses are recorded via state.setTransportErr (non-EOF).

## Design
- Owner of state: chatAttemptState in context (unchanged). Per-client transport: uniaiRoundTripper{ } stateless, resolves base := http.DefaultTransport at RoundTrip time.
- Branch: if state:=activeChatAttemptForIntercept(ctx); state!=nil -> executeAttemptRoundTrip(req,state,base), and wrap 2xx resp.Body to record mid-stream errors. Note executeAttemptRoundTrip itself calls base with upstream ctx (isUpstreamRoundTrip guard prevents recursion).
- Else if websocket upgrade && base is *http.Transport -> HTTP/1.1-only clone per factory refinement (ForceAttemptHTTP2=false, TLSNextProto empty map, Protocols HTTP1 only, strip h2/H2 from NextProtos fallback ["http/1.1"], CloseIdleConnections after RoundTrip). Else base.RoundTrip(req) directly.
- Delete globals: init(), prepareTransportForChat(), installOnStdTransportLocked, hookedStdTransport, transportHookMu, uniaiAltRoundTripper, dialStandardTLS, stdTransportAllowsHTTP2, dialAttemptPipe, serveAttemptPipeConn, prepareBedrockSingleAttemptRetryerLocked, bedrockRetryHookInstalled, uniaiBedrockSingleAttemptRetryable, activeBedrockChatAttempts, isBedrockInvokeURL, uniaiDirectRoundTripper (replace usages). Keep executeAttemptRoundTrip + strip helpers + recordWireSentParamsFromBody + chatAttemptState.
- client.go New: uCfg.HTTPClient=&http.Client{Transport:&uniaiRoundTripper{}}, maxRetries:=0; uCfg.MaxRetries=&maxRetries ; set SubscriptionHTTPClient to same client (or remove if v0.1.94 inherits HTTPClient - check its config/client code after bump; item says removing separate field or letting uniai inherit). Remove prepareTransportForChat() calls in client.go (New, Chat, CountTokens) and evaluate.go.
- Bump uniai to v0.1.94 exactly; verify catalog diff v0.1.92..v0.1.94 zero churn (factory section says so) - if catalog changes, follow AGENTS.md Model Catalogs. Update param_heal_test.go:1344 prepareTransportForChat() test helper usage - adapt test to new setup without weakening assertions (it likely ensured transport installed; replace with per-client setup or remove call if New() suffices).

## Scope
In: go.mod/go.sum, providers/uniai/{client.go,evaluate.go,transport.go}, affected tests, new regression tests.
Out: uniai repo changes, global retry policy elsewhere, llm catalogs unless bump proves needed, Console.

## Decisions
- Exact v0.1.94 (factory 20:05 refinement, verified zero catalog churn).
- WebSocket H1 clone lives in mistermorph uniaiRoundTripper because uniai v0.1.94 only clones when Transport is *http.Transport directly.
- SubscriptionHTTPClient: point at same per-client HTTPClient so subscription providers also get MaxRetries=0/interception; verify against v0.1.94 source what fields exist (HTTPClient, MaxRetries) and whether Subscription inherits. Note decision in report.

## Checking
- gofmt, go vet ./..., go test ./... (factory test). Console unchanged so nsh not needed.
- New tests: (1) zero global mutation incl bedrock Chat, (2) HTTP/2 preserved for Chat via EnableHTTP2 httptest TLS server rerouted to it, (3) Chat h2 + Speak websocket 101 in same test incl subcase DefaultTransport *http.Transport with NextProtos ["H2"] or ["h2","http/1.1"], assert Speak ProtoMajor==1.
- Existing FT364 tests pass unmodified in behavior.

## factory · 2026-12-29 20:27
Built on factory/FT387-uniai-per-client-transport-and-realtime-ws-fix (from origin/master 9c95dcb63): 521396bf5 chore(deps): bump uniai to v0.1.94 (FT387); a0036e13c fix(uniai): per-client HTTP transport in place of global hooks; Realtime speech works again (FT387).

What changed: providers/uniai/transport.go — deleted all global mutation and net.Pipe interception (init(), prepareTransportForChat(), HTTP/1.1/HTTP/2 TLS dial hooks, Bedrock awsretry.DefaultRetryables hook); new stateless uniaiRoundTripper resolves http.DefaultTransport at RoundTrip time, routes active Chat attempts through executeAttemptRoundTrip (wire-JSON param stripping, Retry-After/body capture preserved) and wraps 2xx bodies to record mid-stream Read errors, clones an HTTP/1.1-only transport for WebSocket upgrades on a *http.Transport base, otherwise delegates directly. providers/uniai/client.go — New() sets HTTPClient to the per-client transport and MaxRetries 0; SubscriptionHTTPClient omitted because uniai v0.1.94 falls back to HTTPClient for subscription routes (verified in its client.go/config.go). evaluate.go — removed prepareTransportForChat() call. go.mod/go.sum — uniai v0.1.92 to v0.1.94; verified zero pricing/model catalog churn, so llm/ catalogs untouched.

Decisions: the HTTP/1.1 clone is kept per plan, but coder probing showed stock net/http already forces HTTP/1.1 for WebSocket upgrades — the actual TTS fix is removing FT364's DialTLSContext hook; clone retained as defense for h2-forcing NextProtos configs. Behaviour differences to review: (1) uniai returns a configured HTTPClient as-is, so its 120s no-deadline fallback timeout no longer applies on direct-HTTP routes when RequestTimeout is 0 and caller sets no deadline (default is 90s); restoring it would need body wrapping on non-Chat requests, ruled out by plan. (2) MaxRetries=0 is client-wide, so SDK-backed non-Chat calls (CountTokens, Evaluate via Chat emulation) also lose SDK internal retries.

Installs: none unpinned (one mistaken go run goimports@latest -h had no effect on go.mod and was not used; GOTOOLCHAIN=go1.27.5 used as machine Go is 1.26.10).

Tests: manager verified test -z "$(gofmt -l .)" && go vet ./... && go test ./... passes (exit 0, throwaway HOME in run tmp). New transport_test.go regression tests: zero global mutation incl. Bedrock, HTTP/2 preserved for Chat, full Client.Speak Realtime WebSocket against h2 TLS httptest server (101, HTTP/1.1, audio bytes; subcases for default, ["h2","http/1.1"], ["H2"] NextProtos); coder verified these tests fail on base code with http2: invalid Upgrade request header: ["websocket"]. Existing FT364 tests (param_heal, client, reasoning_stream, codex, xaioauth, consolecmd) pass.

Not checked: live OpenAI Realtime endpoint and live Bedrock (no keys; fake servers only); macOS system-proxy interplay beyond delegation to current DefaultTransport. Written outside dir: /tmp/out.txt appeared during the run (listed in run outside); coder also wrote a memory note under ~/.claude/projects/.../memory/ (outside worktree/TMPDIR, not part of the change). UI unchanged.

## factory · review · 2026-12-29 20:33
head: a0036e13c0cd06c904120ec113f03d12bcf6ff96
verdict: pass
notes:
- [P2] providers/uniai/client.go:162: with RequestTimeout=0 and no caller deadline, direct-HTTP requests lose uniai's 120s no-deadline fallback timeout and can wait indefinitely on an unresponsive upstream; the 90s default config is unaffected. Required invariant (noted, not blocking this item): a configured HTTPClient path must still bound a no-deadline direct-HTTP request, or the loss must be an explicit accepted trade-off.
- [P3] providers/uniai/client.go:163: MaxRetries=0 is client-wide, so SDK-backed non-Chat calls (e.g. Bedrock CountTokens) also lose SDK internal retries on transient failures; consistent with the per-client MaxRetries=0 requirement.
- [P3] providers/uniai/transport.go:174: when http.DefaultTransport is nil, RoundTrip returns an error without closing a non-nil request body; RoundTripper failure paths should honour the body-close contract.
Reviewer (coder: codex, read-only, no commits, worktree clean at head) verified independently: uniai v0.1.94 exact with zero pricing/model catalog churn and Subscription falling back to HTTPClient in uniai source; all global hooks (init, DefaultTransport replacement, DialTLSContext, awsretry DefaultRetryables, net.Pipe interception) deleted with no remaining callers; HTTPClient/MaxRetries wiring across Chat, CountTokens, Evaluate, Speak, Image and Transcribe; recursion guard and 2xx body wrapping in executeAttemptRoundTrip; WebSocket HTTP/1.1 clone isolation, 101 preservation, and HTTP/2 for normal Chat. New regression tests were run against a baseline copy: the three Realtime subcases reproduce `http2: invalid Upgrade request header: ["websocket"]` and the global-mutation check fails on base, while normal HTTP/2 Chat passes as intended. Manager spot-checked the targeted providers/uniai tests (pass). Full test: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (exit 0, Go 1.27.5, throwaway HOME; coder reported 186 packages pass, 21 with no tests). Not checked: live provider success requests, live Bedrock/OpenAI Realtime, macOS system-proxy runtime behaviour, and long-wait timeout behaviour (source-checked only). No installs. Written outside dir: paths newly appearing in /tmp during the coder call were recorded in the run `outside` list (see run summary).

## factory · 2026-12-29 20:41

Merged into `master` as `19f4f9bc15fa44d4c4fef295db49f30c92197868` (`Merge FT387: Replace global DefaultTransport/AWS monkey-patches with per-client uniai HTTPClient and fix Realtime WebSocket TTS`) and pushed to `origin/master` without creating a release tag per owner instruction.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed on the merged `master` worktree (exit 0, Go 1.27.5, throwaway HOME).
GitHub: no linked issue or PR.
Branch: `factory/FT387-uniai-per-client-transport-and-realtime-ws-fix` was not deleted.
