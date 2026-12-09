---
date: 2026-09-26
title: Skills page, skill install and the skill store
status: implemented (decisions recorded in §8)
---

# Skills page, skill install and the skill store

## 1) Goals

1. Move Skills out of Settings into its own page in the console sidebar, as something to browse
   rather than a configuration section.
2. Let users install a skill they found elsewhere (typically a GitHub link), either on this page
   or by pasting the link into a console chat and asking the agent to install it. Only the web
   console is in scope; channels (Telegram, Slack, …) do not get install tools.
3. Grow the page into a skill store backed by a GitHub repository that accepts third-party
   skills.

Each stage ships on its own; later stages build on earlier ones.

## 2) What exists today

| Area | Today |
| --- | --- |
| Discovery | `skills.Discover` walks `file_state_dir/<skills.dir_name>` (default `skills`) for `SKILL.md` files. Frontmatter: `name`, `description`, `requirements`, `auth_profiles` (`skills/frontmatter.go`). |
| Loading | `skills.enabled` (bool) and `skills.load` (names or ids; empty = all). A `$name` reference in a task loads that skill for the run even when disabled. The system prompt lists loaded skills by name, path and description; the agent reads a skill's `SKILL.md` with `read_file` when it needs it. |
| Console | Settings → Skills: an Enable switch plus "Loaded" and "Available" lists of cards (name, id, description, switch). Data comes from the agent settings API (`skills.loaded`, `skills.available`, `internal/agentsettings`); changes save through the settings save bar. |
| Chat | `/skills` command lists loaded skills. |
| Built-ins | `assets/skills/` (`google-maps-parse`, `jsonbill`, `moltbook`), installed with `mistermorph skills install`. Retired: the page does not list or offer them (§8). |
| Remote install | `mistermorph skills install <SKILL.md URL>` (`cmd/mistermorph/skillscmd/skills_install_builtin.go`): download (512 KiB cap, 20 s timeout) → show the untrusted SKILL.md → confirm → an LLM reviewer extracts only the extra files the SKILL.md says to download (never commands) plus risks → heuristic risk scan → show plan and risks → confirm → write under the skills root only (`safeJoin` rejects absolute paths and `..`). CLI and TTY only. |

The reviewed install pipeline is the part worth keeping. The console work mostly moves it
behind an API and adds provenance.

## 3) Stage 1: the Skills page

### 3.1 Placement

- Desktop sidebar: first group, after TODO (`Chat · Contacts · TODO · Skills`). Skills are
  about the agent itself, like Contacts and TODO; the second group (Usage, Audit) is for
  watching what happened.
- Mobile: under More, next to Usage and Audit. The mobile strip already shows the current
  page's icon in the More slot.
- Icon: `PhMagicWand`, the icon the Settings section used.
- Settings loses its Skills section entirely (no pointer left behind). Tools and MCP stay in
  Settings: they are set up once, while skills are browsed.

### 3.2 Layout

The page has the same shape as Chat and TODO: a secondary sidebar listing the skills, and the
selected skill in the main area.

```text
┌ Skills        + ⋯ ┐┌───────────────────────────────────────────────────────────────┐
│ jsonbill        ● ││ jsonbill                                  Load this skill [on]│
│  Generate PDF…    ││ Generate PDF invoices from JSON…                              │
│ weather         ○ ││ SOURCE        LOCATION              REQUIRES                  │
│  Look up fore…    ││ owner/repo@…  ~/.morph/skills/…     http_client, file_io      │
│                   ││ FILES  SKILL.md 3.7 KiB                                       │
│                   ││ ───────────────────────────────────────────────────────────── │
│                   ││ (SKILL.md rendered)                                           │
│                   ││ ───────────────────────────────────────────────────────────── │
│                   ││ Remove                                                        │
└───────────────────┘└───────────────────────────────────────────────────────────────┘
```

- Sidebar: the shared `workspace-sidebar-*` list, like Chat's topics and TODO's list. The header
  has a plain "+" (Add skill) and a "⋯" menu, in Quail's menu frame, holding the Load skills
  switch. Rows show the name, the description as meta, and TODO's on/off dot. Search appears
  only when there are more than 8 skills. Desktop always shows a skill (the first by default).
- Main area: TODO's editor card. The header has the name, the description and the on/off
  switch; then Chat's property rows (`ui-property-*`, shared from Chat's topic panel) for
  Source (only for skills added from a link), Location, Requires, Auth profile and Files; then
  the rendered `SKILL.md`; then Remove, confirmed with the same dialog as Chat's Delete Topic.
- Phones: the list first; a skill opens full screen with a back button. Add skill is the
  floating button.
- The switches save immediately (one small config write); the page has no pending state.
- `skills.load` cannot express "none" (empty means all), so switching off the last loaded skill
  turns skills off and keeps the list, and switching one on while skills are off loads just
  that one (`core/skills-load.js`). The old Settings switches turned "none" into "all".
- The rendered `SKILL.md` is untrusted; the console's markdown renderer (the one chat uses) was
  checked against it: `<script>` is dropped, event-handler attributes are stripped and
  `javascript:` links lose their href. It is collapsed by default so the summary and files
  come first.
- Mobile: the Install action is the floating add button, as on Chat and TODO.
- Empty state: offers Install from a link and Browse the store.

### 3.3 API

The page acts on the selected agent: skills live in each agent's own state dir, and remote
agents are reached through the existing endpoint proxy. The routes sit next to the agent
settings routes on both the daemon (`internal/daemonruntime`) and the console server (the
console's own agent), and read the same settings view, so the page and the agent agree on what
is loaded (`internal/agentsettings/skills_catalog.go`).

| Route | Purpose |
| --- | --- |
| `GET /settings/agent/skills` | Enabled flag, load list, skills roots, read-only state, config revision, and every discovered skill with id, name, description, dir, requirements, auth profiles, loaded flag, file list (dot-folders and the provenance file skipped, capped at 200 files), `source` (from provenance, with `installed_at`) and `modified` (files whose checksum changed since install). |
| `GET /settings/agent/skills/detail?id=<id>` | The same fields plus `SKILL.md` content, capped at 256 KiB, and `revision` (SHA-256 of the whole file). Only discovered skills are readable, so an id cannot reach outside the skills roots. |
| `POST /settings/agent/skills/update` `{id, content, revision}` | Replaces `SKILL.md` (a linked file is written at its target, keeping its mode) and returns the new detail. `revision` must match the file as it is now, so an edit cannot overwrite a newer change: 409 when it differs or settings are read-only, 400 for content over 256 KiB or not UTF-8, 404 for unknown ids. |
| `POST /settings/agent/skills/remove` `{id}` | Deletes the skill's folder (only a direct child of a skills root; a linked folder loses its link, not its target) and drops the id from `skills.load` unless it was the only entry. 404 for unknown ids, 409 for nested skills. |
| `GET /settings/agent/skills/store` | The store index (`skills.store.index_url`, cached for 10 minutes) with `installed`, `installed_version` and `update_available` per entry, matched through provenance `store_id`. 502 when the store cannot be reached. |
| (existing) agent settings update | Switches use the agent settings API's `skills: {enabled, load}` update. |

Agents without these routes answer 404; the page then shows an "update this agent" notice.

### 3.4 Last used

The agent reads a skill's `SKILL.md` with `read_file` before following it, and `$name` loads a
skill explicitly. Last-used time and trigger (chat, channel, cron) can come from the
`tool_call` log/audit records whose path is a skill's `SKILL.md`, plus the `$name` path.
Scanning logs on every page load is slow, so record a small `skill_used` event (skill id, run
id, time, trigger) when either happens, and keep the latest per skill in a projection. This is
optional for Stage 1; the page works without it.

## 4) Stage 2: install from a link

### 4.1 Installing is a task

Installing a skill is an ordinary agent task, so it appears in the topics list like any other
conversation, with its review and outcome kept in the history:

1. Skills page → Install → paste a link. The console posts a task in a new topic and opens it.
2. Chat: the user pastes a link into a console topic and asks the agent to install it.
3. Store: Install or Update on a store card starts the same task with the store id.

The task text (localised, `skills_install_task_*`) asks the agent to call
`$skill_install_preview` and then `$skill_install` with the preview's values right away.
`skill_install` always needs approval (§4.3), and its approval card is where the user decides:
the Console attaches the preview that call would install (`ApprovalInfo.skill_preview`, looked up
by `preview_id`), and the card shows its source, files, the isolated review, and every risk (the
review's and the file checks'). Approving installs exactly those files; denying cancels. Approve
is disabled when the preview has expired or been used, when the call does not match it, or when
it would overwrite an installed skill without `replace`, since the install would fail.

A Console task that names `$skill_install_preview` or `$skill_install` (every Add skill task)
runs with only those two tools and the Console's message-reaction tool: no bash, file writes,
URL fetches, web search, MCP, runtime tools, or engine subtasks (spawn, acp_spawn, coder), for
the whole task including its resume after approval (`restrictToSkillInstallTools`). The
preview's review is a separate model call with no tools that reads the skill only as data.

The tools live in `internal/skillinstall` and are registered only in the console runtime's task
registry (`consolecmd/skill_install.go`); channels build their own registries and do not get
them. The existing CLI `skills install` command is unchanged.

Neither tool has a setting. A task that names one with `$` gets it for that run, visible from
the first request, so Add skill (and a chat message that writes `$skill_install_preview`) works.
With `tools.tool_search.enabled` (default on), every other Console task gets both tools as
deferred tools (`tools.Deferred`): they stay out of requests until the model finds them with
`tool_search`, so a plain chat request to install a skill (path 2 above) can find and use them.
Such a task is not restricted to the install tools, since nothing named them when it started; the
forced approval on `skill_install` (§4.3) still gates the install. With tool search off, a plain
request does not get the tools unless it names them. Settings → Tools lists them under the
Console's channel tools. (Until 2026-10-07 they also had `tools.<name>.enabled` switches, off by
default, and `tools.skill_install.max_bytes`.)

### 4.2 Accepted links

| Link | Handling |
| --- | --- |
| `github.com/<owner>/<repo>/tree/<ref>/<dir>` | The skill folder, listed with the git trees API. |
| `github.com/<owner>/<repo>/blob/<ref>/…/SKILL.md`, `raw.githubusercontent.com/…/SKILL.md` | The folder containing that `SKILL.md`. |
| `github.com/<owner>/<repo>` | `SKILL.md` at the root, else the only `<dir>/SKILL.md` or `skills/<dir>/SKILL.md`; with several, the preview lists them and the agent asks which. |
| Any other `https://…/SKILL.md` | That single file. |
| Anything else (including http) | Rejected. |

GitHub refs are resolved to a commit SHA at preview time and every file is fetched at that SHA.

Limits (same for the store): 50 files and 16 MiB
per skill, no symlinks, safe relative paths only. Files are text (UTF-8, no NUL bytes, 512 KiB
each) or images and fonts (png, jpg, gif, webp, avif, ico, woff, woff2, ttf, otf) whose bytes
start with their type's signature (`assets.go`); those have no per-file cap and are listed in the
preview's risks as checked only by type. Anything else, such as executables and archives, is
refused.

The preview audits every file without running anything (`audit.go`, `audit_run.go`,
`inspect.go`):

- No keyword rules. Judging what a text asks for needs its context: a rule matched "paste an API
  key" in a SKILL.md line that said *not* to ask for one. Text files are judged by the model
  review alone; without it they are marked not reviewed and the assessment is not complete.
- A model review with no tools reads the text files as data, in batches of 128 KiB (at most 8,
  SKILL.md first, then scripts, then other text), and returns findings with a severity (info,
  low, medium, high, critical), category, file, evidence and rationale. Each is
  validated: unknown severities become medium, files must be in its batch, and evidence is marked
  unverified when it is not in the file.
- Images and fonts are parsed per type: PNG chunks, checksums and a full decode; JPEG and GIF
  decodes; WebP and AVIF container walks; ICO directories; WOFF/WOFF2/TTF/OTF table bounds. Data
  after the end of the file and embedded program, archive or script signatures are high findings.
- `Assessment`: a score from a fixed rubric (`ScoringRubric`; each distinct issue counts once:
  critical 50, high 25, medium 10, low 3, info 0, capped at 100) and a level (the higher of the
  worst finding and the score's band). It is complete only when the review read every text file
  in full and every image and font was inspected; otherwise the card says "Not fully assessed",
  never a low risk, and lists the files not fully examined (`Preview.Audit`).

If the preview fails, the agent stops and says why; the task text and the preview tool both tell
it never to install the skill another way (git clone, bash, write_file), since that would skip
the approval.

### 4.3 Flow

```text
task (new topic)
  agent ──> skill_install_preview {link | store_id}
              resolve link → pin commit → download → check limits
              store: commit and every sha256 must match index.json
              heuristic risk scan (curl|sh, sudo, credential files, …)
              separate LLM review: sees SKILL.md as data only (untrusted-data prompt, JSON out)
              stage files under <state>/skill_install_staging/<preview_id>
            <── {preview: id, skill_id, name, description, source, files + sha256,
                 requirements, auth_profiles, risks, review, conflict, expires_at},
                next_step
  agent explains the preview in the conversation
  agent ──> skill_install {preview_id, name, source, commit, replace?}
              approval card (params: name, source, commit, replace) ── approve / deny
              name, source and commit must equal the preview's; checksums re-verified
              move into <skills root>/<skill_id>, write provenance, switch the skill on
            <── installed skill
```

- The agent never sees the raw `SKILL.md` during a preview, only the reviewer's summary, the
  risk list and the file list, so a malicious skill cannot instruct the installing agent.
- Previews are single use and expire after 30 minutes.
  A preview the process never installed before it stopped leaves its folder in
  `skill_install_staging`; a later preview removes such folders once they are older than that.
- Approval is forced for `skill_install` (`guard/forced.go`): it asks even when the guard is
  disabled, and if approvals are unavailable the call is denied. The approvals store is now
  always created so this works with `guard.enabled: false`.
- Nothing downloaded is executed during preview or install.
- New installs are switched on immediately (`agentsettings.EnableSkill`): with skills off, skills
  are turned on with a load list of just the new skill; with an empty or `*` list nothing
  changes; otherwise the id is appended.
- A same-id conflict is part of the preview; `replace` keeps the old copy as `<dir>.bak-<time>`
  until the install succeeds, and restores it on failure.

### 4.4 Provenance, update and removal

Each installed skill gets `.mistermorph-skill.json`:

```json
{
  "source": {
    "kind": "store",
    "url": "https://github.com/quailyquaily/morph-skill-store/tree/3f9c2e1…/skills/weather",
    "repo": "quailyquaily/morph-skill-store",
    "path": "skills/weather",
    "commit": "3f9c2e1…",
    "store_id": "weather",
    "version": "1.0.0"
  },
  "installed_at": "2026-09-26T08:00:00Z",
  "files": { "SKILL.md": "<sha256>", "skill.yaml": "<sha256>" }
}
```

`kind` is `github`, `url` or `store`. It powers the Source row, Edited (checksums differ) and
Update (store version differs). Skills without the file are shown as Local.

Remove, at the bottom of a skill's side sheet, asks in place (the footer turns into a
confirmation showing the folder) and then calls `POST /settings/agent/skills/remove`. Deleting
the folder by hand works too.

## 5) Stage 3: the skill store

### 5.1 Repository

The **Morph Skill Store**, [quailyquaily/morph-skill-store](https://github.com/quailyquaily/morph-skill-store),
accepts third-party skills by pull request:

```text
skills/
  <id>/
    SKILL.md          # frontmatter name must match <id>
    skill.yaml        # version, description, author, license, homepage?, tags?
    …                 # optional text files
schema/skill.schema.json
scripts/build_index.py
index.json            # generated by CI, never edited by hand
```

CI:

- Pull requests (`validate.yml`): `build_index.py --check --base origin/master` validates
  manifests and frontmatter, limits, text-only files and safe names; rejects curl|sh, base64|sh,
  instruction-override text and request-collector URLs; warns on sudo, rm -rf, credential files,
  plain http and scripts; requires a version bump for changed skills; refuses hand edits to
  `index.json`. Maintainer review is required to merge.
- Master (`index.yml`): rebuilds `index.json` (each skill's fields, the last commit that touched its
  folder, per-file SHA-256, total size) and commits it if it changed.

The console reads it from the raw URL on `master`; `skills.store.index_url` overrides it for forks
and private stores.

### 5.2 In the console

The store is its own view, `/skills/store`, under the Skills entry (the nav keeps Skills active).
The Skills page opens it from the store button above the list, and from its empty state.

- A grid of the store's skills, with search (name, id, description, tags) and tag filters. Each
  card shows the name, description, a few tags, version and author, and Installed or Update.
- A card opens a sheet (the whole screen on phones): Install, Update to vX or Open; the version
  (and the installed one when it is older), author, license, homepage, tags, requirements, auth
  profiles, files and size, the source folder at the pinned commit, and SKILL.md read from GitHub
  at that commit.
- Install and Update start the task of §4.1 with `store_id`; an update also asks for
  `replace: true`. The preview is pinned to the index commit and checked against the index
  checksums, and the review still runs as a second check. Open shows the installed skill on the
  Skills page.
- The Skills page reads the store in the background, so an installed store skill with a newer
  version is marked Update in the list and its card offers the update.

### 5.3 Trust

Store skills show "Store vX" and link-installed ones their repository; both get the same
preview, risk list and approval. There is no separate "unreviewed" badge yet.

## 6) Security

Skills are instructions the agent follows, and they can ship scripts the agent may run with
`bash`. A malicious skill is effectively a prompt injection with tools.

- Install never runs anything; files only land inside the skills root.
- The installing agent sees a summary from an isolated reviewer, never the skill text itself.
- `skill_install` always needs the user's approval, even with the guard off.
- Pinned commits plus checksums: installed files are exactly the previewed files, and store
  installs are exactly the store's files.
- Provenance lets users see where every skill came from and whether it was edited.

## 7) Stages and tests

| Stage | Scope | Tests |
| --- | --- | --- |
| 1 (done) | Skills page; catalog and detail routes; switches; Settings section removed; nav entries | Catalog/route tests; `skills-load` tests; page source tests; screenshots |
| 1b | `skill_used` event and last-used projection | — |
| 2 (done) | `internal/skillinstall`; forced approval; console-only tools; Install dialog starts a task in a new topic; provenance; `EnableSkill` | Link table, limits, symlinks, binaries, repo candidates, single-use previews, mismatch refusal, checksum re-verify, replace/backup, forced approval with guard off, `EnableSkill` cases, tool registration |
| 3 (done) | Store repo scaffold (CI, schema, seed skills); store route; Store tab; Update | Index validation, store checksum mismatch rejected, store view install/update flags, end-to-end run of a CI-built index through preview and install |

## 8) Decisions

| Question | Decision |
| --- | --- |
| Store repository | Morph Skill Store, `quailyquaily/morph-skill-store`, with `index.json` in the repository. |
| LLM review for store installs | Kept as a second check. Review and install run as a regular agent task, listed in the topics. |
| Binaries in skills | Not allowed, for links and the store alike. |
| Install on all agents at once | No; skills stay per agent. |
| New installs | Switched on immediately. |
| Where installs start | The web console only: the Skills page, the Store tab and console chat topics. |
| Built-in skills | Not needed any more; the page neither lists nor installs them. |
| Removing a skill | Remove in the side sheet deletes the skill's folder after a confirmation. |
| Settings | The Skills section is removed. |
