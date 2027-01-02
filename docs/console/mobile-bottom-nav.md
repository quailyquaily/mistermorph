# Phone bottom navigation

On a phone, the navigation's root pages (Topics or Solo, Jobs, a plugin's workbench, and More's
pages: Contacts, Memories, Usage, Settings) show a permanent, fixed icon-only floating capsule at
the foot of the window (`web/console-nsh/components/frame/MobileBottomNav.tsx`, drawn by the shared
`CapsuleNav` of `web/console-nsh/components/shared/CapsuleBar.tsx`).

The capsule never resizes or animates on page scroll and draws no text captions under its slots.
Full localized text labels appear inside the floating popup sheets opened by **Plugins**, **More**,
and the **agent** slot, and every slot carries its localized accessible name and hover tooltip.
Pages below the navigation (an open topic, a contact, a job, a settings detail) hide the bottom bar
as before, and desktop viewports show the sidebar instead.

## Layout, accessibility, and popup sheets

- **Fixed capsule geometry (`mobileBar.tsx`).** The capsule is permanently **58pt** tall
  (`MOBILE_NAV_HEIGHT = 58`: a **50pt** slot row inset `BAR_INSET = 4` all round, inside a `0.5pt`
  hairline, `BAR_SIDE = 16` minimum side margins, `BAR_BELOW = 8` above the bottom safe-area or
  system inset, and `12pt` list clearance). Enlarged font sizes never grow the capsule.
- **Slots (`mobileNavSlots(width, count)`).** Four slots (or five when a workbench plugin is
  enabled) sit side by side without overlapping, each on whole points up to `NAV_SLOT_MAX = 60`
  (4 slots = `240pt` row / `249pt` capsule from `288pt` upward; 5 slots = `300pt` row / `309pt`
  capsule from `360pt` upward, sharing narrower windows down to `55pt` at `320pt` and `49pt` at
  `288pt`, never below a `44pt` press target; `0` slots gives `rowWidth = 0`).
- **Active pill and glyphs.** A lighter rounded pill (`bg-blue/10`) behind the active slot slides to
  the current destination or open sheet (`240ms`), and the active icon fills in `primary` (idle
  icons use `muted-foreground`):
  - **Primary pages** (Topics / Solo, Jobs): 24pt icons.
  - **More**: 24pt `PhSquaresFour` at rest, or the open More page's 24pt icon while one of More's
    pages is active.
  - **Plugins** (when present): 24pt `PhPuzzlePiece` at rest, or the active plugin's 22pt
    `PluginNavLogo` (image or monogram) centered in a 24pt box with press feedback.
  - **Agent**: bare 28pt `AgentProfileImage` portrait with no extra ring or press fill.
- **Accessible names and tooltips.** Every slot is a `TipButton` whose `label` provides both
  `accessibilityLabel` and a hover `<Tip>`:
  - Primary slots: the localized destination title (`"Topics"` / `"Solo"`, `"Jobs"`).
  - Plugins: `"Plugins"`, or `"<title> · Plugins"` when a plugin workbench is active.
  - More: `"More"`, or `"<title> · More"` when a More destination is active.
  - Agent: `"Agent: <name>"`.
- **Page clearance (`mobileBarRoom()`).** Every root page reserves fixed clearance from the `58pt`
  capsule (`58 + 8 + 12 = 78pt` plus the bottom inset, plus `MOBILE_NAV_HANDLE_HEIGHT = 22` when
  raised over Solo).
- **Popup sheets (`MobileBottomMenus`).** Pressing **More** (`mobile-more`), **Plugins**
  (`mobile-plugins`), or **Agent** (`mobile-agents`) opens the shared floating phone paper
  (`mobileSheetFrame`, up to 62% of the page height, above `mobileBarRoom()`) with full text labels
  on every row. Opening one sheet closes the other two; Escape, Android Back, a scrim press, or
  navigation closes any open sheet.

## The Plugins slot (FT386)

The capsule has four slots (Topics or Solo, Jobs, More, the agent) and, on demand, a fifth:
**Plugins**, between Jobs and More, while the selected agent has at least one enabled workbench
plugin (`canvas.surface` `"nav"` or `"both"`; `pluginNavItems` in `lib/shell.ts`). Without one the
slot is omitted and the capsule has four slots.

- **The slot.** At rest it shows the 24pt puzzle piece (`"Plugins"`). While a plugin's workbench
  (`/e/<ref>/plugins/<name>`) is the page shown, it is the selected slot showing the plugin's 22pt
  logo (or monogram on the logos' plate, `components/plugins/PluginNavLogo.tsx`) in a 24pt box,
  with accessible name and tooltip `"<title> · Plugins"`.
- **Its sheet.** A press opens `mobile-plugins`: the enabled workbench plugins in name order with
  20pt logos and full text titles, followed by **Manage plugins**, which navigates to
  Settings › Plugins.
- **More.** More lists the navigation's own four pages only (Contacts, Memories, Usage, Settings)
  with their icons and full text titles; it never lists a plugin.
- **Page order.** A plugin's workbench sits between Memories and Usage in the pages' order
  (`navPosition` gives it `3.5`, `lib/navMotion.ts`), and two plugins' pages follow each other by
  name, so page transitions move the way the slots read.

On wide windows the same plugins are rows of the sidebar (`components/frame/Sidebar.tsx`,
`docs/plugins.md`).

## Under Solo: one panel that sinks and grows (FT210)

Solo's conversation keeps the navigation accessible while reclaiming vertical space. Instead of
crossfading to a second surface, the navigation's **single panel** (`GlassCapsule` in
`MobileBottomNav.tsx`) translates downward until its destination slots clear the bottom edge while
growing upward into a wider handle strip—preserving one continuous outline, fill, hairline, glass
backdrop, and shadow throughout:

- The resting peek strip sits **24pt** above the bottom safe-area inset (`MOBILE_NAV_PEEK_HEIGHT`),
  constant across font sizes, holding the drag/press handle.
- Destination slots stay anchored at the panel's foot (`50pt` row inside the `58pt` capsule,
  `MOBILE_NAV_SINK_TRAVEL = 58 + 8 + 12 + 22 - 24 = 76pt`), and the handle fades into the grown top
  area.

### Order

1. **The page first.** Pressing Solo on another page moves the pages as always
   ([page-transitions.md](page-transitions.md)); the navigation stays at its `58pt` capsule, its
   slots taking presses, with no handle.
2. **Then the sinking**, as the page host says the page is in place (`lib/pagePresented.ts`) and,
   over the topic list, the conversation's own slide has ended (`PaneStack.still`). That is the
   visual end of the switch, not the route and not the data: a conversation still loading, empty or
   failed sinks it too, and a guard still running does not.
3. **The growing overlaps the sinking.** One number, `progress` (0 up, 1 sunk), is the whole
   position; `navPanelFrame` (`mobileBar.tsx`) reads the outline off it from the fixed `rowWidth`
   and `50pt` `rowHeight`: the panel sinks over the first 85% and grows over the last 80%.
4. **Then the handle**, by its opacity.

Back up (a press on the panel's top, or pulling it up) is the same way in reverse: the handle goes
at once, the grown top contracts, the slots come back. Down again by the handle over the capsule
(`MOBILE_NAV_HANDLE_HEIGHT = 22`), or by pulling the capsule or the handle down: the page does not
move then, so nothing waits.

### State

`mobileNavState` (`lib/shell.ts`) is `none`, `up`, `entering`, `sunk` or `raised`. It is derived,
with no timer: a page switch that is cancelled or replaced changes what it derives from, and nothing
is left to sink the navigation later. Where the navigation did not show before (Solo opened directly
or reloaded, back from a topic), there is no switch to wait for: it is sunk from the first moment.

### Interruptions

Every move starts from what is on screen (`progress`, the reveal, the handle), so a press, a pull or
another page turns it round in place. Asking again for where it is going does nothing. A handle that
has begun to fade comes back only once the panel has its shape. Slots still in the window on the way
down take presses; out of it they take neither presses nor focus. With reduced motion, also when it
is switched on part-way, the panel and its content are there at once, after the page.

### Choices

- **Times**: down 390 ms, up `MOTION_SHEET_IN` (280 ms), the reveal 160 ms in and 80 ms out. The
  whole way keeps the navigation's own curve (slow start, soft landing); the rest of a way turned
  round takes `MOTION_EASE`, shorter with less left.
- **Pulls**: 6 pt of slop, more up or down than sideways, a third of the way or 0.35 pt/ms to go on.
  The distance is the pull's own, so a pull that takes over a move part-way is judged by the finger.
  A touch the system takes away never goes on.
- **The page's foot** (the composer and the end of the history) keeps to the navigation frame by
  frame (`mobileFootRoom`); other pages read `mobileBarRoom`, the room at rest (`78pt` plus bottom
  inset). A page on its way out keeps the room it had.
- **The reach of it**: the strip is cut off at its own foot, so what has sunk never lies over an
  open workbench, and the bottom inset is under the panel once, up and sunk.
- **Names**: the panel's top is the button `"Show navigation"` (`expanded: false`); the handle over
  the capsule is `"Hide navigation"` (`expanded: true`). Keyboard focus moves from one to the other
  as they change places.

## Tests

- `web/console-nsh/tests/mobile-bottom-nav.test.tsx`: fixed `58pt` / `50pt` icon-only slot geometry
  (`NAV_SLOT_MAX = 60`) across 4 and 5 slots from `288pt` to landscape, standard and enlarged font
  sizes, active highlight pill, slot accessibility labels and tooltips, no scroll-driven resize, and
  More / Agent popup sheets with full text labels and scrolling rows.
- `web/console-nsh/tests/plugin-nav.test.tsx`: 5-slot icon-only layout at `390pt` and `320pt`,
  active plugin 22pt logo and monogram with `"<title> · Plugins"` accessible name, and full labels
  inside `mobile-plugins` and `mobile-more`.
- `web/console-nsh/tests/mobile-nav-morph.test.tsx` and
  `web/console-nsh/tests/mobile-nav-sink.test.tsx`: Solo panel outline from fixed `58pt` / `50pt`
  metrics (`249pt` 4-slot capsule width at `390pt`, `MOBILE_NAV_SINK_TRAVEL = 76pt`), page-arrival
  ordering, presses, pulls, mid-way interruptions, and resting clearance.
