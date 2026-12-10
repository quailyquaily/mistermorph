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
