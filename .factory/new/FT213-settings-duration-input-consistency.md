# Use the shared duration input consistently across Settings

## factory · 2026-11-30 00:42
Owner requests requirement intake only: no implementation, merge, or shipping in this task.

### Goal
Every editable elapsed-time/duration setting still rendered as an ordinary text/number input must use the existing amount-and-unit duration input used by default LLM request timeout. Reuse `SettingDuration` / `SettingQuantity` and existing duration helpers, not a second duration widget or parser.

### Inspected scope and inventory
Inspected origin/master `66a976db` (full SHA recorded by Git), `AGENTS.md`, `web/console-nsh/lib/core/config-field-groups.js`, `components/settings/LLMConfigForm.tsx`, `SettingFields.tsx`, `pages/settings/sections/AgentSection.tsx`, `SettingsDialogs.tsx`, `pages/settings/store.ts`, `lib/core/config-fields.js`, `config-options.js`, and `internal/configsettings/fields.go` (Console paths relative to web/console-nsh unless otherwise stated).

Remaining ordinary-input cases:
- `llm.profiles.<name>.request_timeout`: shared LLMConfigForm currently uses TextField. Cover existing named profiles, Add profile dialog, folded/advanced forms, and any default/setup/evaluation form that renders the same request_timeout control. Do not leave one rendering on the old input.
- `stats.llm_usage.retention_days`: currently an integer input. This is elapsed retention time, not an unrelated count. Reuse the shared duration UI with an adapter preserving integer-day storage, nonnegative whole-day validation, and `0` = keep all. Do not silently round fractional days, change its API key/type, or turn zero into an inherited/default value. Units yielding a non-whole day must be rejected by existing field validation or restricted explicitly; valid whole-day equivalent amounts must round-trip exactly.

Existing duration controls to preserve and regression-check, not rebuild:
- `llm.request_timeout`, `llm.image.request_timeout`, `llm.transcription.request_timeout`, root `timeout` (run timeout).
- `tools.codemode.timeout`, `tools.url_fetch.timeout`, `tools.web_search.timeout`, `tools.bash.timeout`, `tools.powershell.timeout`; Bash/PowerShell elevated-command `approval_timeout` fields.
- `telegram.poll_timeout`; `<channel>.task_timeout` for Telegram, Slack, LINE, Lark, Mixin, Discord, WeChat, WhatsApp, Bluesky and X.
- `bluesky.dm.poll_interval`, `bluesky.mentions.poll_interval`, `x.dm.poll_interval`, `x.mentions.poll_interval`.
- `logging.file.max_age`, `file_cache.max_age`, `contacts.proactive.failure_cooldown`, `console.session_ttl`.

Preset duration cases requiring a duration editor for custom values, without removing preset/sentinel behavior:
- `heartbeat.interval`: keep presets and enabled/dependency behavior; custom duration entry must use the shared duration editor rather than a plain custom-value input.
- `llm.cache_ttl` and named-profile `cache_ttl`: retain exact Default/Off/Short/Long values (`""`, `off`, `short`, `long`) and provider semantics. Use the duration editor for custom durations only; never parse sentinel strings as durations or rewrite them into seconds. Inspect both ConfigSettingsPanel and LLMConfigForm custom paths.

Re-audit all visible Settings forms at build time for additional editable elapsed-duration fields; enumerate any additions and why they qualify. Do not expose new backend-only fields merely to convert them. No exact duplicate duration-standardization item was found across backlog/new/review/ready/done/stop; FT90 (model defaults), FT163 (Settings cleanup) and FT167 (JSON dialogs) are related completed work, not requirements to repeat or modify.

### Semantics and exclusions
- Preserve existing seconds/minutes/hours/days UI, conversions, validation/errors, raw unsupported-duration fallback (for example `500ms`), compound Go-duration handling, read-only/env-managed/busy behavior, accessibility, save/reset/cancel and dirty tracking. Use current helpers as the behavior reference rather than inventing stricter global rules.
- Preserve empty/unset vs explicit zero vs reset/default/inheritance, including channel task timeout's “Same as run timeout”. Named-profile clearing must retain existing profile inheritance behavior.
- API payloads remain current Go-duration strings for duration-string fields and an integer for retention_days. No schema/backend/default changes or migrations. Unchanged values must not become spurious changes or be silently truncated.
- Exclude absolute dates/times, cron expressions, timezones, timestamps and read-only benchmark elapsed displays. Exclude animation/polling implementation constants, token/byte/count/concurrency limits, temperature, ratios and per-day rate limits (counts, not durations). Raw JSON editors are not to be redesigned.

### Acceptance checks
1. Inventory-based tests verify every remaining ordinary duration field and custom-duration path uses the shared control, including an existing named profile and a newly added profile; existing converted controls remain functional.
2. Check unit changes/equivalent values (`90s`, `1m30s`, `1h30m`, multi-day values), blank, explicit zero, reset, compound and raw unsupported values, invalid/negative/non-finite input against current component and field semantics. No new silent coercion.
3. Save/reload default and named-profile request timeouts; inspect actual update payloads and unchanged-save behavior. Cancel/reopen and read-only/env-managed/busy controls preserve their prior behavior.
4. retention_days: 2 days saves integer 2; 48 hours is equivalent if permitted; 0 keeps all; negative/fractional-day values cannot silently save; reset and empty-input behavior follow existing field contract. No string duration is sent to this integer API field.
5. Cache TTL presets retain exact sentinel payloads; custom values and heartbeat presets/custom values save/reload correctly. Zero/inheritance labels remain field-specific.
6. Regression-check excluded numeric/date/schedule fields are unchanged. Check desktop and mobile width, keyboard access, labels and unit popup dismissal. Add focused Console and core serialization tests; run repository-required Console checks/tests when implemented and state manual/device coverage honestly.
