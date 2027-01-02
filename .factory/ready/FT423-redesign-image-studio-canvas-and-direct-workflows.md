---
branch: factory/FT423-redesign-image-studio-canvas-and-direct-workflows
round: 2
---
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

## factory · plan · 2027-01-02 21:17
Behaviour: standalone Image Studio shows an always-visible Studio Composer, a visual gallery with real thumbnails, and a detail preview. Default composer mode is New Image (prompt + Generate); "Edit this image" switches to Edit mode with a source chip (thumbnail + clear × back to New). Reuse prompt copies the prompt without changing mode. Submit runs a direct Canvas generate/edit action (no chat task needed), selects the new item, and resets to New mode after an edit. Unconfigured route shows Settings › Models guidance and disables submit with a clear error. Missing/deleted files render a "File removed from disk" placeholder per item without failing the gallery; empty gallery explains the studio in one line.
Design: CanvasImageOp previously served only status/history and rejected generate/edit ("requires an active agent tool run"); extend it to carry client/roots/settings (toolsutil.LoadCanvasImageConfig at both call sites: daemonruntime server_plugins.go and consolecmd relay.go), honouring ResolveStudioSettings. gallery.json stays the single record; previews are a bounded projection (thumbnail ≤320px JPEG q70 per item, on-demand preview ≤1024px for the selected item via history preview_id, total capped well under the 1MB canvas state limit), confined to the image roots, with missing=true for gone/escaping files. No new host.image method (JS bridge unchanged); host.d.ts projection fields updated with the code. Direct generate/edit/preview Canvas actions added; generate_in_chat/edit_in_chat kept for docked compatibility. Canvas edits record parent lineage by matching input_path to the gallery.
Scope: internal/pluginimage (+preview.go), toolsutil canvas config, the two CanvasImageOp call sites, host.d.ts, image-studio plugin (plugin.json, actions.js, Page.tsx, recompiled Page.tsx.js, README), Go tests and Console nsh tests. Out: agent image_generate/image_edit behaviour, imagesession semantics, other items.
Decisions: thumbnails embedded in state + on-demand large preview; WebP via x/image (unsupported bitstreams skip preview cleanly, missing=false); Reuse prompt preserves mode; completing an edit resets to New Image.
Checking: gofmt/vet/full go test; morph plugins validate; morph-plugin-compiler byte parity for Page.tsx.js; nsh check + targeted nsh test for the new image-studio tests. Live browser eyeball not done (headless).

## factory · 2027-01-02 21:17
Built on factory/FT423-redesign-image-studio-canvas-and-direct-workflows at 7ff7b019c (one commit: feat(image-studio): add standalone generate/edit Canvas actions and visual gallery previews).
CanvasImageOp now serves direct generate/edit (enforcing plugin/generate/edit settings, clear unconfigured error, gallery parent lineage by path) via toolsutil.LoadCanvasImageConfig wiring at both runtime call sites. New preview.go projects confined PNG/JPEG/WebP gallery files to bounded JPEG thumbnails (≤320px) plus an on-demand ≤1024px preview for the selected item, capped at 720KB total embedded data, missing=true for deleted/escaping files; gallery.json stays free of preview bytes. plugin.json/actions.js gained direct generate/edit/preview actions (generate_in_chat/edit_in_chat kept). Page.tsx redesigned: always-visible composer, explicit New/Edit modes with source chip and ×, unconfigured guidance, progress while running, visual thumbnails, detail preview with clickable parent lineage, collapsible revised prompt and path, Edit this image / Reuse prompt, missing-file placeholders. Page.tsx.js recompiled (manager re-verified byte parity). host.d.ts projection fields (preview_id, entry_id, width/height/missing/thumbnail_data_url/preview_data_url) updated with the code; JS host bridge unchanged.
Decisions: as in plan (thumbnails in state + on-demand preview via history preview_id; WebP unsupported bitstreams skip preview with missing=false; Reuse prompt preserves mode; edit completion resets to New Image).
Installs: none.
Tests: coder ran full gofmt/go vet/go test ./... — PASS; nsh check — PASS; nsh test tests/image-studio.test.tsx — PASS (5/5). Manager re-ran gofmt/vet + targeted packages (pluginimage, pluginjs, plugins, daemonruntime, toolsutil, consolecmd) — PASS, and compiler byte parity — PASS.
Not checked: live visual eyeball in a real browser (verified via headless nsh tests); full web/console-nsh/scripts/test.sh suite skipped because no shared Console app files changed (only new test + fixture added).
Written outside dir: concurrent test throwaways appeared in /tmp during the run (recorded in outside); throwaway HOMEs/caches stayed under TMPDIR.

## factory · review · 2027-01-02 21:38
head: 7ff7b019c341666f7ed2fe72f9c4f0e8339e1803
verdict: fix
fix:
- [P1] internal/plugins/builtin/image-studio/canvas/Page.tsx:263: once the thumbnail budget is exhausted the page refuses to request the on-demand large preview for items without a thumbnail (branch's own 60-item case: 59 decodable images, only 42 get thumbnails), and switching A -> B -> A never reloads A's large preview after it was replaced because `requestedPreviews` blocks it; any existing decodable image must be able to load its on-demand preview when selected.
- [P1] internal/toolsutil/image_register.go:167: when the plugin-specified profile/profile route resolution fails (e.g. profile deleted) but the default OpenAI/Gemini config still has a valid key, the code falls back to the default config and reports configured=true, so a direct edit can send the user's source image to the wrong provider; an explicit profile/route resolution failure must stop with a clear error instead of silently falling back.
notes:
- [P2] internal/pluginimage/image.go:755: the 720 KiB cap counts only image data, not prompts/revised prompts/other metadata, so 60 long-prompt records can push state.json over the 1 MiB Canvas limit; the full serialized state must satisfy the Canvas size limit.
- [P2] internal/plugins/builtin/image-studio/canvas/Page.tsx:149: pre-existing gallery state (old shape with status but no thumbnails) is not auto-refreshed on first load after upgrade, so existing images all show preview unavailable; first load should detect the old state and restore previews.
- [P3] internal/pluginimage/image_test.go:365: direct-operation tests cover normal generate/edit, unconfigured, and path rejection but do not directly assert generate/edit-disabled rejection or that persisted gallery.json contains no preview bytes (code inspection confirms both are implemented).
- [P3] web/console-nsh/tests/chat-detail-panel.test.tsx:909: waits for second chat-context-notice and times out; reproduced identically on local origin/master, baseline failure, not caused by this branch.
- [P3] web/console-nsh/tests/chat-escape-stop.test.tsx:354: waits for chat-composer-suggestions and times out; reproduced identically on local origin/master, baseline failure, not caused by this branch.
Reviewer (Codex) ran: gofmt/vet/go test ./... PASS; pluginimage targeted tests 3/3 PASS; morph plugins validate PASS; Page.tsx.js recompile byte-identical; nsh check PASS; image-studio nsh tests 5/5 PASS; full web/console-nsh/scripts/test.sh 279 files with the 2 baseline failures noted above (both reproduced on origin/master). Installs: none (no non-pinned installs). Not checked: live browser/desktop/mobile visual rendering and real image-provider requests (verified via test clients/headless tests).
## factory · 2027-01-03 02:10
Fix round 2 built on factory/FT423-redesign-image-studio-canvas-and-direct-workflows at 74ed1ddf6 (one commit: fix(image-studio): harden on-demand previews, route errors, and canvas state budget).
Addressed both P1 findings and the in-scope P2/P3 notes. P1 preview: replaced the permanent requestedPreviews block with single-flight in-flight tracking plus unpreviewableIds (preview_id tagging in actions.js), so any selected decodable image loads its on-demand preview regardless of thumbnail budget and A -> B -> A reloads; Go projection now reserves the selected item's preview+thumbnail first. P1 route fallback: explicit image-studio profile / llm.routes.image resolution failures now leave Configured=false with a clear RouteStatus.Error (host.d.ts updated) instead of silently falling back to the default provider; Page/actions surface status.error and block submit. P2 state budget: projection measures full serialized entries, trims revised_prompt then non-selected prompts on rune boundaries (gallery.json untouched) and validates final state <= MaxCanvasStateBytes. P2 upgrade: first load detecting old state (status, non-missing items, no thumbnail/preview/width/height) auto-refreshes once. P3: direct generate/edit-disabled and clean gallery.json assertions added.
Decisions: optional Error on RouteStatus/ImageRouteStatus; revised prompts trimmed before selected prompts; Page.tsx.js recompiled and Console fixture synced.
Installs: none.
Tests: coder ran gofmt PASS, go vet ./... PASS, go test ./... PASS, nsh check PASS, targeted image-studio nsh test 7/7 PASS, morph plugins validate PASS, compiler byte parity PASS. Manager re-ran gofmt PASS, targeted vet and pluginimage/toolsutil tests PASS, and compiler output matches Page.tsx.js body-for-body (only the precompiled header line differs in raw stdout).
Not checked: live external image-provider endpoints; full unrelated Console test.sh suite beyond nsh check + targeted image-studio test (per task); live browser visual eyeball.
Written outside dir: none new in /tmp during coder call (manager comm check empty); throwaway HOMEs/caches stayed under TMPDIR.

## factory · review · 2027-01-03 02:18
head: 74ed1ddf62d3f4cfb2c95411b99063cf3fc61002
verdict: pass
notes:
- [P2] internal/pluginimage/preview.go:214: with 60 long-text records plus a noisy image, the degraded large preview can still exceed the remaining budget and the selected item only gets its thumbnail; a decodable selected image should get its large preview within the Canvas state size limit. Reviewer reproduced in memory: same 768x768 PNG returns a 402,207-byte preview alone, only a 4,303-byte thumbnail with 60 long-text records.
Previous findings verified: P1 route fallback resolved (explicit profile/route resolution failures now return unconfigured with RouteStatus.Error and block submit; no silent default-provider fallback). P2 full-state budget resolved (serialized-size trimming of revised/non-selected prompts on rune boundaries, final state validated against MaxCanvasStateBytes, covered by tests on both write paths). P2 old-shape first-load auto-refresh resolved and covered. P3 disabled-operation and clean gallery.json assertions resolved. P1 on-demand preview partially: thumbnail-budget refusal and A->B->A reload fixed (single-flight in-flight + unpreviewableIds, preview_id tagging, selected-item budget reserved first), leaving only the P2 budget edge above.
Reviewer (Codex) ran: gofmt -l empty PASS; go vet ./... PASS; go test ./... PASS (178 packages, 19 no tests, 0 fail); nsh check PASS (0 errors, 0 warnings); targeted image-studio nsh test 7/7 PASS, 0 warnings; morph plugins validate PASS; Page.tsx.js recompiled byte-identical; never paths unchanged, git diff --check PASS, worktree clean. Installs: none. Not checked: full web/console-nsh/scripts/test.sh suite (the two prior baseline timeouts not re-run this round), live browser interaction, real image-provider calls. Written outside dir: none.
