# Plugins

Small plugins for Mister Morph, kept here so they can be installed and copied from. Each is a
manifest, a hook list and one shell script. [docs/plugins.md](../docs/plugins.md) describes the
plugin system.

| Plugin | What it does | Hooks it uses |
| --- | --- | --- |
| [`fact-check`](fact-check) | Sends an answer back once when it states figures the agent never looked up. | `UserPromptSubmit`, `PostToolUse`, `Stop` |
| [`daily-mood`](daily-mood) | Gives the agent a slightly different mood each day. | `SessionStart` |
| [`take-care`](take-care) | Lets the agent know when it is very late or you have been at it for hours. | `UserPromptSubmit` |

Install one:

```bash
mistermorph plugins install quailyquaily/mistermorph --plugin fact-check
```

or, from a checkout of this repository (the folder is then read in place, so edits apply at once):

```bash
mistermorph plugins install . --plugin fact-check
```

In the Console: **Settings › Plugins › +**, with `quailyquaily/mistermorph` as the source and the
plugin's name under it.

The `achievements` plugin, which comes inside the program, is in
[`internal/plugins/builtin/achievements`](../internal/plugins/builtin/achievements).

## Writing your own

Copy one of these folders. A plugin needs:

- `.morph-plugin/plugin.json`: its name, version and description, and where its hooks are.
- `hooks/hooks.json`: which command runs on which event.
- The script. It gets the event as a JSON object on standard input; read a field of it with
  `"$MISTERMORPH_BIN" plugins field <name>`. `$MORPH_PLUGIN_DATA` is a folder it may keep files in.

What a `SessionStart` or `UserPromptSubmit` hook prints is a note the agent reads. A `Stop` hook
that exits with code 2 sends the answer back, with what it wrote to standard error as the reason.

Add the plugin to `.claude-plugin/marketplace.json` at the top of the repository so it can be
installed with `--plugin`.
