// @ts-check
// The Lead's write gate: what a shell command may be while its conversation is a Lead.
//
// The gate is an allowlist and fails closed. A command passes only when every part of it (each
// side of a pipe, each link of a `&&`, `||` or `;` chain) starts with a command known to only
// read, used in a form known to only read. Anything the gate cannot take apart (a command
// substitution, a subshell, a script block, a here-document, a redirection into a file) is
// refused, as is every command it does not know.
//
// The gate reads the words as the shell hands them to the command, not as they are typed: quotes
// are taken off, and a word the shell would turn into other words (a brace expansion, a pattern
// that can match an option's name) is refused where the words decide. An option is known in every
// spelling the command takes it in: abbreviated (`--outp`), with its value (`--output=f`, `-of`)
// and in a cluster of short options (`-uo`).
//
// A shell call's command is the one the tool runs: its `cmd`. A call that also carries a `command`
// saying something else is refused (`shellCommandOf`).
//
// Pure functions: no host, no state. hooks.js asks `checkTool` for the tool calls of a Lead and
// `checkWorkerTool` for those of a worker.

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

// Commands that only read unless one of these options is given. `values` are the command's short
// options that take a value: what follows one in a cluster (-k2o) is its value, not an option.
const READ_UNLESS = {
  find: { banned: ["-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls"], values: "" },
  sort: { banned: ["-o", "--output", "--compress-program"], values: "ktST" },
  date: { banned: ["-s", "--set"], values: "dfrI" },
  file: { banned: ["-C", "--compile"], values: "meFfP" },
  rg: { banned: ["--pre", "--hostname-bin"], values: "" },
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

/**
 * The banned option the arguments give, in any spelling the command reads it in:
 * - a long option whole, with `=value`, or shortened (GNU commands and git take any unambiguous
 *   beginning: `--outp=f` is `--output=f`), so every beginning of a banned name is banned;
 * - a short option alone, glued to its value (-ofile) or anywhere in a cluster (-uo), up to the
 *   first short option that takes a value;
 * - an option of several letters behind one dash (find's -delete), as written.
 */
function bannedOption(args, banned, values = "") {
  for (const arg of args) {
    if (!arg.startsWith("-") || arg === "-" || arg === "--") continue;
    const long = arg.startsWith("--");
    const name = long ? arg.split("=")[0] : arg;
    for (const option of banned) {
      if (option.startsWith("--")) {
        if (long && option.startsWith(name)) return option;
      } else if (option.length > 2) {
        if (arg === option) return option;
      } else if (!long) {
        for (const ch of arg.slice(1)) {
          if (ch === option[1]) return option;
          if (values.includes(ch)) break;
        }
      }
    }
  }
  return "";
}

// What the shell may make of a word before the command sees it.
const WILD = 1; // an unquoted pattern (* ? [) or variable: it may become other words, or several
const WILD_START = 2; // it begins with an unquoted pattern: a file's name it matches may begin with -

/** A word that may reach the command as an option the gate did not read. */
function mayBecomeOption(word, mark) {
  return !!(mark & WILD_START) || (!!(mark & WILD) && word.startsWith("-"));
}

const QUOTE_IT = " (quote it, or begin it with ./, so that it cannot turn into an option)";

/**
 * Takes a bash command apart into the words of each of its parts.
 * `marks` says of each word what the shell may still make of it (WILD, WILD_START).
 * @returns {{ segments: string[][], marks: number[][], error?: Verdict }}
 */
export function splitShell(command) {
  const text = String(command);
  /** @type {string[][]} */
  const segments = [[]];
  /** @type {number[][]} */
  const marks = [[]];
  /** @type {string | null} */
  let word = null;
  let mark = 0;
  let braces = false;
  /** @type {Verdict | null} */
  let late = null;
  const drop = () => {
    word = null;
    mark = 0;
    braces = false;
  };
  const push = () => {
    if (word !== null) {
      // An unquoted brace in a word is a brace expansion: `sort {-o,out} in` is `sort -o out in`.
      // Alone ({ } {}) it is none; a `{` or `}` alone is refused as a script block below.
      if (braces && word !== "{" && word !== "}" && word !== "{}" && !late) {
        late = no("unparseable", "a brace expansion in " + word + " (quote a brace that is meant as text)");
      }
      segments[segments.length - 1].push(word);
      marks[marks.length - 1].push(mark);
    }
    drop();
  };
  const cut = () => {
    push();
    segments.push([]);
    marks.push([]);
  };
  const fail = (rule, detail) => ({ segments, marks, error: no(rule, detail) });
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
      if (next === "'" || next === '"') return fail("unparseable", "a $'…' or $\"…\" quoted string");
      mark |= WILD;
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
      // The whole word after the operator is the target: `>&2` is descriptor 2, `>&2.txt` and
      // `>&out` are files.
      if (ch === "&" || (word !== null && !/^\d+$/.test(word))) push();
      else drop();
      let j = ch === "&" ? i + 2 : i + 1;
      if (text[j] === ">") return fail("file-output redirection", "an appending redirection (>>)");
      if (text[j] === "(") return fail("process substitution", "a >( … ) process substitution");
      const dup = ch === ">" && text[j] === "&";
      if (dup || text[j] === "|") j++;
      while (text[j] === " " || text[j] === "\t") j++;
      let target = "";
      while (j < text.length && !/[\s;|&<>()]/.test(text[j])) target += text[j++];
      const writesNoFile = target === "/dev/null" || (dup && /^(\d+-?|-)$/.test(target));
      if (!writesNoFile) return fail("file-output redirection", "a redirection into " + (target || "a file"));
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
    if (ch === "*" || ch === "?" || ch === "[") mark |= word === null || word === "" ? WILD | WILD_START : WILD;
    if (ch === "{" || ch === "}") braces = true;
    add(ch);
  }
  push();
  return late ? { segments, marks, error: late } : { segments, marks };
}

/** @returns {Verdict} */
function checkGit(args, marks = []) {
  for (let k = 0; k < args.length; k++) {
    if (mayBecomeOption(args[k], marks[k] || 0)) return no("non-read-only command", "git with the unquoted pattern " + args[k] + QUOTE_IT);
  }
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
  const banned = bannedOption(rest, GIT_BANNED_OPTIONS);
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
 * @param {number[]} [marks] what the shell may make of each word (splitShell)
 * @returns {Verdict}
 */
export function checkSegment(words, marks = []) {
  if (!words.length) return no("unparseable", "an empty command");
  const head = words[0];
  const args = words.slice(1);
  const argMarks = marks.slice(1);
  if (/^[A-Za-z_][A-Za-z0-9_]*=/.test(head)) return no("non-read-only command", "a variable assignment before the command");
  if (head === "{" || head === "}" || words.includes("{") || words.includes("}")) return no("script block", "a { … } script block");
  if (head === "$MISTERMORPH_BIN" || head === "${MISTERMORPH_BIN}" || head === "morph" || head === "mistermorph") return checkMorph(args);
  if (head.includes("/") || head.includes("$")) return no("non-read-only command", head + " (a command given by path or by variable)");
  if (head === "git") return checkGit(args, argMarks);
  if (head === "sed") return checkSed(args);
  if (head === "gh") return checkGh(args);
  if (head === "tee") return no("file-output redirection", "tee writes its input to a file");
  if (head === "uniq") {
    // uniq writes into its second operand. An operand is every argument that is no option: `-`
    // (the standard input) is one, and so is everything after `--`. A word the shell may turn
    // into several (a pattern, a variable) cannot be counted.
    if (argMarks.some((m) => m & WILD)) return no("file-output redirection", "uniq with a pattern or variable that may name an output file");
    const end = args.indexOf("--");
    const operands = args.filter((a, i) => (end >= 0 && i > end) || (a !== "--" && (a === "-" || !a.startsWith("-"))));
    return operands.length > 1 ? no("file-output redirection", "uniq with an output file") : ok;
  }
  if (Object.prototype.hasOwnProperty.call(READ_UNLESS, head)) {
    const spec = READ_UNLESS[head];
    const banned = bannedOption(args, spec.banned, spec.values);
    if (banned) return no("non-read-only command", head + " " + banned);
    const wild = args.find((a, i) => mayBecomeOption(a, argMarks[i] || 0));
    return wild === undefined ? ok : no("non-read-only command", head + " with the unquoted pattern " + wild + QUOTE_IT);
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
  const { segments, marks, error } = splitShell(command);
  if (error) return error;
  let any = false;
  for (let i = 0; i < segments.length; i++) {
    // The empty part after a closing `;` or newline is no command; any other empty part is refused.
    if (!segments[i].length && i === segments.length - 1) continue;
    any = true;
    const verdict = checkSegment(segments[i], marks[i]);
    if (!verdict.allow) return verdict;
  }
  return any ? ok : no("unparseable", "no command to read");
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
 * Takes a PowerShell command line apart into the words of each statement and pipeline part, as
 * PowerShell hands them on: quotes are taken off, so `"--output=f"` is the option it is for the
 * command that gets it. Anything that runs inside an argument is refused: a parenthesised
 * expression runs its command wherever it stands (`Write-Output (Remove-Item f)`).
 * @returns {{ parts: string[][], error?: Verdict }}
 */
export function splitPowerShell(command) {
  const text = String(command);
  /** @type {string[][]} */
  const parts = [[]];
  /** @type {string | null} */
  let word = null;
  const push = () => {
    if (word !== null) parts[parts.length - 1].push(word);
    word = null;
  };
  const fail = (rule, detail) => ({ parts, error: no(rule, detail) });
  // PowerShell reads the typographic quotes as quotes too; the gate does not guess which.
  if (/[\u2018-\u201f]/.test(text)) return fail("unparseable", "a typographic quote");
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (ch === "'" || ch === '"') {
      // Inside quotes the quote itself is written twice.
      let j = i + 1;
      let inner = "";
      for (; j < text.length; j++) {
        if (text[j] !== ch) inner += text[j];
        else if (text[j + 1] === ch) inner += text[j++];
        else break;
      }
      if (j >= text.length) return fail("unparseable", "an unclosed quote");
      word = (word === null ? "" : word) + inner;
      i = j;
      continue;
    }
    if (ch === "(" || ch === ")") return fail("subshell", "a ( … ) expression, which runs what is inside it");
    if (ch === "#" && word === null) {
      const end = text.indexOf("\n", i);
      if (end < 0) break;
      i = end - 1;
      continue;
    }
    if (ch === "|" || ch === ";" || ch === "\n") {
      push();
      parts.push([]);
      continue;
    }
    if (ch === " " || ch === "\t" || ch === "\r") {
      push();
      continue;
    }
    word = (word === null ? "" : word) + ch;
  }
  push();
  return { parts };
}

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
  const { parts, error } = splitPowerShell(text);
  if (error) return error;
  let any = false;
  for (const words of parts) {
    if (!words.length) continue;
    any = true;
    const head = words[0].toLowerCase();
    for (const word of words) {
      // A parameter's dash may be typed as an en dash, an em dash or a horizontal bar.
      const w = word.toLowerCase().replace(/^[\u2013\u2014\u2015]/, "-");
      if (PS_WRITERS.includes(w)) return no(w === "out-file" || w === "tee-object" || w === "tee" ? "file-output redirection" : "non-read-only command", word + " writes");
      if (/^-outf/.test(w)) return no("file-output redirection", word);
    }
    const args = words.slice(1);
    // Where PowerShell has no alias of the name (not on Windows), `sort` is the program.
    if (Object.prototype.hasOwnProperty.call(READ_UNLESS, head)) {
      const banned = bannedOption(args, READ_UNLESS[head].banned, READ_UNLESS[head].values);
      if (banned) return no("non-read-only command", head + " " + banned);
    }
    if (/^get-[a-z]+$/.test(head) || PS_READERS.has(head)) continue;
    let verdict = no("non-read-only command", words[0] + " is not on the Lead's list of read-only commands");
    if (head === "git") verdict = checkGit(args);
    else if (head === "morph" || head === "mistermorph" || head === "$env:mistermorph_bin") verdict = checkMorph(args);
    else if (head === "gh") verdict = checkGh(args);
    if (!verdict.allow) return verdict;
  }
  return any ? ok : no("unparseable", "no command to read");
}

// Tool names as hooks see them (Claude Code's spelling) and as the runtime names them.
const FILE_WRITERS = new Set(["write_file", "edit_file", "write", "edit", "multiedit", "notebookedit"]);

/** The tools a Lead is not offered at all. */
export const DISABLED_TOOLS = ["write_file", "edit_file"];

const FIELDS_DIFFER = "a shell call whose `command` and `cmd` differ";

/**
 * The command a shell tool call will run, out of the two fields it may come in.
 *
 * The tool runs `cmd` and nothing else; `command` is the name hooks know it by, filled in from
 * `cmd` when the call has none. A call may carry both, so `cmd` is the one read, and a call whose
 * two fields say different things is refused whatever each of them says: one of them is not what
 * will run. So is a `command` beside a `cmd` that is not text (that call runs nothing). Every
 * check of a shell call's command, the Lead's and a worker's, reads it through here.
 * @param {unknown} toolInput
 * @returns {{ command: string | undefined, conflict: string }} `conflict` is empty, or what is wrong with the pair.
 */
export function shellCommandOf(toolInput) {
  const input = /** @type {Record<string, unknown>} */ (toolInput && typeof toolInput === "object" ? toolInput : {});
  const { cmd, command } = input;
  if (typeof cmd === "string") {
    if (typeof command === "string" && command !== cmd) return { command: undefined, conflict: FIELDS_DIFFER };
    return { command: cmd, conflict: "" };
  }
  if (cmd !== undefined) {
    return { command: undefined, conflict: typeof command === "string" ? "a shell call whose `cmd` is not text beside a `command`" : "" };
  }
  return { command: typeof command === "string" ? command : undefined, conflict: "" };
}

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
  const { command, conflict } = shellCommandOf(toolInput);
  if (conflict) return no("conflicting command fields", conflict + " (send the command once, as `cmd`)");
  return name === "bash" ? checkBash(/** @type {string} */ (command)) : checkPowerShell(/** @type {string} */ (command));
}

/**
 * A tool call of a worker held to Standing Order `no_push_main`: the push rule on the command the
 * call will run. A call whose `command` and `cmd` differ is refused, as it is for a Lead.
 * @param {string} toolName
 * @param {Record<string, unknown> | undefined} toolInput
 * @returns {Verdict}
 */
export function checkWorkerTool(toolName, toolInput) {
  const name = String(toolName || "").toLowerCase();
  if (name !== "bash" && name !== "powershell") return ok;
  const { command, conflict } = shellCommandOf(toolInput);
  if (conflict) return no("no_push_main", conflict);
  return checkWorkerPush(command);
}

/**
 * Standing Order `no_push_main`, for a worker: a `git push` that names main or master as its
 * destination, pushes every branch, or forces, is refused. A push of the worker's own branch
 * passes. (A bare `git push` goes where the checked-out branch goes; a worker's worktree is not
 * on main.) Variables set in front of the command (`VAR=1 git push …`) are stepped over.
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
    let git = 0;
    while (git < words.length && /^[A-Za-z_][A-Za-z0-9_]*\+?=/.test(words[git])) git++;
    if (words[git] !== "git") continue;
    let push = git + 1;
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
  if (verdict.detail.startsWith("a shell call whose ")) {
    return (
      "Lead Standing Order no_push_main: " + verdict.detail +
      " is refused, because it cannot be told which of the two would run. Send the command once, as `cmd`."
    );
  }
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
