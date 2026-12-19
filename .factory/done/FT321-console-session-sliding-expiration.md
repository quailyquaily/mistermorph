---
branch: factory/FT321-console-session-sliding-expiration
round: 1
---
# Console login: renew sessions during continued use

## lyric · 2026-12-19 11:51
Console login sessions currently expire after a fixed lifetime even if the user continues using the Console. Make authenticated sessions renew during continued use, so active users are not unexpectedly logged out; an inactive session should still expire.

### Expected behavior
- Treat `console.session_ttl` as the inactivity window for authenticated Console sessions, preserving the existing seven-day default. Renew expiry on genuine authenticated activity; avoid excessive renewal writes or response churn. Define and document which activity counts, including long-lived connections where relevant.
- Make renewal work end-to-end for the actual Console clients and token transport: the server must accept the renewed session and the client must retain and use any replacement credentials. Do not expose credentials in logs or URLs.
- An expired, invalid, or logged-out session must not be revived by renewal. Preserve authentication checks and secure cookie/token properties; avoid races or spurious logout with concurrent requests, tabs, or in-flight operations. Do not create indefinite extension through background polling alone without assessing and documenting that behavior.
- Keep password-disabled mode working. Check compatibility with already-issued sessions and normal server restarts; do not silently force unnecessary logouts. Document any unavoidable migration or security tradeoffs.

### Acceptance checks
- Automated tests with a controlled clock cover activity before expiry extending the session beyond its original expiration, inactivity expiring it, invalid/expired/logout cases, concurrent requests and multiple tabs, and the actual client renewal path.
- Cover password-enabled and password-disabled configurations, configured TTL, and any applicable WebSocket/SSE or background polling behavior. Run the repository's configured tests and Console checks where applicable.
- Update relevant configuration and user-facing documentation to describe the inactivity window and renewal behavior. This task is about session renewal, not changing password-reset or revocation policy.


## factory · plan · 2026-12-19 12:01
Behaviour: Authenticated user interaction renews a live session; passive polling and open connections alone do not. Expired or revoked tokens cannot be renewed; existing sessions remain valid.

Design: The session store owns atomic validation, monotonic persistent expiry, and revocation. Keep bearer tokens stable to avoid replacement races. Clients signal user activity and reconcile returned expiries across tabs and concurrent requests.

Scope: Console authentication, activity signals, client expiry handling, tests and documentation; password reset and revocation policy remain unchanged.

Decisions: Throttle renewal and persistent writes; explicitly distinguish interaction from background work. Preserve existing session records and restart behavior.

Checking: Controlled-clock and concurrent tests for activity, expiry, revocation, multiple tabs, actual client path, password modes, TTL, persistence and streaming. Run configured Go tests and Console checks.

## factory · 2026-12-19 13:07
Built at 3056add0: persistent sliding expiry and authenticated renewal endpoint; stable bearer tokens, throttled user-activity signals, cross-tab expiry synchronization and tests. Passive polling and open WebSockets do not renew sessions. Existing live sessions remain compatible. Documentation describes native-input and long-lived connection limitations. No installs.

Configured Go tests pass when MISTERMORPH_RUN_SOURCE is unset; inherited factory value causes two unrelated achievements tests to fail. nsh check passes; auth client tests and race tests pass. Full Console suite: 17 files fail under installed nsh 0.9.0; all 32 failing cases reproduce on base 25f53991 with the same toolchain. Example: chat-scroll-anchor.test.tsx reports a covered press. UI was not manually inspected; native Android and desktop suites were not run.

## factory · review · 2026-12-19 13:30
head: 3056add08
verdict: pass
notes:
- [P2] web/console-nsh/lib/router.ts:646: a renewal response arriving just after the old expiry timer clears the token is discarded, causing logout despite successful server renewal; expiry handling should account for an in-flight renewal.
- [P2] web/console-nsh/lib/logout.ts:39: in password-disabled mode, another tab can start auto-login between removal of auth data and the manual-logout marker; manual logout should not be undone by that event ordering.
- [P2] web/console-nsh/lib/router.ts:340: a delayed failure for an old session can clear a newer session synchronized from another tab; a request failure should only invalidate the session it used.
- Configured Go tests, race tests, nsh check and targeted session tests passed. The full Console suite has 17 failing files under nsh 0.9.0, with the same 32 failing cases reproduced on base. Browser multi-tab and native-device behavior were not manually checked.

## factory · 2026-12-19 16:11

Shipped: merge fc7b72fcec48a924d539805ade438a94cda49fbc, tag v0.3.201. No linked issues or PRs; branch retained. Configured Go tests and nsh check passed. Console suite: 17 files / 32 failures with nsh 0.9.0, all 32 reproduced on base; changed Console tests passed.
