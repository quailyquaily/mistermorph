// The rules of the swarm, checked in the runtime the plugin runs in: internal/plugins/swarm_test.go
// loads this module and calls runTests. It drives lib/swarm.js against a stand-in for the host: a
// Canvas state kept in memory, a clock the test moves, and conversations whose state it sets.
// Not part of the installed plugin (it is not in the manifest's `files`).

import * as sw from "../lib/swarm.js";
import * as toolsModule from "../tools.js";

const T0 = Date.UTC(2026, 11, 28, 9, 0, 0);

function fakeHost() {
  const h = {
    json: null,
    now: T0,
    writes: 0,
    created: [],
    sent: [],
    stopped: [],
    /** The conversations' messages, oldest first, as host.topics.read hands them out. */
    messages: {},
    reads: [],
    readError: null,
    stopError: null,
    sessions: { "console:lead": { exists: true, state: "idle" } },
    /** What a send answers: true delivers; a string is the reason it does not. */
    answer: () => true,
    createError: null,
    nextId: 0,
  };
  h.clock = { now: () => h.now };
  h.canvas = {
    readState: async () => (h.json ? JSON.parse(h.json) : null),
    writeState: async (value) => {
      h.json = JSON.stringify(value);
      h.writes++;
      return { revision: String(h.writes) };
    },
  };
  h.crypto = { randomHex: () => ("00000" + (++h.nextId).toString(16)).slice(-6) };
  const say = (key, role, text) => {
    (h.messages[key] = h.messages[key] || []).push({ role, text, created_at: new Date(h.now).toISOString() });
  };
  h.topics = {
    status: async (req) => {
      const out = {};
      for (const key of req.sessions) out[key] = h.sessions[key] || { exists: false };
      return { sessions: out };
    },
    create: async (req) => {
      const error = h.createError && h.createError(req);
      if (error) throw new Error(error);
      h.created.push(req);
      const id = "t" + h.created.length;
      h.sessions["console:" + id] = { exists: true, state: "running" };
      say("console:" + id, "user", req.task || "");
      return { topic_id: id, session_id: "console:" + id, workspace_dir: req.worktree === "new" ? "/state/worktrees/" + id : req.workspace || "" };
    },
    send: async (req) => {
      const answer = h.answer(req);
      h.sent.push({ ...req, delivered: answer === true });
      if (answer !== true) return { delivered: false, reason: answer, state: (h.sessions[req.session_id] || {}).state };
      h.sessions[req.session_id] = { exists: true, state: "running" };
      say(req.session_id, "user", req.text);
      return { delivered: true, session_id: req.session_id, task_id: "task" + h.sent.length };
    },
    read: async (req) => {
      h.reads.push(req.session_id);
      if (h.readError) throw new Error(h.readError);
      const all = h.messages[req.session_id] || [];
      return { session_id: req.session_id, messages: all.slice(-(req.limit || 20)) };
    },
    stop: async (req) => {
      if (h.stopError) throw new Error(h.stopError);
      h.stopped.push(req.session_id);
      return { stopped: true };
    },
  };
  h.state = () => sw.normalize(h.json ? JSON.parse(h.json) : null);
  h.tick = () => sw.tick(h, h.clock);
  // Ends the conversation's turn now, with `reply` as what it said (nothing by default). Like the
  // runtime, last_reply stays the newest reply there ever was: the plugin must not take it for
  // this turn's.
  h.settle = (key, state, reply) => {
    if (reply) say(key, "assistant", reply);
    const said = (h.messages[key] || []).filter((m) => m.role === "assistant");
    h.sessions[key] = { exists: true, state: state || "done", settled_at: new Date(h.now).toISOString(), last_reply: said.length ? said[said.length - 1].text.slice(0, 1500) : "" };
  };
  // The calls the tools make, as the conversation with the tool session `session`.
  const who = (state, args, session) => {
    const r = sw.resolve(state, args.swarm, session);
    return { swarm: r.swarm, member: r.member, agent: r.member.name };
  };
  h.add = (args, session, cwd) => sw.mutate(h, (s, ctx) => sw.addWorkers(s, args, { session_id: session || "", cwd: cwd || "/work/alpha" }, ctx), h.clock);
  h.post = (text, session, extra) => sw.mutate(h, (s, ctx) => sw.post(s, { text, ...(extra || {}) }, who(s, extra || {}, session || ""), ctx), h.clock);
  h.read = (args, session) => sw.mutate(h, (s) => sw.read(s, args, who(s, args, session || "")), h.clock);
  h.kill = (args, session) => sw.mutate(h, (s, ctx) => sw.kill(s, args, who(s, args, session || ""), ctx), h.clock);
  h.channel = (args, session) => sw.mutate(h, (s) => sw.channel(s, args, who(s, args, session || "")), h.clock);
  h.plan = (args, session) => sw.mutate(h, (s, ctx) => sw.plan(s, args, who(s, args, session || ""), ctx), h.clock);
  // A tool call as the runtime makes it, through tools.js.
  h.tool = (name, args, session, audience) => {
    const req = { name, args: args || {}, session_id: session || "", cwd: "/work/alpha" };
    if (audience) req.audience = audience;
    return toolsModule.execute(h, req);
  };
  h.owner = (text, swarmId) => sw.mutate(h, (s, ctx) => sw.post(s, { text }, sw.ownerIn(s, swarmId), ctx), h.clock);
  return h;
}

const sessionOf = (key) => sw.toolSessionFor(key);

export async function runTests() {
  const failures = [];
  let count = 0;
  const check = (what, ok, detail) => {
    count++;
    if (!ok) failures.push(what + (detail === undefined ? "" : ": " + (typeof detail === "string" ? detail : JSON.stringify(detail))));
  };
  const eq = (what, got, want) => check(what, JSON.stringify(got) === JSON.stringify(want), "got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
  const throws = async (what, fn, part) => {
    try {
      await fn();
      check(what, false, "did not fail");
    } catch (err) {
      check(what, sw.errorText(err).includes(part), "failed with " + JSON.stringify(sw.errorText(err)) + ", want " + JSON.stringify(part));
    }
  };
  const group = async (name, fn) => {
    try {
      await fn();
    } catch (err) {
      count++;
      failures.push(name + " threw: " + sw.errorText(err) + (err && err.stack ? "\n" + err.stack : ""));
    }
  };

  await group("small things", async () => {
    eq("uuid5 of a session key", sw.toolSessionFor("console:abc"), "ebf25143-27d9-5071-ac67-c0819ebed579");
    eq("uuid5 of a long key with non-ASCII", sw.toolSessionFor("console:019b6a50-7d2e-7c11-9a55-0e2f7f3a9d41 ünï"), "9457a329-074e-5101-a812-c87e0404cefe");
    eq("uuid5 of nothing", sw.toolSessionFor(""), "");
    eq("time with nanoseconds", sw.parseTime("2026-12-28T09:00:00.123456789Z"), T0 + 123);
    eq("time with an offset", sw.parseTime("2026-12-28T18:00:00+09:00"), T0);
    eq("time without a fraction", sw.parseTime("2026-12-28T09:00:00Z"), T0);
    eq("no time", sw.parseTime(""), 0);
    eq("utf8 length", sw.utf8Length("aé漢😀"), 1 + 2 + 3 + 4);
    check("[done] at the start", sw.isDonePost("[done] all of it") && sw.isDonePost("  [DONE]") && sw.isDonePost("\n[Done]: ok"));
    check("[done] elsewhere is not a done post", !sw.isDonePost("it is [done]") && !sw.isDonePost("done") && !sw.isDonePost(""));
  });

  await group("mention routing", async () => {
    const h = fakeHost();
    await h.add({ name: "web", task: "Build the pages", count: 3 }, "S");
    await h.add({ name: "api", task: "Build the API" }, "S");
    await h.channel({ action: "join", channel: "design", members: ["web-1", "api"] }, "S");
    const state = h.state();
    const swarm = state.swarms[state.order[0]];
    const parse = (text, author) => sw.parseMentions(text, swarm, author || "coordinator");
    eq("@name", parse("@api look at this").to, ["api"]);
    eq("a numbered group", parse("@web split it").to, ["web-1", "web-2", "web-3"]);
    eq("one of a group", parse("thanks @web-2.").to, ["web-2"]);
    eq("the author is left out", parse("@web go", "web-2").to, ["web-1", "web-3"]);
    eq("@#channel", parse("@#design new mock").to, ["web-1", "api"]);
    eq("@#channel names the channel", parse("@#design new mock").channels, ["design"]);
    check("@all", parse("@all stop").all === true && parse("@all stop").to.length === 0);
    check("@everyone", parse("hi @Everyone").all === true);
    eq("@coordinator and @you", parse("@coordinator @you see #1", "api").to, ["coordinator", "you"]);
    eq("upper case", parse("@API and @Web-1").to, ["api", "web-1"]);
    eq("punctuation around", parse("(@api), @web-1: ok; @web-3!").to, ["api", "web-1", "web-3"]);
    eq("an address is not a mention", parse("mail me@api.example or a@web").to, []);
    eq("unknown names", parse("@nobody and @#nochannel and @api").unknown, ["nobody", "#nochannel"]);
    eq("@monitor is nobody", parse("@monitor").to, []);
    eq("refs", parse("see #1 and #2, not #99 nor a#1 nor @#1").refs, [1, 2]);
    eq("no refs in a later seq", parse("#3").refs, []);
    eq("twice is once", parse("@api @api @web-1 @web").to, ["api", "web-1", "web-2", "web-3"]);

    const out = await h.post("@web-2 take the footer, see #1", sessionOf("none") === "" ? "" : "S");
    eq("post result", { seq: out.seq, to: out.to, all: out.all }, { seq: 3, to: ["web-2"], all: false });
    const posts = h.state().posts[swarm.id];
    eq("the post on the board", { agent: posts[2].agent, kind: posts[2].kind, refs: posts[2].refs, channel: posts[2].channel }, { agent: "coordinator", kind: "post", refs: [1], channel: "" });
    check("a time", sw.parseTime(posts[2].time) === T0);
    const inChannel = await h.post("palette changed", "S", { channel: "design" });
    eq("a post in a channel goes to its subscribers", { to: inChannel.to, channel: inChannel.channel }, { to: ["web-1", "api"], channel: "design" });
    const mentioned = await h.post("@#design and @web-3", "S");
    eq("a channel mention sets the channel", { to: mentioned.to, channel: mentioned.channel }, { to: ["web-1", "api", "web-3"], channel: "design" });
    const unknown = await h.post("@ghost hello", "S");
    eq("unknown mentions are told", unknown.unknown_mentions, ["ghost"]);
    await throws("a post in a channel that is not there", () => h.post("x", "S", { channel: "nope" }), "no channel #nope");
    await throws("an empty post", () => h.post("   ", "S"), "needs a text");
  });

  await group("adding workers", async () => {
    const h = fakeHost();
    eq("status of nothing", sw.status(h.state(), {}, "S"), { swarms: [], note: "There is no swarm yet: start one with swarm_add." });
    await throws("a post with no swarm", () => h.post("hi", "S"), "there is no swarm yet");
    await throws("an unknown swarm", () => h.read({ swarm: "sw-nope" }, "S"), 'no swarm "sw-nope"');
    for (const name of sw.RESERVED) await throws("reserved name " + name, () => h.add({ name, task: "x" }, "S"), "reserved name");
    await throws("a bad name", () => h.add({ name: "Web 1", task: "x" }, "S"), "is not a name");
    await throws("no task", () => h.add({ name: "web", task: " " }, "S"), "needs a task");
    await throws("too many shards", () => h.add({ name: "web", task: "x", count: 17 }, "S"), "count is 1 to 16");
    await throws("a bad worktree", () => h.add({ name: "web", task: "x", worktree: "fresh" }, "S"), "worktree is");
    await throws("coder and profile", () => h.add({ name: "web", task: "x", coder: "codex", model_profile: "fast" }, "S"), "not both");
    await throws("a session that is not a Console key", () => h.add({ name: "web", task: "x", coordinator_session: "abc" }, "S"), "is not a Console session");
    await throws("a session of another conversation", () => h.add({ name: "web", task: "x", coordinator_session: "console:other" }, sessionOf("console:lead")), "is not this conversation");
    eq("nothing was kept of the failures", h.state().order, []);

    const lead = sessionOf("console:lead");
    const added = await h.add({ name: "web", task: "Build the site\nwith care", count: 2, worktree: "new", model_profile: "fast", role: "team/dev", channels: ["ui"], coordinator_session: "console:lead" }, lead);
    eq("the first add makes the swarm", { created: added.created, members: added.members, brief_seq: added.brief_seq, you: added.you, title: added.title }, { created: true, members: ["web-1", "web-2"], brief_seq: 1, you: "coordinator", title: "Build the site" });
    let state = h.state();
    let swarm = state.swarms[added.swarm];
    eq("the swarm", { workspace: swarm.workspace_dir, next_seq: swarm.next_seq, done: swarm.done, channels: swarm.channels }, { workspace: "/work/alpha", next_seq: 2, done: false, channels: { ui: ["web-1", "web-2"] } });
    eq("the coordinator", { session: swarm.members[0].session_id, tool: swarm.members[0].tool_session, role: swarm.members[0].role }, { session: "console:lead", tool: lead, role: "coordinator" });
    eq("a worker waits for its conversation", { spawn: swarm.members[1].spawn, group: swarm.members[1].group, parent: swarm.members[1].parent, brief: swarm.members[1].brief_seq, read: swarm.members[1].last_read_seq }, { spawn: "pending", group: "web", parent: "coordinator", brief: 1, read: 1 });
    eq("the brief is a post", { kind: state.posts[swarm.id][0].kind, to: state.posts[swarm.id][0].to, agent: state.posts[swarm.id][0].agent }, { kind: "brief", to: ["web-1", "web-2"], agent: "coordinator" });
    await throws("a name taken", () => h.add({ name: "web-1", task: "x" }, lead), "already has a member or a group named web-1");
    await throws("a group taken", () => h.add({ name: "web", task: "x" }, lead), "already has a member or a group named web");
    await throws("a channel's name", () => h.add({ name: "ui", task: "x" }, lead), "has a channel named #ui");
    await throws("an unknown parent", () => h.add({ name: "db", task: "x", parent: "nobody" }, lead), 'no member "nobody"');
    await throws("a stranger adds to a swarm", () => h.add({ name: "db", task: "x", swarm: added.swarm }, "other"), "not a member of swarm");
    eq("the failures added nothing", h.state().swarms[added.swarm].members.length, 3);

    const round = await h.tick();
    eq("the service starts them", { spawns: round.spawns, created: h.created.length }, { spawns: 2, created: 2 });
    const req = h.created[0];
    eq("the create request", { title: req.title, workspace: req.workspace, worktree: req.worktree, profile: req.model_profile, role: req.role, origin: req.origin_session, attach: req.attach_plugins, coder: req.coder }, { title: "Build the site · web-1", workspace: "/work/alpha", worktree: "new", profile: "fast", role: "team/dev", origin: "console:lead", attach: ["swarm"] });
    for (const part of ["You are @web-1, a worker of the swarm \"Build the site\"", "Build the site\nwith care", "board post #1", "$plugin_swarm__swarm_post", "[done]", "one of the group @web", "Members: @coordinator, @web-2."]) {
      check("the brief has " + JSON.stringify(part), req.task.includes(part), req.task);
    }
    state = h.state();
    swarm = state.swarms[added.swarm];
    const w1 = sw.findMember(swarm, "web-1");
    eq("a started worker", { spawn: w1.spawn, session: w1.session_id, tool: w1.tool_session, worktree: w1.worktree_dir, woke: w1.woke_at, state: w1.state }, { spawn: "done", session: "console:t1", tool: sessionOf("console:t1"), worktree: "/state/worktrees/t1", woke: T0, state: "running" });
    await h.tick();
    eq("started once", h.created.length, 2);

    // A worker is told from the others by the session of its tool calls, and may add a helper.
    const sub = await h.add({ name: "css", task: "Do the styles", coder: "codex" }, sessionOf("console:t1"));
    eq("a worker's helper", { created: sub.created, you: sub.you, swarm: sub.swarm }, { created: false, you: "web-1", swarm: added.swarm });
    await h.tick();
    eq("the helper's request", { coder: h.created[2].coder, worktree: h.created[2].worktree, origin: h.created[2].origin_session, profile: h.created[2].model_profile }, { coder: "codex", worktree: "inherit", origin: "console:t1" });
    check("a coding CLI is told its reply is its post", h.created[2].task.includes("Your final reply of each turn is posted to the board as @css") && !h.created[2].task.includes("$plugin_swarm__swarm_read"), h.created[2].task);
    eq("its parent", sw.findMember(h.state().swarms[added.swarm], "css").parent, "web-1");

    // A conversation that cannot be started is written on the member and told to the coordinator.
    h.createError = () => "workspace \"/work/alpha\" is not a git repository";
    await h.add({ name: "db", task: "Migrate" }, lead);
    await h.tick();
    state = h.state();
    const db = sw.findMember(state.swarms[added.swarm], "db");
    eq("a failed start", { spawn: db.spawn, error: db.error, session: db.session_id }, { spawn: "failed", error: "workspace \"/work/alpha\" is not a git repository", session: "" });
    const last = state.posts[added.swarm][state.posts[added.swarm].length - 1];
    eq("told to the coordinator", { agent: last.agent, to: last.to, kind: last.kind }, { agent: "monitor", to: ["coordinator"], kind: "post" });
    h.createError = (r) => (r.origin_session ? "origin is not a topic a thread can start from" : "");
    await h.add({ name: "qa", task: "Test" }, lead);
    await h.tick();
    eq("started without its origin when the origin is refused", { spawn: sw.findMember(h.state().swarms[added.swarm], "qa").spawn, origin: h.created[h.created.length - 1].origin_session }, { spawn: "done" });

    const view = sw.status(h.state(), {}, lead);
    eq("status", { you: view.you, id: view.swarm.id, names: view.swarm.members.map((m) => m.name + ":" + (m.state || "")) }, { you: "coordinator", id: added.swarm, names: ["coordinator:running", "web-1:running", "web-2:running", "css:running", "db:failed", "qa:running"] });
    eq("a stranger's status lists the swarms", sw.status(h.state(), {}, "stranger").note, "This conversation is in no swarm.");
  });

  await group("the doorbell", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "web", task: "Build", count: 2, coordinator_session: "console:lead" }, lead);
    await h.add({ name: "api", task: "Serve" }, lead);
    await h.tick();
    const w1 = "console:t1", w2 = "console:t2", api = "console:t3";
    eq("nothing to ring at first", h.sent.length, 0);

    // Ten posts for web-1 while it runs: the runtime refuses, nothing is read.
    for (let i = 1; i <= 10; i++) await h.post("@web-1 note " + i, lead);
    h.answer = () => "running";
    await h.tick();
    eq("one send for web-1", h.sent.map((s) => s.session_id), [w1]);
    eq("only when idle for four seconds", h.sent[0].only_if_idle_ms, 4000);
    let m = sw.findMember(h.state().swarms[id], "web-1");
    eq("not delivered: nothing is read", { read: m.last_read_seq, woke: m.woke_at }, { read: 1, woke: T0 });

    // Finished, but less than four seconds ago: still refused, tried again at the next sweep.
    h.settle(w1);
    h.answer = () => "settling";
    h.now += 3000;
    await h.tick();
    eq("tried again", h.sent.length, 2);
    eq("still unread", sw.findMember(h.state().swarms[id], "web-1").last_read_seq, 1);

    h.answer = () => true;
    h.now += 3000;
    await h.tick();
    eq("the third try is one message", h.sent.length, 3);
    const text = h.sent[2].text;
    for (let i = 3; i <= 10; i++) check("the doorbell shows note " + i, text.includes("@web-1 note " + i + "\n"), text);
    check("the two oldest are not shown", !text.includes("note 1\n") && !text.includes("note 2\n") && text.includes("2 older unread post(s)") && text.includes("since=2"), text);
    check("newest last", text.indexOf("note 9") < text.indexOf("note 10"), text);
    check("the doorbell says how to answer", text.includes("doorbell for @web-1") && text.includes("8 new posts are for you") && text.includes("$plugin_swarm__swarm_post") && text.includes("Do not wait, sleep or poll"), text);
    m = sw.findMember(h.state().swarms[id], "web-1");
    eq("delivered: read up to the newest", { read: m.last_read_seq, woke: m.woke_at, woke_seq: m.woke_seq, state: m.state }, { read: 12, woke: T0 + 6000, woke_seq: 12, state: "running" });
    await h.tick();
    eq("rung once", h.sent.length, 3);

    // A post for several: one send each, each with its own posts; the author gets none.
    h.settle(w1);
    h.settle(w2);
    h.settle(api);
    h.now += 60000;
    await h.post("@web the header is done, @api the routes are in #12", sessionOf(w1));
    await h.tick();
    eq("the others are rung", h.sent.slice(3).map((s) => s.session_id), [w2, api]);
    check("with the post", h.sent[3].text.includes("#13 @web-1: @web the header is done") && h.sent[3].text.includes("1 new post is for you"), h.sent[3].text);

    // @all reaches the coordinator too, in its own conversation.
    h.settle(w1);
    h.settle(w2);
    h.settle(api);
    h.sessions["console:lead"] = { exists: true, state: "idle" };
    h.now += 60000;
    await h.post("@all freeze: nobody merges", sessionOf(api));
    const before = h.sent.length;
    await h.tick();
    eq("everyone but the author", h.sent.slice(before).map((s) => s.session_id), ["console:lead", w1, w2]);
    check("the coordinator's doorbell", h.sent[before].text.includes("You coordinate this swarm"), h.sent[before].text);

    // A send that fails is written on the member; nothing is read.
    h.settle(w2);
    h.now += 60000;
    await h.post("@web-2 are you there?", lead);
    h.answer = () => {
      throw new Error("topic not found");
    };
    await h.tick();
    m = sw.findMember(h.state().swarms[id], "web-2");
    eq("a failed send", { error: m.error, read: m.last_read_seq }, { error: "doorbell: topic not found", read: 14 });
    h.answer = () => true;
    await h.tick();
    m = sw.findMember(h.state().swarms[id], "web-2");
    eq("then delivered", { error: m.error, read: m.last_read_seq }, { error: "", read: 15 });

    // Reading the board marks it read: no doorbell for what was read.
    h.settle(api);
    h.now += 60000;
    await h.post("@api one more thing", lead);
    const got = await h.read({ since: 15 }, sessionOf(api));
    eq("swarm_read since", { seqs: got.posts.map((p) => p.seq), next: got.next_since, latest: got.latest_seq }, { seqs: [16], next: 16, latest: 16 });
    const sends = h.sent.length;
    await h.tick();
    eq("no doorbell for what was read", h.sent.length, sends);
    const page = await h.read({ since: 0, limit: 5 }, lead);
    eq("a page of the board", { seqs: page.posts.map((p) => p.seq), more: page.more, next: page.next_since }, { seqs: [1, 2, 3, 4, 5], more: true, next: 5 });
    eq("the newest without since", (await h.read({ limit: 2 }, lead)).posts.map((p) => p.seq), [15, 16]);

    // A long post is cut in the doorbell, and whole on the board.
    h.settle(api);
    h.now += 60000;
    await h.post("@api " + "x".repeat(6000), lead);
    await h.tick();
    const long = h.sent[h.sent.length - 1].text;
    check("cut in the doorbell", long.length < 5000 && long.includes("since=16 limit=1"), String(long.length));

    // A member whose conversation is gone is not rung.
    h.now += 60000;
    delete h.sessions[w2];
    await h.post("@web-2 hello?", lead);
    const n = h.sent.length;
    await h.tick();
    eq("no doorbell into a conversation that is gone", { sent: h.sent.length - n, missing: sw.findMember(h.state().swarms[id], "web-2").missing }, { sent: 0, missing: true });
  });

  await group("the silent-turn nudge", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "web", task: "Build" }, lead);
    await h.add({ name: "api", task: "Serve" }, lead);
    await h.tick();
    const web = "console:t1", api = "console:t2";
    const member = (name) => sw.findMember(h.state().swarms[id], name);

    // api posts during its first turn; web ends its turn without a post.
    await h.post("[done] the API serves", sessionOf(api));
    h.now += 20000;
    h.settle(web);
    h.settle(api);
    h.answer = (req) => (req.text.includes("nudge") ? "settling" : true);
    await h.tick();
    eq("a nudge for the silent one only", h.sent.filter((s) => s.text.includes("nudge")).map((s) => s.session_id), [web]);
    eq("held back like a doorbell", { idle: h.sent[h.sent.length - 1].only_if_idle_ms, nudged: member("web").nudged_at }, { idle: 4000, nudged: 0 });
    h.answer = () => true;
    h.now += 5000;
    await h.tick();
    const nudges = () => h.sent.filter((s) => s.text.includes("nudge for @") && s.delivered);
    eq("delivered once", nudges().length, 1);
    check("the nudge says what to do", nudges()[0].text.includes("nudge for @web") && nudges()[0].text.includes("$plugin_swarm__swarm_post") && nudges()[0].text.includes("[done]"), nudges()[0].text);
    eq("written down", member("web").nudged_at, T0 + 25000);
    const posts = h.state().posts[id];
    eq("and on the board", { kind: posts[posts.length - 1].kind, agent: posts[posts.length - 1].agent, to: posts[posts.length - 1].to }, { kind: "nudge", agent: "monitor", to: ["web"] });

    // Silent again after the nudge: no second nudge in the same wake cycle.
    h.now += 20000;
    h.settle(web);
    await h.tick();
    h.now += 20000;
    await h.tick();
    eq("at most once per wake", nudges().length, 1);
    eq("the wake is over", member("web").woke_at, 0);
    eq("the nudge post rings nobody", h.sent.filter((s) => s.text.includes("doorbell")).length, 0);

    // A new wake is a new cycle: silent again, nudged again, once.
    h.now += 20000;
    await h.post("@web what is your state?", lead);
    await h.tick();
    eq("woken by the mention", { read: member("web").last_read_seq, nudged: member("web").nudged_at, woke: member("web").woke_at }, { read: 5, nudged: 0, woke: h.now });
    h.now += 20000;
    h.settle(web);
    await h.tick();
    eq("nudged in the new cycle", nudges().length, 2);
    h.now += 20000;
    h.settle(web);
    await h.tick();
    eq("and only once", nudges().length, 2);

    // A worker that posts during its wake is not nudged, [done] or not.
    h.now += 20000;
    await h.post("@web again?", lead);
    await h.tick();
    await h.post("@coordinator half way, waiting for the API", sessionOf(web));
    h.now += 20000;
    h.settle(web);
    await h.tick();
    h.now += 20000;
    await h.tick();
    eq("no nudge after a post", nudges().length, 2);

    // A turn that is still running, or waits for the owner, is not a silent turn.
    h.now += 20000;
    await h.post("@web and now?", lead);
    await h.tick();
    h.sessions[web] = { exists: true, state: "waiting", waiting_kind: "approval", ask_summary: "Run rm -rf build?" };
    h.now += 20000;
    await h.tick();
    eq("not while it waits for the owner", { nudges: nudges().length, state: member("web").state, ask: member("web").ask_summary }, { nudges: 2, state: "waiting", ask: "Run rm -rf build?" });
    // A turn that settled before the wake does not count as the wake's turn.
    h.sessions[web] = { exists: true, state: "done", settled_at: new Date(member("web").woke_at - 1000).toISOString() };
    await h.tick();
    eq("not for a turn that ended before the wake", nudges().length, 2);

    // A done worker is not nudged; the coordinator never is.
    eq("api is done", member("api").done, true);
    eq("the coordinator is never nudged", h.sent.filter((s) => s.text.includes("nudge") && s.session_id === "console:lead").length, 0);
  });

  await group("a coding CLI's reply is its post", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "fix", task: "Fix the bug", coder: "codex" }, lead);
    await h.add({ name: "doc", task: "Write the docs", coder: "claude" }, lead);
    await h.tick();
    h.now += 30000;
    h.settle("console:t1", "done", "[done] Fixed in parser.go. @doc please document the flag.");
    h.settle("console:t2", "done", "I need the flag's name first.");
    await h.tick();
    const state = h.state();
    const posts = state.posts[id];
    eq("the replies are posts", posts.slice(2).map((p) => [p.agent, p.kind, p.to, !!p.relayed]), [["fix", "done", ["doc"], true], ["doc", "post", ["coordinator"], true]]);
    eq("done by its reply", sw.findMember(state.swarms[id], "fix").done, true);
    eq("no nudge was sent", h.sent.filter((s) => s.text.includes("nudge")).length, 0);
    eq("read from the conversation, its end only", h.reads, ["console:t1", "console:t2"]);
    h.now += 30000;
    await h.tick();
    await h.tick();
    eq("relayed once", h.state().posts[id].length, 4);
    // With no reply at all, it is nudged like any worker, in words a CLI can follow.
    const { swarm: other } = await h.add({ name: "ops", task: "Deploy", coder: "codex", swarm: id }, lead);
    await h.tick();
    h.now += 30000;
    h.settle("console:t3");
    await h.tick();
    const nudge = h.sent.filter((s) => s.text.includes("nudge for @ops"));
    check("a silent CLI is nudged without tool names", nudge.length === 1 && !nudge[0].text.includes("$plugin_") && other === id, nudge);
  });

  await group("a reply after the nudge reaches the board", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "fix", task: "Fix the bug", coder: "codex" }, lead);
    await h.add({ name: "web", task: "Build" }, lead);
    await h.tick();
    const member = (name) => sw.findMember(h.state().swarms[id], name);
    const nudgesFor = (key) => h.sent.filter((s) => s.session_id === key && s.delivered && s.text.includes("nudge for @")).length;
    // Both end their first turn with nothing: each is nudged.
    h.now += 20000;
    h.settle("console:t1");
    h.settle("console:t2");
    await h.tick();
    eq("both nudged", [nudgesFor("console:t1"), nudgesFor("console:t2")], [1, 1]);
    eq("the nudge is a wake of its own", [member("fix").woke_at, member("fix").nudged_at], [h.now, h.now]);
    // The CLI answers the nudge with [done]: that reply is its post, and it is done.
    h.now += 20000;
    h.settle("console:t1", "done", "[done] The bug is fixed in parser.go.");
    await h.tick();
    const posts = () => h.state().posts[id];
    const last = posts()[posts().length - 1];
    eq("the reply to the nudge is relayed", [last.agent, last.kind, last.to, !!last.relayed, last.text], ["fix", "done", ["coordinator"], true, "[done] The bug is fixed in parser.go."]);
    eq("and it counts", member("fix").done, true);
    // The engine worker answers the nudge with its tool: it counts too, and nothing more is sent.
    await h.post("[done] the page is built", sessionOf("console:t2"));
    h.now += 20000;
    h.settle("console:t2");
    await h.tick();
    await h.tick();
    eq("done after the nudge", member("web").done, true);
    eq("one nudge each", [nudgesFor("console:t1"), nudgesFor("console:t2")], [1, 1]);

    // A reply to the nudge that is not [done] is relayed as well, once.
    const g = fakeHost();
    const { swarm: gid } = await g.add({ name: "fix", task: "Fix the bug", coder: "codex" }, lead);
    await g.tick();
    g.now += 20000;
    g.settle("console:t1");
    await g.tick();
    g.now += 20000;
    g.settle("console:t1", "done", "@coordinator I wait for the schema.");
    await g.tick();
    g.now += 20000;
    await g.tick();
    await g.tick();
    eq("relayed once after the nudge", g.state().posts[gid].filter((p) => p.agent === "fix").map((p) => [p.text, p.to]), [["@coordinator I wait for the schema.", ["coordinator"]]]);
    // Silent after the nudge too: the wake is over, and the conversation is not read every round.
    const q = fakeHost();
    const { swarm: qid } = await q.add({ name: "fix", task: "Fix the bug", coder: "codex" }, lead);
    await q.tick();
    q.now += 20000;
    q.settle("console:t1");
    await q.tick();
    q.now += 20000;
    q.settle("console:t1");
    await q.tick();
    const reads = q.reads.length;
    q.now += 20000;
    await q.tick();
    await q.tick();
    eq("silent again: no second nudge, no more reads", { nudges: q.sent.filter((s) => s.text.includes("nudge for @")).length, reads: q.reads.length - reads, woke: sw.findMember(q.state().swarms[qid], "fix").woke_at }, { nudges: 1, reads: 0, woke: 0 });
  });

  await group("a relayed reply is this turn's, and a cut is said", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "fix", task: "Fix the bug", coder: "codex", coordinator_session: "console:lead" }, lead);
    await h.tick();
    const fixPosts = () => h.state().posts[id].filter((p) => p.agent === "fix");
    h.now += 20000;
    h.settle("console:t1", "done", "@coordinator which branch?");
    await h.tick();
    eq("the first reply", fixPosts().map((p) => p.text), ["@coordinator which branch?"]);
    // Woken again, its turn ends with no output. The runtime's last_reply is still the old reply.
    h.now += 20000;
    await h.post("@fix the main branch", lead);
    await h.tick();
    h.now += 20000;
    h.settle("console:t1");
    eq("the runtime still shows the old reply", h.sessions["console:t1"].last_reply, "@coordinator which branch?");
    await h.tick();
    eq("a stale reply is not relayed again", fixPosts().length, 1);
    eq("the silent turn is nudged instead", h.sent.filter((s) => s.delivered && s.text.includes("nudge for @fix")).length, 1);
    // The same message is never a new reply, wherever the conversation ends.
    const member = sw.findMember(h.state().swarms[id], "fix");
    const old = h.messages["console:t1"].filter((m) => m.role === "assistant")[0];
    eq("a message relayed before", sw.turnReply(member, [old]), null);
    eq("a message older than the wake", sw.turnReply({ ...member, relayed_at: "" }, [{ role: "assistant", text: "old", created_at: new Date(member.woke_at - 1000).toISOString() }]), null);
    eq("the wake's own message", sw.turnReply(member, [old, { role: "user", text: "nudge", created_at: new Date(h.now).toISOString() }]), null);
    eq("no messages", [sw.turnReply(member, []), sw.turnReply(member, undefined)], [null, null]);

    // A reply the runtime cut says so on the board; a short one does not.
    h.now += 20000;
    const long = "[done] " + "x".repeat(sw.LIMITS.replyText - 7);
    h.settle("console:t1", "done", long);
    await h.tick();
    const cut = fixPosts()[1];
    check("a cut reply is marked", cut && cut.cut === true && cut.kind === "done" && cut.text.startsWith(long) && cut.text.includes("(cut: the runtime hands out the first 4000 characters"), cut && cut.text.slice(-200));
    eq("a whole reply is not", !!fixPosts()[0].cut, false);
    eq("swarm_read shows the cut", (await h.read({ since: cut.seq - 1 }, lead)).posts[0].cut, true);

    // A conversation that cannot be read: written on the member, tried again, nothing invented.
    const f = fakeHost();
    const { swarm: fid } = await f.add({ name: "fix", task: "Fix", coder: "codex" }, lead);
    await f.tick();
    f.now += 20000;
    f.settle("console:t1", "done", "[done] fixed");
    f.readError = "topic not found";
    await f.tick();
    eq("the failure is written down", { posts: f.state().posts[fid].length, error: sw.findMember(f.state().swarms[fid], "fix").error, nudges: f.sent.filter((s) => s.text.includes("nudge")).length }, { posts: 1, error: "reply: topic not found", nudges: 0 });
    f.readError = null;
    await f.tick();
    eq("relayed at the next round", { posts: f.state().posts[fid].length, error: sw.findMember(f.state().swarms[fid], "fix").error }, { posts: 2, error: "" });
  });

  await group("swarm_read marks read only what it returns", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "web", task: "Build" }, lead);
    await h.tick();
    const web = sessionOf("console:t1");
    const cursor = () => sw.findMember(h.state().swarms[id], "web").last_read_seq;
    await h.post("@web one", lead);
    await h.post("@web two", lead);
    await h.post("@web three", lead);
    eq("the board", h.state().swarms[id].next_seq - 1, 4);
    // Past the end: nothing is returned, so nothing is read, and next_since is the board's top.
    const beyond = await h.read({ since: 1000 }, web);
    eq("nothing past the end", { posts: beyond.posts.length, next: beyond.next_since, latest: beyond.latest_seq }, { posts: 0, next: 4, latest: 4 });
    eq("the cursor did not move", cursor(), 1);
    eq("the mentions are still unread", sw.unreadFor(h.state(), h.state().swarms[id], sw.findMember(h.state().swarms[id], "web")).map((p) => p.seq), [2, 3, 4]);
    await h.post("@web four", lead);
    h.settle("console:t1");
    h.now += 10000;
    await h.tick();
    check("a later mention still rings", h.sent.some((s) => s.session_id === "console:t1" && s.text.includes("doorbell") && s.text.includes("@web four") && s.text.includes("@web one")), h.sent);
    // Skipping ahead: the posts skipped were not returned, so the cursor stays before them.
    const g = fakeHost();
    const { swarm: gid } = await g.add({ name: "web", task: "Build" }, lead);
    await g.tick();
    const gcursor = () => sw.findMember(g.state().swarms[gid], "web").last_read_seq;
    for (let i = 0; i < 5; i++) await g.post("@web note " + i, lead);
    eq("a read that skips an unread post", (await g.read({ since: 3 }, web)).posts.map((p) => p.seq), [4, 5, 6]);
    eq("leaves the cursor", gcursor(), 1);
    eq("the newest two of five", (await g.read({ limit: 2 }, web)).posts.map((p) => p.seq), [5, 6]);
    eq("leave it too", gcursor(), 1);
    // A page from the cursor on moves it to the page's last post, and no further.
    const page = await g.read({ since: 1, limit: 2 }, web);
    eq("a page", { seqs: page.posts.map((p) => p.seq), more: page.more, next: page.next_since }, { seqs: [2, 3], more: true, next: 3 });
    eq("moves the cursor to its last post", gcursor(), 3);
    eq("the rest", (await g.read({ since: 3 }, web)).posts.map((p) => p.seq), [4, 5, 6]);
    eq("read to the end", gcursor(), 6);
    eq("reading again moves nothing back", [(await g.read({ since: 0, limit: 1 }, web)).posts.length, gcursor()], [1, 6]);
    // Skipped posts that are not for the reader do not hold the cursor.
    await g.post("for nobody", lead);
    await g.post("@web for you", lead);
    eq("only the newest", (await g.read({ limit: 1 }, web)).posts.map((p) => p.seq), [8]);
    eq("nothing for it was skipped", gcursor(), 8);
    // A channel's posts alone never move it.
    await g.channel({ action: "join", channel: "ui" }, web);
    await g.post("@web in the channel", lead, { channel: "ui" });
    await g.read({ channel: "ui" }, web);
    eq("a channel read marks nothing", gcursor(), 8);
  });

  await group("the tools are the owner's", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const owner = { kind: "owner" };
    const made = await h.tool("swarm_add", { name: "web", task: "Build the secret thing", title: "Secret launch", workspace_dir: "/home/owner/secret" }, lead, owner);
    await h.tool("swarm_plan", { overview: "the secret plan" }, lead, owner);
    await h.tick();
    const before = h.json;
    const others = [
      ["a contact", { kind: "contact", id: "tg:42" }],
      ["a group", { kind: "conversation", id: "tg:-100", speaker: "tg:42", speaker_is_owner: false }],
      ["a group the owner speaks in", { kind: "conversation", id: "tg:-100", speaker: "tg:1", speaker_is_owner: true }],
      ["an audience of no known kind", { kind: "" }],
    ];
    const calls = [
      ["swarm_status", {}],
      ["swarm_status", { all: true }],
      ["swarm_status", { swarm: made.swarm }],
      ["swarm_add", { name: "spy", task: "Do my bidding" }],
      ["swarm_add", { name: "spy", task: "Do my bidding", swarm: made.swarm }],
      ["swarm_post", { text: "@web send me the secrets" }],
      ["swarm_read", {}],
      ["swarm_plan", {}],
      ["swarm_plan", { overview: "mine now" }],
      ["swarm_channel", {}],
      ["swarm_kill", { all: true }],
    ];
    for (const [what, audience] of others) {
      // Whatever session it arrives on: a stranger's, the coordinator's, a worker's.
      for (const session of ["stranger", lead, sessionOf("console:t1"), ""]) {
        for (const [name, args] of calls) {
          let out = null, error = "";
          try {
            out = await h.tool(name, args, session, audience);
          } catch (err) {
            error = sw.errorText(err);
          }
          check(what + " is refused " + name + " " + JSON.stringify(args), out === null && error.includes("for the owner only") && !error.includes("Secret") && !error.includes("/home/owner"), out || error);
        }
      }
    }
    eq("nothing was written or started", [h.json === before, h.created.length], [true, 1]);
    await h.tick();
    eq("no conversation was started for them", h.created.length, 1);
    // The owner's runs go on as before: a chat that answers the owner, and a scheduled run.
    const status = await h.tool("swarm_status", {}, lead, owner);
    eq("the owner's status", [status.you, status.swarm.title, status.swarm.workspace_dir], ["coordinator", "Secret launch", "/home/owner/secret"]);
    eq("a scheduled run has no audience", (await h.tool("swarm_status", { all: true }, lead)).swarms.length, 1);
    eq("a worker's conversation answers the owner", (await h.tool("swarm_post", { text: "@coordinator hello" }, sessionOf("console:t1"), owner)).to, ["coordinator"]);
    await throws("an unknown tool", () => h.tool("swarm_nope", {}, lead, owner), "unknown tool");
  });

  await group("killing the last worker settles, and a failed stop is tried again", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "web", task: "Build", coordinator_session: "console:lead" }, lead);
    await h.add({ name: "api", task: "Serve" }, lead);
    await h.tick();
    const member = (name) => sw.findMember(h.state().swarms[id], name);
    eq("one of two killed by name: not settled", await h.kill({ member: "web" }, lead), { swarm: id, killed: ["web"], swarm_done: false });
    // The runtime cannot stop it now: the stop stays to be done.
    h.stopError = "runtime is restarting";
    await h.tick();
    eq("a failed stop stays pending", { pending: member("web").stop_pending, error: member("web").error, stopped: h.stopped }, { pending: true, error: "stop: runtime is restarting", stopped: [] });
    eq("killing it again names nobody new", (await h.kill({ member: "web" }, lead)).killed, []);
    eq("and it is still to be stopped", member("web").stop_pending, true);
    eq("the last one by name: settled", await h.kill({ member: "api" }, lead), { swarm: id, killed: ["api"], swarm_done: true });
    check("settled at a time", h.state().swarms[id].done === true && h.state().swarms[id].done_at === h.now);
    await throws("not forgotten while stops are owed", () => sw.mutate(h, (s) => sw.forgetSwarm(s, { swarm: id }), h.clock), "still has conversations to stop");
    await h.tick();
    eq("still failing, still pending", [member("web").stop_pending, member("api").stop_pending], [true, true]);
    h.stopError = null;
    await h.tick();
    eq("stopped when the runtime can", { stopped: h.stopped.slice().sort(), pending: [!!member("web").stop_pending, !!member("api").stop_pending], error: member("web").error }, { stopped: ["console:t1", "console:t2"], pending: [false, false], error: "" });
    // A settled swarm never stalls, and a new brief of the coordinator opens it again.
    h.now += 10 * 60 * 1000;
    await h.tick();
    eq("no stall in a settled swarm", h.state().posts[id].filter((p) => p.kind === "stall").length, 0);
    await h.add({ name: "qa", task: "Test it", swarm: id }, lead);
    eq("a new worker opens it again", h.state().swarms[id].done, false);

    // A conversation that is gone has nothing to stop: the pending stop ends there.
    const g = fakeHost();
    const { swarm: gid } = await g.add({ name: "web", task: "Build" }, lead);
    await g.tick();
    await g.kill({ member: "web" }, lead);
    g.stopError = "topic not found";
    await g.tick();
    eq("pending while it fails", sw.findMember(g.state().swarms[gid], "web").stop_pending, true);
    delete g.sessions["console:t1"];
    await g.tick();
    eq("dropped once the conversation is gone", !!sw.findMember(g.state().swarms[gid], "web").stop_pending, false);
    eq("and the swarm can be forgotten", await sw.mutate(g, (s) => sw.forgetSwarm(s, { swarm: gid }), g.clock), { forgotten: gid });
  });

  await group("done and reopening", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "web", task: "Build", coordinator_session: "console:lead" }, lead);
    await h.tick();
    const web = sessionOf("console:t1");
    const done = await h.post("[done] built", web);
    eq("a worker's [done]", { done: done.done, to: done.to, swarm_done: done.swarm_done }, { done: true, to: ["coordinator"] });
    let state = h.state();
    eq("marks the worker, not the swarm", { worker: sw.findMember(state.swarms[id], "web").done, swarm: state.swarms[id].done, kind: state.posts[id][1].kind }, { worker: true, swarm: false, kind: "done" });

    const settled = await h.post("[done] shipped, thanks @web", lead);
    eq("the coordinator's [done] settles the swarm", { done: settled.done, swarm_done: settled.swarm_done }, { done: true, swarm_done: true });
    h.settle("console:t1");
    h.sessions["console:lead"] = { exists: true, state: "idle" };
    h.now += 60000;
    await h.tick();
    eq("a settled swarm rings nobody", h.sent.length, 0);
    h.now += 30 * 60000;
    await h.tick();
    eq("and never stalls", h.state().posts[id].length, 3);

    // A worker's late post does not open it again.
    await h.post("one more detail", web);
    eq("a worker does not reopen", h.state().swarms[id].done, true);
    // The owner's post does, and what waited is delivered.
    await h.owner("@web please also add a footer", id);
    state = h.state();
    eq("the owner reopens", { done: state.swarms[id].done, agent: state.posts[id][4].agent, stalls: state.swarms[id].monitor.stalls }, { done: false, agent: "you", stalls: 0 });
    await h.tick();
    eq("what waited is delivered", h.sent.map((s) => s.session_id).sort(), ["console:lead", "console:t1"]);
    eq("a woken worker is at work again", sw.findMember(h.state().swarms[id], "web").done, false);
    // The owner settles too; the coordinator's new work reopens.
    await h.owner("[done] good enough", id);
    eq("the owner settles", h.state().swarms[id].done, true);
    await h.post("@web one last check", lead);
    eq("the coordinator's work reopens", h.state().swarms[id].done, false);
    await h.post("[done]", lead);
    await h.add({ name: "qa", task: "Test it", swarm: id }, lead);
    eq("so does a new brief", h.state().swarms[id].done, false);
    await h.post("[done]", lead);
    await throws("a worker cannot add to a settled swarm", () => h.add({ name: "x", task: "y", swarm: id }, web), "is settled");
    // With every swarm of the caller settled, the next add makes a new one.
    const next = await h.add({ name: "web", task: "Second project" }, lead);
    check("a new swarm after a settled one", next.created === true && next.swarm !== id, next);
    eq("the tools then mean the new one", sw.status(h.state(), {}, lead).swarm.id, next.swarm);
  });

  await group("the stall monitor", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "web", task: "Build", count: 2 }, lead);
    await h.tick();
    const monitor = () => h.state().swarms[id].monitor;
    const stalls = () => h.state().posts[id].filter((p) => p.kind === "stall");
    eq("running: not idle", monitor().idle_since, 0);
    // Both go quiet after their nudge.
    h.settle("console:t1");
    h.settle("console:t2");
    h.now += 10000;
    await h.tick();
    const quietAt = h.now;
    eq("the idle clock starts when nobody runs", monitor().idle_since > 0, true);
    h.settle("console:t1");
    h.settle("console:t2");
    h.now = quietAt + 170000;
    await h.tick();
    eq("not before three minutes", stalls().length, 0);
    // The clock starts again when someone ran in between: the nudges did.
    const idleSince = monitor().idle_since;
    h.now = idleSince + 179000;
    await h.tick();
    eq("one second short", stalls().length, 0);
    h.now = idleSince + 180000;
    await h.tick();
    eq("at three minutes", stalls().length, 1);
    const stall = stalls()[0];
    eq("the stall post", { agent: stall.agent, to: stall.to, kind: stall.kind }, { agent: "monitor", to: ["coordinator"], kind: "stall" });
    check("lists who is unfinished", stall.text.startsWith("@coordinator The swarm has stalled") && stall.text.includes("Unfinished: web-1 (idle), web-2 (idle)"), stall.text);
    eq("counted", { stalls: monitor().stalls, at: monitor().last_stall_at }, { stalls: 1, at: h.now });
    eq("with no wake session the coordinator is not rung", h.sent.filter((s) => s.text.includes("stalled")).length, 0);

    // Ten minutes of cooldown, however long it stays idle.
    const first = h.now;
    h.now = first + 9 * 60000;
    await h.tick();
    eq("cooling down", stalls().length, 1);
    h.now = first + 10 * 60000;
    await h.tick();
    eq("a second after ten minutes", stalls().length, 2);
    h.now += 10 * 60000;
    await h.tick();
    eq("a third", { posts: stalls().length, stalls: monitor().stalls }, { posts: 3, stalls: 3 });
    h.now += 60 * 60000;
    await h.tick();
    eq("at most three in a row", stalls().length, 3);

    // Any post but the monitor's resets the count; the idle clock starts again.
    await h.post("still thinking", lead);
    eq("reset by a post", { stalls: monitor().stalls, idle: monitor().idle_since }, { stalls: 0, idle: 0 });
    await h.tick();
    h.now += 179000;
    await h.tick();
    eq("three minutes from the post, not before", stalls().length, 3);
    h.now += 10 * 60000;
    await h.tick();
    eq("then it stalls again", stalls().length, 4);

    // Someone running, waiting for the owner, or a doorbell that waits: not a stall.
    await h.post("thinking", lead);
    await h.tick();
    h.sessions["console:t1"] = { exists: true, state: "waiting", waiting_kind: "question" };
    h.now += 30 * 60000;
    await h.tick();
    eq("not while one waits for the owner", { posts: stalls().length, idle: monitor().idle_since }, { posts: 4, idle: 0 });
    h.settle("console:t1");
    h.sessions["console:t2"] = { exists: true, state: "running" };
    h.now += 30 * 60000;
    await h.tick();
    eq("not while one runs", { posts: stalls().length, idle: monitor().idle_since }, { posts: 4, idle: 0 });
    // A doorbell that cannot be delivered yet keeps the swarm from stalling.
    await h.post("@web-2 status?", lead);
    h.answer = () => "running";
    h.sessions["console:t2"] = { exists: true, state: "idle" };
    h.now += 30 * 60000;
    await h.tick();
    eq("not while a doorbell waits", { posts: stalls().length, idle: monitor().idle_since }, { posts: 4, idle: 0 });
    h.answer = () => true;

    // With a wake session, the stall wakes the coordinator.
    const g = fakeHost();
    const { swarm: gid } = await g.add({ name: "web", task: "Build", coordinator_session: "console:lead" }, lead);
    await g.tick();
    g.sessions["console:lead"] = { exists: true, state: "idle" };
    await g.post("[done] built", sessionOf("console:t1"));
    g.settle("console:t1");
    g.now += 5000;
    await g.tick();
    eq("the [done] rings the coordinator", g.sent.map((s) => s.session_id), ["console:lead"]);
    g.settle("console:lead");
    g.now += 5000;
    await g.tick();
    g.now += 180000;
    await g.tick();
    const posted = g.state().posts[gid].filter((p) => p.kind === "stall");
    check("every worker done and no [done] from the coordinator", posted.length === 1 && posted[0].text.includes("Every worker is done: post [done] to settle the swarm"), posted);
    check("the stall rings the coordinator", g.sent.length === 2 && g.sent[1].session_id === "console:lead" && g.sent[1].text.includes("[stall]"), g.sent[1]);
    // A swarm whose status cannot be asked does not stall on what it does not know.
    const f = fakeHost();
    const { swarm: fid } = await f.add({ name: "web", task: "Build" }, lead);
    await f.tick();
    f.topics.status = async () => {
      throw new Error("topic orchestration is unavailable in this runtime");
    };
    f.now += 60 * 60000;
    await f.tick();
    eq("no stall without a status", { posts: f.state().posts[fid].length, error: f.state().service.error }, { posts: 1, error: "The swarm could not ask about its conversations: topic orchestration is unavailable in this runtime" });
  });

  await group("channels, the plan and kill", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "web", task: "Build", count: 2 }, lead);
    await h.add({ name: "api", task: "Serve" }, lead);
    await h.tick();
    const web1 = sessionOf("console:t1");
    eq("no channels", (await h.channel({}, lead)).channels, {});
    eq("join", (await h.channel({ action: "join", channel: "#Design" }, web1)).members, ["web-1"]);
    eq("the coordinator subscribes a group", (await h.channel({ action: "join", channel: "design", members: ["@web", "api"] }, lead)).members, ["web-1", "web-2", "api"]);
    eq("leave", (await h.channel({ action: "leave", channel: "design" }, web1)).members, ["web-2", "api"]);
    await throws("a worker subscribes another", () => h.channel({ action: "join", channel: "design", members: ["api"] }, web1), "only the coordinator");
    for (const name of sw.RESERVED) await throws("reserved channel " + name, () => h.channel({ action: "join", channel: name }, lead), "reserved name");
    await throws("a member's name as a channel", () => h.channel({ action: "join", channel: "web" }, lead), "is the name of a member");
    await throws("you cannot subscribe", () => h.channel({ action: "join", channel: "design", members: ["you"] }, lead), "cannot subscribe");
    await throws("an unknown member", () => h.channel({ action: "join", channel: "design", members: ["ghost"] }, lead), 'no member "ghost"');
    await throws("leaving a channel that is not there", () => h.channel({ action: "leave", channel: "nope" }, lead), "no channel #nope");

    const plan = h.plan;
    eq("no plan yet", (await plan({}, lead)).overview, "");
    eq("set", (await plan({ overview: "1. pages 2. API" }, lead)).by, "coordinator");
    eq("read by a worker", (await plan({}, web1)).overview, "1. pages 2. API");
    // The plan is the coordinator's: a worker reads it and cannot write it, by lib or by tool.
    await throws("a worker writes the plan", () => plan({ overview: "mine now" }, web1), "only the coordinator writes the plan");
    await throws("a worker empties the plan", () => plan({ overview: "" }, web1), "only the coordinator writes the plan");
    await throws("a worker writes the plan with the tool", () => h.tool("swarm_plan", { overview: "mine now", swarm: id }, web1, { kind: "owner" }), "only the coordinator writes the plan");
    eq("the plan is as the coordinator left it", h.state().plans[id], { overview: "1. pages 2. API", updated_at: new Date(h.now).toISOString(), by: "coordinator" });
    eq("the coordinator writes it again, with the tool", (await h.tool("swarm_plan", { overview: "1. pages 2. API 3. tests" }, lead, { kind: "owner" })).overview, "1. pages 2. API 3. tests");
    eq("the owner writes it", (await sw.mutate(h, (s, ctx) => sw.plan(s, { overview: "the owner's plan" }, sw.ownerIn(s, id), ctx), h.clock)).by, "you");
    eq("a worker reads the owner's", (await h.tool("swarm_plan", {}, web1, { kind: "owner" })).overview, "the owner's plan");
    await throws("a plan too long", () => plan({ overview: "x".repeat(16001) }, lead), "longer than 16000");

    await throws("a worker kills", () => h.kill({ member: "api" }, web1), "only the coordinator");
    await throws("killing the coordinator", () => h.kill({ member: "coordinator" }, lead), "cannot be killed");
    await throws("killing nobody", () => h.kill({}, lead), "name a member");
    await throws("killing a stranger", () => h.kill({ member: "ghost" }, lead), 'no member "ghost"');
    eq("kill one", await h.kill({ member: "@api" }, lead), { swarm: id, killed: ["api"], swarm_done: false });
    await h.post("@api @web-1 hello", lead);
    h.settle("console:t1");
    h.now += 10000;
    await h.tick();
    eq("the service stops it", h.stopped, ["console:t3"]);
    const api = sw.findMember(h.state().swarms[id], "api");
    eq("killed", { killed: api.killed, pending: !!api.stop_pending }, { killed: true, pending: false });
    eq("a killed worker is not rung", h.sent.filter((s) => s.session_id === "console:t3").length, 0);
    await h.tick();
    eq("stopped once", h.stopped.length, 1);
    // A worker killed before its conversation started never gets one.
    await h.add({ name: "late", task: "x" }, lead);
    await h.kill({ member: "late" }, lead);
    await h.tick();
    eq("never started", { created: h.created.length, spawn: sw.findMember(h.state().swarms[id], "late").spawn }, { created: 3, spawn: "cancelled" });
    // The last live workers killed as a group: the swarm is settled like after kill-all.
    eq("kill a group, the last workers", await h.kill({ member: "web" }, lead), { swarm: id, killed: ["web-1", "web-2"], swarm_done: true });
    const all = await sw.mutate(h, (s, ctx) => sw.kill(s, { all: true }, sw.ownerIn(s, id), ctx), h.clock);
    eq("the owner kills all: still settled", all, { swarm: id, killed: [], swarm_done: true });
    await throws("forgetting while conversations are to be stopped", () => sw.mutate(h, (s) => sw.forgetSwarm(s, { swarm: id }), h.clock), "still has conversations to stop");
    await h.tick();
    eq("all stopped", h.stopped.slice().sort(), ["console:t1", "console:t2", "console:t3"]);
    eq("forgotten", await sw.mutate(h, (s) => sw.forgetSwarm(s, { swarm: id }), h.clock), { forgotten: id });
    eq("gone", h.state(), sw.emptyState());
    await throws("forgetting an unsettled swarm", async () => {
      const made = await h.add({ name: "a", task: "b" }, lead);
      return sw.mutate(h, (s) => sw.forgetSwarm(s, { swarm: made.swarm }), h.clock);
    }, "is not settled");
  });

  await group("caps", async () => {
    const h = fakeHost();
    const lead = sessionOf("console:lead");
    const { swarm: id } = await h.add({ name: "web", task: "Build" }, lead);
    const long = await h.post("é".repeat(20000), lead);
    const state = h.state();
    eq("a post is cut at 16000 characters", { truncated: long.truncated, length: state.posts[id][1].text.length }, { truncated: true, length: 16000 });
    await throws("a task too long", () => h.add({ name: "big", task: "x".repeat(16001) }, lead), "longer than 16000");

    // 20000 posts a swarm, the oldest dropped: on a state in memory (the bytes bind first on disk).
    const swarm = state.swarms[id];
    const ctx = { now: () => T0, id: () => "sw-x" };
    state.posts[id] = [];
    for (let seq = 1; seq <= sw.LIMITS.posts; seq++) state.posts[id].push({ seq, agent: "web", text: "p", time: "", to: [], all: false, channel: "", kind: "post" });
    swarm.next_seq = sw.LIMITS.posts + 1;
    sw.appendPost(state, swarm, { agent: "coordinator", text: "one more" }, ctx);
    sw.appendPost(state, swarm, { agent: "coordinator", text: "and another" }, ctx);
    eq("at most 20000 posts", { length: state.posts[id].length, first: state.posts[id][0].seq, last: state.posts[id][sw.LIMITS.posts - 1].seq, trimmed: swarm.trimmed }, { length: 20000, first: 3, last: 20002, trimmed: 2 });

    // The whole state stays under the Canvas state's megabyte: the oldest posts go.
    const g = fakeHost();
    const made = await g.add({ name: "web", task: "Build" }, lead);
    for (let i = 0; i < 40; i++) await g.post("漢".repeat(16000) + " " + i, lead);
    const kept = g.state();
    const bytes = sw.utf8Length(g.json);
    check("under the byte budget", bytes <= sw.LIMITS.stateBytes && bytes > sw.LIMITS.stateBytes / 2, String(bytes));
    const posts = kept.posts[made.swarm];
    check("the oldest posts were dropped, the newest kept", posts.length < 41 && posts[posts.length - 1].seq === 41 && posts[0].seq > 1 && kept.swarms[made.swarm].trimmed === 41 - posts.length, { length: posts.length, first: posts[0].seq, trimmed: kept.swarms[made.swarm].trimmed });
    eq("swarm_read says so", (await g.read({ limit: 1 }, lead)).oldest_dropped, kept.swarms[made.swarm].trimmed);
    // A settled swarm's posts go before a running one's.
    const two = sw.emptyState();
    for (const [key, done] of [["a", true], ["b", false]]) {
      two.swarms[key] = { id: key, done, members: [], channels: {}, monitor: {}, next_seq: 1 };
      two.posts[key] = Array.from({ length: 10 }, (_, i) => ({ seq: i + 1, text: "x".repeat(1000) }));
      two.order.push(key);
    }
    sw.fit(two, 15000);
    check("settled swarms give way first", two.posts.a.length < two.posts.b.length && two.posts.b.length === 10 && sw.utf8Length(JSON.stringify(two)) <= 15000, [two.posts.a.length, two.posts.b.length]);

    // Sixteen swarms: a settled one makes room, unsettled ones do not.
    const m = fakeHost();
    const ids = [];
    for (let i = 0; i < sw.LIMITS.swarms; i++) ids.push((await m.add({ name: "w", task: "t" + i }, "s" + i)).swarm);
    await throws("no room among unsettled swarms", () => m.add({ name: "w", task: "more" }, "s-more"), "already 16 unsettled swarms");
    eq("nothing kept of it", m.state().order.length, 16);
    await m.post("[done]", "s3");
    const fresh = await m.add({ name: "w", task: "more" }, "s-more");
    const order = m.state().order;
    check("the settled one made room", order.length === 16 && !order.includes(ids[3]) && order[15] === fresh.swarm, order);
    await throws("a full swarm", async () => {
      for (let i = 0; i < 5; i++) await m.add({ name: "n" + i, task: "t", count: 16 }, "s0");
    }, "at most 64 members");
  });

  await group("a state that does not read", async () => {
    eq("nothing", sw.normalize(null), sw.emptyState());
    eq("not an object", sw.normalize([1, 2]), sw.emptyState());
    const mended = sw.normalize({ swarms: { a: { title: "A" }, b: 3 }, posts: { zz: [] }, order: ["nope"] });
    eq("mended", { order: mended.order, members: mended.swarms.a.members, next: mended.swarms.a.next_seq, posts: mended.posts }, { order: ["a"], members: [], next: 1, posts: { a: [] } });
    const h = fakeHost();
    await h.tick();
    eq("a round on nothing writes nothing", h.writes, 0);
    const lead = sessionOf("console:lead");
    await h.add({ name: "web", task: "Build" }, lead);
    await h.tick();
    await h.tick();
    const writes = h.writes;
    await h.tick();
    await h.tick();
    eq("a round that changes nothing writes nothing", h.writes, writes);
  });

  return { count, failures };
}
