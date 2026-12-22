---
title: LLM Routing Policies
description: Configure independent named profiles, abilities, traffic splitting, retries, and error fallback across LLM purposes.
---

# LLM Routing Policies

Mister Morph separates **named LLM profiles** (`llm.profiles`) from **semantic routes** (`llm.routes`) so you can:

1. Assign different models/providers to main chat, fast decisions, background jobs, deep thinking, incognito chats, images, transcription, and speech.
2. Split traffic across weighted candidate profiles per run.
3. Retry transient failures and fall back cleanly to backup profiles.

## LLM Profiles

Top-level `llm.*` defines the reserved `default` profile. Additional profiles are declared under `llm.profiles.<name>`.

::: warning Important: Profiles Do Not Inherit
Each named profile under `llm.profiles.<name>` is **completely independent**. Blank fields do **not** inherit `inference_provider`, `provider`, `endpoint`, `api_key`, `model`, or `cache_ttl` from top-level `llm.*`. Always specify the provider, model, and credentials on every named profile.
:::

Notes:
- `default` is reserved and always refers to top-level `llm.*`.
- Prefer `inference_provider` (such as `openai`, `anthropic`, `gemini`, `xai`, `deepseek`, `openrouter`, `groq`, `openai_codex`, `xai_oauth`, `bedrock`, `cloudflare`, `typesafe`) for user-facing provider configuration.
- Optional `description` helps the agent choose a `model_profile` when `list_model_profiles` is exposed alongside `spawn` or `work_thread`.
- Optional `abilities` declares what a profile can do: `text` (default when omitted), `decision`, `image`, `transcription`, `speech`. Profiles with `abilities: [decision]` (without `text`) or `inference_provider: typesafe` are decision-only and excluded from main chat and subtasks.

```yaml
llm:
  inference_provider: "openai"
  model: "gpt-5.4"
  api_key: "${OPENAI_API_KEY}"

  profiles:
    fast:
      inference_provider: "openai"
      model: "gpt-5-mini"
      api_key: "${OPENAI_API_KEY}"
      abilities: ["text", "decision"]
      description: "Fast, low-cost profile for triage and short subtasks"

    reasoning:
      inference_provider: "anthropic"
      model: "claude-opus-4-6"
      api_key: "${CLAUDE_API_KEY}"
      abilities: ["text"]
      description: "Deep reasoning profile for planning and complex reviews"

    ears:
      inference_provider: "openai"
      model: "gpt-4o-mini-transcribe"
      api_key: "${OPENAI_API_KEY}"
      abilities: ["transcription"]

    voice:
      inference_provider: "openai"
      model: "gpt-4o-mini-tts"
      api_key: "${OPENAI_API_KEY}"
      abilities: ["speech"]
```

## Supported Route Purposes (`llm.routes.*`)

- `main_loop`: primary multi-step agent loop.
- `decision` (legacy alias: `addressing`): structured `llm.Evaluate` choices — group-chat addressing, lightweight emoji pre-checks, and folding scheduled job runs that found nothing to do (`todo.run_outcome`).
- `awareness` (legacy alias: `heartbeat`): scheduled jobs (TODOs) and Heartbeat workflows.
- `think`: used by `/think <task>` (also temporarily applies `reasoning_effort: "xhigh"`).
- `plan_create`: step generation inside the `plan_create` tool.
- `privacy`: default model for Console incognito topics.
- `image`: single profile used by `image_generate` and `image_edit` (no weighted candidates or fallbacks).
- `transcription`: single speech-to-text profile for inbound voice messages (Telegram, WhatsApp, Mixin) and Console microphone / voice conversation mode (OpenAI, OpenAI-compatible such as Groq, or Cloudflare Workers AI).
- `speech`: single text-to-speech profile for Console full-duplex voice conversation mode and plugin canvas voice bridges (`llm.speech.voice` / `llm.speech.instructions`).

Example routing table:

```yaml
llm:
  routes:
    main_loop:
      profile: "default"
      fallback_profiles: ["reasoning"]
    decision: "fast"
    awareness: "fast"
    think: "reasoning"
    plan_create: "reasoning"
    transcription: "ears"
    speech: "voice"
```

## Weighted Traffic Splitting

Routes that support candidates (`main_loop`, `decision`, `awareness`, `think`, `plan_create`, `privacy`) can split runs across multiple profiles by weight:

```yaml
llm:
  routes:
    main_loop:
      candidates:
        - profile: "default"
          weight: 2
        - profile: "reasoning"
          weight: 1
      fallback_profiles: ["fast"]
```

- One candidate is selected deterministically per `run_id` and reused for all steps of that run.
- If the selected candidate fails with a fallback-eligible error, remaining candidates in the route are tried before `fallback_profiles`.

## Retries and Fallback Behavior

- **Same-profile retries**: transient and unclassified request errors (request timeouts, network/EOF failures, HTTP `5xx`, HTTP `400`, invalid provider payloads) retry the **same profile up to 5 times** after the initial attempt (3 attempts with at least 300s timeout for context compaction), using jittered exponential backoff (`0.5–1s`, `1–2s`, `2–4s`, `4–8s`, `8–16s`). Each retry logs `llm_request_retry`.
- **Immediate fallback errors**: authentication, permission, not-found, unsupported-format, validation, and rate-limit responses (HTTP `401`, `403`, `404`, `415`, `422`, `429`) skip same-profile retries and move straight to the next candidate or `fallback_profiles` entry.
- **Cancellation & deadlines**: explicit user stop (`/stop` / `Escape`) or task `timeout` expiry halts retries immediately.

## Configuring Routes in Go (`integration`)

```go
cfg := integration.DefaultConfig()
cfg.Set("llm.profiles.fast", map[string]any{
	"inference_provider": "openai",
	"model":              "gpt-5-mini",
	"api_key":            os.Getenv("OPENAI_API_KEY"),
})
cfg.Set("llm.routes.plan_create", "reasoning")
cfg.Set("llm.routes.decision", map[string]any{
	"profile":           "fast",
	"fallback_profiles": []string{"default"},
})
```
