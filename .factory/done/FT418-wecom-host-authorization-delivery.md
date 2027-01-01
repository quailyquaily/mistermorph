---
branch: factory/FT418-wecom-host-authorization-delivery
round: 1
---
# WeCom 3/4 — Separate host authorization and reliable delivery from the Go socket

## lyric · 2027-01-01 14:57

Prepare the host side of the migration against the current transport, using a fake transport for checks. This can proceed independently of the pairing UX (FT416) and JavaScript implementation (FT417). Leave the pairing command, Console form and active socket implementation unchanged here.

### Scope

- Inspect internal/wecom/{live,approval,jobs,outbox,state,runtime}.go, consolecmd/wecom.go and internal/channelruntime/pluginchannel. Separate the smallest necessary inbound, outbound and acknowledgement operations from the concrete socket. Reuse existing checks and stores. Avoid another task runner or a general process API.
- Before admitting ordinary messages, resolve the current binding from trusted installation, bot, organization and sender identity. Preserve the seven-day receipt ledger, freshness and connection checks. In paired mode, ordinary plugin owner flags and owner lists cannot bypass the binding. Unpaired strangers do not get contact sessions.
- Retain binding and authorization epoch checks at execution, approval resume and send time. Preserve Guard, scoped tools, history isolation, stop, clear, proactive sends, contacts_send and reminder target validation. Preserve confirmed_chat's per-message proof, lack of tools and ban on proactive delivery and reminders.
- Preserve persistent part and ACK state, bounded passive response time, uncertain delivery and explicit resend. Disconnect, disable and revoke have distinct effects. Rebinding the same sender never resurrects stale work. Keep existing protected state and identifiers.

### Acceptance

With a fake transport demonstrate that revoke while waiting for approval, reconnect during delivery, delayed ACK, duplicate inbound and stale reminder target do not produce unauthorized actions or duplicate sends. Preserve current Go transport behavior and cover only meaningful gaps. Document the host contract needed for FT419. If a shared manifest or host contract changes, update the corresponding schemas, examples and documentation in the same change.

## factory · plan · 2027-01-01 17:09
Behaviour: a transport reports a normalized private record (bot, organization-or-absence, sender, message ID, request ID, creation time or absence, type, text-or-absence, quoted) carrying platform identity only; the host resolves it against the current durable binding (installation, bot, organization, sender), freshness and live connection before any admission, with the 7-day receipt reserved atomically with the admitted work. Ordinary plugin owner flags/lists (pluginchannel SenderIsOwner, owner_user_ids/owners) cannot bypass the binding for WeCom, and unpaired strangers get no session. Epoch/binding checks remain at execution (StartAction/checkRunning), approval resume (Create/ConsumeApproved) and send (writeDelivery, captureSend); Guard, scoped tools, history isolation, stop/clear, proactive sends, contacts_send and reminder target validation stay as they are. confirmed_chat keeps per-message proof, no tools, no proactive delivery/reminders. Delivery keeps persistent part/ACK state, the 5s passive budget, uncertain state and single explicit resend; disconnect interrupts unfinished execution but keeps finished proactive deliveries, disable/revoke bump the epoch and clear pending work irreversibly, and rebinding the same sender (new handle/epoch) never resurrects stale work. Protected state format and identifiers unchanged.

Design: smallest separation inside internal/wecom, reusing the existing store and checks — no new task runner, no general process API, no exported surface yet (FT419 decides). Three operations: accept (normalized record -> re-validated callback -> existing admission path), deliver (the tick body handing the sink a neutral outbound write instead of a frame; tick remains as the socket's frame adapter), acknowledge (accepted/rejected/uncertain for one write -> existing settle/reconcile, applied only on the live connection). Runtime.Run routes the Go socket through them; session.go untouched. Also fix the decoder gap FT417 found: checkValue used strings.ToLower, which does not fold U+017F onto 's' the way encoding/json does, so "mſgid" beside "msgid" was accepted with the second value winning — fold keys by encoding/json's matching and reject non-canonical spellings of protected names.

Scope: internal/wecom host seam + decoder fix + fake-transport tests, docs/channels/wecom.md host-contract section for FT419. Out: pairing command/Console form (FT416), JS transport (FT417), cutover/retiring the Go transport (FT419), pluginchannel generic runtime changes, schemas, new config keys, Console UI.

Decisions: binding authority stays in the host store, never in the transport record (no owner field exists to abuse); an uncertain ACK takes the same step as the existing timeout and a late definite answer still counts once; keys that fold together are duplicates everywhere, not only in protected fields (stricter than before).

Checking: fake-transport tests for revoke-while-approval-waiting (unpair and disable, before/after consume), reconnect during delivery (uncertain, stale ACK ignored, exactly one resend), delayed ACK (before/after resend, late failure, repeats), duplicate inbound (same/new request ID, other type, new connection, restart, after rebinding), stale reminder target (revoked after selection/during run/before send, disabled, moved target), unpaired stranger and bound-but-wrong sender/organization/robot/freshness/connection, rebinding not resurrecting stale work, disconnect vs disable vs revoke, confirmed_chat refusing direct/contacts_send/reminders/approvals/resend; decoder regression for fold aliases; repo test command. No live bot.

## factory · 2027-01-01 17:09
Built on `factory/FT418-wecom-host-authorization-delivery` from `origin/master` 62161ebfa (commits beaf874c4, 99b905a1d), pushed.

What changed: new internal/wecom/host.go with the three unexported operations (accept/deliver/acknowledge) and the neutral inbound/outbound records; Runtime.Run routes the Go socket through them (tick and store.settle remain as frame adapters, wire frames built from the same fields); protocol.go folds keys the way encoding/json matches fields so fold aliases of protected names (e.g. mſgid beside msgid) are refused, with protocol_test.go regressions; outbox/jobs/confirmed_chat/runtime take the seam with no behaviour change beyond the ACK rule below; docs/channels/wecom.md gained a Host contract for a transport section for FT419. No change to pluginchannel, schemas, config keys, Console, pairing, session.go, the store format or identifiers. New host_test.go (1151 lines) plus small updates to existing tests.

Decisions beyond the plan: an acknowledgement is now applied only on the live connection (the Go socket cannot produce a stale one, another transport could); an explicit uncertain ACK takes the same step as the 5s timeout and a late definite answer still counts once; the pluginchannel owner-flag bypass (runtime.go:902 SenderIsOwner/owner_user_ids/owners) was left alone — WeCom does not run through pluginchannel today, the record carries no owner field (pinned by test), and the doc tells FT419 to call accept rather than that path; keys that fold together are duplicates in unread provider fields too. FT416 is not on this base, so the old BeginPairing flow remains and the doc's pairing steps were left as they are. Ten mutations of the host checks were run: nine caught; weakening the job-target check in RunJob is masked by a redundant check on the line above it.

Installs: none beyond what the repository pins (Go 1.27.5 toolchain/modules from the local cache via a throwaway HOME).

Verification: coder ran the full repo test command (exit 0, 178 packages), race and count=3 on internal/wecom; the decoder-fix commit passes on its own. Manager re-ran go test ./internal/wecom/... ./cmd/mistermorph/consolecmd/... (pass, GOTOOLCHAIN=go1.27.5 because ~/.config/go/env pins go1.26.10) and gofmt clean; never paths untouched; pairing/Console/session.go unchanged vs origin/master.

Not checked: no live WeCom connection (fakeSocket and the new fake transport only); FT417's parity script is not on this base, so its expectations were not re-run against the decoder fix; no Console changes, so no web tests.

Outside the worktree/TMPDIR: coder wrote one memory note under ~/.claude/projects/.../memory/ (ft418-wecom-host-seam.md plus a MEMORY.md line); no new /tmp paths were recorded around the coder run.

## factory · review · 2027-01-01 17:17
head: 99b905a1deb54e19149276b9a084bdb5827f69c8
verdict: pass
notes:
- [P2] internal/wecom/runtime.go:322: `deliver` overwrites the current connection generation unconditionally; a stale transport calling it after disconnect/reconnect could take pending messages and interfere with the new connection's ACKs. The Go socket calls it serially so this is not reachable today; FT419 must require that only the current connected transport calls `deliver`.
- [P3] docs/channels/wecom.md:97: host contract does not say the send sink must not call `acknowledge` synchronously (`deliver` holds the runtime lock, so a synchronous callback would deadlock); state that ACKs are processed after the sink returns.
- Test note: full `go test ./...` first failed only in `internal/agentlink`, which is identical to `origin/master` and does not depend on WeCom; isolated rerun passed. Treated as a flake, not a branch failure. Coder ran gofmt/vet clean and WeCom/Console tests pass with GOTOOLCHAIN=go1.27.5 and a throwaway HOME; workspace clean, no installs, no files changed by review. Not checked: no live WeCom bot, FT417 JS transport not verified here.

## factory · 2027-01-01 19:41
Shipped: merged into `master` at `b97ee96bf` (branch `factory/FT418-wecom-host-authorization-delivery` head `99b905a1d`), released in `v0.3.233`. Linked GitHub issues/PRs: none (no source in header, no Closes/Fixes/Resolves link in owner sections); nothing closed. Branch not deleted: `clean` is not in this repo's ship actions. Conflict in internal/wecom/runtime.go resolved by the coder during ship (kept FT416 rejectPairing and FT418 acknowledge; pairing notice converted to the neutral outbound sink in pairing.go). One extra fix commit d1401b25c on this base: foldKey also folds U+0130 to i, and internal/wecomjs parity fixtures refreshed (the two long-s cases are now refusals on both sides, losing their jsStricter marks).
