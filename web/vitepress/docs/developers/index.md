---
title: Developers
description: Choose an integration path, run a first example and find the contracts your code depends on.
---

# Developers

| I want to… | Start here | Reference |
|---|---|---|
| Send tasks to a running Morph from any language | [Runtime API](./runtime/start) | [HTTP operations](./runtime/api/) · [WebSocket](./runtime/websocket) |
| Build an agent into a Go application | [Agent Development](/guide/build-your-own-agent) | [Go API](/guide/integration-references) |
| Add tools, event handlers or a UI to an existing installation | [Plugin Development](./plugins/start) | [Manifest](./plugins/reference/manifest) · [Host API](./plugins/host) |
| Teach the agent a repeatable workflow | [Skill Development](./skills) | [Discovery and loading](/guide/skills) |

## Agent Development

Start with `integration.NewChecked` to let the runtime manage the model client, tools and task lifecycle. [Configure a runtime](/guide/build-your-own-agent-advanced), [add a Go tool](./agent/tools), [connect a channel](./agent/channels) or [serve it to Console](/guide/connect-console).

For control over each model request, use [`agent.New`](/guide/agent-level-customization). You can [supply a model client](./agent/providers) and [intercept steps and tool calls](./agent/hooks).

## Plugin Development

Start with [a working tool](./plugins/start). Use [hooks](./plugins/reference/hooks) to respond to events, [services](./plugins/reference/services) for background work or [channels](./plugins/reference/channels) to connect a messaging platform. Plugins can also provide [memory](./plugins/reference/memory), [Canvas pages](./plugins/reference/canvas), [roles and jobs](./plugins/reference/roles), [MCP servers](./plugins/reference/mcp) and [multi-topic orchestration](./plugins/reference/orchestration).

## Downloads and examples

- [Schemas and downloads](./schemas) includes OpenAPI, JSON Schema, TypeScript declarations and starter modules.
- [Examples](./examples) links to working projects in the repository.
- [Documentation index](/llms.txt) and [full Markdown](/llms-full.txt) are available for coding assistants.
