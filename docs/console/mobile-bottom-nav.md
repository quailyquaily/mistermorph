# Phone bottom navigation: expanded and compact

On a phone, the navigation's root pages (Topics, TODO, a plugin's workbench, and More's pages:
Contacts, Memories, Usage, Settings) show the floating capsule at the foot of the window
(`web/console-nsh/components/frame/MobileBottomNav.tsx`, drawn by the shared `CapsuleNav` of
`web/console-nsh/components/shared/CapsuleBar.tsx` with its `expansion`). It has two sizes (FT172):

- **Expanded**: each page's icon with its localized label under it (the `nav_*` titles; More's
  label names the More page that is open, or "More"). This is the starting state.
- **Compact**: the icons alone, in a shorter, narrower capsule (the bar as it was before FT172).

Reading down into a page's content compacts the capsule; going back up expands it again. It never
hides: both sizes keep every destination, the active pill, presses, keyboard access and accessible
names. This does not apply to the desktop sidebar, or to pages below the navigation (a topic, a
contact, a job), which have no bottom bar.

## Rules

The state lives in `web/console-nsh/lib/navScroll.ts` (`stepNavScroll` is the pure reducer the
tests drive).

- **Thresholds.** Expanded, the capsule compacts once the content went **32pt** further down than
  the highest point since it expanded (`NAV_COMPACT_AFTER`). Compact, it expands once the content
  came **24pt** back up from the lowest point since it compacted (`NAV_EXPAND_AFTER`). These are
  net distances, so many small reports add up, and a small reversal only moves inside the band:
  a finger's jitter never flips it. Expanding takes less than compacting so the labels come back
  quickly when the reader turns round, while a short nudge down does not take them away. 32pt is
  about half a list row.
- **The top always expands.** An offset within 1pt of the top is the top, whatever the direction.
  Content too short to go 32pt down (or shorter than its scroller) therefore never compacts.
- **Overscroll is no movement.** Offsets are clamped to what the content reaches
  (`0 … content − viewport`), so an elastic bounce past either end (iOS, a pull at the top for a
  refresh or the hidden search) counts as resting at that end.
- **Which scroller.** Every navigation page's content scroller goes through `useScrollMemory`
  (`web/console-nsh/lib/scrollMemory.ts`), which passes each scroll report on with its area key as
  the source. This covers the list column and the column beside it, so a nested scroller is
  followed when it is the one the reader moves. Only the source that last moved under the reader
  counts; another one taking over starts afresh, expanded, from its own offset.
- **The app's own scrolling is never a direction.** Restoring a remembered place (scroll memory),
  and a scroller pulled back because its content got shorter, are reported as programmatic: they
  only move the turning point of the source already followed, and are ignored from any other.
  Returning to a page that restores a place far down leaves the capsule expanded.
- **Resets.** Any route change (another destination, a Settings section, the navigation shown
  again after a page below it) resets to expanded and forgets the followed scroller and its
  turning point (`resetNavScroll`).

## Layout and motion

- Compact: 58pt tall (50pt slots inset 4pt), slots up to 60pt wide. Expanded: 64pt tall (56pt
  slots: a 24pt icon, a 2pt gap and a 14pt line of 11pt text), slots up to 72pt wide (4 slots =
  288pt row / 297pt capsule where the window has room). Narrow windows share the room equally in
  both states (`mobileNavSlots`); a slot is never narrower than a press target.
- The room pages keep for the bar (`mobileBarRoom`: list spacers, the FAB, the phone sheets'
  position) is always the expanded height, whichever state is shown. The capsule resizing
  therefore never moves page content or a control. The bottom safe-area inset is taken as before.
- The change takes 160ms on the shared ease (`NAV_RESIZE_MS`). The strip sets its target size at
  once and the system eases the layout that follows (`LayoutAnimation`): slot widths, the row's and
  the capsule's size, and each label's height. The labels' fade and the active pill's move take the
  same time as style transitions. With reduced motion it is immediate. Turned round mid-way, it
  goes back from where it is. (It used to be drawn from script, one layout per animation frame; on
  a Pixel 8a each step reached the screen every second frame, beside a list scrolling at the
  display's rate.)
- The agent's slot keeps its portrait and its sheet, and takes no label in either state: it is not
  a destination, and the portrait is its name (its accessible name stays "Agent: …").
- The labels are hidden from assistive technology; each slot's accessible name is its button's
  own, as before, so nothing is read twice.

## The Plugins slot (FT386)

The capsule has four slots (Topics or Solo, Jobs, More, the agent) and, on demand, a fifth:
**Plugins**, between Jobs and More, while the selected agent has at least one enabled workbench
plugin (`canvas.surface` `"nav"` or `"both"`; `pluginNavItems` in `lib/shell.ts`). Without one the
slot is not there and the capsule is the four slots it always was.

- **The slot.** At rest it is a puzzle piece captioned "Plugins". While a plugin's workbench
  (`/e/<ref>/plugins/<name>`) is the page shown it is the current slot: the plugin's logo, 22pt in
  the icons' 24pt box, over the plugin's title, and its accessible name is "<title> · Plugins". A
  plugin without a logo shows its monogram (the first letter or digit of its title on the logos'
  plate, `components/plugins/PluginNavLogo.tsx`). `CapsuleNav` draws a slot's own glyph over its
  caption when it has both; a glyph without a caption (the agent's portrait) is still the whole
  slot.
- **Its sheet.** A press opens the Plugins sheet (`mobile-plugins`), the same floating paper as
  More's and the agent's: the plugins in name order with 20pt logos, then **Manage plugins**, which
  opens Settings › Plugins. One sheet at a time: opening More, Plugins or the agent's closes the
  other two, and any navigation closes all three. The sheet also closes when the window is no
  longer a phone's or the last workbench plugin goes.
- **More.** More lists the navigation's own four pages only (Contacts, Memories, Usage,
  Settings); it never names a plugin or shows the puzzle piece.
- **Widths.** Five slots share the row as any number does (`mobileNavSlots`): 69pt each expanded
  and 60pt compact on a 390pt window, 63pt and 60pt at 360pt, 55pt at 320pt, never under a 44pt
  press target. A long plugin title is cut to one line under its logo (drawn as large as fits
  when the text is enlarged).
- **Page order.** A plugin's workbench sits between Memories and Usage in the pages' order
  (`navPosition` gives it 3.5, `lib/navMotion.ts`), and two plugins' pages follow each other by
  name, so the tiles move the way the slots read.

On wide windows the same plugins are the sidebar's Plugins section (`components/frame/Sidebar.tsx`,
`docs/plugins.md`).

## Under Solo: one panel that sinks and grows (FT210)

Solo's conversation keeps the navigation accessible while reclaiming vertical space. Instead of
crossfading to a second surface, the navigation's **single panel** (`GlassCapsule` in
`MobileBottomNav.tsx`) translates downward until its destination slots clear the bottom edge while
growing upward into a wider handle strip—preserving one continuous outline, fill, hairline, glass
backdrop, and shadow throughout:

- The resting peek strip sits **24pt** above the bottom safe-area inset (`MOBILE_NAV_PEEK_HEIGHT`),
  constant across font sizes, holding the drag/press handle. (Before FT293 removed the composer's
  "can make mistakes" disclaimer across all composers, this peek strip was 40pt.)
- Destination slots stay anchored at the panel's foot, and the handle fades into the grown top area.

### Order

1. **The page first.** Pressing Solo on another page moves the pages as always
   ([page-transitions.md](page-transitions.md)); the navigation stays as it is, its slots taking
   presses, with no handle.
2. **Then the sinking**, as the page host says the page is in place (`lib/pagePresented.ts`) and,
   over the topic list, the conversation's own slide has ended (`PaneStack.still`). That is the
   visual end of the switch, not the route and not the data: a conversation still loading, empty or
   failed sinks it too, and a guard still running does not.
3. **The growing overlaps the sinking.** One number, `progress` (0 up, 1 sunk), is the whole
   position; `navPanelFrame` (`mobileBar.tsx`) reads the outline off it: the panel sinks over the
   first 85% and grows over the last 80%.
4. **Then the handle**, by its opacity.

Back up (a press on the panel's top, or pulling it up) is the same way in reverse: the handle goes
at once, the grown top contracts, the slots come back. Down again by the handle over the
capsule, or by pulling the capsule or the handle down: the page does not move then, so nothing waits.

### State

`mobileNavState` (`lib/shell.ts`) is `none`, `up`, `entering`, `sunk` or `raised`. It is derived, with
no timer: a page switch that is cancelled or replaced changes what it derives from, and nothing is
left to sink the navigation later. Where the navigation did not show before (Solo opened directly or
reloaded, back from a topic), there is no switch to wait for: it is sunk from the first moment.

### Interruptions

Every move starts from what is on screen (`progress`, the reveal, the handle), so a press, a pull or
another page turns it round in place. Asking again for where it is going does nothing. A handle that
has begun to fade comes back only once the panel has its shape. Slots still in the window on the way
down take presses; out of it they take neither presses nor focus. With reduced motion, also when it is
switched on part-way, the panel and its content are there at once, after the page.

### Choices

- **Times**: down 390 ms (as long as the two overlapping moves it replaces, 150 + 240), up
  `MOTION_SHEET_IN` (280 ms), the reveal 160 ms in and 80 ms out, as before. The whole way keeps the
  navigation's own curve (slow start, soft landing); the rest of a way turned round takes
  `MOTION_EASE`, shorter with less left.
- **Pulls** keep the thresholds there were: 6 pt of slop, more up or down than sideways, a third of
  the way or 0.35 pt/ms to go on. The distance is the pull's own, so a pull that takes over a move
  part-way is judged by the finger. A touch the system takes away never goes on. Moves that come
  in the same instant count as one for the speed.
- **The page's foot** (the composer and the end of the history) keeps to the navigation frame by
  frame (`mobileFootRoom`), in place of a room that changed at once and a shift of the composer
  alone: the messages move with the composer, and a reader scrolled up stays where they are. Other
  pages read `mobileBarRoom`, the room at rest. A page on its way out keeps the room it had.
- **The reach of it**: the strip is cut off at its own foot, so what has sunk never lies over an
  open workbench, and the bottom inset is under the panel once, up and sunk.
- **Names**: the panel's top is the button "Show navigation" (not expanded); the handle over the
  capsule is "Hide navigation" (expanded). The keyboard's focus goes from one to the other as they
  change places.

## Tests

- `web/console-nsh/tests/plugin-nav.test.tsx`: the Plugins slot's place among the five at 390 and
  320pt, its sheet and Manage plugins, More's four pages, the current slot's logo, monogram and
  caption, and the four slots without a workbench plugin (with the sidebar's Plugins section).

- `web/console-nsh/tests/mobile-nav-morph.test.tsx`: the panel's outline, the order from another page
  (also with slides a minute long, a slow guard, loading, empty and failed conversations, a compact
  capsule and over the topic list), presses and pulls, turning round, leaving part-way, other topics
  and the desktop, reduced motion, the bottom inset. `tests/navPanelConsole.tsx` reports every
  moment of the panel. `tests/mobile-nav-sink.test.tsx`: what is there at rest.
- Chrome (the built console, 390×844 and 360, 320 and 844 wide, touch): frames of both directions,
  touches taken away by the system, reduced motion switched on part-way, a rotation and the desktop
  layout part-way, the bottom inset, keyboard focus and the accessibility tree. Not checked: a
  phone, a software keyboard, a screen reader.
- `web/console-nsh/tests/mobile-nav-scroll.test.tsx`: thresholds and hysteresis, reversals,
  overscroll clamping, short content, scroller/route resets and restores (reducer), and the real
  console on a phone browser and Android: expanded start, compact on the way down, expanded on the
  way up and at the top, another destination and a restored place, a short list, a topic page, and
  the unchanged desktop.
- `web/console-nsh/tests/mobile-bottom-nav.test.tsx`: slot geometry in both states on narrow,
  large-text and landscape phones, the pill on its slot, More and the agent from either state, More's
  rows scrolling in their sheet on a short phone on its side, and the resize timing with and without
  reduced motion.
