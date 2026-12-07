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
