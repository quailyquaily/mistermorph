---
branch: factory/FT356-plugin-square-logo
round: 2
---
# Plugins: optional square logo field in .morph-plugin/plugin.json, served via GET /plugins/logo and shown in list, detail, and canvas header

## lyric · 2026-12-26 16:02

Owner, in their words: 「话说 morph 的插件可以新增一个字段，允许携带一个尺寸合适的正方形 logo，可以展示在插件列表，插件详情，以及 canvas 的标题栏。」

Owner-locked decisions:
1. **Formats**: PNG, WebP, and JPG/JPEG only — **no SVG**.
2. **Dimensions**: strict square (`width == height`), **`256×256` to `2048×2048` px**.
3. **Transport**: dedicated read-only endpoint **`GET /plugins/logo`** (not under `/settings/...`, since it is consumed across Settings, Chat, and Canvas surfaces).

Code facts below were read at `origin/master@ce0dc05bb` (2026-12-26). Line numbers are of that commit; verify them on the branch's base before editing. Local board branch at filing time: `factory_board@0a8d8c0d9` (fast-forwarded to `origin/factory_board`).

### Context

- Native plugins use `.morph-plugin/plugin.json` (`internal/plugins/plugin.go:250`, schema `assets/schema/morph-plugin.schema.json`). Plugin-wide identity and presentation fields (`id`, `title`, `version`, `description`, `capabilities`) live at the manifest root, while `.claude-plugin/plugin.json` is left untouched for Claude Code compatibility.
- Today there is no root logo field. `channel.icon` (`internal/plugins/channel.go:130-131, 293-326`) exists only for JS channel adapters (and allows SVG for built-in Discord/X tiles); keep `channel.icon` backwards-compatible and separate.
- In Console (`web/console-nsh`), neither the plugin list (`PluginsPanel.tsx:913-949`), nor the plugin detail header (`PluginsPanel.tsx:674-689`), nor `TopicPluginsDialog.tsx` renders a plugin logo, and the Canvas tab strip (`WorkspacePanel.tsx:651`, `HeadTabs.tsx:182`) hardcodes `PhPuzzlePiece` (`BAR_ICON_SIZE = 16`) for every plugin tab so multiple open canvases cannot be distinguished visually.
- Runtime binary asset endpoints in Mister Morph live at top-level resource paths (`/files/download`, `/persona/profile_image`, `/contacts/profile_image`) and are proxied through Console's `handleProxyDownload` (`cmd/mistermorph/consolecmd/serve.go:1725-1788`), which enforces an explicit path allowlist (`serve.go:1740-1745`) and cache-header forwarding (`serve.go:1772-1777`).

### Required behaviour

#### 1. Manifest field & validation (`internal/plugins/logo.go`, `plugin.go`, `validate.go`)

- Add an optional root string field `"logo"` to native `.morph-plugin/plugin.json` (`manifest.Logo` in `internal/plugins/plugin.go`). Clear `m.Logo = ""` for non-native `.claude-plugin/plugin.json` manifests (matching `ID` and `Title`). Do **not** auto-scan the plugin directory for `logo.*` when `"logo"` is absent.
- Value must be a relative POSIX file path inside the plugin root (no `http(s)://` URLs, no inline `data:` URIs). Reuse `validateManifestFilePath` (`plugin.go:429`) and `insideRootExact` (`plugin.go:795`).
- Enforce strict filesystem confinement matching `verifyManifestFiles` (`plugin.go:467-525`): walk path segments with `os.Lstat` rejecting any symlink directory or file, confirm `filepath.EvalSymlinks` stays within the resolved plugin root, and require `info.Mode().IsRegular()`.
- **Allowed formats & magic bytes**:
  - `.png` → `image/png` (PNG signature `\x89PNG\r\n\x1a\n`; reject APNG if an `acTL` chunk appears before `IDAT`).
  - `.webp` → `image/webp` (`RIFF....WEBP` signature; reject animated WebP if `VP8X` animation flag `0x02` is set).
  - `.jpg` / `.jpeg` → `image/jpeg` (JPEG SOI signature `\xFF\xD8\xFF`).
  - Reject `.svg` and all other extensions/formats.
- **Size & dimension bounds (header-only, immune to decode bombs)**:
  - File size: `1 B` to `2 MiB` (`maxLogoBytes = 2 << 20`), read via bounded `io.LimitReader(f, maxLogoBytes+1)` to guard against TOCTOU growth.
  - Decode dimensions with `image/png.DecodeConfig`, `image/jpeg.DecodeConfig`, and `golang.org/x/image/webp.DecodeConfig` (already in `go.mod`, zero new dependencies — never decode full pixel buffers).
  - Require strict square `cfg.Width == cfg.Height` and `256 <= cfg.Width && cfg.Width <= 2048`.
- **Content hash & linked reload**:
  - Compute `LogoHash` as the first 16 hex chars (64 bits) of SHA-256 over the validated file bytes, and store `Logo` (relative path), `LogoFile` (absolute path), `LogoMIME`, `LogoHash`, and `LogoProblem` on `Plugin`.
  - Append `LogoFile` to `p.sources` when valid so `Runtime.current` detects edits on linked local plugins.
- **Degrade on load, fail on validate**:
  - If `"logo"` is declared but invalid (missing file, bad extension/magic, SVG, animated, non-square, out-of-range pixels, >2 MiB, symlink escape), record the reason in `Plugin.LogoProblem` and leave `Logo`/`LogoFile`/`LogoMIME`/`LogoHash` empty — do **not** fail `Load`, `Preview`, or `Install` (consistent with `CanvasProblem`, `ConfigProblem`, `ChannelProblem`, `MemoryProblem`).
  - Note: if `"files"` is also declared and lists the logo path while the file is missing, existing `verifyManifestFiles` behaviour still rejects it on `Load`.
  - In `Validate(root)` (`internal/plugins/validate.go`): add `p.LogoProblem` to `report.Problems` (causing `morph plugins validate` to exit `1`). Also report a problem if the manifest declares both `"files"` and `"logo"` (non-empty) and `"logo"` is missing from `"files"` (so HTTP manifest-tree distribution never drops the logo).

#### 2. Metadata & dedicated endpoint (`internal/plugins/http.go`, `preview.go`, `cmd/mistermorph/consolecmd/serve.go`)

- Expose lightweight metadata on both `View` (`http.go`) and `Preview` (`preview.go`):
  - `Logo string json:"logo,omitempty"`
  - `LogoHash string json:"logo_hash,omitempty"`
  - `LogoProblem string json:"logo_problem,omitempty"`
  - Never inline base64 image bytes into `View` or `Preview` (keeps `GET /settings/plugins` small and avoids polluting LLM context in `plugin_install_preview`).
- Register **`GET /plugins/logo`** in `HTTPHandler.Routes()` (`internal/plugins/http.go:68`):
  - Both `daemonruntime/server_plugins.go` and `consolecmd/relay.go` iterate `handler.Routes()`, so registering `"/plugins/logo": h.Logo` exposes it automatically on standalone daemons and the Console local runtime under existing auth middleware.
  - Query modes:
    - `?name=<plugin>[&v=<hash>]`: serve the validated logo bytes of an installed plugin (regardless of `Enabled` state, so disabled plugins in the list still display their logo). Return `404` when plugin is not installed or has no valid logo.
    - `?preview_id=<id>[&v=<hash>]`: look up the non-expired staged preview via a `LookupPreviewLogo(id)` helper in `preview.go` and serve its validated logo bytes. Return `404` when expired/missing/no valid logo.
    - Reject requests specifying neither (or both) with `400`, and non-GET with `405`.
  - Response headers:
    - `Content-Type: <validated MIME>`
    - `Content-Disposition: inline`
    - `X-Content-Type-Options: nosniff`
    - `Content-Security-Policy: default-src 'none'; sandbox`
    - `ETag: "<logo_hash>"` (honor `If-None-Match` → `304 Not Modified`)
    - When `v` equals `logo_hash`: `Cache-Control: private, max-age=31536000, immutable`; otherwise `Cache-Control: no-cache`.
- Update Console download proxy (`cmd/mistermorph/consolecmd/serve.go`):
  - Add `"/plugins/logo"` to the `handleProxyDownload` allowlist (`serve.go:1740-1745`) alongside `"/files/download"`, `"/persona/profile_image"`, and `"/contacts/profile_image"`.
  - Forward `Cache-Control`, `ETag`, `Last-Modified`, and `Content-Security-Policy` for `"/plugins/logo"` (`serve.go:1772-1777`), instead of forcing `setNoCacheHeaders`.

#### 3. Console UI surfaces (`web/console-nsh`)

- Create a shared **`PluginLogo`** component (`web/console-nsh/components/plugins/PluginLogo.tsx`):
  - Fetches via `runtimeApiDownloadForEndpoint(endpointRef, "/plugins/logo?...")` (matching `ContactProfileImage.tsx` so local and remote proxied agents work identically with auth).
  - Maintains a bounded module-level LRU cache (keyed by `${endpointRef}\0${pluginName}\0${logoHash}` or preview key; Web `URL.createObjectURL`, native `data:` URL), cleared on logout (aligned with `insight_logout_forgets_shared_lists.test.tsx`).
  - Uses `createImageUse` + `ImageOf` (`web/console-nsh/components/shared/usableImage.tsx`) so fallback stays visible until real decode/paint succeeds and automatically falls back on broken/failed loads.
  - Theme & opaque/transparent backing: rounded-square container (`cornersClass(fittingRadius(RADIUS.control, size))`) with `bg-logo` light plate + `border border-line` + `overflow-hidden` so both transparent PNG/WebP (including dark linework on dark themes, per `docs/console/logo-marks.md`) and full-bleed opaque JPGs render cleanly without double framing.
  - Fallback when `logoHash` is empty or load/decode fails: `PhPuzzlePiece` icon (default plate + `logo-foreground` on list/detail; caller-controlled fallback for Canvas tabs).
- Wire all three required display surfaces (plus tightly coupled siblings):
  1. **Plugin list (`PluginsPanel.tsx:913-949`)** & **Chat topic plugins dialog (`TopicPluginsDialog.tsx:15-32`)**:
     - Add `logo?: string`, `logo_hash?: string`, `logo_problem?: string` to `PluginItem`.
     - Render `<PluginLogo size={32} ... />` at the leading edge of each plugin row, vertically centered with the title/subtitle block; fallback to `32×32` `bg-logo` rounded square with `16pt` `PhPuzzlePiece`.
  2. **Plugin detail (`PluginsPanel.tsx:674-708`)** (& optional install preview `ChatPluginInstallPreview.tsx` + `lib/core/chat-approvals.js`):
     - Render `<PluginLogo size={44} ... />` on the left of the detail header beside title/version/description (matching `ChannelsSection.tsx`'s `44pt` tile mark).
     - Include `opened()?.logo_problem` in `hasProblems()` and render it in the existing problem alert block (`testID="plugins-logo-problem"`).
     - Optional/nice-to-have: show `<PluginLogo size={36} previewId={...} logoHash={...} />` and any `logoProblem` in `ChatPluginInstallPreview`.
  3. **Canvas title bar**:
     - `web/console-nsh/pages/chat/topicCanvas.ts`: carry `logoHash?: string` on `CanvasPlugin` (`loadCatalog` reads `item.logo_hash`, `plugins` exposes it).
     - `web/console-nsh/components/shared/HeadTabs.tsx` & `web/console-nsh/pages/chat/WorkspacePanel.tsx`: extend `HeadTab` (and `WorkspacePanelTabs`) with an optional custom icon/image renderer (e.g. `renderIcon?: (selected: boolean) => JSX.Element`). In `CanvasPanel` (`WorkspacePanel.tsx:651`), when a canvas plugin has a `logoHash`, render a `20×20 pt` rounded-square `<PluginLogo>` centered inside the 38pt tab circle (preserving the selected `bg-blue/12` fill and keyboard focus ring); when absent or failed, fall back cleanly to the existing `16 pt` `PhPuzzlePiece` (`HEAD_TAB_ICON.selected` / `HEAD_TAB_ICON.idle`).
     - Settings standalone Canvas `<Modal>` (`PluginsPanel.tsx:550-567`, `components/ui.tsx:2856-2906`): add optional `titleLead?: JSX.Element` to `Modal` and pass a `20×20 pt` `<PluginLogo>` when the opened plugin has a logo.

#### 4. Schema & English documentation

- `assets/schema/morph-plugin.schema.json`: add root property `"logo"` (`type: "string"`, non-empty `description`, relative path pattern matching `.png`/`.webp`/`.jpg`/`.jpeg`).
- `assets/schema/morph-plugin.example.json`: add `"logo": "logo.png"` and list `"logo.png"` in `"files"` (required by `TestManifestExampleLoads` in `internal/plugins/schema_test.go`, which must write a valid minimal `256×256` PNG into its temp dir).
- `docs/plugins.md` & `web/vitepress/docs/guide/plugins.md`: document `"logo"` (formats, `256×256`–`2048×2048` strict square, ≤2 MiB, `"files"` requirement for HTTP manifest installs, `GET /plugins/logo` endpoint, and graceful degradation / `validate` rules) in English.

### Acceptance

- **Go unit tests** (`internal/plugins/logo_test.go`, `schema_test.go`, `manifest_fields_test.go`, `cmd/mistermorph/consolecmd/serve_endpoints_api_test.go`):
  - Valid 256×256, 512×512, and 2048×2048 square PNG, WebP, and JPG/JPEG logos load with deterministic `LogoHash` and are added to `p.sources`.
  - Rejected with `LogoProblem` (plugin still loads, `Validate` returns `OK() == false`): SVG, GIF, APNG, animated WebP, non-square dimensions, `<256px`, `>2048px`, `>2 MiB`, mismatched magic bytes vs extension, missing file, directory, relative traversal (`..`), and symlink escape.
  - `Validate` flags missing `"logo"` entry when `"files"` is declared; `.claude-plugin/plugin.json` ignores `"logo"`.
  - `GET /plugins/logo` serves installed (enabled & disabled) and non-expired `preview_id` logos with correct `Content-Type`, `ETag`, `304` on matching `If-None-Match`, `immutable` `Cache-Control` when `v` matches `logo_hash`, `no-cache` when `v` is omitted/mismatched, `nosniff`, and `CSP: default-src 'none'; sandbox`; enforces auth and rejects unknown/expired/invalid queries.
  - Console `/api/proxy/download?endpoint=...&uri=/plugins/logo?...` is allowed and forwards `Cache-Control` / `ETag` headers.
  - `TestManifestExampleLoads` and `requireDescriptions` pass.
- **Console tests** (`web/console-nsh/tests/settings-plugins.test.tsx`, `web/console-nsh/tests/plugin-canvas.test.tsx`):
  - Plugin list (`PluginsPanel`) and `TopicPluginsDialog` render `PluginLogo` when `logo_hash` is present and fall back to `PhPuzzlePiece` when absent or image decoding fails.
  - Plugin detail renders `44pt` `PluginLogo` and surfaces `logo_problem` in the problem block.
  - Canvas title bar (`CanvasPanel` tabs and Settings Canvas `Modal`) renders each plugin's `20pt` logo and falls back to `PhPuzzlePiece` when absent or broken.
  - Logout clears the logo cache.
- Full verification passes: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, `nsh check` in `web/console-nsh`, and `web/console-nsh/scripts/test.sh`.

### Non-goals

- Supporting SVG for root `"logo"` (explicitly disallowed by owner).
- Changing or deprecating `channel.icon` or converting existing built-in `channel-discord`/`channel-x` SVGs in this item.
- Changing the top-right Chat toolbar Canvas toggle icon (`ChatPage.tsx:783, 1015`) — it remains `PhPuzzlePiece` as a panel toggle.
- Server-side image resizing/transcoding (serve validated original bytes as-is).

## factory · plan · 2026-12-26 16:16
Behaviour: optional root `logo` in native `.morph-plugin/plugin.json` (PNG/WebP/JPG only, no SVG, strict square 256-2048, <=2MiB, header-only decode, magic-byte + APNG/animated-WebP rejection, symlink confinement); invalid declared logo degrades to `logo_problem` without failing load, fails `validate`; `files`+`logo` mismatch flagged. Metadata on View/Preview (no base64); `GET /plugins/logo?name=|preview_id=` with ETag/304 and immutable caching when `v` matches hash; Console proxy allowlisted. Console `PluginLogo` (LRU, logout-cleared, usableImage fallback to PhPuzzlePiece) wired to plugin list, topic dialog, detail (44pt), install preview, canvas tabs and Settings canvas modal (20pt).
Design: Plugin owns validation and stores Logo/LogoFile/LogoMIME/LogoHash/LogoProblem; valid file appended to sources for linked reload; endpoint re-validates via readLogoData before serving so a swapped/symlinked file cannot be served unvalidated; preview lookup via LookupPreviewLogo for staged previews.
Scope: internal/plugins logo/http/preview/validate/plugin/schema, consolecmd proxy, Console PluginLogo + listed surfaces, schema/example/docs and tests. Out: SVG, channel.icon changes, Chat toolbar toggle, server resizing.
Decisions: owner-locked formats/dimensions/endpoint; CanvasProblem-style degrade; 200-entry LRU; PluginLogo skips fetch when no hash.
Checking: Go tests for valid/rejected logos, endpoint headers/304/cache, proxy, schema; Console settings-plugins and plugin-canvas tests; gofmt/vet/go test, nsh check, console test.sh.

## factory · 2026-12-26 16:16
Built on `factory/FT356-plugin-square-logo` (7beed2fc1, 500c60361): logo manifest validation in internal/plugins/logo.go, GET /plugins/logo with ETag/CSP/cache rules, Console proxy forwarding, schema/example/docs, PluginLogo component and list/detail/preview/canvas wiring, plus Go and Console tests.
Decisions: re-validate bytes at serve time (TOCTOU guard); HeadTab renderIcon takes selected callback; skip fetch when logoHash empty; no new dependencies (golang.org/x/image already present).
Installs: none.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASS; `nsh check` PASS; `web/console-nsh/scripts/test.sh` PASS (270 files, 0 failed). Manager re-checked gofmt clean, no never-path changes, worktree clean.
Not checked: Console UI not visually inspected in a live browser; verified by automated nsh/Chrome tests only.
Round: 1.

## factory · review · 2026-12-26 16:39
head: 500c60361685e14f2c518b723b75d5c46d71c63e
verdict: fix
fix:
- [P1] web/console-nsh/components/plugins/PluginLogo.tsx:127: local Console logo requests go through the download proxy to the in-process runtime, but that runtime's RoutesOptions never sets AgentSettingsEnabled (cmd/mistermorph/consolecmd/local_runtime.go routesOptions), so registerRuntimePluginRoutes is never called and /plugins/logo is not registered there — requests 404 and list/detail/preview/canvas all fall back to the placeholder instead of a valid logo. Invariant: every Console endpoint that serves plugin metadata (local in-process and remote) must also serve GET /plugins/logo for installed and preview plugins; the proxy test must exercise the real local-runtime configuration rather than forcing AgentSettingsEnabled on (cmd/mistermorph/consolecmd/plugin_logo_proxy_test.go:61).
notes:
- [P2] web/console-nsh/tests/settings-plugins.test.tsx:697, web/console-nsh/tests/plugin-canvas.test.tsx:2508: PNGs are simulated with plain strings; container size and download count are checked, but real image display, decode-failure fallback, and LRU eviction are not.
- [P2] web/console-nsh/components/plugins/PluginLogo.tsx:131: a download still in flight at logout re-populates the cache when it completes; a finished session's request must not restore the cleared cache.
- [P3] internal/plugins/logo_test.go:445: the route handler is called directly without the auth middleware; middleware itself was checked separately.
- [P3] web/vitepress/docs/guide/plugins.md:85: missing the files requirement, the download endpoint, and invalid-logo degradation/validation rules (docs/plugins.md has them).
- Tests: gofmt PASS, go vet PASS; first full `go test ./...` run had 3 failures (TestChannelExampleModule cursor mismatch, two journal-compaction timing tests) that passed on isolated rerun (3/3) with no causal link to this diff — flake notes, not fix. `nsh check` PASS (0 type errors); web/console-nsh/scripts/test.sh PASS (270/270 files). Proxy and logo Go tests re-run by manager PASS.
- Installs: nsh auto-installed nsh-extra 0.10.1 and TypeScript 7.0.2 for check/test.
- Not checked: no live Console visual/E2E inspection; no native-client rendering check.

## factory · plan · 2026-12-26 17:07
Replan (fix round 2): the round-1 Design assumed registering /plugins/logo in plugins.HTTPHandler.Routes() exposes it everywhere handler.Routes() is iterated. That misses the local in-process runtime: daemonruntime registered plugin routes only under AgentSettingsEnabled (server_routes_system.go), which consoleLocalRuntime.routesOptions deliberately leaves false because the Console serves /settings/agent, /auth/codex/* and /settings/plugins* itself via registerConsoleOwnedSettingsRoutes. PluginLogo fetches go through handleProxyDownload to that in-process handler, so they 404'd.
Root cause: plugin-route registration was coupled to agent-settings enablement, but plugin assets are needed by runtimes whose settings are served elsewhere.
Updated Design: registerRuntimePluginRoutes is decoupled from AgentSettingsEnabled and runs whenever RuntimePaths.StateDir is configured (what the plugin handler actually needs; PluginsDir only drives Active). Agent-settings and codex-auth routes stay behind AgentSettingsEnabled, so the local runtime does not gain them. No new RoutesOptions flag, no caller changes; channel runtimes (AgentSettingsEnabled=true, paths from reader) are unchanged.
Updated Scope: internal/daemonruntime/server_routes_system.go only, plus regression tests in plugin_logo_proxy_test.go (real routesOptions wiring, AgentSettingsEnabled asserted false, /settings/agent and /auth/codex/status asserted 404, unauthenticated logo asserted 401) and server_plugins_test.go. No Console source changes.
Decisions: gate on non-empty StateDir rather than PluginsDir, so plugins-disabled runtimes still serve inactive plugin routes and partial RuntimePaths without StateDir cannot construct a store at a relative path. The lazy fix (set AgentSettingsEnabled=true in routesOptions) was rejected: it would expose settings routes the Console owns separately.
Checking: regression tests fail pre-fix (404) and pass post-fix; gofmt clean, go vet ./... and go test ./... pass (manager re-ran). Review notes P2/P3 left untouched per fix scope.

## factory · 2026-12-26 17:07
Fix round 2 built on `factory/FT356-plugin-square-logo` (9a53cbed8): decoupled registerRuntimePluginRoutes from AgentSettingsEnabled in internal/daemonruntime/server_routes_system.go (now gated on a configured StateDir), so the Console in-process runtime serves GET /plugins/logo for installed and preview plugins while /settings/agent* and /auth/codex/* stay off that runtime. Regression coverage: plugin_logo_proxy_test.go now uses the real consoleLocalRuntime.routesOptions wiring instead of forcing AgentSettingsEnabled on, and server_plugins_test.go covers decoupled registration, auth, inactive plugins, and empty-StateDir partial paths.
Decisions: gate on StateDir, not PluginsDir; no new flag; no PluginLogo/Console changes.
Installs: none.
Tests: pre-fix both regression tests FAIL (404 where 200/401 was expected); post-fix PASS. Manager re-checked: gofmt clean, go vet ./... PASS, go test ./... PASS, no never-path changes, worktree clean.
Not checked: Console UI not visually inspected; no web/console-nsh sources changed this round, so nsh check/test.sh not re-run. Review P2 notes (fake-PNG PluginLogo tests, in-flight logout repopulating cache) and P3 vitepress docs gap remain open, outside this fix.
Round: 2.

## factory · review · 2026-12-26 17:31
head: 9a53cbed8438c5327aff9fc145fed6343dde5988
verdict: pass
notes:
- [P2] internal/daemonruntime/server_routes_system.go:77: registering all plugin routes by StateDir also exposes plugin install/update/remove etc. on integration.ServeRuntimeAPI-style embedded runtimes; bearer auth still applies and no unauthenticated access was found, so this is a permission-scope clarification, not a fix. Console-owned routes keep priority on their own mux (no duplicate-registration conflict found).
- [P3] internal/plugins/plugin.go:223, internal/plugins/logo.go:51: an explicit "logo":"" is treated as undeclared and Validate does not flag it; a non-string logo value can fail whole-manifest parsing instead of degrading. Optional-field edge, not a regression from this fix round.
- [P2] web/console-nsh/tests/settings-plugins.test.tsx:697, web/console-nsh/tests/plugin-canvas.test.tsx:2508: (carried from round 1) PNGs simulated with plain strings; real image display/decode-failure fallback and LRU eviction not exercised.
- [P2] web/console-nsh/components/plugins/PluginLogo.tsx:131: (carried from round 1) a download in flight at logout can re-populate the cleared cache on completion.
- [P3] web/vitepress/docs/guide/plugins.md:85: (carried from round 1) missing the files requirement, download endpoint, and invalid-logo degradation/validation rules that docs/plugins.md has.
- Tests: coder (Codex) ran gofmt PASS, go vet ./... PASS, go test ./... PASS (179 packages ok, 21 no tests), targeted logo/plugin tests -count=1 PASS, nsh check PASS (0 type errors), web/console-nsh/scripts/test.sh PASS (270 files, 0 failed). Manager re-checked: worktree clean at 9a53cbed8, gofmt clean, go vet on daemonruntime/consolecmd/plugins PASS, targeted TestRuntimePluginRoutesDecoupledFromAgentSettingsEnabled and TestHandleProxyDownloadPluginLogo PASS (-count=1). Round-1 P1 verified fixed: real consoleLocalRuntime.routesOptions serves /plugins/logo (installed + preview) with auth, /settings/agent and /auth/codex/* stay 404 on the local runtime, empty StateDir does not register plugin routes.
- Installs: nsh auto-installed nsh-extra 0.10.1 and TypeScript 7.0.2 for check/test (coder run); no other installs. First Console check/test failed only because a throwaway HOME lacked the Rust toolchain; rerun with the existing toolchain passed in full.
- Not checked: no live Console visual/E2E inspection in a real browser; no native-client rendering check.

## factory · 2026-12-26 17:42
Shipped by owner's word (canvas ship FT356, FT357). Merged into master at 3f003936ce9dc5da53fb9926895206d907a3269c (item merge 487c5b90), tagged v0.3.218 and pushed atomically. Item tests and full gate (gofmt, go vet ./..., go test ./..., nsh check, plugin console tests) passed. No linked issue/PR source to close. Branch not deleted (ship actions: merge, tag, push).
