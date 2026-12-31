---
title: Config Patterns
description: Storage modes, precedence, and practical patterns for LLM profiles, routes, and tool policy.
---

# Config Patterns

## Where Config Lives

Mister Morph supports two configuration modes:

1. **Managed SQLite store (default, no `--config`)**: configuration lives in `<file_state_dir>/agent.db` (default `~/.morph/agent.db`). Edit it from Console Settings or via `morph config`:
   ```bash
   morph config get llm.model
   morph config set llm.model gpt-5.4
   morph config export ./config.backup.yaml
   morph config edit
   ```
   On first start without `--config`, an older `~/.morph/config.yaml` is imported once into `agent.db` and renamed `config.yaml.imported`.
2. **Explicit config file (`--config <path>`)**: recommended for declarative server deployments (`systemd`, containers, Cloudflare). When `--config` is passed, only that file is read and written.

## Precedence

```text
1. CLI flags
2. MISTER_MORPH_* environment variables
3. Active config store (agent.db, or the --config file)
4. Built-in defaults
```

Scalar string values in config expand `${ENV_VAR}`, AWS Secrets Manager references (`${aws-sm:<secret-id>}` / `${aws-sm:<secret-id>#<field>}`), and OS keyring references (`${secret:<opaque-id>}`).

Install AWS CLI v2 on the host running Morph for Secrets Manager references and Bedrock profile or role credentials. Bedrock can also use a static key pair or AWS credential environment variables directly.

## Minimal Declarative `config.yaml`

```yaml
llm:
  inference_provider: openai
  model: gpt-5.4
  api_key: "${MISTER_MORPH_LLM_API_KEY}"
```

## Independent Named Profiles and Semantic Routes

Each entry under `llm.profiles` is **completely self-contained** — named profiles do **not** inherit `inference_provider`, `api_key`, `endpoint`, or `model` from top-level `llm.*`.

```yaml
llm:
  inference_provider: openai
  model: gpt-5.4
  api_key: "${OPENAI_API_KEY}"

  profiles:
    fast:
      inference_provider: openai
      model: gpt-5-mini
      api_key: "${OPENAI_API_KEY}"
      abilities: [text, decision]
      description: "Fast, low-cost profile for triage and short subtasks"

    reasoning:
      inference_provider: xai
      model: grok-4.1-fast-reasoning
      api_key: "${XAI_API_KEY}"
      abilities: [text]
      description: "Deep reasoning profile for architecture and planning"

  routes:
    main_loop:
      profile: default
      fallback_profiles: [reasoning]
    decision: fast
    awareness: fast
    think: reasoning
    plan_create: reasoning
```

See [LLM Routing Policies](/guide/llm-routing) for weighted candidate splits, abilities (`text`, `decision`, `image`, `transcription`, `speech`), and retry/fallback rules.

## Tool Hardening for Long-Running Channels

```yaml
tools:
  bash:
    enabled: false
  url_fetch:
    enabled: true
    timeout: "30s"
  config_set:
    enabled: false

guard:
  enabled: true
  network:
    url_fetch:
      allowed_url_prefixes: ["https://"]
      deny_private_ips: true
      follow_redirects: false
  redaction:
    enabled: true
```

## Runtime Step and Timeout Limits

```yaml
max_steps: 128
tool_repeat_limit: 32
timeout: "15m"
```

See [Config Fields](/guide/config-reference) and [`assets/config/config.example.yaml`](https://github.com/quailyquaily/mistermorph/blob/master/assets/config/config.example.yaml) for the complete schema.
