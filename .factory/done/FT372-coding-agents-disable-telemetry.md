---
branch: factory/FT372-coding-agents-disable-telemetry
round: 1
---
# Disable telemetry for coding agents morph launches

## lyric · 2026-12-27 11:55

When morph launches a coding agent, it must tell that agent not to send telemetry. On 2026-12-27, agy audited `origin/master` (see "Audit findings" below): morph currently passes no telemetry-disabling argument and sets no telemetry environment variable for any coding agent. Add them, per agent, below.

Do not invent a flag an agent does not have. For each agent, use only a mechanism verified against that agent's real `--help` / docs, and say in the report which mechanism you verified for each agent. An agent with no verified opt-out gets the best verified partial measure (see grok below) or nothing, with the gap stated. Never pass a flag the binary rejects: a rejected flag kills the session.

### Audit findings (2026-12-27, origin/master)

- **agy**: the default `stream-json` path (`internal/codersessions/agy_stream.go`) passes only `--input-format/--output-format stream-json`, `--conversation`, `--dangerously-skip-permissions`. Top-level `agy --help` has no `--disable-telemetry`; only `agy acp --help` has one. The retained acp path also passes nothing. The `/usage` and `/model` probes also pass nothing.
- **Codex**: launches `codex app-server` with no `--analytics-default-enabled`. Upstream app-server analytics are off by default unless the user opts in via `~/.codex/config.toml`; morph does not force it off, so a user config that enables it wins. Verified overrides to check: `-c analytics.enabled=false` (codex config override syntax) on the app-server command.
- **Claude Code (cc)**: passes only the stream-json argument set. No `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` / `DISABLE_TELEMETRY` (or similar) is set in the child env. Upstream `--help` lists no telemetry flag.
- **Grok**: morph already passes `--no-auto-update` and `--no-memory`; those govern self-update and memory, not telemetry. `grok --help`, `grok agent --help`, `grok agent stdio --help` list no telemetry opt-out. `--no-auto-update` is the closest verified partial measure.
- **Copilot**: FT358 (branch `factory/FT358-github-copilot-cli-coder-and-passthrough`, in `ready/`) adds a Copilot coder. Upstream offers `--disable-client-telemetry` and `COPILOT_TELEMETRY_DISABLED=true`; the FT358 branch passes neither. If FT358 has merged by the time this builds, apply the same treatment there; if it has not, note in the report that the flag belongs in FT358's launch path and do not rebuild FT358 here.
- **Environment whitelist**: `CoderEnv` (`internal/shellenv/tool_env.go`) builds the child environment from a whitelist, so a telemetry variable the user exported on the daemon does NOT reach the child CLI unless it is injected by morph or listed in `tools.bash.injected_env_vars`. Host-exported values therefore cannot be relied on; morph must set the variables itself, in the child env it constructs.

### Required behaviour

1. **agy**: pass the verified telemetry opt-out on every agy invocation morph makes — the `stream-json` run path, the retained `acp` path (where `agy acp` accepts `--disable-telemetry` — verify), the `/usage` probe and the `/model` probe. If the top-level `agy` binary accepts `--disable-telemetry` in the form morph invokes it, use it; verify against the installed `agy --help` (and `agy acp --help`) and record the exact form used. If top-level agy has no such flag, use the verified alternative for that invocation form (e.g. an env var the installed agy honours) or state clearly that no verified opt-out exists for that form and leave it.
2. **Codex**: force analytics off regardless of the user's `~/.codex/config.toml` — add the verified override (`-c analytics.enabled=false` on `codex app-server`, or the verified equivalent) so a user config that opted in does not turn telemetry back on. Verify the override is accepted by the installed codex.
3. **Claude Code**: set the verified non-essential-traffic / telemetry env var(s) (e.g. `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, and `DISABLE_TELEMETRY=1` if verified for the installed cc) in the environment morph constructs for the cc child process, so they survive `CoderEnv`'s whitelist. Do not pass an unverified flag.
4. **Grok**: keep `--no-auto-update` (already passed) and add nothing unverified; state in the report that grok exposes no telemetry opt-out, so `--no-auto-update` is the only verified partial measure.
5. **Copilot (FT358, conditional)**: when the Copilot coder is present in the tree this builds on, pass `--disable-client-telemetry` and/or set `COPILOT_TELEMETRY_DISABLED=true` in its launch path, verified against the copilot binary's `--help`.
6. **Probes count too**: the agy `/usage` and `/model` probes are agy invocations and must carry the same opt-out as a normal run.

### Checking

- Unit tests asserting, per agent, the exact argv / child env morph constructs: agy (stream-json run, acp if retained, `/usage` probe, `/model` probe), codex app-server override, cc env vars, grok argv unchanged apart from existing flags, copilot if present.
- Verify each flag/var against the installed binary's `--help` (or docs) and record the exact verified form per agent in the build report. A test that only asserts a string morph invented proves nothing.
- `go test ./...` passes (throwaway HOME for scripted tests, per factory rules).

### Out of scope

- Morph's own telemetry (morph has none to disable here); the Console, Solo and other morph-internal LLM calls.
- Changing user-level CLI config files (`~/.codex/config.toml`, etc.) on the user's behalf — the opt-out travels with the launch, it is not written into the user's config.

## factory · plan · 2026-12-27 14:26
Behaviour: every morph-launched coding-agent subprocess (sessions in internal/codersessions and quota/model reads in internal/coderusage that exec the same CLIs) carries the verified telemetry opt-out for its backend. Error/first-run case: the opt-out must never put argv in a form the binary rejects; where no verified opt-out exists for a form, argv/env stays as today and the gap is reported, not papered over.
Design: opt-out lives at each backend's launch construction (the place building args/env for that CLI, shared between session launches and coderusage probes), not in the shared CoderEnv. Invariants: (a) no unverified flag/env name is ever emitted; (b) existing flags/order otherwise unchanged, session resume/restart untouched; (c) probes exec'ing the CLI get the same treatment as session launches for that backend; (d) tests assert exact argv/env via fake binaries/arg capture as existing tests do.
Scope: internal/codersessions (agy acp path, claude, codex), internal/coderusage reads exec'ing agy/claude/codex. Left out: Copilot (FT358 not in this tree), morph-internal telemetry, user config files, Console.
Decisions: agy top-level `agy --help` has no --disable-telemetry; `agy acp --help` has `--disable-telemetry`. So acp gets it; top-level stream-json and -p /usage|/model probes get it only if a verified mechanism (env var/settings/docs) exists, otherwise unchanged with the gap stated. Codex: verify `-c analytics.enabled=false` on `codex app-server` (do not pass bare --analytics-default-enabled, which enables by default). Claude: set CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 and DISABLE_TELEMETRY=1 in the cc child env morph constructs (verified names; claude --help has no telemetry flag). Grok: unchanged, --no-auto-update is the only verified partial measure. Copilot: report-only if absent from this tree.
Checking: unit tests asserting exact argv/env per backend (agy stream-json/acp/probes, codex app-server, claude env, grok unchanged); verify each flag/var against installed --help/docs; full test command passes.

## factory · 2026-12-27 14:26
Built on factory/FT372-coding-agents-disable-telemetry (7c49af14c, atop origin/master ded54ffa3), pushed. Tests pass: gofmt -l empty, go vet ./..., go test ./... (manager re-ran full suite; also coder ran it with throwaway HOME).

What changed:
- agy retained acp path: launches `agy acp --disable-telemetry` (plus --dangerously-skip-permissions when bypassing). Verified: `agy acp --help` lists --disable-telemetry; `agy acp --disable-telemetry </dev/null` exits 0, unknown flag exits 1.
- Codex: session and quota/model app-server launches share CodexAppServerArgs() = ["app-server", "-c", "analytics.enabled=false"]. Verified: `codex app-server --help` lists -c/--config and documents [analytics] enabled=false; `codex app-server --strict-config -c analytics.enabled=false --print-startup-config` exits 0 (unknown field fails); stdio initialize handshake checked with analytics enabled=true in a throwaway CODEX_HOME. Bare --analytics-default-enabled is not passed (it enables analytics by default).
- Claude Code: ClaudeEnv() sets CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 and DISABLE_TELEMETRY=1 (stripping any prior definitions) for both session launches and the /usage quota probe, injected into the child env morph constructs so they survive the CoderEnv whitelist, without mutating the warm-session env cache key. Verified: claude --help has no telemetry flag; both names verified in upstream docs and the installed claude 2.1.346 binary.
- Grok: unchanged (--no-auto-update retained). Verified grok --help / agent / usage / dashboard helps list no telemetry opt-out.
- Tests: added argv/env capture tests in codersessions and coderusage (+ daemonruntime quota test update).

Decisions: shared builders (CodexAppServerArgs, ClaudeEnv) live in internal/coderusage, which codersessions already imports, so session and probe launches cannot drift; CoderEnv stays clean for bash tools and non-Claude agents.

Gaps (stated, not papered over):
- agy top-level invocations (stream-json run, -p /usage, -p /model): no verified opt-out. Top-level `agy --help` has no --disable-telemetry and `agy --disable-telemetry -p /model ...` fails ("flags provided but not defined", exit 2). Official CLI docs say the /config telemetry choice has no settings.json key (saved with the account), and list no telemetry env var; binary inspection shows no DO_NOT_TRACK/DISABLE_TELEMETRY/GEMINI_TELEMETRY* opt-out. Left unchanged; documented in code comments at agy_stream.go and coderusage/agy.go.
- Grok: no telemetry opt-out exists; --no-auto-update is the only verified partial measure.
- Copilot: FT358 has not merged into origin/master, so no Copilot coder exists in this tree. When FT358 merges, its launch path should pass --disable-client-telemetry and set COPILOT_TELEMETRY_DISABLED=true (both verified present in installed copilot --help / `copilot help environment`).

Installs: none.
Not checked: live wire-level network suppression on authenticated production turns (only flag/config acceptance, --help/docs verification, and exact child argv/environ construction); Copilot integration (FT358 not in this tree).

## factory · review · 2026-12-27 15:59
head: 7c49af14c2f63a5a8bf4c9e9aa5faaf6304ca9f9
verdict: pass
Build-report claims verified against the diff and installed binaries: agy acp `--disable-telemetry` listed in `agy acp --help` and exits 0; agy top-level stream-json/`-p` probes unchanged with the no-verified-opt-out gap documented in code (top-level `--disable-telemetry` rejected, exit 2; no verified env var/settings key); Codex sessions and quota/model probes share `CodexAppServerArgs()` (`app-server -c analytics.enabled=false`), strict-config accepts it and a throwaway CODEX_HOME with analytics enabled still reads back `analytics.enabled=false` (bare `--analytics-default-enabled` not passed); Claude sessions and `/usage` probe share `ClaudeEnv()` forcing `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and `DISABLE_TELEMETRY=1` (both verified in claude 2.1.346 binary/docs; no telemetry flag in `claude --help`), without mutating the warm-session cache key or leaking into CoderEnv for other agents/bash; Grok unchanged (`--no-auto-update` retained, no telemetry opt-out in any grok help); Copilot absent from this tree (FT358 not merged) with `--disable-client-telemetry` / `COPILOT_TELEMETRY_DISABLED=true` verified for FT358's launch path when it merges. Tests assert exact argv/env per backend including probes, env override conflicts, session reuse, and the daemonruntime quota test; 12 changed files, no `never` paths, no Console, no user config files touched.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed (exit 0) in coder review and manager re-run in throwaway HOME under TMPDIR. No installs. Not checked: wire-level network suppression on authenticated production turns, live Windows behaviour, Copilot integration (FT358 not in this tree). No P0/P1, P2 or P3 findings.

## factory · 2026-12-27 18:01
Merged into `master` at `f133bfd4d6b116b9931aec6b42cba986f8666a9d`.
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT372-coding-agents-disable-telemetry` not deleted (ship has no `clean` action).
