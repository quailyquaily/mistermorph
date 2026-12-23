# Page transitions

How the Console (`web/console-nsh`) moves from one page to the next (FT93): which way each
navigation moves, what draws it, what happens to the page going out, and what was checked.

## Behaviour

On phones (the bottom-navigation layout, at most 980 points wide):

- **Further in** (a topic, a settings section, a memory subject, an audit log, a skill, a TODO, a
  contact, the context inspector and its steps, Settings → System → Logs, the skill store): the new
  page slides in from the right over the old one, which drifts a third of the width to the left.
- **Back** (the bar's back arrow, Android's Back button or edge swipe on a page that has that
  arrow, the browser's back button): the reverse. The page going out slides out to the right over
  the page it reveals.
- **Bottom navigation** (the bar and More): the two pages move together, side by side, as tiles of
  a horizontal strip in the navigation's order (Chat, TODO, Contacts, Memories, Stats,
  Settings): to a later page the strip moves left, to an earlier one right. The browser's
  history steps between them replay the step reversed (back) or again (forward); Android's Back
  takes no part there (these pages have no back action, `lib/systemBack.ts`).
- **Solo and the topics opened from it** (FT208): a thread or a topic opened from Solo (a thread's
  card, a chip, the Threads popup) is further in, and the way back to Solo (the bar's back arrow,
  Android's Back, iOS's edge swipe, the browser's back button) is back. The browser's forward
  button into it again is further in too.
- **Solo's overviews** (FT215, `/solo/threads` and `/solo/jobs`): further in from Solo, and a topic
  opened there further in again; their ways back are back. Solo's address and a topic's are equally
  deep, so these navigations say which way they go (`navigate`'s `motion`), and the history replays
  it. A step between them that this run did not record (after a reload) moves nothing.
  In a browser their ways back step the tab's history where the place is the entry before
  (`goBackTo`), so it is there once; opened by its address, the place takes this one's.
- **No motion**: the first page of a run (also after a reload, and for the redirects that lead to
  it), the same page with other data (another topic opened from the topic list's page, another
  agent's copy of the page), the item a page arrives with (an address naming a settings section,
  a skill or a contact, opened within half a second of the page appearing: the page itself already
  slid in), and every navigation when the system asks for reduced motion.
- **The frame changes** (login, setup, the overview of all agents): the new page settles in as it
  did before (6 points up, fading in).

Wide windows (the sidebar layout) keep the Console's page entrance: a new top-level page rises 6
points into place as it fades in, while the old page unmounts immediately. Because list and detail
columns stand side by side, nothing slides horizontally between them:

- **Topics mode**: selecting another topic updates the conversation column immediately.
- **Solo mode**: opening a delegated thread from Solo—or returning to Solo—eases the conversation in
  slightly from its side (`SLIDE_IN`) while Solo's dashboard crosses the window as a single persistent
  view laid out on the opposite side of the conversation (preserving its expanded groups and scroll
  offset in both directions; when the dashboard is closed, the conversation eases in alone).

Only navigations that commit move a page. A navigation whose guard is still running (the session
check, a settings page's unsaved-changes question) moves nothing; one the guard cancels moves
nothing at all. Swipe gestures are not part of this.

## How it is built

- `lib/navMotion.ts` decides which way a navigation moves, from where both pages sit in the
  navigation (`navPosition`: the navigation's page, the depth below it, the frame), and keeps the
  run's history with each step's motion (`MotionHistory`) so a history step replays it. Pure.
- `lib/router.ts` records each committed navigation (`navigation()`: from, to, push / replace /
  history step, motion) in the same batch as the route. The navigation's own controls pass
  `tab: true` (`lib/shell.ts` `goTo`); the order is `lib/navOrder.ts`.
- `components/frame/PageStack.tsx` is the page host (`pages/routes.tsx` `PageView`): a layer per
  page instance, and the slide between two of them (`components/motion/pageSlide.ts`). The frame
  around it (sidebar, bottom navigation, banners, notices) is outside and never moves.
- `components/motion/PaneStack.tsx` is the same slide for pages that switch between a list and one
  of its items within one page instance on phones. The page host sees no new page there; each such
  page moves its own panes (Chat, Settings, Memories, Audit, Skills, TODO, Contacts, the context
  inspector). Their phone bars that belong to the item (Chat's, TODO's, the knowledge pages'
  `MobileBar`) are inside the item's pane, so they move with it.
- Solo and a topic opened from it are both Chat's conversation, so no level of the page changes
  between them. Chat has two panes for a conversation (levels 1 and 2), one of them on screen. The
  navigations above *turn* it (`chatController` `turnConversation`): in one batch with the topic, the
  other pane takes the conversation, and the turn says which way the two slide (`createPaneStack`'s
  `kind`). Every other change of topic, agent or mode stays in the pane it is in. A step of the
  history is told by its way (`navigation().step`), not by the pages' depths, which are equal; such a
  step opens its conversation at once, as a press does, and loads into it.
- There is one chat controller, whose values are the conversation's on screen. A pane reads it
  through `pages/chat/heldView.ts`: the controller itself while the pane has the conversation; after
  that what it last read, and nothing it calls does anything. Its box keeps the height it had.
- A browser puts the scrollers of a restacked view back at their top. Chat's panes are mounted in
  the order of their levels (`inOrder`), so a pane going out keeps its place, and its scroll.

Only `translateX` moves, natively; slides take 280 ms on the Console's easing curve. A page layer
keeps the place in the order it was mounted at: nsh orders siblings by moving their native views, and a
browser puts the scrollers of a moved view back at their top (a conversation went blank as its
slide ended). The page host says which page is in place (`onPresented`, `lib/pagePresented.ts`: null
from a slide's start to its end), and a pane stack whether nothing of it slides (`still`); the phone's
navigation waits for both before it sinks under Solo ([mobile-bottom-nav.md](mobile-bottom-nav.md)).

## The page going out

- It stays mounted until its slide has ended, under or over the new page, then goes.
- It is inert: it takes no presses (`pointerEvents: "none"`), is hidden from assistive tech
  (`accessibilityElementsHidden`, `importantForAccessibility="no-hide-descendants"`, `aria-hidden`
  on the web), and a text field in it loses the focus (and the phone's keyboard goes down) as the
  slide starts. Android's Back registered inside it no longer applies: a page going out gives its
  `onSystemBack` registrations a false `when` (`SystemBackScope`, provided per page layer), and a
  pane going out drops its bar's back (`onBack` undefined while `hidden`), so Back mid-slide goes
  to the page coming in. When that page has no back action of its own (a navigation page's own
  list), Back opens the chat page of the same agent, and from the chat page it leaves the app
  (`setRootBack`, `tests/mobile-root-back.test.tsx`).
- It never reacts to the next page's route: pages read their route with `currentRoute()`, which
  inside a page is that page instance's own (`PageRouteContext`), frozen once it goes out. Pages
  whose item clears with the route (Skills' `?skill=`, the context inspector's steps, a deleted
  contact, Settings' section when Android's Back returns to the sections' address) show it through
  `PaneStack.held`, and Chat lets its topic go only once the conversation has slid out (the topic
  list comes back at once). A page whose route change and level change belong together makes both
  in one `batch`, so `held` sees the level change with the value (Settings' Back).
- A new navigation during a slide drops the obsolete outgoing page at once; the page that was
  coming in turns round from where it is (no jump). A resize, a rotation, a switch between the
  phone and wide layouts, or reduced motion turned on ends a running slide where it ends.
- Dialogs and sheets (`Modal`, `MessageDialog`, the phone's popups, the phone's workspace sheet) are
  not pages: they keep their own motion and are never moved by this.

## Checks

- Headless (`nsh test`): `tests/nav-motion.test.tsx` (directions, navigation order, history
  replay, presentation, slide geometry), `tests/page-stack.test.tsx` and `tests/pane-stack.test.tsx`
  (fixtures whose slide driver holds every slide part-way: both pages during a slide, the outgoing
  page inert with its own route, rapid switches, resize, reduced motion, wide windows),
  `tests/page-transitions.test.tsx` (the real Console: bottom navigation, a page
  further in and back, the browser's back and forward buttons, rapid taps, reduced motion, the wide
  entrance, a chat topic in and out, a cancelled leave), `tests/page-transitions-back.test.tsx` (the
  real Console with every slide stretched to a minute by `tests/slowSlidesConsole.tsx`: Android's
  Back from a settings section, also mid-slide-in, keeps the section on the leaving pane; Back while
  a page slides out over a navigation page is that page's own, to the chat page, not the outgoing
  page's back),
  `tests/mobile-back-subpages.test.tsx` (which pages have a back action at all),
  `tests/chat-solo-transitions.test.tsx` (Solo and its topics, in the real Console with its slides
  held part-way: every way in, every way back, history steps, each pane's own content and draft,
  loading, empty and failed threads, turned round and opened again, a resize, reduced motion).
- Headless steps do not wait for a slide on the system clock: a test that checks a page has gone
  right after a navigation waits for it (`app.waitFor(sel, { state: "gone" })`).
- Chrome (the real Console served by `console serve`, Playwright, 390×844 touch and 1280×800):
  the layers' and panes' positions sampled every frame through each kind of navigation, mid-slide
  screenshots, a settings section left through the bottom navigation (the leaving Settings page
  kept its own section and did not navigate), rapid taps and a rotation mid-slide, taps on the next
  topic 0–400 ms after Back, reduced motion, and before/after screenshots of nine pages on both
  layouts (identical but for clock text).
- Chrome, Solo and its threads (a stubbed API, 390×844 and 360×844 touch, 1280×800): both panes'
  positions, content and scroll sampled every frame for the card, the popup, the back arrow and the
  history's two ways; slowed mid-slide screenshots, light and dark; a history step turned round
  part-way; a rotation, a wide window and reduced motion mid-slide; a thread slow to load.
- Not checked: an Android device or emulator (none on the build machine) and the desktop app's
  GPUI window (no display), nor iOS; they run the same code, the phone apps only the phone layout.
