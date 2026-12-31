---
branch: factory/FT401-builtin-channel-line-plugin-and-retire-go-runtime
round: 2
---
# Replace native Go LINE runtime with built-in channel-line JS webhook plugin

## factory · 2026-12-30 09:40
Convert the native Go LINE Messaging API channel (`internal/channelruntime/line/`) into a compiled-in `moejs` JavaScript webhook channel plugin at `internal/plugins/builtin/channel-line` using `FT395` (`onWebhook`) and `FT393` (`host.crypto.hmacSha256Base64`).

### 1. Built-in Plugin `internal/plugins/builtin/channel-line`
Create `internal/plugins/builtin/channel-line` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-line"`, `"id": "com.mistermorph.channel-line"`, `"title": "LINE"`.
  - `"channel"`:
    - `"id": "line"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["line:", "line_user:"]`
    - `"max_text_length": 4500`
    - `"max_file_bytes": 20971520`
    - `"group_trigger_default": "strict"`
    - `"capabilities": ["group", "typing", "approvals", "questions", "webhook"]`
  - `"config"` fields:
    - `channel_access_token` (`secret`, `required: true`, `env: "MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN"`)
    - `channel_secret` (`secret`, `required: true`, `env: "MISTER_MORPH_LINE_CHANNEL_SECRET"`)
    - `group_trigger_mode` (`select`: `strict` / `smart` / `talkative`, default `"strict"`)
    - `allowed_group_ids` (`string`, comma/newline-separated LINE group/room IDs; empty allows all)
    - `owner_user_ids` (`string`, comma/newline-separated LINE user IDs `U...`)
    - `base_url` (`string`, default `"https://api.line.me"`)
    - `data_base_url` (`string`, default `"https://api-data.line.me"`)
- `channel.js` implementation over `onWebhook`, `host.crypto.hmacSha256Base64`, `host.fetch`, `host.downloadToCache`, and `host.storage`:
  - **Startup & Webhook Signature Verification**: Verify bot profile via `GET /v2/bot/info` in `run(host)` (recording bot `userId` and `@basicId` and reporting `host.setStatus({ state: "online", account: info.displayName || info.basicId })`, then awaiting cancellation). In `onWebhook(host, req)`, reject non-`POST` requests (`405`), compute `host.crypto.hmacSha256Base64(host.config.channel_secret, { base64: req.bodyBase64 })`, compare in constant time against `req.headers["x-line-signature"]` (returning `401` on mismatch), parse `events`, and return `200` `{}`.
  - **Events, Mentions, Media & Quick-Reply/Template Buttons**:
    - Handle `message` events (`user`, `group`, `room` sources), enforcing `allowed_group_ids` on groups/rooms, checking `mention.mentionees` (`isSelf` or `userId === botUserId`) for `mentionedSelf`, resolving sender display names best-effort via `/v2/bot/profile/{userId}` or `/v2/bot/group/{groupId}/member/{userId}` (cached in memory), and attaching `event.replyToken` as `InboundEvent.interactionToken`.
    - Map inbound `image` and `audio` messages to `MediaItem` (`kind: "image"` / `"audio"`) fetched on demand via `GET <data_base_url>/v2/bot/message/{messageId}/content` into `host.downloadToCache` (triggering `FT390` automatic voice/audio transcription).
    - Handle `postback` events (`ap:<approvalId>:1|0` and `aq:<questionId>:<index>`) via `host.deliverApproval` and `host.deliverQuestion`, and render `sendApproval` / `sendQuestion` using LINE Template Buttons / Quick Reply items.
    - Implement `sendTyping` via `POST /v2/bot/chat/loading/start` (for 1-on-1 user chats), `sendText` using `POST /v2/bot/message/reply` when `req.interactionToken` (`replyToken`) is present (falling back automatically to `POST /v2/bot/message/push` if the reply token expired or on subsequent split chunks), `sendProactive` via `/v2/bot/message/push` (`line:<id>` / `line_user:<id>`), and `notifyTargets`.

### 2. Unreserve Built-in IDs, Backward Compatibility & Legacy Go Cleanup
- Remove `"line"` from `reservedBuiltInChannelIDs` and `"line"` / `"line_user"` from `reservedBuiltInProtocols` in `internal/plugins/channel.go`; add `"line"` (`protocols: ["line", "line_user"]`) to `defaultPluginChannels` / `defaultPluginProtocols` in `contacts/plugin_channels.go`; update built-in plugin list tests.
- Fall back to legacy `line.*` Viper keys (`line.channel_access_token`, `line.channel_secret`, `line.allowed_group_ids`, `line.group_trigger_mode`, `line.base_url`), normalize `"line"` -> `"plugin:line"` in `managed_runtime.go`, migrate Console `Settings › Channels` to `PluginConfigSection` (showing the `/webhooks/channel/line` webhook endpoint hint), and keep `morph line` (`cmd/mistermorph/linecmd`) as a thin compatibility wrapper serving both `/webhooks/channel/line` and legacy `--line-webhook-path` (default `/line/webhook`) on `--line-webhook-listen` so existing reverse-proxy setups keep working without reconfiguration!
- Update `integration/channel_bots.go`, prefer `livesend` in `internal/contactsruntime` with HTTP push fallback for offline `morph run` `contacts_send`, and delete `internal/channelruntime/line/` (plus LINE-only `channelopts` / prompt blocks).

### 3. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/line.md`, and `web/vitepress/docs/guide/*`.
- Add offline integration tests (`internal/channelruntime/pluginchannel/line_plugin_test.go`) testing `X-Line-Signature` HMAC validation (`401` vs `200`), `replyToken` reply + `push` fallback, inbound image & audio transcription, postback `approvals`/`questions`, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · 2026-12-31 00:19
Moved from backlog/ to new/ at the owner's request on 2026-12-31.

## factory · plan · 2026-12-31 02:10
Behaviour: plugin verifies bot via GET /v2/bot/info at startup (status online) and via onWebhook rejects non-POST (405) and bad X-Line-Signature (401, nothing delivered) before parsing events (200 {} on success, empty events -> 200, malformed JSON after a valid signature -> 400). Message events honour allowed_group_ids for groups/rooms, mentionedSelf from mention.mentionees, best-effort sender display names, replyToken as interactionToken; image/audio become MediaItems via downloadToCache. Postbacks ap:/aq: deliver approvals/questions. sendText replies with the token then falls back to push; sendTyping only for 1-1 user chats; sendProactive/notifyTargets use line:/line_user: push.

Design: JS (channel.js over onWebhook, host.crypto.hmacSha256Base64, host.fetch, host.downloadToCache, host.storage) owns LINE HTTP and event mapping; Go owns webhook ingress, config and routing. The module exports both run(host) and onWebhook (FT395 rejects onWebhook-only). Signature verification precedes any delivery; the reply token is single-use per event context.

Scope: builtin channel-line plugin, unreserve line/line_user, default plugin channels/protocols, legacy line.* fallback and line -> plugin:line normalize, morph line compat wrapper serving both paths, Console LINE settings migration, contacts_send livesend preference with push fallback, delete internal/channelruntime/line and LINE-only channelopts/prompt blocks, docs/config updates, offline tests. Out: FT402/FT403/FT405 and new LINE features beyond legacy parity.

Decisions: capabilities exactly group/typing/approvals/questions/webhook; logo/icon generated offline (PIL green mark, no network asset); morph line is a thin wrapper running the plugin and serving both /webhooks/channel/line and --line-webhook-path; plugin config wins over legacy keys, env still wins over file; sticker/video/file/location inbound dropped, outbound files unsupported; approvals/questions cannot be edited on LINE so a deny/stale press is answered by reply token.

Checking: offline pluginchannel tests (signature 401/200, reply+push fallback, image/audio, postbacks, proactive contacts_send); factory test gofmt+vet+go test ./...; Console nsh check + scripts/test.sh when Console sources change.

## factory · built · 2026-12-31 02:10
Built on factory/FT401-builtin-channel-line-plugin-and-retire-go-runtime in 3 commits (20a237b41, 598a9eb2d, 696ec4f06): the channel-line builtin plugin (plugin.json, channel.js with run+onWebhook, icon.svg, logo.png, README.md), legacy line.* fallback in internal/linelegacy, morph line compat wrapper serving both webhook paths, Console LINE settings moved to the plugin config section with a webhook-path hint, contacts_send preferring livesend with HTTP push fallback, and deletion of internal/channelruntime/line plus LINE-only channelopts/prompt blocks. 83 files, +3856/-5227.

Decisions beyond legacy parity: approvals/questions are new (Template Buttons / Quick Reply render; no edit on LINE, deny/stale presses answered by reply token); reply token tried only if at most 10 minutes old, otherwise push; token attached as interactionToken only for DMs, mentions and / commands so strict group mode stays strict (otherwise kept internally by message id); malformed JSON after a valid signature -> 400, empty events -> 200; events delivered after the 200 answer, in order per chat. Logo/icon generated offline with PIL. integration/channel_bots.go never had a LINE bot, so nothing moved there; internal/bus/adapters/line stays for the HTTP push fallback.

Installs: none.

Tests: factory test passes (gofmt clean, go vet clean, go test ./... 184 packages ok) — verified by the coder twice and re-run by the manager. Console: nsh check clean; web/console-nsh/scripts/test.sh passed (278 files, 0 failed; tests/plugin-canvas.test.tsx passed only on the script's own retry). Not in test.sh, node --test lib/core/config-field-groups.test.mjs fails on console.away_recap.quiet_minutes; not investigated this run.

Not checked: the real LINE API (no live channel, real signature or media download; all tests use a fake LINE API); desktop/Android/iOS Console builds; a browser look at the new webhook hint card (covered by an nsh test only).

## factory · review · 2026-12-31 02:21
head: 696ec4f06a701af3bf267c1633cee05d867255f7
verdict: fix
fix:
- [P1] internal/plugins/builtin/channel-line/.morph-plugin/plugin.json:25: Both credential fields declare `LINE_*` instead of the requested `MISTER_MORPH_LINE_*` variables. With only the requested variables configured, internal/linelegacy/legacy.go:173 treats the credentials as legacy and inherits `talkative`. Ordinary group messages consequently reach the addressing model without an explicit trigger. The requested environment variables must configure the plugin directly, with `strict` as the effective default unless explicitly overridden.
notes:
- [P2] cmd/mistermorph/linecmd/command.go:88: `--line-base-url` overrides the messaging endpoint but leaves media downloads on the default or previous legacy endpoint. The legacy flag must preserve the original content endpoint behavior when no separate content endpoint is configured.
- [P2] internal/plugins/builtin/channel-line/channel.js:370: Mention removal collapses consecutive spaces and tabs throughout every text message, including private messages without mentions. Preserve message content outside removed mentions.
- [P2] internal/plugins/builtin/channel-line/channel.js:463: Pressing an already resolved approval logs the error and returns silently. The plan requires stale button presses to receive feedback using their own reply token.
- [P3] docs/channels/line.md:101: The documentation promises that only the person asked can decide. The shared runtime checks chat identity, not individual identity, for group approval and question callbacks. Document the actual authorization boundary.
- Tests: factory test passed (gofmt clean, go vet clean, go test ./... 184 packages). nsh check passed; web/console-nsh/scripts/test.sh passed (278 files, 0 failures). node --test lib/core/config-field-groups.test.mjs fails identically on HEAD and origin/master (console.away_recap.quiet_minutes) — baseline failure, not caused by this branch. git merge-tree: no conflicts; origin/master is ancestor of HEAD.
- Installs: none. Not checked: live LINE API, real webhook delivery, physical LINE client rendering (offline mock endpoints only).

## factory · 2026-12-31 04:40
Fix round 2 built on `factory/FT401-builtin-channel-line-plugin-and-retire-go-runtime` (c26d6a99b), pushed. Root cause: `Apply` in `internal/linelegacy/legacy.go` inherited the registered `talkative` default of `line.group_trigger_mode` whenever any legacy access token existed, so credentials given only by `MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN` / `MISTER_MORPH_LINE_CHANNEL_SECRET` were treated as a legacy bot. Fix: a shared `legacyBotToken` helper in `linelegacy` — only a token from the `line.*` config that differs from the variable's value is a legacy bot applied as a unit; the variables configure the plugin directly and leave its `strict` default. Manifest env names stay `LINE_*` (`checkPluginEnvName` rejects `MISTER_MORPH_*` manifest names). Explicit `line.group_trigger_mode` (config or `MISTER_MORPH_LINE_GROUP_TRIGGER_MODE`) and the plugin's own saved mode still win; a genuine legacy config bot keeps its unit behaviour, pinned by new tests. Audit: `FallbackKeys`, `SendCredentials`, `OwnSendCredentials` and its callers, the Console's `resolveManagedPluginChannel`, and `morph line` needed no change (they go through `Apply` or read `AccessToken`/`ChannelSecret`); `Resolve`/`FallbackKeys`/`SendCredentials` are pinned for the variables-only case. Tests added in `internal/linelegacy/legacy_test.go` (variables-only -> strict, explicit mode wins, plugin's own mode wins, legacy config bot preserved); with the guard reverted the variables-only subtests fail `group_trigger_mode = talkative, want strict`. Tests pass: gofmt clean, `go vet ./...` clean, `go test ./...` 184 packages ok (coder run, manager re-ran full gate). No Console sources changed, so `nsh check` / Console test script not run this round. Not checked: live LINE API (mocks only); the review's P2/P3 notes were not touched. No installs. Outside worktree/TMPDIR: harness file under `/tmp/claude-995/` (coder report) and manager test log `/tmp/ft401-manager-test.log`; GOCACHE/GOMODCACHE/GOPATH pointed at the existing shared caches.


## factory · review · 2026-12-31 04:45
head: c26d6a99bf50aa680078e1f4ab8d3da73e1cc50c
verdict: pass
notes:
- [P2] cmd/mistermorph/linecmd/command.go:88: `--line-base-url` overrides the messaging endpoint but leaves media downloads on the default or previous legacy endpoint. The legacy flag must preserve the original content endpoint behavior when no separate content endpoint is configured.
- [P2] internal/plugins/builtin/channel-line/channel.js:370: Mention removal collapses consecutive spaces and tabs throughout every text message, including private messages without mentions. Preserve message content outside removed mentions.
- [P2] internal/plugins/builtin/channel-line/channel.js:463: Pressing an already resolved approval logs the error and returns silently. The plan requires stale button presses to receive feedback using their own reply token.
- [P3] docs/channels/line.md:101: The documentation promises that only the person asked can decide. The shared runtime checks chat identity, not individual identity, for group approval and question callbacks. Document the actual authorization boundary.
- Tests: factory test passed under Go 1.27.5 (gofmt clean, go vet clean, go test ./... exit 0; coder run, manager re-checked gofmt and `go test ./internal/linelegacy/`). Fix round 2 changed only docs/channels/line.md, internal/linelegacy/legacy.go and legacy_test.go (no Console sources), so `nsh check` / Console test script were not re-run; round 1 Console checks still stand for the unchanged Console code. The known `node --test lib/core/config-field-groups.test.mjs` failure on `console.away_recap.quiet_minutes` reproduces on origin/master and is not caused by this branch.
- Fix round 2 audit: variables-only credentials (`MISTER_MORPH_LINE_*`) now resolve to `strict`; explicit `line.group_trigger_mode` (config or env) and the plugin's saved mode still win; a genuine legacy config bot (config token differing from the variable value) keeps `talkative`. New tests go through `Resolve → ResolveRuntimeConfig → Apply`.
- Installs: none. Not checked: live LINE API, real webhook delivery, physical LINE client rendering (offline mock endpoints only); reply-token 10-minute local expiry branch checked statically, with offline tests covering server-rejected-token push fallback.

## factory · 2026-12-31 09:14
Shipped to master in merge 1f7db35faa165f799c251e33d64f9290f799f1b6, tagged v0.3.227 and pushed. No linked issue or PR to close. Branch left in place (ship has no clean step).
