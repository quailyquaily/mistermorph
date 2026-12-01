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
