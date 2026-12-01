---
branch: factory/FT224-rename-reset-to-clear
round: 1
---
# Rename `/reset` to `/clear` and expose it in Console and CLI

## lyric · 2026-12-01 09:28
把 /reset 改成 /clear 然后在 console 和 cli 也支持一下。

## factory · plan · 2026-12-01 09:35

### Request

The conversation-clearing slash command is currently `/reset`. Rename it to
`/clear`, make `/clear` work everywhere the command runs today, and expose it
where the Console and the CLI surface commands (composer autocomplete, help
text). "在 console 和 cli 也支持一下" means both surfaces must accept and
advertise `/clear`, not just the chat channels.

### Current state (verified on master 88e34339)

`/reset` is defined and handled in several places; the rename must cover all of
them or the command splits in two:

- Console runtime: `cmd/mistermorph/consolecmd/local_runtime.go`
  - `:2791` `if command == "/reset" { ... }` — the actual clear (resets the
    context checkpoint and `taskRuntime.CoderSessions.Reset`), replying
    `"Session reset."`.
  - `:1673` excludes `/reset` from run steering (like `/init`, `/update`).
- Console composer autocomplete: `/commands` is served from
  `internal/runtimecommands/suggestions.go` via
  `internal/daemonruntime/server_routes_system.go:121` and
  `cmd/mistermorph/consolecmd/runtime_commands.go`. The current list has
  `/help`, `/stop`, `/models*`, `/skills`, `/ctx*`, `/workspace*`, `/think`.
  `/reset` is **not** in it, so it never appears in the composer suggestion
  list today.
- CLI shared chat: `cmd/mistermorph/chatcmd/remote.go`
  - `:134` registers `/reset`, `:416` `isSharedTaskCommand`,
    `:428` local-command switch, `:520-523` empty-topic `/reset` path.
  - `cmd/mistermorph/chatcmd/commands.go:106` registers `/reset`, `:278`
    rendering, `:366` built-in help block.
  - `cmd/mistermorph/chatcmd/repl.go:476`, `remote_history.go:133`,
    `local_topics.go:211` also name `/reset`.
- Chat channels: `internal/channelruntime/{telegram,discord,mixin,accountdm}`
  each register `/reset` and some name it in help/list text
  (e.g. telegram `runtime_owner.go:998,1070`).
- `web/console-nsh/lib/core/chat-message-edit.js:22` comment names `/reset`.

### Behaviour

1. `/clear` is the command name everywhere: it does exactly what `/reset` does
   today (reset the context checkpoint / conversation history and drop the
   coder sessions), with the same reply text.
2. `/reset` stays accepted as an alias with identical behaviour, so existing
   users, scripts and channel habits keep working. It is no longer advertised
   in help or autocomplete (deprecated alias). If the owner prefers a hard
   rename, dropping the alias is a one-line follow-up — the default here is to
   keep it.
3. Console: `/clear` is handled by the console runtime (same code path as the
   current `/reset`) and appears in the composer command suggestions with a
   clear description, e.g. `Clear the conversation history for this topic.`
4. CLI: `/clear` is registered in the shared chat and local chat command
   registries, appears in the built-in help block, and its transcript/output
   rendering shows the success marker as `/reset` does today.
5. All chat channels (telegram, discord, mixin, accountdm) accept `/clear`
   with the same effect and list it in their help text.
6. Nothing else changes: `/init`, `/update`, `/models`, `/skills`, `/ctx`,
   `/workspace`, `/think`, `/stop` keep their names and behaviour.

### Scope

- Change: the command name and its handlers/registrations/help text across
  console runtime, console command suggestions, CLI chat registries and help,
  and channel runtimes; the `chat-message-edit.js` comment.
- Left out: any change to what clearing does (checkpoint reset, coder session
  reset, pending-approval guard), and any new command grammar beyond the rename.

### Decisions

- **Keep `/reset` as an alias** (see Behavior 2). Default taken to avoid
  breaking existing users; flagged for the owner.
- Command descriptions use "Clear" wording, not "Reset".

### Checking

- `go vet ./... && go test ./...` and `gofmt -l .` clean.
- Unit/regression: console runtime handles `/clear` (and still `/reset`) with
  the same checkpoint-reset result; CLI registry resolves `/clear`; a
  suggestions test asserts `/clear` is in `runtimecommands.Suggestions()`.
- Manual: in Console composer, typing `/` lists `/clear`; sending `/clear`
  clears the topic and replies `Session reset.`; in CLI, `/help` lists
  `/clear` and `/clear` clears the session.

## factory · 2026-12-01 12:54

FT224 built in 3 commits on `factory/FT224-rename-reset-to-clear` from `origin/master` (d4039c1d).

### What was built

1. **`3dfdd731` feat(commands): /clear is the name of the command that clears a conversation, /reset still works**
   CLI chat, Console runtime, Telegram, Discord, Mixin and accountdm all accept `/clear`. The effect and reply text are the same. `/reset` is kept as a working alias, no longer advertised.

2. **`da938cfc` feat(console): the composer suggests /clear**
   The composer suggestions list now includes `/clear` ("Clear the conversation history for this topic.").

3. **`40325a90` docs: /clear in place of /reset, with the former name mentioned as still working**
   Docs and guides (en/ja/zh) use `/clear`.

### Decisions

- `/reset` still works as an alias but no longer appears in help, suggestions, or Discord's slash command menu.
- Topics cleared before the rename still hold a `/reset` task, which still ends their history.
- Dated design notes in `docs/feat/` keep `/reset` — they record past work.

### Test result

- `gofmt`, `go vet`, `go test ./...`: all pass (173 packages ok).
- `nsh check`: clean. Two changed library test files pass (15 of 15).
- `scripts/test.sh`: 1 of 218 files fails (`todo-calendar.test.tsx`), which fails the same way on the base commit `d4039c1d` — unrelated to this item.

### Not checked

- Console composer in a live browser (covered by tests).
- CLI `/help` in a terminal (covered by tests).
- Real Telegram, Discord, Mixin or other channel accounts.

## factory · review · 2026-12-01 13:09
head: 40325a90800f45df47163785d4957d82f2921f17
verdict: pass
notes:
- No findings. All 55 changed files cover every required surface: CLI, Console, Telegram, Discord, Mixin, accountdm, docs.
- Go tests, gofmt, go vet all pass (173 packages ok). nsh check clean. Console test suite: 217/218 files pass; the 1 failure (todo-calendar) fails the same way on base — unrelated.

## factory · 2026-12-01 15:01
Shipped in v0.3.159: merged into master as 6771f89f.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check. The Console suite fails only `todo-calendar.test.tsx` (6 of 10), which fails the same way on master before this ship.
