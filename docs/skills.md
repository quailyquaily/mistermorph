# Skills

Skills are small, self-contained folders containing a required `SKILL.md` file plus optional scripts and reference assets. Mister Morph discovers skills recursively from configured root directories and loads them either automatically or when explicitly referenced in a task.

> [!IMPORTANT]
> A skill is **not** automatically a tool. Skills contribute prompt instructions, whereas tools (`url_fetch`, `web_search`, `bash`, etc.) are registered separately. If a skill ships helper scripts for the agent to run, enable the `bash` tool (or register a dedicated tool).

## Discovery and priority

Skills are discovered by scanning skill root directories recursively for `SKILL.md`.

- **Default root**: `file_state_dir/skills` (typically `~/.morph/skills`).
- **Additional roots**: Pass `--skills-dir <dir>` when listing skills or running tasks.

List all discovered skills with:

```bash
morph skills list
```

## How skills are selected

Automatic skill loading is controlled by `skills.enabled`:

| `skills.enabled` | Behavior |
| --- | --- |
| `true` | Loads skills configured in `skills.load` / CLI flags, plus any skill explicitly referenced as `$name` in the task text. |
| `false` | Skips automatic and config/flag-based loading; explicit `$name` references in the task text still load that skill for the run. |

Configure default skills in `config.yaml`:

```yaml
skills:
  enabled: true
  load: ["some-skill-id", "some-skill-name"] # use [] to load all discovered skills
```

Unknown skill names in `skills.load` are ignored.

### Referencing a skill for a single run

- Pass `--skill <name-or-id>` on the CLI for a one-off run.
- Mention `$skill-name` or `$skill-id` anywhere in the task text (works even when `skills.enabled: false`).
- Add the skill to `skills.load` for always-on loading (`[]` loads every discovered skill).
- If a `$name` token matches neither a skill nor a tool, it is left as ordinary user text without raising an error or "not found" message.

## Installing built-in skills

Mister Morph bundles built-in skills under `assets/skills/`. Install or update them into your user skills directory (`~/.morph/skills` by default):

```bash
morph skills install
```

| Flag | Description |
| --- | --- |
| `--dry-run` | Print what would be written without modifying disk. |
| `--clean` | Remove an existing destination skill folder before copying (destructive). |
| `--dest <dir>` | Write to an alternate target directory (useful for testing). |

Once installed, built-in skills are discovered automatically from the default root.

## Installing a remote `SKILL.md`

Install or update a skill directly from a `SKILL.md` URL into `~/.morph/skills`:

```bash
morph skills install "https://example.com/skill.md"
```

In the Console (**Settings › Skills**), you can also browse the configured Skill Store (`skills.store.index_url`) or start an interactive install task that previews and installs a skill via `skill_install_preview` and `skill_install` with mandatory approval.

### Review and staging guarantees

1. **Initial preview**: The installer prints the fetched `SKILL.md` and asks for confirmation.
2. **LLM review**: It passes the file (treated as untrusted input) to the configured LLM to flag potential risks and extract any explicitly referenced companion downloads (such as `scripts/...`).
3. **File plan confirmation**: Before writing to disk, it prints the planned file list and risk summary and asks for confirmation a second time.
4. **No execution during install**: Downloaded files are written to disk only—never executed during installation.
5. **Pinned content**: The `SKILL.md` written to disk is the exact copy printed and reviewed in step 1; it is never re-fetched or overwritten by companion downloads.
6. **Atomic staging**: Files download into a temporary sibling directory and move into place only after every download succeeds. If any download fails, an already-installed version remains intact (including when `--clean` is set, which replaces the entire folder atomically on success).
7. **Path confinement**: The destination folder name matches the YAML frontmatter `name:` field (`[A-Za-z0-9_.-]+`), and all files are confined strictly under `~/.morph/skills/<name>/`.

## A page in the Console

Standalone skills cannot claim a Console UI page; any `canvas` key in a skill's YAML frontmatter is ignored. To pair a skill with an interactive sidebar page and actions, package the skill inside a plugin and declare `canvas` in `.morph-plugin/plugin.json`—see [Plugins](plugins.md#a-page-in-the-console).
