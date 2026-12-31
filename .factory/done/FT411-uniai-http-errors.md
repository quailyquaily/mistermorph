---
branch: factory/FT411-uniai-http-errors
round: 3
---
# Upgrade uniai and migrate parameter recovery and xAI OAuth to chat.HTTPError

## factory · 2026-12-31 08:54

The owner requested this downstream migration before quailyquaily/uniai FT15 and FT16 replace the OpenAI transport. This item is independent of FT406, which tracks YAML and WebSocket dependencies.

### Scope

- Upgrade github.com/quailyquaily/uniai from v0.1.94 to v0.1.95, keeping any newer compatible version already on master. Use a published module without a local replace. Apply the AGENTS.md model catalog checks for the bump. Keep unrelated dependencies and configuration unchanged.
- In providers/uniai/param_heal.go use errors.As with *chat.HTTPError from github.com/quailyquaily/uniai/chat for status and structured recovery metadata. Use Code, Param, Message and bounded Body as appropriate. Preserve empty-body handling, retry limits, cancellation, and other providers' error paths. Do not depend on an SDK cause or read a live SDK response body.
- In providers/xaioauth/client.go migrate both 401 checks and error sanitization. Refresh at most once, return ErrUnauthorized on a second 401, preserve the 403 entitlement and 404 model mapping, rate-limit advice and cost suppression. Keep tokens, raw bodies and sensitive messages out of user-visible errors and logs.
- Handle RetryAfter in both paths. uniai can return seconds, an HTTP date or a duration such as 250ms. Preserve units and check malformed or absent values. Check for any other OpenAI SDK error assertions in the affected paths. Remove obsolete SDK imports and fixtures where unused. Keep AWS dependencies needed by other functionality.

### Acceptance

Use focused offline tests for both consumers with a wrapped chat.HTTPError whose Err is nil. Cover a recoverable 400, a nonrecoverable or empty response, 401 refresh success and repeated 401, and 429 with seconds and milliseconds. Verify existing 403 and 404 behavior and redaction. Include a representative mocked uniai HTTP response to check the actual mapping. Tests must still pass without an underlying *openai.Error.

Run the repository formatting, vet and Go test checks. Report any compatibility gaps, including Bedrock error metadata after the SDK removal. In the ship report identify the merged revision and whether the downstream prerequisite for uniai FT15 and FT16 is satisfied. Those tasks remain on the separate uniai board.

## factory · plan · 2026-12-31 09:16

Behaviour:
1. Bump github.com/quailyquaily/uniai from v0.1.94 to v0.1.95 (or a newer compatible version already on master, if any), via a published module with no local replace. Apply AGENTS.md model-catalog checks for the bump.
2. providers/uniai/param_heal.go: replace *openai.Error assertions with *chat.HTTPError from github.com/quailyquaily/uniai/chat via errors.As, using Code, Param, Message and bounded Body. Wrapped HTTPError with nil Err must work. Preserve empty-body handling, retry limits, cancellation, and AWS/Bedrock and evaluate error paths. Do not read a live SDK response body (the old code read/restored apiErr.Response.Body; HTTPError carries Body instead).
3. providers/xaioauth/client.go: migrate both 401 checks and sanitisation to *chat.HTTPError. Refresh at most once, return ErrUnauthorized on a second 401, preserve 403 entitlement, 404 model mapping, rate-limit advice and cost suppression. Keep tokens, raw bodies and sensitive messages out of user-visible errors/logs.
4. RetryAfter in both paths: seconds, HTTP-date, and duration strings such as 250ms; preserve units, tolerate malformed/absent values. Check for any other OpenAI SDK error assertions in affected paths; remove obsolete SDK imports/fixtures where unused; keep AWS deps needed elsewhere.

Design:
- Single owner of HTTP-error shape is uniai's chat.HTTPError (StatusCode, Code, Param, Message, Body, RetryAfter, Err). Downstream code only reads it via errors.As; never unwraps to an SDK error and never touches a live response body.
- param_heal keeps its existing precedence: llm.ExtractHTTPErrorMeta first, then chat.HTTPError, then AWS smithy, then evaluate.APIError, then text heuristics. Invariant: extraction is pure/side-effect free and bounded (Body already bounded by uniai; do not re-read streams).
- xaioauth: 401 detection uses errors.As(*chat.HTTPError) with StatusCode==401 (works for wrapped and nil-Err). sanitize maps by StatusCode exactly as before; RetryAfter formatting keeps Retry-After-Ms precedence but must now source values from HTTPError.RetryAfter (and Ms if exposed) instead of Response.Header, preserving seconds/date/duration parsing of the raw string.
- Invariants across errors/retries: refresh-on-401 happens at most once and only on 401; second 401 yields ErrUnauthorized with cost suppressed; non-HTTPError errors pass through existing sanitisation unchanged.

Scope:
- In: go.mod/go.sum uniai bump, providers/uniai/param_heal.go (+tests), providers/xaioauth/client.go (+tests), removal of now-unused openai-go imports/fixtures in those paths only, AGENTS.md model-catalog updates if the bump prices new models.
- Out: FT406 YAML/WebSocket dependency work, uniai FT15/FT16 transport replacement, other providers, config changes, any change under never paths.

Decisions:
- Default to v0.1.95 exactly unless master already pins newer; do not chase latest beyond that without need.
- If chat.HTTPError lacks a field the old *openai.Error path used (e.g. separate Retry-After-Ms), derive it from HTTPError fields (RetryAfter string parsing must handle ms duration strings) rather than adding a parallel SDK assertion; note any gap in the report.
- Keep text-heuristic fallbacks in param_heal: they are the safety net for non-HTTPError-shaped errors.

Checking:
- Focused offline tests in both packages: wrapped chat.HTTPError with Err==nil; recoverable 400 (param heal strips the named optional param); nonrecoverable/empty-body response; 401 refresh success and repeated 401; 429 with seconds and with milliseconds (250ms); existing 403/404 behaviour and redaction (no token/body leak). One representative mocked uniai HTTP response exercising actual mapping.
- Run repo test command: test -z "$(gofmt -l .)" && go vet ./... && go test ./... . Report compatibility gaps incl. Bedrock metadata after SDK removal, and whether the downstream prerequisite for uniai FT15/FT16 is satisfied.

## factory · 2026-12-31 09:31

Built on `factory/FT411-uniai-http-errors` (7c2904bae, 69d48a0b2) and pushed.

- uniai bumped v0.1.94 -> v0.1.95 (published module, no local replace; demo/embed-go and demo/embed-console tidied). Pricing unchanged since v0.1.94, so no AGENTS.md model catalog edits were needed.
- providers/uniai/param_heal.go reads *chat.HTTPError (Code, Param, Message, bounded Body, RetryAfter) via errors.As; live response-body read and openai-go import removed. Named Param is first candidate; refusal Code (e.g. unsupported_parameter) heals even without a rejection phrase. Precedence unchanged: llm metadata, chat.HTTPError, AWS smithy, evaluate.APIError, text heuristics.
- providers/xaioauth/client.go: both 401 checks and sanitisation by chat.HTTPError status; refresh at most once, ErrUnauthorized on second 401; 403/404/429 and cost suppression preserved. Added fallback to the status the inner client recorded when a redacted error carries no HTTPError (token-bearing 401 previously skipped refresh and leaked upstream text).
- RetryAfter: single-string field split back into seconds/ms metadata in param_heal (250ms -> ms, seconds/dates/unparseable kept); xaioauth prefers recorded Retry-After-Ms then Retry-After headers, falls back to HTTPError string, shows only parsed wait.
- Tests: new providers/uniai/http_error_test.go; xaioauth tests rebuilt without *openai.Error fixtures. Covers wrapped HTTPError with nil Err, recoverable 400, nonrecoverable/empty, 401 refresh success and repeated 401, 429 seconds and milliseconds, 403/404 redaction, mocked uniai HTTP responses through real mapping.

Installs: none beyond pinned uniai v0.1.95 module download.

Tests: gofmt and go vet clean. Full `go test ./...` fails only on TestAchievementsHook in internal/plugins (date-dependent: on 31 December the extra badges make 4 of 64, test expects 2). Verified identical failure on origin/master (9543ba0ab) - pre-existing base failure, not caused by this branch. Failing line: plugins_test.go:1120: show = "Achievements: 4 of 64 ... Year's end ... Hat trick ..."

Not checked: no live provider calls (mocked servers only); demos built, not run.

Compatibility gaps:
- Bedrock: uniai v0.1.95 serves Bedrock without AWS SDK; failures arrive as unexported text errors, neither chat.HTTPError nor awshttp.ResponseError, so the AWS branch no longer fires for Bedrock chat. Status/RetryAfter/Body still reach callers via the client's recorded response (pinned by TestBedrockHTTPFailureKeepsResponseMetadata); AWS error code only as text. 2xx event-stream exceptions not exercised.
- uniai gives Retry-After precedence over Retry-After-Ms in its single field, reverse of old order; recorded headers hide this in real requests.
- Empty and unavailable bodies both arrive as nil; with no code/message treated as known-empty, as before.
- Error text changes: `openai: HTTP 400 code: message` replaces SDK `POST "url": 400 Bad Request {json}`.
- One openai-go import remains in providers/uniai/client_test.go (stream chunk type, not an error fixture).

FT15/FT16 prerequisite: satisfied downstream - neither path asserts *openai.Error, unwraps to an SDK cause, or reads a live response; tests use nil Err. Follow-ups when uniai drops SDK: local struct for that test chunk type; hand-rolled transports must keep filling Body/Code/Param/RetryAfter.

Written outside worktree/TMPDIR (other than installs/caches): coder memory note ft411-uniai-http-errors.md and its MEMORY.md line under ~/.claude/projects/.../factory build clone memory/.

## factory · review · 2026-12-31 09:36
head: 69d48a0b2ed38e8d6ea678ef745e1e5bf4bbefef
verdict: fix
fix:
- [P1] providers/xaioauth/client.go:128: chatWithToken passes req.DebugFn through unchanged, so simulated 403/404/429 upstream messages reach debug labels openai.responses.response, openai.responses.response.raw_text and openai_resp.chat.error and can be written to files by the request inspector. Redaction must cover debug output, not only the error finally returned.
- [P1] providers/xaioauth/client.go:157: a stream error event mapped to *chat.HTTPError with StatusCode == 0 is returned verbatim by sanitizeInferenceResultError, and a simulated SSE error put the upstream sensitive message directly in the Chat error. A structured HTTPError with no status must also be sanitised, while preserving cancellation/timeout semantics of plain errors.
notes:
- [P3] internal/plugins/plugins_test.go:1120: on 31 December two extra badges unlock (4 of 64, expected 2); reproduced on origin/master, unrelated to this branch.
- Tests: gofmt and go vet clean; go test ./providers/uniai ./providers/xaioauth ./llm ./internal/modelslibrary pass; full go test ./... fails only TestAchievementsHook above. Root and both demo modules are tidy-clean against v0.1.95. Installs: none. Not checked: no live provider calls or real OAuth credentials.

## factory · 2026-12-31 09:58

Fix round 2 built on `factory/FT411-uniai-http-errors` (74530d623) and pushed. No new plan: the round 1 plan still holds; both P1 findings shared one root cause (xaioauth sanitised only the finally returned error) and are isolated to providers/xaioauth, so the fix reworks that boundary rather than the plan.

- Design rework: `chatWithToken` is now the single exit point. It sanitises the error and gates debug output itself; `Chat` only checks `errors.Is(err, ErrUnauthorized)` for the one refresh. `isUnauthorized`/`inferenceHTTPStatus` replaced by `upstreamFailure`.
- P1 debug leak: new `debugGate` in providers/xaioauth/debug.go. uniai reuses the label `openai.responses.response` for a good answer and for error text, so label filtering cannot work; the gate passes `*.request` and `tool_emulation.*` immediately, holds every other payload until the call ends, forwards held payloads verbatim on success, and on failure (or when another attempt starts) replaces them with a placeholder under the same label carrying the sanitised error. Debug richness on failures (partial stream text, attempt, force_json) is given up; noted in the code comment.
- P1 status-less stream errors: a `*chat.HTTPError` with any status, including 0, is replaced by a generic upstream-failure error with none of the upstream Message/Body/Code/Param. A wire status still takes precedence. Context and plain transport errors pass through as the same error value.
- Two further leak paths closed: `openai responses failed: <msg>` (plain fmt.Errorf in uniai) and a stream error event echoing the token whose HTTPError was replaced by the inner client; both matched by text prefix, pinned by mocked-server tests that will fail if uniai wording changes. `openai responses incomplete: <reason>` still passes through (reason treated as enumerated).
- OnStream unchanged beyond Cost stripping: llm.StreamEvent has no field that can carry an error string.

Tests: new/updated offline mocked-server tests in providers/xaioauth (403, 404, 429 seconds/250ms/both headers/unreadable, plain and streamed; 401 refresh-once and second-401; stream error event incl. token-echoing, response.failed streamed and plain; marker string absent from error, stream events and every debug payload; success-path debug preserved; gate unit tests; mutation-checked). `TestSanitizeInferenceErrorPassesOnErrorsWithoutStatus` split into passes-on-local-errors and replaces-upstream-errors-without-status.

Installs: none.

Tests: gofmt and go vet clean; focused `go test ./providers/xaioauth ./providers/uniai ./llm ./internal/modelslibrary` pass (verified again by the manager). Full `go test ./...` fails only on TestAchievementsHook in internal/plugins (date-dependent on 31 December: 4 of 64 vs expected 2), reproduced on origin/master in round 1 - pre-existing base failure, not caused by this branch. Failing line: plugins_test.go:1120.

Not checked: no live xAI endpoint (mocked servers only); tool-emulation path through the gate has unit coverage but no end-to-end test. The `refresh failed: %v` text from the token endpoint (internal/xaiauth) is outside this fix's scope.

Written outside worktree/TMPDIR (other than installs/caches): coder memory note ft411-uniai-http-errors.md under ~/.claude/projects/.../factory build clone memory/ (same note as round 1).

## factory · review · 2026-12-31 10:05
head: 74530d62322a653d6c5f9202e9cc8d280988c330
verdict: fix
fix:
- [P1] providers/xaioauth/client.go:194: upstream stream errors that are neither *chat.HTTPError nor the two listed `unstructuredUpstreamErrors` prefixes pass through verbatim, and the debug placeholder then re-emits that error text. Verified offline with mocked SSE: a top-level `{"error":{"message":"<marker>"}}` event returns `received error while streaming: {"message":"<marker>"}` from Chat and in debug output (streaming and non-streaming requests); a `response.incomplete` event with an arbitrary `incomplete_details.reason` returns `openai responses incomplete: <marker>` the same way. The invariant from round 1 — no upstream-written text leaves xaioauth in the returned error or debug output — must hold for every upstream failure shape the Responses stream can produce, not only the enumerated prefixes; `response.incomplete`'s reason is service-controlled text (the `max_output_tokens`/`content_filter` values callers match on elsewhere are the known cases, not a guarantee), and the placeholder in providers/xaioauth/debug.go:109 must never carry unsanitised error text. Local cancellation/timeout errors must still pass through unchanged.
notes:
- [P3] internal/plugins/plugins_test.go:1120: on 31 December two extra badges unlock (4 of 64, expected 2); reproduced on origin/master, unrelated to this branch.
- [P3] internal/plugins/board_test.go:564: timestamp containing `01:00` flaked under full-suite load; passes alone.
- [P3] internal/domainjournal/compact_test.go:1435: write-transaction timing gate (10.59s over 10s) flaked under full-suite load; passes alone.
- Tests: gofmt and go vet clean; `go test ./providers/xaioauth ./providers/uniai ./llm ./internal/modelslibrary` pass; full `go test ./...` fails only on the three notes above (1 base failure, 2 flakes passing on rerun). Manager re-verified the P1 offline with a mocked SSE server (marker present in Chat error and every debug payload for both shapes above). Installs: none. Not checked: no live provider calls or real OAuth credentials.

## factory · plan · 2026-12-31 10:25

Replan for this fix round. Root cause: round 2 classified upstream errors by enumerating known uniai error-text prefixes (`unstructuredUpstreamErrors`) and passed everything else through verbatim, so stream shapes the list does not name — a top-level `{"error":{...}}` event surfacing as `received error while streaming: {...}`, and a `response.incomplete` whose `incomplete_details.reason` is arbitrary service text — leaked upstream-written text into the returned error and, through the debug placeholder, into debug output. Enumeration cannot hold the round-1 invariant.

Updated Design:
- Classification by origin, not by text. `chatWithToken` is the single exit point for inner-client failures. Every error the inner client returns is replaced by an error written in this package, keeping the known status mapping (401 refresh-once -> ErrUnauthorized, 403 -> ErrEntitlement, 429 -> rate-limit with only the parsed wait, 404 -> model-unavailable with the local model name, other status -> `failed with HTTP <status>`), and a generic package-written upstream-failure error when no usable status is known. No upstream Message/Body/Code/Param/raw text survives.
- The only pass-through is a local stop: `context.Canceled` / `context.DeadlineExceeded` (found through the inner client's wrapping), returned as the same error value; when the call's context has ended and the error does not say so, the context's own error is returned.
- The `unstructuredUpstreamErrors` prefix list is removed, not extended. `response.incomplete` is sanitised by the same rule; its reason is not matched or echoed.
- The debug placeholder is safe by construction: it takes error text only through `debugErrorText`, which yields text for errors this package wrote (and the plain names of local stops) and nothing otherwise, so it cannot carry unsanitised text even if handed one.

Scope: providers/xaioauth (client, debug gate, tests) only in this round; the uniai bump and param_heal from round 1 are untouched.
Decisions: default-deny by origin over a longer prefix list (a new uniai error shape fails closed); losing the incomplete-reason distinction in xaioauth's returned error is accepted, as round 2 already gave up failure-path debug richness for the same invariant.
Checking: offline mocked-SSE tests with a marker string asserting the marker is in neither the Chat error nor any debug payload — top-level error object and incomplete-with-arbitrary-reason, streaming and non-streaming, plus the earlier shapes (403/404/429 seconds and 250ms, status-less HTTPError, response.failed, token-echoing stream error), 401 refresh-once and second-401, local-stop pass-through, and success-path debug preserved; gofmt/vet and the focused package tests; full suite expected to fail only on the pre-existing date-dependent TestAchievementsHook.

## factory · 2026-12-31 10:25

Fix round 3 built on `factory/FT411-uniai-http-errors` (ae4545cd1) and pushed. The replan above was followed; no new behaviour beyond it.

- Origin-based sanitisation: `sanitizeInferenceResultError` now replaces every inner-client error with a package-written `inferenceError` (status mapping unchanged when a status is known; generic upstream-failure error otherwise). `unstructuredUpstreamErrors` and `upstreamFailure` are gone. The two shapes the review proved leaking — top-level `{"error":{"message":...}}` events (`received error while streaming: {...}`) and `response.incomplete` with an arbitrary reason — now return the generic upstream-failure error in both streaming and non-streaming requests.
- Local stops pass through: `context.Canceled`/`context.DeadlineExceeded` found anywhere in the chain are returned unchanged; if the call's context has ended while the inner error does not say so, the context's own error is returned instead of an upstream-shaped one.
- Debug placeholder: `withheldDebugPayload` no longer embeds `err.Error()`; it uses `debugErrorText`, which is empty for any error this package did not write, so the placeholder cannot leak even if handed an unsanitised error. `gate.finish` is still called only after sanitisation in `chatWithToken`.
- Wording changes that follow from the origin rule (errors that previously passed through verbatim): undecodable answers, transport errors and other unlisted inner-client errors now read as the generic upstream-failure error when no status is known; `response.incomplete` no longer surfaces its reason. Errors created in this package before the inner call, and token-endpoint errors (internal/xaiauth), are unchanged.

Tests: new/updated offline tests in providers/xaioauth — marker-absent assertions on the returned error and every debug payload for the top-level error object (incl. token-echoing), incomplete with service-written and known reasons, undecodable event, unlisted error kind, transport error, metadata without status, streamed and non-streamed; local-stop pass-through unit and end-to-end (cancelled/deadline, streaming and not); debug-gate placeholder tests (never quotes an unwritten error, names package-written errors and local stops). Manager re-verified with `go test -count=1 ./providers/xaioauth ./providers/uniai` (pass) and the named new tests verbosely.

Installs: none.

Tests: gofmt clean; `go vet ./...` clean; focused `go test ./providers/xaioauth ./providers/uniai ./llm ./internal/modelslibrary` pass. Full `go test ./...` fails only on TestAchievementsHook in internal/plugins (date-dependent on 31 December: 4 of 64 vs expected 2), reproduced on origin/master in rounds 1-2 - pre-existing base failure, not caused by this branch. Failing line: plugins_test.go:1120: show = "Achievements: 4 of 64 ...".

Not checked: no live xAI endpoint (mocked servers only); no live provider calls.

Written outside worktree/TMPDIR (other than installs/caches): none found this round (the /tmp before/after diff around the coder call is empty). The coder's memory note from rounds 1-2 under ~/.claude/projects/.../factory build clone memory/ was not rewritten this round.

## factory · review · 2026-12-31 10:31
head: ae4545cd199d0cc5937a4ad167c2855a70705ae0
verdict: pass
notes:
- [P3] internal/plugins/plugins_test.go:1120: on 31 December two extra badges unlock (4 of 64, expected 2); reproduced on origin/master, unrelated to this branch.
- Round 2 P1 verified closed: origin-based sanitisation in providers/xaioauth replaces every inner-client error with a package-written error (status mapping preserved; generic upstream-failure otherwise); top-level {"error":...} events and response.incomplete with arbitrary reason leak no marker into the returned error or any debug payload (streaming and non-streaming). Debug placeholder takes text only via debugErrorText and never carries unsanitised text. context.Canceled/DeadlineExceeded pass through unchanged, including wrapped and context-ended cases.
- Tests: gofmt and go vet clean; go test -count=1 ./providers/xaioauth ./providers/uniai ./llm ./internal/modelslibrary pass (manager re-verified xaioauth+uniai); full go test ./... fails only on TestAchievementsHook above. Root and both demo modules tidy-clean against uniai v0.1.95. Installs: none. Not checked: no live provider calls or real OAuth credentials; 2xx Bedrock event-stream exceptions not exercised (carried from round 1).

## factory · 2026-12-31 12:59
Shipped to `master` as merge commit `0a462e7cb` (branch head `ae4545cd1`), tagged `v0.3.228` and pushed. No linked issue or PR to close. Branch not deleted (no `clean` in ship actions). Downstream prerequisite for uniai FT15/FT16 is satisfied at this revision: neither providers/uniai nor providers/xaioauth asserts `*`openai.Error`, unwraps to an SDK cause, or reads a live response body; tests use `chat.HTTPError` with nil Err. Tests on the merged base: `go test -count=1 ./providers/uniai/ ./providers/xaioauth/ ./llm/ ./internal/modelslibrary/` pass; `gofmt`/`go vet` clean; full `go test ./...` fails only on the pre-existing date-dependent `TestAchievementsHook` (reproduced identically on unmodified `origin/master` `9543ba0ab`) and a `TestLarkPluginEndToEnd` flake that passed on rerun on both merged base and `origin/master`. Not checked: no live provider calls or real OAuth credentials.
