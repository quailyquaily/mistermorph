---
branch: factory/FT294-nav-reorder-contacts-into-more
round: 2
---
# Reorder jobs/contacts; move contacts entry into More menu on mobile

## lyric · 2026-12-13 06:24
morph ui fix，合并为一个任务处理：

1. jobs 和 contacts 的位置对调。
2. 移动视图下，contacts 入口放到 more 菜单，不再直接出现在 bottom nav。

## factory · plan · 2026-12-13 08:52
Request: (1) swap the positions of jobs (todo) and contacts in the navigation; (2) on the phone, the
contacts entry moves into the More menu and no longer sits in the bottom nav directly.

Behaviour
- Sidebar (wide windows) and the nav's own order: the rows become Chat, Todo, Contacts, Memories,
  separator, Stats, Settings (Todo and Contacts swapped).
- Phone bottom nav slots become Chat, Todo, More, Agent. Contacts is no longer a slot.
- More sheet on the phone lists Contacts first (following the nav order), then Memories, Stats,
  Settings. Pressing it opens the contacts page as before.
- The contacts page is still a navigation root: on a phone its list still shows the bottom nav; an
  open contact still hides it. Only the slot is gone, not the page or its root status.

Scope
- In: `lib/navOrder.ts` (order of NAV_ITEMS_META), `components/frame/MobileBottomNav.tsx`
  (PRIMARY_PAGE_PATHS), and the tests that assert the order or press the old contacts slot.
- Out: any change to how More/agent popups work, and any page's own content.

Decisions
- Keep contacts a full nav page (NAV_TAB_PATHS unchanged in membership, so isMobileNavRoot still sees
  it): only the phone slot moves to More. The swap in navOrder keeps the sidebar and More in step.
- PRIMARY_PAGE_PATHS simply drops "/contacts": everything not primary and not a separator already
  falls into moreItems.
- Order of the three is enforced in one place (navOrder); MobileBottomNav's PRIMARY list stays in the
  same order so More's first row is Contacts.

Checking
- Order assert in tests/nav-motion.test.tsx (NAV_ITEMS_META) updated to the new order.
- Tests pressing id:mobile-nav-contacts on a phone open More then id:mobile-more-contacts.
- Console test run: web/console-nsh/scripts/test.sh.

## factory · 2026-12-13 08:58
Built on `factory/FT294-nav-reorder-contacts-into-more` (head d7fd310a).

What changed
- Navigation order is now Chat, Todo, Contacts, Memories, separator, Stats, Settings
  (lib/navOrder.ts), so the wide-window sidebar and the phone More menu follow it.
- Phone bottom bar is now four slots: Chat, Todo, More, Agent (MobileBottomNav.tsx
  PRIMARY_PAGE_PATHS dropped "/contacts"). Contacts is the first row of the More menu
  (id:mobile-more-contacts). The contacts page is still a navigation root: its list shows the
  bar, an open contact hides it.
- Docs/gallery updated: docs/console/mobile-bottom-nav.md, docs/console/page-transitions.md,
  design/ui-refresh.html (dated note), pages/ui-components/demos/frame.tsx.

Decisions
- Contacts stays a full nav page (NAV_TAB_PATHS unchanged, isMobileNavRoot untouched); only the
  phone slot moved to More.
- Keyboard shortcuts unchanged: Mod+2 still opens Contacts, Mod+3 Jobs (order and shortcuts are
  separate). Coder flagged this; the owner's request was about positions only.

Checking
- nsh check: pass.
- Console suite (scripts/test.sh, JOBS=12): 254 files, 0 failed.
- `test` (gofmt -l . && go vet ./... && go test ./...): gofmt clean, vet clean. One Go test
  fails — cmd/mistermorph/skillscmd TestRemoteSkillInstallMovesTheFetchedFilesIn (skill folder
  mode 0700, want 0755). It fails on base the same way: it is the machine's umask 0077, not this
  change (the same test passes under umask 002). Not fixed on this branch.

Not checked
- The UI was checked by the coder in a Chrome screenshot; no manual review of the phone bar on a
  real device.

Installs: none by hand (nsh built its own declared nsh-extra dependency).

Paths written outside the worktree: /tmp/ft294.jceFsS (throwaway HOME, deleted by the coder),
/tmp/claude-995 (coder log). Written outside dir: /tmp/full-test3.log, /tmp/ltags.txt,
/tmp/rtags.txt, /tmp/tmp.jB7mmoNEa0 (may be other programs').

## factory · review · 2026-12-13 09:38
head: d7fd310a0747863b0d57f2ea72cda20fb030e48a
verdict: fix
fix:
- [P2] web/console-nsh/components/frame/MobileBottomNav.tsx:295: More's rows do not scroll, so the fourth row (Settings) falls outside the sheet and its `overflow-hidden` on a short landscape window. Give them the same capped, scrollable box the agents' list uses (PickerList/Scroll under `contentMax`), and add a landscape test that presses `id:mobile-more-settings`.
notes:
- [P3] web/console-nsh/tests/mobile-bottom-nav.test.tsx:239: the rotation test waits a fixed 300ms instead of watching the layout; it can pass a frame that has not arrived yet.

## factory · 2026-12-13 12:05

Built on factory/FT294-nav-reorder-contacts-into-more (round 2, 2 commits on d7fd310a, head 9fb19f63). Branch pushed.

What was built (fix round: the review's fix: list)
- [P2] More's rows now sit in a scroll box capped at the sheet's room (Scroll `maxHeight: contentMax`, `id:mobile-more-scroll`), as the agents' list does; where they fit the sheet is as tall as its rows (240pt at 390x844) and there is nothing to scroll. On a short landscape window (640x320) Settings is whole when scrolled to and its press opens Settings.
- [P2] New landscape test: a real Console at 640x320, checks Settings starts clipped past the sheet's foot, scrolls `id:mobile-more-scroll`, presses `id:mobile-more-settings`, and checks the app went to /e/default/settings. A second test pins the portrait case (sheet as tall as its rows, no scroll). Without the fix both fail.
- [P3] The rotation test no longer waits a fixed 300ms: it waits until the slots' row is centred in the narrow window and the frames read out are the ones laid out there. Assertions unchanged.
- Docs: design/mobile-popups.md and docs/console/mobile-bottom-nav.md, one line each.

Decisions
- Scroll used directly, not PickerList: PickerList would change More's row style and highlight.
- The cap is contentMax, not contentMax - 16: this sheet has no padding around its rows.
- The landscape test uses 640x320: at 780x360 Settings is only partly cut and a press could succeed there without the fix.

Installs
- None.

Test result
- test (gofmt -l . && go vet ./... && go test ./...): gofmt clean, vet clean, 178 packages ok, 0 failures under umask 002.
- nsh check: pass. Console required run web/console-nsh/scripts/test.sh: 254 files, 0 failed (389s).
- The branch merges cleanly with origin/master.

Not checked
- A real phone, or finger scrolling.
- A build that fills the sidebar.bottom_left slot (empty here).

## factory · review · 2026-12-13 13:41
head: 9fb19f63883a86d1c58df841156915bf505f6e58
verdict: pass
notes:
- [P3] web/console-nsh/components/frame/MobileBottomNav.tsx:297: at 640x320 the sheet is cut just after the Usage row and the scroll bar stays hidden until you scroll or hover, so nothing shows Settings is below. Use `EdgeScroll`/`createScrollEdges`, which fade a cut edge on web and desktop.
- [P3] web/console-nsh/tests/todo-job-bar.test.tsx:127: the comment and assertion still say "five slots on a 390pt phone" (mobile-nav-morph.test.tsx:71-72 too); now four. Stale only; they pass either way.

Round 2 check: both round-1 fixes hold. The More rows scroll in their sheet at 640x320 and 568x320 (a tap on Settings opens /settings, also at the largest font size), and where they fit the sheet is as tall as its rows; the new landscape test fails if the `Scroll` or its `maxHeight` is removed. The rotation test now waits for the turned layout, not 300ms. The request is met: sidebar order Chat, Todo, Contacts, Memories, | Stats, Settings; phone bar Chat, Todo, More, Agent; More lists Contacts first; contacts stays a navigation root. The branch merges cleanly with origin/master (45bdef3e).

Checked by the coder: `test` (gofmt and vet clean; go test 177 packages ok, the one skillscmd failure is the machine's umask 077 and fails the same way on base), `nsh check`, the full Console suite (254 files, 0 failed, 455s; some files passed only on a rerun under load, all from nsh bundler errors). Not checked: real iOS/Android devices and the packaged desktop app; no test covers the inner overflow-hidden of the More scroll box. Note for the owner: Mod+2 still opens Contacts and Mod+3 Jobs, so the keyboard shortcuts no longer match the new sidebar order (kept on purpose).

## factory · 2026-12-13 16:02
Shipped. Merged as e313d7d0 "Merge FT294: Reorder jobs/contacts; move contacts entry into More menu on mobile" into master; tag v0.3.186; pushed atomically. One conflict, the nsh import line of components/frame/MobileBottomNav.tsx: resolved as the union after FT293 — Scroll kept (the More sheet's scrollable rows use it), Text dropped (no use left in the merged file). No linked issue or PR; nothing to close. Branch factory/FT294-nav-reorder-contacts-into-more kept.
