// @ts-check
// The board's model: every change to a board goes through this module, whoever makes it — the
// background service (service.js), the model's tools (tools.js) or the Console page's actions
// (canvas/actions.js).
//
// One store: the Canvas state (`host.canvas`, <MORPH_PLUGIN_DATA>/state.json). The three modules
// run in three runtimes whose `host.storage` files differ, so the Canvas state is the only place
// all of them, and the page, read. Nothing here keeps a copy between calls: each change reads the
// state, changes it and writes it whole, and the last complete write wins.
//
// A moejs module can neither write a file in a workspace nor run a program, so that work is left
// in `outbox` for scripts/board.sh, which answers by adding `inbox_*` keys to the state
// (drainInbox reads them).

export const COLUMNS = ["todo", "doing", "review", "done"];
/** How long a finished session must stay settled before its card moves to review. */
export const SETTLE_MS = 4000;
export const DEFAULT_PARALLEL = 3;
export const MAX_PARALLEL = 12;
/** A start the service never finished (the runtime stopped in the middle) is given up after this. */
export const START_TIMEOUT_MS = 120000;
/** state.json may hold 1 MB; the board stops short of it. */
export const MAX_STATE_BYTES = 950000;
export const TOOL_NAMES = [
  "plugin_board__board_list",
  "plugin_board__board_show",
  "plugin_board__board_add_card",
  "plugin_board__board_move_card",
  "plugin_board__board_send_followup",
];
/** The fields of a card that .mistermorph/boards.json shares; everything else stays on this machine. */
export const SHARED_CARD_FIELDS = ["id", "title", "body", "column", "order", "coder", "model_profile", "created_at", "updated_at"];

const MAX = { name: 80, title: 200, body: 8000, reply: 1500, ask: 600, error: 600, history: 12, boards: 24, cards: 400, dir: 1024, short: 120, repo: 200, dismissed: 500 };
const ISSUE_PROVIDERS = ["gh", "tea"];

// ---------------------------------------------------------------------------------------------
// Small helpers

function str(value, max) {
  const text = typeof value === "string" ? value : value === null || value === undefined ? "" : String(value);
  return max && text.length > max ? text.slice(0, max) : text;
}

function trimmed(value, max) {
  return str(str(value).trim(), max);
}

function num(value, fallback) {
  const n = Number(value);
  return Number.isFinite(n) ? n : fallback;
}

function isObject(value) {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function iso(ms) {
  return new Date(ms).toISOString();
}

function cleanDir(value) {
  let dir = trimmed(value, MAX.dir);
  while (dir.length > 1 && dir.endsWith("/")) dir = dir.slice(0, -1);
  return dir;
}

function clampParallel(value, fallback) {
  const n = Math.floor(num(value, fallback));
  return Math.min(MAX_PARALLEL, Math.max(0, n));
}

export function utf8Length(text) {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code < 0x80) bytes += 1;
    else if (code < 0x800) bytes += 2;
    else if (code >= 0xd800 && code < 0xdc00 && i + 1 < text.length) {
      bytes += 4;
      i++;
    } else bytes += 3;
  }
  return bytes;
}

export function errorText(err) {
  const text = err && typeof err === "object" && "message" in err ? String(err.message) : String(err);
  return str(text.trim() || "failed", MAX.error);
}

// ---------------------------------------------------------------------------------------------
// Shape

function emptyState() {
  return { version: 1, boards: [], outbox: { order: "", jobs: {} }, service: { error: "" } };
}

/**
 * The issue a card came from. An issue is one of a repository: `provider`, `repo` and `number`
 * together name it, and all three are written down when the card is imported and never follow the
 * board's workspace or settings afterwards. `repo` is the repository that was listed, by name
 * (owner/name, or host/owner/name): the script says which, also for a board that names none and
 * reads its workspace's own (scripts/board.sh, workspace_repo).
 *
 * "" is an issue of no known repository, which state of before that rule can hold: see
 * bindLegacyIssue. It is the same as no other issue, and it is never closed.
 */
function normalizeIssue(raw) {
  if (!isObject(raw) || !ISSUE_PROVIDERS.includes(raw.provider) || !(num(raw.number, 0) > 0)) return null;
  return {
    provider: raw.provider,
    number: Math.floor(num(raw.number, 0)),
    repo: typeof raw.repo === "string" ? trimmed(raw.repo, MAX.repo) : null,
    url: str(raw.url, 500),
    closed: raw.closed === true,
    close_failed: raw.close_failed === true,
    close_error: str(raw.close_error, MAX.error),
  };
}

/** Whether two issues are the same one. Owner and repository names do not differ by case. */
function sameIssue(a, b) {
  if (!a.repo || !b.repo) return false;
  return a.provider === b.provider && a.number === b.number && a.repo.toLowerCase() === b.repo.toLowerCase();
}

/** An issue whose card the owner deleted: the same three that name a card's issue. */
function normalizeDismissed(raw) {
  if (!isObject(raw) || !ISSUE_PROVIDERS.includes(raw.provider) || typeof raw.repo !== "string" || !(num(raw.number, 0) > 0)) return null;
  return { provider: raw.provider, repo: trimmed(raw.repo, MAX.repo), number: Math.floor(num(raw.number, 0)) };
}

/**
 * The repository an issue's own link names: https://host/owner/name/issues/7 is of owner/name
 * (for gh away from github.com of host/owner/name, as the script names it). "" when the link is
 * not one of this issue.
 */
function repoOfIssueUrl(issue) {
  const m = /^https?:\/\/([^\/?#]+)\/(?:[^?#]*\/)?([A-Za-z0-9._-]+)\/([A-Za-z0-9._-]+)\/issues\/(\d+)\/?(?:[?#].*)?$/.exec(str(issue.url, 500));
  if (!m || Number(m[4]) !== issue.number) return "";
  const host = m[1].toLowerCase();
  const name = m[2] + "/" + m[3];
  return issue.provider === "gh" && host !== "github.com" && /^[a-z0-9.:-]+$/.test(host) ? host + "/" + name : name;
}

/**
 * State written before every issue kept the repository it was listed from can hold a card's issue
 * without one: `repo` missing (before repositories were kept at all) or "" (imported from "the
 * workspace's own repository", by no name). Such an issue is bound, once, to what is known of
 * where it came from:
 *
 *   1. the repository its own link names, which was written down at the import;
 *   2. for an issue with no `repo` at all, the repository the board names, if it names one.
 *
 * It is never bound to whatever the board's workspace folder points at now: that may be another
 * repository than at the import. With neither, the issue stays of no known repository (""): no
 * list finds it again (its issue may be imported once more, as a second card), and reaching done
 * does not close it; the card says so, and its owner closes the issue.
 */
function bindLegacyIssue(board, issue) {
  if (!issue || issue.repo) return;
  issue.repo = repoOfIssueUrl(issue) || (issue.repo === null ? board.issues.repo : "");
}

/**
 * The same for `dismissed`: a plain number (state of before) is bound, once, to the provider and
 * the repository the board names. On a board that names none it stays a number, and holds back
 * nothing, until the board does. An entry of no known repository ("") holds back nothing either.
 */
function bindLegacyIssues(board) {
  for (const card of board.cards) bindLegacyIssue(board, card.issue);
  if (!board.issues.provider || !board.issues.repo) return;
  board.issues.dismissed = board.issues.dismissed.map((d) => (typeof d === "number" ? { provider: board.issues.provider, repo: board.issues.repo, number: d } : d));
}

const UNBOUND_ISSUE = "This card does not say which repository its issue is in (it was imported before that was kept), so the issue was not closed. Close it yourself.";

/** Ids are also keys of the outbox and words on the script's command lines: plain characters only. */
function validId(value) {
  return typeof value === "string" && /^[A-Za-z0-9_-]{1,64}$/.test(value);
}

function normalizeCard(raw, index) {
  if (!isObject(raw) || !validId(raw.id)) return null;
  const created = str(raw.created_at, 40) || iso(0);
  return {
    id: raw.id,
    title: str(raw.title, MAX.title),
    body: str(raw.body, MAX.body),
    column: COLUMNS.includes(raw.column) ? raw.column : "todo",
    order: num(raw.order, index + 1),
    coder: trimmed(raw.coder, MAX.short),
    model_profile: trimmed(raw.model_profile, MAX.short),
    created_at: created,
    updated_at: str(raw.updated_at, 40) || created,
    // Kept on this machine only:
    topic_id: str(raw.topic_id, 200),
    session_id: str(raw.session_id, 200),
    worktree_dir: str(raw.worktree_dir, MAX.dir),
    last_reply: str(raw.last_reply, MAX.reply),
    error: str(raw.error, MAX.error),
    needs_you: raw.needs_you === true,
    ask_summary: str(raw.ask_summary, MAX.ask),
    waiting_kind: str(raw.waiting_kind, 40),
    session_state: str(raw.session_state, 40),
    run_after: num(raw.run_after, 0),
    done_since: num(raw.done_since, 0),
    starting_at: num(raw.starting_at, 0),
    followup: str(raw.followup, MAX.body),
    unsent: str(raw.unsent, MAX.body),
    hold: raw.hold === true,
    remote: raw.remote === true,
    issue: normalizeIssue(raw.issue),
    history: Array.isArray(raw.history)
      ? raw.history.filter(isObject).slice(-MAX.history).map((h) => ({ at: str(h.at, 40), event: str(h.event, 40), note: str(h.note, 200) }))
      : [],
  };
}

function normalizeBoard(raw) {
  if (!isObject(raw) || !validId(raw.id)) return null;
  const issues = isObject(raw.issues) ? raw.issues : {};
  const sync = isObject(raw.sync) ? raw.sync : {};
  const seen = new Set();
  const cards = [];
  for (const [index, item] of (Array.isArray(raw.cards) ? raw.cards : []).entries()) {
    const card = normalizeCard(item, index);
    if (!card || seen.has(card.id) || cards.length >= MAX.cards) continue;
    seen.add(card.id);
    cards.push(card);
  }
  const pause = parsePauseHours(str(raw.pause_hours, 200));
  const dismissed = [];
  for (const item of Array.isArray(issues.dismissed) ? issues.dismissed : []) {
    const legacy = typeof item === "number" && item > 0 ? Math.floor(item) : 0;
    const entry = legacy || normalizeDismissed(item);
    if (entry) dismissed.push(entry);
  }
  const board = {
    id: raw.id,
    name: str(raw.name, MAX.name) || "Board",
    // Kept on this machine only:
    workspace_dir: cleanDir(raw.workspace_dir),
    worktree: raw.worktree === true,
    parallel: clampParallel(raw.parallel, DEFAULT_PARALLEL),
    pause_hours: str(raw.pause_hours, 200).trim(),
    pause_error: pause.error,
    project_sync: raw.project_sync === true,
    coder: trimmed(raw.coder, MAX.short),
    model_profile: trimmed(raw.model_profile, MAX.short),
    issues: {
      provider: ISSUE_PROVIDERS.includes(issues.provider) ? issues.provider : "",
      label: trimmed(issues.label, MAX.short),
      repo: trimmed(issues.repo, MAX.repo),
      synced_at: str(issues.synced_at, 40),
      error: str(issues.error, MAX.error),
      dismissed: dismissed.slice(-MAX.dismissed),
    },
    sync: {
      hash: str(sync.hash, 100),
      failed_hash: str(sync.failed_hash, 100),
      seen: str(sync.seen, 40),
      at: str(sync.at, 40),
      error: str(sync.error, MAX.error),
    },
    shared_ids: Array.isArray(raw.shared_ids) ? raw.shared_ids.map((id) => str(id, 64)).filter(Boolean).slice(0, MAX.cards * 2) : [],
    cards,
  };
  bindLegacyIssues(board);
  return board;
}

/** Reads whatever state.json holds into the shape the rest of this module works on. */
export function normalize(raw) {
  const state = emptyState();
  if (!isObject(raw)) return state;
  const seen = new Set();
  for (const item of Array.isArray(raw.boards) ? raw.boards : []) {
    const board = normalizeBoard(item);
    if (!board || seen.has(board.id) || state.boards.length >= MAX.boards) continue;
    seen.add(board.id);
    state.boards.push(board);
  }
  const jobs = isObject(raw.outbox) && isObject(raw.outbox.jobs) ? raw.outbox.jobs : {};
  for (const key of Object.keys(jobs)) {
    if (isObject(jobs[key]) && /^[A-Za-z0-9_-]+$/.test(key)) state.outbox.jobs[key] = jobs[key];
  }
  state.outbox.order = Object.keys(state.outbox.jobs).sort().join(" ");
  if (isObject(raw.service)) state.service.error = str(raw.service.error, MAX.error);
  for (const key of Object.keys(raw)) {
    if (key.startsWith("inbox_")) state[key] = raw[key];
  }
  return state;
}

export function findBoard(state, id) {
  return state.boards.find((b) => b.id === id) || null;
}

/** The card with this id and its board, or null. */
export function findCard(state, id) {
  for (const board of state.boards) {
    const card = board.cards.find((c) => c.id === id);
    if (card) return { board, card };
  }
  return null;
}

function mustCard(state, id) {
  const found = findCard(state, trimmed(id, 64));
  if (!found) throw new Error("no card with id " + JSON.stringify(str(id, 64)));
  return found;
}

function mustBoard(state, id) {
  const board = findBoard(state, trimmed(id, 64));
  if (!board) throw new Error("no board with id " + JSON.stringify(str(id, 64)));
  return board;
}

export function columnCards(board, column) {
  return board.cards.filter((c) => c.column === column).sort((a, b) => a.order - b.order || (a.id < b.id ? -1 : 1));
}

function log(card, ctx, event, note) {
  card.history.push({ at: iso(ctx.now), event, note: str(note, 200) });
  if (card.history.length > MAX.history) card.history.splice(0, card.history.length - MAX.history);
}

function touch(card, ctx) {
  card.updated_at = iso(ctx.now);
}

function newId(state, ctx, prefix) {
  for (let i = 0; i < 20; i++) {
    const id = ctx.id(prefix);
    if (!findBoard(state, id) && !findCard(state, id)) return id;
  }
  throw new Error("could not make a new id");
}

// ---------------------------------------------------------------------------------------------
// Pause hours

/**
 * Reads "09:00-18:00" (several ranges are separated by commas; one may run past midnight) into
 * minutes of the day. Text that does not read gives no ranges and says why.
 */
export function parsePauseHours(text) {
  const ranges = [];
  const source = str(text).trim();
  if (!source) return { ranges, error: "" };
  for (const part of source.split(",")) {
    const m = /^\s*(\d{1,2}):(\d{2})\s*-\s*(\d{1,2}):(\d{2})\s*$/.exec(part);
    const bad = { ranges: [], error: "Pause hours " + JSON.stringify(source) + " do not read as HH:MM-HH:MM; they are ignored." };
    if (!m) return bad;
    const [h1, m1, h2, m2] = [Number(m[1]), Number(m[2]), Number(m[3]), Number(m[4])];
    if (h1 > 23 || h2 > 24 || m1 > 59 || m2 > 59 || (h2 === 24 && m2 > 0)) return bad;
    const start = h1 * 60 + m1;
    const end = (h2 * 60 + m2) % 1440;
    if (start === end) return bad;
    ranges.push([start, end]);
  }
  return { ranges, error: "" };
}

/** Whether a board starts nothing by itself at this minute of the local day. */
export function isPaused(board, minutes) {
  return parsePauseHours(board.pause_hours).ranges.some(([start, end]) =>
    start < end ? minutes >= start && minutes < end : minutes >= start || minutes < end,
  );
}

// ---------------------------------------------------------------------------------------------
// Changes the owner, a tool or the page asks for

/** Makes a board, or changes the given fields of the board `id` names. */
export function saveBoard(state, args, ctx) {
  const id = trimmed(args.id || args.board_id, 64);
  let board;
  if (id) {
    board = mustBoard(state, id);
  } else {
    if (state.boards.length >= MAX.boards) throw new Error("there are already " + MAX.boards + " boards");
    const name = trimmed(args.name, MAX.name);
    if (!name) throw new Error("a board needs a name");
    board = normalizeBoard({ id: newId(state, ctx, "b_"), name, parallel: DEFAULT_PARALLEL });
    state.boards.push(board);
  }
  if ("name" in args) {
    const name = trimmed(args.name, MAX.name);
    if (!name) throw new Error("a board needs a name");
    board.name = name;
  }
  if ("workspace_dir" in args && cleanDir(args.workspace_dir) !== board.workspace_dir) {
    board.workspace_dir = cleanDir(args.workspace_dir);
    // Another folder has another shared file: nothing is known of it yet.
    board.sync = { hash: "", failed_hash: "", seen: "", at: "", error: "" };
    board.shared_ids = [];
  }
  if ("worktree" in args) board.worktree = args.worktree === true;
  if ("parallel" in args) board.parallel = clampParallel(args.parallel, board.parallel);
  if ("pause_hours" in args) {
    board.pause_hours = trimmed(args.pause_hours, 200);
    board.pause_error = parsePauseHours(board.pause_hours).error;
  }
  if ("project_sync" in args) {
    board.project_sync = args.project_sync === true;
    board.sync.error = "";
    board.sync.failed_hash = "";
  }
  if ("coder" in args) board.coder = trimmed(args.coder, MAX.short);
  if ("model_profile" in args) board.model_profile = trimmed(args.model_profile, MAX.short);
  if ("issues_provider" in args) {
    board.issues.provider = ISSUE_PROVIDERS.includes(args.issues_provider) ? args.issues_provider : "";
    board.issues.error = "";
  }
  if ("issues_label" in args) board.issues.label = trimmed(args.issues_label, MAX.short);
  if ("issues_repo" in args) board.issues.repo = trimmed(args.issues_repo, MAX.repo);
  return board;
}

export function deleteBoard(state, args) {
  const board = mustBoard(state, args.board_id || args.id);
  state.boards = state.boards.filter((b) => b !== board);
  return board;
}

function edgeOrder(board, top) {
  if (!board.cards.length) return 1;
  const orders = board.cards.map((c) => c.order);
  return top ? Math.min(...orders) - 1 : Math.max(...orders) + 1;
}

/** Adds a card, or changes the given fields of the card `id` names. */
export function saveCard(state, args, ctx) {
  const id = trimmed(args.id || args.card_id, 64);
  let board, card;
  if (id) {
    ({ board, card } = mustCard(state, id));
  } else {
    board = mustBoard(state, args.board_id);
    if (board.cards.length >= MAX.cards) throw new Error("this board already has " + MAX.cards + " cards: delete finished ones first");
    const title = trimmed(args.title, MAX.title);
    if (!title) throw new Error("a card needs a title");
    card = normalizeCard({ id: newId(state, ctx, "c_"), title, order: edgeOrder(board, false), created_at: iso(ctx.now) }, 0);
    board.cards.push(card);
    log(card, ctx, "created", "");
  }
  if ("title" in args) {
    const title = trimmed(args.title, MAX.title);
    if (!title) throw new Error("a card needs a title");
    card.title = title;
  }
  if ("body" in args) card.body = str(args.body, MAX.body);
  if ("coder" in args) card.coder = trimmed(args.coder, MAX.short);
  if ("model_profile" in args) card.model_profile = trimmed(args.model_profile, MAX.short);
  if (isObject(args.issue)) {
    card.issue = normalizeIssue(args.issue);
    bindLegacyIssue(board, card.issue);
  }
  // An edit is the owner's answer to a start that failed: the card may be started again.
  if (card.column === "todo") {
    card.hold = false;
    card.error = "";
  }
  touch(card, ctx);
  if (!id && args.column && args.column !== "todo") moveCard(state, { card_id: card.id, column: args.column }, ctx);
  return { board, card };
}

function setColumn(board, card, column, ctx, note) {
  const from = card.column;
  card.column = column;
  card.needs_you = false;
  card.ask_summary = "";
  card.waiting_kind = "";
  card.done_since = 0;
  card.starting_at = 0;
  card.remote = false;
  if (column === "doing") {
    // Only what the session finishes from now on moves the card on.
    card.run_after = ctx.now;
    card.hold = false;
    card.error = "";
  } else {
    card.followup = "";
  }
  if (column === "todo") {
    card.hold = false;
    card.error = "";
  }
  if (column === "done" && card.issue) {
    card.issue.close_failed = false;
    card.issue.close_error = "";
  }
  touch(card, ctx);
  log(card, ctx, column, note || "from " + from);
}

/**
 * Moves a card to a column (`column`, to its end, or with `position: "top"` to its start, or
 * before the card `before` names), or one place up or down in its own (`dir`).
 */
export function moveCard(state, args, ctx) {
  const { board, card } = mustCard(state, args.card_id || args.id);
  const column = args.column === undefined || args.column === null || args.column === "" ? card.column : str(args.column);
  if (!COLUMNS.includes(column)) throw new Error("column must be one of " + COLUMNS.join(", "));
  const dir = str(args.dir);
  if (dir === "up" || dir === "down") {
    const cards = columnCards(board, card.column);
    const at = cards.indexOf(card);
    const other = cards[dir === "up" ? at - 1 : at + 1];
    if (other) {
      const order = card.order;
      card.order = other.order;
      other.order = order;
      if (card.order === other.order) card.order += dir === "up" ? -0.5 : 0.5;
      touch(card, ctx);
      touch(other, ctx);
    }
    return { board, card };
  }
  const before = args.before ? board.cards.find((c) => c.id === args.before && c !== card) : null;
  if (before && before.column === column) {
    const cards = columnCards(board, column).filter((c) => c !== card);
    const at = cards.indexOf(before);
    card.order = at > 0 ? (cards[at - 1].order + before.order) / 2 : before.order - 1;
    if (card.column === column) touch(card, ctx);
  } else if (card.column !== column || args.position) {
    card.order = edgeOrder({ cards: board.cards.filter((c) => c !== card) }, args.position === "top");
    if (card.column === column) touch(card, ctx);
  }
  if (card.column !== column) setColumn(board, card, column, ctx, str(args.note, 200));
  else if (column === "doing" && card.remote && args.column) {
    // Moving a card someone else is doing to doing here takes it over.
    card.remote = false;
    card.run_after = ctx.now;
    touch(card, ctx);
    log(card, ctx, "doing", "taken over");
  }
  return { board, card };
}

export function deleteCard(state, args) {
  const { board, card } = mustCard(state, args.card_id || args.id);
  board.cards = board.cards.filter((c) => c !== card);
  // An issue whose card the owner deleted is not brought back by the next import.
  if (card.issue && card.issue.repo) {
    const gone = { provider: card.issue.provider, repo: card.issue.repo, number: card.issue.number };
    if (!isDismissed(board, gone)) board.issues.dismissed.push(gone);
    if (board.issues.dismissed.length > MAX.dismissed) board.issues.dismissed.splice(0, board.issues.dismissed.length - MAX.dismissed);
  }
  return { board, card };
}

function isDismissed(board, issue) {
  return board.issues.dismissed.some((d) => isObject(d) && sameIssue(d, issue));
}

/** Leaves a message for the card's conversation; the service sends it and the card works again. */
export function queueFollowup(state, args, ctx) {
  const { board, card } = mustCard(state, args.card_id || args.id);
  const text = str(args.text, MAX.body).trim();
  if (!text) throw new Error("the follow-up has no text");
  if (!card.session_id) throw new Error("this card has no conversation yet: move it to doing to start one");
  card.followup = card.followup ? str(card.followup + "\n\n" + text, MAX.body) : text;
  card.unsent = "";
  card.error = "";
  if (card.column !== "doing") {
    card.order = edgeOrder({ cards: board.cards.filter((c) => c !== card) }, false);
    setColumn(board, card, "doing", ctx, "follow-up");
  } else {
    card.run_after = ctx.now;
    card.needs_you = false;
    card.done_since = 0;
  }
  return { board, card };
}

// ---------------------------------------------------------------------------------------------
// Work for scripts/board.sh (the outbox) and its answers (the inbox)

/** Asks for the board's open issues to be read with gh or tea. */
export function requestIssueSync(state, args) {
  const board = mustBoard(state, args.board_id || args.id);
  if (!board.issues.provider) throw new Error("choose GitHub (gh) or Gitea (tea) for this board's issues first");
  if (!board.workspace_dir) throw new Error("the board needs a workspace folder: issues are read from its repository");
  board.issues.error = "";
  state.outbox.jobs["issues-" + board.id] = {
    kind: "issues",
    board: board.id,
    dir: board.workspace_dir,
    provider: board.issues.provider,
    label: board.issues.label,
    repo: board.issues.repo,
  };
  return board;
}

/** Asks for .mistermorph/boards.json to be written again, also after a failure. */
export function requestProjectSync(state, args) {
  const board = mustBoard(state, args.board_id || args.id);
  if (!board.project_sync) throw new Error("switch on “Share in project” for this board first");
  if (!board.workspace_dir) throw new Error("the board needs a workspace folder to share in");
  for (const other of state.boards) {
    if (other.workspace_dir !== board.workspace_dir) continue;
    other.sync.hash = "";
    other.sync.failed_hash = "";
    other.sync.error = "";
  }
  return board;
}

/** Asks for the card's git worktree to be removed. */
export function requestWorktreeCleanup(state, args) {
  const { board, card } = mustCard(state, args.card_id || args.id);
  if (!card.worktree_dir) throw new Error("this card has no worktree");
  if (!board.workspace_dir) throw new Error("the board has no workspace folder to remove the worktree from");
  card.error = "";
  state.outbox.jobs["worktree-" + card.id] = {
    kind: "worktree",
    board: board.id,
    card: card.id,
    repo: board.workspace_dir,
    dir: card.worktree_dir,
    force: args.force === true,
  };
  return { board, card };
}

function sortKeys(value) {
  if (Array.isArray(value)) return value.map(sortKeys);
  if (!isObject(value)) return value;
  const out = {};
  for (const key of Object.keys(value).sort()) out[key] = sortKeys(value[key]);
  return out;
}

/**
 * The text of .mistermorph/boards.json for the boards of one workspace: the shared fields only,
 * keys in order, boards and cards by id, so that two machines write the same bytes for the same
 * boards and Git merges line by line. Without the final newline, which the script adds.
 */
export function sharedExport(boards) {
  const byId = (a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  const doc = {
    version: 1,
    boards: boards
      .slice()
      .sort(byId)
      .map((board) => ({
        id: board.id,
        name: board.name,
        cards: board.cards
          .slice()
          .sort(byId)
          .map((card) => {
            const shared = {};
            for (const field of SHARED_CARD_FIELDS) shared[field] = card[field];
            return shared;
          }),
      })),
  };
  return JSON.stringify(sortKeys(doc), null, 2);
}

function projectJobKey(dir, ctx) {
  return "project-" + ctx.sha(dir).slice(0, 16);
}

function sharedBoardsByDir(state) {
  const dirs = new Map();
  for (const board of state.boards) {
    if (!board.project_sync || !board.workspace_dir) continue;
    if (!dirs.has(board.workspace_dir)) dirs.set(board.workspace_dir, []);
    dirs.get(board.workspace_dir).push(board);
  }
  return dirs;
}

/**
 * Brings the outbox up to date with the boards. Called before every write, so the page and the
 * script find what is still to be done: a shared file whose text changed, an issue to close.
 */
export function finalize(state, ctx) {
  const jobs = state.outbox.jobs;
  for (const key of Object.keys(jobs)) {
    const job = jobs[key];
    if (job.kind === "project" || job.kind === "close") delete jobs[key];
    else if (job.kind === "issues" && !findBoard(state, job.board)) delete jobs[key];
    else if (job.kind === "worktree" && !findCard(state, job.card)) delete jobs[key];
  }
  for (const [dir, boards] of sharedBoardsByDir(state)) {
    const text = sharedExport(boards);
    const hash = ctx.sha(text);
    if (boards.some((b) => b.sync.hash !== hash && b.sync.failed_hash !== hash)) {
      // `seen` names the file this machine last read or wrote: the script writes over that one
      // only, and hands back any other for mergeShared first.
      const seen = (boards.find((b) => b.sync.seen) || boards[0]).sync.seen;
      jobs[projectJobKey(dir, ctx)] = { kind: "project", dir, hash, seen, text };
    }
  }
  for (const board of state.boards) {
    if (!board.workspace_dir) continue;
    for (const card of board.cards) {
      if (card.column !== "done" || !card.issue || card.issue.closed || card.issue.close_failed) continue;
      if (!card.issue.repo) {
        // Of no known repository: closing "the same number here" could close another issue.
        card.issue.close_failed = true;
        card.issue.close_error = UNBOUND_ISSUE;
        continue;
      }
      jobs["close-" + card.id] = {
        kind: "close",
        board: board.id,
        card: card.id,
        dir: board.workspace_dir,
        provider: card.issue.provider,
        number: card.issue.number,
        // The repository the card was imported from, not the one the board reads now.
        repo: card.issue.repo,
      };
    }
  }
  state.outbox.order = Object.keys(jobs).sort().join(" ");
  return state;
}

/**
 * Adds the open issues gh or tea listed as todo cards; one that already has a card is left.
 * `provider` and `repo` are what the list was read from: they go on the card, and the same number
 * of another repository or provider is another issue. A list of no named repository makes no
 * cards: their issues could not be told from another repository's later. Returns how many cards
 * were added, or -1 for such a list.
 */
export function importIssues(state, board, provider, repo, items, ctx) {
  let added = 0;
  repo = trimmed(repo, MAX.repo);
  if (!ISSUE_PROVIDERS.includes(provider) || !repo) return -1;
  for (const item of Array.isArray(items) ? items : []) {
    if (!isObject(item)) continue;
    const number = Math.floor(num(item.number !== undefined ? item.number : item.index, 0));
    const title = trimmed(item.title, MAX.title - 12);
    if (!(number > 0) || !title) continue;
    const issue = { provider, repo, number };
    if (isDismissed(board, issue)) continue;
    if (board.cards.some((c) => c.issue && sameIssue(c.issue, issue))) continue;
    if (board.cards.length >= MAX.cards) break;
    const url = str(item.url || item.html_url, 500);
    const body = str(item.body, MAX.body - 600).trim();
    const card = normalizeCard(
      {
        id: newId(state, ctx, "c_"),
        title: "#" + number + " " + title,
        body: (body ? body + "\n\n" : "") + "Issue #" + number + (url ? ": " + url : ""),
        order: edgeOrder(board, false),
        created_at: iso(ctx.now),
        issue: { provider, repo, number, url },
      },
      0,
    );
    board.cards.push(card);
    log(card, ctx, "created", "from issue #" + number);
    added++;
  }
  return added;
}

const SHARED_TEXT_FIELDS = ["title", "body", "coder", "model_profile", "created_at", "updated_at"];

/**
 * Says what is wrong with the content of a .mistermorph/boards.json, or "" when it is a boards
 * file through and through: an object with a list of boards, each an object with an id and a list
 * of cards, each an object with an id and shared fields of the right kinds. A file this module
 * wrote always passes. Nothing is repaired or skipped here: one wrong entry fails the file.
 *
 * An id names one thing in the whole file, as it does in the state (findBoard and findCard look
 * through every board): a card id is there once, not once per board, and is not a board's id.
 */
export function sharedProblem(data) {
  if (!isObject(data) || !Array.isArray(data.boards)) return "has no boards list";
  if ("version" in data && data.version !== 1) return "is of a version this board does not read";
  if (data.boards.length > MAX.boards) return "has more than " + MAX.boards + " boards";
  const boardIds = new Set();
  const cardIds = new Set();
  for (const [b, board] of data.boards.entries()) {
    const where = "board " + (b + 1);
    if (!isObject(board)) return where + " is not an object";
    if (!validId(board.id)) return where + " has no valid id";
    if (boardIds.has(board.id)) return "has the board " + board.id + " twice";
    boardIds.add(board.id);
    if ("name" in board && typeof board.name !== "string") return where + " has a name that is not text";
    if (!Array.isArray(board.cards)) return where + " has no cards list";
    if (board.cards.length > MAX.cards) return where + " has more than " + MAX.cards + " cards";
    for (const [c, card] of board.cards.entries()) {
      const which = "card " + (c + 1) + " of " + where;
      if (!isObject(card)) return which + " is not an object";
      if (!validId(card.id)) return which + " has no valid id";
      if (cardIds.has(card.id)) return "has the card " + card.id + " twice";
      cardIds.add(card.id);
      for (const field of SHARED_TEXT_FIELDS) {
        if (field in card && typeof card[field] !== "string") return which + " has a " + field + " that is not text";
      }
      if ("order" in card && !(typeof card.order === "number" && Number.isFinite(card.order))) return which + " has an order that is not a number";
      if ("column" in card && !COLUMNS.includes(card.column)) return which + " has an unknown column";
    }
  }
  for (const id of cardIds) {
    if (boardIds.has(id)) return "has the id " + id + " for a board and for a card";
  }
  return "";
}

/**
 * Says why a boards file that reads (sharedProblem) cannot be taken in whole beside what this
 * machine already has, or "": an id of the file that is something else here (a board of another
 * workspace or one that is not shared, a card of another board), or more boards or cards than
 * there is room for. Taking in the rest and leaving that out would lose it without a word: the
 * next write of the file is made from the state.
 */
function sharedConflict(state, local, data) {
  let boards = state.boards.length;
  for (const theirs of data.boards) {
    const board = local.find((b) => b.id === theirs.id);
    if (!board) {
      if (findBoard(state, theirs.id)) return "has the board " + theirs.id + ", which on this machine is a board that is not shared in this folder";
      if (findCard(state, theirs.id)) return "has the board " + theirs.id + ", which on this machine is the id of a card";
      if (++boards > MAX.boards) return "has boards that are not on this machine yet, and there is room for " + MAX.boards + " boards only";
    }
    const known = new Set(board ? board.shared_ids : []);
    const inFile = new Set(theirs.cards.map((c) => c.id));
    // As mergeShared goes on to do: cards of the file come, cards deleted there go.
    let cards = 0;
    for (const card of board ? board.cards : []) {
      if (inFile.has(card.id) || !known.has(card.id) || (card.column === "doing" && !card.remote)) cards++;
    }
    for (const id of inFile) {
      if (board && board.cards.some((c) => c.id === id)) continue;
      // Shared before and gone here: this machine deleted it, and the next write says so.
      if (known.has(id)) continue;
      if (findCard(state, id)) return "has the card " + id + " in the board " + theirs.id + ", which on this machine is a card of another board";
      if (findBoard(state, id)) return "has the card " + id + ", which on this machine is the id of a board";
      cards++;
    }
    if (cards > MAX.cards) return "would give the board " + theirs.id + " more than " + MAX.cards + " cards: delete finished ones first";
  }
  return "";
}

/**
 * Takes in a .mistermorph/boards.json someone else changed (a `git pull`): of two versions of a
 * card the one changed last is kept; a card this machine never shared is kept; a card that was
 * shared and is gone from the file was deleted there, and is deleted here.
 *
 * The rule for a file that is not a boards file through and through (sharedProblem): it never
 * changes anything here and is never written over. No board, card, column or shared_ids changes;
 * the boards of the workspace show the error; and `sync.seen` is left as it was, so the script
 * keeps handing the file back, and it is refused again, until its owner has fixed it. A card
 * missing from a list that did not read was not deleted by anyone.
 *
 * The same goes for a file that reads and cannot be taken in whole (sharedConflict). So a file is
 * taken in with every board and card it has, or not at all; what is left out below is only a
 * card this machine deleted, which the next write deletes from the file.
 *
 * Returns whether the file was taken in.
 */
export function mergeShared(state, dir, data, ctx) {
  const local = state.boards.filter((b) => b.project_sync && b.workspace_dir === dir);
  const problem = sharedProblem(data) || sharedConflict(state, local, data);
  if (problem) {
    // Reported, and the same text is not tried again until the owner asks or a card changes.
    const hash = local.length ? ctx.sha(sharedExport(local)) : "";
    for (const board of local) {
      board.sync.error = str(".mistermorph/boards.json " + problem + "; it was left as it is, and nothing was read from it.", MAX.error);
      board.sync.failed_hash = hash;
    }
    return false;
  }
  for (const theirs of data.boards) {
    let board = local.find((b) => b.id === theirs.id);
    if (!board) {
      // A board from a teammate starts nothing here until its owner on this machine says so.
      board = normalizeBoard({ id: theirs.id, name: theirs.name, workspace_dir: dir, project_sync: true, parallel: 0 });
      state.boards.push(board);
    }
    const known = new Set(board.shared_ids);
    const inFile = new Set();
    for (const [index, item] of theirs.cards.entries()) {
      const shared = normalizeCard(item, index);
      inFile.add(shared.id);
      const mine = board.cards.find((c) => c.id === shared.id);
      if (!mine) {
        // Shared before and gone here: this machine deleted it, and the next write says so.
        if (known.has(shared.id)) continue;
        const card = normalizeCard({ id: shared.id }, 0);
        for (const field of SHARED_CARD_FIELDS) card[field] = shared[field];
        card.remote = card.column === "doing";
        log(card, ctx, "shared", "from .mistermorph/boards.json");
        board.cards.push(card);
        continue;
      }
      if (!(shared.updated_at > mine.updated_at)) continue;
      const moved = shared.column !== mine.column;
      for (const field of SHARED_CARD_FIELDS) mine[field] = shared[field];
      if (moved) {
        mine.needs_you = false;
        mine.ask_summary = "";
        mine.done_since = 0;
        mine.followup = "";
        // Doing somewhere else: this machine starts no conversation for it.
        mine.remote = mine.column === "doing";
        log(mine, ctx, mine.column, "from .mistermorph/boards.json");
      }
    }
    board.cards = board.cards.filter((c) => {
      if (inFile.has(c.id) || !known.has(c.id)) return true;
      // Deleted elsewhere; a card at work here is kept.
      return c.column === "doing" && !c.remote;
    });
    board.shared_ids = [...inFile];
  }
  return true;
}

/**
 * Reads the answers scripts/board.sh left in the state (`inbox_*` keys), and takes them out. An
 * answer names its job by the job's key, which says what it was for: "project-<hash of the
 * workspace folder>", "issues-<board id>", "close-<card id>", "worktree-<card id>".
 */
export function drainInbox(state, ctx) {
  const keys = Object.keys(state).filter((k) => k.startsWith("inbox_")).sort();
  for (const key of keys) {
    const item = state[key];
    delete state[key];
    if (!isObject(item)) continue;
    const job = str(item.job, 200);
    const type = job.slice(0, Math.max(0, job.indexOf("-")));
    const ref = job.slice(job.indexOf("-") + 1);
    const boards = type === "project" ? state.boards.filter((b) => b.project_sync && b.workspace_dir && projectJobKey(b.workspace_dir, ctx) === job) : [];
    const found = type === "close" || type === "worktree" ? findCard(state, ref) : null;
    const board = type === "issues" ? findBoard(state, ref) : null;
    const message = str(item.message, MAX.error) || "failed";
    if (type === "project") {
      if (item.kind === "synced") {
        const current = boards.length > 0 && ctx.sha(sharedExport(boards)) === item.hash;
        for (const b of boards) {
          b.sync.hash = str(item.hash, 100);
          b.sync.seen = str(item.seen, 40);
          b.sync.failed_hash = "";
          b.sync.error = "";
          b.sync.at = iso(ctx.now);
          if (current) b.shared_ids = b.cards.map((c) => c.id);
        }
      } else if (item.kind === "pulled") {
        // Only a file that was taken in counts as seen: one that was refused is handed back, and
        // refused, again rather than written over (see mergeShared).
        if (boards.length && mergeShared(state, boards[0].workspace_dir, item.data, ctx)) {
          for (const b of boards) {
            b.sync.seen = str(item.seen, 40);
            b.sync.error = "";
          }
        }
      } else if (item.kind === "error") {
        for (const b of boards) {
          b.sync.error = message;
          b.sync.failed_hash = str(item.hash, 100);
        }
      }
      continue;
    }
    // The other jobs are done once, whatever came of them.
    const asked = state.outbox.jobs[job];
    delete state.outbox.jobs[job];
    if (type === "issues" && board) {
      if (item.kind === "issues") {
        // The script says which repository it listed. An answer without one (a script of before)
        // is of the repository the job named, if it named one; never of the board as it is now.
        const repo = trimmed(typeof item.repo === "string" ? item.repo : isObject(asked) ? asked.repo : "", MAX.repo);
        if (!ISSUE_PROVIDERS.includes(item.provider) || !Array.isArray(item.items)) {
          board.issues.error = "The list of issues did not read; nothing was imported.";
        } else if (!repo) {
          board.issues.error = "The list of issues does not say which repository it is of; nothing was imported. Name the repository in the board's settings.";
        } else {
          importIssues(state, board, item.provider, repo, item.items, ctx);
          board.issues.synced_at = iso(ctx.now);
          board.issues.error = "";
        }
      } else if (item.kind === "error") {
        board.issues.error = message;
      }
    } else if (type === "close" && found && found.card.issue) {
      if (item.kind === "closed") {
        found.card.issue.closed = true;
        found.card.issue.close_error = "";
        log(found.card, ctx, "issue", "closed #" + found.card.issue.number);
      } else if (item.kind === "error") {
        found.card.issue.close_failed = true;
        found.card.issue.close_error = message;
      }
    } else if (type === "worktree" && found) {
      if (item.kind === "worktree") {
        found.card.worktree_dir = "";
        found.card.error = "";
        log(found.card, ctx, "worktree", "removed");
      } else if (item.kind === "error") {
        found.card.error = message;
      }
    }
  }
  return keys.length > 0;
}

// ---------------------------------------------------------------------------------------------
// What the service does

/** The task a card's conversation is started with: the card, and a footer about the board. */
export function buildTask(board, card) {
  const siblings = board.cards
    .filter((c) => c !== card && (c.column === "doing" || c.column === "review"))
    .slice(0, 12)
    .map((c) => "- " + c.id + " (" + c.column + "): " + str(c.title, 100));
  const lines = [
    "[Board context]",
    "Board: " + board.name + " (" + board.id + ")",
    "Card: " + card.id,
    "Active sibling cards:" + (siblings.length ? "" : " none"),
    ...siblings,
    "Board tools: " + TOOL_NAMES.map((name) => "$" + name).join(", ") + ".",
    "This card is in “doing”. Finish with a short summary of what you did: the board moves the card to “review” by itself once you stop. Leave “done” to the owner.",
  ];
  const text = card.title + (card.body.trim() ? "\n\n" + card.body.trim() : "");
  return text + "\n\n---\n" + lines.join("\n");
}

export function buildCreateRequest(board, card) {
  const req = { title: str(card.title, 80), task: buildTask(board, card) };
  if (board.workspace_dir) {
    req.workspace = board.workspace_dir;
    if (board.worktree) req.worktree = "new";
  }
  const coder = card.coder || board.coder;
  const profile = card.model_profile || board.model_profile;
  if (coder) req.coder = coder;
  else if (profile) req.model_profile = profile;
  return req;
}

/** The sessions the service asks the runtime about: those of the cards in doing. */
export function doingSessions(state) {
  const out = [];
  for (const board of state.boards) {
    for (const card of board.cards) {
      if (card.column === "doing" && card.session_id && !out.includes(card.session_id)) out.push(card.session_id);
    }
  }
  return out;
}

/**
 * Settles the cards in doing from what the runtime says of their sessions: a session that waits
 * for its owner flags the card; one that finished, after the card entered doing, and has stayed
 * so for SETTLE_MS moves the card to review with its last reply. Nothing here sets todo or done.
 */
export function applyStatuses(state, sessions, ctx) {
  for (const board of state.boards) {
    for (const card of board.cards) {
      if (card.column !== "doing" || !card.session_id) continue;
      const st = sessions ? sessions[card.session_id] : null;
      if (!isObject(st)) continue;
      if (st.exists === false) {
        card.topic_id = "";
        card.session_id = "";
        card.session_state = "";
        setColumn(board, card, "todo", ctx, "conversation gone");
        card.hold = true;
        card.error = "Its conversation no longer exists.";
        continue;
      }
      const state_ = str(st.state, 40);
      card.session_state = state_;
      if (state_ === "waiting") {
        card.needs_you = true;
        card.ask_summary = str(st.ask_summary, MAX.ask);
        card.waiting_kind = str(st.waiting_kind, 40);
        card.done_since = 0;
        continue;
      }
      card.ask_summary = "";
      card.waiting_kind = "";
      if (state_ !== "done" && state_ !== "error") {
        card.needs_you = false;
        card.done_since = 0;
        continue;
      }
      // Finished: whatever it asked has been answered.
      card.needs_you = false;
      const settled = st.settled_at ? Date.parse(st.settled_at) : NaN;
      if (Number.isFinite(settled) && settled < card.run_after) {
        // What finished before the card entered doing (or before its follow-up) is not its work.
        card.done_since = 0;
        continue;
      }
      if (!card.done_since) card.done_since = ctx.now;
      const since = Number.isFinite(settled) ? settled : card.done_since;
      if (ctx.now - since < SETTLE_MS) continue;
      if (state_ === "error") {
        // A failed or stopped run is the owner's to look at; it does not pass as work to review.
        card.needs_you = true;
        card.error = "Its last run failed or was stopped.";
        continue;
      }
      card.last_reply = str(st.last_reply, MAX.reply);
      card.order = edgeOrder({ cards: board.cards.filter((c) => c !== card) }, false);
      setColumn(board, card, "review", ctx, "settled");
    }
  }
}

/**
 * Picks the cards to start a conversation for, and marks them as starting: every card in doing
 * that has none, and, while a board has free slots outside its pause hours, its top todo cards.
 */
export function planStarts(state, ctx) {
  const starts = [];
  for (const board of state.boards) {
    for (const card of board.cards) {
      if (card.column !== "doing" || card.topic_id || card.remote) continue;
      if (card.starting_at) {
        if (ctx.now - card.starting_at < START_TIMEOUT_MS) continue;
        setColumn(board, card, "todo", ctx, "start interrupted");
        card.hold = true;
        card.error = "Starting its conversation was interrupted; move it to doing to try again.";
        continue;
      }
      card.starting_at = ctx.now;
      starts.push({ board_id: board.id, card_id: card.id, request: buildCreateRequest(board, card) });
    }
    if (board.parallel <= 0 || isPaused(board, ctx.minutes)) continue;
    let active = board.cards.filter((c) => c.column === "doing" && !c.remote).length;
    for (const card of columnCards(board, "todo")) {
      if (active >= board.parallel) break;
      if (card.topic_id || card.hold) continue;
      setColumn(board, card, "doing", ctx, "auto-run");
      card.starting_at = ctx.now;
      starts.push({ board_id: board.id, card_id: card.id, request: buildCreateRequest(board, card) });
      active++;
    }
  }
  return starts;
}

/** Binds the conversation that was made to its card, or sends the card back to todo with why not. */
export function applyCreateResult(state, start, result, error, ctx) {
  const found = findCard(state, start.card_id);
  if (!found) return;
  const { board, card } = found;
  card.starting_at = 0;
  if (!error && isObject(result) && result.session_id) {
    card.topic_id = str(result.topic_id, 200);
    card.session_id = str(result.session_id, 200);
    card.worktree_dir = start.request.worktree === "new" ? str(result.workspace_dir, MAX.dir) : "";
    card.error = "";
    log(card, ctx, "started", card.session_id);
    return;
  }
  const reason = error || "the runtime made no conversation";
  if (card.column === "doing" && !card.topic_id) {
    setColumn(board, card, "todo", ctx, "start failed");
    card.hold = true;
  }
  card.error = str("Could not start: " + reason, MAX.error);
}

/** The follow-ups waiting to be sent. */
export function pendingFollowups(state) {
  const out = [];
  for (const board of state.boards) {
    for (const card of board.cards) {
      if (card.followup && card.session_id) out.push({ card_id: card.id, session_id: card.session_id, text: card.followup });
    }
  }
  return out;
}

export function applyFollowupResult(state, sent, result, error, ctx) {
  const found = findCard(state, sent.card_id);
  if (!found) return;
  const { board, card } = found;
  // A follow-up added while this one was being sent stays for the next round.
  card.followup = card.followup === sent.text ? "" : card.followup.startsWith(sent.text + "\n\n") ? card.followup.slice(sent.text.length + 2) : card.followup;
  if (!error && isObject(result) && result.delivered !== false) {
    log(card, ctx, "follow-up", "sent");
    return;
  }
  card.unsent = sent.text;
  if (card.column === "doing" && !card.followup) setColumn(board, card, "review", ctx, "follow-up failed");
  card.error = str("The follow-up was not sent: " + (error || str(result && result.reason) || "not delivered"), MAX.error);
}

// ---------------------------------------------------------------------------------------------
// Reading and writing through the host

/** What a change is made with: the time, the local minute of the day, new ids and hashes. */
export function contextFor(host, clock) {
  const now = clock && typeof clock.now === "number" ? clock.now : Date.now();
  let minutes = clock && typeof clock.minutes === "number" ? clock.minutes : -1;
  if (minutes < 0) {
    const d = new Date(now);
    minutes = d.getHours() * 60 + d.getMinutes();
  }
  return {
    now,
    minutes,
    id: (prefix) => prefix + host.crypto.randomHex(4),
    sha: (text) => host.crypto.sha256Base64URL(text),
  };
}

export async function load(host) {
  return normalize(await host.canvas.readState());
}

/** Writes the state, within what state.json may hold: histories go first, then it is refused. */
export async function save(host, state, ctx) {
  finalize(state, ctx);
  if (utf8Length(JSON.stringify(state)) > MAX_STATE_BYTES) {
    for (const board of state.boards) {
      for (const card of board.cards) {
        card.history = [];
        if (card.column === "done") card.last_reply = str(card.last_reply, 200);
      }
    }
    const size = utf8Length(JSON.stringify(state));
    if (size > MAX_STATE_BYTES) {
      throw new Error(
        "the boards are too large to save (" + Math.ceil(size / 1024) + " KB of the 1 MB the board state may hold): delete finished cards or shorten card texts",
      );
    }
  }
  await host.canvas.writeState(state);
  return state;
}

/** One change: reads the state, applies `change(state, ctx)`, writes it, and returns what `change` did. */
export async function mutate(host, change, clock) {
  const ctx = contextFor(host, clock);
  const state = await load(host);
  drainInbox(state, ctx);
  const result = change(state, ctx);
  await save(host, state, ctx);
  return result;
}

function setServiceError(state, message) {
  state.service.error = str(message, MAX.error);
}

/**
 * One round of the service: asks the runtime about the sessions of the cards in doing, settles
 * them, starts what is to be started and sends what is to be sent. A call to the runtime that
 * fails is written down, on the card it was for or on the board state, and the round goes on.
 */
export async function tick(host, clock) {
  const ctx = contextFor(host, clock);
  let state = await load(host);
  const asked = doingSessions(state);
  const sessions = {};
  let statusError = "";
  for (let i = 0; i < asked.length; i += 128) {
    try {
      const res = await host.topics.status({ sessions: asked.slice(i, i + 128) });
      Object.assign(sessions, (res && res.sessions) || {});
    } catch (err) {
      statusError = errorText(err);
      break;
    }
  }
  // Read again: the question took a moment, and a tool or the page may have written meanwhile.
  if (asked.length) state = await load(host);
  const before = JSON.stringify(state);
  drainInbox(state, ctx);
  applyStatuses(state, sessions, ctx);
  const starts = planStarts(state, ctx);
  const followups = pendingFollowups(state);
  setServiceError(state, statusError ? "The board could not ask about its conversations: " + statusError : "");
  finalize(state, ctx);
  if (JSON.stringify(state) !== before) await save(host, state, ctx);

  for (const start of starts) {
    let result = null;
    let error = "";
    try {
      result = await host.topics.create(start.request);
    } catch (err) {
      error = errorText(err);
    }
    await mutate(host, (fresh, c) => applyCreateResult(fresh, start, result, error, c), clock);
  }
  for (const sent of followups) {
    let result = null;
    let error = "";
    try {
      result = await host.topics.send({ session_id: sent.session_id, text: sent.text });
    } catch (err) {
      error = errorText(err);
    }
    await mutate(host, (fresh, c) => applyFollowupResult(fresh, sent, result, error, c), clock);
  }
  return { asked: asked.length, started: starts.length, sent: followups.length };
}

// ---------------------------------------------------------------------------------------------
// What the tools answer with

function clip(text, max) {
  return text.length > max ? text.slice(0, max) + "…" : text;
}

export function cardView(card, full) {
  const view = { id: card.id, title: card.title, column: card.column };
  if (card.body) view.body = full ? card.body : clip(card.body, 300);
  if (card.needs_you) view.needs_you = true;
  if (card.ask_summary) view.ask_summary = card.ask_summary;
  if (card.error) view.error = card.error;
  if (card.session_id) view.session_id = card.session_id;
  if (card.remote) view.doing_elsewhere = true;
  if (card.followup) view.followup_pending = true;
  if (card.issue) view.issue = "#" + card.issue.number + (card.issue.closed ? " (closed)" : "");
  if (full) {
    if (card.coder) view.coder = card.coder;
    if (card.model_profile) view.model_profile = card.model_profile;
    if (card.worktree_dir) view.worktree_dir = card.worktree_dir;
    if (card.last_reply) view.last_reply = card.last_reply;
    view.updated_at = card.updated_at;
    view.history = card.history;
  }
  return view;
}

export function boardView(board, withCards) {
  const view = {
    id: board.id,
    name: board.name,
    workspace_dir: board.workspace_dir,
    parallel: board.parallel,
    counts: Object.fromEntries(COLUMNS.map((column) => [column, board.cards.filter((c) => c.column === column).length])),
    needs_you: board.cards.filter((c) => c.needs_you).length,
  };
  if (board.pause_hours) view.pause_hours = board.pause_hours;
  if (withCards) view.columns = Object.fromEntries(COLUMNS.map((column) => [column, columnCards(board, column).map((c) => cardView(c, false))]));
  return view;
}

/**
 * The board a tool call means: the one named (by id or name), else the one whose workspace or
 * whose card's worktree the call runs in, else the only one there is.
 */
export function resolveBoard(state, name, cwd) {
  const wanted = trimmed(name, MAX.name);
  if (wanted) {
    const board = state.boards.find((b) => b.id === wanted) || state.boards.find((b) => b.name.toLowerCase() === wanted.toLowerCase());
    if (!board) throw new Error("no board " + JSON.stringify(wanted) + "; boards: " + (state.boards.map((b) => b.id + " (" + b.name + ")").join(", ") || "none"));
    return board;
  }
  const dir = cleanDir(cwd);
  if (dir) {
    const byWorktree = state.boards.find((b) => b.cards.some((c) => c.worktree_dir && c.worktree_dir === dir));
    if (byWorktree) return byWorktree;
    const byWorkspace = state.boards.filter((b) => b.workspace_dir === dir);
    if (byWorkspace.length === 1) return byWorkspace[0];
  }
  if (state.boards.length === 1) return state.boards[0];
  if (!state.boards.length) return null;
  throw new Error("say which board with board_id; boards: " + state.boards.map((b) => b.id + " (" + b.name + ")").join(", "));
}
