---
branch: factory/FT364-llm-retry-classification-429-backoff-and-400-healing
round: 3
---
# LLM request resilience: fast-path context-length 400s, primary 429 `Retry-After` backoff, transient 400 NaN/param self-healing, and lease `WithTaskTimeout`

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

1. **Context-length HTTP 400 errors waste 5 retries (~31s) before engine compaction ever sees them!**
   In `internal/llmutil/request_retry.go:72-75`, `chatWithRetry` only skips same-profile retries for `status_401`, `status_403`, `status_404`, `status_415`, `status_422`, and `status_429`. An HTTP `400` context-length overflow (`llm.IsContextLengthError(err) == true`) is classified as `"status_400"` / `"request_error"` (`fallback_client.go:142-177`) and retried **5 times with exponential backoff** against the identical oversized payload before returning to `Engine.callMainWithContextCompaction` (`agent/context_compaction_engine.go:95-128`)! Furthermore, some OpenAI-compatible gateways reject `>= 100k`-token prompts with HTTP `413` (`Payload Too Large`) or an opaque empty-body HTTP `400 Bad Request` that `llm.IsContextLengthError` misses.
2. **Primary `429` rate limits fail immediately with 0 retries when no `fallback_profiles` are configured.**
   Because `status_429` is unconditionally skipped in `request_retry.go:73` ("Direct-to-fallback"), a single-profile deployment (including benchmarks and standard single-key configs) immediately aborts the entire agent run on the first transient `429 Too Many Requests` without honoring `Retry-After` or backing off! Conversely, hard quota/plan exhaustion (`insufficient_quota`, `usage_limit_reached`, `5-hour limit`, `credit balance is too low`) *should* fast-fail to fallback (or surface immediately) rather than sleeping through retries.
3. **Provider-side transient HTTP 400 faults and unsupported optional parameters kill turns.**
   - Serving stacks (e.g. Fireworks) occasionally emit HTTP `400 invalid_request_error` with `"Floating point NaN (not-a-number) is detected in generation"`—a transient GPU sampling fault that succeeds on retry, while genuinely malformed 400s should not spin 5 times.
   - OpenAI-compatible proxies / newer or older vendor endpoints frequently return HTTP `400`/`422` rejecting optional parameters (`reasoning_effort`, `reasoning`, `parallel_tool_calls`, `prompt_cache_retention`, `prompt_cache_key`, `store`, `verbosity`, `stream_options`).
4. **`runtimecontrol.StartLease` and `runcmd` use plain `context.WithTimeout` instead of `agent.WithTaskTimeout`.**
   `agent.WithTaskTimeout` (`agent/task_context.go:13-15`) attaches the parent stop-context so `forceConclusion` (`agent/engine_helpers.go:78-94`) can summarize partial work when a task deadline expires while still respecting user `/stop`. `chatcmd/session.go:177` uses `agent.WithTaskTimeout`, but `internal/runtimecontrol/control.go:158` (Console & channels) and `cmd/mistermorph/runcmd/run.go:303` use plain `context.WithTimeout`, starving `forceConclusion` of the parent context on deadline expiry!

### Required behaviour

#### 1. Smart HTTP 400 / 413 / 429 retry classification (`internal/llmutil/request_retry.go`, `internal/llmutil/fallback_client.go`, `llm/context_error.go`)

- **Context-length & opaque large-payload fast-path (0 same-profile retries, no blind fallback before compaction)**:
  - In `chatWithRetry`, if `llm.IsContextLengthError(err)` is `true`, return the error **immediately** (0 same-profile retries, 0 fallback hops before engine compaction gets its reactive attempt; if a fallback client wraps `Engine`'s client, ensure `llm.IsContextLengthError` reaches `callMainWithContextCompaction` first so the engine compacts and retries cleanly!).
  - Expand `llm/context_error.go` (`IsContextLengthError` or request-aware wrapper) to recognize HTTP `413` (`request entity too large` / `payload too large` / `request_too_large` / `content_too_large`) and opaque empty-body / bare `"400 Bad Request"` responses **only when** the outgoing request's estimated payload exceeds `100,000` tokens (~300 KiB JSON).
- **Non-retryable vs retryable HTTP `400` (`request_retry.go`)**:
  - Do **not** blindly retry arbitrary HTTP `400` client errors 5 times!
  - Classify HTTP `400` as **retryable** on the same profile ONLY when the error text matches known transient serving faults: `(?i)floating point nan|not-a-number|internal error|server overloaded|temporarily unavailable|upstream (?:error|timeout)`. All other unhandled `400` errors (after parameter self-healing in Requirement 2 and `ForceJSON` fallback) fail fast (or hop to fallback if eligible) without burning 5 backoff sleeps.
- **`429` Rate-Limit vs Hard Quota Exhaustion**:
  - Distinguish **hard quota / billing / plan window exhaustion** (`(?i)insufficient_quota|quota[ _-]exceeded|usage[ _-]limit[ _-]reached|billing[ _-]hard[ _-]limit|credit balance is too low|out of (?:credits|allowance)|\b(?:\d+-hour|weekly|monthly|daily) (?:usage )?limit\b|余额不足`):
    - Never retry on the same key/profile; hop immediately to `fallback_profiles` if configured, otherwise fail fast with the clear upstream message.
  - For **transient `429` rate limits** (`rate_limit_exceeded`, `too many requests`, bare `429`):
    - When `fallback_profiles` are configured and healthy, preserve fast failover (or try primary once if `Retry-After` is `<= 2s`, otherwise fail over; and if all fallbacks are exhausted or **no `fallback_profiles` are configured**, retry on the primary profile up to `llmRequestRetries` times!).
    - Honor `Retry-After-Ms` and `Retry-After` (delta-seconds or HTTP-date) headers when exposed by the provider error: sleep `max(retryAfter, jitterBackoff)` when `retryAfter <= 60s`; if `Retry-After > 60s`, skip same-profile sleep and fail over / return immediately with the reset window note.

#### 2. Provider-refused optional parameter self-healing (`providers/uniai/` or `internal/llmutil/`)

- When an LLM request fails with HTTP `400` or `422` and an error message naming an unsupported/unrecognized/extra parameter (`unsupported parameter`, `unknown field`, `unrecognized argument`, `not support parameters`, `extra_forbidden`, `extra inputs are not permitted`):
  - Match strictly against an allowlist of **safe droppable optional request capabilities/fields** (e.g. explicit cache retention / cache control params, `reasoning_effort` / `thinking` budget options, `parallel_tool_calls`, `verbosity`, `store`, `stream_options`) — never strip core fields (`model`, `messages`, `tools` definitions themselves).
  - Cache the learned unsupported capability per `(provider, baseURL, model)` in memory so subsequent steps/turns in the process never re-send the rejected parameter, and immediately retry the request (up to 3 distinct stripped parameters per call) without counting as a fatal error.

#### 3. Wire `agent.WithTaskTimeout` consistently (`internal/runtimecontrol/control.go`, `cmd/mistermorph/runcmd/run.go`)

- In `internal/runtimecontrol/control.go:158` (`StartLease`) and `cmd/mistermorph/runcmd/run.go:303`, replace `context.WithTimeout(stopCtx, timeout)` with `agent.WithTaskTimeout(stopCtx, timeout)` (composed cleanly with active-wait tracking if present) so Console, channel runtimes, and `morph run` all grant `forceConclusion` a live `stopCtx`-derived parent context when a task hits its wall-clock `timeout`, while `/stop` (`stopCancel()`) still cancels `forceConclusion` immediately.

### Scope guard

- Do not retry canceled contexts (`ctx.Err() != nil`).
- Do not strip `tools` or `ForceJSON` silently beyond the existing `shouldRetryWithoutResponseFormat` rule (`providers/uniai/client.go:181-189`).

### Acceptance

- [ ] An HTTP `400` context-length error (plus HTTP `413` and `>= 100k`-token opaque empty `400`) returns from `llmutil` in 1 call (0 wasted backoff retries) directly into `Engine.callMainWithContextCompaction`, triggering reactive compaction immediately.
- [ ] Single-profile (no-fallback) transient `429` responses retry with exponential backoff / `Retry-After` (up to `60s`), while hard quota/billing `429`s and `Retry-After > 60s` fast-fail (or hop directly to `fallback_profiles` when configured).
- [ ] Transient HTTP `400` `"Floating point NaN"` errors retry and recover, whereas genuinely malformed `400` client requests fail fast without 5 redundant retries.
- [ ] HTTP `400`/`422` unsupported-optional-parameter errors strip the offending safe optional parameter, cache the capability flag per `(provider, baseURL, model)`, and succeed on immediate retry.
- [ ] `runtimecontrol.StartLease` and `runcmd` use `agent.WithTaskTimeout`, allowing `forceConclusion` to summarize work on task timeout while aborting immediately on user `/stop`.
- [ ] Unit tests cover all retry/classification/param-strip/timeout paths; `gofmt`, `go vet ./...`, and `go test ./...` pass.

## factory · plan · 2026-12-27 03:46
Behaviour: (1) Context-length HTTP 400, HTTP 413, and opaque empty/bare 400 only when estimated payload >100k tokens (~300KiB) return in 1 call, 0 same-profile retries, 0 blind fallback before engine compaction; small/bare 400/413 without context signals are not misclassified. (2) Other HTTP 400 retry same-profile only for transient serving faults (floating point NaN/not-a-number, internal error, server overloaded, temporarily unavailable, upstream error/timeout); others fail fast after param healing. (3) 429 hard quota/billing = 0 same-profile retries, immediate fallback/fail-fast; transient 429 = fast failover when fallbacks healthy (one primary retry if Retry-After <=2s), else retry primary up to llmRequestRetries, honoring Retry-After-Ms/Retry-After (seconds or HTTP-date) as max(retryAfter, jitter) when <=60s, no same-profile sleep when >60s. (4) Param self-healing on 400/422 naming an unsupported optional parameter: strip only allowlisted safe fields, never model/messages/tools/ForceJSON, cache per (provider,baseURL,model), retry immediately, max 3 stripped per call. (5) runtimecontrol.StartLease and runcmd use agent.WithTaskTimeout so deadline triggers forceConclusion with live stop-derived parent while /stop cancels immediately. (6) Never retry when ctx.Err()!=nil; no new config keys.
Design: internal/llmutil owns retry classification/backoff/Retry-After parsing; llm/context_error.go owns context-length recognition with request-size-aware wrapper; providers/uniai owns param healing where fields are constructed, with mutex-guarded per-(provider,baseURL,model) in-memory cache. Classification is a pure function of (status, text, headers, payload size, fallback availability); param stripping is monotonic per call (max 3) and only grows the cache with allowlisted provider-named fields. Existing uncommitted-from-stopped-run commits in the reused worktree are the starting point: audit against this plan, keep what is correct, fix/replace what is not.
Scope: in internal/llmutil, llm/context_error.go, providers/uniai, internal/runtimecontrol, cmd/mistermorph/runcmd plus tests. Out: engine compaction redesign, new config keys, Console UI, stripping tools/ForceJSON beyond existing rule.
Decisions: payload threshold strictly >100,000 estimated tokens; Retry-After plumbing via structured HTTP error metadata at the provider boundary; active-wait composition only if present on base.
Checking: unit tests for context-length 400/413/opaque-large (1 call), small opaque 400, NaN 400 retry, malformed 400 fast-fail, transient vs hard-quota 429, Retry-After <=60s/>60s, param strip+cache+core-field protection, cancelled ctx, WithTaskTimeout; run gofmt/vet/go test ./... with throwaway HOME.

## factory · 2026-12-27 04:09
Built on `factory/FT364-llm-retry-classification-429-backoff-and-400-healing` at `799c7766c` (6 commits on origin/master `9c02ea241`; first 3 from a stopped run, audited and kept, plus 3 audit-fix commits `7409fa22a`, `862bba2d6`, `799c7766c`).

Context-length/413/opaque-large-payload (>100k tokens) fast-path returns in 1 call with 0 retries and 0 blind fallback hops so engine compaction sees it first. Transient-only HTTP 400 retries (NaN/not-a-number etc.); malformed 400 and small bare 413 fail fast. 429: hard quota/billing fast-fails/fails over with 0 same-profile retries; transient 429 fails over fast when fallbacks are healthy, otherwise retries primary honoring Retry-After-Ms/Retry-After up to 60s (`max(retryAfter, jitter)`), with a reset-window note when Retry-After >60s. Provider-owned param self-healing in uniai: allowlisted optional fields only (incl. prompt_cache_breakpoint mapped to cache_control), core fields protected, mutex-guarded per-(provider,baseURL,model) cache, max 3 stripped per call. runtimecontrol.StartLease and runcmd use agent.WithTaskTimeout; runcmd treats non-positive --timeout as unlimited matching the other lease paths.

Decisions: active-wait tracking does not exist on origin/master, so WithTaskTimeout composes directly with stopCtx/InteractiveParent as in chatcmd; transient-429-with-fallbacks preserves fast failover (one quick retry only if Retry-After <=2s) and resumes primary budget if all fallbacks fail; param capability cache is process-wide across uniai clients.

Installs: none.

Tests: factory test command passes — `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0, manager re-ran it in the worktree; coder also ran `go test -race` on touched packages (llm, internal/llmutil, providers/uniai, internal/runtimecontrol, cmd/mistermorph/runcmd) — pass.

Not checked: live network calls against external vendor endpoints (Fireworks NaN, live gateways) — verified via httptest/synctest only. No Console files changed, so nsh check / Console tests do not apply; no UI changed, so no manual UI check applies.

## factory · review · 2026-12-27 04:14
head: 799c7766c062b460d04956efef30090fa1b69731
verdict: fix
fix:
- [P1] providers/uniai/client.go:227: the OpenAI SDK retries 429 inside `Chat` before outer classification, so `insufficient_quota` issues 3 HTTP requests and `Retry-After: 90` waits instead of returning/failing over after the first response; hard-quota and >60s paths must make 1 HTTP request per attempt and stay within the retry budget (the unit test masking this via `X-Should-Retry: false` must not hide real SDK behaviour).
- [P1] providers/uniai/param_heal.go:160: HTTP metadata extraction misses plain Anthropic/Gemini transport errors (headers dropped by that library before returning), so e.g. Anthropic `Retry-After: 90` is retried same-profile after ~0.9s; 429 classification must obtain the retry window for these providers so >60s forbids same-profile retry.
- [P1] providers/uniai/cache.go:188: after a provider rejects `prompt_cache_retention`, serialization re-injects `prompt_cache_retention: "24h"` for GPT-5.5 while keeping `prompt_cache_key`, so openai/openai_resp resend the identical rejected body; a healed/dropped field must stay absent from the actual HTTP request, including on later cache hits.
- [P1] llm/context_error.go:189: a known non-empty body excludes the bare-status path, so a 310,000-byte request answered with plain-text `400 Bad Request` is not `IsContextLengthError` (empty body is); a body containing only the bare status description at >100,000 est. tokens must take the context fast-path (1 call, 0 fallback hops) into compaction.
notes:
- [P2] providers/uniai/client.go:237: ForceJSON drop and param healing run before context-error checks, so a 400 naming both context-length and `response_format` makes 2 HTTP requests; explicit context errors should return first.
- [P2] providers/uniai/client.go:60: when the retry budget is exhausted the raw error is returned, so a >60s 429 with `MaxRetries: 1` lacks the reset-window note; that annotation must not depend on remaining retries.
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes in the review worktree (coder, isolated TMPDIR/HOME); also 5 touched packages re-ran uncached, pass. Findings above came from local HTTP reproductions against real SDK/library behaviour, with no worktree changes.
- Installs: none. Not checked: live vendor endpoints, full -race run.

## factory · plan · 2026-12-27 12:48
Replan (fix round 2): original Behaviour/Design otherwise holds. Structural root cause: provider SDK/library internal retries and serialization run before llmutil classification/healing, so the outer budget and healed-field absence did not govern the actual HTTP request. Updated Design: (a) provider boundary makes exactly 1 HTTP request per outer attempt for 429/400/422 paths (neutralize OpenAI SDK internal retries; surface Retry-After/status/body for Anthropic/Gemini plain transport errors; no X-Should-Retry test masking). (b) Param healing is authoritative at wire serialization: once cache-healed for (provider,baseURL,model), a field (incl. GPT-5.5 prompt_cache_retention re-injected by uniai overlay) never returns to the HTTP body, on immediate retry and later cache hits. (c) Bare-status body (only bare code/reason phrase, e.g. plain-text "400 Bad Request") counts as empty for the >100,000-token context fast-path. Scope unchanged. Decisions: fix at provider boundary rather than outer guards; P2 notes fixed in same files (context-error before ForceJSON/param-heal; >60s annotation independent of remaining retries). Checking: httptest hit-count tests for insufficient_quota=1, Retry-After 90=1 + note, Anthropic/Gemini >60s no same-profile retry, prompt_cache_retention absent on retry+cache hit, 310k plain-text 400 fast-path; gofmt/vet/go test ./... with throwaway HOME.

## factory · 2026-12-27 12:48
Fix round 2 built on `factory/FT364-llm-retry-classification-429-backoff-and-400-healing` at `61ec50987`: fix commit `6ca8d0a3d` addressing all four P1 findings at root cause plus both P2 notes, then merged `origin/master` (`ded54ffa3`, merge `61ec50987`, no conflicts).

Single-attempt provider boundary: context-scoped attempt transport in providers/uniai neutralizes inner OpenAI SDK retries (X-Should-Retry false injected by the transport on >=400 responses seen by the SDK, not by tests) and captures raw status, Retry-After / Retry-After-Ms headers and body before uniai flattens Anthropic/Gemini errors, so insufficient_quota and Retry-After >60s each make 1 HTTP request per outer attempt; Bedrock aws ResponseError headers extracted too. Wire-level param stripping removes every cache-healed field from the actual outbound JSON (incl. uniai GPT-5.5 prompt_cache_retention re-injection and nested thinking/cache markers) on healing retry and cache hits, keeping prompt_cache_key and core fields. Bare-status bodies (only bare code/reason phrase, via llm.IsBareStatusBody) are treated as empty for the >100k-token context fast-path, and context-length detection now runs before ForceJSON/param-heal (1 HTTP request). >60s Retry-After annotation applied even when the retry budget is exhausted.

Decisions: kept uniai v0.1.92 (no go.mod bump) via the transport hook preserving the http.Transport concrete type for DefaultTransport Clone() assertions; subscription OAuth clients clear meta.Body (no credential retention) while keeping status/headers.

Installs: none.

Tests: factory test command passes (gofmt clean, go vet ./..., go test ./...), manager re-ran it in the merged worktree; coder also ran go test -race on llm, providers, internal/llmutil, internal/runtimecontrol, cmd/mistermorph/runcmd — pass. New tests count real httptest hits without X-Should-Retry masking.

Not checked: live external vendor endpoints (verified via httptest with real SDK/uniai transports). No Console files changed, so nsh check / Console tests do not apply; no UI changed.

## factory · review · 2026-12-27 13:44
head: 61ec509876ba2980c09513648a7bb49f808fc06a
verdict: fix
fix:
- [P1] providers/uniai/transport.go:201: HTTPS interception runs during dialing. After `CountTokens` establishes a reusable HTTPS connection, Anthropic and Gemini chat requests reuse it without interception. Both made two requests for `Retry-After: 90` and returned without the reset-window note. Retry classification and wire-level healing must apply to every request regardless of connection reuse.
- [P1] providers/uniai/param_heal.go:197: Bedrock header extraction occurs after the AWS SDK completes its internal retries. A local TLS reproduction of `ThrottlingException` with `Retry-After: 90` produced three HTTP requests despite `MaxRetries: 1`. The final error contained the correct reset window, but the retry budget had already been violated. Each outer attempt must issue exactly one provider request on this path.
- [P1] llm/context_error.go:143: OpenAI and OpenAI Responses include the standard HTTP reason phrase `413 Request Entity Too Large` in their SDK errors even when the response body is empty. A four-character prompt was classified as context overflow and skipped its available fallback. Bare 413 responses must respect the strict 100,000-token threshold.
notes:
- [P2] internal/llmutil/retry_classify.go:47: Hard-quota detection examines only `err.Error()`. Gemini flattens the response to its message, discarding an `insufficient_quota` code that remains available in `HTTPErrorMeta.Body`. The reproduction issued two requests. Classification should retain structured quota signals.
- [P2] providers/uniai/transport.go:618: Recursive cache-marker removal also deletes legitimate tool schema properties named `cache_control`. An Anthropic healing retry produced empty `properties` while retaining `required: ["cache_control"]`. Healing must preserve tool definitions and their user-defined fields.
- [P2] providers/uniai/message.go:195: Rejecting `stream_options` disables streaming entirely on the healing retry and subsequent cache hits. The captured retry omitted both `stream_options` and `stream`. Removing an unsupported optional field should preserve requested streaming.
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes in the review worktree (coder, isolated TMPDIR/HOME); also 5 touched packages re-ran uncached, pass. Findings above came from independent local HTTP/TLS reproductions against real SDK/library behaviour (reused-connection Anthropic/Gemini, Bedrock throttling, small empty 413, Gemini quota code, tool-schema cache_control, stream_options healing), with no worktree changes.
- Installs: none. Not checked: live vendor endpoints, full -race run, UI interaction.

## factory · plan · 2026-12-27 16:32
Replan (fix round 3): original Behaviour/Design otherwise holds. Structural root cause: provider-boundary fixes were applied at the wrong layer, so the outer budget/healing did not govern the actual HTTP request on reused connections or inside the Bedrock AWS SDK, and bare-413 classification ignored the size gate. This replaces the round-2 assumption that dial-time transport capture plus post-hoc header extraction is authoritative. Updated Design: (a) per-request RoundTrip interception (RegisterProtocol http/https on the cloned *http.Transport, plus Dial/DialTLS hooks gated by an active chat attempt) so capture/neutralisation applies to every request including reused HTTP/1.1 and HTTP/2 connections warmed by CountTokens, preserving the *http.Transport concrete type for openai-go DefaultTransport Clone() assertions; (b) Bedrock exactly 1 attempt per outer call via a single-attempt AWS retryable scoped to active Bedrock chat attempts (smithy ResponseError context), so header extraction governs the single response; (c) bare-status bodies (including SDK-embedded "413 Request Entity Too Large" with empty body) fast-path only through the strict >100,000-token size gate for 400 and 413; explicit context payloads in HTTPErrorMeta.Body still count. Scope unchanged. Decisions: fix at the provider/per-request layer rather than outer guards; review P2s fixed in the same files/root cause (structured quota signal from HTTPErrorMeta.Body, cache-marker stripping scoped away from tool schemas/tool inputs, stream_options healing preserves stream:true); kept uniai v0.1.92. Checking: hit-count tests for reused-TLS Anthropic/Gemini Retry-After 90 = 1 request + note, Bedrock ThrottlingException Retry-After 90 = 1 request, small bare 413 falls back vs >100k bare 400/413 fast-path in 1 call, Gemini insufficient_quota only in Body = hard quota, tool-schema cache_control preserved, stream preserved on healing retry/cache hit; gofmt/vet/go test ./... with throwaway HOME, plus -race on touched packages.

## factory · 2026-12-27 16:32
Fix round 3 built on `factory/FT364-llm-retry-classification-429-backoff-and-400-healing` at `f3f41145b`: merged local `origin/master` (`a312e524f`, merge `131b51819`, no conflicts), then `68791a1fe` (bare-413 100k gate), `b7384a88d` (per-request reused-HTTPS interception, single-attempt Bedrock, schema/stream preservation) and `f3f41145b` (HTTPErrorMeta.Body quota signals + boundary tests), addressing all three P1 findings at root cause plus all three P2 notes.

Per-request interception: RegisterProtocol http/https hooks on the cloned *http.Transport (registered ahead of nextProtoOnce) route every request through the attempt RoundTripper before connection-pool lookup, including reused HTTP/1.1/HTTP2 connections warmed by CountTokens, capturing status/Retry-After/body and injecting X-Should-Retry: false for the SDK; Dial/DialTLS hooks stay gated by an active chat attempt and the concrete transport type is preserved. Bedrock: a single-attempt retryable at the front of awsretry.DefaultRetryables returns FalseTernary only for smithy ResponseErrors carrying an active Bedrock chat attempt (UnknownTernary otherwise, so non-chat AWS clients keep retries), making ThrottlingException with Retry-After 90 exactly 1 HTTP request. Bare 413: SDK reason phrases with empty bodies are opaque-bare and require >100,000 estimated tokens; a four-character prompt no longer skips fallback, while >100k bare 400 plain-text and bare 413 still fast-path in 1 call. Quota classification now inspects HTTPErrorMeta.Body (Gemini insufficient_quota flattened to its message) for hard-quota/transient-400/Retry-After/param-heal signals. Cache-marker stripping/detection is scoped to system/messages/input request envelopes and top-level tool envelopes, never descending into input_schema/parameters/functionDeclarations or tool-call inputs, preserving a schema property named cache_control and its required entry. Dropping stream_options no longer disables WithOnStream, so stream:true survives the healing retry and cache hits (non-streaming unchanged).

Decisions: kept uniai v0.1.92 (no go.mod bump) via context-scoped AWS retry suppression; upstream legs reuse the hooked *http.Transport itself so warm TLS/HTTP2 pools stay effective; expanded stream-options providers to all OpenAI-compatible oaicompat.ChatStream providers.

Installs: none (already-cached Go toolchain only).

Tests: factory test command passes — `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0, manager re-ran it in the worktree; coder also ran go test -race on llm, providers/uniai, internal/llmutil, internal/runtimecontrol, cmd/mistermorph/runcmd — pass. New tests count real local HTTP/TLS/HTTP2 hits with no X-Should-Retry masking in test servers (reused-connection Anthropic/Gemini, Bedrock throttling, small vs large bare 413/400, Gemini Body-only quota, tool-schema cache_control, stream_options healing).

Not checked: live remote origin/master commits not already fetched locally at coder start (branch then merged locally-fetched origin/master a312e524f) and live third-party cloud endpoints — verified via local HTTP/TLS/HTTP2 servers. No Console files changed, so nsh check / Console tests do not apply; no UI changed. Written outside dir during this run (observed around the coder call, may include other programs): /tmp/mt362.txt, /tmp/urltest.

## factory · review · 2026-12-27 17:22
head: f3f41145ba75ed4642492553722a748ca72cfdbf
verdict: pass
notes:
- [P2] providers/uniai/transport.go:293: cloning http.DefaultTransport captures the original dialer/TLS config, so later custom DialContext/custom CA on the clone did not take effect in the probe (0 dial calls, CA unverified); a non-chat client must retain the ability to configure network/TLS after cloning.
- [P2] providers/uniai/transport.go:569: forwarding uses state.upstreamCtx and drops the http.Client deadline (probe: Client.Timeout 30ms, 180ms server delay, returned success at 181ms); forwarding must preserve the shorter request timeout/cancellation.
- [P2] providers/uniai/transport.go:593: error-body read is unbounded io.ReadAll and a truncated read discards the already-received status/headers (probe: 429 Retry-After: 90 with truncated body made 2 requests across OpenAI/Anthropic/Gemini and returned only unexpected EOF); error-body reads must be bounded and preserve the determined retry window.
- [P3] providers/uniai/transport.go:245: Bedrock retry suppression is broader than the plan — a Secrets Manager request carrying chat context was not retried, and with an active Bedrock chat an independent Invoke connection-reset was also judged non-retryable; suppression should apply only to the corresponding Bedrock chat request.
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes in the review worktree (coder, isolated TMPDIR/HOME; 179 packages pass, 0 fail); 5 touched packages re-ran uncached (1003 tests/subtests pass). Manager re-ran the factory test command in the review worktree — pass. Round-2 P1s verified fixed at root cause by local reproductions: reused TLS HTTP/1.1+HTTP/2 Anthropic/Gemini CountTokens+Chat = 1 chat request each with 90s reset note; Bedrock ThrottlingException Retry-After: 90 = 1 request at MaxRetries 1 and 2; small bare 413 falls back (1+1), exactly 100,000-token bare 400/413 falls back, 100,001-token bare 400/413 fast-paths in 1 call with 0 fallback; Gemini Body-only insufficient_quota = 1 request; GPT-5.5 retention/tool-schema/stream healing preserved as specified. No installs. Not checked: live vendor endpoints, full -race run, UI interaction.

## factory · 2026-12-27 18:01
Merged into `master` at `6638bbc9f710cf1771f0e86735bc2252a3051c44`.
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT364-llm-retry-classification-429-backoff-and-400-healing` not deleted (ship has no `clean` action).
