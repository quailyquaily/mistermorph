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
