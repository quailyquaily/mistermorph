---
branch: factory/FT392-remove-legacy-agentpair-and-pair-command
round: 1
---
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

## factory · plan · 2026-12-30 01:01
Behaviour: `/pair @Agent` control messages no longer exist on Telegram, Slack or Mixin; `internal/agentpair` is deleted; the `admins` config key is removed everywhere it authorised pair initiators; channel allowlists apply uniformly with no paired-agent bypass. Existing configs carrying `admins:` must not crash.
Design: the pair manager owned the pairing state; deleting the package removes that state owner. Invariants: no Go import of `internal/agentpair` remains; `allowedChatIDs` / `allowedTeams` / `allowedChannels` checks are unchanged apart from the bypass removal; Slack `resolveAgentIdentity` is kept only if non-pair enrichment still uses it.
Scope: `internal/agentpair` and the three channels' `agent_pair*` files and wiring; `admins` from config defaults/settings/tools, the example config, Console config metadata/settings/tests, and docs. Out of scope: WeCom QR pairing and Console remote pairing (different flows, checked for `agentpair`/`admins` use first), and historical journal fixture strings.
Decisions: no migration shim for a leftover `admins:` key — the config system already treats it as an unknown key, probed against the built binary.
Checking: grep for `agentpair`/`admins`; gofmt/vet/test; in `web/console-nsh`, `nsh check` and `web/console-nsh/scripts/test.sh`.

## factory · 2026-12-30 01:16
Built on `factory/FT392-remove-legacy-agentpair-and-pair-command` (round 1, commits `58a8b7422`, `4e9918682`).

Deleted `internal/agentpair/` and `agent_pair.go`/`agent_pair_test.go` in the Telegram, Slack and Mixin channel runtimes; removed pair-manager initialisation, control-message handling, `/pair` dispatch and the paired-agent allowlist bypass. Telegram now checks `len(allowedChatIDs) == 0 || allowedChatIDs[chatID]`; Slack applies `allowedTeams`/`allowedChannels` uniformly and keeps `resolveAgentIdentity` because the later enrichment step still fills `event.UserID` for bot messages; the pairing-only helpers (`sendDirectText`, `postDirectMessage` and their types) are gone. Removed `admins` from `assets/config/config.example.yaml`, `internal/configdefaults`, `internal/configsettings/fields.go`, `internal/configtools` and its test, the Console Administrators settings group and `ADMIN_PLATFORM_OPTIONS`, and the pairing docs (`docs/tools.md`, `docs/channels/{mixin,whatsapp,wechat,bluesky}.md`, vitepress built-in-tools and config-reference). Since `admins` was the only user of the Console `identities` rows mode, that mode (platform-select column, `platforms` prop, fixture row and test) was removed with it. Added allowlist tests in Telegram, Slack and Mixin asserting a paired-agent DM or `/pair` message from a chat off the allowlist triggers no API call.

Decisions: no migration shim for `admins:` in existing configs (unknown key, kept on export, probed via the built binary against both a file config and a database import). Slack bot DMs whose identity lookup fails now take the common warning/error-hook path instead of returning silently, and identity lookup runs after the allowlist check so disallowed chats cause no `bots.info` call. Left in place on purpose: `contacts.PairAgent`/`Paired` (stored data and output field, now no production caller), the unused Mixin `CreateContactConversation` ingress method, WeCom pairing and Console remote pairing. No installs beyond pinned restores.

Tests pass: gofmt check, `go vet ./...` and `go test ./...` (185 packages ok, re-run by the manager), `nsh check` in `web/console-nsh`, and `web/console-nsh/scripts/test.sh` (277 files, 0 failed; one unrelated flake passed on the script's own rerun). Not checked: no live Telegram/Slack/Mixin bot run, the Settings page was not viewed in a browser (the suite covers it), and the vitepress site was not built. Remaining `agentpair`/`admins` grep hits: none; `/pair` remains only in the unrelated WeCom flow, the new allowlist tests, and historical journal fixture strings.

## factory · review · 2026-12-30 01:29
head: 4e991868206980b4869e6dbbf3c4b715246028af
verdict: pass
notes:
- [P2] internal/channelruntime/slack/chat_allowlist_test.go:36: when both team and channel mismatch, a regression checking only one of them would not be caught; the two allowlist dimensions must hold independently. Current implementation is correct.
- [P3] web/console-nsh/lib/core/config-options.js:58: extra blank line at EOF, so `git diff --check` fails.
- Not checked: no live Telegram/Slack/Mixin run. First Console check failed only on a throwaway-HOME environment issue (missing Rust toolchain config) and passed with the existing toolchain; not a branch failure.
Tests: `gofmt -l` clean, `go vet ./...` and `go test ./...` pass (185 packages); `nsh check` in web/console-nsh passes; `web/console-nsh/scripts/test.sh` passes (277 files, 0 failed). Manager spot-checks: no Go import of `internal/agentpair` remains; no pair-manager/`pairedAgent` wiring left in the Telegram, Slack or Mixin runtimes; worktree clean, head unchanged.


## factory · 2026-12-30 08:46
Shipped: merged into master as 2523ce155 (merge commit), tagged v0.3.226, pushed to origin. No linked issue or PR to close. Branch left on origin (ship has no clean step).
