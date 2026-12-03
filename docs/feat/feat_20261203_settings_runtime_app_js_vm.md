---
date: 2026-12-03
title: Settings › Status shows the app's own JS VM
status: implemented (Linux build and tests; the live card not seen in a running desktop app; macOS and Windows not built; the browser's card seen in headless Chrome)
---

# Settings › Status shows the app's own JS VM

A user saw the desktop window freeze at its 256 MB JavaScript memory limit. That limit is nsh's
default for an embedded app (`nsh_engine::Limits::default()`: a 256 MiB heap, 2 s a call, 200,000
nodes), and the desktop app kept it until FT253, which raised its limits to a 1 GB heap, 3 s a call
and 600,000 nodes (`vm_limits()` in `desktop/nsh/src/shell.rs`, the one place both the window and
the card's report read them from; the examples below still show the earlier limits). To see what the
VM holds while the app runs normally, Settings › Status has an **App JS VM** card wherever the
Console's host can report the VM it runs in (FT249: the desktop app; FT250: a browser that tells its
heap).

Settings › Status is the section whose id is `runtime` (`pages/settings/store.ts`: title
`settings_status_title`; its panel is `RuntimePanel.tsx`, whose own heading falls back to "Runtime").
It is not the System section (`SystemSection.tsx`).

## Where it shows

| Host | Card | What it reports |
| --- | --- | --- |
| Desktop app | yes | the embedded engine's heap, nodes and objects against the VM's limits |
| Browser with `performance.memory` (Chrome, Edge and other Chromium browsers) | yes | the page's JS heap against the browser's limit; nodes and objects `Not measured yet`, call budget `No limit` |
| Browser without it (Firefox, Safari) | no | nothing to report |
| Android and iOS apps | no | nothing to report: see below |

A host with nothing to report has no `vmStats` feature, and the card is hidden: it never shows a
made-up or zero figure.

The phone app shows no card because nsh gives an app no figure of the VM it runs in. Its only
performance surface is `perfStats()` (the frame rate, the display's refresh rate, dropped frames and
the whole process's `memory`), which holds no JS heap, object or node count and no limit, and
measures only while the performance monitor is on. The desktop app reads its VM from Rust, in the
shell that embeds the engine; the phone app has no such shell of its own. A card there needs nsh to
expose the engine's memory sample to JS (or to the app's native part) first.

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
- A figure the host cannot read is `Not measured yet` too, never 0: the browser's nodes and objects.

### In a browser

- The heap is `performance.memory.usedJSHeapSize` against `jsHeapSizeLimit`, read in the page by
  `host.js` (`browserVm`). The Console's code runs in a hidden same-origin frame of that page, which
  shares the page's heap, so this is the heap the Console runs in (with the nsh web runtime's own JS).
  It does not include the runtime's WebAssembly memory.
- `performance.memory` is non-standard, and Chrome may round its figures or renew them late; the
  card's hint in a browser says so. Seen in headless Chrome 158 on this machine: on an `http:` page the
  figure followed the heap within 5 s (1.1 MB, then 19 MB, 42 MB, ... 240 MB as objects were made); on
  `about:blank` it stayed at a rounded `10000000` for minutes whatever was made. The card is a
  reading of what the browser tells, not a meter of our own.
- A browser has no node limit and no per-call budget the page can read: those limits are `null`.

## How it is read

The channel is the same for every host (`morph.vm`, `morph.vm.watch`; before FT250 they were
`morph.desktop.vm*`). `hasVmStats()` in `lib/platform.ts` is the `vmStats` feature alone.

- `morph.vm.watch {on}`: the desktop shell installs a new `nsh_engine::perf::PerfMonitor` in the
  app's engine, or takes it out. A monitor wakes the engine every second, so the Console watches only
  while the Status panel is open (`watchVm()` in `lib/platform.ts`: the first watcher starts it, the
  last one to stop ends it). A browser reads its heap when asked, and answers the watch with nothing
  to do.
- `morph.vm`: `{ limits: { memoryBytes, callBudgetMs, maxNodes }, usage: { jsHeapBytes,
  jsObjects, nodes, nodeIds } | null }`. Each limit and each figure is a whole number or `null` (the
  host has none); `parseVmStats()` refuses anything else. The panel reads it every 2 s while it is open.
- A restart of the app drops the monitor: a sample of the old engine is never shown as the new one's.
- nsh-platform-gpui 0.8.0 installs a monitor only for its own frame statistics and keeps no handle,
  so the vendored crate has one more patch, `desktop/nsh/patches/nsh-perf-monitor.patch`
  (`AppView::set_perf_monitor`). The frame statistics (`--fps`, `NSH_FPS=1`) measure into the app's
  monitor while it is installed, so neither turns the other off.

## Evidence

| Part | Checked by | Not checked |
| --- | --- | --- |
| The card, its lines, its gating, watch start/stop | headless `nsh test` (`tests/settings-page-runtime-vm.test.tsx`, `tests/settings-page-runtime-layout.test.tsx`) with a stand-in host | a real desktop window |
| The browser's report (`browserVm`) and its card; no card without the feature, on Android, on iOS | headless `nsh test` with stand-in `performance.memory` values and a stand-in host | Firefox and Safari themselves (Playwright's Firefox and WebKit builds have no `performance.memory`) |
| The browser's card in a real page | the built web Console in headless Chrome 158 with a stubbed `/api` (wide and phone-sized: `18.8 MiB of 4.09 GiB (<1%)`, nodes and objects `Not measured yet`, `No limit`); no card in Playwright's Firefox and WebKit | a signed-in Console on a real server; Chrome on a real phone; Edge |
| No card in the phone app | headless `nsh test` as Android and iOS, with the phone app's own host | a real Android or iOS device |
| `morph.vm` answers | desktop `cargo test` (Linux) | macOS, Windows builds |
| The patch: a real sample from a running JS app, the frame statistics' monitor, the monitor dropped with the app | a GPUI test window of the vendored crate (`tests::windows`, Linux) | macOS, Windows |

The baseline figures themselves (what a normally running Console holds) need the real desktop app
with a display; the card is how to read them.
