# Configuration

The canonical configuration template is [../assets/config/config.example.yaml](../assets/config/config.example.yaml).

## Interactive setup

Run `morph setup` in a terminal to set your name, the default chat model, optional transcription
and speech, and the agent’s identity, avatar and soul. The terminal uses your terminal emulator’s
appearance settings. The Console keeps its theme and font size on each device.

Enter keeps the displayed value. Type `?` at a supported model prompt to list models, or choose
`test` to check the connection before saving. These actions contact the provider. Credentials
are hidden during entry. A saved key can be kept for the same provider and API base.

Setup saves completed steps as you go. Use `:back` to revisit a step, `:quit` to leave, or a step
number on the overview to edit it. Run setup again to change an existing installation.
Named model routes remain in place. The default config is in `agent.db`. With
`morph setup --config config.yaml`, the settings go to that YAML file. The agent’s identity and
soul still belong to the state folder.

## Sources and Precedence

`morph` uses Viper and reads configuration from CLI flags, environment variables, and either `<file_state_dir>/agent.db` (default) or an explicit `--config` file.

**Precedence order:**

```text
CLI flag > MISTER_MORPH_* env > agent.db (or --config file) > default
```

- `--config` reads YAML only. Use `.yaml`, `.yml`, or a filename without an extension.
- **Environment variable mapping:**
  - Prefix: `MISTER_MORPH_`
  - Nested keys: replace `.` and `-` with `_` (for example, `tools.bash.enabled` -> `MISTER_MORPH_TOOLS_BASH_ENABLED=true`).

### Value Expansion and Secret References

YAML scalar values support environment and secret references (comments and mapping keys are not expanded):

- `${ENV_VAR}` — expands an environment variable inside a scalar.
- `${aws-sm:<secret-id>}` or `${aws-sm:<secret-id>#<field>}` — resolves a secret (or JSON field) from AWS Secrets Manager.
- `${secret:<opaque-id>}` — resolves a credential from the local system keyring; must occupy the entire scalar.

YAML expansion runs on parsed config values in memory before passing them to Viper. This may normalize in-memory YAML formatting without writing back to the config file.

### System Keyring Storage

Interactive setup and Console Settings store new local credentials in **macOS Keychain**, **Windows Credential Manager**, or **Linux Secret Service**, writing only the opaque `${secret:<opaque-id>}` reference to the config store:

- **Startup check:** At runtime startup, MisterMorph checks whether the system store is reachable and logs a warning if it is not.
- **Write fallback:** If a Settings save cannot write a submitted secret to the system store, it logs a warning and writes the plain value to the `0600` YAML file. Headless services should prefer environment variables or AWS Secrets Manager.
- **Strict resolution:** If an existing `${secret:...}` reference is missing or unavailable, config loading stops; reference resolution never falls back to another source.
- **Disabling the keyring (`MISTER_MORPH_DISABLE_KEYRING=1`):** Skips the startup check, never reads or writes the system store, and stores submitted secrets as plain text in the config (`agent.db` config tables or the `--config` YAML file, both created with mode `0600`). Any existing `${secret:...}` reference fails to load. A channel plugin's sign-in (WeChat's QR login, say) then keeps its token in the plugin's `0600` config file.

## Where the Config Is

### Default Store (`agent.db`) vs. `--config`

- **Without `--config` (default):** Configuration lives in `<file_state_dir>/agent.db`, split across dedicated tables for LLM profiles, routes, MCP servers, Console endpoints, and auth profiles, plus a `settings` row for all remaining values.
- **With `--config <path>`:** Configuration is read from and saved directly to that file; `agent.db` holds no config. `systemd` units and Cloudflare deployments pass `--config`.

Regardless of store, loading follows the same sequence:

1. Built-in defaults
2. Stored config (`agent.db` or `--config` file)
3. `${VAR}` and secret expansion with flag overrides
4. `MISTER_MORPH_*` environment variables

Stored values keep their unexpanded form (`${OPENAI_API_KEY}`, `${secret:...}`) and expand when read.

### State Directory Resolution and Legacy Migration

The state directory is resolved **before** any config is read, in this order:

1. `--state-dir`
2. `MISTER_MORPH_FILE_STATE_DIR`
3. `file_state_dir` in a legacy `~/.morph/config.yaml` written by an older version
4. `~/.morph`

Because the state folder is already settled before opening `agent.db`, `file_state_dir` is not a mutable setting inside `agent.db`:

- Changing `file_state_dir` via `morph config set`, `morph config edit`, or Console Settings (which displays it read-only) is refused.
- Whole-document writes into `agent.db` (`morph config import`, `install`, and first-start migration) drop `file_state_dir`.

**One-time legacy migration (`config.yaml.imported`):**

- The first start without `--config` imports `~/.morph/config.yaml` into the active state folder's `agent.db` and renames the file to `config.yaml.imported`.
- If that start targeted a different state folder (`--state-dir` or `MISTER_MORPH_FILE_STATE_DIR`) than the file's own state folder (`file_state_dir` in that file, else `~/.morph`), a subsequent first start on the file's own state folder imports `config.yaml.imported` once and leaves it in place.

### Managing Config from the CLI

Besides Console Settings, use `morph config`:

- `morph config get <path>` — print a value as written.
- `morph config set <path> <value>` — set a YAML-parsed value (`--unset` removes it). Paths traverse sections by key and lists by index (for example, `mcp.servers.0.enable`). `set` creates missing mapping sections, but refuses an out-of-range list index or a child key under a non-section scalar (such as `llm.model.name`), leaving the config unchanged.
- `morph config export <file>` — export the full config as YAML ordered like `config.example.yaml`.
- `morph config import <file>` — replace the stored config in one transaction (comments are not preserved).
- `morph config edit` — export, open in `$EDITOR`, and import back.
- `morph config where` — print the active config location.

## Shared network proxy on macOS

When you configure a proxy in macOS Network settings, any `morph` process started without proxy environment variables automatically uses the system's static HTTP, HTTPS (HTTP CONNECT), or SOCKS5 proxy for requests on the default Go HTTP transport (including xAI sign-in and model requests).

- **Covered processes:** The backend launched by the desktop app in **System default** mode, channels managed inside that backend, and standalone `morph` processes on the same Mac. (Remote Console endpoints may live on other machines; Agent Link never forwards proxy settings or credentials to them.)
- **Environment override:** If the launcher sets `HTTP_PROXY`, `HTTPS_PROXY`, or `ALL_PROXY` (or lowercase equivalents), even to an empty value, standard Go environment proxy handling takes over and Morph does not fall back to macOS settings. The desktop app's **Explicit proxy** mode supplies these variables to its bundled backend.
- **Bypass rules:** The fallback honors both macOS proxy bypass rules and Go's `NO_PROXY` / `no_proxy` matching. Loopback traffic stays direct, and `NO_PROXY=*` disables proxying on the default transport.
- **Boundaries:** The fallback does not evaluate PAC or auto-discovery scripts, read proxy credentials, or set environment variables. It does not affect other platforms, shell tools, coder CLIs, WebSocket dialers, the desktop shell's own HTTP requests, or Go clients using custom transports, nor does it relax the network Guard or `url_fetch` proxy rules.

## Request Retries and Fallback

| Failure class | Retry behavior |
| --- | --- |
| Request timeouts, HTTP `5xx`, HTTP `400`, `EOF`, connection failures, unclassified request errors | Retries the **same profile** up to **5 times** after the initial attempt. |
| HTTP `401`, `403`, `404`, `415`, `422`, `429`, recognized rate-limit errors | Skips same-profile retries and switches **immediately to fallback**. |
| Context-compaction requests | Exception: each attempt gets at least **300 seconds**, and each profile is tried at most **3 times**. |
| Explicit cancellation, expired task context, stream-consumer callback failures | Stops all retries and fallback immediately. |

- **Backoff schedule:** Exponential backoff with jitter across the five retries: `0.5–1s`, `1–2s`, `2–4s`, `4–8s`, and `8–16s`.
- **Timeouts and fallback chain:** Each attempt uses that profile's `request_timeout`. Once a profile's retries are exhausted, the client advances to the next fallback candidate (which follows the same retry rules). If no candidates remain, the last error is returned.
- **Logging:** Retries log `llm_request_retry` with profile, model, retry number, delay, and error reason.

## Task Deadlines

Top-level `timeout` limits overall task execution. Per-channel `task_timeout` values override it for that channel (`0s` falls back to top-level `timeout`).

When the **root agent's** task deadline expires:

1. **Tool settlement:** Completed tool results are recorded and outstanding calls are marked canceled. Concurrent calls are recorded as they return without waiting for the slowest call. Canceled calls have an unknown outcome, and cancellation does not undo side effects.
2. **Partial final answer:** The root agent requests a final summary with tools disabled. Each summary attempt uses the selected LLM profile's `request_timeout` (a value of `0` keeps the provider default), including standard retries and fallbacks; there is no separate summary deadline, so retries can exceed a single request timeout. If the model request still fails, the agent returns a bounded text summary of recorded results.
3. **Guard and plan state:** Both model and fallback text summaries pass through the output Guard (Guard failures still surface as errors). Unfinished plan steps remain unfinished.

This deadline conclusion workflow does not apply to explicit user cancellation, child agents, or individual LLM request timeouts while the task still has budget, and it does not guarantee termination of external processes that ignore cancellation.

## Web Settings

Console Settings reads and edits every supported public field in `config.example.yaml`, organized by **Agent** (Persona, Models, Automation), **Capabilities** (Tools, Skills, MCP, Plugins, Channels), **Server** (Security, System), and **This device** rather than raw YAML hierarchy:

- **Optimistic concurrency:** The browser sends only modified fields plus the loaded config revision. A stale revision returns `409 Conflict` instead of overwriting newer external edits. Saving preserves unrelated YAML fields and comments.
- **Secret protection:** Secret values are never sent to the browser. The UI only indicates whether a secret is set and allows replacing or clearing it. New secrets go to the system secret store when available, with the `0600` file fallback.
- **Apply modes:** Every field displays its value source and apply mode. Values set via CLI flags or environment variables are read-only. Save responses distinguish changes that apply immediately, to new tasks, after a runtime restart, or after a process restart (Console never restarts runtimes or processes automatically).
- **Remote endpoints:** When managing another Console via an endpoint, Settings requests go to that selected endpoint; file paths and `${secret:...}` references belong to the target machine.

## Runtime Model and Config Reloads

MisterMorph uses two config lifecycles:

- **One-shot / single-service commands** (`run`, `telegram`, `slack`, etc.): Load config once at startup and run with it until process exit.
- **Long-running `console serve`**: Uses immutable runtime snapshots swapped atomically when the config store (`--config <path>` or `<file_state_dir>/agent.db`) changes.

```text
               startup / config store change
                           |
                           v
        +-------------------------------------------+
        | loadConsoleRuntimeConfig(configStore, ...) |
        | ----------------------------------------- |
        | 1. shared defaults                         |
        | 2. MISTER_MORPH_* env                      |
        | 3. captured runtime flag overrides         |
        |    (inherited --log-* flags)               |
        | 4. read + ref expansion for config values  |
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
          | in-process rt  |   | channels / plugins   |
          +----------------+   +----------------------+
```

### Snapshot and Startup Guarantees

- **No mutable global Viper:** Running runtimes read from their bound immutable snapshot rather than process-global `viper`.
- **Console Update Path:** The Console Web API and setup repair endpoints never mutate in-memory state directly; they write to the config store (`agent.db` or `--config`), and the snapshot poller rebuilds and atomically swaps the snapshot.
- **In-flight isolation:** Active tasks finish on the snapshot generation they started with; new tasks pick up the new generation after the swap. If rebuilding a snapshot fails, the previous snapshot keeps serving.
- **Console Startup With Invalid Config:** If stored config is invalid at `morph console` startup, the HTTP server still starts using a defaults-only fallback snapshot so Console Settings, the setup repair UI, or `morph config` can fix the error. The next valid config save replaces the fallback snapshot.
- **Console Login With Invalid Config:** The fallback changes what runs, not who may log in. The Console reads `console.password` and `console.password_hash` from the stored config on their own, so a password still applies when another setting does not resolve (an OS secret store that is unavailable, a secret that is gone). If the password itself cannot be read (its `${secret:...}` or `${ENV}` reference does not resolve, or the config does not parse), the Console is locked rather than open: `GET /auth/config` adds `config_unavailable: true`, `POST /auth/login` answers `503` with `code: "config_unavailable"`, and existing sessions keep working. Repair the config and restart; `morph config` runs on a config that does not load. A config that saves no password stays open, as configured.

## State, Journal, Usage, and Memories

### Recording All Group Messages

Each group-chat channel provides an independent `record_untriggered` switch (shown in Console as **Record all group messages**, default `true`):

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

- Triggered messages are always recorded with their task. When `record_untriggered` is `true`, valid group messages that do not pass trigger admission are also written as compact `conversation/untriggered_inbound` events to the shared journal—without creating a task or calling an LLM—so later runs can see surrounding conversation context.
- Messages rejected before trigger admission (slash commands, private messages, unauthorized senders, bot messages, and ingress duplicates) are excluded. No extra deduplication state is added.
- Stored text is capped at **2048 bytes**, and attachments are recorded only as `has_attachment: true`. There is no global fallback key or CLI flag.

### Task Journal and Projections

- **Unified SQLite journal:** Accepted task and topic state transitions across all runtimes are written to `<file_state_dir>/journal/journal.db`.
- **Projection recovery (`tasks.persistence_targets`):** Controls which runtimes save and restore task projections across restarts. Removing a runtime from `tasks.persistence_targets` does **not** stop its events from being written to `journal.db`.
- **Legacy JSONL migration:** The first start after upgrading imports legacy `events.*.jsonl` segments into `journal.db` once and leaves the files on disk (unparseable lines are retained verbatim in the database). Legacy `tasks.rotate_max_bytes` keys are ignored without error.
- **Compaction (`morph state compact`):** Reclaims space across `journal/journal.db`, `agent.db`, and `usage.db` by folding intermediate snapshots of finished tasks, purging history prior to `topic_deleted` and `task_replace` tombstones, pruning orphaned topic contexts and expired contact bus records, and running `VACUUM` when free pages exceed the threshold.

### Backing Up State

`<file_state_dir>` contains live SQLite databases (`journal/journal.db`, `memory.db`, `agent.db`, `usage.db`). Copying the live directory directly can capture a database and its WAL out of sync. Always snapshot first:

```bash
morph state snapshot <dir>
```

`snapshot` uses `VACUUM INTO` for each SQLite database (producing a consistent copy while the agent runs) and copies remaining files as-is into `<dir>` (which must be empty or nonexistent). Pass `--skip usage` to omit `usage.db`.

### LLM Usage

- Every successful model call (chat, evaluation, image, transcription) appends a row to `<file_state_dir>/usage.db`, shared across processes.
- Chat calls without provider-reported cost are priced from `llm.pricing_file` (or the built-in pricing catalog) when recorded, and repriced on next startup whenever the catalog changes.
- Console Stats, `GET /stats/llm/usage`, and `GET /stats/llm/daily` read `usage.db`.
- `stats.llm_usage.retention_days` (default `0`, keep all rows) prunes rows older than the configured day count once per day.
- **Legacy JSONL migration:** Opening `usage.db` for the first time imports `stats/llm_usage/*.jsonl`, renames the folder to `stats/llm_usage.imported`, deletes `stats/llm_usage_projection.json`, and records skipped malformed lines in the `meta` table under `import_rejects:llm_usage` (whose count appears on the Stats page).

### Memories

```yaml
memories:
  enabled: true
```

When `memories.enabled` is `true`, runs with an audience (the owner, a direct-message contact, or a group) receive memory tools, audience-scoped memories from `<file_state_dir>/memory.db`, and audience-scoped journal search. Set `enabled: false` to remove the memory tools and the saved-memories note; journal search stays. See [Memories](./memories.md).

## Common CLI Commands and Flags

### Global Flags

`--state-dir`, `--config`, `--log-level`, `--log-format`, `--log-add-source`, `--log-include-thoughts`, `--log-include-tool-params`, `--log-include-skill-contents`, `--log-max-thought-chars`, `--log-max-json-bytes`, `--log-max-string-value-chars`, `--log-max-skill-content-chars`, `--log-redact-key` (repeatable).

### Core Execution and Console Subcommands

- **`morph run`:** `--task`, `--provider`, `--endpoint`, `--model`, `--api-key`, `--llm-request-timeout`, `--interactive`, `--skills-dir` (repeatable), `--skill` (repeatable), `--skills-enabled`, `--max-steps`, `--parse-retries`, `--max-token-budget`, `--timeout`, `--workspace`, `--no-workspace`, `--inspect-prompt`, `--inspect-request`.
- **`morph chat` (default when invoking `morph` with no subcommand):** `--profile`, `--provider`, `--endpoint`, `--model`, `--api-key`, `--llm-request-timeout`, `--runtime-url`, `--topic`, `--verbose`, `--skills-dir` (repeatable), `--skill` (repeatable), `--skills-enabled`, `--max-steps`, `--parse-retries`, `--max-token-budget`, `--tool-repeat-limit`, `--timeout`, `--workspace`, `--no-workspace`.
  - For both `run` and `chat`, workspace resolution checks `--no-workspace`, then `--workspace`, then `workspace_dir`, then the current working directory.
- **`morph console serve`:** `--console-listen`, `--console-base-path`, `--console-static-dir`, `--console-session-ttl`.

### Channel Subcommands

- **`morph telegram`** (runs the built-in `channel-telegram` plugin, like `morph plugins channel telegram`)**:** `--telegram-bot-token`, `--telegram-allowed-chat-id` (repeatable), `--telegram-group-trigger-mode`, `--telegram-addressing-confidence-threshold`, `--telegram-addressing-interject-threshold`, `--telegram-poll-timeout`, `--telegram-task-timeout`, `--telegram-max-concurrency`.
- **`morph slack`:** `--slack-bot-token`, `--slack-app-token`, `--slack-allowed-team-id` (repeatable), `--slack-allowed-channel-id` (repeatable), `--slack-group-trigger-mode`, `--slack-addressing-confidence-threshold`, `--slack-addressing-interject-threshold`, `--slack-task-timeout`, `--slack-max-concurrency`.
- **Other channel runtimes:** `morph line`, `morph lark` (run `morph <channel> --help` for channel-specific flags), plus built-in JavaScript channel plugins via `morph plugins channel bluesky` (also `morph bluesky`), `morph plugins channel discord`, `morph plugins channel mixin` (also `morph mixin`), `morph plugins channel telegram`, `morph plugins channel wechat` (also `morph wechat`), `morph plugins channel whatsapp` (also `morph whatsapp`) and `morph plugins channel x`.

### Administration Subcommands

- **`morph install [dir]`:** Interactive bootstrap wizard (`--yes` for non-interactive defaults).
- **`morph config`:** `get`, `set`, `export`, `import`, `edit`, `where`.
- **`morph state`:** `snapshot <dir>` (`--skip`), `compact`, `export <dir>`, `import <dir>`.
- **`morph skills`:** `skills list --skills-dir` (repeatable); `skills install --dest --dry-run --clean --skip-existing --timeout --max-bytes --yes`.
- **`morph plugins`:** `list`, `install`, `update`, `remove`, `enable`, `disable`, `config`, `validate`, `jobs`, `channel`, `notify`, `field`.
- **`morph auth`:** `auth codex {login [--set-default], status, logout}` and `auth xai {login [--set-default], status, logout}`.
- **`morph relay serve`:** `--listen`, `--token` (prefer `MISTER_MORPH_RELAY_TOKEN`).

## Common Environment Variables

- **Core & LLM:** `MISTER_MORPH_CONFIG`, `MISTER_MORPH_LLM_PROVIDER`, `MISTER_MORPH_LLM_ENDPOINT`, `MISTER_MORPH_LLM_MODEL`, `MISTER_MORPH_LLM_API_KEY`, `MISTER_MORPH_LLM_SUPPORTS_IMAGE_PARTS`, `MISTER_MORPH_LLM_CACHE_KEY_PREFIX`, `MISTER_MORPH_LLM_REQUEST_TIMEOUT`
- **Provider-specific examples:** `MISTER_MORPH_LLM_AZURE_DEPLOYMENT` (`llm.azure.deployment`), `MISTER_MORPH_LLM_BEDROCK_MODEL_ARN` (`llm.bedrock.model_arn`), `MISTER_MORPH_LLM_BEDROCK_AWS_PROFILE` (`llm.bedrock.aws_profile`), `MISTER_MORPH_LLM_BEDROCK_AWS_SESSION_TOKEN` (`llm.bedrock.aws_session_token`)
- **Bedrock credentials** — Set both `llm.bedrock.aws_key` and `aws_secret` with an optional `aws_session_token`, or leave them blank. With no explicit `aws_profile`, Morph reads `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN` directly. Named profiles, SSO and role credentials require [AWS CLI v2 with configure export-credentials](https://docs.aws.amazon.com/cli/latest/reference/configure/export-credentials.html). Set `llm.bedrock.region`, `AWS_REGION` or `AWS_DEFAULT_REGION` to avoid a profile lookup.
- **Logging:** `MISTER_MORPH_LOGGING_LEVEL`, `MISTER_MORPH_LOGGING_FORMAT`
- **Console, Server & Relay:** `MISTER_MORPH_SERVER_AUTH_TOKEN`, `MISTER_MORPH_CONSOLE_PASSWORD`, `MISTER_MORPH_CONSOLE_PASSWORD_HASH`, `MISTER_MORPH_RELAY_TOKEN`
- **Channels:** `MISTER_MORPH_TELEGRAM_BOT_TOKEN` (or `TELEGRAM_BOT_TOKEN`, the name the `channel-telegram` plugin reads), `MISTER_MORPH_SLACK_BOT_TOKEN`, `MISTER_MORPH_SLACK_APP_TOKEN`
- **Paths & Chat:** `MISTER_MORPH_FILE_STATE_DIR`, `MISTER_MORPH_WORKSPACE_DIR`, `MISTER_MORPH_FILE_CACHE_DIR`, `MISTER_MORPH_CHAT_COMPACT_MODE`

`llm.supports_image_parts` (`MISTER_MORPH_LLM_SUPPORTS_IMAGE_PARTS`) optionally overrides image-input capability detection for the top-level default `llm` profile (`true` or `false`; any other value is a config error). Leave it unset or empty to auto-detect from the model name; set it explicitly when `llm.model` is a gateway alias or custom model ID. Named profiles configure their own `llm.profiles.<name>.supports_image_parts`.

## Key Config Areas

### Core LLM and Prompt Caching

- **Provider & credentials:** `llm.provider` selects the backend. Most providers use `llm.endpoint`, `llm.api_key`, and `llm.model`. Azure adds `llm.azure.deployment`; Bedrock uses `llm.bedrock.*`; `xai_oauth` uses the local OAuth token store and ignores `llm.endpoint`, `llm.api_key`, and credential headers.
- **Tool emulation:** `llm.tools_emulation_mode` enables tool-call emulation for models without native tool calling.
- **Cache TTL & key prefix:**
  - `llm.cache_ttl` sets cache intent across providers: `off`, `short`, `long`, or Go durations (`5m`, `1h`, `24h`), mapped to each provider's cache buckets.
  - `llm.cache_key_prefix` (default empty) prepends a prefix to generated `prompt_cache_key` values so changing it starts a fresh cache group.
- **Codex (`openai_codex`) session caching:**
  - Requests carry a stable conversation ID via `agent.RunOptions.SessionID` and `llm.Request.SessionID` (channels use their conversation key; local chat uses its topic scope; embedders pass `SessionID` or `TopicID`). The ID persists across turns, `/clear`, and approval resumes; independent subtasks use their own task IDs, and runs without a conversation ID leave session caching unspecified.
  - `openai_codex` maps this ID (with `cache_key_prefix`) to `openai.prompt_cache_key`, hashing keys longer than 64 bytes. `cache_ttl: off` skips automatic key generation; non-off TTLs do not add a Codex retention field. An explicit `Parameters["openai"]["prompt_cache_key"]` overrides the generated key.
  - `uniai` (`v0.1.67`+) sends the key in both the request body and per-request `session-id` / `x-client-request-id` headers, allowing concurrent sessions to share one client (without WebSocket continuation or guaranteed server-side hits).
- **GPT-5.6 / GPT-6 implicit caching on `openai` and `openai_resp`:**
  - For GPT-5.6 variants, GPT-6 Astra/Sol/Luna, and GPT-6.1 Sol (including namespaced or dated model suffixes), any non-`off` `cache_ttl` generates `prompt_cache_key` and preserves system/history text cache breakpoints while omitting `prompt_cache_retention` and `prompt_cache_options` (using the provider's default implicit caching and `30m` TTL). `cache_ttl: off` omits the generated key and breakpoints without disabling provider-side implicit caching. See the [uniai cache compatibility table](https://github.com/quailyquaily/uniai/blob/v0.1.69/docs/cache.md#model-compatibility-rules).

### Profiles, Abilities, and Semantic Routes

- **Independent profiles (`llm.profiles`):** Named profiles are self-contained; blank fields do **not** inherit top-level `llm.*` values.
- **Profile descriptions (`llm.description`, `llm.profiles.<name>.description`):** Optional hints exposed via `list_model_profiles` when the agent chooses a `model_profile` for `spawn` or `work_thread`. They do not affect automatic routing.
- **Abilities (`llm.abilities`, `llm.profiles.<name>.abilities`):** Allowed values are `text` (chat with tools, including subtasks), `image`, `decision`, `transcription` (STT), and `speech` (TTS). Empty/unset defaults to `[text]`; unknown values fail validation. Only profiles with `text` can run `spawn` subtasks.
- **Decision-only profiles:** A profile with `decision` and without `text` (for example, `abilities: [decision]`), or any `typesafe` profile regardless of configured abilities, answers only `Evaluate` requests (yes/no, fixed choice, score) and never chats:
  - On `openai` and `openai_response_compatible`, it calls the native OpenAI Decisions endpoint (`POST <api base>/v1/decisions`); on other providers, it emulates `Evaluate` over Chat. Profiles that also include `text` always emulate `Evaluate` over Chat.
  - Decision-only profiles can only be assigned to `llm.routes.decision` (as primary, candidate, or fallback); they cannot be the default LLM and are excluded from `main_loop`, subtasks, `/models set`, and the chat profile picker.
- **Semantic routes (`llm.routes`):**
  - Supported route keys: `main_loop`, `decision` (legacy alias: `addressing`), `awareness` (legacy alias: `heartbeat`), `think`, `plan_create`, `privacy`, `image`, `transcription`, and `speech`.
  - Each route (except `image`) accepts either a profile name or `{ profile, candidates, fallback_profiles }`. `candidates` performs a per-run weighted traffic split (chosen once and reused for the entire run); `fallback_profiles` is route-local and tried in order on fallback-eligible errors.
  - **Scheduled TODO outcome evaluation:** When `llm.routes.decision` resolves to a different profile than `main_loop`, finished scheduled TODO runs are evaluated once (`result`, `nothing`, or `problem`) and stored as `result.outcome` so Console can fold no-op runs (see [Console](console.md)). Without a distinct `decision` profile, runs are not judged.
  - **`llm.routes.think`:** Used by `/think <task>` (falls back to the default profile if unset), temporarily applying `reasoning_effort: "xhigh"` for that run.
  - **`llm.routes.privacy`:** Model used for Console incognito topics when no explicit profile is picked in the composer (falls back to the normal model if unset).
  - **`llm.routes.image`:** Single profile (name or `{ profile }`; `candidates` and `fallback_profiles` are not supported) used by `image_generate` and `image_edit`; falls back to the active task's model if unset. `llm.image.request_timeout` and `llm.image.options.*` apply globally to image calls. Legacy `llm.image.{provider,endpoint,api_key,model}` keys are ignored with a startup warning.

### Logging, Limits, Paths, and Skills

- **Logging:** `logging.level`, `logging.format`, `logging.include_thoughts`, `logging.include_tool_params`.
- **Execution limits:** `max_steps` (default `1024`), `parse_retries` (default `16`), `max_token_budget` (default `0`, unlimited), `tool_repeat_limit` (default `256`), `timeout` (default `60m`). Apart from these, a run that keeps making one tool call with the same arguments is stopped early: after `4` runs in a row with the same result (`19` runs whatever the result; `tool_search` after `1`) the call is no longer run and the model is told why (`ERR_IDENTICAL_TOOL_CALL_LOOP`), and after `3` such refused repeats in a row (also of a call to an unknown tool, or one a hook or Guard refuses) tool use ends and the model gives its answer, naming the call. Making a different call in between resets the count, so editing and rerunning a test is not affected; cycles of up to three distinct calls are counted, longer ones are not.
- **Local paths:**
  - `workspace_dir` — default project directory when a Console topic or channel conversation has no attached workspace (empty = no global default; removing a topic attachment restores `workspace_dir`).
  - `file_state_dir` — durable MisterMorph state directory.
  - `file_cache_dir` — disposable downloads and temporary files.
- **Skills:** `skills.enabled`, `skills.load`, `file_state_dir`, `skills.dir_name`.

### Tools, Elevation, and Agent Names/Roles

- **Tool toggles & timeouts:** All tool switches live under `tools.*` (for example `tools.bash.enabled`, `tools.url_fetch.enabled`, `tools.coder.enabled`, and per-backend approval bypasses `tools.coder.bypass_approvals.{codex,claude,agy,grok,copilot,muse}`). `tools.web_search.timeout`, `tools.bash.timeout`, and `tools.powershell.timeout` each default to `60s`. For headless/server GitHub Copilot CLI runs, inject `COPILOT_GITHUB_TOKEN` (a fine-grained PAT with `Copilot Requests` permission) via `tools.bash.injected_env_vars` (`tools.powershell.injected_env_vars` on Windows). Muse Code (`muse`) runs on its `muse login` sign-in under `HOME`; the runtime sets its no-update, no-telemetry and no-remote variables itself, over anything injected.
- **Shell elevation (`tools.bash.elevation.*`, `tools.powershell.elevation.*`):** Let shell commands run as administrator after per-command user approval in chat or a system dialog (`enabled`: default `true`; `approval_timeout`: default `2m`; `bash` also supports `dialog`, `askpass`, and `approver` (`auto`, `client`, `dialog`, default `auto`)). See [Elevated commands](tools.md#elevated-commands).
- **Subagent & avatar naming and role sets** (configured in Console under **Persona -> Names and roles**):

| Key | Default | Behavior |
| --- | --- | --- |
| `tools.agent_name_set` | `scientists` | Name theme shared by new `spawn` subagents and `coder` workers: `scientists`, `musicians`, `artists`, or `rare` (Diablo II-style two-part names like `"Frost Fox"`). Missing/unknown values resolve to `scientists`. Must differ from `avatars.name_set` (Settings refuses collisions). Applies to newly started tasks; existing workers and resumed approvals keep their assigned set. |
| `tools.agent_role_set` | `""` (use name set) | Assigns `spawn` and `coder` workers to a role set ([Agents](arch/agents.md#roles)) instead of `agent_name_set` (which retains its stored key): built-in templates (`engineering`, `research`, `writing`), custom sets in `agent.db`, or `plugin:<name>`. When set, `spawn` and `coder` require a `role` parameter ([Tools](tools.md#roles)). May match `avatars.role_set`. Saving a nonexistent or empty role set is refused (and reads as empty if already stored). |
| `avatars.name_set` | `rare` | Name theme for topic avatars ([Agents](arch/agents.md)): `rare`, `scientists`, `musicians`, or `artists` (missing/unknown -> `rare`; never equal to `tools.agent_name_set`). Assigned at topic creation; changing it affects only future topics. |
| `avatars.role_set` | `""` (use name set) | Assigns new topic avatars to a role set instead of `avatars.name_set`: uses the role requested by Solo's `work_thread`, or the set's first role for topics started any other way. Saving a nonexistent or empty role set is refused (and reads as empty at runtime). |

### Console, Runtime Server, and Relay

- **Console listener & sessions:** `console.listen`, `console.base_path`, `console.static_dir`, and `console.session_ttl` (default `168h` / 7 days; sliding inactivity window renewed only by genuine user activity, not background polling or idle WebSockets; requires a Console restart to apply).
- **Runtime API auth (`server.auth_token`):** Bearer token enabling external `/runtime` requests (for remote `console.endpoints` or `morph chat --runtime-url`). Leave empty to keep external `/runtime` disabled.
- **Outbound relay tunnel (`server.relay.*`):** `server.relay.enabled` (default `false`), `server.relay.url`, `server.relay.token`, and optional `server.relay.endpoint_id` (defaults to persisted `instance_id`, `inst_…`). Connects outbound to a `morph relay serve` host so another Morph can add `https://<relay>/e/<endpoint_id>/runtime` across NAT without inbound ports. Requires `server.auth_token`.
- **Relay server (`relay.*`):** `relay.listen` (default `127.0.0.1:9090`) and `relay.token` (prefer `MISTER_MORPH_RELAY_TOKEN`) for stateless `morph relay serve`.

### Auth Profiles and Secrets

- `secrets.allow_profiles` — runtime allowlist of active auth profile IDs.
- `secrets.aws_secrets_manager.region` and `secrets.aws_secrets_manager.profile` — AWS region and shared config profile for `${aws-sm:...}` references (empty uses AWS CLI defaults). These references require AWS CLI v2 on PATH and support SecretString only.
- `auth_profiles.<id>.credential.secret` — credential scalar (`${ENV_VAR}`, `${aws-sm:<secret-id>}`, or `${secret:<opaque-id>}`).
- When at least one allowlisted auth profile is configured, `bash` remains available if enabled, but `curl` invocations inside `bash` are denied by default; use `url_fetch` with `auth_profile` for authenticated HTTP.

## xAI Grok OAuth

`xai_oauth` authenticates with an eligible Grok subscription and is completely separate from the API-key `xai` provider (it never falls back to `XAI_API_KEY`).

```bash
morph auth xai login                # authenticate locally
morph auth xai login --set-default  # authenticate and set as default provider
morph auth xai status               # inspect token status
morph auth xai logout               # delete local token (even if remote revocation fails)
```

Equivalent YAML configuration:

```yaml
llm:
  inference_provider: xai_oauth
  provider: xai_oauth
  model: grok-4.5
```

- **Credentials & endpoint:** OAuth tokens live in `<file_state_dir>/auth/xai.json` and are never exposed to Console clients. MisterMorph uses the xAI shared public OAuth client (also used by OpenClaw), requesting `openid`, `profile`, `offline_access`, `grok-cli:access`, and `api:access` (no email scope). The inference endpoint is fixed at `https://api.x.ai/v1`; user-configured `endpoint`, `api_key`, and `Authorization`/credential headers are ignored.
- **Named profiles:** Named profiles and routes can use `xai_oauth`, and must specify their own fields explicitly (blank profile fields do not inherit top-level `llm.*` values, while `llm.pricing_file`, `llm.image.request_timeout`, `llm.image.options`, and `file_state_dir` remain shared).
- **Capabilities & entitlements:** Chat supports text and image inputs, but OAuth does not grant credentials for `image_generate` or `image_edit`—route image tools to an API-key profile via `llm.routes.image`. Successful login confirms authentication only; xAI may still reject inference based on subscription tier, region, team policy, or quota.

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
