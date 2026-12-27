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
