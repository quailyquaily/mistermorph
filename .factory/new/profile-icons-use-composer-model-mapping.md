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
