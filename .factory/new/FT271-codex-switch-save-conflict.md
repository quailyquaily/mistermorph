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
