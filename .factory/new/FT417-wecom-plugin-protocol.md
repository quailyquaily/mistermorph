# WeCom 2/4 — Implement the JavaScript channel transport against protocol fixtures

## lyric · 2027-01-01 14:57

Build independently against internal/wecom/protocol.go, session.go, outbox.go and testdata, plus assets/schema/morph-plugin-channel.d.ts. Use the existing embedded JS channel machinery and host.openWebSocket. Keep this candidate outside automatic built-in discovery until FT419. No public channel registration, credential migration or second live connection in this item.

### Scope

- Implement the WeCom Intelligent Robot socket protocol, subscription, keepalive, reconnect/backoff, authentication rejection and displaced connection handling. Stop promptly on disable or cancellation. Use configured secrets without logging them.
- Map private callbacks to a normalized representation preserving bot, organization including absence, sender, message ID, request ID, creation time, message type and quote status. Preserve the Go decoder's rejection of ambiguous and malformed input, including duplicate sensitive fields. Keep platform identity separate from the host's binding decision.
- Encode passive stream replies and proactive Markdown parts with the existing byte limits, correlate acknowledgements, and distinguish definitive failure from uncertain delivery. Leave authorization, durable retries and owner binding to the host. Expose enough information to serve a fixed private pairing reply without implementing a second pairing state machine.
- Document any host API gap with a fixture. Coordinate the handoff using the existing Go callback, frame and delivery semantics as the reference. No generic plugin API expansion for hypothetical channels.

### Acceptance

Run the module with fake sockets and sanitized fixtures covering private text, rejected callbacks, keepalive, stale connection, close, ACK, timeout and multi-byte boundaries. Compare to Go behavior. Document which checks still require a real bot. Confirm the shipping channel is unchanged. Independent of FT416 and FT418.
