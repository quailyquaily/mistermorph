# Lead

One brain, many hands. A conversation becomes a **Lead**: it plans, hands the work to squads of **worker** conversations, reads their reports and decides what is next, and it is physically unable to change a file. The workers, each in a Git worktree of its own, on the agent's engine or on different coding CLIs, make the changes.

```bash
morph plugins install ./plugins/lead
```

Needs the Console runtime (`morph console serve` or the desktop app): workers are Console conversations, started by the plugin's background service. Scanning a project, the debrief and CI need `python3` and `git`; CI auto-fix reads checks with your local `gh`.

## What it does

| | |
| --- | --- |
| **Write gate** | In a Lead conversation `write_file` and `edit_file` are refused, and a `bash` or `powershell` command passes only when all of it is on a read-only list. |
| **Workers by reference** | `lead_spawn` starts worker `#1`, `#2`, … (`worktree: "new"` unless the Standing Orders say otherwise) and returns a reference. The Lead never holds a worker's transcript: `lead_read` gives a bounded excerpt. |
| **One report per 8 seconds** | Workers that stop (`done`, `waiting`, `error`) within 8 s of each other are told to the Lead in one report of at most 3000 characters (head and tail kept), delivered only when the Lead has been idle for 2 s and kept until it is. |
| **Needs you** | What a worker asks (an approval, a question) is yours to answer, in its conversation: the page lists it with a button that opens it. No tool and no action answers for you; there is no `lead_answer`. |
| **Scan** | One click proposes the areas: top-level packages and folders, their test command (`go test`, `npm test`, `pytest`, `cargo test`), and the files each changed in the last 30 days of Git history, most-changed first, with the areas that changed in the same commits flagged. |
| **Standing Orders** | `budget_usd` (20), `worktrees` (on), `no_push_main` (always: a worker's `git push` that names `main` or `master`, pushes `--all` or `--mirror`, or forces, is refused), `confirm_brief` (on: no worker starts before you click **Confirm Plan**), `fix_ci` (on), `formation` (`pincer`, `relay`, `race`). |
| **Budget breaker** | Every 30 s the cost of the Lead and its workers is summed. Over the budget, running workers are stopped, the operation pauses, and you choose **Raise budget** or **End**. While it is paused nothing is started or sent by itself (no worker, no CI fix, no report to the Lead: reports are kept and delivered after your decision), and the Lead's `lead_end` is refused: both ways on are yours alone. |
| **Debrief** | The objectives' test commands are run in the workspace; only their exit codes decide whether the operation is `won`. |
| **CI auto-fix** | A worker whose pull request has a fresh (under 24 h) failed check gets the failed checks and the last 150 log lines back, 3 times at most. Checks are read when a worker's turn ends (at most once a minute for the same commit, always for a new one) and then every 45 s until they have an outcome for the worker's commit (40 minutes at most), whether the worker works on or not; checks that ended before the worker's last commit are the commit before's and are not counted for this one; when it stops without a new commit, or a failure remains after the third, it goes to Needs you as `ci_failed`. |

## The write gate

The gate applies to a conversation from the moment it is a Lead (`lead_start`, or **Enter Lead mode** on the page) until the operation ends, and to no other conversation: workers and ordinary chats are not touched.

It is an allowlist and it fails closed. A command passes only when every part of it (each side of a pipe, each link of `&&`, `||`, `;`) starts with a command known to only read, in a form known to only read:

- `ls`, `cat`, `head`, `tail`, `grep`, `rg` (without `--pre`), `find` (without `-delete`, `-exec`, `-execdir`, `-ok`, `-fprint*`, `-fls`), `wc`, `stat`, `file`, `pwd`, `date`, `ps`, `echo`, `printf`, `jq`, `cut`, `tr`, `sort` (without `-o`), `uniq` (with one file at most: the second is its output), `diff`, `du`, `df`, `cd` and a few like them;
- `git` with `log`, `status`, `diff`, `show`, `blame`, `rev-parse`, `ls-files`, `grep`, `rev-list`, `describe`, `ls-tree`, `cat-file`, `merge-base`, the listing forms of `branch`, `tag` and `remote`, `worktree list`, `stash list` (and `-C <dir>`, never `-c`);
- `sed` only as one print or substitute command without `-i`;
- `morph plugins topic status|read`, `morph plugins list|validate`;
- `gh pr view|checks|status|list|diff`, `gh issue view|list|status`, `gh run view|list`.

The gate reads a command's words as the shell hands them on, not as they are typed. Quotes are taken off first (`"--output=f"` is `--output=f`); an option counts in every spelling the command takes it in (`--outp=f`, `-of`, `-uo`); a brace expansion and `$'…'` are refused; and for the commands with an option that writes (`sort`, `find`, `date`, `file`, `rg`, `git`) and for `uniq`, an unquoted pattern that could turn into such an option or into a second file (`sort *`, `uniq a*`) is refused too: quote it or begin it with `./`.

PowerShell commands go by the same rule with PowerShell's words (`Get-…`, `Select-String`, `Sort-Object`, …, and `git`, `gh`, `morph` as above): quotes are taken off the same way, and a parenthesised expression is refused wherever it stands, because it runs what is inside it.

Refused whatever the command: a redirection into a file (`>`, `>>`, `>&file`; `2>&1`, `>&2` and `> /dev/null` pass), `tee`, `sed -i`, a command substitution (`$( … )`, backticks, also inside double quotes), a process substitution, a subshell, a `{ … }` script block, a here-document, a background `&`, a variable assignment before a command, a command given by path, and every command not on the list (`awk`, `xargs`, `python`, `rm`, `npm`, …). The refusal names the rule and tells the Lead to use `lead_spawn`.

**A limit, by design.** The runtime decides which tools a conversation is offered when its session starts. A conversation that becomes a Lead while it runs keeps `write_file` in its list until its next session start (an agent restart, a plugin reload, a settings change); the gate refuses the call all the same, at once. The gate is the enforcement; the shorter tool list is a courtesy to the model.

A sub-agent (`spawn`) of a Lead goes through the same gate. When the plugin's state cannot be read, a conversation that was a Lead when it was last read is still held to the gate.

## Workers

`lead_spawn { brief, area?, kind?, coder?, model_profile?, role?, formation?, count?, after? }`

- `coder`: `claude`, `codex`, `agy`, `grok`, `copilot` or `muse`; `model_profile`: an LLM profile on the agent's engine; `role`: a native role or `plugin:<plugin>/<role>`.
- **Pairing.** An engineer runs on what the call names, else on the plugin's `engineer_coder`, else on the agent's engine. A `kind: "reviewer"` that names nothing runs on the first backend that differs from Engineer #1's, of: the plugin's `reviewer_coder`, its `reviewer_model_profile`, the coding CLIs the scan found installed (in the order above), the agent's engine. When none differs, the reviewer runs on the same backend and the board says so.
- **Formations.** `pincer`: in parallel, one worker per area. `relay`: the next worker starts when the one before is done, in the same folder. `race`: `count` workers (2 to 5) on one brief, each in a worktree of its own.
- Each worker's task ends with where it stands (operation, number, area) and the Standing Orders that bind it: commit on its own branch, never push to main. For a worker on the agent's engine the push rule is also enforced by the plugin's `PreToolUse` hook; a coding CLI worker runs outside the agent's hooks and has the instruction only.
- A worker cannot become a Lead, and only the owner's conversations can lead.

Coding CLI workers have no plugin tools; they need none: a worker only works and reports.

## Who does what

The embedded JavaScript runtime can run no program, and only a background service has `host.topics`. So:

- `hooks.js`: the gate, and a worker's stop written down for the next report.
- `tools.js`: the Lead's tools. They write down what is wanted and wait a moment for the service.
- `service.js`: starts workers, reads their state and cost, batches the reports, trips the budget breaker, sends CI failures, lists Needs you. No model tokens.
- `canvas/actions.js`: your clicks that need no program: Lead mode, **Confirm Plan**, **Raise budget**, **End**, the Standing Orders.
- `hooks/lead.sh` and `hooks/lead_helper.py`: what needs `git`, a test command or `gh`: the scan, the debrief, the CI checks. Run by the page's **Scan project**, **Run debrief** and **Check CI**, and after a turn of the operation's conversations (a `TurnEnd` hook).

All of them share one file, the page's `state.json`, and nothing locks it. Every writer therefore leaves a mark with its write and looks again a moment later; when the mark is gone its write was overwritten, and it makes its change again. The service applies what it must not lose (a started worker's id, a delivered report, a counted CI try) once more in its next round.

A debrief the Lead asks for (`lead_debrief`) runs by itself only when you confirmed the plan that holds its commands; otherwise it waits for your click. A test suite may run longer than a page action: the debrief runs on its own and its result appears on the page and in the Lead's next report. Objectives run in a folder relative to the workspace; `..` and absolute paths are refused, when the plan is written and again when it runs.

## Settings

| Key | Default | |
| --- | --- | --- |
| `budget_usd` | `20` | Budget of a Lead and all its workers. `0`: no limit. |
| `confirm_brief` | on | No worker starts before **Confirm Plan**. |
| `fix_ci` | on | CI auto-fix. |
| `engineer_coder` | | Coding CLI for engineers. Empty: the agent's engine. |
| `reviewer_coder` | | Coding CLI for reviewers. |
| `reviewer_model_profile` | | LLM profile for reviewers on the agent's engine. |
| `objective_timeout_s` | `600` | Time limit of one objective's command. |

## Not here

Ranks, maps and other game dressing; creating or merging pull requests (workers open them, the plugin only reads their checks); answering a worker's approval or question for you.
