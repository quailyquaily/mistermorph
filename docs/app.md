# Desktop and Mobile Apps

MisterMorph ships a native desktop app (`MrMorph`) that manages a bundled Console backend and renders the Console UI natively, alongside an Android client app.

## Quick Start (Desktop)

1. Download the package for your platform from the [release list](https://mistermorph.com/releases/) (GitHub Releases retains the latest 10 releases):
   - **macOS (`arm64`):** `MrMorph-darwin-arm64.dmg`
   - **Linux (`amd64`):** `MrMorph-linux-amd64.AppImage` or `MrMorph-linux-amd64.deb`
   - **Windows (`amd64`):** `MrMorph-windows-amd64.zip`
2. Open `MrMorph` and complete first-run setup.
3. Use the Console directly—no separate `morph console serve` command is required.

## Desktop Architecture

The desktop shell (`desktop/nsh`) is a Rust application that renders the `nsh` Console (`web/console-nsh`) natively using **GTK 4** on Linux and **[GPUI](https://www.gpui.rs)** on macOS and Windows. The Console itself is not a web page; only plugin Canvas views run inside an embedded web view.

- **Native shell:** Owns the OS window, executes the Console TSX app on `nsh`, supervises backend startup/restart, and exposes `morph.*` host functions (file dialogs, notifications, update checks). See `desktop/nsh/README.md` for host contract details.
- **Bundled backend:** Spawns the sibling `morph` binary running `console serve` on a random loopback port (`127.0.0.1:<random>`, base path `/`). The shell embeds the UI assets, so the child backend serves only the HTTP API.

```text
+--------------------------------------------------------------+
| Desktop App Process (MrMorph: GTK 4 on Linux, GPUI elsewhere)|
|                                                              |
|  +----------------------+        +------------------------+  |
|  | Console (nsh, TSX)   | -----> | Backend manager        |  |
|  | drawn natively       |  HTTP  | start/stop/health      |  |
|  +----------------------+        +------------------------+  |
|             |                              |                 |
|             | morph.* host calls           |                 |
|             v                              |                 |
|  +----------------------+                  |                 |
|  | Host (files, notify, |                  |                 |
|  | update, restart)     |                  |                 |
|  +----------------------+                  |                 |
+--------------------------------------------|-----------------+
                                             |
                                             | spawn
                                             v
                         +---------------------------------------+
                         | Child: bundled backend `console serve` |
                         | listen: 127.0.0.1:<random>            |
                         | base path: /                          |
                         +---------------------------------------+
```

## Startup, Server Selection, and Sessions

### Local Startup and First-Run Setup

When connecting to the local core, startup runs through:

1. Resolve the bundled backend binary path and reserve a random loopback port.
2. Spawn `console serve` and poll `GET /health` every `350 ms` for up to `25 s`.
3. Open the Console once healthy, or display the startup error view (**Restart**, **Open Log**, **Copy Diagnostics**, **Quit**).

On an unconfigured local core, the backend starts without a password, routes to `/setup` so you can save agent settings and persona (`identity`/`soul`), and asks the shell to restart the backend on a fresh loopback port and reload the Console.

### First Launch: Local Core vs. Remote Server

On a brand-new installation, the shell asks where to connect before spawning any backend (`/connection-choice`, `pages/login/ConnectionChoicePage.tsx`), presenting **This computer** and **Remote server**:

- **When the prompt appears:** Decided in `main.rs` (`src/connection.rs`) before opening the window—only when the saved proxy does not block startup, no remote server is saved, no local choice is saved, and no local installation exists (`--config`, `~/.morph/config.yaml`, `~/.morph/config.yaml.imported`, or `agent.db` in `MISTER_MORPH_FILE_STATE_DIR` / `~/.morph`). The shell passes `firstLaunchConnection: true` with an empty `origin` and `/connection-choice` in boot data.
- **Choosing "This computer":** Calls `morph.desktop.useLocal`. The shell persists `mistermorph_desktop_connection_v1 = local`, starts the bundled backend, reloads the Console, and proceeds into `/setup` (or shows the startup error view if the backend fails; the choice remains saved for future launches).
- **Choosing "Remote server":** Opens the login page with the server dialog focused on the remote address without starting a local backend. Nothing is persisted until an address passes reachability verification and is saved (`mistermorph_console_server_v1`). Until then, a **Back** button returns to the connection choice screen.

### Switching Between Local Core and Remote Server

From the login page's **Server** row (**This computer** by default), **Change server** switches targets (exposed on hosts declaring the `remoteServer` capability):

- **Remote server:** Enter any `morph console serve` URL (such as `192.168.1.20:9080` or `https://morph.example.com/console`). Saving verifies `GET <address>/api/auth/config`, stores the address under `mistermorph_console_server_v1` (shared with the mobile app), and logs out of the previous server. On future launches while set, the shell skips starting the local backend (`Desktop::remote_server`, `Ui::OpenRemote`) and runs update checks from launch settings.
- **Remote mode boundaries:** Settings restart sends `POST /system/restart` to the remote server instead of restarting a local child process, and local machine directories are never offered to remote agents (no folder picker, drag-and-drop, or pasted directory workspaces).
- **Returning to "This computer":** Clears `mistermorph_console_server_v1`. If the local backend is already running in this session, the Console switches immediately; otherwise it calls `morph.desktop.useLocal` to spawn the backend and reload.

### Session Renewal and Logging Out

- **Session renewal:** Active interaction in the desktop and mobile apps renews the Console session (`console.session_ttl`, default 7 days) via `POST /api/auth/renew` without rotating the bearer token. Background update checks, Android background notification polling, and idle notification WebSockets do not extend inactivity expiry.
- **Logout hold:** Clicking **Log out** keeps the Console on the login screen (`mistermorph_console_logged_out_v1` in `lib/stores/authStore.js`), even across app restarts and even when the server has no password (which would otherwise auto-login). Submitting **Log in** with an empty password logs back in and clears the hold.

## CLI Flags, Proxy, and Update Configuration

### Desktop CLI Flags and `auto_update`

- `--config <path>` — forwarded to the child `console serve` process (without `--config`, config lives in `agent.db`).
- `--check-update` — checks the desktop release manifest, prints JSON (downloading the package into cache if `auto_update.enabled` is true), and exits.

```yaml
auto_update:
  enabled: true
  # Optional: community or pro. Defaults to the channel this build came from.
  channel: community
```

When `auto_update.enabled` is `true`, startup checks `https://downloads.mistermorph.com/<channel>/latest/update.json` and downloads any newer package into the user cache, verifying its SHA-256 against the manifest. Without `--config`, the shell reads `auto_update` from the backend once running (after Console login if password-protected). Background checks only download—nothing is installed automatically on startup or quit (see [Installing an Update](#installing-an-update)).

### Network Proxy

Configure the desktop app's proxy under **Settings -> General -> Network proxy** (changes take effect after quitting and reopening the app; full contract in `desktop/nsh/README.md`):

- **Modes:** **System default** (inherits proxy environment variables from app launch, plus macOS system fallback in the Go backend) or an **Explicit HTTP / SOCKS5 proxy** with optional username and password (password stored in the OS credential store).
- **Routed through an explicit proxy:** Agent HTTP, SSE, and WebSocket traffic (LLM providers, channels, `web_search`, HTTP MCP servers, updates, skill installs, sign-ins), desktop update checks/downloads, and Console skill previews and remote images.
- **Blocked by default (`url_fetch`):** Under default Guard settings (`guard.network.url_fetch.deny_private_ips: true`), `url_fetch` refuses hostname targets when an explicit proxy is required. To allow hostname fetches through the proxy, set `guard.network.url_fetch.deny_private_ips: false`, keep `guard.network.url_fetch.allow_proxy: true` (default), and set `allow.allow_proxy: true` on any auth profile used. See [security.md](security.md) for the SSRF trade-offs.
- **Not routed through the proxy:** Subprocesses (`bash`/`powershell`) and coder CLIs (unless proxy env vars are explicitly added to `tools.bash.injected_env_vars`), links opened in the system browser, and `localhost` traffic. (MCP `stdio` servers inherit the proxy env vars; honoring them depends on each server.)
- **Credential exposure & fail-closed startup:** When a proxy password is set, the full proxy URL (including password) is passed in the child backend's environment, which same-user processes can read. If the saved proxy configuration or keyring password cannot be loaded at launch, the app refuses to connect directly and offers **Switch to System default and quit**.

## Building and Packaging Desktop

### Local Build Requirements

Requires **Rust** (via `rustup`, pinned by `desktop/nsh/rust-toolchain.toml`), **[nsh 0.10.1](https://nsh.dev/docs/installation)**, **Node**, and **Go**.

On Linux (GTK 4.14+, e.g. Ubuntu 24.04+ or Debian 13+), install GTK 4 build headers, plus WebKitGTK 6.0 (`libwebkitgtk-6.0-4`) at runtime for plugin canvases:

```bash
sudo apt-get install -y libgtk-4-dev libzstd-dev
```

Build both `MrMorph` and the embedded-Console `morph` backend into `./bin`:

```bash
./scripts/build-desktop.sh --release   # produces ./bin/MrMorph and ./bin/morph
./bin/MrMorph
```

Omit `--release` for a debug shell build. For faster iteration without embedding the web Console into `morph`, use `desktop/nsh/build.sh` (outputs to `bin/desktop-nsh/`) or `make -C desktop/nsh run`.

### Release Packaging and Signing

Tagged releases publish:

- **macOS (`arm64`):** `MrMorph-darwin-arm64.dmg`
- **Linux (`amd64`):** `MrMorph-linux-amd64.AppImage`, `MrMorph-linux-amd64.deb`, `MrMorph-linux-amd64.tar.gz`
- **Windows (`amd64`):** `MrMorph-windows-amd64.zip`

Packaging details (`desktop/nsh/packaging/`):

- Every bundle ships a sibling `morph` backend built with `CGO_ENABLED=0` (keep `CGO_ENABLED=0` unless updating packaging across targets).
- The Linux `.deb` installs under `/opt/mistermorph`, places the desktop entry in `/usr/share/applications`, and installs icons under the `hicolor` theme and `/usr/share/pixmaps`.
- CI installs pinned build tools (`nsh v0.10.1`) via `.github/actions/setup-desktop-build`; `build_app.yaml` builds Linux, macOS, and Windows packages on manual workflow dispatch (**Build Desktop App**) or non-release tags.
- Tagged macOS releases import the Apple **Developer ID Application** certificate into a temporary GitHub Actions keychain, sign the `.app` bundle and `.dmg`, notarize via `notarytool`, staple the ticket to both `.dmg` and `.app`, and upload the assets.

## Android App

The Console also compiles as a native Android client (`web/console-nsh/scripts/build-android.sh`).

### Connection, Navigation, and Login Diagnostics

- **Client-only connection:** On first launch, enter the address of a running `morph console serve` (for example `192.168.1.5:9080` or an `https://` URL). The app verifies connectivity and logs in like the web Console (plain `http://` works with the standard insecure-connection banner).
- **Back navigation & insets:** Android Back (button or edge gesture) closes any open dialog/menu first, then follows the screen's back arrow (open topic -> topic list, settings section -> settings root, Logs -> Settings), even if the app cold-started on that screen. Top-level bottom-navigation tabs without a back arrow (Topics, Contacts, TODO, etc.) exit the app on Back regardless of prior tab history. Layouts respect status-bar and navigation-bar insets in portrait and landscape.
- **Typed login diagnostics:** Connection or server errors appear beneath the **server address** field with a concise title, remediation line, and collapsible **Show details** (the password field is highlighted only for missing or rejected passwords). Classification relies strictly on response status or native one-shot probe exception types (`morph.net.diagnose`: `dns`, `timeout`, `refused`, `tls`), never error message substrings (builds without the Java host or on iOS report a generic unreachable message). Typed passwords remain in place across failed connection attempts.
- **Trust this device (Android):** On Android 11 or later with a screen lock, the login page offers to trust the phone. A trusted phone logs in with its screen lock (fingerprint, face, or PIN) instead of the Console password, by a key that stays in the Android Keystore (`morph.trust.*`). The trust lasts 90 days and ends when the phone logs out, is logged out from **Settings → Console → Devices**, or the password changes; the password field remains the fallback.
- **Share to Morph (Android):** Morph is in the system share sheet for one or several files of any type, and for text and links (a browser's page, a selection, a file's caption). The shared files open in a composer with an editable message, uploading as picked files do, and shared text goes into that message: a **new topic** in Topics mode, **Solo's own conversation** in Solo mode (no work thread is started), whatever conversation was open. Nothing is sent until **Send**; removing the attachments cancels the share. The files are copied into the app's private storage first (no storage permission is asked for), wait there through setup, login or a restart for up to three days, and are deleted once sent or removed. A file over 128 MiB, or one the sharing app no longer lets Morph read, is listed with the reason and holds Send until removed. Shared text fills an empty draft and is added after a draft's own words, never replacing them; a page comes as its title on one line and its address on the next. A link is kept as plain text: Morph does not open or preview it. Text over 64 KiB is cut there. A share of text or a link alone attaches nothing and makes no topic: it waits in the draft like typed words (and, like them, is not kept if the app is ended before **Send**). A share with neither files nor text is declined with a notice. A share made while the app was connected to another server, or with Solo chosen on an agent that has none, asks before attaching. The Console offers all of this wherever the app's native part answers the `morph.share.*` host contract (checked once at start, not by platform), and looks for waiting shares at start, when the native part announces one, and each time the app returns to the foreground. Only the Android app has such a native part today. The iOS app is not a share target yet.

### Voice Input, Scrolling, Notifications, Files, and Keyboard

- **Voice input:** The composer microphone button appears when `llm.routes.transcription` is ready (`GET /voice/transcribe`). Implemented in the app's Java host (`web/console-nsh/android/src`), tapping records AAC audio to a temporary `.m4a` cache file; tapping again uploads to `/voice/transcribe` and appends text to the draft without auto-sending. Microphone permission is requested on first tap (and explained with a Settings prompt if permanently denied). Leaving the app, switching topics/agents, sending, or discarding stops recording/transcription and deletes the `.m4a` file.
- **Horizontal scrolling & image paste:** Wide chat tables/code blocks scroll horizontally and the Jobs graph scrolls two-dimensionally (handled natively by `nsh` 0.8.0+ nested scroll views). The build patches one `nsh` `0.10.1` Java class (`InputBox`, version-checked at build time) so pasting images into the composer works within Console size limits.
- **Task notifications:** Controlled under **Settings -> System -> Topic task notifications** (requests Android 13+ notification permission only from that toggle; older Android versions allow notifications by default). Backgrounded topic completions or failures post a notification showing only the topic name and status (no message body; TODO runs never notify); tapping opens the topic (or main chat if deleted).
- **File downloads (Storage Access Framework):** Downloading an agent file, workspace file, artifact, or log export opens Android's system "Save to" picker without requiring storage permissions, streams the authenticated download from the Console server (session sent only to the Console server's origin, following no redirects), disables the button while writing, and marks a checkmark on completion. Canceling the picker is a silent no-op; failed downloads delete the partial document and surface the error for retry. (APKs without the Java host, devices without a document picker, and iOS do not support file saving yet.)
- **Hardware keyboard shortcuts:** Enabled automatically only while a physical keyboard is attached (`morph.keyboard.state` / `morph.keyboard.changed` from Android input devices; off otherwise). See [Keyboard shortcuts](console/keyboard-shortcuts.md#where-shortcuts-are-on).
- **Current Android limitations:** Attaching non-image files, opt-in TODO item system notifications, and changing profile images are not supported yet.

### Building and Releasing Android

Requirements: **nsh 0.10.1** on `PATH` (auto-installs its Android component and `nsh.aar`), **Node**, **JDK** (`javac`, respects `JAVA_HOME`), and **Android SDK** (`ANDROID_HOME` with `platforms;android-35`, `platforms;android-36`, and build-tools; no NDK or Gradle required).

```bash
# Debug APK -> web/console-nsh/dist-android/MrMorph.apk
web/console-nsh/scripts/build-android.sh

# Build for x86_64 emulator, install, and launch
web/console-nsh/scripts/build-android.sh --abi x86_64 --run

# Signed release APK
NSH_KEYSTORE_PASSWORD=… web/console-nsh/scripts/build-android.sh --keystore release.keystore --key-alias morph

# Run native Java host unit tests (requires JDK only)
web/console-nsh/scripts/android-host.sh test
```

Tagged GitHub releases publish `MrMorph-android.apk` only when `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, and `ANDROID_KEY_ALIAS` secrets are configured (releases are never signed with ephemeral runner debug keys so Android upgrades succeed). For Google Play App Bundles (`--format aab --store play`), see [Android Release](release/android_release.md).

## Shell and Server Versions

**Settings -> System -> Updates** lists two independent version rows—neither ever substitutes for the other, and unreadable versions display as `Unknown`:

- **Shell version:** The installed client app hosting the Console (`lib/platform.ts` `shellInfo()`). Reported on desktop via `desktopVersion` (`MISTERMORPH_DESKTOP_VERSION` at build time, else `dev`), and on Android via `morph.shell.info` (package version name/code from `VERSION`, plus `store: "play"` for `--store play` / `--format aab` builds or Play Store installs). Hidden in web browsers.
- **Server version:** The connected Console server's `current_version` from `GET /settings/auto-update` (reset on every server switch so stale results never carry over).

### Update Check Behavior

- **Check for updates:** Runs available checks concurrently against the Community feed (`channel=community`, regardless of stored server channel, without mutating settings). Each row reports its own status or error independently. Release notes appear below both rows (deduplicated under a combined heading when both find the same release notes). Download links stay under their respective component and never auto-install or auto-restart.
- **Automatic updates toggle:** Shown **only in the desktop app** ("Download new versions in the background when the app starts."), which reads `auto_update` from the server. Browsers and phone apps omit the toggle while keeping version checks, release notes, and manual downloads.

| Environment | Shell check | Server check |
| --- | --- | --- |
| Desktop app | `morph.desktop.checkUpdate` against release manifest + machine package download (or **Restart to update**) | `POST /settings/auto-update/check` (no local device download) |
| Android app (APK) | `POST /settings/auto-update/check?download_os=android` compared against installed version + manual APK download | `POST /settings/auto-update/check` (no local device download) |
| Android app (Google Play) | Disabled ("Google Play updates this app."; no APK check or link per Play policy) | `POST /settings/auto-update/check` (no local device download) |
| iOS app | Unavailable (unpublished; shows `Unknown` unless host implements `morph.shell.info`) | `POST /settings/auto-update/check` (no local device download) |
| Web browser | Hidden (no shell) | `POST /settings/auto-update/check` with `download_os` & `download_arch` download link |

If a shell's version is `Unknown` (Android without Java host, iOS) or a desktop host lacks `checkUpdate`, the Shell row reports that checking is unavailable rather than copying the server's result.

## Installing an Update

On **Linux (AppImage)** and **macOS (`MrMorph.app`)**, pressing **Restart to update** in **Settings -> System -> Updates** replaces the running app in place after a confirmation prompt (replacing the download link in the Shell row whenever `morph.desktop.checkUpdate` returns `installable: true`). If installation fails, the error is shown in the card, the running app remains intact, and the manual download link returns.

### Signature and Eligibility Verification

Every release publishes `update.json` alongside a detached Ed25519 signature (`<channel>/releases/<tag>/update.json.sig` and `<channel>/latest/update.json.sig`), signed over the prefix `"mistermorph update manifest v1\n"` concatenated with the exact `update.json` bytes (encoded in standard base64).

Self-installation is offered only when **all** of the following pass:

1. A public key is compiled into the binary (`desktop/nsh/update-signing.pub`).
2. `update.json.sig` verifies against that public key.
3. The downloaded archive matches the signed manifest's SHA-256 (verified on download and re-verified before installation).
4. The target version is strictly newer than the running shell (or belongs to a different channel).
5. The running binary is an updatable package format in a writable, non-translocated location.

When ineligible, `installable` is `false`, the manual download link is shown, and `install_reason` explains why:

| `install_reason` | Meaning |
| --- | --- |
| `unsupported_os` | Platform does not support self-install yet (Windows keeps the download link). |
| `no_key` | Build was compiled without `desktop/nsh/update-signing.pub`. |
| `unsigned` | Release lacks `update.json.sig` or it could not be fetched. |
| `bad_signature` | `update.json.sig` failed verification against the compiled public key. |
| `not_newer` | Already up to date, or running a `dev` build. |
| `package_format` | Not running from a Linux AppImage or macOS `.app`, or manifest lacks that format. |
| `translocated` | macOS App Translocation is active (opened from Downloads); move `MrMorph.app` to Applications first. |
| `not_writable` | Current user lacks write permission to the app's parent directory. |
| `not_downloaded` | Background download has not run (`auto_update.enabled` is off). |

### Package Self-Install Mechanics

| Package format | Self-install behavior |
| --- | --- |
| Linux `AppImage` | **Supported.** Writes the new file beside the active AppImage, marks it executable, atomically renames it over the active file, launches the new binary, and quits (parent directory must be writable). |
| Linux `.deb` (`/opt/mistermorph`, root-owned) | **Manual link only.** Install the new `.deb` via package manager. |
| Linux `.tar.gz` | **Manual link only.** |
| macOS `MrMorph.app` | **Supported.** Extracts the manifest's `.tar.gz` beside the app; verifies it contains a single `.app` with the matching bundle ID, passes `codesign --verify --deep --strict`, and shares the running app's Apple **Team ID** (ad hoc builds have no Team ID and are never replaced). Moves the old `.app` aside, moves the new `.app` into place (rolling back on failure), launches via `open -n`, and quits. Blocked if translocated or non-writable. |
| Windows `.zip` | **Manual link only** (planned for a future release). |

The manifest points to the self-installable artifact per platform (`linux-amd64` AppImage, macOS `.app` tarball), matching the Console download card. Before swapping files—and only after all checks pass—the shell cleanly stops the child backend. Leftover temporary `.mrmorph-update-*` files or backup `.app` bundles are cleaned up on the next launch.

### Managing the Signing Key

- **CI signing secret (`UPDATE_SIGNING_KEY`):** Single-line standard-base64 32-byte Ed25519 seed. `scripts/release-publish-metadata.sh` invokes `scripts/release-update-manifest` to generate and upload `update.json.sig` before `update.json`. If `UPDATE_SIGNING_KEY` is unset, manifests publish unsigned with a log notice and apps fall back to manual download links.
- **Compiled public key (`desktop/nsh/update-signing.pub`):** Single-line standard-base64 32-byte Ed25519 public key embedded by `desktop/nsh/build.rs`. An empty/missing file produces a `no_key` build; malformed contents fail the build. Rotating keys causes older binaries to reject newer releases with `bad_signature` (falling back to the download link), so rotate only when necessary.

Generate a key pair or verify a live release manifest:

```bash
# Generate key pair: prints public key for desktop/nsh/update-signing.pub and writes 0600 seed file
go run ./scripts/release-update-sign keygen -secret-out update-signing.key

# Verify published manifest against update.json.sig and desktop/nsh/update-signing.pub
curl -fsSLO https://downloads.mistermorph.com/community/latest/update.json
curl -fsSLO https://downloads.mistermorph.com/community/latest/update.json.sig
go run ./scripts/release-update-sign verify -file update.json
```

## Known Gaps

- End-to-end self-update against a production signed release has so far been exercised in temp-directory harnesses (with `codesign` behind a test seam).
- Local macOS test builds may use ad hoc signing and require bypassing Gatekeeper on first launch.
- Windows currently distributes a `.zip` archive rather than an installer or self-updater.
- The native shell has primarily been runtime-tested on Linux; macOS and Windows GPUI builds are newer (see `desktop/nsh/README.md` for unverified areas).
- The desktop shell orchestrates the `morph` CLI backend as a child process rather than linking an in-process Go module.
