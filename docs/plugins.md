---
title: Plugins
---

# Plugins

A plugin is a folder that adds skills to the agent and runs commands (hooks) at fixed points of a
conversation. `mistermorph` reads the Claude Code plugin format, so a plugin published for Claude
Code can be installed as it is. Its first use here is [Artideck](#artideck).

A skill only adds instructions. A plugin can also act on its own: its hooks run when a
conversation starts, when a message arrives, around every tool call, and when a reply ends.

## Installing

```bash
mistermorph plugins install Innei/artideck          # a GitHub owner/repo
mistermorph plugins install https://example.com/x.git
mistermorph plugins install ./my-plugin              # a local folder
mistermorph plugins list
mistermorph plugins update <name>
mistermorph plugins disable <name>                   # keep it, stop using it
mistermorph plugins enable <name>
mistermorph plugins remove <name>
```

- A git source is cloned into `file_state_dir/plugins/<name>` (usually `~/.morph/plugins`).
  `update` moves it to the source's latest commit.
- A local folder is linked, not copied: it is read in place, changes to it apply at once, and
  `remove` leaves the folder alone.
- A repository that is a marketplace of several plugins needs `--plugin <name>`; the entry's
  skill list is kept. Only entries kept inside that repository can be installed this way.
- Installed plugins are listed in `file_state_dir/plugins/plugins.json`. A running agent reads it
  again when it changes: conversations use a new or changed plugin from their next message.
- `plugins.enabled: false` in the config turns all plugins off.

**A plugin's hooks are shell commands that run with your user's rights, outside the guard and
outside the bash tool's deny lists.** Install only plugins you trust, as you would any program.

### In the Console

**Settings › Plugins** does the same for the selected agent: the list with a switch per plugin,
`+` to install from a source (and, for a marketplace, the plugin's name in it), and a plugin's
skills, hooks and unused parts with **Update** and **Remove** when it is opened. Each change is
sent as it is made. An agent that is older than this page, or reached through one, answers with an
error there.

The routes behind it are `GET /settings/plugins` and `POST /settings/plugins/install`, `/update`,
`/remove` and `/enable`, on the Console's API and on each runtime's.

### In a conversation

In the Console's chat, the agent can install a plugin from a URL, with the person approving what
it read first. It has two tools for this, in the Console only:

- `plugin_install_preview` takes `source` (an `https` git URL, a github.com link or a GitHub
  `owner/repo`; never a local folder) and, for a marketplace, `plugin`. It fetches the plugin
  into `<state>/plugins/.staging`, pins the commit, and returns the name, version, skills, every
  hook command, the environment it sets and the parts not used. Nothing is installed.
- `plugin_install` takes the preview's `preview_id`, `name`, `source` and `commit`. It always asks
  for approval, whatever the guard's settings. The approval card shows the preview; approving
  installs those very files (no second fetch) and switches the plugin on. A call whose values
  differ from the preview, a preview older than 30 minutes, and a name that is already installed
  are refused, and the card says so and cannot be approved.

A message that names the tools gets them, and that run has no other tools, so the plugin cannot
be installed around the approval:

```text
Install the plugin at https://github.com/owner/repo with $plugin_install_preview and $plugin_install.
```

With `tools.tool_search.enabled`, other messages can find both tools by search. Previews live in
the running process: after a restart, preview again.

Unlike a skill's preview, a plugin's is not reviewed by a model: the card shows the hook commands
as written, and the scripts they call are not shown. Approve a plugin only from a source you trust.

## What is read from a plugin

| Part | Where | Here |
| --- | --- | --- |
| Manifest | `.morph-plugin/plugin.json`, else `.claude-plugin/plugin.json` | `name`, `version`, `description`, `skills`, `hooks`; in the first also `env`. Optional: without either the folder's name is the plugin's. |
| Skills | `skills/<skill>/SKILL.md`, plus the manifest's `skills` paths | Listed with the agent's other skills as `<plugin>:<skill>`. |
| Hooks | `hooks/hooks.json`, plus the manifest's `hooks` | Command hooks for the events below. |
| Commands, agents, MCP servers, monitors, LSP servers, output styles | | Not read. `plugins list` names what a plugin has that is not used. |

### A manifest for morph

A plugin that supports several agents can ship `.morph-plugin/plugin.json` beside its other
manifests. When it is there, morph reads it and does not look at the Claude Code manifest:

```json
{
  "name": "demo",
  "version": "1.0.0",
  "skills": "./skills/",
  "hooks": "./hooks/hooks-morph.json",
  "env": { "DEMO_CONFIG": "${MORPH_PLUGIN_ROOT}/config.json" }
}
```

- `hooks` names a hooks file in the same format as Claude Code's (or holds the hooks inline). When
  it is set, `hooks/hooks.json` is not read, so each agent keeps its own file.
- `env` adds variables to the plugin's hooks and to the commands the agent runs with its shell
  tools. `${MORPH_PLUGIN_ROOT}` and `${MORPH_PLUGIN_DATA}` are filled in. A plugin cannot set
  `PATH`, `HOME`, `LD_*`, or the `MISTERMORPH_*`, `MORPH_PLUGIN_*` and `CLAUDE_*` variables.
- Such a plugin is expected to bring its own tool names; the note that maps Claude Code's tool
  names is added to the prompt only for plugins without this manifest.

Plugins apply to the run that answers the person. Subtasks (`spawn`) and awareness runs do not
get them.

## Hooks

Each hook is a command run with `bash -c` in the conversation's workspace (the home folder
without one). It gets a JSON object on standard input and these variables:

| Variable | Value |
| --- | --- |
| `MORPH_PLUGIN_ROOT`, `MORPH_PLUGIN_DATA`, `MORPH_PROJECT_DIR` | The same three values as the `CLAUDE_*` variables below, under morph's own names: a hook script that serves several agents tells morph apart by them. |
| `CLAUDE_PLUGIN_ROOT` | The plugin's folder. Also replaced where a command writes `${CLAUDE_PLUGIN_ROOT}`. |
| `CLAUDE_PLUGIN_DATA` | A folder the plugin may keep data in (`file_state_dir/plugins/.data/<name>`), kept across updates. |
| `CLAUDE_PROJECT_DIR` | The conversation's workspace. |
| `MISTERMORPH_SESSION_ID` | The conversation's key, such as `console:<topic id>`. |
| `MISTERMORPH_STATE_DIR` | The agent's state folder. |
| `MISTERMORPH_BIN` | The running `mistermorph` program's own path, for a program that calls it back. |

The rest of the environment is the bash tool's (PATH, HOME and a short allowlist), not the
agent's own.

Every input has `session_id` (a UUID that stays the same for the conversation), `cwd`,
`hook_event_name`, `permission_mode` and an empty `transcript_path`: there is no transcript file.

| Event | When | Input | What its output does |
| --- | --- | --- | --- |
| `SessionStart` | The first message of a conversation since the agent started, or since the installed plugins changed. Matcher: `startup`. | `source: "startup"` | Its context is added to the system prompt of every run of the conversation. |
| `UserPromptSubmit` | Each message that starts a run. | `prompt` | Its context is a note placed before the message. A block cannot stop the message here: its reason is given to the model as a note. |
| `PreToolUse` | Before each tool call. Matcher: the tool's name. | `tool_name`, `tool_input`, `tool_use_id` | A block (`exit 2`, `decision: "block"`, or `permissionDecision: "deny"`) refuses the call; the model gets the reason. |
| `PostToolUse`, `PostToolUseFailure` | After each tool call. Matcher: the tool's name. | the same, with `tool_response` or `error` | Context and a block's reason are added to what the model reads as the tool's result. |
| `Stop` | When a run is about to end with its answer. | `stop_hook_active`, `last_assistant_message` | A block keeps the run going with the reason as a message, at most three times per run. |

Other events (`SessionEnd`, `PermissionRequest`, `PreCompact`, ...) never fire.

Output is read as Claude Code reads it: exit 0 with a JSON object (`hookSpecificOutput.additionalContext`,
`decision` and `reason`, `permissionDecision`), or plain text on `SessionStart` and
`UserPromptSubmit`; exit 2 blocks with standard error as the reason; any other exit code is logged
and ignored. `updatedInput`, `continue: false` and `systemMessage` have no effect. Context from one
hook is cut at 32,000 characters.

Hooks of an event run one after another. A hook has 60 seconds (30 on `UserPromptSubmit`) unless
its `timeout` says otherwise; one that runs out is stopped and ignored. A hook with `"async": true`
is started and not waited for.

Tools are named for hooks as plugins know them: `bash` is `Bash`, `read_file` is `Read`,
`write_file` is `Write`, `url_fetch` is `WebFetch`, `web_search` is `WebSearch`, `spawn` is
`Task`. A matcher may use either name. `tool_input` is the tool's own parameters, with
`file_path` added where the tool has `path`.

## What the model is told

With a plugin installed, the system prompt gets a short section: plugin skills are read with
`read_file` where a plugin says "use the Skill tool", how Claude Code's tool names map to the
tools here, each plugin's folder, and that a command whose program must outlive the reply needs
`keep_running: true` (the agent stops what a shell command leaves running when the task ends).

## Messages from a plugin's program

A program a plugin leaves running (a comment watcher, a build monitor) can send a message into
the conversation that started it:

```bash
mistermorph plugins notify "The build failed: see /tmp/build.log"
echo '{"wakeMessage":"...","session":"console:abc"}' | \
  mistermorph plugins notify --text-field wakeMessage --session-field session
```

The conversation is `--session`, else `$MISTERMORPH_SESSION_ID`, which every bash command and hook
of the conversation has. The text arrives as a new message and the agent answers it. On success
the command prints `{"status":"queued","id":"<task id>"}`.

Only Console conversations (the web Console and the desktop app) can take such
messages, and the Console has to be running on the same machine. A conversation that no longer
exists ends the command with `--gone-exit-code` (default 1).

## Artideck

[Artideck](https://github.com/Innei/artideck) gives the agent pages to draw options, documents
and reports on, and you a way to answer on them.

```bash
mistermorph plugins install Innei/artideck                       # the full workflow
mistermorph plugins install Innei/artideck --plugin adeck-lite   # artifacts only
```

Artideck's own tools need Node.js 20.12 or newer; its hooks download their helper program on
first use.

What works:

- Its bootstrap reaches every conversation (the `SessionStart` hook), and its skills are listed as
  `adeck:<skill>`.
- Open selections and unread comment reminders are added to each message (`UserPromptSubmit`).
- Documents the agent edits are checked after the edit and before the reply ends (`PostToolUse`,
  `Stop`).

**Comments delivered while you watch.** Artideck sends a pinned comment to the session that
opened the page through a comment host. With Artideck's morph manifest (`.morph-plugin/`, see
below) that host ships in the plugin and nothing has to be set up: comments arrive on their own in
Console conversations, and in the other channels (Telegram, Slack, ...) they wait for your next
message.

The morph manifest is not in Artideck's repository yet. Until it is, an install reads the Claude
Code manifest, and live comments need the host added by hand, once, in
`~/.config/ryugi/config.json` (create the file, or add the `hosts` key to it):

```json
{
  "hosts": {
    "morph": {
      "env": "MISTERMORPH_SESSION_ID",
      "agent": "Mister Morph",
      "command": [
        "/full/path/to/mistermorph", "plugins", "notify",
        "--text-field", "wakeMessage", "--session-field", "session",
        "--gone-exit-code", "10"
      ]
    }
  }
}
```

Limits:

- Artideck's pages name the agent by its hooks, which speak as Claude Code; the custom host above
  names it "Mister Morph" for comments.
- Its Claude Code monitor (`monitors/monitors.json`) is not started; the custom host replaces it.
