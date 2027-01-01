---
branch: factory/FT417-wecom-plugin-protocol
round: 1
---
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

## factory · plan · 2027-01-01 16:37
Behaviour: a JS channel transport candidate that connects with host.openWebSocket to the WeCom Intelligent Robot endpoint, subscribes, answers keepalive, reconnects with backoff, stops promptly on disable/cancellation, rejects malformed/ambiguous frames exactly like the Go decoder (duplicate keys case-insensitively, non-canonical case for known sensitive fields, >256KiB, invalid UTF-8, bad identifiers, null vs omitted chatid/corpid/create_time, non-text with text, empty text), maps valid private callbacks to a normalized record preserving bot, organization-or-absence, sender, message ID, request ID, create_time, msgtype and quote presence, encodes passive stream replies (aibot_respond_msg, <=20480 bytes, stream finish) and proactive Markdown parts (aibot_send_msg, byte limit, rune-boundary splits, part N/M labelling mirroring planParts), correlates ACKs by req_id, and distinguishes definitive failure (non-zero errcode, write failure before send) from uncertain delivery (written but no ACK before timeout / connection lost mid-attempt) without retrying uncertain sends itself. It delivers normalized events only; it never decides owner/binding and never registers publicly.

Design: pure module, no host dependency except the injected socket factory and clock/rng seams for tests. Three layers: (1) frame codec — strict JSON validation mirroring checkValue/decodeFrame/privateCallback/finishedReply in internal/wecom/protocol.go; (2) session — mirroring session.go: subscribe with bot_id+secret, 5s ACK budget for subscribe/ping, 30s heartbeat ping only when healthy and no request outstanding, reconnect delay 1s doubling to 60s with jitter (reset to 1s after a healthy session, rejected/displaced wait on an external reconnect signal), displaced on disconnected_event, credentials_rejected on non-zero subscribe ACK, used-request tracking so a passive reply never reuses a req_id, stop() closes the socket and ends the read loop promptly; (3) delivery encoding — passive finishedReply and proactive markdown part planning mirroring outbox.go planParts (label + 'part i/n\n', rune-boundary cuts, <=99 parts), plus ACK correlation state per outbound req_id. Secrets only from config (bot_id, bot_secret); never logged, never put in status/errors.

Normalized inbound record: { requestId, messageId, botId, organization (string|null), senderId, chatType:"single", type, text (string|null), quoted:boolean, createdAt (epoch ms|null) }. Platform identity stays separate from the host binding decision (FT418). A passive-reply helper (finishedReply/fixedReply) serves a fixed private pairing reply without a second pairing state machine.

Scope: new JS transport module + fixtures/tests. Out: public registration under internal/plugins/builtin/ and claiming channel id "wecom" (FT419 owns registration and the switch), credential migration, second live connection, authorization/binding/receipts/durable retries (FT418), Console/pairing UX (FT416), generic host API expansion — host-contract gaps are documented with fixtures in the module README instead.

Decisions: organization as string|null (Go rejects null corpid, accepts omitted; identifier() rejects ""); quoted callbacks normalized with quoted:true, not dropped (host layer drops them in Go); ACK outcomes accepted / failed (definitive) / not_written / uncertain, transport never resends uncertain parts; backoff constants mirror session.go; no new host API.

Checking: fake-socket tests covering private text vs Go fixtures, rejected callbacks (duplicate/case-variant keys, null vs omitted fields, bad identifiers, size/UTF-8, per-type text rules), keepalive + ACK timeout, subscribe rejection, displaced, close/backoff, stale connection, passive 20480-byte limit incl. multi-byte boundaries, proactive part planning, ACK accepted/failed/uncertain/not-written, secret hygiene, prompt stop; parity against internal/wecom via overlay; repo test command; real-bot checks documented as still required.

## factory · 2027-01-01 16:37
Built on `factory/FT417-wecom-plugin-protocol` from `origin/master` bb2231071 (commit 6e44d9f14), pushed. Tests pass; item is now in `review/`.

What changed: new folder `internal/wecomjs/` (a candidate: no manifest, no Go package, nothing loads it but tests) — `transport.js` (strict codec mirroring checkValue/decodeFrame/privateCallback/finishedReply; session mirroring session.go subscribe/5s ACK budget/30s ping/1s→60s backoff/rejected+displaced waiting on reconnect()/prompt stop(); delivery with passive finishedReply/fixedReply ≤20480 bytes, planParts ≤99 parts, outcomes accepted/failed/not_written/uncertain), `channel.candidate.js` (run(host) adapter reporting status only, hands nothing to the agent), testdata frames.json (241 frames) + outbound.json (42 texts) with expectations generated by internal/wecom itself, go_parity overlay test + parity.sh, harness.js (19 fake-socket scenarios, fake clock, live-socket functions), handoff.json, README (host-contract gaps with fixtures, real-bot checks). Also `internal/channelruntime/pluginchannel/wecom_transport_test.go` (7 tests in the real embedded runtime) and one AGENTS.md line. `git diff origin/master -- internal/wecom` is empty: the shipping Go channel is unchanged.

Decisions beyond the plan: location is `internal/wecomjs/` not `plugins/channel-wecom/` (a manifest under plugins/ would be installable and could open a second live connection displacing the Go one; TestWeComCandidateIsNotRegistered holds it); no host.deliver in the candidate (the generic runtime would answer any sender without FT418's binding check); stricter than Go in three marked cases (U+017F long-s protocol names; U+FFFD in text frames, which the JS host cannot distinguish from invalid UTF-8); numbers too large for a double refused anywhere in a frame (1e999, found by comparison); createdAt is create_time×1000 as a double; a socket-refused write within the 5s budget is not_written, a hanging write ends uncertain; dial budget 5s; reconnect() kept once; proactive limit accepted 64..20480 in the send helpers. Finding (not fixed here): the shipping Go decoder can be bypassed — checkValue lowercases with strings.ToLower (leaves ſ alone) while encoding/json folds "mſgid" onto msgid, so a frame with both is accepted and the second value wins; recorded by the parity run, needs a decision for the Go channel.

Installs: none.

Verification: coder ran the repo test command (exit 0, 178 packages), pluginchannel TestWeCom race ×5, parity.sh, and 13 mutation checks on transport.js (all caught; a 14th abandoned). Manager re-ran go test ./... (exit 0), TestWeCom (pass), gofmt clean, parity.sh (pass); never paths untouched.

Not checked: anything against the real service (live subscribe acceptance, passive reply to an unbound sender, real displaced semantics, server-side byte limits/errcodes, ACK timing, reconnect/TLS to wss://openws.work.weixin.qq.com — listed in internal/wecomjs/README.md); the candidate run(host) on a live wss connection (host dialer has no TLS setting to point at a local server; session tested on a real local ws:// socket through the harness); Console suite not run (no Console source changed).

Outside the worktree/TMPDIR: coder wrote one memory note under ~/.claude/projects/.../memory/; /tmp/ft127-* paths appeared during runs (not named after this item, may belong to other tests).

## factory · review · 2027-01-01 16:45
head: 6e44d9f14b084da1acefecaf393f305a851e6c5a
verdict: pass
notes:
- [P2] internal/wecomjs/transport.js:765-768: socket.send() rejection always returns not_written; a socket that received a full frame then errored can reproduce this, and the host contract does not guarantee a write error means the peer did not receive it (Go also keeps that state unknown). Only a certainly-not-written send should be retry-safe, otherwise uncertain; not reproduced on a real connection and the candidate does not retry itself.
Review: branch merges cleanly with origin/master (merge-tree clean, no conflict merge needed). Coder review (Codex) on origin/master...HEAD found no P0/P1: scope holds (no public registration or second live connection, run(host) does not call host.deliver, no secrets logged), internal/wecom unchanged vs origin/master, never paths untouched. Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0; internal/wecomjs/parity.sh exit 0; TestWeCom in pluginchannel exit 0. Installs: none. Not checked: real-bot behaviour (subscribe acceptance, passive reply to unbound sender, displaced semantics, server byte limits/errcodes, ACK timing, TLS/reconnect to wss://openws.work.weixin.qq.com) — listed in internal/wecomjs/README.md.

## factory · 2027-01-01 19:41
Shipped: merged into `master` at `b91f311c8` (branch `factory/FT417-wecom-plugin-protocol` head `6e44d9f14`), released in `v0.3.233`. Linked GitHub issues/PRs: none (no source in header, no Closes/Fixes/Resolves link in owner sections); nothing closed. Branch not deleted: `clean` is not in this repo's ship actions. Ship fix commit d1401b25c also shipped on this base; see FT418 section.
