# Plugin canvas: prevent duplicate mobile safe-area insets inside embedded canvas WebViews

## lyric · 2026-12-25 23:31

Every `<PluginCanvasView>` (`web/console-nsh/components/plugins/PluginCanvasView.tsx`) in the Console is mounted inside a host container that has already absorbed the device's system safe-area insets (`WorkspaceSheet` via `rightSheetPopupStyle()` in `web/console-nsh/pages/chat/WorkspacePanel.tsx`, Settings `Modal` via `dialogLayerInsets` in `web/console-nsh/components/ui.tsx`, or the app shell frame via `frameInsets` / `iosFrameInsets` in `web/console-nsh/lib/systemInsets.ts`), and sits below a 57pt header bar (`WorkspacePanelTabs` or the modal header). The embedded canvas `<WebView>` never extends under a hardware status bar, display cutout, or bottom navigation/home indicator.

On Android (`android.webkit.WebView`), however, `ViewGroup` dispatches unconsumed window-level `WindowInsets` (`systemBars | displayCutout`, e.g. `top ≈ 46dp`) down to descendant `WebView`s even when the `WebView` sits well below the status bar (`y ≈ 103dp`). When a plugin's canvas HTML includes `<meta name="viewport" content="..., viewport-fit=cover">` (common in pages shared with standalone mobile web views, such as a board page using `--safe-top: env(safe-area-inset-top, 0px)`) and pads elements with `env(safe-area-inset-*)`, Android Chromium's `DisplayCutoutController` exposes the full status-bar and navigation-bar insets into CSS `env(safe-area-inset-*)`. As a result, the status-bar safe-area height is applied a second time inside the canvas below the 57pt canvas header bar (leaving ~46dp of extra blank space above the page header, inside sticky drawer bars, and at the bottom), whereas desktop renders without the extra gap.

### Required behaviour

1. **Backend canvas HTML normalization (`internal/plugins/canvas_claim.go`):**
   - In `canvasDocument`, normalize `<meta name="viewport" ...>` tags in the plugin's HTML so any `viewport-fit=cover` directive (case-insensitive, with optional whitespace around `=`) is stripped from `content` while preserving all other comma/whitespace-separated viewport directives (such as `width=device-width`, `initial-scale=1`).
   - Use proper HTML tokenization (`golang.org/x/net/html`) rather than naive substring replacement so unquoted/single-quoted/double-quoted attributes (`<meta name=viewport content="width=device-width,initial-scale=1,viewport-fit=cover">`), arbitrary attribute ordering (`<meta content="..." name="viewport">`), and case variations are handled accurately, while text inside HTML comments, `<script>`, `<style>`, `<textarea>`, and `<title>` is never modified.
   - Keep `CanvasContentSecurityPolicy` prepended ahead of all author HTML as today, and keep `CanvasView.Revision` computed from the raw entry file bytes.

2. **Console-side normalization and runtime guard (`web/console-nsh/lib/pluginCanvas.ts`, `web/console-nsh/components/plugins/PluginCanvasView.tsx`):**
   - Also strip `viewport-fit=cover` from `<meta name="viewport" ...>` tags in `normalizeCanvas` (skipping HTML comments, `<script>`, and `<style>` blocks so inline script/style text is untouched), so a mobile Console connected to an older remote `morph` agent still renders existing plugins without duplicate safe-area insets on first paint.
   - Pass a small `injectedJavaScriptBeforeContentLoaded` script on `<PluginCanvasView>`'s `<WebView>` that strips `viewport-fit=cover` from `<meta name="viewport">` elements (including if a page's inline script creates or mutates a viewport `<meta>` tag dynamically).

3. **Keep host safe-area ownership intact:**
   - Do not remove or alter `WorkspaceSheet`'s `rightSheetPopupStyle()` or `DialogLayer`'s `dialogLayerInsets`: the outer sheet header and close button still own the real status-bar, cutout, and bottom navigation-bar safe-area padding.
   - Do not weaken `CanvasContentSecurityPolicy` or `allowNavigation`.

### Acceptance

- Go unit tests in `internal/plugins/` verify `canvasDocument` strips `viewport-fit=cover` across quoted and unquoted `<meta name=viewport ...>`, reversed `content`/`name` attribute order, whitespace/case variations (`VIEWPORT-FIT = COVER`), and multiple `<meta>` tags, while preserving other viewport tokens, preserving the leading CSP `<meta>`, and leaving `viewport-fit=cover` literals inside `<script>`, `<style>`, and HTML comments untouched.
- Console tests in `web/console-nsh/tests/plugin-canvas.test.tsx` verify `normalizeCanvas` strips `viewport-fit=cover` across the same HTML cases without altering script/style/comment text, and `<PluginCanvasView>` passes the document-start viewport guard cleanly.
- `gofmt`, `go vet ./...`, `go test ./...`, `nsh check`, and `web/console-nsh/scripts/test.sh` pass.
