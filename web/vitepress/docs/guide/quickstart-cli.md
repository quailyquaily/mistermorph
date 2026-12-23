---
title: Quickstart (CLI)
description: Install morph, initialize local state, and start chatting or running tasks in minutes.
---

# Quickstart (CLI)

## 1. Install `morph`

Install the latest release binary (`/usr/local/bin/morph`):

```bash
curl -fsSL -o /tmp/install-mistermorph.sh https://raw.githubusercontent.com/quailyquaily/mistermorph/refs/heads/master/scripts/install-release.sh
sudo bash /tmp/install-mistermorph.sh
```

Or build from source:

```bash
git clone https://github.com/quailyquaily/mistermorph.git
cd mistermorph
go build -o "$(go env GOPATH)/bin/morph" ./cmd/mistermorph
```

## 2. Initialize Local State

```bash
morph install
```

`morph install` runs the interactive setup wizard (LLM provider/model, API key, agent name, and persona) and stores configuration and state in `~/.morph/agent.db` (with disposable cache under `~/.cache/morph`).

By default, local credentials entered during setup or in Console Settings are stored in the OS keyring (macOS Keychain, Windows Credential Manager, or Linux Secret Service) and referenced in config as `${secret:<opaque-id>}`.

### Optional: Environment Variable Credentials

For headless servers or CI, export credentials via `MISTER_MORPH_*` environment variables:

```bash
export MISTER_MORPH_LLM_API_KEY="YOUR_API_KEY"
```

Or inspect and edit stored config values with `morph config`:

```bash
morph config where
morph config get llm.model
morph config set llm.model gpt-5.4
```

## 3. Start an Interactive Chat

Running `morph` (or `morph chat`) opens an interactive terminal conversation:

```bash
morph
```

- Attaches the current working directory as the workspace by default (pass `--no-workspace` for an unattached chat, or `--workspace <dir>` for another folder).
- Shares topics, workspace attachments, and history with Web Console through `~/.morph/`. Use `/topics` inside chat to browse or resume existing conversations, and `/agents` to inspect sub-agent runs.

## 4. Start the Web Console

```bash
morph console
```

Opens the local Web Console server (default `127.0.0.1:9080`) for browser chat, Solo work threads, scheduled jobs, skills, plugins, and channel management.

## 5. Run a One-Shot Task

```bash
morph run "Summarize this directory"
```

(`morph run --task "..."` is also supported; use `--` before task text that begins with `-`.)

For filesystem boundaries between `workspace_dir`, `file_cache_dir`, and `file_state_dir`, see [Filesystem Roots](/guide/filesystem-roots).

## 6. Inspect Prompts and Requests

```bash
morph run --inspect-prompt --inspect-request "Hello"
```

Writes rendered system prompt and provider request dumps into `./dump/` for debugging.

For routing, multi-profile patterns, and full field reference, see [Config Patterns](/guide/config-patterns) and [Config Fields](/guide/config-reference).
