---
branch: factory/FT333-persona-role-profile-picker
round: 2
---
# Reuse the Jobs profile picker for Persona roles

## lyric · 2026-12-22 08:29

In Console Settings → Persona → Roles, replace the separate model-profile dropdown with the existing Jobs profile picker experience. The selection logic should match Jobs, including coding agent choices as well as model profiles. Reuse the existing picker and shared selection logic where practical rather than implementing another picker; extract shared code if needed without coupling Persona to Jobs page state.

### Expected behavior
- Match the Jobs picker’s available choices, grouping, labels, icons, interaction, accessibility and responsive behavior, including coding agents. Keep Jobs and other existing picker consumers working as before.
- Preserve the role's existing default/inherit behavior when no explicit choice is selected. Ensure an explicit model profile or coding agent choice can be saved, reloaded, edited and cleared, and is honored for the relevant role-driven execution paths. Investigate and update storage, validation and runtime behavior where needed; don't silently discard coding agent selections. Respect explicit per-invocation overrides and existing behavior for roles without a choice.
- Follow existing localization and settings draft/save behavior. Handle unavailable or removed selections consistently with Jobs and without losing unrelated role settings.
- Add focused tests for picker parity, model and coding-agent selection, persistence/reload/clear, inheritance and runtime application/overrides, plus regression tests for Jobs. Run the applicable Console and backend checks.

## factory · plan · 2026-12-22 10:21
**Behaviour:** Persona → Roles uses the Jobs TodoSelect picker (Models/Coding agents tabs, icons/subtitles, search, phone sheet). Empty = Default/inherit. Profile name stores a model profile; `coder:<backend>` stores a coding agent. Choice saves/reloads/edits/clears through the existing Settings draft/save; a removed profile or unavailable coding agent is shown as the current value and preserved, not dropped. Locked/plugin role sets stay disabled.
**Design:** Reuse Jobs shared logic (`llmProfileMenuItems`/`llmProfileItem`/`updateTaskModelOrCoder`, TodoSelect) via a thin role adapter; keep the single `model_profile` field and the existing `coder:<backend>` picker-value encoding — no new storage column, no coupling to Jobs page state. Runtime: per-invocation explicit values win; a plain profile name behaves as before on spawn/work_thread; a `coder:<backend>` role defaults the coder tool's backend, is refused clearly on spawn (never resolved as an LLM profile), and starts a direct coder thread from work_thread; an unresolvable plain role profile keeps the existing warn + parent-model fallback.
**Scope:** Console Settings frontend, shared todo-model picker logic, agent role/coder/spawn runners, work_thread, rolesets/agentsettings persistence checks, docs + tests. Out: Jobs behaviour changes, a second picker, new config keys/DB columns.
**Decisions:** Unknown `coder:<unknown>` is never an LLM profile: spawn/work_thread refuse it unless overridden, coder tool still requires an explicit backend. Available coders come from the existing coder-quota source the chat composer uses.
**Checking:** Picker parity, model/coder selection, persistence/reload/clear, inheritance, runtime application/overrides, Jobs regression; `nsh check`, Console test script, Go vet/test.

## factory · 2026-12-22 10:21
Built on `factory/FT333-persona-role-profile-picker` (cb51dd102 runtime, c64e635f8 Console).

What was built: Persona Roles now uses the Jobs TodoSelect picker (Models/Coding agents tabs, marks, filter, phone sheet) through a thin adapter (`pages/settings/roleProfile.ts`); a role keeps its single `model_profile` — empty for Default, a profile name, or `coder:<backend>`. Available coding agents come from `GET /stats/coder/quota`, the source the chat composer already uses. A gone profile shows "(Unavailable)" and a missing coding agent shows by name; both stay stored until another choice is made. Runtime: `agent.RoleProfileCoder` reads `coder:<backend>`; the coder tool defaults to the role's backend (explicit `coder` wins); spawn refuses a coding-agent role with an error pointing at the coder tool unless the call gives its own `model_profile` (both runners enforce it); work_thread starts a direct coder thread on such a role unless overridden. Storage needed no change (free-form field). Docs updated (agents/tools/plugins/console). No config keys, no new i18n keys.

Decisions: work_thread honours the role's coding agent by starting a coder thread rather than erroring, because it already has a coder path that takes a role. `coder:<unknown>` is refused on spawn/new work_thread unless overridden; the coder tool still requires `coder`; the picker shows it as unavailable. Role list hints `[runs on the coding agent <backend>]`. The Default row subtitle is the default model, mirroring Jobs (approximate when a caller runs on another profile). Field label stays "Model profile" with the in-trigger label hidden. One shared change also reaches Jobs: the tabbed TodoSelect trigger now reports `disabled` in its accessibility state (it was already inert).

Installs: none.

Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages; re-verified on touched packages). `nsh check` clean. `web/console-nsh/scripts/test.sh`: 256 files, 1 failed — `tests/chat-solo-mode.test.tsx` (2 tests), which fails the same way on an export of the base commit, so it is not from this branch. New `settings-role-profile.test.tsx`: 7 passed.

Not checked: no visual screenshot of the picker in the role pane (headless desktop + 390×844 phone tests only); no end-to-end run with a real coding CLI (work_thread→coder path tested at tool level). UI changed and was not looked at in a browser.

## factory · review · 2026-12-22 10:34
head: c64e635f8ded6ecae728f1ef3284c1ae143d34ea
verdict: fix
fix:
- [P1] internal/ownertools/threads.go:172: a role set to `coder:claude` with a non-empty prompt, started via `work_thread` with only that role, loses the role prompt: the direct-coder path (`solo.go:170` creates the coder topic, `local_runtime.go:2849` runs `runDirectCoderTask` skipping the role-prompt injection at `local_runtime.go:3252`, `coder_topic.go:313` builds the CLI prompt from task text only) never delivers it, breaking the work-thread contract in `docs/agents.md:183` that the role prompt is the thread topic's instructions for every task. A coding-agent role started this way must carry its role prompt into the direct coder prompt for every task (as the `coder` tool does via `roleTaskText`), with a test asserting the prompt the CLI receives, not only the start request.
notes:
- [P2] web/console-nsh/pages/settings/store.ts:1493: a model profile named `coder:codex` is listed by the role picker, but saving it is read by `agent/worker_roles.go:46` as a coding-agent choice, so the offered model choice cannot run as that model. Model choice and execution target must stay consistent; handle the reserved `coder:` prefix explicitly (e.g. do not offer such a profile as a model choice for a role).
- [P3] docs/agents.md:148: still says "A role carries no choice of coder", contradicting the coding-agent role choice documented at `docs/agents.md:193`.
- Codex reviewed `origin/master...HEAD` (2 commits, 25 files; branch merges cleanly with `origin/master`, no `never` paths changed). Picker parity with Jobs (grouping/labels/icons/search/phone sheet, disabled and plugin roles), default/inherit, model and coding-agent save/reload/edit/clear, removed-profile/unavailable-coder preservation, coder-tool default and explicit override, spawn refusal on both runners, unknown-backend handling, and Jobs regression all checked out; the P1 above is the one gap in the work_thread path.
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages, 21 no tests). `nsh check` passes. `web/console-nsh/scripts/test.sh`: 256 files, 1 failed — `tests/chat-solo-mode.test.tsx` (`expected [] to equal ["false"]` at line 196), reproduced twice on an `origin/master` export, so a base failure in `notes:`, not a branch regression. New `settings-role-profile.test.tsx`: 7 passed. Nine files failed on first parallel run and passed on script rerun (flake).
- Installs: none (nsh-extra v0.10.1 is pinned). Review made no commits; worktree clean at the reviewed head. Not checked: no real coding-CLI end-to-end run, no browser visual or screen-reader check of the picker; the P1 is from the full static call chain. The coder's test script left three `/tmp/nsh.*` symlinks during the run, cleaned up by the script.
- Round 1 of 3: moved review/ → new/ for a fix round. No linked GitHub issue or PR in the item.

## factory · 2026-12-22 11:04
Fix round 2 built on `factory/FT333-persona-role-profile-picker` (6abe9aaab).

What was built: the P1 from the round-1 review. A direct coder thread started by `work_thread` with a coding-agent role now hands the CLI that role's name and prompt ahead of every task, through the same `agent.RoleTaskText` the `coder` tool uses (the old unexported `roleTaskText` is now that one exported helper, still the only definition). Placement is after `/clear` and `/think` handling and before attached files, so those still work in a role's thread. `TopicCoder.RoleGiven` (`role_given`, omitted when false) records that a role was chosen for the topic: `CreateCoderTopic` sets it from its role id, ignoring the caller's field. Only a chosen role's prompt is delivered — a person-opened coder topic, or `work_thread` with `coder` and no `role`, keeps sending tasks exactly as before, so existing direct coder topics do not change. A task starting with `/` is sent unwrapped, on the reasoning that a CLI only reads a command at the start; not confirmed against any real backend. The P3 docs contradiction ("A role carries no choice of coder") is removed and `docs/agents.md` describes the rule. The P2 picker filtering was left alone (notes only in this round). Round-1 coder threads carry no marker and will not get the prompt; that commit is unreleased.

Decisions: a new persisted field rather than injecting the set's first role's prompt into every coder topic, which would have changed all existing ones. The task kept in history stays the person's own text.

Installs: none.

Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages; re-verified here on the touched packages). New `TestDirectCoderThreadReadsItsRolePromptInEveryTask` drives the real `work_thread` tool with only a role and asserts the exact prompt the fake codex CLI received across the first task, a follow-up, `/think`, a file attachment, `/compact`, `/clear` and the task after it; `TestDirectCoderTopicWithoutAChosenRolePromptIsUnchanged` covers person-opened, coder-without-role and prompt-less role; `TestConsoleFileStoreCoderTopicKeepsRoleGiven` covers the marker across a session update and journal reload. Removing the delivery fails the first, dropping the chosen-role condition fails the second. Console sources unchanged, so `nsh check` and the Console test script were not run.

Not checked: no real coding CLI end-to-end (fake codex only); no browser check (UI unchanged this round).

## factory · review · 2026-12-22 11:11
head: 6abe9aaab7543e5dd4c6d5d98abd6f0ebdf233ec
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/roles.go:81: `strings.HasPrefix(taskText, "/")` decides a task is a CLI command and sends it without the role prompt, so an ordinary task starting with an absolute path (e.g. `/path/to/file`) also skips the role prompt. The role prompt must reach ordinary tasks; only actual CLI commands need to go through unwrapped (round-2 decision, not confirmed against a real backend).
- [P2] web/console-nsh/pages/settings/store.ts:1493: carried from round 1, still present — a model profile named `coder:codex` is offered by the role picker, but saving it is read as a coding-agent choice at runtime, so the model choice offered cannot run as that model. Model choice and execution target must stay consistent; handle the reserved `coder:` prefix explicitly.
- Codex reviewed `origin/master...HEAD` (3 commits, 30 files; branch merges cleanly with `origin/master`, no `never` paths changed). Round-1 P1 verified fixed: first and follow-up tasks, `/think`, file attachments, `/compact`, `/clear` then next task all deliver the role prompt via the single `agent.RoleTaskText`; `TopicCoder.RoleGiven` is set by `CreateCoderTopic` from its role id (caller field ignored) and survives session update and journal reload; person-opened and coder-without-role topics are unchanged; `TestDirectCoderThreadReadsItsRolePromptInEveryTask` asserts the exact prompt text the fake CLI receives. Picker parity, default/inherit, save/reload/edit/clear, unavailable preservation, coder-tool default/override, spawn refusal on both runners, and Jobs regression checked out as in round 1.
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (186 packages, 21 no tests; first check failed on a full temporary filesystem, rerun passed). New round-2 tests pass individually. Console sources unchanged in round 2, so `nsh check` and the Console test script were not rerun; the round-1 `tests/chat-solo-mode.test.tsx` base failure stands as recorded there.
- Installs: none. Review made no commits; worktree clean at the reviewed head. Not checked: no real coding-CLI end-to-end run (fake codex only), no browser visual or screen-reader check.
- Round 2 of 3: moved review/ → ready/. No linked GitHub issue or PR in the item.

## factory · 2026-12-22 20:54
Shipped: merge 0995e9c2d; tag v0.3.209. No linked issue or PR. Branch retained (ship clean not configured). Go factory test and Console nsh check/full suite passed on merged base; desktop cargo test passed for FT332. The pre-existing Console solo test failures were fixed in commit 67f3d4e33 before shipping; no tests bypassed.
