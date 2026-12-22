# Desktop App

Mister Morph includes a desktop App that runs the Console backend and draws the Console natively.

## User Quick Start

Download a release asset from the [release list](https://mistermorph.com/releases/) (GitHub Releases keeps the latest 10):

- macOS `arm64`: `MrMorph-darwin-arm64.dmg`
- Linux `amd64`: `MrMorph-linux-amd64.AppImage` or `MrMorph-linux-amd64.deb`
- Windows `amd64`: `MrMorph-windows-amd64.zip`

Then:

1. open the App
2. finish setup
3. use the local Console

You do not need to run `morph console serve`.

## Current Shape

The desktop code lives in `desktop/nsh`: a Rust shell that draws the nsh Console
(`web/console-nsh`) natively, on GTK 4 on Linux and on [GPUI](https://www.gpui.rs) on macOS and
Windows. The Console is not a web page; a plugin's canvas is a web view inside the window.

- the shell owns the native window and runs the Console's TSX app with nsh
- a child process runs the bundled backend with `console serve`
- the Console talks to that child process over HTTP on the loopback interface

The shell handles the window, the backend's lifecycle and restart, and the Console's host
functions (files, notifications, update checks). `desktop/nsh/README.md` has the details.

## Architecture

```text
+--------------------------------------------------------------+
| Desktop App Process (MrMorph: GTK on Linux, GPUI elsewhere)  |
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

## Startup and Restart

Startup sequence:

```text
desktop main
  -> resolve backend binary path
  -> reserve random loopback port
  -> spawn child: bundled backend console serve
  -> poll GET /health until ready (every 350 ms, up to 25 s)
  -> show the Console, or the startup error view if the backend did not start
```

First run:

```text
incomplete config
  -> console backend starts without login (no password set)
  -> Console routes to /setup
  -> user saves agent settings + identity/soul
  -> Console asks the shell to restart the backend
```

A restart stops the backend, starts it again on a new port and reloads the Console. The
startup error view offers Restart, Open Log, Copy Diagnostics and Quit.

### A remote server instead of the local core

The login page's **Server** row shows **This computer** while the Console uses the bundled
backend (the local core). **Change server** opens a dialog with two tabs:

- **This computer**: the local core.
- **Remote server**: the address of a `morph console serve` running elsewhere, typed as on the phone
  (`192.168.1.20:9080`, `https://morph.example.com/console`). Save checks that a console answers
  there (`GET <address>/api/auth/config`), then saves it and logs out of the previous server.

The address is a saved value (`mistermorph_console_server_v1`, the phone app's key). While it is
set, the shell starts no backend: it opens the Console at once on the remote server
(`Desktop::remote_server`, `Ui::OpenRemote`), and the update check uses the launch's settings, since
no local backend can be read. Choosing **This computer** again forgets the address. If the local core
already runs in this session, the Console switches to it at once; otherwise the Console calls
`morph.desktop.useLocal`, and the shell starts the backend and reloads the Console, as a restart does.

### The first launch: local core or remote server

A fresh installation asks where to connect before anything starts. The shell starts no backend and
opens the Console on a page with two cards, **This computer** and **Remote server**, and **Next**
(`/connection-choice`, `pages/login/ConnectionChoicePage.tsx`):

- **This computer**: the Console calls `morph.desktop.useLocal`. The shell saves the choice
  (`mistermorph_desktop_connection_v1` = `local`), starts the backend and reloads the Console on it,
  and the automatic login leads into Setup as on any first run. If the backend does not start, the
  startup error view shows; the choice stays saved, so the next launch starts the local core again.
- **Remote server**: the Console goes to the login page with the server dialog open on the address.
  No backend is started and nothing is saved until an address was checked and saved
  (`mistermorph_console_server_v1`, as above). Until then the login page has a **Back** button to the
  choice, so an address that does not answer never leaves the user without a way on.

A launch asks only when all of this holds (`src/connection.rs`, decided in `main.rs` before the
window opens): the saved proxy does not block the start, no remote server is saved, no local choice
is saved, and there is no local installation. A local installation is known by the config file the
launch resolved (`--config`, or `~/.morph/config.yaml`), by `~/.morph/config.yaml.imported`, or by
`agent.db` in the state folder (`MISTER_MORPH_FILE_STATE_DIR`, else `~/.morph`). Every other launch
goes on as before, and the server is still changed from the login page's **Change server**.

The shell tells the Console of such a launch in its boot data (`firstLaunchConnection: true`, with
an empty `origin` and `/connection-choice` as the location); the page shows only then.

On a remote server the Console treats the server as any other remote one:

- Settings' restart asks that server (`POST /system/restart`), not the shell.
- Folders of this computer are never offered to its agents: no folder picker, and no dropped or
  pasted directories as workspaces.

The host offers this as the `remoteServer` feature; a host without it shows its own address and no
choice.

### Logging out

Active use in the desktop and phone apps renews the Console session (`console.session_ttl`, 7 days
of inactivity by default) via `POST /api/auth/renew`, keeping the same bearer token; background
update checks, Android background notification polling, and open notification sockets alone do not
extend it.

After **Log out**, the login page stays, also for a console without a password, which otherwise
logs in by itself, and also after the app is opened again. Pressing **Log in** with an empty password
logs in to such a console; the next login ends the hold (`mistermorph_console_logged_out_v1`,
`lib/stores/authStore.js`).

## Paths and Configuration

- The shell embeds the Console it draws; the bundled backend serves only the API.
- `--config <path>` passed to the desktop App is forwarded to the child `console serve` process.
- `--check-update` checks the desktop release manifest and prints JSON, then exits.

Enable update checks in config:

```yaml
auto_update:
  enabled: true
  # Optional: community or pro. Defaults to the channel this build came from.
  channel: community
```

Without `--config` the config is in agent.db, and the shell reads `auto_update` from the backend once it runs. When the Console has a password, the shell reads it with the Console's login, so a desktop that is not logged in yet checks for updates after the login.

### Network proxy

Settings, General, "Network proxy" sets a proxy for the desktop app's own requests: System default (follow the proxy variables the app was started with) or an explicit HTTP or SOCKS5 proxy with an optional user name and password. The password is kept in the system's credential store. A change applies after you quit and reopen the app.

- Through an explicit proxy: the agent's own HTTP, SSE and WebSocket connections (model providers, channels, `web_search`, MCP over HTTP, updates, skill installs, sign-ins), the app's update checks and downloads, and the Console's skill previews and remote images.
- Blocked rather than proxied: `url_fetch` under the default guard settings. It is refused for host names while `guard.network.url_fetch.deny_private_ips` is true, the default. To let it reach host names through the proxy, set `guard.network.url_fetch.deny_private_ips: false`, keep `guard.network.url_fetch.allow_proxy: true` (the default), and set `allow_proxy: true` on an auth profile it uses. See [security.md](security.md) for what that gives up.
- Not through the proxy: commands the agent runs and coder CLIs (unless the proxy variables are listed in `tools.bash.injected_env_vars`), links opened in the system browser, and requests to `localhost`. MCP stdio servers receive the proxy variables; whether they use them is theirs.
- With a password, the proxy URL including the password is in the environment of the backend process, where other processes of the same user can read it.
- If the saved proxy cannot be loaded (a damaged settings file, a password that cannot be read from the credential store), the app does not start and does not connect directly; the window offers "Switch to System default and quit".

The full contract is in `desktop/nsh/README.md`.

With `auto_update.enabled`, desktop startup checks the latest update manifest of the release channel, `https://downloads.mistermorph.com/<channel>/latest/update.json`, and downloads the update package into the user cache, checked against the manifest's SHA-256. `--check-update` also uses this setting to decide whether to download. Downloading is all the setting does: nothing is installed at start or on quit. Installing is a press of "Restart to update" in Settings (see [Installing an Update](#installing-an-update)).

## Local Build and Run

The build needs Rust (rustup installs the toolchain in `desktop/nsh/rust-toolchain.toml`),
[nsh 0.10.1](https://nsh.dev/docs/installation), Node and Go. On Linux the shell is a GTK 4 app
(GTK 4.14 or later: Ubuntu 24.04 or later, Debian 13 or later) and needs its development package;
at run time it needs WebKitGTK 6.0 (`libwebkitgtk-6.0-4`) for plugin canvases:

```bash
sudo apt-get install -y libgtk-4-dev libzstd-dev
```

Build the app and its backend into `./bin`:

```bash
./scripts/build-desktop.sh --release   # ./bin/MrMorph and ./bin/morph (nsh Console embedded)
./bin/MrMorph
```

Without `--release` the shell is a debug build. `desktop/nsh/build.sh` builds both into
`bin/desktop-nsh/` with a backend that embeds no Console; `make -C desktop/nsh run` builds and
starts it.

## Release Packaging

Tagged releases currently publish:

- macOS `arm64`: `MrMorph-darwin-arm64.dmg`
- Linux `amd64`: `MrMorph-linux-amd64.AppImage`, `MrMorph-linux-amd64.deb`, and `MrMorph-linux-amd64.tar.gz`
- Windows `amd64`: `MrMorph-windows-amd64.zip`

The package includes a sibling `morph` backend binary, so `MrMorph` can start `console serve` locally without a first-run download.

The Linux deb package installs the app under `/opt/mistermorph`, adds the desktop entry under `/usr/share/applications`, and installs the app icon into the hicolor icon theme and `/usr/share/pixmaps`.

That backend is built with `CGO_ENABLED=0` on purpose. Keep it that way unless you have a packaging plan to change it.

The packaging scripts are in `desktop/nsh/packaging/` (DMG, AppImage, deb). CI installs the
desktop build's tools through `.github/actions/setup-desktop-build` (the nsh release the shell's
crates pin, v0.10.1); `build_app.yaml` builds and packages the app for Linux, macOS and Windows
when run by hand (Actions, "Build Desktop App") or for a pushed tag that is not a release tag.

The macOS tag release job requires Apple signing secrets in GitHub Actions. It imports the Developer ID Application certificate into a temporary keychain, signs the app bundle, signs the DMG, submits the DMG through `notarytool`, staples the ticket to the DMG and app bundle, then uploads the release assets.

## Android App

The console also builds as an Android app (`web/console-nsh/scripts/build-android.sh`). It is a client
only: on first launch it asks for the address of a running `morph console serve` (for example
`192.168.1.5:9080` on the local network, or an `https://` address), checks that a console answers there,
and logs in as the web console does. Plain `http://` addresses work; the console shows its usual
warning about them.

Android's Back (the back button, or the swipe in from the screen's edge with gesture navigation) closes
an open dialog or menu, then does what the screen's own back arrow does (an open topic back to the topic
list, a settings section back to the sections, Logs back to Settings),
also when the app opened on that screen. A screen without a back arrow (Topics, Contacts, TODO and the
other pages of the bottom navigation) takes no Back, whatever pages were opened before it: there Back
leaves the app. The app keeps its pages clear of the status bar and the
navigation bar in portrait and landscape.

Voice input works as in the web console: the composer's mic shows while the agent's
`llm.routes.transcription` route is ready (`GET /voice/transcribe`). The app records with Android's
microphone (AAC in an `.m4a` file in its cache), sends the recording to the agent's
`/voice/transcribe` when the mic is pressed again, and adds the text to the draft, which is never sent
by itself. The first recording asks for the microphone; after a refusal the next tap asks again, and
once Android stops asking (refused twice, or "Don't ask again") the app explains how to allow it in
Settings. Leaving the app, or switching to another topic or agent, ends the recording or its
transcription and deletes the file; recordings are also deleted once sent or discarded. nsh records
no audio itself, so this comes from the app's own Java (`web/console-nsh/android/src`), which the
build compiles into the APK.

```bash
web/console-nsh/scripts/build-android.sh                          # web/console-nsh/dist-android/MrMorph.apk, debug key
web/console-nsh/scripts/build-android.sh --abi x86_64 --run       # for an emulator: install and start it
NSH_KEYSTORE_PASSWORD=… web/console-nsh/scripts/build-android.sh --keystore release.keystore --key-alias morph
```

It needs nsh 0.10.1 (`nsh` on `PATH`; the build adds its Android runtime component when missing and
fetches that release's `nsh.aar`), Node, a JDK (`javac`; `JAVA_HOME` is honoured) and the Android
SDK (`ANDROID_HOME`, with `platforms;android-35`, `platforms;android-36` and build tools); no NDK and no Gradle. The native
part's tests run on the JDK alone: `web/console-nsh/scripts/android-host.sh test`. Tagged releases publish `MrMorph-android.apk` when the repository has the
`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD` and `ANDROID_KEY_ALIAS` secrets: Android only
updates an app signed with the same key, so releases are never signed with a runner's debug key.
Putting the app on Google Play (a dedicated Play-compliant App Bundle built with `--format aab --store play`, and what Play asks of the app first)
is in [Android Release](android_release.md).

Wide tables and code blocks in replies scroll sideways inside the chat, and the Jobs graph scrolls
both ways when it is larger than the screen. nsh 0.6.0's Android scroll view cancelled such a drag
in the scroll view around it, and the build replaced it with a patched copy; nsh 0.8.0's own scroll
view leaves a drag to the scroll view inside that took it, so the copy is gone (see
[the feature notes](feat/feat_20261125_android_nested_scroll.md) and
[the upgrade's](feat/feat_20261202_nsh_0_8_upgrade.md)). One class of nsh's is still replaced from
the app's own Java: the field (`InputBox`), which reads a pasted image within the Console's limits
([composer image paste](feat/feat_20261128_composer_image_paste.md)); the build checks that it is
nsh 0.10.1 it patches.

Task notifications work as in the web console, with the same option: Settings → System → Topic task
notifications. When a task in one of the person's topics finishes or fails while the app is not in the
foreground, the app shows a notification with the topic's name and whether the task finished or
failed, nothing of its text; TODO items' runs never notify. Pressing it opens the topic, or the chat
when the topic is gone. The app asks for Android's notification permission only from that row's
button (Android 13 and newer ask; older versions allow notifications unless they were turned off in
the system settings). See [the feature notes](feat/feat_20261110_android_task_notifications.md) for how
it works and its limits.

Saving files works with Android's own picker: a file the agent sent (its download icon button),
a workspace or artifact download, or a log export asks where to save it in the system's "save to"
screen (the Storage Access Framework, so the app holds no storage permission), offering the file's
own name. The app then downloads the file from the console server with the session and writes it
there; the button stays busy until every byte is written and shows a check once it is. Backing out
of the picker saves nothing and says nothing; a failed download or write says why, deletes the
document it had started, and the button tries again. Only the console server's own addresses get
the session, and the download follows no redirects. nsh has no save dialog on Android, so this also
comes from the app's own Java; an APK built without it, or a device without a document picker, says
that saving is not available. Other phones (iOS) have no saving yet.

Keyboard shortcuts are on in the Android app only while a hardware keyboard is connected: the native
part reports it (`morph.keyboard.state`, `morph.keyboard.changed`) from Android's input devices, and
an APK without the native part, or a state Android cannot tell, leaves them off. See
[Keyboard shortcuts](console/keyboard-shortcuts.md#where-shortcuts-are-on).

A login that fails says so where its cause is. A connection that failed (the server's name does not
resolve, nothing answers, the connection is not trusted) or a server that answers with an error is
told under the server's address, in a short title and one line of what to do, with the raw error
folded away under "Show details"; only a missing or rejected password marks the password field. The
Console goes by the error's type, never by its words: no answer at all or an answer's status, and
for a failed connection what the native part found when it tried the address once itself
(`morph.net.diagnose`: `dns`, `timeout`, `refused` or `tls`, by the type of the exception). An APK
without the native part, and iOS, say only that the server could not be reached. A typed password
stays in its field through a failed connection.

Not available in the Android app yet: attaching files other than images, other system notifications
(TODO items' opt-in notifications) and changing profile images.

## Shell and Server Versions

Settings → System → Updates shows two versions in one list, each from its own source and with its
own update check. Neither ever stands in for the other: a version that cannot be read is shown as
Unknown. Each row names its component, the installed version and, after a check, what is available.

One **Check for updates** button runs every check there is, side by side. Each ends for itself: a
failed check says so in its own row and leaves the other's answer. The card offers no release
channel to pick: its checks read the Community release (`channel=community`), whatever channel the
server's settings hold, and save nothing. The release notes of what the checks found are one list
below both rows; components that found the same release with the same notes share one entry, named
for both. A download stays its component's own, under that component's row, and is only ever opened
by pressing it: checking installs and restarts nothing.

**Automatic updates** (the switch, "Download new versions in the background when the app starts.")
is the desktop app's: only it downloads in the background, so the switch is shown only in the
desktop app. A browser and the phone apps show no switch at all, and keep the rest of the card: the
versions, the release notes and the download for their system. The `auto_update` setting and its
routes stay on the server, where the desktop app reads them.

- **Shell version**: the installed app the Console runs in (its shell), as that app was built. The
  host reports it in its boot data (`lib/platform.ts` `shellInfo()`): the desktop app as
  `desktopVersion` (`MISTERMORPH_DESKTOP_VERSION` at build time, `dev` otherwise), the Android app
  through its native part (`morph.shell.info`: Android's version name and version code of the
  installed package, which `build-android.sh` sets from `VERSION`, and `store: "play"` in the
  dedicated Google Play build `--store play` / `--format aab` or when Google Play installed it). A browser has no shell, so the
  row is not shown there.
- **Server version**: the console server the Console is connected to, from that server's
  `GET /settings/auto-update` (`current_version`). Each load starts over, so connecting to another
  server never shows the previous server's version or check result; a failed lookup is Unknown.

The checks follow the same split:

| Where | Shell check | Server check |
| --- | --- | --- |
| Desktop app | The desktop app's own check (`morph.desktop.checkUpdate`, its version against the release manifest) and the file for this machine | The server's check (`POST /settings/auto-update/check`), no download for this device |
| Android app | The release's Android app (`POST /settings/auto-update/check?download_os=android`, which reads the release feed) compared with the installed version; the APK download | The server's check, no download for this device |
| Android app from Google Play | None: "Google Play updates this app.", no APK looked up or offered (Play's policy allows no other update) | The server's check, no download for this device |
| iOS app | Not available: no iOS app is published and nsh has no store lookup; the version is Unknown unless a host answers `morph.shell.info` | The server's check, no download for this device |
| Browser | None (no shell) | The server's check with the download for this device (`download_os`, `download_arch`) |

When the shell's version is unknown (an Android build without the native part, an iOS build), the
row says its updates cannot be checked rather than borrowing the server's result; a desktop host
without the `checkUpdate` feature says checking is unavailable. The Android app is updated by
installing the newer APK by hand; nothing installs it in the background.

## Installing an Update

The desktop app installs a downloaded update itself, on Linux from the AppImage and on macOS from
`MrMorph.app`, when the person presses **Restart to update** in Settings → System → Updates. The
button takes the download link's place in the Shell version row when the app's check
(`morph.desktop.checkUpdate`) says the update is downloaded and can be installed here. A confirm
comes first, as the press closes the app. While it installs the button is busy and the card says
so; a failure is told in the card, the running app stays as it was, and the download link comes
back.

### Only what is signed

`update.json` is the one manifest for the CLI, the phone apps and the desktop app. A release
publishes a detached signature beside each one it uploads: `<channel>/releases/<tag>/update.json.sig`
and `<channel>/latest/update.json.sig`. The signature is Ed25519 over the fixed prefix
`mistermorph update manifest v1\n` followed by the manifest's exact bytes, in standard base64.

The app offers to install only when all of these hold:

- a public key is compiled into the app (`desktop/nsh/update-signing.pub`);
- the manifest's signature verifies against it;
- the downloaded package's SHA-256 is the signed manifest's (checked at download, and again over
  the bytes that are installed);
- the release is strictly newer than the app, or is another channel's;
- the app runs from a package it can replace (below).

Otherwise the card is as before: the download link. The check's answer says which (`installable`,
and `install_reason` when it is not):

| `install_reason` | Meaning |
| --- | --- |
| `unsupported_os` | Not Linux or macOS (Windows keeps the link) |
| `no_key` | No public key is compiled into this build |
| `unsigned` | The release has no `update.json.sig`, or it could not be fetched |
| `bad_signature` | The signature is not the key's over this manifest |
| `not_newer` | Up to date, or a development build |
| `package_format` | The app does not run from an AppImage (Linux) or a `.app` (macOS), or the manifest's file is not that package |
| `translocated` | macOS runs the app from a read-only copy (it was opened in the folder it was downloaded to); move it to Applications first |
| `not_writable` | The folder the app is in cannot be written by this user |
| `not_downloaded` | Automatic updates are off, so the package was not downloaded |

### What each package can do

| Package | Self-install |
| --- | --- |
| Linux AppImage | Yes. The new file is written beside the running one, marked executable and renamed over it; the new file is started and the app quits. The folder must be writable. |
| Linux deb (`/opt/mistermorph`, owned by root) | No: the download link. Install the new deb. |
| Linux tarball | No: the download link. |
| macOS `MrMorph.app` | Yes. The release's `.tar.gz` is unpacked into a new folder beside the app; it must hold exactly one `.app` with the running app's bundle id, pass `codesign --verify --deep --strict` and be signed by the same Team ID as the running app. The old app is moved aside and the new one moved into its place (the old one is put back if that fails), `open -n` starts it and the app quits. Not when the app is translocated or its folder is not writable. An ad hoc signed build has no Team ID and is never replaced. |
| Windows zip | No (a later item): the download link. |

The manifest names one file per platform, the one the app can install: the AppImage on Linux
(`linux-amd64`), the `.app` tarball on macOS. The Console's download card offers the same files.

The bundled backend is stopped before the swap, as quitting does, and only after everything that
can be refused has been checked. What an install leaves beside the app (names starting with
`.mrmorph-update-`: the old `.app`, a half-written file) is removed at the app's next start.

### The signing key

The release workflow signs with the Actions secret `UPDATE_SIGNING_KEY`: the Ed25519 32-byte seed
in standard base64, one line. `scripts/release-publish-metadata.sh` passes it to
`scripts/release-update-manifest`, which writes `update.json.sig`; the script uploads the signature
before the manifest. Without the secret the manifests are published unsigned, the script's output
says so, and no app installs that release by itself.

The public key is `desktop/nsh/update-signing.pub`: the 32-byte public key in standard base64, one
line. `desktop/nsh/build.rs` compiles it into the shell. With the file absent or empty the app is
built without a key and installs nothing by itself (`no_key`); a file that is not a key stops the
build.

To make a key pair, and to check a published release:

```bash
# Prints the public key (the line for desktop/nsh/update-signing.pub) and writes the secret
# (the UPDATE_SIGNING_KEY secret's value) to a new file with mode 0600.
go run ./scripts/release-update-sign keygen -secret-out update-signing.key

# Checks update.json against update.json.sig and desktop/nsh/update-signing.pub.
curl -fsSLO https://downloads.mistermorph.com/community/latest/update.json
curl -fsSLO https://downloads.mistermorph.com/community/latest/update.json.sig
go run ./scripts/release-update-sign verify -file update.json
```

To add or replace the key: put the public key's line in `desktop/nsh/update-signing.pub`, commit
it, and set the secret to the seed. Apps built with the old public key refuse releases signed with
a new one (`bad_signature`) and keep the download link, so a key is replaced only when it must be.

## Known Gaps

- The app's own updater has not installed a real release yet: the AppImage replace and the macOS
  swap are tested on temporary folders, with `codesign` behind a seam.

- Local macOS test packages can still use ad hoc signing; those builds may require testers to manually bypass Gatekeeper on first launch.
- Windows ships as a zip bundle, not an installer.
- The shell has been run only on Linux so far; the macOS and Windows builds are new (see
  `desktop/nsh/README.md` for what is not verified there).
- The shell still reuses the CLI backend through child-process orchestration rather than an in-process console module.
