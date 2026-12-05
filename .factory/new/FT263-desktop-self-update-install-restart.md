# Desktop: install a downloaded update and restart (our own updater), Linux AppImage and macOS

## lyric · 2026-12-05 22:29

The desktop app should install the update it has downloaded and start again on the new version, from a "Restart to update" button. Today `desktop/nsh/src/update.rs` checks, downloads into the cache with a SHA-256 check and stops (`docs/app.md`: "It does not replace the running app yet"), and the Console's Updates card only opens a download link.

This replaces FT247's plan. Studied on master `75050721` with nsh 0.8.0: nsh's updater library does no networking and no restart, its normal entry refuses an app that embeds nsh, it installs only a `.tar.gz`/`.zip` holding one folder (no AppImage, no deb), and it wants a second manifest format. So we write our own: one manifest (`update.json`), our own signature, swap and relaunch. Do not turn on nsh-platform-gpui's `updater` feature and do not add `nsh-updater`; `tests/nsh_features.rs` stays as it is.

### Decided

- **One manifest, signed.** `update.json` stays the only format, for Go, mobile and desktop. The release publishes a detached Ed25519 signature beside each one (`update.json.sig`, base64, over the file's exact bytes with a fixed context prefix so the key signs nothing else by accident).
- **The app installs only what is signed.** The public key is compiled into the desktop shell from a file in the repository. Self-install is offered only when: a public key is compiled in, the manifest's signature verifies, the package's SHA-256 matches the signed manifest, and the version is strictly newer (or the person chose another channel). Otherwise the card is as today (the link). No key in the build means no self-install: that is the state until I add the key, and it must work.
- **Installing is the person's press** on "Restart to update". The auto-update switch still only downloads in the background. Nothing installs on quit or at start.
- **This item: Linux AppImage and macOS.** The deb (`/opt`, root-owned) keeps the link. Windows is a later item (a running exe cannot be overwritten, and its zip has no top folder yet).

### What to build

1. **Signing in the release** (`scripts/release-publish-metadata.sh`, `scripts/release-update-manifest`): sign every `update.json` it uploads (the tag's and `latest`) with the key in the environment (`UPDATE_SIGNING_KEY`, base64 seed) and upload the `.sig` beside it. Without the variable it publishes as today and says so in its output. A small Go command makes a key pair (prints the public key, writes the secret to a file with mode 0600) and one verifies a file, so I can make the key and check a release. Go's `crypto/ed25519`; no new dependency there.
2. **Verify in `update.rs`**: fetch the `.sig` with the manifest and verify it against the compiled-in key (a file such as `desktop/nsh/update-signing.pub`, absent or empty for now; say in `docs/app.md` how I add it). The check result says whether the update can be installed here and, if not, why (`unsigned`, `no_key`, `not_writable`, `package_format`, `translocated`, …). The Go side's JSON gains nothing it does not need.
3. **Install and relaunch** (new module beside `update.rs`):
   - **Linux AppImage** (running from `$APPIMAGE`, the manifest's Linux asset must be the AppImage for this, so the manifest's preferred Linux file changes or it names both: decide and keep the Console's download card working): write the new file beside the old one, mark it executable, rename it over the old one, start it, quit. The folder must be writable, else the link.
   - **macOS** (running from `MrMorph.app`): unpack the `.tar.gz` into a new folder beside the app, check there is exactly one `.app` with our bundle id, `codesign --verify --deep --strict` it and require the same Team ID as the running app, swap by two renames (keep the old one until the new one is in place, put it back if the second rename fails), start the new app (`open -n`), quit. Not when the app runs translocated or its folder is not writable: then the link.
   - Stop the bundled backend before the swap as quitting does. A failed install leaves the running app as it was and says what failed. Leftovers of an earlier install are removed at start.
4. **Console** (`components/settings/SettingsAppPanel.tsx`, `lib/platform.ts`, host methods in `desktop/nsh/src/host.rs`): when the check says the update is downloaded and installable, the Updates card shows "Restart to update" (a confirm first: it closes the app) in place of the download link; progress and a failure show in the card. A new host method (`morph.desktop.installUpdate`) behind a feature flag in `FEATURES`, so an older shell with a newer Console keeps the link. All seven languages.
5. **Docs and tests**: `docs/app.md` (the Updates card, the key, what each package can do), `desktop/nsh/README.md`. Unit tests for signature verification (good, wrong key, altered manifest, missing `.sig`), the installable/not decision, the AppImage replace and the macOS unpack-and-swap on a temporary folder with the `codesign` step behind a seam; Go tests for signing; Console tests for the card's states.

### What cannot be checked by the factory

A real install on macOS, and a signed release end to end. Build them, test what a temporary folder allows, and list in the report exactly what I must try: AppImage update on Linux, `.app` update on macOS (from /Applications, and from Downloads where it is translocated), a wrong signature refused.

### Out of scope

Windows install, the deb, mobile, the Go `DownloadTarget` logic, deltas, and installing without the person's press.

## lyric · 2026-12-05 22:29

Added to the scope: the auto-update option is for the desktop app only. Updating by itself exists nowhere else, so the web Console, the Android app and the iOS app do not offer it.

- In Settings → System → Updates, the auto-update switch (and its hint, "Download new versions in the background when the app starts.") shows only in the desktop app. In a browser and on the phone apps it is not shown at all, not shown disabled.
- What those keep is what they have today without the switch: the installed and available versions, the release notes and the download link for their platform (the APK on Android, the store or TestFlight link on iOS, the package for the browser's machine on the web).
- The `auto_update` setting and its routes stay on the server for the desktop app, which reads them; do not remove them. Only the Console stops offering the switch outside the desktop app.
- Add a Console test for each: the switch is there on desktop, absent on web and on a phone.

## lyric · 2026-12-05 22:32

The key exists already, so its formats are fixed. Build to these, and make the key command write the same:

- The secret, in the repository's Actions secret `UPDATE_SIGNING_KEY` (set 2026-12-05): the Ed25519 32-byte seed, standard base64, one line (a trailing newline may follow; trim it).
- The public key file, `desktop/nsh/update-signing.pub`: the 32-byte public key, standard base64, one line (trim a trailing newline). I commit it on master myself; if it is there when you build, use it and do not replace it, and if it is not, build with the file absent (no self-install) as the item says.
- Both were made with `openssl genpkey -algorithm ed25519` and the last 32 bytes of the DER private and public keys, so a signature made from the seed by Go's `ed25519.NewKeyFromSeed` must verify against the public key file. Add a test with a fixed seed and its public key that checks exactly this pairing, in Go (sign) and in Rust (verify).
- The release workflow (`.github/workflows/release.yml`, and `windows-signing.yml` where it runs the metadata step again) must pass the secret to the step that runs `scripts/release-publish-metadata.sh`. Say in the report which steps got it.
