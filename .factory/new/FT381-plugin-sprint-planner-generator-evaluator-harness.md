# Plugin (`plugins/sprint`): GAN-style Planner → Contract → Generator ⇄ blind Evaluator sprint harness

## lyric · 2026-12-28 01:05

Depends on Wave-1 upgrades: `FT373`, `FT374`, `FT375`, `FT376`, and `FT377`. Keep in `backlog/` until Wave 1 merges into `master`, then move to `new/`.

### Goal

Build an official installable plugin at `plugins/sprint/` implementing the adversarial **Planner → Sprint Contract → Generator ⇄ Blind Evaluator** harness for long-horizon development tasks—completely outside `agent.Engine` as a `.morph-plugin` (`"capabilities": ["workspace", "orchestration"]`, `agents/{planner,generator,evaluator}.md`, `moejs` `service.js` + `tools.js`, and `canvas/index.html`).

### Required behaviour

1. **Roles & Clean-Context Blind Evaluation (`agents/*.md` + `service.js`)**:
   - Ship three qualified roles in `agents/`: `planner.md` (read-only + spec authoring), `generator.md` (full build/test implementation), and `evaluator.md` (strict adversarial verifier that runs real commands/tests and grades against contract criteria without seeing the generator's internal chain-of-thought).
   - Allow configuring distinct `model_profile` / `coder` backends for `generator` vs `evaluator` in plugin `config` (defaulting to heterogeneous cross-checking when configured, plus `max_iterations` default `5` and `budget_usd` ceiling).
2. **4-Phase Durable State Machine (`<MORPH_PLUGIN_DATA>/missions/<id>/`)**:
   - **Phase 1 (`planning`)**: runs `plugin:sprint/planner` in a dedicated topic to write `spec.md` and `sprints.json` (each sprint defining `criteria[]: { id, description, threshold (default 70), weight, source: "user" | "planner" }`, parsed with lenient code-fence stripping / JSON repair).
   - **Phase 2 (`contract`)**: locks `sprints/sprint-<N>/contract.json` (`status: "agreed"`), optionally pausing for user confirmation when `confirm_contract: true` is enabled in plugin config.
   - **Phase 3 & 4 (`generating` ⇄ `evaluating` loop, up to `max_iterations`)**:
     - Runs `generator` in the mission's workspace (or isolated `worktree: "new"`), passing `spec.md`, `contract.json`, and any prior failed `evaluation-<M-1>.json`.
     - Spawns a **fresh, isolated `evaluator` topic** per evaluation round (deleting any stale target `evaluation-<M>.json` beforehand so a resumed run can never read a stale file!) to test the workspace and write ` grades[]: { criterion_id, score, passed, evidence } ` + `overall_passed` + `feedback_summary`.
     - Checks cumulative mission spend via `host.topics.status` (`usage.cost_usd`); pauses the mission if `budget_usd` is exceeded.
   - **Evidence-backed resume**: if `morph` restarts mid-mission, `service.js` resumes from the first unfinished sprint—**re-verifying** that every sprint marked `passed` actually has a recorded `evaluation-*.json` with `overall_passed == true` on disk (resetting unverified `passed` rows back to `pending`).
3. **Tools & Canvas (`tools.js`, `canvas/index.html`)**:
   - `tools.js`: `sprint_start`, `sprint_status`, `sprint_pause`, `sprint_resume`, `sprint_write_artifact`.
   - `canvas/index.html` (`surface: "both"`): live phase timeline, sprint cards, per-criterion score matrix (`score / threshold`, `user` vs `planner` provenance badge, expandable evidence), cumulative USD spend, and `open_session` links to inspect every Planner, Generator, and Evaluator topic.
   - Validate with `morph plugins validate ./plugins/sprint` and unit/integration tests covering contract grading, failed-round retry feedback, budget pause, and evidence-backed resume.
