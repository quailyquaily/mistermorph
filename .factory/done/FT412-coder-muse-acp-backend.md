---
branch: factory/FT412-coder-muse-acp-backend
round: 2
---
# Muse Code (`muse`): sixth coder backend over ACP stdio

## lyric · 2026-12-31 12:56

Add Muse Code (`muse`) as Morph's sixth coding CLI backend alongside `codex`, `claude`, `grok`, `copilot`, and `agy` (`internal/codersessions/`, where on `origin/master` `copilot.go` is 688 lines, `rpc.go` 414 lines, and `stream.go` 324 lines), using native `muse acp` over stdio JSON-RPC.

### Architecture invariants & protocol priority

- **Morph coder invariant**: one persistent resident process per session, newline-delimited JSON over `stdin`/`stdout`, never scrape terminal screens, never capture a PTY. CLIs that only offer a TUI are not adapted; `muse` speaks native ACP over stdio and qualifies cleanly.
- **Protocol priority (locked)**: `ACP > stream-json > private JSON-RPC`. `muse` uses its native `muse acp` transport.
- **Template & reuse**: model `internal/codersessions/muse.go` directly after `internal/codersessions/copilot.go` (ACP backend) and reuse `rpc.go` and `stream.go` (`startRPC`, `acpToolTracker`, `acpPlanSteps`, `textStream`, `acpAwaitCancelled`, permission forwarding, cancel keep-warm, and session reopen/sleep plumbing). Do not invent a parallel session or streaming framework.

### Verified `muse` facts (measured on local install)

All protocol and CLI facts below were verified live against `Muse Code 1.5.5 (1.5.5-R11585.1)` installed via the official `dev.meta.ai/install.sh` script at `~/.local/bin/muse` (launcher script/wrapper) backed by the native binary `muse-bin-1.5.5-R11585.1` (~537 MB):

1. **Native ACP v1 over stdio (`muse acp`)**:
   - Speaks ACP v1 JSON-RPC over stdio; when launched without a TTY, `stdout` emits pure JSON lines.
   - `initialize` advertises `loadSession` and `resume`, with `promptCapabilities` advertising `image: true`.
   - `muse exec --json` and `muse usage --json` also exist on the CLI as reference / usage inspection entry points.
2. **Remote / cross-device surfaces are off and out of bounds**:
   - Remote / cross-device features are disabled in the public build and are not mounted by `muse acp`: `muse service status` exits with `rc=5` (`"muse service is not available in this build"`), and `serve --enable-remote` is an unknown flag.
   - **Hard rule**: never invoke or expose `serve --listen`, `serve --join`, or `serve --enable-remote`.
3. **Mandatory process-level environment and `-c` config lock-down**:
   - Every `muse` subprocess launched by Morph must inject both the fixed environment overrides and the `-c` config overrides below (verified live: `initialize` succeeds cleanly and leaves no stray child processes):
   - **Required environment variables**:
     - `MUSE_NO_AUTO_UPDATE=1`
     - `TBH_DISABLE_FEATURE_CONFIG=1`
     - `TBH_DISABLE_TELEMETRY=1`
     - `MUSE_EXPERIMENTAL_REMOTE_MSP=0`
     - `MUSE_EXPERIMENTAL_EXTERNAL_DOOR=0`
     - `MUSE_EXPERIMENTAL_MUSE_SERVICE=0`
     - `MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=0`
     - `MUSE_EXPERIMENTAL_CUA=0`
   - **Required `-c` CLI flags** (strict schema validation—any unknown key immediately fails with `rc=2`):
     - `-c feature_config.enabled=false`
     - `-c local_session_messaging.enabled=false`
     - `-c tools.cua.enabled=false`
     - `-c telemetry.enabled=false`
     - `-c tui.feedback_enabled=false`
     - `-c tui.diagnostic_upload_enabled=false`
   - Verified effect: setting `MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=0` turns `muse session-message list` from `rc=0` into `rc=1` (`session_messaging_unavailable`).
   - Idle-sleep interaction: `MUSE_NO_AUTO_UPDATE=1` also prevents the launcher from spawning hourly background `curl` child processes that would otherwise trip active-descendant checks in `internal/codersessions/sleep.go`. Process scanning in `sleep.go` must match **both** `muse` and `muse-bin-*` (and skip `-c` key-value flags when recognizing the `acp` server subcommand).
4. **Approval bypass uses `session/set_mode`, not a CLI flag**:
   - `muse acp` has **no** `--allow-all` command-line flag.
   - When `req.BypassApprovals` is true, switch the ACP session mode in-band via `session/set_mode` to `allowAll` after opening/loading the session (and auto-approve if `session/request_permission` is still emitted), routing manual mode `session/request_permission` prompts through `req.Ask` as in `copilot.go`.

### Scope & expected module footprint

Estimated footprint: ~600–950 lines of new core implementation code, touching roughly ~23 existing runtime/config/UI files (comparable to `copilot` in FT358, which touched 54 files / `+2720` lines including tests and docs). Expected modules touched:

1. **`internal/codersessions` backend & idle-sleep process scanner**:
   - `internal/codersessions/muse.go` (new ACP session driver modeled on `copilot.go`, reusing `rpc.go` / `stream.go`) and `internal/codersessions/muse_test.go`.
   - `internal/codersessions/sessions.go`: register `"muse"` in backend validation and dispatch switches.
   - `internal/codersessions/sleep.go` (and `sleep_test.go`): enable ACP sleep when reopenable (`s.acpCanReopen`), recognize the `muse` launcher -> `muse-bin-*` native binary relationship in `isLaunchedNativeCoderServer`, and recognize `muse ... -c <k=v> acp` in `hasCoderServerModeArgs`.
   - `internal/codersessions/stream_parity_test.go`: streaming delta concatenation parity coverage for `muse`.
2. **Coder registry, provider/backend enums, passthrough, and binary lookup**:
   - `internal/coderusage/usage.go`: `BackendMuse = "muse"` and `Backends` slice.
   - `internal/taskdomain/topic_coder.go`: `TopicCoderMuse = "muse"` and `ValidTopicCoderBackend`.
   - `agent/coder_tool.go`, `agent/engine.go`, `agent/engine_tools.go`, `agent/worker_roles.go`: `coder=muse` tool enum/schema, `coder:muse` worker role profile, and optional post-run quota hook.
   - `integration/coder_passthrough.go`: allow `BackendMuse` in `RunCoderTurn`.
   - `cmd/mistermorph/consolecmd/coder_topic.go`, `cmd/mistermorph/consolecmd/runtime_support.go`, `cmd/mistermorph/pluginscmd/topic.go`, `cmd/mistermorph/tools.go`.
   - `internal/channelruntime/awareness/coder_job.go`, `internal/channelruntime/taskruntime/coder_progress_notification.go`.
   - `internal/ownertools/threads.go`, `tools/builtin/job_manage.go`, `internal/cron/schedule.go`.
   - `internal/shellenv/coder_env.go`: binary discovery (`~/.local/bin/muse`) and clear missing-binary diagnostic / installation guidance (`dev.meta.ai/install.sh`) in managed environments.
3. **Slash commands, topic/coder pickers, and Console / plugin UI surfaces**:
   - `web/console-nsh/components/observe/coder-quota.ts`, `web/console-nsh/lib/coderTopics.ts`, `web/console-nsh/pages/coders/CodersPage.tsx`, `web/console-nsh/lib/core/worker-identity.js`, `web/console-nsh/lib/core/config-field-groups.js`, and vendor mark under `web/console-nsh/assets/model-vendors/` (plus any slash-command / coder-selection / model-selection UI lists and built-in plugin schemas `assets/schema/morph-plugin-hook-input.schema.json`, `plugins/lead/`, `plugins/sprint/` that enumerate coder backends).
4. **Usage & quota recorder (`internal/coderusage`)**:
   - `internal/coderusage/recorder.go`: map `Host(BackendMuse)` to a dedicated host identifier (e.g. `"muse-code"`, never falling through to `hostCodex`).
   - Investigate whether `muse usage --json` (and any usage fields emitted on `muse acp` responses/notifications) can feed `internal/coderusage/recorder.go` and `/stats/coder/quota` (`internal/daemonruntime/server_routes_coder_quota.go`).
   - **No fabricated pricing**: if `muse usage --json` cannot produce usable token/quota records without an authenticated account or lacks structured fields required by `recorder.go`, record token-only usage when present, return a clean quota note (`IsQuotaNote`) where appropriate, and document the exact blocker rather than inventing prices or guessing undocumented schema fields.
5. **Configuration & English documentation**:
   - `internal/configdefaults/defaults.go` and `internal/configsettings/fields.go`: `tools.coder.bypass_approvals.muse` (`false` by default, `ApplyNextGeneration`).
   - `assets/config/config.example.yaml`: document `muse` ACP invocation, `tools.coder.bypass_approvals.muse`, and any relevant `injected_env_vars` notes.
   - English docs (`AGENTS.md`, `docs/tools.md`, `docs/configuration.md`, `web/vitepress/docs/guide/{built-in-tools,config-reference,subagents,integration-references}.md`).

### Unverified items & explicit follow-ups (do not claim as verified)

- **No local authenticated session yet**: this machine currently has no `~/.config/muse/auth.json`, so no live authenticated model request has been sent. Once signed in, a follow-up check must verify:
  1. Real authenticated model turns (end-to-end streaming notifications and live usage payloads).
  2. Session reopen and fallback (`session/load` / `resume` behaviour on real saved sessions and clean fallback on failure).
  3. In-session `session/set_mode` -> `allowAll` behaviour under real tool execution.
  4. Long-idle keep-warm / auto-sleep (`sleep.go`) and wake-on-next-turn reopen.
  5. Whether server-pushed `feature_config` after sign-in can dynamically re-enable any disabled surface (the dual `env` + `-c` lock-down above is specifically intended as a belt-and-suspenders guard against server push, to be confirmed under a signed-in run).
- **Managed-environment binary absence**: when `muse` is absent in a managed or headless environment, startup/lookup must fail fast with a clear actionable error message naming `muse` and pointing to its official installation path (`dev.meta.ai/install.sh`, typically `~/.local/bin/muse`).

### Acceptance

- **Hermetic fake-process unit tests (throwaway absolute `HOME`, runnable with zero live login state)**:
  - Verify exact process launch contract: mandatory 8 env vars, mandatory 6 `-c` flags, `acp` subcommand, and absence of `--allow-all` or any `serve` remote flags.
  - Cover ACP protocol boundaries: `initialize` (`loadSession` / `resume`, `image: true`), `session/new`, `session/load` replay suppression + fallback to `session/new` on load error, `session/set_mode` to `allowAll` when `BypassApprovals` is true, `session/request_permission` handling via `Ask`, mid-turn cancellation (`session/cancel` + `acpAwaitCancelled`), unauthenticated error reporting (`run.NotSignedIn`), and missing-binary error guidance.
  - Verify streaming parity: incremental `text_delta` / `agent_message_chunk` concatenation matches the final returned turn text byte-for-byte (`stream_parity_test.go` / `muse_test.go`).
  - Verify `sleep.go` recognizes `muse` + `muse-bin-*` server processes and `muse ... -c ... acp` arguments without false-positive active-child blocking.
- **No-login protocol probe**:
  - All automated tests pass without `~/.config/muse/auth.json`; if an opt-in local CLI probe against the installed `~/.local/bin/muse` binary is included, use `--provider echo` as the unauthenticated protocol probe and clearly report what was probed offline vs. left unverified without auth.
- **Repository gates**:
  - `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes cleanly.
  - If `web/console-nsh` sources change, `nsh check` and `web/console-nsh/scripts/test.sh` pass per `.factory/factory.toml`.

## factory · plan · 2026-12-31 13:32
**Behaviour**: coder=muse selectable everywhere copilot is. Launch exactly `muse acp -c feature_config.enabled=false -c local_session_messaging.enabled=false -c tools.cua.enabled=false -c telemetry.enabled=false -c tui.feedback_enabled=false -c tui.diagnostic_upload_enabled=false` (-c after acp; verified `muse -c ... acp` is rejected) with env MUSE_NO_AUTO_UPDATE=1, TBH_DISABLE_FEATURE_CONFIG=1, TBH_DISABLE_TELEMETRY=1, MUSE_EXPERIMENTAL_REMOTE_MSP=0, MUSE_EXPERIMENTAL_EXTERNAL_DOOR=0, MUSE_EXPERIMENTAL_MUSE_SERVICE=0, MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=0, MUSE_EXPERIMENTAL_CUA=0. Never --allow-all or serve remote flags. ACP initialize/session-new/session-load(resume)/cancel via rpc.go/stream.go reused from copilot.go; BypassApprovals uses session/set_mode allowAll + auto-approve, otherwise request_permission via Ask. Missing binary fails naming muse + dev.meta.ai/install.sh; unauthenticated -> NotSignedIn.
**Design**: muse.go modelled on copilot.go, reusing startRPC/acpToolTracker/acpPlanSteps/textStream/acpAwaitCancelled. Invariants: exact launch contract, streaming concat == final text byte-for-byte, load failure falls back to new session, no remote serve flags.
**Scope**: codersessions/sleep/stream parity, coderusage (host muse-code), taskdomain, agent/integration/consolecmd/channelruntime/ownertools/cron/shellenv enumerations, Console pickers/pages, config bypass_approvals.muse, example yaml, English docs. Out: live authenticated verification (no auth.json), fabricated pricing.
**Decisions**: -c after acp (verified); host muse-code; usage token-only/quota-note if muse usage --json has no usable unauthenticated schema.
**Checking**: hermetic fake-process tests (launch contract, initialize, load fallback, set_mode, permission, cancel, NotSignedIn, missing binary, parity, sleep muse-bin), gofmt/vet/go test, nsh check + console test.sh if console changes.

## factory · 2026-12-31 13:32
Built on `factory/FT412-coder-muse-acp-backend` (head 652624caa, 4 commits, 65 files, +2351/-85). muse.go modelled on copilot.go reusing rpc/stream; sessions dispatch, sleep.go acpCanReopen + muse/muse-bin-* recognition (acp with -c pairs either side); BackendMuse/host `muse-code`, MuseEnv (8 vars override injected), ReadMuseQuota notes-only; all Go/console/plugin/schema enumerations updated; tools.coder.bypass_approvals.muse=false next-generation; missing-binary guidance names https://dev.meta.ai/install.sh; console lists/pickers/settings updated; English docs + config.example.yaml updated.

Decisions: argv is `muse acp -c ...` (verified `muse -c ... acp` refused); modeId `allowAll` from real session/new availableModes + successful set_mode on Muse 1.5.5; CLI persists mode, so non-bypass runs restore onRequest and refuse if that fails, bypass set_mode refusal falls back to one-turn auto-approve with note; `muse usage --json` without sign-in prints only not-logged-in/exit 1, so ReadMuseQuota returns notes only, no fabricated pricing (blocker in code comment); no post-run quota read for muse (would only return a note); tokens recorded only from ACP prompt-result usage; reopen via session/resume when advertised else session/load with replay suppressed; reused existing meta.svg vendor mark. Opt-in TestMuseLiveEchoProbe gated by MM_MUSE_PROBE_COMMAND.

Tests: gofmt clean, go vet ./... pass (manager re-ran). Coder: go test ./... 176 packages ok except internal/plugins TestAchievementsHook failing on 31 Dec (Year's end badge) - manager re-ran it, same failure, branch does not touch that test/plugin; passes with date shimmed to yesterday per coder. Manager re-ran codersessions/coderusage/shellenv/taskdomain: ok. Console: nsh check no errors; web/console-nsh/scripts/test.sh 277 files 0 failed. One bisect caveat: first commit alone fails daemonruntime counts updated in second commit. Node config-field-groups.test.mjs failure is about console.away_recap.quiet_minutes, not touched here (test.sh does not run .mjs).

Probed against real CLI with echo provider/no sign-in: launch, initialize (loadSession/resume/image), session/new, set_mode, load replay, resume, missing-session error, cancel, unauthenticated -32000, launcher exec to muse-bin-*, Go backend end-to-end warm/sleep/wake/bypass-off restart. NOT checked: authenticated model turns, real tool approvals/elicitation, token usage in prompt results, signed-in muse usage --json, reopen/set_mode/sleep-wake after sign-in (no ~/.config/muse/auth.json); mid-turn cancel only via stand-in (echo answers instantly).

Installs: none beyond repo-pinned (Go trolley/modules into throwaway cache, nsh TypeScript). Written outside worktree/TMPDIR: /tmp/muse-probe-err.txt, /tmp/muse-probe-err2.txt (manager no-login initialize probes, listed in outside); coder scratch /tmp/ft412-GHDLkz removed.

## factory · review · 2026-12-31 13:43
head: 652624caa1077646ce976491662abc500677d4d8
verdict: fix
fix:
- [P1] internal/coderusage/muse_read.go:98: ReadMuseQuota (reached from POST /stats/coder/quota/refresh via readCoderQuota) starts `muse usage --json` with the 8 mandatory env vars but none of the 6 mandatory -c flags, violating the request's lock-down for every muse subprocess Morph launches (verified: the CLI refuses -c around `usage` with rc=2, so the flags cannot be added there). Invariant: no muse process is started without the full env + -c lock-down; since `usage` cannot carry -c, ReadMuseQuota must not start the process at all and return the quota note (ErrMuseNoQuota / sign-in note as applicable by its other callers' contract) instead, with tests and docs updated to match. Token recording from ACP prompt results is unaffected.
notes:
- [P2] internal/codersessions/sleep.go:519: any `muse-*` process started within 30s of the server is treated as a startup helper even when isLaunchedNativeCoderServer already failed for it (e.g. a muse command a task itself launched right after session start); this follows the pre-existing codex-/copilot- pattern on master. Invariant to keep in mind in the fix round: only the verified launcher->native-server child should be exempted, not arbitrary same-prefix processes.
- [P3] internal/plugins/plugins_test.go:1120: TestAchievementsHook fails on 2026-12-31 with extra Year's end/Hat trick badges (4 vs expected 2); reproduces on rerun and the branch touches neither that test nor the plugin. Pre-existing date-dependent failure, not a fix item.
- [P3] web/console-nsh/lib/core/config-field-groups.test.mjs:28: extra Node test fails on console.away_recap.quiet_minutes; reproduces on origin/master source. Pre-existing, not touched by this branch.

Tests run by reviewer (Codex, read-only): gofmt clean; go vet ./... pass; go test ./... 176 packages pass, 1 fail (the P3 achievements test above); muse-specific tests + real-CLI echo probe pass; nsh check 0 errors; web/console-nsh/scripts/test.sh 277 files 0 failed; extra Node suite 8 pass / 1 pre-existing fail; git diff --check pass. No never-path touched, worktree clean, no installs beyond repo-pinned. Not checked: authenticated turns, real tool approvals, signed-in usage/quota, server-pushed feature config, long idle sleep/wake, mid-generation cancel on a real model (no ~/.config/muse/auth.json).

Manager verified the P1 independently against the installed CLI: `muse usage --json` with the mandatory env prints the not-logged-in note (rc=1) and starts the process without any -c lock-down, while `-c telemetry.enabled=false usage --json` and `usage --json -c ...` both exit rc=2 — confirming the -c flags cannot be carried by this subcommand and the process must not be started.

## factory · 2026-12-31 13:57
Fix round 2 built on `factory/FT412-coder-muse-acp-backend` (head d7e1780c4, +2 commits over 652624caa). P1 fixed at the root: ReadMuseQuota starts no process at all and returns ErrMuseNoQuota for any installed muse (muse executable not found only for an empty command), because `muse usage` refuses the mandatory -c lock-down with rc=2 and cannot carry it; ErrMuseSignIn/MuseReadTimeout removed, IsQuotaNote updated. Tests now assert with an invocation-recording stand-in that no muse process is started, including via POST /stats/coder/quota/refresh. P2 note also fixed narrowly: removed "muse-" from the sleep.go startup-helper name prefixes (the verified launcher -> muse-bin-* acp child exemption already existed separately), with tests that fail if the prefix returns. Docs/comments updated in docs/tools.md, config.example.yaml (comment only) and caller comments; no Console source changed, so nsh check/test.sh not re-run this round.

Decisions: quota read always returns ErrMuseNoQuota, never a sign-in note (without running the CLI there is no way to tell sign-in on the quota route; a missing sign-in is still reported when an ACP session opens); note text unchanged; ReadMuseQuota signature kept so readCoderQuota is unchanged; token recording from ACP prompt results unaffected.

Tests: gofmt clean, go vet ./... pass; go test ./... 176 packages ok except internal/plugins TestAchievementsHook failing on 2026-12-31 (Year's end badge, 4 vs 2) — pre-existing date-dependent failure on master, untouched by this branch (coder verified it passes with date shimmed back a day; manager re-ran full suite, same single failure). Manager re-ran internal/coderusage, internal/codersessions, internal/daemonruntime: ok. Not checked: live signed-in Muse account (none on this machine), re-probing the -c rc=2 refusal (taken from review), Console suite (no Console source changed).

Installs: none beyond repo-pinned. Written outside worktree/TMPDIR: coder's claude memory note ~/.claude/projects/-home-morph--factory-quailyquaily-mistermorph-build-clone/memory/ft412-muse-coder-backend.md; no new /tmp paths this round (delta checked against before/after lists, appended to outside).

## factory · review · 2026-12-31 14:04
head: d7e1780c4cb1b0790051c5a2884bd2fca85bb196
verdict: pass
notes:
- [P3] docs/tools.md:856: the Muse launch-contract bullet still lists "the `/coders` check" among scenarios where every Muse process gets the mandatory env, contradicting line 902 and the current implementation (no quota process is started). Docs should state plainly that a quota refresh starts no Muse process. Not a behaviour defect.
- [P3] internal/plugins/plugins_test.go:1120: TestAchievementsHook fails on 2026-12-31 with extra Year's end/Hat trick badges (4 vs expected 2); reproduces on origin/master and the branch touches neither that test nor the plugin. Pre-existing date-dependent failure, not a fix item.

Tests run by reviewer (Codex, read-only): git diff --check pass; gofmt clean; go vet ./... pass; go test ./... 176 packages pass, 17 no-test, 1 fail (the pre-existing P3 above, also reproduced on origin/master); 20 Muse-specific tests pass; real-CLI offline echo probe pass (warm session, simulated sleep/wake, mode switch). Fix-round-2 verification: ReadMuseQuota (muse_read.go:85-90) starts no process on any path (empty command -> not-found, otherwise ErrMuseNoQuota), quota routes return it as a note without fabricated quota, ErrMuseSignIn/MuseReadTimeout have no remaining references, and overlaying the round-1 implementation makes the new zero-start tests fail as expected (TestReadMuseQuotaStartsNoProcess, TestCoderQuotaRoutesWithMuse, TestMuseServerProcessRecognition). sleep.go keeps the verified launcher -> muse-bin-* ACP child recognition without the broad muse- prefix. Console sources unchanged this round, so nsh check/test.sh were not re-run. No never-path touched, worktree clean, no installs beyond repo-pinned/standard caches. Not checked: authenticated model turns, real tool approvals/elicitation, signed-in usage/quota, server-pushed feature config, long idle sleep/wake, mid-generation cancel on a real model (no ~/.config/muse/auth.json); the -c refusal of `muse usage` was taken from the prior review's recorded probe, not re-probed. Written outside dir: /tmp/tmp.w3Wq9SpXWO (delta; ownership unconfirmed).

## factory · 2026-12-31 17:21
Merged into `master` at a570d6ad3 (merge commit, FT412 branch head d7e1780c4), tagged v0.3.229 and pushed atomically (`master` + `v0.3.229`). No linked issue or PR to close (no `source:` header and no owner Closes/Fixes/Resolves link). Ship actions in factory.toml are merge/tag/push (no clean), so the `factory/FT412-coder-muse-acp-backend` branch was not deleted by this run.

Tests on merged base: the changed Go packages (agent, cmd/mistermorph{,/consolecmd,/pluginscmd}, integration, awareness, taskruntime, codersessions, coderusage, configdefaults, configsettings, cron, daemonruntime, ownertools, shellenv, taskdomain, tools/builtin) pass. Full `test` (gofmt/vet/go test ./...) fails only in internal/plugins TestAchievementsHook on 2026-12-31 (Year's end/Hat trick badges, 4 vs 2) — verified identical on pre-merge origin/master 0a462e7cb; pre-existing date-dependent P3 from review, not caused by this merge. Console: `nsh check` clean; `web/console-nsh/scripts/test.sh tests/coder-worker-avatars.test.tsx tests/stats-coder-quota.test.tsx`: 2 files, 0 failed.
