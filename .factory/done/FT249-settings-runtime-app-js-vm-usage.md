---
branch: factory/FT249-settings-runtime-app-js-vm-usage
round: 1
---
# Settings › Runtime shows the app's own JS VM: its limits and live usage

## lyric · 2026-12-03 08:25
(Written by cc from my words in a session; a prototype exists.)

A user reported the desktop UI froze at its 256 MB JavaScript memory limit. That 256 MB is nsh's
own default for an embedded app: `nsh_engine::Limits::default()` — a 256 MiB heap, 2 s a call,
200,000 nodes — and the desktop app never lifts it, so the VM is stopped and the window freezes with
no self-recovery (root cause traced earlier; see `desktop/nsh/src/shell.rs` and the vendored
`nsh-platform-gpui`). Before deciding whether to raise the ceiling or hunt an overflow, I want the
**baseline**: what the VM actually holds while it runs normally.

**What to add:** in the desktop app, Settings › Runtime gets an **"App JS VM"** card showing the
app's own JavaScript VM (not the agent's):

- **JS heap** — bytes used against the limit (e.g. `46.0 MiB of 256 MiB (18%)`).
- **Nodes** — live nodes against the limit (e.g. `18,342 of 200,000 (9%)`).
- **JS objects** — live JS objects (a figure, no limit).
- **Call budget** — the per-call time limit (e.g. `2 s per call`).

So I can see the running baseline and then choose: raise the limit, or find what is overflowing.

**Feasibility (already checked):** nsh 0.8.0 exposes `nsh_engine::perf::PerfMonitor` and
`PerfSnapshot.memory` (a `MemorySample`: `js_heap`, `js_objects`, `nodes`, `node_ids`, read after the
engine's idle collections) in Rust, but its GPUI surface installs a monitor only for its own frame
stats and keeps no handle, so the embedding app cannot read the sample. So this needs **one small
vendored `nsh-platform-gpui` patch** (it already carries six). This is the chosen Option A: limits
**and** live usage, with the vendored patch. (Option B — limits only, no Rust change — was rejected
because it cannot show the baseline.)

**Prototype exists** (worktree `mm-nshvm`, uncommitted, presented as the plan): Console card +
Rust host channel + the vendored patch. It is the intended shape; harden it, don't restart it.

## lyric · 2026-12-03 08:25
### Prototype blueprint (what cc already built)

**Console (`web/console-nsh`)**
- `lib/platform.ts`: a `VmStats` type (`limits: {memoryBytes, callBudgetMs, maxNodes}` each
  `number | null`; `usage: {jsHeapBytes, jsObjects, nodes, nodeIds} | null`), `hasVmStats()` =
  `hosted && isDesktop() && hasFeature("vmStats")`, `parseVmStats()` (rejects a limit or count that
  is not a whole number; `usage` is `null` until the first sample), `watchVm(on)` and `vmStats()`
  over the host channel (`morph.desktop.vm.watch` / `morph.desktop.vm`, 3 s timeout).
- `pages/settings/RuntimePanel.tsx`: an "App JS VM" `SettingsCard` (testID `runtime-vm`), shown only
  when `hasVmStats()`. It calls `watchVm(true)` and polls `vmStats()` every 5 s, and `watchVm(false)`
  on cleanup. Rows: heap and nodes against their limits, live objects, the call budget; before the
  first sample, and when a limit is absent, the rows say so ("Not measured yet" / "No limit").
- `lib/i18n/index.js`: `runtime_vm*` keys in every language the file carries (en, zh-Hans, ja,
  zh-Hant, …). Follow the file's existing set; do not leave a language half-filled.
- Tests: `tests/settings-page-runtime-vm.test.tsx` (new) and the runtime layout test updated.

**Desktop (`desktop/nsh`, Rust)**
- `src/host.rs`: a `vmStats` feature in `FEATURES`; a `Desktop::vm_report()` and a
  `set_vm_monitor(Option<Arc<PerfMonitor>>)`; host handlers `morph.desktop.vm` (answers the report)
  and `morph.desktop.vm.watch` (installs/removes the monitor on the main thread via `Ui::VmWatch`);
  the report is `{limits:{memoryBytes,callBudgetMs,maxNodes}, usage:{jsHeapBytes,jsObjects,nodes,nodeIds}|null}`
  with a limit the VM does not have as JSON `null` (the engine's `Duration::MAX` / `usize::MAX` /
  `0` sentinels become null).
- `src/shell.rs`: a `vm_limits()` = `Limits::default()`, passed into `AppOptions.limits` so the window
  and the report read the limits from one place; `Ui::VmWatch` installs a fresh `PerfMonitor` each
  time (`AppView::set_perf_monitor`) so a reading is never from before the watch; the monitor is
  cleared on restart.
- `vendor/nsh-platform-gpui/src/app.rs` + `patches/nsh-perf-monitor.patch`: add
  `AppView::set_perf_monitor(Option<Arc<nsh_engine::perf::PerfMonitor>>)` (upstream keeps no
  handle). Regenerate the vendor copy and the patch from the same edit, as the other patches do.
- `Cargo.toml`: note the new patch in the patch comment. `README.md`: a bullet for
  `nsh-perf-monitor.patch`.

**Watch cost:** the monitor wakes the engine every second, so it runs only while the Runtime panel
is open (start on mount, stop on cleanup), never always-on.

## lyric · 2026-12-03 08:25
### Notes / constraints

- The card is **desktop-only** (only the desktop embeds the VM); the web Console and mobile show
  nothing. Gate on `hasVmStats()`.
- Report the **app's** VM, not the Go codemode watcher (that is a separate 2 GiB process-heap safety
  net) and not the agent's.
- `usage` is the engine's last **idle-collection** sample, not this instant's figure: say so in the
  card's hint. Do not present a stale sample as live.
- Whether the `call_budget` / `max_nodes` ceilings (not just the heap) were what the user hit is
  still unverified; the card is for establishing the baseline, not for asserting the cause.
- The vendored Rust change compiles only in the desktop build; the web Console and the repo's Go
  test suite do not cover it. Run the desktop `cargo build`/`cargo test` (Linux at least) and say
  what could not be checked (macOS/Windows).

## factory · plan · 2026-12-03 09:20

**Behaviour.** In the desktop app (hosted + `isDesktop()` + the `vmStats` feature) Settings › Runtime
gains an "App JS VM" card after the agent's metric cards. It shows the JS heap and the nodes against
their limits, the live JS objects and the per-call time limit. Before the engine's first
idle-collection sample the figures say so, never 0; a limit the VM does not have shows the figure
alone (or "No limit"). The web Console and mobile show nothing. The host samples the VM only while the
panel is open: `morph.desktop.vm.watch` on mount, off on cleanup, and polls `morph.desktop.vm`.

**Scope.** Console: `lib/platform.ts` (`VmStats`, `hasVmStats`, `parseVmStats`, `watchVm`, `vmStats`),
`pages/settings/RuntimePanel.tsx` (the card, `vmRows`), i18n keys in every language, tests. Desktop
Rust: `src/host.rs` (the `vmStats` feature, `vm_report`, `set_vm_monitor`, the two handlers),
`src/shell.rs` (`vm_limits`, `AppOptions.limits`, `Ui::VmWatch`), the vendored
`vendor/nsh-platform-gpui` patch and `patches/nsh-perf-monitor.patch`, README and the Cargo patch
comment. Left out: raising the limit or hunting an overflow; that is what the baseline is for.

**Decisions.** Harden the prototype (the item says so), do not restart. The vendored patch adds one
method, `AppView::set_perf_monitor`, since upstream keeps no handle to its own monitor.

**Checking.** Desktop `cargo build`/`cargo test` (Linux), the vendored crate's GPUI test, `nsh check`,
`web/console-nsh/scripts/test.sh`, and the repo `test` (`gofmt`/`go vet`/`go test`).

## factory · 2026-12-03 09:20

Built on `factory/FT249-settings-runtime-app-js-vm-usage`, three commits (`1a08299d` desktop,
`ea919a9e` console, `3738cd1d` docs), pushed.

**What changed.** Settings › Runtime's "App JS VM" card (testID `runtime-vm`) in the desktop app:
`lib/platform.ts` reads `morph.desktop.vm` (`VmStats`; `hasVmStats()` gates it), `RuntimePanel.tsx`
renders it and watches while open (poll every 2 s), `lib/i18n/index.js` carries `runtime_vm*` in all
seven languages. The desktop host gains the `vmStats` feature, `morph.desktop.vm` / `morph.desktop.vm.watch`,
`Desktop::vm_report()` and `set_vm_monitor()`; `src/shell.rs` names `vm_limits()` and installs a fresh
`PerfMonitor` per watch. `patches/nsh-perf-monitor.patch` adds `AppView::set_perf_monitor` to the
vendored `nsh-platform-gpui`, so the embedding app reads the engine's `MemorySample`.

**Decisions.** The frame-rate monitor (`--fps`/`NSH_FPS=1`) and the card's monitor are the same engine
monitor, so the window keeps the card's monitor and lets the frame-rate monitor record into it; the
card's monitor is dropped on stop/reload. The Console counts watchers so two open panels do not stop
each other's sampling. A failed read keeps the last figures.

**Installs.** None.

**Test result.** Repo `test` (gofmt, go vet, go test) passes (173 packages). Desktop `cargo build
--offline` (no warnings) and `cargo test --offline` pass (120 + 1 + 5). The vendored crate's GPUI test
passes. `nsh check` passes; `web/console-nsh/scripts/test.sh` passes except `tests/todo-calendar.test.tsx`,
which fails the same way on `master` without this change (times off by a timezone). The two VM test
files pass (10 + 6).

**Not checked.** The card in a running desktop window (no display here); macOS and Windows desktop
builds (no targets installed).

## factory · review · 2026-12-03 09:38
head: 3738cd1dfdd3
verdict: pass

## factory · 2026-12-03 10:05
Shipped. Merged into `master` at `4f9844fb` (no-ff, "Merge FT249: …"), tagged `v0.3.164`, both pushed.
No linked issue or PR to close. Branch `factory/FT249-settings-runtime-app-js-vm-usage` left in place (`ship` has no `clean`).

base `4f9844fb`: repo `test` (gofmt, go vet, go test) passes (173 packages). The desktop `cargo test`
(and `cargo build`) could not link here: the machine has no `fontconfig`/`xkbcommon` `-dev` packages
(`yeslogic-fontconfig-sys` and `-lxkbcommon` fail; both fail the same way on clean `master`), and it
cannot install them without sudo. Console `web/console-nsh/scripts/test.sh`: 222 of 223 files pass;
`tests/todo-calendar.test.tsx` fails on the timezone and fails the same way on clean `master`.
