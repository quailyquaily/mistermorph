---
branch: factory/FT321-console-session-sliding-expiration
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
