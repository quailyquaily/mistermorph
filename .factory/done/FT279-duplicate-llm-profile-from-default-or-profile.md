---
branch: factory/FT279-duplicate-llm-profile-from-default-or-profile
round: 1
---
# Settings > Models: duplicate the default model or a profile into a new profile

## lyric · 2026-12-10 19:55

In the Morph console UI, Settings > Models, both the default profile and the saved profiles should offer a **Duplicate** action, so a new profile can be created quickly from an existing configuration instead of filling the Add Profile form in from scratch.

### Where it sits today (master, checked 2026-12-10)

- The default model is the top-level `llm` form (`state.llm` in `web/console-nsh/pages/settings/store.ts`); its "···" menu (`llmActionMenuItems`, `web/console-nsh/pages/settings/sections/AgentSection.tsx`) has only Advanced settings, Context compaction and Test connection.
- Each saved profile is a row (`ProfileRow`) opening a side pane (`ProfilePane`) whose actions are Test connection and Delete. There is no duplicate/copy action anywhere.
- "Add Profile" (`openAddProfileDialog`) starts from `buildLLMProfileState()` — an empty form — inside a draft (`_draft: true`) that stays out of the list, the save bar and route choices until Create saves it through `saveLLMProfile`. Cancel removes the draft. This draft machinery is shared by the Models page and the Model Routes panel's "Add profile" button.

### What I want

1. **Duplicate on the default model.** Add "Duplicate" to the default model's "···" menu. It opens the Add Profile dialog pre-filled from the default model's current form values (provider, endpoint, model, abilities, description and the other fields the form shows), so the user only has to name the new profile, tweak what differs, and Create.
2. **Duplicate on each saved profile.** Add "Duplicate" next to Test connection / Delete in the profile pane. It opens the same Add Profile dialog pre-filled from that profile, including edits typed in the pane but not yet saved — what the user sees is what gets copied.
3. The new profile is an ordinary new profile from there: it goes through the existing name validation (required, not "default", not a case-insensitive duplicate of an existing name), the existing Create/save path, and lands in the list unsaved-changes-free like any created profile. Nothing about routes, `current_profile` or the fallback list changes: a duplicate is not added to any route or fallback list, and the source profile (or the default model) is not modified, renamed or switched to.
4. Respect the existing locks: no Duplicate entry (or a disabled one) while the settings are loading/saving, read-only, or an Add Profile dialog is already open, matching how the other actions on those surfaces behave.
5. New user-visible text goes through i18n like the neighboring labels ("Add Profile", "Delete", …) in every shipped language.

### Secrets: copy the reference, never invent a reveal

Secret values (API key, Bedrock keys, Cloudflare token) are never sent to the browser: the settings payload carries only `secret_fields` status (`configured`, source) and env-managed placeholders, and the form fields are empty strings. Duplication therefore cannot and must not copy a secret value out of the page.

- A secret that is configured on the source stays configured on the copy the same way it does anywhere a value is left untouched: seeded from the source's `secret_fields` status and env-managed raw values, so saving the copy without retyping keeps the reference (see how `buildProfilePayload` treats untouched/`_secretDirty` fields and `${...}` placeholders, and how the backend applies a profile payload whose secret field is absent vs. empty).
- The copy must not silently drop a configured secret, and must not hold the plaintext secret in the draft beyond what the source form itself holds. If the copy's source secret cannot be carried over as a reference, the field must show as not configured (empty, with its normal placeholder), so the user re-enters it and the existing validation/test-connection behaviour applies. Which of these two the payload rules give for free is for the build to settle against the backend; the user-visible rule is: **never lose a credential silently, never display or log one**.

### Out of scope

- No backend/API change is expected: profile creation already exists (`PUT /settings/agent` with `llm.profile`). If a backend change turns out to be needed for the secret-reference carry-over, keep it minimal and say so in the plan.
- No duplicate for the Setup wizard's own LLM form (it has no profiles).
- No "copy to clipboard" / export of a profile, and no batch duplication.

### Checking

- Console tests: Duplicate from the default model opens the dialog seeded with its values and Create saves a new profile with them; Duplicate from a profile pane (including unsaved pane edits) does the same; the source is unchanged after Create and after Cancel; an invalid/duplicate name still blocks Create; a source with a configured secret saves the copy without losing or exposing it.
- `nsh check` in `web/console-nsh`, and the Console test run per factory.toml (`web/console-nsh/scripts/test.sh`).
- Go gate from factory.toml if any Go changes: `gofmt`/`go vet`/`go test ./...`.

## factory · plan · 2026-12-10 20:04
Behaviour: Duplicate in the default model's "···" menu and in a profile pane's foot opens the existing Add Profile dialog on a draft pre-filled from the source's current form values (a profile source includes unsaved pane edits), name empty. Create/Cancel are the existing draft paths; the source is never written and the copy enters no route, fallback list, or current_profile. Both entries are disabled while loading/saving, read-only, or a dialog is already open.
Scope: `store.ts`, `AgentSection.tsx`, i18n (all seven tables), one backend field, tests. Out: Model Routes' Add Profile (unchanged), Setup wizard, clipboard/export.
Decisions: the draft copies `_envManaged`/`_secretFields`/`_secretDirty`, so `${ENV}` placeholders and the configured state carry into the dialog. A stored (OS/file) secret the page never holds cannot carry that way — the payload would omit the field and the backend's preserve would find nothing on the new profile, silently dropping it — so the draft names its source (`copy_secret_from`: "default" or the source's saved name) and the backend fills each unprovided secret field from the source's raw stored value before the existing secret handling. Typed or explicitly cleared fields are provided, so they win and are never filled. The marker is sent only until the first save, and the backend applies it to a new profile only.
Checking: new `tests/settings-profile-duplicate.test.tsx` (seeded save from both sources, unsaved pane edits, Cancel, name validation, stored secret never sent in plaintext, typed secret carried, `${ENV}` placeholder, disabled states, all seven languages); `nsh check`; Console suite `scripts/test.sh`; Go tests for the copy fill (default/profile sources, typed wins, provided-empty stays cleared, missing source, no secret store).

## factory · 2026-12-10 20:45
Built on `factory/FT279-duplicate-llm-profile-from-default-or-profile` (2f58b5c2, 5ce2dd4d), plus a fix found while verifying (3f1ce22d): inside a duplicated draft, the model picker sent the draft's unsaved name as `target_profile`, so listing models with a stored key failed ("api key is required"). It now names the source (`_copySecretFrom`), and the server reuses the source's stored key only while provider and API base still match it — the guard it already had for saved profiles.

Built: Duplicate menu item and pane button, seeded drafts, `copy_secret_from` on the profile payload until first save, backend fill in `prepareLLMSecretUpdates`, the picker fix. One quirk kept as typed: invalid JSON in a source's headers stays invalid in the draft, so the dialog refuses it instead of silently resetting.
Tests: `nsh check` clean; `settings-profile-duplicate.test.tsx` 14/14 and `settings-menus.test.tsx` 5/5 (rerun by the manager); full Console suite 247 files, 0 failed after the script's own solo reruns; `gofmt` clean, `go vet ./...` and `go test ./...` pass (rerun by the manager). No installs.
Not checked: the UI was looked at by the coder in headless Chrome against a real server (both dialog sizes, stored key shown as configured, saved file carrying the references, no secret in the log) but not by the manager; a real OS keyring end to end (covered by Go tests with a fake store), desktop/Android apps, and non-English rendering on screen are unchecked. The full Console suite was run against the pre-fix-picker code; the picker fix was covered by `nsh check` and the targeted tests.
Known limits, unchanged by this build: a legacy profile stored as `provider` + `endpoint` with no `inference_provider` duplicates without its endpoint (its pane already shows it that way).

## factory · review · 2026-12-10 20:59
head: 3f1ce22d23f2aee33adebd8f46868260ebe1ac05
verdict: pass
notes:
- [P3] docs/runtime-api.full.openapi.yaml:7204: the AgentsettingsLLMProfileUpdate schema lists original_name but not the new copy_secret_from field (internal/agentsettings/handler.go:55); add copy_secret_from (string: "default" or a saved profile name; new profile only).
Reviewer (Claude Code) ran: gofmt -l empty, go vet ./... pass, go test ./... 176 packages ok with one environmental failure (cmd/mistermorph/skillscmd mode check under umask 0077; passes with -count=1 under umask 022, package untouched by this diff; manager re-ran internal/agentsettings -count=1 pass), nsh check pass, settings-profile-duplicate 14/14, full Console suite scripts/test.sh 247 files 0 failed after solo reruns. No installs. Checked: no plaintext secret in payload/draft, typed wins / empty stays cleared / only omitted filled from source, copy_secret_from ignored with original_name and cannot overwrite existing name, shared-reference lifecycle leaves source intact, picker guard (provider+base match), unsaved rename copies saved name, env-managed references carry, i18n all seven languages. Not checked: provider switch inside dialog (same behaviour as editing a saved profile today), older remote agent ignoring copy_secret_from, loading/saving disabled state by UI test (read code only), legacy provider+endpoint known limit, Android JVM/desktop builds. No P0 or P1 findings.

## factory · 2026-12-10 22:04
Shipped on the owner's word ("ship ready items, but do not add new tag"). Merged into master as abaabb5c; master pushed at abaabb5c. No tag, as asked. No linked issue or PR to close. The branch is kept.
