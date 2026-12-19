---
date: 2026-12-16
title: "Desktop plugin canvas WebView: embedded on macOS/Windows, companion window on Linux"
status: proposed
---

# Desktop plugin canvas WebView: embedded on macOS/Windows, companion window on Linux

> **Superseded on Linux (2026-12-20).** The Linux app is no longer built on GPUI: it is a GTK 4 app
> on `nsh-platform-linux`, whose web views are WebKitGTK 6.0 inside the window. The companion
> window described here (`desktop/morph-webview`, `src/canvas_window.rs`, the `externalCanvas`
> feature and the `morph.canvas.*` calls) was removed, with the Console's side of it. See
> "Linux: the GTK shell" in `desktop/nsh/README.md`. The macOS and Windows half stands.

## Problem

A plugin can ship an interactive page (`canvas` in `.morph-plugin/plugin.json`) rendered by `PluginCanvasView` (`web/console-nsh/components/plugins/PluginCanvasView.tsx`) inside a sandboxed `<WebView>` with `connect-src 'none'`, no bearer token, and bidirectional JSON messaging through `window.nsh.postMessage`.

On the desktop app (`desktop/nsh`), opening any plugin canvas currently renders a grey placeholder box reading:

> `WebView is not available in this build`

That placeholder comes from `nsh-platform-gpui`'s `#[cfg(not(feature = "webview"))]` fallback (`desktop/nsh/vendor/nsh-platform-gpui/src/native/web.rs`), because `desktop/nsh/Cargo.toml` turns `nsh-platform-gpui`'s default features off and leaves `"webview"` out (`desktop/nsh/tests/nsh_features.rs`).

Simply enabling `nsh-platform-gpui/webview` across all three desktop targets works on **macOS** and **Windows**, but hits two structural blockers on **Linux**:

| Blocker on Linux | Where | Why embedded `nsh-platform-gpui/webview` fails |
|---|---|---|
| 1. Wayland child-window embedding | `vendor/nsh-platform-gpui/src/native/web.rs` (`linux::build`) | `wry` on Linux embeds WebKitGTK 4.1 (`gtk+-3.0`) as an **X11 child window** (`X11Parent::from_raw` + `build_as_child`). When GPUI runs natively on Wayland (`WAYLAND_DISPLAY`), both the main GPUI window and any secondary `<Window>` opened by `nsh` are Wayland surfaces, so embedding fails with `"WebView needs an X11 window"`. Forcing the whole app onto Xwayland would sacrifice native Wayland touchpad scrolling, fractional scaling, and IME behavior. |
| 2. Hard `libwebkit2gtk-4.1.so` link on `MrMorph` | `desktop/nsh/Cargo.toml`, `package-linux-appimage.sh` | Enabling `webview` links `libgtk-3.so` and `libwebkit2gtk-4.1.so` directly into `MrMorph`. Because WebKitGTK cannot be practically bundled inside an AppImage (hundreds of MB plus multi-process `WebKitWebProcess` / `WebKitNetworkProcess` helpers tied to host paths), any Linux machine without `webkit2gtk-4.1` preinstalled would fail dynamic linking at process launch—preventing `MrMorph` from starting at all, even for users who never open a canvas. |

By contrast, a **standalone top-level GTK3 + WebKitGTK window** running in a separate companion process (`morph-webview`) runs natively on both **Wayland and X11** (GTK3's own top-level `GtkWindow` is a native `wl_surface` under Wayland), keeps `MrMorph` 100% free of GTK/WebKit shared-library dependencies, isolates GTK's event loop from GPUI's render thread, and adds less than **1 MB** to the compressed AppImage.

## Goals

1. **Inline embedded `<WebView>` on macOS and Windows:** enable `nsh-platform-gpui`'s `webview` feature on macOS (`WKWebView`) and Windows (`WebView2`) so `PluginCanvasView` renders inline in the chat workspace sidebar and maximized view, matching the browser and mobile apps.
2. **Native overlay z-order handling on macOS and Windows:** temporarily hide the native child WebView (`display: none` → `wry::WebView::set_visible(false)` without unmounting or losing DOM state) whenever a GPUI modal confirmation (`confirm()`) or fullscreen overlay sits above it, so native child views never occlude GPUI dialogs.
3. **Standalone companion window (`morph-webview`) on Linux:** keep `nsh-platform-gpui/webview` disabled on Linux and bundle a tiny companion binary `morph-webview` alongside `morph` in `usr/bin/`. When `WebView.available()` is `false` and the host advertises `"externalCanvas"`, `PluginCanvasView` drives `morph-webview` over `morph.canvas.*` host calls and shows an inline control card (`Focus window` / `Reopen window`) in the canvas panel.
4. **Graceful degradation without WebKitGTK on Linux:** `MrMorph` always starts without `webkit2gtk-4.1` installed; if a user opens a plugin canvas on a Linux system missing `libwebkit2gtk-4.1.so.0`, `PluginCanvasView` shows a clear install hint for common distributions (`webkit2gtk-4.1` / `libwebkit2gtk-4.1-0` / `webkit2gtk4.1`) and a `Retry` button.
5. **One shared security & session model:** `openCanvasSession` (`web/console-nsh/lib/pluginCanvas.ts`), `CanvasContentSecurityPolicy` (`connect-src 'none'`), ephemeral/incognito storage, navigation lockdown (`*.plugin-canvas.invalid`), action confirmation, session watching, and the host voice bridge (`lib/canvasVoice.ts`) behave identically across macOS, Windows, and Linux.

Not goals: bundling `libwebkit2gtk-4.1` and its helper executables inside the Linux AppImage, forcing `MrMorph` onto Xwayland on Linux, or changing the plugin HTML contract (`window.nsh.postMessage` + `window` `message` events).

## Design

### 1. Platform split overview

| Platform | `nsh-platform-gpui` `webview` feature | `WebView.available()` | How `PluginCanvasView` renders | Extra binary size |
|---|---|---|---|---|
| Web browser | n/a (browser `<iframe sandbox>`) | `true` | Inline in panel / maximized | 0 |
| Android / iOS | built-in mobile WebView | `true` | Inline in sheet | 0 |
| macOS desktop | **enabled** (`WKWebView` via `wry`) | `true` | Inline in panel / maximized | 0 (system framework) |
| Windows desktop | **enabled** (`WebView2` via `wry`) | `true` | Inline in panel / maximized | 0 (system WebView2) |
| Linux desktop | **disabled** | `false` | Inline status card in panel + standalone `morph-webview` GTK/WebKitGTK window | ~1.5–2.5 MB raw ELF (**~0.5–0.9 MB** in AppImage; ~30–50 KB if C) |

### 2. Target-gated `webview` feature (`desktop/nsh/Cargo.toml`, `tests/nsh_features.rs`)

Cargo unifies features across `[dependencies]` and target-specific `[target.'cfg(...)'.dependencies]`. Keep shared `[dependencies]` without `webview`, and enable `webview` only on macOS and Windows:

```toml
[target.'cfg(any(target_os = "macos", windows))'.dependencies]
nsh-platform-gpui = { version = "=0.8.0", default-features = false, features = ["webview"] }
```

Update `desktop/nsh/tests/nsh_features.rs`:

- Verify that every default feature of `nsh-platform-gpui` is either in shared `[dependencies]`, in `LEFT_OUT` (`"updater"`), or in `TARGET_GATED` (`"webview"` under `cfg(any(target_os = "macos", windows))`, omitted on Linux in favor of `morph-webview`).

### 3. macOS & Windows native WebView z-order (`PluginCanvasView.tsx`)

In `nsh-platform-gpui` (`vendor/nsh-platform-gpui/src/native/web.rs`), `WKWebView` and `WebView2` are native child views attached to the OS window, meaning they paint above everything GPUI draws in the same rectangle. When a canvas triggers an action with `confirm: true` (or while another app-level modal sits over the workspace), GPUI's `confirm()` dialog renders inside the GPUI surface and could be covered by an overlapping native WebView (especially in maximized canvas mode).

`WebItem::placed` in `vendor/nsh-platform-gpui/src/native/web.rs` already hides the native view (`built.webview.set_visible(false)`) whenever the element's layout box is hidden (`Geometry::shows() == false`), **without** dropping `Built` or reloading the page.

In `PluginCanvasView.tsx`:

- Track `const confirming = signal(false)` around `ask(action, args)` (incrementing a counter while confirmation is open).
- Apply `class={confirming() ? "hidden" : "h-full w-full bg-card"}` on `<WebView>` (leaving a lightweight background placeholder in its frame while hidden).
- Once the user confirms or cancels, `confirming()` returns to `false`, GPUI lays `<WebView>` out at full size on the next frame, and `place()` calls `set_visible(true)` with the page's DOM, JS state, and ongoing animations intact.

### 4. Linux companion binary: `morph-webview`

```
┌──────────────────────────────────────────────────────────┐
│ MrMorph (GPUI, native Wayland / X11, no GTK/WebKit link) │
│                                                          │
│  PluginCanvasView.tsx ──► openCanvasSession (unchanged)  │
│         │                         ▲                      │
│         │ morph.canvas.*          │ morph.canvas.message │
│         ▼                         │                      │
│  desktop/nsh/src/canvas_window.rs                        │
└─────────┼─────────────────────────┼──────────────────────┘
          │ stdin (JSON lines)      │ stdout (JSON lines)
          ▼                         │
┌──────────────────────────────────────────────────────────┐
│ morph-webview (GTK3 + WebKitGTK 4.1 top-level GtkWindow) │
│  - Ephemeral WebContext (incognito, no disk storage)     │
│  - Injects `window.nsh.postMessage` bridge               │
│  - Blocks all external navigation & popups               │
│  - Exits on window close, `close` cmd, or parent EOF     │
└──────────────────────────────────────────────────────────┘
```

#### Implementation choice

Implement `morph-webview` as a small standalone Rust crate (`desktop/morph-webview/`, depending only on `libc`, `libloading`, `serde`, and `serde_json` with `lto = true`, `strip = true`, `opt-level = "s"`, yielding a ~500 KB–900 KB stripped ELF binary, ~200–350 KB inside the AppImage) that loads the stable C ABI entry points of the host's runtime SONAMEs via `dlopen` (`libwebkit2gtk-4.1.so.0`, `libjavascriptcoregtk-4.1.so.0`, `libgtk-3.so.0`, `libgobject-2.0.so.0`, `libglib-2.0.so.0`).

Using runtime `dlopen` on versioned SONAMEs instead of compile-time `pkg-config` (`-lwebkit2gtk-4.1`) gives two concrete advantages:
- **No `-dev` headers needed at compile time:** `morph-webview` compiles cleanly on any Linux machine or CI runner with just the Rust toolchain—even when `libwebkit2gtk-4.1-dev` / `libgtk-3-dev` headers are absent.
- **Structured missing-library reporting:** if a user's machine lacks `libwebkit2gtk-4.1.so.0`, `morph-webview` catches the `dlopen` failure directly, emits `{"type":"error","code":"missing_webkit","message":"..."}` on `stdout`, and exits cleanly rather than crashing in `ld-linux.so`.

#### Process environment & AppImage isolation

When `MrMorph` runs from an AppImage, `AppRun` sets `LD_LIBRARY_PATH=$APPDIR/usr/lib` (containing bundled X11/xkb libraries). Spawning a host-linked GTK/WebKitGTK binary with that `LD_LIBRARY_PATH` can cause symbol version conflicts against the host's Mesa/GTK/Wayland libraries.

`MrMorph` spawns `morph-webview` with:

1. `backend::child_env(...)` (`desktop/nsh/src/backend.rs`), stripping `APPDIR`, `APPIMAGE`, `APPDIR_EXEC_PATH`, `ARGV0`, `OWD`, `LD_LIBRARY_PATH`, and `LD_PRELOAD`.
2. All proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`, and lowercase variants) **removed**—a plugin canvas has `connect-src 'none'`, must never make network requests, and must never inherit proxy credentials into a renderer process.
3. On Linux, `prctl(PR_SET_PDEATHSIG, SIGTERM)` in `pre_exec` plus an EOF watch on `stdin`, guaranteeing `morph-webview` terminates immediately if `MrMorph` exits or crashes.
4. Unlike embedded `wry`, `morph-webview` does **not** restrict GDK to `"x11"`, so GTK opens a native Wayland `GtkWindow` under Wayland and an X11 `GtkWindow` under X11.
5. Window metadata: `gtk::glib::set_prgname(Some("com.mistermorph"))` and `gtk_window_set_icon_name("com.mistermorph")` so Wayland/X11 compositors group the canvas window under the MisterMorph app icon; initial size `960×720`, minimum `420×360`.

#### WebKitGTK sandbox invariants

- **Ephemeral session:** `WebContext::new_ephemeral()` (`WebsiteDataManager::new_ephemeral()`), matching `<WebView incognito />` so cookies, caches, and `localStorage` never touch disk and never persist across sessions.
- **Bridge injection:** `UserContentManager` injects at `UserScriptInjectionTime::Start` (`UserContentInjectedFrames::TopFrame`):
  ```js
  window.nsh = window.nsh || {
    postMessage: function (data) {
      window.webkit.messageHandlers.nsh.postMessage(String(data));
    }
  };
  ```
- **HTML load & origin:** `webkit_web_view_load_html(html, Some(base_url))` where `base_url` is `canvasBase(endpointRef, plugin)` (`https://c<hash>.plugin-canvas.invalid/`), giving each plugin a distinct synthetic origin while loading the backend-stamped HTML (which already carries `<meta http-equiv="Content-Security-Policy" ...>`).
- **Navigation & popup lockdown:**
  - `connect_create` always returns `None` (blocks `window.open` / `target="_blank"`).
  - `connect_decide_policy` allows only `about:blank`, `data:`, and `https://*.plugin-canvas.invalid/` loads; every other navigation is `policy_decision.ignore()`d and emits an `error` frame to `MrMorph`.
  - Context menu and developer tools disabled in release builds (`enable-developer-extras = false`, `connect_context_menu` returning `true` unless `MISTERMORPH_WEBVIEW_DEVTOOLS=1` is set for plugin authors).

#### Stdio JSON-lines protocol (`MrMorph` ↔ `morph-webview`)

One UTF-8 JSON object per `\n`-delimited line. Both sides enforce a line limit (`2 MiB` on stdin to accommodate 1 MB HTML + JSON escaping; `128 KiB` on stdout since `CANVAS_MESSAGE_MAX` is `64 KiB`).

**`MrMorph` → `morph-webview` (`stdin`):**

| Message | Payload | Behavior |
|---|---|---|
| `open` | `{"type":"open","title":"Lingo Call — MisterMorph","html":"<!doctype html>...","base_url":"https://c....plugin-canvas.invalid/"}` | Sets window title, loads `html` with `base_url`, and presents the window if not yet visible. Re-sent on Retry or plugin reload without recreating the OS window. |
| `post` | `{"type":"post","data":"{\"type\":\"init\",...}"}` | Evaluates `window.dispatchEvent(new MessageEvent('message', { data: <escaped> }))` in the top frame. |
| `focus` | `{"type":"focus"}` | Calls `window.present()` / `deiconify()` to bring the canvas window forward. |
| `close` | `{"type":"close"}` | Destroys the window and exits `0`. |

**`morph-webview` → `MrMorph` (`stdout`):**

| Message | Payload | Behavior |
|---|---|---|
| `ready` | `{"type":"ready"}` | Emitted once GTK + WebKitGTK initialized; ready for `open`. |
| `message` | `{"type":"message","data":"{\"type\":\"ready\"}"}` | Forwarded from `window.nsh.postMessage(data)`. Messages exceeding `CANVAS_MESSAGE_MAX` (64 KB) are dropped before forwarding. |
| `error` | `{"type":"error","code":"navigation_denied"\|"load_failed","message":"..."}` | Reported to the Console's error state. |
| `closed` | `{"type":"closed"}` | User closed the GTK window; process exits `0`. |

### 5. Host contract & Console integration (`desktop/nsh/src/host.rs`, `web/console-nsh`)

#### Host feature & calls

- On Linux (`#[cfg(target_os = "linux")]`), `desktop/nsh/src/host.rs` adds `"externalCanvas"` to `FEATURES`.
- New host methods handled by `desktop/nsh/src/canvas_window.rs` (keyed by string `id`, typically `${endpointRef}:${plugin}`, with at most one window per active `PluginCanvasView`—or reusing/replacing cleanly):
  - `morph.canvas.open { id, title, html, baseUrl }` → spawns `morph-webview` (looked up next to `current_exe()`, like `morph` in `backend_candidates`, with `MISTERMORPH_DESKTOP_WEBVIEW_BIN` override for tests), sends `open`, and resolves `{ ok: true }`.
    - **Missing library detection:** if `morph-webview` fails to spawn or exits immediately before `ready` (for example dynamic linker exit code `127` with `libwebkit2gtk-4.1.so` in `stderr`), resolves/rejects with structured code `"missing_webkit"` and the captured linker detail so the Console can show a friendly Linux package hint.
  - `morph.canvas.post { id, data }` → writes `post` frame to `id`'s `stdin`.
  - `morph.canvas.focus { id }` → writes `focus` frame to `id`'s `stdin`.
  - `morph.canvas.close { id }` → closes `id` and reaps the child process; `on_app_quit` and `Shell::restart` also close all active canvas windows.
- Host → Console events:
  - `morph.canvas.message { id, data }` → `session?.receive(data)`
  - `morph.canvas.closed { id }` → marks the companion window closed in `PluginCanvasView`
  - `morph.canvas.error { id, code, message }` → sets `err` in `PluginCanvasView`

#### Action confirmations and voice turns across the two windows on Linux

- **Action confirmations (`confirm: true`):** when the user clicks an action inside `morph-webview`, `morph.canvas.message` delivers `{"action":...,"args":...}` to `openCanvasSession` in the main `MrMorph` window. Before calling `confirm(...)`, `PluginCanvasView` calls `activateWindow()` (`morph.window.activate`, already implemented in `host.rs` / `shell.rs`) so the main `MrMorph` window comes to the front for the user to inspect and confirm the arguments, then sends the resulting `{"type":"action",...}` reply back to `morph-webview` via `morph.canvas.post`.
- **Voice turn bridge (`capabilities: ["voice"]`):** `openCanvasSession` and `canvasVoice.ts` run inside the Console in `MrMorph`, using `MrMorph`'s existing `voiceRecording` (`src/voice.rs`) and `audioPlayback` (`src/speaker.rs`). Tapping Talk / Done inside `morph-webview` exchanges the lightweight JSON voice frames (`voice_start`, `voice_stop`, `voice` level ticks) over stdio IPC (~20 Hz, < 200 bytes/frame, negligible overhead), with zero microphone or audio permissions needed inside WebKitGTK.

#### `PluginCanvasView.tsx` presentation on Linux

When `!WebView.available() && hasExternalCanvas()`:

- `load()` fetches `/settings/plugins/canvas`, creates `openCanvasSession` (unchanged!), attaches `session.attach((msg) => externalCanvas.post(id, msg))`, and calls `externalCanvas.open({ id, title: `${next.name} — MisterMorph`, html: next.html, baseUrl })`.
- Instead of `<WebView>`, the panel renders a clean status card (`testID="plugin-canvas-external"`):
  - **While open:** plugin canvas title, subtitle *"Opened in a separate window"*, and a **Focus window** button (`morph.canvas.focus`). (In `ChatPage.tsx`, the desktop maximize toggle can be hidden when external canvas mode is active, since the companion window is freely resizable/maximizable by the window manager.)
  - **When closed by user:** subtitle *"Canvas window closed"*, and a **Reopen window** button that re-runs `open` and re-hydrates `init` + latest `state` + `ui_state`.
  - **When `code === "missing_webkit"`:** clear message explaining that Linux desktop canvases use the system's WebKitGTK 4.1 runtime (e.g. `sudo pacman -S webkit2gtk-4.1` / `sudo apt install libwebkit2gtk-4.1-0` / `sudo dnf install webkit2gtk4.1`), plus a **Retry** button that works immediately after installing the package without restarting `MrMorph`.

### 6. Build and packaging updates

1. **Local & release build (`desktop/nsh/build.sh`):**
   - On Linux (`uname -s == Linux`), also build `desktop/morph-webview` (`--release` unless `--debug`) and copy the binary to `${OUTPUT_DIR}/morph-webview` alongside `MrMorph` and `morph` (requiring no `.github/workflows/` changes, as CI already invokes `./desktop/nsh/build.sh --skip-backend --output-dir dist`).
2. **AppImage (`desktop/nsh/packaging/package-linux-appimage.sh`):**
   - Default `WEBVIEW_BIN="${WEBVIEW_BIN:-$(dirname "${DESKTOP_BIN}")/morph-webview}"` (`require_file "${WEBVIEW_BIN}"`).
   - Copy `${WEBVIEW_BIN}` into `${APPDIR}/usr/bin/morph-webview` (`chmod +x`) **after** `linuxdeploy --executable "${APPDIR}/usr/bin/MrMorph"`—at the exact same stage as `cp "${BACKEND_BIN}" "${APPDIR}/usr/bin/morph"`.
   - Because `linuxdeploy` only resolves shared libraries on `--executable MrMorph` before `morph` and `morph-webview` are copied in (and `morph-webview` resolves WebKitGTK via `dlopen`), **zero GTK or WebKitGTK `.so` files are bundled into the AppImage**, and `desktop/nsh/src/update_install.rs` updates `morph-webview` atomically with the `.AppImage`.
3. **Debian package (`desktop/nsh/packaging/package-linux-deb.sh`):**
   - Default `WEBVIEW_BIN="${WEBVIEW_BIN:-$(dirname "${DESKTOP_BIN}")/morph-webview}"`, install into `${INSTALL_DIR}/morph-webview`, and add `Recommends: libwebkit2gtk-4.1-0, libgtk-3-0` to `DEBIAN/control` (`apt` installs `Recommends` by default, while `--no-install-recommends` still lets `MrMorph` install and run without WebKitGTK).

## Verification Plan

| Area | How to verify |
|---|---|
| Feature gate (`tests/nsh_features.rs`) | `cargo test` in `desktop/nsh` verifies `webview` is enabled for `macos`/`windows` targets and omitted on `linux`. |
| Companion supervisor (`desktop/nsh/src/canvas_window.rs`) | Rust unit tests using a fake `MISTERMORPH_DESKTOP_WEBVIEW_BIN` script: `open`/`post`/`message`/`focus`/`close` round-trip, 64 KB message cap, AppImage `LD_LIBRARY_PATH` & proxy env stripping, missing shared-library (`exit 127` / `libwebkit2gtk`) classification, and cleanup on quit/restart. |
| Console external-canvas & z-order (`PluginCanvasView.tsx`) | Headless `nsh test` (`tests/plugin-canvas.test.tsx`):<br>1. When `WebView.available()` is `true`, `<WebView>` mounts inline and toggles `hidden` while `confirm()` is open.<br>2. When `WebView.available()` is `false` and `externalCanvas` feature is present, `morph.canvas.open` is called, `morph.canvas.message` drives `openCanvasSession` (`init`, `state`, `action` + `morph.window.activate`, `voice_*`), closing shows `Reopen window`, `missing_webkit` renders the install hint + `Retry`, and unmounting calls `morph.canvas.close`. |
| Linux live smoke test (Wayland & X11) | Build AppImage on Linux: verify `MrMorph` launches cleanly both **without** `webkit2gtk-4.1` installed (shows install hint on canvas open) and **with** `webkit2gtk-4.1` installed (opens native Wayland `GtkWindow`, renders plugin canvas, exchanges actions and voice turns, and closes cleanly with parent). |
| macOS & Windows CI builds | Verify `release.yml` builds `MrMorph` with `nsh-platform-gpui/webview` enabled and inline `<WebView>` renders plugin canvases and action confirmation modals cleanly. |
