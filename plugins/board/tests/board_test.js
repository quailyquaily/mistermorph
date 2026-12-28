// Unit tests of lib/board.js. They run in the plugin runtime itself: internal/plugins/board_test.go
// loads this module and calls runTests, which answers { count, failures }.

import * as B from "../lib/board.js";

let count = 0;
let failures = [];
let group = "";

function check(name, ok, detail) {
  count++;
  if (!ok) failures.push(group + ": " + name + (detail ? " — " + detail : ""));
}

function eq(name, got, want) {
  check(name, JSON.stringify(got) === JSON.stringify(want), "got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
}

function throws(name, fn, part) {
  try {
    fn();
  } catch (err) {
    check(name, String(err.message).includes(part), "threw " + JSON.stringify(err.message));
    return;
  }
  check(name, false, "did not throw");
}

// A context with a clock the test sets, ids in sequence, and a hash that is only a checksum.
function makeCtx(now, minutes) {
  const ctx = {
    now: now === undefined ? 1000000 : now,
    minutes: minutes === undefined ? 600 : minutes,
    n: 0,
    id: (prefix) => prefix + "t" + ++ctx.n,
    sha: (text) => {
      let h = 7;
      for (let i = 0; i < text.length; i++) h = (h * 31 + text.charCodeAt(i)) >>> 0;
      return "h" + h.toString(36) + "x" + text.length.toString(36) + "paddingpadding";
    },
  };
  return ctx;
}

function newBoard(ctx, args) {
  const state = B.normalize(null);
  const board = B.saveBoard(state, Object.assign({ name: "Alpha", workspace_dir: "/w/alpha" }, args || {}), ctx);
  return { state, board };
}

function add(state, board, ctx, title, extra) {
  return B.saveCard(state, Object.assign({ board_id: board.id, title }, extra || {}), ctx).card;
}

function columns(board) {
  return Object.fromEntries(B.COLUMNS.map((c) => [c, B.columnCards(board, c).map((x) => x.title)]));
}

// A host in memory: the Canvas state, and a runtime whose topics the test scripts.
function fakeHost() {
  const host = {
    stored: null,
    writes: 0,
    created: [],
    sent: [],
    sessions: {},
    failCreate: "",
    failStatus: "",
    failSend: "",
    canvas: {
      readState: async () => (host.stored === null ? null : JSON.parse(host.stored)),
      writeState: async (value) => {
        host.stored = JSON.stringify(value);
        host.writes++;
        return { revision: String(host.writes) };
      },
    },
    crypto: { randomHex: () => "r" + ++host.ids, sha256Base64URL: (text) => makeCtx().sha(text) },
    ids: 0,
    topics: {
      create: async (req) => {
        if (host.failCreate) throw new Error(host.failCreate);
        host.created.push(req);
        const n = host.created.length;
        host.sessions["console:t" + n] = { exists: true, state: "running" };
        return { topic_id: "t" + n, session_id: "console:t" + n, workspace_dir: "/state/worktrees/t" + n };
      },
      status: async (req) => {
        if (host.failStatus) throw new Error(host.failStatus);
        const sessions = {};
        for (const key of req.sessions) sessions[key] = host.sessions[key] || { exists: false };
        return { sessions };
      },
      send: async (req) => {
        if (host.failSend) throw new Error(host.failSend);
        host.sent.push(req);
        return { delivered: true, session_id: req.session_id };
      },
    },
  };
  return host;
}

function stateOf(host) {
  return B.normalize(JSON.parse(host.stored));
}

// ---------------------------------------------------------------------------------------------

function testShape() {
  group = "shape";
  const state = B.normalize({
    boards: [
      { id: "b_1", name: "One", parallel: 99, cards: [{ id: "c_1", title: "x", column: "nowhere" }, { id: "bad id" }, { id: "c_1", title: "twice" }] },
      { id: "b_2", parallel: -4 },
      { id: "has space" },
      { id: "b_1", name: "again" },
    ],
    inbox_1: { kind: "x" },
    stray: 1,
  });
  eq("boards with usable ids, once each", state.boards.map((b) => b.id), ["b_1", "b_2"]);
  eq("parallel is at most 12", state.boards[0].parallel, 12);
  eq("parallel is at least 0", state.boards[1].parallel, 0);
  eq("cards with usable ids, once each", state.boards[0].cards.map((c) => c.id), ["c_1"]);
  eq("an unknown column is todo", state.boards[0].cards[0].column, "todo");
  check("inbox keys are kept for drainInbox", "inbox_1" in state);
  check("other keys are dropped", !("stray" in state));
  eq("nothing is an empty state", B.normalize("nope").boards, []);

  const ctx = makeCtx();
  const made = newBoard(ctx);
  eq("a new board runs three at a time", made.board.parallel, B.DEFAULT_PARALLEL);
  eq("a new board has no worktrees unless asked", made.board.worktree, false);
  throws("a board needs a name", () => B.saveBoard(made.state, { name: "  " }, ctx), "needs a name");
  throws("a card needs a title", () => B.saveCard(made.state, { board_id: made.board.id, title: "" }, ctx), "needs a title");
  B.saveBoard(made.state, { id: made.board.id, parallel: 40 }, ctx);
  eq("changing one field leaves the others", [made.board.parallel, made.board.name, made.board.workspace_dir], [12, "Alpha", "/w/alpha"]);
}

function testPauseHours() {
  group = "pause hours";
  eq("one range", B.parsePauseHours("09:00-18:00"), { ranges: [[540, 1080]], error: "" });
  eq("two ranges", B.parsePauseHours("9:00-12:00, 13:30-24:00").ranges, [[540, 720], [810, 0]]);
  eq("none", B.parsePauseHours("  "), { ranges: [], error: "" });
  for (const bad of ["nine to five", "25:00-26:00", "09:00", "09:00-09:00", "09:61-10:00", "09:00-18:00,x"]) {
    const read = B.parsePauseHours(bad);
    check("invalid " + JSON.stringify(bad) + " is ignored with a note", read.ranges.length === 0 && read.error.includes("ignored"), JSON.stringify(read));
  }
  const day = { pause_hours: "09:00-18:00" };
  eq("before", B.isPaused(day, 539), false);
  eq("at the start", B.isPaused(day, 540), true);
  eq("at the end", B.isPaused(day, 1080), false);
  const night = { pause_hours: "22:00-06:00" };
  eq("past midnight, late", B.isPaused(night, 23 * 60), true);
  eq("past midnight, early", B.isPaused(night, 5 * 60), true);
  eq("past midnight, day", B.isPaused(night, 12 * 60), false);
  eq("invalid hours pause nothing", B.isPaused({ pause_hours: "whenever" }, 600), false);

  const ctx = makeCtx();
  const { state, board } = newBoard(ctx, { pause_hours: "lunch" });
  check("the board says its hours do not read", board.pause_error.includes("ignored"), board.pause_error);
  add(state, board, ctx, "a");
  eq("and starts cards all the same", B.planStarts(state, ctx).length, 1);
}

function testAutoRun() {
  group = "auto-run";
  let ctx = makeCtx();
  let { state, board } = newBoard(ctx, { parallel: 2 });
  for (const title of ["a", "b", "c"]) add(state, board, ctx, title);
  let starts = B.planStarts(state, ctx);
  eq("fills its two slots from the top of todo", columns(board), { todo: ["c"], doing: ["a", "b"], review: [], done: [] });
  eq("one start per card", starts.map((s) => s.card_id), board.cards.slice(0, 2).map((c) => c.id));
  eq("a start in flight is not started again", B.planStarts(state, ctx).length, 0);
  eq("and the third card waits", columns(board).todo, ["c"]);

  // A slot frees when a card leaves doing.
  B.applyCreateResult(state, starts[0], { topic_id: "t1", session_id: "console:t1" }, "", ctx);
  B.applyCreateResult(state, starts[1], { topic_id: "t2", session_id: "console:t2" }, "", ctx);
  B.moveCard(state, { card_id: board.cards[0].id, column: "done" }, ctx);
  starts = B.planStarts(state, ctx);
  eq("a freed slot takes the next card", starts.map((s) => s.card_id), [board.cards[2].id]);

  ctx = makeCtx();
  ({ state, board } = newBoard(ctx, { parallel: 0 }));
  add(state, board, ctx, "a");
  eq("parallel 0 starts nothing by itself", B.planStarts(state, ctx).length, 0);
  const b = add(state, board, ctx, "b");
  B.moveCard(state, { card_id: b.id, column: "doing" }, ctx);
  eq("but a card moved to doing by hand starts", B.planStarts(state, ctx).map((s) => s.card_id), [b.id]);

  ctx = makeCtx(1000000, 10 * 60);
  ({ state, board } = newBoard(ctx, { parallel: 3, pause_hours: "09:00-18:00" }));
  const a = add(state, board, ctx, "a");
  eq("pause hours start nothing by themselves", B.planStarts(state, ctx).length, 0);
  ctx.minutes = 19 * 60;
  eq("outside them the card starts", B.planStarts(state, ctx).map((s) => s.card_id), [a.id]);

  ctx = makeCtx();
  ({ state, board } = newBoard(ctx, { parallel: 1 }));
  const held = add(state, board, ctx, "held");
  const bound = add(state, board, ctx, "bound");
  const next = add(state, board, ctx, "next");
  held.hold = true;
  bound.topic_id = "t9";
  eq("a held card and one that has a conversation are passed over", B.planStarts(state, ctx).map((s) => s.card_id), [next.id]);

  ctx = makeCtx();
  ({ state, board } = newBoard(ctx, { parallel: 1 }));
  const elsewhere = add(state, board, ctx, "elsewhere");
  elsewhere.column = "doing";
  elsewhere.remote = true;
  const mine = add(state, board, ctx, "mine");
  eq("a card someone else is doing is not started, and takes no slot", B.planStarts(state, ctx).map((s) => s.card_id), [mine.id]);

  ctx = makeCtx();
  ({ state, board } = newBoard(ctx, { parallel: 0 }));
  const stuck = add(state, board, ctx, "stuck", { column: "doing" });
  B.planStarts(state, ctx);
  ctx.now += B.START_TIMEOUT_MS + 1;
  eq("a start nobody finished is not repeated", B.planStarts(state, ctx).length, 0);
  eq("its card goes back to todo", [stuck.column, stuck.hold], ["todo", true]);
  check("with the reason", stuck.error.includes("interrupted"), stuck.error);
}

function testStarting() {
  group = "starting";
  const ctx = makeCtx();
  const { state, board } = newBoard(ctx, { parallel: 0, worktree: true, coder: "codex", model_profile: "fast", name: "Launch" });
  const other = add(state, board, ctx, "Write the changelog", { column: "doing" });
  other.topic_id = "t0";
  const card = add(state, board, ctx, "Fix the login page", { body: "The button does nothing.\n", column: "doing" });
  const idle = add(state, board, ctx, "Waiting card");
  const [start] = B.planStarts(state, ctx);
  eq("the card without a conversation is started", start.card_id, card.id);
  const req = start.request;
  eq("in the board's workspace, in a new worktree, with the board's coder", [req.workspace, req.worktree, req.coder, req.model_profile], ["/w/alpha", "new", "codex", undefined]);
  eq("titled by the card", req.title, "Fix the login page");
  check("the task starts with the card", req.task.startsWith("Fix the login page\n\nThe button does nothing.\n\n---\n[Board context]\n"), req.task);
  check("the footer names the board", req.task.includes("Board: Launch (" + board.id + ")"), req.task);
  check("the footer names the card", req.task.includes("Card: " + card.id), req.task);
  check("the footer names the active sibling", req.task.includes("- " + other.id + " (doing): Write the changelog"), req.task);
  check("but not a card that waits", !req.task.includes(idle.id), req.task);
  for (const tool of B.TOOL_NAMES) check("the footer names " + tool, req.task.includes("$" + tool), req.task);
  eq("the board has the five tools", B.TOOL_NAMES.length, 5);

  B.saveBoard(state, { id: board.id, coder: "", worktree: false }, ctx);
  card.model_profile = "deep";
  const plain = B.buildCreateRequest(board, card);
  eq("without a coder the model profile is used, the card's first", [plain.coder, plain.model_profile, plain.worktree], [undefined, "deep", undefined]);
  B.saveBoard(state, { id: board.id, workspace_dir: "" }, ctx);
  eq("without a workspace there is none to send", B.buildCreateRequest(board, card).workspace, undefined);

  B.applyCreateResult(state, start, { topic_id: "t1", session_id: "console:t1", workspace_dir: "/state/worktrees/t1" }, "", ctx);
  eq("the conversation is bound to the card", [card.topic_id, card.session_id, card.worktree_dir, card.column], ["t1", "console:t1", "/state/worktrees/t1", "doing"]);
  eq("a card with a conversation is never started again", B.planStarts(state, ctx).length, 0);

  const failing = add(state, board, ctx, "No repo", { column: "doing" });
  const [failed] = B.planStarts(state, ctx);
  B.applyCreateResult(state, failed, null, "git worktree add failed: not a git repository", ctx);
  eq("a card that could not start is back in todo", [failing.column, failing.hold, failing.topic_id], ["todo", true, ""]);
  check("with the error", failing.error.includes("git worktree add failed"), failing.error);
  B.saveBoard(state, { id: board.id, parallel: 3 }, ctx);
  eq("and is not started again by itself", B.planStarts(state, ctx).some((s) => s.card_id === failing.id), false);
  B.saveCard(state, { id: failing.id, body: "now in a repository" }, ctx);
  eq("until it is edited", [failing.hold, failing.error], [false, ""]);
}

function testSettling() {
  group = "settling";
  const ctx = makeCtx(5000000);
  const { state, board } = newBoard(ctx, { parallel: 0 });
  const card = add(state, board, ctx, "work", { column: "doing" });
  card.topic_id = "t1";
  card.session_id = "console:t1";
  const at = (ms) => new Date(ms).toISOString();
  const apply = (st) => B.applyStatuses(state, { "console:t1": Object.assign({ exists: true }, st) }, ctx);

  apply({ state: "running" });
  eq("running stays in doing", [card.column, card.needs_you], ["doing", false]);

  apply({ state: "waiting", waiting_kind: "approval", ask_summary: "Run rm -rf build?" });
  eq("waiting stays in doing and needs you", [card.column, card.needs_you, card.ask_summary, card.waiting_kind], ["doing", true, "Run rm -rf build?", "approval"]);
  ctx.now += 60000;
  apply({ state: "waiting", waiting_kind: "approval", ask_summary: "Run rm -rf build?" });
  eq("however long it waits", card.column, "doing");

  apply({ state: "running" });
  eq("answered, it needs nobody", [card.needs_you, card.ask_summary], [false, ""]);

  apply({ state: "waiting", waiting_kind: "question", ask_summary: "Which one?" });
  const settled = ctx.now;
  apply({ state: "done", settled_at: at(settled), last_reply: "All green." });
  eq("just done is not yet review, and waits for nobody", [card.column, card.needs_you, card.ask_summary], ["doing", false, ""]);
  ctx.now = settled + B.SETTLE_MS - 1;
  apply({ state: "done", settled_at: at(settled), last_reply: "All green." });
  eq("3.999 s is not yet review", card.column, "doing");
  ctx.now = settled + B.SETTLE_MS;
  apply({ state: "done", settled_at: at(settled), last_reply: "All green." });
  eq("4 s settled moves to review with the reply", [card.column, card.last_reply, card.needs_you], ["review", "All green.", false]);

  // A run that starts again inside the four seconds starts the wait over.
  B.moveCard(state, { card_id: card.id, column: "doing" }, ctx);
  let done = ctx.now + 10;
  ctx.now = done + 3000;
  apply({ state: "done", settled_at: at(done), last_reply: "one" });
  apply({ state: "running" });
  done = ctx.now + 500;
  ctx.now = done + 3000;
  apply({ state: "done", settled_at: at(done), last_reply: "two" });
  eq("a new run restarts the four seconds", card.column, "doing");
  ctx.now = done + 4000;
  apply({ state: "done", settled_at: at(done), last_reply: "two" });
  eq("which then pass", [card.column, card.last_reply], ["review", "two"]);

  // What finished before the card entered doing is not its work.
  const before = ctx.now - 1;
  ctx.now += 1000;
  B.moveCard(state, { card_id: card.id, column: "doing" }, ctx);
  ctx.now += 60000;
  apply({ state: "done", settled_at: at(before), last_reply: "two" });
  eq("an old result does not move a card that came back", card.column, "doing");

  // Without settled_at the board counts from when it first saw the session done.
  apply({ state: "done", last_reply: "three" });
  eq("first seen done", card.column, "doing");
  ctx.now += 3999;
  apply({ state: "done", last_reply: "three" });
  eq("not yet", card.column, "doing");
  ctx.now += 1;
  apply({ state: "done", last_reply: "three" });
  eq("four seconds after first seen", [card.column, card.last_reply], ["review", "three"]);

  // A failed run is not work to review.
  B.moveCard(state, { card_id: card.id, column: "doing" }, ctx);
  const failed = ctx.now + 1;
  ctx.now = failed + 5000;
  apply({ state: "error", settled_at: at(failed) });
  eq("a failed run stays in doing and needs you", [card.column, card.needs_you], ["doing", true]);
  check("and says so", card.error.includes("failed"), card.error);

  apply({ exists: false });
  eq("a conversation that is gone sends the card to todo, held", [card.column, card.session_id, card.hold], ["todo", "", true]);
  check("with the reason", card.error.includes("no longer exists"), card.error);

  // Nothing but a move by the owner or a tool sets done.
  const all = B.normalize(null);
  const b2 = B.saveBoard(all, { name: "x" }, ctx);
  const c2 = add(all, b2, ctx, "y", { column: "review" });
  c2.session_id = "console:t2";
  B.applyStatuses(all, { "console:t2": { exists: true, state: "done", settled_at: at(0) } }, ctx);
  eq("a card in review is left where it is", c2.column, "review");
}

function testFollowups() {
  group = "follow-ups";
  const ctx = makeCtx();
  const { state, board } = newBoard(ctx, { parallel: 0 });
  const card = add(state, board, ctx, "work");
  throws("a card without a conversation takes none", () => B.queueFollowup(state, { card_id: card.id, text: "hi" }, ctx), "no conversation");
  card.session_id = "console:t1";
  card.topic_id = "t1";
  card.column = "review";
  throws("an empty follow-up is refused", () => B.queueFollowup(state, { card_id: card.id, text: "  " }, ctx), "no text");
  ctx.now += 500;
  B.queueFollowup(state, { card_id: card.id, text: "Also fix the tests." }, ctx);
  eq("a follow-up moves the card from review to doing", [card.column, card.followup, card.run_after], ["doing", "Also fix the tests.", ctx.now]);
  const [sent] = B.pendingFollowups(state);
  eq("and waits to be sent", sent, { card_id: card.id, session_id: "console:t1", text: "Also fix the tests." });
  eq("no conversation is started for it", B.planStarts(state, ctx).length, 0);
  B.applyFollowupResult(state, sent, { delivered: true }, "", ctx);
  eq("sent, it is cleared", [card.followup, card.column, card.error], ["", "doing", ""]);

  B.queueFollowup(state, { card_id: card.id, text: "And the docs." }, ctx);
  const [again] = B.pendingFollowups(state);
  B.applyFollowupResult(state, again, null, "runtime is restarting", ctx);
  eq("one that could not be sent goes back to review with its text", [card.column, card.followup, card.unsent], ["review", "", "And the docs."]);
  check("and the reason", card.error.includes("runtime is restarting"), card.error);
}

function testMoves() {
  group = "moves";
  const ctx = makeCtx();
  const { state, board } = newBoard(ctx, { parallel: 0 });
  const [a, b, c] = ["a", "b", "c"].map((t) => add(state, board, ctx, t));
  B.moveCard(state, { card_id: c.id, dir: "up" }, ctx);
  eq("up", columns(board).todo, ["a", "c", "b"]);
  B.moveCard(state, { card_id: a.id, dir: "down" }, ctx);
  eq("down", columns(board).todo, ["c", "a", "b"]);
  B.moveCard(state, { card_id: c.id, dir: "up" }, ctx);
  eq("up at the top stays", columns(board).todo, ["c", "a", "b"]);
  B.moveCard(state, { card_id: b.id, column: "todo", before: c.id }, ctx);
  eq("before another card", columns(board).todo, ["b", "c", "a"]);
  B.moveCard(state, { card_id: a.id, column: "review" }, ctx);
  B.moveCard(state, { card_id: c.id, column: "review" }, ctx);
  eq("a move goes to the end of the column", columns(board).review, ["a", "c"]);
  B.moveCard(state, { card_id: b.id, column: "review", before: c.id }, ctx);
  eq("or before a card of it", columns(board).review, ["a", "b", "c"]);
  B.moveCard(state, { card_id: c.id, column: "review", position: "top" }, ctx);
  eq("or to its top", columns(board).review, ["c", "a", "b"]);
  throws("an unknown column is refused", () => B.moveCard(state, { card_id: a.id, column: "later" }, ctx), "column must be");
  throws("an unknown card is refused", () => B.moveCard(state, { card_id: "c_none", column: "done" }, ctx), "no card");
  a.needs_you = true;
  a.error = "x";
  B.moveCard(state, { card_id: a.id, column: "todo" }, ctx);
  eq("a move clears the flags of the column it left", [a.needs_you, a.error], [false, ""]);
  const last = a.history[a.history.length - 1];
  eq("and is written in the card's history", [last.event, last.note], ["todo", "from review"]);
  for (let i = 0; i < 40; i++) B.moveCard(state, { card_id: a.id, column: i % 2 ? "todo" : "review" }, ctx);
  check("the history is bounded", a.history.length <= 12, String(a.history.length));
}

function testSharedFile() {
  group = "shared file";
  const ctx = makeCtx();
  const { state, board } = newBoard(ctx, { parallel: 5, worktree: true, pause_hours: "01:00-02:00", coder: "codex" });
  const z = add(state, board, ctx, "Zed", { body: "last", coder: "claude" });
  const a = add(state, board, ctx, "Ay", { body: "first", model_profile: "fast" });
  a.topic_id = "topic-secret";
  a.session_id = "console:topic-secret";
  a.worktree_dir = "/state/worktrees/secret";
  a.last_reply = "reply-secret";
  a.error = "error-secret";
  a.needs_you = true;
  a.ask_summary = "ask-secret";
  B.finalize(state, ctx);
  eq("a board that is not shared writes no file", state.outbox.order, "");

  B.saveBoard(state, { id: board.id, project_sync: true }, ctx);
  B.finalize(state, ctx);
  const key = state.outbox.order;
  check("a shared board has one file to write", /^project-[A-Za-z0-9_-]+$/.test(key), key);
  const job = state.outbox.jobs[key];
  eq("in its workspace", [job.kind, job.dir], ["project", "/w/alpha"]);
  const doc = JSON.parse(job.text);
  eq("the file holds a version and the boards", Object.keys(doc), ["boards", "version"]);
  eq("a board is its cards, id and name", Object.keys(doc.boards[0]), ["cards", "id", "name"]);
  eq("a card is the shared fields, keys in order", Object.keys(doc.boards[0].cards[0]), B.SHARED_CARD_FIELDS.slice().sort());
  eq("the shared fields are the nine", B.SHARED_CARD_FIELDS, ["id", "title", "body", "column", "order", "coder", "model_profile", "created_at", "updated_at"]);
  eq("cards are in id order", doc.boards[0].cards.map((c) => c.id), [z.id, a.id].sort());
  for (const local of ["secret", "/w/alpha", "parallel", "worktree", "pause", "01:00", "history", "topic_id", "last_reply", "needs_you"]) {
    check("nothing of this machine is in it: " + local, !job.text.includes(local), job.text);
  }
  check("it is indented for line-by-line merges", job.text.startsWith('{\n  "boards": [\n    {\n      "cards": [\n'), job.text.slice(0, 60));

  const shuffled = B.normalize(JSON.parse(JSON.stringify(state)));
  shuffled.boards[0].cards.reverse();
  eq("the same cards in another order give the same text", B.sharedExport(shuffled.boards), job.text);

  // The script wrote it.
  state.inbox_1 = { job: key, kind: "synced", hash: job.hash, seen: "123 456" };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("once written there is nothing to write", state.outbox.order, "");
  eq("and the board remembers the file", [board.sync.hash, board.sync.seen, board.sync.error], [job.hash, "123 456", ""]);
  eq("and which cards it shared", board.shared_ids.slice().sort(), [z.id, a.id].sort());

  // A change that is only this machine's does not touch the file.
  a.last_reply = "another reply";
  B.saveBoard(state, { id: board.id, parallel: 1 }, ctx);
  B.finalize(state, ctx);
  eq("a machine-local change writes nothing", state.outbox.order, "");
  ctx.now += 1000;
  B.moveCard(state, { card_id: z.id, column: "done" }, ctx);
  B.finalize(state, ctx);
  eq("a shared change does", state.outbox.order, key);
  eq("the job carries what the file was last seen as", state.outbox.jobs[key].seen, "123 456");

  // A file that does not read is left alone, and not tried again until something changes.
  const hash = state.outbox.jobs[key].hash;
  state.inbox_2 = { job: key, kind: "error", hash, message: ".mistermorph/boards.json is not valid JSON" };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  check("the board shows why", board.sync.error.includes("not valid JSON"), board.sync.error);
  eq("and does not try the same text again", state.outbox.order, "");
  B.requestProjectSync(state, { board_id: board.id });
  B.finalize(state, ctx);
  eq("until the owner asks", [state.outbox.order, board.sync.error], [key, ""]);
  state.inbox_3 = { job: key, kind: "synced", hash: state.outbox.jobs[key].hash, seen: "5 5" };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("written again", state.outbox.order, "");
  B.saveBoard(state, { id: board.id, workspace_dir: "/w/moved" }, ctx);
  B.finalize(state, ctx);
  eq("a board moved to another workspace writes its file there", Object.values(state.outbox.jobs).map((j) => [j.dir, j.seen]), [["/w/moved", ""]]);
  throws("a board that is not shared cannot be written", () => B.requestProjectSync(state, { board_id: newBoard(ctx).board.id }), "no board");
}

function testMerge() {
  group = "merge";
  const ctx = makeCtx(Date.parse("2026-01-02T00:00:00Z"));
  const { state, board } = newBoard(ctx, { parallel: 2, project_sync: true });
  const keep = add(state, board, ctx, "keep");
  const theirs = add(state, board, ctx, "theirs is newer");
  const mine = add(state, board, ctx, "mine is newer");
  const gone = add(state, board, ctx, "deleted elsewhere");
  const fresh = add(state, board, ctx, "new here");
  board.shared_ids = [keep.id, theirs.id, mine.id, gone.id, "c_deleted_here"];
  const shared = (card, over) => Object.assign(Object.fromEntries(B.SHARED_CARD_FIELDS.map((f) => [f, card[f]])), over);
  const key = "project-" + ctx.sha("/w/alpha").slice(0, 16);
  const file = {
    version: 1,
    boards: [
      {
        id: board.id,
        name: "Alpha",
        cards: [
          shared(keep, {}),
          shared(theirs, { title: "theirs, edited", column: "doing", updated_at: "2026-01-03T00:00:00.000Z" }),
          shared(mine, { title: "stale", updated_at: "2026-01-01T00:00:00.000Z" }),
          { id: "c_deleted_here", title: "came back", column: "todo", order: 9, created_at: "2026-01-01T00:00:00.000Z", updated_at: "2026-01-05T00:00:00.000Z" },
          { id: "c_added", title: "added elsewhere", body: "b", column: "todo", order: 99, created_at: "2026-01-01T00:00:00.000Z", updated_at: "2026-01-01T00:00:00.000Z", topic_id: "not-shared" },
          { id: "c_far", title: "doing elsewhere", column: "doing", order: 100, created_at: "2026-01-01T00:00:00.000Z", updated_at: "2026-01-01T00:00:00.000Z" },
        ],
      },
      { id: "b_theirs", name: "Their board", cards: [{ id: "c_x", title: "x", column: "todo", order: 1, created_at: "2026-01-01T00:00:00.000Z", updated_at: "2026-01-01T00:00:00.000Z" }] },
    ],
  };
  state.inbox_1 = { job: key, kind: "pulled", seen: "9 9", data: file };
  B.drainInbox(state, ctx);
  const byId = (id) => board.cards.find((c) => c.id === id);
  eq("the newer card of the file wins", [theirs.title, theirs.column], ["theirs, edited", "doing"]);
  eq("the newer card of this machine stays", mine.title, "mine is newer");
  check("a card deleted elsewhere is deleted", !byId(gone.id));
  check("a card this machine never shared is kept", !!byId(fresh.id));
  check("a card deleted here does not come back", !byId("c_deleted_here"));
  eq("a card added elsewhere is added, with the shared fields only", [byId("c_added").title, byId("c_added").body, byId("c_added").topic_id], ["added elsewhere", "b", ""]);
  eq("cards doing elsewhere are marked", [theirs.remote, byId("c_far").remote, byId("c_added").remote], [true, true, false]);
  eq("the file as it was read is remembered", board.sync.seen, "9 9");
  const other = B.findBoard(state, "b_theirs");
  eq("a board of the file arrives shared, in the same workspace, starting nothing", [other.name, other.workspace_dir, other.project_sync, other.parallel, other.cards.length], ["Their board", "/w/alpha", true, 0, 1]);

  const starts = B.planStarts(state, ctx).map((s) => s.card_id);
  check("nothing is started for a card someone else is doing", !starts.includes(theirs.id) && !starts.includes("c_far"), JSON.stringify(starts));
  B.finalize(state, ctx);
  const text = state.outbox.jobs[key].text;
  check("the next write keeps this machine's delete", !text.includes("c_deleted_here"));
  check("and has both sides' cards", text.includes("c_added") && text.includes(fresh.id) && text.includes("b_theirs"));
  check("and nothing local", !text.includes("remote"), text);

  B.moveCard(state, { card_id: theirs.id, column: "doing" }, ctx);
  eq("moving it to doing here takes it over", theirs.remote, false);

  // A file that is JSON but not boards changes nothing and is not written over.
  const cards = board.cards.length;
  state.inbox_2 = { job: key, kind: "pulled", seen: "1 1", data: { something: "else" } };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("a file without boards changes no card", board.cards.length, cards);
  check("and is reported", board.sync.error.includes("no boards list"), board.sync.error);
  eq("and is not written over", state.outbox.order.includes(key), false);
}

function testIssues() {
  group = "issues";
  const ctx = makeCtx();
  const { state, board } = newBoard(ctx, { parallel: 0 });
  throws("a board without a provider imports nothing", () => B.requestIssueSync(state, { board_id: board.id }), "choose GitHub");
  B.saveBoard(state, { id: board.id, issues_provider: "gh", issues_label: "agent", issues_repo: "me/alpha" }, ctx);
  B.requestIssueSync(state, { board_id: board.id });
  B.finalize(state, ctx);
  const key = "issues-" + board.id;
  eq("the import is left for the script", state.outbox.jobs[key], { kind: "issues", board: board.id, dir: "/w/alpha", provider: "gh", label: "agent", repo: "me/alpha" });

  state.inbox_1 = {
    job: key,
    kind: "issues",
    provider: "gh",
    items: [
      { number: 7, title: "Crash on start", body: "Steps…", url: "https://github.com/me/alpha/issues/7" },
      { number: 9, title: "Typo", body: null, url: "https://github.com/me/alpha/issues/9" },
      { number: 0, title: "no number" },
      { title: "nothing" },
      "junk",
    ],
  };
  B.drainInbox(state, ctx);
  eq("open issues become todo cards", columns(board).todo, ["#7 Crash on start", "#9 Typo"]);
  const seven = board.cards[0];
  eq("with the issue's text and link", seven.body, "Steps…\n\nIssue #7: https://github.com/me/alpha/issues/7");
  eq("and the issue they came from", [seven.issue.provider, seven.issue.number, seven.issue.closed], ["gh", 7, false]);
  check("the import is done", !(key in state.outbox.jobs));
  check("and dated", board.issues.synced_at !== "");

  state.inbox_2 = { job: key, kind: "issues", provider: "gh", repo: "me/alpha", items: [{ number: 7, title: "Crash on start" }, { number: 12, title: "New" }] };
  B.drainInbox(state, ctx);
  eq("an issue that has a card is not added twice", columns(board).todo, ["#7 Crash on start", "#9 Typo", "#12 New"]);

  B.deleteCard(state, { card_id: board.cards[1].id });
  state.inbox_3 = { job: key, kind: "issues", provider: "gh", repo: "me/alpha", items: [{ number: 9, title: "Typo" }] };
  B.drainInbox(state, ctx);
  eq("an issue whose card was deleted stays away", columns(board).todo, ["#7 Crash on start", "#12 New"]);

  // tea names the number "index", and gives every field as text.
  B.saveBoard(state, { id: board.id, issues_provider: "tea" }, ctx);
  state.inbox_4 = { job: key, kind: "issues", provider: "tea", repo: "me/alpha", items: [{ index: "7", title: "Gitea seven", body: "", url: "https://git.example/me/alpha/issues/7" }] };
  B.drainInbox(state, ctx);
  const tea = board.cards[board.cards.length - 1];
  eq("tea's issues are read too, apart from gh's of the same number", [tea.title, tea.issue.provider, tea.issue.number], ["#7 Gitea seven", "tea", 7]);

  B.finalize(state, ctx);
  eq("an open card closes nothing", Object.keys(state.outbox.jobs), []);
  B.moveCard(state, { card_id: seven.id, column: "done" }, ctx);
  B.finalize(state, ctx);
  eq("a card that reaches done closes its issue", state.outbox.jobs["close-" + seven.id], { kind: "close", board: board.id, card: seven.id, dir: "/w/alpha", provider: "gh", number: 7, repo: "me/alpha" });
  state.inbox_5 = { job: "close-" + seven.id, kind: "closed" };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("closed once", [seven.issue.closed, Object.keys(state.outbox.jobs)], [true, []]);

  B.moveCard(state, { card_id: tea.id, column: "done" }, ctx);
  B.finalize(state, ctx);
  state.inbox_6 = { job: "close-" + tea.id, kind: "error", message: "tea is not installed" };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("an issue that could not be closed is not tried forever", [tea.issue.close_failed, tea.issue.close_error, Object.keys(state.outbox.jobs)], [true, "tea is not installed", []]);
  B.moveCard(state, { card_id: tea.id, column: "review" }, ctx);
  B.moveCard(state, { card_id: tea.id, column: "done" }, ctx);
  B.finalize(state, ctx);
  eq("until the card reaches done again", Object.keys(state.outbox.jobs), ["close-" + tea.id]);

  state.inbox_7 = { job: key, kind: "error", message: "gh: not logged in" };
  B.drainInbox(state, ctx);
  eq("a failed import is shown on the board", board.issues.error, "gh: not logged in");
}

// An issue is one of a repository: the board's settings may change after the import, the card's
// issue may not.
function testIssueIdentity() {
  group = "issue identity";
  const ctx = makeCtx();
  const { state, board } = newBoard(ctx, { parallel: 0 });
  const key = "issues-" + board.id;
  let n = 0;
  const answer = (item) => {
    state["inbox_i" + ++n] = Object.assign({ job: key, kind: "issues" }, item);
    B.drainInbox(state, ctx);
    B.finalize(state, ctx);
  };
  const issues = () => board.cards.map((c) => [c.title, c.issue.provider, c.issue.repo, c.issue.number]);
  B.saveBoard(state, { id: board.id, issues_provider: "gh", issues_repo: "org/A" }, ctx);
  B.requestIssueSync(state, { board_id: board.id });
  answer({ provider: "gh", repo: "org/A", items: [{ number: 7, title: "Seven of A", url: "https://github.com/org/A/issues/7" }] });
  const a7 = board.cards[0];
  eq("the card keeps the repository it was imported from", issues(), [["#7 Seven of A", "gh", "org/A", 7]]);

  // The board now reads another repository.
  B.saveBoard(state, { id: board.id, issues_repo: "org/B" }, ctx);
  eq("a change of the board's repository does not move the card's issue", [a7.issue.repo, B.normalize(JSON.parse(JSON.stringify(state))).boards[0].cards[0].issue.repo], ["org/A", "org/A"]);
  answer({ provider: "gh", repo: "org/A", items: [{ number: 7, title: "Seven of A" }] });
  eq("a late list of the first repository still finds its card", issues().length, 1);
  answer({ provider: "gh", repo: "ORG/a", items: [{ number: 7, title: "Seven of A" }] });
  eq("whatever the case of the name", issues().length, 1);
  B.requestIssueSync(state, { board_id: board.id });
  eq("the next import asks for the new repository", state.outbox.jobs[key].repo, "org/B");
  answer({ provider: "gh", repo: "org/B", items: [{ number: 7, title: "Seven of B", url: "https://github.com/org/B/issues/7" }] });
  eq("the same number of the other repository is another issue", issues(), [
    ["#7 Seven of A", "gh", "org/A", 7],
    ["#7 Seven of B", "gh", "org/B", 7],
  ]);
  const b7 = board.cards[1];
  answer({ provider: "gh", repo: "org/B", items: [{ number: 7, title: "Seven of B" }] });
  eq("and is imported once", issues().length, 2);

  // An answer of a script that names no repository is of the job it answers.
  B.requestIssueSync(state, { board_id: board.id });
  B.saveBoard(state, { id: board.id, issues_repo: "org/C" }, ctx);
  answer({ provider: "gh", items: [{ number: 8, title: "Eight" }] });
  eq("an answer without a repository is of the job that was asked", issues()[2], ["#8 Eight", "gh", "org/B", 8]);
  B.deleteCard(state, { card_id: board.cards[2].id });
  B.saveBoard(state, { id: board.id, issues_repo: "org/B" }, ctx);

  // Done closes the issue of the card, where it came from.
  B.moveCard(state, { card_id: a7.id, column: "done" }, ctx);
  B.finalize(state, ctx);
  eq("done closes the issue in the repository the card came from", state.outbox.jobs["close-" + a7.id], { kind: "close", board: board.id, card: a7.id, dir: "/w/alpha", provider: "gh", number: 7, repo: "org/A" });
  check("and no other", !("close-" + b7.id in state.outbox.jobs), JSON.stringify(Object.keys(state.outbox.jobs)));
  answer({ job: "close-" + a7.id, kind: "closed" });
  eq("the other repository's issue stays open", [a7.issue.closed, b7.issue.closed], [true, false]);

  // Another provider is another issue too, and a card keeps its own.
  B.saveBoard(state, { id: board.id, issues_provider: "tea" }, ctx);
  answer({ provider: "tea", repo: "org/B", items: [{ index: "7", title: "Seven of Gitea" }] });
  eq("the same number of another provider is another issue", issues()[2], ["#7 Seven of Gitea", "tea", "org/B", 7]);
  B.moveCard(state, { card_id: b7.id, column: "done" }, ctx);
  B.finalize(state, ctx);
  eq("a card closes its issue with the provider it came from", [state.outbox.jobs["close-" + b7.id].provider, state.outbox.jobs["close-" + b7.id].repo], ["gh", "org/B"]);
  answer({ job: "close-" + b7.id, kind: "closed" });

  // A deleted card holds back its own issue only.
  const t7 = board.cards[2];
  B.deleteCard(state, { card_id: t7.id });
  eq("a deleted card's issue is written down with its repository", board.issues.dismissed, [
    { provider: "gh", repo: "org/B", number: 8 },
    { provider: "tea", repo: "org/B", number: 7 },
  ]);
  answer({ provider: "tea", repo: "org/B", items: [{ index: "7", title: "Seven of Gitea" }] });
  eq("it stays away", issues().length, 2);
  answer({ provider: "tea", repo: "org/D", items: [{ index: "7", title: "Seven of D" }] });
  answer({ provider: "gh", repo: "org/D", items: [{ number: 8, title: "Eight of D" }] });
  eq("the same numbers of another repository do not", issues().slice(2), [
    ["#7 Seven of D", "tea", "org/D", 7],
    ["#8 Eight of D", "gh", "org/D", 8],
  ]);

  // A board that names no repository reads its workspace's own. The script says which that is,
  // and the cards keep it: from then on nothing follows the board's folder or settings.
  const own = newBoard(ctx, { parallel: 0, issues_provider: "gh" });
  const ownKey = "issues-" + own.board.id;
  const ownIssues = () => own.board.cards.map((c) => [c.title, c.issue.repo]);
  const listed = (name, repo, items) => {
    own.state["inbox_o" + ++n] = Object.assign({ job: ownKey, kind: "issues", provider: "gh", items }, repo === undefined ? {} : { repo });
    B.drainInbox(own.state, ctx);
    B.finalize(own.state, ctx);
  };
  B.requestIssueSync(own.state, { board_id: own.board.id });
  eq("the job of a board that names no repository names none", own.state.outbox.jobs[ownKey].repo, "");
  listed("A", "me/A", [{ number: 12, title: "Twelve of A", url: "https://github.com/me/A/issues/12" }]);
  eq("the card keeps the repository the script says it listed", ownIssues(), [["#12 Twelve of A", "me/A"]]);
  const a12 = own.board.cards[0];
  // The board moves to another folder, whose repository is another one.
  B.saveBoard(own.state, { id: own.board.id, workspace_dir: "/w/beta" }, ctx);
  B.requestIssueSync(own.state, { board_id: own.board.id });
  listed("B", "me/B", [{ number: 12, title: "Twelve of B", url: "https://github.com/me/B/issues/12" }]);
  eq("the same number of the new folder's repository is another issue", ownIssues(), [
    ["#12 Twelve of A", "me/A"],
    ["#12 Twelve of B", "me/B"],
  ]);
  listed("B", "ME/b", [{ number: 12, title: "Twelve of B" }]);
  listed("A", "me/A", [{ number: 12, title: "Twelve of A" }]);
  eq("and each is imported once", ownIssues().length, 2);
  B.moveCard(own.state, { card_id: a12.id, column: "done" }, ctx);
  B.finalize(own.state, ctx);
  eq("done closes the first folder's issue in its own repository, from wherever the board is now", own.state.outbox.jobs["close-" + a12.id], {
    kind: "close",
    board: own.board.id,
    card: a12.id,
    dir: "/w/beta",
    provider: "gh",
    number: 12,
    repo: "me/A",
  });
  eq("and no other", Object.keys(own.state.outbox.jobs), ["close-" + a12.id]);
  B.saveBoard(own.state, { id: own.board.id, issues_repo: "me/C" }, ctx);
  B.finalize(own.state, ctx);
  eq("nor does naming a repository later move it", own.state.outbox.jobs["close-" + a12.id].repo, "me/A");
  // A deleted card holds back its own repository's issue only.
  B.deleteCard(own.state, { card_id: own.board.cards[1].id });
  eq("a deleted card's issue is written down with the listed repository", own.board.issues.dismissed, [{ provider: "gh", repo: "me/B", number: 12 }]);
  listed("B", "me/B", [{ number: 12, title: "Twelve of B" }]);
  listed("D", "me/D", [{ number: 12, title: "Twelve of D" }]);
  eq("it stays away, and the same number elsewhere does not", ownIssues(), [
    ["#12 Twelve of A", "me/A"],
    ["#12 Twelve of D", "me/D"],
  ]);

  // A list that does not say which repository it is of makes no cards.
  const lost = newBoard(ctx, { parallel: 0, issues_provider: "gh" });
  const lostKey = "issues-" + lost.board.id;
  for (const [name, extra] of [
    ["an empty repository", { repo: "" }],
    ["a repository of spaces", { repo: "   " }],
    ["no repository", {}],
    ["a repository that is no text", { repo: 5 }],
  ]) {
    B.requestIssueSync(lost.state, { board_id: lost.board.id });
    lost.state.inbox_1 = Object.assign({ job: lostKey, kind: "issues", provider: "gh", items: [{ number: 3, title: "Three" }] }, extra);
    B.drainInbox(lost.state, ctx);
    B.finalize(lost.state, ctx);
    eq("a list with " + name + " makes no cards", [lost.board.cards.length, lost.board.issues.synced_at, lost.state.outbox.order], [0, "", ""]);
    check("a list with " + name + " is an error on the board", lost.board.issues.error.includes("which repository"), lost.board.issues.error);
  }
  eq("importIssues itself makes no card of no repository", [B.importIssues(lost.state, lost.board, "gh", "", [{ number: 3, title: "Three" }], ctx), B.importIssues(lost.state, lost.board, "gh", undefined, [{ number: 3, title: "Three" }], ctx), lost.board.cards.length], [-1, -1, 0]);
  // Not even of the repository the board names by then: the list was not read from it.
  B.requestIssueSync(lost.state, { board_id: lost.board.id });
  B.saveBoard(lost.state, { id: lost.board.id, issues_repo: "me/later" }, ctx);
  lost.state.inbox_2 = { job: lostKey, kind: "issues", provider: "gh", items: [{ number: 3, title: "Three" }] };
  B.drainInbox(lost.state, ctx);
  eq("a list of no repository is not taken for the repository the board names later", lost.board.cards.length, 0);

  // An answer that is not a list of a known provider imports nothing.
  for (const [name, item] of [
    ["an unknown provider", { provider: "hub", repo: "org/B", items: [{ number: 40, title: "x" }] }],
    ["no provider", { repo: "org/B", items: [{ number: 41, title: "x" }] }],
    ["items that are no list", { provider: "gh", repo: "org/B", items: { number: 42, title: "x" } }],
    ["no items", { provider: "gh", repo: "org/B" }],
  ]) {
    const before = JSON.stringify(board.cards);
    answer(item);
    check("an answer with " + name + " imports nothing, and says so", JSON.stringify(board.cards) === before && board.issues.error.includes("did not read"), board.issues.error);
  }
  state.inbox_junk1 = "pulled";
  state.inbox_junk2 = ["issues"];
  state.inbox_junk3 = { kind: "issues", provider: "gh", items: [{ number: 43, title: "no job" }] };
  const before = JSON.stringify(state.boards);
  B.drainInbox(state, ctx);
  eq("an answer that is no object, or names no job, is dropped", [JSON.stringify(state.boards) === before, Object.keys(state).filter((k) => k.startsWith("inbox_"))], [true, []]);

  // State of before issues kept their repository: bound once to what is known of where the
  // issue came from, then fixed.
  const old = B.normalize({
    boards: [
      {
        id: "b_old",
        name: "Old",
        workspace_dir: "/w/old",
        issues: { provider: "gh", repo: "org/A", dismissed: [9, { provider: "tea", repo: "org/Z", number: 4 }, "junk", { number: 5 }] },
        cards: [
          { id: "c_old", title: "#7 Old seven", issue: { provider: "gh", number: 7 } },
          { id: "c_url", title: "#8 Old eight", issue: { provider: "gh", number: 8, url: "https://github.com/org/Elsewhere/issues/8" } },
        ],
      },
      { id: "b_off", name: "Off", issues: { dismissed: [9] } },
    ],
  });
  const ob = old.boards[0];
  eq("an old card's issue takes the repository the board names", ob.cards[0].issue.repo, "org/A");
  eq("or rather the one its own link names", ob.cards[1].issue.repo, "org/Elsewhere");
  eq("an old dismissed number takes the board's provider and repository", ob.issues.dismissed, [
    { provider: "gh", repo: "org/A", number: 9 },
    { provider: "tea", repo: "org/Z", number: 4 },
  ]);
  eq("on a board without a provider it waits", old.boards[1].issues.dismissed, [9]);
  B.saveBoard(old, { id: "b_old", issues_repo: "org/B" }, ctx);
  const again = B.normalize(JSON.parse(JSON.stringify(old)));
  eq("and is fixed from then on", [again.boards[0].cards[0].issue.repo, again.boards[0].issues.dismissed[0].repo], ["org/A", "org/A"]);
  old.inbox_1 = { job: "issues-b_old", kind: "issues", provider: "gh", repo: "org/B", items: [{ number: 7, title: "Seven of B" }, { number: 9, title: "Nine of B" }] };
  B.drainInbox(old, ctx);
  eq("so the other repository's issues are their own", ob.cards.filter((c) => c.id !== "c_url").map((c) => [c.title, c.issue.repo]), [["#7 Old seven", "org/A"], ["#7 Seven of B", "org/B"], ["#9 Nine of B", "org/B"]]);
  B.moveCard(old, { card_id: "c_old", column: "done" }, ctx);
  B.finalize(old, ctx);
  eq("and the old card closes its issue where it was", old.outbox.jobs["close-c_old"].repo, "org/A");

  // Cards imported from "the workspace's own repository" by no name (repo ""), on a board that
  // names none: the link written down at the import says which it was. Without one the issue is
  // of no known repository, and is never taken for the one the board reads now.
  const legacyIssue = (id, number, extra) => ({ id, title: "#" + number + " " + id, issue: Object.assign({ provider: "gh", repo: "", number }, extra) });
  const unbound = B.normalize({
    boards: [
      {
        id: "b_own",
        name: "Own",
        workspace_dir: "/w/b-now",
        issues: { provider: "gh", repo: "", dismissed: [5, { provider: "gh", repo: "", number: 6 }] },
        cards: [
          legacyIssue("c_link", 12, { url: "https://github.com/me/A/issues/12" }),
          legacyIssue("c_ghe", 13, { url: "https://git.corp.example/me/A/issues/13" }),
          legacyIssue("c_none", 14, {}),
          legacyIssue("c_other", 15, { url: "https://github.com/me/A/issues/99" }),
          legacyIssue("c_pull", 16, { url: "https://github.com/me/A/pull/16" }),
          { id: "c_tea", title: "#17 tea", issue: { provider: "tea", repo: "", number: 17, url: "https://git.example/gitea/me/A/issues/17" } },
          { id: "c_null", title: "#18 null", issue: { provider: "gh", number: 18 } },
        ],
      },
    ],
  });
  const ub = unbound.boards[0];
  const repos = (b) => Object.fromEntries(b.cards.map((c) => [c.id, c.issue.repo]));
  eq("an issue of no named repository takes the one its link names, or none", repos(ub), {
    c_link: "me/A",
    c_ghe: "git.corp.example/me/A",
    c_none: "",
    c_other: "",
    c_pull: "",
    c_tea: "me/A",
    c_null: "",
  });
  eq("an old dismissed number waits for a board that names a repository", ub.issues.dismissed, [5, { provider: "gh", repo: "", number: 6 }]);
  // The board names a repository now, and another folder: nothing moves.
  B.saveBoard(unbound, { id: "b_own", issues_repo: "me/B", workspace_dir: "/w/b-later" }, ctx);
  const reread = B.normalize(JSON.parse(JSON.stringify(unbound))).boards[0];
  eq("naming a repository later binds none of them to it", [repos(reread).c_none, repos(reread).c_other, repos(reread).c_null, repos(reread).c_link], ["", "", "", "me/A"]);
  unbound.inbox_1 = { job: "issues-b_own", kind: "issues", provider: "gh", repo: "me/B", items: [12, 14, 5, 6].map((number) => ({ number, title: "of B" })) };
  B.drainInbox(unbound, ctx);
  eq("the same numbers of the repository the board reads now are issues of their own", ub.cards.slice(7).map((c) => [c.title, c.issue.repo]), [
    ["#12 of B", "me/B"],
    ["#14 of B", "me/B"],
    ["#5 of B", "me/B"],
    ["#6 of B", "me/B"],
  ]);
  unbound.inbox_2 = { job: "issues-b_own", kind: "issues", provider: "gh", repo: "ME/a", items: [{ number: 12, title: "of A" }] };
  B.drainInbox(unbound, ctx);
  eq("and the linked one is found again in its own", ub.cards.length, 11);
  for (const id of ["c_link", "c_none", "c_other"]) B.moveCard(unbound, { card_id: id, column: "done" }, ctx);
  B.finalize(unbound, ctx);
  eq("done closes only an issue of a known repository, there", Object.keys(unbound.outbox.jobs).filter((k) => k.startsWith("close-")).map((k) => [k, unbound.outbox.jobs[k].repo]), [["close-c_link", "me/A"]]);
  const none = B.findCard(unbound, "c_none").card;
  check("the other cards say that their issue was not closed, and why", none.issue.close_failed && !none.issue.closed && none.issue.close_error.includes("which repository") && B.findCard(unbound, "c_other").card.issue.close_failed, JSON.stringify(none.issue));
  B.moveCard(unbound, { card_id: "c_none", column: "review" }, ctx);
  B.moveCard(unbound, { card_id: "c_none", column: "done" }, ctx);
  B.finalize(unbound, ctx);
  check("also when done again", !("close-c_none" in unbound.outbox.jobs) && none.issue.close_failed);
  const dismissedBefore = ub.issues.dismissed.length;
  B.deleteCard(unbound, { card_id: "c_none" });
  eq("deleting such a card holds back no issue", ub.issues.dismissed.length, dismissedBefore);
}

// A .mistermorph/boards.json that is not a boards file through and through changes nothing here
// and is never written over.
function testInvalidSharedFile() {
  group = "invalid shared file";
  const ctx = makeCtx(Date.parse("2026-01-02T00:00:00Z"));
  const { state, board } = newBoard(ctx, { parallel: 2, project_sync: true });
  const second = B.saveBoard(state, { name: "Beta", workspace_dir: "/w/alpha", project_sync: true }, ctx);
  const one = add(state, board, ctx, "one");
  const two = add(state, board, ctx, "two", { column: "review" });
  const beta = add(state, second, ctx, "beta card");
  const key = "project-" + ctx.sha("/w/alpha").slice(0, 16);
  B.finalize(state, ctx);
  state.inbox_0 = { job: key, kind: "synced", hash: state.outbox.jobs[key].hash, seen: "7 7" };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("the boards are shared", [state.outbox.order, board.shared_ids.length, second.shared_ids.length, board.sync.seen], ["", 2, 1, "7 7"]);

  const sharedCard = (card, over) => Object.assign(Object.fromEntries(B.SHARED_CARD_FIELDS.map((f) => [f, card[f]])), over);
  const good = () => ({
    version: 1,
    boards: [
      { id: board.id, name: "Alpha", cards: [sharedCard(one, { title: "one, edited", updated_at: "2026-02-01T00:00:00.000Z" })] },
      { id: second.id, name: "Beta", cards: [sharedCard(beta, {})] },
    ],
  });
  const doc = (change) => {
    const d = good();
    change(d);
    return d;
  };
  const cases = [
    ["a text", '{"boards":[]}', "no boards list"],
    ["a list", [{ id: board.id, cards: [] }], "no boards list"],
    ["null", null, "no boards list"],
    ["nothing", undefined, "no boards list"],
    ["boards: null", doc((d) => (d.boards = null)), "no boards list"],
    ["boards that are an object", doc((d) => (d.boards = { 0: d.boards[0] })), "no boards list"],
    ["boards that are a text", doc((d) => (d.boards = "[]")), "no boards list"],
    ["another version", doc((d) => (d.version = 2)), "version"],
    ["a version that is a text", doc((d) => (d.version = "1")), "version"],
    ["cards: null", doc((d) => (d.boards[0].cards = null)), "board 1 has no cards list"],
    ["a board without cards", doc((d) => delete d.boards[1].cards), "board 2 has no cards list"],
    ["cards that are an object", doc((d) => (d.boards[0].cards = {})), "board 1 has no cards list"],
    ["cards that are a text", doc((d) => (d.boards[0].cards = "[]")), "board 1 has no cards list"],
    ["a board that is a text", doc((d) => (d.boards[1] = "b_x")), "board 2 is not an object"],
    ["a board that is null", doc((d) => (d.boards[0] = null)), "board 1 is not an object"],
    ["a board that is a list", doc((d) => (d.boards[0] = [])), "board 1 is not an object"],
    ["a board without an id", doc((d) => delete d.boards[0].id), "board 1 has no valid id"],
    ["a board with an id that is not one", doc((d) => (d.boards[1].id = "b x/../y")), "board 2 has no valid id"],
    ["a board named by a number", doc((d) => (d.boards[0].name = 5)), "name that is not text"],
    ["a board twice", doc((d) => d.boards.push({ id: board.id, cards: [] })), "twice"],
    ["a card that is a text", doc((d) => d.boards[0].cards.push("c_x")), "card 2 of board 1 is not an object"],
    ["a card that is null", doc((d) => (d.boards[0].cards[0] = null)), "card 1 of board 1 is not an object"],
    ["a card without an id", doc((d) => delete d.boards[0].cards[0].id), "card 1 of board 1 has no valid id"],
    ["a card with a number for an id", doc((d) => (d.boards[1].cards[0].id = 12)), "card 1 of board 2 has no valid id"],
    ["a card twice", doc((d) => d.boards[0].cards.push(d.boards[0].cards[0])), "twice"],
    ["a card with a title that is not text", doc((d) => (d.boards[0].cards[0].title = { a: 1 })), "title that is not text"],
    ["a card with a date that is not text", doc((d) => (d.boards[0].cards[0].updated_at = 99999999999999)), "updated_at that is not text"],
    ["a card with an order that is not a number", doc((d) => (d.boards[0].cards[0].order = "1")), "order that is not a number"],
    ["a card in an unknown column", doc((d) => (d.boards[0].cards[0].column = "archive")), "unknown column"],
    ["a valid board before a broken one", doc((d) => d.boards.push({ id: "b_new", name: "New", cards: [] }, { id: "b_bad", cards: null })), "board 4 has no cards list"],
  ];
  const picture = () => JSON.stringify(state.boards.map((b) => [b.id, b.name, b.shared_ids, b.sync.seen, b.sync.hash, b.cards]));
  const before = picture();
  let n = 0;
  for (const [name, data, part] of cases) {
    check("it is a problem: " + name, B.sharedProblem(data).includes(part), B.sharedProblem(data));
    state["inbox_x" + ++n] = { job: key, kind: "pulled", seen: "66 " + n, data };
    if (data === undefined) delete state["inbox_x" + n].data;
    B.drainInbox(state, ctx);
    B.finalize(state, ctx);
    eq(name + ": no board, card, column or shared id changes, and the file does not count as seen", picture(), before);
    check(name + ": both boards of the workspace say why", board.sync.error.includes(part) && second.sync.error.includes(part) && board.sync.error.includes("left as it is"), board.sync.error);
    eq(name + ": nothing is asked to be written", state.outbox.order, "");
  }
  eq("the columns are as they were", [columns(board).todo, columns(board).review, columns(second).todo], [["one"], ["two"], ["beta card"]]);
  eq("no board of a refused file arrived", state.boards.length, 2);

  // A card changes: the script is asked again, and still with the file this machine last took in,
  // so it hands the broken file back instead of writing over it.
  ctx.now += 1000;
  add(state, board, ctx, "three");
  B.finalize(state, ctx);
  eq("a later write still names the file last taken in", [state.outbox.order, state.outbox.jobs[key].seen], [key, "7 7"]);
  state.inbox_y1 = { job: key, kind: "pulled", seen: "66 1", data: cases[9][1] };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("handed back, it is refused again and not written", [state.outbox.order, board.sync.seen, board.cards.length, board.sync.error.includes("no cards list")], ["", "7 7", 3, true]);
  B.requestProjectSync(state, { board_id: board.id });
  B.finalize(state, ctx);
  eq("the owner asking does not make it seen either", state.outbox.jobs[key].seen, "7 7");

  // Fixed by its owner, the file is taken in as ever.
  eq("a file as this board writes it is no problem", [B.sharedProblem(good()), B.sharedProblem(JSON.parse(state.outbox.jobs[key].text)), B.sharedProblem({ boards: [] })], ["", "", ""]);
  state.inbox_y2 = { job: key, kind: "pulled", seen: "8 8", data: good() };
  B.drainInbox(state, ctx);
  eq("a file that reads is taken in", [one.title, board.sync.seen, board.sync.error, second.sync.error], ["one, edited", "8 8", "", ""]);
  eq("with its deletions", columns(board), { todo: ["one, edited", "three"], doing: [], review: [], done: [] });
  B.finalize(state, ctx);
  check("and the next write has this machine's new card", state.outbox.jobs[key].text.includes("three") && state.outbox.jobs[key].seen === "8 8");
}

// A boards file that reads but cannot be taken in whole is refused whole too: an id is one thing
// in the file and on this machine, so nothing of an accepted file is ever left out and then lost
// with the next write.
function testSharedConflict() {
  group = "shared file conflict";
  const ctx = makeCtx(Date.parse("2026-01-02T00:00:00Z"));
  const { state, board } = newBoard(ctx, { parallel: 2, project_sync: true });
  const second = B.saveBoard(state, { name: "Beta", workspace_dir: "/w/alpha", project_sync: true }, ctx);
  const priv = B.saveBoard(state, { name: "Private", workspace_dir: "/w/alpha" }, ctx);
  const far = B.saveBoard(state, { name: "Far", workspace_dir: "/w/far", project_sync: true }, ctx);
  const one = add(state, board, ctx, "one");
  const beta = add(state, second, ctx, "beta card");
  const privCard = add(state, priv, ctx, "private card");
  const farCard = add(state, far, ctx, "far card");
  const key = "project-" + ctx.sha("/w/alpha").slice(0, 16);
  const farKey = "project-" + ctx.sha("/w/far").slice(0, 16);
  B.finalize(state, ctx);
  state.inbox_0 = { job: key, kind: "synced", hash: state.outbox.jobs[key].hash, seen: "7 7" };
  state.inbox_1 = { job: farKey, kind: "synced", hash: state.outbox.jobs[farKey].hash, seen: "9 9" };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("the boards are shared", [state.outbox.order, board.sync.seen, far.sync.seen], ["", "7 7", "9 9"]);

  const card = (id, over) => Object.assign({ id, title: "card " + id, body: "", column: "todo", order: 1, coder: "", model_profile: "", created_at: "2026-01-01T00:00:00.000Z", updated_at: "2026-03-01T00:00:00.000Z" }, over);
  const mine = (c, over) => Object.assign(Object.fromEntries(B.SHARED_CARD_FIELDS.map((f) => [f, c[f]])), over);
  const file = (alpha, betaCards, more) => ({
    version: 1,
    boards: [{ id: board.id, name: "Alpha", cards: alpha }, { id: second.id, name: "Beta", cards: betaCards }].concat(more || []),
  });
  const cases = [
    ["a new card in two boards", file([mine(one), card("c_dup")], [mine(beta), card("c_dup", { title: "the other" })]), "has the card c_dup twice"],
    ["a card of one board also in the other", file([mine(one)], [mine(beta), mine(one, { title: "moved?" })]), "twice"],
    ["a card in a board that is new here and in one that is not", file([mine(one), card("c_dup")], [mine(beta)], [{ id: "b_new", name: "New", cards: [card("c_dup")] }]), "has the card c_dup twice"],
    ["an id that is a board and a card", file([mine(one), card("b_new")], [mine(beta)], [{ id: "b_new", name: "New", cards: [] }]), "for a board and for a card"],
    ["a card that is here a card of the other board", file([mine(one), mine(beta)], []), "card of another board"],
    ["a card that is here a card of a board that is not shared", file([mine(one), card(privCard.id)], [mine(beta)]), "card of another board"],
    ["a card that is here a card of another workspace", file([mine(one)], [mine(beta), card(farCard.id)]), "card of another board"],
    ["a card with the id of a board here", file([mine(one), card(far.id)], [mine(beta)]), "id of a board"],
    ["a board that is here of another workspace", file([mine(one)], [mine(beta)], [{ id: far.id, name: "Far", cards: [card("c_x")] }]), "not shared in this folder"],
    ["a board that is here not shared", file([mine(one)], [mine(beta)], [{ id: priv.id, name: "Private", cards: [] }]), "not shared in this folder"],
    ["a board with the id of a card here", file([mine(one)], [mine(beta)], [{ id: farCard.id, name: "?", cards: [] }]), "id of a card"],
  ];
  const picture = () => JSON.stringify(state.boards.map((b) => [b.id, b.name, b.shared_ids, b.sync.seen, b.sync.hash, b.cards]));
  const before = picture();
  let n = 0;
  for (const [name, data, part] of cases) {
    // Handed back by the script twice, as two flushes would.
    for (const round of [1, 2]) {
      state["inbox_x" + ++n] = { job: key, kind: "pulled", seen: "66 " + n, data };
      B.drainInbox(state, ctx);
      B.finalize(state, ctx);
      eq(name + ", " + round + ": no board, card or shared id changes, and the file does not count as seen", picture(), before);
      check(name + ", " + round + ": the boards of the workspace say why", board.sync.error.includes(part) && second.sync.error.includes(part) && board.sync.error.includes("left as it is"), board.sync.error);
      eq(name + ", " + round + ": nothing is asked to be written", state.outbox.order, "");
    }
    eq(name + ": boards of other folders say nothing", [far.sync.error, priv.sync.error], ["", ""]);
  }
  check("the first of these is a problem of the file itself", B.sharedProblem(cases[0][1]).includes("twice") && B.sharedProblem(cases[3][1]).includes("for a board and for a card"));
  eq("the others read as a boards file", cases.slice(4).map((c) => B.sharedProblem(c[1])), cases.slice(4).map(() => ""));

  // A later change here still names the file last taken in, so the refused one is not written over.
  ctx.now += 1000;
  add(state, board, ctx, "three");
  B.finalize(state, ctx);
  eq("a later write still names the file last taken in", [state.outbox.order, state.outbox.jobs[key].seen], [key, "7 7"]);
  state.inbox_y1 = { job: key, kind: "pulled", seen: "66 1", data: cases[0][1] };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("handed back, it is refused again and not written", [state.outbox.order, board.sync.seen, board.cards.length, second.cards.length], ["", "7 7", 2, 1]);

  // Fixed by its owner (the second card has an id of its own), the file is taken in whole.
  state.inbox_y2 = { job: key, kind: "pulled", seen: "8 8", data: file([mine(one), card("c_dup")], [mine(beta), card("c_dup2", { title: "the other" })], [{ id: "b_new", name: "New", cards: [card("c_n1")] }]) };
  B.drainInbox(state, ctx);
  const fresh = B.findBoard(state, "b_new");
  eq("every card of a file that is taken in is there", [board.cards.map((c) => c.id).includes("c_dup"), second.cards.map((c) => c.title), fresh && fresh.cards.map((c) => c.id), board.sync.seen, board.sync.error], [true, ["beta card", "the other"], ["c_n1"], "8 8", ""]);
  B.finalize(state, ctx);
  const text = state.outbox.jobs[key].text;
  check("and in the next write, with this machine's new card", ["c_dup", "c_dup2", "c_n1", "three"].every((part) => text.includes(part)), text);

  // A card this machine deleted is the one thing a file has that is not taken in: the next write
  // deletes it there.
  state.inbox_y3 = { job: key, kind: "synced", hash: state.outbox.jobs[key].hash, seen: "10 10" };
  B.drainInbox(state, ctx);
  B.deleteCard(state, { card_id: "c_dup2" });
  B.finalize(state, ctx);
  const theirs = JSON.parse(text);
  state.inbox_y4 = { job: key, kind: "pulled", seen: "11 11", data: theirs };
  B.drainInbox(state, ctx);
  B.finalize(state, ctx);
  eq("a card deleted here stays deleted, and the file is taken in", [B.findCard(state, "c_dup2"), board.sync.seen, board.sync.error, state.outbox.jobs[key].text.includes("c_dup2")], [null, "11 11", "", false]);

  // No room: more cards or boards than a board or the state holds.
  const full = newBoard(ctx, { parallel: 0, project_sync: true });
  for (let i = 0; i < 399; i++) add(full.state, full.board, ctx, "local " + i);
  const fullKey = "project-" + ctx.sha("/w/alpha").slice(0, 16);
  const pull = (data, seen) => {
    full.state.inbox_p = { job: fullKey, kind: "pulled", seen, data };
    B.drainInbox(full.state, ctx);
  };
  pull({ boards: [{ id: full.board.id, name: "Alpha", cards: [card("c_a"), card("c_b")] }] }, "1 1");
  eq("a file with more new cards than the board has room for is refused whole", [full.board.cards.length, full.board.sync.seen, full.board.sync.error.includes("more than 400 cards")], [399, "", true]);
  pull({ boards: [{ id: full.board.id, name: "Alpha", cards: [card("c_a")] }] }, "2 2");
  eq("one that fits is taken in", [full.board.cards.length, full.board.sync.seen, full.board.sync.error], [400, "2 2", ""]);
  for (let i = 1; i < 24; i++) B.saveBoard(full.state, { name: "Board " + i }, ctx);
  pull({ boards: [{ id: full.board.id, name: "Alpha", cards: [card("c_a")] }, { id: "b_extra", name: "Extra", cards: [card("c_e")] }] }, "3 3");
  eq("a file with a board there is no room for is refused whole", [full.state.boards.length, B.findCard(full.state, "c_e"), full.board.sync.seen, full.board.sync.error.includes("room for 24 boards")], [24, null, "2 2", true]);
}

function testWorktrees() {
  group = "worktrees";
  const ctx = makeCtx();
  const { state, board } = newBoard(ctx, { parallel: 0 });
  const card = add(state, board, ctx, "work", { column: "done" });
  throws("a card without a worktree has none to remove", () => B.requestWorktreeCleanup(state, { card_id: card.id }), "no worktree");
  card.worktree_dir = "/state/worktrees/t1";
  B.requestWorktreeCleanup(state, { card_id: card.id, force: true });
  B.finalize(state, ctx);
  const key = "worktree-" + card.id;
  eq("the removal is left for the script", state.outbox.jobs[key], { kind: "worktree", board: board.id, card: card.id, repo: "/w/alpha", dir: "/state/worktrees/t1", force: true });
  state.inbox_1 = { job: key, kind: "error", message: "contains modified or untracked files" };
  B.drainInbox(state, ctx);
  eq("a refusal is shown on the card, which keeps its worktree", [card.error, card.worktree_dir, key in state.outbox.jobs], ["contains modified or untracked files", "/state/worktrees/t1", false]);
  B.requestWorktreeCleanup(state, { card_id: card.id });
  state.inbox_2 = { job: key, kind: "worktree" };
  B.drainInbox(state, ctx);
  eq("removed, the card has none", [card.worktree_dir, card.error], ["", ""]);
  B.deleteCard(state, { card_id: card.id });
  state.outbox.jobs[key] = { kind: "worktree", card: card.id };
  B.finalize(state, ctx);
  eq("a job for a card that is gone is dropped", Object.keys(state.outbox.jobs), []);
}

function testTools() {
  group = "tools";
  const ctx = makeCtx();
  const state = B.normalize(null);
  eq("no board resolves to none", B.resolveBoard(state, "", "/w/alpha"), null);
  const alpha = B.saveBoard(state, { name: "Alpha", workspace_dir: "/w/alpha/" }, ctx);
  eq("the only board is meant", B.resolveBoard(state, "", "/elsewhere").id, alpha.id);
  eq("a trailing slash is not part of the folder", alpha.workspace_dir, "/w/alpha");
  const beta = B.saveBoard(state, { name: "Beta", workspace_dir: "/w/beta" }, ctx);
  eq("by id", B.resolveBoard(state, beta.id, "").id, beta.id);
  eq("by name", B.resolveBoard(state, "beta", "").id, beta.id);
  eq("by the workspace the call runs in", B.resolveBoard(state, "", "/w/beta").id, beta.id);
  const card = add(state, beta, ctx, "work");
  card.worktree_dir = "/state/worktrees/t1";
  eq("by the worktree of one of its cards", B.resolveBoard(state, "", "/state/worktrees/t1").id, beta.id);
  throws("of several boards one must be named", () => B.resolveBoard(state, "", "/nowhere"), "say which board");
  throws("an unknown board is refused", () => B.resolveBoard(state, "gamma", ""), "no board");
  card.needs_you = true;
  eq("a board's summary counts its columns", B.boardView(beta, false).counts, { todo: 1, doing: 0, review: 0, done: 0 });
  eq("and who waits", B.boardView(beta, false).needs_you, 1);
  eq("a card's summary", B.cardView(card, false), { id: card.id, title: "work", column: "todo", needs_you: true });
}

async function testTick() {
  group = "service round";
  const host = fakeHost();
  let now = Date.parse("2026-03-01T10:00:00Z");
  const clock = () => ({ now, minutes: 600 });
  const cards = await B.mutate(
    host,
    (state, ctx) => {
      const board = B.saveBoard(state, { name: "Alpha", workspace_dir: "/w/alpha", worktree: true, parallel: 1 }, ctx);
      return [add(state, board, ctx, "first"), add(state, board, ctx, "second")].map((c) => c.id);
    },
    clock(),
  );

  let round = await B.tick(host, clock());
  eq("the top card is started", [round.started, host.created.length], [1, 1]);
  eq("in a new worktree of the workspace", [host.created[0].workspace, host.created[0].worktree], ["/w/alpha", "new"]);
  let card = B.findCard(stateOf(host), cards[0]).card;
  eq("and bound to its conversation", [card.column, card.session_id, card.worktree_dir, card.starting_at], ["doing", "console:t1", "/state/worktrees/t1", 0]);
  now += 1000;
  round = await B.tick(host, clock());
  eq("one slot: the second card waits", [round.started, round.asked, host.created.length], [0, 1, 1]);

  const writes = host.writes;
  now += 1000;
  await B.tick(host, clock());
  now += 1000;
  await B.tick(host, clock());
  eq("a round that changes nothing writes nothing", host.writes, writes);

  host.sessions["console:t1"] = { exists: true, state: "waiting", waiting_kind: "question", ask_summary: "Which branch?" };
  now += 1000;
  await B.tick(host, clock());
  card = B.findCard(stateOf(host), cards[0]).card;
  eq("a waiting conversation flags its card", [card.column, card.needs_you, card.ask_summary], ["doing", true, "Which branch?"]);

  host.sessions["console:t1"] = { exists: true, state: "done", settled_at: new Date(now).toISOString(), last_reply: "Merged." };
  now += 3000;
  await B.tick(host, clock());
  eq("three seconds settled is still doing", B.findCard(stateOf(host), cards[0]).card.column, "doing");
  now += 1000;
  round = await B.tick(host, clock());
  card = B.findCard(stateOf(host), cards[0]).card;
  eq("four seconds settled is review", [card.column, card.last_reply, card.needs_you], ["review", "Merged.", false]);
  eq("and the freed slot starts the next card in the same round", [round.started, host.created.length], [1, 2]);

  // A follow-up from review.
  await B.mutate(host, (state, ctx) => B.queueFollowup(state, { card_id: cards[0], text: "Now tag it." }, ctx), clock());
  now += 1000;
  round = await B.tick(host, clock());
  eq("the follow-up is sent to the card's conversation", [round.sent, host.sent], [1, [{ session_id: "console:t1", text: "Now tag it." }]]);
  card = B.findCard(stateOf(host), cards[0]).card;
  eq("and the card works again", [card.column, card.followup], ["doing", ""]);
  now += 10000;
  await B.tick(host, clock());
  eq("its earlier result does not send it back to review", B.findCard(stateOf(host), cards[0]).card.column, "doing");

  // The runtime fails: the round goes on, and says so.
  host.failStatus = "runtime is restarting";
  now += 1000;
  round = await B.tick(host, clock());
  check("a status call that fails is reported", stateOf(host).service.error.includes("runtime is restarting"), stateOf(host).service.error);
  host.failStatus = "";
  now += 1000;
  await B.tick(host, clock());
  eq("and cleared when the runtime answers", stateOf(host).service.error, "");

  host.failCreate = "git worktree add failed: not a git repository";
  const third = await B.mutate(host, (state, ctx) => add(state, state.boards[0], ctx, "third", { column: "doing" }).id, clock());
  now += 1000;
  await B.tick(host, clock());
  card = B.findCard(stateOf(host), third).card;
  eq("a card whose conversation cannot be made returns to todo", [card.column, card.hold, card.session_id], ["todo", true, ""]);
  check("with the error", card.error.includes("git worktree add failed"), card.error);
  const made = host.created.length;
  now += 1000;
  await B.tick(host, clock());
  now += 1000;
  await B.tick(host, clock());
  eq("and is not tried again round after round", host.created.length, made);

  // The script's answers are read by the service too.
  const before = JSON.parse(host.stored);
  before.inbox_9 = { job: "worktree-" + cards[0], kind: "worktree" };
  host.stored = JSON.stringify(before);
  now += 1000;
  await B.tick(host, clock());
  const after = JSON.parse(host.stored);
  check("an answer of the script is taken in", !("inbox_9" in after) && B.findCard(B.normalize(after), cards[0]).card.worktree_dir === "");

  // A state that grew too large is refused with words, not written.
  const big = fakeHost();
  let message = "";
  try {
    await B.mutate(
      big,
      (state, ctx) => {
        const board = B.saveBoard(state, { name: "Big" }, ctx);
        for (let i = 0; i < 130; i++) add(state, board, ctx, "card " + i, { body: "x".repeat(8000) });
      },
      clock(),
    );
  } catch (err) {
    message = String(err.message);
  }
  check("a board past the size of the state is refused with a reason", message.includes("too large to save") && message.includes("delete finished cards"), message);
  eq("and nothing is written", big.writes, 0);
  eq("sizes are counted in bytes", B.utf8Length("aé漢😀"), 1 + 2 + 3 + 4);
}

export async function runTests() {
  count = 0;
  failures = [];
  const tests = [testShape, testPauseHours, testAutoRun, testStarting, testSettling, testFollowups, testMoves, testSharedFile, testMerge, testInvalidSharedFile, testSharedConflict, testIssues, testIssueIdentity, testWorktrees, testTools, testTick];
  for (const test of tests) {
    try {
      await test();
    } catch (err) {
      failures.push(group + ": threw " + String((err && err.stack) || err));
    }
  }
  return { count, failures };
}
