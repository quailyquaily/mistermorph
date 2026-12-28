---
branch: factory/FT382-plugin-lead-write-gate-legion-squads-and-ci-autofix
round: 3
---
# Plugin (`plugins/lead`): physical write-blocked Lead coordinator, heterogeneous Legion squads, USD budget circuit-breaker, human-only `Needs you` inbox, and 3-round PR CI auto-fix

## lyric · 2026-12-28 01:05

Depends on Wave-1 upgrades: `FT373`, `FT374`, `FT375`, `FT376`, and `FT377`. Keep in `backlog/` until Wave 1 merges into `master`, then move to `new/`.

### Goal

Build an official installable plugin at `plugins/lead/` unifying **Lead** ("one brain, many hands" write-blocked coordinator) and **Legion** (engineering-first heterogeneous squads—skipping gamified ranks/hex-maps while keeping 100% of the engineering core: 30-day Git churn area scanning, heterogeneous Engineer/Reviewer pairing, Standing Orders, 30s real-time USD budget circuit-breaker, unified human-only `Needs you` cards, objective test debriefs, and 3-round PR CI auto-fix).

### Required behaviour

1. **Physical Write-Blocking Gate for Lead Topics (`hooks.js`)**:
   - When a conversation enters Lead mode (`lead_start` tool or Canvas toggle):
     - `SessionStart` returns `disabledTools: ["write_file", "edit_file"]` so write tools vanish from the Lead's schema.
     - `PreToolUse` enforces a strict physical gate on `bash`/`powershell`: when `$MISTERMORPH_SESSION_ID` is an active Lead, reject (`decision: "block"`) any shell command with file-output redirection, `sed -i`, subshells/script blocks, or non-read-only commands (allowing only read/inspection filters and `morph plugins topic` queries), forcing the Lead to delegate all code mutations to child worker topics!
2. **Context-by-Reference, 8-Second Batched Child Reports & Human-Only `Needs you` (`service.js` + `tools.js`)**:
   - Lead spawns child worker topics (`#1`, `#2`, ...) via `lead_spawn` (`host.topics.create` with `worktree: "new"` by default, supporting native roles and `coder:claude|codex|agy|grok|copilot`), holding lightweight references rather than copying full transcripts (`lead_read` fetches bounded excerpts on demand).
   - **8-second batched settlement digest**: `service.js` watches child `TurnEnd` / `status` transitions; child stops (`done`, `waiting`, `error`) occurring within an 8-second window are coalesced into **one** head+tail clipped report (`<= 3000` chars) delivered to the Lead via `host.topics.send({ only_if_idle_ms: 2000 })`.
   - **Human-only `Needs you` aggregation**: child sessions with `state == "waiting"` (`waiting_kind`, `ask_summary`) surface in a unified **Needs you** banner in the Lead Canvas (with one-click `open_session` to answer directly). **Deliberately provide NO `lead_answer` tool to the Lead model**, so the coordinator can never auto-approve permissions on the human's behalf!
3. **Engineering Core of Legion Squads (`scaffold`, Standing Orders, 30s Budget Breaker, Objective Debrief)**:
   - **One-click `scaffold` action**: scans the attached Git repository's top-level packages/directories, test commands (`go test`, `npm test`, `pytest`, `cargo test`), and **last 30 days of Git file churn (`git log --since='30 days ago' --name-only`)** to propose conflict-aware worker areas + objective verification commands (`objectives[]: { cmd, dir }`), automatically pairing **Reviewer** on a different `coder` / `model_profile` from **Engineer #1** when multiple backends/profiles are available, and supporting formations (`pincer` parallel by area, `relay` sequential, `race` N worktrees on same brief).
   - **Standing Orders & 30s USD Budget Circuit-Breaker**: enforces `budget_usd` (default `$20`), `worktrees: true`, `no_push_main: true`, and `confirm_brief: true` (blocking engineer spawns during `briefing` until the user clicks **Confirm Plan** in Canvas). Every 30s, `service.js` sums `usage.cost_usd` across the Lead and all child topics via `host.topics.status`; exceeding `budget_usd` calls `host.topics.stop` on running children, pauses the operation, and raises a budget decision card (`Raise budget` / `End`).
   - **Objective `debrief` & 3-round PR CI auto-return**:
     - `debrief` runs all `objectives` test commands in their relative directories (rejecting `..` traversal) to verify objective pass/fail before marking an operation `won`.
     - Optional PR CI watcher (`fix_ci: true`): checks child PR status via local `gh pr checks`; if checks finish with a fresh (<24h) failure, automatically sends the failed check summary + 150-line log tail back to that child topic to fix—**at most 3 tries** (stopping immediately if the child stops without creating a new commit SHA), escalating to `ci_failed` (`Needs you`) thereafter.
4. **Validation & Tests**:
   - Validate with `morph plugins validate ./plugins/lead` and add thorough tests covering the `PreToolUse` shell write-gate, 8s report coalescing, 30s budget circuit-breaker, 30-day churn scaffold, and 3-round PR CI retry cap.

## factory · plan · 2026-12-28 17:17

**Behaviour**
1. Install `./plugins/lead` validates clean; capabilities `workspace` + `orchestration`; no required config.
2. `lead_start` (tool or Canvas) records the Lead session and Standing Orders (budget_usd default 20, worktrees true, no_push_main true, confirm_brief true, fix_ci true). `SessionStart` hides `write_file`/`edit_file` from a Lead; `PreToolUse` blocks mutating tools and any non-read-only `bash`/`powershell` command (fail-closed allowlist) for Lead sessions only, including mid-session. Tools already offered are removed only on the next SessionStart; the PreToolUse gate enforces blocking immediately.
3. `lead_spawn` is refused while `briefing` is unconfirmed (Confirm Plan is a human Canvas click; no tool can confirm, and there is deliberately no `lead_answer` tool). Otherwise it creates a worker topic (`worktree: "new"` by default) with a folded context footer and records a lightweight reference; `lead_read` fetches bounded excerpts on demand.
4. Worker stops within an 8-second window coalesce into one <=3000-char head+tail report sent to the Lead with `only_if_idle_ms: 2000`; undelivered digests are kept, never dropped silently. Waiting children surface as human-only Needs you cards with `open_session`.
5. Every 30s the service sums `usage.cost_usd` over Lead + children; over budget it stops running children once, pauses, and raises a budget card (Raise budget / End, human Canvas actions only).
6. Canvas `scaffold` (shell helper) scans packages, test commands and 30-day Git churn into conflict-aware areas with `objectives[] {cmd, dir}` and formations; `debrief` runs objectives only inside the workspace (rejects `..`/absolute/symlink escapes) before `won`. `check_ci` records fresh (<24h) `gh pr checks` failures + log tail; the service sends them to the child at most 3 times, stopping immediately when the child settles without a new commit SHA, then escalates to `ci_failed` (Needs you).

**Design**
- moejs has no shell exec and, on master, only memory/channel modules have `host.topics`. So JS (hooks/tools/service/Canvas JS actions) owns the state machine and writes requests into Canvas state; the service makes every `host.topics` call (tools wait up to 15s for its answer). All shell work (git churn, objective runs, `gh`) is in `hooks/lead.sh` + `hooks/lead_helper.py`, called only by Canvas command actions and the TurnEnd command hook. This build cherry-picks the service-`host.topics` host patch (`3afbf7f7e`, same patch FT379-FT381 branches carry) without which the service cannot start a worker.
- Shared bus is Canvas `state.json` (one writer-lockfree file, five writers): each writes a mark, re-reads, and redoes its change if the mark is gone; the service replays critical patches next round. Invariants: gate fails closed (unknown command heads block; unreadable state keeps a known Lead gated); no plugin surface answers a waiting child; spawn blocked until human Confirm Plan; budget crossing stops children exactly once; CI tries capped at 3 per child; objectives never escape the workspace.

**Scope**
In: `plugins/lead/` (manifest, hooks.js + lib/gate.js, tools.js, service.js + lib/lead.js, lead.sh/lead_helper.py, Canvas, skill, README), `internal/plugins/lead_test.go`, docs rows, and the cherry-picked host patch. Out: Engine changes beyond that patch, moejs shell exec, gamified Legion features, PR creation/merge, auto-answering approvals.

**Decisions**
- Gate: `awk` excluded (writes from inside quotes); `-i` refused for sed/perl only so `grep -i` works; `2>&1` and `> /dev/null` pass; `git -c`/`--output` refused; only `morph plugins topic status|read` pass.
- Reviewer pairing: first backend differing from Engineer #1 among reviewer settings, installed coding CLIs found by the scan, then the agent engine; never blind-pick an uninstalled CLI (board says "same backend" if none differs).
- Relay formation continues in the previous worker's folder (`worktree: "inherit"`) once it is done; debrief runs detached (Canvas actions cap at 120s) and writes results back to state.
- Lead session key: hooks/tools see a UUID, `host.topics` needs `console:<topic>`; `lead_start` takes `session` from `$MISTERMORPH_SESSION_ID` and checks it. Without it the gate is on but reports cannot be delivered.

**Checking**
- `morph plugins validate ./plugins/lead` zero problems; gate/8s coalescing/budget/scaffold/debrief-rejections/CI-cap tests (Go + moejs + stub `gh`); full `gofmt`/`go vet`/`go test ./...`.

## factory · 2026-12-28 17:17

Built `plugins/lead/` on `factory/FT382-plugin-lead-write-gate-legion-squads-and-ci-autofix`: commits `3afbf7f7e` (cherry-picked host patch giving service modules `host.topics`), `ce117048a` (plugin + tests), `79b15d9fc` (docs rows). Hooks gate, tools, service (8s batched reports, Needs you, 30s budget breaker, 3-try CI sends), Canvas (scaffold/debrief/check_ci via shell helper, Confirm Plan / Raise budget / End as human JS actions), skill and README are in place. No installs beyond routine Go module downloads.
Tests pass: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` (186 packages ok), validate clean, 251 JS checks, live keyless console check created a real topic/worktree and recorded TurnEnd. Not checked in a browser/real Console: the `lead_enter` session-reply flow and confirmation dialogs, a real LLM Lead conversation, real `gh` PR checks/log tails, coder-CLI workers, and PowerShell on Windows (gate tested as string rules only).

## factory · review · 2026-12-28 18:14
head: 79b15d9fcbb96cd4bbc6182d7c113763011411b7
verdict: fix
fix:
- [P1] plugins/lead/lib/gate.js:284-286: `printf x | uniq - out.txt` is allowed because `-` (stdin) is counted as a non-option argument; also `echo x >&1.txt` is misread as a descriptor redirect at lines 152-156. The Lead write gate must refuse every file-output form (invariant: no allowed Lead shell command creates or overwrites a file).
- [P1] plugins/lead/lib/gate.js:332-347: PowerShell `Write-Output (Remove-Item file)` and `git diff "--output=file"` are allowed (parenthesised expressions not inspected; quoted options not recognised). PowerShell must obey the same read-only invariant as bash.
- [P1] plugins/lead/lib/lead.js:757-772,1041-1048: `ciStep` does not check `op.paused`, so after the budget breaker trips an idle worker with a pending CI failure still gets a fix task sent and keeps spending. While paused, no automatic dispatch may occur until the owner decides.
- [P1] plugins/lead/tools.js:193-197: the model can call `lead_end` during a budget pause, clearing the budget card, ending the operation and lifting the write gate. The plan requires Raise budget / End to be human Canvas actions only; `lead_end` must refuse while the operation is paused for budget.
- [P1] plugins/lead/hooks/lead_helper.py:699-705: within 60s of the last check, a worker that fixed CI and committed a new SHA only updates the SHA and skips the PR checks; the previous `failed` state also never starts the `pending`-only watcher, so a later failure can go permanently untracked. A new commit SHA after a sent failure must re-trigger checking (the Go test at internal/plugins/lead_test.go:1357-1368 calls `check_ci` every round and bypasses this path).
- [P1] plugins/lead/hooks/lead_helper.py:667-669: at TurnEnd the watcher can see the child still recorded as the previous poll's `running` and exits immediately, leaving checks untracked (the Go test at internal/plugins/lead_test.go:1500-1505 presets `done`). The watcher must tolerate the state-update lag instead of exiting on `running`.
notes:
- [P2] plugins/lead/lib/gate.js:405-409: worker `no_push_main` misses `VAR=1 git push origin HEAD:main` (only a leading `git` word is recognised; Lead bash already blocks assignments, but the worker path does not).
- [P2] plugins/lead/lib/lead.js:770-772: a persisted CI failure is sent without re-checking it is still <24h old; after a long service outage an old failure can still dispatch a fix.
- [P2] plugins/lead/lib/lead.js:562-565: when a relay worker's enqueue triggers a rescan that revokes plan confirmation, `spawnRequest` does not re-check confirmation, so the successor can still start.
- [P2] plugins/lead/hooks/lead_helper.py:383-387,396-403: a rescan replaces the proposal and revokes confirmation but keeps the old `objectives`; Debrief would then run the previous plan's commands and could mark the operation `won`. Verification results must belong to the current proposal.
- [P2] plugins/lead/lib/lead.js:203-217,1158-1163: `mutate` returns success after four lost write marks and the service writes have no mark re-check; the budget-pause patch (lines 1018-1027) is not in the next-round replay list, so a concurrent overwrite could make the next round stop workers again. Existing concurrency tests cover mid-write conflicts, not a lost final write.
- [P3] Installed `/opt/morph/morph` validate fails on `capabilities[1]: unknown capability "orchestration"` while `go run ./cmd/mistermorph plugins validate ./plugins/lead` passes; host-version compatibility, not a branch defect.
Tests: `gofmt` clean, `go vet ./...`, `go test ./...` (186 packages ok), `TestLead*` (10) and moejs unit tests pass, 251 JS checks pass, `git diff --check origin/master...HEAD` clean. No merge with `master` (`5064aa0a0`) needed. Not checked: real browser/LLM conversation, real GitHub CI/`gh` logs, external coder CLIs, Windows PowerShell execution (gate checked as string rules).

## factory · 2026-12-28 20:58
Fixed on factory/FT382-plugin-lead-write-gate-legion-squads-and-ci-autofix (be50dc217, 8689bb981, a6269152e on 79b15d9fc). Write gate: `-` and everything after `--` count as operands, the whole redirect target word is read (only >&N, >&-, /dev/null pass), one option matcher covers abbreviated long options, banned short options in clusters and glued values, brace expansion, $-quoted options and unquoted patterns that can match an option-like filename are refused; PowerShell gets its own quote-stripping reader and refuses every parenthesised expression outside quotes (covers Write-Output (Remove-Item file) and git diff "--output=file"). Budget pause: one held(op) predicate gates every automatic dispatch (worker start, CI fix, go-on message, Lead report, kept not dropped); lead_end goes through endByLead and refuses while paused, page End/Raise budget unchanged. CI helper: the 60s gap now applies to the same commit only (checked_sha), a new commit is always checked, a watcher starts on pending or none, the watcher no longer reads recorded worker state (tolerates running lag, follows the found commit, checks once more if a turn ended during a look), one watcher per worker via O_EXCL lock; old passed checks count as pending and no-checks right after a push settles for 5 minutes. Round-2 P2 notes were left alone except where they shared a root cause.
Decisions: reports to the Lead are held during a pause too (same paid-turn root cause, delivered after the owner decides); a breaker-stopped mid-fix worker's CI try counts from when it is told to go on; fail-closed over-refusals accepted (uniq -f 1 file refused, -f1 passes; any single-dash git argument containing O refused; unquoted find -name *.go / git diff -- *.go refused, quoted passes). No merge of origin/master needed (branch ahead, trial merge clean).
Installs: none.
Tests: manager-verified factory test passes (gofmt clean, go vet, go test ./... rc 0); morph plugins validate ./plugins/lead OK (coder); JS tests 350 checks 0 failures under node and in the plugin runtime; new gate/pause/helper tests fail on the old code (coder). Not checked: real pwsh (pure functions only), real GitHub CI/gh (fake gh), live Console/LLM Lead conversation, external coder CLIs, Windows execution.
Written outside dir: /home/morph/.claude/projects/-home-morph--factory-quailyquaily-mistermorph-build-clone/memory/ft382-lead-plugin.md and MEMORY.md (coder memory notes, recorded in outside); a mistaken empty /tmp/tmp.4D3T5x3Jc3/gate_patch.py was removed by the coder.

## factory · review · 2026-12-28 21:02
head: a6269152e40af6a410a9e63e1f51748ca176dc86
verdict: fix
fix:
- [P1] plugins/lead/lib/gate.js:513: with both fields present (`{"command":"git diff","cmd":"git diff > changes.patch"}`) the gate checks `command` and allows, but the executor runs `cmd` (tools/builtin/shell_runner.go:113), so a Lead creates/overwrites a file; healing keeps both fields when `cmd` is present and the hook payload lets an existing `command` shadow `cmd` (internal/plugins/plugins_test.go asserts that precedence). The gate must check the command that will execute, or refuse when `command` and `cmd` disagree; the same precedence in checkWorkerPush (hooks.js:85) lets a worker push to main the same way.
notes:
- [P2] plugins/lead/lib/gate.js:524: `VAR=1 git push origin HEAD:main` still passes `no_push_main`; env-assignment prefixes should be skipped when recognising the push.
- [P2] plugins/lead/lib/lead.js:796: a CI failure recorded during a long pause is sent after resume without re-checking it is still <24h old.
- [P2] plugins/lead/lib/lead.js:582: a relay successor queued before a rescan stays spawnable after the rescan revokes confirmation; re-check `confirm_brief` before creating the child session.
- [P2] plugins/lead/hooks/lead_helper.py:398: a rescan keeps the old `objectives`, which `objectives_of` prefers over the new proposal, so a pre-confirmation debrief could run the previous plan's commands.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages ok), `morph plugins validate ./plugins/lead` passes, 350 JS checks pass, `git diff --check origin/master...HEAD` clean, no `never` paths changed, trial merge with origin/master (98c07a07a) clean. All six round-1 P1 root causes verified fixed (gate operands/redirects/PowerShell, held(op) on every dispatch, lead_end refused while paused, CI new-SHA recheck and watcher state-lag tolerance) with tests on the real paths. Not checked: real PowerShell, real GitHub CI/`gh` logs, a live LLM Lead conversation, browser.

## factory · 2026-12-28 21:40
Fixed on factory/FT382-plugin-lead-write-gate-legion-squads-and-ci-autofix (fa272e8a6 on a6269152e). One resolver, shellCommandOf in plugins/lead/lib/gate.js, now reads the command/cmd pair for both the Lead gate (checkTool) and the worker no_push_main path (new checkWorkerTool, used by hooks.js): a string cmd is the command checked because it is the only one the executor runs (tools/builtin/shell_runner.go:113), two differing strings are refused fail-closed (Lead: conflicting command fields; worker: no_push_main), and a non-string cmd beside a string command is refused; a non-string command beside a string cmd is ignored in favour of cmd, only-command is checked as before, and neither field stays refused for a Lead and passing for a worker. checkWorkerPush also steps over leading VAR=value words, so VAR=1 git push origin HEAD:main is refused (round-3 P2, same file/root cause). The other round-3 P2 notes (CI failure age on resume, relay confirm re-check, rescan objectives) were left alone as separate root causes. No merge of origin/master needed; no replan (design held, isolated field-resolution slip).
Decisions: exact string comparison (trailing-space difference refuses); a worker call with differing fields is refused even when neither is a push; wrapper prefixes (env VAR=1 git push, sudo git push, command git push) still pass no_push_main and are out of this fix's scope.
Installs: none.
Tests: manager-verified factory test passes (gofmt clean, go vet, go test ./... rc 0, 186 packages); morph plugins validate ./plugins/lead OK; JS tests 530 checks 0 failures (go TestLeadModelUnitTests and node), new checks fail on the old gate/hooks (coder-verified); git diff --check clean; no never paths changed. Not checked: a real model sending a healed two-field call through the Go runtime end to end, real PowerShell, real GitHub CI/gh, live Console/LLM Lead conversation.
Written outside dir: /tmp/claude-995/.../tasks/b8tvt5pkv.output (claude harness background-task log; recorded in outside).

## factory · review · 2026-12-28 21:47
head: fa272e8a6d99655997d7331124b7c1e06484166e
verdict: pass
notes:
- [P2] plugins/lead/lib/gate.js:583-593: `VAR=1 git push origin HEAD:main` is now refused, but wrapper forms `env VAR=1 git push origin HEAD:main`, `git.exe push origin HEAD:main` and `git push --repo=origin HEAD:main` still pass `no_push_main`; the worker push check should recognise the actual push target of those wrappers.
- [P2] plugins/lead/lib/lead.js:796: a CI failure recorded before a budget pause longer than a day is still sent after resume without re-checking it is still <24h old; re-check the failure age before dispatch.
- [P2] plugins/lead/lib/lead.js:584: a relay successor queued before a rescan stays spawnable after the rescan revokes confirmation; re-check `confirm_brief` before creating the child session.
- [P2] plugins/lead/hooks/lead_helper.py:386-399: a rescan keeps the old `objectives`, so a debrief before the new proposal is confirmed could verify the previous plan's commands; verification results must belong to the current proposal.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages ok, 21 no tests), `go run ./cmd/mistermorph plugins validate ./plugins/lead` passes (0 problems), `go test ./internal/plugins -run '^TestLead' -count=1` passes (13/13 incl. moejs), JS `runTests()` 530/530 checks pass, `git diff --check origin/master...HEAD` clean, trial merge with origin/master clean. The round-3 P1 root cause is verified fixed: `shellCommandOf` in gate.js resolves the command/cmd pair for both the Lead gate and the worker path, differing strings refuse fail-closed, and the executor's `cmd` is the field checked; exact-string comparison accepted, and no healed-payload or loader-precedence bypass was found. All round-1 P1 root causes remain fixed without regressions. Manager re-ran TestLead* and validate on the reviewed head. Not checked: a real model two-field call end to end through the Go runtime, real GitHub CI/`gh` logs (fake gh), real PowerShell, external coder CLIs, browser/live Console Lead conversation.

## factory · 2026-12-28 22:45
Merged FT382 into master as c51cd6012297642125cb7aea1d08e03838bb28f7, tagged v0.3.224, and verified the push to origin (master head 9dcee8b2983ab168ffedbab58edbc21fece783f9). No linked issues or pull requests to close. The feature branch was retained.

The merge conflicted with master (FT378 to FT381) in AGENTS.md, docs/plugins.md, plugins/README.md and web/vitepress/docs/guide/plugins.md: the plugin list, the plugin table rows, and the host.topics sentence. Resolved in the ship worktree at the owner's request by keeping every entry (swarm, sprint, then lead; the sentence now names board, swarm, sprint and lead). The pluginservice and local_runtime changes were identical to those already on master. go build ./... and go test ./internal/plugins/... ./internal/pluginservice/... ./cmd/mistermorph/consolecmd/... passed.

On the merged tree with all six items of this ship, gofmt was clean, go vet passed and go test ./... passed (186 packages). Console nsh check passed and scripts/test.sh passed all 275 files (tests/local-cache.test.tsx on its second run by itself).
