---
title: Overview
description: Understand Mister Morph's usage modes and the recommended reading path.
---

# Overview

Mister Morph is an AI agent runtime available in three primary forms:

- **Desktop & mobile apps**: the desktop App (macOS, Linux, Windows) bundles the Console UI and local Go runtime with guided first-run setup; the Android and iOS apps connect to any local or remote Console server. See [Desktop & Mobile Apps (`docs/app.md`)](https://github.com/quailyquaily/mistermorph/blob/master/docs/app.md) and [Downloads](https://mistermorph.com/downloads/).
- **CLI (`morph`)**:
  - Interactive terminal chat (`morph` or `morph chat`) sharing topics, workspaces, and history with Web Console.
  - Local Web Console server (`morph console`), which also manages channel runtimes, scheduled jobs, and remote endpoints.
  - Standalone channel runtimes for Telegram, Slack, LINE, Lark, Mixin, Discord, WeChat, WhatsApp, Bluesky, X, and JavaScript channel plugins.
  - One-shot task runs (`morph run "Summarize this repo"`) for scripts and automation.
- **Embeddable Go library (`integration`)**: embed the agent engine, built-in tools, job loop, channel bots, or `/runtime` control API directly into your own Go application.

## Choose Your Path

- Get running on the command line: [Quickstart (CLI)](/guide/quickstart-cli)
- Operate Web Console and messaging channels: [Runtime Modes](/guide/runtime-modes)
- Delegate work to sub-agents and coding CLIs (`codex`, `claude`, `agy`, `grok`): [Subagents](/guide/subagents)
- [Developers](/developers/) covers the Runtime API, plugins, skills, Go embedding and schemas.
- Embed Mister Morph in a Go project: [Create Your Own AI Agent](/guide/build-your-own-agent) and [Connect a Console to Your Program](/guide/connect-console)
- Configure models, secrets, and guard rails: [Config Patterns](/guide/config-patterns) and [Security and Guard](/guide/security-and-guard)
- Browse repository architecture, channel, and release guides: [Repository Docs Map](/guide/docs-map)
