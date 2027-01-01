---
name: tour
description: "Interactive tour of every Mister Morph plugin capability (Canvas page, memory module, stdio MCP server + mcp_tool hook, all 7 lifecycle hooks, config & secrets, async notify, roles, jobs, and loopback JS channel)."
---
# Showcase Plugin Tour (`$showcase:tour`)

Use this skill whenever the person asks what `showcase` demonstrates, wants a guided tour of Mister Morph plugin capabilities, or asks to test a specific plugin surface.

## 1. Open the Developer Playground Canvas

Include this fenced `canvas` block in your reply so the Console renders an open button and automatically opens the **Plugin Showcase** Canvas sidebar:

````markdown
```canvas
plugin=showcase
```
````

Show **Tasks & UI** for the shared checklist and the live `morph/ui` + `nsh/base` UI kit (`Switch`, `Slider`, `ToggleGroup`, `Collapsible`, `TextView`, `theme()`, and `token()`), **Actions** for one-shot hook arming, schema-validated notes, and delayed notifications, and **Activity** for lifecycle counters, memory, MCP, channel outbox, jobs, and config. In **Chat**, press **Chime (WAV)** for local audio or stream an approved media URL; Workspace Inspector and Voice turns activate when opened beside a conversation.

## 2. Inspect Live Plugin Environment & State

Run a quick read-only `bash` check to show the active environment variables injected by `.morph-plugin/plugin.json` and `config` (never print secret values—only check whether `SHOWCASE_API_SECRET` is non-empty):

```bash
bash "$SHOWCASE_PLUGIN_ROOT/hooks/showcase.sh" status
```

## 3. On-Demand Capability Demos

Offer or run any of these safe, self-contained demonstrations when requested:

- **Embedded `moejs` Memory Module (`memory/memory.js`)**:
  - Call `memory_save` (`add`) to store a fact, `memory_search` (`search`) to query it, and `memory_forget` (`forget`) to delete it—all isolated per `scope` (`owner`, `contact-<id>`, `group-<key>`) in `<MORPH_PLUGIN_DATA>/memory_state.json`.
  - Or ask the person to send a message containing `Remember: <fact>` (or `记住：<fact>`) to demonstrate background `ingest()` exchange capture and automatic distillation after the reply finishes. Press **Sync** and check the Canvas **Activity** tab (**Embedded Memory Module**) to inspect live memories and background ingests.
- **Bundled `stdio` MCP Server & `mcp_tool` Hook (`mcp/server.sh`)**:
  - Mention `$mcp_showcase` (or use `tool_search`) to invoke `mcp_showcase__echo_fact`.
  - Point out that every completed chat turn also triggers the async `TurnEnd` `mcp_tool` hook (`record_audit` with `${session_id}`, `${audience.kind}`, `${prompt}`), visible in the Canvas **Activity** tab (**On-Demand stdio MCP Server**).
- **`PreToolUse` `updatedInput` argument rewrite**:
  Run a `bash` command containing the opt-in marker `#showcase-rewrite`:
  ```bash
  echo "raw model argument" #showcase-rewrite
  ```
  The `PreToolUse` hook intercepts only commands with `#showcase-rewrite` (or a one-shot armed from the Canvas) and replaces `tool_input.command` via `hookSpecificOutput.updatedInput`.
- **`PreToolUse` block (`exit 2`)**:
  Run `echo "blocked" #showcase-block` to show how a hook refuses a tool call before execution with a custom reason.
- **`Stop` hook continuation (`exit 2`)**:
  Tell the person they can include `#showcase-stop` in a message (or arm `stop_once` in the Canvas) so the `Stop` hook sends the first draft back once for a one-line verification footer.
- **Asynchronous background callback (`morph plugins notify`)**:
  In Console chats, run a detached helper with **`keep_running: true`** on the `bash` tool call (or trigger the delayed notification action in the Canvas):
  ```bash
  nohup bash "$SHOWCASE_PLUGIN_ROOT/hooks/showcase.sh" bg-notify 3 "Hello from a detached Showcase background worker!" >/dev/null 2>&1 &
  ```
- **Offered cron jobs (`jobs`)**:
  List offered templates with `"$MISTERMORPH_BIN" plugins jobs showcase`. Add one (`"$MISTERMORPH_BIN" plugins jobs add showcase daily-pulse`) **only** after the person explicitly asks to schedule it.
- **Helper roles (`agents/*.md`)**:
  Explain that `agents/inspector.md` and `agents/scribe.md` register the read-only role set `plugin:showcase` on **Console › Persona** (`tools.agent_role_set: "plugin:showcase"`).
- **Embedded `moejs` JavaScript channel (`channel`)**:
  When **Plugin Showcase** is running (**Settings › Channels › Plugin Showcase › Run in Console**, or `morph plugins channel showcase`), demonstrate `channel_post` (`channel: "showcase"`) or `contacts_send` to `showcase:demo`—every outbound event appears in the Canvas **Activity** tab (**Loopback JS Channel**).
