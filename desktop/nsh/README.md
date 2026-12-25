# MisterMorph Desktop (nsh)

The desktop app as a Rust shell that draws the nsh console in `web/console-nsh` natively, on nsh's
desktop backend of each system: GTK 4 on Linux (`nsh-platform-linux`), [GPUI](https://www.gpui.rs)
on macOS and Windows (`nsh-platform-gpui`). The Console itself is not a web page; only a plugin's
canvas is a web view, inside the window, on every system (WebKitGTK 6.0, WKWebView, WebView2). It
replaced the Wails app and keeps its behaviour and files: it starts the bundled `morph` backend on a random loopback port, waits for it, and
stops it on quit.

| File | What |
| --- | --- |
| `build.rs` | Runs `node web/console-nsh/scripts/generate.mjs` and `nsh build --release`, embeds the bundle and its assets |
| `src/main.rs` | Start-up: config, `--check-update`, the desktop log, the backend, the window |
| `src/shell/` | The window: "Starting", the console (`AppView`), the startup error view; dialogs, window state. `gtk.rs` is Linux's, `gpui.rs` macOS's and Windows's, `mod.rs` what they share |
| `src/host.rs` | The `morph.*` host contract of `web/console-nsh/lib/platform.ts` (the browser's is `host.js`) |
| `src/backend.rs` | Finding, downloading, starting, health-checking and stopping `morph console serve` |
| `src/update.rs` | The update check (`internal/updatecheck` in Rust), the manifest's signature, and whether the app can install the update itself |
| `src/update_install.rs` | "Restart to update": replaces the AppImage or the `.app` with the downloaded package and starts it |
| `update-signing.pub` | The public key update manifests are signed with, compiled in by `build.rs` |
| `src/paste.rs` | The local files a paste names |
| `src/voice.rs`, `src/speaker.rs` | The microphone (the system's recorder, and its level for a voice conversation) and the speaker (the system's player) |
| `src/files.rs` | Picked files, uploads (multipart or raw, with progress; profile image re-encoding), saves |
| `src/config.rs`, `store.rs`, `window_state.rs`, `paths.rs`, `desktop_log.rs`, `notify.rs`, `startup_error.rs` | The small parts |

## Build

Needs Rust (the toolchain in `rust-toolchain.toml` is installed by rustup on first use),
[nsh 0.10.1](https://nsh.dev/docs/installation), Node (for `scripts/generate.mjs`) and Go.

On Linux the shell is a GTK 4 app and needs GTK 4.14 or later with its development package (Ubuntu
24.04 or later, Debian 13 or later):

```bash
sudo apt-get install -y libgtk-4-dev libzstd-dev
```

and, at run time, WebKitGTK 6.0 for plugin canvases (`libwebkitgtk-6.0-4`; nothing of it is needed
to build, see "Linux: the GTK shell") and a Vulkan driver for shaders (Mesa's
`mesa-vulkan-drivers`, or the GPU vendor's).

Build the backend and the shell into one folder:

```bash
desktop/nsh/build.sh                    # -> bin/desktop-nsh/MrMorph and bin/desktop-nsh/morph
desktop/nsh/build.sh --debug            # unoptimized shell, faster to build
make -C desktop/nsh build               # the same through make; `make -C desktop/nsh run` starts it
```

`build.sh` builds the backend with `scripts/build-backend.sh --no-embed-frontend` (pure Go,
`CGO_ENABLED=0`, no web console inside: the shell draws the console itself) and the shell with
`cargo build --release`. The version shown in the app is `VERSION`, else `git describe`, else
`dev` (`MISTERMORPH_DESKTOP_VERSION` at compile time). `--pro` builds for the pro release
channel (`--features pro`, Go tag `pro`).

In a checkout where Go cannot read the VCS state (a linked worktree in a sandbox, say), run it
with `GOFLAGS=-buildvcs=false`.

`MISTERMORPH_DESKTOP_APP_DIR=<dir>` embeds a bundle `nsh build -o <dir> web/console-nsh` made
already, instead of building `web/console-nsh` (CI caching, or a tree that does not build).

The Console depends on the nshm nsh-extra (its `Speech`; `web/console-nsh/nsh.json`), which has
Rust: `nsh build` builds a small crate of it with Cargo to read its declarations, in nsh's own
target directory (`build.rs` keeps a `CARGO_TARGET_DIR` set for this build from it: that Cargo
would wait for ever for this build's lock). The bundle imports nsh-extra's module, so the shell
depends on the `nsh-extra` crate and registers it (`src/main.rs`).

Tests: `cargo test` (pure parts: config, saved values, window state, port reservation, backend
lookup, update check, uploads against a local server, image re-encoding). With a built backend,
`HOME=$(mktemp -d) MORPH_TEST_BACKEND=bin/desktop-nsh/morph cargo test -- --ignored` also starts,
stops and restarts a real one. `MORPH_NOTIFY_EXPECT=granted|unsupported cargo test -- --ignored
notify::tests::live` checks the session bus's notification service against what it should answer
(with `granted`, press the notification within a minute); run it under `dbus-run-session` for a
private bus.

## Run

```bash
bin/desktop-nsh/MrMorph                  # finds bin/desktop-nsh/morph next to itself
bin/desktop-nsh/MrMorph --config ~/x.yaml   # forwarded to `console serve`
bin/desktop-nsh/MrMorph --check-update      # prints the update check as JSON and exits
```

The backend is found as in the Wails app: `MISTERMORPH_DESKTOP_BACKEND_BIN`, `$APPDIR/usr/bin`
and `$APPDIR` (AppImage), next to the executable, `bin/` next to it, `./bin`, then `morph` on the
`PATH`; failing those it downloads the build channel's latest release into the cache
(`MISTERMORPH_DESKTOP_BACKEND_AUTO_DOWNLOAD=false` turns that off,
`MISTERMORPH_DESKTOP_BACKEND_VERSION` and `MISTERMORPH_DESKTOP_BACKEND_CACHE_DIR` as before).
It runs `morph console serve --console-listen 127.0.0.1:<port> --console-base-path / [--config …]`
and polls `/health` every 350 ms for up to 25 s. When that fails the window shows the startup
error view (Restart, Open Log, Copy Diagnostics, Quit). On Linux the backend gets `SIGTERM` if
the app dies without quitting (`PR_SET_PDEATHSIG`); on quit it gets `SIGINT`, then `SIGKILL`
after 4 s.

Files, as the Wails app kept them (`<config>` and `<cache>` are the OS's user config and cache
folders, `~/.config` and `~/.cache` on Linux):

| Path | What |
| --- | --- |
| `<cache>/mistermorph/desktop/logs/desktop.log` | The desktop log: the backend's output and the shell's events |
| `<config>/mistermorph/desktop/main-window.json` | Window size and position (the same file and format as the Wails app's) |
| `<config>/mistermorph/desktop/kv.json` | The console's saved values (`localStorage` in the browser) |
| `<config>/mistermorph/desktop/app-state.json` | The location the console was at, reopened on the next launch |
| `<config>/mistermorph/desktop/network-proxy.json` | The network proxy setting: mode, type, host, port, user name and whether a password is stored. The password itself is in the system's credential store, never in a file (see "Network proxy") |
| `<cache>/mistermorph/desktop/nsh-assets/<hash>/` | The console's fonts and icons, written once per build |
| `<cache>/mistermorph/desktop/updates/` | Update packages the check downloaded (`auto_update.enabled`); "Restart to update" installs from here |

## The host contract

| Call | Desktop behaviour |
| --- | --- |
| `morph.boot` | `runtime: "desktop"`, `origin: http://127.0.0.1:<port>`, `basePath: "/"`, the last location, `kv.json`, the system's languages, the version, the features (`FEATURES` in `src/host.rs`) |
| `morph.kv.set` | `local` is written to `kv.json`; `session` lives as long as the process |
| `morph.history` | Remembers the location for the next launch (no back/forward: `morph.pop` is never sent) |
| `morph.title` | The window title |
| `morph.language` | Nothing (a window has no page language) |
| `morph.visibility` (event) | On window activation and visibility changes: `{ visible, focused }` |
| `morph.notify.state` / `request` | No desktop notification service asks an app permission, so both answer whether one is there. Linux: `"granted"` when a freedesktop notification service answers `GetServerInformation` on the session bus, `"unsupported"` when none does (the console then shows nothing and says so in Settings; the log notes the change once). macOS and Windows: `"granted"` (they tell an app nothing it could read: notifications the user turned off for the app are not seen) |
| `morph.notify.show`, `morph.notify.press` (event) | notify-rust, once per call (a failure rejects; nothing tries again). Pressing the notification (Linux: its default action, shown as "Open"; Windows: the toast's body) brings the window forward and sends `morph.notify.press`, which opens a task's topic. macOS reports no press |
| `morph.file.pick` / `release` | The system's open dialog (GTK's `FileDialog` on Linux, GPUI's elsewhere); `accept` filters the chosen files afterwards, since the dialog has no type filter. Images (up to 16 MB) get a `data:` preview of the picked bytes: nsh refuses `file://` images under `capabilities.network`, so only the chosen file is shown |
| `morph.file.drop` | Feature `fileDrop`. `{ uris }`: the `file:` URLs of an `onFileDrop` (see "Dropping files and folders on the composer"). Looks at every entry on a thread of its own and answers for the whole drop: `{ ok: true, files, directory }` with the files registered as picked ones are (same ids, previews, `morph.file.upload` and `release`) in the order of the drop and the path of at most one directory, or `{ ok: false, reason, names }` with nothing registered: `invalid` (not a local path), `unreadable` (gone, no permission, neither a file nor a directory) or `multiple_directories` |
| `morph.file.upload` | Multipart (`field`, `fields`) or the raw file, chunked, with `morph.file.progress` events. With `image`, the picture is cropped, scaled (Lanczos3) and re-encoded first: **WebP is lossless** (the `image` crate has no lossy WebP encoder; `quality` applies to JPEG only) |
| `morph.file.save` | Fetches (`url` + `headers`) or decodes (`text`, `base64`) first, then the system's save dialog in the Downloads folder |
| `morph.desktop.pickDirectory` | The system's folder dialog (`title` and `current` are not passed) |
| `morph.desktop.checkUpdate` | The Go check, ported; re-reads `auto_update` from the config every time; `channel` overrides it. Its answer also has `installable` and, when false, `install_reason` |
| `morph.desktop.installUpdate` | Installs the package the last check found installable, then starts the new app and quits. Takes no file from the Console. Rejects with what failed; feature `installUpdate` |
| `morph.desktop.restart` | Stops the backend, starts it again (new port), reloads the console |
| `morph.desktop.quit` / `ready` | Quit (stops the backend); logs `desktop_startup_frontend_ready` |
| `morph.desktop.networkProxy.get` | Feature `networkProxy`. `{ saved, running, pending, credentialStore }`: the saved setting without its password (`hasPassword` says one is stored), what the app runs with since it was opened (`mode`, and `type`, `host`, `port`, `username` for an explicit proxy), whether the two differ, and whether the system has a credential store |
| `morph.desktop.networkProxy.set` | `{ mode, type, host, port, username, password?, clearPassword? }`. Saves the setting and nothing else: no process starts or stops. Answers the new state with `ok: true`, or `ok: false` with `error` (`validation` with `fields` mapping a field to an error code, `credential_store` or `write` with a `message`); nothing is saved then. No answer holds a credential |

Closing the window quits (Linux, Windows) or hides the app (macOS), as before. Ctrl+Q / Cmd+Q
quits.

## Dropping files and folders on the composer

Files and folders dragged from the system's file manager can be dropped on the chat composer:
files become attachments of the draft (the same upload, progress, retry and removal as files
picked with Upload Files), and one folder becomes the workspace of the next message, shown in the
composer until the message is sent, exactly as Attach Workspace chooses one. A drop never sends
anything.

- **Only the composer takes the drop.** nsh gives a drop to the closest view under the pointer
  that listens to `onFileDrop`, within its modal (`vendor/nsh-platform-gpui/src/input.rs`,
  `file_drop_target`): the composer's frame listens, the page and the window do not. A drop
  anywhere else does nothing, another part's drop target keeps its own drops, and an open dialog
  blocks the composer behind it. The frame shows a ring while files are dragged over it; it goes
  when the drag leaves, is dropped or is cancelled.
- **The whole drop or none of it.** The host looks at every entry first (`src/files.rs`,
  `classify_drop`). A drop with an entry that cannot be read or is not a local path, or with
  more than one folder, is refused whole with a message naming the entries; the draft, its files and
  its workspace stay as they were.
- **A folder is a workspace only for this app's own agent.** Any other agent runs on another
  machine, where the path names nothing: a dropped folder is refused there (files are still
  taken), and the path is not sent.
- **Late answers land nowhere.** If the conversation or agent changes, or the draft is sent,
  before the host has answered, the answer is dropped and its files are released.
- The browser Console and the phone apps take no such drops: a page is never told where a dropped
  file is.

Platform notes:

- **Windows.** `file:///C:/Users/me/a%20b.txt` is `C:\Users\me\a b.txt`; a share
  (`file://server/share/a.txt`) is the UNC path `\\server\share\a.txt`. A folder's path goes to
  the agent as Windows writes it, as the folder dialog's does. A shortcut (`.lnk`) is a file, not
  the folder it points to.
- **macOS.** A folder under Desktop, Documents, Downloads, an external or a network volume lists
  only once the user has allowed the app to (the system asks on first use); until then, and after
  a refusal, the drop is refused as unreadable. Allow it in System Settings > Privacy & Security >
  Files and Folders, then drop again. An alias is a file; a symbolic link counts as what it
  points to (on every system).
- **Linux.** GTK reports drops on X11 and on Wayland; what a file
  manager offers besides local files (a `trash:` or `smb:` location that is not mounted as a path)
  is not a local path and is refused. A sandboxed build (Flatpak, Snap) would see only the paths
  its sandbox shows; the packages here are not sandboxed. Paths that are not Unicode can be
  attached as files but not used as a workspace.

## Network proxy

Settings, General, "Network proxy" (`src/proxy.rs`). One setting owned by the shell, read once
at launch and turned into the standard proxy variables: one set for this process, one for the
backend it starts. A changed setting applies when the user quits and reopens the app; the app
never relaunches itself, and `morph.desktop.restart` starts the backend with the same launch
state again.

Two modes:

- **System default** (the default): the app follows the proxy variables it inherited. The
  backend gets the inherited environment exactly. The shell changes one thing for itself, and
  only when a proxy variable was inherited: its bypass list (`NO_PROXY` when set, else
  `no_proxy`) gains `localhost,127.0.0.1,::1,[::1]`. On macOS the backend can also use
  [the local system proxy](../../docs/configuration.md#shared-network-proxy-on-macos) when there
  is no explicit proxy environment; the shell itself still uses only its inherited variables.
- **Explicit proxy**: HTTP or SOCKS5, host, port, optional user name and password. The eight
  standard names (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY` and their lower-case
  forms) are taken over: inherited values are dropped, the six proxy names all carry the proxy
  URL, and the only bypass is loopback. The backend gets `http://` or `socks5://` (never
  `socks5h://`), `REQUEST_METHOD` removed, and the marker
  `MISTER_MORPH_DESKTOP_PROXY_REQUIRED=1`; the shell gets `socks5h://` for SOCKS5, so that its
  HTTP client resolves names at the proxy.

A saved explicit proxy that cannot be loaded (a file that cannot be read or parsed, a field that
fails validation, a stored password that is missing or cannot be read) **blocks the start**: no
backend, no update check, no download, no Console, no request. The window says why, by type,
host and port when they are known, and offers Quit, Open Log and "Switch to System default and
quit", which warns first and keeps the fields that can be read and the stored password.
`MrMorph --check-update` prints the same reason and fails. The startup error view offers the
same switch when the backend does not start under an explicit proxy.

What goes through an explicit proxy:

- The backend's HTTP, SSE and WebSocket requests: LLM providers, channels, `web_search`, MCP
  over HTTP, updates, skill installs, sign-ins, remote endpoints.
- The shell's update check and downloads, and the Console's own external requests (skill
  previews, remote images).

Blocked rather than proxied:

- `url_fetch` under the default guard settings (`deny_private_ips` is true, which refuses
  every host name), and whenever `allow_proxy` is false. See `docs/tools.md` and `docs/security.md`.

Not through the proxy, and not claimed:

- Commands the agent runs (bash, PowerShell) and the coder CLIs do not receive the proxy
  variables or the marker. Listing the names in `tools.bash.injected_env_vars`
  (`tools.powershell.injected_env_vars` on Windows) passes the app's values, password included;
  whether a program honors them is that program's matter. A coder session keeps the environment
  it started with.
- MCP stdio servers receive the variables; honoring them is theirs.
- Links open in the system browser, which uses the system's settings.
- The Console's WebSocket has no proxy support; in the desktop app it only connects to the
  app's own backend on loopback.
- Requests to `localhost`, `127.0.0.1` and `::1` never use a proxy. The shell's requests to its
  backend use a client without a proxy, chosen by the target and not by `NO_PROXY`.
- An HTTP proxy must allow `CONNECT` to the ports in use: the shell's client tunnels plain
  `http://` requests too.
- No PAC files, no HTTPS-scheme proxies, SOCKS4, NTLM or Kerberos. The shell does not read OS
  proxy settings.

Secrets:

- The password is kept in the macOS Keychain, the Windows Credential Manager or the Secret
  Service on Linux (service `com.mistermorph.desktop`, account `network-proxy`). Without a
  credential store, saving a setting with a password fails; there is no plaintext fallback.
- While an explicit proxy with a password is running, the backend's environment contains the
  proxy URL with that password. Other processes of the same user can read it, and MCP stdio
  servers receive it.
- The shell names a proxy by type, host and port only. In explicit mode with a password it
  also filters the backend's output and the startup diagnostics on whole lines for the known
  forms of the password (as typed, percent-encoded, the `user:password@` part of a proxy URL,
  the Base64 of `user:password`). This is a second line of defense for those forms; it does not
  make arbitrary backend output safe.

ureq is built with its `socks-proxy` feature (`Cargo.toml`), which also holds for nsh's `fetch`
and image loader (the lock has one ureq): a `socks5://` proxy from the environment, ignored
before, is now used in System default too, or the request fails.

## Pasting images into the composer

An image on the clipboard (a screenshot, an image copied in a browser or an image editor) pasted
into the chat composer with Ctrl+V (Command+V), Shift+Insert, the macOS menu bar's Edit > Paste
(the same key, sent to the focused field) or the field's right-click Paste becomes a pending
attachment of the draft, through the same upload as picked and dropped files. The paste's text, if
any, goes into the field as before; nothing is sent. What the Console checks and refuses is the
same on every platform.

- **What the app reads.** nsh reads the clipboard once, as the user pastes, and hands the field's `onPaste` the
  images with their bytes. Paste is enabled in the right-click menu for an image-only clipboard
  while the field listens to pastes (the composer does).
- **Linux.** GTK reads the clipboard's image as a texture and nsh hands it over as a PNG, whatever
  it was copied as; an image copied with text is delivered with it. The two items below are GPUI's
  (macOS and Windows).
- **Formats** (`patches/nsh-paste-images.patch`, `src/paste_image.rs` of the vendored crate). PNG,
  JPEG, WebP and GIF go as GPUI read them, typed after GPUI's format (upstream guessed from the
  bytes and called anything unknown, an SVG too, `image.png`). A BMP, TIFF or ICO is decoded and
  given as a PNG: a Windows screenshot is a device-independent bitmap, which GPUI makes a BMP, so
  without this the Snipping Tool's screenshots could not be pasted. Decoding is bounded (16384
  pixels a side, 256 MiB of pixels); an image past that, or one that does not decode, keeps its own
  type and the Console refuses it naming the formats it takes. The Console checks the delivered
  size, so a converted PNG over the 128 MiB upload budget is refused naming that limit. The
  conversion runs on the UI thread as the user pastes (a 4K screenshot takes a moment).
- **What GPUI does not deliver.** On macOS GPUI reads a clipboard's text first and
  its image only when there is no text (gpui-fast-macos `pasteboard.rs`): an image copied together
  with text (some browsers and office apps put both) pastes as its text alone, and no attachment
  is made. On Windows the clipboard's first text, image and file list are all read. GPUI reads
  the whole image into memory before nsh sees it, so its size cannot be bounded earlier.

## Pasting files and paths into the composer

A file manager's copy attaches its files, or makes its one directory the next message's workspace,
without asking and without putting their paths in. Text that is one whole absolute local path or
`file:` URL asks first (Upload file or Add workspace, or Insert text). `morph.file.paste` (feature
`filePaste`, `src/paste.rs`) takes readable regular files of this device and, asked with `directories`
(feature `pasteIntent`), directories that list: all of a paste's or none. It looks at each file again
when it is uploaded. What it does not take is an ordinary paste. A share or mapped network drive is
never asked. To hold a path's text meanwhile, the composer's field reports
its pastes (`pasteBehavior="report"`); `src/paste.rs` `goes_in_at_once` lets every other text in at
once, in the window (`nsh-paste-intent.patch`). That gate is in the patched GPUI backend only: on
Linux the host does not name `pasteIntent`, so a file manager's copy attaches its files (GTK
reads the copied file list) while a directory among them, and a path pasted as text, are not asked
about: the text goes in as any paste does.

## Installing an update

`docs/app.md` ("Installing an Update") has what the person sees and what the owner does with the
key. Here: how the shell does it.

**The check** (`src/update.rs`). `check` fetches the channel's `update.json` and, when a key is
compiled in, `update.json.sig` beside it, and verifies the signature over
`SIGNATURE_CONTEXT` + the manifest's exact bytes (`verify_manifest`, ed25519-dalek's
`verify_strict`). `install_block` then gives the first reason the app does not install the update
itself, in this order: `unsupported_os`, `no_key`, `unsigned`, `bad_signature`, `not_newer`,
`package_format`, `translocated`, `not_writable`, `not_downloaded`; none means `installable`. Both
are in the check's JSON after the fields of the Go result (`updatecheck.Result`), which does not
have them: the server installs nothing.

**The key** (`update-signing.pub`, `build.rs`). The file's one line (the 32-byte public key in
standard base64) reaches `src/update.rs` as the compile-time variable
`MISTERMORPH_UPDATE_SIGNING_PUB`. Absent or empty: no key, and every check answers `no_key`. A
file that is not a key stops the build. An absent file is not watched (Cargo takes a missing
watched path for a change and would run `nsh build` on every build), so after adding the file to
a tree that was built without it, touch `build.rs` or build clean.

**The install** (`src/update_install.rs`, `morph.desktop.installUpdate`). The handler installs
what this process's last check found installable (`Desktop::update`, a `Verified`: the cached
file and the signed manifest's checksum); the Console passes no path.

- `Package::running()` says what the app runs from: an AppImage (`$APPIMAGE`, and the executable
  inside `$APPDIR`, so an app merely started from an AppImage is not taken for one), a `.app`
  (`<X>.app/Contents/MacOS/<exe>`), or neither.
- `prepare` checks and stages beside the app. AppImage: the cached file is copied to
  `.mrmorph-update-<pid>-<time>.AppImage`, hashed as it is written, required to be an ELF file
  and to match the checksum, and made executable. macOS: the tarball is hashed, unpacked through
  the same open file into `.mrmorph-update-<pid>-<time>/new/` (an entry outside the folder stops
  it; AppleDouble `._*` files are left out), then: exactly one `.app`, the running app's
  `CFBundleIdentifier`, `codesign --verify --deep --strict`, the running app's Team ID
  (`codesign -d --verbose=4`; an ad hoc signature has none and is refused). `codesign` is behind
  the `CodeSign` trait for the tests.
- The backend is stopped, then `swap`: the AppImage is renamed over the old one; the old `.app`
  is renamed to `.mrmorph-update-<pid>-<time>.old`, the new one renamed into its place, and the
  old one renamed back if that fails.
- `Ui::Relaunch` on the main thread saves the window state, starts the new app (the AppImage
  without the AppImage runtime's variables, in its own process group; `/usr/bin/open -n` on
  macOS) and quits.

A failure before the swap leaves nothing beside the app and the backend running. A failed swap
(the backend is stopped by then) restarts the backend as `morph.desktop.restart` does. The log has
`desktop_update install…` lines for each. `clean_leftovers` removes `.mrmorph-update-*` beside
the app at start (`main.rs`), which is when the old `.app` goes.

## Linux: the GTK shell

`src/shell/gtk.rs` puts nsh's `AppView` (a GTK widget, `nsh-platform-linux`) in a
`gtk::ApplicationWindow`, with the "Starting", startup error and blocked views as GTK widgets
beside it in a `gtk::Stack`. The published crate is used as it is: no patch, no vendored copy.

- **Wayland and X11.** GTK picks the display: a native Wayland window under Wayland, an X11 one
  under X11. The application id and the program name are `com.mistermorph`, which the desktop
  entry names.
- **Web views.** A plugin's canvas is a web view inside the window, as on macOS and Windows.
  nsh opens WebKitGTK 6.0 with `dlopen` when the first page is shown, so the app builds and starts
  without it; where it is missing, the canvas says which package to install
  (`PluginCanvasView.tsx`). There is no companion window and no `morph-webview` program any more.
  Unlike on macOS and Windows, the canvas is not hidden beneath dialogs: GTK draws them over the
  page, and a page nsh has hidden (made 0x0) gets no more frames from WebKitGTK. At startup on
  Linux the shell sets `WEBKIT_DISABLE_DMABUF_RENDERER=1` unless `WEBKIT_DISABLE_DMABUF_RENDERER`
  is already set in the environment (pass `WEBKIT_DISABLE_DMABUF_RENDERER=0` to opt in to
  WebKitGTK's DMA-BUF renderer), avoiding blank white WebKitGTK surfaces under GTK 4's Vulkan
  renderer and Wayland compositors; `Launch::from_system()` snapshots the inherited environment
  first so the `morph` backend does not inherit that variable.
- **GTK 4.14 or later** is needed to build and to run. The packages bundle no GTK: WebKitGTK is
  the system's and is built against the system's GTK, so the app must run on that one too.
- **The window's place.** GTK 4 neither places a window nor says where it is (Wayland tells no
  app): the size is kept for the next launch, the position is the compositor's.
- **Not on Linux**, because only the patched GPUI backend has them (the host leaves the features
  out, `FEATURES` in `src/host.rs`, and the Console follows): holding a pasted path to ask about
  it (`pasteIntent`), and the app's JS VM in Settings › Runtime (`vmStats`). The scroll speed and
  touchpad patches are GPUI's too: on Linux scrolling is GTK's own.

## Patches to nsh-platform-gpui

macOS and Windows only: Linux builds no GPUI (the `nsh-wayland-touchpad` patch and the Wayland half
of `nsh-scroll-speed` are therefore no longer built anywhere, and go when the patches are next
regenerated).

`vendor/nsh-platform-gpui` is nsh-platform-gpui 0.10.1 with the patches in `patches/` applied, wired
in through `[patch.crates-io]` in Cargo.toml. Which of them have gone to nsh, and the pull requests
that carry them: [docs/arch/trace-upstream.md](../../docs/arch/trace-upstream.md). Drop the vendored copy once nsh or GPUI Fast ship
these. To rebuild it: copy the crate from the cargo registry to `crates/gpui/nsh-platform-gpui` in a
scratch git repo, `git apply` each patch in order, and copy the result back. The order: `nsh-wayland-touchpad`,
`nsh-gpui-masks`, `nsh-scroll-speed`, `nsh-paste-images`, `nsh-paste-paths`, `nsh-paste-intent`,
`nsh-perf-monitor`.

`Cargo.lock` keeps every gpui-fast crate at 0.1.23, the version nsh 0.10.1's own lock has. It uses
`std::mem::DropGuard`, which Rust has from 1.100: `rust-toolchain.toml` names 1.100.0 for it.
`cargo update` moves the crates; `cargo update -p <crate> --precise 0.1.23` puts each back.

- `nsh-wayland-touchpad.patch`: GPUI's Wayland client multiplies touchpad scroll amounts by 3 and
  reports a finger lift as an empty move, so without it scrolling runs about three times too far
  and never glides. The patch divides the amount back and treats the empty move as the lift, so
  nsh's own momentum runs. It was found and tested by hand in the inua System Monitor spike; on
  X11 the divide has not been checked. gpui-fast-linux 0.1.23 (the version nsh 0.10.1 locks, and
  `Cargo.lock` here) still multiplies by 3.
- `nsh-gpui-masks.patch`: GPUI has no alpha masks, so upstream ignores `maskImage` and the
  console's fade truncation and scroll-edge fades did not show on the desktop. The patch keeps the
  linear masks of the views being drawn and fades each glyph by the mask's alpha at its middle
  (fills, images and canvases are drawn as they are). (Its other half, repeating gradients drawn
  at the view's own size up to 4096 pixels a side, is in nsh 0.5.0 and was dropped from it.)
- `nsh-scroll-speed.patch`: real wheel and touchpad scrolls
  move twice the system's amount (`SCROLL_GAIN` in `src/events.rs`): a wheel notch scrolls 96
  points instead of 48, close to browsers on Windows, and a touchpad gesture and the glide after
  it go twice as far. The gain is applied once, where GPUI's deltas become nsh's; direction,
  empty moves (the Wayland finger lift), edges and momentum work as before. macOS keeps its
  own accelerated amounts. Ctrl + wheel keeps the system's amounts so pinch-zooming keeps its
  pace (and a Ctrl + wheel scroll with nothing to zoom moves at that pace too). The scrolls
  nsh's test agent sends (`src/agent.rs`) are not scaled.

- `nsh-paste-images.patch`: a pasted clipboard image is typed after the format GPUI read it as,
  and a BMP, TIFF or ICO is converted to PNG within decode limits (`src/paste_image.rs`; see
  "Pasting images into the composer"). Its tests also run with the app's `cargo test`
  (`tests/paste_image.rs` includes the module).
- `nsh-paste-paths.patch`: the `file:` URL of a file copied in a file manager names exactly that file
  (`src/paste_paths.rs`): upstream made every `\` a `/`, so on macOS the URL of `a\b` named the file
  `b` of the folder `a`. A Unix path's bytes are percent-encoded as they are; on Windows only a
  drive's path has a URL. A path without one (a share, a relative path) is said as `file:`, which
  names nothing, so the Console takes none of that copy. Applied after `nsh-paste-images.patch`; its
  tests run with the app's `cargo test` too (`src/paste.rs` includes the module). Drops
  (`file_drop.rs`) and `Clipboard.readFiles` (`system.rs`) still use nsh's own conversion.

- `nsh-paste-intent.patch`: `insertText` puts text into an input in place of its selection, as the
  user's edit and one step of its undo (upstream only warns on GPUI), and an app can let some pastes
  of a field that only reports them go in at once (`set_paste_gate`, `src/paste_gate.rs`): its script
  hears such a paste marked, and what is typed right after it comes after it, as with any paste.
  Applied after `nsh-paste-paths.patch`; its test is a GPUI window test of the crate (`tests.rs`).
- `nsh-perf-monitor.patch`: `AppView::set_perf_monitor` installs the embedding app's own
  `PerfMonitor` in the running app's engine. Upstream installs one only for its frame statistics
  and keeps no handle to it, so the app could not read what the engine samples after its idle
  collections (the JS heap and objects, the live nodes): Settings › Status shows them, against
  the VM's limits, while it is open (`morph.vm`, `src/host.rs`). The frame statistics
  (`--fps`, `NSH_FPS=1`) measure into the app's monitor while it is installed, so neither stops the
  other; the monitor goes with the app it was installed in. Applied last; its test is a GPUI window
  test of the crate (`tests.rs`).

`nsh-selection-copy.patch` (the copy keys copying a selected chat bubble's text while the composer
had the focus) was dropped with nsh 0.5.1, which solves it its own way: selecting page text with
the mouse (a drag, a double or triple click) takes the keyboard from the focused field, as in
browsers, so the copy keys reach the selection.

## Packaging

The app is two executables side by side, `MrMorph` and `morph`; there is no WebKitGTK. The
scripts in `packaging/` take both (`DESKTOP_BIN`, `BACKEND_BIN`, `VERSION`, `ARCH`) and are what
the release workflows run:

| Script | Makes |
| --- | --- |
| `package-darwin.sh` | `MrMorph.app` (bundle id `com.mistermorph`, which notifications are shown under), signed and notarized when the Apple settings are given, in a DMG; the tarball holds the `.app`, and is what the app installs an update from |
| `package-linux-appimage.sh` | An AppImage that bundles no shared library (GTK 4, WebKitGTK and the Vulkan loader and driver are the host's); the tarball holds the AppDir. The AppImage is what the app installs an update from |
| `package-linux-deb.sh` | A `.deb` installing both into `/opt/mistermorph`, the icon theme and a desktop entry |

Linux runtime libraries: GTK 4.14 or later with what it depends on (`libgtk-4-1`; pango, cairo,
graphene, glib, harfbuzz, fontconfig), WebKitGTK 6.0 for plugin canvases (`libwebkitgtk-6.0-4`,
optional) and a Vulkan loader and driver for shaders (`libvulkan1` plus `mesa-vulkan-drivers` or
the vendor's). The `.deb` depends on the first and recommends the rest. The desktop entry is named after the window's app id, `com.mistermorph`, and says so
in `StartupWMClass`: Wayland compositors match the window to the entry, and its icon, by it. In
the AppImage the backend is found in `$APPDIR/usr/bin` and starts with the AppImage loader
variables removed.

Windows ships `MrMorph.exe` and `morph.exe` in a zip (`.github/workflows/windows-signing.yml`
signs them); `build.rs` embeds `packaging/icons/windows/appicon.ico` in `MrMorph.exe`.

The icons in `packaging/icons` and `packaging/appicon.png` are made by
`design/brand/generator/platforms.py`.

CI installs what the build needs (`libgtk-4-dev` on Linux, Node, nsh at the version the crates
pin, a Rust cache) with `.github/actions/setup-desktop-build`; bump its `nsh-version` together with
the `nsh-*` versions in `Cargo.toml`.

## macOS and Windows

The code is written for both (GPUI, notify-rust, `dirs` and the process handling are
cross-platform; Windows starts the backend with `CREATE_NO_WINDOW` and builds as a GUI-subsystem
executable in release) but was built and run only on Linux, where the shell is now GTK's: the GPUI
shell (`src/shell/gpui.rs`) is no longer compiled on a developer's Linux machine at all, so the
macOS and Windows builds from CI (`.github/workflows/build_app.yaml`) are its only check. Not
verified there:

- that it compiles and the window opens (Metal on macOS, DirectX on Windows);
- notifications: notify-rust shows them; Windows sends `morph.notify.press` for a press on the
  toast's body (`wait_for_response`, written from notify-rust's source but never run: toasts go
  out under PowerShell's app ID, and whether the press still arrives once the toast has gone to
  the Action Center is unknown); macOS sends none (waiting for it would send the notification
  twice on NSUserNotificationCenter), and "granted" is assumed on both;
- macOS: that the signed and notarized bundle from `packaging/package-darwin.sh` launches and
  shows notifications;
- dropping files and folders on the composer: the drop's reading and handling are covered by
  tests (`src/files.rs`, `web/console-nsh/tests/chat-file-drop.test.tsx`, and the runtime's own
  window test of which view hears a drop), but no drag from a real file manager was made on any
  system, Linux included (X11 and Wayland): the ring while dragging, the Windows paths and macOS's
  folder permission prompt are unverified;
- Windows: a backend left running if the app is killed (no job object yet; Linux uses
  `PR_SET_PDEATHSIG`), and the icon `build.rs` embeds.
