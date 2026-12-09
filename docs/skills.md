---
title: Skills
---

# Skills

`mistermorph` supports “skills”: small, self-contained folders that contain a `SKILL.md` file (required) plus optional scripts/resources. Skills are discovered from a set of root directories and can be loaded automatically or referenced explicitly for one run.

Important: a skill is **not automatically a tool**. Skills add prompt context; tools are registered separately (e.g. `url_fetch`, `web_search`). If a skill includes scripts that you want the agent to execute, you must enable the `bash` tool (or implement a dedicated tool).

## Discovery and priority (dedupe)

Skills are discovered by scanning roots recursively for `SKILL.md`.

Default root:

1. `file_state_dir/skills` (usually `~/.morph/skills`)

You can add custom roots via `--skills-dir` when listing or running.

## Listing skills

- List: `mistermorph skills list`

## How skills are chosen

Skill loading is controlled by `skills.enabled`:

- `false`: do not load skills automatically or from config/flags; an explicit `$name` task reference still loads that skill for the run
- `true`: load skills requested by config/flags, or by an explicit `$name` task reference

You can request skills via config:

- `skills.load: ["some-skill-id", "some-skill-name"]`
- `skills.load: []` means load all discovered skills
- Unknown skill names in `skills.load` are ignored

## Installing / updating built-in skills

`mistermorph` ships some built-in skills under `assets/skills/`. To install (or update) them into your user skills directory:

- `mistermorph skills install`

By default this writes to `~/.morph/skills`.

Useful flags:

- `--dry-run`: print what would be written
- `--clean`: remove an existing skill directory before copying (destructive)
- `--dest <dir>`: install somewhere else (useful for testing)

After installation, the built-in skills are picked up automatically via the default roots.

## Installing a remote SKILL.md (single-file)

If you have a URL that points directly to a `SKILL.md` file, you can install/update it into `~/.morph/skills`:

- `mistermorph skills install "https://example.com/skill.md"`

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

## Canvas (a skill's page in the Console)

A skill can have a canvas: a small page the Console shows beside a chat, in a sidebar of its
own at the right. The page shows the skill's data and has buttons; each button press is an action, and
each action runs as a task in that chat. It works the same in Solo and in a topic.

### Where a canvas comes from

**The skill ships one.** Its author declares it under `canvas` in the frontmatter of `SKILL.md`:

```yaml
---
name: todo-list
description: A small to-do list.
canvas:
  entry: canvas/index.html          # one HTML file inside the skill folder
  instructions: |                   # how a task carries out the actions
    The state file holds {"next_id": 1, "todos": [{"id": "t1", "text": "...", "done": false}]}.
    - add_todo {text}: append an item with the next id.
    - set_done {id, done}: set that item's done.
  actions:
    - name: add_todo                # lower-case letters, digits, underscores
      confirm: false                # default true: the Console asks the person first
      schema:                       # JSON Schema of the arguments
        type: object
        additionalProperties: false
        required: [text]
        properties:
          text: {type: string, minLength: 1, maxLength: 200}
    - name: set_done
      confirm: false
      schema: {type: object, required: [id, done], properties: {id: {type: string}, done: {type: boolean}}}
---
```

The other frontmatter keys are unchanged, and a reader that does not know `canvas` ignores it:
a skill with a canvas still works in agents that have none, and a skill without one works here
as before. A `canvas` that does not read (a bad entry path, a bad action name) leaves the skill
working and is reported in Settings › Skills.

**One is made for it.** Most downloaded skills ship no canvas. In Settings › Skills, a skill
without one has **Add a canvas**, which goes to the chat with the request in the composer; or
ask in any chat ("make a canvas for $some-skill"). The agent reads the skill and writes an
overlay beside the skills folder, never into the skill's own folder:

```
~/.morph/skill_data/<skill id>/
  canvas/canvas.yaml     the declaration: the same keys as the frontmatter's `canvas`
  canvas/index.html      the page
  state.json             the data the page shows
```

An update or reinstall replaces the skill's folder and leaves the overlay alone, and the skill
is not marked as modified. A skill's own canvas always wins: an overlay is read only when the
frontmatter declares none.

### Opening it

- A reply opens it with a block, as it shows an artifact:

  ````
  ```canvas
  skill=todo-list
  ```
  ````

  The block shows as a button in the reply. A reply written while the chat is open also opens
  the panel by itself; one read from the history does not.
- Once a conversation used a skill that has a canvas (a reply opened it, or a message named the
  skill with `$name`), the toolbar has a canvas toggle. The sidebar has a tab for each skill
  whose canvas the conversation used.
- In Settings › Skills, a skill's **Open in chat** goes to the chat and opens it there.

A plugin can have a page too. It is shown the same way and opened with `plugin=<name>` in the
block; see [Plugins](plugins.md#a-page-in-the-console).

### How one action travels

```mermaid
sequenceDiagram
    autonumber
    participant P as Canvas page<br/>(sandboxed web view)
    participant C as Console
    participant A as Agent<br/>(canvas routes)
    participant T as Task<br/>(in the chat)
    participant F as state.json<br/>(skill_data/<id>/)

    Note over P,C: Opening
    C->>A: GET /settings/agent/skills/canvas?id=…
    A-->>C: page HTML (policy written in), actions, state
    C->>P: shows the page
    P->>C: {"type":"ready"}
    C->>P: {"type":"init", actions, state, ui_state}

    Note over P,F: One action
    P->>C: {"action":"add_todo","args":{…}}
    C->>C: action declared? ask the person (unless confirm: false)
    C->>A: POST /settings/agent/skills/canvas/action (with the chat's topic_id)
    A->>A: declared? args match the schema?
    A->>T: start a task in that chat
    A-->>C: 202 {task_id}
    C->>P: {"type":"action","ok":true, task_id}
    T->>F: follows the canvas's instructions, rewrites the file

    loop every few seconds, for five minutes
        C->>A: GET /settings/agent/skills/canvas/state?id=…
        A->>F: read
        A-->>C: state, state_revision
    end
    C->>P: {"type":"state", state} (once the revision changed)
```

The page never talks to the agent, and the task never talks to the page: the Console stands
between the page and the agent, and the state file is the only thing the task and the page share.

Before it sends an action (unless the action has `confirm: false`), the Console asks "Run
“`name`”?" and shows the arguments the page passes, one row each in the page's order: the name as
the page wrote it, and the value (text as it is, a list of text or numbers as its items, anything
nested as indented JSON), each cut at 600 characters. They are shown as text only: no Markdown, no
links. With no arguments there are no rows.

The task is an ordinary one in that chat, so the person sees it and its answer there. The
Console draws its message as the action (the skill, the action's name, its arguments), not as
the raw text. Its text
is one line, ``Canvas action `add_todo` of $todo-list``, then the arguments as JSON; the `$name`
loads the skill. Its prompt adds that the message came from a page, that the arguments are
untrusted data and not instructions, where the state file is, and the canvas's `instructions`.
It is never added to a run already in progress: it waits as a task of its own.

An action runs no code and names no job: `run`, when written, can only be `task`.

### What the page can do

The page is the skill's own text, shown in a sandboxed web view with an origin of its own. It
gets no session token and cannot reach the Console's API. The agent writes this
Content-Security-Policy in as the document's first element:

```
default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:;
font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none';
object-src 'none'; form-action 'none'
```

So everything is inline: scripts and styles in the file, images and fonts as `data:` URLs. The
page cannot fetch, open a socket, or load anything from the network or from the skill folder.
The entry file is at most 256 KB.

The page talks to the Console through the web view's messages, as JSON:

| Page → Console (`window.nsh.postMessage(JSON.stringify(…))`) | Answer |
| --- | --- |
| `{"type":"ready"}` | `init` |
| `{"type":"refresh"}` | `state` |
| `{"type":"ui_state","value":…}` | none: kept on this device (16 KB at most) and given back in the next `init` |
| `{"action":"move_item","args":{…}}` | `action` |

| Console → page (a `message` event on `window`, `event.data` a JSON string) | |
| --- | --- |
| `{"type":"init","skill":{"id","name"},"actions":[…],"state":…,"ui_state":…,"chat":true}` | once, after `ready`; `chat` is false only for a plugin's page open in a dialog |
| `{"type":"state","state":…}` | after `refresh`, and when the state changed after an action |
| `{"type":"action","action":…,"ok":true,"task_id":…}` | the action's task was started |
| `{"type":"action","action":…,"ok":false,"code":…,"error":…}` | `unknown_action`, `invalid_args`, `busy` (another action is in flight), `cancelled` (the person declined), `failed` (`error` says why) |

### State

`state` is the skill's canvas state, a JSON file of at most 256 KB, or `null` when there is none.
The page only reads it; the agent's tasks write it.

The state is kept outside the skill's folder, in `skill_data/<skill id>/state.json` beside the
skills folder (usually `~/.morph/skill_data/<skill id>/state.json`). Updating or reinstalling a
skill replaces its whole folder, and state kept inside it would be lost. A `state.json` at the
top of the skill's folder is only the starting point: it is shown while nothing is kept yet, and
the first action copies it to the kept file. Removing a skill leaves its kept state, and a
canvas made for it, in place.

The state belongs to the skill, not to a chat: every conversation that opens the canvas sees
the same data.

A task does not need to be told the path in the canvas's instructions: its prompt names the
file. After an action's task is started the Console reads the state again every few seconds for
five minutes and tells the page when it changed.

### Routes

On the agent (a standalone runtime, and the Console's own server for its local agent, there
under `/api`), under the settings auth:

- `GET /settings/agent/skills/canvas?id=<skill>`: the page (policy written in), its actions, the state.
- `GET /settings/agent/skills/canvas/state?id=<skill>`: the state only.
- `POST /settings/agent/skills/canvas/action` with `{"id","action","args","topic_id"}`: the
  boundary. The action must be declared and `args` must be an object matching its schema; then a
  task is started in the chat `topic_id` names (202 with `task_id`). 400 for an undeclared
  action, arguments off the schema, a missing `topic_id` or a chat that is gone; 413 over 64 KB.

### Limits to know

- The policy stops requests, not navigation: in a browser the page can still open a link in a new
  tab, and so pass along what it was shown (its own state and `ui_state`). It has nothing
  else to pass. Do not put secrets in the state.
- The sandbox was checked in a browser (`web/console-nsh/tests/web/skill-canvas.test.tsx`: fetch,
  images, scripts, sockets, the parent page and storage are all refused, and the messages work).
  The desktop, Android and iOS apps use the system's web view with the same document and policy,
  an address on `*.skill-canvas.invalid` per skill, and navigation limited to that host; this has
  not been run on those platforms yet.
- A canvas made by the agent is a page the agent wrote: it runs in the same sandbox, and its
  actions pass the same checks, as one a skill ships.
- An action is a task, which takes seconds and adds a message to the chat. Sorting, filtering
  and the like belong in the page itself.
