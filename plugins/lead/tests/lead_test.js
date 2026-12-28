// The Lead plugin's rules, tested in the runtime the plugin runs in (and under node): the write
// gate, the batched report, the budget breaker, the CI cap, the plan the owner confirms, and the
// tools. `runTests` answers how many checks ran and which failed; internal/plugins/lead_test.go
// runs it. Time is a number the tests move: nothing here sleeps.

import * as lead from "../lib/lead.js";
import * as gate from "../lib/gate.js";
import * as hooks from "../hooks.js";
import * as toolsModule from "../tools.js";
import * as service from "../service.js";
import { onAction } from "../canvas/actions.js";

let count = 0;
const failures = [];

function ok(name, cond, detail) {
  count++;
  if (!cond) failures.push(name + (detail === undefined ? "" : ": " + (typeof detail === "string" ? detail : JSON.stringify(detail))));
}

function eq(name, got, want) {
  ok(name, JSON.stringify(got) === JSON.stringify(want), "got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
}

async function throws(name, fn, part) {
  try {
    await fn();
    ok(name, false, "did not throw");
  } catch (err) {
    ok(name, String(err.message).includes(part), "threw " + err.message);
  }
}

// A host with the Console runtime's side of host.topics played by the test.
function fakeHost(config) {
  const h = {
    config: config || {},
    store: null,
    writes: 0,
    created: [],
    sent: [],
    stopped: [],
    statuses: {},
    messages: {},
    deliver: true,
    held: "running",
    n: 0,
    canvas: {
      readState: async () => (h.store === null ? null : JSON.parse(h.store)),
      writeState: async (value) => {
        h.store = JSON.stringify(value);
        h.writes++;
        return { revision: "r" + h.writes };
      },
    },
    kept: {},
    storage: {
      get: async (key) => (key in h.kept ? JSON.parse(h.kept[key]) : null),
      set: async (key, value) => {
        h.kept[key] = JSON.stringify(value);
      },
    },
    crypto: { randomHex: () => ("000000000000" + (++h.n).toString(16)).slice(-12) },
    sleep: async () => {},
    topics: {
      create: async (req) => {
        if (req.coder === "broken") throw new Error("coder broken is not installed");
        h.created.push(req);
        const id = "t" + h.created.length;
        h.statuses["console:" + id] = { exists: true, state: "running" };
        return { topic_id: id, session_id: "console:" + id, workspace_dir: req.worktree === "new" ? "/wt/" + id : req.workspace };
      },
      send: async (req) => {
        const st = h.statuses[req.session_id];
        if (req.session_id === h.leadKey ? !h.deliver : st && st.state === "running") return { delivered: false, reason: h.held, state: h.held };
        h.sent.push(req);
        return { delivered: true, task_id: "task" + h.sent.length, session_id: req.session_id };
      },
      status: async (arg) => {
        const sessions = Array.isArray(arg) ? arg : arg.sessions;
        const out = {};
        for (const id of sessions) out[id] = h.statuses[id] || { exists: false };
        return { sessions: out };
      },
      read: async (req) => ({ session_id: req.session_id, messages: (h.messages[req.session_id] || []).slice(-(req.limit || 20)) }),
      stop: async (arg) => {
        h.stopped.push(typeof arg === "string" ? arg : arg.session_id);
        return { stopped: true };
      },
    },
    leadKey: "console:lead",
    state: () => lead.shape(JSON.parse(h.store)),
  };
  h.statuses[h.leadKey] = { exists: true, state: "done", usage: { cost_usd: 0 } };
  return h;
}

const LEAD_KEY = "console:lead";
const LEAD = lead.sessionUUID(LEAD_KEY);
const OWNER = { kind: "owner" };

function call(h, name, args, session) {
  return toolsModule.execute(h, { name, args: args || {}, session_id: session === undefined ? LEAD : session, cwd: "/repo", audience: OWNER });
}

function settle(h, session, state, extra) {
  h.statuses[session] = { exists: true, state, settled_at: new Date(h.clock || 1000).toISOString(), ...(extra || {}) };
}

// An operation whose plan is confirmed, with the given number of workers running.
async function operation(h, workers, t0) {
  await call(h, "lead_start", { session: LEAD_KEY, title: "Op" });
  await onAction(h, { plugin: "lead", action: "confirm_plan", args: {} });
  for (let i = 0; i < workers; i++) await call(h, "lead_spawn", { brief: "Work " + (i + 1), area: "area" + (i + 1), wait_ms: 0 });
  await lead.tick(h, t0);
}

// ---------------------------------------------------------------------------------------------

function gateTests() {
  const allow = [
    "git -C . log --oneline",
    "git status | head",
    "git status --short | head -n 20 | wc -l",
    "morph plugins topic status console:x",
    "morph plugins topic read console:x --limit 5",
    '"$MISTERMORPH_BIN" plugins topic status console:x',
    "grep -rn x .",
    "grep -rni 'a > b' src",
    "ls -la && cat go.mod",
    "cat a.txt 2>/dev/null | head -5",
    "git log --since='30 days ago' --name-only 2>&1 | sort | uniq -c | sort -rn | head",
    "find . -name '*.go' -newer go.mod",
    "sed -n '1,40p' main.go",
    "sed -E 's/a/b/g' main.go",
    "echo $MISTERMORPH_SESSION_ID",
    "rg -n 'TODO' --glob '*.go'",
    "cd internal && git diff --stat HEAD~1",
    "gh pr checks 12",
    "git branch --show-current",
    "git worktree list",
    "jq .name package.json",
    "wc -l < go.mod",
    "git show HEAD:README.md | head -20; pwd",
    "git blame -L 1,5 main.go # who wrote it",
    "echo x >&2",
    "ls 2>&1 >/dev/null",
    "ls >&- 2>&-",
    "ls >& /dev/null",
    "git log | uniq -c",
    "uniq -f1 in.txt",
    "sort in.txt | uniq -",
    "sort -k2,2 -t, in.txt",
    "sort -k1o in.txt",
    "date -Iseconds",
    "date -d yesterday +%s",
    "git log -S output --oneline --output-indicator-new=+",
    "git show 'stash@{0}'",
    "git diff -- ./*.go",
    "cat *.md | sort",
    "find . -name '*.go' | sort",
  ];
  for (const cmd of allow) {
    const v = gate.checkBash(cmd);
    ok("gate allows `" + cmd + "`", v.allow, v);
  }
  const block = [
    ["echo x > f", "file-output redirection"],
    ["echo x >> f", "file-output redirection"],
    ["cat a >| b", "file-output redirection"],
    ["git log &> out.txt", "file-output redirection"],
    ["sed -i 's/a/b/' f", "sed -i"],
    ["sed --in-place 's/a/b/' f", "sed -i"],
    ["sed -ni 's/a/b/p' f", "sed -i"],
    ["sed 'w out.txt' f", "non-read-only command"],
    ["sed 's/a/b/w out.txt' f", "non-read-only command"],
    ["cat a && rm b", "non-read-only command"],
    ["$(git log)", "command substitution"],
    ["echo \"$(rm -rf x)\"", "command substitution"],
    ["echo `id`", "command substitution"],
    ["git log | tee out", "file-output redirection"],
    ["(cd x; ls)", "subshell"],
    ["{ ls; }", "script block"],
    ["cat <(ls)", "process substitution"],
    ["cat <<EOF\nx\nEOF", "here-document"],
    ["ls & ", "background job"],
    ["FOO=1 ls", "non-read-only command"],
    ["/bin/rm x", "non-read-only command"],
    ["./script.sh", "non-read-only command"],
    ["python3 -c 'open(\"f\",\"w\")'", "non-read-only command"],
    ["awk '{print > \"f\"}' a", "non-read-only command"],
    ["xargs rm", "non-read-only command"],
    ["find . -name x -delete", "non-read-only command"],
    ["find . -exec rm {} ;", "non-read-only command"],
    ["sort -o out in", "non-read-only command"],
    ["sort -uo out in", "non-read-only command"],
    ["uniq in out", "file-output redirection"],
    ["git commit -m x", "non-read-only command"],
    ["git -c core.pager=evil log", "non-read-only command"],
    ["git diff --output=patch.diff", "non-read-only command"],
    ["git branch -D main", "non-read-only command"],
    ["git stash", "non-read-only command"],
    ["git push origin main", "non-read-only command"],
    ["morph plugins topic send --session console:x --text hi", "non-read-only command"],
    ["morph plugins install ./x", "non-read-only command"],
    ["gh pr merge 1", "non-read-only command"],
    ["perl -i -pe 's/a/b/' f", "in-place edit"],
    ["ls; touch x", "non-read-only command"],
    ["ls || mkdir x", "non-read-only command"],
    ["echo 'unclosed", "unparseable"],
    ["", "unparseable"],
    ["npm test", "non-read-only command"],
    // Every form that names a file to write, as the shell hands the words on.
    ["printf x | uniq - out.txt", "file-output redirection"],
    ["uniq -- in out", "file-output redirection"],
    ["uniq -c - out", "file-output redirection"],
    ["uniq -- -in -out", "file-output redirection"],
    ["uniq a*", "file-output redirection"],
    ["uniq $FILES", "file-output redirection"],
    ["echo x >&1.txt", "file-output redirection"],
    ["echo x >&out.txt", "file-output redirection"],
    ["echo x >& out.txt", "file-output redirection"],
    ["echo x 2>&1x", "file-output redirection"],
    ["echo x >&2>f", "file-output redirection"],
    ["cat <> new.txt", "file-output redirection"],
    ["sort --outp=out in", "non-read-only command"],
    ["sort --ou out in", "non-read-only command"],
    ["sort -Mo out in", "non-read-only command"],
    ["sort -rno out in", "non-read-only command"],
    ["sort \\-o out in", "non-read-only command"],
    ["sort '-o' out in", "non-read-only command"],
    ["sort {-o,out} in", "unparseable"],
    ["sort -{o,x} in", "unparseable"],
    ["sort $'-o' out in", "unparseable"],
    ["sort * in", "non-read-only command"],
    ["sort -[o] out in", "non-read-only command"],
    ["sort ''* in", "non-read-only command"],
    ["sort \"\"?o out in", "non-read-only command"],
    ["date --se 2020-01-01", "non-read-only command"],
    ["date -us 2020-01-01", "non-read-only command"],
    ["file --comp -m magic", "non-read-only command"],
    ["rg --hostname-bin ./x foo", "non-read-only command"],
    ["git diff \"--output=file\"", "non-read-only command"],
    ["git diff '--output' file", "non-read-only command"],
    ["git diff --outp=file", "non-read-only command"],
    ["git log --out file", "non-read-only command"],
    ["git grep -nO x", "non-read-only command"],
    ["git grep --open-files x", "non-read-only command"],
    ["git diff *", "non-read-only command"],
  ];
  for (const [cmd, rule] of block) {
    const v = gate.checkBash(cmd);
    ok("gate blocks `" + cmd + "`", !v.allow && v.rule === rule, v);
  }
  ok("gate blocks a command that is no text", !gate.checkBash(undefined).allow);

  const words = gate.splitShell("sort -o 'a b' \"*.x\" *.y -$Z ./*.z");
  eq("splitShell hands on the words and what the shell may make of them", [words.segments, words.marks], [[["sort", "-o", "a b", "*.x", "*.y", "-$Z", "./*.z"]], [[0, 0, 0, 0, 3, 1, 1]]]);
  eq("splitPowerShell takes the quotes off", gate.splitPowerShell("git diff \"--output=f\" 'it''s' | Select-String \"a;b|c\" # no\nGet-Date").parts, [["git", "diff", "--output=f", "it's"], ["Select-String", "a;b|c"], ["Get-Date"]]);

  for (const cmd of [
    "Get-Content a.txt | Select-String foo",
    "Get-ChildItem -Recurse",
    "git status",
    "gci | sort",
    "morph plugins topic status console:x",
    "Get-Content 'a (1).txt' | Select-String \"f(x)\"",
    "git log \"--format=%H %s\" -n 5",
    "Write-Output \"it's done\"",
    "git diff --stat # what changed",
  ]) {
    const v = gate.checkPowerShell(cmd);
    ok("powershell allows `" + cmd + "`", v.allow, v);
  }
  for (const cmd of ["Get-Content a > b", "Set-Content a.txt x", "Get-Content a | Out-File b", "New-Item x", "Remove-Item x", "& { ls }", "Get-Content $(Get-Date)", "Invoke-Expression 'x'", "Get-ChildItem | ForEach-Object { $_ }", "git commit -m x", "python x.py", "Add-Content a b"]) {
    ok("powershell blocks `" + cmd + "`", !gate.checkPowerShell(cmd).allow);
  }
  // The same read-only rule as bash: nothing runs inside an argument, and an option is the
  // option it is with its quotes taken off.
  const psBlock = [
    ["Write-Output (Remove-Item file)", "subshell"],
    ["Write-Output (rm file)", "subshell"],
    ["Get-Content a | Select-String (Set-Content b x)", "subshell"],
    ["Get-ChildItem | Sort-Object Name).Delete(", "subshell"],
    ["Write-Output [IO.File]::WriteAllText('f','x')", "subshell"],
    ["git diff \"--output=file\"", "non-read-only command"],
    ["git diff '--output=file'", "non-read-only command"],
    ["git diff \"--output\" file", "non-read-only command"],
    ["git diff --outp=file", "non-read-only command"],
    ["git \"-c\" core.pager=evil log", "non-read-only command"],
    ["\"git\" 'commit' -m x", "non-read-only command"],
    ["Write-Output x | \"Out-File\" f", "file-output redirection"],
    ["Get-Content a | 'Set-Content' b", "non-read-only command"],
    ["Get-Date | \"Remove-Item\"", "non-read-only command"],
    ["Get-Content a | sort -o b", "non-read-only command"],
    ["Get-Content a | sort \"--output=b\"", "non-read-only command"],
    ["Get-Content a -OutFile b", "file-output redirection"],
    ["Get-Content a \u2014OutFile b", "file-output redirection"],
    ["Write-Output \u201cx\u201d", "unparseable"],
    ["Write-Output 'unclosed", "unparseable"],
    ["Get-ChildItem | % Delete", "non-read-only command"],
    ["   ", "unparseable"],
  ];
  for (const [cmd, rule] of psBlock) {
    const v = gate.checkPowerShell(cmd);
    ok("powershell blocks `" + cmd + "`", !v.allow && v.rule === rule, v);
  }
  ok("the gate reads PowerShell's command the same way", !gate.checkTool("PowerShell", { command: "Write-Output (Remove-Item file)" }).allow && !gate.checkTool("powershell", { cmd: 'git diff "--output=file"' }).allow && gate.checkTool("powershell", { command: "git diff" }).allow);
  for (const cmd of ["printf x | uniq - out.txt", "echo x >&1.txt"]) ok("the gate refuses Bash `" + cmd + "`", !gate.checkTool("Bash", { command: cmd }).allow);

  // A worker's one rule: Standing Order no_push_main.
  for (const cmd of ["git push origin main", "git push origin HEAD:main", "git push -u origin fix:refs/heads/master", "git add -A && git commit -m x && git push --force origin fix", "git push -f", "git push origin --all", "git push --mirror origin", "cd wt; git push origin +fix:main", "git -C wt push origin main", "git push origin main > push.log 2>&1", "git push origin \"main\""]) {
    const v = gate.checkWorkerPush(cmd);
    ok("a worker's `" + cmd + "` is refused", !v.allow && v.rule === "no_push_main", v);
  }
  for (const cmd of ["VAR=1 git push origin HEAD:main", "A=1 B=2 git push origin main", "GIT_SSH_COMMAND='ssh -i k' git push origin main", "cd wt && X=1 git -C . push -f", "A=1 git push origin \"main\" > log 2>&1 &"]) {
    const v = gate.checkWorkerPush(cmd);
    ok("a worker's `" + cmd + "` is refused", !v.allow && v.rule === "no_push_main", v);
  }
  for (const cmd of ["VAR=1 ls", "A=1 B=2", "VAR=1 git push origin fix", "A=git push origin main"]) ok("a worker's `" + cmd + "` passes", gate.checkWorkerPush(cmd).allow, gate.checkWorkerPush(cmd));
  for (const cmd of ["git push -u origin fix-api", "git push", "git push origin fix:fix", "git commit -m 'push to main later'", "rm -rf build && make", "git push origin maintenance", "echo main > f"]) {
    ok("a worker's `" + cmd + "` passes", gate.checkWorkerPush(cmd).allow, gate.checkWorkerPush(cmd));
  }
  ok("the push refusal says what to do", gate.pushRefusalText(gate.checkWorkerPush("git push origin main")).includes("open a pull request"));

  for (const name of ["write_file", "edit_file", "Write", "Edit", "MultiEdit"]) ok("gate blocks the tool " + name, !gate.checkTool(name, { path: "a" }).allow);
  ok("gate reads Bash's command", !gate.checkTool("Bash", { command: "rm x" }).allow && gate.checkTool("Bash", { command: "ls" }).allow);
  ok("gate reads bash's cmd", !gate.checkTool("bash", { cmd: "rm x" }).allow && gate.checkTool("bash", { cmd: "ls" }).allow);
  ok("gate blocks bash without a command", !gate.checkTool("bash", {}).allow);

  // The tool runs `cmd`: the gate reads that one, and refuses a call whose two fields differ.
  const both = (command, cmd) => ({ command, cmd });
  for (const tool of ["Bash", "bash", "PowerShell"]) {
    const differ = [both("git diff", "git diff > changes.patch"), both("ls", "rm x"), both("rm x", "ls"), both("ls", "pwd"), both("ls", "ls ")];
    for (const input of differ) {
      const v = gate.checkTool(tool, input);
      ok(tool + " with " + JSON.stringify(input) + " is refused", !v.allow && v.rule === "conflicting command fields", v);
    }
    ok(tool + " with both fields the same and read-only passes", gate.checkTool(tool, both("git diff", "git diff")).allow);
    ok(tool + " with both fields the same and writing is refused", !gate.checkTool(tool, both("git commit -m x", "git commit -m x")).allow);
    for (const odd of [1, true, false, null, {}, ["ls"]]) {
      ok(tool + " with cmd " + JSON.stringify(odd) + " beside a writing command is refused", !gate.checkTool(tool, both("git commit -m x", odd)).allow);
      ok(tool + " with cmd " + JSON.stringify(odd) + " beside a reading command is refused", !gate.checkTool(tool, both("ls", odd)).allow);
      ok(tool + " with cmd " + JSON.stringify(odd) + " alone is refused", !gate.checkTool(tool, { cmd: odd }).allow);
      ok(tool + " with command " + JSON.stringify(odd) + " alone is refused", !gate.checkTool(tool, { command: odd }).allow);
      ok(tool + " with command " + JSON.stringify(odd) + " runs its cmd: a write is refused", !gate.checkTool(tool, both(odd, "git commit -m x")).allow);
      ok(tool + " with command " + JSON.stringify(odd) + " runs its cmd: a read passes", gate.checkTool(tool, both(odd, "git diff")).allow);
      ok(tool + " with both fields " + JSON.stringify(odd) + " is refused", !gate.checkTool(tool, both(odd, odd)).allow);
    }
  }
  eq("the command of a call: cmd", gate.shellCommandOf({ cmd: "a" }), { command: "a", conflict: "" });
  eq("the command of a call: command", gate.shellCommandOf({ command: "a" }), { command: "a", conflict: "" });
  eq("the command of a call: neither", gate.shellCommandOf(undefined), { command: undefined, conflict: "" });
  ok("the command of a call: two that differ", gate.shellCommandOf(both("a", "b")).conflict !== "" && gate.shellCommandOf(both("a", "b")).command === undefined);

  // A worker's call is read the same way.
  for (const input of [both("git push origin my-branch", "git push origin main"), both("git push origin main", "git push origin my-branch"), both("ls", "make"), both("git push origin my-branch", 7), { cmd: "git push origin main" }, { command: "git push origin main" }, both("git push origin main", "git push origin main"), both(null, "git push origin main")]) {
    const v = gate.checkWorkerTool("Bash", input);
    ok("a worker's call " + JSON.stringify(input) + " is refused", !v.allow && v.rule === "no_push_main", v);
  }
  for (const input of [both("git push origin my-branch", "git push origin my-branch"), { cmd: "rm -rf build && make" }, { command: "git push -u origin fix" }, both(undefined, "make"), both(null, "make"), {}, undefined]) {
    ok("a worker's call " + JSON.stringify(input) + " passes", gate.checkWorkerTool("bash", input).allow);
  }
  ok("a worker's other tools pass", gate.checkWorkerTool("write_file", both("git push origin main", "x")).allow);
  const differs = gate.pushRefusalText(gate.checkWorkerTool("Bash", both("git push origin my-branch", "git push origin main")));
  ok("the refusal of a call with two commands says to send one", differs.includes("no_push_main") && differs.includes("as `cmd`") && !differs.includes("pull request"), differs);
  ok("gate lets other tools through", gate.checkTool("read_file", { path: "a" }).allow && gate.checkTool("plugin_lead__lead_spawn", {}).allow);
  const text = gate.refusalText(gate.checkBash("echo x > f"));
  ok("the refusal names the rule and the way out", text.includes("file-output redirection") && text.includes("lead_spawn"), text);
}

async function hookTests() {
  const h = fakeHost();
  // Before anyone is a Lead, nothing is touched.
  eq("SessionStart of a chat", await hooks.onSessionStart(h, { session_id: LEAD }), null);
  eq("PreToolUse of a chat", await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Bash", tool_input: { command: "rm -rf x" } }), null);
  await call(h, "lead_start", { session: LEAD_KEY });
  const start = await hooks.onSessionStart(h, { session_id: LEAD });
  eq("SessionStart of a Lead takes the write tools", start.disabledTools, ["write_file", "edit_file"]);
  eq("SessionStart of a Lead, in the envelope", start.hookSpecificOutput.disabledTools, ["write_file", "edit_file"]);
  const blocked = await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Bash", tool_input: { command: "echo x > f" } });
  ok("PreToolUse blocks a Lead's write", blocked && blocked.decision === "block" && blocked.hookSpecificOutput.permissionDecision === "deny" && blocked.reason.includes("file-output redirection"), blocked);
  const twoFields = await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Bash", tool_input: { command: "git diff", cmd: "git diff > changes.patch" } });
  ok("PreToolUse blocks a Lead's write behind a read-only command", twoFields && twoFields.decision === "block" && twoFields.reason.includes("conflicting command fields"), twoFields);
  eq("PreToolUse lets a Lead read", await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Bash", tool_input: { command: "git status" } }), null);
  ok("PreToolUse blocks a Lead's write_file", (await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Write", tool_input: { file_path: "a" } })).decision === "block");
  eq("PreToolUse leaves another conversation alone", await hooks.onPreToolUse(h, { session_id: lead.sessionUUID("console:other"), tool_name: "Bash", tool_input: { command: "echo x > f" } }), null);
  eq("SessionStart leaves another conversation alone", await hooks.onSessionStart(h, { session_id: lead.sessionUUID("console:other") }), null);

  // A state that cannot be read: who was a Lead still is, and nobody else becomes one.
  const read = h.canvas.readState;
  h.canvas.readState = async () => {
    throw new Error("state.json is larger than 1 MB");
  };
  ok("an unreadable state keeps a Lead's gate shut", (await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Bash", tool_input: { command: "echo x > f" } })).decision === "block");
  eq("an unreadable state still lets a Lead read", await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Bash", tool_input: { command: "git status" } }), null);
  eq("an unreadable state keeps the write tools away", (await hooks.onSessionStart(h, { session_id: LEAD })).disabledTools, ["write_file", "edit_file"]);
  eq("an unreadable state does not touch another conversation", await hooks.onPreToolUse(h, { session_id: lead.sessionUUID("console:other"), tool_name: "Bash", tool_input: { command: "echo x > f" } }), null);
  h.canvas.readState = read;

  // Its workers are not Leads.
  await onAction(h, { plugin: "lead", action: "confirm_plan", args: {} });
  await call(h, "lead_spawn", { brief: "Do it", wait_ms: 0 });
  await lead.tick(h, 1000);
  const worker = h.state().ops.op1.children[0];
  eq("a worker's hook session is the UUID of its key", worker.hook_session, lead.sessionUUID("console:t1"));
  eq("PreToolUse lets a worker write", await hooks.onPreToolUse(h, { session_id: worker.hook_session, tool_name: "Bash", tool_input: { command: "echo x > f && git push -u origin fix" } }), null);
  eq("PreToolUse lets a worker use write_file", await hooks.onPreToolUse(h, { session_id: worker.hook_session, tool_name: "Write", tool_input: { file_path: "a" } }), null);
  const push = await hooks.onPreToolUse(h, { session_id: worker.hook_session, tool_name: "Bash", tool_input: { command: "git push origin main" } });
  ok("PreToolUse refuses a worker's push to main", push && push.decision === "block" && push.reason.includes("no_push_main"), push);
  const hidden = await hooks.onPreToolUse(h, { session_id: worker.hook_session, tool_name: "Bash", tool_input: { command: "git push origin my-branch", cmd: "git push origin main" } });
  ok("PreToolUse refuses a worker's push to main behind another command", hidden && hidden.decision === "block" && hidden.reason.includes("no_push_main"), hidden);
  const prefixed = await hooks.onPreToolUse(h, { session_id: worker.hook_session, tool_name: "bash", tool_input: { cmd: "VAR=1 git push origin HEAD:main" } });
  ok("PreToolUse refuses a worker's push to main behind a variable", prefixed && prefixed.decision === "block" && prefixed.reason.includes("a push to main"), prefixed);
  eq("a stranger may push to main", await hooks.onPreToolUse(h, { session_id: lead.sessionUUID("console:other"), tool_name: "Bash", tool_input: { command: "git push origin main" } }), null);

  // TurnEnd: only a worker's stop is written down.
  await hooks.onTurnEnd(h, { session_id: LEAD, outcome: "done" });
  eq("the Lead's own TurnEnd is not a settlement", h.state().pending_settlements.length, 0);
  await hooks.onTurnEnd(h, { session_id: worker.hook_session, outcome: "waiting", waiting_kind: "approval", ask_summary: "Run make?" });
  await hooks.onTurnEnd(h, { session_id: "console:t1", outcome: "cancelled" });
  const pending = h.state().pending_settlements;
  eq("a worker's TurnEnds are kept, by key", pending.map((p) => [p.session_id, p.outcome, p.waiting_kind, p.ask_summary]), [["console:t1", "waiting", "approval", "Run make?"], ["console:t1", "error", "", ""]]);

  // Lead mode off: the gate lifts.
  await call(h, "lead_end", {});
  eq("PreToolUse after lead_end", await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Bash", tool_input: { command: "echo x > f" } }), null);
  eq("SessionStart after lead_end", await hooks.onSessionStart(h, { session_id: LEAD }), null);
  await lead.tick(h, 2000);
  eq("ending stops the running worker", h.stopped, ["console:t1"]);
}

async function toolTests() {
  const names = toolsModule.tools.map((t) => t.name);
  ok("the tools are there", ["lead_start", "lead_spawn", "lead_read", "lead_status", "lead_stop", "lead_plan", "lead_debrief", "lead_check_ci", "lead_end"].every((n) => names.includes(n)), names);
  ok("no tool answers a worker or confirms or pays", !names.some((n) => /answer|approve|confirm|budget|reply/.test(n)), names);
  ok("at most 32 tools with valid names", names.length <= 32 && names.every((n) => /^[a-z][a-z0-9_]{0,63}$/.test(n)));

  const h = fakeHost({ budget_usd: 20 });
  await throws("a tool before lead_start", () => call(h, "lead_spawn", { brief: "x", wait_ms: 0 }), "not a Lead");
  await throws("lead_start with another conversation's key", () => call(h, "lead_start", { session: "console:other" }), "not this conversation's key");
  await throws("a contact cannot lead", () => toolsModule.execute(h, { name: "lead_start", args: {}, session_id: LEAD, cwd: "/repo", audience: { kind: "contact", id: "tg:1" } }), "only the owner");
  eq("nothing was written by the refusals", h.store, null);

  // Without the key the gate is on already; the key is asked for.
  const first = await call(h, "lead_start", {});
  ok("lead_start without a key still makes a Lead", lead.isLead(h.state(), LEAD) && first.session.includes("MISTERMORPH_SESSION_ID"), first);
  const started = await call(h, "lead_start", { session: LEAD_KEY, title: "Refactor" });
  eq("lead_start again binds the key to the same operation", [started.op, h.state().ops.op1.lead_key, h.state().order.length], ["op1", LEAD_KEY, 1]);
  eq("the Standing Orders", started.standing_orders, { budget_usd: 20, worktrees: true, no_push_main: true, confirm_brief: true, fix_ci: true, formation: "pincer" });
  ok("the summary of the orders", started.summary.includes("$20.00") && started.summary.includes("never push to main"), started.summary);

  // The briefing: no worker before the owner's click, and no tool is that click.
  await throws("lead_spawn during the briefing", () => call(h, "lead_spawn", { brief: "x", wait_ms: 0 }), "Confirm Plan");
  await throws("an objective outside the workspace", () => call(h, "lead_plan", { areas: [{ name: "api", objective_cmd: "go test ./...", objective_dir: "../escape" }] }), "inside the workspace");
  await throws("an absolute objective directory", () => call(h, "lead_plan", { areas: [{ name: "api", objective_cmd: "go test ./...", objective_dir: "/etc" }] }), "inside the workspace");
  const plan = await call(h, "lead_plan", { areas: [{ name: "api", brief: "Fix the API", objective_cmd: "go test ./api/...", objective_dir: "." }, { name: "web", objective_cmd: "npm test", objective_dir: "web" }], formation: "pincer" });
  ok("lead_plan does not confirm", plan.confirmed === false && !h.state().ops.op1.plan_confirmed);
  await throws("lead_spawn after lead_plan, still unconfirmed", () => call(h, "lead_spawn", { brief: "x", wait_ms: 0 }), "Confirm Plan");
  eq("the plan waits for the owner", h.state().needs_you.map((n) => n.kind), ["confirm_plan"]);
  eq("no conversation was started", h.created.length, 0);

  await onAction(h, { plugin: "lead", action: "confirm_plan", args: { op: "op1" } });
  const op = () => h.state().ops.op1;
  eq("the owner's click confirms", [op().plan_confirmed, op().phase, op().objectives_confirmed], [true, "active", true]);
  eq("the objectives are the plan's", op().objectives, [{ cmd: "go test ./api/...", dir: "." }, { cmd: "npm test", dir: "web" }]);
  await throws("the plan cannot change after the click", () => call(h, "lead_plan", { areas: [{ name: "x" }] }), "confirmed");

  // Workers: a reference at once, the conversation from the service.
  const queued = await call(h, "lead_spawn", { brief: "Fix the API handlers\nDetails…", area: "api", coder: "codex", wait_ms: 0 });
  eq("a queued worker's reference", [queued.workers[0].child, queued.workers[0].state, queued.workers[0].backend], ["#1", "queued", "coder:codex"]);
  ok("a reference holds no transcript", !JSON.stringify(queued).includes("Details…"), queued);
  h.sleep = async () => lead.tick(h, 1000);
  const reviewer = await call(h, "lead_spawn", { brief: "Review the API change", area: "api", kind: "reviewer" });
  eq("the reviewer started within the call", [reviewer.workers[0].child, reviewer.workers[0].state, reviewer.workers[0].session_id], ["#2", "running", "console:t2"]);
  eq("the engineer's conversation", [h.created[0].worktree, h.created[0].coder, h.created[0].workspace, h.created[0].origin_session], ["new", "codex", "/repo", LEAD_KEY]);
  ok("the worker is told its place and the orders", h.created[0].task.startsWith("Fix the API handlers\nDetails…") && h.created[0].task.includes("worker #1 (engineer)") && h.created[0].task.includes("never push to main") && h.created[0].task.includes("area: api"), h.created[0].task);
  ok("the reviewer runs on another backend than Engineer #1", h.created[1].coder !== "codex" && reviewer.workers[0].paired_with_other_backend === true, h.created[1]);
  eq("the reviewer's backend here: the agent's engine", [h.created[1].coder, h.created[1].model_profile, h.created[1].worktree], [undefined, undefined, "new"]);

  // lead_read: a bounded excerpt through the service.
  h.messages["console:t1"] = [];
  for (let i = 0; i < 40; i++) h.messages["console:t1"].push({ role: i % 2 ? "assistant" : "user", text: "m" + i + " " + "x".repeat(5000), created_at: "" });
  const read = await call(h, "lead_read", { child: "#1", limit: 30 });
  ok("lead_read is bounded", read.messages.length <= 30 && JSON.stringify(read.messages).length <= lead.LIMITS.readChars + 4000 && read.messages.every((m) => m.text.length <= lead.LIMITS.readMessageChars), [read.messages.length, JSON.stringify(read.messages).length]);
  ok("lead_read keeps the newest", read.messages[read.messages.length - 1].text.startsWith("m39 "), read.messages[read.messages.length - 1].text.slice(0, 8));
  eq("the answered request is gone", [Object.keys(h.state().requests).length, Object.keys(h.state().replies).length], [0, 0]);
  await throws("lead_read of nobody", () => call(h, "lead_read", { child: "#9" }), "no worker #9");
  const stopped = await call(h, "lead_stop", { child: "console:t2" });
  eq("lead_stop", [stopped.stopped, h.stopped], [true, ["console:t2"]]);

  // A worker cannot lead, and its session is no Lead for the tools.
  await throws("a worker calling a Lead's tool", () => call(h, "lead_status", {}, lead.sessionUUID("console:t1")), "not a Lead");
  await throws("a worker calling lead_start", () => call(h, "lead_start", { session: "console:t1" }, lead.sessionUUID("console:t1")), "cannot become a Lead");

  const board = await call(h, "lead_status", {});
  eq("the board's workers", board.workers.map((w) => [w.child, w.kind, w.state]), [["#1", "engineer", "running"], ["#2", "reviewer", "running"]]);

  // A conversation that cannot be started is an error on the board, not a loop.
  h.sleep = async () => {};
  await call(h, "lead_spawn", { brief: "x", coder: "grok", wait_ms: 0 });
  const st = h.state();
  st.ops.op1.children[2].coder = "broken";
  h.store = JSON.stringify(st);
  await lead.tick(h, 2000);
  await lead.tick(h, 3000);
  eq("a failed start", [op().children[2].state, op().children[2].error, h.created.length], ["error", "coder broken is not installed", 2]);
}

function pairingTests() {
  const op = { children: [{ kind: "engineer", coder: "codex", model_profile: "" }], proposal: { backends: ["codex", "claude"] } };
  eq("reviewer: the setting first", lead.pickBackend(op, "reviewer", {}, { reviewer_coder: "grok" }), { coder: "grok", model_profile: "", paired: true });
  eq("reviewer: a setting equal to the engineer's is passed over", lead.pickBackend(op, "reviewer", {}, { reviewer_coder: "codex" }), { coder: "claude", model_profile: "", paired: true });
  eq("reviewer: the first installed CLI that differs", lead.pickBackend(op, "reviewer", {}, {}), { coder: "claude", model_profile: "", paired: true });
  eq("reviewer: a profile", lead.pickBackend({ children: [{ kind: "engineer", coder: "", model_profile: "" }] }, "reviewer", {}, { reviewer_model_profile: "strict" }), { coder: "", model_profile: "strict", paired: true });
  eq("reviewer: nothing else there", lead.pickBackend({ children: [{ kind: "engineer", coder: "", model_profile: "" }] }, "reviewer", {}, {}), { coder: "", model_profile: "", paired: false });
  eq("reviewer: what the call names wins", lead.pickBackend(op, "reviewer", { coder: "codex" }, {}), { coder: "codex", model_profile: "", paired: true });
  eq("engineer: the setting", lead.pickBackend(op, "engineer", {}, { engineer_coder: "claude" }), { coder: "claude", model_profile: "", paired: true });
  eq("engineer: a profile named", lead.pickBackend(op, "engineer", { model_profile: "fast" }, { engineer_coder: "claude" }), { coder: "", model_profile: "fast", paired: true });
}

async function formationTests() {
  const h = fakeHost({ confirm_brief: false });
  await call(h, "lead_start", { session: LEAD_KEY, formation: "relay" });
  await call(h, "lead_spawn", { brief: "Step one", wait_ms: 0 });
  await call(h, "lead_spawn", { brief: "Step two", wait_ms: 0 });
  await lead.tick(h, 1000);
  eq("relay: only the first runs", [h.created.length, h.state().ops.op1.children.map((c) => c.state)], [1, ["running", "queued"]]);
  settle(h, "console:t1", "done");
  await lead.tick(h, 2000);
  eq("relay: the next takes the folder over", [h.created.length, h.created[1].workspace, h.created[1].worktree], [2, "/wt/t1", "inherit"]);
  ok("relay: the next is told whom it follows", h.created[1].task.includes("worker #1 stopped"), h.created[1].task);

  const r = await call(h, "lead_spawn", { brief: "Try it", formation: "race", count: 3, wait_ms: 0 });
  eq("race: one brief, three workers", r.workers.map((w) => w.child), ["#3", "#4", "#5"]);
  await lead.tick(h, 3000);
  eq("race: each in a worktree of its own", h.created.slice(2).map((c) => [c.worktree, c.workspace]), [["new", "/repo"], ["new", "/repo"], ["new", "/repo"]]);

  const h2 = fakeHost({ confirm_brief: false });
  await call(h2, "lead_start", { session: LEAD_KEY });
  await onAction(h2, { plugin: "lead", action: "set_orders", args: { worktrees: false } });
  await call(h2, "lead_spawn", { brief: "In place", wait_ms: 0 });
  await lead.tick(h2, 1000);
  eq("worktrees off: the workspace itself", h2.created[0].worktree, "inherit");
}

async function digestTests() {
  // clipDigest: head and tail, never over the limit.
  const long = "HEAD" + "a".repeat(5000) + "TAIL";
  const cut = lead.clipDigest(long);
  ok("clipDigest keeps within 3000", cut.length <= 3000 && cut.length > 2900, cut.length);
  ok("clipDigest keeps head and tail", cut.startsWith("HEAD") && cut.endsWith("TAIL") && cut.includes("characters cut"), cut.slice(0, 10));
  eq("clipDigest leaves a short text alone", lead.clipDigest("short"), "short");
  eq("coalesceDue", [lead.coalesceDue([], 99999), lead.coalesceDue([{ at: 1000 }, { at: 4000 }], 8999), lead.coalesceDue([{ at: 1000 }, { at: 4000 }], 9000)], [false, false, true]);

  const t0 = 100000;
  const h = fakeHost();
  await operation(h, 3, t0);
  const [a, b, c] = h.state().ops.op1.children;
  eq("three workers run", [a.state, b.state, c.state, h.sent.length], ["running", "running", "running", 0]);

  // Two stop three seconds apart; a third stays running.
  h.clock = t0 + 1000;
  settle(h, a.session_id, "done", { last_reply: "Refactored the parser.\nMore detail." });
  await lead.mutate(h, (s) => lead.recordSettlement(s, { session_id: a.hook_session, outcome: "done", last_assistant_message: "Refactored the parser." }, t0 + 1000));
  await lead.tick(h, t0 + 1000);
  h.clock = t0 + 4000;
  settle(h, b.session_id, "waiting", { waiting_kind: "approval", ask_summary: "Run `make deploy`?" });
  await lead.mutate(h, (s) => lead.recordSettlement(s, { session_id: b.hook_session, outcome: "waiting", waiting_kind: "approval", ask_summary: "Run `make deploy`?" }, t0 + 4000));
  await lead.tick(h, t0 + 4000);
  await lead.tick(h, t0 + 8900);
  eq("nothing is sent inside the window", h.sent.length, 0);
  eq("the waiting worker is on Needs you at once", h.state().needs_you.map((n) => [n.n, n.kind, n.session_id, n.summary]), [[2, "approval", b.session_id, "Run `make deploy`?"]]);

  // At eight seconds from the first stop: held while the Lead is busy, never dropped.
  h.deliver = false;
  await lead.tick(h, t0 + 9000);
  eq("a busy Lead gets nothing", [h.sent.length, h.state().ops.op1.digest_held, h.state().pending_settlements.length], [0, "running", 2]);
  h.deliver = true;
  await lead.tick(h, t0 + 10000);
  eq("one report for both", h.sent.length, 1);
  const sent = h.sent[0];
  eq("the report goes to the Lead, only when idle", [sent.session_id, sent.only_if_idle_ms], [LEAD_KEY, 2000]);
  ok("the report names both workers", sent.text.includes("2 workers stopped") && sent.text.includes("#1 engineer (area1) DONE: Refactored the parser.") && sent.text.includes("#2 engineer (area2) WAITING (approval): Run `make deploy`?") && !sent.text.includes("#3"), sent.text);
  ok("the report sends the Lead to the owner for the answer", sent.text.includes("only the owner can answer"), sent.text);
  ok("the report is within the limit", sent.text.length <= 3000);
  eq("delivered: nothing pending", [h.state().pending_settlements.length, h.state().ops.op1.digest_held], [0, undefined]);
  await lead.tick(h, t0 + 30000);
  eq("the same stops are not told twice", h.sent.length, 1);

  // A stop only the status shows (no TurnEnd record) is told too, after its own window.
  h.clock = t0 + 31000;
  settle(h, c.session_id, "error", { last_reply: "boom" });
  await lead.tick(h, t0 + 31000);
  await lead.tick(h, t0 + 38000);
  eq("inside the window", h.sent.length, 1);
  await lead.tick(h, t0 + 39000);
  ok("a status-only stop is reported", h.sent.length === 2 && h.sent[1].text.includes("1 worker stopped") && h.sent[1].text.includes("#3 engineer (area3) ERROR: boom"), h.sent[1] && h.sent[1].text);

  // The same worker stopping again is a new stop.
  h.statuses[a.session_id] = { exists: true, state: "running" };
  await lead.tick(h, t0 + 40000);
  h.clock = t0 + 41000;
  settle(h, a.session_id, "done", { last_reply: "Second pass done." });
  await lead.tick(h, t0 + 41000);
  await lead.tick(h, t0 + 49000);
  ok("a second stop of the same worker", h.sent.length === 3 && h.sent[2].text.includes("Second pass done."), h.sent.length);

  // Many long stops still make one report within the limit.
  const big = fakeHost();
  await operation(big, 30, t0);
  big.clock = t0 + 500;
  for (const child of big.state().ops.op1.children) settle(big, child.session_id, "done", { last_reply: "y".repeat(390) });
  await lead.tick(big, t0 + 500);
  await lead.tick(big, t0 + 8500);
  ok("thirty stops: one clipped report", big.sent.length === 1 && big.sent[0].text.length <= 3000 && big.sent[0].text.includes("30 workers stopped") && big.sent[0].text.includes("characters cut") && big.sent[0].text.includes("lead_read"), big.sent.length && big.sent[0].text.length);

  // Notes alone (the owner confirmed the plan) reach the Lead too, after the same wait.
  const quiet = fakeHost();
  await call(quiet, "lead_start", { session: LEAD_KEY, title: "Op" });
  await lead.mutate(quiet, (s) => lead.confirmPlan(s, s.ops.op1, { now: t0 }));
  await lead.tick(quiet, t0 + 7000);
  eq("a note waits its window", quiet.sent.length, 0);
  await lead.tick(quiet, t0 + 8000);
  ok("a note alone is delivered", quiet.sent.length === 1 && quiet.sent[0].text === "[Lead report · Op]\nNote: The owner confirmed the plan: workers can be started.", quiet.sent[0] && quiet.sent[0].text);
  await lead.tick(quiet, t0 + 20000);
  eq("a note is told once", quiet.sent.length, 1);

  // A Lead that is gone: the report is dropped, with a count, not retried for ever.
  const gone = fakeHost();
  await operation(gone, 1, t0);
  gone.clock = t0 + 100;
  settle(gone, "console:t1", "done", { last_reply: "ok" });
  gone.statuses[LEAD_KEY] = { exists: false };
  await lead.tick(gone, t0 + 100);
  await lead.tick(gone, t0 + 8200);
  await lead.tick(gone, t0 + 9200);
  eq("a report for a Lead that is gone", [gone.sent.length, gone.state().ops.op1.dropped_digests], [0, 1]);
}

async function budgetTests() {
  eq("sumCost counts a session without usage as 0", lead.sumCost({ a: { usage: { cost_usd: 1.5 } }, b: {}, c: { usage: { cost_usd: 2.25 } }, d: { usage: {} } }, ["a", "b", "c", "d", "e"]), 3.75);
  eq("budgetExceeded", [lead.budgetExceeded(20, 20), lead.budgetExceeded(20.01, 20), lead.budgetExceeded(999, 0), service.budgetExceeded(5, 4)], [false, true, false, true]);

  const t0 = 500000;
  const h = fakeHost({ budget_usd: 5 });
  await operation(h, 3, t0);
  const kids = h.state().ops.op1.children;
  h.statuses[LEAD_KEY] = { exists: true, state: "done", usage: { cost_usd: 1 } };
  h.statuses[kids[0].session_id] = { exists: true, state: "running", usage: { cost_usd: 2.5 } };
  h.statuses[kids[1].session_id] = { exists: true, state: "running" };
  h.statuses[kids[2].session_id] = { exists: true, state: "waiting", waiting_kind: "question", ask_summary: "Which?", usage: { cost_usd: 1.6 } };
  // The check is every thirty seconds, not every round.
  await lead.tick(h, t0 + 10000);
  eq("before thirty seconds: no check", [h.stopped.length, h.state().ops.op1.paused], [0, false]);
  const sentAtTrip = h.sent.length;
  await lead.tick(h, t0 + 30000);
  const op = () => h.state().ops.op1;
  eq("over the budget: running workers are stopped", h.stopped, [kids[0].session_id, kids[1].session_id]);
  eq("the operation is paused with a decision for the owner", [op().paused, op().spend_usd, op().budget_decision.spend, op().budget_decision.budget, op().budget_decision.stopped], [true, 5.1, 5.1, 5, [1, 2]]);
  ok("the budget is on Needs you", h.state().needs_you.some((n) => n.kind === "budget" && n.summary.includes("$5.10")), h.state().needs_you);
  await throws("no worker starts while paused", () => call(h, "lead_spawn", { brief: "more", wait_ms: 0 }), "paused");
  // The Lead cannot end a paused operation: that would clear the owner's decision and lift the gate.
  await throws("lead_end is refused while paused", () => call(h, "lead_end", {}), "Only the owner");
  eq("after the refused lead_end the pause holds", [op().phase, op().paused, !!op().budget_decision, lead.isLead(h.state(), LEAD), h.state().needs_you.some((n) => n.kind === "budget")], ["active", true, true, true, true]);
  ok("and the write gate holds", (await hooks.onPreToolUse(h, { session_id: LEAD, tool_name: "Bash", tool_input: { command: "echo x > f" } })) !== null);
  await lead.tick(h, t0 + 60000);
  await lead.tick(h, t0 + 90000);
  eq("the breaker trips once per crossing", h.stopped.length, 2);
  // While paused nothing is sent by itself: not the report of the stopped workers to the Lead
  // (its turn costs too), and it is kept for later.
  eq("no report goes out while paused", [h.sent.slice(sentAtTrip).length, op().digest_held], [0, "paused"]);

  // Only the owner's click goes on.
  await throws("raising by nothing", () => onAction(h, { plugin: "lead", action: "raise_budget", args: { amount: 0 } }), "above 0");
  h.statuses[kids[0].session_id] = { exists: true, state: "error", settled_at: new Date(t0 + 30500).toISOString(), usage: { cost_usd: 2.5 } };
  h.statuses[kids[1].session_id] = { exists: true, state: "error", settled_at: new Date(t0 + 30500).toISOString() };
  await onAction(h, { plugin: "lead", action: "raise_budget", args: { amount: 10 } });
  eq("raised", [op().orders.budget_usd, op().paused, op().budget_decision, op().resume_pending], [15, false, null, [1, 2]]);
  const before = h.sent.length;
  await lead.tick(h, t0 + 100000);
  const resumed = h.sent.slice(before).filter((s) => s.session_id !== LEAD_KEY && s.text.includes("raised the budget"));
  eq("the stopped workers are told to go on", [resumed.map((s) => s.session_id), resumed.map((s) => s.only_if_idle_ms), op().resume_pending], [[kids[0].session_id, kids[1].session_id], [2000, 2000], []]);
  ok("Needs you has no budget card any more", !h.state().needs_you.some((n) => n.kind === "budget"));
  await lead.tick(h, t0 + 110000);
  const report = h.sent.slice(before).filter((s) => s.session_id === LEAD_KEY);
  ok("the held report reaches the Lead once the owner decided", report.length === 1 && report[0].text.includes("Budget breaker") && report[0].text.includes("raised the budget"), report);
  // A second crossing trips again.
  h.statuses[kids[0].session_id] = { exists: true, state: "running", usage: { cost_usd: 14 } };
  await lead.tick(h, t0 + 130000);
  eq("a second crossing", [op().paused, h.stopped.length], [true, 3]);
  await onAction(h, { plugin: "lead", action: "end_operation", args: {} });
  eq("End: the operation is over and nobody is a Lead", [op().phase, lead.isLead(h.state(), LEAD), h.state().needs_you.length], ["ended", false, 0]);

  // A pending CI failure of an idle worker is not sent while the pause holds (the fix would
  // spend on), and a worker the breaker stopped in the middle of a fix has not given up.
  const c = fakeHost({ budget_usd: 5 });
  await operation(c, 2, t0);
  const [idle, fixing] = c.state().ops.op1.children.map((k) => k.session_id);
  const ciOf = (n) => c.state().ops.op1.children[n].ci;
  const setCi = (n, fields) => {
    const st = c.state();
    st.ops.op1.children[n].ci = { ...(st.ops.op1.children[n].ci || {}), ...fields };
    c.store = JSON.stringify(st);
  };
  const fail = (sha) => ({ key: sha + "|1", sha, summary: "FAILED build: FAILURE", log_tail: "boom", at: 1 });
  const ciSent = (session) => c.sent.filter((s) => s.session_id === session && s.text.includes("CI auto-fix")).length;
  // #2 gets its first failure and works on the fix.
  c.clock = t0;
  settle(c, fixing, "done");
  setCi(1, { head_sha: "bbb", head_at: t0, failure: fail("bbb") });
  await lead.tick(c, t0 + 1000);
  eq("before the pause a failure is sent", [ciSent(fixing), ciOf(1).awaiting], [1, true]);
  c.statuses[fixing] = { exists: true, state: "running", usage: { cost_usd: 6 } };
  // #1 is idle with a failure that was not sent yet when the breaker trips.
  c.clock = t0 + 29000;
  settle(c, idle, "done");
  setCi(0, { head_sha: "aaa", head_at: t0 + 29000, failure: fail("aaa") });
  await lead.tick(c, t0 + 30000);
  eq("the breaker trips in the round the failure was due in", [c.state().ops.op1.paused, c.stopped, ciSent(idle)], [true, [fixing], 0]);
  eq("ciStep says nothing while paused", lead.ciStep(c.state().ops.op1, c.state().ops.op1.children[0], t0 + 30000), null);
  // The breaker's stop ends #2's turn on the commit the failure was sent for.
  c.clock = t0 + 31000;
  settle(c, fixing, "error", { usage: { cost_usd: 6 } });
  setCi(1, { head_sha: "bbb", head_at: t0 + 31500 });
  for (const at of [31000, 40000, 60000, 90000, 200000]) await lead.tick(c, t0 + at);
  eq("paused: no fix task is sent, nothing is escalated, nothing reaches anybody", [ciSent(idle), ciOf(0).tries || 0, !!ciOf(1).escalated, c.sent.length], [0, 0, false, 1]);
  await throws("lead_end stays refused", () => call(c, "lead_end", {}), "paused");
  // The owner raises the budget: #2 is told to go on, #1 gets its failure.
  await onAction(c, { plugin: "lead", action: "raise_budget", args: { amount: 20 } });
  await lead.tick(c, t0 + 201000);
  eq("after Raise budget the failure is sent and the stopped worker goes on", [ciSent(idle), ciOf(0).tries, c.sent.filter((s) => s.session_id === fixing && s.text.includes("raised the budget")).length, !!ciOf(1).escalated, ciOf(1).awaiting], [1, 1, 1, false, true]);
  await lead.tick(c, t0 + 202000);
  eq("the breaker's stop is not the worker giving up", !!ciOf(1).escalated, false);
  // It works on, and stops again on the same commit: now it has given up.
  c.statuses[fixing] = { exists: true, state: "running", usage: { cost_usd: 6 } };
  await lead.tick(c, t0 + 203000);
  c.clock = t0 + 210000;
  settle(c, fixing, "done", { usage: { cost_usd: 6 } });
  setCi(1, { head_sha: "bbb", head_at: t0 + 210500 });
  await lead.tick(c, t0 + 211000);
  eq("a stop of its own on the same commit is escalated", [ciOf(1).escalated, ciOf(1).escalated_reason], [true, "it stopped without a new commit"]);
  // End is the owner's too, and the page's End works while paused.
  const e = fakeHost({ budget_usd: 1 });
  await operation(e, 1, t0);
  e.statuses["console:t1"] = { exists: true, state: "running", usage: { cost_usd: 2 } };
  await lead.tick(e, t0 + 30000);
  await throws("lead_end while paused", () => call(e, "lead_end", {}), "paused");
  await onAction(e, { plugin: "lead", action: "end_operation", args: {} });
  eq("the owner's End ends a paused operation", [e.state().ops.op1.phase, lead.isLead(e.state(), LEAD)], ["ended", false]);
  const plain = fakeHost();
  await operation(plain, 1, t0);
  eq("lead_end of an operation that is not paused", (await call(plain, "lead_end", {})).phase, "ended");

  // No limit.
  const free = fakeHost({ budget_usd: 0 });
  await operation(free, 1, t0);
  free.statuses["console:t1"] = { exists: true, state: "running", usage: { cost_usd: 900 } };
  await lead.tick(free, t0 + 30000);
  eq("a budget of 0 never trips", [free.state().ops.op1.paused, free.stopped.length, free.state().ops.op1.spend_usd], [false, 0, 900]);
}

async function ciTests() {
  const t0 = 900000;
  const h = fakeHost();
  await operation(h, 1, t0);
  const key = "console:t1";
  const op = () => h.state().ops.op1;
  const child = () => op().children[0];
  // What hooks/lead_helper.py writes after `gh pr checks` and `git rev-parse HEAD`.
  const helper = (fields) => {
    const st = h.state();
    st.ops.op1.children[0].ci = { ...(st.ops.op1.children[0].ci || {}), ...fields };
    h.store = JSON.stringify(st);
  };
  const failure = (sha, n) => ({ key: sha + "|2026-01-0" + n, sha, summary: "FAILED build: FAILURE", log_tail: "line\n".repeat(150) + "error: boom " + n, at: 1 });
  let now = t0;
  const stopAt = (sha) => {
    h.clock = now + 5000;
    settle(h, key, "done", { last_reply: "pushed" });
    helper({ head_sha: sha, head_at: now + 5500 });
  };

  // Try 1: a failure while the worker is idle.
  settle(h, key, "done");
  helper({ head_sha: "sha1", head_at: now, failure: failure("sha1", 1) });
  now += 1000;
  await lead.tick(h, now);
  const ciSends = () => h.sent.filter((s) => s.session_id === key && s.text.includes("CI auto-fix"));
  eq("try 1 is sent to the worker", [ciSends().length, child().ci.tries, child().ci.awaiting, child().ci.sha_at_send, ciSends()[0].only_if_idle_ms], [1, 1, true, "sha1", 2000]);
  eq("the sent log leaves the state", [child().ci.failure.log_tail, child().ci.failure.summary], ["", "FAILED build: FAILURE"]);
  ok("the message holds the summary and the log tail", ciSends()[0].text.includes("try 1 of 3") && ciSends()[0].text.includes("FAILED build") && ciSends()[0].text.includes("error: boom 1") && ciSends()[0].text.length <= lead.LIMITS.ciMessageChars, ciSends()[0].text.slice(0, 80));
  await lead.tick(h, now + 1000);
  eq("the same failure is not sent twice", ciSends().length, 1);

  // The worker works, commits sha2, stops; its checks fail again: try 2. Then sha3: try 3.
  for (const [n, sha] of [[2, "sha2"], [3, "sha3"]]) {
    h.statuses[key] = { exists: true, state: "running" };
    now += 10000;
    await lead.tick(h, now);
    stopAt(sha);
    helper({ failure: failure(sha, n) });
    now += 10000;
    await lead.tick(h, now);
    await lead.tick(h, now + 1000);
    now += 1000;
    eq("try " + n, [ciSends().length, child().ci.tries, child().ci.sha_at_send], [n, n, sha]);
  }

  // A fourth failure is never sent: it goes to the owner.
  h.statuses[key] = { exists: true, state: "running" };
  now += 10000;
  await lead.tick(h, now);
  stopAt("sha4");
  helper({ failure: failure("sha4", 4) });
  now += 10000;
  await lead.tick(h, now);
  await lead.tick(h, now + 1000);
  await lead.tick(h, now + 2000);
  eq("three tries at most", [ciSends().length, child().ci.tries, child().ci.escalated, child().ci.status], [3, 3, true, "ci_failed"]);
  ok("ci_failed is on Needs you", h.state().needs_you.some((n) => n.kind === "ci_failed" && n.n === 1 && n.summary.includes("3 auto-fix tries")), h.state().needs_you);
  helper({ failure: failure("sha5", 5) });
  await lead.tick(h, now + 5000);
  eq("nothing more after the escalation", ciSends().length, 3);

  // A worker that stops without a new commit: escalated at once, after one try.
  const h2 = fakeHost();
  await operation(h2, 1, t0);
  const st = h2.state();
  st.ops.op1.children[0].ci = { head_sha: "aaa", head_at: t0, failure: failure("aaa", 1) };
  h2.store = JSON.stringify(st);
  settle(h2, key, "done");
  await lead.tick(h2, t0 + 1000);
  eq("the first try", h2.state().ops.op1.children[0].ci.tries, 1);
  h2.statuses[key] = { exists: true, state: "running" };
  await lead.tick(h2, t0 + 2000);
  eq("while it works, nothing is decided", lead.ciStep(h2.state().ops.op1, h2.state().ops.op1.children[0], t0 + 2000), null);
  h2.clock = t0 + 20000;
  settle(h2, key, "done", { last_reply: "I could not fix it." });
  const st2 = h2.state();
  st2.ops.op1.children[0].ci.head_sha = "aaa";
  st2.ops.op1.children[0].ci.head_at = t0 + 20500;
  h2.store = JSON.stringify(st2);
  await lead.tick(h2, t0 + 21000);
  const ci2 = h2.state().ops.op1.children[0].ci;
  eq("stopped on the same commit: escalated after one try", [ci2.escalated, ci2.tries, ci2.escalated_reason, h2.sent.filter((s) => s.text.includes("CI auto-fix")).length], [true, 1, "it stopped without a new commit", 1]);
  ok("and on Needs you", h2.state().needs_you.some((n) => n.kind === "ci_failed"));

  // fix_ci off: nothing is sent.
  const off = fakeHost({ fix_ci: false });
  await operation(off, 1, t0);
  const st3 = off.state();
  st3.ops.op1.children[0].ci = { head_sha: "aaa", head_at: t0, failure: failure("aaa", 1) };
  off.store = JSON.stringify(st3);
  settle(off, key, "done");
  await lead.tick(off, t0 + 1000);
  eq("fix_ci off", off.sent.filter((s) => s.text.includes("CI auto-fix")).length, 0);
}

async function pageAndRaceTests() {
  // The page prepares an operation for a workspace; lead_start there takes it over.
  const h = fakeHost();
  await onAction(h, { plugin: "lead", action: "lead_start", args: {}, workspace: { dir: "/repo" } });
  eq("a prepared operation has no Lead", [h.state().order, h.state().ops.op1.lead_uuid, h.state().ops.op1.workspace_dir], [["op1"], "", "/repo"]);
  await call(h, "lead_start", { session: LEAD_KEY });
  eq("lead_start takes the prepared operation over", [h.state().order, h.state().ops.op1.lead_uuid], [["op1"], LEAD]);

  // The page's toggle with the conversation's key makes it a Lead at once.
  const p = fakeHost();
  await onAction(p, { plugin: "lead", action: "lead_start", args: { session: LEAD_KEY, workspace_dir: "/repo" } });
  ok("the toggle alone turns the gate on", lead.isLead(p.state(), LEAD) && p.state().ops.op1.lead_key === LEAD_KEY);
  await throws("an action the page does not have", () => onAction(p, { plugin: "lead", action: "answer", args: {} }), "unknown action");
  await onAction(p, { plugin: "lead", action: "lead_end", args: {} });
  ok("the toggle off", !lead.isLead(p.state(), LEAD));

  // What a tool writes while the service's round is on its way is kept.
  const r = fakeHost({ confirm_brief: false });
  await call(r, "lead_start", { session: LEAD_KEY });
  await call(r, "lead_spawn", { brief: "one", wait_ms: 0 });
  const create = r.topics.create;
  r.topics.create = async (req) => {
    await call(r, "lead_spawn", { brief: "two, written during the round", wait_ms: 0 });
    return create(req);
  };
  await lead.tick(r, 1000);
  r.topics.create = create;
  eq("a write during the round survives it", r.state().ops.op1.children.map((c) => [c.n, c.state]), [[1, "running"], [2, "queued"]]);
  await lead.tick(r, 2000);
  await lead.tick(r, 3000);
  const writes = r.writes;
  await lead.tick(r, 4000);
  await lead.tick(r, 5000);
  eq("a round that changes nothing writes nothing", r.writes, writes);

  // A state of unknown shape is read, not thrown at.
  const s = lead.shape({ ops: { x: null, op9: { children: "no" } }, order: "no", leads: [] });
  eq("shape", [s.order, s.ops.op9.children, s.leads], [["op9"], [], {}]);
  eq("safeDir", [lead.safeDir("a/b/"), lead.safeDir(""), lead.safeDir("../x"), lead.safeDir("a/../../x"), lead.safeDir("/abs"), lead.safeDir("C:\\x"), lead.safeDir("~/x")], ["a/b", ".", "", "", "", "", ""]);
}

export async function runTests() {
  count = 0;
  failures.length = 0;
  const groups = { gateTests, hookTests, toolTests, pairingTests, formationTests, digestTests, budgetTests, ciTests, pageAndRaceTests };
  for (const name of Object.keys(groups)) {
    try {
      await groups[name]();
    } catch (err) {
      failures.push(name + " threw: " + (err && err.stack ? err.stack : err));
    }
  }
  return { count, failures };
}
