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
