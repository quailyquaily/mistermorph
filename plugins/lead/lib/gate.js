// @ts-check
// The Lead's write gate: what a shell command may be while its conversation is a Lead.
//
// The gate is an allowlist and fails closed. A command passes only when every part of it (each
// side of a pipe, each link of a `&&`, `||` or `;` chain) starts with a command known to only
// read, used in a form known to only read. Anything the gate cannot take apart (a command
// substitution, a subshell, a script block, a here-document, a redirection into a file) is
// refused, as is every command it does not know.
//
// Pure functions: no host, no state. hooks.js asks `checkTool` for the tool calls of a Lead.

/** @typedef {{ allow: boolean, rule: string, detail: string }} Verdict */

const ok = { allow: true, rule: "", detail: "" };

/** @returns {Verdict} */
function no(rule, detail) {
  return { allow: false, rule, detail };
}

// Commands that only read, whatever their arguments.
const READ_ONLY = new Set([
  "ls", "cat", "head", "tail", "grep", "egrep", "fgrep", "wc", "stat", "pwd", "ps", "echo", "printf",
  "jq", "cut", "tr", "nl", "basename", "dirname", "realpath", "readlink", "du", "df", "which",
  "whoami", "uname", "id", "true", "false", "test", "[", "diff", "cmp", "column", "sleep", "cd",
]);

// Commands that only read unless one of these options is given.
const READ_UNLESS = {
  find: ["-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls"],
  sort: ["-o", "--output", "--compress-program"],
  date: ["-s", "--set"],
  file: ["-C", "--compile"],
  rg: ["--pre"],
};

const GIT_READ = new Set([
  "log", "status", "diff", "show", "blame", "rev-parse", "ls-files", "grep", "rev-list", "describe",
  "shortlog", "ls-tree", "cat-file", "merge-base", "name-rev",
]);
// Git subcommands that list only in these forms.
const GIT_LISTING = {
  branch: ["-a", "-r", "-v", "-vv", "--all", "--remotes", "--list", "--show-current", "--verbose"],
  tag: ["-l", "--list", "-n"],
  remote: ["-v", "--verbose"],
};
const GIT_BANNED_OPTIONS = ["--output", "-O", "--open-files-in-pager", "--ext-diff"];

const GH_READ = {
  pr: ["view", "checks", "status", "list", "diff"],
  issue: ["view", "list", "status"],
  run: ["view", "list"],
  repo: ["view"],
};

const MORPH_READ = {
  topic: ["status", "read"],
};

/** An option given as `--name`, `--name=value` or (for a short one) glued to its value. */
function hasOption(args, options) {
  for (const arg of args) {
    for (const option of options) {
      if (arg === option) return option;
      if (option.startsWith("--") && arg.startsWith(option + "=")) return option;
      // A short option may be glued to its value (-ofile) or sit in a cluster (-uo).
      if (option.length === 2 && !arg.startsWith("--") && new RegExp("^-[a-z]*" + option[1]).test(arg)) return option;
    }
  }
  return "";
}

/**
 * Takes a bash command apart into the words of each of its parts.
 * @returns {{ segments: string[][], error?: Verdict }}
 */
export function splitShell(command) {
  const text = String(command);
  /** @type {string[][]} */
  const segments = [[]];
  /** @type {string | null} */
  let word = null;
  const push = () => {
    if (word !== null) segments[segments.length - 1].push(word);
    word = null;
  };
  const cut = () => {
    push();
    segments.push([]);
  };
  const fail = (rule, detail) => ({ segments, error: no(rule, detail) });
  const add = (ch) => {
    word = (word === null ? "" : word) + ch;
  };

  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    const next = text[i + 1];
    if (ch === "\\") {
      if (next === "\n") i++;
      else if (next !== undefined) {
        add(next);
        i++;
      }
      continue;
    }
    if (ch === "'") {
      const end = text.indexOf("'", i + 1);
      if (end < 0) return fail("unparseable", "an unclosed quote");
      add(text.slice(i + 1, end));
      i = end;
      continue;
    }
    if (ch === '"') {
      let j = i + 1;
      add("");
      for (; j < text.length && text[j] !== '"'; j++) {
        if (text[j] === "`" || (text[j] === "$" && text[j + 1] === "(")) return fail("command substitution", "a command substitution inside quotes");
        if (text[j] === "\\" && j + 1 < text.length) j++;
        add(text[j]);
      }
      if (j >= text.length) return fail("unparseable", "an unclosed quote");
      i = j;
      continue;
    }
    if (ch === "`") return fail("command substitution", "a backtick command substitution");
    if (ch === "$") {
      if (next === "(") return fail("command substitution", "a $( … ) command substitution");
      if (next === "{") {
        const end = text.indexOf("}", i);
        const name = end < 0 ? "" : text.slice(i + 2, end);
        if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) return fail("unparseable", "a parameter expansion that is more than a variable's name");
        add(text.slice(i, end + 1));
        i = end;
        continue;
      }
      add(ch);
      continue;
    }
    if (ch === "#" && word === null) {
      const end = text.indexOf("\n", i);
      if (end < 0) break;
      i = end - 1;
      continue;
    }
    if (ch === ">" || (ch === "&" && next === ">")) {
      // The only redirections that write no file: onto another descriptor, and into /dev/null.
      if (ch === "&" || (word !== null && !/^\d+$/.test(word))) push();
      else word = null;
      let j = ch === "&" ? i + 2 : i + 1;
      if (text[j] === ">") return fail("file-output redirection", "an appending redirection (>>)");
      if (ch === ">" && text[j] === "&" && /\d/.test(text[j + 1] || "")) {
        j += 1;
        while (/\d/.test(text[j + 1] || "")) j++;
        i = j;
        continue;
      }
      if (text[j] === "(") return fail("process substitution", "a >( … ) process substitution");
      if (text[j] === "|") j++;
      while (text[j] === " " || text[j] === "\t") j++;
      let target = "";
      while (j < text.length && !/[\s;|&<>()]/.test(text[j])) target += text[j++];
      if (target !== "/dev/null") return fail("file-output redirection", "a redirection into " + (target || "a file"));
      i = j - 1;
      continue;
    }
    if (ch === "<") {
      if (next === "(") return fail("process substitution", "a <( … ) process substitution");
      if (next === "<") return fail("here-document", "a here-document or here-string");
      push();
      continue;
    }
    if (ch === "|") {
      if (next === "|" || next === "&") i++;
      cut();
      continue;
    }
    if (ch === "&") {
      if (next !== "&") return fail("background job", "a command sent to the background with &");
      i++;
      cut();
      continue;
    }
    if (ch === ";" || ch === "\n") {
      cut();
      continue;
    }
    if (ch === "(" || ch === ")") return fail("subshell", "a subshell");
    if (ch === " " || ch === "\t" || ch === "\r") {
      push();
      continue;
    }
    add(ch);
  }
  push();
  return { segments };
}

/** @returns {Verdict} */
function checkGit(args) {
  let i = 0;
  // Options before the subcommand: only those that say where the repository is.
  for (; i < args.length && args[i].startsWith("-"); i++) {
    const arg = args[i];
    if (arg === "-C") i++;
    else if (arg === "--no-pager" || arg === "-P" || arg === "--no-optional-locks" || arg.startsWith("--git-dir=") || arg.startsWith("--work-tree=")) continue;
    else return no("non-read-only command", "git " + arg + " (an option that can run a program)");
  }
  const sub = args[i] || "";
  const rest = args.slice(i + 1);
  const banned = hasOption(rest, GIT_BANNED_OPTIONS);
  if (banned) return no("non-read-only command", "git " + sub + " " + banned);
  if (GIT_READ.has(sub)) return ok;
  if (sub === "worktree" || sub === "stash") {
    return rest[0] === "list" ? ok : no("non-read-only command", "git " + sub + " " + (rest[0] || "") + " (only `list` reads)");
  }
  if (sub === "remote" && rest[0] === "get-url") return ok;
  const listing = GIT_LISTING[sub];
  if (listing) {
    for (const arg of rest) {
      if (!listing.includes(arg)) return no("non-read-only command", "git " + sub + " " + arg + " (only the listing forms read)");
    }
    return ok;
  }
  return no("non-read-only command", "git " + (sub || "(no subcommand)"));
}

/** @returns {Verdict} */
function checkSed(args) {
  let scripts = 0;
  let files = 0;
  for (let i = 0; i < args.length; i++) {
    const arg = args[i];
    if (arg === "--in-place" || arg.startsWith("--in-place=") || /^-[a-zA-Z]*i/.test(arg)) return no("sed -i", "sed editing a file in place");
    if (["-n", "-E", "-r", "-s", "-u", "-z", "--quiet", "--silent", "--regexp-extended"].includes(arg)) continue;
    let script = arg;
    if (arg === "-e" || arg === "--expression") script = args[++i] || "";
    else if (arg.startsWith("-")) return no("non-read-only command", "sed " + arg);
    else if (scripts > 0) {
      files++;
      continue;
    }
    scripts++;
    // One address-and-print command, or one substitution without the flags that write or run.
    const address = /^(\d+|\$|\/[^/]*\/)?(,(\d+|\$|\+\d+|\/[^/]*\/))?!?[pdq=]$/;
    const substitution = /^s([^A-Za-z0-9\s\\])(?:(?!\1).)*\1(?:(?!\1).)*\1[gIp0-9]*$/;
    if (!address.test(script) && !substitution.test(script)) return no("non-read-only command", "a sed script the gate cannot prove read-only");
  }
  return scripts > 0 ? ok : no("non-read-only command", "sed without a script");
}

/** @returns {Verdict} */
function checkMorph(args) {
  if (args[0] !== "plugins") return no("non-read-only command", "morph " + (args[0] || ""));
  if (args[1] === "list" || args[1] === "validate" || args[1] === "field") return ok;
  if (args[1] === "topic" && MORPH_READ.topic.includes(args[2])) return ok;
  return no("non-read-only command", "morph plugins " + args.slice(1, 3).join(" ") + " (only `topic status` and `topic read` are queries)");
}

/** @returns {Verdict} */
function checkGh(args) {
  const forms = GH_READ[args[0]];
  if (forms && forms.includes(args[1])) return ok;
  return no("non-read-only command", "gh " + args.slice(0, 2).join(" "));
}

/**
 * One part of a command line: its first word must be a command that only reads.
 * @param {string[]} words
 * @returns {Verdict}
 */
export function checkSegment(words) {
  if (!words.length) return no("unparseable", "an empty command");
  const head = words[0];
  const args = words.slice(1);
  if (/^[A-Za-z_][A-Za-z0-9_]*=/.test(head)) return no("non-read-only command", "a variable assignment before the command");
  if (head === "{" || head === "}" || words.includes("{") || words.includes("}")) return no("script block", "a { … } script block");
  if (head === "$MISTERMORPH_BIN" || head === "${MISTERMORPH_BIN}" || head === "morph" || head === "mistermorph") return checkMorph(args);
  if (head.includes("/") || head.includes("$")) return no("non-read-only command", head + " (a command given by path or by variable)");
  if (head === "git") return checkGit(args);
  if (head === "sed") return checkSed(args);
  if (head === "gh") return checkGh(args);
  if (head === "tee") return no("file-output redirection", "tee writes its input to a file");
  if (head === "uniq") {
    return args.filter((a) => !a.startsWith("-")).length > 1 ? no("file-output redirection", "uniq with an output file") : ok;
  }
  if (Object.prototype.hasOwnProperty.call(READ_UNLESS, head)) {
    const banned = hasOption(args, READ_UNLESS[head]);
    return banned ? no("non-read-only command", head + " " + banned) : ok;
  }
  if (READ_ONLY.has(head)) return ok;
  if ((head === "perl" || head === "ruby") && args.some((a) => /^-[a-zA-Z]*i/.test(a))) return no("in-place edit", head + " -i editing a file in place");
  return no("non-read-only command", head + " is not on the Lead's list of read-only commands");
}

/**
 * A bash command line.
 * @returns {Verdict}
 */
export function checkBash(command) {
  if (typeof command !== "string" || !command.trim()) return no("unparseable", "no command to read");
  const { segments, error } = splitShell(command);
  if (error) return error;
  const parts = segments.filter((words, i) => words.length > 0 || i < segments.length - 1);
  if (!parts.length) return no("unparseable", "no command to read");
  for (const words of parts) {
    const verdict = checkSegment(words);
    if (!verdict.allow) return verdict;
  }
  return ok;
}

const PS_WRITERS = [
  "out-file", "set-content", "add-content", "clear-content", "new-item", "remove-item", "move-item", "copy-item",
  "rename-item", "set-item", "set-itemproperty", "tee-object", "tee", "invoke-expression", "iex", "start-process",
  "invoke-command", "icm", "export-csv", "export-clixml", "ni", "rm", "del", "mv", "cp", "ren", "sc", "ac",
];
const PS_READERS = new Set([
  "select-string", "select-object", "sort-object", "measure-object", "format-table", "format-list", "out-string",
  "test-path", "resolve-path", "split-path", "join-path", "write-output", "gc", "gci", "ls", "dir", "cat", "type",
  "pwd", "echo", "select", "sort", "sls", "measure", "ft", "fl", "cd", "set-location",
]);

/**
 * A PowerShell command line: the same rule with PowerShell's words.
 * @returns {Verdict}
 */
export function checkPowerShell(command) {
  if (typeof command !== "string" || !command.trim()) return no("unparseable", "no command to read");
  const text = command;
  if (text.includes(">")) return no("file-output redirection", "a redirection (>)");
  if (text.includes("$(") || text.includes("@(")) return no("subshell", "a $( … ) subexpression");
  if (text.includes("{") || text.includes("}")) return no("script block", "a { … } script block");
  if (text.includes("`")) return no("unparseable", "a backtick escape");
  if (text.includes("&")) return no("non-read-only command", "the call operator &");
  for (const part of text.split(/[|;\n]/)) {
    const words = part.trim().split(/\s+/).filter(Boolean);
    if (!words.length) continue;
    const head = words[0].replace(/^["']|["']$/g, "").toLowerCase();
    for (const word of words) {
      const w = word.toLowerCase();
      if (PS_WRITERS.includes(w)) return no(w === "out-file" || w === "tee-object" || w === "tee" ? "file-output redirection" : "non-read-only command", word + " writes");
      if (w === "-outfile") return no("file-output redirection", word);
    }
    if (/^get-[a-z]+$/.test(head) || PS_READERS.has(head)) continue;
    if (head === "git") {
      const verdict = checkGit(words.slice(1));
      if (!verdict.allow) return verdict;
      continue;
    }
    if (head === "morph" || head === "mistermorph" || head === "$env:mistermorph_bin") {
      const verdict = checkMorph(words.slice(1));
      if (!verdict.allow) return verdict;
      continue;
    }
    if (head === "gh") {
      const verdict = checkGh(words.slice(1));
      if (!verdict.allow) return verdict;
      continue;
    }
    return no("non-read-only command", words[0] + " is not on the Lead's list of read-only commands");
  }
  return ok;
}

// Tool names as hooks see them (Claude Code's spelling) and as the runtime names them.
const FILE_WRITERS = new Set(["write_file", "edit_file", "write", "edit", "multiedit", "notebookedit"]);

/** The tools a Lead is not offered at all. */
export const DISABLED_TOOLS = ["write_file", "edit_file"];

/**
 * A tool call of a Lead conversation.
 * @param {string} toolName
 * @param {Record<string, unknown> | undefined} toolInput
 * @returns {Verdict}
 */
export function checkTool(toolName, toolInput) {
  const name = String(toolName || "").toLowerCase();
  if (FILE_WRITERS.has(name)) return no("file-writing tool", toolName + " writes a file");
  if (name !== "bash" && name !== "powershell") return ok;
  const input = toolInput && typeof toolInput === "object" ? toolInput : {};
  const command = typeof input.command === "string" ? input.command : input.cmd;
  return name === "bash" ? checkBash(/** @type {string} */ (command)) : checkPowerShell(/** @type {string} */ (command));
}

/**
 * Standing Order `no_push_main`, for a worker: a `git push` that names main or master as its
 * destination, pushes every branch, or forces, is refused. A push of the worker's own branch
 * passes. (A bare `git push` goes where the checked-out branch goes; a worker's worktree is not
 * on main.)
 * @returns {Verdict}
 */
export function checkWorkerPush(command) {
  if (typeof command !== "string") return ok;
  // The words of each part, with quotes read as the shell reads them; a command line the gate's
  // reader cannot take apart is split at its separators and spaces instead.
  const read = splitShell(command);
  const parts = read.error
    ? command.split(/[;&|\n]+/).map((part) => {
        const words = part.trim().split(/\s+/).map((w) => w.replace(/^["']|["']$/g, "")).filter(Boolean);
        return words.slice(Math.max(0, words.indexOf("git")));
      })
    : read.segments;
  for (const words of parts) {
    if (words[0] !== "git") continue;
    let push = 1;
    while (push < words.length && words[push].startsWith("-")) push += words[push] === "-C" || words[push] === "-c" ? 2 : 1;
    if (words[push] !== "push") continue;
    const args = words.slice(push + 1);
    for (const arg of args) {
      if (arg === "--mirror" || arg === "--all") return no("no_push_main", "git push " + arg + " pushes main too");
      if (arg === "-f" || arg === "--force" || arg.startsWith("--force-with-lease") || arg.startsWith("--force-if-includes")) return no("no_push_main", "a forced push");
    }
    // After the remote, each argument is a refspec: [+]<source>[:<destination>].
    for (const spec of args.filter((a) => !a.startsWith("-")).slice(1)) {
      const dst = (spec.includes(":") ? spec.slice(spec.indexOf(":") + 1) : spec).replace(/^\+/, "").replace(/^refs\/heads\//, "");
      if (dst === "main" || dst === "master") return no("no_push_main", "a push to " + dst);
    }
  }
  return ok;
}

/** What a worker's model is told when its push is refused. */
export function pushRefusalText(verdict) {
  return (
    "Lead Standing Order no_push_main: " + verdict.detail +
    " is refused. Push your own branch (git push -u origin <your-branch>) and open a pull request instead."
  );
}

/** What the Lead's model is told when the gate refuses a call. */
export function refusalText(verdict) {
  return (
    "Lead mode write gate (" + verdict.rule + "): " + verdict.detail +
    ". A Lead reads and coordinates but never changes a file itself: only read-only inspection commands and " +
    "`morph plugins topic status|read` pass. Delegate the change to a worker with plugin_lead__lead_spawn."
  );
}
