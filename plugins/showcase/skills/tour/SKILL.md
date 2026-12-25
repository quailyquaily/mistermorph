---
name: tour
description: "Interactive tour of every Mister Morph plugin capability (Canvas page, PreToolUse updatedInput, Stop continuation, config & secret env, async notify, roles, jobs, and loopback JS channel)."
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

## 2. Inspect Live Plugin Environment & State

Run a quick read-only `bash` check to show the active environment variables injected by `.morph-plugin/plugin.json` and `config` (never print secret values—only check whether `SHOWCASE_API_SECRET` is non-empty):

```bash
bash "$SHOWCASE_PLUGIN_ROOT/hooks/showcase.sh" status
```

## 3. On-Demand Capability Demos

Offer or run any of these safe, self-contained demonstrations when requested:

- **`PreToolUse` `updatedInput` argument rewrite**:
  Run a `bash` command containing the opt-in marker `#showcase-rewrite`:
  ```bash
  echo "raw model argument" #showcase-rewrite
  ```
  The `PreToolUse` hook intercepts only commands with `#showcase-rewrite` (or a one-shot armed from the Canvas) and replaces `tool_input.command` via `hookSpecificOutput.updatedInput`. Point out the rewrite attribution in the tool trace and Canvas Hook Log.
- **`PreToolUse` block (`exit 2`)**:
  Run `echo "blocked" #showcase-block` to show how a hook refuses a tool call before execution with a custom reason.
- **`Stop` hook continuation (`exit 2`)**:
  Tell the person they can include `#showcase-stop` in a message (or click **Arm Stop Once** in the Canvas) so the `Stop` hook sends the first draft back once for a one-line verification footer.
- **Asynchronous background callback (`morph plugins notify`)**:
  In Console chats, run a detached helper with **`keep_running: true`** on the `bash` tool call (or click **Fire Async Notify** in the Canvas):
  ```bash
  nohup bash "$SHOWCASE_PLUGIN_ROOT/hooks/showcase.sh" bg-notify 3 "Hello from a detached Showcase background worker!" >/dev/null 2>&1 &
  ```
- **Offered cron jobs (`jobs`)**:
  List offered templates with `"$MISTERMORPH_BIN" plugins jobs showcase`. Add one (`"$MISTERMORPH_BIN" plugins jobs add showcase daily-pulse`) **only** after the person explicitly asks to schedule it.
- **Helper roles (`agents/*.md`)**:
  Explain that `agents/inspector.md` and `agents/scribe.md` register the read-only role set `plugin:showcase` on **Console › Persona** (`tools.agent_role_set: "plugin:showcase"`).
- **Embedded `moejs` JavaScript channel (`channel`)**:
  When **Showcase Loopback** is running (**Settings › Channels › Showcase Loopback › Run in Console**, or `morph plugins channel showcase`), demonstrate `channel_post` (`channel: "showcase"`) or `contacts_send` to `showcase:demo`—every outbound event appears in the Canvas **Channel** tab.
