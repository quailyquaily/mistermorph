---
branch: factory/FT314-plugin-install-url-manifest-and-zip
round: 3
---
# Support git-free plugin installation from HTTP manifests and ZIP archives, and split local actions in Console Add Plugin UI

## lyric · 2026-12-17 20:40
Extend plugin installation (`internal/plugins`, CLI `morph plugins install`, chat `plugins_install`, and Console `Settings › Plugins`) so plugins can be previewed, installed, and updated from arbitrary HTTP(S) manifest URLs and `.zip` archives without requiring `git`, and split file/folder loading out of the URL text field in the Console's `Add plugin` drawer.

### 1. Manifest `"files"` list & git-free install transports (`internal/plugins`)

- **Optional `"files"` list in `.morph-plugin/plugin.json` (`plugin.go`)**:
  - Support `"files": ["hooks/hooks.json", "hooks/run.sh", "skills/show/SKILL.md", "canvas/index.html"]` — an array of relative POSIX file paths inside the plugin root.
  - Validate every entry: reject empty strings, leading `/`, `\` backslashes, `.` / `..` segments, control characters, duplicate normalized paths, and `.git/...` paths.
  - Whenever a native manifest declares `"files"`, verify during `Load` that every listed file exists as a regular file inside the plugin root so missing/misspelled files fail fast across all transports.
- **Supported plugin sources (`store.go`, `preview.go`)**:
  1. **Local folder** (`/path`, `./path`, `~/path`, `file://...` pointing to a directory; `FromPerson: true` only): keep existing `Linked: true` in-place behavior.
  2. **Local `.zip` archive** (`/path/to/plugin.zip`, `./...`, `~/...`, `file://...` pointing to a `.zip` file; `FromPerson: true` only) and **uploaded `.zip` archive** (`Store.PreviewArchive` for Console uploads):
     - Extract with Go's `archive/zip` into staging (no external `unzip` or `git` process).
     - If all archive entries share a single top-level wrapper directory (e.g. `my-plugin-main/.morph-plugin/plugin.json`) and the archive root itself has no manifest/skills/hooks, unwrap that single top-level directory automatically (and still honor `Record.Subdir` when set).
     - **ZIP safety limits**: reject `..` traversal, absolute paths, symlinks, and special device files; cap archive size at `32 MiB`, total extracted bytes at `64 MiB`, and entry count at `500`; write `.sh` files (and entries carrying owner-exec permission bits) with mode `0700` and other files with `0600`.
     - Copy extracted files into `file_state_dir/plugins/<name>` (`Linked: false`). Record the transport kind on `Record` (`Kind`: `""` / `"git"`, `"zip"`, `"manifest"`, or `"archive"` for an uploaded client `.zip` that has no remote URL to re-fetch on `Update`).
  3. **Remote `.zip` URL** (`http://` or `https://` URL whose path ends in `.zip`, or whose HTTP response has `Content-Type: application/zip` / `application/x-zip-compressed` or `PK\x03\x04` magic bytes):
     - Fetch over `net/http` (bounded to `32 MiB`) and extract with the same ZIP rules above; store `Kind: "zip"` and `Source: <url>` so `Preview(UpdateName)` and `Update` re-fetch from `<url>`.
  4. **Remote HTTP(S) Manifest / Directory URL**:
     - Accept either a direct URL to `.../.morph-plugin/plugin.json` or a base URL `<base>` where `<base>/.morph-plugin/plugin.json` responds with HTTP `200` and valid JSON manifest content:
     - Require the manifest to declare a non-empty `"files"` array (if `"files"` is missing/empty on an HTTP manifest source, return a clear actionable error stating that HTTP-hosted plugin directories must declare `"files"` in `.morph-plugin/plugin.json` or be distributed as a `.zip` archive / git repository).
     - Download `.morph-plugin/plugin.json` plus each path listed in `"files"` relative to the plugin base URL into staging (enforcing the `64 MiB` total / `500` files limits and `0700` on `.sh` files), validate with `Load`, and store `Kind: "manifest"` with `Source` set to the plugin base URL (or manifest URL) so `Preview(UpdateName)` and `Update` re-fetch and preview updates cleanly.
  5. **Git repository URL**:
     - Continue supporting `git clone` for git repository URLs (`git@...`, `*.git`, `github.com/<owner>/<repo>[/tree/<branch>/<subdir>]`, and general git remotes when HTTP zip/manifest probing does not match).
     - If `git` is not found in `PATH` and the source is an HTTPS `github.com/<owner>/<repo>[/tree/<ref>/<subdir>]` URL, fall back to downloading GitHub's HTTPS `.zip` archive for `<ref>` (or default branch `HEAD`) and extracting `Subdir`, so GitHub plugin links install without `git` installed.
- **Approval integrity & SSRF protection**:
  - For non-git staged sources (`zip`, `manifest`, `archive`, local `.zip`), compute a deterministic `sha256:<hex>` digest over the staged plugin files and set `Preview.Source.Commit` to that digest so `InstallPreviewed` preserves the exact `name` + `source` + `commit` approval check.
  - When `FromPerson` is `false` (chat `plugins_install` tool), restrict HTTP fetches to `https://` only and block private/internal targets on every connection and HTTP redirect hop (loopback, RFC1918 private networks, link-local `169.254.0.0/16`, CGNAT `100.64.0.0/10`, unique-local IPv6, multicast, and unspecified IPs). When `FromPerson` is `true` (CLI or Console Settings), allow local `.zip`/folder paths and intranet `http://` / `https://` URLs.

### 2. Archive upload preview endpoint & proxy plumbing (`internal/plugins/http.go`, `cmd/mistermorph/consolecmd/serve.go`, `internal/daemonruntime/server.go`)

- Add `POST /settings/plugins/preview-archive` to `plugins.HTTPHandler.Routes()`:
  - Accepts `multipart/form-data` (file field `"file"`) or raw `application/zip` body up to `32 MiB`, stages the archive via `Store.PreviewArchive` (`Kind: "archive"`, `Source: <uploaded filename or "uploaded.zip">`), and responds with `{"ok": true, "preview": preview}`.
  - Installing that preview via the existing `POST /settings/plugins/install` installs the staged files with `Kind: "archive"`; `Update` refuses `Kind: "archive"` cleanly (no remote source URL), while `Enable`, `Config`, `Canvas`, and `Remove` work identically to any installed plugin.
- Allow upload body size (`34 << 20`) and `serverpolicy.UploadBodyReadTimeout` for `/settings/plugins/preview-archive` in:
  - `cmd/mistermorph/consolecmd/serve.go` (registering `/settings/plugins/preview-archive` alongside `/settings/plugins/*` on local Console API, extending `consoleBodyReadTimeout` for direct `/api/settings/plugins/preview-archive`, `/api/proxy?uri=/settings/plugins/preview-archive`, and `/runtime/settings/plugins/preview-archive`, and setting `maxBodyBytes = 34 << 20` in `handleProxy`);
  - `internal/daemonruntime/server.go` (`isUploadPath` / body read timeout).

### 3. Console `Settings › Plugins › +` layout (`web/console-nsh/components/settings/PluginsPanel.tsx`, `web/console-nsh/lib/i18n/index.js`)

- Redesign the initial `Add plugin` form (`paneFor() === ADD` when `!previewCard()`) to separate URL entry from local file/folder loading:
  1. **URL input block**:
     - Remove the `PhFolderOpen` `trailing` button from `TextField` (`testID="plugins-source"`), making it a clean URL input (`placeholder="https://..."`, localized label/hint noting Git repository, `.zip` link, or plugin URL).
     - Pressing Enter or the bottom-bar primary **`Preview`** button (`testID="plugins-preview"`) previews `source()` and shows `ChatPluginInstallPreview`.
  2. **Quiet `"or"` divider**:
     - Render a subtle horizontal hairline divider with a muted centered `"or"` label (`border-line-faint` rules on both sides, quiet `text-xs text-muted-foreground`).
  3. **Two side-by-side local action buttons** (`flex-row gap-2.5`, both `variant="outlined"`):
     - **`Upload ZIP file`** (`testID="plugins-upload-zip"`, English label `"Upload ZIP file"`, localized across all 7 locales in `lib/i18n/index.js`): opens `pickFiles({ accept: ".zip,application/zip", multiple: false })`, uploads the chosen file with `uploadFile` (`lib/platform.ts`, releasing the file handle in `finally`) to `/settings/plugins/preview-archive` (direct `${API_BASE}/settings/plugins/preview-archive` for `CONSOLE_LOCAL_ENDPOINT_REF`, or `proxyURL(props.endpointRef, "/settings/plugins/preview-archive")` for remote endpoints, with `Authorization` header from `authState.token`), and transitions **directly** to `ChatPluginInstallPreview` on success.
     - **`Load from folder`** (`testID="plugins-load-folder"`, English label `"Load from folder"`, localized across all 7 locales in `lib/i18n/index.js`): opens `WorkspaceDirPickerDialog`, and when the user confirms a directory, immediately calls `POST /settings/plugins/preview` with `{ source: dir }` and transitions **directly** to `ChatPluginInstallPreview` (instead of writing the path into the URL `TextField` and waiting for a second `Preview` click).
  4. **Trust note**: keep `settings_plugins_trust_note` in quiet muted `text-xs` below the buttons.
- Hide the `Update` button (`updatable()`) in `PluginsPanel.tsx` when an installed plugin has `kind === "archive"` (uploaded one-shot ZIP), while keeping `Update` enabled for `git`, remote `zip` URL, and remote `manifest` URL plugins.

### 4. Documentation & tests

- Update `docs/plugins.md` to document `"files"` in `.morph-plugin/plugin.json`, HTTP manifest URLs, `.zip` archive URLs / local `.zip` files, `POST /settings/plugins/preview-archive`, and the updated Console `Add plugin` flow.
- Add Go unit/HTTP tests in `internal/plugins` and `cmd/mistermorph/consolecmd` covering:
  - HTTP manifest URL preview, install, and in-place update (including missing `"files"` rejection, missing listed file rejection, path traversal rejection, and `.sh` executable permissions);
  - Local `.zip`, remote `.zip` URL (including single top-level wrapper folder stripping, zip-slip / symlink / size limit rejection, and in-place update), uploaded archive `POST /settings/plugins/preview-archive` (direct and through `/api/proxy`), and GitHub HTTPS `.zip` fallback when `git` is unavailable;
  - SSRF blocking of private/loopback IPs and redirects when `FromPerson: false`.
- Update and add Console tests in `web/console-nsh/tests/settings-plugins.test.tsx` covering the clean URL `TextField` (no embedded folder icon), `"Upload ZIP file"` direct-to-preview upload flow, `"Load from folder"` direct-to-preview directory picker flow, and `Update` visibility for URL vs uploaded-archive plugins.
- Run `gofmt`, `go vet ./...`, `go test ./...`, `nsh check`, and `web/console-nsh/scripts/test.sh`.

## factory · plan · 2026-12-17 20:55
**Behaviour.** A plugin can now be fetched and installed from four git-free transports, beside the
existing git clone and local-folder paths:

1. **Local `.zip`** (person only): `Preview` detects a `.zip` file behind a path / `file://` URL and
   extracts it with `archive/zip` into staging. A single shared top-level wrapper folder is unwrapped
   when the archive root itself has no manifest/skills/hooks. `Record.Kind` is `"zip"`; the plugin is
   copied into `file_state_dir/plugins/<name>` (not linked).
2. **Uploaded archive** (Console upload): `Store.PreviewArchive([]byte, filename)` stages a `.zip` from
   bytes, same rules; `Record.Kind` is `"archive"`. `Update` on an archive refuses cleanly.
3. **Remote `.zip` URL**: an `http(s)` URL whose path ends in `.zip`, or whose response is
   `application/zip` / `PK\x03\x04`; fetched over `net/http` bounded to 32 MiB, extracted with the same
   rules; `Kind: "zip"`, `Source` is the URL so `Update` re-fetches.
4. **Remote HTTP(S) manifest/directory URL**: a direct `.../.morph-plugin/plugin.json` URL, or a base
   URL where `<base>/.morph-plugin/plugin.json` answers 200 with a real manifest. The manifest must
   declare a non-empty `"files"` array; the download pulls the manifest plus every listed path relative
   to the plugin base URL, validating each. `Kind: "manifest"`, `Source` is the plugin base URL.

The manifest gains an optional `"files"` list; `Load` verifies every listed path exists as a regular
file inside the root whenever a native manifest declares `files`, so a typo fails fast across all
transports. Entry validation rejects empty, leading `/`, `\`, `.`/`..` segments, control characters,
duplicate normalized paths, and `.git/...`.

For every non-git staged source the preview's `Preview.Source.Commit` becomes `sha256:<hex>` over the
staged files, so `InstallPreviewed`'s existing name+source+commit check still guards exactly what was
approved. HTTP fetches from a conversation (`FromPerson: false`) are `https://` only, and every
connection and redirect hop is checked against private/loopback/link-local/CGNAT/ULA/multicast/
unspecified targets (SSRF). A person's own source (`FromPerson: true`) may reach local `.zip` and
folder paths and intranet URLs.

`POST /settings/plugins/preview-archive` accepts `multipart/form-data` (field `"file"`) or a raw
`application/zip` body up to 32 MiB, stages via `PreviewArchive`, and answers `{"ok":true,"preview":…}`.
Installing it through the existing `/settings/plugins/install` moves the staged files with
`Kind: "archive"`; `Enable`, `Config`, `Canvas`, `Remove` are unchanged. The Console's proxy and the
runtime server give that path the upload body-size and read-timeout treatment the file uploads get.

**Design.** A new `internal/plugins/archive.go` owns ZIP reading: `extractZip(data []byte, opts)` and
`validateArchive(entries)` hold the safety invariants (no traversal, no absolute path, no symlink, no
device file, ≤32 MiB archive, ≤64 MiB extracted, ≤500 entries, `.sh`/owner-exec files `0700`, others
`0600`). A new `internal/plugins/source.go` owns transport detection and the git-free fetchers:
`parseSource`-style classification (`zip` path, `zip` URL by path or probe, `manifest` URL, git URL),
an HTTP client with an SSRF-checked dialer and redirect policy, and `downloadManifestTree`. `store.go`
keeps `Record` plus a new `Kind` field; `preview.go` routes a `Source` to the right fetcher, computes
the staged digest, and keeps the rest of the pipeline (Load → preview → InstallPreviewed) untouched.
`plugin.go` adds manifest `Files` parsing, `validateManifestFiles`, and the `Load` existence check.
The Console panel splits its `ADD` form into the URL field, an "or" divider, and two buttons whose
upload/folder handlers transition straight to the preview card.

**Scope.** In: `internal/plugins` (plugin.go, store.go, preview.go, http.go, new archive.go /
source.go / ssrf.go), `cmd/mistermorph/consolecmd/serve.go`, `internal/daemonruntime/server.go`,
`web/console-nsh/components/settings/PluginsPanel.tsx`, `web/console-nsh/lib/i18n/index.js`,
`docs/plugins.md`, and the matching Go and Console tests. Out: any new plugin marketplace, any change
to the guard or the approval model beyond the digest, and any signature verification beyond `sha256`.

**Decisions.**
- The staged digest is `sha256:` over sorted `path\0size\0content` records, so the same files always
  give the same commit and the existing approval check keeps working.
- A `.zip` URL is recognised by path suffix first, else by a ranged probe reading the first bytes and
  the `Content-Type`; the probe is bounded and uses the same SSRF-checked client.
- `PreviewArchive` is a distinct method rather than an overload of `Preview`: an upload has no path
  and must never be re-fetched, so `Update` has nothing to do and refuses.
- The manifest list is required for HTTP directory sources: without it there is no way to know what to
  download, and the error names the two alternatives (a `.zip` or a git repository).
- Single-top-level-folder unwrapping only happens when the archive root itself carries no plugin
  files, so a real plugin at the root is never mis-unwrapped.

**Checking.** `go test ./internal/plugins/... ./cmd/mistermorph/consolecmd/... ./internal/daemonruntime/...`,
`gofmt -l .`, `go vet ./...`, `go test ./...`, then in `web/console-nsh` `nsh check` and
`scripts/test.sh`. New Go tests cover: HTTP manifest preview/install/in-place update, missing `"files"`
and missing listed file, path traversal, `.sh` permissions; local `.zip`, remote `.zip`, wrapper-folder
stripping, zip-slip/symlink/size limits, uploaded archive (direct and through the proxy), the GitHub
HTTPS `.zip` fallback when `git` is absent, and SSRF blocking of private/loopback IPs and redirects when
`FromPerson:false`. Console tests cover the clean URL field, the upload flow, the folder flow, and
`Update` visibility for URL vs archive plugins. The Console UI change is not looked at by a person here.

## factory · 2026-12-17 21:20
**Built.** Three commits on `factory/FT314-plugin-install-url-manifest-and-zip`:

- `dd59b506` feat(plugins): git-free HTTP manifest and ZIP archive installation.
  `Record.Kind` (`""`/`"git"`, `"zip"`, `"manifest"`, `"archive"`). New `archive.go` (pure-Go ZIP
  extraction with the safety limits and single-wrapper unwrapping, plus the staged `sha256:` digest),
  `ssrf.go` (private-target checks on every connection and redirect hop for `FromPerson:false`),
  `source.go` (transport classification, HTTP fetching, HTTP manifest trees, GitHub `.zip` fallback).
  Manifest `"files"` parsing, validation and `Load` existence check in `plugin.go`. `Preview`,
  `PreviewArchive` and `Update` route the new kinds; `Preview` re-fetches `zip`/`manifest` and refuses
  `archive` cleanly.
- `f6fb1254` feat(console-nsh): split the `Add plugin` drawer into a clean URL field, a quiet "or"
  divider and `Upload ZIP file` / `Load from folder` buttons, each going straight to the preview card;
  `Update` hidden for `kind === "archive"`; new keys across all 7 locales.
- `4bb6a562` docs(plugins): document `"files"`, the HTTP/ZIP transports, the SSRF rules,
  `POST /settings/plugins/preview-archive` and the new Console flow.

**Decisions.** The staged digest is `sha256:` over the sorted staged files, so the existing
name+source+commit approval check keeps guarding exactly what was approved. GitHub `.zip` fallback
installs are stored with `Kind: "zip"` and the resolved archive URL, so `Update` still works without a
`.git` folder. `PreviewArchive` is a separate entry point rather than an overload of `Preview`: an
upload has no URL to re-fetch, so `Update` has nothing to do and refuses.

**Installs.** None.

**Test result.** `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes.
`nsh check` passes in `web/console-nsh`. `nsh test tests/settings-plugins.test.tsx` passes 9/9.
`web/console-nsh/scripts/test.sh`: 245 files, 228 passed, **17 failed** — every one of them a file this
branch does not touch, failing the same way on a clean `origin/master` worktree at `1ac3c8fc`
(reproduced on `tests/settings-durations.test.tsx`), with nsh hit-testing errors
(`is covered: a press there reaches …`). The installed nsh is 0.9.0; `AGENTS.md` documents 0.8.0. This
is a pre-existing environment mismatch, not a regression from FT314. No `fix:` finding.

**Not checked.** The redesigned Console `Add plugin` drawer was not looked at by a person in a live
window, and no live `github.com` fetch was made (the tests use `httptest` servers and the existing
`clonePreview`/`clonePerson` seams).

## factory · review · 2026-12-17 21:58
head: 6a6c9972577f278e3aac11010ad3ccd455aaf453
verdict: fix
fix:
- [P1] internal/plugins/source.go:322: a chat-sourced (FromPerson:false) git transport reaches an unguarded `git clone`. `classifySource` checks scheme and `validateSSRFURL` before it decides the mode, but for a hostname that is not a literal IP that check only looks at the name, never at where it resolves; `sourceModeGit` then hands `plan.url` to `clonePreview`, which fetches it with `git` outside the SSRF-checked HTTP client, so nothing re-checks the connection or the redirect hops the request makes. Reproduced with `lookupNetIP` stubbed for `rebind.example` -> `127.0.0.1`: `classifySource("https://rebind.example/evil.git", false)` returns `mode=sourceModeGit` with no error, and `fetchPluginSource` hands `https://rebind.example/evil.git` to the clone seam. The invariant the request and `docs/plugins.md` state is that every connection and every redirect hop of a chat-sourced fetch is checked against private/internal targets; a git clone over `https://` whose host resolves to loopback, RFC1918, link-local or CGNAT must be refused (resolve the host with the same `lookupNetIP`/`isBlockedSSRFIP` rule before the clone, and keep the check on the connection the clone actually makes).
notes:
- [P2] internal/plugins/plugin.go:288: `verifyManifestFiles` checks each declared path lexically with `insideRoot` and then `os.Lstat`s only the final component, so a declared path whose intermediate directory is a symlink pointing outside the plugin root passes. For folder and git plugins the declared files must resolve inside the plugin root after symlinks; resolve the containing directory and compare the result against `root`, or refuse a declared path with any symlinked parent.
- [P2] internal/plugins/archive.go:67: zip entry paths keep leading and trailing spaces (`cleanZipEntryPath` does not trim) but the write target goes through `insideRoot`, which does `strings.TrimSpace` (`plugin.go:513`). Entries `data.txt` and `data.txt ` both land on `<root>/data.txt`, and the second silently overwrites the first while `seenFiles` sees two distinct names, so the extracted plugin is not what the manifest declares. Reproduced: a zip with those two entries extracts to a single `data.txt` holding `SECOND`. Path validation, deduplication, writing and the manifest existence check must all use one path spelling.
- [P2] internal/plugins/source.go:139: the GitHub archive fallback reads the ref as the single path segment after `tree` (`parts[3]`), so a branch or tag name containing `/` (for example `github.com/o/r/tree/release/1.2/sub`) is split into the wrong ref and a subdir that does not exist, and the fallback then downloads the wrong version or fails with a confusing error. An install without `git` must resolve the exact requested revision, or refuse clearly when it cannot tell where the ref ends.
- [P3] internal/plugins/transports_test.go:502: the "archive larger than 32 MiB" case feeds `maxArchiveBytes+1` zero bytes, which `extractZip` rejects for not being a zip at all; deleting the size check would leave the test green. The test should build a valid archive whose compressed size passes 32 MiB so it fails only on the size rule.
- [P3] internal/plugins/transports_test.go:760: the blocked-source loop asserts only that `Preview` returns some error, so a network or TLS failure passes it too. It should assert the error is an `ssrfError` (or otherwise names the access policy), as the DNS and redirect cases below it already do.
- [P3] cmd/mistermorph/consolecmd/plugin_archive_proxy_test.go:137: the part that claims to verify the Console's direct API registration for `/settings/plugins/preview-archive` calls the route function straight from `Routes()` and never goes through the Console's own registration or its auth middleware, so it does not test what it says it does. Exercise the real Console handler for that path.

## factory · 2026-12-17 22:33
**Fix round 2.** Two commits on `factory/FT314-plugin-install-url-manifest-and-zip` (branch head now `694a7fb5`), fixing every line of the review's `fix:` list plus its notes. No replan: the round-2 plan of 20:55 still holds, the findings were slips inside it.

- `6992b5ee` fix(plugins): enforce SSRF on git clones, harden paths, and resolve slash refs.
  - **[P1] git transport SSRF.** `classifySource` only name-checked a non-literal host, so a chat-sourced `https://…` git URL reached `git clone` unchecked. Shared `resolveSSRFHost` / `validateSSRFTarget` now back both the HTTP dialer and a pre-clone check, and `clonePreview` became `clonePreviewWithSSRFProxy`: an ephemeral localhost `CONNECT` proxy over `ssrfDialContext`, `NO_PROXY=` / `GIT_CONFIG_GLOBAL=os.DevNull` and `-c http.proxy=… -c http.noProxy=`, so every connection and redirect hop the clone actually makes is checked and refused with `*ssrfError`. This is the local design rework the finding asked for, not a guard bolted on: one rule now covers HTTP fetches and git clones.
  - **[P2] manifest `"files"` symlink parents.** `verifyManifestFiles` resolves `root`, rejects any symlinked or non-directory intermediate segment, and checks `EvalSymlinks` of the containing directory stays inside the resolved root before `Lstat` of the final component.
  - **[P2] ZIP path spelling.** New `insideRootExact` (no `TrimSpace`) is used by `extractZip`, `writeStagedFile` and `verifyManifestFiles`, so validation, deduplication, writing and the existence check share one spelling; `cleanZipEntryPath` / `validateManifestFilePath` reject leading/trailing whitespace per segment, and duplicate detection moved into `validateArchive` before extraction. `data.txt` + `data.txt ` no longer collapse onto one file.
  - **[P2] GitHub fallback slash refs.** `parseGitHubRepoURL` keeps every `/tree/` segment and the fallback probes `(ref, subdir)` splits, escaping each ref segment separately, resolving `release/1.2` + `sub` and refusing clearly when the split is ambiguous (capped at 16 segments).
- `694a7fb5` test(consolecmd): exercise Console handler and auth for preview-archive.
  - **[P3]** the 32 MiB case now builds a real `zip.Store` archive past the limit and asserts the size rule; the blocked-source loop asserts `isSSRFError(err)`; new `TestSSRFProtectionGitTransport` covers pre-clone DNS, rebinding during a real `git clone`, 302 hops to loopback/private hosts, and proxy auth refusals; `TestPluginPreviewArchiveDirectAndThroughProxy` goes through the real `(*server).handler()` and asserts 401 without auth and 200 with a session token.

**Decisions.** SSRF is enforced at both pre-clone and connection time rather than pre-clone alone, so the redirect hops `git` makes are covered; `clonePerson` is unchanged for person-initiated installs. Whitespace is rejected per path segment (internal spaces stay legal) so the same path cannot alias on Windows as well as POSIX. `ParseSource`'s single-segment `Subdir` for git default-branch installs is unchanged; only the git-free fallback resolves multi-segment refs.

**Installs.** None.

**Test result.** `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes. Fresh (`-count=1`): `internal/plugins` 8.4s ok, `cmd/mistermorph/consolecmd` 69.1s ok. No Console frontend file changed this round, so `nsh check` / `scripts/test.sh` were not re-run; the 17 pre-existing `nsh 0.9.0` hit-testing failures in the round-1 record are unrelated to this branch.

**Not checked.** No live `github.com` fetch, and no real remote `git clone`: the slash-ref fallback and the clone rebind/redirect paths run against local `httptest` / TLS servers.

## factory · review · 2026-12-17 22:41
head: 694a7fb50a1cb375acbca01625a80e6d75bc37eb
verdict: pass
notes:
- [P2] internal/plugins/preview.go:198: when the GitHub ZIP fallback installs a subdirectory, the staged digest covers only the plugin subdirectory while the install keeps the whole repository, so editing a sibling file changes what is installed without changing the approved `commit`. The digest must cover every file the install actually keeps.
- [P2] cmd/mistermorph/consolecmd/serve.go:1325: the proxy path forwarding a raw `application/zip` body drops the upload's filename, so the preview's `Source` becomes the fallback `uploaded.zip` instead of the uploaded name. The proxy must pass the filename through; the `multipart/form-data` path keeps it.
- [P3] internal/plugins/store.go:446: a local plugin directory named `example.zip` is recorded as `example`; only archive sources should have the `.zip` suffix stripped, a directory link keeps its own name.
- [P3] internal/plugins/plugin.go:256: the manifest path check rejects ASCII control characters but not Unicode C1 ones; a declared path containing U+009B is accepted. Declared file paths must reject control characters by Unicode category, not by byte range alone.
- [P3] Console test baseline: with the installed nsh 0.9.0, `web/console-nsh/scripts/test.sh` fails 17 files / 32 cases (e.g. `tests/android.test.tsx:163`) on this branch and identically on a clean `origin/master` worktree; the FT314 plugin-panel cases pass 9/9. Pre-existing environment mismatch, not a regression.

## factory · build · 2026-12-18 00:15
**Fix round 3.** Two commits on `factory/FT314-plugin-install-url-manifest-and-zip` (branch head `885865fb`), fixing every note of the review of 22:41. No replan: the round-2 plan of 20:55 still holds, and each finding was a slip inside it, not a flawed local design.

- `2aaf7d80` fix(plugins): hash full staged checkout, preserve dir .zip name, and reject C1 controls.
  - **[P2] staged digest for subdirectory installs.** `Store.Preview` now digests `fetched.checkout`, the whole extracted tree that `adoptWith` moves into `file_state_dir/plugins/<name>`, not only the plugin root under `Subdir`. Editing a sibling file the install keeps now changes `Preview.Source.Commit`, so the `name` + `source` + `commit` approval still covers what is installed. This matches what `PreviewArchive` already did.
  - **[P3] a linked local directory named `example.zip`.** New `defaultRecordName` keeps `filepath.Base(record.Source)` as-is for `record.Linked` (so a folder `example.zip` stays `example.zip`, and an OS path is not split at `?` or `#`), strips `.zip` only for the archive transports (`KindZip`, `KindArchive`) and `.git` only for git transports (`""`, `KindGit`).
  - **[P3] control characters by Unicode category.** The ASCII byte-range test (`r < 0x20 || r == 0x7f`) is now `hasControlChar` over `unicode.IsControl`, shared by `validateManifestFilePath` and `cleanZipEntryPath`, so a declared path or ZIP entry holding `U+009B` is refused like one holding `\x1b` while printable non-ASCII names and format characters stay legal.
- `885865fb` fix(consolecmd): preserve upload filename when proxying raw plugin archives.
  - **[P2] uploaded filename lost through the proxy.** The raw `application/zip` preview path goes through a new `ProxyWithHeaders` on both the in-process and the daemon endpoint client, and `proxyEndpointRequest` forwards an allowlist of upload metadata (`Content-Type`, `Content-Disposition`, `X-Filename`) while upstream `Authorization` and `RemoteHeader` stay strictly the proxy's own. `readArchiveUpload` also accepts a `?filename=` fallback, and the daemon client sends that route through the upload client and its longer timeout, so the preview's `Source` keeps the uploaded file's name instead of the `uploaded.zip` fallback.
- Tests: `internal/plugins/transports_test.go` and `cmd/mistermorph/consolecmd/plugin_archive_proxy_test.go` gained cases for a sibling-file edit in a GitHub ZIP subdirectory fallback, a local `example.zip` folder against a `example.zip` archive file, C1 control rejection next to printable non-ASCII paths, and raw ZIP uploads with `Content-Disposition` / `X-Filename` / no name across both endpoint clients.

**Decisions.** `unicode.IsControl` (category `Cc`) guards both the manifest `"files"` list and ZIP entry paths, so one rule covers both and valid Unicode filenames still pass. Only an explicit allowlist of upload headers crosses the proxy, so a client cannot set `Authorization` or the runtime remote-address header.

**Installs.** None.

**Test result.** `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes. Targeted fresh run (`-count=1`): `internal/plugins` 8.65s ok, `cmd/mistermorph/consolecmd` 71.73s ok. Console: `nsh check` passes and `tests/settings-plugins.test.tsx` passes 9/9 (the 17-file / 32-case nsh 0.9.0 baseline the review named is unchanged and unrelated to this branch).

**Not checked.** No live `github.com` fetch and no live remote `git clone`: the GitHub ZIP fallback and the proxy paths run against local `httptest` servers. No Console UI was opened in a browser or the desktop app.

## factory · review · 2026-12-18 00:22
head: 885865fb6e29ef8ee96a8290547bb8db0227c727
verdict: pass
notes:
- [P2] internal/plugins/source.go:469: with `git` absent, the GitHub archive fallback fetches `…/archive/HEAD.zip` for a repo URL with no `/tree/` ref, and `defaultRecordName` then derives the plugin name from that URL (`KindZip` strips only a `.zip` suffix), so two manifest-less repository-root plugins both install as `HEAD`; the second silently replaces the first (CLI `--yes` included). The install name should stay the repository's identity across transports — e.g. carry the repo name on the fallback's record rather than the short-lived archive URL.


## factory · 2026-12-18 10:06
Merged into `master` at `2fdf7a4c043052fb0fabaa7847d5e0937dbd60f1`. Tagged `v0.3.199`. No linked issues or PRs. Branch retained (clean not configured).
