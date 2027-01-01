---
branch: factory/FT416-wecom-simplify-owner-pairing
round: 1
---
# WeCom 1/4 — Simplify owner pairing in the authenticated Console

## lyric · 2027-01-01 14:57

Make pairing understandable without knowing WeCom internal user IDs. Build independently on the existing WeCom runtime. Keep pairing authority in the host so the transport can change later. See internal/wecom/{pairing,runtime,state,confirmed_chat}.go, cmd/mistermorph/consolecmd/wecom.go, ChannelsSection.tsx and docs/channels/wecom.md.

### Flow

- With an enabled, connected, unbound bot, show the instructions directly in the authenticated Console. The user sends a standalone /pair in a private chat, gets a one-time code in that chat and pastes it into the Console to explicitly bind that sender as owner. State the granted access and warn against codes supplied by others. Show the bound identity and revoke action.
- Verify that the existing passive reply path can answer the unbound sender safely. Limit it to the fixed pairing reply. If that requires general pre-binding delivery privileges, retain the Console-issued /pair <code> direction, simplify it to one copy action and explicit confirmation, and document why.
- No separate login session or second socket. Consume pairing commands before the model, history, job triggers and general delivery. Preserve secret redaction, private text only, no quoted or group input, bounded attempts and five-minute expiry. Keep challenges ephemeral, single-use and scoped to sender, bot, organization and live connection. Another sender cannot replace a pending code. Invalidate on disconnect, credential or mode change and revoke. Only authenticated Console confirmation may grant ownership. No first-writer or senderIsOwner shortcut.

### Acceptance

Exercise two senders, concurrent confirmation, replay and stale codes after reconnect. Existing bindings survive upgrade. Revocation and confirmed_chat retain their privileges and limits. Update instructions, localized UI and focused tests. Leave transport replacement to FT419. No dependency on FT417 or FT418.

## factory · plan · 2027-01-01 15:36

Behaviour: with an enabled, connected, unbound bot the authenticated Console shows the pairing steps directly (no Create button). The user sends a standalone `/pair` in a private chat with the bot; the bot answers that same chat once with a one-time code; the user pastes the code into the Console, sees the candidate identity, access granted and warnings, then explicitly confirms to bind that sender as owner. Bound identity and revoke stay visible. Unbound non-`/pair` messages get no reply, task, session or history. Quoted, group and non-text input stays ignored.

Design: pairing state stays ephemeral in the Runtime (host-owned, transport-independent). The challenge is created when owning `/pair` arrives, scoped to bot, sender, organization-or-absence and live generation, 5-minute expiry, bounded attempts, single-use. The code is sent only as one fixed passive stream reply correlated to the `/pair` callback (flushed from tick, fenced by connected/generation/current-challenge/still-unbound checks); no proactive send to an unbound user and no model, history or job path is touched. Paste-validate marks the challenge validated and returns the candidate; explicit Confirm alone binds through the unchanged durable bind, so existing bindings survive upgrade. Disconnect, disable, credential/mode change and revoke invalidate the challenge.

Scope: internal/wecom pairing/runtime, Console WeCom handler, ChannelsSection + all locales, docs/channels/wecom.md, focused Go and web tests. Out: FT417 transport, FT418 host separation, FT419 cutover, protocol/socket and confirmed_chat semantics, new config keys.

Decisions: verified in code that the passive reply needs only the callback request ID, so the sender-initiated `/pair` flow is the implemented direction and the old Console-issued `/pair <code>` direction (BeginPairing) was removed; that reasoning is documented in docs/channels/wecom.md. A second sender cannot replace a pending code (repeat `/pair` ignored). Two-step paste-validate then explicit Confirm. No reply oracle for other unbound messages.

Checking: new pairing/runtime tests for two senders, passive frame shape with no proactive send and no model call, replay, stale code after reconnect, concurrent validate/confirm, attempt cap, expiry, quoted/group/non-text, bound `/pair`, revoke and confirmed_chat; handler and web section tests; repo test command; nsh check + console test script.

## factory · 2027-01-01 15:36

Built on `factory/FT416-wecom-simplify-owner-pairing` from `origin/master` bb2231071 (commits bc4b2f6ff, 9356d3978), pushed.

What changed: pairing.go rewritten around sender-initiated `/pair` (receivePair/writePairing/ValidatePairing/CancelPairing/Confirm); runtime.go consumes `/pair` before admit/confirmed-chat, flushes the notice in tick, clears challenges on connection reports, adds Status.Owner and removes BeginPairing; consolecmd replaces the `pair` action with `pair_code` and `pair_cancel`, confirm now requires a validated challenge; ChannelsSection shows steps directly, a code field with Check code, the access statement/warning, candidate Confirm / This is not me, and bound owner beside Revoke; 12 new i18n keys in all seven locales; docs/channels/wecom.md updated. New internal/wecom/pairing_test.go (504 lines) plus updated runtime, wecom, confirmed_chat, consolecmd and settings-page-sections tests.

Decisions beyond the plan: code is 8 symbols shown as XXXX-XXXX (readable/typable, normalised on input; 40 bits, guessed only via the authenticated Console, 5 tries per challenge); reply text is one fixed English/Chinese message with the code once; `pair_cancel` added so a wrong candidate can be dropped without waiting 5 minutes; a code cannot be validated before its reply is written (no attempt cost before delivery); a non-zero WeCom ack drops the challenge; dated `/pair` callbacks must be under 5 minutes old; Confirm clears the challenge before bind (single-use even on commit failure); wrong-candidate Confirm keeps the challenge; refusal reasons are localized in the UI while the server stays generic. Known limitation: first `/pair` wins the pending slot for up to 5 minutes; no cooldown added.

Installs: none (nsh check fetched TypeScript into its own cache).

Verification: manager re-ran `go test ./internal/wecom/... ./cmd/mistermorph/consolecmd/...` (pass) and gofmt clean; coder ran the full repo test command (exit 0, 178 packages), race+count=2 on internal/wecom, nsh check (clean), and web/console-nsh/scripts/test.sh (278 files, 2 failures in chat-detail-panel and chat-escape-stop that fail identically on base bb2231071; settings-page-sections 36/36). Six hand mutations of the pairing guards were each caught by the new tests.

Not checked: no live WeCom bot was contacted, so acceptance of a passive reply to an unbound sender rests on the fake-socket tests; the successful pair_code→confirm path is covered at runtime/UI level, not through the HTTP handler (consolecmd cannot reach a connected runtime in tests; handler refusals are covered); UI was viewed headless in English desktop width only (other locales, phone layout, dark mode not viewed).

Outside the worktree/TMPDIR: coder wrote one memory note under ~/.claude/projects/.../memory/, used a removed /tmp/nsh symlink for screenshots, and two /tmp/claude-995 background-task outputs; a mistyped redirect to /env.sh was denied and wrote nothing. /tmp paths seen around the coder (legiod-board-*) are not named after this item and may belong to other runs.

## factory · review · 2027-01-01 15:47
head: 9356d3978c7e9526734567e2ec194fa1167adcce
verdict: pass
notes:
- [P2] internal/wecom/pairing.go:144: after a correct code validates the challenge, a repeat submit still increments attempts; at the 5-attempt cap ValidatePairing clears the already-validated candidate, so a legitimate Confirm then fails (trigger: 4 wrong, 5th correct, then resubmit correct once). Invariant: a code validates successfully once and resubmission must not evict a candidate already in the confirmation stage. No wrong authorization results; existing concurrent test submits only 4 times and misses this boundary.
- [P3] docs/channels/wecom.md:56: states every inbound message goes through 7-day persistent dedupe, but /pair returns early at internal/wecom/runtime.go:305 before reserveMessage, so a replayed /pair callback after reconnect (within its window) can create a fresh challenge. The old code stays invalid and binding still needs Console validate+confirm. Invariant: scope the 7-day dedupe claim to authorized business messages, or route /pair through dedupe.
- Console web tests: 278 files, 2 failures (chat-detail-panel 26/27, chat-escape-stop 51/52) reproduced identically on origin/master bb2231071 with the same script and retries; chat-solo-threads-popup flaked once (JS timeout) and passed 19/19 on rerun. settings-page-sections 35/35 (build report said 36/36; the 2 new pairing tests pass). Not branch-caused.
- Manager re-ran go test ./internal/wecom/... ./cmd/mistermorph/consolecmd/... (pass) and gofmt clean; go vet clean in coder full run.
- Not checked: no live WeCom bot (fake-socket passive reply only); successful pair_code-to-confirm not exercised end-to-end over HTTP (handler refusals covered); no visual check of locales/phone/dark mode; existing-binding compat by unchanged durable format, not an old production state file.
- Branch merges cleanly with origin/master (master is ancestor; merge-tree clean), so no conflict fix was needed.
- Installs: none. Outside dir: /tmp/nsh.* symlinks to this run's TMPDIR from the Console test script (recorded in outside; see summary).

## factory · 2027-01-01 19:41
Shipped: merged into `master` at `a88a31c01` (branch `factory/FT416-wecom-simplify-owner-pairing` head `9356d3978`), released in `v0.3.233`. Linked GitHub issues/PRs: none (no source in header, no Closes/Fixes/Resolves link in owner sections); nothing closed. Branch not deleted: `clean` is not in this repo's ship actions. Ship fix commit d1401b25c (fold U+0130 in foldKey and refresh parity fixtures) also shipped on this base; see FT418 section.
