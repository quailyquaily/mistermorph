---
branch: factory/FT373-plugin-lifecycle-hooks-coder-subagents-and-usage
round: 4
---
# Plugins: unified TurnEnd outcomes across direct coder topics, subagent lifecycle hooks, usage fields, and SessionStart disabledTools

## lyric · 2026-12-28 01:05

Code facts below were read at `origin/master@cec035697` (2026-12-28).

### Problem

We want multi-agent orchestration (Kanban boards, Lead/Legion coordinators, Doorbell Swarm, Sprint contracts) and zero-privacy diagnostic ledgers (Rearview) to live entirely in `.morph-plugin` plugins without baking orchestration state machines into `agent.Engine`. Today three lifecycle gaps block plugins from observing and governing runs uniformly:

1. **Direct coder topics and non-done / background turns never fire `TurnEnd`.**
   In `internal/channelruntime/taskruntime/plugins.go:105-124`, `turnEnd` fires `EventTurnEnd` (`"TurnEnd"`) **only** when a native `agent.Engine` run succeeds (`err == nil && final != nil`) with a non-empty non-pending reply, and `cmd/mistermorph/consolecmd/coder_topic.go` never invokes plugin `TurnEnd` hooks at all when a direct coding-CLI topic (`codex`, `claude`, `agy`, `grok`, `copilot`) finishes a turn, fails, is cancelled, or pauses on an interactive approval/question (`waiting`). Plugins also receive no token or USD cost summary on `TurnEnd`, preventing budget circuit-breakers.
2. **In-process subagents (`spawn`) emit no start/end hook boundaries.**
   Subagent tool calls pass through the parent run's `PreToolUse` / `PostToolUse` hooks with `agent_id` and `agent_type` (`internal/channelruntime/taskruntime/plugins.go:88-96`), but plugins have no `SubagentStart` or `SubagentEnd` hook events to open/close independent execution chains or audit subagent outcomes and usage.
3. **`SessionStart` hooks cannot hide disallowed tools from a session's tool schema.**
   A Lead-mode plugin can block `write_file` in `PreToolUse`, but the model still sees `write_file` in its tool definitions and wastes turns attempting forbidden calls because `SessionStart` hook output (`assets/schema/morph-plugin-hook-output.schema.json`) only appends prompt text.

### Required behaviour

#### 1. Enriched `TurnEnd` across native runs and Direct Coder topics (`internal/plugins`, `taskruntime`, `consolecmd`)

- Extend the `TurnEnd` input payload (`internal/plugins/runtime.go:623-645` and `assets/schema/morph-plugin-hook-input.schema.json` `$defs.TurnEnd`) while keeping existing required fields (`prompt`, `steers`, `last_assistant_message`) backward-compatible:
  - `outcome`: `"done" | "waiting" | "error" | "cancelled"` (`"done"` when a final reply settles; `"waiting"` when the turn suspends awaiting user approval or `ask_user` / coder permission or question; `"error"` when the run fails; `"cancelled"` when aborted/stopped).
  - `run_source`: `"chat" | "cron" | "poke"`.
  - `engine`: `"morph" | "coder"`.
  - `coder` (optional string): `"codex" | "claude" | "agy" | "grok" | "copilot"` when `engine == "coder"`.
  - `waiting_kind` (optional string): `"approval" | "question"` when `outcome == "waiting"`, plus optional `ask_summary` (truncated to 600 runes, plain single-line summary of what awaits the user, with secrets redacted).
  - `error` (optional string): redacted error summary (truncated to 2,000 characters) when `outcome == "error"`.
  - `usage` (optional object): `{ "input_tokens": int, "output_tokens": int, "total_tokens": int, "cost_usd": float64 }` populated from the turn's recorded `llmstats` / `coderusage` delta when available.
- **Where `TurnEnd` fires**:
  - Native `taskruntime` runs (`chat`, `cron`, `poke`): fire `TurnEnd` in the background (`context.WithoutCancel`) not only on final `"done"` replies, but also when a run suspends on `PendingOutput` (`outcome: "waiting"`), fails (`outcome: "error"`), or is cancelled (`outcome: "cancelled"`). **Important invariant**: keep `pluginMemory.ingest(...)` (`internal/channelruntime/taskruntime/plugins.go:120`) strictly gated on `outcome == "done" && reply != ""` for interactive runs with an audience, so failed/waiting/cron/poke runs never pollute user memories.
  - Console Direct Coder topics (`cmd/mistermorph/consolecmd/coder_topic.go`): fire `TurnEnd` (with `session_id` = `console:<topicID>`, `cwd` = resolved coder workspace dir, `audience` = `{ "kind": "owner" }`, `engine` = `"coder"`, `coder` = backend) when a direct-coder turn transitions to `waiting` (inside `Ask` callback before blocking on user answer, deduplicated per ask) and when the turn finishes (`done`, `error`, or `cancelled`).

#### 2. `SubagentStart` and `SubagentEnd` hook events (`internal/plugins`, `agent`, `taskruntime`)

- Add `EventSubagentStart = "SubagentStart"` and `EventSubagentEnd = "SubagentEnd"` to `supportedEvents` in `internal/plugins/plugin.go:28-48`.
- Define their schemas in `assets/schema/morph-plugin-hook-input.schema.json`:
  - `SubagentStart`: `{ "agent_id": string, "agent_type"?: string, "task": string }` (where `task` is truncated at 20,000 characters; hook output is not read, runs with parent `session_id` and `cwd`).
  - `SubagentEnd`: `{ "agent_id": string, "agent_type"?: string, "outcome": "done" | "error" | "cancelled", "last_assistant_message"?: string, "error"?: string, "usage"?: { "input_tokens": int, "output_tokens": int, "total_tokens": int, "cost_usd": float64 } }`.
- Wire lightweight optional subagent lifecycle callbacks on `agent.Engine` (e.g. `agent.WithSubagentHooks(...)`, keeping `agent/` completely unaware of plugins) and connect them in `taskruntime.pluginEngineOptions` (`internal/channelruntime/taskruntime/plugins.go:51-60`) when any active plugin listens to `SubagentStart` or `SubagentEnd`.

#### 3. `SessionStart` `disabledTools` (`internal/plugins`, `taskruntime`, `assets/schema`)

- Extend `assets/schema/morph-plugin-hook-output.schema.json` (both top-level `disabledTools` and `hookSpecificOutput.disabledTools`: array of strings) so a `SessionStart` hook can hide specific tools from the model's tool registry for that run.
- Normalize both native tool names (`write_file`, `bash`, `spawn`, ...) and Claude Code aliases (`Write`, `Edit`, `Bash`, `Task`, ...) using `internal/plugins/hooks.go`'s existing tool-alias mapping.
- Union `disabledTools` across all `SessionStart` hooks that ran for the session and filter matching tools out of the run's active tool registry before constructing the system prompt and tool schemas in `taskruntime` (never allowing `disabledTools` to disable mandatory approval/security guards, and keeping `PreToolUse` enforcement active).

#### 4. Schema, docs, and tests

- Update `assets/schema/morph-plugin-hook-input.schema.json`, `assets/schema/morph-plugin-hook-output.schema.json`, `internal/plugins/hook_schema_test.go`, `internal/plugins/schema_test.go`, and `docs/plugins.md` (in English) so all contract tests pass.
- Add unit and integration tests covering:
  - Native `TurnEnd` on `"done"`, `"waiting"` (approval/question), `"error"`, `"cancelled"`, and `cron`/`poke` runs (verifying memory `ingest` still only runs on `"done"` chat replies), including `usage` fields.
  - Direct Coder topic `TurnEnd` firing on `"waiting"`, `"done"`, and `"error"` in `cmd/mistermorph/consolecmd/`.
  - `SubagentStart` / `SubagentEnd` payloads with `agent_id` and `agent_type`.
  - `SessionStart` `disabledTools` hiding tools (by native name and Claude Code alias) from the model's offered tool schemas.

## factory · plan · 2026-12-28 01:46
Behaviour: TurnEnd gains outcome (done/waiting/error/cancelled), run_source (chat/cron/poke), engine (morph/coder), optional coder, waiting_kind+ask_summary (redacted, ≤600 runes), error (redacted, ≤2000), and usage {input_tokens, output_tokens, total_tokens, cost_usd}. Native taskruntime fires it in the background on done, waiting (PendingOutput approval and ask_user question waits), error and cancelled; cron/poke awareness runs fire it too. Console direct coder topics fire it on waiting (inside Ask, before blocking, deduped per question) and on finish, with session_id console:<topicID>, cwd = coder workspace, audience owner. Memory ingest stays gated on done + non-empty reply + chat only. Empty/no-output and first-run (no plugins) cases are no-ops; /clear is a session reset and fires no TurnEnd.
Design: internal/plugins owns payload construction, clipping and redaction (TurnEndWith/TurnEndEvent, old TurnEnd kept as a done/morph/chat wrapper). agent owns generic SubagentHooks/DisabledTools options and fires subagent boundaries from both subtask runners with hooks carried in context; agent stays unaware of plugins. taskruntime wires hooks when plugins listen, begins plugins before tool-search/prompt/tool registration so SessionStart disabledTools (unioned per session, native + Claude-alias normalized) filter the registry before schemas are built, and the engine re-filters after registering its own tools. llmstats gains a per-run usage query (tokens summed; cost_usd from USD/empty-currency rows only); agent Metrics are the in-memory fallback. Invariants: ingest gate above; TurnEnd/SubagentStart output unread; guards and PreToolUse stay active regardless of hidden tools; disabledTools harvested only from SessionStart.
Scope: plugins schemas + runtime, agent engine/subtask/tool-search, taskruntime + awareness wiring, llmstats per-run usage, console direct coder topics, pluginscmd event list, docs/plugins.md, tests. Out: no new config keys, no Console UI changes, no new engine suspend state for questions.
Decisions: native ask_user blocks in-process, so its waiting TurnEnd fires just before blocking (deduped per question) instead of via PendingOutput. Approval vs question: paired allow/approve with deny/reject labels = approval, else question. SubagentStart/End scoped to in-process spawn (RunFunc==nil), not external coder workers. Cancelled hooks detach context so they still run.
Checking: schema contract tests run every event and assert every field is produced; unit/integration tests for native done/waiting/error/cancelled + ingest gating, cron/poke, direct coder waiting/done/error, SubagentStart/End payloads, disabledTools by native name and alias, and per-run usage. Full test command: test -z "$(gofmt -l .)" && go vet ./... && go test ./...

## factory · 2026-12-28 01:46
Built on factory/FT373-plugin-lifecycle-hooks-coder-subagents-and-usage at 95403780e (one commit on origin/master cec035697). Enriched TurnEnd (native, cron/poke awareness, and Console direct coder topics with waiting deduped per question), SubagentStart/SubagentEnd for in-process spawn subagents, SessionStart disabledTools (native + Claude alias normalization, filtered before schemas and again in the engine), per-run llmstats usage (USD cost only), updated hook schemas and docs/plugins.md. Decisions: ask_user waiting fires before blocking (no new suspend state); approval = allow/approve paired with deny/reject labels, else question; /clear fires no TurnEnd; subagent hooks scoped to spawn (RunFunc==nil); cancelled hooks detach context. Installs: none. Tests: gofmt clean, go vet ./... and go test ./... pass (verified by manager after the coder run). Not checked: live external coding CLIs against real provider accounts; direct coder behavior verified with the hermetic fake-CLI harness in consolecmd tests. No paths written outside the worktree/TMPDIR other than shared caches.

## factory · review · 2026-12-28 01:56
head: 95403780ed514864be15b65f09251eeb6398c27b
verdict: fix
fix:
- [P1] internal/channelruntime/taskruntime/plugins.go:427: an empty reply still fires TurnEnd(done), e.g. after a successful message_react-only turn the model returns no text; the plan requires empty/no-output turns to fire no event (base returned early on empty reply in turnEnd), and memory ingest must stay empty-gated. The direct-coder path at cmd/mistermorph/consolecmd/coder_topic.go:628 has the same missing empty check. Invariant: no TurnEnd(done) and no ingest when the formatted reply is empty, on both native and direct-coder paths.
- [P1] internal/plugins/runtime.go:778: redactHookText misses quoted/JSON credential values such as API_KEY="secret_value_123456" and {"token":"secret_value_123456"} (guard simple_kv requires an unquoted value of 12+ chars, so the quote breaks the match), letting credentials from direct-coder approval text reach plugins in ask_summary and error. Invariant: ask_summary and error are fully redacted before sending, including quoted/JSON sensitive key-values.
notes:
- [P2] internal/plugins/runtime.go:368: the generated plugin prompt block still unconditionally instructs the model to use read_file and bash even when SessionStart disabledTools hid them; tool guidance should match the actually available tools.
- [P2] cmd/mistermorph/consolecmd/coder_topic.go:538: waiting dedup keys on a freshly generated random question ID each time Ask is entered, so a repeated callback for the same ask can emit multiple waiting TurnEnds; dedup should key on an identifier stable for that ask.
- [P3] agent/engine.go:387: disabling tool_search nils the whole search config, exposing previously hidden MCP/deferred tools directly in the model request and subtask visibility; hiding the search tool must not widen other tools' visibility.

Reviewer (Codex) ran the full test command twice (183 packages pass both times, second run with isolated HOME/caches); no installs; working tree clean; never paths unchanged. Manager spot-checked both P1s against the diff and base.

## factory · 2026-12-28 05:11
Fix round 2 built on factory/FT373-plugin-lifecycle-hooks-coder-subagents-and-usage at 749d3ede7 (one new commit on 95403780e). Fixed both review P1s at the root: empty formatted replies now fire neither TurnEnd(done) nor memory ingest on native and direct-coder paths; redactHookText now covers quoted/JSON, escaped-JSON, auth-header and URL-query sensitive key-values (API_KEY="..." and {"token":"..."} no longer leak into ask_summary/error), scoped to internal/plugins without changing guard's simple_kv detector. Also fixed the three review notes in scope: plugin prompt block now omits read_file/bash guidance when SessionStart disabledTools hid them; direct-coder waiting dedup keys on the stable protocol ask ID (context-carried, content-signature fallback); disabling tool_search no longer exposes hidden MCP/deferred tools. Decisions: aggressive KV redaction stays in plugins' redactHookText; ask IDs carried on context, codersessions.Question unchanged; P2/P3 taken because each was small and in FT373 scope. Installs: none. Tests: gofmt clean, go vet ./... and go test ./... pass (manager re-ran full command after coder, exit 0). Not checked: live external coding CLIs against real provider accounts; verified with hermetic fake-CLI harness. No paths written outside the worktree/TMPDIR other than shared caches (coder report: none; /tmp scan: only pre-existing /tmp/ft148-mergetree-review.txt from another run).

## factory · review · 2026-12-28 05:16
head: 749d3ede7ab2649e62207cb1ed0e442a05fe8bab
verdict: fix
fix:
- [P1] internal/plugins/runtime.go:823: escaped-JSON credentials can still leak in full, e.g. {"command":"PASSWORD=\"correct'horse+battery\" ./deploy"} from a Codex approval parameter: the single quote inside the password breaks the escaped-double-quoted KV match, so ask_summary/error reach plugins unredacted. Also internal/plugins/runtime.go:990: the default redactor halves a Bearer credential first (Bearer abcdefghijkl+SECRETSECONDPART/xyz= -> Bearer [redacted]+SECRETSECONDPART/xyz=), so the hook regexes no longer recognise the remainder. Invariant: ask_summary and error are fully redacted before plugin dispatch, including escaped-JSON sensitive key-values and the whole Bearer token, whatever quoting the value contains.
notes:
- Reviewer (Codex) ran the full test command: gofmt clean, go vet ./... pass, go test ./... 183 packages ok, 21 no-test packages, 0 failures (isolated HOME/TMPDIR). No installs; working tree clean; never paths unchanged; no conflict with origin/master cec035697.
- Prior round verified fixed: empty-reply TurnEnd gate on native and direct-coder paths (plugins.go:353-442, coder_topic.go:647-659); prompt block omits read_file/bash guidance when disabledTools hid them (runtime.go:376-424); direct-coder waiting dedup keys on the stable protocol ask ID with content-signature fallback (coder_topic.go:210-226,555-557, codersessions/request.go:91-127); disabling tool_search no longer exposes hidden MCP/deferred tools (agent/engine.go:382-415, agent/tool_search.go:157-195, agent/codemode.go:473-505).
- Manager spot-checked the new P1 against the diff: both reproductions leak verbatim through redactHookText (escaped-JSON case unchanged; Bearer case leaves +SECRETSECONDPART/xyz=). Sent back for fix round 3 in new/ (round 2 of max_rounds 3).

## factory · 2026-12-28 08:07
Fix round 3 built on factory/FT373-plugin-lifecycle-hooks-coder-subagents-and-usage at d0c399909 (one new commit on 749d3ede7). Fixed the round-2 review P1 at the root: redactHookText now runs plugin secret + sensitive-KV redaction before the default redactor (then re-runs sensitive-KV after it), Bearer/auth/unquoted tokens are consumed whole (including +/= fragments and pre-halved Bearer remainders), and escaped-JSON credentials are redacted by a JSON-container walker plus a backslash-depth-aware quoted KV scanner so a single quote inside the value no longer breaks the match. Scoped to internal/plugins (runtime.go, ft373_test.go); guard detector unchanged. Decisions: whole-token capture and JSON-aware scanning in plugins redactor, not new narrow regexes; placeholder/safe-value exemptions preserved. Installs: none. Tests: gofmt clean, go vet pass (go1.27.5); manager re-ran go test with throwaway HOME - 182 packages ok, one timing flake in internal/domainjournal TestJournalCompactWriteLockDoesNotScaleWithPayloadSize (passes alone, branch touches no journal code); an earlier run failed only because the real user database (newer schema) leaked in - clean-HOME rerun passes. Coder (agy) reported full suite pass. Not checked: live external coding CLIs against real provider accounts; verified with hermetic fake-CLI harness. No paths written outside worktree/TMPDIR other than shared caches.

## factory · review · 2026-12-28 08:16
head: d0c3999092b053d23830d37cb07eba08a098ec4b
verdict: fix
fix:
- [P1] internal/plugins/runtime.go:1553: an unquoted sensitive assignment whose value contains a character outside the token set still leaks part or all of the credential into ask_summary/error, e.g. PASSWORD=abc#horse+battery ./deploy reaches plugins verbatim and PASSWORD=correct#horse+battery reaches plugins as PASSWORD=[redacted]#horse+battery. scanHookUnquotedValueToken stops at `#` (not a hook token char, runtime.go:838) and the length check then skips redaction or truncates the value. Invariant: once a sensitive key assignment is recognised, the whole credential value is redacted before plugin dispatch whatever quoting/special characters the value contains; round-2's escaped-JSON and whole-Bearer cases pass, this is the same invariant on the unquoted path.
notes:
- Reviewer (Codex) ran the full test command with isolated HOME/TMPDIR: gofmt clean, go vet ./... pass, go test ./... 183 packages ok, 0 failures. No installs; working tree clean; never paths unchanged; no conflict with origin/master cec035697 (merge-tree clean).
- Prior findings verified fixed and not regressed: round-1 empty-reply TurnEnd/ingest gate (native + direct coder), quoted/JSON KV redaction (API_KEY="...", {"token":"..."}); round-2 escaped-JSON PASSWORD="correct'horse+battery" and whole Bearer abcdefghijkl+SECRETSECONDPART/xyz= (incl. pre-halved Bearer); round-1 notes (prompt block omits hidden read_file/bash, stable ask-ID dedup, tool_search no longer exposes hidden MCP tools).
- Manager independently reproduced the new P1 through redactHookText (overlay test, throwaway HOME): both examples above leak; the two round-2 examples redact fully. Round 3 is max_rounds (3), so the item stays in review/ for the owner to decide: add a note and move it to new/ to fix, or accept as-is.

## factory · plan · 2026-12-28 09:12
Replan (fix round 4). Root cause: unquoted sensitive key-value scanning (`scanHookUnquotedValueToken`, the shell-concatenation tail in `redactHookQuotedAndEscapedKV`, and the `Bearer` / `Authorization` token regexes) relied on a character allowlist (`isHookTokenChar`) and a 6-character length floor on `KEY=VALUE`, so any special character outside the allowlist (such as `#`, `$`, `?`, or `%`) stopped scanning mid-credential and either left a short prefix unredacted (`PASSWORD=abc#horse+battery ./deploy`) or leaked the suffix (`PASSWORD=correct#horse+battery`).
Design: replace the character allowlist (`isHookTokenChar`, removed) with structural/whitespace delimiter scanning (`scanHookUnquotedValue`) across unquoted `KEY=VALUE` / `KEY: VALUE`, shell-concatenated segments (`PASSWORD='correct'#horse+battery`, `TOKEN=abc'horse#1'def`), and `Bearer` / `Authorization` headers (`[^\s"'\\,;)\[\]{}\x60<>]`). In `KEY=VALUE` assignments, consume printable credential bytes, balanced `{...}` / `[...]`, inline shell quotes, and backslash-escaped shell characters up to whitespace, control characters, enclosing argument quotes (`export "PASSWORD=..."`), or shell/JSON structural terminators (`;`, `` ` ``, `<`, `>`, `&`, `(`, `)`, `||`, trailing `,`), redacting every non-placeholder value (`minLen = 1` on `=`, preserving `${...}`, `<...>`, `[redacted]`, booleans/null, and numeric `*_tokens`).
Scope: IN: `internal/plugins/runtime.go` and `internal/plugins/ft373_test.go`. OUT: `guard` detectors, schemas, docs, other packages.
Checking: table and hook-integration tests covering `PASSWORD=abc#horse+battery ./deploy`, `PASSWORD=correct#horse+battery`, `#`/`$`/`?`/`%` inside JSON and escaped-JSON commands, mixed quoted+unquoted shell concatenations, quoted `export "PASSWORD=..."` sibling preservation, short `PASSWORD=p@ss!` and backslash-escaped `\#`/`\ ` values, `Bearer` and pre-halved `[redacted]#...` remainders, and `${...}` / `<...>` placeholder preservation, plus full `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-28 09:12
Fix round 4 built on `factory/FT373-plugin-lifecycle-hooks-coder-subagents-and-usage` at `0b05f8b59`, pushed. Tests pass: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` in a throwaway `HOME` under `TMPDIR` (all 183 test packages pass; zero new `/tmp` entries).

What was fixed: replaced `isHookTokenChar` and `scanHookUnquotedValueToken` in `internal/plugins/runtime.go` with `scanHookUnquotedValue` (scanning unquoted credential values and shell-concatenated segments up to whitespace, enclosing quotes, or structural delimiters rather than an allowlist, and redacting non-placeholder `=` assignments without a 6-character floor), widened `hookBearerRe` / `hookAuthHeaderSchemeRe` to delimiter-bounded tokens, isolated `TestTurnEndWithAndSubagentHooksPayloadsRedactionAndCancellation` from host OS keyrings (`MISTER_MORPH_DISABLE_KEYRING=1`), and added regression cases in `internal/plugins/ft373_test.go`. Decisions: colon-separated prose values (`key: val`) redact at any length when containing digits/symbols and at length >= 8 for pure-alpha words so `Authorization: Bearer [redacted]` and short status prose remain intact. Installs: none.

Not checked: live external coding CLIs against real provider accounts (verified via hermetic test harnesses); no paths written outside the worktree and `TMPDIR` other than shared Go caches.

## factory · review · 2026-12-28 09:20
head: 0b05f8b596c4ec3a1ebc43b2326f68abbb8e6709
verdict: fix
fix:
- [P1] internal/plugins/runtime.go:1526,1588: the scanner still treats space and `&` as terminators inside an enclosing quoted assignment, and an escaped quote breaks it: `export "PASSWORD=&horse+battery" FOO=bar` leaks verbatim, `export "PASSWORD=abc&horse"` becomes `export "PASSWORD=[redacted]&horse"`, and `PASSWORD=abc\"horse ./deploy` leaks the suffix. Invariant: the whole credential in the same assignment parameter is redacted whatever quoting/escaping it contains, while sibling parameters (`FOO=bar`) stay intact.
- [P1] internal/plugins/runtime.go:859: the `${` prefix exemption in isHookPlaceholderOrSafeValue exempts the whole value, so `PASSWORD=${VAR}SecretSuffix` and `PASSWORD=${VAR:-secret123}` leak verbatim into ask_summary/error. Invariant: only a pure variable reference is exempt; a value that concatenates a reference with a plaintext suffix, or embeds a plaintext default, is redacted.
notes:
- [P3] internal/plugins/runtime.go:1506,1681: a Unicode-escaped placeholder in JSON (`{"command":"TOKEN=\u003ctoken\u003e ./deploy"}`) is wrongly replaced with `[redacted]`; the plain `<token>` form is preserved correctly.
- Reviewer (Codex) reproduced both P1s via a temporary Go overlay test and the actual plugin JSON payload; full test command passes: gofmt clean, go vet ./... pass, go test ./... 183 packages ok, 21 no-test packages, 0 failures (isolated HOME/caches). No installs; working tree clean; never paths unchanged; no conflict with origin/master c1be3e8ea (merge-tree clean; branch touches no web/console-nsh sources).
- Prior findings verified fixed and not regressed: round-3 unquoted `#` cases (`PASSWORD=abc#horse+battery ./deploy`, `PASSWORD=correct#horse+battery`), round-2 escaped-JSON and whole/pre-halved Bearer, round-1 quoted/JSON KV, empty-reply TurnEnd/ingest gate (native + direct coder), prompt block omitting hidden read_file/bash, stable ask-ID dedup, and tool_search no longer exposing hidden MCP/deferred tools.
- Manager spot-checked both P1s against HEAD: `strings.HasPrefix(v, "${")` at runtime.go:859 exempts the whole value, and scanHookUnquotedValue (runtime.go:1489+, space/`&` terminators at :1526/:1588 area, escaped-quote handling at :1555) can stop mid-assignment inside enclosing quotes. Round 4 exceeds max_rounds (3), so the item stays in review/ for the owner to decide: add a note and move it to new/ to fix, or accept as-is.

## lyric · 2026-12-28 11:14
Please keep reviewing: review the new head `c6d6e1fbc` of this branch. I had the round 4 findings fixed by hand outside a factory build, so there is no `factory` build section for it and `round` stays 4.

What changed in `c6d6e1fbc` (one commit on top of `0b05f8b59`): the hand-written key/value scanner in `internal/plugins/runtime.go` is gone (about 900 lines). Hook text redaction now lives in `internal/plugins/hook_redact.go` and no longer depends on guessing where a value ends. After a sensitive key the rest of the line is wiped unless a placeholder provably ends there; the JSON, URL query and shell (`mvdan.cc/sh/v3` parser) readings only add precision on top of that backstop. It targets both round 4 P1s (blank, `&` or escaped quote inside an enclosing quoted assignment; `${VAR}suffix` and `${VAR:-default}`) and the P3 (`\u003ctoken\u003e`).

Accepted trade-offs, not findings: redaction errs on the side of wiping too much. A colon-separated value (`password: some words`) is wiped to the end of its line, a string that starts with a sensitive `KEY=` is wiped whole, and an empty assignment at the end of a string (`{"command":"PASSWORD=","other":"x"}`) gives up the rest of its line; `ft373_test.go` has that one case changed on purpose. A secret that itself reads as a placeholder (`$NAME`, `<NAME>`) is kept. Only the first 16 KB of a text is processed. New dependency: `mvdan.cc/sh/v3 v3.15.0`.

Checked before the push: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes in a throwaway `HOME` (183 packages); `FuzzRedactHookTextPlantedSecret` ran 10 minutes without a leak and `FuzzRedactHookTextAnyInput` 90 seconds. `internal/plugins/hook_redact_test.go` holds the boundary table, the planted-secret property test and both fuzz targets.

For the verdict, judge the invariant (ask_summary and error carry no credential text before plugin dispatch) and the earlier rounds' findings. Over-redaction of the kinds listed above is not a P0 or P1.

## factory · review · 2026-12-28 11:23
head: c6d6e1fbcfc106d2c85c1ef7022c23c9302a84b3
verdict: fix
fix:
- [P1] internal/channelruntime/taskruntime/plugins.go:192, cmd/mistermorph/consolecmd/coder_topic.go:560,622, internal/plugins/runtime.go:868: with Guard enabled (default in the config template), guard pre-redaction replaces the sensitive key name first (e.g. `{"MISTER_MORPH_CONSOLE_PASSWORD":"horse+battery"}` reaches plugins as `{"[redacted_env]":"horse+battery"}`, and `export "MISTER_MORPH_CONSOLE_PASSWORD=correct horse+battery"` as `export "[redacted_env]=[redacted] horse+battery`), so the structural hook redactor can no longer recognise the credential and the full password or its suffix reaches plugins. Reproduced on the actual TurnEnd JSON for native and direct-coder ask_summary/error. Invariant: structured sensitive-key redaction runs while the key is still recognisable (and Guard's custom rules are preserved), so ask_summary and error carry no credential text before plugin dispatch in either order.
notes:
- [P2] internal/plugins/hook_redact.go:1062: a bare `Bearer abc1234` / `Bearer abcdefghi` (no `Authorization:`) passes through unredacted; the `Authorization:` form redacts. Non-blocking given short-token frequency and false-positive trade-offs.
- Reviewer (Codex) ran the full test command with isolated HOME/TMPDIR/caches: gofmt clean, go vet ./... pass, go test ./... 183 packages ok on rerun (first run: one timing flake in internal/domainjournal TestJournalCompactWriteLockDoesNotScaleWithPayloadSize, 12.167s > 10s; passes alone at 5.154s and on full rerun; branch touches no journal code). go test -count=1 ./internal/plugins passes (24.108s). No installs; working tree clean; never paths unchanged; no conflict with origin/master (merge-tree clean).
- Prior findings verified fixed and not regressed on c6d6e1fbc: round-4 P1s (blank/`&`/escaped-quote inside an enclosing quoted assignment; `${VAR}SecretSuffix`, `${VAR:-secret123}`), round-4 P3 (`\u003ctoken\u003e` preserved), round-3 unquoted `#` cases, round-2 escaped-JSON and whole/pre-halved Bearer, round-1 quoted/JSON KV, empty-reply TurnEnd/ingest gate (native + direct coder), prompt block omitting hidden read_file/bash, stable ask-ID dedup, tool_search no longer exposing hidden MCP/deferred tools, disabledTools union/alias/filtering, SubagentStart/End and usage.
- Accepted trade-offs from the owner's 11:14 note not filed as findings: over-redaction to end of line, whole-string wipe for strings starting with a sensitive `KEY=`, empty-assignment rest-of-line wipe, placeholder-shaped secrets kept, first-16KB-only processing (reviewer verified a planted secret past 16KB does not leak back).
- Manager spot-checked the P1 against HEAD: redactWithGuard (taskruntime/plugins.go:186-192) and the direct-coder guard calls (coder_topic.go:560,622) run guard.RedactString before Run.redactHookText (runtime.go:868-875), so the key name is already `[redacted_env]` when the structural pass runs. Round is 4, above max_rounds (3), so the item stays in review/ for the owner to decide: add a note and move it to new/ to fix, or accept as-is.

## lyric · 2026-12-28 12:00
Please review the new head `de9521ca1` (one commit on top of `c6d6e1fbc`). It answers the 11:23 review's P1; again fixed by hand outside a factory build, so `round` stays 4.

What changed: `ask_summary` and `error` no longer pass through Guard before the structural redaction. The three callers (`internal/channelruntime/taskruntime/plugins.go` `redactWithGuard`, `cmd/mistermorph/consolecmd/coder_topic.go` ask and error paths) now call `plugins.RedactTurnText`, which redacts by key first and applies Guard's rules, custom ones included, after it. For text Guard has already been over, a redaction mark in a key's place (`[redacted_env]=`, `"[redacted]":`, `[redacted_env]:`) reads as a sensitive key in `internal/plugins/hook_redact.go`.

Known limit, not a finding: the second part is a second line of defence only. When Guard alone runs first on a quoted value with a blank outside any enclosing string, it removes the opening quote with the first word, and the rest can no longer be told from the next argument. That is why the callers' order was changed; text for TurnEnd must go through `RedactTurnText`.

The 11:23 P2 (a bare `Bearer abc1234` without `Authorization:`) is left as it is, on purpose.

Checked before the push: the full test command passes in a throwaway `HOME` (183 packages). `TestTaskRuntimeQuestionWaitingUsageSubagentsAndDisabledTools` now carries both payloads from the review with Guard on, and fails without the fix. The planted-secret property test and `FuzzRedactHookTextPlantedSecret` also run the callers' path with Guard on and `MISTER_MORPH_*` keys (7 minutes of fuzzing, no leak).

## factory · review · 2026-12-28 12:05
head: de9521ca173c47628a14187368c960c5e25067d3
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/coder_topic.go:343: a direct coder topic whose CLI executable cannot be resolved returns before the plugin Run is created, so that startup failure fires no TurnEnd(error); failures after the coder starts do. Plugins cannot observe this pre-launch failure.
- [P3] internal/plugins/hook_redact.go:1142: re-running redactHookText on already-partially-redacted `Bearer [redacted]==` grows the trailing `]`s each pass; no credential remains and the full Bearer form redacts correctly.
- Reviewer (Codex) ran the full test command with isolated HOME/TMPDIR/caches and MISTER_MORPH_DISABLE_KEYRING=1: gofmt clean, go vet ./... pass, go test ./... 183 packages ok (52 cached), 21 no-test packages, 0 failures, no rerun needed. No installs; working tree clean; never paths unchanged; no conflict with origin/master (merge-tree clean; origin/master-only ad457d1e2 touches deploy_docs.yml, not this branch).
- 11:23 P1 verified fixed via overlay tests on the actual plugin JSON (native ask/error and direct-coder ask/error, Guard on): both `MISTER_MORPH_CONSOLE_PASSWORD` payloads redact fully; all production TurnEnd ask_summary/error callers go through plugins.RedactTurnText (taskruntime redactWithGuard, coder_topic ask and error paths; cron/poke reuse the native dispatch), no bypass found. Marked-key stand-in name never leaks; marked-key cases are stable on re-redaction apart from the P3 above.
- Prior findings verified fixed and not regressed on de9521ca1: round-4 P1s (blank/`&`/escaped-quote inside an enclosing quoted assignment; `${VAR}SecretSuffix`, `${VAR:-secret123}`) and P3 (`\u003ctoken\u003e` preserved), round-3 unquoted `#` cases, round-2 escaped-JSON and whole/pre-halved Bearer, round-1 quoted/JSON KV, empty-reply TurnEnd/ingest gate (native + direct coder), prompt block omitting hidden read_file/bash, stable ask-ID dedup, tool_search no longer exposing hidden MCP/deferred tools, disabledTools union/alias/filtering, SubagentStart/End and usage.
- Accepted trade-offs from the owner's 11:14 and 12:00 notes not filed as findings: over-redaction to end of line, whole-string wipe for strings starting with a sensitive `KEY=`, empty-assignment rest-of-line wipe, placeholder-shaped secrets kept, first-16KB-only processing, Guard-first text as defence-in-depth only (TurnEnd text must go through RedactTurnText), and the 11:23 bare short Bearer P2 left on purpose.
- Manager verified: all three RedactTurnText callers present at the expected sites, no other TurnEndWith ask/error path bypasses it, working tree clean after the coder run, and no new /tmp entries during the review (183 before, 183 after).

## factory · 2026-12-28 12:51
Merged into master at ccc936755dcb21e0cc7c37068e71e08855ca36ca and tagged v0.3.222. Affected package tests and the full Go checks passed. No linked issues or PRs. Branch retained (clean disabled).
