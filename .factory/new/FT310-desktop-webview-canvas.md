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
