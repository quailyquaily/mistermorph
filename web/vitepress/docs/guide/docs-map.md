---
title: Repository Docs Map
description: Where to find deeper product, channel, Console, architecture, and release documents in the repository.
---

# Repository Docs Map

## This Site Structure

- Getting Started
  - [Overview](/guide/overview)
  - [Quickstart (CLI)](/guide/quickstart-cli)
- Runtime
  - [Runtime Modes](/guide/runtime-modes)
  - [Prompt Architecture](/guide/prompt-architecture)
  - [TODO and Heartbeat](/guide/todo-and-heartbeat)
  - [Skills](/guide/skills)
  - [Plugins](/guide/plugins)
  - [Commands](/guide/runtime-commands)
  - [Subagents](/guide/subagents)
  - [MCP](/guide/mcp)
  - [LLM Routing Policies](/guide/llm-routing)
- [Developers](/developers/)
  - [Runtime API](/developers/runtime/start) and [HTTP reference](/developers/runtime/api/)
  - [Agent Development](/guide/build-your-own-agent) and [Go API](/guide/integration-references)
  - [Plugin Development](/developers/plugins/start)
  - [Skill Development](/developers/skills)
  - [Schemas](/developers/schemas) and [Examples](/developers/examples)
- Reference
  - [Built-in Tools](/guide/built-in-tools)
  - [Config Fields](/guide/config-reference)
  - [Filesystem Roots](/guide/filesystem-roots)
  - [Environment Variables](/guide/env-vars-reference)
  - [CLI Flags](/guide/cli-flags)
- Operations & Governance
  - [Security and Guard](/guide/security-and-guard)
  - [Config Patterns](/guide/config-patterns)

## Product & Reference (`docs/`)

- [`docs/README.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/README.md) — full repository docs index
- [`docs/app.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/app.md) — Desktop (macOS, Linux, Windows) and Android apps
- [`docs/chat.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/chat.md) — Terminal chat (`morph` / `morph chat`), shared topics, sub-agent inspector
- [`docs/modes.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/modes.md) — CLI runtime entrypoints overview
- [`docs/configuration.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/configuration.md) — Config store (`agent.db`), snapshots, retries, deadlines, OAuth
- [`docs/console.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/console.md) — Console SPA, Solo, work threads, endpoints, SQLite storage
- [`docs/runtime-api.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/runtime-api.md) — `/runtime` HTTP & WebSocket API ([Control OpenAPI](https://github.com/quailyquaily/mistermorph/blob/master/docs/runtime-api.control.openapi.yaml), [Full OpenAPI](https://github.com/quailyquaily/mistermorph/blob/master/docs/runtime-api.full.openapi.yaml))
- [`docs/tools.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/tools.md) — Complete built-in, engine, and runtime tool reference
- [`docs/memories.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/memories.md) — Audience-scoped memories (`memory.db`) and journal search
- [`docs/skills.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/skills.md) — `SKILL.md` discovery and installation
- [`docs/plugins.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/plugins.md) — Hooks (command, MCP, JS), JS tools, background services, MCP servers, memory plugins, roles, jobs, Canvas workbench pages, multi-topic orchestration, JavaScript channels, and schemas
- [`docs/aqua.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/aqua.md) — Aqua multi-agent messaging and `/runtime/poke`
- [`docs/security.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/security.md) — Threat model, Guard, `auth_profiles`, command elevation, `systemd` hardening
- [`docs/integration.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/integration.md) — Embedding Mister Morph as a Go library
- [`docs/troubleshoots.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/troubleshoots.md) — Known provider and channel workarounds

## Channels (`docs/channels/`)

- [`docs/channels/telegram.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/telegram.md)
- [`docs/channels/slack.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/slack.md)
- [`docs/channels/line.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/line.md)
- [`docs/channels/lark.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/lark.md)
- [`docs/channels/mixin.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/mixin.md)
- [`docs/channels/discord.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/discord.md)
- [`docs/channels/wechat.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/wechat.md)
- [`docs/channels/wecom.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/wecom.md)
- [`docs/channels/whatsapp.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/whatsapp.md)
- [`docs/channels/bluesky.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/bluesky.md)
- [`docs/channels/x.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/x.md)

## Architecture (`docs/arch/`) & Console Specs (`docs/console/`)

- [`docs/arch/arch.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/arch.md) — System architecture and execution flows
- [`docs/arch/agents.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/agents.md) — Avatars, Sub-agents, Neighbors, and Roles
- [`docs/arch/runtime_layers.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/runtime_layers.md) — Channel adapter -> `runtimecore` -> `taskruntime` layering
- [`docs/arch/prompt.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/prompt.md) — Prompt composition, cache boundaries, and `mister_morph_meta`
- [`docs/arch/bus.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/bus.md) — In-process message bus, conversation keys, and outbox state machine
- [`docs/arch/ext.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/ext.md) — Downstream build extension points
- [`docs/arch/trace-upstream.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/trace-upstream.md) — `nsh` upstream PRs and carried patches
- [`docs/console/`](https://github.com/quailyquaily/mistermorph/tree/master/docs/console) — Console UI/UX, voice conversation, shortcuts, and web performance specs

## Release & Signing (`docs/release/`)

- [`docs/release/os_signing.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/release/os_signing.md)
- [`docs/release/apple_signing_linux.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/release/apple_signing_linux.md)
- [`docs/release/ios_release.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/release/ios_release.md) & [`ios_app_store_listing.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/release/ios_app_store_listing.md)
- [`docs/release/android_release.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/release/android_release.md) & [`android_play_listing.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/release/android_play_listing.md)
