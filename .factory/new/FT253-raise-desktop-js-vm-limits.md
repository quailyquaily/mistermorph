# Raise the embedded desktop JS VM's limits (1 GB heap / 3 s per call / 600,000 nodes)

## lyric · 2026-12-03 21:20

Raise the desktop app's own JS VM limits. Today `desktop/nsh/src/shell.rs`'s `vm_limits()` returns
`nsh_engine::Limits::default()` — a 256 MiB heap, 2 s a call, 200,000 nodes. This item lifts that
one function to 1 GB / 3 s / 600,000 nodes, so the window the user gets has more room before the VM
sits at its ceiling.

### What is there today (checked against `origin/master`)

- `desktop/nsh/src/shell.rs`, `vm_limits()` (just above `open()`): `pub fn vm_limits() -> Limits { Limits::default() }`.
- That one function feeds both places:
  - `AppOptions.limits` in `shell.rs`'s `open()` (~line 99): the value that actually sets the ceiling
    for the window's engine.
  - `Desktop::vm_report()` in `desktop/nsh/src/host.rs` (~line 144), which calls
    `vm_report(&crate::shell::vm_limits(), memory)`: the figures the Settings › Status "App JS VM"
    card reads (`morph.vm`). So one definition, one read — the card and the window never disagree.
- The only commit that has touched `vm_limits` is `1a08299d` (FT249), which introduced it to read the
  default for the card. Nothing else names it.

Note: FT249's own thread and FT250/FT252 are the surrounding work (the card, its platform, mobile
sampling). This item is a different one — the card and this function already exist on `master`; here
we only change what the function returns. Do not confuse it with FT250 (`App JS VM card on
non-desktop, moved to Settings › Status`) or FT252 (mobile JS VM sampling in upstream nsh).

### The change

`vm_limits()` becomes an explicit `Limits` instead of the defaults:

```rust
pub fn vm_limits() -> Limits {
    Limits {
        memory_bytes: 1 << 30,            // 1 GB
        call_budget: Duration::from_secs(3),
        max_nodes: 600_000,
        ..Limits::default()
    }
}
```

`std::time::Duration` is already imported in `shell.rs`. `..Limits::default()` keeps every other
field (the load budget, the op-queue and canvas-op ceilings) at its default. Do not touch
`stack_bytes` (see below).

Because the card reads `vm_limits()` through `vm_report()` on every poll, the card reports the new
figures as soon as the window is reopened — no card-side change is needed.

### Constraints and risks (must be stated in the item and honoured by the build)

- **Desktop only.** The browser Console reads its own `performance.memory`; mobile does not report
  (FT252 tracks exposing it in upstream nsh). This `Limits` is nsh's knob for the embedded desktop
  engine (`AppOptions.limits`); the other two have no equivalent setting here. Nothing about the
  Console card changes: it still gates on `hasVmStats()` and on mobile/FT250 both stay as they are.
- **A reopen is needed for it to take effect.** `AppView::new` reads `options.limits` once when the
  window opens, and `set_limits`'s contract is that a running app keeps the limits it loaded with —
  so a hot swap does not apply. The raised ceilings apply to windows opened after the change.
- **`stack_bytes` is left alone.** Even through `HostLimits` it would be clamped to the 4 MB default
  (`limits.rs`'s `HostLimits::limits` takes `min(defaults.stack_bytes)`); constructing `Limits`
  directly can set it, but this item does not. Only `memory_bytes`, `call_budget` and `max_nodes`
  change; the rest stays at its default.
- **Character of the change.** This lets a runaway call freeze the UI about a second longer and
  pushes the ceiling out before the VM is stopped — it is not "no more freezes". Stopping the freeze
  (finding the overflow, or stopping a runaway call) is a different task and out of scope here.
- The ceiling is a number to pick, not a proof: whether the reported freeze was the heap, the call
  budget or the node count is still unverified (FT249 says as much). This item only raises all three,
  it does not claim which one the user hit.

### Acceptance criteria

- `vm_limits()` returns a `Limits` with `memory_bytes == 1 << 30`, `call_budget == Duration::from_secs(3)`,
  `max_nodes == 600_000`, and every other field equal to `Limits::default()`'s.
- The desktop window opens with those limits (`AppOptions.limits` is the same value), and the
  Settings › Status "App JS VM" card shows the new figures after a reopen (`1 GiB` heap, `600,000`
  nodes, `3 s per call`).
- The browser Console and mobile behaviour are unchanged (the card still gates on `hasVmStats()`;
  no non-desktop path reads this limit).

### Regression tests

- A unit test on `vm_limits()`: the three raised fields and the untouched defaults (particularly that
  `stack_bytes` is still `Limits::default().stack_bytes`).
- A test that `morph.vm`'s report carries the same numbers `vm_limits()` returns (host-level), so the
  card read and the window's limits cannot drift.
- The desktop build must pass (`cargo build` / `cargo test`, Linux at least; say what could not be
  checked — the card in a running window, macOS/Windows).
- The web Console tests (`web/console-nsh/scripts/test.sh`) and the repo `test` (gofmt/go vet/go test)
  must still pass; the Console has no change here but its card reads these numbers.
