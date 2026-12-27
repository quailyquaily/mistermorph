# Plugin (`plugins/rearview`): zero-privacy closed-vocabulary diagnostic ledger and freeze Canvas

## lyric · 2026-12-28 01:05

Depends on Wave-1 plugin host upgrades: `FT373` (unified `TurnEnd` outcomes across native + direct coder topics and `SubagentStart`/`SubagentEnd`), `FT374` (`moejs` in-process `hooks.js` and `host.canvas`), and `FT377` (Canvas workbench `surface: "both"` and `open_session`). Keep in `backlog/` until `FT373`, `FT374`, and `FT377` are merged into `master`, then move to `new/`.

### Goal

Build an official installable plugin at `plugins/rearview/` implementing the **Rearview** zero-privacy local diagnostic footprint ledger entirely outside `agent.Engine`—so users experiencing stalls, tool errors, or provider failures can inspect and export a mathematically privacy-safe execution skeleton (`2026-12-28T01:05Z  rv_a1b2c3d4  turn>read>bash!>provider  ?`) without ever exposing prompts, file paths, arguments, secrets, or usernames.

### Required behaviour

#### 1. Non-negotiable privacy & honesty invariants (`plugins/rearview/hooks.js`)

- **Closed 25-waypoint vocabulary (fail-closed)**:
  - Allowed waypoints only: `turn`, `agent`, `coder`, `provider`, `reference`, `bash`, `powershell`, `read`, `edit`, `write`, `glob`, `grep`, `task`, `skill`, `websearch`, `webfetch`, `url_fetch`, `codemode`, `image`, `todo`, `contacts`, `job`, `mcp`, `plugin_tool`, `tool`.
  - Built-in tools map to their fixed waypoint; **any MCP server/tool (`mcp_*`), plugin tool (`plugin_*`), user skill, or subagent role MUST collapse to its family name (`mcp`, `plugin_tool`, `skill`, `agent`)**. Any unrecognized string or `Object.prototype` key (`__proto__`, `constructor`, etc.) is dropped fail-closed.
  - Zero prompts, zero assistant replies, zero file paths, zero tool inputs/outputs, zero error messages, and zero contact/user IDs are ever stored.
- **Monotonic honest receipt marks (`✓` → `?` → `!`)**:
  - Rank: `✓` (0, verified completion receipt) < `?` (1, default / unconfirmed / interrupted / awaiting approval / stale >60m) < `!` (2, observed failure).
  - Re-visiting a waypoint within the same execution chain **only downgrades** its mark (`newRank > oldRank`): a tool that failed (`!`) and succeeded on retry (`✓`) keeps `bash!` on the chain so transient failures are never hidden.
  - Separate linear chains per main conversation turn (`root = "turn"` or `"coder"`) and per `SubagentStart`..`SubagentEnd` (`root = "agent"`). Open chains older than 60 minutes without `TurnEnd`/`SubagentEnd` are swept and closed honestly with `?`.
- **Dual-column `ledger.jsonl` & byte-transparent `freeze`**:
  - Stored in `<MORPH_PLUGIN_DATA>/ledger.jsonl` (rolling cap configurable via plugin `config`, default `10000` entries):
    `{"i":"rv_8chars","t":"YYYY-MM-DDTHH:MMZ","c":"turn>read>bash!","m":"✓","x":{"session":"console:..."}}`
  - Timestamp `t` is truncated to **minute precision** (no second/millisecond behavioral fingerprinting).
  - Local column `x.session` stays strictly on disk so clicking an entry in the Canvas jumps to the originating conversation via `open_session`.
  - `freeze` action exports **only** the 4 public columns (`t  i  c  m`, one line per entry) into `<MORPH_PLUGIN_DATA>/frozen/rearview-<YYYYMMDD-HHMM>.txt` and returns the exact plaintext to the Canvas for one-click copy—zero network upload code anywhere in the plugin!
  - Never inject Rearview entries into `SessionStart` or `UserPromptSubmit` context automatically.

#### 2. Package layout & Canvas UI (`plugins/rearview/`)

- `.morph-plugin/plugin.json` (`id: "com.mistermorph.rearview"`, `title: "Rearview"`, `logo: "logo.png"`, `files: [...]`, in-process `moejs` `hooks.js`, `canvas` with `surface: "both"`, non-confirm JS/command actions `filter`, `freeze`, `ack_milestone`, `clear`).
- `logo.png` (validated square 256×256–512×512 PNG).
- `canvas/index.html`: narrow-first (`280px+`), Aojashin/Midnight-aligned monochrome diagnostic viewer showing total entries, mark breakdown (`✓` / `?` / `!`), filter by mark or waypoint, clickable rows (`open_session` jump when `x.session` exists), and one-click **Freeze & Copy** preview modal showing the exact 4-column plaintext.
- Validate with `morph plugins validate ./plugins/rearview` and add Go + JS unit tests verifying closed-vocabulary collapsing, monotonic mark downgrade, stale chain sweep, and zero-leak `freeze` output.
