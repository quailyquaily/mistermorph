# Plugins: swarm background service has no host.topics ("topic orchestration is unavailable in this runtime") — keep the binding across every start path, and say so when the runtime cannot provide it

## lyric · 2026-12-29 00:40

A minimal swarm test on the live Console (`morph_nest`, 2026-12-29 00:33–00:36 JST) built its board and then stopped dead: the worker was never started and nobody was woken. Every `host.topics` call the swarm's background service made failed with `topic orchestration is unavailable in this runtime`.

The first guess was that a config reload re-starts services without re-binding the orchestrator. Reading `origin/master@9dcee8b29` and the running binary does not support that guess. What was found is below, with what is confirmed and what is not kept apart.

### Problem / reproduction (live evidence)

1. In a Console topic, following the swarm skill: `swarm_add(name="ping", coordinator_session="console:<topic_id>", task=...)` succeeded and made the board (swarm `sw-68e494`). `swarm_post("@ping 开始测试")` then succeeded (seq=3, to=[ping]).
2. The worker `ping` went straight to `failed`. It was never woken and never posted. The board's second post, from `monitor`, reads: `Could not start the conversation of ping: topic orchestration is unavailable in this runtime`. The coordinator member carries `doorbell: topic orchestration is unavailable in this runtime`. The Canvas showed `The swarm could not ask about its conversations: topic orchestration is unavailable in this runtime`.
   - Read back from `/var/lib/morph_nest/plugins/.data/swarm/state.json` after the test: member `ping` has `spawn: "failed"`, `error: "topic orchestration is unavailable in this runtime"`; member `coordinator` has `error: "doorbell: topic orchestration is unavailable in this runtime"`.
3. The swarm manifest declares the capability (`plugins/swarm/.morph-plugin/plugin.json`: `"capabilities": ["workspace", "orchestration"]`), the service was running (`/var/lib/morph_nest/logs/mistermorph-2026-12-29.jsonl` line 802: `plugin_service_started`, `plugin: swarm`, `entry: service.js`, at 00:32:40), and the board could be read and written. The only thing that failed was the service reaching `host.topics`.

### Confirmed cause of this occurrence: the running binary predates `3afbf7f7e`

- `3afbf7f7e` (2026-12-28 17:21:24 +0900, `feat(plugins): give background service modules host.topics`) is the commit that gives service modules an orchestrator at all. Its message says so: before it, "a plugin's service module was started without a topic orchestrator, so its host.topics calls failed whatever the plugin declared."
- The running binary `/opt/morph/morph` (written 2026-12-29 00:23:22 +0900; `morph_nest` started 00:24:00, pid 549344) is UPX-packed, so `strings`/`grep` on it show nothing and `go version -m` calls it "not a Go executable". A copy unpacked with `upx -d` reports `vcs.revision=98c07a07a27d5e12e3b7babaa9bfecdcb74c83e0`, `vcs.time=2026-12-28T11:35:30Z`, `vcs.modified=true`, `go1.27.5`.
- `3afbf7f7e` is **not** an ancestor of `98c07a07a` (`git merge-base --is-ancestor` fails). It reached master later, through the FT379–FT382 merges. In the unpacked binary the symbols `pluginservice.(*Manager).SetOrchestration`, `ReleaseOrchestration` and `managerOrchestrator` do not occur, while `pluginmemory.(*Manager).SetOrchestration` does. `vcs.modified=true` means the build tree had uncommitted changes, but they did not include this binding.
- So in the running binary the message comes from the fall-through at `internal/pluginjs/host.go:161` (same line at `98c07a07a` and on master): the service host was started with neither `Orchestration` nor `OrchestrationFunc`.
- The swarm plugin was installed at 00:32 from a checkout of master `9dcee8b29` (`/var/lib/morph_nest/plugins/swarm/` is a whole repository clone; the plugin is `plugins/swarm/` inside it). The plugin (FT380) is newer than the runtime it was installed into, and nothing noticed.
- No config reload is needed to explain the failure. Whether one happened between 00:24 and 00:33 was not checked.

### Code facts on `origin/master@9dcee8b29`

- `internal/pluginservice/pluginservice.go:292` declares `errNoOrchestration` ("topic orchestration is unavailable in this runtime"); `managerOrchestrator.current()` returns it at `:297-298` when `Manager.orchestration == nil`. Every service host is started with `Orchestration: managerOrchestrator{m}` (`:528`), which looks the orchestrator up on each call.
- `SetOrchestration` is at `:266`, `ReleaseOrchestration` at `:277`.
- The service manager is bound in exactly one place: the end of the Console runtime constructor, `cmd/mistermorph/consolecmd/local_runtime.go:352-355` (`pluginmemory.For(...).SetOrchestration(out)`, `pluginservice.For(...).SetOrchestration(out)`), and only when `gen.paths.StateDir` is not empty. It is released on close at `:1053-1056`.
- `applyPreparedGenerationLocked` (`local_runtime.go:807`) only calls `Acquire` / `Reconcile` / `Close` on the service manager (`:847-854`); it does not bind. **But the binding is to the runtime object and lives on the per-state-folder `Manager`, not on the generation.** Paths are boot-only (`:819-821`), so a reload keeps the same `Manager`, and services restarted by `Reconcile` get `managerOrchestrator{m}` again. By reading, a reload on master does not lose the binding. This has not been run, and no test covers it.
- Gaps that are real on master:
  1. **Start-up window.** The constructor applies the first generation at `:335` (which starts services through `Acquire` at `:847`) before it binds at `:352-355`. A service whose first tick calls `host.topics` in that window gets `errNoOrchestration`. Not observed live; follows from the order of the code.
  2. **Other runtimes never bind.** `Acquire`/`Reconcile` are also called from `internal/channelruntime/core/channel_generation.go:28,46`, `internal/channelruntime/taskruntime/plugins.go:42`, `internal/channelruntime/awareness/run.go:1116`, `internal/daemonruntime/server_plugins.go:36,48` and `cmd/mistermorph/consolecmd/relay.go:66`. None of them calls `SetOrchestration`. In a process without a Console local runtime for that state folder, a service's `host.topics` always fails. Whether that is intended is not written down anywhere.
  3. **Test coverage.** The only test is `TestServiceTopicsUseTheBoundOrchestrator` (`internal/pluginservice/pluginservice_test.go:416`), which drives the `Manager` directly. No test outside `internal/pluginservice` mentions `SetOrchestration`; nothing exercises the Console runtime's constructor, a reload, or close-then-successor.
  4. **Nothing reports a runtime that cannot serve a plugin.** `assets/schema/morph-plugin.schema.json` has no minimum-host-version or required-feature field, so a plugin that needs service-side `host.topics` installs and starts on a binary without it. The failure only shows as a monitor post after `swarm_add` has already answered success.
- Plugin side: `plugins/swarm/lib/swarm.js:1135-1138` (`applySpawn`) marks the member `spawn = "failed"` and appends the `Could not start the conversation of …` monitor post; `:1249` sets `state.service.error` to `The swarm could not ask about its conversations: …`. `plugins/swarm/tests/swarm_test.js:893-897` already covers that last message.

### Required behaviour

1. Whenever a plugin that declares `orchestration` is installed and enabled, its background service can use `host.topics` in a Console runtime, on every start path: first construction, config reload, generation change, and a runtime that closes after its successor started. The binding must be in place before a service can make its first call (close the start-up window above), or the first calls must wait or retry instead of failing. After a reload `topic orchestration is unavailable in this runtime` must not appear.
2. A clean restart must work too. First step of this item: deploy a binary that contains `3afbf7f7e` to `morph_nest` and re-run the reproduction. If it passes, record that here; the remaining work is then gaps 1–4. If it still fails on a binary that has the commit, that is a new finding and takes priority.
3. The capability gate is not loosened. A plugin that does not declare `orchestration`, or is disabled or not installed, still fails closed on `host.topics` and `/plugins/orchestration/*` with 403 `capability_not_declared` (the FT376 contract; `internal/plugins/orchestration.go:12,93`, `internal/pluginjs/host.go:141-150`).
4. Failure is visible at the point of the call. When the runtime cannot provide orchestration to the service, `swarm_add` must not report plain success and leave a worker that will never be answered: either the binding works, or the tool result itself says the worker could not be started and why. The existing monitor post and member `failed` state stay.
5. Decide and write down what a service's `host.topics` does in runtimes without a Console local runtime (gap 2): bind an orchestrator there, or keep failing with a message that names the reason. Either way it is stated in the plugin docs and tested.
6. A plugin installed into a runtime that lacks what it needs is reported when it is installed or when its service starts, not on first use. How (a manifest minimum version, a feature probe from the service, or other) is for the implementer; say which was chosen.

### Acceptance

- The minimal swarm run passes end to end on a supported runtime, with the steps recorded: `swarm_add` starts the worker → an `@name` post wakes it (no polling) → the worker's `[done] @coordinator` wakes the coordinator → the coordinator settles. If an existing harness is used, name the exact test; `plugins/swarm/tests/swarm_test.js` is the plugin's unit harness and does not go through the Go runtime, so a run through the real service manager is needed.
- New regression tests at the Console runtime level (not only on `pluginservice.Manager`): after a reload (a new prepared generation applied to a live runtime) a service still reaches `host.topics` and `create` / `send` succeed; a service that calls `host.topics` on its first tick at start-up does not get `errNoOrchestration`; a runtime that closes after its successor started does not unbind the successor; a plugin without the capability is still refused with `capability_not_declared`.
- A test for requirement 4 (the tool result names the failure) and for whichever way requirement 6 is done.
- `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes.

### Not confirmed

- That a binary containing `3afbf7f7e` makes the live reproduction pass. No such binary was deployed or run for this entry.
- That a config reload loses the binding. Reading master says it does not; nothing was run.
- That the start-up window (gap 1) can be hit in practice by the swarm service.
- What the uncommitted changes in the build tree of the running binary were (`vcs.modified=true`).

## lyric · 2026-12-29 00:46
Parked in stop/ at the owner's request (2026-12-29 00:46 JST): do not build for now. A build run picked this item up at 00:45 JST and was canceled before committing anything; its worktree is clean at the base commit.
