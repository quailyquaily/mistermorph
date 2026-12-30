# Troubleshoots

Known provider and channel limitations and their recommended workarounds.

## 1. Cloudflare provider: tool calling is unavailable

- **Symptoms**: With `llm.provider=cloudflare`, tool calls are not returned reliably even when tools are registered. Setting `llm.tools_emulation_mode=force` does not resolve the issue.
- **Status**: Root cause under investigation; treat as a known provider limitation.
- **Workaround**: Avoid `cloudflare` for tool-calling workloads and use another provider (such as `openai` or `gemini`) whenever tool execution is required.

## 2. Gemini: use the native provider

- **Recommendation**: Configure `llm.provider=gemini` (the native Gemini backend) rather than `llm.inference_provider=openai_chat_compatible` against a Gemini-compatible endpoint.

```yaml
llm:
  provider: gemini
  model: "gemini-2.5-pro"
  api_key: "${GEMINI_API_KEY}"
```
