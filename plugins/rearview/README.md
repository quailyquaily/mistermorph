# Rearview

A local diagnostic ledger with nothing private in it. Each turn, and each sub-agent run, leaves one line:

```text
2026-12-28T01:05Z  rv_a1b2c3d4  turn>read>bash!  !
```

Time to the minute (UTC), a random id, the chain of what ran, and the chain's worst mark. The line can be pasted into a bug report as it is: it tells where a run went and where it broke, and nothing about what the run was about.

```bash
morph plugins validate ./plugins/rearview
morph plugins install ./plugins/rearview
```

The page is in the Console's navigation and beside a conversation (composer `+` › **Plugins**).

## What a line is made of

**The chain** holds only words from this list of 25, in the order they were first reached:

`turn` `agent` `coder` `provider` `reference` `bash` `powershell` `read` `edit` `write` `glob` `grep` `task` `skill` `websearch` `webfetch` `url_fetch` `codemode` `image` `todo` `contacts` `job` `mcp` `plugin_tool` `tool`

- The first word is the root: `turn` for a turn of the agent, `coder` for a turn of a coding agent run directly, `agent` for a sub-agent run (from its `SubagentStart` to its `SubagentEnd`). A sub-agent's calls go to its own line, not its parent's; the parent's line has `task` for starting it.
- A built-in tool is one fixed word, under either of the names a hook is given for it (`Bash`/`bash`, `Read`/`read_file`, `Write`/`write_file`, `WebSearch`/`web_search`, `Task`/`spawn`, …). `url_fetch` reaches hooks as `WebFetch`, so it is written `webfetch`; `url_fetch` is written only for a call under that name.
- Every MCP tool (`mcp_…`) is `mcp`, every plugin tool (`plugin_…`) is `plugin_tool`, every `skill_…`, `image_…`, `todo_…`, `contacts_…` and `job_…` tool is its family's word. Which server, plugin, skill or contact is not kept. A sub-agent's role is not kept either: its root is always `agent`.
- `tool` is for the built-in tools with no word of their own (`plan_create`, `channel_post`, `agent_send`, `message_react`, `send_file`, `send_photo`, `send_voice`, `tool_search`, `workspace_use`, `workspace_list`, `memory_search`, `memory_save`, `memory_forget`).
- Any other name is **dropped**: it leaves no trace at all. The lookup is an exact list, so `__proto__`, `constructor` and the like are dropped as any unknown name is.
- The same list is asked on the way out. A line is read from the ledger, shown, counted or frozen only when its time is a minute, its id is an id, its mark is a mark, and its chain is 1 to 25 words that are each in the list. So a `state.json` changed by hand cannot make the page or a frozen text carry `turn>private_name`: the line is left out, and is gone from the file at the next write.
- `provider` is written only when a turn or a sub-agent run ends with an error, as `provider!`.
- `reference` is in the list and nothing writes it yet: no hook event stands for it.

**The marks**, from best to worst:

| Mark | In the chain | Means |
| --- | --- | --- |
| `✓` | no suffix | a call of this tool returned without an error |
| `?` | `word?` | not confirmed: no result came, the run was cancelled, waits for an answer, or was still open after 60 minutes |
| `!` | `word!` | failed |

A mark only gets worse. A tool that failed and then worked stays `bash!`; one that worked and was then left without a result becomes `bash?`. The last column is the worst mark of the chain.

How a chain closes:

| End | What is written |
| --- | --- |
| Done, and tools were used | the chain as it stands |
| Done, and nothing was used | `turn?`: nothing was confirmed |
| Waiting (approval or question), or cancelled | the root gets `?` |
| Error | `provider!` is added |
| Open for more than 60 minutes | the root gets `?` (a `!` stays). Checked each time any hook of the plugin runs |

## What is kept, and what never is

Kept, per entry: `i` (random id), `t` (the minute the entry was written), `c` (the chain), `m` (the mark), and `x.session` when the conversation is a Console topic the page can open. A closed entry is in the ledger and nowhere else: **Clear** leaves no copy of it.

While a chain is open, and only then, the hooks' store holds its id, its words so far, the millisecond it began (to find it stale after 60 minutes, and to drop it if the ledger is cleared meanwhile) and its Console session. When the chain closes all of that leaves the store; of the times, only the closing minute goes on, in the entry.

Never read into anything kept: prompts, replies, file paths, commands, tool inputs and outputs, error messages, the names of MCP servers, plugins, skills and roles, user names, contact ids, conversation ids of chat channels. The hooks read from an event only its name, the tool's name (to map it to a word), the outcome, the engine, and the session and agent ids, which serve only to tell open chains apart and are kept as salted hashes while a chain is open, never in the ledger.

Nothing is sent anywhere: the module makes no network call, and the page runs under the Console's canvas policy (`connect-src 'none'`). The hooks add nothing to what the agent reads: they answer nothing on every event, and `SessionStart` is not listened to.

`x.session` today: a hook's `session_id` is `console:<topic_id>` only on Console Direct Coder topics; for other conversations it is a UUID the Console cannot open, so those rows have no session and are not links.

## Where it is kept

A plugin's JavaScript has no file access, only `host.storage` and `host.canvas`. So the two files of the design are these records, and **no `ledger.jsonl` or `frozen/*.txt` file is written**:

| In the design | Where it is | Shape |
| --- | --- | --- |
| `ledger.jsonl` | `<MORPH_PLUGIN_DATA>/state.json` (`host.canvas`), which hooks and the page's actions both read | `rows`: the public lines, oldest first. `sx` and `sessions`: for row *n*, `sessions[sx[n]]` is its `x.session` (`sx[n]` 0: none). `seq`: how many entries were added since the last clear, which goes on counting when the oldest rows are dropped. `total`, `by_mark`, `cap` |
| `frozen/rearview-<YYYYMMDD-HHMM>.txt` | `frozen` in the same `state.json` | `name` (that file name), `at`, `count`, `total`, `partial`, `text` (the exact text) |
| Open chains | `<MORPH_PLUGIN_DATA>/js_hooks_state.json` (`host.storage`), key `rearview` | `salt` and `open`: the chains not yet closed. Nothing of a closed one |

Limits that follow from this:

- `state.json` holds 1 MB. The ledger keeps `ledger_cap` entries or what fits in 1,000,000 bytes, whichever is less, dropping the oldest. A typical line is about 60 bytes, so 10,000 entries fit; lines with long chains can bring the count down.
- Entries are dropped in one place only: when an entry is added. No action of the page but `clear` removes an entry, however full the file is. For that, adding an entry leaves 512 bytes free under the 1,000,000, which is the room a filter, an acknowledgement and the head of a frozen text take.
- A frozen text shares that file with the ledger, and a freeze removes nothing to make room: when all lines do not fit beside the ledger, the newest that fit are frozen and the page says so (`partial`); when not one fits, the frozen text is empty and still says so. When a new entry needs the room, the frozen text is let go before any entry is (the page keeps showing the one it has open).
- Hooks of calls that run at the same moment each read and write these files with no lock between them, so one of two writes made in the same instant can be lost. A lost tool result leaves a `?`. A lost entry stays lost: nothing keeps a second copy of a closed entry to put it back from, because such a copy would outlive `clear` (an earlier version kept the last 16 in the hooks' store, with their times to the millisecond; a store written by it is rewritten without them by the next hook).
- The stale check runs with the hooks. An open chain is closed after 60 minutes the next time anything runs, not on a timer.

## The page's actions

All four run in-process (`hooks.js`, `onAction`), without a prompt, a shell or a model call.

| Action | Arguments | Does |
| --- | --- | --- |
| `filter` | `mark`: `ok`, `unconfirmed`, `failed` or `""`; `waypoint`: a word of the list | Records the filter and how many entries pass it (`view`). A word outside the list is ignored. Changes no entry |
| `freeze` | none | Writes the ledger's four public columns, a line an entry (`t  i  c  m`, two spaces between), to `frozen`. No session is in it. The page shows the text and copies it. Changes no entry; always leaves a `frozen`, with an empty `text` when the ledger is empty or no line fits |
| `ack_milestone` | none | Notes that you have looked: a count, the minute, the ledger's size (`total`) and its `seq` then. The page shows how many entries came since as the ledger's `seq` less the acknowledgement's, which stays right when the ledger is at its cap. Changes no entry and no mark |
| `clear` | none | Empties the ledger, the frozen text, the filter and the acknowledgement, and sets `seq` back to 0. Chains open at that moment are dropped when they close. The page asks for a second press |

## Setting

| Key | Default | |
| --- | --- | --- |
| `ledger_cap` | `10000` | Entries kept before the oldest are dropped (100 to 10000) |

## Tests

`internal/plugins/rearview_test.go` installs this folder and drives its hooks and actions as a conversation would, and runs the module's functions in the plugin runtime: `go test ./internal/plugins/ -run Rearview`.
