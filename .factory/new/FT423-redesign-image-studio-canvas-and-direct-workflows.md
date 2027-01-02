# Redesign Image Studio Canvas with real image previews and standalone generate/edit workflows

## factory · 2027-01-02 19:39

`internal/plugins/builtin/image-studio` currently declares `"surface": "both"` (so it appears in the main Console navigation as a standalone page as well as a chat Canvas), yet its UI (`internal/plugins/builtin/image-studio/canvas/Page.tsx`) is confusing and unusable as an actual Image Studio.

### Verified Problems on `master`

1. **No actual images are shown anywhere**:
   - `Page.tsx` renders zero thumbnails and zero image previews. Both the gallery list (`image-studio-list`) and the inspector (`image-studio-detail`) only display raw monospace IDs (`img_...`), raw local filesystem paths (`/home/.../.morph/cache/images/...`), byte sizes, and timestamps. Users cannot see what any generated or edited image looks like.
2. **Standalone page is a dead end (`<If when={inChat()}>`)**:
   - In `Page.tsx:188`, the prompt input and `Generate` / `Edit Selected` buttons are hidden behind `<If when={inChat()}>` because `generate_in_chat` and `edit_in_chat` were wired purely as chat-turn instructions rather than direct Canvas actions.
   - When a user opens **Image Studio** from the main navigation (`inChat() === false`), there is **no prompt box, no Generate button, no Edit workflow, and no instructions** — only an empty `"No generated or edited images yet"` box and a `"Refresh"` button.
3. **Confusing dual-action composer & developer-log clutter**:
   - Even when docked beside chat, a single text box sits next to two competing buttons (`Generate` and `Edit Selected`), where `selected()` implicitly defaults to `visible()[0]` — making it unclear whether typing a prompt creates a new image or mutates the first item in the list.
   - Primary cards lead with internal `GEN`/`EDIT` tags, raw `item.id`, and raw filesystem paths instead of visual thumbnails and prompts.

### Required Changes

1. **Support safe image previews and direct generate/edit execution from Canvas (`internal/pluginimage` + `canvas/actions.js`)**:
   - Extend `host.image` (`internal/pluginimage/image.go` and `assets/schema/morph-plugin-host.d.ts` + starter/schema tests if `host.image` signature grows) or `host.image.history` / preview reading so the native Canvas page can render actual raster images (`image/png`, `image/jpeg`, `image/webp`) stored in the gallery (for example via bounded data URLs / thumbnails or authenticated Console preview/download URLs that work across web, desktop, and mobile/E2E transports; handle missing/deleted local files gracefully with a clear "File removed from disk" placeholder state instead of failing).
   - Add direct Canvas actions in `internal/plugins/builtin/image-studio/.morph-plugin/plugin.json` and `canvas/actions.js` that execute `host.image.generate` and `host.image.edit` directly and update Canvas state immediately (returning the newly created gallery item so the UI selects and displays it at once), so Image Studio works out of the box as a standalone workbench without requiring an active chat sidebar. (Keep or seamlessly support chat-docked invocation as well if `inChat` is active, without hiding studio controls when standalone.)

2. **Redesign `internal/plugins/builtin/image-studio/canvas/Page.tsx` around a clear, self-explanatory visual workflow**:
   - **Always-available Studio Composer**:
     - Always visible at the top (both standalone and docked).
     - Explicit, unmistakable mode/context:
       - Default mode creates a **New Image** from the prompt.
       - Choosing **"Edit this image"** on any gallery image (or switching to Edit with a chosen source image) clearly shows a source-image chip/thumbnail (`Editing: <thumbnail / prompt snippet>`) with an obvious `×` button to clear back to New Image mode, so the user always knows whether they are generating from scratch or editing an existing image.
     - Clear loading/progress feedback while an image is generating/editing, and clear inline guidance when `status.configured === false` (explaining how to configure the Image model route in `Settings › Models`, disabling the Generate/Edit submit button cleanly instead of failing cryptically).
   - **Visual Gallery + Clean Preview Stage**:
     - Display real visual thumbnails in a clean responsive gallery grid/list alongside concise prompt text and a subtle `Edited` indicator when derived from a parent image.
     - Selecting an image shows a prominent visual preview, the prompt (and collapsible/secondary model-revised prompt when different), clickable parent image lineage (`Edited from …` jumps to the parent item when still in gallery), compact model/format/size metadata, and practical actions: **Edit this image** (loads it into the Studio composer as source), **Reuse prompt** (copies its prompt into the composer), and a subtle collapsible or copyable file path.
     - Empty state (`items.length === 0`) should clearly explain what Image Studio does in one short line (generate new images here, or ask the agent in chat — all generated and edited images appear in this gallery) and focus attention on the prompt box above.
   - Recompile `internal/plugins/builtin/image-studio/canvas/Page.tsx.js` with `cmd/morph-plugin-compiler` so the embedded precompiled bundle matches `Page.tsx` byte-for-byte.

3. **Tests**:
   - Add Go unit tests in `internal/pluginimage` covering direct Canvas `generate` / `edit` actions, preview data/missing-file handling, and unconfigured-route error reporting.
   - Add or update `nsh test` coverage verifying the redesigned `Page.tsx` renders standalone composer controls when `inChat` is `false`, renders image previews, switches cleanly between Generate and Edit-source modes, and compiles with zero `nsh` style warnings.

### Acceptance

- Opening Image Studio standalone from Console navigation immediately presents a clear, usable prompt composer and visual gallery.
- Generated and edited images render actual image thumbnails and detail previews across web, desktop, and mobile/E2E transports.
- Switching between generating a new image and editing an existing image is explicit and unambiguous.
- Precompiled `Page.tsx.js` is up to date, `morph plugins validate` passes, and both `factory.toml` `test` and `web/console-nsh/scripts/test.sh` + `nsh check` pass.
