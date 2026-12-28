// The rules of the sprint harness, checked in the runtime the plugin runs in:
// internal/plugins/sprint_test.go loads this module and calls runTests. It drives lib/sprint.js
// against a stand-in for the host: a Canvas state kept in memory, a clock the test moves, and
// conversations whose state, cost and replies it sets.
// Not part of the installed plugin (it is not in the manifest's `files`).

import * as sp from "../lib/sprint.js";

const T0 = Date.UTC(2026, 11, 28, 9, 0, 0);

function fakeHost(config) {
  const h = {
    json: null,
    now: T0,
    writes: 0,
    created: [],
    asked: [],
    stopped: [],
    statusCalls: 0,
    sessions: {},
    messages: {},
    createError: null,
    statusError: "",
    nextId: 0,
    config: config || {},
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
  h.crypto = { randomHex: () => ("0000000" + (++h.nextId).toString(16)).slice(-8) };
  h.topics = {
    status: async (req) => {
      h.statusCalls++;
      if (h.statusError) throw new Error(h.statusError);
      const out = {};
      for (const key of req.sessions) out[key] = h.sessions[key] || { exists: false };
      return { sessions: out };
    },
    create: async (req) => {
      const error = h.createError && h.createError(req);
      if (error) throw new Error(error);
      h.asked.push(req);
      // As the runtime does: a tool-limited role is refused for a coding CLI, whose own tools cannot be limited.
      if (req.coder && LIMITED_ROLES.includes(req.role)) throw new Error("the role " + req.role + " may only use these tools: read_file, bash. A coding CLI has its own tools, which cannot be limited, so a coder cannot take this role");
      h.created.push(req);
      const id = "t" + h.created.length;
      h.sessions["console:" + id] = { exists: true, state: "running", usage: { input_tokens: 0, output_tokens: 0, total_tokens: 0, cost_usd: 0 } };
      return { topic_id: id, session_id: "console:" + id, workspace_dir: req.worktree === "new" ? "/state/worktrees/" + id : req.workspace || "" };
    },
    read: async (req) => ({ session_id: req.session_id, messages: h.messages[req.session_id] || [] }),
    stop: async (req) => {
      h.stopped.push(req.session_id);
      return { stopped: true };
    },
  };
  h.state = () => sp.normalize(h.json ? JSON.parse(h.json) : null);
  h.mission = () => {
    const s = h.state();
    return s.missions[s.newest];
  };
  h.tick = () => sp.tick(h, h.clock);
  /** Ends a conversation's turn: its state, what it cost so far, and its last reply. */
  h.settle = (key, opts) => {
    const o = opts || {};
    h.sessions[key] = { exists: true, state: o.state || "done", settled_at: new Date(h.now).toISOString(), last_reply: (o.reply || "").slice(0, 1500), usage: { input_tokens: 0, output_tokens: 0, total_tokens: 0, cost_usd: o.cost || 0 } };
    if (o.reply) h.messages[key] = [{ role: "user", text: "task", created_at: "" }, { role: "assistant", text: o.reply, created_at: "" }];
  };
  h.last = () => "console:t" + h.created.length;
  h.tool = (name, args, req) => {
    const r = { name, args: args || {}, session_id: "owner-session", cwd: "/work/alpha", ...(req || {}) };
    const fn = { sprint_start: sp.start, sprint_pause: sp.pauseMission, sprint_resume: sp.resume, sprint_write_artifact: sp.writeArtifact }[name];
    if (name === "sprint_status") return sp.load(h).then((s) => sp.status(s, r.args, r));
    return sp.mutate(h, (s, ctx) => fn(s, r.args, r, ctx), h.clock);
  };
  /** A tool call from the conversation with the key `key`. */
  h.as = (key, name, args, audience) => h.tool(name, args, { session_id: sp.toolSessionFor(key), ...(audience ? { audience } : {}) });
  return h;
}

/** The roles of the plugin that have a tool list (agents/planner.md, agents/evaluator.md). */
const LIMITED_ROLES = ["plugin:sprint/planner", "plugin:sprint/evaluator"];

const PLAN = {
  sprints: [
    { title: "CLI skeleton", description: "A binary that prints its version.", criteria: [{ id: "builds", description: "go build ./... passes" }, { id: "version", description: "app --version prints 1.0.0", threshold: 90, weight: 2 }] },
    { title: "Config file", description: "Reads config.yaml.", criteria: [{ id: "loads", description: "app reads config.yaml" }] },
  ],
};

const grades = (scores) => ({
  grades: Object.keys(scores).map((id) => ({ criterion_id: id, score: scores[id], passed: true, evidence: "ran the check for " + id })),
  overall_passed: true,
  feedback_summary: "see the grades",
});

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
      check(what, sp.errorText(err).includes(part), "failed with " + JSON.stringify(sp.errorText(err)) + ", want " + JSON.stringify(part));
    }
  };
  const group = async (name, fn) => {
    try {
      await fn();
    } catch (err) {
      count++;
      failures.push(name + " threw: " + sp.errorText(err) + (err && err.stack ? "\n" + err.stack : ""));
    }
  };
  /** A mission taken through planning: the Planner's plan is PLAN, written with the tool. */
  const planned = async (startArgs, config) => {
    const h = fakeHost(config);
    await h.tool("sprint_start", { goal: "Build the app.", ...(startArgs || {}) });
    await h.tick();
    await h.as("console:t1", "sprint_write_artifact", { kind: "spec", content: "# Spec\nBuild the app." });
    await h.as("console:t1", "sprint_write_artifact", { kind: "sprints", content: JSON.stringify(PLAN) });
    h.settle("console:t1", { cost: 0.1 });
    await h.tick();
    return h;
  };
  /** One round: the Generator ends, the Evaluator is started and writes `scores`, then ends. */
  const round = async (h, scores, costs) => {
    const c = costs || {};
    h.settle(h.last(), { cost: c.generator || 0 });
    await h.tick();
    const evaluator = h.last();
    if (scores) await h.as(evaluator, "sprint_write_artifact", { kind: "evaluation", content: grades(scores) });
    h.settle(evaluator, { cost: c.evaluator || 0 });
    await h.tick();
    return evaluator;
  };

  await group("small things", async () => {
    eq("uuid5 of a session key", sp.toolSessionFor("console:abc"), "ebf25143-27d9-5071-ac67-c0819ebed579");
    eq("uuid5 of nothing", sp.toolSessionFor(""), "");
    eq("utf8 length", sp.utf8Length("aé€😀"), 1 + 2 + 3 + 4);
    eq("config defaults", sp.configOf({ config: {} }), {
      max_iterations: 5,
      budget_usd: 0,
      confirm_contract: false,
      worktree_new: true,
      roles: { planner: { coder: "", model_profile: "" }, generator: { coder: "", model_profile: "" }, evaluator: { coder: "", model_profile: "" } },
    });
    const cfg = sp.configOf({ config: { max_iterations: 99, budget_usd: "2.5", confirm_contract: true, worktree_new: false, generator_coder: " codex ", evaluator_model_profile: "strict" } });
    eq("config read", [cfg.max_iterations, cfg.budget_usd, cfg.confirm_contract, cfg.worktree_new, cfg.roles.generator.coder, cfg.roles.evaluator.model_profile], [50, 2.5, true, false, "codex", "strict"]);
  });

  await group("lenient JSON", async () => {
    eq("bare", sp.parseLenient('{"a":1}'), { value: { a: 1 }, repaired: false });
    eq("an object passes through", sp.parseLenient({ a: 1 }).value, { a: 1 });
    eq("code fence", sp.parseLenient('Here is the plan:\n```json\n{"sprints":[{"title":"x"}]}\n```\nDone.').value, { sprints: [{ title: "x" }] });
    eq("fence without a language", sp.parseLenient('```\n{"a":[1,2]}\n```').value, { a: [1, 2] });
    eq("fence never closed", sp.parseLenient('```json\n{"a":1}').value, { a: 1 });
    eq("in prose", sp.parseLenient('I think {"a":{"b":"}"}} is right.').value, { a: { b: "}" } });
    const repaired = sp.parseLenient('{"a":1, "b":[1,2,], // why\n /* x */ "c": True, d: None,}');
    eq("trailing commas, comments, bare keys, Python", repaired, { value: { a: 1, b: [1, 2], c: true, d: null }, repaired: true });
    eq("a bare word inside a string is left alone", sp.parseLenient('{"e":"ran it, result: True",}').value, { e: "ran it, result: True" });
    eq("typographic quotes", sp.parseLenient("{\u201ca\u201d: \u201cb c\u201d}").value, { a: "b c" });
    eq("a raw newline in a string", sp.parseLenient('{"a":"line one\nline two"}').value, { a: "line one\nline two" });
    eq("cut off", sp.parseLenient('{"grades":[{"criterion_id":"a","score":80,"evidence":"it wor').value, { grades: [{ criterion_id: "a", score: 80, evidence: "it wor" }] });
    eq("cut off after a comma", sp.parseLenient('{"grades":[{"criterion_id":"a","score":80},').value, { grades: [{ criterion_id: "a", score: 80 }] });
    eq("the object with the wanted key wins", sp.parseLenient('First {"note":1} then {"grades":[]} end', "grades").value, { grades: [] });
    eq("without one, the first object", sp.parseLenient('First {"note":1} then {"other":2}', "grades").value, { note: 1 });
    eq("an array", sp.parseLenient("[1,2,]").value, [1, 2]);
    await throws("no JSON", () => sp.parseLenient("nothing here"), "no JSON object could be read");
    await throws("empty", () => sp.parseLenient("  "), "the text is empty");
    await throws("a scalar is not a plan", () => sp.parseLenient("42"), "no JSON object could be read");
  });

  await group("criteria and sprints", async () => {
    eq("defaults", sp.normalizeCriteria([{ id: "a", description: "x" }], ""), [{ id: "a", description: "x", threshold: 70, weight: 1, source: "planner" }]);
    eq("a sentence", sp.normalizeCriteria(["tests pass"], "user", "u"), [{ id: "u1", description: "tests pass", threshold: 70, weight: 1, source: "user" }]);
    const odd = sp.normalizeCriteria([{ id: "A b!", description: "x", threshold: 250, weight: -3, source: "USER" }, { id: "a-b", description: "dup" }, { threshold: "", weight: "2", description: "y" }, 7, null, {}], "");
    eq("ids, clamps and claims", odd, [
      { id: "a-b", description: "x", threshold: 100, weight: 1, source: "user" },
      { id: "c2", description: "dup", threshold: 70, weight: 1, source: "planner" },
      { id: "c3", description: "y", threshold: 70, weight: 2, source: "planner" },
    ]);
    eq("threshold 0 stays 0", sp.normalizeCriteria([{ id: "z", description: "x", threshold: 0 }], "")[0].threshold, 0);
    eq("at most 16", sp.normalizeCriteria(Array.from({ length: 30 }, (_, i) => "c " + i), "").length, 16);
    eq("plan shapes", [sp.normalizeSprints(PLAN, "").length, sp.normalizeSprints(PLAN.sprints, "").length, sp.normalizeSprints(PLAN.sprints[0], "").length, sp.normalizeSprints("x", "").length, sp.normalizeSprints({ sprints: Array.from({ length: 20 }, () => ({ title: "s" })) }, "").length], [2, 2, 1, 0, 12]);
    const user = sp.normalizeCriteria([{ id: "fast", description: "starts in under 1s", threshold: 95 }, "has a README"], "user", "u");
    const built = sp.buildSprints(
      sp.normalizeSprints({ sprints: [{ title: "one", criteria: [{ id: "fast", description: "weakened", threshold: 10, source: "user" }, { id: "mine", description: "claims", source: "user" }] }, { title: "two" }] }, ""),
      user,
      [],
    );
    eq("the owner's criterion stands", built[0].criteria[0], { id: "fast", description: "starts in under 1s", threshold: 95, weight: 1, source: "user" });
    eq("a claim is the Planner's", built[0].criteria[1].source, "planner");
    eq("a left-out owner criterion goes to the last sprint", built[1].criteria, [{ id: "u2", description: "has a README", threshold: 70, weight: 1, source: "user" }]);
    eq("sprint shape", [built[0].n, built[0].status, built[0].contract_status, built[1].n], [1, "pending", "draft", 2]);
    eq("a sprint with no criterion gets one", sp.buildSprints([{ title: "t", description: "d", criteria: [] }], [], [])[0].criteria.map((c) => [c.id, c.threshold, c.source]), [["c1", 70, "planner"]]);
    const proposed = sp.normalizeSprints([{ title: "a", criteria: ["first"] }, { title: "b", criteria: ["second"] }], "user");
    eq("proposed sprints' ids", proposed.map((s) => s.criteria[0].id), ["s1u1", "s2u1"]);
    const kept = sp.buildSprints(sp.normalizeSprints({ sprints: [{ title: "a", criteria: [{ id: "x", description: "new" }] }, { title: "b", criteria: [{ id: "s2u1", description: "second, sharper" }] }] }, ""), [], proposed);
    eq("a proposed criterion left out returns to its sprint", kept[0].criteria.map((c) => c.id + ":" + c.source), ["x:planner", "s1u1:user"]);
    eq("a proposed criterion kept stays the owner's", kept[1].criteria, [{ id: "s2u1", description: "second", threshold: 70, weight: 1, source: "user" }]);
  });

  await group("grading", async () => {
    const criteria = sp.normalizeCriteria([{ id: "a", description: "A" }, { id: "b", description: "B", threshold: 90, weight: 3 }], "");
    let e = sp.normalizeEvaluation({ grades: [{ criterion_id: "a", score: 70, evidence: "ok" }, { criterion_id: "b", score: 90, evidence: "ok" }], overall_passed: false }, criteria);
    eq("at the threshold passes, whatever was claimed", [e.overall_passed, e.claimed_passed, e.grades.map((g) => g.passed)], [true, false, [true, true]]);
    eq("weighted score", e.weighted_score, 85);
    e = sp.normalizeEvaluation({ grades: [{ criterion_id: "a", score: 100, passed: true }, { criterion_id: "b", score: 89.9, passed: true }], overall_passed: true }, criteria);
    eq("one under its threshold fails the sprint, whatever was claimed", [e.overall_passed, e.grades[1].passed, e.grades[1].threshold], [false, false, 90]);
    e = sp.normalizeEvaluation({ grades: [{ criterion_id: "a", score: 100 }, { criterion_id: "ghost", score: 100 }], overall_passed: true }, criteria);
    eq("a criterion without a grade scores 0", [e.overall_passed, e.graded, e.grades.length, e.grades[1].score, e.grades[1].passed], [false, 1, 2, 0, false]);
    check("and says so", e.grades[1].evidence.includes("no grade"));
    e = sp.normalizeEvaluation({ grades: [{ id: "A", score: "150", reason: "r" }, { criterion: "b", score: -5 }] }, criteria);
    eq("clamped scores and other spellings", e.grades.map((g) => [g.criterion_id, g.score, g.evidence]), [["a", 100, "r"], ["b", 0, "No evidence was given."]]);
    eq("nothing graded", sp.normalizeEvaluation("junk", criteria).graded, 0);
    eq("no criteria never passes", sp.normalizeEvaluation({ grades: [] }, []).overall_passed, false);
    const good = sp.normalizeEvaluation({ grades: [{ criterion_id: "a", score: 80 }, { criterion_id: "b", score: 95 }] }, criteria);
    eq("proof", sp.evaluationProvesPass(good, criteria), true);
    eq("no proof: a claim without grades", sp.evaluationProvesPass({ overall_passed: true, grades: [] }, criteria), false);
    eq("no proof: a grade is missing", sp.evaluationProvesPass({ overall_passed: true, grades: [good.grades[0]] }, criteria), false);
    eq("no proof: a score under its threshold", sp.evaluationProvesPass({ overall_passed: true, grades: [good.grades[0], { ...good.grades[1], score: 50 }] }, criteria), false);
    eq("no proof: nothing", sp.evaluationProvesPass(undefined, criteria), false);
  });

  await group("empty state and starting", async () => {
    const h = fakeHost();
    eq("status with no mission", await h.tool("sprint_status"), { missions: [], note: "There is no sprint mission yet. Start one with sprint_start." });
    eq("a tick with nothing asks nothing", [await h.tick(), h.statusCalls, h.writes], [{ asked: 0, spawns: 0, stops: 0 }, 0, 0]);
    await throws("pause with no mission", () => h.tool("sprint_pause"), "there is no sprint mission yet");
    await throws("no goal", () => h.tool("sprint_start", { goal: "  " }), "goal is required");
    eq("nothing was written", h.writes, 0);
    const out = await h.tool("sprint_start", { goal: "Build the app.\nWith care.", criteria: ["has a README"], max_iterations: 3, budget_usd: 4, generator_coder: "codex", evaluator_model_profile: "strict" });
    eq("start answer", [out.mission, out.title, out.phase, out.status, out.workspace_dir, out.worktree, out.max_iterations, out.budget_usd, out.confirm_contract], ["m-00000001", "Build the app.", "planning", "running", "/work/alpha", "new", 3, 4, false]);
    const m = h.mission();
    eq("roles", m.roles, { planner: { coder: "", model_profile: "" }, generator: { coder: "codex", model_profile: "" }, evaluator: { coder: "", model_profile: "strict" } });
    eq("user criteria", m.user_criteria, [{ id: "u1", description: "has a README", threshold: 70, weight: 1, source: "user" }]);
    eq("newest", h.state().newest, m.id);
    await throws("an unknown mission", () => h.tool("sprint_status", { mission: "m-nope" }), 'there is no sprint mission "m-nope"');
    const withConfig = fakeHost({ max_iterations: 2, budget_usd: 1.5, confirm_contract: true, worktree_new: false, generator_coder: "codex", generator_model_profile: "ignored", evaluator_coder: "claude" });
    const o2 = await withConfig.tool("sprint_start", { goal: "g", workspace_dir: "/elsewhere", evaluator_model_profile: "strict" });
    eq("config defaults apply", [o2.max_iterations, o2.budget_usd, o2.confirm_contract, o2.worktree, o2.workspace_dir], [2, 1.5, true, "inherit", "/elsewhere"]);
    eq("an argument beats the setting for its role", withConfig.mission().roles, { planner: { coder: "", model_profile: "" }, generator: { coder: "codex", model_profile: "" }, evaluator: { coder: "", model_profile: "strict" } });
  });

  await group("planning", async () => {
    const h = fakeHost();
    await h.tool("sprint_start", { goal: "Build the app.", criteria: [{ id: "readme", description: "has a README", threshold: 80 }] });
    eq("first tick starts the Planner", await h.tick(), { asked: 0, spawns: 1, stops: 0 });
    const req = h.created[0];
    eq("planner request", [req.title, req.role, req.worktree, req.workspace, req.attach_plugins, req.coder, req.model_profile], ["Build the app. · Planner", "plugin:sprint/planner", "inherit", "/work/alpha", ["sprint"], undefined, undefined]);
    for (const part of ["You are the Planner", "m-00000001", "Build the app.", "readme (threshold 80", "$plugin_sprint__sprint_write_artifact", '"kind": "sprints"', "```json"]) check("planner brief has " + part, req.task.includes(part), req.task);
    let m = h.mission();
    eq("in flight", [m.inflight.role, m.inflight.session_id, m.sessions.length, m.sessions[0].tool_session], ["planner", "console:t1", 1, sp.toolSessionFor("console:t1")]);
    await h.tick();
    await h.tick();
    eq("nothing more is started while the Planner runs", h.created.length, 1);
    // The Planner writes with the tool; a bad plan is refused with what is wrong.
    await throws("a plan with no sprint", () => h.as("console:t1", "sprint_write_artifact", { kind: "sprints", content: '{"sprints":[]}' }), "the sprint plan has no sprint");
    await throws("a plan that is not JSON", () => h.as("console:t1", "sprint_write_artifact", { kind: "sprints", content: "I will plan soon" }), "no JSON object could be read");
    await throws("an unknown kind", () => h.as("console:t1", "sprint_write_artifact", { kind: "notes", content: "x" }), "kind must be one of");
    await throws("no content", () => h.as("console:t1", "sprint_write_artifact", { kind: "spec", content: "" }), "content is required");
    eq("spec written", (await h.as("console:t1", "sprint_write_artifact", { kind: "spec", content: "# Spec\nThe app." })).characters, 15);
    const wrote = await h.as("console:t1", "sprint_write_artifact", { kind: "sprints", content: "```json\n" + JSON.stringify(PLAN).replace("]}]}", "],}]}") + "\n```" });
    eq("plan written, repaired", [wrote.sprints, wrote.criteria, wrote.repaired], [2, 3, true]);
    eq("still planning until the Planner ends", h.mission().phase, "planning");
    h.settle("console:t1", { cost: 0.25 });
    await h.tick();
    m = h.mission();
    eq("planned", [m.sprints.length, m.plan_source, m.plan_error, m.spec, m.plan], [2, "planner", "", "# Spec\nThe app.", null]);
    eq("the owner's criterion is in the last sprint", m.sprints[1].criteria.map((c) => c.id + ":" + c.source + ":" + c.threshold), ["loads:planner:70", "readme:user:80"]);
    eq("the contract of sprint 1 is agreed at once and the Generator started", [m.phase, m.status, m.current_sprint, m.iteration, m.sprints[0].contract_status, m.sprints[0].contract_agreed_by, m.sprints[0].status, m.sprints[1].contract_status, m.inflight.role], ["generating", "running", 0, 1, "agreed", "auto", "active", "draft", "generator"]);
    eq("cost so far", m.cumulative_cost_usd, 0.25);
    await throws("the plan is locked", () => h.as("console:t1", "sprint_write_artifact", { kind: "sprints", content: PLAN }), "its sprint contract is locked");

    // A Planner without the tool (a coding CLI): the plan is read from its reply.
    const r = fakeHost();
    await r.tool("sprint_start", { goal: "Build the app." });
    await r.tick();
    r.settle("console:t1", { reply: "The app needs a CLI and a config file. It must start fast and fail loudly on a bad config, and nothing else is in scope for now.\n\n```json\n" + JSON.stringify(PLAN, null, 1) + "\n```" });
    await r.tick();
    m = r.mission();
    eq("plan from the reply", [m.sprints.length, m.plan_source, m.plan_error, m.phase], [2, "planner reply", "", "generating"]);
    check("the prose before it is the specification", m.spec.startsWith("The app needs a CLI") && !m.spec.includes("```"), m.spec);

    // No plan at all: the owner's sprints, else one sprint from the goal. Never wedged.
    const f = fakeHost();
    await f.tool("sprint_start", { goal: "Build the app.", sprints: [{ title: "Mine", criteria: ["it runs"] }] });
    await f.tick();
    f.settle("console:t1", { reply: "I could not decide." });
    await f.tick();
    m = f.mission();
    eq("fallback to the owner's sprints", [m.sprints.map((s) => s.title), m.sprints[0].criteria.map((c) => c.id + ":" + c.source), m.plan_source, m.phase], [["Mine"], ["s1u1:user"], "owner", "generating"]);
    check("the parse error is recorded", m.plan_error.includes("could not be read") && m.plan_error.includes("owner's sprints are used"), m.plan_error);
    const d = fakeHost();
    await d.tool("sprint_start", { goal: "Build the app." });
    await d.tick();
    d.settle("console:t1", { state: "error" });
    await d.tick();
    m = d.mission();
    eq("fallback to one default sprint", [m.sprints.length, m.sprints[0].title, m.sprints[0].criteria.length, m.plan_source, m.phase, m.status], [1, "Build the app.", 1, "default", "generating", "running"]);
    check("the Planner's error is recorded", m.plan_error.includes("ended in an error") && m.plan_error.includes("One sprint was made"), m.plan_error);
    const pb = sp.plannerBrief(f.mission());
    check("the brief shows proposed sprints", pb.includes("The owner proposed these sprints") && pb.includes('"Mine"'));
  });

  await group("contract confirmation", async () => {
    const h = await planned({ confirm_contract: true });
    let m = h.mission();
    eq("waits for the owner", [m.phase, m.status, m.reason, m.sprints[0].contract_status, m.inflight, h.created.length], ["contract", "waiting_user", "contract", "draft", null, 1]);
    await h.tick();
    await h.tick();
    eq("and starts nothing", h.created.length, 1);
    eq("pausing it and resuming leaves it waiting", [(await h.tool("sprint_pause")).status, (await h.tool("sprint_resume")).confirmed_contract], ["paused", false]);
    await h.tick();
    eq("waiting again", [h.mission().status, h.mission().reason, h.created.length], ["waiting_user", "contract", 1]);
    const out = await sp.mutate(h, (s, ctx) => sp.confirm(s, { mission: h.mission().id }, {}, ctx), h.clock);
    eq("confirm", [out.confirmed_contract, out.phase, out.iteration], [true, "generating", 1]);
    m = h.mission();
    eq("agreed by the owner", [m.sprints[0].contract_status, m.sprints[0].contract_agreed_by, m.status], ["agreed", "user", "running"]);
    await throws("confirming twice", () => sp.mutate(h, (s, ctx) => sp.confirm(s, {}, {}, ctx), h.clock), "does not wait for a contract");
    await h.tick();
    eq("the Generator starts", h.created[1].role, "plugin:sprint/generator");
    // The next sprint's contract waits again; sprint_resume confirms it.
    await round(h, { builds: 100, version: 100 });
    m = h.mission();
    eq("sprint 2 waits", [m.phase, m.status, m.reason, m.current_sprint, m.sprints[0].status], ["contract", "waiting_user", "contract", 1, "passed"]);
    eq("sprint_resume confirms", (await h.tool("sprint_resume")).confirmed_contract, true);
    eq("sprint 2 agreed", [h.mission().sprints[1].contract_agreed_by, h.mission().phase], ["user", "generating"]);
  });

  await group("the build and evaluate loop", async () => {
    const h = await planned({ max_iterations: 3, generator_coder: "codex", evaluator_model_profile: "strict" });
    let gen = h.created[1];
    eq("generator request", [gen.title, gen.role, gen.worktree, gen.workspace, gen.coder, gen.model_profile], ["Build the app. · S1 R1 Generator", "plugin:sprint/generator", "new", "/work/alpha", "codex", undefined]);
    for (const part of ["sprint 1 of 2, round 1 of at most 3", "# Spec", '"id": "version"', '"threshold": 90', '"status": "agreed"']) check("generator brief has " + part, gen.task.includes(part), gen.task);
    check("round 1 has no verdict", !gen.task.includes("Evaluator's verdict"));
    eq("the worktree is the mission's", h.mission().work_dir, "/state/worktrees/t2");

    // An evaluation written before the Evaluator of the round exists is refused, and so is the Generator's own.
    await throws("the Generator cannot grade itself", () => h.as("console:t2", "sprint_write_artifact", { kind: "evaluation", content: grades({ builds: 100, version: 100 }) }), "only from the Evaluator of the round that is being graded, not from the generator");
    await throws("the owner's conversation cannot grade", () => h.tool("sprint_write_artifact", { kind: "evaluation", content: grades({ builds: 100, version: 100 }) }), "only from the Evaluator");
    await throws("the Generator cannot rewrite the spec", () => h.as("console:t2", "sprint_write_artifact", { kind: "spec", content: "easier" }), "the generator cannot rewrite it");

    h.settle("console:t2", { cost: 1, reply: "I built it. Trust me, everything passes." });
    await h.tick();
    let m = h.mission();
    const ev = h.created[2];
    eq("the Evaluator is a fresh conversation in the Generator's worktree", [m.phase, m.inflight.role, ev.title, ev.role, ev.worktree, ev.workspace, ev.model_profile, ev.coder, ev.origin_session], ["evaluating", "evaluator", "Build the app. · S1 R1 Evaluator", "plugin:sprint/evaluator", "inherit", "/state/worktrees/t2", "strict", undefined, undefined]);
    check("blind: nothing the Generator said reaches the Evaluator", !ev.task.includes("Trust me") && !ev.task.includes("console:t2"), ev.task);
    for (const part of ["You are the Evaluator", "sprint 1 of 2, round 1", '"kind": "evaluation", "sprint": 1, "iteration": 1', "builds, version", "# Spec"]) check("evaluator brief has " + part, ev.task.includes(part), ev.task);

    await throws("the wrong round", () => h.as("console:t3", "sprint_write_artifact", { kind: "evaluation", iteration: 2, content: grades({ builds: 1 }) }), "grades sprint 1 round 1, not sprint 1 round 2");
    await throws("the wrong sprint", () => h.as("console:t3", "sprint_write_artifact", { kind: "evaluation", sprint: 2, content: grades({ builds: 1 }) }), "not sprint 2 round 1");
    await throws("grades for nothing in the contract", () => h.as("console:t3", "sprint_write_artifact", { kind: "evaluation", content: grades({ other: 100 }) }), "grades none of the contract's criteria");
    let wrote = await h.as("console:t3", "sprint_write_artifact", { kind: "evaluation", content: grades({ builds: 100 }) });
    eq("a partial evaluation is taken, and says what is missing", [wrote.overall_passed, wrote.ungraded], [false, ["version"]]);
    wrote = await h.as("console:t3", "sprint_write_artifact", {
      kind: "evaluation",
      sprint: 1,
      iteration: 1,
      content: "```json\n" + JSON.stringify({ grades: [{ criterion_id: "builds", score: 100, passed: true, evidence: "go build ./... exited 0" }, { criterion_id: "version", score: 60, passed: true, evidence: "app --version printed 0.9.0" }], overall_passed: true, feedback_summary: "Bump the version." }) + "\n```",
    });
    eq("writing again replaces it; the claim of a pass does not count", [wrote.overall_passed, wrote.weighted_score, wrote.ungraded], [false, 73.3, []]);
    eq("not applied before the Evaluator ends", h.mission().phase, "evaluating");
    h.settle("console:t3", { cost: 0.5 });
    await h.tick();
    m = h.mission();
    eq("a failed round goes back to the Generator", [m.phase, m.iteration, m.sprints[0].status, m.sprints[0].current_iteration, m.inflight.role, m.inflight.iteration], ["generating", 2, "active", 2, "generator", 2]);
    eq("the evaluation is kept", [m.sprints[0].evaluations["1"].overall_passed, m.sprints[0].evaluations["1"].source, m.sprints[0].evaluations["1"].session_id, m.sprints[0].evaluations["1"].grades[1].passed], [false, "tool", "console:t3", false]);
    gen = h.created[3];
    eq("round 2 builds in the same worktree", [gen.title, gen.worktree, gen.workspace], ["Build the app. · S1 R2 Generator", "inherit", "/state/worktrees/t2"]);
    for (const part of ["round 2 of at most 3", "The Evaluator's verdict on round 1 (failed, weighted score 73.3)", "- version: 60/90 FAILED", "Evidence: app --version printed 0.9.0", "- builds: 100/70 passed", "Feedback: Bump the version.", "Fix what failed"]) check("retry brief has " + part, gen.task.includes(part), gen.task);
    check("evidence of what passed is not repeated", !gen.task.includes("go build ./... exited 0"));

    // Round 2: the late Evaluator of round 1 cannot write into round 2.
    h.settle("console:t4", { cost: 1 });
    await h.tick();
    await throws("a stale Evaluator", () => h.as("console:t3", "sprint_write_artifact", { kind: "evaluation", content: grades({ builds: 100, version: 100 }) }), "only from the Evaluator of the round that is being graded, not from the evaluator of sprint 1 round 1");
    await h.as("console:t5", "sprint_write_artifact", { kind: "evaluation", content: grades({ builds: 100, version: 95 }) });
    h.settle("console:t5", { cost: 0.5 });
    await h.tick();
    m = h.mission();
    eq("the sprint passes on the evaluation, and sprint 2 begins", [m.sprints[0].status, m.sprints[0].passed_iteration, m.current_sprint, m.phase, m.iteration, m.sprints[1].contract_status, m.inflight.role, m.inflight.sprint], ["passed", 2, 1, "generating", 1, "agreed", "generator", 2]);
    eq("cost: every conversation of the mission", m.cumulative_cost_usd, 0.1 + 1 + 0.5 + 1 + 0.5);
    eq("sprint 2's Generator", [h.created[5].title, h.created[5].workspace, h.created[5].worktree], ["Build the app. · S2 R1 Generator", "/state/worktrees/t2", "inherit"]);
    check("sprint 2's brief has its own contract only", h.created[5].task.includes('"id": "loads"') && !h.created[5].task.includes('"id": "version"'));
    await round(h, { loads: 70 });
    m = h.mission();
    eq("the mission is done", [m.phase, m.status, m.reason, m.inflight, m.sprints[1].status], ["done", "done", "", null, "passed"]);
    const created = h.created.length;
    await h.tick();
    await h.tick();
    eq("a finished mission starts nothing and is no longer asked about", [h.created.length, sp.sessionsToAsk(h.state())], [created, []]);
    await throws("a finished mission cannot be resumed", () => h.tool("sprint_resume"), "is done");
    await throws("or paused", () => h.tool("sprint_pause"), "there is nothing to pause");
    const view = await h.tool("sprint_status", { spec: true });
    eq("status of it", [view.mission.phase, view.mission.sprints.length, view.mission.sprints[0].evaluations.length, view.mission.sprints[0].evaluations[1].overall_passed, view.mission.sessions.length, view.spec, view.missions.length], ["done", 2, 2, true, 7, "# Spec\nBuild the app.", 1]);
  });

  await group("an evaluation read from the reply, and none at all", async () => {
    const h = await planned({ evaluator_coder: "claude" });
    h.settle("console:t2");
    await h.tick();
    eq("the Evaluator runs in the coding CLI", [h.created[2].coder, h.created[2].model_profile], ["claude", undefined]);
    h.settle("console:t3", { reply: "I ran everything.\n```json\n{\"grades\":[{\"criterion_id\":\"builds\",\"score\":90,\"evidence\":\"exit 0\"},{\"criterion_id\":\"version\",\"score\":92,\"evidence\":\"1.0.0\"},],\"overall_passed\":true}\n```" });
    await h.tick();
    let m = h.mission();
    eq("read from the reply", [m.sprints[0].status, m.sprints[0].evaluations["1"].source, m.sprints[0].evaluations["1"].session_id, m.current_sprint], ["passed", "reply", "console:t3", 1]);

    // Sprint 2: an Evaluator that says nothing readable is replaced once, then the mission pauses.
    h.settle("console:t4");
    await h.tick();
    h.settle("console:t5", { reply: "Looks fine to me." });
    await h.tick();
    m = h.mission();
    eq("a fresh Evaluator grades the round again", [m.phase, m.status, m.iteration, m.inflight.role, m.inflight.session_id, m.sprints[1].evaluator_attempts, h.created[5].title], ["evaluating", "running", 1, "evaluator", "console:t6", 1, "Build the app. · S2 R1 Evaluator"]);
    h.settle("console:t6", { state: "error" });
    await h.tick();
    m = h.mission();
    eq("twice: paused, no round used up", [m.status, m.reason, m.phase, m.iteration, m.inflight, h.created.length], ["paused", "evaluator", "evaluating", 1, null, 6]);
    check("the reason is said", m.error.includes("ended in an error 2 times"), m.error);
    await h.tool("sprint_resume");
    await h.tick();
    eq("resume starts another Evaluator", [h.created.length, h.mission().inflight.role], [7, "evaluator"]);
  });

  await group("a stale evaluation is cleared before the Evaluator starts", async () => {
    const h = await planned();
    // Something already sits in the slot of the round that is about to be graded: a passing
    // evaluation, as an earlier run or a hand edit might have left.
    const state = h.state();
    const m0 = state.missions[state.newest];
    m0.sprints[0].evaluations["1"] = { ...sp.normalizeEvaluation(grades({ builds: 100, version: 100 }), m0.sprints[0].criteria), iteration: 1, source: "tool", session_id: "console:old", written_at: "" };
    h.json = JSON.stringify(state);
    eq("it is there", h.mission().sprints[0].evaluations["1"].overall_passed, true);
    h.settle("console:t2");
    await h.tick();
    eq("gone when the Evaluator is started", [h.mission().inflight.role, h.mission().sprints[0].evaluations], ["evaluator", {}]);
    // The same, put back while the Evaluator runs: it is not this Evaluator's, so it is not read.
    const again = h.state();
    again.missions[again.newest].sprints[0].evaluations["1"] = m0.sprints[0].evaluations["1"];
    h.json = JSON.stringify(again);
    h.settle("console:t3", { reply: "nothing" });
    await h.tick();
    const m = h.mission();
    eq("an evaluation that is not this round's Evaluator's is not read", [m.sprints[0].status, m.sprints[0].evaluations, m.sprints[0].evaluator_attempts, m.phase], ["active", {}, 1, "evaluating"]);
  });

  await group("out of rounds", async () => {
    const h = await planned({ max_iterations: 2 });
    await round(h, { builds: 100, version: 10 });
    eq("round 2", [h.mission().iteration, h.mission().phase], [2, "generating"]);
    await round(h, { builds: 100, version: 20 });
    let m = h.mission();
    eq("failed", [m.phase, m.status, m.reason, m.sprints[0].status, m.iteration, m.inflight, Object.keys(m.sprints[0].evaluations)], ["failed", "failed", "max_iterations", "failed", 2, null, ["1", "2"]]);
    const n = h.created.length;
    await h.tick();
    eq("nothing more is started", h.created.length, n);
    await throws("resume without more rounds", () => h.tool("sprint_resume"), "pass a higher max_iterations");
    const out = await h.tool("sprint_resume", { max_iterations: 3 });
    eq("resume with more rounds", [out.status, out.phase, out.iteration], ["running", "generating", 3]);
    await h.tick();
    check("round 3 gets round 2's verdict", h.created[n].task.includes("verdict on round 2") && h.created[n].task.includes("version: 20/90 FAILED"), h.created[n].task);
    await round(h, { builds: 100, version: 90 });
    eq("and can pass", [h.mission().sprints[0].status, h.mission().sprints[0].passed_iteration, h.mission().current_sprint], ["passed", 3, 1]);
  });

  await group("budget", async () => {
    const h = await planned({ budget_usd: 2 });
    eq("under budget: the Generator runs", [h.mission().status, h.mission().cumulative_cost_usd, h.created.length], ["running", 0.1, 2]);
    // The Generator's turn costs more than what is left. It is not cut off, but nothing follows.
    h.sessions["console:t2"].usage.cost_usd = 1.95;
    await h.tick();
    let m = h.mission();
    eq("paused as soon as the budget is spent", [m.status, m.reason, m.cumulative_cost_usd, m.inflight.role, h.stopped], ["paused", "budget", 2.05, "generator", []]);
    check("it says how much", m.error.includes("$2.05 of its $2.00 budget"), m.error);
    h.settle("console:t2", { cost: 2.4 });
    await h.tick();
    await h.tick();
    m = h.mission();
    eq("the turn that ran is applied, and no Evaluator is started", [m.phase, m.status, m.reason, m.inflight, h.created.length, m.cumulative_cost_usd], ["evaluating", "paused", "budget", null, 2, 2.5]);
    await throws("resume with the budget spent", () => h.tool("sprint_resume"), "has spent $2.50 of its $2.00 budget");
    await throws("a budget that is still too low", () => h.tool("sprint_resume", { budget_usd: 2.5 }), "of its $2.50 budget");
    eq("a higher budget resumes", (await h.tool("sprint_resume", { budget_usd: 10 })).status, "running");
    await h.tick();
    eq("the Evaluator starts", [h.mission().inflight.role, h.created.length], ["evaluator", 3]);
    // Exactly at the budget counts as spent; 0 is no limit.
    eq("at the budget", [0, 1.99, 2, 2.01].map((cost) => {
      const s = sp.emptyState();
      s.missions.x = { status: "running", phase: "done", budget_usd: 2, sessions: [{ session_id: "k", cost_usd: cost }] };
      const n = sp.normalize({ ...s, order: ["x"] });
      sp.advance(n, {}, {}, true, { now: () => T0, id: () => "i" });
      return n.missions.x.status;
    }), ["running", "running", "paused", "paused"]);
    const free = await planned({ budget_usd: 0 });
    free.sessions["console:t2"].usage.cost_usd = 5000;
    await free.tick();
    eq("no budget, no pause", [free.mission().status, free.mission().cumulative_cost_usd], ["running", 5000.1]);
    // A conversation that was deleted keeps the cost it had.
    delete free.sessions["console:t1"];
    await free.tick();
    eq("a deleted conversation's cost stays", [free.mission().cumulative_cost_usd, free.mission().sessions[0].state], [5000.1, "missing"]);
  });

  await group("pause, resume and stop", async () => {
    const h = await planned();
    eq("pause", await h.tool("sprint_pause"), { mission: "m-00000001", status: "paused", reason: "user", phase: "generating", stopping: false });
    h.settle("console:t2");
    await h.tick();
    await h.tick();
    let m = h.mission();
    eq("the running turn is applied; nothing new starts", [m.phase, m.status, m.inflight, h.created.length], ["evaluating", "paused", null, 2]);
    eq("resume", (await h.tool("sprint_resume")).status, "running");
    eq("resume of a running mission", (await h.tool("sprint_resume")).note, "The mission is already running.");
    await h.tick();
    eq("the Evaluator starts", h.mission().inflight.session_id, "console:t3");
    eq("pause and stop", (await h.tool("sprint_pause", { stop: true })).stopping, true);
    eq("the service stops the conversation", [await h.tick(), h.stopped, h.mission().stop_pending], [{ asked: 3, spawns: 0, stops: 1 }, ["console:t3"], false]);
    h.settle("console:t3", { state: "error" });
    await h.tick();
    m = h.mission();
    eq("a stopped Evaluator is not an evaluation", [m.phase, m.status, m.sprints[0].evaluations, m.sprints[0].evaluator_attempts], ["evaluating", "paused", {}, 1]);
    // A Generator that ends in an error pauses the mission; resume runs the round again.
    const g = await planned();
    g.settle("console:t2", { state: "error" });
    await g.tick();
    eq("the Generator failed", [g.mission().status, g.mission().reason, g.mission().phase, g.mission().iteration], ["paused", "generator", "generating", 1]);
    await g.tool("sprint_resume");
    await g.tick();
    eq("the round runs again in the same worktree", [g.created[2].title, g.created[2].workspace, g.created[2].worktree, g.mission().error], ["Build the app. · S1 R1 Generator", "/state/worktrees/t2", "inherit", ""]);
    // A conversation that was deleted while it ran.
    delete g.sessions["console:t3"];
    await g.tick();
    eq("a deleted conversation pauses the mission", [g.mission().status, g.mission().reason, g.mission().inflight], ["paused", "conversation_missing", null]);
    // A conversation that waits for the owner is not over.
    const w = await planned();
    w.sessions["console:t2"] = { exists: true, state: "waiting", waiting_kind: "approval", ask_summary: "run rm -rf build?" };
    await w.tick();
    eq("waiting is not ended", [w.mission().inflight.session_id, w.mission().sessions[1].state, w.mission().sessions[1].waiting, w.mission().phase], ["console:t2", "waiting", "run rm -rf build?", "generating"]);
    // Idle counts as ended only after the grace.
    w.sessions["console:t2"] = { exists: true, state: "idle" };
    await w.tick();
    eq("idle just after the start is not ended", w.mission().phase, "generating");
    w.now += sp.TIMES.idleGraceMs;
    await w.tick();
    eq("idle after the grace is", w.mission().phase, "evaluating");
    // Forget.
    await throws("forgetting a mission at work", () => sp.mutate(w, (s) => sp.forgetMission(s, { mission: "m-00000001" }, {}), w.clock), "still at work");
    await h.tick();
    eq("forget a paused one", [await sp.mutate(h, (s) => sp.forgetMission(s, { mission: "m-00000001" }, {}), h.clock), h.state().order, h.state().newest], [{ forgotten: "m-00000001" }, [], ""]);
  });

  await group("evidence-backed resume", async () => {
    const h = await planned();
    await round(h, { builds: 100, version: 95 });
    let m = h.mission();
    eq("sprint 1 passed, sprint 2 building", [m.sprints[0].status, m.current_sprint, m.inflight.role, m.inflight.sprint], ["passed", 1, "generator", 2]);
    // The state is edited: sprint 1's evaluation no longer proves a pass.
    const s = h.state();
    s.missions[s.newest].sprints[0].evaluations["1"].grades[1].score = 40;
    h.json = JSON.stringify(s);
    const before = h.created.length;
    await h.tick();
    m = h.mission();
    eq("put back to pending, and built again from round 1", [m.sprints[0].status, m.sprints[0].passed_iteration, m.current_sprint, m.phase, m.iteration, m.status, m.inflight.role, m.inflight.sprint, m.sprints[0].contract_agreed_by], ["active", 0, 0, "generating", 1, "running", "generator", 1, "kept"]);
    eq("one new Generator, for sprint 1", [h.created.length - before, h.created[before].title], [1, "Build the app. · S1 R1 Generator"]);
    check("it is written down", m.log.some((l) => l.text.includes("without an evaluation that proves it")), m.log);
    // The conversation that still runs for sprint 2 changes nothing when it ends.
    h.settle("console:t4");
    await h.tick();
    eq("the left-behind Generator changes nothing", [h.mission().phase, h.mission().current_sprint, h.mission().inflight.sprint], ["generating", 0, 1]);

    // A sprint marked passed with no evaluation at all, on a mission called done: paused, not rerun.
    const d = await planned();
    await round(d, { builds: 100, version: 95 });
    await round(d, { loads: 100 });
    eq("done", d.mission().status, "done");
    const ds = d.state();
    ds.missions[ds.newest].sprints[1].evaluations = {};
    ds.missions[ds.newest].sprints[0].evaluations["1"].overall_passed = "yes";
    d.json = JSON.stringify(ds);
    const n = d.created.length;
    await d.tick();
    await d.tick();
    m = d.mission();
    eq("a done mission without proof is paused at its first unproven sprint", [m.status, m.reason, m.phase, m.current_sprint, m.sprints.map((x) => x.status), d.created.length - n], ["paused", "evidence", "contract", 0, ["pending", "pending"], 0]);
    await d.tool("sprint_resume");
    await d.tick();
    eq("resume builds it again", [d.mission().phase, d.mission().sprints[0].status, d.created[n].title], ["generating", "active", "Build the app. · S1 R1 Generator"]);
    // A sprint that is proven is left alone, and skipped when the mission comes back to it.
    const k = await planned();
    await round(k, { builds: 100, version: 95 });
    const ks = k.state();
    const km = ks.missions[ks.newest];
    km.current_sprint = 0;
    km.phase = "contract";
    km.inflight = null;
    k.json = JSON.stringify(ks);
    await k.tick();
    eq("a proven sprint is not built again", [k.mission().current_sprint, k.mission().sprints[0].status, k.mission().inflight.sprint], [1, "passed", 2]);
    eq("verifyEvidence on a clean mission", sp.verifyEvidence(k.mission(), { now: () => T0 }), []);
    // sprint_resume checks too.
    const r = await planned();
    await round(r, { builds: 100, version: 95 });
    await r.tool("sprint_pause");
    const rs = r.state();
    rs.missions[rs.newest].sprints[0].evaluations = {};
    r.json = JSON.stringify(rs);
    const out = await r.tool("sprint_resume");
    eq("resume re-verifies", [out.sprint, out.phase, r.mission().sprints[0].status], [1, "contract", "pending"]);
  });

  await group("failures of the runtime", async () => {
    const h = fakeHost();
    await h.tool("sprint_start", { goal: "Build the app." });
    h.createError = () => "topic orchestration is unavailable in this runtime";
    let attempts = 0;
    const original = h.topics.create;
    h.topics.create = async (req) => {
      attempts++;
      return original(req);
    };
    await h.tick();
    let m = h.mission();
    eq("a failed start is written down and waits", [m.inflight, m.attempts, m.status, m.phase, m.retry_at - h.now], [null, 1, "running", "planning", 5000]);
    check("with its reason", m.error.includes("The Planner's conversation could not be started: topic orchestration is unavailable"), m.error);
    await h.tick();
    await h.tick();
    eq("no spinning: nothing is tried before the wait is over", attempts, 1);
    h.now += 5000;
    await h.tick();
    eq("then once more, with a longer wait", [attempts, h.mission().attempts, h.mission().retry_at - h.now], [2, 2, 10000]);
    for (let i = 0; i < 3; i++) {
      h.now += 60000;
      await h.tick();
    }
    m = h.mission();
    eq("after five failures the mission pauses", [attempts, m.status, m.reason, m.attempts], [5, "paused", "error", 0]);
    h.now += 600000;
    await h.tick();
    eq("and stays quiet", attempts, 5);
    h.createError = null;
    // The owner moves the Planner to another profile on the way; the other roles stay as they were.
    await h.tool("sprint_resume", { planner_model_profile: "careful" });
    await h.tick();
    eq("resume tries again", [attempts, h.mission().inflight.session_id, h.mission().error], [6, "console:t1", ""]);
    eq("with the role's new profile", [h.created[0].model_profile, h.created[0].coder, h.mission().roles], ["careful", undefined, { planner: { coder: "", model_profile: "careful" }, generator: { coder: "", model_profile: "" }, evaluator: { coder: "", model_profile: "" } }]);
    // A status that fails: nothing is settled, nothing is started twice, and it is said.
    h.statusError = "runtime is restarting";
    h.settle("console:t1");
    await h.tick();
    eq("status failure", [h.state().service.error.includes("runtime is restarting"), h.mission().inflight.session_id, h.created.length], [true, "console:t1", 1]);
    h.statusError = "";
    await h.tick();
    eq("and recovers", [h.state().service.error, h.mission().phase], ["", "generating"]);
    // A workspace that is no Git repository: the Generator works in it.
    const g = fakeHost();
    await g.tool("sprint_start", { goal: "g" });
    await g.tick();
    g.settle("console:t1");
    g.createError = (req) => (req.worktree === "new" ? 'workspace "/work/alpha" is not a git repository' : "");
    await g.tick();
    m = g.mission();
    eq("fallback to the workspace", [g.created[1].worktree, m.work_dir, m.worktree, m.inflight.role], ["inherit", "/work/alpha", "inherit", "generator"]);
    check("with a note", m.worktree_note.includes("not a git repository"), m.worktree_note);
    check("and the Generator is told to build in the workspace, not in a worktree", g.created[1].task.includes("Workspace: /work/alpha. Build here") && !g.created[1].task.includes("worktree"), g.created[1].task);
    // A Git repository whose worktree could not be made: the mission stays isolated. Nothing is
    // started in the original; the start is tried again, and then the mission pauses.
    const w = fakeHost();
    await w.tool("sprint_start", { goal: "g" });
    await w.tick();
    w.settle("console:t1");
    const tried = [];
    w.createError = (req) => {
      tried.push(req.worktree);
      return "git worktree add failed: fatal: '/state/worktrees/t2' already exists";
    };
    await w.tick();
    m = w.mission();
    eq("a failed worktree in a Git repository is not answered by the workspace", [tried, w.created.length, m.inflight, m.work_dir, m.worktree, m.worktree_note, m.status, m.attempts], [["new"], 1, null, "", "new", "", "running", 1]);
    check("its error is recorded", m.error.includes("git worktree add failed") && m.retry_at === w.now + 5000, m.error);
    for (let i = 0; i < sp.LIMITS.createAttempts - 1; i++) {
      w.now += 61000;
      await w.tick();
    }
    m = w.mission();
    eq("and after the retries the mission pauses, still isolated", [tried.every((x) => x === "new"), tried.length, w.created.length, m.status, m.reason, m.work_dir, m.worktree], [true, sp.LIMITS.createAttempts, 1, "paused", "error", "", "new"]);
    check("with the error", m.error.includes("git worktree add failed"), m.error);
    w.createError = null;
    await w.tool("sprint_resume");
    await w.tick();
    eq("resumed once the worktree can be made, it builds in it", [w.created[1].worktree, w.mission().work_dir], ["new", "/state/worktrees/t2"]);
    eq("which failures are a folder that is no Git repository", ['workspace "/w" is not a git repository', 'topics.create: workspace "/a \\"b\\"" is not a git repository', "worktree=new needs a git workspace", "git worktree add failed: fatal: not a git repository", 'git worktree add failed: workspace "x" is not a git repository', "git is not installed: exec: not found", "create worktrees directory: permission denied", "the repository is locked", ""].map(sp.isNotGitRepository), [true, true, true, false, false, false, false, false, false]);
    // A start that was never answered (the service died in the middle) is made again.
    const c = fakeHost();
    await c.tool("sprint_start", { goal: "g" });
    const cs = c.state();
    cs.missions[cs.newest].inflight = { role: "planner", sprint: 0, iteration: 0, token: "dead", session_id: "", requested_at: T0, started_at: 0 };
    c.json = JSON.stringify(cs);
    await c.tick();
    eq("an unanswered start is made again, once", [c.created.length, c.mission().inflight.session_id], [1, "console:t1"]);
    // An answer for a start the mission no longer waits on is dropped.
    const stale = c.state();
    sp.applySpawn(stale, { mission: stale.newest, token: "dead" }, { session_id: "console:zzz" }, "", { now: () => T0, id: () => "x" });
    eq("a stale answer is dropped", stale.missions[stale.newest].sessions.length, 1);
    // A state that is not a state.
    eq("normalize", [sp.normalize(null).order, sp.normalize({ missions: { a: 1, b: { sprints: "x", phase: 3 } }, order: ["b", "b", "zz"] }).order, sp.normalize({ missions: { b: {} } }).missions.b.status], [[], ["b"], "paused"]);
  });

  await group("where the Generator builds", async () => {
    // Round 1 with a new worktree: the place does not exist when the brief is written, so the
    // brief names the conversation's own workspace and forbids the original.
    const h = await planned();
    const first = h.created[1];
    eq("the first Generator is given a new worktree of the workspace", [first.worktree, first.workspace], ["new", "/work/alpha"]);
    const place = first.task.split("\n")[1];
    check("its brief names the worktree of the conversation", place.includes("a fresh Git worktree of /work/alpha") && place.includes("your working directory") && place.includes("[Worktree:") && place.includes("Build there, and only there"), place);
    check("and does not tell it to build in the original", !first.task.includes("Workspace: /work/alpha") && place.includes("/work/alpha itself is the original and must stay as it is"), place);
    // Once the worktree is known it is named, for the Generator and the Evaluator alike.
    h.settle(h.last());
    await h.tick();
    check("the Evaluator checks in the worktree", h.created[2].task.includes("Workspace: /state/worktrees/t2.") && h.created[2].workspace === "/state/worktrees/t2", h.created[2].task);
    await h.as(h.last(), "sprint_write_artifact", { kind: "evaluation", content: grades({ builds: 10, version: 10 }) });
    h.settle(h.last());
    await h.tick();
    check("round 2 names the worktree", h.created[3].task.includes("Workspace: /state/worktrees/t2. Build here") && !h.created[3].task.includes("fresh Git worktree"), h.created[3].task);
    // No worktree asked for: the workspace itself.
    const i = await planned({ worktree: "inherit" });
    check("worktree=inherit builds in the workspace", i.created[1].worktree === "inherit" && i.created[1].task.includes("Workspace: /work/alpha. Build here"), i.created[1].task);
  });

  await group("a coding CLI for the Planner and the Evaluator", async () => {
    eq("the role of a backend", [
      sp.roleFor({ roles: { planner: { coder: "claude" }, generator: { coder: "codex" }, evaluator: { coder: "grok" } } }, "planner"),
      sp.roleFor({ roles: { planner: { coder: "claude" }, generator: { coder: "codex" }, evaluator: { coder: "grok" } } }, "generator"),
      sp.roleFor({ roles: { planner: { coder: "claude" }, generator: { coder: "codex" }, evaluator: { coder: "grok" } } }, "evaluator"),
      sp.roleFor({ roles: { planner: { model_profile: "p" }, evaluator: {} } }, "planner"),
      sp.roleFor({ roles: { planner: { model_profile: "p" }, evaluator: {} } }, "evaluator"),
      sp.roleFor({ roles: {} }, "generator"),
    ], ["plugin:sprint/planner-cli", "plugin:sprint/generator", "plugin:sprint/evaluator-cli", "plugin:sprint/planner", "plugin:sprint/evaluator", "plugin:sprint/generator"]);
    // The whole loop on three coding CLIs. The stand-in refuses what the runtime refuses.
    const h = fakeHost({ planner_coder: "claude", generator_coder: "codex", evaluator_coder: "grok", evaluator_model_profile: "ignored" });
    await h.tool("sprint_start", { goal: "Build the app." });
    await h.tick();
    let m = h.mission();
    eq("the Planner starts in a coding CLI, as the role without a tool list", [h.created.length, h.created[0].role, h.created[0].coder, h.created[0].model_profile, m.error, m.inflight.role, m.sessions[0].role], [1, "plugin:sprint/planner-cli", "claude", undefined, "", "planner", "planner"]);
    check("and is told to hand its plan in with its reply", h.created[0].task.includes("runs in a coding CLI") && h.created[0].task.includes("the sprint plan as one ```json block") && !h.created[0].task.includes("If you do not have that tool"), h.created[0].task);
    h.settle("console:t1", { reply: "The app needs a CLI and a config file. It must start fast and fail loudly on a bad config, and nothing else is in scope.\n\n```json\n" + JSON.stringify(PLAN) + "\n```" });
    await h.tick();
    m = h.mission();
    eq("its plan is read from its reply", [m.sprints.length, m.plan_source, m.phase, h.created[1].role, h.created[1].coder], [2, "planner reply", "generating", "plugin:sprint/generator", "codex"]);
    h.settle(h.last(), { reply: "Built." });
    await h.tick();
    const ev = h.created[2];
    m = h.mission();
    eq("the Evaluator starts in a coding CLI, as the role without a tool list", [ev.role, ev.coder, ev.model_profile, ev.workspace, ev.worktree, m.inflight.role, m.sessions[2].role, m.error], ["plugin:sprint/evaluator-cli", "grok", undefined, "/state/worktrees/t2", "inherit", "evaluator", "evaluator", ""]);
    check("and is told to hand its evaluation in with its reply", ev.task.includes("runs in a coding CLI") && ev.task.includes("that JSON as one ```json block") && !ev.task.includes("If you do not have that tool"), ev.task);
    h.settle(h.last(), { reply: "Checked.\n```json\n" + JSON.stringify(grades({ builds: 90, version: 95 })) + "\n```" });
    await h.tick();
    m = h.mission();
    eq("its evaluation is read from its reply", [m.sprints[0].status, m.sprints[0].evaluations["1"].source, m.sprints[0].evaluations["1"].session_id, m.current_sprint], ["passed", "reply", "console:t3", 1]);
    eq("no coding CLI was ever asked to take a tool-limited role", h.asked.filter((r) => r.coder && LIMITED_ROLES.includes(r.role)).length, 0);
    eq("and no model was given a role without its tool list", h.asked.filter((r) => !r.coder && /-cli$/.test(r.role)).length, 0);
    // On the agent's engine the tool-limited roles stay, with or without a profile.
    const e = await planned({ evaluator_model_profile: "strict", planner_model_profile: "deep" });
    e.settle(e.last());
    await e.tick();
    eq("models keep the tool-limited roles", e.created.map((r) => [r.role, r.coder, r.model_profile]), [["plugin:sprint/planner", undefined, "deep"], ["plugin:sprint/generator", undefined, undefined], ["plugin:sprint/evaluator", undefined, "strict"]]);
    check("and the tool", e.created[0].task.includes("If you do not have that tool") && e.created[2].task.includes("If you do not have that tool"));
    // The stand-in itself: what the mission would have met with the tool-limited role.
    let refused = "";
    try {
      await h.topics.create({ role: "plugin:sprint/evaluator", coder: "grok" });
    } catch (err) {
      refused = sp.errorText(err);
    }
    check("the stand-in refuses a coding CLI in a tool-limited role", refused.includes("a coder cannot take this role"), refused);
    // A backend changed on resume counts for the conversations still to come.
    const c = await planned();
    await c.tool("sprint_pause");
    await c.tool("sprint_resume", { evaluator_coder: "claude" });
    c.settle(c.last());
    await c.tick();
    eq("a coder chosen on resume takes the variant too", [c.created[2].role, c.created[2].coder], ["plugin:sprint/evaluator-cli", "claude"]);
  });

  await group("owner criteria that share an id across sprints", async () => {
    // The owner asks for "tests" twice: 85 in the first sprint, 95 in the second.
    const mine = sp.normalizeSprints([
      { title: "Parser", criteria: [{ id: "tests", description: "the parser's tests pass", threshold: 85 }] },
      { title: "CLI", criteria: [{ id: "tests", description: "the CLI's tests pass", threshold: 95 }, { id: "help", description: "--help prints usage", threshold: 80 }] },
    ], "user");
    eq("as proposed", mine.map((s) => s.criteria.map((c) => c.id + ":" + c.threshold)), [["tests:85"], ["tests:95", "help:80"]]);
    const first = { id: "tests", description: "the parser's tests pass", threshold: 85, weight: 1, source: "user" };
    const second = { id: "tests", description: "the CLI's tests pass", threshold: 95, weight: 1, source: "user" };
    // The plan lowers both and calls them its own.
    const lowered = sp.normalizeSprints({ sprints: [
      { title: "Parser", criteria: [{ id: "tests", description: "some tests exist", threshold: 10, source: "planner" }, { id: "lint", description: "lint passes" }] },
      { title: "CLI", criteria: [{ id: "tests", description: "most tests pass", threshold: 40, source: "planner" }, { id: "fast", description: "claims", threshold: 1, source: "user" }] },
    ] }, "");
    let built = sp.buildSprints(lowered, [], mine);
    eq("the first sprint keeps its own", built[0].criteria, [first, { id: "lint", description: "lint passes", threshold: 70, weight: 1, source: "planner" }]);
    eq("the second sprint keeps its own, at its own bar", built[1].criteria[0], second);
    eq("the second sprint's other criteria", built[1].criteria.slice(1).map((c) => c.id + ":" + c.threshold + ":" + c.source), ["fast:1:planner", "help:80:user"]);
    // The plan leaves them out, or keeps only one.
    built = sp.buildSprints(sp.normalizeSprints({ sprints: [{ title: "Parser", criteria: [{ id: "x", description: "x" }] }, { title: "CLI" }] }, ""), [], mine);
    eq("both left out: both put back, each in its sprint", [built[0].criteria.filter((c) => c.source === "user"), built[1].criteria.filter((c) => c.id === "tests")], [[first], [second]]);
    built = sp.buildSprints(sp.normalizeSprints({ sprints: [{ title: "Parser", criteria: [{ id: "tests", description: "kept" }] }, { title: "CLI", criteria: [{ id: "other", description: "y" }] }] }, ""), [], mine);
    eq("one kept, the other put back", [built[0].criteria, built[1].criteria.find((c) => c.id === "tests")], [[first], second]);
    // The plan puts the second sprint's requirement into the first sprint twice, or in the wrong sprint.
    built = sp.buildSprints(sp.normalizeSprints({ sprints: [{ title: "Parser", criteria: [{ id: "help", description: "moved and weakened", threshold: 5 }] }, { title: "CLI", criteria: [] }] }, ""), [], mine);
    eq("a criterion of another sprint is the Planner's there, under another id", built[0].criteria.map((c) => c.id + ":" + c.threshold + ":" + c.source), ["help-s1:5:planner", "tests:85:user"]);
    eq("and the owner's stays in its sprint", built[1].criteria.map((c) => c.id + ":" + c.threshold + ":" + c.source), ["tests:95:user", "help:80:user"]);
    // The plan has one sprint only: both requirements meet in it, and both are kept.
    built = sp.buildSprints(sp.normalizeSprints({ sprints: [{ title: "All", criteria: [{ id: "tests", description: "weak", threshold: 1 }] }] }, ""), [], mine);
    eq("two that meet in one sprint are both kept, under two ids", built[0].criteria.map((c) => [c.id, c.threshold, c.description, c.source]), [["tests", 85, "the parser's tests pass", "user"], ["tests-s2", 95, "the CLI's tests pass", "user"], ["help", 80, "--help prints usage", "user"]]);
    // The mission's own criteria are a scope of their own: one of them may share an id with a sprint's.
    const top = sp.normalizeCriteria([{ id: "tests", description: "the whole suite passes", threshold: 100 }], "user", "u");
    built = sp.buildSprints(lowered, top, mine);
    eq("the mission's own criterion is kept beside the sprints'", built.map((s) => s.criteria.filter((c) => c.source === "user").map((c) => c.id + ":" + c.threshold)), [["tests:85"], ["tests:95", "tests-u:100", "help:80"]]);
    built = sp.buildSprints(sp.normalizeSprints({ sprints: [{ title: "Parser", criteria: [{ id: "tests", description: "a" }, { id: "tests-u", description: "squats on the id" }] }] }, ""), top, []);
    eq("the mission's own criterion alone is as before", built[0].criteria.map((c) => c.id + ":" + c.threshold + ":" + c.source), ["tests:100:user", "tests-u:70:planner"]);
    for (const sprints of [sp.buildSprints(lowered, top, mine), sp.buildSprints(sp.normalizeSprints({ sprints: [{ title: "All", criteria: [{ id: "tests-s2", description: "squats" }, { id: "tests", description: "weak" }] }] }, ""), top, mine)]) {
      for (const sprint of sprints) eq("ids are unique in sprint " + sprint.n, new Set(sprint.criteria.map((c) => c.id)).size, sprint.criteria.length);
      eq("every owner requirement is there, at its bar", sprints.flatMap((s) => s.criteria).filter((c) => c.source === "user").map((c) => c.description + ":" + c.threshold).sort(), ["--help prints usage:80", "the CLI's tests pass:95", "the parser's tests pass:85", "the whole suite passes:100"]);
    }
    eq("an id that an object has by birth is no owner's", sp.buildSprints([{ title: "a", description: "", criteria: [{ id: "constructor", description: "c", threshold: 70, weight: 1, source: "user" }] }], [], [])[0].criteria.map((c) => c.id + ":" + c.source), ["constructor:planner"]);
    // Through the mission: the Planner's tool call cannot lower either.
    const h = fakeHost();
    await h.tool("sprint_start", { goal: "Build the app.", sprints: [{ title: "Parser", criteria: [{ id: "tests", description: "the parser's tests pass", threshold: 85 }] }, { title: "CLI", criteria: [{ id: "tests", description: "the CLI's tests pass", threshold: 95 }] }] });
    await h.tick();
    await h.as("console:t1", "sprint_write_artifact", { kind: "sprints", content: JSON.stringify({ sprints: [{ title: "Parser", criteria: [{ id: "tests", description: "weak", threshold: 20 }] }, { title: "CLI", criteria: [{ id: "tests", description: "weak", threshold: 30, source: "planner" }] }] }) });
    h.settle("console:t1");
    await h.tick();
    eq("in the mission's contracts", h.mission().sprints.map((s) => s.criteria), [[first], [second]]);
    // A grade of 90 passes the first sprint and fails the second.
    await round(h, { tests: 90 });
    eq("90 passes the sprint that asks 85", [h.mission().sprints[0].status, h.mission().current_sprint], ["passed", 1]);
    await round(h, { tests: 90 });
    eq("and fails the sprint that asks 95", [h.mission().sprints[1].status, h.mission().sprints[1].evaluations["1"].overall_passed, h.mission().sprints[1].evaluations["1"].grades[0].threshold], ["active", false, 95]);
  });

  await group("who may call", async () => {
    const h = await planned();
    const contact = { kind: "contact", id: "tg:1" };
    const group2 = { kind: "conversation", id: "slack:c1", speaker_is_owner: true };
    for (const audience of [contact, group2]) {
      const who = audience.kind;
      await throws(who + " cannot start", () => h.tool("sprint_start", { goal: "g" }, { audience }), "only the owner can start a sprint mission");
      await throws(who + " cannot read", () => h.tool("sprint_status", {}, { audience }), "only the owner can read sprint missions");
      await throws(who + " cannot pause", () => h.tool("sprint_pause", {}, { audience }), "only the owner can pause");
      await throws(who + " cannot resume", () => h.tool("sprint_resume", {}, { audience }), "only the owner can resume");
      await throws(who + " cannot write, and learns nothing", () => h.tool("sprint_write_artifact", { kind: "spec", content: "x", mission: "m-00000001" }, { audience }), "only the owner or a conversation of the mission");
      await throws(who + " gets the same answer for a mission that is not there", () => h.tool("sprint_write_artifact", { kind: "spec", content: "x", mission: "m-nope" }, { audience }), "only the owner or a conversation of the mission");
    }
    const json = h.json;
    await throws("a refusal of an empty state says nothing either", () => fakeHost().tool("sprint_status", {}, { audience: contact }), "only the owner");
    eq("nothing was changed", h.json, json);
    eq("owner audience", (await h.tool("sprint_status", {}, { audience: { kind: "owner" } })).mission.mission, "m-00000001");
    eq("no audience (a scheduled job)", (await h.tool("sprint_status", {}, { audience: undefined })).mission.mission, "m-00000001");
    eq("isOwnerCall", [sp.isOwnerCall({}), sp.isOwnerCall({ audience: { kind: "owner" } }), sp.isOwnerCall({ audience: contact }), sp.isOwnerCall({ audience: group2 }), sp.isOwnerCall({ audience: {} })], [true, true, false, false, false]);
    // The mission's own conversation may write its artifact whatever audience its call carries.
    h.settle("console:t2");
    await h.tick();
    const wrote = await h.as("console:t3", "sprint_write_artifact", { kind: "evaluation", content: grades({ builds: 100, version: 100 }) }, contact);
    eq("a mission's Evaluator writes by its session", [wrote.ok, wrote.overall_passed], [true, true]);
    await throws("but it cannot start a mission", () => h.as("console:t3", "sprint_start", { goal: "g" }, contact), "only the owner");
    // A second mission: a conversation's default mission is its own.
    const second = (await h.tool("sprint_start", { goal: "Another." })).mission;
    eq("the newest is the default for the owner", (await h.tool("sprint_status")).mission.mission, second);
    eq("a mission's conversation defaults to its mission", (await h.as("console:t3", "sprint_status")).mission.mission, "m-00000001");
    eq("the other missions are listed", (await h.tool("sprint_status")).missions.map((x) => x.mission), [second, "m-00000001"]);
  });

  await group("limits", async () => {
    const h = fakeHost();
    for (let i = 0; i < sp.LIMITS.missions; i++) await h.tool("sprint_start", { goal: "g" + i });
    await throws("too many open missions", () => h.tool("sprint_start", { goal: "one more" }), "open sprint missions");
    const s = h.state();
    s.missions[s.order[3]].status = "done";
    h.json = JSON.stringify(s);
    const out = await h.tool("sprint_start", { goal: "one more" });
    eq("a finished one makes room", [h.state().order.length, h.state().order.includes(s.order[3]), h.state().newest], [sp.LIMITS.missions, false, out.mission]);
    await throws("a goal that is too long", () => h.tool("sprint_start", { goal: "x".repeat(sp.LIMITS.goal + 1) }), "goal is longer than");
    // The state stays under its size: finished missions go first, then evidence is shortened.
    const big = sp.emptyState();
    const criteria = sp.normalizeCriteria(["a", "b"], "");
    for (const id of ["old", "live"]) {
      big.missions[id] = { id, status: id === "old" ? "done" : "running", phase: "generating", spec: "s".repeat(30000), sprints: [{ criteria, evaluations: { 1: sp.normalizeEvaluation({ grades: [{ criterion_id: "c1", score: 1, evidence: "e".repeat(1500) }] }, criteria) } }], sessions: [], log: [] };
      big.order.push(id);
    }
    const n = sp.normalize(big);
    sp.fit(n, 40000);
    eq("the finished mission went", n.order, ["live"]);
    check("and it fits", sp.utf8Length(JSON.stringify(n)) <= 40000);
    sp.fit(n, 9000);
    check("then the text is shortened", sp.utf8Length(JSON.stringify(n)) <= 9000 && n.missions.live.sprints[0].evaluations["1"].grades[0].evidence.length < 1500, sp.utf8Length(JSON.stringify(n)));
    let failed = "";
    try {
      sp.fit(n, 300);
    } catch (err) {
      failed = sp.errorText(err);
    }
    check("what cannot fit fails", failed.includes("does not fit"), failed);
    const spec = await planned();
    const wrote = await spec.tool("sprint_write_artifact", { kind: "spec", content: "y".repeat(sp.LIMITS.spec + 10) });
    eq("a long spec is clipped", [wrote.clipped, spec.mission().spec.length], [true, sp.LIMITS.spec + 1]);
  });

  return { count, failures };
}
