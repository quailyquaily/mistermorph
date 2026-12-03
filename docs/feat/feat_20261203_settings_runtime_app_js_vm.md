---
date: 2026-12-03
title: Settings › Runtime shows the app's own JS VM
status: implemented (Linux build and tests; the live card not seen in a running desktop app; macOS and Windows not built)
---

# Settings › Runtime shows the app's own JS VM

A user saw the desktop window freeze at its 256 MB JavaScript memory limit. That limit is nsh's
default for an embedded app (`nsh_engine::Limits::default()`: a 256 MiB heap, 2 s a call, 200,000
nodes), and the desktop app keeps it (`vm_limits()` in `desktop/nsh/src/shell.rs`). To see what the
VM holds while the app runs normally, Settings › Runtime has an **App JS VM** card in the desktop app.

## The card

It shows the VM the Console runs in, not the agent's process and not the Go codemode watcher:

| Line | Example | Source |
| --- | --- | --- |
| JS heap | `46.0 MiB of 256 MiB (18%)` | `MemorySample.js_heap` against `Limits.memory_bytes` |
| Nodes | `18,342 of 200,000 (9%)` | `MemorySample.nodes` against `Limits.max_nodes` |
| JS objects | `312,004` | `MemorySample.js_objects` (no limit) |
| Call budget | `2 s per call` | `Limits.call_budget` |

- A share that rounds to 0 but is not 0 reads `<1%`. A limit the VM does not have shows the figure
  alone (`No limit` for the call budget).
- The figures are the engine's sample from after its last idle collection, not this moment's. The
  card's hint says so. The engine collects about once a second while the app does anything, and not
  while it does nothing, when the heap does not change.
- Until the first sample (about a second after the card opens) the three figures read
  `Not measured yet`, never 0.
- The card shows even when the agent's overview does not load: it does not depend on the agent.
- Web Console, Android and iOS show no card (`hasVmStats()`: the desktop runtime with the `vmStats`
  feature). Only the desktop app embeds the VM with limits.

## How it is read

- `morph.desktop.vm.watch {on}`: the shell installs a new `nsh_engine::perf::PerfMonitor` in the
  app's engine, or takes it out. A monitor wakes the engine every second, so the Console watches only
  while the Runtime panel is open (`watchVm()` in `lib/platform.ts`: the first watcher starts it, the
  last one to stop ends it).
- `morph.desktop.vm`: `{ limits: { memoryBytes, callBudgetMs, maxNodes }, usage: { jsHeapBytes,
  jsObjects, nodes, nodeIds } | null }`. The panel reads it every 2 s while it is open.
- A restart of the app drops the monitor: a sample of the old engine is never shown as the new one's.
- nsh-platform-gpui 0.8.0 installs a monitor only for its own frame statistics and keeps no handle,
  so the vendored crate has one more patch, `desktop/nsh/patches/nsh-perf-monitor.patch`
  (`AppView::set_perf_monitor`). The frame statistics (`--fps`, `NSH_FPS=1`) measure into the app's
  monitor while it is installed, so neither turns the other off.

## Evidence

| Part | Checked by | Not checked |
| --- | --- | --- |
| The card, its lines, its gating, watch start/stop | headless `nsh test` (`tests/settings-page-runtime-vm.test.tsx`, `tests/settings-page-runtime-layout.test.tsx`) with a stand-in host | a real desktop window |
| `morph.desktop.vm` answers | desktop `cargo test` (Linux) | macOS, Windows builds |
| The patch: a real sample from a running JS app, the frame statistics' monitor, the monitor dropped with the app | a GPUI test window of the vendored crate (`tests::windows`, Linux) | macOS, Windows |

The baseline figures themselves (what a normally running Console holds) need the real desktop app
with a display; the card is how to read them.
