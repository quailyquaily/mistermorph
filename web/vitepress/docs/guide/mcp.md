---
title: MCP
description: Configure MCP and expose MCP tools in the local agent loop.
---

# MCP

Mister Morph can connect to MCP and register MCP-provided tools into the same tool-calling loop.

## Tool Name Mapping

MCP tools are registered as: `mcp_<server_name>__<tool_name>`

Example: `mcp_example__read_file`

## Supported Transports

- `stdio` (default)
- `http`

## Configuration

```yaml
mcp:
  servers:
    - name: example_cmd
      type: stdio
      command: npx
      args: ["-y", "@modelcontextprotocol/example_cmd", "/tmp"]
      allowed_tools: []

    - name: remote
      type: http
      url: "https://mcp.example.com/mcp"
      headers:
        Authorization: "Bearer ${MCP_REMOTE_TOKEN}"
      allowed_tools: ["search"]
```

Where:

- `name`: must match `[A-Za-z][A-Za-z0-9_-]*`: start with an ASCII letter, followed by letters, digits, underscores or hyphens. Spaces are not allowed, including at the start or end. This also applies to disabled entries.
- `enable`: enables or disables a server entry. A disabled server is off: it is never connected.
- `on_demand`: when `true`, an enabled server is not connected at startup; a task loads it by writing `$mcp_<name>` (see below).
- `allowed_tools`: limits which tools from that server are usable; leave it empty for no restriction

Names must also be unique ignoring case: `GitHub` and `github` conflict, and both entries are skipped at startup.

## Loading a Server for One Task

Mark a server `on_demand: true`, then write `$mcp_<name>` in a task:

```yaml
mcp:
  servers:
    - name: github-work
      on_demand: true
      type: http
      url: "https://mcp.example.com/mcp"
      allowed_tools: ["search_repositories", "get_issue"]
```

```text
$mcp_github-work Find the issue that describes this bug.
```

- The server is connected for that task only, before the model's first request, and its tools (`mcp_github-work__get_issue`, ...) are available for the whole task. The connection closes when the task ends.
- Names match ignoring case. A skill of the same name (`mcp_github-work`) takes precedence.
- References work in chat messages, Console chat, CLI tasks, cron and TODO tasks, heartbeats, and handoffs from other Agents. A `$mcp_` inside a quoted Telegram message is ignored.
- A server connected at startup needs no reference. One that failed to connect at startup is retried for a task that references it.
- If the server cannot be connected within 30 seconds, or has no allowed tools, the task fails with an error naming the server.

## Tool Search

With many MCP tools, every request would carry all of their definitions. Tool search, on by default, hides MCP tools until the model asks for them:

```yaml
tools:
  tool_search:
    enabled: true       # default; false sends every MCP tool with every request
```

`tool_search` is offered whenever there are deferred tools to discover: MCP tools, an enabled `on_demand` server, or deferred built-in tools (`job_manage`, `plan_create`, `agent_send`, `contacts_send` outside awareness runs, `send_file` / `send_photo` / `send_voice`, `memory_search` / `memory_forget` / `journal_search` / `journal_read`, `config_get` / `config_set`, `workspace_use` / `topic_read` in Console owner chats, and Console install tools).

- Core tools (`read_file`, `write_file`, `edit_file`, `bash` / `powershell`, `url_fetch`, `web_search`, `contacts_list`, `job_list`, `memory_save`, `codemode`, `spawn`, `coder`, `list_model_profiles`, plus direct interactive tools such as `ask_user`, `message_react`, `workspace_list`, `topic_search`, and `work_thread` in Console owner chats, and `channel_post`) stay visible from the first step; MCP tools and deferred built-ins stay hidden until the model finds them with `tool_search` by name or description.
- A search can name a server (`server`), which connects an enabled on-demand server for that task and searches its tools. Give servers a `description` so they can be found before connecting.
- A found tool can be called from the next step, and stays visible for the rest of the conversation. `/clear` forgets it.
- `$mcp_<name>` still makes all of that server's allowed tools visible from the first request.

## Lifecycle & Reconnection

1. Runtime reads `mcp.servers` (plus any MCP servers bundled by enabled [Plugins](/guide/plugins#mcp-servers) via `.mcp.json` or `.morph-plugin/plugin.json` `mcp_servers`).
2. Connect to each enabled, valid server that is not `on_demand`.
3. List server tools and adapt them into the local tool registry (`mcp_<server>__<tool>`).
4. If a connected `stdio` child process or remote `http` MCP session drops later, the host automatically reconnects and refreshes the session on subsequent tool calls.
5. On shutdown (or when a plugin is disabled, reconfigured, or removed), close MCP sessions.

[Bundle a server in a plugin](/developers/plugins/reference/mcp)
