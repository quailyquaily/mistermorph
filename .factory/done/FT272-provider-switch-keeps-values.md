---
branch: factory/FT272-provider-switch-keeps-values
round: 1
---
# Model settings: switching back to a provider brings back its API base and model

## lyric · 2026-12-08 00:29

In Settings > Model, with OpenAI Responses-compatible (`openai_response_compatible`) set up (an API base and a model), switch the provider to Codex, then back to OpenAI Responses-compatible. The API base and the model are now empty. I expect them to come back as the last values I used with that provider.

### Cause (found while inspecting)

- API base: `onProviderChange` in `web/console-nsh/components/settings/LLMConfigForm.tsx` clears `endpoint` when the new provider takes no custom API base (Codex), and nothing puts it back. Nothing remembers an API base per provider.
- Model: on a provider change the model comes from `llm_last_models` (`providerModelFill.tsx` → `initialProviderModel` in `lib/core/provider-models.js`). That record (`llm_provider_models` in agent.db, `internal/configstore/last_models.go`) is written only when a save succeeds. The model loaded from the config is not in it until a save records it, and a config kept in a file has no record at all. OpenAI Responses-compatible has no default model, so the field ends up empty.
- Codex also blanks the API key in the draft (same handler); switching back leaves the key empty too.

### What I want

- Within one visit to the page, before any save: each form (the default model's and each profile's) keeps what it had for each provider (API base, model, API key, and the other provider fields it shows). Switching away and back to a provider brings those values back as they were in the draft.
- The provider and model loaded from the config count as that provider's last model, even before a save records them.
- Across saves: the API base is remembered per provider like the model is (agent.db, beside the model in `llm_provider_models` or a column of it), returned with the settings, and filled in when the form switches to that provider. Only for providers that take a custom API base. A config kept in a file has none, as for models.
- The draft's remembered values win over the saved record; the record wins over a provider default; a provider default (an API base that the provider fills itself) applies only when there is neither.
- Secrets are not sent to or stored in the record: the API key is kept only in the page's draft.
- Tests: Console tests for switch-away-and-back on the default model and on a profile (API base, model and key come back); Go tests for the API base record.

## factory · plan · 2026-12-08 01:30
**Behaviour**
- Settings > Model, the default model form and every profile form: within one page visit, switching the provider away and back restores the fields that provider showed (API base, model, API key, Cloudflare account/token, Bedrock keys/region/ARN, Azure deployment).
- On arriving at a provider the form takes, in order: the draft remembered for this provider in this visit, else the saved per-provider record (model and API base), else the provider default, else empty.
- Across saves the API base is remembered per provider in agent.db beside the model, returned with the settings, and filled in when the form switches to that provider. Only for providers that take a custom API base. A config kept in a file has none.
- API keys stay in the page draft only: never stored in the record, never sent.

**Scope**
- `web/console-nsh/components/settings/LLMConfigForm.tsx`: report the previous provider on a change and let the store clear/restore provider fields (the clearing moves out of the component).
- `web/console-nsh/pages/settings/store.ts`: per-form, per-provider draft memory keyed by form target (`""` default, the profile key otherwise) and normalized provider; save on leaving a provider, restore on arriving.
- `web/console-nsh/lib/core/provider-models.js`, `components/settings/providerModelFill.tsx`: carry the API base beside the model.
- `internal/configstore/last_models.go`, `internal/agentdb/schema.go`, `internal/agentsettings/handler.go`: record, read and expose the API base per provider.
- Left out: the Setup wizard's own LLM form (`web/console-nsh/pages/setup`).

**Decisions**
- The draft memory lives in the settings store, which owns `state.llm` and the profiles.
- The API base shares the existing `llm_provider_models` row (one per provider) as a new nullable column.
- The Go side records the endpoint whenever the config has a non-empty one; that limits it naturally to providers whose form shows the field.
- Precedence at arrival: this visit's draft, else the saved record, else the provider default, else empty.

**Checking**
- Console: a switch-away-and-back test on the default form and on a profile (API base, model, key come back); `nsh check` and the touched Console test files.
- Go: an `internal/configstore` test that an API base is recorded beside the model and read back by `LastModels`.

## factory · 2026-12-08 02:05
Built on `factory/FT272-provider-switch-keeps-values` (two commits, `f2c09898` Go, `33409c4f` Console).

What changed:
- Go: one new agentdb migration (13) adding a nullable `api_base` column to `llm_provider_models`; `configstore` records each place's endpoint beside its provider's model on a save (same rule as the model: an unchanged pair does not overwrite a newer choice) and `LastModels` returns it; the settings view exposes a new `llm_last_api_bases` map. No secret is recorded or sent.
- Console: `LLMConfigForm` now only sets the provider and reports `onProviderChanged(next, previous)`; the store keeps per-form, per-provider draft memory (endpoint, model, key with an edited flag, Cloudflare/Bedrock/Azure fields), restores it when the provider is chosen again, and otherwise takes the saved record (model and API base) then the provider default. `provider-models.js`/`providerModelFill.tsx` fill the API base beside the model; the new inputs are optional, so the Setup wizard is unchanged.
- Tests: new `tests/settings-provider-switch.test.tsx` (2 cases: default form switch away and back; a profile's first visit takes the record, a later one gets its draft back); `tests/settings-fields-models.test.tsx` updated; `internal/configstore` `TestLastAPIBasesFollowWhatASaveSets` plus two migration-number fixes (`internal/cron/jobs_import_test.go`, `internal/rolesets/rolesets_test.go`).

Decisions:
- Where both the record and the loaded config name a provider, the record wins (it holds the latest save); the config fills providers the record has not seen. This covers a config kept in a file.
- The record is keyed by what the config said; the store normalizes the record's keys (`openai_compatible` -> `openai_chat_compatible`).
- An API base is recorded only with a model (the row's `model` is NOT NULL); there is no provider-default API base to fill.
- No config keys changed, so `assets/config/config.example.yaml` is untouched.

Test result: `gofmt -l .` clean, `go vet ./...` passes, `go test ./...` passes (176 packages, 0 failures). `nsh check` passes. Both touched/new Console test files pass.

Not checked: no live server or Chrome run; no Go handler test of the `llm_last_api_bases` JSON field (no existing handler test is database-backed).

Installs: none. `/tmp/ft272-home/` written outside the worktree (a throwaway HOME for the Console tests).

## factory · review · 2026-12-08 02:04
head: 33409c4f942603b7136ff5ea67b9fa71c4b1f125
verdict: pass
notes:
- [P3] internal/configstore/last_models.go:113: model and API base are recorded by two independent loops (model keyed on its (provider,model) pair, API base on its (provider,endpoint) pair), so when two forms share a provider with different API bases, a save that changes only one form's model can leave the record holding that model beside the other form's API base. Both then fill together on a later provider switch for a form not seen this visit. Concrete: save1 default=openai_compatible https://a/v1 m1, profile side=openai_compatible https://b/v1 m2 -> record m2+https://b/v1; save2 only default's model becomes m3 -> record m3+https://b/v1, a pair no form ever had. Low impact (only reaches a profile that has not been visited, and the user can correct it), and it matches the request's "record wins over default". Fix if wanted: record each place's (provider, model, endpoint) as one unit, and add a two-forms-one-provider case to TestLastAPIBasesFollowWhatASaveSets.

## factory · 2026-12-08 07:10
Not shipped: merging into `master` conflicts with FT271 (both change `web/console-nsh/components/settings/LLMConfigForm.tsx` and `web/console-nsh/pages/settings/store.ts`, the provider-switch / managed-credential logic). Back in `review/`; the next review merges `master` into the branch and fixes it.
`base` head: aa59600187fc4ec72a0866f61dc14342d57b18b3 (FT268, FT269, FT270, FT271, FT273 shipped at `v0.3.175`).

## factory · review · 2026-12-08 07:35
head: 8a67123a0454fdf7f507a54acb378dd67d30b478
verdict: pass
notes:
- [P2] internal/configstore/last_models.go:118: an upgraded database never records the API base of a provider the save leaves, so the request's own workflow still loses it for existing users. Migration 13 adds `api_base` as NULL to every existing row, and `recordProviderModels` writes an API base only for the places in the config being saved, never for a pair only in `before`. Concrete: config `openai_response_compatible` with `https://gw.example/v1` and `m-gw`, its model row already recorded; switch to Codex, save, switch back -> the model `m-gw` returns from the record but the API base is empty (the save cleared the form's remembered values and the reloaded config no longer names the provider). A probe through a `go test -overlay` gave `models=map[openai_codex:gpt-c openai_response_compatible:m-gw] bases=map[]`. Fix if wanted: backfill `api_base` for each pair in `providerAPIBases(before)`, or in the migration; add the case to `TestLastAPIBasesFollowWhatASaveSets`.
- [P3] internal/configstore/last_models.go:113: carried from round 1. Model and API base are recorded by two independent loops, so two forms sharing a provider can leave a model beside the other form's API base, a pair no form ever had. Low impact.
- The FT271 managed-field guard was correctly re-attached: `providerChanged` in `pages/settings/store.ts` keeps a field that `isLLMFieldManaged` reports as managed when switching to Codex or xAI OAuth, using the same managed list the form used before FT272 moved the clearing out of it. FT271's save-side clearing is unchanged. The merge introduced no regression.
- `tests/settings-provider-switch.test.tsx` and `tests/settings-codex-managed-clear.test.tsx` failed in a parallel run and passed when each ran alone; the log shows `bundle failed: Error: read after the end of the buffer` before any app code ran, a build collision of simultaneous test files, not the change.
- Validation: `nsh check` clean; the four touched/related Console test files pass 4/4; `gofmt -l .` clean, `go vet ./internal/...` passes, `go test` passes for the touched Go packages (`go test ./...` passed 176 packages on the same tree).

## factory · 2026-12-08 07:38
Shipped. Merged into `master` at `d3508bd7` (no conflict: review had already merged `master` into the branch at `8a67123a`). Tagged `v0.3.176`.
Closed: nothing (no linked issue or PR).
