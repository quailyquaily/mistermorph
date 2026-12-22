---
branch: factory/FT333-persona-role-profile-picker
round: 1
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
