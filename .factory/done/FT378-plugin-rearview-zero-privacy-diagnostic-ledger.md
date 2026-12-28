---
branch: factory/FT378-plugin-rearview-zero-privacy-diagnostic-ledger
round: 2
---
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

## factory · plan · 2026-12-28 14:53

Behaviour: UserPromptSubmit opens the main chain (root `turn`, `?`); a Direct Coder TurnEnd with no open chain creates and closes a `coder`-root chain. PreToolUse records the waypoint in flight, PostToolUse marks it verified, PostToolUseFailure marks it failed; SubagentStart/SubagentEnd open and close a separate `agent` chain keyed by agent_id, and tool calls carrying agent_id join that chain. TurnEnd closes the main chain (error adds `provider!`, waiting/cancelled close at least `?`, done keeps the chain as-is). Open chains older than 60 minutes are swept to `?` on the next hook. Empty ledger shows zeros; freeze of an empty ledger is empty text. Canvas actions: filter (mark/waypoint view, no ledger mutation), freeze (exact 4-column plaintext for copy), ack_milestone (records an ack count/minute/size; never alters marks), clear (empties the ledger). No hook ever returns context (no SessionStart/UserPromptSubmit injection) and no hook throws.

Design: plugins/rearview/hooks.js holds the closed 25-waypoint vocabulary (explicit allowlist; mcp/plugin/skill families collapse; unrecognized, over-long, `__proto__`/`constructor` names dropped fail-closed), monotonic marks (a mark only worsens within a chain, so fail-then-retry keeps `!`), minute-precision timestamps, and entries of exactly `{i,t,c,m,x}` where `x.session` is the only local column. The moejs host has no filesystem and hooks/actions have separate host.storage files, so the ledger lives in canvas state.json (the one store both sides read; capped by ledger_cap and by 1,000,000 bytes), open chains live in hooks storage, and freeze/filter/clear act on the whole ledger. A frozen text that cannot fit whole is partial (newest fitting lines) and flagged as such.

Scope: plugins/rearview/ plus one listing row each in plugins/README.md, docs/plugins.md, web/vitepress/docs/guide/plugins.md and AGENTS.md, and internal/plugins/rearview_test.go. No agent.Engine change, no network code.

Decisions: the ledger is not a literal ledger.jsonl file and freeze does not write frozen/*.txt, because no moejs host API can write arbitrary plugin-data files (documented in the plugin README); x.session is set only for console:<topic_id> sessions, since a JS hook otherwise receives only a UUID session_id and making native turns clickable needs a host contract change; `reference` is reserved vocabulary and never emitted; `tool` covers built-ins with no waypoint of their own; `t` is the minute the entry closed.

Checking: Go tests driving the installed plugin through the Store/Run APIs plus moejs-VM unit cases (vocabulary collapse, monotonic downgrade, stale sweep, cap/size, zero-leak freeze); `morph plugins validate ./plugins/rearview`; full factory test.

## factory · 2026-12-28 14:53

Built on `factory/FT378-plugin-rearview-zero-privacy-diagnostic-ledger` (round 1), commits `5338f8cfe` (plugin + tests) and `e45e9b42e` (docs). Two deviations from the plan, both recorded above: the ledger lives in canvas state.json because hooks and Canvas actions have separate host.storage files and JS has no filesystem (no code writes a literal ledger.jsonl or frozen/*.txt; the plugin README says so), and x.session is empty except for console:<topic_id> sessions. PreToolUse records a call in flight instead of visiting at `?`, so a later verified result can still land; a call with no result closes at `?`. Session/agent ids are kept only as salted hashes while a chain is open. Installs: none. Tests: gofmt clean, go vet clean, `go test ./...` passes (186 packages ok, gate exit 0), `morph plugins validate ./plugins/rearview` OK, and the new Rearview tests pass; the coder also ran mutation checks (seven deliberate breaks of hooks.js each failed the tests) and a headless-Chrome probe of the Canvas at 280px and 900px (list, filters, open_session rows, freeze modal, copy, two-press clear; no overflow or console errors) with a stubbed bridge. Not checked in a real Console/desktop/mobile web view, and no live provider run (hooks driven through the Go Run/Store APIs only). Outside the worktree the coder wrote the Go build cache (~/.cache/go-build) and one memory note under its own ~/.claude projects folder; no /tmp paths were named for this item.


## factory · review · 2026-12-28 15:10
head: e45e9b42e8b44ae1d8b3421dc99df85c315c88b4
verdict: fix
fix:
- [P1] plugins/rearview/hooks.js:275: every closed record persists millisecond start/close times `s` and `at` into `recent` (up to 16). After `clear`, those records and their associated Console sessions remain; reproduced. Closed records must obey the minute-precision privacy invariant, and clearing must leave no diagnostic copies behind.
- [P1] plugins/rearview/hooks.js:602: `filter` and `ack_milestone` both call the deleting `fitLedger`. With a legal 9,258-record ledger at 999,992 bytes, either action drops it to 8,332 records, silently deleting 926. Filtering and acknowledging must not change ledger content.
notes:
- [P2] plugins/rearview/hooks.js:548: a sweep closing more than 16 stale chains appends only `store.recent` and ignores the full `closed` list; measured 20 stale chains removed from open storage with only 16 reaching the ledger. Every swept chain should leave a closed record.
- [P2] plugins/rearview/hooks.js:440: `freezeText` checks line shape only, not the closed vocabulary word by word; hand-edited state containing `turn>constructor`, `turn>__proto__` or `turn>private_name` exports as-is. Normal entry points reject these names; the export boundary must enforce the same closed vocabulary.
- [P2] plugins/rearview/hooks.js:590: near the byte budget the final `fitLedger` deletes the just-created `frozen`; reproduced with the 999,992-byte sample, leaving the Canvas stuck on "Freezing…". Even when no line fits, freeze must return an explicit partial/empty result instead of vanishing.
- [P3] plugins/rearview/canvas/index.html:237: new-since-ack count is derived from ledger length difference, so at the rolling cap it reads "0 new since" even as new records arrive.
- [P3] internal/plugins/rearview_test.go:396: tests check `recent[].e` fields but not the outer millisecond times, post-clear residue, >16-chain bulk expiry, or filter/ack behaviour near the byte cap.
Reviewer (Codex) ran the full factory test: gofmt and vet clean, 186 packages pass (one unrelated domainjournal timing flake passed on rerun and on the full rerun), `plugins validate` passes, Rearview tests pass (5 top-level, 28 subtests). No installs. Branch merges cleanly with master; no `never` path changed. Not checked in a real Console, mobile view, or live provider run; headless-Chrome canvas probe at 280px/900px only. Host storage limits sufficiently explain the ledger.jsonl/x.session deviations recorded in the plan.

## factory · plan · 2026-12-28 18:50

Replan (fix round 2). Root cause: closed entries lived in two stores, and one fitting function both counted and deleted. `recent` in the hooks' store (js_hooks_state.json) was a second copy of closed entries carrying millisecond `s`/`at` and x.session, invisible to canvas `clear` (hooks and actions run with different host.storage state files). `fitLedger` mixed computing display counts with enforcing cap/byte budget by deleting rows, so read-only actions (filter, ack) deleted data.

Design: no closed-entry copy in hook storage — `recent` is removed; `applyEvent` returns the full closed list and `onHook` appends that whole list to the canvas ledger (so a sweep of more than 16 stale chains leaves a record for every chain). A store written by round 1 is rewritten without `recent` by the next hook. Counting is split from deleting: `computeCounts` writes totals/by_mark/view.matched and removes nothing (filter, ack_milestone, freeze); `fitLedger` enforces cap and byte budget only when an entry is appended, leaving 512 bytes headroom under the 1,000,000 budget for what the actions add. One validator, `isPublicRow`, checks a public line word by word against the closed 25-word vocabulary (at most 25 words, valid minute/id/mark) and gates `readLedger`, `appendRecords`, `freezeText` and any stored frozen text, so hand-edited `turn>constructor`/`__proto__`/`private_name` rows are neither kept nor exported. `freezeLedger` always sets `frozen` — newest fitting lines, or empty text marked partial when none fits — and deletes no rows. The ledger carries a monotonic `seq` counting every appended entry (survives rolling drops, resets on clear); an ack stores `seq` and the page shows the difference, so "new since" works at the cap, with the old `ack.total` as fallback.

Scope: plugins/rearview/ (hooks.js, canvas/index.html, README.md) and internal/plugins/rearview_test.go. No Engine change, no network code.

Decisions: freeze deletes nothing (the round-1 fit-on-freeze would have dropped about 10% of rows at the byte sample just to make room); with `recent` gone, an entry lost to two concurrent state.json writes stays lost (noted in code and README); id de-duplication in appendRecords removed (it only existed for recent replay); `cleared_at` stays a millisecond clear time, not an entry time; hand-edited invalid rows are dropped on read.

Checking: Go tests for hook-store residue and millisecond fields after close, post-clear residue and no resurrection, legacy recent store, 20-chain sweep, filter/ack/freeze at a 1,000,000-byte sample, vocabulary-violating rows excluded from state and freeze, ack at the cap; mutation checks (11 deliberate breaks each failed a test); `morph plugins validate ./plugins/rearview`; headless-Chrome Canvas probe at 280px and 900px; full factory test.

## factory · 2026-12-28 18:50

Built on `factory/FT378-plugin-rearview-zero-privacy-diagnostic-ledger` (round 2, fix round), commit `6a3234200`. Fixed both P1 findings and the P2/P3 notes at the root: `recent` removed so closed entries exist only in the canvas ledger (no millisecond times or sessions persist after close, clear leaves no copy, legacy stores are rewritten without recent on the next hook); `computeCounts` is non-destructive so filter/ack/freeze change no rows (append path leaves 512 bytes of headroom; a round-1 ledger already at the limit may exceed 1,000,000 by ~130-300 bytes after a read-only action until the next append trims it — still under the host 1 MiB); the full closed list is appended so bulk sweeps lose nothing; `isPublicRow` enforces the closed vocabulary at read, append and freeze; freeze always returns an explicit record (partial/empty when nothing fits) and the page leaves "Freezing…" after 3s if no state arrives; `seq` drives ack-since at the cap. Decisions as in the replan; freeze deletes no rows. Installs: `GOTOOLCHAIN=go1.27.5` downloaded the go1.27.5 toolchain and modules into the shared Go module cache; nothing else installed. Tests: gofmt clean, `go vet ./...` clean, `go test ./...` passes (186 packages ok; manager re-ran the full gate, exit 0), `morph plugins validate ./plugins/rearview` OK, Rearview tests pass (9 top-level), 11 mutation breaks each failed a test, headless-Chrome Canvas probe at 280px/900px (ack at cap, legacy fallback, empty-partial freeze, no stuck Freezing, no overflow/errors). Not checked in a real Console/desktop/mobile web view, no live provider run (hooks via Go Run/Store APIs), no real concurrent hook writes. Outside the worktree the coder wrote only the shared Go caches; no /tmp paths were named for this item.

## factory · review · 2026-12-28 18:54
head: 6a32342001275d422007ea6f5373e05591e381da
verdict: pass
notes:
- [P3] plugins/rearview/README.md:29: the README says hand-edited invalid records are not shown. A simulated Canvas init message carrying `turn>private_name` still displayed the row, because canvas/index.html:195 only checks column count and the filter. Later actions clear the invalid record and freeze export rejects it. The doc should state the validation timing accurately.
- [P3] plugins/rearview/hooks.js:535: retested the round-1 999,992-byte, 9,258-row ledger: after consecutive filter, ack_milestone and freeze it reaches 1,000,250 bytes with all rows kept, freeze returns empty text with `partial: true`, and the next append drops it to 900,179 bytes. This matches the replan's disclosed deviation, stays under the host 1 MiB limit, and does not block.
Reviewer (Codex) ran the full factory test: gofmt and vet clean, `go test ./...` passes (186 packages), `plugins validate` passes, Rearview tests pass, and throwaway node probes confirmed legacy `recent` cleanup, post-clear residue-freedom, a 20-chain sweep landing in full, byte-cap filter/ack/freeze deleting no rows, and seq-based ack-since. No installs. Branch merges cleanly with master; no `never` path changed; reviewer made no changes. Both round-1 P1 findings and the P2/P3 notes are fixed at the root. Not checked in a real Console, desktop or mobile web view, no live provider run, no real concurrent hook writes.

## factory · 2026-12-28 22:45
Merged FT378 into master as a4422650cc7dbd75bc7d8c24af59de94ac138d01, tagged v0.3.224, and verified the push to origin (master head 9dcee8b2983ab168ffedbab58edbc21fece783f9). No linked issues or pull requests to close. The feature branch was retained.

The merge was clean. Its package tests (go test ./internal/plugins/...) passed.

On the merged tree with all six items of this ship, gofmt was clean, go vet passed and go test ./... passed (186 packages). Console nsh check passed and scripts/test.sh passed all 275 files (tests/local-cache.test.tsx on its second run by itself).
