# Add missing full-bleed plugin logos, fix circular/cut-corner logos, and tighten verbose plugin config copy

## factory · 2027-01-02 19:39

Console renders every plugin logo inside `PluginLogo` (`web/console-nsh/components/plugins/PluginLogo.tsx`), which clips `logo.png` with `objectFit: "cover"` to a continuous squircle plate (`pluginLogoCornersClass("square", size)`), or a circle in Canvas tabs. For the squircle plate to fill cleanly without white wedges or corner seam gaps, every plugin `logo.png` must be a **full-bleed 512x512 opaque square** whose background color/gradient extends all the way into all four corners.

In addition, the recently added built-in plugins have overly wordy, developer-jargon manifest descriptions and setting labels/descriptions that clutter Settings › Plugins and Settings › Channels.

### Verified Current State on `master`

1. **Plugins missing `logo.png` (and `"logo": "logo.png"` in `.morph-plugin/plugin.json`), falling back to the generic `PhPuzzlePiece` icon**:
   - `internal/plugins/builtin/models`
   - `internal/plugins/builtin/web-reader`
   - `internal/plugins/builtin/web-search-ext`
   - `internal/plugins/builtin/image-studio`
   - `internal/plugins/builtin/channel-wecom`
   - `plugins/lead`

2. **Existing `logo.png` files with circular masks or cut/transparent corners that fail to fill the squircle**:
   - `internal/plugins/builtin/channel-mixin/logo.png`: 512x512 RGB (`color_type=2`) with a blue circle drawn over solid `#FFFFFF` corners (`(255, 255, 255)` at 2% and 12% insets), leaving four white corner triangles inside the squircle.
   - `internal/plugins/builtin/channel-wechat/logo.png`: 512x512 RGB (`color_type=2`) with a green circle drawn over solid `#FFFFFF` corners (`(255, 255, 255)` at 2% and 12% insets), leaving four white corner triangles inside the squircle.
   - `plugins/sprint/logo.png`: 512x512 RGBA with pre-baked rounded corners and transparent corner pixels (`alpha = 0`), causing corner clip mismatch against Console's continuous squircle radius.
   - `plugins/swarm/logo.png`: 512x512 RGBA with pre-baked rounded corners and transparent corner pixels (`alpha = 0`), causing corner clip mismatch against Console's continuous squircle radius.

3. **Verbose, jargon-heavy manifest `description` and `config[]` copy in new built-in plugins**:
   - `internal/plugins/builtin/web-reader/.morph-plugin/plugin.json`: 228-char plugin description mentioning `#js_content`, and 219-char `external_markdown_readers` description listing a dozen sites and proxy domains in parentheses; long `label` `"Use External Markdown Readers (Defuddle / Jina)"`.
   - `internal/plugins/builtin/image-studio/.morph-plugin/plugin.json`: internal identifiers leaked into UI labels and descriptions (`"Enable image_generate"`, `"Enable image_edit"`, `"$image_generate"`, `"$image_edit"`, `"llm.profiles"`, `"llm.routes.image"`).
   - `internal/plugins/builtin/web-search-ext/.morph-plugin/plugin.json`: repetitive `"Optional ... API key (api...)"` descriptions and wordy `description` / `fallback_to_public` copy.
   - `internal/plugins/builtin/models/.morph-plugin/plugin.json` and `internal/plugins/builtin/channel-wecom/.morph-plugin/plugin.json`: multi-sentence or over-explained field descriptions compared with concise peer plugins (`channel-telegram`, `mem0`).

### Required Changes

1. **Create full-bleed 512x512 opaque square `logo.png` assets and wire `"logo": "logo.png"`** for:
   - `internal/plugins/builtin/models`
   - `internal/plugins/builtin/web-reader`
   - `internal/plugins/builtin/web-search-ext`
   - `internal/plugins/builtin/image-studio`
   - `internal/plugins/builtin/channel-wecom` (align visual language with `channel-wecom/icon.svg` and peer channel logos)
   - `plugins/lead` (align visual language with `plugins/board`, `plugins/sprint`, and `plugins/swarm`)
   Each logo must fill the entire 512x512 canvas edge-to-edge with an opaque background/gradient (no rounded mask, no circle badge, no outer border/frame) and keep the central mark within a safe inner zone (~58%–68% of canvas width) so it renders cleanly in both squircle (`shape="square"`) and circular Canvas tab (`shape="circle"`) containers.

2. **Convert circular / pre-rounded `logo.png` files to full-bleed 512x512 opaque squares**:
   - `internal/plugins/builtin/channel-mixin/logo.png`: extend Mixin's blue brand gradient edge-to-edge across the full 512x512 square (eliminating the white corners) while preserving the white centered Mixin mark.
   - `internal/plugins/builtin/channel-wechat/logo.png`: extend WeChat's green brand fill/gradient edge-to-edge across the full 512x512 square (eliminating the white corners) while preserving the centered WeChat bubbles mark.
   - `plugins/sprint/logo.png` and `plugins/swarm/logo.png`: extend each plugin's dark background fill edge-to-edge across all 512x512 pixels (`alpha = 255` everywhere, no pre-cut corners).
   - Audit all remaining `internal/plugins/builtin/*/logo.png` and `plugins/*/logo.png` files to ensure none have transparent corners or circular badge masks on white squares.

3. **Rewrite verbose plugin descriptions and config copy into concise, plain user-facing text**:
   - Tighten `description`, `tools.description` (where shown), and every `config[]` entry (`label`, `placeholder`, `description`) in:
     - `internal/plugins/builtin/models/.morph-plugin/plugin.json`
     - `internal/plugins/builtin/web-reader/.morph-plugin/plugin.json`
     - `internal/plugins/builtin/web-search-ext/.morph-plugin/plugin.json`
     - `internal/plugins/builtin/image-studio/.morph-plugin/plugin.json`
     - `internal/plugins/builtin/channel-wecom/.morph-plugin/plugin.json`
   - Style guidelines:
     - Labels must be short human nouns/phrases (e.g. `"Image Generation"`, `"Image Editing"`, `"Model Profile"`, `"WeChat Articles"`, `"External Markdown Readers"` — never internal tool names like `Enable image_generate`).
     - Field descriptions must be at most one short, plain sentence stating only what is non-obvious from the label; omit `description` completely on self-explanatory API key fields when `label` + `placeholder` already say everything (matching `channel-telegram`'s `bot_token`).
     - Never leak internal CSS selectors (`#js_content`), tool sigils (`$image_generate`), or YAML dot-paths (`llm.routes.image`) into user-facing copy; refer to Console UI locations instead (e.g. `Leave empty to use the Image route in Settings > Models.`).

4. **Add automated logo & manifest test coverage**:
   - Add a Go test in `internal/plugins` verifying that every built-in plugin (`internal/plugins/builtin/*`) and every first-party plugin (`plugins/*`) declares `"logo"` in `.morph-plugin/plugin.json`, that the file decodes as a valid 512x512 PNG with 100% opaque pixels at all four corners and diagonal corner insets (rejecting both `alpha < 255` cut corners and circular badges over `#FFFFFF` corners), and passes `plugins.Validate`.

### Acceptance

- Every plugin under `internal/plugins/builtin/*` and `plugins/*` has a full-bleed 512x512 opaque square `logo.png` wired in `.morph-plugin/plugin.json`.
- No circular-on-white or pre-rounded transparent-corner plugin logos remain.
- `models`, `web-reader`, `web-search-ext`, `image-studio`, and `channel-wecom` manifest descriptions and config fields are concise, natural, and free of internal code identifiers.
- Repository test suite (`factory.toml` `test`) and Console checks (`nsh check` and `web/console-nsh/scripts/test.sh` if Console files change) pass.
