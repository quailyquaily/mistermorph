---
branch: factory/FT399-builtin-channel-slack-plugin-and-retire-go-runtime
round: 4
---
# Replace native Go Slack runtime with built-in channel-slack JS plugin

## factory · 2026-12-30 09:40
Convert the native Go Slack Socket Mode channel (`internal/channelruntime/slack/` and `tools/slack/`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-slack`, preserving backward compatibility for existing Slack configs, CLI invocations, Console settings, and contacts.

### 1. Built-in Plugin `internal/plugins/builtin/channel-slack`
Create `internal/plugins/builtin/channel-slack` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-slack"`, `"id": "com.mistermorph.channel-slack"`, `"title": "Slack"`.
  - `"channel"`:
    - `"id": "slack"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["slack:"]`
    - `"max_text_length": 3500`
    - `"max_file_bytes": 20971520`
    - `"stream_min_interval_ms": 1000`
    - `"group_trigger_default": "strict"`
    - `"capabilities": ["group", "stream", "edit", "delete", "reactions", "files", "approvals", "questions"]`
  - `"config"` fields:
    - `bot_token` (`secret`, `required: true`, `env: "MISTER_MORPH_SLACK_BOT_TOKEN"`, `xoxb-...`)
    - `app_token` (`secret`, `required: true`, `env: "MISTER_MORPH_SLACK_APP_TOKEN"`, `xapp-...`)
    - `group_trigger_mode` (`select`: `strict` / `smart` / `talkative`, default `"strict"`)
    - `allowed_team_ids` (`string`, comma/newline-separated workspace `T...` IDs; empty allows all)
    - `allowed_channel_ids` (`string`, comma/newline-separated channel `C...`/`G...`/`D...` IDs; empty allows all)
    - `owner_user_ids` (`string`, comma/newline-separated Slack user IDs `U...` or `T...:U...`)
    - `base_url` (`string`, optional override defaulting to `"https://slack.com/api"`)
- `channel.js` implementation over `host.openWebSocket`, `host.fetch`, `host.downloadToCache`, `host.uploadFile`, and `host.storage`:
  - **Socket Mode Connection (`run`)**: Authenticate bot identity via `auth.test` (recording `user_id`, `bot_id`, `team_id`, `user`, and reporting `host.setStatus({ state: "online", account: "@" + auth.user })`), call `POST /apps.connections.open` with `app_token` to obtain the dynamic `wss://` Socket Mode URL, open the WebSocket, immediately acknowledge every envelope having `envelope_id` (`ws.send({ envelope_id })`), and reconnect cleanly on `type === "disconnect"` frames.
  - **Threads, Allowlists & Mention Rules**: Encode channel/thread scopes into `chatId` (e.g. `"<team_id>:<channel_id>"` for DMs/top-level or `"<team_id>:<channel_id>/<thread_ts>"` for channel threads so thread replies stay isolated in-thread and preserve `slack:<team_id>:<channel_id>` / `slack:<team_id>:<user_id>` compatibility). Enforce `allowed_team_ids` and `allowed_channel_ids`, detect `<@BOT_ID>` mentions (`mentionedSelf`) and thread/parent self-replies (`repliedToSelf`), ignore group messages whose leading `<@U...>` mention targets another user, and resolve sender display names via cached `users.info`.
  - **Markdown to Slack `mrkdwn` & Streaming**: Format standard Markdown headings/bold/code/links cleanly for Slack `mrkdwn` in `sendText` (`chat.postMessage`) and `editText` (`chat.update`), implement `deleteMessage` (`chat.delete`), and implement `addReaction` (`reactions.add`, normalizing Unicode emoji or `:short_name:` to Slack reaction names).
  - **Block Kit Approvals & Questions**: Implement `sendApproval` / `updateApproval` and `sendQuestion` / `updateQuestion` using Slack `actions` blocks (`button` elements), routing Socket Mode `interactive` (`block_actions`) envelopes to `host.deliverApproval` and `host.deliverQuestion`.
  - **Inbound Media & v2 External File Uploads**: Map Slack `files` attachments to `MediaItem` (`image`, `voice`/`audio`, `file`) and download `url_private_download` / `url_private` with `Authorization: Bearer <bot_token>` via `host.downloadToCache`. Implement `sendFile` using Slack's v2 external upload flow (`files.getUploadURLExternal` -> `host.uploadFile` raw binary upload -> `files.completeUploadExternal` with `channel_id`, `thread_ts`, and `initial_comment`).
  - **Proactive Sends & Notifications**: Implement `sendProactive` supporting `slack:<team>:<channel_or_user>`, `slack:<channel_or_user>` (opening a DM channel via `conversations.open` when target is a `U...`/`W...` user ID), and `notifyTargets` returning configured `allowed_channel_ids` / `owner_user_ids`.

### 2. Unreserve Built-in IDs & Register Default Contact Protocols
- In `internal/plugins/channel.go`, remove `"slack"` from `reservedBuiltInChannelIDs` and `"slack"` from `reservedBuiltInProtocols`.
- Add `"slack"` (`protocols: ["slack"]`) to `defaultPluginChannels` and `defaultPluginProtocols` in `contacts/plugin_channels.go`.
- Update built-in plugin list tests (`internal/plugins/plugins_test.go`, `internal/plugins/channel_test.go`, `cmd/mistermorph/pluginscmd/channel_test.go`).

### 3. Backward Compatibility & Legacy Go Cleanup
- **Config, Managed Runtimes & Console UI**:
  - Fall back to legacy `slack.*` Viper keys (`slack.bot_token`, `slack.app_token`, `slack.allowed_team_ids`, `slack.allowed_channel_ids`, `slack.group_trigger_mode`, `slack.base_url`, plus `MISTER_MORPH_SLACK_BOT_TOKEN` / `MISTER_MORPH_SLACK_APP_TOKEN`) when `channel-slack` plugin config is unset.
  - Normalize `"slack"` -> `"plugin:slack"` in `cmd/mistermorph/consolecmd/managed_runtime.go`, and update `local_runtime.go`, `running_tasks.go` / tests, `tool_schemas.go`, `relay.go`, `console_settings.go`, and `web/console-nsh` (`ChannelsSection.tsx`, `RuntimePanel.tsx`, `store.ts`, `constants.ts`, `settings-search.js`, `config-field-groups.js`, and tests) so Slack uses `PluginConfigSection`.
  - Keep `morph slack` (`cmd/mistermorph/slackcmd`) as a thin compatibility wrapper running built-in `channel-slack` via `pluginchannel.Run` (+ optional `awarenessruntime`), and update `integration/channel_bots.go`.
  - In `internal/contactsruntime/sender.go` and `sender_file.go`, prefer `livesend` (`"slack"`) when the `slack` plugin runtime is active in-process, keeping the `internal/slackclient` HTTP fallback (resolving token from `channel-slack` plugin config or legacy `slack.bot_token`) so offline `morph run` `contacts_send` calls to `slack:` contacts still succeed.
- **Safe Package Deletion**:
  - Delete `internal/channelruntime/slack/` and `tools/slack/` (and Slack-only `channelopts` / prompt block files once unused). Keep `internal/slackclient` and `internal/bus/adapters/slack` where still imported by `internal/chatinfo` or offline `internal/contactsruntime`.

### 4. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/slack.md`, and `web/vitepress/docs/guide/*`.
- Add offline mock Socket Mode WebSocket + Web API tests (`internal/channelruntime/pluginchannel/slack_plugin_test.go`) covering envelope ack & reconnect, thread replies, streaming `chat.update`, Block Kit `approvals` and `questions`, `reactions.add`, v2 external `uploadFile`, voice/file downloads, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · plan · 2026-12-30 12:31

### Behaviour
1. New built-in JS channel plugin `internal/plugins/builtin/channel-slack` (manifest, channel.js, icon.svg, logo.png, README.md) serves channel id `slack`, contact prefix `slack:`, max_text_length 3500, max_file_bytes 20971520, capabilities group/stream/edit/delete/reactions/files/approvals/questions, exactly as specified in the request (bot_token, app_token, group_trigger_mode, allowed_team_ids, allowed_channel_ids, owner_user_ids, base_url). It is the only Slack runtime after this item.
2. Socket Mode: auth.test learns bot user_id/bot_id/team_id/user; report online with `@<user>`; POST apps.connections.open with app_token, open the returned wss URL via host.openWebSocket, acknowledge every envelope with envelope_id immediately, reconnect cleanly on disconnect frames and transient errors with backoff. Missing/invalid tokens report a clear not-configured/offline status and `morph slack` fails actionably; never panic or busy-loop.
3. Inbound: chatId is `<team>:<channel>` for DMs/top-level and `<team>:<channel>/<thread_ts>` for channel threads (preserving `slack:<team>:<channel>` / `slack:<team>:<user>` contact ids); allowed_team_ids/allowed_channel_ids enforced (a thread is allowed when its parent channel is); `<@BOT_ID>` mentions set mentionedSelf, thread/parent self-replies set repliedToSelf, a leading `<@U...>` mention of another user in a group is ignored in strict mode; sender display names resolved via cached users.info; senderId/senderName/senderUsername populated where available. Block Kit `block_actions` envelopes route to host.deliverApproval/host.deliverQuestion.
4. Outbound: Markdown to Slack mrkdwn for sendText (chat.postMessage) and editText (chat.update); deleteMessage via chat.delete; addReaction via reactions.add normalising Unicode emoji to Slack names; sendFile via the v2 external flow (files.getUploadURLExternal -> host.uploadFile -> files.completeUploadExternal with channel_id/thread_ts/initial_comment); sendApproval/updateApproval/sendQuestion/updateQuestion via Block Kit action blocks. Every outbound path parses `<team>:<channel>[/<thread_ts>]` identically.
5. Empty/error/first-run: empty allowlists allow all (within allowed teams); a failed host.deliver must never be acked-and-lost: envelope ack only means Slack will not resend, so failed deliveries are retried with backoff in-process and the failure is logged, never silently dropped after a fixed small attempt count (same invariant FT391/FT397 reviews flagged). Reconnect must not replay or lose in-flight deliveries silently.
6. Backward compat (see Decisions): legacy `slack.*` config + env fallback when plugin config unset; `morph slack` still works as a thin compat command that binds the trusted built-in plugin record explicitly (never a cwd folder or an installed plugin claiming the slack channel); `morph plugins channel slack` works; managed runtime normalises slack -> plugin:slack; Console configures Slack via PluginConfigSection only; one-shot contacts_send to slack: works in-process via livesend when the plugin is active, else the slackclient HTTP fallback; workspace files sent via contacts_send must still work on the plugin path (stage validated workspace files into the file cache instead of loosening the host file-access restriction); group chats keep ContactsSendOptIn semantics of the native runtime (contacts_send undiscoverable without an explicit trigger on public/group messages, with the regression test ported).
7. Inbound files map to MediaItem (image/voice/audio/file) and download url_private_download/url_private with the bot token via host.downloadToCache, respecting max_file_bytes. sendProactive supports `slack:<team>:<channel_or_user>` and `slack:<channel_or_user>` (opening a DM via conversations.open for U.../W... targets); notifyTargets returns allowed_channel_ids/owner_user_ids when configured.

### Design
- pluginchannel (moejs host) owns lifecycle, streaming, approvals/questions delivery, contacts observation, livesend. channel.js owns all Slack Web API shapes, Socket Mode envelope handling, mrkdwn conversion, reaction-name normalisation, thread encoding, users.info cache. Go side owns: channel registration/unreserving, the single legacy-fallback helper, managed-runtime normalisation, the thin CLI command bound to the built-in record, contacts sender routing, deletion of the native runtime.
- Invariants: (a) built-in slack always present after unreserving, so external plugins still cannot hijack id/prefix (duplicate rejection in Store/List, plus the built-in claim guard; test both the install path and the same-name legacy-index path). (b) Thread isolation: every outbound path parses `<team>:<channel>[/<thread>]` identically; DM/top-level ids unchanged so existing contacts keep working and a DM addressed to a specific contact is never delivered to a different user/channel. (c) No silent message loss: the plugin never advances any cursor/seen state past an undelivered message, and Socket Mode delivery failures retry rather than drop. (d) Legacy precedence holds under Viper AutomaticEnv: plugin saved/env value > legacy slack.* config-file value > MISTER_MORPH_SLACK_* env — test with a real AutomaticEnv viper, not only Set(). (e) No native slack code path remains reachable: deleting internal/channelruntime/slack + tools/slack leaves go build ./... green; internal/slackclient and internal/bus/adapters/slack stay only if still referenced by chatinfo/contacts (verify by grep+build).
- Reuse channel-discord/channel-x patterns on master and FT394 host surface (openWebSocket, uploadFile, downloadToCache) rather than inventing new host surface. Prefer host.fetch/openWebSocket/downloadToCache/uploadFile/storage only.

### Scope
IN: builtin plugin files; unreserve slack + default plugin channels/protocols (request paths may have drifted; use current locations); legacy fallback helper; managed_runtime, local_runtime, running_tasks, tool_schemas, relay, console_settings + nsh UI/tests; slackcmd thin command bound to the built-in record; integration/channel_bots delegation; contacts senders (livesend preference + slackclient fallback + workspace-file staging) + chatinfo token fallback; delete native slack runtime/tools (and slack-only channelopts/prompt blocks after grep proves unused); docs (AGENTS.md, config.example.yaml, docs/channels/slack.md if present, vitepress guide); offline mock Socket Mode/Web API tests slack_plugin_test.go.
OUT: /pair or agentpair changes (FT392 already removed it; do not restore); new pluginchannel host capabilities; changing other channels; deleting shared packages still used elsewhere (slackclient, bus slack adapter).

### Decisions
- Manifest env names are `SLACK_BOT_TOKEN` / `SLACK_APP_TOKEN`: the plugin contract rejects MISTER_MORPH_* env names (checkPluginEnvName). The old MISTER_MORPH_SLACK_BOT_TOKEN / MISTER_MORPH_SLACK_APP_TOKEN and slack.* keys work through the Go legacy helper. Precedence: plugin value (saved or its SLACK_* env) > legacy slack.* config-file value > MISTER_MORPH_SLACK_* env, implemented in one helper used by managed runtime, CLI, contacts fallback and chatinfo, and tested under AutomaticEnv.
- `morph slack` loads the built-in channel-slack record explicitly (the trusted built-in store path), not the generic target resolver that prefers a local folder or installed names. Documented strict/smart/talkative addressing thresholds and task/concurrency run keys still apply via legacy run settings where the generic plugin runner supports them; anything dropped is named in the report.
- Tests offline only: mock Slack Web API + Socket Mode WebSocket; no real workspace/network. Scripted tests get a throwaway HOME as an absolute path; console changes run nsh check + web/console-nsh/scripts/test.sh only.
- If a request-named file/symbol no longer exists on master, take the equivalent current location and note it; do not resurrect deleted structures.

### Checking
- gofmt clean, go vet ./..., go test ./... (factory test command), re-run by the manager after the coder returns.
- New tests: Socket Mode auth/open/ack/reconnect, thread routing, mention/reply rules, allowlists, mrkdwn send/edit/delete, reactions, v2 uploadFile flow, inbound media download, approvals/questions callbacks, proactive slack:/slack:<team>: sends, delivery-retry (no ack-and-drop), unreserve + hijack rejection (incl. same-name legacy record), legacy fallback under AutomaticEnv, managed-runtime normalisation, contacts livesend + HTTP fallback + workspace-file staging, ContactsSendOptIn regression, CLI built-in binding.
- Console: if nsh sources change, nsh check in web/console-nsh and web/console-nsh/scripts/test.sh (the required run; do not run the whole suite as serial nsh test).
- Hand-check (cannot do live): real Slack workspace Socket Mode, Block Kit buttons, file uploads, forum-like threads — recorded as not checked in the report.

## factory · 2026-12-30 16:55
Built on `factory/FT399-builtin-channel-slack-plugin-and-retire-go-runtime` (head `5123b0f79`), resuming the stopped build in the existing worktree: the 4 earlier commits and the 23 uncommitted files all belonged to FT399 and were kept, completed and committed (`18e1aa618`, `5123b0f79` docs).

What was built: built-in `channel-slack` JS plugin (Socket Mode auth/open/ack/reconnect, thread encoding, mention/allowlist rules, mrkdwn send/edit/delete, reactions, Block Kit approvals/questions, v2 external file upload, inbound media download, proactive sends); slack unreserved and added to default plugin channels/protocols with built-in hijack guard; legacy `slack.*` + `MISTER_MORPH_SLACK_*` fallback (precedence plugin > legacy config file > MISTER_MORPH_* env, under AutomaticEnv) wired into managed runtime (`slack` -> `plugin:slack`), Console PluginConfigSection, chatinfo, doctor and contacts; thin `morph slack` bound explicitly to the built-in record; contacts livesend preference with slackclient HTTP fallback and workspace-file staging; ContactsSendOptIn regression kept; native `internal/channelruntime/slack/` and `tools/slack/` deleted (plus unused slack channelopts/prompt blocks), keeping `internal/slackclient` and `internal/bus/adapters/slack` where still used; docs and config example updated; offline mock Socket Mode/Web API tests added/extended (`slack_plugin_test.go`, sender, chatinfo, legacy, doctor, console, integration tests).

Decisions: manifest env names are `SLACK_BOT_TOKEN`/`SLACK_APP_TOKEN` (plugin contract rejects `MISTER_MORPH_*`), legacy env kept working through the Go helper; fresh plugin configs default group trigger to `strict`, legacy-only setups inherit legacy `slack.group_trigger_mode`; legacy run settings (task timeout, concurrency, thresholds, serve listen) remain wired where the generic runner supports them; `integration.SlackInboundEvent.MentionUsers` is always empty on the plugin observer bridge (noted, not hidden).

Installs: none (no unpinned tools; routine pinned caches only).

Tests: manager re-ran `gofmt -l` clean + `go vet ./...` + `go test ./...` — pass. Coder ran `nsh check` (pass) and `web/console-nsh/scripts/test.sh` (278 files, 0 failed).

Not checked: live Slack workspace (real Socket Mode connection, Block Kit button callbacks in a real client, real v2 file uploads, thread UI) — verified against local mocks only. Console UI was not looked at live.

## factory · review · 2026-12-30 17:04
head: 5123b0f796eb8614ed913218622e244a8ad625d1
verdict: fix
fix:
- [P1] internal/plugins/builtin/channel-slack/channel.js:149: cross-workspace check covers only user IDs; with the bot authed in T1, sending to slack:T2:D7 still posts to D7 in the current workspace (same for slack:T2:C7-style channel targets), and the HTTP fallback path does not check the target workspace either. A DM/channel target carrying a team must be verified against the bot's own workspace (and, for users, opened only in it) before any post, so a message is never delivered to a same-shaped ID in the wrong workspace.
- [P1] internal/plugins/channel.go:544: config is stored by plugin name, so a leftover same-name external channel-slack record's stored base_url is read as the built-in plugin's config and can redirect the built-in's bot-token API calls to an attacker-chosen URL. The built-in's config must be isolated from untrusted same-name records (its base_url/tokens must not be taken from a stored config written for a non-built-in record of the same name).
- [P1] internal/channelruntime/pluginchannel/runtime.go:638: the Slack inbound sender is built as UserID=<team>:<user> with TeamID empty, but contacts.SenderContactIDs (contacts/sender.go:39-40) builds the slack contact ID only from a separate TeamID, so existing slack:<team>:<user> contacts and owner lookups fail for plugin-observed senders. Migration must preserve the original contact identity: populate TeamID (bare user ID) for slack senders so SenderContactIDs/LookupSender/owner checks resolve as they did on the Go runtime.
- [P1] internal/channelruntime/pluginchannel/runtime.go:1055: a standalone morph slack with only server.relay.enabled set (no listen address) starts no daemon/runtime server, losing the Go runtime's relay-only serving (base had TestSlackDaemonServesOverRelayWithoutListenAddress). The plugin run must start its runtime server when relay is enabled even without a listen address, matching the old default-listen/relay behaviour.
- [P1] docs/channels/slack.md:40: the new proactive-DM paths (conversations.open in channel.js:159 and the slackclient fallback) require the im:write bot scope, but neither the docs scope list nor cmd/mistermorph/doctor.go:23 requiredSlackBotScopes lists it, so a bot configured and checked exactly per docs/doctor still cannot send DMs. Add im:write to both (and any mirrored scope list in README/config docs).
notes:
- [P2] internal/slacklegacy/legacy.go:153: whenever the plugin supplies a bot token, an explicitly set legacy slack.group_trigger_mode is dropped, which contradicts the documented per-field fallback; legacy mode should apply unless the plugin itself sets group_trigger_mode.
- [P2] integration/channel_bots.go:127: SlackInboundEvent.MentionUsers is always empty on the plugin observer bridge (build report noted this); embedders consuming it lose mention info. Populate it from the inbound event if the bridge can, or keep it explicitly documented as unsupported in the type comment.
- [P2] internal/channelruntime/pluginchannel/slack_plugin_test.go:776: existing retry test simulates only two failures and the reconnect test does not cover a pending-delivery queue; reviewer additionally simulated six consecutive failures plus reconnect and the message arrived in order (backoff capped at 30s), so the ack-not-dropped invariant held in that check. Consider adding that scenario as a regression test.
- Tests (reviewer, Codex): gofmt clean, go vet ./... pass, go test ./... pass, nsh check pass, web/console-nsh/scripts/test.sh 278 files 0 failed. No installs beyond nsh-extra/TypeScript auto-installed inside the throwaway HOME by the test script. Not checked: live Slack workspace.

## factory · 2026-12-30 17:49
Fix round 2 built on `factory/FT399-builtin-channel-slack-plugin-and-retire-go-runtime` (head `cbc7fe3f5`), fixing the round-1 review P1 list at root cause (plan held, no replan):

- Cross-workspace verification now covers all target shapes (`U*/W*`, `D*`, `C*/G*`, threads) in the JS plugin and the slackclient HTTP fallback (`Client.TeamID`/`VerifyTeam` via cached auth.test), with team-scoped DM cache; interactive handlers also verify team.
- Built-in plugin config isolated under `.config/.builtin/<name>.json`; built-in `channel-slack` never reads an unnamespaced same-name external record's config (base_url/tokens), legacy built-ins migrate only when no same-name non-built-in record exists.
- Slack inbound sender now populates `TeamID` with bare `UserID` (`buildInboundSender`, `ObservePluginChannelSender`), so `slack:<team>:<user>` contacts, LookupSender and owner checks resolve as on the Go runtime.
- Relay-only serving restored: runtime server starts when `server.relay.enabled` is set even without a listen address (default 127.0.0.1:8788 for `morph slack` when neither awareness/cron nor relay is enabled); regression `TestMorphSlackServesOverRelayWithoutListenAddress`.
- `im:write` added to `requiredSlackBotScopes` in doctor and to docs/channels/slack.md scope list.
- P2 notes also addressed: explicit legacy `slack.group_trigger_mode` preserved when plugin supplies bot_token (unless plugin sets it); `SlackInboundEvent.MentionUsers` documented as unsupported on the plugin bridge; six-failure-plus-reconnect delivery regression test added (capped backoff, FIFO holds).

Decisions: kept MentionUsers unsupported explicitly rather than expanding the shared pluginjs InboundEvent schema; worked on head 5123b0f79 without fetching (coder rule), manager verified no never-path changes.
Installs: none (cached go1.27.5 toolchain only).
Tests: coder and manager both ran `gofmt -l` clean + `go vet ./...` + `go test ./...` — pass. No web/console-nsh files changed, so nsh check/test not rerun this round.
Not checked: live Slack workspace (Socket Mode, Block Kit callbacks, real uploads) — local mocks only. Console UI not looked at live (unchanged this round).

## factory · review · 2026-12-30 17:56
head: cbc7fe3f5ea1ab22a9ccb33698d37a67de676624
verdict: fix
fix:
- [P1] internal/channelruntime/pluginchannel/slack_plugin_test.go:1561: the new six-delivery-failures-plus-reconnect regression test is flaky (manager reproduced: -count=10 fails with execution order indices (0, 0, 2)). Its ordering assertion searches model-request texts with firstIndex, so two messages can match the same request; it also cannot guarantee a pending delivery at reconnect (total backoff ~155ms vs 200ms reconnect wait). Round-1 P1-1..P1-5 are verified fixed, so this is a test-defect finding, not evidence of runtime loss: make the test deterministic by asserting delivered message IDs/order directly (not model-request counts), and hold the queue pending across reconnect — full go test ./... must pass reliably under repeated -count runs.
- [P1] internal/plugins/builtin/channel-slack/channel.js:676-678: on invalid_auth (or not_authed/account_inactive/token_revoked/not_allowed_token_type) the plugin sets offline status and returns {retryAfterMs: 60000} normally, so a standalone morph slack waits 60s in silence; runtime.go:1164 only logs failures on returned errors and the standalone CLI registers no status callback. The native runtime on master returned an error for auth.test failure (slack/runtime.go:265-268: "slack auth.test: %w"). Standalone morph slack with a refused token must fail promptly with a clear auth error, while the managed runtime keeps its offline/reconnecting status behaviour — the kept invariant is same user-visible failure as the Go runtime, not a silent 60s loop.
notes:
- [P2] internal/slacklegacy/legacy.go:198: Console config fallback surfaces only the two tokens' configured state; legacy group_trigger_mode/allowlists/base_url apply at runtime but the plugin config page shows defaults (strict/empty) via internal/plugins/config.go:632-640 snapshots, so upgrade users see different settings than run. Show effective legacy values (or label them) in the Console snapshot path.
- [P2] internal/plugins/builtin.go:90-94: with a leftover same-name external channel-slack record, Store.Load rejects its slack claim (no config leak, round-1 P1-2 fixed), but the external record still occupies the name in Store.List, so list-dependent surfaces (Console plugin list, morph plugins channel slack) may not find the built-in. Built-in listing/lookup should win the name over a non-built-in same-name record.
- [P3] docs/channels/slack.md:91: docs say slack.serve_listen also applies to the Console managed runtime, but cmd/mistermorph/consolecmd/managed_runtime.go:692-709 does not pass it (same as native managed runtime). Fix the doc line.
- Round-1 verification (Codex, manager spot-checked): P1-1 cross-workspace (all target shapes in JS + slackclient VerifyTeam, team-scoped DM cache, interactive handlers), P1-2 built-in config isolation under .config/.builtin/, P1-3 sender TeamID/bare UserID, P1-4 relay-only serving + regression test, P1-5 im:write in doctor + docs — all resolved. P2-a legacy group_trigger_mode per-field fallback, P2-b MentionUsers documented unsupported — resolved. P2-c six-failure regression test exists but flaky: see first fix finding.
- Tests (reviewer Codex + manager): gofmt clean, go vet ./... pass. go test ./... — 183 packages pass, pluginchannel fails intermittently on the new six-failure test (manager: -count=10 reproduced (0,0,2) failures; single runs pass). No web/console-nsh changes in round 2 (5123b0f79..HEAD empty), so nsh check/test.sh skipped. Installs: none. Not checked: live Slack workspace (mocks/local HTTP mock only).

## factory · 2026-12-30 18:25
Fix round 3 built on `factory/FT399-builtin-channel-slack-plugin-and-retire-go-runtime` (head `c8f80d62a`), fixing the round-2 review P1 list at root cause (plan held, no replan):

- Flaky six-failure delivery test made deterministic: delivery is gated (in the test route resolver) while the Socket Mode disconnect/reconnect completes behind the pending queue, and FIFO order is asserted directly from `Observer.OnReply` message IDs/text (exactly once, in inbound order) instead of scanning LLM request texts with firstIndex. Root cause beyond the timing race: with a lease open, the second message could steer-merge into the first's LLM prompt, so both matched index 0; oversized attachment metadata keeps each message its own queued turn with no download overhead on failed retries. Capped-backoff log assertions kept.
- Standalone `morph slack` no longer waits 60s silently on a refused token: channel.js throws the Slack auth error after setting `offline` status, and the new `RunOptions.FailFastOffline` (set only in standalone `pluginscmd.RunChannel`, not managed runtime/integration) makes `pluginchannel.Run` return that error promptly when status is `offline`. Managed runtime keeps offline/reconnecting supervision; transient errors while `connecting` still back off. Regression tests: `TestSlackPluginRefusedTokenStandaloneVsManaged`, `TestMorphSlackFailsFastOnRefusedToken`, and the updated `TestSlackPluginNotConfiguredAndRefused` (refused bot and app tokens).

Decisions: fail-fast is keyed on the `offline` status the plugin sets for auth refusals, not on all run errors, so transient network failures still reconnect on the standalone CLI.
Installs: none.
Tests: coder ran the reconnect test -count=25 twice (50/50), auth tests -count=15, slackcmd/pluginscmd -count=10, pluginchannel -count=10, then gofmt clean + go vet ./... + go test ./... pass. Manager re-ran the reconnect test -count=10 (pass), gofmt -l clean, go vet ./... pass, go test ./... pass. No console-nsh files changed, so nsh check/test not rerun.
Not checked: live Slack workspace (Socket Mode, Block Kit callbacks, real uploads) — local mocks only. Console UI not looked at live (unchanged this round).

## factory · review · 2026-12-30 18:34
head: c8f80d62a51522481336fe07c0500faa948341fc
verdict: fix
fix:
- [P1] internal/channelruntime/pluginchannel/runtime.go:679: with slack.record_untriggered=true (default true, assets/config/config.example.yaml:933 still promises "Record every group message to the shared journal, also those that do not trigger a reply"), an untriggered group message is only appended to in-memory history, never written via core.UntriggeredRecorder, so the shared journal loses it on restart. Native Slack on master called untriggeredRecorder.Record in runtime_state_events.go (runtime_state.go:183-184 constructs it when RecordUntriggered is set); pluginchannel has no recorder at all. Restore the persistent journal write for untriggered group messages on the plugin path (or equivalently remove the documented promise and config behaviour deliberately — default taken: restore, since legacy run settings were kept for the other channels' parity), covering the untriggered-reply group case.
notes:
- [P2] internal/channelruntime/pluginchannel/runtime.go:634: Slack bot messages lose the native per-conversation rate limit (master runtime_state_events.go:158 capped bot messages at 8 per conversation per 10 minutes); the plugin path only marks sender kind, so two bots mentioning each other keep invoking the model. Restore or explicitly drop the cap with a note.
- [P2] internal/channelruntime/pluginchannel/runtime.go:617: Observer.OnInbound runs before task acceptance, so a message whose routing fails six times then succeeds fires the inbound callback seven times; the native runtime called it only after successful enqueue. Embedders may process the same message repeatedly.
- [P2] internal/slacklegacy/legacy.go:198: Console config fallback still surfaces only the two tokens' configured state; effective legacy group_trigger_mode/allowlists/base_url shown as defaults via internal/plugins/config.go snapshots (carried over from round 2).
- [P2] internal/plugins/builtin.go:90: a leftover same-name external channel-slack record still occupies the name in Store.List, so list-dependent surfaces (Console plugin list, morph plugins channel slack) may not find the built-in, though config isolation holds (carried over from round 2).
- [P3] docs/channels/slack.md:91: docs still say slack.serve_listen applies to the Console managed runtime, but managed_runtime.go:692-709 does not pass it (carried over from round 2).
- Round-2 verification (Codex, manager spot-checked): both round-2 P1s resolved — flaky six-failure reconnect test is deterministic (gated delivery, FIFO asserted from Observer.OnReply message IDs/text; reviewer -count=20 and manager -count=5 pass) and standalone morph slack fails fast on refused tokens via FailFastOffline (standalone only; managed/integration keep offline/reconnecting, transient connecting errors still back off). Round-1 P1-1..P1-5 remain fixed.
- Tests (reviewer Codex + manager spot-check): gofmt clean, go vet ./... pass, go test ./... pass (184 packages ok), reconnect test -count=20 pass, refused-token tests -count=3 pass, nsh check pass, web/console-nsh/scripts/test.sh 278 files 0 failed (console changed vs master, so full run despite no round-3 console change). Installs: nsh-extra/TypeScript auto-installed inside the throwaway HOME by the test script only. Not checked: live Slack workspace (Socket Mode, Block Kit callbacks, real uploads, thread UI) — mocks only.

## factory · 2026-12-30 20:09
Fix round 4 built on `factory/FT399-builtin-channel-slack-plugin-and-retire-go-runtime` (head `8b57fbf82`), resolving the round-3 review P1 per owner instruction ("fix the P1 only"):

- Wired persistent untriggered group-message journal recording (`core.UntriggeredRecorder`) into `pluginchannel.Run` whenever `opts.RecordUntriggered` is enabled (`d.RuntimePaths.JournalDir`, falling back to `<StateDir>/journal` if unset), recording unaddressed and emoji-reaction-only human group messages (`text` and/or `has_attachment`) with bare `sender.UserID` alongside in-memory conversation history.
- Updated `core.UntriggeredRecorder.Record` channel validation to accept any valid lowercase plugin channel ID (`[a-z0-9_]{1,32}`, covering `slack`, `telegram`, `discord`, `lark`, `line`, and custom group channel plugins) while rejecting empty/malformed channel IDs.
- Fixed `evaluatePluginGroupTrigger` in `pluginchannel/runtime.go` to check `decision.ReactionHandled` (`return false, true`), preventing accepted emoji-only reactions in `smart`/`talkative` mode from also triggering a full text reply turn and ensuring reacted-only group messages are recorded as untriggered replies.
- Added regression tests `TestUntriggeredRecorderSupportsPluginChannelsAndRejectsInvalidChannel` and `TestSlackPluginRecordsUntriggeredGroupMessagesToJournal` (covering `RecordUntriggered=true` for emoji-reacted-only, attachment-only, and unauthorized-channel exclusion, plus `RecordUntriggered=false`).

Installs: none.
Tests: `go test -count=5 ./internal/channelruntime/core ./internal/channelruntime/pluginchannel -run 'TestUntriggeredRecorder|TestSlackPluginRecordsUntriggeredGroupMessagesToJournal'` (pass), `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` (all 184 packages pass). No `web/console-nsh` files changed.
Not checked: live Slack workspace (verified against local mocks).

## factory · review · 2026-12-30 20:21
head: 8b57fbf82f0f9fa72a5a4a641d98a30824c20668
verdict: fix
fix:
- [P1] internal/plugins/builtin/channel-slack/channel.js:524: in an allowed group, a human message whose first mention targets another user (e.g. `<@UOTHER> please check`, itself or later in the text) returns before host.deliver, so with slack.record_untriggered=true (default true) it is never written via core.UntriggeredRecorder and the shared journal loses it on restart (reviewer reproduced offline: 5 messages acked, only the 2 delivered ones reached the journal path, the 3 other-mention messages were lost; manager verified channel.js:524 against native master runtime_state_events.go:462-486, which records exactly this class before ignoring the reply). The ignore-other-mention rule must stay, but the message must still reach the persistent untriggered journal on the plugin path: e.g. deliver it as a non-triggering group message the Go side records without replying, or an equivalent host path — the invariant is that every untriggered human group message under record_untriggered is journaled, whatever the JS filter decides about replying. Add a regression test covering first-mention-of-other (leading and non-leading) with RecordUntriggered on and off.
notes:
- [P2] internal/channelruntime/pluginchannel/runtime.go:682-690: group plugins without a reactions capability still get a successful no-op reaction callback; since round 4 respects ReactionHandled, smart/talkative models may pick an emoji that is never sent and never fall back to text. Offer emoji choices only when the plugin can actually send reactions (Slack can, so FT399 itself is unaffected).
- [P2] internal/channelruntime/pluginchannel/runtime.go:648: bot messages still lack the native per-conversation cap (master: 8 per conversation per 10 minutes); two bots mentioning each other keep invoking the model (carried over).
- [P2] internal/channelruntime/pluginchannel/runtime.go:632: Observer.OnInbound still runs before task acceptance, so a message delivered after six retries fires the callback seven times (carried over).
- [P2] internal/slacklegacy/legacy.go:198: Console config snapshot still surfaces only the two tokens' configured state; effective legacy group_trigger_mode/allowlists/base_url display as defaults (carried over).
- [P2] internal/plugins/builtin.go:90: a leftover same-name external channel-slack record still occupies the name in Store.List for list-dependent surfaces, though config isolation holds (carried over).
- [P3] docs/channels/slack.md:91: docs still say slack.serve_listen applies to the Console managed runtime, but managed_runtime.go:692-708 does not pass it (carried over).
- Round-3 P1 verification (Codex, manager spot-checked channel.js:524 and runtime.go recorder wiring): partially resolved — recorder init in pluginchannel.Run (JournalDir, falling back to StateDir/journal), recording of untriggered/reaction-only/attachment-only human group messages with bare sender UserID, channel-id validation accepting valid lowercase plugin ids and rejecting empty/malformed, ReactionHandled short-circuit (no duplicate text reply), and the new regression tests all check out; the remaining gap is the JS other-mention early return above, which bypasses recording entirely. Earlier P1s (cross-workspace, built-in config isolation, sender TeamID, relay-only, im:write, deterministic reconnect test, FailFastOffline) spot-checked with no regressions.
- Tests (reviewer Codex; manager spot-checked gofmt/vet/targeted test): gofmt clean, go vet ./... pass, go test ./... pass (184 packages), round-4 tests -count=5 pass, reconnect/refused-token tests -count=5 pass, TestMorphSlackFailsFastOnRefusedToken -count=5 pass. Console not rerun this round (round 4 changed four Go files only; previous round ran nsh check + test.sh 278 files pass). Installs: none. Not checked: live Slack workspace (mocks only).
- round is 4, above max_rounds 3, so the item stays in review/ for the owner to decide (add a note and move it to new/ to fix, per the review rules).

## factory · 2026-12-30 20:26
The owner requested promotion to ready and shipment with all ready items, without a new tag. The round 4 review remains recorded as fix.

## factory · 2026-12-30 21:11
Merged as cd89b2f3eaa947c0b27297bd06d74208d435d156 into master and pushed through de3aa9747. The owner requested no tag. No linked issues or pull requests to close. The feature branch was retained.
The owner approved shipping after the round 4 review. The P1 remains reproducible. With recording enabled, Slack acknowledged four human group messages and journaled two. The two messages that mentioned another user first were skipped. No reply was sent.
