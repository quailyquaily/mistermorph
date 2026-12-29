# Remove legacy /pair command, admins pairing config, and internal/agentpair

## factory · 2026-12-30 00:48
Retire the legacy chat-based `/pair @Agent` protocol and delete `internal/agentpair` across all channels (`telegram`, `slack`, and `mixin`). Cross-agent messaging has been superseded by `agentlink` (`mm:` endpoints) and `agent_send`.

### 1. Remove `internal/agentpair` and Channel `/pair` Wiring
- Delete the entire `internal/agentpair/` package (`admins.go`, `manager.go`, `protocol.go`, and their `*_test.go` files).
- **Telegram (`internal/channelruntime/telegram/`)**:
  - Delete `agent_pair.go` and `agent_pair_test.go`.
  - Remove `pairManager` initialization, `agentpair.IsControlMessage` handling, `/pair` command dispatch, and the `pairedAgent` DM allowlist bypass from `runtime_owner.go` and `runtime_state.go` (`allowed_chat_ids` applies uniformly: empty allows all chats, otherwise `allowedChatIDs[chatID]`).
- **Slack (`internal/channelruntime/slack/`)**:
  - Delete `agent_pair.go` and `agent_pair_test.go`.
  - Remove `pairManager` initialization, `agentpair.IsControlMessage` handling, `/pair` command dispatch, and the `pairedAgent` DM allowlist bypass from `runtime.go`, `runtime_state.go`, and `runtime_state_events.go` (keep `resolveAgentIdentity` if still used to enrich `event.UserID` for bot messages in allowed workspaces/channels, while applying `allowedTeams` and `allowedChannels` uniformly).
- **Mixin (`internal/channelruntime/mixin/`)**:
  - Delete `agent_pair.go` and `agent_pair_test.go`.
  - Remove `pairManager` initialization, `agentpair.IsControlMessage` handling, and `/pair` command handling from `runtime.go`.

### 2. Clean Up `admins` Pairing Config, UI Metadata, and Documentation
- Remove the `admins` configuration key (which existed solely to authorize `/pair` initiators) from:
  - `assets/config/config.example.yaml` (including comments mentioning `admins` for agent pairing).
  - `internal/configdefaults/defaults.go`, `internal/configsettings/fields.go`, `internal/configtools/catalog.go`, `internal/configtools/policy.go`, and `internal/configtools/set_test.go`.
  - `web/console-nsh/lib/core/config-field-groups.js`, `web/console-nsh/lib/core/config-options.js`, and any settings UI/i18n/test files referencing `admins` or `/pair` (leave unrelated `internal/domainjournal/search_test.go` historical event fixture strings untouched if they only test generic journal search).
  - Documentation in `docs/` (`docs/tools.md`, `docs/channels/{bluesky,mixin,wechat,whatsapp,slack,telegram}.md`, etc.) and `web/vitepress/docs/` where `admins:` or `/pair` was documented for agent pairing.

### 3. Verification
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.
- In `web/console-nsh`, run `nsh check` and `web/console-nsh/scripts/test.sh`.
