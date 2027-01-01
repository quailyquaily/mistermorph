# `showcase` — All-in-One Plugin Capability Playground

The native TSX page ([`canvas/Page.tsx`](canvas/Page.tsx)) runs beside a conversation or as a standalone Console page, combining `morph/ui` themed components (`Button`, `Card`, `Input`, `Tabs`, `Checkbox`, `Progress`, `Empty`, `theme()`, `token()`, `playMedia()`, `stopMedia()`) with native `nsh` / `nsh/base` primitives (`Switch`, `Slider`, `ToggleGroup`, `Collapsible`, `TextView`). **Tasks & UI** pairs a shared checklist ([JavaScript actions](canvas/actions.js)) with a live UI kit & theme token inspector. **Actions** exercises one-shot hook arming, JSON Schema command validation, and delayed notifications. **Chat** covers workspace context, watched sessions, voice turns, and host media playback. **Activity** displays lifecycle counters, events, memory, MCP calls, loopback channel outbox, offered jobs, and redacted settings.

To test media, press **Chime (WAV)** in **Chat** for an embedded synthesized WAV Blob or enter an audio or video URL from an allowed origin. Set `media_origin` and reopen the page to whitelist another source. The client needs native Canvas support and the server needs a matching `morph-plugin-compiler` with `morph/ui`.

## Quick Start

```bash
# 1. Validate the plugin folder without installing
morph plugins validate ./plugins/showcase

# 2. Install from a local checkout (linked in place; edits apply immediately)
morph plugins install ./plugins/showcase

# Or install directly from GitHub
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/showcase
```

Once installed, open **Console › Settings › Plugins › Plugin Showcase › Open**, toggle **Plugin Showcase** from the chat composer `+ › Plugins` menu, or send `$showcase:tour` in a Console chat.

> [!NOTE]
> While `showcase` is enabled, its embedded `memory/memory.js` module serves the agent's memory tools (`memory_search`, `memory_save`, `memory_forget`) and pre-turn recall / post-turn ingest so you can inspect the full memory lifecycle in `<MORPH_PLUGIN_DATA>/memory_state.json`. Disabling or removing `showcase` immediately restores built-in memories untouched.

## Capability Map (Where to Look)

| Capability | Files in `plugins/showcase` | How to See It in Action |
| --- | --- | --- |
| **Manifest v2 (`schema_version: 2`, `$schema`, `id`, `title`, `logo`, `files`)** | [`.morph-plugin/plugin.json`](.morph-plugin/plugin.json), [`logo.png`](logo.png) | Demonstrates the v2 native TSX Canvas manifest (including a `512×512` square `logo.png` shown in Console plugin lists, detail drawers, install previews, sidebar navigation, and Canvas headers); `morph plugins validate ./plugins/showcase` verifies the logo and every path in `files`. |
| **Embedded `moejs` Memory Module (`memory`)** | [`memory/memory.js`](memory/memory.js), [`memory/scoring.js`](memory/scoring.js) | Implements `search`, `add`, `forget`, and `ingest` partitioned by `scope` (`owner`, `contact-*`, `group-*`), wired to `recall`, `capture`, and `top_k` config fields, and visualized live in the Canvas **Activity** tab. |
| **Bundled `stdio` MCP Server & `mcp_tool` Hook** | [`mcp/server.sh`](mcp/server.sh), [`hooks/hooks.json`](hooks/hooks.json) | On-demand JSON-RPC stdio server (`$mcp_showcase` → `mcp_showcase__echo_fact`, `mcp_showcase__record_audit`) with `${config:badge_label}` injection, plus an async `TurnEnd` `mcp_tool` hook interpolating `${session_id}`, `${audience.kind}`, and `${prompt}`. |
| **Config Schema (all 7 types) & `secref` Secrets** | [`.morph-plugin/plugin.json`](.morph-plugin/plugin.json) (`config`) | Edit `string`, `text`, `number`, `boolean`, `select`, `path`, and `secret` in **Settings › Plugins** or `morph plugins config showcase`. Secrets stay in OS keyring / `secref`. |
| **Custom `env` Injection** | [`.morph-plugin/plugin.json`](.morph-plugin/plugin.json) (`env`, `config[].env`) | `SHOWCASE_PLUGIN_ROOT`, `SHOWCASE_DATA_DIR`, `SHOWCASE_BADGE_LABEL`, `SHOWCASE_VERBOSITY`, and `SHOWCASE_API_SECRET` are injected into hooks, Canvas commands, stdio MCP servers, and `bash`. |
| **Skill & `canvas` Reply Block** | [`skills/tour/SKILL.md`](skills/tour/SKILL.md) | Invoke `$showcase:tour` in chat; its ` ```canvas ` block opens the Canvas sidebar automatically. |
| **All 7 Lifecycle Hooks** | [`hooks/hooks.json`](hooks/hooks.json), [`hooks/showcase.sh`](hooks/showcase.sh) | `SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PostToolUse`, `PostToolUseFailure`, `Stop`, and `TurnEnd` stream live telemetry into `<MORPH_PLUGIN_DATA>/state.json`. |
| **`PreToolUse` `updatedInput` & Blocking** | [`hooks/showcase.sh`](hooks/showcase.sh) (`pre-tool`) | Opt-in only: run `echo hi #showcase-rewrite` (or arm `rewrite_once` in Canvas) to see `updatedInput` rewrite arguments; run `echo hi #showcase-block` to test `exit 2` refusal. |
| **`Stop` Continuation (`exit 2`)** | [`hooks/showcase.sh`](hooks/showcase.sh) (`stop`) | Include `#showcase-stop` in a prompt (or arm `stop_once` in Canvas) to send a reply back once (`stop_hook_active` guarded). |
| **Async Wakeup (`morph plugins notify`)** | [`hooks/showcase.sh`](hooks/showcase.sh) (`action-notify`, `bg-notify`) | Trigger the delayed notification action in Canvas (or run with `keep_running: true` in Console chat) to inject a delayed follow-up turn. |
| **Helper Roles (`plugin:showcase`)** | [`agents/inspector.md`](agents/inspector.md), [`agents/scribe.md`](agents/scribe.md) | Appears on **Console › Persona** as role set `plugin:showcase`; shows both Claude Code tool-name mapping (`Read, Bash`) and native YAML tool lists. |
| **Offered Scheduled Jobs (`jobs`)** | [`.morph-plugin/plugin.json`](.morph-plugin/plugin.json), [`jobs/daily-pulse.md`](jobs/daily-pulse.md) | `morph plugins jobs showcase` lists both file-backed (`daily-pulse`) and inline (`channel-digest`, disabled by default) cron templates. |
| **Native TSX Canvas (`morph/ui` + `nsh/base`) & Actions** | [`canvas/Page.tsx`](canvas/Page.tsx), [`canvas/actions.js`](canvas/actions.js), [`canvas/state.json`](canvas/state.json) | Combines `morph/ui` themed controls & reactive `theme()`/`token()` with native `nsh/base` controls (`Switch`, `Slider`, `ToggleGroup`, `Collapsible`, `TextView`), in-process `moejs` JS actions (`add`, `set_done`, `clear_done`), sync `command` actions (`confirm: false` and `confirm: true` dialog), task-backed LLM action (`ask_inspector` + `canvas.instructions`), `ui_state` persistence, and `watch` / `open_session`. |
| **Host Capabilities (`voice`, `workspace`) & `canvas.media`** | [`canvas/Page.tsx`](canvas/Page.tsx), [`.morph-plugin/plugin.json`](.morph-plugin/plugin.json) | Live workspace & Git remote/branch inspector, push-to-talk + listen-only mic level & pitch meter + `voice_speak` TTS, and `playMedia` / `stopMedia` host media playback with `canvas.media` origin allowlist (static + `{"config": "media_origin"}`). |
| **Embedded `moejs` JS Channel** | [`channel/channel.js`](channel/channel.js), [`channel/format.js`](channel/format.js), [`channel/icon.svg`](channel/icon.svg) | Zero-token loopback adapter on **Settings › Channels** (`morph plugins channel showcase`). Supports relative ES module imports, `host.storage`, `contacts_send` (`showcase:demo`), and `channel_post` (`showcase:timeline`). |
