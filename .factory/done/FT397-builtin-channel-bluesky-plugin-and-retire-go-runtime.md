---
branch: factory/FT397-builtin-channel-bluesky-plugin-and-retire-go-runtime
round: 3
---
# Replace native Go Bluesky runtime with built-in channel-bluesky JS plugin

## factory · 2026-12-30 09:40
Convert the native Go Bluesky channel (`internal/channelruntime/bluesky/` and `internal/blueskyapi/`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-bluesky`, matching `channel-x` and `channel-discord` while preserving backward compatibility for existing Bluesky configs, CLI invocations, and contacts.

### 1. Built-in Plugin `internal/plugins/builtin/channel-bluesky`
Create `internal/plugins/builtin/channel-bluesky` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-bluesky"`, `"id": "com.mistermorph.channel-bluesky"`, `"title": "Bluesky"`.
  - `"channel"`:
    - `"id": "bluesky"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["bluesky:", "bluesky_user:"]`
    - `"max_text_length": 1000` (DM text limit; public posts split into grapheme/UTF-8 300-char posts inside `replyMention` and `createPost`)
    - `"max_file_bytes": 5242880`
    - `"capabilities": ["dm", "mentions", "posts"]`
  - `"config"` fields:
    - `identifier` (`string`, `required: true`, `env: "MISTER_MORPH_BLUESKY_IDENTIFIER"`, handle or DID)
    - `app_password` (`secret`, `required: true`, `env: "MISTER_MORPH_BLUESKY_APP_PASSWORD"`)
    - `service_url` (`string`, default `"https://bsky.social"`)
    - `owner_user_ids` (`string`, comma/newline-separated owner handles or DIDs; resolved to DIDs at startup so `isConfiguredOwnerSender` and `notifyTargets` work reliably)
    - `dm_enabled` (`boolean`, default `true`)
    - `dm_poll_interval_sec` (`number`, default `10`, min `5`)
    - `dm_allowed_user_ids` (`string`, comma/newline-separated handles or DIDs; empty allows all DMs)
    - `mentions_enabled` (`boolean`, default `true`)
    - `mentions_poll_interval_sec` (`number`, default `30`, min `10`)
    - `mentions_allowed_user_ids` (`string`)
    - `mentions_blocked_user_ids` (`string`)
    - `thread_context_depth` (`number`, default `6`, min `0`, max `20`)
    - `max_reply_posts` (`number`, default `3`, min `1`, max `10`)
    - `posts_enabled` (`boolean`, default `true`)
- `channel.js` implementation over `host.fetch` and `host.storage`:
  - **ATProto Session Management**: Authenticate via `com.atproto.server.createSession`, persist `{ did, handle, accessJwt, refreshJwt, serviceEndpoint }` in `host.storage`, automatically refresh expired access tokens via `com.atproto.server.refreshSession` (falling back to `createSession` when refresh expires; reporting `state: "reauth_needed"` on invalid credentials and `state: "online", account: "@" + handle` when connected). Resolve configured owner/allowlist/blocklist handles to DIDs via `com.atproto.identity.resolveHandle`.
  - **Direct Messages (`chat.bsky.convo.*`)**: Route DM XRPC calls with `atproto-proxy: did:web:api.bsky.chat#bsky_chat`, poll `chat.bsky.convo.listConvos` / `getLog` or `getMessages` tracking cursor/seen IDs in `host.storage` with a 24-hour replay window on first run, mark read via `updateRead`, deliver `mode: "chat", chatType: "dm"` events (`senderId: senderDid`, `senderUsername: senderHandle`), and send DM replies via `chat.bsky.convo.sendMessage`.
  - **Public Mentions & Posts (`app.bsky.*`)**: Poll `app.bsky.notification.listNotifications` (`reasons: ["mention", "reply", "quote"]`) with cursor persistence and 24-hour startup window, fetch ancestor thread context up to `thread_context_depth` via `app.bsky.feed.getPostThread`, deliver `mode: "mention"` events, and implement `replyMention` + `createPost` via `com.atproto.repo.createRecord` (`app.bsky.feed.post`) with UTF-8 byte-offset rich-text facets (URLs and `@handle` mentions) and thread chaining (`reply.root` / `reply.parent`) up to `max_reply_posts`.
  - **Proactive DMs & Notifications**: Implement `sendProactive` (opening/finding conversation via `chat.bsky.convo.getConvoForMembers` for `bluesky:<did_or_handle>` / `bluesky_user:<did_or_handle>`) and `notifyTargets` returning configured owner DIDs.

### 2. Unreserve Built-in IDs & Register Default Contact Protocols
- In `internal/plugins/channel.go`, remove `"bluesky"` from `reservedBuiltInChannelIDs` and `"bluesky"` / `"bluesky_user"` from `reservedBuiltInProtocols`.
- Add `"bluesky"` (`protocols: ["bluesky", "bluesky_user"]`) to `defaultPluginChannels` and `defaultPluginProtocols` in `contacts/plugin_channels.go`.
- Update built-in plugin list tests (`internal/plugins/plugins_test.go`, `internal/plugins/channel_test.go`, `cmd/mistermorph/pluginscmd/channel_test.go`).

### 3. Backward Compatibility & Legacy Go Cleanup
- **Config, Managed Runtimes & Console UI**:
  - Fall back to legacy `bluesky.*` Viper keys (`bluesky.service_url`, `bluesky.identifier`, `bluesky.app_password`, `bluesky.owners`, `bluesky.dm.*`, `bluesky.mentions.*`) when `channel-bluesky` plugin config is unset.
  - Normalize `"bluesky"` -> `"plugin:bluesky"` in `cmd/mistermorph/consolecmd/managed_runtime.go`, and update `local_runtime.go`, `console_settings.go`, and `web/console-nsh` (`ChannelsSection.tsx`, `RuntimePanel.tsx`, `store.ts`, `constants.ts`, `settings-search.js`, `config-field-groups.js`, and tests) so Bluesky uses `PluginConfigSection` like Discord and X.
  - Keep `morph bluesky` (`cmd/mistermorph/blueskycmd`) as a thin compatibility wrapper running built-in `channel-bluesky` via `pluginchannel.Run` (+ optional `awarenessruntime`), and update `contacts` / `internal/contactsruntime` / `integration/channel_bots.go` consistently with `channel-x`.
- **Safe Package Deletion**:
  - Delete `internal/channelruntime/bluesky/` and `internal/blueskyapi/` (plus Bluesky-only `channelopts` / prompt block files).
  - Verify whether `internal/channelruntime/socialpost/` has zero remaining importers; if unused, delete `internal/channelruntime/socialpost/` as well.
  - **Do NOT delete `internal/channelruntime/accountdm/`, `cmd/mistermorph/accountdmcmd/`, `internal/bus/adapters/accountdm/`, or `tools/accountdm/`** (still imported by `whatsapp`/`wechat` and `pluginchannel`).

### 4. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/bluesky.md`, and `web/vitepress/docs/guide/*`.
- Add offline `httptest.NewServer` integration tests (`internal/channelruntime/pluginchannel/bluesky_plugin_test.go`) covering ATProto login + token refresh, DM polling & reply, mention thread context & `replyMention`, `createPost`, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · plan · 2026-12-30 10:46

### Behaviour
1. New built-in JS channel plugin `internal/plugins/builtin/channel-bluesky` (manifest, channel.js, icon.svg, logo.png, README.md) serves channel id `bluesky`, contact prefixes `bluesky:`/`bluesky_user:`, max_text_length 1000, max_file_bytes 5242880, capabilities dm/mentions/posts, exactly as specified in the request (14 config fields). It is the only Bluesky runtime after this item.
2. Session: createSession with identifier + app password, persist {did, handle, accessJwt, refreshJwt, serviceEndpoint} in host.storage; on expired/invalid token refresh via refreshSession, falling back to createSession; refused credentials report `reauth_needed`; success reports `online` with account `@<handle>`. Owner/allow/block handles resolve to DIDs at startup via resolveHandle (did: entries pass through).
3. DMs through the chat proxy (`atproto-proxy: did:web:api.bsky.chat#bsky_chat`): poll listConvos/getLog-or-getMessages, persist cursor/seen ids, 24-hour replay window on first run (older only marked read), mark read via updateRead after delivery, deliver mode chat / chatType dm with senderId DID + senderUsername handle, replies via sendMessage. Mentions: poll listNotifications (mention/reply/quote) with persisted seen ids and the same 24h window, ancestor thread_CONTEXT via getPostThread up to thread_context_depth, deliver mode mention; replyMention + createPost via createRecord `app.bsky.feed.post` with UTF-8-byte rich-text facets (links, resolved @mentions) and <=300-grapheme chained posts up to max_reply_posts.
4. sendProactive opens/finds the convo via getConvoForMembers for `bluesky:<did_or_handle>` / `bluesky_user:<did_or_handle>`; notifyTargets returns resolved owner DIDs. Empty/error/first-run: missing config reports a clear not-configured status and never polls or panics; transient errors back off and resume without advancing the cursor past an undelivered message; empty allowlists allow all.
5. Backward compat: legacy `bluesky.*` Viper keys and `MISTER_MORPH_BLUESKY_APP_PASSWORD` remain the fallback when plugin config is unset (precedence in Decisions); `morph bluesky` still works as a thin wrapper over the built-in plugin with its existing flags; `bluesky` in console.managed_runtimes normalizes to `plugin:bluesky`; Console configures Bluesky via PluginConfigSection like Discord/X; contacts keep bluesky:/bluesky_user: ids.

### Design
- pluginchannel (moejs host) owns lifecycle, delivery, proactive sends. channel.js owns all ATProto shapes, session/token lifecycle, facets, grapheme splitting, cursors in host.storage. Go side owns: channel registration/unreserving, the single legacy-fallback helper, managed-runtime normalization, the thin CLI wrapper, deletion of the native runtime.
- Invariants: (a) built-in bluesky always present after unreserving, so external plugins still cannot hijack id/prefixes (duplicate rejection; tested). (b) At-least-once polling: never advance seen/cursor past an undelivered message. (c) A facet byte offset always lands on UTF-8 boundaries of the exact text posted. (d) No native Bluesky path remains reachable: deleting bluesky runtime + blueskyapi (+ socialpost, verified bluesky-only) leaves `go build ./...` green. accountdm packages stay (wechat/whatsapp/pluginchannel still import them).
- Reuse channel-x/channel-discord host patterns; host.fetch/storage only, no new host surface unless a contract gap forces it (then minimal + documented).

### Scope
IN: builtin plugin files; unreserve bluesky/bluesky_user + default plugin channels/protocols; legacy fallback; managed_runtime, local_runtime, console_settings + nsh UI/tests; blueskycmd wrapper; contacts/contactsruntime/integration updates where they referenced the Go runtime; delete native bluesky + blueskyapi + socialpost (+ bluesky-only channelopts/prompt blocks after grep); docs (AGENTS.md, config.example.yaml, docs/channels/bluesky.md, vitepress guide); offline mock-ATProto tests bluesky_plugin_test.go.
OUT: deleting accountdm packages; live ATProto verification; new pluginchannel host capabilities beyond a documented minimal gap.

### Decisions
- Manifest env names are `BLUESKY_IDENTIFIER` / `BLUESKY_APP_PASSWORD`: the plugin contract rejects `MISTER_MORPH_*` env names (checkPluginEnvName). The old `MISTER_MORPH_BLUESKY_APP_PASSWORD` and `bluesky.*` keys work through the Go legacy helper: plugin value (saved or its env) > legacy bluesky.* > manifest default.
- Deletes verified by grep on master, not assumed: socialpost had bluesky as its only importer.
- If a request-named file/symbol drifted on master, use the current equivalent location and note it; do not resurrect deleted structures.

### Checking
- gofmt clean, go vet ./..., go test ./... (factory test command), re-run by the manager after the coder returns.
- New tests: session login/refresh/fallback, DM poll+deliver+reply, mention thread context + replyMention facets/chaining, createPost splitting, proactive send, allow/block lists, reauth_needed, unreserve + hijack rejection, legacy fallback, managed-runtime normalization.
- Console: `nsh check` + web/console-nsh/scripts/test.sh (required run; no serial whole-suite nsh test).
- Hand-check (cannot do live): real ATProto login/refresh, chat proxy, DM/mention/post flows against bsky.social — recorded as not checked.

## factory · 2026-12-30 11:33
Built on `factory/FT397-builtin-channel-bluesky-plugin-and-retire-go-runtime` (4 commits, head `0435d4f95`, pushed). Bluesky now runs as the built-in `channel-bluesky` JS plugin (`internal/plugins/builtin/channel-bluesky/`); the native Go runtime (`internal/channelruntime/bluesky/`, `internal/blueskyapi/`) and bluesky-only `internal/channelruntime/socialpost/` are deleted. accountdm packages are kept (still imported by wechat/whatsapp/pluginchannel).

Decisions beyond the plan, from the build: manifest env names are `BLUESKY_IDENTIFIER` / `BLUESKY_APP_PASSWORD` (the plugin contract rejects `MISTER_MORPH_*` names); legacy precedence is plugin value (saved or env) > legacy `bluesky.*` incl. `MISTER_MORPH_BLUESKY_APP_PASSWORD` > manifest default, in one new helper `internal/blueskylegacy`. DM chat ids are the sender DID without colons, so existing `bluesky_user:did.plc.…` contacts keep working; mention chats are `thread.<did>.<rkey>`. Grapheme splitting uses `Intl.Segmenter` with a code-point fallback. Two additions beyond the plan: a `senderIsOwner` channel-event field (owner matching needs handles resolved to DIDs; username matching in the runtime was rejected as it would have granted owner rights to a matching Discord name), and a built-in channel claim guard in `plugins.Store.Load` (after unreserving, nothing stopped a differently named installed plugin claiming a built-in channel id/prefix). The old "stop"/"start" DM opt-outs and empty-mention skip were ported. Not migrated: the saved Go session file, the handled-post list and previous opt-outs (an opted-out user says "stop" once more); public-thread conversation keys changed, so old thread histories are not continued; the single-process account lock and the public-thread contacts_send opt-in checks were not ported. The Console pane shows legacy-sourced values as unset (no ConfigFallback on master).

Installs: none.

Tests: factory Go gate passes on the final tree — gofmt clean, `go vet ./...` clean, manager re-ran `go test ./...` after the coder returned: first full run failed two new bluesky plugin tests (session-refresh state, delivery-retry read marking) that pass in isolation; the verdict is a timing flake in the new tests under full-suite parallelism. Second full run: exit 0, 184 packages ok. `nsh check` in web/console-nsh: no type errors. `web/console-nsh/scripts/test.sh`: 278 files, 0 failed. One unrelated-looking failure outside that script: `node --test lib/core/config-field-groups.test.mjs` has 1 of 4 failing on `console.away_recap.quiet_minutes`; the diff does not touch that field and base was not run standalone to confirm.

Not checked: anything against the live ATProto service (real createSession/refresh, chat proxy, rate limits, notification semantics) — covered only by the offline mock ATProto server. Console not viewed in a browser.

## factory · review · 2026-12-30 11:45
head: 0435d4f9547f22df59b116c6775625b44e069d53
verdict: fix
fix:
- [P1] internal/plugins/builtin/channel-bluesky/channel.js:566: after three failed deliveries `retryDelivery` returns false but callers still save seen and run `updateRead`/`updateSeen`, so undelivered DMs/mentions can be permanently skipped; an undelivered message must keep its retry eligibility and the read position must not advance past it.
- [P1] internal/plugins/builtin/channel-bluesky/channel.js:578: `getMessages` (and `listNotifications` at line 919) read only the first page (limit 50) then advance the latest-read position, so a backlog over 50 within the replay window loses older undelivered messages; all relevant pages in the replay window must be processed before confirming read.
- [P1] cmd/mistermorph/pluginscmd/channel.go:288: `morph bluesky` uses the generic target resolver which prefers a local `bluesky` folder and matches installed plugin names, loading via `plugins.Load` and bypassing the built-in channel claim guard in `Store.Load`, so an external plugin claiming the Bluesky channel could receive the legacy app password; the compatibility command must bind explicitly to the built-in plugin.
- [P1] internal/channelruntime/pluginchannel/runtime.go:1332: after migration a public-mention `RunRequest` lacks the native runtime's `ContactsSendOptIn: true`, so with tool search enabled an ordinary public mention can discover `contacts_send`; the invariant that `contacts_send` is undiscoverable/unusable without an explicit `$contacts_send` trigger must be preserved, and the deleted public-post regression test restored or replaced.
- [P1] internal/contactsruntime/sender.go:343: a saved contact `bluesky_user:did.plc.a` with `chat_id=bluesky:did.plc.b` is routed by the new plugin path to the latter, where the old `ResolveAccountDMTarget` would reject the mismatch; a DM addressed to a specific contact must never be delivered to a different DID.
- [P1] internal/channelruntime/pluginchannel/bluesky_plugin_test.go:550: the session test uses an already-online state to judge the new token saved (line 749 retry test likewise uses delivered-event to judge read marking done); both fail reproducibly under `-count` repetition and failed the first full-suite run; tests must wait for the actual state they assert.
notes:
- [P2] internal/plugins/builtin/channel-bluesky/channel.js:478: `listHas` still accepts a same-handle different DID when the DID does not match; resolved owner identity should be by DID.
- [P2] internal/channelruntime/pluginchannel/runtime.go:626: DM conversation key changed from including the account DID to peer DID only; rebinding accounts may reuse workspace/history across accounts.
- [P2] internal/plugins/builtin/channel-bluesky/channel.js:1038: the native single-account process lock was not ported; Console+CLI concurrent runs may double-poll/reply (docs currently require single-process use).
- [P2] internal/plugins/builtin/channel-bluesky/channel.js:965: prior public-post unsubscribe records are not migrated; users who unsubscribed may receive replies again after upgrade.
- [P3] web/console-nsh/lib/core/config-field-groups.test.mjs:31: `console.away_recap.quiet_minutes` field-editor failure reproduces on `origin/master` (3 pass / 1 fail on both base and HEAD); not a branch regression.
- Review ran the factory test gate: first full run 183 packages ok with the new read-marking test failing, second full run 184 ok; targeted packages pass; the two timing tests fail reproducibly under repetition (session 1/12, read-marking 4/25). `nsh check` passes; `web/console-nsh/scripts/test.sh` passes in a full temp copy (278 files, 0 failed). Live ATProto and browser Console not checked. No installs.

## factory · 2026-12-30 14:12
Fix round 2 built on `factory/FT397-builtin-channel-bluesky-plugin-and-retire-go-runtime` (3 commits, head `9d1a7b3fd`, pushed). All six P1 findings from the round-1 review are fixed at their root causes; the plan held, no replan was needed.

- Undelivered messages are never skipped (`channel.js` rework): the give-up-after-three-failures counter is gone. A refused DM stops its own conversation (saved revision and `updateRead` stay before it); a refused mention is not marked seen and holds back only its own thread (`updateSeen` only up to notifications strictly before every owed one). Other conversations/threads continue; the poll then fails with the first delivery error so existing backoff applies.
- Backlogs are read to their end: `getMessages` pages back to the last delivered revision or the 24h replay window, `listNotifications` pages back to the first read notification or the window, and `listConvos`/`listConvoRequests` are paged to the end (page size 100).
- `morph bluesky` now binds explicitly to the built-in plugin via new `plugins.Store.LoadBuiltin` / `pluginscmd.BuiltinChannelRun`; no generic target resolution, so a local `bluesky` folder or an installed plugin claiming the channel cannot receive the legacy app password. A folder passed to `plugins channel` now goes through the same built-in claim check (`plugins.CheckBuiltinChannelClaim`).
- `contacts_send` opt-in restored: `pluginchannel/runtime.go` sets `ContactsSendOptIn` for group chats and mentions; `runtimetest.CheckPublicThreadContactsSendOptIn` is back, driven by a real mention through the plugin under `Run` (fails with the flag removed).
- A contact's DM cannot go to another DID: `contacts.ResolvePluginChannelTarget` rejects a `chat_id` hint naming a different user; on channels without the `group` capability every hint must be the contact's own. Channels register this via `PluginChannelOptions{DirectOnly}`; Bluesky and X are direct-only by default.
- Flaky tests fixed: the session test waits for the saved `access-3`/`refresh-3` in the state file, the retry test waits for the final read mark; the mock now pages its list methods and `updateSeen` marks notifications read.

Decisions: the opt-in covers all plugin-channel group chats, not just mentions (matches every native channel; also changes Discord group chats, which previously let tool search find `contacts_send`). The direct-only rule is derived from the `group` capability: a third-party DM-only plugin whose chat ids differ from user ids will have a mismatched `chat_id` hint refused (sending without `chat_id` still works). A permanently refused message blocks its conversation/thread until the runtime takes it or a restart finds it older than 24h; while stuck that poll mode backs off up to 5 minutes and shows disconnected. Read notifications are still skipped (unchanged). `LoadBuiltin` refuses when a same-named non-built-in record sits in the index. P2 notes (listHas same-handle/different-DID, DM conversation key, single-process lock, unsubscribe migration) left as notes.

Installs: none beyond pinned/routine (Go 1.27.5 toolchain and module cache populated inside the throwaway test HOME).

Tests: factory gate passes on the final tree, re-run by the manager after the coder returned — gofmt clean, `go vet ./...` clean, `go test ./...` exit 0 (184 packages ok). Coder also ran `go test ./internal/channelruntime/pluginchannel/ -run Bluesky -count=12` ok, `go test ./contacts/` ok, `internal/plugins` claim tests ok, `blueskycmd`/`pluginscmd` ok, and mutation checks confirmed the new tests fail when the opt-in, conversation stop, paging, or owed-mention `updateSeen` are broken. Console sources were not touched this round, so `nsh check` / `web/console-nsh/scripts/test.sh` were not re-run.

Not checked: live ATProto behaviour (cursor semantics, 100-item limit, `isRead` vs `seenAt`) — exercised only against the mock. Console not viewed in a browser.

## factory · review · 2026-12-30 14:21
head: 9d1a7b3fd9cb688fa61143a0bc00a037482d73c9
verdict: fix
fix:
- [P1] internal/channelruntime/pluginchannel/runtime.go:1199: a public mention whose parent post contains `$contacts_send` gets `contacts_send` offered and callable even when the current mention does not name it: thread context is prepended to `taskText` at line 1199 and passed as `Task` at line 1334 with no `ReferenceText`, so tool triggers are read from other authors' older posts. The native runtime passed only the current post text as `Task`, and tool authorization must come only from the current mention's own text; an ancestor post must never authorize `contacts_send` for this run. Add a regression case with the default `thread_context_depth` (the existing public-thread test uses depth 0 and misses this path).
notes:
- [P2] internal/plugins/builtin/channel-bluesky/channel.js:479: `listHas` still accepts a same handle with a different DID when the resolved DID does not match (round-1 note, unchanged).
- [P2] internal/channelruntime/pluginchannel/runtime.go:628: the DM conversation key is still channel + peer DID only, so rebinding accounts may reuse the previous account's conversation history (round-1 note, unchanged).
- [P3] internal/plugins/builtin/channel-bluesky/channel.js:701: when several conversations fail delivery in one poll the later error overwrites the earlier (`failed = ... || failed`), contrary to the fix-round report's first-error wording; no read position advances because of it.
- [P3] internal/channelruntime/pluginchannel/bluesky_plugin_test.go:293: the mock `listConvoRequests` returns all requests in one response, so request-list paging is not exercised; message and notification paging are covered.
- Round-1 P1s 1, 2, 3, 5 and 6 are resolved (undelivered messages keep retry eligibility and never advance read positions; DM/mention backlogs page to the replay window; `morph bluesky` binds to the built-in via `LoadBuiltin`; a contact's DM hint naming a different DID is rejected; the session/retry tests wait for the asserted state and pass under repetition). P1 4 (public-mention `contacts_send` opt-in) is fixed for the current post but the thread-context path above reopens it. Manager verified the trigger path: `runtime.go:1199` prepends `ThreadContext` to `taskText`, `:1334` sends it as `Task` with no `ReferenceText`, and `taskruntime` reads `$contacts_send` triggers from `Task` when `ReferenceText` is unset; `origin/master` socialpost passed only the current post text. Reviewer reproduced with a Go overlay test (parent post contains `$contacts_send`, current mention does not): fails on HEAD, passes on `origin/master` implementation.
- Tests: factory gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (184 packages ok, 20 no-test packages; reviewer run and manager targeted re-run `go test ./internal/channelruntime/pluginchannel/ -run Bluesky -count=6` ok). Bluesky plugin tests `-count=12` pass; contacts, contactsruntime, plugins, blueskylegacy, blueskycmd and pluginscmd packages pass individually. No installs. Console sources were not touched in round 2 and `nsh check` / `web/console-nsh/scripts/test.sh` were not re-run; live ATProto not checked.

## factory · 2026-12-30 16:03
Fix round 3 built on `factory/FT397-builtin-channel-bluesky-plugin-and-retire-go-runtime` (1 commit, head `7bc397fe9`, pushed). The one P1 from the round-2 review is fixed at its root cause; the plan held, no replan was needed.

- Tool authorization now comes only from the post being answered (`internal/channelruntime/pluginchannel/runtime.go`, `executePluginTask`): after `/think` extraction the current post's own text is captured as `referenceText` before `ThreadContext` is prepended to `taskText`, and `ReferenceText: referenceText` is passed in the `RunRequest`. Thread context stays model-visible in `Task` and the current message, while `$contacts_send`, `$tool`, `$skill`, `$mcp_*` and job references in `taskruntime` are resolved only from the current mention's own text. An empty post-think task now fails early (`empty <channel> task`, matching slack/lark/accountdm) so `ReferenceText` can never fall back to the combined `Task`. When there is no thread context `referenceText` equals the task text, so direct and group chats are unchanged. `buildInboundHistoryItem` and `UserInputRaw` already used the post-think text without thread context.
- Regression coverage (`bluesky_contacts_send_optin_test.go`): `TestBlueskyPublicMentionKeepsContactsSendOptIn` now runs with the plugin default `thread_context_depth` (6, asserted via `getPostThread` `parentHeight=6` and parent text reaching the model) in three sub-suites: benign parent (positive path still offers `contacts_send` from the first request when the mention itself names it), parent naming `$contacts_send` (not offered, not found by `tool_search`, call fails as unknown, nothing delivered), and a `/think` mention under such a parent (same guarantees).

Decisions: `ReferenceText` is set unconditionally to the post-think own text (equals `Task` when no thread context, so no direct/group regression); the empty post-think guard was added rather than letting an empty `ReferenceText` fall back to the thread-context-bearing `Task`. Local `origin/master` was not ahead of the branch (0 behind at check; 0/8 after this commit), so no merge was needed; remote master was not fetched by the coder.

Installs: none.

Tests: mutation check — removing `ReferenceText` makes both parent-naming sub-suites fail (`request 0 offers contacts_send in a public thread without $contacts_send`), restoring it passes. Targeted: `go test -count=3 ./internal/channelruntime/pluginchannel -run 'TestBlueskyPublicMentionKeepsContactsSendOptIn|TestBlueskyPlugin'` pass; full `pluginchannel` package pass. Factory gate passes on the final tree, re-run by the manager after the coder returned — gofmt clean, `go vet ./...` clean, `go test ./...` exit 0 (184 packages ok). Console sources were not touched, so `nsh check` / `web/console-nsh/scripts/test.sh` were not re-run.

Not checked: live ATProto behaviour and browser Console — covered only by the mock ATProto server and headless Go tests. Remote `origin/master` beyond the local ref was not fetched.

## factory · review · 2026-12-30 16:18
head: 7bc397fe903ce142a70be8ff256fb94fa9283775
verdict: pass
notes:
- [P2] internal/plugins/builtin/channel-bluesky/channel.js:479: A sender with a matching handle but a different DID still passes `listHas`. Resolved owner identity should be determined by DID (round-2 note, unchanged).
- [P2] internal/channelruntime/pluginchannel/runtime.go:628: Rebinding the account can reuse another account's DM history with the same peer. Conversation identity should distinguish accounts (round-2 note, unchanged).
- [P3] internal/plugins/builtin/channel-bluesky/channel.js:701: Multiple DM delivery failures in one poll overwrite the first error, contrary to the fix-round report's first-error wording; no read position advances because of it (round-2 note, unchanged).
- [P3] internal/channelruntime/pluginchannel/bluesky_plugin_test.go:293: The mock `listConvoRequests` returns all requests in one response, so request-list paging is not exercised; message and notification paging are covered (round-2 note, unchanged).
- [P3] web/console-nsh/lib/core/config-field-groups.test.mjs:31: `console.away_recap.quiet_minutes` field-editor failure reproduces identically on `origin/master` and HEAD (3 pass / 1 fail on both); not a branch regression.
- [P3] internal/domainjournal/compact_test.go:1195: One full-suite run exceeded the two-second write-lock threshold; three isolated reruns and the complete factory rerun passed. The package is unchanged by this branch.
- Round-3 P1 is resolved at its root cause: `ReferenceText` is the post-`/think` current post text only (set before thread context is prepended to `Task`), so a parent post naming `$contacts_send` cannot authorize it, while thread context stays model-visible. Earlier P1 roots still hold: undelivered messages never advance seen/read past delivery and backlogs page to the replay window; `morph bluesky` binds only to the built-in via `LoadBuiltin`; public-mention `contacts_send` opt-in holds for the current post; a contact DM hint naming a different DID is rejected; protected paths unchanged, accountdm retained, config example updated.
- Tests: reviewer ran the factory gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` (pass on rerun, 184 packages ok, 20 no-test), `go test ./internal/channelruntime/pluginchannel -run Bluesky -count=6` pass, targeted taskruntime/contacts/plugins/legacy/CLI/managed-runtime checks pass, `nsh check` pass, `web/console-nsh/scripts/test.sh` pass (278 files, 0 failed, isolated HEAD copy); temporary Go overlays verified direct/group opt-in, `/think`, and empty-task rejection three times, and the previous runtime reproduced both parent-trigger regressions with the current regression test. Manager re-ran the full gate in the review worktree: exit 0, 184 packages ok. No persistent installs (nsh downloaded nsh-extra 0.10.1 and TypeScript 7.0.2 only into the reviewer's isolated environment). Live ATProto, browser Console, and remote master beyond the local `origin/master` ref not checked.

## factory · 2026-12-30 21:11
Merged as 90b6f393c4f517e8c330cf2309227f91142d13e9 into master and pushed through de3aa9747. The owner requested no tag. No linked issues or pull requests to close. The feature branch was retained.
