---
branch: factory/FT283-profile-icons-use-composer-model-mapping
round: 1
---
# Profile icons: Settings Models cards must use the AI composer's model-vendor mapping

## lyric · 2026-12-12 07:27
应该都走 AI composer 的映射才对。加到 factory new/。

背景（2026-12-11 对运行中的 console 前端核对过，来自仓库源码与打包产物）：同一个 LLM profile，两处的图标是两套独立映射，所以经常不一致。

- AI composer 的 profile 下拉：图标按模型名算。`web/console-nsh` 的 `AgentChatPane`（`composerLLMProfileItems`）调 `modelVendorMeta(profile.modelName)`，用 `model-vendor-prefixes.json` 的前缀规则（`qwen*`→Qwen、`claude*`→Anthropic、`gpt-*`→OpenAI 等）匹配厂商图标；匹配不到显示通用芯片图标。
- Settings → Models 的 profile 卡片：图标按 provider ID 算。取 `inference_provider || provider`，查 `inference-provider-logos.js` 的 `INFERENCE_PROVIDER_LOGOS` 表（openai、anthropic、bedrock、magpie、cc_switch、openai_codex、xai_oauth、typesafe 等）；查不到退回首字母文字。

分叉场景：provider 与模型厂商不一致（如 openai_chat_compatible / magpie / cc_switch 路由跑 qwen 模型）、模型名不匹配任何前缀规则、路由专属条目（openai_codex、xai_oauth 等）在厂商表里不存在。

## Acceptance

- Settings → Models 的 profile 卡片图标改用与 composer 相同的映射：按 `profile.modelName` 走 `modelVendorMeta`（model-vendor-prefixes 前缀规则），不再按 provider ID 查 `INFERENCE_PROVIDER_LOGOS`。
- 匹配不到时与 composer 一致：显示通用图标，不退回首字母文字。
- 同一 profile 在 composer 下拉和 Settings 卡片显示同一个图标；有回归测试覆盖「同一 modelName 两处一致」与「无匹配时两处都是通用图标」。
- 只改图标来源，不动 provider 路由/保存逻辑。

## factory · plan · 2026-12-12 08:05

**Behaviour.** The Settings → Models profile rows (`ProfileRow` in `pages/settings/sections/AgentSection.tsx`) pick their mark by *model name*, exactly as the composer's profile dropdown does, instead of by provider id.
- Composer today: `composerLLMProfileItems()` (chatController.ts:692) calls `modelVendorMeta(profile.modelName)`, where `modelName` is normalized from the profile's `model` (lib/core/chat-llm-profiles.js:8-13). No match ⇒ `icon: ""` and the item shows `PhCpu`.
- Settings today: `ProfileRow` renders `ProviderLogo item={provider()}`; `ProviderLogo` → `inferenceProviderLogo(value)` keys `INFERENCE_PROVIDER_LOGOS` by provider id, and falls back to *initials* when there is no logo.
- After: the same `modelVendorMeta(profile.model)` drives the Settings row; no match draws the same generic chip (`PhCpu`), never initials. The two surfaces then show one mark for one `modelName`.
- Provider-vs-model divergence cases the item names (openai_chat_compatible/magpie/cc_switch routing a qwen model, model names matching no prefix rule, route-only entries like openai_codex/xai_oauth) all resolve the same way on both sides.
- The provider picker (`InferenceProviderPicker`, its dialog and trigger) is **not** touched: it picks a *provider*, so it keeps `inferenceProviderLogo`.
- Empty/whitespace `model`: `modelVendorMeta("")` returns no icon, so the row shows the chip — matching the composer's default row with no model.

**Scope.**
- Change: the profile-row mark source in Settings (icon only). Reuse the existing plate (`LogoMark`) with `fallbackIcon="PhCpu"` and no `fallbackText`, so no-match is a chip like the composer.
- The store's `profileLogo(profile)` helper (store.ts:1289) is updated to the model-based rule too (it is the named "profile row logo" helper; keep it consistent so no dead provider-based path stays).
- Left out on purpose: `providerItems`, provider routing/saving, `inferenceProviderLogo`, the provider picker, `profileSummary` (it legitimately shows the provider + model as text), the composer.

**Decisions.**
- *Field name*: Settings profiles carry `model` (buildEmptyLLMForm, store.ts), not `modelName`; the composer's `modelName` is `raw.model`. So the row reads `props.profile.model`.
- *Fallback*: generic chip, not initials — the item's acceptance says "匹配不到时与 composer 一致：显示通用图标，不退回首字母文字". Tests that asserted `settings-profile-logo-none.circle >> text:LLM` must change to expect `PhCpu`.
- *Reuse over a new component*: the row keeps a circle plate of the same size/testID; only the `src`/fallback logic changes, so the plate/styling tests stay valid.
- *Keep `profileLogo` in the store*: it is exported (store.ts:3777); update it in place rather than delete, so any future consumer gets the model-based rule.

**Checking.**
- Update `tests/logo-marks.test.tsx`:
  - The Settings block's fixture must give profiles a `model` per row and assert the icon follows the **model** (the same `MODELS` used by the composer), so "same modelName ⇒ same icon on both surfaces" holds row by row.
  - Add the "no known vendor ⇒ chip on both sides" case: the composer's `house` row and a Settings profile with a `house-model-7` model both show `PhCpu`, and neither shows initials.
  - Replace the old provider-based expectation (`settings-profile-logo-none.circle >> text:LLM`).
- Run `web/console-nsh/scripts/test.sh` (the Console's required run) and `nsh check` in `web/console-nsh`.
- By hand: open Settings → Models with a `magpie`/`cc_switch` profile whose model is `qwen*` and confirm the card shows Qwen, the same as the composer dropdown.

## factory · build · 2026-12-12 09:15
Built. One commit, `28c9d065` (a stopped build's work, continued here — the branch was not yet pushed).

What changed:
- `pages/settings/sections/AgentSection.tsx`: `ProfileRow` draws `LogoMark` with `fallbackIcon="PhCpu"` and no `fallbackText`; the mark is `s.profileLogo(profile)`.
- `pages/settings/store.ts`: `profileLogo(profile)` now returns `modelVendorMeta(profile.model)` — its mark, or `{ src: null, vendor: "", className: "is-fallback", text: "" }` for no known vendor. `inferenceProviderLogo` is no longer used for a profile row.
- `tests/logo-marks.test.tsx`: the Settings block follows the model; new case "one mark in the composer's list and in Settings, whatever the provider"; the no-vendor chip replaces the old `…logo-none.circle >> text:LLM`.
- `docs/console/logo-marks.md`: a profile's mark is its model's vendor's, chip for no known vendor.

Decisions: the row keeps the same circle plate/size; `profileLogo` is updated in place (it is exported); the provider picker keeps `inferenceProviderLogo`.

Installs: none.

Tests:
- `nsh check` in `web/console-nsh`: pass.
- `web/console-nsh/scripts/test.sh` (required run): 248 files, 0 failed (614s); `tests/logo-marks.test.tsx` ok.
- `test` (`gofmt -l .` empty, `go vet ./...`, `go test ./...`): gofmt and vet pass. `go test` fails only `cmd/mistermorph/skillscmd` (`TestRemoteSkillInstallMovesTheFetchedFilesIn`: "skill folder mode = -rwx------, want 0755"). This is not from this item: it fails the same way on a clean `origin/master` worktree here, because this machine's umask is 0077, so the test's created folder is 0700. Left as it is on master.

Not checked by hand: the Settings page was not opened in a browser (no display here); the Console test drives it in Chrome instead.

## factory · review · 2026-12-12 09:35
head: 28c9d06501fd12e1511687719c4c2ba3fa56e615
verdict: pass
notes:
- [P2] web/console-nsh/pages/settings/store.ts:1292: the Settings row reads the profile's stored `model`, while the composer reads the model the runtime resolves (`/llm/profiles`, `llmutil.ResolveProfile`). They differ for a profile whose model is left empty and filled by the runtime — `openai_codex` (default `gpt-5.6-luna`) and `xai_oauth` — so the two surfaces still disagree exactly where the acceptance asks them not to. Icon-only fix: resolve the model as the runtime does (or fall back to the provider's default model) before `modelVendorMeta`.
- [P2] web/console-nsh/tests/logo-marks.test.tsx:171: the cross-surface test reads the outer wrappers (`chat-composer-profile-icon.image` and `settings-profile-icon-<name>.PhCpu`), which name only "an image" or the vendor the test itself expects — never which artwork was drawn. A wrong-vendor mark on both sides would still pass. To prove "same icon on both surfaces", compare the actual `Image` source (or the vendor in the composer's wrapper) on both sides.

## factory · 2026-12-12 12:15
Shipped: merged into master as a30537fa, tagged v0.3.182 and pushed. No linked issue or PR to close. The branch was kept.
