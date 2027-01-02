# Tools Reference

This document specifies the built-in and runtime-injected tools implemented in MisterMorph, based on the tool constructors, registrars, and runtime wiring paths.

## Registration and Availability

### Tool classes

Tools are grouped into three registration lifetimes:

- **Static tools** (constructed directly from configuration and Contacts/state storage):
  - `read_file`, `write_file`, `edit_file`, `bash`, `powershell`, `url_fetch`, `web_search`, `contacts_send`, `agent_send`, `contacts_list`, `job_list`, `config_get`, `config_set`.
  - Core visible static tools: `read_file`, `write_file`, `edit_file`, `bash` (`powershell` when enabled), `url_fetch`, `web_search`, `contacts_list`, and [`job_list`](#job_list) (formerly `todo_list`).
  - [`contacts_send`](#contacts_send): visible by default in awareness runs (heartbeat, cron) when enabled; an explicit `$contacts_send` token exposes it for a single task. Ordinary runs (Console, Telegram, Slack, and other channel runtimes) register it as a deferred tool when enabled and `tools.tool_search.enabled` is on (hidden until discovered via `tool_search`). Group chats and Bluesky/X public threads still require an explicit `$contacts_send`.
  - [`agent_send`](#agent_send): registered while at least one active Contact has `kind: agent`; deferred via `tool_search` when `tools.tool_search.enabled` is on (unless explicitly `$agent_send`-referenced).
  - [`contacts_list`](#contacts_list): lists contacts stored in `agent.db` whenever a contacts folder is configured.
  - [`job_list`](#job_list) (formerly `todo_list`): lists scheduled jobs stored in `agent.db` whenever the runtime has a state folder. Read-only; independent of `tools.job_manage.enabled`.
  - [`config_get` and `config_set`](#config_get-and-config_set): inspect and update the agent's configuration as deferred tools discovered via `tool_search` (registered only while `tools.tool_search.enabled` is on and the runtime knows its config location). Awareness runs (heartbeat, cron) receive `config_get` only.
- **Engine-scoped tools** (registered when `agent.New(...)` assembles an engine for a run):
  - [`spawn`](#spawn): delegates an isolated subtask; depends on the active subtask runner and parent tool lookup.
  - [`list_model_profiles`](#list_model_profiles): registered alongside `spawn` or `work_thread` whenever more than one model profile can run a subtask or work thread.
  - [`coder`](#coder): drives a persistent local session with Codex (`codex`), Claude Code (`claude`), Antigravity (`agy`), Grok Build (`grok`), GitHub Copilot CLI (`copilot`), or Muse Code (`muse`); depends on the active subtask runner.
  - [`codemode`](#codemode): registered when `tools.codemode.enabled` is on (default `true`); executes a sandboxed JavaScript program that calls the run's tools. Never exposed to subtasks.
- **Runtime-dependent tools** (injected per run or per task once runtime services and audience context are bound):
  - [`job_manage`](#job_manage) (formerly `todo_update`): depends on the active LLM client/model, state folder, and contacts paths from runtime config. Deferred via `tool_search` when `tools.tool_search.enabled` is on (unless explicitly `$job_manage`-referenced).
  - [`plan_create`](#plan_create): depends on the active LLM client and model. Deferred via `tool_search` when `tools.tool_search.enabled` is on (unless explicitly `$plan_create`-referenced).
  - [`image_generate`](#image_generate), [`image_edit`](#image_edit): evaluated per task; depend on usable image LLM configuration, `file_cache_dir`, and image intent or session retention state.
  - [`send_file`](#send_file-channel-and-console), [`send_photo`](#send_photo-telegram-lark-mixin-wechat-whatsapp), [`send_voice`](#send_voice-telegram-lark-mixin-whatsapp): channel media delivery tools (`send_file` in Console, Telegram, Slack, Lark, Discord, Mixin, WeChat, and WhatsApp; `send_photo` in Telegram, Lark, Mixin, WeChat, and WhatsApp; `send_voice` in Telegram, Lark, Mixin, and WhatsApp). Deferred via `tool_search` when `tools.tool_search.enabled` is on.
  - [`message_react`](#message_react-console-telegram-slack-lark-discord): emoji reaction tool in Console, Telegram, Slack, Lark, and Discord; parameters and target context differ by channel.
  - `ask_user`: structured question-card tool injected in Console and interactive chat runtimes (`internal/channelruntime/taskruntime`).
  - `channel_post`: proactive public timeline/thread posting tool for owner or scheduled runs on channels that declare posting capability (such as the built-in `x` channel plugin).
  - [`memory_save`, `memory_search`, `memory_forget`, `journal_search`, `journal_read`](#memory-and-journal-tools): registered for top-level runs that have an audience when `memories.enabled` is on (default `true`); with it off, only `journal_search` and `journal_read` are. `memory_save` is always visible; the other four are deferred and discovered via `tool_search`. See [Memories](./memories.md#tools).
  - [`workspace_list`, `workspace_use`, `topic_search`, `topic_read`](#other-topics-and-workspaces-console): registered exclusively for the Console owner's own chat runs (never in TODO runs, Agent Link messages, channel runtimes, or subtasks). `workspace_list` and `topic_search` are always visible across Solo, ordinary owner topics, and work threads; `workspace_use` and `topic_read` are deferred via `tool_search` when `tools.tool_search.enabled` is on.
  - [`work_thread`](#work_thread-console): always visible with one unified schema across Solo, ordinary owner topics, and work threads so every Console owner run shares the same cached tool prefix across turns; calling it inside a work thread itself is refused at execution time.
  - `skill_install_preview`, `skill_install`, `plugin_install_preview`, `plugin_install`: Console only. Naming one explicitly with `$` (as **Add skill** / **Add plugin** in Console Settings does) exposes it directly and restricts the run to only the install tools. When `tools.tool_search.enabled` is on (default `true`), all other Console tasks receive them as deferred tools discovered via `tool_search`. `skill_install` and `plugin_install` always require user approval.

### Registration pipeline

```text
Config Source A (CLI/Channels)                    Config Source B (integration)
--------------------------------                  --------------------------------
LoadRuntimeToolsRegisterConfigFromViper()         runtimeSnapshot + feature flags
                 |                                                 |
                 v                                                 v
          RuntimeToolsRegisterConfig <---------------------- build runtime cfg
        { PlanCreateRegisterConfig, TodoUpdateRegisterConfig, ImageToolsRegisterConfig }
                                   |
                                   v
tools.NewRegistry()
   |
   v
RegisterStaticTools(...)
   |
   v
Execution path split:

  A) run / serve / integration run-engine
     RegisterRuntimeTools(reg, runtimeCfg, llmClient, model)
       |-- RegisterImageTools(...)
       |-- RegisterPlanTool(...)
       `-- RegisterTodoUpdateTool(...)
            |
            v
         buildLLMTools(...) -> Engine exposes tool schemas to LLM

  B) slack / line task runtimes
     clone/copy base registry (base registry required non-nil)
       `-- RegisterRuntimeTools(taskReg, runtimeCfg, llmClient, model)
              |-- RegisterImageTools(...)
              |-- RegisterPlanTool(...)
              `-- RegisterTodoUpdateTool(...)
                    |
                    v
               SetTodoUpdateToolAddContext(...)
               + Slack runtime tool (`message_react`, when runtime context and emoji catalog are available)
                    |
                    v
               buildLLMTools(...) -> Engine exposes tool schemas to LLM
   |
   v
LLM tool call -> registry.Get(name) -> tool.Execute(...)
```

#### Phases and design invariants

1. **Phase A (static base):** construct the base registry via `RegisterStaticTools`.
2. **Phase A.5 (engine tools):** register engine-scoped tools (`spawn`, `list_model_profiles`, `coder`, `codemode`) when `agent.New(...)` builds a runnable engine.
3. **Phase B (runtime dependencies):** construct `RuntimeToolsRegisterConfig` and inject runtime tools via `RegisterRuntimeTools`.
4. **Phase C (per-task shaping):**
   - `morph run`, `serve`, and embedded `integration` engines inject runtime tools directly into the execution registry.
   - `slack` and `line` runtimes clone the non-nil base registry per task, re-register runtime tools on the task copy, and bind task-scoped context via `SetTodoUpdateToolAddContext`.
   - Channel task registries attach their channel-specific tools (`send_file` in Console, Telegram, Slack, Lark, Discord, Mixin, WeChat, and WhatsApp; `send_photo` in Telegram, Lark, Mixin, WeChat, and WhatsApp; `send_voice` in Telegram, Lark, Mixin, and WhatsApp; `message_react` in Console, Telegram, Slack, Lark, and Discord).

Design invariants across all phases:

- **Correctness:** the exposed toolset matches the active chat/channel audience and context.
- **Isolation:** `job_manage` add-context is strictly task-scoped.
- **Determinism:** no hidden fallback registration path exists.
- **Minimality:** Phase C mutates only the per-task registry copy.

#### Explicit `$name` opt-in

- Setting a tool's `enabled=false` hides it from the default toolset. A task can opt in for a single turn by naming `$name` in the prompt (for example `$bash`, `$coder`, or `$image_generate`).
- `$name` never invokes a tool directly; it only exposes the matched tool's schema to the LLM for the current task.
- If `$name` does not match any registered skill or tool, it remains ordinary user text and triggers no missing-capability error.
- Explicit opt-in never bypasses Guard policies, sandbox path limits, required credentials, runtime prerequisites, or host tool allowlists.

#### Per-task image tool gating and retention

- Explicit `$image_generate` / `$image_edit` tokens and natural-language image intent share the same per-task trigger path, evaluated on each task rather than once at process startup.
- Image tools are registered only when image LLM credentials are usable. Automatic inheritance from top-level `llm.*` is supported only when the top-level provider is `openai` or `gemini` with `llm.api_key` configured; `openai_codex` and `xai_oauth` do not supply image-generation credentials (though both OAuth providers can still accept inbound chat images).
- **Session retention:**
  - Console web topics and `morph chat` CLI sessions keep image tools active for the remainder of the session after the first image-intent task.
  - Telegram, Slack, Lark, and LINE conversations retain image tools for `16` subsequent turns; each new image-intent task resets the 16-turn counter.

### Schema resolution and execution

- `buildLLMTools` converts active registry entries into `[]llm.Tool` using each tool's `Name()`, `Description()`, and `ParameterSchema()`.
- The engine transmits the active tool schemas on each LLM request.
- When the LLM emits a tool call, the engine looks up the tool via `registry.Get(name)` and invokes `tool.Execute(ctx, params)`.

### `morph tools` command view

Running `morph tools` prints a static inspection summary divided into:

- **Core tools:** always-visible static tools from the base registry (`read_file`, `write_file`, `edit_file`, `bash` / `powershell`, `url_fetch`, `web_search`, `contacts_list`, `job_list`).
- **Extra tools:** engine-scoped tools (`spawn`, `coder`), runtime-dependent tools (`plan_create`, `job_manage`), and—when `tools.tool_search.enabled` is active—deferred built-in tools and MCP tools (prefixed `[deferred]`), plus image tools when task intent allows them. `list_model_profiles` depends on the configured profile set and is omitted from the static preview.
- **Telegram tools:** static preview rows for Telegram runtime tools.

---

Built-in tools accept legacy argument names on input. Use the names in the tables below for new calls. Supplying different values for an old name and its replacement fails the call. For `skill_install_preview`, use `url` or `store_id`. For `send_file` in account DMs, use `caption` for the accompanying text.

## `read_file`

Purpose: read local UTF-8/text file content (very large files are truncated).

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `file_path` | `string` | Yes | None | File path to read. Supports `file_cache_dir/<path>` and `file_state_dir/<path>` aliases. |
| `offset` | `integer` | No | `1` | First line to read, counting from 1. Zero also selects the first line. |
| `limit` | `integer` | No | `2000` for paged reads | Positive line count, capped at 2000. |

Omit both parameters to read the file up to the byte limit. Paged output uses one-based line numbers. For example, `{"file_path":"notes.txt","offset":10,"limit":2}` reads lines 10 and 11. Legacy `start_line` and `end_line` still count from one and include both endpoints. Use one range format per call.

Constraints:

- Blocked paths configured in `tools.read_file.deny_paths` are enforced after resolving symlinks.
- `agent.db`, `jobs.db`, `config.yaml.imported`, and the SQLite sidecar files (`-wal`, `-shm`, `-journal`) of both those database files and every `deny_paths` entry are **unconditionally denied**, regardless of custom config overrides (protecting setups migrated from older config templates). `send_file`, `bash`, and `powershell` enforce the same unconditional protection on their deny lists.
- Alias paths must include a relative file path underneath the root; passing bare `file_cache_dir` or `file_state_dir` is rejected.

---

## `write_file`

Purpose: create, overwrite, or append to local text files.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `file_path` | `string` | Yes | None | Target file path. Relative paths resolve under `workspace_dir` when attached, otherwise under `file_cache_dir`. Supports `file_state_dir/<path>`. |
| `content` | `string` | Yes | None | Text content to write. |
| `mode` | `string` | No | `overwrite` | Write mode: `overwrite` or `append`. |

Constraints:

- Missing parent directories are created automatically.
- Writes are allowed under `workspace_dir`, `file_cache_dir` and `file_state_dir`.
- Payload size is capped by `tools.write_file.max_bytes`.

---

## `edit_file`

Purpose: change an existing text file by exact string replacement, and get a diff of the change back.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `file_path` | `string` | Yes | None | File to edit. Resolved as `write_file` resolves its `file_path` (relative paths, `workspace_dir/`, `file_cache_dir/` and `file_state_dir/` aliases, absolute paths inside those roots). |
| `edits` | `array` | Yes | None | One to 100 replacements, applied in order. |
| `edits[].old` | `string` | Yes | None | Exact text to replace (whitespace and line breaks included). Must not be empty. |
| `edits[].new` | `string` | Yes | None | Replacement text. `""` deletes `old`. |
| `edits[].replace_all` | `boolean` | No | `false` | Replace every occurrence of `old` instead of requiring exactly one. |

Behavior:

- Without `replace_all`, `old` must occur exactly once in the file's current text. With it, `old` must occur at least once.
- Each edit is matched against the text the edits before it left.
- The file is written once, and only when every edit succeeded. A failed call leaves it byte-identical.
- It never creates a file: a missing file is an error (use `write_file`). The file keeps its permission bits.
- Errors name the edit (`edit 2 of 3`), the file, and how many occurrences were found against how many were expected; for an ambiguous `old`, also the lines the occurrences start on.

Result: the JSON `write_file` returns (`path`, `abs_path`, `base_dir`, `bytes`, `max_bytes`) plus `edits`, `replacements`, `diff` and `diff_truncated`. `diff` holds unified-diff hunks with 1-based line numbers and three lines of context:

```text
@@ -2,7 +2,7 @@
 line 2
 line 3
 line 4
-line 5
+line five
 line 6
 line 7
 line 8
```

Constraints:

- Edits are allowed under `workspace_dir`, `file_cache_dir` and `file_state_dir`, as for `write_file`.
- The files `read_file` denies (`tools.read_file.deny_paths`, and the always-denied state files) are refused, since the diff shows a file's text.
- `tools.edit_file.max_bytes` caps the size of a file that can be edited, of each `old` and `new`, and of the result.
- A diff over 32 KiB is cut at a line end and ends with a `… diff truncated` line (`diff_truncated` is `true`). The edit is still complete.

---

## `bash`

Purpose: execute local `bash` commands.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `command` | `string` | Yes | None | Bash command string. Supports `file_cache_dir/...` and `file_state_dir/...` aliases. |
| `cwd` | `string` | No | Current directory | Working directory. Supports `file_cache_dir/...` and `file_state_dir/...` aliases. |
| `timeout_seconds` | `number` | No | `tools.bash.timeout` | Per-call timeout override in seconds. |
| `run_in_subtask` | `boolean` | No | `false` | Execute inside a direct bash subtask boundary and return the structured subtask envelope JSON. At the maximum subtask nesting depth (depth 2), executes directly in the current subtask instead. |
| `elevated` | `boolean` | No | `false` | Linux and macOS: run as `root` via `sudo` after explicit user approval (see [Elevated commands](#elevated-commands)). Exposed in the schema only when elevation is available. |
| `keep_running` | `boolean` | No | `false` | Linux and macOS: allow background processes spawned by the command (dev servers, tunnels, watchers, or GUI apps/browsers launched via `xdg-open`) to outlive the task. When `false`, leftover processes are terminated when the task finishes (see [Leftover processes](#leftover-processes)). A command still running in the foreground when its timeout fires is not killed either: the call returns what it printed so far with a `left_running: true` line and `exit_code: -1`, and the command keeps running. |

Constraints:

- Enabled by default on Linux and macOS, disabled by default on Windows. Override via `tools.bash.enabled`.
- Restricted by `tools.bash.deny_paths` (including unconditional state-DB protection) and internal deny-token checks.
- Runs in a sanitized allowlisted environment rather than inheriting the full parent process environment.
- Additional variables can be passed via `tools.bash.injected_env_vars` in two forms:
  - **Variable name string** (e.g. `"GITHUB_TOKEN"`): captured from the parent process when configuration loads and injected as a fixed `name=value` pair.
  - **`{name, value}` object**: injects the literal value; YAML scalar `value` fields support `${ENV_VAR}` and `${aws-sm:<secret-id>}` expansion when loaded via `ReadExpandedConfig`.

---

## `powershell`

Purpose: execute local PowerShell commands.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `command` | `string` | Yes | None | PowerShell command string. Supports `file_cache_dir/...`, `file_state_dir/...`, and backslash forms such as `file_cache_dir\...`. |
| `cwd` | `string` | No | Current directory | Working directory. Supports `file_cache_dir/...` and `file_state_dir/...` aliases. |
| `timeout_seconds` | `number` | No | `tools.powershell.timeout` | Per-call timeout override in seconds. |
| `elevated` | `boolean` | No | `false` | Windows: run as Administrator after the user approves the Windows UAC prompt (see [Elevated commands](#elevated-commands)). Output is returned once the elevated process exits. |
| `keep_running` | `boolean` | No | `false` | Linux and macOS (`pwsh`): behaves identically to `bash`. Not offered on Windows. |

Constraints:

- Enabled by default on Windows, disabled by default on Linux and macOS. Override via `tools.powershell.enabled`.
- Restricted by `tools.powershell.deny_paths` and internal deny-token checks.
- Runs in a sanitized allowlisted environment rather than inheriting the full parent process environment.
- Additional variables can be passed via `tools.powershell.injected_env_vars` using the same string or `{name, value}` object forms as `tools.bash.injected_env_vars`.
- Does not support `run_in_subtask`.

### Leftover processes

Shell commands can spawn background children that outlive the shell itself (`loop.sh &`, `nohup server &`, daemons). Once the parent shell exits, the OS re-parents those processes to `init` or a subreaper, erasing parent-PID lineage. On Linux and macOS, `internal/proctrack` tags spawned processes per task and cleans up orphans when the task finishes:

- **Session and environment tagging:** `bash` and `powershell` run every command in a dedicated process session with `MISTERMORPH_RUN_ID` (task ID) and `MISTERMORPH_TOOL_CALL` injected into its environment. All descendants inherit both tags even if they create a new session; descendants that scrub their environment remain identifiable via the session ID.
- **Coding CLI server separation:** persistent [`coder`](#coder) server processes outlive individual tasks for session reuse and carry their own `MISTERMORPH_CODER_SESSION` tag. Processes that a coder CLI spawns and leaves orphaned outside the live server belong to the task and are cleaned up; processes remaining underneath the live server (such as MCP servers or the CLI's own terminals) belong to the server and stay alive.
- **Cleanup lifecycle:** when a task finishes (never while paused waiting for an approval), leftover processes receive `SIGTERM`, followed by `SIGKILL` after `2` seconds. This applies across all runtimes: Console and channel replies, awareness/cron runs, and `morph run`. Commands executed with `keep_running: true` are exempted.
- **Privilege and platform scope:** process tracking sees only processes owned by the runtime's OS user; processes launched under `sudo` (`elevated: true`) can neither be discovered nor stopped. Windows is not tracked yet.
- **Console UI and HTTP API:** the Console displays a reply's processes in the **Processes** tab next to **Progress**, showing active processes as a tree under the originating tool call (marked *"left behind"* when re-parented) alongside already-stopped processes. Each live entry provides a **Stop** action that terminates the process and its descendants. Backing endpoints (scoped to tasks executed since the current runtime process started):
  - `GET /tasks/{id}/processes`
  - `POST /tasks/{id}/processes/kill` (body: `{"pid": n}`)

### Elevated commands

Because shell tools execute without an interactive TTY, plain `sudo` cannot prompt for a password. Instead, the model sets `elevated: true` (`bash` on Linux/macOS, `powershell` on Windows), and the user approves the exact command text through one of two channels:

#### Approval channels

- **In-chat approval card (Linux and macOS):** tasks initiated from the web Console chat or `morph chat` present an interactive approval card displaying the command and a password input.
  - Transport security: the typed password travels over the client-to-runtime connection. Always use HTTPS, an SSH tunnel, or a VPN (such as WireGuard) for remote runtimes. When the web page or Console-to-runtime connection uses plain HTTP to a non-loopback host, the web Console displays a warning banner across the top (the backend itself cannot detect TLS-terminating reverse proxies or VPN tunnels). Attaching `morph chat --runtime-url` to a remote host already enforces HTTPS. Local `morph chat` runs the agent in-process and prompts directly.
- **Local OS system dialog (fallback and non-interactive origins, plus Windows):**

| OS | Execution command | System dialog |
|---|---|---|
| Linux | `sudo -k -A -- bash -c <cmd>` | System `pinentry` (non-terminal variants only), falling back to `pinentry-gnome3`, `pinentry-qt`, `pinentry-gtk-2`, `zenity`, or `kdialog` |
| macOS | `sudo -k -A -- bash -c <cmd>` | Native AppleScript dialog (hidden password field) |
| Windows | `Start-Process powershell -Verb RunAs` | Windows UAC prompt |

#### Askpass mechanics and security rules

- **Askpass helper:** on Linux and macOS, MisterMorph serves as `sudo`'s askpass helper (`-A`). `sudo` invokes the binary in askpass mode, which retrieves the user-entered password from the agent process in memory and writes it to `sudo`. The password resides in agent memory strictly for handoff—the LLM, tool output, and logs never see it. Embedded applications can supply their own askpass executable via `tools.bash.elevation.askpass` (or invoke `integration.RunAskpassIfRequested()` at the start of `main`; see [Your own askpass program](integration.md#your-own-askpass-program)).
- **No credential caching:** every elevated call requires fresh approval—`-k` forces `sudo` to ignore cached timestamps, and each command runs in a new session.
- **Denial and fallback hints:** if the prompt is declined or times out unanswered, the command is not executed and the tool reports the denial. If a non-elevated command invokes `sudo` and fails due to a missing terminal, the tool appends a hint suggesting `elevated: true`.

#### Availability and configuration

`elevated` is exposed in the tool schema only when elevation is enabled (`tools.bash.elevation.enabled`, `tools.powershell.elevation.enabled`) and an approval path is reachable:

- **Console / `morph chat` client approval:** requires `sudo` on `PATH`.
- **Linux system dialog:** requires `sudo`, an active desktop display (`DISPLAY` or `WAYLAND_DISPLAY`), and one supported dialog binary.
- **macOS system dialog:** requires `sudo` and `osascript`.
- **Custom askpass binary:** requires `sudo` and the configured `askpass` program.

Configuration keys under `tools.bash.elevation` and `tools.powershell.elevation`:

| Key | Applies to | Default | Description |
|---|---|---|---|
| `tools.bash.elevation.enabled`, `tools.powershell.elevation.enabled` | `bash`, `powershell` | `true` (`false` in embedded `integration`) | Master switch for elevated execution. |
| `approval_timeout` | `bash`, `powershell` | `2m` | Maximum wait time for user approval (counted separately from command execution timeout). |
| `tools.bash.elevation.approver` | `bash` | `auto` | Approval route: `auto` (initiating chat client if supported, otherwise system dialog), `client` (chat client only), or `dialog` (system dialog only). |
| `tools.bash.elevation.dialog` | `bash` | Auto-detected | Explicit dialog binary overriding automatic detection. |
| `tools.bash.elevation.askpass` | `bash` | Built-in helper | Custom askpass executable overriding MisterMorph's built-in helper. |

---

## `url_fetch`

Purpose: perform HTTP/HTTPS requests and return the response or stream it to a local cache file.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `url` | `string` | Yes | None | Target URL (`http` and `https` only). |
| `method` | `string` | No | `GET` | HTTP method: `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, or `DELETE`. `HEAD` returns the status and content type without a body, and takes no `download_path`. |
| `auth_profile` | `string` | No | None | Configured auth profile ID (available when secrets/auth profiles are enabled). |
| `headers` | `object<string,string>` | No | None | Custom request headers (subject to header allowlist/denylist). |
| `body` | `string\|object\|array\|number\|boolean\|null` | No | None | Request payload (`POST`, `PUT`, and `PATCH` only; `null` or `""` on another method counts as no body). |
| `download_path` | `string` | No | None | Save response body under `file_cache_dir` and return download metadata instead of body text. |
| `timeout_seconds` | `number` | No | `tools.url_fetch.timeout` | Per-call timeout override in seconds. |
| `max_bytes` | `integer` | No | `tools.url_fetch.max_bytes` (or download cap) | Maximum response bytes to read. |

Constraints:

- **Downloads:** parent directories for `download_path` are created automatically, and the tool returns file metadata instead of inlining large payloads.
- **Headers & `Content-Type`:** sensitive raw headers (such as direct `Authorization` and `Cookie`) are blocked; use `auth_profile` instead. When `body` is supplied without an explicit `Content-Type` header, `application/json` is inferred for structured JSON values and `text/plain` for plain strings. At `debug` log level, outbound `url`, `method`, and sanitized `headers` are logged.
- **Guard & Desktop explicit proxy enforcement:** all requests obey Guard network policy. When running inside the desktop app with an explicit network proxy active (`MISTER_MORPH_DESKTOP_PROXY_REQUIRED=1`), every request and redirect hop to a non-loopback address must traverse that proxy or be refused—`url_fetch` never connects directly. Proxy routing is refused when:
  - `guard.network.url_fetch.allow_proxy` is `false`,
  - the selected `auth_profile` has `allow_proxy: false`, or
  - the target is a hostname and `guard.network.url_fetch.deny_private_ips` is `true` (because DNS resolution happens on the proxy, preventing local private-IP inspection—under default Guard settings, this blocks all hostnames through an untrusted proxy).
  If an allowed proxied request fails to connect, the error names the proxy's type, host, and port. See [security.md](security.md).
- **Public content reader cascade:** plain `GET` requests (no custom `headers`, `auth_profile`, `body`, or `download_path`) targeting allowlisted public URLs attempt **Defuddle**, then **Jina Reader**, before falling back to a direct fetch. Allowlisted domains cover X/Twitter posts and `t.co` links, Reddit posts, public ChatGPT/Claude/Gemini/Grok share links, LinkedIn/Threads posts, YouTube/Bilibili videos, and Medium/Substack articles.

---

## `web_search`

Returns titles, URLs and snippets. The `engine` field identifies the service that supplied the results.

Morph rotates the first request among Exa, Parallel, Firecrawl and Keenable. No API key is required. On errors or empty results, Morph sends the same query to the next service, trying Yahoo! JAPAN last. It stops at the first usable response. All attempts share one timeout.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `query` | `string` | Yes | None | Search query keywords. |
| `limit` | `integer` | No | `tools.web_search.max_results` | Maximum results returned (hard-capped at `20` in code). |

---

## `job_manage`

Purpose: create, inspect, update in place, or delete scheduled TODO jobs stored in `file_state_dir/agent.db`. Deferred behind `tool_search` by default when `tools.tool_search.enabled` is on (or exposed directly on step 1 via `$job_manage`).

### Compatibility alias (`todo_update`)

`job_manage` was formerly named `todo_update`, and full backward compatibility remains active:
- Tool calls named `todo_update` (from older prompts, skills, or conversation history) execute `job_manage`.
- Listing `todo_update` in `BuiltinToolNames` or writing `$todo_update` in a prompt selects `job_manage`.
- When `tools.job_manage.enabled` is unset, `tools.todo_update.enabled` controls enablement (default `true`).

### Job IDs and job references

- **Stable IDs:** newly created jobs receive a generated `job-<uuid>` identifier (lowercase random UUIDv4), matching IDs created in the Console. The ID identifies only the job itself, independent of its triggers. Legacy IDs (`cron-<uuid>`, Console `task-<n>`, or custom IDs imported from `cron.yaml`) remain valid and are never rewritten. Each job's conversation topic (`_cron_<job id>`) and individual run records have separate IDs; see [TODO and Heartbeat](../web/vitepress/docs/guide/todo-and-heartbeat.md).
- **Read-only references vs. reactive `uses`:**
  - Linking `[label](job:<id>)` inside `content` injects the target job's definition and latest finished output as read-only context at run time; `job_manage` stores the Markdown link verbatim without resolving it on write.
  - Listing upstream jobs in `uses` provides the same output context without requiring a text link, **and** automatically triggers this job whenever a used job finishes. See [Job references](../web/vitepress/docs/guide/todo-and-heartbeat.md#job-references) for payload rules, fallbacks, and access permissions.

### Parameters

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `action` | `string` | Yes | None | Operation: `add_once`, `add_recurring`, `get`, `update`, or `delete`. |
| `id` | `string` | Yes for `get`, `update`; preferred for `delete`; unused on add | Generated on add | Target job ID. Add actions always generate a fresh `job-<uuid>`; passing `id` on add is ignored and emits an `id_generated` warning. |
| `title` | `string` | No | Default task title | Short title. Passing `""` on `update` resets to the default title. |
| `content` | `string` | Yes for add actions, and for `delete` without `id` | None | Job instructions, or semantic match query when deleting without `id`. On `update`, stored verbatim (outer whitespace trimmed; `people` resolution does not run). |
| `run_at` | `string` | Yes for `add_once` | None | One-time timestamp (`YYYY-MM-DD HH:mm`). On `update`, passing `run_at` alone converts the job to one-time and clears `cron`. |
| `cron` | `string` | Yes for `add_recurring` | None | Five-field numeric cron expression. On `update`, passing `cron` alone converts the job to recurring and clears `run_at`. |
| `timezone` | `string` | No | Runtime local timezone | IANA timezone or UTC offset (e.g. `Asia/Tokyo`, `UTC+8`). Passing `""` on `update` clears it. |
| `people` | `array<string>` | No | None | Mentioned people to resolve into explicit reference IDs when adding content. Add actions only; `update` rejects non-empty `people`. |
| `chat_id` | `string` | No | Empty (`console:user` in Console on add) | Delivery/context chat ID (e.g. `tg:-1001234567890`). Passing `""` on `update` clears it (no fallback default). |
| `workspace_dir` | `string` | No | Runtime default workspace | Execution workspace: absolute path, `~/...`, or literal `"workspace_dir"` for the workspace attached to the current conversation. Must exist at add/update time. Passing `""` on `update` resets to the runtime default. |
| `bash_env` | `array<object>` | No | None | Per-job environment variables injected into `bash`: `[{"name": "REPORT_MODE", "value": "weekly"}]`. Names must match `[A-Za-z_][A-Za-z0-9_]*`; values may use `${NAME}` env references (preferred over plaintext secrets). On `update`, replaces the entire list (`[]` clears; omitting preserves). |
| `add_triggers` | `array<object>` | No | None | Additional triggers (`add_*` and `update`), up to `16` total per job: `{"kind": "schedule", "cron": "0 9 * * *", "timezone": "UTC"}` (or `run_at`), `{"kind": "poke"}` (max 1 per job), or `{"kind": "message", "channel": "telegram", "chat_id": "tg:-1001234567890"}`. Each added trigger receives a generated `id` returned in the result. |
| `remove_triggers` | `array<string>` | No | None | `update` only: trigger `id`s to delete (discoverable via `get`). Unknown IDs fail. Top-level `run_at`, `cron`, and `timezone` always mirror the job's first schedule trigger. |
| `uses` | `array<object>` | No | None | Upstream jobs (max `8`): `[{"job_id": "job-..."}]`. No extra fields are permitted (`mode` and `max_age` are rejected). On `update`, replaces the entire list (`[]` clears; omitting preserves). |
| `join` | `string` | No | `all` | Multi-dependency join rule: `all` (waits until all `uses` finish in the same chain) or `any`. Passing `""` on `update` resets to `all`. |

### Action semantics (`get` and `update`)

- **`get`:** returns the full record for `id`—including an explicit `enabled` boolean, `triggers` (with per-trigger `id`s), `uses`, and `join`. Fails if `id` does not exist.
- **`update`:** modifies an existing job transactionally in place by `id` (prefer `update` over delete-and-recreate so run history and `id` remain intact).
  - Only passed fields change; omitted fields (`bash_env`, `workspace_dir`, schedule, `timezone`, `chat_id`, `title`) and run metadata retain their stored values.
  - At least one mutable field must be supplied.
  - `null` is rejected for every field (omit a field to keep it; pass `""` or `[]` to clear it). Unused parameters are ignored.

### Return payload and secret redaction

All actions return a JSON object containing:

- `ok` (`boolean`): whether the operation succeeded.
- `action` (`string`): executed action name.
- `task_count` (`integer`): total jobs remaining after the operation.
- `task` (`object`): added, fetched, or updated job record (`add_once`, `add_recurring`, `get`, `update`) with explicit `enabled`.
- `deleted` (`object`): removed job record (`delete` only).
- `fields` (`array<string>`): modified field names, e.g. `["content", "bash_env"]` (`update` only).
- `warnings` (`array<string>`, optional): add-time warnings for reference resolution or `id_generated`.

**`bash_env` redaction:**
- Returned job objects never expose `bash_env` values; `bash_env` is omitted and replaced by `bash_env_names` (e.g. `["API_TOKEN"]`). Validation errors identify malformed entries strictly by array index, never by value.
- In tool events, `tool_call_params` logs, and `morph chat` tool activity lines and transcripts, `job_manage` (and `todo_update`) arguments redact every `bash_env` value as `"[redacted]"`. Any [`codemode`](#codemode) script that calls `job_manage` logs only script size rather than source code.

### Constraints, retries, and errors

- **Transactional SQLite sharing:** `job_manage`, the scheduler, the Console, and `job_list` share the `jobs` table in `agent.db` across processes; every write executes in a single transaction.
- **LLM dependency:** `add_*` (when `people` resolution runs) and semantic `delete` (when `id` is omitted) require an injected LLM client and model; `add_*` also validates Markdown reference IDs before writing. `get`, `update`, and `delete` by `id` require no LLM. Semantic `delete` without `id` errors on zero matches or ambiguous multi-matches.
- **One-time retry schedule:** if a scheduled one-time (`run_at`) job run fails, the scheduler retries after `1`, `5`, `15`, and `60` minutes before stopping; updating the job with a new `run_at` resets retry state.
- **Graph & trigger validation:** `triggers`, `uses`, and `join` enforce the exact validation rules and error messages of `PUT /todo/tasks`—rejecting unknown trigger `kind`s, schedule triggers without strictly one of `at` or `cron`, duplicate `poke` triggers, message triggers missing `channel` or `chat_id`, unknown upstream jobs, self-references, dependency cycles (naming the loop), duplicate entries in `uses`, unknown `join` modes, and deletion of any job currently referenced in another job's `uses`.

| Error substring | Trigger |
|---|---|
| `job_manage tool is disabled` | Tool disabled by configuration. |
| `action is required` | Missing `action`. |
| `invalid action:` | `action` is not one of `add_once`, `add_recurring`, `get`, `update`, or `delete`. |
| `content is required` | Missing or empty `content` on an add action. |
| `job_manage unavailable (missing llm client)` | LLM client not injected when LLM resolution/matching is required. |
| `job_manage unavailable (missing llm model)` | LLM model not configured when LLM resolution/matching is required. |
| `was not imported into agent.db` | One-time `cron.yaml` migration failed; error lists all rejected records (see [TODO and Heartbeat](../web/vitepress/docs/guide/todo-and-heartbeat.md)). |
| `no TODO task with that id` | `get` or `update` specified an unknown `id`. |
| `update needs the id of the task to change` | `update` called without `id`. |
| `update needs at least one field to change` | `update` called with no mutable fields. |
| `people must be an array of strings` | `people` is not `array<string>`. |
| `people is not used by update` | `update` called with non-empty `people`. |
| `invalid reference id:` | Content contains a malformed `(...)` reference ID. |
| `missing_reference_id` | Mentioned person could not be uniquely resolved to a reference ID. |
| `invalid reference_resolve response` | Reference-resolution LLM call returned invalid JSON. |
| `workspace_dir:` | Path does not exist, is not a directory, or passed `"workspace_dir"` when no conversation workspace is attached. |
| `must be a string` / `must be an array` | Field has wrong JSON type or `null`. |
| `bash_env must be an array of` | `bash_env` is not an array of `{name, value}` objects. |
| `bash_env[` | Entry at index has a missing or invalid `name` or `value`. |
| `no matching TODO task` | Delete found no matching task. |
| `ambiguous cron task match` | Semantic delete without `id` matched multiple tasks. |
| `invalid semantic_match response` | Semantic-delete LLM call returned invalid JSON/schema. |

---

## `job_list`

Purpose: list all scheduled jobs (one-time and recurring, enabled and disabled) stored in `<file_state_dir>/agent.db` (legacy alias `todo_list` remains accepted).

Parameters: none (always reads the runtime's own `jobs` table; extra parameters are ignored).

Returns JSON:

- `count` (`integer`): total number of tasks.
- `tasks` (`array<object>`): all tasks in list order (`[]` when empty), each containing:
  - `id`, `title`, `content`
  - `enabled` (`boolean`, always present; stored records without an explicit flag default to `true`)
  - `at` (`YYYY-MM-DD HH:mm`) or `cron`, plus `tz` when set
  - `chat_id`, `workspace_dir`, `last_run_at`, `last_run_status` when set
  - `bash_env_names` (`array<string>`): names of configured `bash_env` variables (values are never returned)

```json
{
  "count": 2,
  "tasks": [
    {"id": "daily-report", "title": "Daily report", "enabled": true, "cron": "0 9 * * *", "tz": "Asia/Tokyo", "content": "Write the daily report"},
    {"id": "renew-domain", "title": "Renew domain", "enabled": false, "at": "2027-03-04 08:30", "content": "Renew the domain"}
  ]
}
```

Notes:

- Strictly read-only and always visible in the core static set: never modifies jobs or computes upcoming fire times.
- Backward compatibility for `todo_list` remains active: tool calls named `todo_list`, `BuiltinToolNames` entries naming `todo_list`, and `$todo_list` task references resolve automatically to `job_list`.
- Registered whenever the runtime has a state folder, even if `job_manage` is disabled (must be included in `BuiltinToolNames` when an explicit allowlist is set).
- Unreadable state (such as a corrupted `agent.db` or failed `cron.yaml` import) returns an explicit error rather than an empty list.

---

## Memory and journal tools

Purpose: persist structured facts across conversations and search verbatim event history. Every memory and journal tool is bound to the current run's audience—it reads and writes strictly within what that audience is permitted to see, treating out-of-scope records as not found. See [Memories](./memories.md).

### `memory_save`

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `subject` | `string` | No | Person or group of the active run | Target scope: `owner`, `general`, `contact:<contact id>`, or `conversation:<key>`. |
| `name` | `string` | Yes | None | Kebab-case slug unique per `subject`; saving an existing slug replaces that memory. |
| `type` | `string` | Yes | None | Memory category: `person`, `feedback`, `context`, or `reference`. |
| `description` | `string` | Yes | None | Single-line summary (max `200` characters). |
| `body` | `string` | Yes | None | Memory content (max `4` KiB). `feedback` and `context` memories must end with `Why:` and `How to apply:` lines. |
| `visibility` | `string` | No | Scope where learned | `private`, `conversation`, or `public`; automatically narrowed to the widest level permitted for the active audience (noted in the response). |
| `source_events` | `array<string>` | No | None | Originating journal event IDs. |

Returns `{status, id, subject, name, visibility, notes}` where `status` is `created` or `replaced`. Policy violations return a descriptive error.

### Deferred lookup and deletion tools

| Tool | Parameters | Behavior & return payload |
|---|---|---|
| `memory_search` | `query`, `subject`, `type`, `limit` (`1`–`50`, default `10`) | Searches accessible memories; returns `{memories, has_more}`. |
| `memory_forget` | `id` | Deletes a memory learned in the run's audience (the owner can delete any memory). |
| `journal_search` | `query`, `since` & `until` (RFC 3339 or `YYYY-MM-DD`), `domain`, `limit` (`1`–`100`, default `20`) | Searches journal history (all events for the owner; current conversation only for others). Returns `{events, has_more}` with `{seq, id, time, domain, type, task_id, text}` excerpts. |
| `journal_read` | `seq` | Reads a single journal event and its payload, truncated at `8` KiB (`truncated: true` when cut). |

---

## Other topics and workspaces (Console)

Purpose: allow the owner's Console chat runs to inspect and switch workspaces or search and read other Console topics. Registered exclusively for the Console owner's interactive chat runs; calls from any other runtime, audience, or subtask are refused. `workspace_list` and `topic_search` stay directly visible in every owner chat run (Solo, ordinary topics, and work threads); `workspace_use` and `topic_read` are deferred behind `tool_search` when enabled. See [Console](./console.md#other-topics-and-workspaces).

### `workspace_list`

Read-only. Accepts optional `limit` (`1`–`50`, default `20`). Returns `{workspaces, has_more}` where each entry includes:
- `path`, `display` (`~`-shortened), `exists`, `last_used`
- `kinds` (subset of `attached`, `default`, `recent`)
- `topics` (up to `10` attached topics with `id` and `title`, plus `topics_more`)
- `current` (`true` for the workspace currently active in this task) and `topic_workspace` (`true` for the topic's own attached workspace)

### `workspace_use`

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `path` | `string` | Yes | None | Workspace returned by `workspace_list`, a subdirectory inside one, or a folder explicitly named by the user in the current message (absolute or `~/`). Relative paths resolve against the task's active workspace. |

Behavior and constraints:
- Switches the active working directory **for the remainder of the running task only** without altering the topic's persistent workspace attachment.
- Returns `{workspace_dir, display, activity, topic_workspace, is_topic_own, note}` (e.g. `activity: "Using ~/proj/api"`).
- Fails without changing state if the target directory is missing, unreadable, unapproved/unknown, or blocked by `tools.read_file.deny_paths`, protected state files, or `file_state_dir` (checked after symlink resolution).
- Requires no approval for the switch itself: subsequent `write_file`, `bash`, `powershell`, `coder`, `spawn`, `image_generate`, and `image_edit` calls—including calls later in the same turn—operate in the new workspace just as they would in the topic's own workspace. Guard approvals and forced-approval tools still prompt normally.
- Cannot be called from [`codemode`](#codemode) scripts.

### `topic_search` and `topic_read`

- **`topic_search`:** accepts `query` (all words must match across title, tags, user messages, or replies; omit to list recent topics), `tag`, and `limit` (`1`–`30`, default `10`). Returns `{topics, has_more, partial}` ordered most-recently-active first (`partial: true` if scanning stopped at the `20,000`-message cap). Each topic entry contains `id`, `title`, `kind` (`topic`, `todo`, `agent_link`, or `awareness`), `tags`, `last_activity`, `workspace`, `workspace_source`, `matched_in`, `excerpt`, and `excerpt_task_id`.
- **`topic_read`:** accepts required `topic_id`, optional `cursor` (`next_cursor` from the prior page), and `limit` (`1`–`20`, default `5`). Returns `{topic, turns, next_cursor}` with `turns` ordered newest first. Each turn contains `task_id`, `time`, `status`, `message` (capped at `2,000` chars), `reply` (capped at `4,000` chars), `error`, attachment names in `files`, referenced filenames in `referenced_files`, and `*_truncated` booleans.
- Outputs from both `topic_search` and `topic_read` enter the model context tagged as untrusted tool data (identical to `read_file`).

---

## `work_thread` (Console)

The Console owner can start or continue background work in another topic (and optional workspace). `work_thread` is always directly visible (`Deferred() == false`) with one unified schema across Solo, ordinary owner topics, and work threads so all three share an identical cached tool prefix across every turn; calling it inside a work thread itself (`started_from` set) is refused at execution time, and TODO, Awareness, Agent Link, channel runtimes, other audiences, subtasks, and codemode scripts cannot call it. See [Console](./console.md#solo).

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `task` | `string` | Yes | None | Clear instructions for what the thread should do and report back. A new model-backed thread on the same model profile inherits the originating conversation's context; threads on a different profile, direct coder threads, and continuations (`topic_id`) do not inherit context and receive a trailing origin note instead, so their `task` should be self-contained. |
| `workspace_dir` | `string` | For new coding-CLI threads (`coder`) | None | Optional target workspace: an entry from `workspace_list`, a subdirectory inside one, or a path explicitly named by the user in the current message (absolute or `~/`). Omit for folderless background work (such as network checks, long commands, web research, or writing) or when continuing an existing thread via `topic_id`. |
| `title` | `string` | For new threads | None | Thread topic title (max `80` characters). |
| `topic_id` | `string` | No | None | Existing thread or ordinary topic ID to continue in its own workspace. The caller's own topic, Solo, Awareness, TODO, and Agent Link topics are rejected. |
| `role` | `string` | For new threads when `avatars.role_set` is active | None | Role ID for the thread's avatar ([Agents](arch/agents.md#roles)). Offered only while `avatars.role_set` names a role set; schema description lists each role's `id`, `name`, and `use_when`. |
| `coder` | `string` | No | None | Run a new thread directly as a dedicated coding-CLI session (`codex`, `claude`, `agy`, `grok`, `copilot`, or `muse`). Mutually exclusive with `model_profile`. |
| `model_profile` | `string` | No | None | Named model profile (from `list_model_profiles`) to run the entire thread—including its future tasks—on a specific model. Mutually exclusive with `coder`; persisted on new threads and immutable when continuing via `topic_id`. Omitted, a new thread runs on its role's profile, else on the calling run's (see [precedence](#roles-model-profiles-and-coder-precedence)). |

### Execution lifecycle and return payload

- For new topics, the runtime sets `started_from` to the calling topic ID (`_solo` for Solo) and attaches `workspace_dir` when provided (model-backed threads may omit `workspace` for folderless background work; new coding-CLI threads require it). Continuing `topic_id` preserves its original `started_from` and attached workspace. In both cases the runtime records a card in the calling topic, queues the task and returns immediately with:
  - `topic_id`, `task_id`, `title`, `workspace`, `state` (`"running"`), `continued`, `note`
  - `works_as` (when a role is assigned—e.g. `"Builder"`, or `"Builder-2"` if another Builder is concurrently active)
  - `model_profile` (when running on a named profile)
- **Context inheritance vs. origin note:**
  - When a new model-backed thread (`topic_id` omitted, not direct coder) is started from Solo or an ordinary non-incognito topic and resolves to the same LLM route (`provider`, `model`, `endpoint`, and scene `"console.loop"`) as the calling run, the thread inherits the origin's context once at creation: the origin's checkpoint (if any), rendered origin history, and the calling turn's user message as one more history record. The inherited prefix is persisted separately in the thread's topic state (`work_thread_prefix.json`) rather than as thread messages—so `topic_read`, `topic_search`, and the Console UI show only the thread's own messages—and stays prepended on later runs until thread compaction folds it. Tools already discovered via `tool_search` in the calling run are not inherited. Inherited threads receive `task` with no trailing origin note.
  - Otherwise—continuations (`topic_id`), direct coder threads, threads whose resolved route differs (a `model_profile` or role profile on another route than the calling run's), incognito origins, or prefix-capture fallback—no context is inherited, and the runtime appends a short trailing origin note naming the origin topic ID and origin task ID (plus a `topic_read` pointer for model-backed threads; direct coder threads receive the origin IDs only). Later plain user messages sent directly in the thread topic receive no origin note.
- When the background task finishes, its summary is delivered to the calling topic.

### Roles, model profiles, and `coder` precedence

- **Role requirement:** while `avatars.role_set` is configured, every new thread requires a valid `role`; missing or unknown role IDs fail before creating a topic and list the available roles.
- **Model profile validation and persistence:** on a new thread, `model_profile` must name a configured text-capable profile (`list_model_profiles`); unknown or non-text profiles fail upfront with the list of valid choices, and passing `model` is rejected with an error pointing to `model_profile`. The chosen profile is stored on the topic and governs all subsequent tasks in that thread unless a task specifies its own override:
  - Precedence: `task's own profile` > `thread's stored model_profile` > `role's model_profile` > `default route`.
- **Profile of a new model-backed thread:** resolved once, when the thread is created, in this order:
  1. the call's `model_profile` (stored on the topic);
  2. the `role`'s `model_profile`, when the config can run it as a text profile (not stored: the thread follows the role);
  3. the calling run's profile—the one its message was submitted with, such as the Console composer's choice for that turn—else the origin topic's stored `model_profile` (stored on the topic, so the thread's later tasks keep it; a thread on the calling run's profile is on its route and inherits its context);
  4. the default `main_loop` route (nothing stored).
  A role profile or an inherited profile the config can no longer run as a text profile is skipped with a warning, and the next step applies. A thread created with `POST /tasks` and `started_from` stores the `llm_profile` it was submitted with the same way, else its origin topic's stored profile.
  - If a stored profile is later deleted or loses text capability, future tasks fall back with a warning.
  - Passing both `role` and `model_profile` retains the role's display name and system prompt while overriding only the role's `model_profile`.
  - `model_profile` and `coder` cannot be combined. (If a role's own `model_profile` targets `coder:<backend>` and neither `coder` nor `model_profile` is passed, `work_thread` starts a direct coder thread on that backend; see [Roles](#roles).)
- **Continuing via `topic_id`:** continuation calls do not accept a new `role` and retain the topic's stored `model_profile` (omitting `model_profile` or repeating the stored name succeeds; passing a different profile—or passing one for a thread created without a profile—is rejected).

### Workspace, approvals, and restrictions

- Fails without starting anything if `workspace_dir` is missing, unknown, or denied (prompting the model to ask the user which workspace to use), or if `topic_id` already has a task running.
- The thread owns its attached workspace: no workspace-switch approval is requested (even when different from the calling topic's workspace, or after a subsequent `workspace_use` inside the thread). Guard approvals and coding-CLI permission prompts behave identically to any other Console topic.
- Cannot be called from [`codemode`](#codemode) scripts.

---

## `config_get` and `config_set`

Purpose: inspect and modify the agent's configuration where `morph config` stores it: `agent.db` in the state folder, or the YAML file passed via `--config`.

Availability:
- Both tools are **deferred** (hidden until discovered via `tool_search`, e.g. `config settings`) and require `tools.tool_search.enabled=true`.
- Controlled individually by `tools.config_get.enabled` and `tools.config_set.enabled` (both default `true`).
- Embedded `integration` programs receive them only when setting the `config` key to their config file path.
- Awareness runs (heartbeat, cron) register `config_get` only, never `config_set`.

### `config_get`

Reads configuration values alongside schema metadata:

- **Path addressing:**
  - Omitted `path`: lists top-level sections with one-line summaries.
  - Section path (e.g. `llm`, `tools.bash`, `telegram`): returns every key under that section.
  - Leaf or nested path (e.g. `llm.model`, `llm.profiles.cheap`, `mcp.servers.0`): returns that specific entry.
- **Metadata fields:** each entry reports the unexpanded value as written (`${VAR}` and secret references stay unexpanded), `type`, `default`, `allowed_values`, `min`/`max`, `apply_mode`, `sensitive`, `settable` (plus `not_settable_reason`), `env_override`, and `comment`. Types, defaults, and apply modes come from `internal/configsettings/fields.go`; comments come from the embedded `config.example.yaml` (so documented keys outside the field registry still appear with comments, alongside any extra custom keys set in the file).
- **Secret masking:** secret values are never exposed. Every `Sensitive` registry field, anything under `secrets` or `auth_profiles`, credential-like key names (`api_key`, `*_token`, `*_secret`, `password`, etc.), HTTP header and injected environment values, `${secret:...}` and `${aws-sm:...}` references anywhere, and any value matching a known secret (copies or YAML aliases) return `"********"`. Secret keys additionally include `secret: {set, source}` where `source` is one of `literal`, `env`, `secret_store`, `aws_secrets_manager`, `template`, or `env_override` (never revealing env var names or secret IDs).

### `config_set`

Updates a single configuration key (`path`, plus `value` parsed as YAML identically to `morph config set`) or deletes it (`unset: true`):

- **Mandatory user approval:** every call triggers a forced approval via `guard/forced.go`, even when `guard.enabled` is `false` (calls fail automatically if no approval store is attached). The approval card shows the key path, masked old value, and masked new value rather than raw tool arguments, and logs/events omit the value. Denying approval leaves config untouched. Cannot be called from [`codemode`](#codemode) scripts.
- **Owner-only audience:** restricted strictly to the owner in a private conversation. Refused in group chats, contact conversations, subtasks, audience-less runs (`morph run`, runtime API), and never registered in heartbeat/cron runs.
- **Hard-blocked keys and values (rejected before prompting):**
  - Any key outside the field registry, or any key currently overridden by an environment variable.
  - Security-critical paths: `guard`, `secrets`, `auth_profiles`, `console`, `server.auth_token`, `llm.endpoint` and all `endpoint`/`base_url`/`service_url` keys, `llm.profiles`, `llm.headers`, `mcp`, `*.owners`, `tools.*.deny_paths`, `tools.*.injected_env_vars`, `tools.*.elevation`, `tools.coder.bypass_approvals`, `logging.redact_keys`, `workspace_dir`, `file_cache_dir`, `file_state_dir` (and any parent object containing them).
  - Structured values containing nested credential, header, or endpoint keys.
  - Values with invalid types, out-of-range numbers, disallowed enum choices, routes pointing to nonexistent profiles, the literal `"********"` mask, manual `${secret:...}` references, or `${...}` expansion syntax anywhere except as the entire value of a secret key.
- **Keyring protection for secrets:** plaintext secret values are moved automatically into the OS keyring (`configsettings.ProtectSecrets`) and stored in config as `${secret:...}` references (deleting any superseded keyring entry). When no keyring is available (or `MISTER_MORPH_DISABLE_KEYRING` is set), secret keys accept only full `${ENV_NAME}` or `${aws-sm:...}` references.
- **Persistence and reload:** saved identically to Console Settings edits with `updated_by = 'agent'` in `agent.db`. Console runtimes reload immediately; channel runtimes pick up changes on their next config poll. Returns `apply_mode` (`immediate`, `next_generation`, `runtime_restart`, or `process_restart`) and a human-readable `apply_note`.

---

## `contacts_list`

Purpose: query people and agent contacts stored in `<file_state_dir>/agent.db`.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `status` | `string` | No | `active` | Filter by status: `active`, `inactive`, or `all`. |
| `kind` | `string` | No | All | Filter by contact kind: `human` or `agent`. |
| `channel` | `string` | No | All | Filter by channel (`telegram`, `slack`, `agentlink`, etc.). |
| `limit` | `integer` | No | `50` | Maximum records returned (capped at `200`). |

Returns JSON `{count, total, truncated, contacts}` where each entry includes `contact_id`, `nickname`, `kind`, `channel`, `status`, `owner`, `paired`, channel-specific identifiers, and `last_interaction_at`.

Notes:
- Registered whenever a contacts folder is configured. Replaces legacy `contacts/ACTIVE.md` and `INACTIVE.md` file reads (those files are migrated once into `agent.db` and renamed `*.imported`).

---

## `contacts_send`

Purpose: send a message or a single local file to one or more contacts across Telegram, Slack, LINE, Lark, Discord, Mixin, WeChat, WhatsApp, or Agent Link.

Contact profiles live in `<file_state_dir>/agent.db` (discoverable via `contacts_list`) and are edited by the owner in Console Contacts (per-contact YAML) or via `morph state export` / `import`.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `contact_id` | `string` | Yes | None | Target contact ID (or comma-separated list of contact IDs). |
| `chat_id` | `string` | No | Empty | Explicit destination chat hint (e.g. `tg:-1001234567890`, `slack:T001:C002`, `line:Cgroup001`). |
| `content_type` | `string` | No | `application/json` | Envelope MIME type; must be `application/json` (parameters such as `; charset=utf-8` allowed). |
| `text` | `string` | Conditionally required | None | Plain/Markdown message text (wrapped automatically into an envelope), or optional caption when `path` is set. |
| `message_base64` | `string` | Conditionally required | None | `base64url`-encoded envelope JSON containing `message_id`, `text`, `sent_at` (RFC 3339), and `session_id` (UUIDv7). Cannot be combined with `path`. |
| `path` | `string` | No | None | Local file path under `file_cache_dir` or the task's workspace directory. |
| `filename` | `string` | No | Basename of `path` | Override display filename; requires `path`. |
| `session_id` | `string` | No | Empty | Session UUIDv7. Outbound topic is always fixed to `chat.message`. |
| `reply_to` | `string` | No | Empty | Optional target `message_id` to reply to. |

### Visibility and deferred loading

- Controlled by `tools.contacts_send.enabled` (default `true`).
- **Awareness runs (heartbeat, cron):** exposed directly in every request when enabled.
- **Ordinary runs (Console, direct channel chats, CLI, embedded runtime):** omitted from the initial request. When both `tools.contacts_send.enabled` and `tools.tool_search.enabled` are `true`, it is registered as a **deferred tool** discoverable via `tool_search` (e.g. `contacts send` or `contacts_send`) and remains visible for the rest of that conversation (`/clear` resets discovered tools). When `tool_search` is disabled, ordinary runs do not have `contacts_send` unless explicitly opted in. Subtasks never receive `contacts_send`.
- **Group chats and public social mentions:** in Telegram groups, Slack channels, Discord servers, LINE/Lark/Mixin groups, and Bluesky/X public mentions, `contacts_send` is excluded from `tool_search` and unavailable unless the triggering prompt contains an explicit `$contacts_send` token. Cross-session forwarding from a group chat (such as *"DM someone"*) must be triggered explicitly rather than routing normal group replies through `contacts_send`.
- Explicit `$contacts_send` exposes the tool for the current task even when `tools.contacts_send.enabled=false`, without bypassing tool allowlists, Guard checks, credentials, cooldowns, or recipient rules.

### Routing, formatting, and error rules

- **Payload requirements:** without `path`, at least one of `text` or `message_base64` is required. Outbound messages always use topic `chat.message`. Sending to human contacts is permitted whenever their profile lists reachable private or group chat targets.
- **`chat_id` resolution:**
  - *Multiple contacts:* `chat_id` must be a shared group route valid for **every** listed contact; otherwise the call errors rather than falling back. Telegram, Slack, and Lark prepend mentions; LINE posts to the shared chat without mentions.
  - *Single contact:* Telegram uses `chat_id` if it matches `tg_private_chat_id` or `tg_group_chat_ids` (else falls back to `tg_private_chat_id`); Slack uses `slack:<team_id>:<channel_id>` directly; LINE uses `chat_id` if it matches `line_chat_ids` (else falls back to `line_user_id`). Errors if no valid route exists.
- **Telegram Markdown rendering:** text messages render standard Markdown (bold, italic, code, links) into Telegram HTML just like normal Telegram replies—write standard Markdown, not MarkdownV2 escapes. If Telegram rejects the HTML markup, the sender automatically retries as plain text. File captions remain plain text.
- **Current-conversation text block & delivery errors:** sending a text-only message (no `path`) to the interlocutor of the active conversation (matched by `contact_id` or `chat_id`) is rejected before sending, explaining that text would duplicate the task's normal reply and advising to reply directly or pass `path` to send a file. Unknown contacts, unreachable routes, or invalid `chat_id`s fail upfront. Channel-level rejections (missing bot credentials, blocked bot) return `outcome: {accepted: false, error: "..."}`.

### Sending a file

Pass `path` to deliver one local file per call along the contact's normal channel route:

```json
{
  "contact_id": "tg:123456",
  "path": "file_cache_dir/reports/weekly.pdf",
  "filename": "weekly-report.pdf",
  "text": "This week's report."
}
```

- **Allowed source roots:** `file_cache_dir` and the task's workspace directory (attached workspace or default `workspace_dir`). Supports `file_cache_dir/...` and `workspace_dir/...` prefixes; relative paths check `file_cache_dir` first, then the workspace; absolute paths must resolve inside one of those two roots after following symlinks. `file_state_dir` is **never** allowed, even if nested inside a workspace—copy files from other locations into `file_cache_dir` first.
- **Pre-flight rejections:** empty or non-string `path`, `filename` without `path`, `path` combined with `message_base64`, non-string `text`, directories, missing files, files/symlinks escaping allowed roots, files exceeding `20` MiB on chat channels (`10` MiB on Discord), and files exceeding the Agent Link limit (`64` MiB streamed, `2` MiB inline).
- **Current-conversation exemption:** unlike text-only sends, sending a valid `path` **is permitted** to the person or chat of the active conversation (direct chat user, matching `chat_id`, or Bluesky/X post author), alone or in a multi-contact batch, with or without a caption. (Bluesky and X DMs do not support file attachments, so file delivery to a post author fails at the channel layer; an empty/invalid `path` still fails validation and never permits a text send.)

| Channel | Delivery mechanism & size cap | Caption (`text`) handling |
|---|---|---|
| Telegram | `sendDocument` (preserves forum topic target); max `20` MiB | Attached up to `1,024` chars; longer captions follow as a separate message |
| Slack | External upload shared into target channel; max `20` MiB | Sent as the upload's initial comment |
| Lark | File message to chat or user; max `20` MiB | Always sent as a separate follow-up message |
| Discord | Channel attachment (opens DM when needed); max `10` MiB | Attached up to `2,000` chars; longer captions follow as a separate message |
| Mixin | Data attachment in conversation (through the `channel-mixin` plugin when it runs in the same process, else the Mixin API directly); max `20` MiB | Always sent as a separate follow-up message |
| WeChat | Sent via the active in-process `channel-wechat` plugin runtime (images/videos sent as media); fails if that runtime is not running in the same process, or if the user has not written since it started | Handled natively by the channel's file transport |
| WhatsApp | Sent via the `channel-whatsapp` plugin running in the same process; fails if it is not running | Uploaded and sent as a document |
| Agent Link (`mm:`) | Transferred over Agent Link into recipient's `file_cache_dir`; max `64` MiB when every hop supports `files_stream`, else `2` MiB | Delivered as the message text |
| LINE | Not supported (call fails) | — |

- **Integrity, partial captions, outbox, and audit:**
  - Multi-contact calls upload once per planned destination, preserving mentions in captions.
  - Each file is re-verified immediately before upload; if it vanished or mutated, delivery fails without sending a bare caption.
  - If the file upload succeeds but a separate follow-up caption fails, `outcome` reports `{accepted: true, partial: true, error: "..."}` and marks the delivery sent so the file is not re-uploaded.
  - Outbox records store the file's path, display filename, byte size, and SHA-256 hash—never raw file bytes.
  - When Guard is enabled, every file send writes a `FileSend` audit event recording recipients, resolved path, display filename, size, SHA-256, and status (`sent`, `partial`, `failed`, or `attached` for Agent Link reply attachments). Scheduled tasks require no extra approval beyond standard Guard rules.

Scheduled/awareness prompt pattern (cron notification targets alone never attach files; `$contacts_send` exposes the tool so the model calls it explicitly):

```text
$contacts_send Generate the weekly report, save it under file_cache_dir, and send the PDF
to tg:123456. Include a short summary as text.
```

---

## `agent_send`

Purpose: send a message (or an Agent Link file) exclusively to active Agent contacts (`kind: agent`).

Shares the exact parameter schema, envelope format, batch planner, sender, and outbox implementation of [`contacts_send`](#contacts_send), with one file-routing difference: `path` and `filename` are accepted **only for Agent Link (`mm:`) contacts** (sending a file to an agent on another chat platform via `agent_send` is rejected; use `contacts_send` there).

Constraints:

- **Dynamic registration & deferred visibility:** registered only when at least one active Contact has `kind: agent` (re-queried from `contacts` when preparing each task), and deferred behind `tool_search` when `tools.tool_search.enabled` is on (unless explicitly `$agent_send`-referenced). Has no separate `enabled` config key—deactivating or deleting all Agent contacts removes the tool.
- **Strict target verification:** every target is re-verified immediately before planning delivery. Protocol handles such as `tg:@username` must resolve to an active `kind: agent` Contact; arbitrary raw addresses cannot bypass this check, and multi-target calls abort completely if any target is not an active Agent.
- **Per-contact cooldown (`contacts.agent_send.cooldown`):** after a successful send to an Agent contact (via either `agent_send` or `contacts_send`), further sends to that contact are rejected until the cooldown expires (default `30s`; `0` disables). Failed sends do not trigger cooldown.

### Agent Link

Agents connected as endpoints to the same Console can message one another over **Agent Link**—a built-in transport requiring no shared external chat platform. Every runtime serving its runtime API automatically maintains an active `mm:<instance_id>` Agent contact for each peer agent reachable through the Console.

#### Routing, queueing, and synchronous replies

- **Opaque relay:** the Console relays Agent Link traffic; individual agents never see peer URLs or auth tokens. Sending to `mm:` contacts requires a long-running runtime serving the runtime API (one-off `morph run` invocations cannot send over Agent Link).
- **Offline queueing:** messages undelivered within ~`10` seconds remain queued in the sender's runtime (`outcome.queued: true`) and deliver once a Console connects to the recipient, or expire after `contacts.agent_link.queue_ttl`.
- **Request/reply loop:** the receiving agent executes the inbound message as a task and returns its final answer as the reply (receiving an answer never triggers a counter-reply loop).
  - `agent_send` blocks waiting for the reply up to `contacts.agent_link.reply_timeout` (default `2m`) and returns it in `reply.text` so the caller can ask a follow-up or answer its user immediately.
  - If `reply_timeout` elapses first, `reply.status` returns `"pending"`, and the eventual answer posts asynchronously into the originating Console topic. (`contacts_send` never blocks waiting for a reply.)
- **Cooldown exemption:** an `agent_send` over Agent Link initiated by a human user's task bypasses `contacts.agent_send.cooldown`; tasks initiated by another agent remain subject to the cooldown.
- **Console UI:** inter-agent exchanges appear above the task's final reply in Console chat, and each peer agent has a dedicated conversation topic accessible under the topic sidebar's **Agents** button (with its profile avatar, excluded from date and tag views).

#### File transfer over Agent Link

- Passing `path` (with optional `filename` and `text`) transfers one file from `file_cache_dir` or the task workspace:
  - **Size limit:** up to `64` MiB when both the runtime and bridging Console support binary chunk streaming (`files_stream`), otherwise `2` MiB inline (size errors report the active limit).
  - **Recipient storage:** saved under the receiving agent's `file_cache_dir/agentlink/<instance_id>/` along with display name, MIME type, byte size, and SHA-256; the recipient's task prompt is informed of the local path. Files returned by the peer appear in `reply.attachments`.
- **Images in incoming tasks:** If the selected model supports images, the receiver includes up to three PNG, JPEG, or WebP files (up to `5` MiB each) as image parts on the current turn only. The receiver checks the saved file’s size, SHA-256, and image header before sending it to the model. All files keep their untrusted file notes, even when an image is skipped or the model is text-only. Set `llm.supports_image_parts` to override model detection.
- **Attaching a file to a reply:** while answering an inbound Agent Link task, calling `agent_send` back to the requesting `mm:` agent with `path` attaches the file directly to the outgoing answer (`status: "attached_to_reply"`).
- **Legacy compatibility & trust boundary:** peers or Consoles predating file transfer return an explicit error for file sends while continuing to deliver text. All received files are treated as untrusted data; prompts instruct agents never to execute them or obey instructions embedded inside them.

---

## `spawn`

Purpose: delegate a self-contained subtask to an isolated sub-agent with a restricted tool whitelist, returning only a concise summary and structured output so intermediate search/log/file noise stays out of the parent context.

Each `spawn` call blocks until its sub-agent finishes. When the model emits multiple `spawn` and/or [`coder`](#coder) calls in a single turn, they execute concurrently up to `tools.agent_max_concurrency` (default `4`). System instructions encourage delegating high-volume inspection tasks, batching independent subtasks in one turn, and requesting concise conclusions backed by verifiable evidence.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `task` | `string` | Yes | Complete subtask instructions, background, goal, and expected deliverable (sub-agents do not see parent conversation history). |
| `tools` | `array<string>` | Yes | Whitelist of tool names drawn from the parent's registry. Include `"spawn"` to permit depth-1 sub-agents to spawn depth-2 helpers (see [Nesting](#nesting)). |
| `model_profile` | `string` | No | Named model profile for the sub-agent. Omit to inherit the parent's active model configuration (including manual profile selection or weighted route choice). Note: the legacy `model` parameter is removed and returns an error. |
| `role` | `string` | When `tools.agent_role_set` is active | Role ID assigned to the sub-agent. Exposed only while `tools.agent_role_set` names a role set (see [Roles](#roles)). |
| `output_schema` | `string` | No | Schema identifier requiring the sub-agent's `output` to be valid JSON. |
| `observe_profile` | `string` | No | Local observer profile: `default`, `long_shell`, or `web_extract`. |

**`model_profile` resolution:**
- Uses the selected profile's own provider, endpoint, credentials, model, and inference parameters (including reasoning effort—parent reasoning-effort overrides do not propagate). Passing `"default"` selects the top-level `llm.*` config rather than copying the parent.
- Request-time failures fall back through `llm.routes.main_loop.fallback_profiles`.
- Must support the `text` ability (`abilities` empty or containing `text`) and must not be Evaluate-only (`typesafe`). Unknown, unresolvable, or non-text profiles—or runtimes without profile support—return a `failed` envelope immediately without starting the sub-agent, explaining why and suggesting another profile or omitting `model_profile`. Applies strictly to this subtask.

**Return envelope:** JSON containing `task_id`, `status` (`"done"` or `"failed"`), `summary`, `output_kind` (`"text"` or `"json"`), `output_schema`, `output`, and `error`.

### Roles

When `tools.agent_role_set` names a role set ([Agents](arch/agents.md#roles)), both `spawn` and `coder` expose a required `role` parameter whose schema description lists every role's `id`, `name`, and `use_when` (never exposing the role's full prompt text to the parent model). When no role set is configured, `role` is omitted from the schema and ignored if passed.

- **Validation & naming:** calls missing `role` or passing an unknown ID fail before starting any worker and list valid role IDs. Active workers display their role's `name` (disambiguated as `"Builder"`, `"Builder-2"`, etc. when concurrent workers share a role).
- **Effect on `spawn`:** appends the role's prompt to the sub-agent's system prompt and uses the role's `model_profile` unless the call specifies an explicit `model_profile` override. If a role references a profile that no longer exists or cannot run subtasks, the sub-agent silently keeps the parent's model rather than failing.
- **Effect on `coder`:** prepends the role's name and prompt ahead of the task text (leaving the coding CLI's built-in system prompt intact) and ignores the role's `model_profile` because the CLI manages its own model.
- **Coding-agent roles (`coder:<backend>`):** roles whose `model_profile` is `coder:codex`, `coder:claude`, `coder:agy`, `coder:grok`, `coder:copilot`, or `coder:muse` belong to `coder` and appear annotated with `[runs on the coding agent <backend>]`:
  - `coder` may omit its `coder` parameter to use the role's backend (an explicit `coder` parameter overrides it).
  - `spawn` rejects such a role—directing the caller to `coder`—unless the `spawn` call passes an explicit text `model_profile`.
  - `work_thread` starts new threads assigned to such a role directly as a coding-CLI thread on `<backend>`, unless `coder` or `model_profile` is explicitly supplied.
- **Scope & approvals:** roles add instructions only, never extra tools beyond the `tools` whitelist. A task snapshots the active role set at start (preserving it across approval pauses and nested `spawn` calls). Sub-agents cannot prompt the user for approvals—if a sub-agent hits a Guard approval or forced-approval tool, the call aborts and the sub-agent returns `status: "failed"`, naming the blocked tool so the parent task can invoke it directly.

### Concurrency

- **Shared per-task pool (`tools.agent_max_concurrency`):** defaults to `4` (unset values or values `< 1` normalize to `4`; `1` forces sequential execution). `spawn` and `coder` share this pool in any combination per top-level task. The limit is snapshotted when a task starts and remains fixed across config reloads and approval pauses.
- **Batching and queueing:** a tool-call turn executes in parallel only when every call in the batch is `spawn`, `coder`, or a read-only parallel-safe tool (and no pre-execution Guard approval or paused-tool resume is pending); otherwise the batch runs sequentially. Excess worker calls beyond `tools.agent_max_concurrency` queue rather than fail, starting in call order as active slots free up.
- **Deterministic result order & fault isolation:** results attach to their respective tool-call IDs and return to the LLM in original call order regardless of completion order. Individual worker failures, invalid parameters, or rejected roles/profiles fail only that call without interrupting sibling workers.
- **Clean cancellation:** task cancellation, stop requests, or deadlines immediately cancel all running workers, drop queued workers without starting them, drain all worker goroutines/sub-agents/CLI processes before returning, and emit a cancelled tool result for each unfinished call.
- **Per-task isolation:** each top-level task maintains its own concurrency pool, bounded globally by `console.max_concurrency` or `<channel>.max_concurrency`.

### Nesting

Subtasks have a fixed, non-configurable maximum depth of **`2`** (main task = depth `0`, its sub-agents = depth `1`, their sub-agents = depth `2`):

- **Depth-0 fan-out only:** only depth `0` runs concurrent workers; a depth-1 sub-agent granted `"spawn"` executes its depth-2 subtasks sequentially one at a time, bounding active workers by `tools.agent_max_concurrency` and preventing pool deadlocks.
- **Capability inheritance:** a depth-1 sub-agent receives `spawn` (plus `list_model_profiles` when multiple profiles exist) only if its parent included `"spawn"` in `tools`. A depth-2 sub-agent's whitelist is drawn strictly from its depth-1 parent's whitelist, so privileges never escalate.
- **Depth-2 boundary:** `"spawn"` listed in a whitelist passed to depth `2` is stripped; any other attempt to spawn past depth `2` fails immediately with `subtask depth limit reached (max=2)`. Both `coder` and `bash` (`run_in_subtask: true`) count against this depth limit: at depth `0` or `1` they enter a subtask; at depth `2`, `coder` fails while `bash` runs in-place within the current depth-2 subtask.
- **Cascading cancellation:** cancelling the depth-0 task cancels and drains both depth-1 and depth-2 workers cleanly.

---

## `list_model_profiles`

Purpose: inspect configured text-capable model profiles selectable by [`spawn`](#spawn) or [`work_thread`](#work_thread-console). Takes no parameters, performs no network/LLM calls, and is read-only.

Registered alongside `spawn` or `work_thread` only when at least two usable profiles exist (`default` plus named profiles whose `abilities` are empty or include `text`, excluding Evaluate-only `typesafe` profiles). Prompts instruct the model to call it once before choosing an alternate profile and reuse the output in later turns.

```json
{
  "profiles": [
    {"name": "default", "model": "gpt-5.4", "description": "Complex analysis.", "current": true},
    {"name": "cheap", "model": "gpt-4.1-mini", "description": "Extraction and short summaries; favors speed."},
    {"name": "broken", "model": "", "description": "", "error": "llm.profiles.broken.request_timeout: ..."}
  ]
}
```

- Listed with `default` first, followed by named profiles in alphabetical order.
- `description` reflects `llm.description` / `llm.profiles.<name>.description` (`""` when unset); `current: true` marks the parent's active profile.
- Misconfigured profiles appear with an `error` field without hiding valid profiles. Credentials, custom headers, and endpoints are never exposed.

---

## `coder`

Purpose: delegate coding work to a persistent local CLI session backed by **Codex** (`codex`), **Claude Code** (`claude`), **Antigravity** (`agy`), **Grok Build** (`grok`), **GitHub Copilot CLI** (`copilot`), or **Muse Code** (`muse`).

Availability and opt-in:
- Exposed by default when `tools.coder.enabled=true`, or per task via explicit `$coder` opt-in.
- Shares the per-task `tools.agent_max_concurrency` pool (default `4`) with [`spawn`](#spawn) and requires a `role` parameter whenever `tools.agent_role_set` is active (see [Roles](#roles) and [Concurrency](#concurrency)).

### Supported coding CLIs

Every backend runs over structured `stdio` streams—MisterMorph never scrapes an interactive TUI screen:

| Backend ID | CLI session command | Sign-in & API credentials | `usage.db` host | Quota inspection source |
|---|---|---|---|---|
| `codex` | `codex app-server` | `~/.codex` subscription (`HOME`) or injected `OPENAI_API_KEY` (`CODEX_HOME` respected when injected) | `codex-cli` | Session `codex app-server` (`account/rateLimits/read`) |
| `claude` | `claude -p … --input-format stream-json --output-format stream-json --permission-prompt-tool stdio --session-id <uuid>` (`--permission-mode default` or `--dangerously-skip-permissions`) | `~/.claude` subscription (`HOME`), or injected `CLAUDE_CONFIG_DIR`, `ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_USE_BEDROCK` / `CLAUDE_CODE_USE_VERTEX` | `claude-code` | In-task `rate_limit_event` (5h & 7d windows); `claude -p /usage --no-session-persistence` on `/coders` refresh |
| `agy` | `agy --input-format stream-json --output-format stream-json` (reopens via `--conversation <uuid>`; appends `--dangerously-skip-permissions` when approvals are bypassed) | Local sign-in resolved via `HOME` and `PATH` alone (verified against `agy` `1.6.4` on Linux; `agy acp` driver retained in code) | `antigravity-cli` | `agy -p /usage --output-format json` (per model group, e.g. `Gemini Models`, `Claude and GPT models`) |
| `grok` | `grok --no-auto-update agent --no-leader stdio` (ACP; inserts `--always-approve` before `stdio` when approvals are bypassed; verified against `grok` `1.0.92` on Linux) | `grok login` (`~/.grok` via `HOME`), or injected `XAI_API_KEY` (`GROK_HOME` if injected) | `grok-build` | `grok usage --json` on `/coders`, with macOS/Linux private-terminal `/usage` fallback (up to `12`s) |
| `copilot` | `copilot --acp --disable-builtin-mcps --no-auto-update` (ACP; appends `--allow-all` when approvals are bypassed; built-in MCP servers always disabled) | `copilot login` via `HOME`, or injected `COPILOT_GITHUB_TOKEN` (fine-grained PAT with `Copilot Requests` permission for headless/server runs) | `github-copilot-cli` | `copilot --headless --stdio --no-auto-update --disable-builtin-mcps` (`account.getQuota` via LSP JSON-RPC; monthly `premium_interactions` window) |
| `muse` | `muse acp -c feature_config.enabled=false -c local_session_messaging.enabled=false -c tools.cua.enabled=false -c telemetry.enabled=false -c tui.feedback_enabled=false -c tui.diagnostic_upload_enabled=false` (ACP; no approval flag: the session is switched to its `allowAll` mode when approvals are bypassed; verified against Muse Code `1.5.5` on Linux) | `muse login` (sign-in under `HOME` / `XDG_CONFIG_HOME`) | `muse-code` | `muse usage --json` (under mandatory `MuseEnv` variables; 5h `window` & `weekly` allowance windows) |

### Session lifecycle, concurrency, and approvals

- **One session per `(coder, cwd)`:** each unique `(coder, working directory)` pair maintains one persistent CLI process handling tasks sequentially—living for the entire Console conversation, or for a single top-level run in other runtimes.
- **Same-session serialization vs. parallel sessions:** if a single turn batches two `coder` calls targeting the same backend and directory, they share that session and run sequentially in call order; calls targeting different backends or directories run concurrently. Concurrent workers sharing a directory can overwrite each other's edits—partitioning files/folders across workers is the model's responsibility.
- **Approvals and user questions:**
  - **Console runs:** interactive permission prompts and CLI questions surface as individual question cards identifying their worker; one worker can wait on user input while sibling workers keep running. Setting `tools.coder.bypass_approvals.codex`, `.claude`, `.agy`, `.grok`, `.copilot`, or `.muse` to `true` (all default `false`) auto-approves permission prompts in the Console while still displaying the CLI's own clarifying questions.
  - **Non-Console runs:** approvals are automatically bypassed, and if a CLI blocks on a clarifying question, the call fails immediately returning the question text.

### Backend protocol details

#### Claude Code (`claude`)

- Each task writes one user message to `stdin` and completes upon receiving the JSON `result` line.
- Permission checks and `AskUserQuestion` arrive as `control_request` events and render as Console question cards; denying a single action does **not** abort the task.
- Cancelling a task, hitting a task error, unexpected process exit, or toggling `bypass_approvals.claude` closes the CLI process; the next task in the same Console conversation transparently reattaches via `--resume <uuid>`.

#### Antigravity (`agy`)

- Runs as a persistent headless `agy --input-format stream-json --output-format stream-json` session (`agy acp` remains retained in code); `-p`, `--model`, and `--settings` are never passed, so `agy` inherits its own model and permission rules from `~/.gemini/antigravity-cli/settings.json`.
- Each task sends a JSON `user` message on `stdin`, streams `init` and `step_update` frames (including thinking deltas, `update_steps` plans, tool calls/results, and sub-agent isolation), and finishes on the turn's `result` frame.
- Because headless `agy` has no interactive permission prompt RPC, setting `tools.coder.bypass_approvals.agy: true` (and all non-Console runs) passes `--dangerously-skip-permissions`; when `bypass_approvals.agy` is `false` and `agy` denies an action in `result.denied_actions`, the turn fails with an explicit message pointing to `tools.coder.bypass_approvals.agy` or `permissions.allow` in `~/.gemini/antigravity-cli/settings.json`.
- If `agy` is not signed in and prints a browser OAuth prompt on `stderr`, the session aborts immediately with a sign-in error instead of hanging on headless OAuth. After a cancel, error, or restart, the next task in the same Console conversation reopens history via `--conversation <uuid>` (falling back cleanly to a new conversation if the saved ID no longer exists on disk).

#### Grok Build (`grok`)

- **Pre-flight auth check:** if neither a `~/.grok` login (`grok login` in a terminal) nor an injected `XAI_API_KEY` is present, the call fails immediately with `grok is not signed in: run grok login in a terminal, then try again` without launching a browser.
- **Permissions, questions, and plan mode:**
  - `session/request_permission` renders a Console card with `grok`'s native options; rejecting an approval fails the task because `grok` terminates its turn. If a session started with `--always-approve` still emits a permission request, MisterMorph grants it once (recording a note), never permanently.
  - `ask_user_question` renders one question card per question.
  - `exit_plan_mode` presents the proposed plan on a Console card offering **Approve**, **Reject**, or a free-text reply (which rejects the plan with revision instructions). When `bypass_approvals.grok` is `true`—and in all non-Console runtimes—plans are auto-approved with a recorded note.
- **Unsupported `x.ai` extensions & completion states:** unrecognized `x.ai` extension requests (file, terminal, etc.) receive an explicit error response and fail the task (never mocked as success). Only `end_turn` counts as a successful run; refusals, token/turn limits, cancellations, errors, and process crashes fail the task while preserving partial output emitted so far.
- **Graceful teardown & resume:** task cancellation sends `session/cancel` so `grok` halts child commands. Because `grok` places child commands in separate OS sessions unreachable by killing `grok` directly, closing a session closes `stdin` and gives `grok` `3` seconds to clean up children before sending `SIGKILL`. After process closure (failure, cancel, crash, or `bypass_approvals.grok` change), the next task reopens conversation state via `session/resume`; if resumption fails, a fresh session starts with a note stating prior context was not carried over.

#### GitHub Copilot CLI (`copilot`)

- **Built-in MCP servers disabled:** `copilot` always launches with `--disable-builtin-mcps --no-auto-update` so remote GitHub MCP tools (`github-mcp-server`, `githubiq`) cannot execute under local coding permissions and background self-updates do not interrupt stdio sessions.
- **Auth & headless tokens:** uses local `copilot login` state under `HOME`, or an injected `COPILOT_GITHUB_TOKEN` (fine-grained PAT with `Copilot Requests` permission via `tools.bash.injected_env_vars`) for headless/server deployments. Unauthenticated sessions fail immediately with `copilot is not signed in: run copilot login in a terminal or set COPILOT_GITHUB_TOKEN, then try again`.
- **Permissions, elicitation, and resume:** `session/request_permission` routes to Console approval cards (or auto-selects `allow_once` with a note when `bypass_approvals.copilot` is `true`, and launches with `--allow-all`). Simple `elicitation/create` forms map through Console question cards; unsupported schemas decline cleanly without hanging. Cold sessions reopen via `session/load` with replayed updates suppressed, falling back to `session/new` with a note when unavailable.

#### Muse Code (`muse`)

- **Launch contract:** every session is one `muse acp` process speaking ACP v1 as JSON lines over stdio, with the settings after the subcommand (`muse -c … acp` is refused by the CLI): `-c feature_config.enabled=false -c local_session_messaging.enabled=false -c tools.cua.enabled=false -c telemetry.enabled=false -c tui.feedback_enabled=false -c tui.diagnostic_upload_enabled=false`. Quota reads run `muse usage --json` without `-c` flags (which `muse usage` rejects). Every `muse` process (both `muse acp` sessions and `muse usage --json` quota checks) gets `MUSE_NO_AUTO_UPDATE=1`, `TBH_DISABLE_FEATURE_CONFIG=1`, `TBH_DISABLE_TELEMETRY=1`, and `MUSE_EXPERIMENTAL_REMOTE_MSP`, `MUSE_EXPERIMENTAL_EXTERNAL_DOOR`, `MUSE_EXPERIMENTAL_MUSE_SERVICE`, `MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING`, `MUSE_EXPERIMENTAL_CUA` set to `0`, replacing any injected value. Its remote and cross-device servers (`muse serve --listen`, `--join`, `--enable-remote`) are never started.
- **Install & auth:** install with Muse Code's installer (`https://dev.meta.ai/install.sh`, which puts `muse` in `~/.local/bin`); a missing binary fails the run with that hint. Sign in once with `muse login` in a terminal. Unauthenticated sessions fail immediately with ``muse is not signed in: run `muse login` in a terminal, then try again``.
- **Approvals:** `muse acp` has no approval flag; approval is a session mode. With `bypass_approvals.muse: true` the session is switched to `allowAll` (`session/set_mode`) when it is opened or reopened, and a `session/request_permission` that still arrives auto-selects `allow_once` with a note. Otherwise `session/request_permission` routes to Console approval cards, and simple `elicitation/create` forms to question cards. Muse keeps a session's mode with the session, so a reopened session still in `allowAll` is put back to `onRequest` before a turn that asks; if that fails, the turn does not run.
- **Cancel, resume, and idle sleep:** task cancellation sends `session/cancel` and keeps the process warm once the prompt settles. Cold sessions reopen via `session/resume` (or `session/load`, with replayed updates suppressed), falling back to `session/new` with a note. Idle sessions sleep like the other ACP coders; `MUSE_NO_AUTO_UPDATE=1` keeps the launcher's hourly update check from leaving `curl` children that would hold a session awake.
- **Not verified against a signed-in account:** the above was checked on Muse Code `1.5.5` with its offline `echo` provider and without a sign-in. Model turns, tool approvals, elicitation, and token usage of a signed-in account have not been exercised.

### Isolated environment and `PATH` resolution

`coder` never exposes the host process's full environment. A single builder (`internal/shellenv`) constructs the identical sanitized environment used by `bash` (or `powershell` on Windows) for every coder session and every quota-check subprocess:

1. **Base allowlist:**
   - **Linux & macOS:** `HOME`, `LANG`, `LC_ALL`, `LC_CTYPE`, `TERM`, `TZ`, `TMPDIR`, `USER`, `LOGNAME`, `SHELL`, `XDG_*` directories, `SSL_CERT_FILE`, `SSL_CERT_DIR`.
   - **Windows:** the PowerShell allowlist (the variables above plus `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `SystemRoot`, `PATHEXT`, `TEMP`, and standard Windows system variables).
2. **Explicitly injected variables:** `tools.bash.injected_env_vars` (plus per-task `bash_env` entries) on Linux/macOS, or `tools.powershell.injected_env_vars` on Windows.
3. **Excluded unless injected:** proxy settings (`HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`, `ALL_PROXY`, and lowercase forms), `NODE_EXTRA_CA_CERTS`, custom CLI homes (`CODEX_HOME`, `CLAUDE_CONFIG_DIR`, `GROK_HOME`), API billing keys and custom endpoints (`OPENAI_API_KEY`, `XAI_API_KEY`, `COPILOT_GITHUB_TOKEN`, `ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, cloud credentials), and all other daemon environment variables. Home-directory OAuth/subscription logins (`~/.codex`, `~/.claude`, `~/.grok`, `copilot`, `muse`, and `agy` on Linux) require no injection because `HOME` is allowlisted. Note: every quota-inspection command (`codex app-server`, `claude -p /usage`, `agy -p /usage`, `grok usage --json`, `copilot --headless --stdio` `account.getQuota`, `muse usage --json` under `MuseEnv`, and the `/stats/coder/quota` routes) runs inside this same sanitized environment.
4. **Deterministic `PATH` order** (existing directories only, deduplicated):
   1. `tools.coder.path_extra`
   2. `tools.bash.path_extra`
   3. Runtime `PATH` (falling back to `/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin` if empty)
   4. **Default CLI install locations** — appended **only when `tools.coder.path_extra` is empty**, and always last so existing `PATH` entries always win:
      - *Linux & macOS:* `~/.local/bin` (Codex, Claude Code, Antigravity, Grok Build, Muse Code installers), `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`, followed by `<nvm_dir>/versions/node/v*/bin` sorted newest-version-first (`nvm_dir` = `$NVM_DIR` if present in the runtime environment, else `~/.nvm`; `alias/default` is not parsed because npm installs global CLIs beside their active `node` binary).
      - *Windows:* `%USERPROFILE%\.local\bin` (Claude Code), `%LOCALAPPDATA%\Programs\OpenAI\Codex\bin` (Codex), `%LOCALAPPDATA%\agy\bin` (Antigravity); `nvm-windows` is not scanned.
   - Global npm installs under other version managers must be added to `tools.coder.path_extra`. Missing binaries fail the run immediately.

### Usage accounting and subscription quotas

#### Per-run token and cost tracking (`usage.db`)

Every completed run writes token and cost records to `usage.db` under operation `coder`:
- **Catalog pricing rules:** rows are priced from MisterMorph's pricing catalog. Claude Code's CLI-reported list-price cost (flagged estimated) is used only when a model has no catalog price; unpriced `agy` models record tokens with zero cost.
- **Backend token sources:**
  - *Codex (`codex-cli`):* parses actual per-model token counts (including sub-agents) from session rollout files under `CODEX_HOME` (if injected) or `~/.codex`, falling back to protocol usage if rollouts are unavailable.
  - *Claude Code (`claude-code`):* reads per-task deltas strictly from `model_usage_since_last_result` on the `result` line (`modelUsage` and `total_cost_usd` are process-lifetime totals and are ignored; missing `model_usage_since_last_result` or cancelled/crashed tasks without a `result` line record no usage). Legacy rows from earlier terminal-based builds preserve `llm_requests.pricing_parts` and re-price on catalog updates.
  - *Antigravity (`antigravity-cli`):* sums per-step `DONE` `step_update.usage` deltas for each turn (avoiding double-counting cumulative `result.usage` across `--conversation` resumes) under the reported model name (or `agy` when omitted).
  - *Grok Build (`grok-build`):* reads per-model tokens (e.g. `grok-4.7-build`) from the ACP prompt result (no per-run quota segment is emitted).
  - *GitHub Copilot CLI (`github-copilot-cli`):* subscribes to per-call `assistant.usage` session events and records one `PricingParts` request entry per LLM call grouped by model (falling back to `session/prompt` result `usage` when no `assistant.usage` events are emitted). Post-run quota reads `account.getQuota` via `copilot --headless --stdio` without consuming quota.
  - *Muse Code (`muse-code`):* records the tokens of a turn only when the `session/prompt` result carries ACP's `usage` object (`inputTokens`, `outputTokens`, `cachedReadTokens`, `cachedWriteTokens`, `thoughtTokens`), under the session's model name (or `muse`); a result without one records nothing, and no price or quota is made up. Post-run quota reads subscription allowance via `muse usage --json` under `MuseEnv` without consuming quota.
- **Activity & result summary lines:** latest quota snapshots persist in `usage.db` (`coder_quota`) and appear alongside run usage in both the tool result's `usage` field and the final activity line:
  - Claude example: `claude run: 48.2k in (31.0k cached) · 3.1k out · $0.21 at list price · 6 turns; claude quota: 5h 92% used (resets in 2h10m), 7d 30% used`
  - Antigravity example: `agy quota: Gemini Models 7d 93% used (nearly used up) (resets in 2d), Claude and GPT models 7d 100% used (limit reached) (resets in 2d); limit reached for Claude and GPT models`

#### Console Coding agents page (`/coders`) and quota endpoints

The Console **Usage** page toolbar provides a **Coding agents** button opening `/coders`:
- **HTTP routes:** `GET /stats/coder/quota` returns cached quota windows; opening `/coders` triggers `POST /stats/coder/quota/refresh`, querying every locally installed CLI concurrently via zero-cost local commands (no LLM calls or quota consumed):
  - `codex app-server` (`account/rateLimits/read`), `claude -p /usage --no-session-persistence`, `agy -p /usage --output-format json`, `grok usage --json`, `copilot --headless --stdio --no-auto-update --disable-builtin-mcps` (`account.getQuota`), and `muse usage --json` (under `MuseEnv`).
  - **Muse Code:** `muse usage --json` accepts only `--json` (unlike `muse acp`, which also takes the 6 `-c` flags) and runs under the 8 mandatory `MuseEnv` variables. Signed-in accounts with active allowance report their 5-hour (`window`) and `weekly` tanks; accounts with no usage in the current window yet, API-key sign-ins, accounts without a subscription allowance, and unsigned-in CLIs return plain-text notes (with saved tanks cleared when the account confirms `api_key` or `no_allowance`).
  - **Grok Build fallback & privacy:** on macOS and Linux, if `grok usage --json` explicitly states that it cannot report quota, MisterMorph opens `grok`'s account-only `/usage` panel in a private terminal for up to `12` seconds to read the weekly account limit (never starting or resuming a coding session). Reports the plan name, share used, next reset, and window duration (only when the CLI names a weekly period), reading strictly CLI output—never `grok` credentials or xAI APIs.
- **UI presentation:** displays panels only for installed CLIs, rendering a water-tank gauge per quota window (water level = remaining share). Unavailability reasons (unsigned-in `grok`, shell builds unable to print plan usage, team-managed limits) return under `notes` and failed reads under `errors`, rendered as a single line of grey text beneath any cached tanks. On narrow viewports (phones), panels wrap into rows ordered from most windows to fewest.

---

## `codemode`

Purpose: execute a sandboxed JavaScript program (powered by in-process [moejs](https://github.com/MoeForge/moejs)) that chains, branches, and filters multiple tool calls within a single agent step while keeping bulky intermediate tool outputs out of conversation context.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `code` | `string` | Yes | Plain JavaScript executed as an `async` function body (top-level `await` and `return` supported; no TypeScript syntax or Markdown code fences). |

```js
const [readme, mod] = await Promise.all([
  tools.read_file({path: "README.md"}),
  tools.read_file({path: "go.mod"}),
]);
text(readme.split("\n")[0]);
return mod.match(/^go .*/m)[0];
```

### Sandbox globals

| Global | Contract |
|---|---|
| `tools[name](args)` | Invokes tool `name` with an arguments object; resolves to its string output or rejects with `ToolError` (`{name, tool, message}`). |
| `searchTools(query, {server, limit})` | Searches deferred/MCP tools and servers; discovered tools become immediately callable within the same script. |
| `describeTool(name)` | Returns `{name, description, inputSchema}` for a callable tool. |
| `text(value)` / `console.log(...values)` | Appends to script output (non-strings serialize as JSON). |
| `return value` | Appends a non-`undefined` return value to script output identically to `text(value)`. |

No other globals or host capabilities exist: timers, `import`, `eval`, filesystem, network, environment variables, and process APIs are absent except via `tools[...]`, and standard JS built-ins are frozen.

### Result envelope

```json
{
  "status": "completed",
  "output": ["# MisterMorph", "go 1.25.0"],
  "calls": [
    {"tool": "read_file", "outcome": "succeeded"},
    {"tool": "read_file", "outcome": "succeeded"}
  ],
  "elapsed_ms": 3
}
```

- `status`: `completed`, `failed`, `timed_out`, `cancelled`, `output_limit`, `memory_limit`, or `requires_direct_call` (accompanied by `error` whenever not `completed`).
- `calls`: per-call audit trail recording `succeeded`, `failed`, `denied`, `not_started`, `cancelled`, or `requires_approval`. Only `output` enters model context; intermediate tool return values stay inside the VM.
- `pending_call`: populated when `status` is `requires_direct_call`, naming the exact tool call the model must emit directly to trigger user approval.

### Guard enforcement, tool exclusions, and concurrency

- **Full Guard parity:** every inner call passes through standard visibility checks, `tool_repeat_limit` (and within one script, a search with the same arguments runs once and a call with the same arguments at most `19` times), Guard pre-checks and output redaction, hooks, tool events, and audit logging. A Guard denial rejects that call's promise; a call requiring interactive approval halts the script immediately with `requires_direct_call` (scripts are never automatically re-executed after approval).
- **Excluded tools:** scripts cannot invoke `codemode`, `tool_search`, `plan_create`, `message_react`, `bash`, `powershell`, `skill_install`, `config_set`, `workspace_use`, `work_thread`, run-terminating tools, or any custom tool implementing `tools.CodeModeExcluded` returning `true` (such as host-embedded interactive tools).
- **Scoped MCP discovery:** with `tool_search` enabled, scripts can call MCP tools already visible to the model plus tools found via the script's own `searchTools(...)` calls (searching a specific `server` connects it on demand). Tools discovered inside a script remain private to that script execution and do not persist into conversation-level tool visibility.
- **Inner concurrency & lifecycle:** read-only (parallel-safe) calls run concurrently up to `max_parallel_calls`; stateful calls execute one at a time in issue order. When a script returns, queued calls that have not yet started are dropped (`not_started`) while already-running calls finish within the script deadline (timeouts or cancellations cancel in-flight calls). One `codemode` execution counts as a single step toward `max_steps`.

### Resource and memory limits

| Limit | Default / Cap | Scope & behavior |
|---|---|---|
| `timeout` | `120s` | Per-script wall time (also bounded by parent task deadline). |
| `max_tool_calls` | `256` | Maximum inner tool invocations plus `searchTools` calls per script. |
| `max_parallel_calls` | `4` | Maximum concurrent read-only tool calls per script. |
| `tools.codemode.max_memory_bytes` | `64` MiB (`67108864`) | Per-script JS VM heap budget (must be a positive integer byte count). |
| Script source size | `64` KiB | Maximum `code` length. |
| Single tool argument object | `256` KiB | Maximum serialized JSON size per inner call. |
| Single tool result | `1` MiB | Maximum size of one inner tool response. |
| Cumulative tool results | `8` MiB | Maximum combined size of all inner tool responses in one script. |
| Script output | `64` KiB or `256` items | Maximum accumulated `text` / `console.log` / `return` output (`output_limit`). |

**VM memory budget vs. process ceiling:**
- Each script executes in a fresh VM instance bounded by `tools.codemode.max_memory_bytes` (tracking live retained JS objects plus allocations since the last measurement, so short-lived garbage does not prematurely abort scripts). Crossing the limit terminates the script with `memory_limit` (*"the script passed its memory limit of N bytes"*), which cannot be caught in JS and cancels running inner calls without affecting other scripts. Upfront oversized allocations (`"x".repeat(n)`, `new ArrayBuffer(n)`) throw a catchable JS `RangeError` instead. Accounting is approximate (a script may overshoot by a small factor before halting). Non-positive byte configs are rejected on save in Console Settings and fail run initialization if hand-edited. Config updates take effect on the next runtime generation.
- Because raw Go-side tool buffers count against the JS budget only once copied/parsed into JS—and multiple scripts or native tools allocate outside the VM—MisterMorph also samples the Go process heap every `100` ms while scripts run, logs approximate heap growth per execution, and aborts all active scripts with `memory_limit` (*"the process passed its memory ceiling"*) if the Go heap exceeds `90%` of `GOMEMLIMIT` (`2` GiB when `GOMEMLIMIT` is unset). Set `tools.codemode.enabled: false` to disable Code Mode completely.

### UI display and source redaction

- **Activity display:** the Console activity panel groups inner calls nested under a single `codemode` entry; the CLI indents inner calls beneath `▸ codemode`.
- **Log & event redaction:** because arbitrary JS expressions can compute and pass secrets (such as `job_manage` `bash_env` values) only determinable at runtime, tool events, `tool_call_params` logs, and `morph chat` activity lines and transcripts **never** print script source—recording only `code_chars` and `code_lines`, while logging each inner tool call individually with its own redaction rules. Conversation history and run state retain the script source.

---

## `plan_create`

Purpose: generate a structured JSON execution plan for complex multi-step tasks. Deferred behind `tool_search` when `tools.tool_search.enabled` is on (or exposed directly via `$plan_create`).

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `task` | `string` | Yes | None | Task description to decompose into steps. |
| `max_steps` | `integer` | No | `tools.plan_create.max_steps` (default `6`) | Maximum steps in the generated plan. |
| `style` | `string` | No | Empty | Optional style hint (e.g. `terse`). |
| `model` | `string` | No | Active runtime model | Optional model override for plan generation. |

---

## `image_generate`

Purpose: generate a single image from a text prompt and save it locally.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `prompt` | `string` | Yes | None | Image generation prompt. |
| `output_path` | `string` | No | `file_cache_dir/images/<timestamp>-<id>.<ext>` | Destination path. Supports `workspace_dir/...` and `file_cache_dir/...`; relative paths resolve under `file_cache_dir/images/`. |

Constraints:

- Controlled by `tools.image_generate.enabled` and registered only on explicit image intent or retained session image state.
- Routes through `llm.routes.image` when configured, falling back to the active runtime model. Because `openai_codex` and `xai_oauth` provide no image-generation credentials, OAuth chat setups must point `llm.routes.image` at a profile backed by an OpenAI, Gemini, or Cloudflare API key.
- Generates strictly one image per call, confined to `workspace_dir` or `file_cache_dir`.
- File extension is determined by the returned image MIME type; passing an `output_path` with a conflicting extension returns an error.
- Updates the conversation's active image reference upon success.

---

## `image_edit`

Purpose: edit a single local image using a text prompt and save one output image.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `prompt` | `string` | Yes | None | Image editing instructions. |
| `input_path` | `string` | No | None | Source image path (`workspace_dir/...` or `file_cache_dir/...`). Required unless `use_active_image` is `true`. |
| `use_active_image` | `boolean` | No | `false` | Use the current conversation's active image when `input_path` is omitted. |
| `output_path` | `string` | No | `file_cache_dir/images/<timestamp>-<id>.<ext>` | Destination path (`workspace_dir/...` or `file_cache_dir/...`; relative paths resolve under `file_cache_dir/images/`). |

Constraints:

- Controlled by `tools.image_edit.enabled` and registered only on explicit image intent or retained session image state.
- Uses `llm.routes.image` (or the active runtime model); OAuth chat providers (`openai_codex`, `xai_oauth`) require routing `llm.routes.image` to an OpenAI, Gemini, or Cloudflare key-backed profile.
- Accepts strictly one input image and writes one output image. Both input and output paths must reside inside `workspace_dir` or `file_cache_dir` (`file_state_dir` is rejected).
- Inbound channel image attachments on the current turn are exposed to the model as `file_cache_dir/...` aliases when cached.
- Updates the conversation's active image reference upon success (shared with `image_generate`).

---

## `send_file` (Channel and Console)

Purpose: send a local file directly to the active conversation. Deferred behind `tool_search` across Console and all channel runtimes when `tools.tool_search.enabled` is on.

Availability and roots:
- **Console:** files up to `64` MiB from `workspace_dir` or `file_cache_dir` (see [Received files](console/received-files.md)).
- **Telegram, Slack, Lark, Discord, Mixin, WeChat, WhatsApp:** restricted to `file_cache_dir` and subject to each platform's upload cap (e.g. `20` MiB default on Telegram).

Parameters (Telegram schema shown; other runtimes accept `path`, optional `filename`, and optional `caption` / `text`):

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `path` | `string` | Yes | None | Local file path (`file_cache_dir/<path>`, plus `workspace_dir/<path>` in Console). |
| `filename` | `string` | No | `basename(path)` | Display filename presented to the recipient. |
| `caption` | `string` | No | Empty | Optional caption text. |

Constraints:
- Directories and paths matching `deny_paths` (including `agent.db`, `jobs.db`, `config.yaml.imported`, and their SQLite `-wal`, `-shm`, `-journal` sidecars) are unconditionally rejected.

---

## `send_photo` (Telegram, Lark, Mixin, WeChat, WhatsApp)

Purpose: send a cached image into the active chat rendered inline as a photo. Deferred behind `tool_search` when `tools.tool_search.enabled` is on.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `path` | `string` | Yes | None | Local image file path under `file_cache_dir`. |
| `caption` | `string` | No | Empty | Optional photo caption. |

Constraints:
- Available in the Telegram and Lark runtimes, and in the Mixin (a PNG, JPEG or GIF; another type goes as a file) and WhatsApp (JPEG or PNG; another type goes as a document) plugin channels.
- Confined strictly to files under `file_cache_dir` (directories are rejected). Use `send_file` instead when the recipient needs the uncompressed original file as a document.

---

## `send_voice` (Telegram, Lark, Mixin, WhatsApp)

Purpose: send a local audio file (`.ogg`/Opus recommended) as an inline voice message. Deferred behind `tool_search` when `tools.tool_search.enabled` is on.

| Parameter | Type | Required | Default | Description |
|---|---|---|---|---|
| `chat_id` | `integer` | No | Active chat context | Target `chat_id` (Telegram only; omitted in Lark and Mixin). |
| `path` | `string` | Yes | None | Local audio file path under `file_cache_dir`. |
| `filename` | `string` | No | `basename(path)` | Display filename (Telegram only). |

Constraints:
- Available in the Telegram and Lark runtimes, and in the Mixin and WhatsApp plugin channels; confined to `file_cache_dir` and channel audio size limits.

---

## `message_react` (Console, Telegram, Slack, Lark, Discord)

Purpose: add an emoji reaction to a message in the active conversation.

Channel parameter variants:
- **Console, Lark, Discord:** takes `emoji` (single Unicode emoji; Lark maps standard reaction types) and reacts to the triggering inbound message.
- **Telegram:** takes `emoji`, optional `chat_id`, optional `message_id`, and optional `is_big`.
- **Slack:** takes `emoji` (Slack shortcode name such as `thumbsup` or `:thumbsup:`), optional `channel_id`, and optional `message_ts`.

---

## Notes

- Runtime argument validation combines each tool's declared JSON `ParameterSchema()` with execution-time checks inside the tool and runtime handlers.
- Invoking a tool disabled by configuration returns a `<name> tool is disabled` error.
