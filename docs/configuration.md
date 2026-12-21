# Configuration

This page holds the config details moved out of the top-level README.

The canonical config template is [../assets/config/config.example.yaml](../assets/config/config.example.yaml).

## Sources and Precedence

`mistermorph` uses Viper. You can configure it with:

- CLI flags
- environment variables
- a config file

Precedence:

`CLI flag > MISTER_MORPH_* env > ~/.morph/config.yaml > default`

Supported config file formats:

- `.yaml`
- `.yml`
- `.json`
- `.toml`
- `.ini`

Env var rules:

- prefix: `MISTER_MORPH_`
- nested keys: replace `.` and `-` with `_`
- example: `tools.bash.enabled` -> `MISTER_MORPH_TOOLS_BASH_ENABLED=true`

YAML scalar values in config support `${ENV_VAR}` expansion. Secret values can also use `${aws-sm:<secret-id>}`, `${aws-sm:<secret-id>#<field>}`, or a system-keyring reference such as `${secret:<opaque-id>}`. A system-keyring reference must occupy the entire scalar. Comments and mapping keys are not expanded.

Interactive setup and Console settings save new local credentials in macOS Keychain, Windows Credential Manager, or Linux Secret Service. The YAML file normally receives only the opaque system-keyring reference. At runtime startup, MisterMorph checks whether the system store is reachable and logs a warning when it is not. If a Settings save cannot write a submitted secret to the system store, it logs a warning and saves that submitted value to the 0600 YAML file using the previous behavior. Headless services should still prefer environment variables or AWS Secrets Manager. Set `MISTER_MORPH_DISABLE_KEYRING=1` to turn the system store off entirely: MisterMorph then skips the startup check, never reads or writes the system store, and keeps submitted secrets as plain text in the config (the agent.db config tables, or the `--config` YAML file; both are created 0600); an existing `${secret:...}` reference fails to load, and WeChat login, which never writes its token as plain text, is unavailable. An existing `${secret:...}` reference that is missing or unavailable stops config loading; reference resolution never falls back to another source.

YAML expansion is done on parsed config values before they are passed to Viper. This may normalize the in-memory YAML formatting, but it does not write back to the config file.


## Where the Config Is

Without `--config`, the config is in `<file_state_dir>/agent.db` (tables for LLM profiles, routes, MCP servers, Console endpoints and auth profiles, and a `settings` row for every other value). The state folder is settled before any config is read: `--state-dir`, else `MISTER_MORPH_FILE_STATE_DIR`, else `file_state_dir` in a `~/.morph/config.yaml` an older version wrote, else `~/.morph`; `file_state_dir` is not a setting of the config agent.db holds. Setting it to another folder with `morph config set` or `morph config edit`, or in the Console's settings (which show it read-only), is refused with that reason; a whole document written into agent.db (`morph config import`, install, the first-start import) drops it. The first start without `--config` imports `~/.morph/config.yaml` into agent.db and renames it `config.yaml.imported`. The file goes to the agent.db of the state folder that start was given; when that was another folder than the file's own (`--state-dir` or `MISTER_MORPH_FILE_STATE_DIR`, the file's own being its `file_state_dir`, else `~/.morph`), the first start on the file's own state folder imports `config.yaml.imported`, once, and leaves it as it is.

With `--config <path>`, that file is the config, read and saved as before; agent.db holds no config. systemd units and the Cloudflare deploy pass a path.

Loading keeps its order either way: defaults, then the config, then `${VAR}` and secret expansion with the flag overrides, then `MISTER_MORPH_*` environment variables. Values are kept as written (`${OPENAI_API_KEY}`, `${secret:...}`) and expanded when read.

Edit the config in the Console's settings, or:

- `morph config get <path>` and `morph config set <path> <value>` (the value is read as YAML; `--unset` removes it). A path goes through sections by key and through lists by index (`mcp.servers.0.enable`). `set` makes the sections that are not there; it refuses an index the list does not have and a key under a value that is not a section (`llm.model.name`), and leaves the config as it was;
- `morph config export <file>` (the whole config as YAML, in the order of `config.example.yaml`) and `morph config import <file>` (replace it in one transaction; comments are not kept);
- `morph config edit` (export, `$EDITOR`, import);
- `morph config where`.

## Shared network proxy on macOS

Set the proxy once in macOS Network settings. A `morph` process with no proxy environment
variables uses the local system's static HTTP, HTTPS (HTTP CONNECT), or SOCKS5 proxy for requests
that use the default Go HTTP transport, including xAI sign-in and model requests. This covers the
backend launched by the Morph desktop app in **System default** mode, channels managed in that
backend, and independently launched `morph` processes on the same Mac. A Console endpoint may be
on another machine: Agent Link does not pass any proxy settings or credentials to it.

If the launcher sets `HTTP_PROXY`, `HTTPS_PROXY`, or `ALL_PROXY` (or a lowercase equivalent), even
to an empty value, normal environment handling takes over and Morph does not fill in any missing
proxy from macOS. The desktop app's **Explicit proxy** setting already supplies those variables to
its own backend. The system fallback respects both the macOS bypass rules and Go's `NO_PROXY` /
`no_proxy` matching. Loopback stays direct; `NO_PROXY=*` disables proxying by the default transport.

The fallback does not evaluate PAC or auto-discovery scripts, retrieve proxy credentials, or set
any environment variables. It does not change other platforms, shell tools, coder CLIs, WebSocket
dialers, the desktop shell's own requests, or Go clients with a separate transport. It does not
change the network guard or the `url_fetch` rules that disable proxy use.

## Request Retries and Fallback

LLM request failures retry the same profile up to five times after the initial attempt. This includes request timeouts, all HTTP 5xx responses, HTTP 400, EOF, connection failures, and otherwise unclassified request errors. HTTP 401, 403, 404, 415, 422, and 429, plus recognized rate-limit errors, switch directly to fallback without same-profile retries.

Retry delays use exponential backoff with jitter: 0.5–1, 1–2, 2–4, 4–8, and 8–16 seconds. Each attempt uses that profile's `request_timeout`. The context-compaction request is the exception: each attempt gets at least 300 seconds, and a profile is tried at most three times. Once retries are exhausted, the client tries the next fallback candidate, which follows the same retry rules. Without another candidate, the last error is returned. Retry logs use `llm_request_retry` with the profile, model, retry number, delay, and error reason.

Explicit cancellation, an expired task context, and stream-consumer callback failures stop retries and fallback. Task deadline conclusions are handled separately below.

## Task Deadlines

`timeout` limits task execution. Channel `task_timeout` values override it for that channel; `0s` uses the top-level value.

When the root agent's task deadline expires, it records completed tool results and marks outstanding calls as canceled. Concurrent calls are recorded as they return, without waiting for the slowest call. A canceled call has an unknown outcome; cancellation does not undo its side effects.

The root agent then produces a partial final answer, with tools disabled. Each summary request uses the selected LLM profile's `request_timeout`, including retries and fallback attempts; there is no separate summary deadline. A value of `0` retains the provider's default behavior. Retries and fallback can make the total summary phase longer than one request timeout. If the model request ultimately fails, it returns a bounded text summary of recorded results instead. Both paths pass through the output Guard. Unfinished plan steps remain unfinished. Guard failures still surface as errors.

This deadline conclusion does not apply to explicit cancellation, child agents, or an individual LLM request timeout while the task is still active. It does not guarantee termination of external processes that ignore cancellation.

## Web Settings

Console Settings can read and edit every supported public field in the example config. Settings are grouped by Agent (Persona, Models, Automation), Capabilities (Tools, Skills, MCP, Plugins, Channels), Server (Security, System) and this device rather than by raw YAML nesting.

The browser submits only changed fields and the revision of the file it loaded. A stale revision returns `409 Conflict`; it does not overwrite a newer external edit. Saving preserves unrelated YAML fields and comments.

Secret values are never returned to the browser. The UI reports only whether a secret is configured and lets the user replace or clear it. New secrets use the system secret store when available, with the documented 0600-file fallback.

Each field shows its source and apply mode. Environment- and command-line-managed values are read-only. A save response distinguishes immediate changes, changes used by new tasks, runtime restarts, and process restarts. Console does not restart a runtime or process automatically.

When one Console manages another Console through an endpoint, Settings requests are sent to the selected endpoint. Paths and system-secret references therefore belong to the target machine.

## Runtime Model

There are two different config lifecycles:

- one-shot commands such as `run`, `telegram`, and `slack`
- the long-running `console serve` process

One-shot commands are simple:

```text
process start
    |
    v
load config once
    |
    v
run with that config until process exit
```

`console serve` is different because the process stays alive. It uses runtime snapshots.

Resolved console config path:

- `--config`, if explicitly set
- otherwise `~/.morph/config.yaml`
- if it does not exist yet, `~/.morph/config.yaml` is still the default write target

Snapshot build flow:

```text
               startup / config file change
                           |
                           v
        +-------------------------------------------+
        | loadConsoleRuntimeConfig(configPath, ...)  |
        | ----------------------------------------- |
        | 1. shared defaults                         |
        | 2. MISTER_MORPH_* env                      |
        | 3. captured runtime flag overrides         |
        |    current code: inherited --log-* flags   |
        | 4. read + ref expansion for config values   |
        +-------------------------------------------+
                           |
                           v
                 +---------------------+
                 | immutable snapshot  |
                 | reader: *viper.Viper|
                 +---------------------+
                    |               |
                    v               v
          +----------------+   +----------------------+
          | Console Local  |   | Managed Runtimes     |
          | in-process rt  |   | telegram / slack     |
          +----------------+   +----------------------+
```

What this means in practice:

- The runtime does not use the global process `viper` as live mutable state.
- A running `console serve` instance works from its current snapshot.
- When `config.yaml` changes, a new snapshot is built and swapped in.
- If rebuilding fails, the old snapshot keeps running.
- In-flight tasks keep their bound generation. New tasks use the next generation only after the swap.

## Recording All Group Messages

Each group-chat channel has its own switch, shown in Console as "Record all group messages". Messages that trigger a reply are always recorded with their task; this switch also records the valid messages that do not pass group trigger admission, so the agent sees the whole conversation:

```yaml
telegram:
  record_untriggered: true
slack:
  record_untriggered: true
line:
  record_untriggered: true
lark:
  record_untriggered: true
discord:
  record_untriggered: true
```

The switches are independent and default to `true`. When enabled, the channel writes a compact `conversation/untriggered_inbound` event to the shared journal. It does not create a task or call another LLM. Messages rejected before trigger admission, including commands, private messages, unauthorized messages, bot messages, and duplicates caught by existing ingress filtering, are not recorded. The feature adds no dedupe state. Stored text is limited to 2048 bytes; attachments are represented only by `has_attachment: true`.

There is no global fallback or CLI flag for this setting.

## Task Journal and Projections

Accepted task and topic changes from every runtime are written to the unified journal, `<file_state_dir>/journal/journal.db` (SQLite). `tasks.persistence_targets` only selects the runtimes whose task projections are saved and restored across process restarts. Removing a runtime from this list does not disable its journal records.

The first start after upgrading imports the older `events.*.jsonl` segments into the database once and leaves them on disk; a line that cannot be read is kept in the database as it was. Existing configs that still set `tasks.rotate_max_bytes` load without error and ignore the key.

Use `mistermorph state compact` to reclaim space across the state databases (`journal/journal.db`, `agent.db`, `usage.db`): it folds intermediate snapshots of finished tasks, purges history before `topic_deleted` and `task_replace` tombstones, prunes orphaned topic contexts and expired contact bus records, and runs `VACUUM` when free pages exceed the threshold.

## Backing Up State

The state folder holds SQLite databases (`journal/journal.db`, `memory.db`, `agent.db`, `usage.db`). Copying or archiving the live folder can catch a database and its write-ahead log at different moments, and such a copy may not open. Use `morph state snapshot <dir>` instead: it copies each database with `VACUUM INTO` (a consistent copy while the agent keeps running) and every other file as it is, into `<dir>`, which must not exist or be empty. Back up `<dir>`. `--skip usage` leaves the LLM usage database out.

## LLM Usage

Every successful model call (chat, evaluation, image and transcription) is one row of `<file_state_dir>/usage.db`, shared by every process. A chat call whose provider reports no cost is priced from the pricing catalog (`llm.pricing_file`, or the built-in one) when it is recorded; when the catalog changes, those rows are priced again on the next start. The Console's Stats page and `GET /stats/llm/usage` and `/stats/llm/daily` read the database.

`stats.llm_usage.retention_days` (default `0`, keep everything) deletes rows older than that many days once a day.

An older install's JSONL journal (`stats/llm_usage/*.jsonl`) is imported the first time `usage.db` opens: the folder is renamed `stats/llm_usage.imported`, and lines that do not parse are skipped and listed in the database's `meta` table under `import_rejects:llm_usage` (the Stats page shows their count). `stats/llm_usage_projection.json` is deleted.

## Memories

```yaml
memories:
  enabled: true
```

With memories on, a run that has an audience (the owner, a contact in a direct message, or a group) gets the memory tools and the memories that audience may hear, and can search the journal for what that audience could hear. Memories live in `<file_state_dir>/memory.db`. Set `enabled: false` to give runs neither. See [Memories](./memories.md).

## Console Update Path

The console Web API and setup repair path do not mutate runtime state directly. They only write YAML to the resolved config path.

```text
browser / repair UI
        |
        v
PUT /api/settings/*    or    PUT /api/setup/file?key=config
        |
        v
write config.yaml only
        |
        v
no direct global viper mutation
no direct runtime restart call
        |
        v
console config poller notices file fingerprint change
        |
        v
build new snapshot
    |                    |
    | success            | failure
    v                    v
prepare local generation
prepare managed runtimes
        |
        v
apply both sides
        |
        v
new tasks use new generation       keep old snapshot
old in-flight tasks finish on old generation
```

This separation is intentional:

- the write path is responsible only for durable config
- the runtime layer is responsible only for consuming snapshots
- concurrency stays inside each runtime instance, not inside the config writer
- config writes are atomic replace, so the poller sees either the old file or the new file

## Console Startup With Invalid Config

`console serve` tries to build a runtime snapshot from the resolved config path at startup.

If the config file is invalid:

- the HTTP server still starts
- the runtime falls back to a defaults-only snapshot
- the setup repair UI can fix `config.yaml`
- later successful file changes replace the fallback snapshot

This avoids a deadlock where a broken config prevents the repair UI from starting.

## Common CLI Flags

Global flags:

- `--config`
- `--log-level`
- `--log-format`
- `--log-add-source`
- `--log-include-thoughts`
- `--log-include-tool-params`
- `--log-include-skill-contents`
- `--log-max-thought-chars`
- `--log-max-json-bytes`
- `--log-max-string-value-chars`
- `--log-max-skill-content-chars`
- `--log-redact-key` (repeatable)

`run`:

- `--task`
- `--provider`
- `--endpoint`
- `--model`
- `--api-key`
- `--llm-request-timeout`
- `--interactive`
- `--skills-dir` (repeatable)
- `--skill` (repeatable)
- `--skills-enabled`
- `--max-steps`
- `--parse-retries`
- `--max-token-budget`
- `--timeout`
- `--workspace`
- `--no-workspace`
- `--inspect-prompt`
- `--inspect-request`

`console serve`:

- `--console-listen`
- `--console-base-path`
- `--console-static-dir`
- `--console-session-ttl`

`telegram`:

- `--telegram-bot-token`
- `--telegram-allowed-chat-id` (repeatable)
- `--telegram-group-trigger-mode`
- `--telegram-addressing-confidence-threshold`
- `--telegram-addressing-interject-threshold`
- `--telegram-poll-timeout`
- `--telegram-task-timeout`
- `--telegram-max-concurrency`

`slack`:

- `--slack-bot-token`
- `--slack-app-token`
- `--slack-allowed-team-id` (repeatable)
- `--slack-allowed-channel-id` (repeatable)
- `--slack-group-trigger-mode`
- `--slack-addressing-confidence-threshold`
- `--slack-addressing-interject-threshold`
- `--slack-task-timeout`
- `--slack-max-concurrency`

`skills`:

- `skills list --skills-dir` (repeatable)
- `skills install --dest --dry-run --clean --skip-existing --timeout --max-bytes --yes`

`install`:

- `install [dir]`
- `--yes`

`chat`:

- `--profile`
- `--provider`
- `--endpoint`
- `--model`
- `--api-key`
- `--llm-request-timeout`
- `--verbose`
- `--skills-dir` (repeatable)
- `--skill` (repeatable)
- `--skills-enabled`
- `--max-steps`
- `--parse-retries`
- `--max-token-budget`
- `--tool-repeat-limit`
- `--timeout`
- `--workspace`
- `--no-workspace`

For `run` and `chat`, workspace selection uses `--no-workspace`, then `--workspace`, then `workspace_dir`, then the current directory.

## Common Environment Variables

- `MISTER_MORPH_CONFIG`
- `MISTER_MORPH_LLM_PROVIDER`
- `MISTER_MORPH_LLM_ENDPOINT`
- `MISTER_MORPH_LLM_MODEL`
- `MISTER_MORPH_LLM_API_KEY`
- `MISTER_MORPH_LLM_SUPPORTS_IMAGE_PARTS`
- `MISTER_MORPH_LLM_CACHE_KEY_PREFIX`
- `MISTER_MORPH_LLM_REQUEST_TIMEOUT`
- `MISTER_MORPH_LOGGING_LEVEL`
- `MISTER_MORPH_LOGGING_FORMAT`
- `MISTER_MORPH_SERVER_AUTH_TOKEN`
- `MISTER_MORPH_CONSOLE_PASSWORD`
- `MISTER_MORPH_CONSOLE_PASSWORD_HASH`
- `MISTER_MORPH_TELEGRAM_BOT_TOKEN`
- `MISTER_MORPH_SLACK_BOT_TOKEN`
- `MISTER_MORPH_SLACK_APP_TOKEN`
- `MISTER_MORPH_WORKSPACE_DIR`
- `MISTER_MORPH_FILE_CACHE_DIR`
- `MISTER_MORPH_CHAT_COMPACT_MODE`

Provider-specific values use the same mapping. Examples:

- `llm.azure.deployment` -> `MISTER_MORPH_LLM_AZURE_DEPLOYMENT`
- `llm.bedrock.model_arn` -> `MISTER_MORPH_LLM_BEDROCK_MODEL_ARN`
- `llm.bedrock.aws_profile` -> `MISTER_MORPH_LLM_BEDROCK_AWS_PROFILE`
- `llm.bedrock.aws_session_token` -> `MISTER_MORPH_LLM_BEDROCK_AWS_SESSION_TOKEN`

`llm.supports_image_parts` (`MISTER_MORPH_LLM_SUPPORTS_IMAGE_PARTS`) is optional and says whether the top-level `llm` model takes image message parts: `true` or `false`. Unset or empty detects it from the model name, so set it when `llm.model` is a gateway alias or a custom name. Any other value is a config error. It applies to the default profile only; a named profile sets its own `llm.profiles.<name>.supports_image_parts`.

## Key Config Areas

Core LLM:

- `llm.provider` selects the backend.
- Most providers use `llm.endpoint`, `llm.api_key`, and `llm.model`.
- `xai_oauth` uses the local xAI OAuth token store. It ignores `llm.endpoint`, `llm.api_key`, and credential headers.
- Azure uses `llm.azure.deployment`.
- Bedrock uses `llm.bedrock.*`.
- `llm.cache_ttl` controls cache intent across providers. Supported values are `off`, `short`, `long`, and Go duration strings such as `5m`, `1h`, and `24h`. The runtime maps this to each provider's supported cache buckets.
- `llm.cache_key_prefix` is optional and defaults to empty. For providers that support `prompt_cache_key`, the runtime prepends it to the generated key so changing the value forces a new cache group.

Codex subscription requests carry a stable conversation ID through `agent.RunOptions.SessionID`
and `llm.Request.SessionID`. Channel runtimes use the existing conversation key; local chat
uses its topic scope, and integration callers can provide `SessionID` or `TopicID`.
The ID stays the same across turns and approval resumes. Independent subtasks use their own
task IDs. Runs without a conversation ID leave session caching unspecified rather than using
a changing run ID. Clearing history within the same conversation does not change its ID.

For `openai_codex`, the adapter maps this ID to `openai.prompt_cache_key`, with the optional
`cache_key_prefix`. Keys over 64 bytes are hashed to preserve distinction between long IDs.
`cache_ttl: off` skips the automatic key; other TTL values do not add a Codex retention field.
An explicit `Parameters["openai"]["prompt_cache_key"]` takes precedence over the generated key.

uniai `v0.1.67` sends the key in the request body and in the `session-id` and
`x-client-request-id` headers. These headers are set per request, so concurrent sessions
can share a client. This does not add WebSocket continuation or guarantee a server-side
cache hit.

- For GPT-5.6 variants, GPT-6 Astra/Sol/Luna, and GPT-6.1 Sol on `openai` and `openai_resp`, the runtime generates `prompt_cache_key` and preserves system and history text cache breakpoints when caching is enabled. It omits `prompt_cache_retention` and leaves `prompt_cache_options` unset, using the provider's default implicit caching and `30m` TTL. All non-off `cache_ttl` values use this behavior. `off` skips the automatic key and breakpoints; it does not disable the provider's implicit caching. Model names with namespaces or dated suffixes follow the same rules. See the [uniai cache compatibility table](https://github.com/quailyquaily/uniai/blob/v0.1.69/docs/cache.md#model-compatibility-rules).
- `llm.tools_emulation_mode` controls tool-call emulation for models without native tool calling.
- `llm.profiles` defines independent named LLM configurations; blank fields do not fall back to top-level `llm` values.
- `llm.description` and `llm.profiles.<name>.description` are optional notes on what a profile is good for. `list_model_profiles` shows them to the agent when it picks a profile for a `spawn` subtask or `work_thread` (`model_profile`). They are hints, not instructions, and do not change routing.
- `llm.abilities` and `llm.profiles.<name>.abilities` list what a profile can be used for: `text` (chat with tool calls, including subtasks), `image`, `decision`. Empty or unset means `text` only. Unknown values are config errors. Only profiles with `text` that are not Evaluate-only (see below) can run `spawn` subtasks. Apart from decision-only profiles, routes do not check abilities yet.
- A profile whose abilities include `decision` but not `text` (for example `abilities: [decision]`) is decision-only: it answers only Evaluate requests (yes/no, a choice, a score) and never chats. Any provider may be decision-only. On `openai` and `openai_response_compatible` it calls the native decision API, OpenAI Decisions (`POST <api base>/v1/decisions`); on every other provider it answers by emulating Evaluate through Chat. A `typesafe` profile is always decision-only, whatever its abilities say. Decision-only profiles serve only `llm.routes.decision` (as its profile, a candidate or a fallback); the main loop, subtasks, `/models set` and the chat profile picker leave them out, and the default LLM cannot be one. Other profiles answer Evaluate requests by emulating them through Chat, including OpenAI profiles.
- When `llm.routes.decision` uses a different profile from the main loop, it also judges each scheduled TODO run that ended done: one Evaluate choice (`result`, `nothing` or `problem`) stored on the run as `result.outcome`. The Console folds the runs that found nothing to do (see [Console](console.md)). Without such a profile the runs are not judged; the main model is never asked instead.
- `llm.routes` routes semantic purposes such as `main_loop`, `addressing`, `awareness`, `think`, `plan_create`, `privacy`, and `image`. `heartbeat` is still accepted as a legacy alias for `awareness`.
- `llm.routes.image` picks the profile that `image_generate` and `image_edit` use. It takes one profile (a name, or an object with `profile`); candidates and fallbacks are not supported. Without it, images use the model the task is running on. `llm.image.request_timeout` and `llm.image.options.*` apply to whichever model makes the images.
- `llm.image.provider`, `llm.image.endpoint`, `llm.image.api_key`, and `llm.image.model` are no longer read. Startup logs a warning when a config still sets them; move those values into a profile and set `llm.routes.image` to its name.
- Each route can be a simple profile name or an object with `profile`, `candidates`, and `fallback_profiles`.
- `candidates` enables per-run weighted traffic split; one candidate is selected once for the current run and reused for all LLM calls in that run.
- `fallback_profiles` is route-local and only applies after the chosen primary route candidate fails with a fallback-eligible error.
- `/think <task>` uses `llm.routes.think` when set. If it is unset, it uses the default profile. After the LLM is selected, the runtime temporarily applies `reasoning_effort: "xhigh"` for that task.
- `llm.routes.privacy` is the model of the Console's incognito topics. If it is unset, an incognito topic uses the usual model. A profile picked in the topic's composer still wins.

Logging and runtime limits:

- `logging.level`
- `logging.format`
- `logging.include_thoughts`
- `logging.include_tool_params`
- `max_steps`: defaults to `1024`.
- `parse_retries`: defaults to `16`.
- `max_token_budget`: defaults to `0` (unlimited).
- `tool_repeat_limit`: defaults to `256`.
- `timeout`: defaults to `60m`.

Local paths:

- `workspace_dir` is the default project directory when a Console topic or channel conversation has no workspace attachment. Empty means no global default.
- `file_state_dir` stores durable MisterMorph state.
- `file_cache_dir` stores disposable downloads and temporary files.
- A topic or conversation attachment overrides `workspace_dir`; removing the attachment reveals the configured default again.

Skills:

- `skills.enabled`
- `skills.load`
- `file_state_dir`
- `skills.dir_name`

Tools:

- all tool toggles live under `tools.*`
- examples: `tools.bash.enabled`, `tools.url_fetch.enabled`, `tools.coder.enabled`
- `tools.web_search.timeout`, `tools.bash.timeout`, and `tools.powershell.timeout` default to `60s` each.
- `tools.bash.elevation.*` and `tools.powershell.elevation.*` let shell commands run as
  administrator after the user approves each one, in the chat that started the task or a system
  dialog (`enabled`, default true; `approval_timeout`, default `2m`; bash also `dialog`, `askpass`,
  `approver` (`auto`, `client`, `dialog`; default `auto`)). See [Elevated commands](tools.md#elevated-commands).
- `tools.agent_name_set` picks the names new `spawn` subagents and `coder` workers get, shared by
  both tools: `scientists` (default), `musicians`, `artists` or `rare` (two-part names, as rare items
  have in Diablo II: "Frost Fox"). A missing or unknown value means `scientists`. It must not be
  `avatars.name_set`: a settings save that would make them the same is refused. It applies to tasks
  started after the change; workers already named, and a task resumed after an approval pause, keep
  the set they were named from. The Console sets it on the Persona page (Names and roles:
  Subagents and coders).
- `tools.agent_role_set` puts new `spawn` subagents and `coder` workers on a role set
  ([Agents](agents.md#roles)) in place of the name set, whose key keeps its value. It is the id of
  a role set: a template (`engineering`, `research`, `writing`) or one of the owner's own, kept in
  `agent.db`. While it is set, `spawn` and `coder` need a `role`
  ([Tools](tools.md#roles)). Empty (the default) means the name set. A settings save that names
  no set, or a set without roles, is refused; such a value already in the config reads as empty.
  It may be the same set as `avatars.role_set`.
- `avatars.name_set` picks the names the avatars at work in topics get ([Agents](agents.md)), from
  the same sets: `rare` (default), `scientists`, `musicians` or `artists`, never the subagents' set.
  A missing or unknown value means `rare`. A topic's avatar is named when the topic comes into being,
  so a change names later topics' avatars and leaves the others as they are. The Console sets it on
  the Persona page (Names and roles: Avatars).
- `avatars.role_set` puts the avatars on a role set in place of the name set, whose key keeps its
  value. A new topic's avatar then takes a role: the one Solo's `work_thread` gives a thread, or
  the set's first role for a topic anything else starts. Empty (the default) means the name set;
  a value that names no set, or a set without roles, is refused by a settings save and reads as
  empty in the runtime.

Console and relay:

- `console.listen`
- `console.base_path`
- `console.static_dir`
- `console.session_ttl` (default `168h`, 7 days): sliding inactivity window for Console sign-in sessions. Genuine user activity in the Console renews a live session without replacing its bearer token; passive background polling and long-lived WebSockets alone do not extend it. Requires a Console restart to apply.
- `server.auth_token`: Bearer token authenticating incoming `/runtime` requests (from another Console's `console.endpoints` or `morph chat --runtime-url`). Leave empty to keep external `/runtime` access disabled.
- `server.relay.enabled` (default `false`), `server.relay.url`, `server.relay.token`, and optional `server.relay.endpoint_id`: connect outbound to a self-hosted `morph relay serve` instance so another Morph can add `https://<relay>/e/<endpoint_id>/runtime` as an endpoint across NAT without opening an inbound port. Requires `server.auth_token`; `endpoint_id` defaults to the runtime's persisted `instance_id` (`inst_…`) when omitted.
- `relay.listen` (default `127.0.0.1:9090`) and `relay.token` (prefer `MISTER_MORPH_RELAY_TOKEN`): stateless relay server settings for `morph relay serve`.

Auth profiles and secrets:

- `secrets.allow_profiles` is the runtime allowlist.
- `secrets.aws_secrets_manager.region` sets the AWS Secrets Manager region for `${aws-sm:...}` refs; empty uses the AWS SDK default region lookup.
- `secrets.aws_secrets_manager.profile` sets the AWS shared config profile for `${aws-sm:...}` refs; empty uses the AWS SDK default profile lookup.
- `auth_profiles.<id>.credential.secret` holds the secret value.
- Use `${ENV_VAR}`, `${aws-sm:<secret-id>}`, or `${secret:<opaque-id>}` in secret scalar values.

If you configure at least one allowlisted auth profile, `bash` still works but `curl` is denied by default. Use `url_fetch` for authenticated HTTP.

## xAI Grok OAuth

`xai_oauth` is separate from the API-key-based `xai` provider. It uses an eligible Grok subscription and never falls back to `XAI_API_KEY`.

Login and inspect the local status:

```bash
morph auth xai login
morph auth xai status
```

To select it as the default provider after login:

```bash
morph auth xai login --set-default
```

Equivalent configuration:

```yaml
llm:
  inference_provider: xai_oauth
  provider: xai_oauth
  model: grok-4.5
```

Named profiles and routes may select `xai_oauth` in the same way. Do not set an endpoint, API key, or `Authorization` header for it; those values are ignored. OAuth tokens remain in `<file_state_dir>/auth/xai.json` and are not returned to Console clients.

Named profiles are independent LLM configurations. A blank profile field does not use the corresponding top-level `llm` value. Configure each profile's inference provider, model, credentials, endpoint, and optional runtime fields explicitly. `llm.pricing_file`, `llm.image.request_timeout`, `llm.image.options`, and the process state directory remain shared runtime settings.

Chat requests support text and image input. The OAuth login does not provide credentials for `image_generate` or `image_edit`; route those tools to a profile with its own key through `llm.routes.image`.

MisterMorph uses the xAI shared public OAuth client also used by OpenClaw. It requests `openid`, `profile`, `offline_access`, `grok-cli:access`, and `api:access`; it does not request email data. The inference endpoint remains fixed at `https://api.x.ai/v1`, and user-configured credential headers are ignored.

Login success confirms authentication, not model entitlement. xAI may still reject inference because of subscription level, region, team policy, or quota.

Logout removes the local token even if remote revocation fails:

```bash
morph auth xai logout
```

## Example

```yaml
llm:
  provider: openai
  model: gpt-5.4
  api_key: "${OPENAI_API_KEY}"
  # supports_image_parts: true # optional; overrides model-name capability detection for the default profile
  profiles:
    cheap:
      inference_provider: openai
      model: gpt-4.1-mini
      api_key: "${OPENAI_API_KEY}"
      supports_image_parts: false # optional; overrides model-name capability detection for this profile
    reasoning:
      inference_provider: xai
      model: grok-4.1-fast-reasoning
      api_key: "${XAI_API_KEY}"
  routes:
    main_loop:
      candidates:
        - profile: default
          weight: 1
        - profile: cheap
          weight: 1
      fallback_profiles: [reasoning]
    plan_create: reasoning
    think: reasoning
    image: cheap # image_generate and image_edit use this profile's provider, key and model
```
