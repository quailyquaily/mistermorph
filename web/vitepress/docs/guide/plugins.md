---
title: Plugins
description: Install plugins that add skills, hooks, roles, scheduled jobs, settings, Console pages, and JavaScript channels.
---

# Plugins

A plugin is a folder that adds skills to the agent and runs commands (hooks) at fixed points of a conversation. Mister Morph reads the Claude Code plugin format, so a plugin published for Claude Code can be installed as it is.

A skill only adds instructions. A plugin can also act on its own, and can bring more:

| Part | What it adds |
| --- | --- |
| Skills | Listed with the agent's other skills as `<plugin>:<skill>` |
| Hooks | Shell commands run when a conversation starts, when a message arrives, around every tool call, and when a reply ends |
| Roles | The plugin's agent files, as one role set for the agent's helpers |
| Jobs | Scheduled jobs the plugin offers; the owner adds the ones they want |
| Settings | Fields the owner fills in under **Settings › Plugins** |
| A page | One HTML page shown in the Console beside a chat |
| Channel | An embedded JavaScript (`moejs`) messaging channel adapter run via `morph plugins channel` or Console |

::: warning
A plugin's hooks are shell commands that run with your user's rights, outside the guard and outside the bash tool's deny lists. Install only plugins you trust, as you would any program.
:::

## Install

```bash
morph plugins install https://github.com/owner/repo      # a git URL
morph plugins install https://example.com/my-plugin.zip  # a .zip archive
morph plugins install ./my-plugin                        # a local folder (linked, not copied)
morph plugins list
morph plugins update <name>
morph plugins disable <name>
morph plugins enable <name>
morph plugins config <name>
morph plugins remove <name>
```

`install` fetches the plugin and shows what it brings before anything is installed: its skills, every shell command its hooks run, what it sets in the environment, its page and the media sources that page declares, any JavaScript channel adapter, and the jobs it offers. It installs only when you answer `y` (`--yes` skips the question; `--replace` replaces an existing plugin of the same name while keeping its data directory).

Hook scripts can inspect JSON event fields on stdin with `"$MISTERMORPH_BIN" plugins field <name>` and post asynchronous notices back to a conversation with `"$MISTERMORPH_BIN" plugins notify`.

A plugin kept in a folder of a repository is named by the link to that folder on GitHub:

```bash
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/showcase
```

### In the Console

**Settings › Plugins** lists the plugins of the selected agent with a switch each, and `+` opens **Add Plugin**:

- **Plugin URL**: a git repository, a GitHub folder link, a `.zip` URL, or a plugin manifest URL.
- **Upload ZIP file**: a `.zip` archive from your device.
- **Load from folder**: a folder on the agent's machine.
- **Drag and drop**: drop a `.zip` file or a plugin's folder on the Plugins section. A ZIP file works in the browser and in the desktop app; a folder works only in the desktop app with its own local agent.

Each way opens the same preview card. Nothing is installed before **Install** is pressed.

In a chat, the agent can also install a plugin from a URL: it previews the plugin, and the install always waits for your approval of that preview.

## The Manifest

A plugin made for Mister Morph has `.morph-plugin/plugin.json`. When it is there, the Claude Code manifest (`.claude-plugin/plugin.json`) is not read.

```json
{
  "name": "demo",
  "title": "Demo",
  "version": "1.0.0",
  "logo": "logo.png",
  "hooks": "./hooks/hooks.json",
  "capabilities": ["voice"],
  "env": { "DEMO_CONFIG": "${MORPH_PLUGIN_ROOT}/config.json" },
  "config": [
    { "key": "api_key", "type": "secret", "label": "API key" }
  ],
  "canvas": { "entry": "canvas/index.html", "actions": [] },
  "jobs": []
}
```

- `${MORPH_PLUGIN_ROOT}` is the plugin's folder and `${MORPH_PLUGIN_DATA}` its data folder, which is kept across updates.
- `logo` is an optional relative POSIX path inside the plugin folder to a static square PNG, WebP, or JPEG image (256×256 to 2048×2048 pixels, at most 2 MiB; no SVG or animated images), shown in Console plugin lists, detail views, install previews, and Canvas headers.
- `capabilities` lists what the plugin asks of the Console: `"voice"` for the voice bridge, `"workspace"` to be told the workspace of the conversation its page is open beside.

Check a folder without installing it:

```bash
morph plugins validate ./my-plugin
```

It prints what the plugin brings and reports as problems what an install would skip quietly: a manifest or hooks file that does not load, a `canvas`, `config` or `jobs` block that does not read, an agent file that is left out, a hook command that names a file the plugin does not have.

## Hooks

Hooks use Claude Code's `hooks.json` format. These events fire:

| Event | When |
| --- | --- |
| `SessionStart` | The first run of a conversation |
| `UserPromptSubmit` | Each message a person sends in a chat |
| `PreToolUse` | Before each tool call; it can refuse the call or rewrite its input |
| `PostToolUse`, `PostToolUseFailure` | After each tool call |
| `Stop` | When a run is about to end with its answer |

- A hook with `"async": true` is started and not waited for.
- Tool hooks also run around the tool calls of the sub-agents a run starts. Their input then has `agent_id` and, when the sub-agent took a role, `agent_type`.
- Scheduled jobs and `/poke` runs fire every event except `UserPromptSubmit`.

## Roles

A plugin's agent files (`agents/<name>.md`, Markdown with frontmatter) become roles for the agent's helpers. All of a plugin's agents together are one role set with the id `plugin:<plugin name>`. Pick it on the Console's Persona page, or in the config:

```yaml
tools:
  agent_role_set: "plugin:legion-13"
```

A role's `tools` line limits the tools a helper with that role may use, and `model_profile` picks its model profile. See [Subagents](/guide/subagents).

## Jobs

A manifest can offer scheduled jobs. Installing a plugin adds none of them: the owner adds the ones they want.

```bash
morph plugins jobs                      # every offer, and whether it was added
morph plugins jobs add legion-13 sweep  # add one
```

An added job is the owner's: it is changed, switched off and deleted like any other job, and an update of the plugin does not touch it.

## Settings

The `config` list declares the fields shown under **Settings › Plugins** and `morph plugins config`. Types: `string`, `text`, `path`, `number`, `boolean`, `select` and `secret`.

- Every hook and page action of the plugin receives each field as `MORPH_PLUGIN_CONFIG_<KEY>`.
- A field that also names an `env` variable sets it in the conversation's shell tools too.
- A `secret` is kept in the system keyring when there is one.

## A Page in the Console

`canvas` claims one HTML file as the plugin's page, shown beside a chat.

- The page runs in a sandbox under a strict content policy: scripts, styles, images and fonts must be inline, and it cannot fetch or open a socket.
- It shows the plugin's `state.json`, which the Console sends when the page opens and again whenever the file changes. The plugin's hooks and its actions write that file.
- A button asks for one of the declared `actions`. An action with a `command` runs that command; one without starts a task in the chat.

### Audio and video from elsewhere

The page may play audio and video from the origins the plugin declares in `canvas.media`: an origin, or `{"config": "<key>"}` for the address a setting holds.

```json
"canvas": {
  "entry": "canvas/index.html",
  "media": ["https://media.example.com", { "config": "service" }]
}
```

`https` to any host; plain `http` only to this computer. The install preview lists the media sources.

### Voice

With the `"voice"` capability and a chat beside it, the page can run voice turns through the Console: `voice_start`, `voice_stop`, `voice_speak`. The page never gets the sound or a token.

- `voice_start` with `"meter": true` only listens: the page gets the level and the pitch, nothing is transcribed and no task starts.
- Where the host tells it (`init.voice.can_pitch`), each `voice` event of a recording carries `pitch` in Hz, or `0` where there is no voiced sound. The browser and the desktop app tell the pitch.

## JavaScript Channel Plugins

A `.morph-plugin/plugin.json` manifest can declare `"channel"` pointing to an embedded QuickJS (`moejs`) channel script (with its own icon, config fields, and optional `"posts"` capability for owner `channel_post` timelines). Discord (`channel-discord`, ID `discord`) and X (`channel-x`, ID `x`) ship built-in; run a channel plugin standalone or inside Console:

```bash
morph plugins channel discord
morph plugins channel x
morph plugins channel ./my-channel-plugin
```

In Console (**Settings › Channels**), built-in and installed channel plugins appear alongside Go channels and can be supervised via `console.managed_runtimes: ["plugin:<channel_id>"]`.

## Config

```yaml
plugins:
  enabled: true   # false turns all plugins off
```

## Reference

This page is an overview. The full reference, with every limit, message and hook field, is [`docs/plugins.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/plugins.md).
