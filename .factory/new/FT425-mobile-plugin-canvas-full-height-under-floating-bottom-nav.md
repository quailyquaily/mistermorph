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
