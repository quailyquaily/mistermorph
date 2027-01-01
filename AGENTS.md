# Repository Guidelines

## Project Structure & Module Organization

- `cmd/mistermorph/`: CLI entrypoint (`morph`) and subcommands (`run`, `chat`, `console`, `config`, `state`, `skills`, `plugins`, `relay`, `auth`, channel commands); `cmd/morph-plugin-compiler/` is the single-file Rust TSX compiler for native plugin Canvas pages (`nsh`, `nsh/base`, `morph/ui`).
- `agent/`: agent engine (loop, parsing, prompts, sub-agents, compaction, logging).
- `integration/`: embeddable Go runtime API (`NewChecked`, `RunTask`, `ServeRuntimeAPI`, channel bots, coder passthrough).
- `llm/`: shared LLM types, interfaces, pricing/context catalogs (`model_context_windows.yaml`, `model_latest.yaml`).
- `providers/`: LLM backends (`providers/uniai/`, `providers/codex/`, `providers/xaioauth/`).
- `tools/` and `tools/builtin/`: tool registry, built-ins (`bash`, `powershell`, `read_file`, `write_file`, `edit_file`, `url_fetch`, `web_search`, `contacts_*`, `agent_send`, `job_list`, `job_manage`, `plan_create`, `image_*`, `channel_post`), and channel-specific tools (`tools/accountdm/`).
- `skills/`: skill discovery, selection, and installation logic for `SKILL.md`.
- `internal/plugins/`: Claude Code-format and `.morph-plugin` plugins (skills, hooks via `command`, `mcp_tool`, or embedded `moejs` `js`, MCP servers, agent files as a role set, offered jobs, Console Canvas pages—both native TSX and sandboxed HTML WebViews, including standalone `surface` workbenches—embedded `moejs` custom tools, background `service` workers, channel plugins, memory modules, and `"orchestration"` multi-topic host APIs); `docs/plugins.md` documents the contract.
- `internal/pluginjs/` and `internal/pluginmemory/`: the `moejs` host a plugin's JavaScript module runs in, and the runtime of a plugin that keeps the agent's memories (its `memory` module: `search`, `add`, `ingest`, `forget`).
- `plugins/`: installable plugins (`showcase`, `achievements`, `rearview`, `board`, `swarm`, `sprint`, `lead`, `mem0`, `graphiti`, `zep`, `nowledge-mem`); `internal/plugins/builtin/` holds compiled-in plugins (`channel-bluesky`, `channel-discord`, `channel-lark`, `channel-line`, `channel-mixin`, `channel-slack`, `channel-telegram`, `channel-wechat`, `channel-wecom`, `channel-whatsapp`, `channel-x`); `internal/telegramlegacy/` reads the Telegram settings of the Go runtime the `channel-telegram` plugin replaced, and `internal/wechatlegacy/` the WeChat ones (`wechat.*`) for `channel-wechat`, and `internal/mixinlegacy/` the Mixin settings of the Go runtime the `channel-mixin` plugin replaced.
- `internal/wecom/`: the host of the private WeCom Intelligent Robot channel (owner binding, pairing, approvals, reminders, outbox; `wecom.json`); its socket is the built-in `channel-wecom` plugin, run for it by `internal/channelruntime/wecomchannel` and never by the generic plugin channel runtime. `internal/wecomjs/` holds the cases the plugin's `transport.js` is checked against (`internal/channelruntime/pluginchannel/wecom_transport_test.go`), and `internal/wecomjs/parity.sh` holds the Go reference decoder (test files of `internal/wecom`) to the same cases.
- `internal/codersessions/` and `internal/coderusage/`: persistent stdio/ACP sessions and quota/usage readers for external coding CLIs (`codex`, `claude`, `agy`, `grok`, `copilot`, `muse`).
- `demo/`: embedding examples (`demo/embed-go/`, `demo/embed-cli/`, `demo/embed-console/`).
- `docs/`: repository documentation (`docs/channels/`, `docs/console/`, `docs/arch/`, `docs/release/`), plus `web/vitepress/` for the public docs site (`docs.mistermorph.com`).
- Configs: `assets/config/config.example.yaml` is the canonical template. Without `--config`, runtime config and state live in `~/.morph/agent.db` (`morph config` / Console Settings).

## Build, Test, and Development Commands

- Build CLI (without rebuilding Console): `go build -o ./bin/morph ./cmd/mistermorph`
- Build CLI with embedded web Console: `./scripts/build-backend.sh --output ./bin/morph`
- Build desktop app + embedded backend: `./scripts/build-desktop.sh --release`
- Run (no build): `go run ./cmd/mistermorph --help`
- Test: `go test ./...`
- Static checks: `go vet ./...`
- Example run:
  - `./bin/morph run "Summarize this repo" --provider openai --model gpt-5.4 --api-key "$MISTER_MORPH_LLM_API_KEY"`

### Console (`web/console-nsh`) & Desktop (`desktop/nsh`)

The Console is a TSX app on nsh (`0.10.1`). The web Console, the desktop app (`desktop/nsh`, GTK 4 on Linux and GPUI on macOS/Windows), the Android app, and the iOS app are all built from it; the CLI embeds its web build.

- Type check: `nsh check` (in `web/console-nsh`).
- Tests: `web/console-nsh/scripts/test.sh` runs the test files in parallel batches (~3 minutes); single file: `nsh test --web-host tests/noHost.js tests/<name>.test.tsx` in `web/console-nsh`.
- Web build: `web/console-nsh/scripts/build-web.sh <dir>`; Android: `web/console-nsh/scripts/build-android.sh`; iOS: `web/console-nsh/scripts/build-ios.sh`.
- `scripts/build-backend.sh` builds the web Console, stages it, and builds the Go backend with it embedded.
- `web/console-nsh/PORTING.md` lists nsh platform quirks and porting traps; `docs/arch/trace-upstream.md` tracks local nsh patches.

## Demos (Embedding)

- Go library demo: `cd demo/embed-go && OPENAI_API_KEY="..." go run . --task "List files and summarize."`
- CLI subprocess demo: `go build -o ./bin/morph ./cmd/mistermorph`, then `cd demo/embed-cli && MISTER_MORPH_BIN=../../bin/morph OPENAI_API_KEY="..." go run . --task "Search for OpenAI and fetch the first result"`
- Console endpoint demo: `cd demo/embed-console && OPENAI_API_KEY="..." go run .`
- Demos require network access to an OpenAI-compatible provider.

## Coding Style & Naming Conventions

- Format Go code with `gofmt` (`go fmt ./...` is fine for day-to-day).
- Package names are lowercase; exported identifiers use `PascalCase`; locals use `camelCase`.
- Keep provider-specific behavior in `providers/<name>/` and avoid leaking it into `agent/`.

## Testing Guidelines

- Use the standard `testing` package; colocate tests as `*_test.go` next to the code they cover.
- Prefer table-driven tests and subtests (`t.Run("case", ...)`) for tool/provider edge cases.

## Engine Hooks & HTTP Endpoints

- `agent.Engine` itself has no HTTP server; it supports per-step hooks via `agent.Hook` + `agent.WithHook(...)`, tool hooks via `agent.WithToolHooks(...)`, and stop hooks via `agent.WithStopHook(...)`.
- Inbound HTTP/WebSocket surfaces live in runtime layers: `morph console` (`cmd/mistermorph/consolecmd`), the `/runtime` control API and `POST /poke` triggers (`internal/daemonruntime`), `morph relay serve` (`internal/relaytunnel`), and the webhooks of JavaScript channel plugins at `/webhooks/channel/<id>` (`internal/channelruntime/pluginchannel`; served by the Console without a session, by `morph plugins channel --webhook-listen`, and by `morph line`, which runs the `channel-line` plugin and also serves its webhook at `--line-webhook-path`).
- Built-in `url_fetch` supports `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, and `DELETE` with optional headers, body, and `auth_profile`.

## Security & Configuration Tips

- Prefer `MISTER_MORPH_LLM_API_KEY` (or system keyring `${secret:...}` / `${aws-sm:...}` references) over committing plaintext secrets; treat logs as sensitive when enabling debug/thought output.
- When adding/changing config keys, update `assets/config/config.example.yaml` (the canonical template used for docs and defaults verification).
- When adding/changing a field of the plugin manifest (`.morph-plugin/plugin.json`), update its JSON Schema, `assets/schema/morph-plugin.schema.json`, with a description, and the full example beside it, `morph-plugin.example.json`; `internal/plugins/schema_test.go` fails when the two differ.
- The other plugin contracts are written down in `assets/schema/` too; update the file with the code, and the tests beside the code fail when the two differ: a native TSX Canvas UI module's controls and theme helpers (`morph-plugin-ui.d.ts`, `cmd/morph-plugin-compiler/src/ui.tsx`), a hooks/Canvas-action module's functions (`morph-plugin-hooks.d.ts`, `internal/plugins`), a custom tools module's (`morph-plugin-tools.d.ts`, `internal/plugins`), a background service module's (`morph-plugin-service.d.ts`, `internal/plugins`), a memory module's (`morph-plugin-memory.d.ts`, `internal/pluginmemory`), a channel module's (`morph-plugin-channel.d.ts`, `internal/channelruntime/pluginchannel`), the `host` object they receive (`morph-plugin-host.d.ts`, `internal/pluginjs`), and a hook's input and output (`morph-plugin-hook-input.schema.json`, `morph-plugin-hook-output.schema.json`, `internal/plugins`). Each module interface has a starter module beside it (`*.example.js` / `*.example.tsx`).

## Model Catalogs

- Model pricing comes from uniai (`uniai.DefaultPricingCatalog`, picked up by bumping the uniai version). Each time model pricing is updated (new models or new prices), update the context window sizes in `llm/model_context_windows.yaml` as well: add every new model (with its common aliases), and correct changed windows.
- Take window sizes only from the provider's official docs, and record the page in `sources` with the `checked_at` date. Do not guess a size; leave a model out until its docs state one.
- Add new models to the lookup checks in `llm/model_context_window_catalog_test.go`.
- The Console's Models page shows each provider's latest generation by default: the newest release of each line it sells, listed in `llm/model_latest.yaml`. With each uniai bump, add a new model there when it is the newest of its line and take out the one it replaces, and set `checked_at`. `internal/modelslibrary` fails when the list names a model the catalog does not price.

## Commit & Pull Request Guidelines

- This checkout may not include Git history; if it does, match existing conventions. Otherwise, use Conventional Commits (`feat:`, `fix:`, `docs:`, `refactor:`).
- PRs should include: a clear description of the behavior change, how to run it locally, and any config/flag updates.
