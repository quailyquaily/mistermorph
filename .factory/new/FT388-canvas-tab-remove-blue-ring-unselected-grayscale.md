# Console Canvas tabs: remove the selected blue ring and render unselected plugin logos in grayscale

## factory · 2026-12-29 21:56

Requested by the owner to refine the Canvas plugin tab bar introduced in `FT385`:

- Drop the `2pt` blue selection ring (`group-selected:border-blue`) around the selected Canvas tab's circular plugin logo.
- Distinguish active vs inactive Canvas plugin tabs by rendering **unselected** plugin tab logos in **grayscale** (and slightly dimmed so monochrome logos and no-logo puzzle fallbacks also remain clearly distinguishable), while the **selected** plugin tab renders in its natural full color at full opacity with no blue ring around it.

### Current behaviour on `origin/master` (`19f4f9bc1`)

1. `web/console-nsh/components/shared/HeadTabs.tsx:53-71` defines `HEAD_TAB_RING_CIRCLE_CLASS` (`headTabCircleClass("md", true)`) for `HeadTab.ringOnly` tabs:
   - `border-2 border-transparent group-hover:border-line group-active:border-line group-selected:border-blue group-focus-visible:border-foreground`
   - When a topic has only one attached plugin Canvas (or on whichever tab is active), `group-selected:border-blue` permanently draws a bright `2pt` blue border around the plugin's circular logo.
2. `web/console-nsh/pages/chat/WorkspacePanel.tsx:654-674` (`CanvasPanel`) renders each plugin tab with `ringOnly: true` and `CANVAS_TAB_LOGO_SIZE = 34` (`shape="circle"`), ignoring `selected` inside `renderIcon: ({ onLayout }) => (...)` so selected and unselected plugin logos look identical except for that outer blue border (and the subtle bottom hairline sag `HeadTabsRule`).
3. `web/console-nsh/.nsh/types/nsh/types.d.ts:357-358` confirms `nsh` (`0.10.1`) natively supports `ViewStyle.filter` (`"grayscale(1)"` / `"none"`) across Web and native targets alongside `opacity`.

### What to build

1. **Remove the blue selection ring on Canvas plugin tabs (`web/console-nsh/components/shared/HeadTabs.tsx`)**:
   - Update `HeadTab.ringOnly` / `HEAD_TAB_RING_CIRCLE_CLASS` (or rename/replace with a fill-free logo tab mode) so a selected Canvas plugin tab draws **no blue border** (`group-selected:border-blue` removed) and no background tint (`group-selected:bg-blue/12` stays omitted so nothing bleeds under the circular logo).
   - Keep the `38pt` tab circle geometry, subtle pointer feedback on unselected hover/press if appropriate (without adding a ring to the selected tab at rest), and keyboard `:focus-visible` ring (`group-focus-visible:border-blue`, matching `HEAD_TAB_CIRCLE_CLASS` now that `group-selected:border-blue` is gone) so WAI-ARIA keyboard navigation remains clearly visible.
   - Leave standard non-Canvas `HeadTabs` (`HEAD_TAB_CIRCLE_CLASS` used on Contacts, Jobs, etc.) completely unchanged.

2. **Render unselected Canvas plugin tab logos in grayscale (`web/console-nsh/pages/chat/WorkspacePanel.tsx` and/or `PluginLogo.tsx`)**:
   - Use `selected` in `CanvasPanel`'s `renderIcon: ({ selected, onLayout }) => ...`:
     - **Selected (`selected() === true`)**: natural full color (`filter: "none"` / no filter) and full opacity (`1`). Now that the `2pt` permanent selection ring is gone, check whether `CANVAS_TAB_LOGO_SIZE` stays `34` inside the `38pt` circle (preserving room for the `2pt` keyboard `group-focus-visible:border-blue` / hover ring without clipping) and keep `PluginLogo`'s subtle `border-line` inner hairline intact.
     - **Unselected (`selected() === false`)**: apply `filter: "grayscale(1)"` (via `nsh`'s `ViewStyle.filter` / class) paired with muted resting opacity (e.g. ~`0.55`–`0.65`, lifting slightly on `group-hover` / `group-active` so hovering an inactive tab feels responsive). Pairing `grayscale(1)` with muted opacity guarantees clear visual separation both for colorful plugin logos and for monochrome black-and-white logos or no-logo `PhPuzzlePiece` fallbacks.

3. **Update tests (`web/console-nsh/tests/canvas-tab-logo.test.tsx` and `tests/plugin-canvas.test.tsx`)**:
   - Update `tests/canvas-tab-logo.test.tsx` to assert:
     - Canvas plugin tab circles never include `group-selected:border-blue` or `group-selected:bg-blue/12`, while preserving `group-focus-visible:border-blue` for keyboard focus and leaving `HEAD_TAB_CIRCLE_CLASS` unchanged.
     - Selected vs unselected Canvas tab logo rendering applies `grayscale(1)` (and muted opacity) when unselected and full color / full opacity when selected.
   - Run `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`, plus the repository's `test` command.
