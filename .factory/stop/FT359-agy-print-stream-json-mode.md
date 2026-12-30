# Coder: Antigravity CLI (`agy`) headless `stream-json` (`-p`) execution path

## lyric · 2026-12-26 20:20

Add a headless `stream-json` (`-p` / `--input-format stream-json --output-format stream-json`) execution path for Antigravity CLI (`agy`) in Morph, matching how Morph drives Claude Code (`claude -p`), instead of relying solely on `agy acp`.

### Why (live evidence, `agy 1.6.4`, 2026-12-26)

Code facts below were read at `origin/master@3f003936c` (local board `factory_board@6fb986eb4`). Protocol and model-selection behavior were verified live against `/home/morph/.local/bin/agy` (`1.6.4`) with `~/.gemini/antigravity-cli/settings.json` set to `"model": "Gemini Carbon (Medium)"`:

1. **`agy acp` ignores `settings.json` model selection and lacks a `--model` flag**:
   - A fresh `agy acp` session (after killing all previous `agy acp` processes) ran `Gemini Neon (High)` instead of the configured `Gemini Carbon (Medium)`.
   - `agy acp --help` exposes no `--model` flag (and no `--effort` or `--settings` flag).
2. **`agy -p` / headless mode honors `settings.json` and supports `--model`**:
   - `agy -p "..." --output-format json` (no `--model` flag) respected `settings.json` and ran `Gemini Carbon (Medium)`.
   - `agy --model gemini-helium-low -p "..." --output-format json` cleanly overrode the model and ran `Gemini Helium (Low)`.
3. **Operational reliability**: driving `agy` via headless NDJSON avoids `agy acp`-specific model/process drift and aligns with `internal/codersessions/claude.go`.

### Verified `agy 1.6.4` headless `stream-json` protocol

Verified both live against `agy 1.6.4` and against `https://antigravity.google/docs/cli/headless.md`:

- **Persistent multi-turn process (one process per session, matching `claude.go`)**:
  - Command: `agy --input-format stream-json --output-format stream-json`
    - Note: do **not** pass a bare `-p` before `--input-format`; `agy 1.6.4` rejects `-p --input-format ...` with `Error: -p took "--input-format" as its prompt`.
    - Cold session reopen: pass `--conversation <conversation_id>` (or `--resume <conversation_id>`, verified live on `agy 1.6.4` returning `num_turns: 2`).
    - Approval bypass: pass `--dangerously-skip-permissions` when `req.BypassApprovals` is true.
    - Optional model/effort override (if added): `--model <slug>` (from `agy models`, e.g. `gemini-4-carbon-medium`, `gemini-helium-low`) and `--effort <level>`.
- **Stdin NDJSON per turn**:
  - `{"event":"user","message":{"content":"<task>"}}` (verified live on `agy 1.6.4`; also accepts `content: [{"type":"text","text":"..."}]`).
  - Missing `"event"` returns an error result (`stream input message is missing the "event" field`); unknown event names (e.g. `"user_input"`) emit a warning and are ignored.
- **Stdout NDJSON events**:
  1. `init` (once at process start):
     `{"event":"init","conversation_id":"<id>","init":{"cwd":"...","tools":[...],"permission_mode":"...","model":"..."}}`
     (`init.model` is present only when overridden via `--model`).
  2. `step_update` (per step transition / text chunk):
     `{"event":"step_update","step_update":{"conversation_id":"<id>","step_index":N,"state":"ACTIVE"|"DONE","step_type":"user_input"|"agent_response"|"tool"|"checkpoint"|...,"tool_name":"...","text_delta":"...","duration_seconds":...,"usage":{...},"tool_info":{"name":"...","parameters":{...},"output":"...","error":{"type":"...","message":"..."}},"subagent_info":{...}}}`
  3. `result` (once at the end of each turn):
     `{"event":"result","result":{"conversation_id":"<id>","status":"SUCCESS"|"ERROR"|"CANCELED"|"INTERRUPTED"|"INVALID"|"WAITING"|"RUNNING","response":"...","error":"...","duration_seconds":...,"num_turns":N,"denied_actions":[...],"usage":{"input_tokens":...,"output_tokens":...,"thinking_tokens":...,"cache_read_tokens":...,"total_tokens":...}}}`
- **Usage accounting nuance (verified live)**:
  - On resumed / multi-turn conversations (`num_turns > 1`), `result.usage` is **cumulative** across the entire conversation, whereas each `DONE` `agent_response` (and `checkpoint`) `step_update` carries per-step `usage`.
  - Per-turn usage recorded into `coderusage.Run` must sum the turn's completed steps (or subtract the prior turn's cumulative `result.usage`) so multi-turn sessions never double-count tokens.
  - Verify whether `input_tokens` already includes `cache_read_tokens` or is exclusive (in our live resume test, turn 2 reported `input_tokens: 2416`, `cache_read_tokens: 9325`, `total_tokens: 2430`, which shows `input_tokens` **excludes** `cache_read_tokens` — confirm and normalize to `coderusage.ModelUsage` semantics where `InputTokens` includes cached reads).
- **Permissions limitation in headless mode**:
  - Unlike `claude -p --permission-prompt-tool stdio` and `agy acp` (`session/request_permission`), `agy`'s headless `stream-json` mode has **no interactive stdio permission callback**.
  - When `--dangerously-skip-permissions` is not set and an action is not covered by `permissions.allow` in `~/.gemini/antigravity-cli/settings.json`, `agy` soft-denies the tool call, exits `0` with `status: "SUCCESS"`, populates `result.denied_actions`, and logs a notice to `stderr`.

### Open decisions before moving to `new/`

1. **Coexist vs. replace `agy acp`**:
   - Option A (default switch + fallback path): add the headless `stream-json` path alongside `agy acp`, selectable via config (e.g. `tools.coder.agy_transport: "stream"` vs `"acp"`, defaulting to `"stream"`), or only using `acp` when explicitly selected.
   - Option B (full replacement): replace `agy acp` in `internal/codersessions/agy.go` with the `stream-json` driver entirely.
2. **Non-bypass behavior (`tools.coder.bypass_approvals.agy == false`)**:
   - In headless `stream-json` mode, confirm that non-empty `result.denied_actions` is treated as a hard error naming the denied actions (never a silent empty success), with an actionable hint pointing to `tools.coder.bypass_approvals.agy: true` or `permissions.allow` in `~/.gemini/antigravity-cli/settings.json`.
   - Confirm whether Console interactive runs still want `agy acp` when `BypassApprovals` is false, or should also use `stream-json`.
3. **Optional model override from Morph**:
   - Confirm whether this item only switches the transport (so `~/.gemini/antigravity-cli/settings.json` `"model"` takes effect automatically) or also adds an optional config/role model slug passed through `--model`.

### Required behaviour (once decisions above are locked)

1. **`internal/codersessions`**:
   - Add an `agy` headless `stream-json` session driver (parallel to `internal/codersessions/claude.go`) using `startProcess` with `agy --input-format stream-json --output-format stream-json` (plus `--conversation <id>` on cold reopen, `--dangerously-skip-permissions` when `req.BypassApprovals` is true, and optional `--model` if in scope).
   - Send one `{"event":"user","message":{"content":req.Task}}` line per turn and read until the turn's `result` event, keeping the process warm for subsequent turns in the same scope.
   - Capture `conversation_id` from `init` / `result` and report via `reportSession`; handle missing/unreadable resumed conversations by cleanly falling back to a fresh session (matching `claude.go`'s `seededResume` retry guard).
   - Stream `step_update` events into Morph's existing callbacks (`EventTextDelta` from `agent_response` `text_delta`, tool start/finish + `Progress` from `tool` steps with `tool_name`/`tool_info`, `Note` for intermediate prose before tool steps, subagent step progress).
   - Handle `result.status != "SUCCESS"`, auth failures (`run.NotSignedIn = true`, clear sign-in error), non-empty `denied_actions` (fail with denied action names rather than returning an empty success), empty text replies (fixed fallback line consistent with `claude.go` / `grok.go`), and context cancellation (terminate/clean up process without leaking stale `agy` processes).
   - Record accurate per-turn `coderusage.Run` tokens (without cumulative double-counting across turns; verify `input_tokens` vs `cache_read_tokens` normalization; attribute to `init.model` when present, else `"agy"`).
2. **Config & docs**:
   - If a transport or model config key is introduced, register defaults (`internal/configdefaults/defaults.go`), settings metadata (`internal/configsettings/fields.go`), runtime wiring, and `assets/config/config.example.yaml`.
   - Update English docs (`docs/tools.md`, `docs/configuration.md`, `internal/codersessions/sessions.go` package comment) to reflect the `agy` headless `stream-json` path and its permission/model semantics.

### Acceptance

- **Hermetic Go unit tests** (fake `agy` scripts with throwaway absolute `HOME`, no live account/network dependency):
  - Multi-turn session in a single warm `agy --input-format stream-json --output-format stream-json` process (verifies stdin `{"event":"user","message":{"content":...}}` framing, `init` + `step_update` streaming, and per-turn token accounting without cumulative double-counting).
  - Cold reopen via `--conversation <id>` and clean fallback when the saved conversation cannot be opened.
  - `--dangerously-skip-permissions` passed iff `BypassApprovals == true`.
  - Non-empty `result.denied_actions` returns an actionable error (never empty success); non-`SUCCESS` status and unauthenticated failures set `run.NotSignedIn` / clear errors.
  - Cancellation tears down cleanly without leaving orphan processes.
  - `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes.
- **Live check** against installed `agy`: confirm a headless `stream-json` run honors `~/.gemini/antigravity-cli/settings.json`'s `"model"` (unlike `agy acp`) and preserves context across two turns.

## factory · 2026-12-31
Moved to stop/: already implemented. `9c02ea241` landed on master the same day this backlog item was created (2026-12-26 21:16, `agy_stream.go` headless stream-json driver); FT370 (`ded54ffa3`) merged on top. No work remains. Verified against origin/master `eac2ec28a` 2026-12-31.
