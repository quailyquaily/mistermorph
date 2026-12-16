---
branch: factory/FT310-desktop-webview-canvas
round: 3
---
# Desktop plugin canvas WebView: embedded on macOS/Windows, companion window on Linux

## lyric · 2026-12-16 10:19
Enable plugin canvases (`PluginCanvasView` in `web/console-nsh/components/plugins/PluginCanvasView.tsx`) across all three desktop targets (`desktop/nsh`), following the design in `docs/feat/feat_20261216_desktop_webview_canvas.md`:

- **macOS and Windows:** enable `nsh-platform-gpui`'s `"webview"` feature (`WKWebView` / `WebView2` via `wry`) so `<WebView>` renders inline in the chat workspace panel and maximized view.
- **Linux:** keep `nsh-platform-gpui`'s `"webview"` feature **off** on Linux (so `MrMorph` stays 100% free of GTK/WebKit load-time dependencies and keeps its native Wayland GPUI window), and ship a tiny standalone companion binary `morph-webview` beside `morph` that opens a top-level GTK3 + WebKitGTK 4.1 window driven over stdio JSON-lines IPC.

Do **not** modify any file under `.github/workflows/` (`never` in `factory.toml`).

### 1. Target-gated `webview` feature (`desktop/nsh/Cargo.toml`, `desktop/nsh/tests/nsh_features.rs`)

- Keep `nsh-platform-gpui` without `"webview"` in shared `[dependencies]`, and add:
  ```toml
  [target.'cfg(any(target_os = "macos", windows))'.dependencies]
  nsh-platform-gpui = { version = "=0.8.0", default-features = false, features = ["webview"] }
  ```
- Update `desktop/nsh/tests/nsh_features.rs` so the feature-completeness test requires `"webview"` under `cfg(any(target_os = "macos", windows))` and allows it to be omitted on Linux (where `morph-webview` provides the standalone WebView window).

### 2. macOS & Windows native child-view z-order (`web/console-nsh/components/plugins/PluginCanvasView.tsx`)

- In `nsh-platform-gpui`, native `WKWebView` / `WebView2` child views sit above GPUI-drawn overlays in the same rectangle, whereas `WebItem::placed` calls `set_visible(false)` whenever the `<WebView>` layout box is hidden (`display: none`) without dropping `Built` or reloading the page.
- Track an active confirmation counter/signal around `ask(action, args)` in `PluginCanvasView.tsx`; while `confirm()` is open, apply `hidden` (`display: none`) to `<WebView>` so the GPUI confirmation modal renders unobstructed, restoring visibility immediately once `confirm()` resolves.

### 3. Linux companion binary `morph-webview` (`desktop/morph-webview/`)

- Create a standalone Rust crate `desktop/morph-webview/` (outside `desktop/nsh`'s Cargo manifest, depending only on `libc`, `libloading`, `serde`, and `serde_json`, with `lto = true`, `strip = true`, `opt-level = "s"`).
- Resolve the required GTK3 / GLib / GObject / WebKitGTK 4.1 / JavaScriptCore C ABI symbols at runtime via `libloading` (`dlopen` on versioned runtime SONAMEs `libwebkit2gtk-4.1.so.0`, `libjavascriptcoregtk-4.1.so.0`, `libgtk-3.so.0`, `libgobject-2.0.so.0`, `libglib-2.0.so.0`), so `morph-webview` compiles without `-dev` C headers or `pkg-config` on any Linux build host:
  - If `dlopen` fails because WebKitGTK 4.1 or GTK 3 is not installed on the user's machine, write `{"type":"error","code":"missing_webkit","message":"..."}` to `stdout` and exit cleanly.
  - Do **not** restrict GDK to `"x11"`—allow GTK3 to open a native Wayland `GtkWindow` on Wayland and an X11 `GtkWindow` on X11.
  - Set `g_set_prgname("com.mistermorph")` and `gtk_window_set_icon_name("com.mistermorph")`, default size `960×720`, minimum size `420×360`.
- **Sandbox invariants:**
  - Ephemeral session (`webkit_web_context_new_ephemeral()`): zero persistent cookies, caches, or storage on disk.
  - Inject the `window.nsh` bridge at document start (top frame only):
    `window.nsh = window.nsh || { postMessage: function (data) { window.webkit.messageHandlers.nsh.postMessage(String(data)); } };`
  - Load HTML via `webkit_web_view_load_html(view, html, base_url)` using `canvasBase(endpointRef, plugin)` (`https://c<hash>.plugin-canvas.invalid/`).
  - Lock down navigation and popups: block `create` (`window.open` / `target="_blank"`), and in `decide-policy` allow only `about:blank`, `data:`, and `https://*.plugin-canvas.invalid/`, ignoring all other navigations and emitting an `error` frame. Disable context menu and developer extras unless `MISTERMORPH_WEBVIEW_DEVTOOLS=1` is set.
  - Exit cleanly on window destroy (`{"type":"closed"}`), `close` command, `stdin` EOF, or parent death (`prctl(PR_SET_PDEATHSIG, SIGTERM)`).
- **Stdio JSON-lines protocol (`\n`-delimited UTF-8 JSON, `2 MiB` stdin line cap for 1 MB HTML, `128 KiB` stdout line cap):**
  - `stdin`:
    - `{"type":"open","title":"...","html":"...","base_url":"https://c....plugin-canvas.invalid/"}`
    - `{"type":"post","data":"<raw JSON string>"}` (dispatches `new MessageEvent('message', { data })` on `window`)
    - `{"type":"focus"}` (`gtk_window_present`)
    - `{"type":"close"}` (destroys window and exits `0`)
  - `stdout`:
    - `{"type":"ready"}`
    - `{"type":"message","data":"<string>"}` (drop frames over `64 KiB` / `CANVAS_MESSAGE_MAX`)
    - `{"type":"error","code":"missing_webkit"|"navigation_denied"|"load_failed","message":"..."}`
    - `{"type":"closed"}`

### 4. Desktop host & Console integration (`desktop/nsh`, `web/console-nsh`)

- **Desktop host (`desktop/nsh/src/canvas_window.rs`, `src/host.rs`, `src/shell.rs`, `src/main.rs`):**
  - Advertise `"externalCanvas"` in `FEATURES` on Linux (`cfg!(target_os = "linux")`).
  - Resolve `morph-webview` next to `current_exe()` (with `MISTERMORPH_DESKTOP_WEBVIEW_BIN` env override for tests).
  - Spawn `morph-webview` using `backend::child_env(...)` (stripping AppImage's `APPDIR`, `APPIMAGE`, `LD_LIBRARY_PATH`, `LD_PRELOAD`, etc.) **plus** stripping all proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`, and lowercase variants) so no AppImage library conflicts or proxy credentials enter the renderer process.
  - Implement `morph.canvas.open { id, title, html, baseUrl }`, `morph.canvas.post { id, data }`, `morph.canvas.focus { id }`, and `morph.canvas.close { id }`, emitting `morph.canvas.message { id, data }`, `morph.canvas.closed { id }`, and `morph.canvas.error { id, code, message }` to the Console. Close all active canvas windows on app quit and `Shell::restart`.
- **Console (`web/console-nsh/lib/platform.ts`, `components/plugins/PluginCanvasView.tsx`, `lib/i18n/index.js`):**
  - When `WebView.available()` is `true`, render inline `<WebView>` as today (with the `confirm()` z-order hide toggle above).
  - When `!WebView.available() && hasExternalCanvas()`, drive `morph.canvas.*` with the existing `openCanvasSession` (and `canvasVoice` bridge) unchanged, activate the main window (`activateWindow()`) before showing `confirm()` for canvas action approvals, close the companion window on cleanup, and render an inline status card (`testID="plugin-canvas-external"`) with:
    - Open state: canvas title, *"Opened in a separate window"* status, and **Focus window** button;
    - Closed state: *"Canvas window closed"* status and **Reopen window** button;
    - `missing_webkit` error state: clear install hint (`webkit2gtk-4.1` / `libwebkit2gtk-4.1-0` / `webkit2gtk4.1`) and **Retry** button (localized across the Console's locales).

### 5. Build, packaging & verification

- `desktop/nsh/build.sh`: on Linux, also build `desktop/morph-webview` (`--release` unless `--debug`) and copy `morph-webview` to `${OUTPUT_DIR}/morph-webview` beside `MrMorph` and `morph`.
- `desktop/nsh/packaging/package-linux-appimage.sh`: default `WEBVIEW_BIN="${WEBVIEW_BIN:-$(dirname "${DESKTOP_BIN}")/morph-webview}"` and copy it to `${APPDIR}/usr/bin/morph-webview` (`chmod +x`) **after** the `linuxdeploy --executable .../MrMorph` pass (beside `morph`, so `linuxdeploy` bundles zero GTK/WebKit `.so` files).
- `desktop/nsh/packaging/package-linux-deb.sh`: install `${WEBVIEW_BIN:-$(dirname "${DESKTOP_BIN}")/morph-webview}` into `${INSTALL_DIR}/morph-webview` and add `Recommends: libwebkit2gtk-4.1-0, libgtk-3-0` to `DEBIAN/control`.
- Add unit tests in `desktop/nsh` (with a fake `MISTERMORPH_DESKTOP_WEBVIEW_BIN` script covering IPC round-trip, 64 KB cap, AppImage/proxy env stripping, `missing_webkit` handling, and quit/restart cleanup), tests in `desktop/morph-webview`, and Console tests in `web/console-nsh/tests/plugin-canvas.test.tsx` covering inline z-order hiding and external companion-window lifecycle.

## factory · plan · 2026-12-16 10:35
**Behaviour**
- macOS/Windows: `nsh-platform-gpui`'s `webview` feature builds there (target-gated dependency), so `<WebView>` renders inline in the workspace panel and the maximized view; the runtime's feature-completeness test requires `webview` under `cfg(any(target_os="macos", windows))` and allows it on Linux.
- While a canvas confirmation (`confirm()`) is open over an inline `<WebView>`, the native child view would sit above the GPUI modal: the view hides (`display: none`) for the modal's lifetime and is restored as soon as `confirm()` resolves.
- Linux: `MrMorph` keeps a pure Wayland GPUI window with no GTK/WebKit load-time dependency; a standalone `morph-webview` binary (GTK3 + WebKitGTK 4.1, resolved through `dlopen`) shows the canvas in a top-level window driven over stdio JSON-lines. Missing WebKitGTK writes one `missing_webkit` error frame and exits 0; the window closes and exits 0 on destroy, `close`, stdin EOF or parent death.
- Console: with `WebView.available()` render inline (with the modal hide toggle); with `!WebView.available() && hasExternalCanvas()` drive `morph.canvas.*`, activate the main window before a canvas `confirm()`, and render `testID="plugin-canvas-external"` (open: title + "Opened in a separate window" + Focus window; closed: "Canvas window closed" + Reopen window; `missing_webkit`: install hint + Retry), localized.
- Packaging: Linux build/packaging place `morph-webview` beside `morph`/`MrMorph` (AppImage after the linuxdeploy pass, so no GTK/WebKit libs are bundled; deb installs it and recommends `libwebkit2gtk-4.1-0, libgtk-3-0`).

**Scope**
- `desktop/nsh/Cargo.toml` (target-gated `webview`), `desktop/nsh/tests/nsh_features.rs`.
- New crate `desktop/morph-webview/` (libc, libloading, serde, serde_json; lto/strip/opt-level="s").
- `desktop/nsh/src/`: new `canvas_window.rs`; `host.rs` (`externalCanvas` feature, `morph.canvas.*` handlers, events), `shell.rs`/`main.rs` (launch, quit/restart cleanup), `backend.rs` reuse of `child_env` + proxy stripping.
- `web/console-nsh/lib/platform.ts` (`hasExternalCanvas`), `components/plugins/PluginCanvasView.tsx` (modal hide toggle, external status card), `lib/i18n/index.js` (new strings).
- `desktop/nsh/build.sh`, `desktop/nsh/packaging/package-linux-appimage.sh`, `desktop/nsh/packaging/package-linux-deb.sh`.
- Tests: `desktop/nsh` unit tests (fake `MISTERMORPH_DESKTOP_WEBVIEW_BIN`), `desktop/morph-webview` tests, `web/console-nsh/tests/plugin-canvas.test.tsx`.
- Out of scope on purpose: any file under `.github/workflows/` (`never`); the design doc `docs/feat/feat_20261216_desktop_webview_canvas.md` does not exist in the tree, so the coder follows the item text as the spec.

**Decisions**
- The design doc named by the item is absent; the item's own sections are treated as the specification, and the missing doc is recorded rather than invented.
- `morph-webview` resolves GTK/WebKit symbols at runtime via `libloading` on versioned SONAMEs, so any Linux build host compiles it with no `-dev` headers or `pkg-config`.
- `webview` stays enabled on macOS and Windows only; Linux uses the companion binary, matching the item.

**Checking**
- `test` command (`gofmt -l . && go vet ./... && go test ./...`) must pass.
- `nsh check` in `web/console-nsh` for the Console sources; Console tests via `web/console-nsh/scripts/test.sh`.
- `cargo test` in `desktop/nsh` and `desktop/morph-webview`; `cargo build` for both.
- No UI was looked at by hand (headless build host): say so explicitly in the build report.

## factory · 2026-12-16 10:58
Built on `factory/FT310-desktop-webview-canvas` at `ffda98b9`, 1 round, 3 commits.

**What was built**
- `nsh-platform-gpui`'s `webview` feature is target-gated: shared `[dependencies]` stays without it (Linux keeps a GTK/WebKit-free GPUI window), and a `[target.'cfg(any(target_os = "macos", windows))'.dependencies]` entry adds it for macOS/Windows. `tests/nsh_features.rs` is target-aware: `webview` required there, allowed out on Linux.
- New standalone crate `desktop/morph-webview/` (own workspace root; `libc`, `libloading`, `serde`, `serde_json`; `lto`/`strip`/`opt-level="s"`). Pure-Rust protocol in `src/protocol.rs` (stdio JSON-lines, 2 MiB stdin / 128 KiB stdout caps, 64 KiB `CANVAS_MESSAGE_MAX`, navigation/popup policy, bridge escaping) and a thin `libloading` layer over `libgtk-3.so.0`, `libgobject-2.0.so.0`, `libglib-2.0.so.0`, `libjavascriptcoregtk-4.1.so.0`, `libwebkit2gtk-4.1.so.0`. Ephemeral `WebKitWebContext`, document-start `window.nsh` bridge, popup/context-menu lockdown, `PR_SET_PDEATHSIG`, exit 0 on missing WebKit with a `missing_webkit` frame.
- `desktop/nsh`: new `src/canvas_window.rs` spawns and manages the companion (resolved beside `current_exe()` or `MISTERMORPH_DESKTOP_WEBVIEW_BIN`), strips AppImage and proxy vars via `child_env` plus a proxy sweep, caps incoming messages, and closes all windows on quit/restart. `FEATURES` became a slice advertising `externalCanvas` on Linux; `morph.canvas.{open,post,focus,close}` handlers emit `morph.canvas.{message,closed,error}`.
- `web/console-nsh`: `hasExternalCanvas()` and `activateWindow()` in `lib/platform.ts`; `PluginCanvasView.tsx` hides the inline `<WebView>` while a canvas `confirm()` is open (counter-based) and renders the external companion mode with the `plugin-canvas-external` status card (open/focus, closed/reopen, `missing_webkit` install hint + retry); strings added to all 7 locales in `lib/i18n/index.js`.
- `desktop/nsh/build.sh` builds and copies `morph-webview` on Linux; the AppImage packaging copies it after the `linuxdeploy` pass (no GTK/WebKit `.so` bundled); the deb installs it and adds `Recommends: libwebkit2gtk-4.1-0, libgtk-3-0`.

**Decisions**
- The design doc `docs/feat/feat_20261216_desktop_webview_canvas.md` named by the item does not exist; the item sections were used as the spec.
- Added `morph.desktop.activate` (bridging to the existing `Ui::Activate`) to keep `activateWindow()` behind the `lib/platform.ts` host boundary.
- No synthetic `closed` is emitted after `missing_webkit`, so the install hint is not overwritten.
- `webkit_web_view_evaluate_javascript` is tried first (WebKitGTK >= 2.40) with a fallback to `run_javascript`.

**Installs** — none. No `sudo`, no system packages.

**Test result** — `test -z "" && go vet ./... && go test ./...` passes (run again by the manager). Console: `nsh check` and `scripts/test.sh` pass (244 files, 0 failed, incl. 23 in `tests/plugin-canvas.test.tsx`). `cargo test`/`cargo build` pass in both `desktop/nsh` (162 unit tests + `nsh_features.rs`, `paste_image.rs`, `websocket.rs`) and `desktop/morph-webview` (7/7).

**Not checked** — no UI was looked at by hand (neither the inline GPUI `<WebView>` nor a live GTK3/WebKitGTK companion window); macOS/Windows targets were not compiled (Linux host) — only their manifest entry and lockfile resolution were verified; AppImage `linuxdeploy` and `.deb` packaging were not executed, only `bash -n` checked.

**Written outside dir** — `/tmp/morph-files-*`, `/tmp/morph-paste-dirs-*`, `/tmp/tmp.LRULw4HEG6` (the repository's own tests make these; they are in the run's `outside` list).

## factory · review · 2026-12-16 11:24
head: ffda98b95a125a44217aad47cf683f315f0d63ae
verdict: fix
fix:
- [P0] desktop/nsh/src/host.rs:801: `morph.canvas.open` runs through `on_thread`, which is `std::thread::spawn` of a short-lived thread (`host.rs:404-411`), while `apply_child_attrs` (`desktop/nsh/src/canvas_window.rs:126-134`) sets `PR_SET_PDEATHSIG` in `pre_exec`, so the kernel ties the signal to the *calling thread*. The companion is SIGTERM'd as soon as that thread exits — right after `open` returns — so the window closes immediately on every open while `MrMorph` lives. Spawn and own the child from a long-lived thread (or drop `PR_SET_PDEATHSIG` and detect parent death another way), and add a regression test that opens through the host handler and then asserts the process is still alive.
- [P1] desktop/nsh/src/canvas_window.rs:296-324: the old entry is removed from `self.windows` and the replacement is inserted only after `spawn` returns, with no lock held across the gap; a concurrent `open` for the same id, or a `close`/`close_all` in that window, misses the starting child and leaves an orphaned `morph-webview`. Make window lifecycle (open/close/replace) serial or register a cancellable starting state. Related: `host.rs:820-855` also applies `on_thread` to `morph.canvas.close`.
- [P1] web/console-nsh/components/plugins/PluginCanvasView.tsx:264: `cleanup(end)` never invalidates `loadSeq`, so `load`'s `seq !== loadSeq` guard (line 228) still passes after unmount and the panel creates a companion window and subscriptions on a dead component. Bump `loadSeq` in the cleanup path (as the disable branch at line 255 does) and cover unmount-before-load-returns.
- [P1] web/console-nsh/components/plugins/PluginCanvasView.tsx:87,156: `externalWindowSeq` is per-instance and restarts at `canvas-1` on every remount, so a message or `closed`/`error` event from a previous instance's window id can be attributed to the new window. Use an id unique across instances and ignore late events from retired ids.
- [P1] desktop/nsh/src/canvas_window.rs:198-217: `shutdown_window` writes the `close` frame and drops stdin while holding the stdin mutex, before the 500 ms deadline is even computed; if the child stopped reading and the pipe is full, quit and `Shell::restart` block indefinitely. `host.rs:824` and `host.rs:833` likewise write to the pipe synchronously on the engine thread. Move the write off the engine thread and make the shutdown deadline cover the lock wait and the write, killing and reaping the child when it expires.
- [P1] desktop/nsh/src/canvas_window.rs:433 (and the `open` path at 300-324): the host never checks the encoded length of an outgoing stdin frame, and only `MAX_STDOUT_LINE` exists. A legitimate 1 MiB HTML canvas is well past 2 MiB once JSON-escaped, so the companion silently discards the frame at `gtk_webview.rs` (2 MiB cap) while the Console still reports the window as open. Measure the serialized bytes before sending, return a clear error past the cap, and reap the process.
notes:
- [P2] web/console-nsh/components/plugins/PluginCanvasView.tsx:176: a `load_failed`/terminal state set on the companion is overwritten by the `closed` event the exiting process emits next, so the concrete reason disappears; keep the terminal error (and its Retry) until the user retries or switches canvas.
- The design doc the request points at (`docs/feat/feat_20261216_desktop_webview_canvas.md`) is absent; the item sections were used as the spec, as the plan recorded. Confirmed against the diff.
- No path under `never` changed; the worktree is clean at the reviewed head.
- `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes; `nsh check` and `web/console-nsh/scripts/test.sh` pass (244 files, incl. 23 plugin-canvas tests); `cargo check --locked`/`cargo test --locked` pass in both `desktop/nsh` and `desktop/morph-webview`. The existing Rust tests do not cover the host-thread lifetime failure that was reproduced. No `test` failure is a finding here.
- No UI was seen by hand, and macOS/Windows and the AppImage/.deb packaging were not executed — as the build already reported.

## factory · 2026-12-16 11:55
Fix round 2 on `factory/FT310-desktop-webview-canvas`, head `68d2e92d`. Fixed every review finding: 1 P0, 5 P1, and the P2 note.

**What changed**
- **Merge** `origin/master` into the branch (`2bf41062`, clean, no conflicts). It brought in `docs/feat/feat_20261216_desktop_webview_canvas.md`, the design doc the request pointed at; the fixes were checked against it.
- **[P0] parent-death lifetime.** All `Command::spawn` calls moved onto one long-lived `canvas-supervisor` worker thread owned by `CanvasManager`, so Linux `PR_SET_PDEATHSIG` tracks that thread rather than a per-call one; `morph.canvas.open`/`close` no longer run on throwaway `on_thread` threads. New test opens through the host handler and asserts the companion PID is still alive after `open` returns.
- **[P1] lifecycle races.** The `windows` map is now owned exclusively by the supervisor and every `Open`/`Close`/`CloseAll`/`Post`/`Focus`/`Exited` runs serially on its FIFO channel, so no starting child can be missed or orphaned. `morph.canvas.close` goes on the same channel, preserving JS call order. Test: concurrent open/replace/close leaves zero orphans.
- **[P1] Console unmount.** `cleanup()` now bumps `loadSeq` and sets a `disposed` flag, so an in-flight canvas fetch completing after unmount cannot open a companion window. Test covers unmount-before-load-returns.
- **[P1] window ids.** The id counter moved to module scope, so ids never restart on remount; late `message`/`closed`/`error` events from retired ids are ignored. Test covers distinct ids across remount plus retired-id events.
- **[P1] shutdown blocking.** Stdin is written by a per-window writer thread with a bounded queue; `post`/`focus` are off the engine thread; `shutdown_windows` computes its 500 ms deadline up front and SIGKILLs and reaps any child still alive when it expires. Test: a wedged child with a full stdin pipe is killed and reaped within the deadline.
- **[P1] outgoing frame cap.** `MAX_STDIN_LINE` (2 MiB, matching `morph-webview`) is enforced on `open`/`post`/`focus` on the serialized bytes; an oversized payload returns a clear error and reaps the child instead of leaving a window the Console shows as open. Test uses a 1.1 MiB quote-heavy HTML payload whose JSON escaping exceeds 2 MiB.
- **[P2] terminal error kept.** A `load_failed` error and its Retry survive the trailing `closed` frame from the exiting companion.

**Installs** — none. No `sudo`, no system packages. (`cargo test` in `desktop/nsh` needed throwaway `libxkbcommon` linker symlinks under `$TMPDIR`, created and removed by the coder.)

**Test result** — `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (run again by the manager). `cargo test` passes in `desktop/nsh` (166 unit tests + `nsh_features`, `paste_image`, `websocket`; 173 passed, 6 ignored) and `desktop/morph-webview` (7/7). `nsh check` passes; `web/console-nsh/scripts/test.sh` passes (244 files, 0 failed).

**Not checked** — live macOS `WKWebView` and Windows `WebView2` rendering (Linux host; only the target-gated manifest entry and `nsh_features.rs` were verified), and live Wayland/X11 presentation of the `morph-webview` window (symbol loading and the stdio protocol are covered by `cargo test`). No UI was looked at by hand. AppImage/.deb packaging was not executed, only `bash -n` checked. The review's Rust repro for the P0 is now covered by a regression test, but the original failure was not re-run against the old code.

**Written outside dir** — none beyond what the first build already listed.

## factory · review · 2026-12-16 20:57
head: 68d2e92d524a9f460aca8e083263a77ecaa9bf33
verdict: fix
fix:
- [P1] desktop/nsh/src/host.rs:843: canvas events go out through the shared `HostChannel::send`, which delivers to whichever engine runs the view (keeping the event for the next engine when none does) and the `morph.canvas.*` handlers never take `call.sender()`. After `Shell::restart` the Console reloads and its window-id counter starts at `canvas-1` again, so a `morph.canvas.message`/`error`/`closed` from a companion of the previous engine can be attributed to the new engine's window of the same id. Take `call.sender()` before `into_reply()` and send each window's events through that sender.
- [P1] desktop/nsh/src/shell.rs:244: `restart()` calls `desktop.canvas.close_all()` before `app.read(cx).stop()`. The old engine is still alive between the two, so a canvas request it settles in that gap queues `Open` behind `CloseAll` on the supervisor channel and leaves a companion window nothing of the new engine manages (and whose messages step 1's bug misroutes). Stop and join the old engine first, then close all windows; add a regression test for a load finishing during restart.
notes:
- [P2] desktop/nsh/src/canvas_window.rs:540: the host ignores the `ready` frame and never tracks startup, so the design document's classification of a companion that dies before `ready` (dynamic-linker exit 127 with `libwebkit2gtk` on stderr) as `missing_webkit` (`docs/feat/feat_20261216_desktop_webview_canvas.md`, "Missing library detection") is not implemented: the Console sees only `morph.canvas.closed` and no install hint. Record the startup state and exit status, emit `missing_webkit` with the captured linker detail, and test it.
- [P2] web/console-nsh/components/plugins/PluginCanvasView.tsx:326: only the canvas's own `confirm()` hides the native `<WebView>`. A full-screen overlay of the app's (a voice conversation started after the canvas opened) still has the native child view above it, so the canvas covers it. Tie the hide to full-screen overlays and app modals over the canvas, not to `confirming()` alone.
- [P2] web/console-nsh/components/plugins/PluginCanvasView.tsx:359: **Reopen window** and **Retry** re-run `openExternalWindow(…, shown())` with the canvas taken when the panel loaded, so the new session's `init` carries that stale `state`/`actions`/`html` instead of the latest ones the design document asks for ("re-runs `open` and re-hydrates `init` + latest `state` + `ui_state`"). Refetch `/settings/plugins/canvas` (and the state) on reopen before opening the session.
- Previous review's 7 findings re-checked at this head: the P0 (long-lived supervisor thread for `PR_SET_PDEATHSIG`), and the P1s for unmount invalidation (`loadSeq`/`disposed`), the bounded stdin queue with a 500 ms shutdown deadline, the serialized-frame size cap, and the kept terminal `load_failed` are all fixed and covered by tests. Window lifecycle and id reuse are fixed for ordinary operation; the two P1s above remain for the `Shell::restart` path.
- No path under `never` changed; the worktree is clean at the reviewed head; `git diff --check origin/master...HEAD` is clean.
- `test -z "" && go vet ./... && go test ./...` passes; `nsh check` and `web/console-nsh/scripts/test.sh` pass (244 files, 25 plugin-canvas tests); `cargo test` passes in `desktop/nsh` (173 passed, 6 ignored) and `desktop/morph-webview` (7/7); `cargo tree --offline --locked -e features` shows `webview` on macOS/Windows and off on Linux; `readelf -d` shows no direct GTK/WebKit dependency in either Linux binary. No test failure is a finding here.
- No UI was looked at by hand; macOS/Windows targets and the AppImage/.deb packaging were not executed, as the build already reported. Both P1s were confirmed from the code's ordering and the nsh engine's channel semantics (`HostChannel::send`/`HostCall::sender`), not reproduced at runtime.

## factory · plan · 2026-12-16 12:04
**Fix round 3 — the work** (the latest review, `2026-12-16 20:57`, head `68d2e92d`):
- [P1] `desktop/nsh/src/host.rs` (~843): canvas events go out through the shared `HostChannel::send`, which delivers to whichever engine runs the view (it keeps the event for the next engine when none does), and no `morph.canvas.*` handler takes `call.sender()`. After `Shell::restart` the Console reloads with its window-id counter back at `canvas-1`, so a `morph.canvas.message`/`error`/`closed` from the previous engine's companion can be attributed to the new engine's window of the same id. Fix: take `call.sender()` before `into_reply()` and send each window's events through that per-engine sender (`HostSender::send` drops events once the engine stops), so a retired engine's companion events go nowhere.
- [P1] `desktop/nsh/src/shell.rs` (~244): `restart()` calls `desktop.canvas.close_all()` before `app.read(cx).stop()`. The old engine is still alive between the two, so a canvas request it settles in that gap queues `Open` behind `CloseAll` on the supervisor channel and leaves a companion window no engine manages (and whose events P1 #1 misroutes). Fix: stop and join the old engine first, then close all windows; add a regression test for a load finishing during restart.

**Also fixed** (the review's P2 notes, since they are cheap and in the same code):
- [P2] `desktop/nsh/src/canvas_window.rs` (~540): track companion startup — record the `ready` frame and the child's exit status; a companion that dies before `ready` (dynamic-linker exit 127 with `libwebkit2gtk` on stderr) is classified `missing_webkit` (design doc, "Missing library detection") with the captured linker detail, so the Console shows the install hint instead of only `morph.canvas.closed`.
- [P2] `web/console-nsh/components/plugins/PluginCanvasView.tsx` (~326): tie the native `<WebView>` hide to full-screen overlays and app modals over the canvas, not to `confirming()` alone, so a voice conversation started after the canvas opened is not covered by the native child view.
- [P2] `web/console-nsh/components/plugins/PluginCanvasView.tsx` (~359): **Reopen window** / **Retry** must refetch `/settings/plugins/canvas` (and the canvas state) before opening the session, so the new session's `init` carries the latest state/actions/html rather than the stale values captured when the panel loaded.

**Behaviour (unchanged from the plan, restated for the fix)**
- After a restart, a canvas event from the retired engine's companion never reaches the new engine; each engine's window state is its own.
- A restart closes every companion of the old engine and leaves none running.
- A companion that cannot load WebKitGTK surfaces `missing_webkit` with the linker detail, not a bare `closed`.
- The inline `<WebView>` hides under any full-screen overlay or app modal over the canvas, and returns when it closes.
- Reopen/Retry re-hydrate the latest canvas state before opening the companion session.

**Scope**: `desktop/nsh/src/host.rs`, `shell.rs`, `canvas_window.rs`; `web/console-nsh/components/plugins/PluginCanvasView.tsx` and the tests beside them. No path under `never`. No manifest, lockfile or packaging change is expected.

**Decisions**: events are routed per engine through the `HostSender` captured at `open` (not the shared channel); `restart()` stops and joins the engine before `close_all`; a pre-`ready` exit with a WebKit linker failure maps to `missing_webkit`.

**Checking**: `test` (`gofmt`/`go vet`/`go test`), `nsh check` and `web/console-nsh/scripts/test.sh` for the Console, `cargo test` in `desktop/nsh` and `desktop/morph-webview`. New regression tests: host-handler event routing across an engine restart, `restart()` ordering vs. a load finishing in the gap, pre-`ready` exit → `missing_webkit`, overlay-driven hide, and reopen refetch. Still not checkable here: live macOS/Windows WebView rendering, a live Wayland/X11 companion window, AppImage/.deb execution.

## factory · 2026-12-16 12:26
Fix round 3 on `factory/FT310-desktop-webview-canvas`, head `59fb0193`. Fixed the review's 2 P1 findings and its 3 P2 notes; nothing else touched.

**What changed**
- **[P1] per-engine canvas events.** Every `morph.canvas.*` handler now takes `call.sender()` before `into_reply()`, and `morph.canvas.open` builds its `CanvasEmitter` around that `HostSender` instead of the shared `HostChannel::send`. A `morph.canvas.message`/`error`/`closed` from a retired engine's companion is dropped (the engine that made the call has stopped), so after a restart it can no longer be attributed to the new engine's `canvas-1`. `CanvasManager::open_async` also takes an `alive` predicate so a queued `Request::Open` skips spawning if the engine stopped before the supervisor dequeued it.
- **[P1] restart order.** `restart()` now calls `app.read(cx).stop()` before `canvas.close_all()`. Verified in the vendored `nsh-platform-gpui` (`app.rs:557`, `surface.rs:505-509`) and `nsh_engine::Engine::drop`: `AppView::stop()` drops the engine, which shuts the host down (closing that engine's `HostSender`s) and joins the old engine thread synchronously. So the stop+join happens before `close_all()`, and the old engine can no longer enqueue an `Open` behind the `CloseAll`.
- **[P2] startup classification.** The host now tracks the companion's `ready` frame and its exit status. A companion that exits non-zero before `ready` with a WebKit/GTK linker failure (exit 127 / missing shared object naming `libwebkit2gtk`/`webkit2gtk`/`libjavascriptcoregtk`/`libgtk-3`) emits `morph.canvas.error` with `code: "missing_webkit"` and the captured linker detail (and suppresses `closed`); other pre-`ready` crashes emit `load_failed`; post-`ready` exits still emit `closed`.
- **[P2] overlay-driven hide.** An ordered overlay-layer stack (`trackOverlayLayer`/`hasOverlayAbove`) registered by the dialog/sheet/voice layers hides the inline `<WebView>` under any full-screen overlay or app modal above the canvas, not only under the canvas's own `confirm()`. A canvas mounted inside its host panel's modal stays visible while that layer is topmost.
- **[P2] reopen refetch.** **Reopen window** and both **Retry** buttons now call `load(endpointRef, plugin)` to refetch `/settings/plugins/canvas` (latest `html`/`actions`/`state`/`state_revision`) and re-hydrate `init` + `ui_state` before opening the companion, instead of reusing the canvas captured when the panel loaded.

**Installs** — none. No `sudo`, no system packages. `cargo test` in `desktop/nsh` needed throwaway `libxkbcommon`/`libxkbcommon-x11` linker symlinks under `$TMPDIR` (this host has the versioned `.so` files but no unversioned `-dev` symlink, and no `fontconfig.pc`); created and removed by the coder, nothing installed.

**Test result** — `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (run again by the manager). `cargo test` passes in `desktop/nsh` (171 unit tests + `nsh_features`/`paste_image`/`websocket`; 177 total, 0 failed, 6 ignored) and `desktop/morph-webview` (7/7). `nsh check` passes; `web/console-nsh/scripts/test.sh` passes (244 files, 0 failed). New regression tests: host-handler event scoping and load-during-restart cleanup; pre-`ready` linker exit → `missing_webkit`; overlay/modal hide and nested canvas modal; reopen/retry refetch.

**Not checked** — live macOS `WKWebView` and Windows `WebView2` rendering (Linux host), a live Wayland/X11 companion window, and the AppImage/.deb packaging (only `bash -n`). No UI was looked at by hand. The two P1s were fixed from the engine's channel semantics and verified by unit tests, not reproduced against the old head by hand.

**Written outside dir** — none new.

## factory · review · 2026-12-16 12:35
head: 59fb0193d5ecb6541ecfe445644d43a8076af8b8
verdict: pass
notes:
- [P2] web/console-nsh/components/plugins/PluginCanvasView.tsx:88: the canvas tab's context menu (`WorkspacePanel.tsx:454`, a plain `Menu` on desktop) only calls `trackPopup` and never registers in the overlay layer `hasOverlayAbove` queries, so on macOS/Windows the native `<WebView>` covers the menu below the tab and eats its clicks. Register an overlay layer while `menuFor() !== ""` is open.
- [P2] desktop/nsh/Cargo.toml:108: enabling `webview` also turns the chat HTML preview into a native child view (`ArtifactPreviewCard.tsx:370`); it stays above an overlapping app modal or the topic-plugin dialog even when the canvas is hidden. Gate the preview's visibility on its own layer and the modals above it.
- Both previous P1s verified fixed at this head: every `morph.canvas.*` handler takes `call.sender()` before `into_reply()` and each window's events go through the `HostSender` captured at `open` (a retired engine's events are dropped, so `canvas-1` reuse after `Shell::restart` cannot misroute); `restart()` stops and joins the old engine before `close_all()`, and a queued `Open` checks the sender is alive. The 3 P2 notes are fixed too: pre-`ready` linker exit 127 → `missing_webkit` with the linker detail (and no trailing `closed`), the inline `<WebView>` hides under any full-screen overlay/app modal via the overlay-layer stack, and Reopen/Retry refetch `/settings/plugins/canvas` before opening the session.
- The earlier round's P0 (long-lived `canvas-supervisor` thread for `PR_SET_PDEATHSIG`) and its P1s (unmount `loadSeq`/`disposed` invalidation, bounded stdin writer queue with a 500 ms shutdown deadline and SIGKILL+reap, enforced `MAX_STDIN_LINE` on serialized bytes, kept terminal `load_failed`) were re-checked and still hold, each covered by a test.
- No path under `never` changed; `git diff --check origin/master...HEAD` clean; the worktree is clean at the reviewed head.
- `test` (`gofmt`/`go vet`/`go test ./...`) passes (run again by the manager). Console `nsh check` passes and `web/console-nsh/scripts/test.sh` passes (244 files, 0 failed). `cargo test` passes in `desktop/nsh` (178 passed, 6 ignored, incl. real missing_webkit classification tests) and `desktop/morph-webview` (7/7). A real WebKitGTK broadway smoke test exchanged `ready`/page-message/`post`/`closed` over the stdio protocol.
- Not verified by a human: live macOS `WKWebView` and Windows `WebView2` rendering, live Wayland/X11 companion presentation, and AppImage/`.deb` packaging (a host GNU `tar` "Function not implemented" aborted the `.deb` content check, unrelated to this item). Both P2 notes above are read from the code path, not reproduced on macOS/Windows.

## factory · 2026-12-16 14:12
Shipped: merged into `master` as `4322b8b8f` and pushed (untagged, per owner request); no linked issues or PRs; branch `factory/FT310-desktop-webview-canvas` kept on origin.
