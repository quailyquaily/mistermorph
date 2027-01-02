---
branch: factory/FT425-mobile-plugin-canvas-full-height-under-floating-bottom-nav
round: 2
---
# Extend mobile standalone plugin Canvas full-height behind floating bottom nav with bottom inset clearance

## factory · 2027-01-02 20:11

On mobile viewports (`isMobile()`), every standard top-level Console page (`components/ui.tsx` `Page`, `TodoPage`, `ContactsPage`, `MemoriesPage`, `SettingsPage`, `LogsPage`, etc.) lets its scroll viewport fill `flex-1` (100% of the page column height) so `MobileBottomNav` floats **over** the scrolling content, placing `<MobileBarSpacer />` *inside* the scrollable content so the last item can still scroll clear of the floating capsule.

By contrast, `web/console-nsh/pages/plugins/PluginCanvasPage.tsx` places `<MobileBarSpacer />` **outside** `PluginCanvasView` as a fixed-height block sibling at the bottom of `<View class="flex-1 bg-card">`:

```tsx
<View class="flex-1 bg-card" testID="plugin-canvas-page">
  <PluginCanvasView
    endpointRef={endpointRef()}
    plugin={pluginName()}
    topicId=""
    inChat={false}
    sessions={sessions}
    class="flex-1 overflow-hidden"
  />
  <MobileBarSpacer />
</View>
```

Because `<MobileBarSpacer />` sits outside `PluginCanvasView`, the plugin's Canvas container (`<NativeCanvas>` or `<WebView>`) is truncated ~80–90pt above the bottom of the screen with an opaque `bg-card` strip underneath `MobileBottomNav`. Content inside a plugin Canvas cannot scroll behind the floating bottom navigation capsule, breaking visual and layout parity with every other mobile page.

### Required Changes

1. **Make `PluginCanvasPage` full-height behind `MobileBottomNav`**:
   - In `web/console-nsh/pages/plugins/PluginCanvasPage.tsx`, remove the outer sibling `<MobileBarSpacer />` so `PluginCanvasView` occupies the full `flex-1` height of the page column (and align `plugin-canvas-page` background with `bg-paper` so it matches the Shell's paper frame while loading).
   - Pass `bottomInset={mobileBarRoom()}` into `PluginCanvasView` from `PluginCanvasPage.tsx` (`0` everywhere else: chat sidebar/sheet, Settings drawer, desktop layout).

2. **Propagate `bottomInset` reactively into both Native TSX and HTML WebView Canvas sessions**:
   - Extend `CanvasAppearance` (`web/console-nsh/lib/pluginCanvas.ts`, `web/console-nsh/components/plugins/PluginCanvasView.tsx`, `cmd/morph-plugin-compiler/src/ui.tsx`, `assets/schema/morph-plugin-ui.d.ts`, starter examples/tests, and `docs/plugins.md` if appearance fields are documented there):
     - Include `bottomInset: number` (non-negative pixel clearance for floating host chrome at the bottom of the canvas, `0` when none) on `appearance` in `init` and `appearance` messages, updating live whenever `mobileBarRoom()` changes (e.g. phone/desktop resize or bottom bar state changes) without reloading the Canvas.
     - Expose `--morph-bottom-inset: <N>px` in `cssVars.theme` (for Native TSX Tailwind/style usage) and apply `--morph-bottom-inset: <N>px` on `:root` in HTML WebView Canvas appearance injection (`web/console-nsh/lib/pluginCanvas.ts` / `lib/pluginCanvasGuard.js`), so sandboxed HTML plugin pages can also add `calc(<base-pad> + var(--morph-bottom-inset, 0px))` bottom padding.
   - Keep `assets/schema/morph-plugin-ui.d.ts` and `cmd/morph-plugin-compiler/src/ui.tsx` in sync (remember repository rule: schema contract tests fail if `assets/schema/` and compiler/runtime diverge).

3. **Apply bottom inset clearance inside built-in & first-party plugin Canvas scrollers**:
   - Ensure built-in and first-party plugin Canvas pages that render scrollable content in standalone nav mode (`internal/plugins/builtin/models/canvas/Page.tsx` + precompiled `Page.tsx.js`, `internal/plugins/builtin/image-studio/canvas/Page.tsx` + `Page.tsx.js`, and first-party `plugins/{showcase,board,sprint,lead,swarm,achievements,rearview}` Canvas pages where applicable) add bottom scroll clearance from `theme()?.bottomInset ?? 0` / `var(--morph-bottom-inset, 0px)` so their content scrolls underneath the floating mobile bottom nav while still letting the bottom-most controls scroll completely clear above the capsule.

4. **Tests**:
   - Add `nsh test` coverage (e.g. in `web/console-nsh/tests/plugin-nav.test.tsx` or `tests/plugin-canvas.test.tsx`) on a mobile viewport (`390x844`) verifying that:
     - `PluginCanvasView` / `plugin-canvas-page`'s canvas frame spans the full height of the page column (matching `MobileBottomNav`'s bottom edge rather than stopping `mobileBarRoom()` above it);
     - The Canvas receives a positive `appearance.bottomInset` (`mobileBarRoom()`) on mobile standalone `PluginCanvasPage`, `0` on desktop standalone `PluginCanvasPage`, and `0` when mounted inside a chat workspace panel.

### Acceptance

- On mobile viewports, `PluginCanvasView` extends full-height to the bottom of the page frame with `MobileBottomNav` floating over it, matching all other top-level pages.
- Both Native TSX and HTML WebView Canvas sessions receive live `bottomInset` / `--morph-bottom-inset` updates, and built-in/first-party scrollable Canvas pages keep their bottom content scrollable above the floating bottom nav.
- Precompiled native Canvas bundles and `assets/schema/` contracts are in sync, and both `factory.toml` `test` and `nsh check` + `web/console-nsh/scripts/test.sh` pass.

## factory · plan · 2027-01-02 22:30
Behaviour: On mobile standalone PluginCanvasPage, PluginCanvasView fills the full flex-1 page height behind the floating MobileBottomNav (no outer MobileBarSpacer strip, bg-paper ground), receiving bottomInset=mobileBarRoom() reactively. Desktop standalone and chat-docked Canvas get bottomInset=0 and are unchanged. Native TSX Canvas reads theme().bottomInset and token("bottom-inset")/var(--morph-bottom-inset); HTML WebView Canvas gets --morph-bottom-inset on :root. Live changes (resize, bar sink/raise, font scale) update appearance without reload. Scrollable built-in pages (models, image-studio, showcase) add bottomInset to bottom scroll padding so the last control scrolls clear of the capsule; at 0 layout is identical to today. Old hosts without the field default to 0.
Design: CanvasAppearance (pluginCanvas.ts) gains bottomInset:number, clamped finite >=0. PluginCanvasView gains optional bottomInset prop read reactively inside currentAppearance/effect so live appearance messages carry it; cssVars.theme carries "bottom-inset":"<N>px". pluginCanvasGuard.js mirrors validated bottomInset onto :root as --morph-bottom-inset, removed via appliedVars when absent/invalid. morph/ui (ui.tsx) normalizes bottomInset (default 0) and merges both "bottom-inset" and "morph-bottom-inset" into cssVars.theme. morph-plugin-ui.d.ts Appearance synced. Page.tsx scrollers: models paddingBottom gutterY()+inset; image-studio/showcase contentStyle paddingBottom base+inset. Built-in Page.tsx.js recompiled with morph-plugin-compiler.
Scope: PluginCanvasPage.tsx, PluginCanvasView.tsx, pluginCanvas.ts, pluginCanvasGuard.js (+test), cmd/morph-plugin-compiler/src/ui.tsx+main.rs, assets/schema/morph-plugin-ui.d.ts/.example.tsx, docs/plugins.md, models/image-studio Page.tsx+.js, showcase Page.tsx, nsh tests. Out: MobileBottomNav/mobileBar internals, plugins without Page.tsx (board/sprint/lead/swarm/achievements/rearview use canvas/index.html), chat-docked layout.
Decisions: bg-paper confirmed in theme.json matching Shell; both cssVar keys merged in morph/ui because nsh resolves theme keys unprefixed while the HTML guard prepends --morph-; non-finite/negative clamps to 0; only showcase among first-party plugins has Page.tsx.
Checking: gofmt/vet/go test ./...; cargo test in morph-plugin-compiler; nsh check + targeted nsh tests (plugin-nav, plugin-canvas, showcase, nav-motion, mobile-nav-roots, workbench-safe-area, settings-plugins) + pluginCanvasGuard node tests; morph plugins validate for showcase/models/image-studio; compiler byte parity for Page.tsx.js. Live eyeball not done (headless).

## factory · 2027-01-02 22:55
Built on factory/FT425-mobile-plugin-canvas-full-height-under-floating-bottom-nav at 49b9f145e (one commit: feat(console,plugins): extend mobile standalone plugin Canvas full-height with bottomInset clearance).
PluginCanvasPage: removed outer MobileBarSpacer, bg-card -> bg-paper, passes reactive bottomInset={mobileBarRoom()}. CanvasAppearance gained bottomInset (clamped >=0, default 0); PluginCanvasView streams live appearance updates and exposes "bottom-inset" in cssVars.theme. pluginCanvasGuard.js sets --morph-bottom-inset on :root for HTML WebViews (removed when absent/invalid). morph/ui normalizes bottomInset and merges "bottom-inset"+"morph-bottom-inset" into cssVars.theme; morph-plugin-ui.d.ts/example, compiler main.rs tests and docs/plugins.md synced. Scrollers: models paddingBottom=gutterY()+inset, image-studio pb 32+inset, showcase pb 16+inset; built-in Page.tsx.js recompiled. Only showcase among first-party plugins has Page.tsx (others use canvas/index.html, left untouched).
Decisions: bg-paper matches Shell (confirmed in theme.json); both cssVar keys in morph/ui (nsh unprefixed vs guard --morph- prefix); clamp non-finite/negative to 0, old hosts default 0.
Installs: none.
Tests: coder ran cargo test+build in cmd/morph-plugin-compiler PASS; nsh check PASS; nsh build PASS; node pluginCanvasGuard tests PASS; nsh tests plugin-nav 10/10, showcase 2/2, plugin-canvas 74/74, nav-motion 10/10, mobile-nav-roots 11/11, workbench-safe-area 1/1, settings-plugins 12/12 PASS; gofmt/vet/go test ./... PASS; morph plugins validate (showcase/models/image-studio) PASS. Manager re-ran gofmt, go vet ./... and go test ./internal/plugins/... PASS. Compiler byte parity not re-verified by manager (invocation not recovered; coder reported deterministic recompiles, Go tests cover bundles).
Not checked: live visual eyeball on real mobile browser/iOS/Android (headless only); full web/console-nsh/scripts/test.sh web-target run skipped by coder (TMPDIR-length /tmp symlink issue; targeted nsh suites run instead).
Written outside dir: none in /tmp delta during coder call (manager before/after comm empty); coder harness logs under ~/.gemini noted in its report.

## factory · review · 2027-01-02 23:11
head: 49b9f145e8b081917199364ee836b694a5b27cb1
verdict: fix
fix:
- [P1] web/console-nsh/pages/plugins/PluginCanvasPage.tsx:17: removing the outer MobileBarSpacer and extending the Canvas full-height leaves first-party HTML plugins that declare surface both (board, sprint, lead, swarm, rearview) with no consumer of --morph-bottom-inset, so their bottom controls (e.g. Swarm Board input, Rearview Show more after scrolling to the end) sit under the floating MobileBottomNav capsule and cannot scroll clear; every standalone-nav HTML Canvas page must add bottomInset clearance (scroll padding / bottom margin from var(--morph-bottom-inset, 0px)) so its last control scrolls completely clear of the capsule while fixed bottom bars stay operable — this is required change 3 of the original request, which the latest plan's Scope/Out wrongly excluded for plugins without Page.tsx.
notes:
- [P3] web/console-nsh/lib/pluginCanvasGuard.js:97: when bottomInset is missing or non-numeric while cssVars.theme still carries a stale bottom-inset, the HTML side keeps the old value while the native side falls back to 0; both sides should treat invalid/missing input consistently (delete the stale var). The host's normal messages do not trigger this.
- [P3] web/console-nsh/tests/plugin-canvas.test.tsx:3402: the new test covers full height, live mobile/desktop/chat bottomInset, font-scale and breakpoint changes, but does not assert end-of-scroll control position in a real standalone HTML plugin page, which is how the P1 above was missed; the fix round should add that assertion.
- Base failures reproduced on origin/master 1a842078c, not caused by this branch: chat-detail-panel.test.tsx:909 and chat-escape-stop.test.tsx:354 timeouts (scripts/test.sh: headless 2776/2778, Chrome 53/53, Node 101/101 on this branch).
- Verified by the review coder and re-checked by the manager: gofmt/vet/go test ./... PASS (178 packages), cargo test+build PASS, nsh check PASS, pluginCanvasGuard node tests 5/5, targeted nsh suites 120/120, morph plugins validate (showcase/models/image-studio) PASS, no never-path changed. Both recompiled Page.tsx.js bundles (models 70105 bytes, image-studio 27326 bytes) are byte-identical to the committed files. Live visual/touch check on real IOS/Android devices was not done; the HTML occlusion was reproduced in headless Chrome at 390x844 (bottomInset 84px).
## factory · plan · 2027-01-03 02:46
Replan (fix round 2): root cause is round 1's Scope excluding HTML-only plugins, not the host plumbing. Host already streams bottomInset only in standalone nav (0 elsewhere) and the guard already sets --morph-bottom-inset on :root, so no host layout change. Each surface-both HTML plugin gets calc(existing bottom padding + var(--morph-bottom-inset, 0px)) on its own scroller, pixel-identical at inset 0: board main (+ #overlay bottom padding, #toast bottom offset), sprint main, swarm main and in-flow #composer (background extends behind capsule, textarea/Post above it), lead body (document scroller), rearview main (+ .veil bottom padding so the sheet's Copy/Close bar clears). achievements verified topic-default fixed drag-plane, left unchanged. P3 guard: missing/invalid bottomInset now deletes stale bottom-inset. Checking: gofmt/vet/go test ./..., nsh check, guard node tests, targeted nsh suites incl. real-Chrome end-of-scroll geometry (390x844, bottomInset ceiling), morph plugins validate, Go anti-drift contract test that every standalone HTML canvas consumes the var.

## factory · 2027-01-03 02:46
Fix round 2 built on factory/FT425-mobile-plugin-canvas-full-height-under-floating-bottom-nav at 7068c2652 (one commit: fix(plugins,console): add --morph-bottom-inset clearance to standalone HTML Canvas pages).
Board: main padding-bottom 14px+inset, #overlay bottom padding 5vh+inset, #toast bottom 12px+inset. Sprint: main 16px+inset. Swarm: main 12px+inset and #composer 10px+inset (kept in flow; bg extends behind capsule, input/Post above it). Lead: body 24px+inset. Rearview: main 12px+inset and .veil bottom padding 10px+inset so sheet Copy/Close clears. Achievements confirmed topic-default (no surface field -> normalizeCanvasSurface topic), fixed drag plane, bottomInset 0 by design — unchanged. Guard P3 fixed: missing/non-finite/negative bottomInset deletes merged bottom-inset, matching native. Docs: HTML bottom-inset guidance added in docs/plugins.md. New coverage: Go contract test (every standalone HTML canvas consumes var(--morph-bottom-inset,0px)), guard node tests, Chrome web test with fixture locked to swarm/rearview CSS asserting end-of-scroll geometry at 390x844 with bottomInset 118 (live 0 reset), plugin-canvas capsule-ceiling assertion.
Decisions: calc(existing + var(--morph-bottom-inset,0px)) everywhere so inset 0 is pixel-identical; rearview inset on .veil padding not sheet padding so border keeps 10px; no host/MobileBottomNav changes.
Installs: none.
Tests: coder — gofmt/vet/go test ./... PASS, nsh check PASS, guard node tests 6/6 and Console node checks 19/19 PASS, morph plugins validate board/sprint/lead/swarm/rearview/achievements/showcase PASS, targeted scripts/test.sh: web plugin-canvas Chrome 2/2, plugin-canvas 74/74, plugin-nav, canvas-tab-logo, workbench-safe-area, settings-plugins PASS, direct headless Chrome on all five unmodified plugin pages PASS. Manager re-ran gofmt and GOTOOLCHAIN=auto go vet+go test ./internal/plugins/... PASS (162s; plain go needs GOTOOLCHAIN=auto here for go>=1.27.5).
Not checked: live visual/touch on physical iOS/Android (headless only); full 200+ file scripts/test.sh batch run skipped for targeted suites + all node checks.
Written outside dir: none remaining in /tmp delta (manager before/after empty; coder's ephemeral /tmp symlinks/logs removed, verified gone).

## factory · review · 2027-01-03 02:54
head: 7068c26522e48767aa5b212d453e5d25c9c80660
verdict: pass
notes:
- [P2] plugins/swarm/canvas/index.html:51: `main` and the in-flow `#composer` each add the full `var(--morph-bottom-inset, 0px)`, so with the composer visible the inset is reserved twice (coder measured last-post-to-composer gap 19px -> 137px at bottomInset 118; scrolling still clears the capsule, so requested behaviour holds). The composer should carry the reserve when visible and `main` only when it is hidden.
- [P3] web/console-nsh/tests/fixtures/plugin-canvas-bottom-inset-app.tsx:126: the Chrome geometry test uses copied page fragments; node tests lock the four key inset CSS rules but not full layout (e.g. rearview textarea 70vh in fixture vs 50vh real), so the round-1 P3 on real-page geometry is only partly closed. Deleting a plugin's inset rule still fails the Go/node contract tests.
- Rearview sheet buttons overflow at very short viewports (262px available) reproduce on origin/master too; not a branch regression.
- Verified by the review coder: gofmt/vet/go test ./... PASS (GOTOOLCHAIN=auto, 178 packages), nsh check PASS, pluginCanvasGuard node tests 6/6, scripts/test.sh plugin-canvas/plugin-nav/web plugin-canvas 86/86, cargo test 2/2 and build PASS with both recompiled Page.tsx.js bundles byte-identical, real plugin HTML geometry in headless Chrome at 390x844 (bottomInset 118) 5/5 (board/sprint/lead/swarm/rearview end-of-scroll controls clear the capsule ceiling; inset 0 matches baseline). No installs. Live visual/touch on physical iOS/Android and soft-keyboard interaction not checked; full Console suite and the two round-1 base chat timeouts not rerun.
