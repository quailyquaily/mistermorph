# Mobile "App JS VM" usage card: expose JS VM sampling from nsh

## lyric · 2026-12-03 20:20

我准备对移动端直接发个 PR（上游 nsh），先记录到 backlog。

> 对于浏览器端，nsh 也做不到吗？是技术的限制？
> ——只读调查见下，与 FT250 相关。

This is the mobile counterpart of FT250 (`FT250-app-js-vm-stats-nondesktop-settings-status.md`, shipped as v0.3.166, merge `1223b38`). The owner's plan: send a PR **upstream in nsh** rather than patch the runtime in this repository. This item is the tracking entry; it builds nothing yet.

## Root cause (verified read-only, origin/master 39650719)

The desktop VmStats path works end to end:

- Host capability `vmStats` is declared at `desktop/nsh/src/host.rs:51`.
- Opening the card sends `morph.vm.watch` → `Ui::VmWatch` (`host.rs:608-609`); `shell.rs:276-280` installs a `PerfMonitor` via `AppView::set_perf_monitor`, added by `desktop/nsh/patches/nsh-perf-monitor.patch` (a gpui `AppView` hook).
- nsh-engine 0.8.0 samples it while idle (`collect_if_idle`, `src/lib.rs:3309-3317`) and writes `MemorySample { js_heap, js_objects, nodes, node_ids }`.
- `morph.vm` (`host.rs:614`) answers `vm_report()` (`host.rs:142-145`); limits come from `Limits::default()` (`shell.rs:62-64`).

The mobile host does **not** declare `vmStats` (`lib/mobileHost.ts:407-415`), so `hasVmStats()` (`lib/platform.ts:759`) is false and the card is not rendered at all. The only JS-visible metric is `perfStats()`: `PerfStats { fps, refresh_rate, dropped, memory }` with **whole-process** memory only (nsh-core 0.8.0 `src/platform.rs:1186-1200`). No JS heap, no object count, no node count.

Why the desktop patch route does not transfer to mobile:

- Desktop patches Rust because it has a Rust build: `desktop/nsh/Cargo.toml:113` `[patch.crates-io] nsh-platform-gpui = { path = "vendor/nsh-platform-gpui" }`, and `build.sh` recompiles.
- `web/console-nsh/scripts/build-android.sh` and `build-ios.sh` compile **no Rust**: they consume nsh's prebuilt runtime (`classes.dex` + `libnsh.so` / iOS framework) and only build the app's own Java into the dex. `web/console-nsh` has no `Cargo.toml` and no `.rs`.
- Android never calls `set_perf_monitor`; `nsh-platform-android/src/encode.rs:912-914` states "No performance monitor on Android yet", with no JNI/`NshView` snapshot entry. iOS installs a monitor only while the FPS overlay measures (`nsh-platform-ios/src/mount.rs:1009`) and does not expose `snapshot().memory`.
- The Java-layer patch precedent (`android/src/com/longbridge/nsh/InputBox.java`, `ScrollBox.java` override nsh's own classes) cannot reach this data: `MemorySample` lives in Rust and never crosses the JNI boundary on Android.

Also, even with data, a standalone mobile app runs `Limits::standalone()` (android `host.rs:790`, ios `app.rs:337`), so the card could only show absolute figures, not "percent of the limit".

## What nsh must add (the PR the owner plans)

Either:

1. Fold `js_heap` / `js_objects` / `nodes` (and the limits) into `PerfStats` / `perfStats()`, so the existing JS-visible call carries them; or
2. Expose a host-side `set_perf_monitor` entry on Android (`NshView`) and iOS (`AppView`), like the desktop gpui patch, plus a snapshot accessor.

Only after an nsh release exposing one of these does the repository side become small: declare `vmStats` in `mobileHost.ts` and render the card for the standalone limits.

## Out of scope

- Not a repository-side runtime fork: rebuilding the Android/iOS nsh runtime would reverse the prebuilt-runtime decision and need patch maintenance on every nsh upgrade. The owner chose an upstream PR instead.

## Acceptance (derived; not built here)

- nsh exposes JS VM sampling on Android and iOS (one of the two shapes above), on a released version.
- `web/console-nsh` then declares `vmStats` in `lib/mobileHost.ts` and the Settings › Status card renders on mobile with correct (absolute) figures.
- Follow the repository rules in `.factory/factory.toml` (`read`, `test`, `never`).

## References

- `FT250-app-js-vm-stats-nondesktop-settings-status.md` (shipped v0.3.166).
- `FT181-hide-app-card-outside-browser.md` (prior capability-gating precedent).

## factory · 2026-12-14 09:57
Moved from backlog to stop on the owner's word. Parked: the factory ignores it until the owner moves it back.
