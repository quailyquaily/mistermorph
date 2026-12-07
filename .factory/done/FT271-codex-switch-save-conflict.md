---
branch: factory/FT271-codex-switch-save-conflict
round: 2
---
# Model settings: switching to Codex cannot be saved ("llm.cloudflare_api_token is managed by environment")

## lyric · 2026-12-08 00:29

In Settings > Model, change the provider from OpenAI Responses-compatible (`openai_response_compatible`) to Codex (`openai_codex`) and save. The save fails with "llm.cloudflare_api_token is managed by environment". I never use Cloudflare, and Codex should save.

### Cause (found while inspecting)

- The config still has the template's line under `llm` (`assets/config/config.example.yaml`):
  `cloudflare: { api_token: "${CLOUDFLARE_API_TOKEN}" }`. The server counts a `${ENV}` placeholder as a field managed by the environment, even though the variable is not set.
- The Console's save, for Codex and xAI OAuth, sends every other credential field as `""` to clear it, `cloudflare_api_token` included, without checking whether the field is managed. The other providers' branches skip managed fields. See `buildLLMSettingsPayload` (`web/console-nsh/pages/settings/store.ts`, the `SETUP_PROVIDER_OPENAI_CODEX` / `SETUP_PROVIDER_XAI_OAUTH` branches), `buildProfilePayload` (same branches, for profiles) and `buildDefaultLLMTestPayload`.
- The server, `protectManagedLLMConfigUpdate` (`internal/agentsettings/file_owner.go`), sees `""` against the raw `${CLOUDFLARE_API_TOKEN}` and answers 409. It also takes the managed fields from the provider saved before (`protectManagedFields` → `CurrentEnvManaged(current.LLM.Provider)`), not the provider the save switches to.
- The same bug hits `llm.api_key` when it is the template's `${OPENAI_API_KEY}`: switching to Codex then fails on `api_key` first. It also hits profiles.

### What I want

- Switching the default model, or a profile, to Codex or xAI OAuth saves, whatever `${...}` placeholders the config holds for the credentials those providers do not use (`api_key`, `cloudflare.*`, `bedrock.*`).
- Fix both sides:
  - Console: Codex / xAI OAuth branches do not send a clear for a field that is managed (environment or placeholder), as the other branches already do. The same goes for `onProviderChange` in `LLMConfigForm.tsx`, which blanks those fields in the draft.
  - Server: a `""` for a credential field that the provider being saved does not use is not a conflict, even when the field is managed. Leave the placeholder in the config as it is: an unset `${CLOUDFLARE_API_TOKEN}` does no harm under Codex. A real change to a field that is truly set by the environment (the variable exists), for the provider in use, is still refused as today.
- Check the managed fields against the provider the save switches to, not only the one saved before.
- Tests: Go tests in `internal/agentsettings` (switch to Codex with `cloudflare.api_token: ${CLOUDFLARE_API_TOKEN}` and with `api_key: ${OPENAI_API_KEY}` in the config; the same for a profile), and a Console test for the payload.

## factory · plan · 2026-12-08 00:35

### Behaviour
Saving the default model (or a profile) after switching the provider to `openai_codex` or `xai_oauth` succeeds, whatever `${...}` placeholder the config holds for credentials those providers do not use (`api_key`, `cloudflare.*`, `bedrock.*`). A real change to a field the environment truly sets, for the provider in use, is still refused.

### Scope
- `web/console-nsh/pages/settings/store.ts` — `buildLLMSettingsPayload`, `buildProfilePayload`, `buildDefaultLLMTestPayload` Codex / xAI OAuth branches.
- `web/console-nsh/components/settings/LLMConfigForm.tsx` — `onProviderChange`.
- `internal/agentsettings/file_owner.go` — `protectManagedFields`, `protectManagedLLMConfigUpdate`.
- Tests: Go tests in `internal/agentsettings`; a Console test for the payload.

Out of scope on purpose: the model / API-base restore work (FT272).

### Decisions
- "Provider does not use a field": for `openai_codex` / `xai_oauth` the unused credential fields are `api_key`, `cloudflare_api_token`, `cloudflare_account_id`, `bedrock_*`.
- Server: a `""` for a field the target provider does not use is dropped (set to nil) rather than a conflict; the config keeps the placeholder. Managed fields for the provider in use keep today's 409. Managed fields are computed for the provider the save switches to as well as the one saved before.
- Console: a clear does not emit a field the env-managed map marks managed; the three builders share one guarded clear helper.

### Checking
- Go tests: switch provider to `openai_codex` / `xai_oauth` with `cloudflare.api_token: ${CLOUDFLARE_API_TOKEN}` and `api_key: ${OPENAI_API_KEY}` (vars unset) — the default model and a profile — Update succeeds and the placeholder stays. A literal clear of a field the environment sets, for the provider in use, still 409.
- Console test: build the save payload with a managed `cloudflare_api_token` — it is left out.
- `test` (gofmt, go vet, go test ./...), `nsh check`, and the Console suite.

## factory · 2026-12-08 01:02

Built `factory/FT271-codex-switch-save-conflict` and pushed it.

What was built:
- **Server** (`internal/agentsettings/file_owner.go`): `protectManagedFields` now computes the managed fields for the target provider (the one the save switches to) as well as the one saved before, merged; when the environment sets `provider`, the save cannot switch it. `protectManagedLLMConfigUpdate` takes the target provider and drops a `""` for a credential field the target provider does not use (`llmProviderUsesCredentialField`: Codex / xAI OAuth use none; unknown providers use all). A profile saved whole (`protectManagedLLMProfileUpdate`) writes the raw reference back for a dropped clear, so the field stays as config.yaml has it. `applyLLMConfigFieldsUpdate` under Codex / xAI OAuth keeps `${ENV}` and AWS references in the `cloudflare` / `bedrock` blocks (and xAI's `api_key`) instead of deleting them; literals and keyring references still go. A managed field the environment truly sets for the provider in use is still refused (409).
- **Console**: a shared `clearUnmanagedLLMFields` (`lib/core/llm-env-managed.js`) backs the `clear` of `buildLLMSettingsPayload`, `buildProfilePayload` and `buildDefaultLLMTestPayload`, leaving a managed field out; `isLLMFieldManaged` backs `onProviderChange` in `LLMConfigForm.tsx`, which no longer blanks a managed credential in the draft.
- **Tests**: `internal/agentsettings/file_owner_provider_switch_test.go` (default model and profile, single and bulk, Codex and xAI OAuth, `cloudflare` token and `api_key` placeholders kept; target-provider managed fields; the environment-set field still refused) and `web/console-nsh/tests/settings-codex-managed-clear.test.tsx` (default model and profile payloads leave managed placeholders out).

Decisions:
- For a field the target provider does not use, a `""` is dropped server-side (the config keeps the placeholder) rather than accepted as a change; for the provider in use, the environment's field keeps today's 409.
- "Provider does not use a field" is decided by the provider the save switches to, falling back to the current one.

Test result: `test` (`gofmt` clean, `go vet ./...`, `go test ./...`) passes. `nsh check` passes. `web/console-nsh/tests/settings-codex-managed-clear.test.tsx` and the other settings tests pass; the full Console suite (234 files) is 0 failed.

What was not checked: the Console UI by hand (no browser run); the change is exercised by the automated tests above.

Installs: none (module downloads only, into the shared caches).

Written outside the worktree and `$TMPDIR`: `/tmp/ft271-serverdiff.txt` (the manager's own review scratch file); the Console suite's own throwaway dirs.

## factory · review · 2026-12-08 01:19
head: 0b8cfdf9dbac31fdc7213825178c8e28e4f6fee3
verdict: fix
fix:
- [P1] internal/agentsettings/file_owner.go:770 (also :1970-1976 the openai_codex case of applyLLMConfigFieldsUpdate, and :803 for profiles): Codex does use api_key. CurrentLLMEnvManagedFields("openai_codex") lists it; EndpointForProviderWithValues always returns the Codex default base, so codexauth.UsesAPIKey is true whenever the key is non-empty and providers/codex/client.go:91 skips the OAuth token. Keeping a set ${OPENAI_API_KEY} turns the switch into a Codex setup sending the platform key to the ChatGPT endpoint. Test with OPENAI_API_KEY set: head saves and resolves UsesAPIKey=true; base returned 409. Treat api_key as used by Codex: when switching to Codex with no custom base, apply the "" clear of an unset ${ENV} placeholder and keep refusing only when MISTER_MORPH_LLM_API_KEY sets it; let the Console's Codex branch send api_key: "" for a placeholder. Add a Go test with OPENAI_API_KEY set that checks the resolved Codex route carries no API key. (xai_oauth: keeping the key is harmless, APIKeyForProviderWithValues returns "".)
- [P2] internal/agentsettings/file_owner.go:656-663 (same pattern for profiles at :687): managed fields computed for the target provider make a Bedrock→OpenAI switch impossible from the Console. env_managed and secret_fields in the view are for the current provider, so the Console shows an ordinary key field and, with the template's api_key: ${OPENAI_API_KEY} (variable unset), a typed key is refused before it becomes a keyring reference. Test: config provider: bedrock, api_key: ${OPENAI_API_KEY} unset, bedrock.region: us-east-1; PUT {"inference_provider":"openai","endpoint":"","api_key":"sk-typed"}. Head 409 "llm.api_key is managed by environment"; base saved. Count a target-provider YAML placeholder as a conflict only when its variable exists, keep the environment-set fields, or return the target provider's managed fields to the Console. Add a test for the switch with an unset placeholder.
notes:
- [P3] The new tests unset every variable involved; none covers a placeholder whose variable is set, which is how the P1 got through.

## factory · 2026-12-08 03:25

Fix round 2 built `factory/FT271-codex-switch-save-conflict` and pushed it.

What was built (fixing the review's `fix:` list):
- **P1 (Codex uses `api_key`)**: `llmCredentialClearApplies` (`internal/agentsettings/file_owner.go`) writes a `""` clear for `api_key` when the save leaves Codex on its own API base (empty or `codexauth.DefaultAPIBase`) and `MISTER_MORPH_LLM_API_KEY` does not set it; `llmProviderUsesCredentialField` no longer counts Codex as a provider that does not use `api_key`. A key the environment sets, and a Codex on an API base of its own, are still refused (409). xAI OAuth keeps its `api_key` placeholder (it never sends the key).
- **P2 (Bedrock → OpenAI)**: a field only the *target* provider takes from a placeholder now counts as managed only when its variable is set (`managedFieldsInEffect`); the fields of the provider saved before are kept as before. The template's unset `${OPENAI_API_KEY}` no longer blocks a typed key on a Bedrock → OpenAI switch. `${AWS_SECRET...}` references the check cannot look up are left out (as before).
- **Console**: `clearCodexLLMFields` (`web/console-nsh/lib/core/llm-env-managed.js`) clears the `api_key` placeholder in the Codex branches of `buildLLMSettingsPayload`, `buildProfilePayload` and `buildDefaultLLMTestPayload`, while leaving a key the environment sets, and still leaving the other managed fields out. `onProviderChange` in `LLMConfigForm.tsx` was left as it was: the field it would blank is already empty when managed.
- **API**: `EnvManagedField` gains `from_environment` (`internal/agentsettings/runtime.go`), documented in `docs/runtime-api.full.openapi.yaml`, so the Console can tell a field the process environment sets apart from a `${ENV}` placeholder.

Decisions:
- A clear of the key applies only when Codex's API base is empty or the default one; any other base is a deliberate key setup and stays managed.
- A `${AWS_SECRET...}` reference only the target provider reads does not count as managed, since it cannot be resolved.

Test result: `test` (`gofmt` clean, `go vet ./...`, `go test ./...`, 176 packages) passes. `nsh check` passes. `web/console-nsh/tests/settings-codex-managed-clear.test.tsx` passes (4 tests); the codex/xai switch, environment-key and Bedrock→OpenAI cases are covered. New Go tests (`file_owner_provider_switch_test.go`) fail when each new server rule and the Console helper is turned off.

Installs: none (module downloads only, into the shared caches; first `go test` under a throwaway HOME refilled the module cache).

Written outside the worktree and `$TMPDIR`: `/tmp/ft271-wkqe0f` (the coder's throwaway HOME); two `mktemp` dirs (`/tmp/tmp.29RUDAGVHn`, `/tmp/tmp.Tr1J0D87jO`).

What was not checked: the Console UI by hand (no browser run); the change is exercised by the automated tests above.

## factory · review · 2026-12-08 04:26
head: 2b37ffda8862c44a9a5ac60f7be48f30d086e83a
verdict: pass
notes:
- [P2] internal/agentsettings/file_owner.go:670 (profiles :702): the fix for the prior P2 opens a new dead end — once a switch keeps a placeholder whose variable is set, you cannot switch back from the Console. Template config with `OPENAI_API_KEY` exported: switch to xAI OAuth (now saves, keeps `api_key: ${OPENAI_API_KEY}`), then switch back to OpenAI — the xAI view lists neither `api_key` in `env_managed` nor in `secret_fields`, so the Console shows an empty required key field; left blank it says "Not saved: Models", with a key typed the server answers 409 "llm.api_key is managed by environment". Codex/xAI → Cloudflare with `CLOUDFLARE_API_TOKEN` set behaves the same. Workarounds: pick a stored key, type the placeholder literally, or edit config.yaml. Fix: count only `FromEnvironment` fields for the target provider, or return the target provider's managed fields to the Console. New: on master this state is unreachable (the xAI switch 409'd, the Codex switch deleted the `cloudflare` block).
- [P3] web/console-nsh/lib/core/llm-env-managed.js:66: `clearCodexLLMFields` ignores the API base, so a Codex setup on its own API base with `api_key: ${KEY}` has every Console save send `api_key: ""` and get a 409; `defaultCodexUsesAPIKey` is available to guard it.
- [P3] With `MISTER_MORPH_LLM_ENDPOINT` set to a non-Codex base, the compatible→Codex switch still fails 409 on `llm.api_key`.
- Not checked: no real Codex/xAI request, no browser/desktop/Android hand run, no AWS Secrets Manager references; the profile version of the P2 dead end read from code.

## factory · 2026-12-08 07:10
Merged into `master` at `0efa26a1`. Tag `v0.3.175`.
Closed: none (no linked issue or PR)
Branch `factory/FT271-codex-switch-save-conflict` not deleted (ship has no `clean` action).
