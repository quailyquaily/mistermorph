---
title: Skills
---

# Skills

Mister Morph supports “skills”: small, self-contained folders that contain a `SKILL.md` file (required) plus optional scripts/resources. Skills are discovered from a set of root directories and can be loaded automatically or referenced explicitly for one run.

Important: a skill is **not automatically a tool**. Skills add prompt context; tools are registered separately (e.g. `url_fetch`, `web_search`). If a skill includes scripts that you want the agent to execute, you must enable the `bash` tool (or implement a dedicated tool).

## Discovery and priority (dedupe)

Skills are discovered by scanning roots recursively for `SKILL.md`.

Default root:

1. `file_state_dir/skills` (usually `~/.morph/skills`)

You can add custom roots via `--skills-dir` when listing or running.

## Listing skills

- List: `morph skills list`

## How skills are chosen

Skill loading is controlled by `skills.enabled`:

- `false`: do not load skills automatically or from config/flags; an explicit `$name` task reference still loads that skill for the run
- `true`: load skills requested by config/flags, or by an explicit `$name` task reference

You can request skills via config:

- `skills.load: ["some-skill-id", "some-skill-name"]`
- `skills.load: []` means load all discovered skills
- Unknown skill names in `skills.load` are ignored

## Installing / updating built-in skills

Mister Morph ships some built-in skills under `assets/skills/`. To install (or update) them into your user skills directory:

- `morph skills install`

By default this writes to `~/.morph/skills`.

Useful flags:

- `--dry-run`: print what would be written
- `--clean`: remove an existing skill directory before copying (destructive)
- `--dest <dir>`: install somewhere else (useful for testing)

After installation, the built-in skills are picked up automatically via the default roots.

## Installing a remote SKILL.md (single-file)

If you have a URL that points directly to a `SKILL.md` file, you can install/update it into `~/.morph/skills`:

- `morph skills install "https://example.com/skill.md"`

In Console (**Settings › Skills**), users can also browse the configured Skill Store (`skills.store.index_url`) or start an install task that previews and installs a skill via `skill_install_preview` and `skill_install` (with mandatory approval).

Notes:

- The installer first prints the remote `SKILL.md` and asks for confirmation.
- Then it uses the configured LLM to review the file (treating it as untrusted) and extract any explicitly required additional downloads (e.g. `scripts/...`).
- Before writing anything, it prints a file plan + potential risks and asks for confirmation again.
- Safety: downloaded files are only written to disk; they are **not executed** during install.
- The `SKILL.md` written is the one that was printed and reviewed; it is not downloaded a second time, and no other download can take its place.
- The files are downloaded into a temporary folder beside the skill and moved in when all of them are there. If a download fails, the installed skill is left as it was, with `--clean` too (which then replaces the whole folder instead of adding to it).
- The destination folder name is exactly the `name:` in the YAML frontmatter (must match `[A-Za-z0-9_.-]+`).
- All downloaded files are written under `~/.morph/skills/<name>/` (no paths outside the skills directory).

## Using a skill

- Use `--skill <name-or-id>` for one run.
- Mention `$skill-name` or `$skill-id` in the task text to trigger that skill for the run. Explicit task references also work when `skills.enabled=false`.
- Or add it to `skills.load` for always-on behavior (`[]` means all).
- If `$name` does not match any skill or tool, it remains ordinary user text. It does not produce an error or a "not found" message.

## A page in the Console

A skill has no page of its own. To show a page beside a chat, with buttons that run commands or
start tasks, ship the skill in a plugin and let the plugin's manifest claim the page: see
[Plugins](plugins.md#a-page-in-the-console). A `canvas` key in a skill's frontmatter is ignored.
