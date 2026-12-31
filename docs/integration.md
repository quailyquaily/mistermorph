# Integration

## Embedding into Go and External Projects

MisterMorph supports three integration patterns:

- **Embeddable Go library (`integration` package):** `demo/embed-go/`
- **CLI subprocess (`morph`):** `demo/embed-cli/`
- **Custom Go backend serving a Console endpoint:** `demo/embed-console/`

### Quick Start (Go Library)

```go
cfg := integration.DefaultConfig()
cfg.BuiltinToolNames = []string{"read_file", "url_fetch", "job_manage"} // optional; empty = all built-ins
cfg.AddPromptBlock(`[[ Project Policy ]]
- Keep answers under 3 sentences unless asked for detail.`) // optional; appended under "Additional Policies"
cfg.Inspect.Prompt = true   // optional
cfg.Inspect.Request = true  // optional
cfg.Set("llm.routes", map[string]any{
	"main_loop": map[string]any{
		"candidates": []map[string]any{
			{"profile": "default", "weight": 1},
			{"profile": "cheap", "weight": 1},
		},
		"fallback_profiles": []string{"reasoning"},
	},
})
cfg.Set("llm.api_key", os.Getenv("OPENAI_API_KEY"))

rt, err := integration.NewChecked(cfg)
if err != nil { /* ... */ }
defer rt.Close()

reg := rt.NewRegistry() // built-in tools wiring
prepared, err := rt.NewRunEngineWithRegistry(ctx, task, reg)
if err != nil { /* ... */ }
defer prepared.Cleanup()

final, runCtx, err := prepared.Engine.Run(ctx, task, agent.RunOptions{Model: prepared.Model})
_ = final
_ = runCtx
```

### Runtime Lifecycle and Resource Rules

- **Configuration validation (`NewChecked` vs. `New`):** `integration.NewChecked` validates configuration upfront without making network requests or connecting MCP servers. The legacy `integration.New` constructor remains available; check `rt.Err()` before creating registries, engines, or bots.
- **Per-run cleanup (`PreparedRun.Cleanup`):** `PreparedRun` owns the LLM client, image client, inspector, and MCP connections created for that run. Always `defer prepared.Cleanup()` (idempotent across repeated calls).
- **Bot & job MCP lifecycles:** Telegram and Slack bot runners connect MCP servers using the context passed to `Run` and close them when `Run` returns. When jobs are enabled, the job loop (see [Jobs](#jobs)) opens its own MCP connections and closes them on shutdown. Calling `BotRunner.Close` cancels an active run.
- **Logger isolation:** `integration` uses its configured logger without mutating the host process's global `slog.Default()`.
- **Default workspace (`workspace_dir`):** Set `workspace_dir` to an existing directory when runs need a default project root. `NewChecked` validates the path, and `RunTask`, `NewRunEngine`, and `NewRegistry` share it. Leaving it empty preserves the `file_cache_dir` fallback.

## Capability matrix

| Capability | `NewRunEngine` / `RunTask` | Channel bots (`NewTelegramBot`, `NewSlackBot`, `NewMixinBot`, `NewWeChatBot`, `NewWhatsAppBot`) |
| --- | --- | --- |
| Configured built-in tools | Yes | Yes |
| Per-task references to enabled tools (e.g. `$bash`) | Yes | Yes |
| Configured `image_generate` and `image_edit` tools | Yes | Yes |
| MCP tools from `mcp.servers` | Yes | Yes |
| Skills, Guard, prompt blocks, and LLM routes | Yes | Yes |
| Elevated commands (`elevated` on `bash`/`powershell`; off by default, see [Elevated commands](#elevated-commands)) | Yes | Yes (unless `approver` routes to chat, the OS dialog appears on the bot's host) |
| Create and edit jobs (`job_manage`) | Yes | Yes |
| Execute jobs: scheduled, poke, and message triggers (see [Jobs](#jobs)) | While `RunJobs` or a bot runs | Yes, while `Run` is active |

> `integration` does not currently export LINE, Lark, Bluesky, Discord, or X bot constructors; run those channels through the `morph` CLI (`morph <channel>` or `morph plugins channel <id>`).

## Jobs

Jobs created via `job_manage` are stored in `<file_state_dir>/agent.db` (identical to the CLI). An embedded `integration.Runtime` executes scheduled jobs, heartbeats, manual runs, `POST /poke/{job_id}` triggers, and chat message triggers inside a single **awareness/job loop**—no separate `morph` daemon is required.

### Loop ownership

Each `Runtime` runs at most **one** job loop at a time, reference-counted across active owners:

- Any channel bot's `Run` (`NewTelegramBot`, `NewSlackBot`, `NewMixinBot`, `NewWeChatBot`, `NewWhatsAppBot`) while active
- `ServeRuntimeAPI` while serving
- `rt.RunJobs(ctx)` until `ctx` is canceled (use this when running neither a bot nor `ServeRuntimeAPI`, or to keep jobs alive independently)

```go
go func() {
	if err := rt.RunJobs(ctx); err != nil {
		log.Printf("jobs: %v", err)
	}
}()
```

The first owner starts the loop; running multiple bots on the same `Runtime` never double-runs jobs. When the last owner exits, the loop stops accepting new runs, waits for in-flight job runs to finish, and only then returns. While no loop is running, missed recurring occurrences are skipped, whereas overdue one-time jobs fire when the next loop starts.

### Runtime behavior and multi-process locking

- **Channel triggers:** Telegram and Slack bots fire `message` triggers watching their chats. (`NewTelegramBot` runs the built-in `channel-telegram` plugin; `TelegramOptions.Hooks` is deprecated and no longer called. `NewWeChatBot` and `NewWhatsAppBot` run the built-in `channel-wechat` and `channel-whatsapp` plugins.) `NewMixinBot` runs the built-in `channel-mixin` plugin, which is handed the job loop's triggers as the Telegram and Slack bots are. Discord, WeChat, and WhatsApp bots do not fire message triggers, though all of them keep the job loop alive while running.
- **HTTP poke triggers:** `ServeRuntimeAPI` and per-bot daemon listeners (`<channel>.serve_listen`) trigger jobs via `POST /poke/{job_id}` and wake awareness via `POST /poke`.
- **Task storage:** Job runs record under the `integration` task target (`<tasks dir>/integration`), each in its own topic (`_cron_<job id>`), visible via `ServeRuntimeAPI` and readable by downstream dependent jobs.
- **Heartbeat & fatal errors:** Heartbeat runs follow `heartbeat.enabled` and `heartbeat.interval` (logging alerts only). If the loop encounters a fatal startup/configuration error (such as an unresolvable route model), all active owners stop and return that error.
- **Disabling jobs:** No loop or trigger starts—and `RunJobs` returns `nil` immediately—when `tools.job_manage.enabled` is `false`, `BuiltinToolNames` omits `job_manage`, or `cron.enabled` is `false`.
- **Cross-process lock:** Multiple processes sharing the same state folder (e.g. a `morph` CLI daemon and an embedded runtime) coordinate through the job scheduler lock in `agent.db` so each scheduled run fires only once.

## Tool search and codemode for embedder tools

`RunTask`, `RunTaskWithOptions`, `NewRunEngine`, and channel bots enable `tools.tool_search` and `tools.codemode` by default, independent of `BuiltinToolNames`. Disable either explicitly via:

```go
cfg.Set("tools.tool_search.enabled", false)
cfg.Set("tools.codemode.enabled", false)
```

Custom `tools.Tool` implementations registered in your `tools.Registry` can implement two optional interfaces (wrapper tools must forward both):

```go
// Deferred hides the tool from model requests until discovered via tool_search (like MCP tools).
// Useful when registering large tool catalogs (e.g. from a self-managed MCP client).
func (t *myTool) Deferred() bool { return true }

// CodeModeExcluded blocks codemode scripts from invoking the tool, forcing direct model tool calls.
// Recommended for tools that prompt the user for confirmation before acting.
func (t *myTool) CodeModeExcluded() bool { return true }
```

When `TopicID` is set on `RunTaskWithOptions`, tools discovered through `tool_search` persist under that topic's context checkpoint root across subsequent turns, while other topics start from the default visible tool set.

## Elevated commands

`bash` (Linux, macOS) and `powershell` (Windows) can run commands as root/administrator after per-command user approval in a local OS dialog showing the command (`elevated: true`; the model never invokes `sudo` directly). See [Elevated commands](tools.md#elevated-commands) for the security model.

Elevation is **off by default** in embedded programs. Enable it as follows:

```go
func main() {
	// Must run first in main: before flag parsing, logging, or any stdout writes.
	integration.RunAskpassIfRequested()

	cfg := integration.DefaultConfig()
	cfg.Set("tools.bash.elevation.enabled", true)       // Linux, macOS
	cfg.Set("tools.powershell.elevation.enabled", true) // Windows
	rt, err := integration.NewChecked(cfg)
	if err != nil { /* ... */ }
	defer rt.Close()
	// ...
}
```

### Why `RunAskpassIfRequested` must run first in `main`

On Linux and macOS, elevated commands run via `sudo -k -A`, which re-executes the **current binary** with `MISTERMORPH_ASKPASS=1` as its askpass helper. When `MISTERMORPH_ASKPASS=1` is present, `integration.RunAskpassIfRequested()` retrieves the user-approved password from the parent agent socket, writes it to `stdout` for `sudo`, and terminates immediately via `os.Exit` (otherwise it is an instant no-op):

- Call it **before writing anything to `stdout`**, because `stdout` feeds the password directly to `sudo`.
- Call it **before initializing resources**, because `os.Exit` skips `defer` cleanup.
- Until `RunAskpassIfRequested()` has been called, `bash` withholds `elevated` on Linux/macOS even when `tools.bash.elevation.enabled` is `true` (returning `"this program does not show the approval dialog"` rather than accidentally spawning a second full instance of your application under `sudo`).

Windows elevates via UAC (no askpass helper), and Linux/macOS apps supplying a custom askpass binary (below) also do not need `RunAskpassIfRequested()`.

### Your own askpass program

If your application already ships a graphical password helper (for example, shared with `ssh` or `git`), point `tools.bash.elevation.askpass` to its path or `PATH` binary name. `sudo` then invokes your helper directly instead of MisterMorph's built-in dialog—eliminating the need for `RunAskpassIfRequested()`, a desktop session check, or `tools.bash.elevation.dialog`:

```go
cfg.Set("tools.bash.elevation.enabled", true)
cfg.Set("tools.bash.elevation.askpass", "/usr/lib/inua/inua-askpass")
```

Your helper follows the standard `sudo` askpass contract plus two environment variables and two `stderr` status markers (exported as stable Go constants in `integration`):

| Interface | Contract |
| --- | --- |
| `argv[1]` | `sudo` prompt string (MisterMorph passes `-p ""`). |
| `stdout` + exit `0` | Approved password written to `stdout`. |
| Non-zero exit | Approval denied or timed out; `sudo` aborts execution. |
| `MISTERMORPH_ELEVATE_COMMAND` (`integration.ElevateCommandEnv`) | Exact shell command to display to the user. |
| `MISTERMORPH_ELEVATE_DEADLINE` (`integration.ElevateDeadlineEnv`) | Approval deadline as Unix epoch seconds. |
| `mistermorph: administrator approval was declined` (`integration.ElevateDeclinedMarker`) | Write to `stderr` on user cancel so the model knows not to retry unprompted. |
| `mistermorph: administrator approval timed out` (`integration.ElevateTimedOutMarker`) | Write to `stderr` on deadline expiry so the model distinguishes timeout from command failure. |

Desktop session variables (`DISPLAY`, `WAYLAND_DISPLAY`, `DBUS_SESSION_BUS_ADDRESS`, `XDG_RUNTIME_DIR`, etc.) are forwarded through `sudo`. Without either `stderr` marker, a non-zero exit is reported as a generic `sudo` failure.

### Host requirements and configuration keys

Because system approval dialogs render on the host running your Go process, an interactive user must be present (keep elevation disabled on headless servers; note that Telegram/Slack bots display the dialog on the bot's host machine unless chat-based approval is configured):

| OS | Requirements |
| --- | --- |
| Linux | `sudo` + desktop session (`DISPLAY` or `WAYLAND_DISPLAY`) + graphical `pinentry`, `zenity`, or `kdialog` — **or** `sudo` + custom `askpass` binary |
| macOS | `sudo` + `osascript` (built in) — **or** `sudo` + custom `askpass` binary |
| Windows | Interactive user session (not a Windows service) |

| Config key | Default (Embedded) | Notes |
| --- | --- | --- |
| `tools.bash.elevation.enabled` | `false` (`true` in CLI) | Enables elevation on Linux and macOS. |
| `tools.bash.elevation.approval_timeout` | `2m` | Dialog wait budget added on top of command execution timeout. |
| `tools.bash.elevation.dialog` | automatic | Binary override; auto-detects system `pinentry`, `pinentry-gnome3`/`qt`/`gtk`, `zenity`, then `kdialog`. |
| `tools.bash.elevation.askpass` | none | Custom askpass executable (see [Your own askpass program](#your-own-askpass-program)). |
| `tools.powershell.elevation.enabled` | `false` (`true` in CLI) | Enables UAC elevation on Windows. |
| `tools.powershell.elevation.approval_timeout` | `2m` | UAC wait budget on Windows. |

Declined or timed-out prompts prevent command execution and instruct the model not to retry unless asked. Built-in shell tools emit `elevated_command_started` and `elevated_command_finished` events (command and outcome) to `slog.Default()`; passwords never pass through the agent process, LLM context, or logs.

## Prompt blocks

`integration.Config.AddPromptBlock(...)` appends static policy text under the system prompt's `Additional Policies` heading across `NewRunEngine`, `NewRunEngineWithRegistry`, `RunTask`, `NewTelegramBot`, and `NewSlackBot`. Use it for project-wide style rules, safety guardrails, or tenant policies without dropping down to `agent.New(...)` (which remains available when you need per-task dynamic prompt construction or full prompt replacement).

## Route Policies

`integration.Config.Set(...)` accepts the same `llm.profiles` and `llm.routes.<purpose>` policies as first-party CLI runtimes (fixed profile name, weighted per-run `candidates`, and route-local `fallback_profiles`):

```go
cfg := integration.DefaultConfig()
cfg.Set("llm.profiles", map[string]any{
	"cheap": map[string]any{
		"provider": "openai",
		"model":    "gpt-5-mini",
		"api_key":  os.Getenv("OPENAI_API_KEY"),
	},
	"reasoning": map[string]any{
		"provider": "xai",
		"model":    "grok-4.1-fast-reasoning",
		"api_key":  os.Getenv("XAI_API_KEY"),
	},
})
cfg.Set("llm.routes", map[string]any{
	"main_loop": map[string]any{
		"candidates": []map[string]any{
			{"profile": "default", "weight": 1},
			{"profile": "cheap", "weight": 1},
		},
		"fallback_profiles": []string{"reasoning"},
	},
	"think":       "reasoning",
	"plan_create": "reasoning",
})
```

- **Weighted `candidates`:** Picks one primary profile once per run and reuses it across all LLM calls in that run; on fallback-eligible errors, `fallback_profiles` are tried in order.
- **`/think <task>`:** Uses `llm.routes.think` (or the default profile when unset) and temporarily sets `reasoning_effort: "xhigh"` for that run.

## Closed questions on the decision route (`rt.Evaluate`)

`rt.Evaluate` answers structured closed questions (yes/no, fixed option choice, or numeric score) without building a system prompt or spinning up the agent loop—making it significantly faster than `RunTaskWithOptions` for classification or routing:

```go
res, err := rt.Evaluate(ctx, llm.EvaluateRequest{
	Scene: "game.move", // optional; defaults to "integration.evaluate"
	State: map[string]any{"board": board, "to_move": "white"},
	Questions: map[string]llm.Question{
		"move": {
			Kind:         llm.Choice,
			Instructions: "Pick the strongest legal move.",
			Options:      map[string]any{"a": "e2e4", "b": "d2d4", "c": "g1f3"},
		},
	},
}, integration.EvaluateOptions{})
if errors.Is(err, llm.ErrEvaluateUnsupported) {
	// Profile does not support Evaluate; fall back to RunTaskWithOptions.
}
move := res.Answers["move"].Selected // "a", "b", or "c"
```

- Resolves `llm.routes.decision` (honoring `candidates`, `fallback_profiles`, `typesafe` profiles, and decision-only `abilities: [decision]` profiles that use native OpenAI Decisions on OpenAI), or falls back to the default profile.
- Set `EvaluateOptions.Profile` to target a specific named profile directly; leave `Request.Model` empty to use the selected profile's model. Token usage is recorded in `usage.db` like standard calls.

## Runtime LLM Profile Selection

Each `integration.Runtime` maintains an instance-scoped `main_loop` profile selector (isolated per `Runtime` when a host creates multiple instances):

- `rt.GetLLMProfileSelection()` — returns the active selection strategy (`manual` override, fixed `auto` profile with `Current` populated, or weighted `auto` where `RouteType` is `"candidates"`, `Candidates` lists weights, and `Current` may be empty).
- `rt.ListLLMProfiles()` — lists available profiles.
- `rt.SetLLMProfile(profileName)` — forces `main_loop` to a specific profile (`manual` mode); other semantic routes (`plan_create`, `decision`, etc.) keep using their configured policies.
- `rt.ResetLLMProfile()` — clears the manual override and restores `llm.routes.main_loop`.

```go
selection, err := rt.GetLLMProfileSelection()
if err != nil { /* ... */ }

profiles, err := rt.ListLLMProfiles()
if err != nil { /* ... */ }

if len(profiles) > 0 {
	if err := rt.SetLLMProfile(profiles[0].Name); err != nil { /* ... */ }
}

rt.ResetLLMProfile()
```
