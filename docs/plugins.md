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
mistermorph plugins install https://github.com/Innei/artideck   # a git URL
mistermorph plugins install https://example.com/my-plugin.zip   # a remote .zip archive
mistermorph plugins install https://example.com/my-plugin/      # an HTTP(S) manifest directory URL
mistermorph plugins install ./my-plugin.zip                     # a local .zip archive
mistermorph plugins install ./my-plugin                         # a local folder
mistermorph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/fact-check
mistermorph plugins list
mistermorph plugins update <name>
mistermorph plugins disable <name>                   # keep it, stop using it
mistermorph plugins enable <name>
mistermorph plugins config <name>                    # view or edit plugin settings
mistermorph plugins remove <name>
```

- **Git URLs** are cloned into `file_state_dir/plugins/<name>` (usually `~/.morph/plugins`).
  `update` moves a git plugin to its source's latest commit.
- A git source is always taken at the newest commit of its default branch: there is no option
  for a tag, a branch or a commit. To stay on one version, check it out yourself and install
  that folder; `update` leaves a linked folder alone.
- If `git` is not installed in `PATH` and the source is an HTTPS `github.com/<owner>/<repo>` or
  `github.com/<owner>/<repo>/tree/<ref>/<folder>` link, `mistermorph` falls back to downloading
  GitHub's HTTPS `.zip` archive for `<ref>` (or `HEAD`) and extracting the folder without `git`.
- **`.zip` archives** (local paths, `file://` URLs, HTTP(S) URLs ending in `.zip`, or HTTP(S) URLs
  answering with `Content-Type: application/zip` / `application/x-zip-compressed` or `PK\x03\x04`
  bytes) are extracted in pure Go into `file_state_dir/plugins/<name>` (`linked: false`). If all
  entries live inside a single top-level wrapper folder and the archive root has no manifest,
  skills or hooks, that wrapper folder is unwrapped automatically. Safety limits reject path
  traversal (`..`), absolute paths, symlinks, special device files, archives over 32 MiB, total
  extracted output over 64 MiB, and archives with more than 500 entries. `.sh` files and entries
  with owner-executable permission bits are extracted with mode `0700`; other files use `0600`.
  `update` re-fetches remote (or local) `.zip` sources and replaces the installed files in place.
- **HTTP(S) manifest / directory URLs** work without `git` or packaging a `.zip`: pass either a
  direct URL to `.../.morph-plugin/plugin.json` or a base directory URL `<base>` where
  `<base>/.morph-plugin/plugin.json` answers HTTP 200 with a valid JSON manifest. The manifest must
  declare a non-empty `"files"` list of relative POSIX file paths; `mistermorph` downloads the
  manifest and every listed file relative to `<base>` (enforcing the 64 MiB / 500-file limits and
  `0700` on `.sh` files). `update` re-fetches from the stored base URL.
- **Local folders** are linked, not copied: they are read in place, changes to them apply at once,
  and `remove` leaves the folder alone. Home-relative paths (`~/...`) and `file://` URLs are
  accepted alongside absolute and relative paths.
- Installing a plugin whose name is already installed offers to replace it in place (keeping its
  data folder `file_state_dir/plugins/.data/<name>`), including when switching between a local
  folder, archive, HTTP manifest, and git URL (`--yes` or `--replace` skips the question; built-in
  plugins cannot be replaced).
- A Claude Code marketplace file (`.claude-plugin/marketplace.json`) is not read: there is no list
  of plugins to pick one from by name.
- A plugin kept in a folder of a repository is named by the link to that folder on GitHub
  (`https://github.com/<owner>/<repo>/tree/<branch>/<folder>`). The repository is cloned and the
  plugin read from the folder (or downloaded as a GitHub `.zip` archive when `git` is unavailable).
  A repository or folder with no manifest, no skills and no hooks is refused.
- `install` fetches the plugin and reads its manifest first (`.morph-plugin/plugin.json`, else
  `.claude-plugin/plugin.json`), then shows it: name, version, description, where it comes from,
  its skills, every shell command its hooks run and what it sets in the environment. For non-git
  sources (`.zip`, HTTP manifest, uploaded archive), the preview pins a deterministic `sha256:<hex>`
  digest over the staged files so approval installs those exact bytes. It installs only when you
  answer `y`. `--yes` skips the question; without a terminal to ask on, `install` refuses unless
  `--yes` is given.
- Installed plugins are listed in `file_state_dir/plugins/plugins.json`. A running agent reads it
  again when it changes: conversations use a new or changed plugin from their next message. It
  also reads a linked folder again when its manifest, its hooks file or its skills change.
- Every change of that list (install, update, enable, disable, remove; from the CLI, the Console
  or a conversation) is made while holding a lock file beside it, so changes made at the same
  time are all kept. An update does not hold it while it fetches.
- A plugin cannot be named `plugins.json` or start with a dot: those names are the store's own.
- `plugins.enabled: false` in the config turns all plugins off.

**A plugin's hooks are shell commands that run with your user's rights, outside the guard and
outside the bash tool's deny lists, and its `PreToolUse` hooks can rewrite tool call inputs before
they are checked and run.** Install only plugins you trust, as you would any program.

### Built-in plugins

No plugins come pre-installed by default. If a build embeds folders under
`internal/plugins/builtin/`, each is listed with `built in` as its source (unpacked to
`file_state_dir/plugins/.builtin` when `bash` is available) and can be switched off, but not
updated or removed.

### Plugins in this repository

The repository's `plugins/` folder keeps example plugins, small enough to read quickly and meant to
be installed on demand or copied from. None of them are installed by default:

```bash
mistermorph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/achievements
```

| Plugin | What it does |
| --- | --- |
| `achievements` | Counts what happens in your conversations and unlocks badges (your first message, a late night, seven days running, ...). The agent tells you when you earn one (switch off its `announce` setting in **Settings › Plugins** to keep collecting badges silently); ask it for your achievements to see them all. There are 64; one you have not earned yet is a secret, and the agent is not told what it is either. It has a [page](#a-page-in-the-console): a wall of paper medals you move by dragging, where pressing a medal brings it forward to be turned by hand, and one not yet earned is only its outline. The page shows and does nothing else: it declares no action. Its counts are plain text files in `file_state_dir/plugins/.data/achievements`. |
| `fact-check` | When an answer states two or more figures (years, percentages, amounts) and the agent used no tool in that reply, the answer goes back once: check them or say which are unsure. Figures the person wrote themselves do not count. |
| `daily-mood` | Gives the agent a mood for the day on top of its persona: the same in every conversation of a day, another one tomorrow. |
| `take-care` | Tells the agent when it is between 1 and 5 at night on its machine, or when you have been talking for three hours without a pause, so it can suggest a break. Once a night, once a stretch. |

### In the Console

**Settings › Plugins** manages plugins for the selected agent: a list with a switch per plugin,
`+` to install (or upgrade an existing plugin in place, keeping its data), and a plugin's skills,
hooks, configuration and unused parts with **Update** and **Remove** when opened.

The **Add Plugin** drawer separates remote URLs from local loading:

- **Plugin URL** accepts a Git repository, GitHub folder link, `.zip` archive URL, or HTTP(S)
  plugin manifest/directory URL. Pressing Enter or **Preview** fetches the plugin and shows its
  preview card (including every hook command) before installing.
- **Upload ZIP file** picks a local `.zip` archive on your device, uploads it to
  `POST /settings/plugins/preview-archive` (up to 32 MiB), and opens the preview card directly.
  Installed uploads are stored with `kind: "archive"` and do not show **Update** because they have
  no remote source URL.
- **Load from folder** opens the folder picker on the agent's machine and previews the chosen
  directory directly (installing it as a linked folder).

Choosing **Update** on an installed git, remote `.zip`, or HTTP manifest plugin previews the new
version and its hooks before replacing it. A plugin that has a [page](#a-page-in-the-console)
names it there, with **Open** to preview it. Each change is sent as it is made. An agent that is
older than this page, or reached through one, answers with an error there.

The routes behind it are `GET /settings/plugins`, `POST /settings/plugins/preview` (a `source`, or
`name` to preview an update of an installed updatable plugin; answers with the preview),
`POST /settings/plugins/preview-archive` (accepts `multipart/form-data` with file field `"file"` or
a raw `application/zip` body up to 32 MiB and answers `{"ok": true, "preview": ...}`),
`/install` (a preview's `preview_id`, `name`, `source` and `commit`, plus optional `replace` and
`keep_enabled`: nothing is installed from a source alone), `/update`, `/remove`, `/enable` and
`/config` (`{"name", "values"?, "secrets"?, "unset"?}`), and for a plugin's page
`GET /settings/plugins/canvas` and `/canvas/state` and `POST /settings/plugins/canvas/action`, on
the Console's API and on each runtime's.

### In a conversation

In the Console's chat, the agent can install a plugin from a URL, with the person approving what
it read first. It has two tools for this, in the Console only:

- `plugin_install_preview` takes `source` (an `https://` git URL, GitHub repository or folder link,
  `https://` `.zip` URL, or `https://` plugin manifest/directory URL; never a local path or plain
  `http://` URL, and private/loopback/link-local/CGNAT/internal targets are blocked on every
  connection and redirect hop). It fetches the plugin into `<state>/plugins/.staging`, pins the
  commit (or `sha256:<hex>` digest for non-git sources), and returns the name, version, skills,
  every hook command, the environment it sets, any canvas page and capabilities it claims, and the
  parts not used. Nothing is installed.
- `plugin_install` takes the preview's `preview_id`, `name`, `source` and `commit`, plus optional
  `replace: true` when upgrading an already installed plugin (keeping its data). It always asks
  for approval, whatever the guard's settings. The approval card shows the preview; approving
  installs those very files (no second fetch) and switches the plugin on. A call whose values
  differ from the preview, a preview older than 30 minutes, a built-in plugin name, and a name that
  is already installed without `replace: true` are refused, and the card says so and cannot be
  approved.

A message that names the tools gets them, and that run has no other tools, so the plugin cannot
be installed around the approval:

```text
Install the plugin at https://github.com/owner/repo with $plugin_install_preview and $plugin_install.
```

```mermaid
sequenceDiagram
    autonumber
    participant U as Person
    participant C as Console
    participant A as Agent
    participant S as Plugin store<br/>(file_state_dir/plugins)
    participant G as Git source<br/>(https)

    U->>C: message naming $plugin_install_preview and $plugin_install
    C->>A: task (only the install tools)
    A->>S: plugin_install_preview {source}
    S->>G: clone, pin the commit
    S-->>A: preview: name, commit, skills, hook commands, env (kept in .staging)
    A->>A: plugin_install {preview_id, name, source, commit}, approval forced
    A-->>C: approval request with the preview
    C-->>U: card: source, skills, every hook command
    U->>C: Approve
    C->>A: approved
    A->>S: install the staged files (no second fetch)
    S-->>A: installed, switched on
    A-->>U: outcome
```

With `tools.tool_search.enabled`, other messages can find both tools by search. Previews live in
the running process: after a restart, preview again.

Unlike a skill's preview, a plugin's is not reviewed by a model: the card shows the hook commands
as written, and the scripts they call are not shown. Approve a plugin only from a source you trust.

## What is read from a plugin

| Part | Where | Here |
| --- | --- | --- |
| Manifest | `.morph-plugin/plugin.json`, else `.claude-plugin/plugin.json` | `name`, `version`, `description`, `skills`, `hooks`; in the first also `env`, `config` and `canvas`. Optional: without either the folder's name is the plugin's. |
| Configuration | The `config` list in `.morph-plugin/plugin.json` | User settings shown in **Settings › Plugins** and `mistermorph plugins config`. See [Plugin configuration](#plugin-configuration). |
| Skills | `skills/<skill>/SKILL.md`, plus the manifest's `skills` paths | Listed with the agent's other skills as `<plugin>:<skill>`. |
| Hooks | `hooks/hooks.json`, plus the manifest's `hooks` | Command hooks for the events below. |
| Page | The file the morph manifest's `canvas` names | Shown in the Console beside a chat. See [A page in the Console](#a-page-in-the-console). |
| Commands, agents, MCP servers, monitors, LSP servers, output styles | | Not read. `plugins list` names what a plugin has that is not used. |

### A manifest for morph

A plugin that supports several agents can ship `.morph-plugin/plugin.json` beside its other
manifests. When it is there, morph reads it and does not look at the Claude Code manifest:

```json
{
  "name": "demo",
  "version": "1.0.0",
  "files": [
    "hooks/hooks-morph.json",
    "hooks/run.sh",
    "skills/greet/SKILL.md",
    "canvas/index.html"
  ],
  "capabilities": ["voice"],
  "skills": "./skills/",
  "hooks": "./hooks/hooks-morph.json",
  "env": { "DEMO_CONFIG": "${MORPH_PLUGIN_ROOT}/config.json" },
  "canvas": { "entry": "canvas/index.html", "title": "Demo", "actions": [] }
}
```

- `files` is an optional list of relative POSIX file paths inside the plugin root. Entries must not
  be empty, start with `/`, contain `\`, `.` or `..` segments, control characters, duplicates, or
  `.git/...` paths. Whenever a native manifest declares `files`, `mistermorph` verifies during
  loading that every listed file exists as a regular file inside the plugin root; HTTP-hosted
  plugin directories require a non-empty `files` array so the installer knows which files to fetch.
- `capabilities` is an optional list of host bridges and context permissions the plugin requests at
  the plugin root (legacy `canvas.capabilities` is still accepted for compatibility and merged into
  the plugin's `capabilities`). A plugin gets only what it declares, and the install preview and
  **Settings › Plugins** list what that is. Two are supported:
  - `"voice"`: when declared and the plugin's page is open on a conversation, the Console proxies
    button-driven voice turns (host microphone recording, `/voice/transcribe`, task submission,
    and streaming `/voice/speech` playback with real-time level events) over the web view's
    message bridge without exposing tokens or network access to the page.
  - `"workspace"`: the plugin's page and its actions' commands are told the workspace of the
    conversation the page is open beside (see **Workspace context** below). A plugin that does
    not declare it is told nothing about workspaces.
- `hooks` names a hooks file in the same format as Claude Code's (or holds the hooks inline). When
  it is set, `hooks/hooks.json` is not read, so each agent keeps its own file.
- `env` adds variables to the plugin's hooks and to the commands the agent runs with its shell
  tools. `${MORPH_PLUGIN_ROOT}` and `${MORPH_PLUGIN_DATA}` are filled in. A plugin cannot set
  `PATH`, `HOME`, `LD_*`, or the `MISTERMORPH_*`, `MORPH_PLUGIN_*`, `MORPH_CANVAS_*` and `CLAUDE_*` variables.
- `config` declares user-editable settings (up to 32 fields): see [Plugin configuration](#plugin-configuration).
- `canvas` claims the plugin's page: see [A page in the Console](#a-page-in-the-console).
- Such a plugin is expected to bring its own tool names; the note that maps Claude Code's tool
  names is added to the prompt only for plugins without this manifest.

### Plugin configuration

A native manifest can declare a `config` array of settings that the person fills in under
**Settings › Plugins** (or via `mistermorph plugins config <name> set <key>=<value>`):

```json
"config": [
  {
    "key": "target_language",
    "type": "select",
    "label": "Target language",
    "default": "ja",
    "required": true,
    "options": [{ "value": "ja", "label": "Japanese" }, { "value": "en", "label": "English" }],
    "env": "LINGO_TARGET_LANG"
  },
  { "key": "max_seconds", "type": "number", "default": 180, "min": 60, "max": 600, "integer": true },
  { "key": "strict_mode", "type": "boolean", "default": false },
  { "key": "vocab_dir", "type": "path", "default": "~/vocab" },
  { "key": "api_key", "type": "secret", "label": "Dictionary API Key", "required": true, "env": "LINGO_API_KEY" }
]
```

- **Supported types (`type`)**:
  - `string` (single-line text), `text` (multi-line text), `path` (folder path on the agent's machine, `~` expanded at runtime, with a folder picker in the Console).
  - `number` (optional `min`, `max`, `integer`, `default`).
  - `boolean` (`default`: `true` or `false`).
  - `select` (non-empty `options: [{"value", "label"}]`, optional `default`).
  - `secret` (sensitive credential; cannot declare a `default`).
- **Where values and secrets live**:
  - Configuration is stored in `file_state_dir/plugins/.config/<plugin>.json` (mode `0600`), separate from `MORPH_PLUGIN_DATA` so Canvas `state.json` and plugin files do not touch it. It is kept across plugin updates/replacements and deleted when the plugin is removed.
  - `secret` fields use Mister Morph's secret store (`internal/secref`): when the system keyring (macOS Keychain, Windows Credential Manager, Linux Secret Service) is available, the secret is kept there and the JSON file holds only an opaque `${secret:...}` reference (cleaned up automatically when replaced, cleared or removed). `${ENV_VAR}` and `${aws-sm:...}` references are resolved dynamically, and headless hosts without a keyring fall back to the `0600` file. `GET /settings/plugins` and the Canvas never receive secret values, only `{ "configured": true, "source": "os" | "env" | "aws-sm" | "file" }`.
- **How plugin commands read them**:
  - Every hook and every Canvas action `command` of the plugin receives `MORPH_PLUGIN_CONFIG_<UPPER_KEY>=<value>` for each configured field (or its `default`).
  - Any field that also declares `"env": "<VAR_NAME>"` (subject to the same reserved-variable rules as top-level `env`) sets `<VAR_NAME>` both in the plugin's hooks/Canvas commands and in the conversation's shell tools (`bash`), so helper scripts invoked by a plugin's skills can read it without exposing secrets in prompts.
  - Saving a plugin's configuration refreshes the plugin runtime stamp so active conversations re-run `SessionStart` hooks with the new values on their next message.

Plugin hooks and skills vary by run kind (`MISTERMORPH_RUN_SOURCE`):

- **Interactive chat (`chat`)**: full plugin skills, tool `env`, and all hook events (`SessionStart` with `source: "startup"`, `UserPromptSubmit`, `PreToolUse`, `PostToolUse` / `PostToolUseFailure`, `Stop`).
- **Scheduled jobs (`cron`) and `/poke` runs (`poke`)**: enabled plugins' skills (`$<plugin>:<skill>`), tool `env`, and `SessionStart` (`source: "cron"` or `"poke"` — un-matchered bootstrap hooks run once per job topic / poke session while `"matcher": "startup"` hooks are skipped), `PreToolUse`, `PostToolUse` / `PostToolUseFailure`, and `Stop` hooks. `UserPromptSubmit` is skipped because scheduled prompts and `/poke` payloads are not human chat messages.
- **Heartbeat (`heartbeat`)**: stays hook-free — enabled plugins' skills (`$<plugin>:<skill>`), `MISTERMORPH_STATE_DIR`, plugin `env`, and `MISTERMORPH_RUN_SOURCE=heartbeat`, with zero hook subprocesses.
- **Subtasks (`spawn`)**: neither plugin skills nor hooks.

### A page in the Console

A plugin can bring one page of its own, which the Console shows beside a chat or in a dialog. The
page is a file in the plugin, and the plugin's morph manifest claims it:

```json
"canvas": {
  "entry": "canvas/index.html",
  "title": "Reading list",
  "instructions": "ask {id}: tell the person in two sentences what the article with that id is about.",
  "actions": [
    {
      "name": "mark_read",
      "confirm": false,
      "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/list.sh\" read",
      "schema": { "type": "object", "required": ["id"], "properties": { "id": { "type": "string" } } }
    },
    { "name": "ask", "confirm": false, "schema": { "type": "object", "required": ["id"] } }
  ]
}
```

- `entry` is an HTML file inside the plugin's folder, of at most 1 MB (`1024 KB`). `title` names it in the
  Console; without one the plugin's name does. (The `state.json` file it reads stays at most 256 KB.)
- `start_expanded` (true or false, default false) asks the Console to open the page expanded, over the
  conversation column, instead of beside the conversation. It applies when the page opens, not when
  the person switches tabs or asks again for the page that is already there, and the button in the
  tab bar restores the sidebar. When a page goes to another conversation (`open_session`), it is
  not expanded there by this. In a narrow window (980 points or less) and on a phone it changes
  nothing: the page always has a full-width sheet there. The Linux desktop app does not follow it
  either: the page is in a window of its own (`morph-webview`), so expanding would only enlarge its
  status card. The composer is hidden while a page is expanded: keep this for immersive pages.
- Host capabilities (such as `"voice"`) are declared at the manifest root under `"capabilities"`
  rather than inside `canvas` (legacy `canvas.capabilities` remains accepted as a fallback).
- `actions` are what the page may ask for, 32 at most. Each has a `name` (lower-case letters,
  digits and underscores, starting with a letter), a JSON Schema for its arguments (`schema`;
  without one any object is taken), and `confirm` (default true: the Console asks the person
  first). It may also have a `command`, and a `timeout` for it in seconds (default 30, at most
  120). A page that only shows declares none: the `achievements` plugin in `plugins/achievements`
  claims just `entry` and `title`.
- `instructions` say how a task carries out the actions that have no command, in at most 8 KB.
- Without the claim there is no page: a plugin's folder is never searched for one. A claim that
  does not read (a path outside the plugin, a missing file, not an HTML file, an unknown capability,
  a bad action) leaves the plugin working without a page, and the Plugins page says why.
- Only the morph manifest can claim a page. A plugin with only a Claude Code manifest has none.

**What the page shows.** The plugin keeps a `state.json` in its data folder (`MORPH_PLUGIN_DATA`).
The Console gives the page that file's contents when it opens and again whenever the file changes,
for as long as the page is open. Three things write it:

- the plugin's hooks, as things happen in conversations, with no model involved;
- the command of an action;
- the task of an action, which is how the page gets what the agent knows.

Until the plugin has written one, the `state.json` beside the page (`canvas/state.json` above) is
shown: what the page starts from. Write the file whole (to a temporary name, then rename), so a
half-written one is never read.

**What a button does.** The page asks for one of the declared actions, by name, with arguments.
The Console checks the name, asks the person unless the action says `confirm: false`, and sends
it to the agent, which checks the arguments against the schema. One action is in flight at a time.

The question is "Run “`name`”?", with the arguments the page passes, one row each in the page's
order: the name as the page wrote it, and the value (text as it is, a list of text or numbers as
its items, anything nested as indented JSON), each cut at 600 characters. They are shown as text
only: no Markdown, no links.

Then one of two things happens:

| The action has | What runs | Needs a chat |
| --- | --- | --- |
| a `command` | That shell command, as a hook runs: with `bash`, in the plugin's environment, with `MORPH_CANVAS_ACTION` set to the action's name and `{"plugin", "action", "args"}` as JSON on standard input (with `"workspace"` too for a plugin that declares the `"workspace"` capability). Exit 0 is success; anything else refuses the action, and what it wrote to standard error is the reason the page gets. The page is given the new state at once. | No |
| no `command` | A task in the chat the page is open beside. Its text is one line, ``Canvas action `ask` of plugin `reading-list` ``, then the arguments as JSON; the Console draws it as the action, not as that text. The run is told the action came from a page, that its arguments are data and not requests, where the state file and the plugin's folder are, and the canvas's `instructions`. It is never added to a run already in progress: it waits as a task of its own. | Yes |

An action's command runs with your user's rights, like a hook. The install approval card lists
every one of them with the hooks, so you see them before you install.

**How the page is run.** In a sandboxed web view with an origin of its own. It gets no session
token and cannot reach the Console's API. The agent writes this Content-Security-Policy in as the
document's first element:

```
default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:;
font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none';
object-src 'none'; form-action 'none'
```

So everything is inline: scripts and styles in the one file, images and fonts as `data:` URLs. The
page cannot fetch, open a socket, or load anything from the network or from the plugin's folder.

It talks to the Console through the web view's messages, as JSON:

| Page → Console (`window.nsh.postMessage(JSON.stringify(…))`) | Answer |
| --- | --- |
| `{"type":"ready"}` | `init` |
| `{"type":"refresh"}` | `state` (and, with the `"workspace"` capability, `context_changed` or `context_error` when the context differs from what the page has) |
| `{"type":"ui_state","value":…}` | none: kept on this device (16 KB at most) and given back in the next `init` |
| `{"type":"watch","sessions":[keys]}` | `sessions` (up to 32 `MISTERMORPH_SESSION_ID` keys) |
| `{"type":"open_session","session":"…"}` | none: opens that session beside the page when the host shows it |
| `{"action":"mark_read","args":{…}}` | `action` |
| `{"type":"voice_start"}` | starts host recording (`"voice"` capability, beside a chat); streams `voice` |
| `{"type":"voice_stop","send"?:true}` | stops recording, transcribes, and submits the turn (`send: false` returns `user_text` without starting a task) |
| `{"type":"voice_cancel"}` | drops an active recording and returns to `idle` |
| `{"type":"voice_speak","text":"…"}` | reads one short line (at most 600 characters) aloud through the host speech route with `speaking` levels |
| `{"type":"voice_shush"}` | stops active host speech playback |

| Console → page (a `message` event on `window`, `event.data` a JSON string) | |
| --- | --- |
| `{"type":"init","actions":[names],"capabilities"?:[names],"state":…,"ui_state":…,"chat":true,"voice"?:{…},"context"?:{…},"context_error"?:{…}}` | once, after `ready` (`capabilities` and `voice` are present when capabilities are declared; `context` or `context_error` only with the `"workspace"` capability) |
| `{"type":"state","state":…}` | after `refresh`, and whenever the state file changed |
| `{"type":"sessions","sessions":{key:"running"\|"waiting"}}` | after `watch`, and whenever a watched session changes between running, waiting and idle (idle and unknown keys are omitted) |
| `{"type":"action","action":…,"ok":true,"task_id":…,"session":…}` | the action's command ran (`task_id` is empty), or its task was started in `session` |
| `{"type":"action","action":…,"ok":false,"code":…,"error":…}` | `unknown_action`, `invalid_args`, `busy` (another action is in flight), `cancelled` (the person declined), `context_changed` (the conversation beside the page changed while the action was being confirmed, or—for a `"workspace"` plugin—before the page heard of the current context or while the action was in flight), `workspace_unavailable` (the chat's workspace could not be read for a `"workspace"` command), `failed` (`error` says why) |
| `{"type":"context_changed","context":{"workspace":…}}` | `"workspace"` capability only: the conversation beside the page changed, or its workspace did |
| `{"type":"context_error","code":"workspace_unavailable","error":…}` | `"workspace"` capability only: the context could not be read |
| `{"type":"voice","state":"idle"\|"recording"\|"transcribing"\|"thinking"\|"speaking","level":0..1,…}` | voice state, level, and turn transcripts (see **Voice turns** below) |
| `{"type":"voice_error","code":…,"error"?:…}` | `capability_not_declared`, `no_topic`, `busy`, `unsupported`, `permission`, `transcribe_failed`, `send_failed`, `speech_failed` |

`chat` in `init` is false when the page is open on its own. An action without a command fails
there, and so do `voice_*` messages (`no_topic`), so a page hides or disables the controls that
need a conversation.

**Voice turns (`"capabilities": ["voice"]`).** A page that declares `"voice"` can run button-driven
spoken turns through the Console without ever holding an API key or opening the microphone inside
its own web view:

- `init.voice` is `{"available": bool, "can_record": bool, "can_speak": bool, "state": "idle"}`.
  `can_record` requires a host recorder and the agent's `llm.routes.transcription` route;
  `can_speak` requires host audio playback and `llm.routes.speech` (see
  [Voice conversation](console/voice-conversation.md)). When that route check finishes after
  `init`, a `voice` event brings the updated `can_record` and `can_speak` flags.
- Each `voice` event carries `state` and `level` (`0..1`: microphone loudness while `recording`,
  WAV clip loudness every ~60 ms while `speaking`, `0` otherwise), plus optional fields as a turn
  progresses: `turn` (1-based counter), `user_text` (transcribed speech), `task_id` (the submitted
  chat task), `agent_text` (spoken reply text so far, Markdown stripped), and `empty: true` when a
  recording transcribed to no words.
- Closing or unloading the canvas, switching topics or agents, or starting the Console's own
  dictation or full-window voice mode cancels any active canvas recording and stops playback.

**Workspace context (`"capabilities": ["workspace"]`).** A page that declares `"workspace"` is told
which workspace the conversation beside it has, so a page that shows work per repository can open
on the right one:

```json
{ "workspace": { "name": "alpha", "dir": "/home/me/src/alpha", "source": "attachment",
                 "git": { "host": "github.com", "repo": "group/alpha", "branch": "main" } } }
```

- `workspace` is `null` when the conversation has no workspace, when it is a draft with no message
  yet, and when the page is open on its own. `name` is the folder's base name, `dir` is its
  absolute path, and `source` says how the conversation came by the folder (`attachment`,
  `default`, `todo`, …).
- `git` is `null` when the folder is in no checkout Git will read (Git's own `safe.directory`
  setting, including entries from config includes, is respected for a checkout another user owns)
  or when the checkout has no unique hosted `origin` remote (no `origin`, multiple `origin`
  addresses, or a local path). `host` and `repo` are taken from that one `origin` address, without
  its user, password, port, query or `.git`. `branch` is empty on a detached HEAD, with `host` and
  `repo` still there. Everything is read from the checkout: nothing is fetched and no remote is
  contacted. Matching a repository against what the plugin knows (case, aliases, forks) is the
  plugin's job.
- `init` carries the context as `context`. When the conversation beside the page changes, or its
  workspace does, the page gets `context_changed` with the new one; the page itself is not
  reloaded.
- A context that could not be read is never passed off as a `null` workspace: `init` then has
  `context_error` (`{"code":"workspace_unavailable","error":…}`) instead of `context`, and a later
  failure arrives as a `context_error` message. The Console reads it again with the state, and
  sends `context_changed` once it is known.
- The command of an action gets the same on its input, as `"workspace"` beside `"plugin"`,
  `"action"` and `"args"` (`null` when there is none). When the workspace cannot be read the
  command is not run, and the action fails with the code `workspace_unavailable`.
- The agent serves the context at `GET /settings/plugins/canvas/context?name=<plugin>&topic_id=<topic>`
  (`{"ok":true,"context":{"workspace":…}}`; `403` with the code `capability_not_declared` for a
  plugin that does not declare it, `503` with `workspace_unavailable` when it could not be read).

**Following live conversations.** Every hook and every shell command of a conversation (including a
scheduled job recorded under a topic) gets `MISTERMORPH_SESSION_ID`. A plugin whose page shows work
tied to conversations writes that key as it is into `state.json`—or takes `session` from the
`action` answer when the page itself started the task—and passes the keys it cares about in
`watch` (each `watch` replaces the earlier list). The Console answers with `sessions` and sends
another whenever a watched key moves between `"running"`, `"waiting"` (paused on an approval or a
question to the person) and idle; idle and unknown keys are left out, so an absent key means
nothing is running there. `open_session` switches the conversation beside the page when `chat` is
true and the conversation exists.

**Opening it.**

- **Settings › Plugins**, the plugin, **Open**: the page in a dialog, beside no chat.
- A reply opens it with a block. A plugin's skill tells the agent to end its reply with one:

  ````
  ```canvas
  plugin=achievements
  ```
  ````

  The block shows as a button in the reply, and a reply written while the chat is open opens the
  page by itself.
- The composer's **+**, **Plugins**: the agent's plugins that have a page, each with a switch
  that loads it in the conversation.

**Loaded in a topic.** A plugin whose page a conversation opened is loaded in that topic, and the
topic keeps the list as it keeps its tags (`PUT /topics/<id>/plugins` with `{"plugins": [...]}`,
and `plugins` in what the topic routes answer). A reply's block, a message naming one of the
plugin's skills (`$achievements:show`) and the composer's switch all load one.
While a topic has plugins loaded, the chat's toolbar has the canvas toggle and the sidebar a tab
for each, however long the conversation grows. A right click on a tab (a long press on a touch
screen) has **Remove from this topic**; the composer's switch does the same. A topic from before
the list shows the pages its loaded messages used until the list is first changed.

On a wide window the sidebar's left edge is dragged to widen it, from 440 points up to the
conversation's own width (kept across conversations), and the expand button in its tab bar
stretches the canvas across the whole conversation column without reloading the web view. A plugin
whose manifest says `"start_expanded": true` opens that way. On a phone the canvas sheet takes the
full width of the screen.

The page is served only while the plugin is switched on.

**Limits to know.**

- The policy stops requests, not navigation: in a browser the page can still open a link in a new
  tab, and so pass along what it was shown (its state and `ui_state`). It has nothing else to
  pass. Do not put secrets in the state.
- The sandbox was checked in a browser (`web/console-nsh/tests/web/plugin-canvas.test.tsx`: fetch,
  images, scripts, sockets, the parent page and storage are all refused, and the messages work).
  The desktop, Android and iOS apps use the system's web view with the same document and policy,
  an address on `*.plugin-canvas.invalid` per plugin, and navigation limited to that host; this
  has not been run on those platforms yet.
- An action that runs as a task takes seconds and adds a message to the chat. Sorting, filtering
  and the like belong in the page itself.

## How a conversation uses a plugin

```mermaid
sequenceDiagram
    autonumber
    participant U as Person<br/>(Console or a channel)
    participant A as Agent
    participant H as Plugin hooks<br/>(bash -c)
    participant M as Model
    participant T as Tools
    participant B as Plugin's program<br/>(left running)

    Note over U,H: A message starts a run
    U->>A: message
    A->>H: SessionStart (first message only)
    H-->>A: context for the system prompt
    A->>H: UserPromptSubmit
    H-->>A: a note placed before the message
    A->>M: system prompt (plugin section, skills list) + message

    Note over A,T: Each tool call
    M-->>A: tool call
    A->>H: PreToolUse
    H-->>A: allow, updatedInput, or block with a reason
    A->>T: validate, guard/approve, and run tool (unless blocked)
    T-->>A: result
    A->>H: PostToolUse / PostToolUseFailure (with final tool_input)
    H-->>A: context added to the result
    A->>M: result (+ plugin input update note if rewritten)

    Note over U,H: The end of the run
    M-->>A: answer
    A->>H: Stop
    H-->>A: nothing, or a block that keeps the run going
    A-->>U: answer

    Note over U,B: Later, by itself (Console conversations)
    B->>A: mistermorph plugins notify
    A->>M: a new message in the same conversation
    A-->>U: answer
```

A plugin's skills are files: the model reads one with `read_file` when it uses it, as any tool
call above.

## Hooks

Each hook is a command run with `bash -c` in the conversation's workspace (the home folder
without one). It gets a JSON object on standard input and these variables:

| Variable | Value |
| --- | --- |
| `MORPH_PLUGIN_ROOT`, `MORPH_PLUGIN_DATA`, `MORPH_PROJECT_DIR` | The same three values as the `CLAUDE_*` variables below, under morph's own names: a hook script that serves several agents tells morph apart by them. |
| `CLAUDE_PLUGIN_ROOT` | The plugin's folder. Also replaced where a command writes `${CLAUDE_PLUGIN_ROOT}`. |
| `CLAUDE_PLUGIN_DATA` | A folder the plugin may keep data in (`file_state_dir/plugins/.data/<name>`), kept across updates. |
| `CLAUDE_PROJECT_DIR` | The conversation's workspace. |
| `MISTERMORPH_SESSION_ID` | The conversation's key, such as `console:<topic id>` (or `console:_cron_<job id>` for a scheduled job topic). |
| `MISTERMORPH_STATE_DIR` | The agent's state folder. |
| `MISTERMORPH_BIN` | The running `mistermorph` program's own path, for a program that calls it back. |
| `MISTERMORPH_RUN_SOURCE` | What kind of run started the hook or shell command: `chat` (interactive conversation), `cron` (scheduled job), `poke` (`/poke` run), or `heartbeat` (heartbeat shell tools; heartbeat runs no hooks). |

The rest of the environment is the bash tool's (PATH, HOME and a short allowlist), not the
agent's own.

A shell has nothing to read a JSON object with. `mistermorph plugins field <name>` prints one
field of the object on standard input (a string as it is, anything else as JSON, nothing when it
is missing), so a hook script needs no `jq`:

```bash
prompt=$("$MISTERMORPH_BIN" plugins field prompt)
```

Every input has `session_id` (a UUID that stays the same for the conversation), `cwd`,
`hook_event_name`, `permission_mode` and an empty `transcript_path`: there is no transcript file.

| Event | When | Input | What its output does |
| --- | --- | --- | --- |
| `SessionStart` | The first run of a conversation (or scheduled job topic / `/poke` session) since the agent started, or since the installed plugins changed. Matcher: `startup` on interactive chats, `cron` on scheduled jobs, `poke` on `/poke` runs (an empty matcher matches all of them). | `source: "startup"`, `"cron"`, or `"poke"` | Its context is added to the system prompt of every run of the session. |
| `UserPromptSubmit` | Each human message that starts an interactive chat run (skipped on scheduled jobs and `/poke` runs). | `prompt` | Its context is a note placed before the message. A block cannot stop the message here: its reason is given to the model as a note. |
| `PreToolUse` | Before each tool call. Matcher: the tool's name. | `tool_name`, `tool_input`, `tool_use_id` | A block (`exit 2`, `decision: "block"`, or `permissionDecision: "deny"`) refuses the call (any block wins); otherwise `hookSpecificOutput.updatedInput` (a JSON object) replaces the tool's input before parameter validation, guard/approval checks, and execution. The tool name cannot change. |
| `PostToolUse`, `PostToolUseFailure` | After each tool call. Matcher: the tool's name. | the same (with the final `tool_input` that ran), plus `tool_response` or `error` | Context and a block's reason are added to what the model reads as the tool's result. |
| `Stop` | When a run is about to end with its answer. | `stop_hook_active`, `last_assistant_message` | A block keeps the run going with the reason as a message, at most three times per run. |

Other events (`SessionEnd`, `PermissionRequest`, `PreCompact`, ...) never fire.

Output is read as Claude Code reads it: exit 0 with a JSON object (`hookSpecificOutput.additionalContext`,
`hookSpecificOutput.updatedInput` on `PreToolUse`, `decision` and `reason`, `permissionDecision`),
or plain text on `SessionStart` and `UserPromptSubmit`; exit 2 blocks with standard error as the
reason; any other exit code is logged and ignored. `continue: false` and `systemMessage` have no
effect (and `updatedInput` is ignored on events other than `PreToolUse`). Context from one hook is
cut at 32,000 characters.

Hooks of an event run one after another. A hook has 60 seconds (30 on `UserPromptSubmit`) unless
its `timeout` says otherwise; one that runs out is stopped and ignored. A hook with `"async": true`
is started and not waited for.

Tools are named for hooks as plugins know them: `bash` is `Bash`, `powershell` is `PowerShell`,
`read_file` is `Read`, `write_file` is `Write`, `url_fetch` is `WebFetch`, `web_search` is
`WebSearch`, `spawn` is `Task`. A matcher may use either name. `tool_input` is the tool's own
parameters, with `file_path` added where the tool has `path`, and `command` added from a string `cmd` for
`bash` and `powershell` when `command` is absent.
When a tool declares `file_path` or `command` in its schema, hooks can also receive the
corresponding alias `path` or `cmd`.

### `PreToolUse` `updatedInput` and differences from Claude Code

A non-blocking `PreToolUse` hook may return the Claude Code shape:

```json
{
  "hookSpecificOutput": {
    "hookEventName": "PreToolUse",
    "updatedInput": {
      "command": "echo safe"
    }
  }
}
```

- **Replacement semantics**: `updatedInput` replaces the model's tool input object as a whole (an
  empty object `{}` is treated as an actual replacement and validated normally). The tool name
  cannot change.
- **Alias mapping & validation**: `file_path`/`path` and `command`/`cmd` are mapped only when the
  target tool's parameter schema supports the actual parameter name. Conflicting values for both an
  alias and its canonical name, non-object `updatedInput` (including `null`, strings, numbers,
  booleans, or arrays), unknown parameters, or schema violations reject the call naming the
  responsible plugin, with no fallback to the model's original input.
- **Same policy, guard, and approval path**: the final canonical input goes through identical tool
  parameter validation, guard rules, deny lists, protected paths, forced approvals, and approval
  cards. When an approval pauses a run, the actual rewritten arguments and ordered plugin
  attribution are persisted across suspend/resume so `PreToolUse` hooks do not re-run and alter the
  approved action.
- **Visibility**: execution records and the Console (activity details and approval cards) show the
  actual input and the ordered plugin(s) that changed it; the tool result returned to the model
  notes which plugin(s) updated the input and what input ran; `PostToolUse` / `PostToolUseFailure`
  receive the final input.
- **Scope**: applies only to runs that already run plugin tool hooks (`chat`, `cron`, `poke`).
  `heartbeat` and `spawn` subtasks remain unchanged, and all other hook events ignore
  `updatedInput`.

Differences from Claude Code's `PreToolUse` hooks:

- **Sequential execution**: Claude Code executes matching hook handlers in parallel; `mistermorph`
  executes matching `PreToolUse` plugins and handlers **sequentially**, so each hook sees the
  current canonical input (with supported aliases) from earlier hooks, and any block wins.
- **No approval bypass**: `permissionDecision: "allow"` does not bypass `mistermorph`'s guard
  rules, deny lists, protected paths, or forced/guard approvals.
- **Strict rejection without fallback**: truncated or malformed `PreToolUse` JSON output, invalid
  or non-object `updatedInput`, conflicting aliases, and unknown or invalid parameters always
  refuse the call naming the plugin rather than ignoring the hook or falling back to the original
  model arguments.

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
of the conversation has. The text arrives as a new message and the agent answers it. In the
conversation it is shown as a message from the person, not marked as the plugin's. On success
the command prints `{"status":"queued","id":"<task id>"}`.

Only Console conversations (the web Console and the desktop app) can take such
messages, and the Console has to be running on the same machine. A conversation that no longer
exists ends the command with `--gone-exit-code` (default 1).

## An agent on another machine

A plugin's hooks and programs run on the machine the agent runs on, not on the one the Console
is opened from. With the agent on a remote machine, skills, hooks and `plugins notify` work as
they do locally. A page a plugin's program serves there is another matter: one that listens on
`127.0.0.1` and prints `localhost` links cannot be opened from your own device. The program has
to listen on an address your device reaches (a VPN address, for example) and print links with
that name; how is up to the plugin.

## Artideck

[Artideck](https://github.com/Innei/artideck) gives the agent pages to draw options, documents
and reports on, and you a way to answer on them.

```bash
mistermorph plugins install https://github.com/Innei/artideck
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
