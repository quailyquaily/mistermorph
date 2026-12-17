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
