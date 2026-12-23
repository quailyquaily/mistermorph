# UI component gallery

A testing page of the Console that shows its colour scheme and lists its reused UI components (the
ones more than one area of the Console uses), for looking at them, pressing them and reading them
in each language and in each theme, on a desktop window and on a phone.

- **Address:** `/__ui-components` (under the Console's base path, for example
  `http://127.0.0.1:9080/__ui-components`), beside the other underscore testing pages
  (`/__boot-preview`, `/__components`). The former address, `/ui-components`, is now an unknown
  address like any other; it does not redirect.
- **No entry:** nothing in the sidebar, the phone's bottom navigation, its More sheet or any menu
  leads to it. Type the address, or open it from `/__debug`, the index of the testing pages
  (`pages/debug/DebugPage.tsx`).
- **Way out:** the page has no navigation and no button of its own to leave by: type another
  address, or go back.
- **Access:** the route is not public. It passes the same guard as every workspace page: a valid
  session (or the login page first, which returns to the gallery), no blocking setup problem, and a
  finished setup. The older public `/__components` address is a different, empty stub and is
  unchanged.
- **Optional start:** `/__ui-components?group=<section id>&q=<text>` opens one section and/or with the
  filter filled in (`group` is one of the ids in `GALLERY_GROUPS`, such as `buttons`, `overlays`,
  `layout`, `motion`). The query is read once; the page does not write it back.

## What is on the page

- A quiet head: the title, two dropdowns (the theme, every one Settings offers, and the
  language) and a filter (by component name or file path, and by a colour token's name or value).
  No description, no labels, no count and no note of the last action: those two are in the head's
  test ids alone (`uig-head.<shown>-of-<all>`, `uig-action.<count>.<action>`), for the tests.
- The colour scheme, in its own section (`Colors` in the index, `?group=colors`; `All` shows
  components only):
  - **Theme tokens**: every token in `theme.json` shared by both palettes, grouped by role (surfaces,
    text, primary and accent, status, lines and states, charts; `pages/ui-components/colors.ts`).
    Each swatch renders with the live token, its name, and its current theme value. Keys read only by
    nsh's built-in components (shadcn names: `background`, `border`, `destructive`, and the
    `*-foreground` aliases equal to `foreground`) also note the equivalent Console token used in app
    code.
  - **Tint steps**: one row per semantic hue (`blue`, `primary`, `info`, `ok`, `warn`, `danger`)
    showing allowed fill and border opacities and each step's intended use
    (`pages/ui-components/colorRules.js`; enforced across sources by `scripts/color-steps.test.mjs`).
  - Filtering matches colour rows by name, and the theme dropdown calls `themeState.setTheme` (just
    like the language dropdown), persisting the choice on the device.
- A section index: a sidebar beside the page on a window wider than 900pt (a row per section with
  its count, drawn as the Settings page's index is), and a row of chips in the head that scrolls
  sideways on narrower ones. `All` shows every section; a row or a chip shows one. When nothing matches, the page says so and offers one button that
  clears the filter and shows every section again.
- Nine sections, by what a component is, not by the page it came from: buttons, fields and
  inputs, tabs and bars, dialogs and popovers, feedback and status, pages and lists and cards,
  icons and marks and profile images, content, motion. A section's count is in the index only.
- Per section: its cards. A card shows one component (its name, its file, labelled variants) or a
  family, so each component is on the page once:
  - a component with the parts drawn inside it (`Page` with `PageBar`, `PageTitle` and
    `BackButton`; `IndexColumn` with `IndexRow`; `DetailCard` with `MoreTrigger`);
  - components that do the same job in different files, side by side (the three `InlineNotice`s,
    `SearchField` and `IndexSearch`, `Toggle` and `SwitchOnly`, `Skeleton` and `Blocks`, the
    dialogs, the sections, the dividers, the profile images).

  In a family's card each part stands under its own name, with its file where the family's files
  differ (the card's head has the file otherwise). A part another part's demo already draws in
  place has no rows of its own; the variant that draws it names it (`leading: BackButton ·
  PageTitle`). The filter finds a family by its title or by any one of its components.

The cards take one column on a phone, two on a wide window and three on a very wide one; demos
marked `wide` take the whole row. A card never grows past the page: tables and variants whose text
does not wrap scroll sideways inside the card (`Wide` in `pages/ui-components/demo.tsx`), and
one-line titles are cut by the component's own fade or ellipsis.

Only the demos near the visible part of the page are mounted (within 600pt of it; `DemoCard` in
`pages/ui-components/UiComponentsPage.tsx`). Many components draw on every frame while they show a
running state (spinners, beams, clocks), wherever on the page they are, and with all of them
mounted the page was slow to scroll and to type in. A card that is away keeps its head and the
height its demo had, so the page does not move; its demo's local state starts over when it comes
back. A test that presses a demo's control brings its card up first, by filtering for its name.

## Languages

The control lists every language the Console has (`LANGUAGES` in
`components/LanguageSelector.tsx`: English, 中文, 日本語) and calls `localeState.setLanguage`, the
same call the Console's own language menu makes, so the choice is the Console's saved language. The
gallery's own strings are in the one catalog (`lib/i18n/index.js`, keys starting with `uig_`),
including strings with values filled in (`{count}`, `{via}`, `{percent}`). Production components shown in the demos use their own
catalog strings, and the fixtures add fixed mixed-script long text to show wrapping and cutting.

## Inventory

`pages/ui-components/inventory.js` lists the Console's reused UI components, by the file each is
in (`FILES`), the families (`FAMILIES`) and the sections with their cards in order
(`GALLERY_GROUPS`). A component in no family is a card of its own. Each component has one demo
(`pages/ui-components/demos/`, by the entry's id), and a card's demo is made of its components'
(`cardDemo` in `pages/ui-components/demo.tsx`); a family member listed as `inside` has none, since
another member's demo draws it.

A component is reused when its file exports it and at least two areas of the Console use it; a
component of the shared kit (`components/shared/`) is reusable by where it is, and is listed once
anything uses it (the capsule navigation of the phone's bottom bar, for one). An
area is a folder of `components/` or `pages/` (`chat`, `todo`, `settings`, `contacts`, …;
`settings-page` counts with `settings`, a file directly in `components/` is `shared`). So the
gallery has the shared kit (`components/ui.tsx`, `components/motion/`, `components/shared/`) and
the parts one feature made that another took up (the chat's job toolbar, whose buttons the Jobs
page uses, the index column of the knowledge pages, the settings fields the Setup page uses).

Not listed, on purpose:

- a page's own parts and file-private components;
- a part only its own feature uses, however many of that feature's files use it;
- whole pages and the app's frame (`Shell`, `Sidebar`, the page stack): they are bound to the
  router and to live data, and are looked at where they are;
- a reused component that cannot be mounted with stand-in props (it reads live stores or calls the
  Console as soon as it mounts, such as `SecretInput`), or that only ever shows inside another
  one's demo.

`scripts/ui-components-inventory.test.mjs` reads the sources and fails when an entry names a
component that is gone or is not exported, when a listed component is no longer reused, and when
an entry has no demo (and is not drawn inside another's), a demo has no entry, or a component is
in no card or in two. It does not ask for every reused component to be
listed: a new component needs no entry, and adding one (with its demo) is a choice.

## What the demos do and do not do

Demos use fixed, synthetic fixtures and local state (`pages/ui-components/demo.tsx`,
`pages/ui-components/demos/`). Every callback a component would use to send, save, approve,
upload, install or navigate ends in a local note (kept in memory, told in the head's test id). Opening
the page asks the Console only what the route guard and the app frame ask on any page; the demos
ask nothing. Known limits, stated plainly:

- `KindProfileImage` reads the endpoint list to find an agent contact's profile image. The fixture contacts
  have none, so nothing is fetched and the result does not depend on that list.
- Some controls act on the device rather than the Console, as they do in production: copy buttons
  write to the clipboard, links in Markdown and in the sign-in dialogs open an `example.com`
  address, `ImageUploadField` opens the device's file picker, and the notice demo uses the
  Console's real notice stack (in memory only).
- Changing the language here changes the Console's language, as the control is the Console's own.

## Buttons: text or a glyph, never both

A Console button shows its label or an icon, not the two side by side.

- `Button` (`components/ui.tsx`) enforces it: given an `icon` it is a square icon button. Its
  `label` is then not drawn; it stays the button's accessible name and is its tooltip (a `title`
  is the tooltip only of a button that has no label). `disabled`, `selected` and `loading` are as
  they were. The busy beam of `loading` is a state, not a glyph: a text button keeps its label
  while it runs.
- The controls that draw their own box follow the same rule: `PlaceholderButton` (the dashed "add"
  row) and the other dashed add buttons show a plus, the path field's Browse part a folder, the
  Logs page's "Load older" a caret, each named by its former label.
- Where the label was a value to read rather than a name, the value is text beside an icon button:
  the release checksum with its copy button, the server's address with its button on the phone's
  login page, and the system and build of a release's download with its download button. The
  Logs page's Follow button is its status mark alone.
- Not buttons, and unchanged: menu rows and menu or select triggers, list and tree rows,
  disclosure rows with a caret, tabs, filter chips, file pills, navigation entries and links.

The `Button` demo shows text buttons and icon buttons apart (variants, sizes, selected, loading);
it has no example with both.

## Sizes and press targets

A finger needs a 44pt target (Apple's guideline), so 44pt is the default height, in every window,
the phone's and the desktop's:

| Control | Default | Smaller sizes |
|---|---|---|
| `Button` | `md` 44pt | `sm` 38pt, `xs` 32pt, `xxs` 24pt |
| `CircleButton`, a bar's back arrow | `lg` 44pt | `md` 38pt, `sm` 32pt |
| `TextField`, `SelectField` | `md` 44pt | `sm` 38pt, `xs` 32pt |
| Toolbar pill | 44pt (38pt toggles) | |
| `CapsuleToolbar`, `compact` | 44pt (36pt buttons) | |
| Head tabs' circle | 44pt | `sm` 38pt |

A control drawn to the default button's height follows it. The composer's round controls are its
own 38pt (`size="md"`): the field is laid out around them.

A control shorter than 44pt takes its presses in the room around it as well (`hitSlop`), up to
44pt; nothing is drawn larger and nothing moves (`lib/touchTarget.ts`):

- a `Button` gets the room above and below it; a square icon button and a `CircleButton` at their
  sides too;
- controls side by side (the toolbar pill's toggles, a compact `CapsuleToolbar`'s buttons) take at
  most half the gap between them, so two targets never overlap;
- a side takes 6pt at most, so the 24pt `xxs` button reaches 36pt, not into the row above it;
- a control given its own `hitSlop` keeps that.

`tests/touch-target.test.tsx` holds the numbers.

## Tests

- `tests/ui-components.test.tsx`: the direct address and its guard (session, login redirect and
  return, setup), the old `/ui-components` address showing the unknown page, the start parameters,
  the quiet head (inside the window at 360pt and 390pt and on a desktop, with nothing but the
  title, the two dropdowns and the filter), no navigation entry on desktop or phone, every inventory entry on the page once, a family's parts and files,
  the index, the filter, the empty state and its reset, the three languages changing in place,
  working local controls and overlays, the phone layout, and that no request is made after the
  page has loaded.
- `scripts/ui-components-inventory.test.mjs`: the inventory against the sources
  (`node --test scripts/ui-components-inventory.test.mjs` in `web/console-nsh`).
