---
branch: factory/FT294-nav-reorder-contacts-into-more
round: 1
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

## factory · plan · 2026-12-13 08:40

Behaviour
- The topic list's default page size halves: the chat list, Solo's pages and the metadata poll all ask 50 topics a page (one shared TOPIC_PAGE_LIMIT), down from 100.
- The "Load older topics" row shows only when the runtime's page carried a next_cursor (more exist); a short first page with no cursor leaves it out. Same rule for Solo's load-older rows.
- The composer's footer note ("<agent> can make mistakes. Check important info.") goes, both under the composer and in a phone's sunk navigation panel. The room that kept the composer clear of the bottom bar / home indicator stays.

Scope
- In: web/console-nsh — pages/chat/chatController.ts, pages/chat/ChatPage.tsx, pages/solo/soloWork.ts, lib/core/topic-metadata.js, and the tests and docs that state the old behaviour.
- Out: the backend, i18n keys (kept, just not rendered), the Android/web build scripts.

Decisions
- Page size 50 for every topic page; the poll and Solo share the number because the poll's answer is Solo's first page, and two sizes would flip "more / no more".
- "More topics?" follows the runtime's next_cursor alone; no client-side count heuristic.
- Removing the note removes the only thing that reserved the home-indicator space on an open topic; the page now reserves it itself (bareFootRoom), so the composer stays 10pt above the indicator.
- Read the item literally: the owner wrote "tasks loaded in a topic", which could mean the conversation history page (CHAT_HISTORY_LIMIT, still 100). This build read it as the topic list's page size, per this plan. If the owner meant the history, that is a one-line change to 50.

Checking
- nsh check, the touched Console test files (scripts/test.sh), and the repo test (gofmt / go vet / go test).
- New cases: the load-older row with lists of 0/3/50/51 topics (desktop and phone), 49/51 threads in Solo, and the composer's clearance over a 34pt inset.

## factory · 2026-12-13 08:50

Built on factory/FT293-topic-list-and-composer-tweaks (2 commits, head a1535900). Branch pushed.

What was built
- Topic page size halved to 50 for the chat list, Solo's pages and the metadata poll, through one shared TOPIC_PAGE_LIMIT in lib/core/topic-metadata.js.
- The load-older row already keyed off the runtime's next_cursor, so no render change was needed; new cases pin the behaviour (list of 0/3/50/51 topics, 49/51 threads in Solo).
- The composer footer note is gone from under the composer and from a phone's sunk navigation panel; chatDisclaimer was removed. On an open topic the note had been the only thing reserving the home-indicator room, so the page now reserves it itself (bareFootRoom): the composer sits 10pt above the indicator, and the same clearance now holds under job toolbars, read-only topics and wide windows.
- Docs updated: docs/console/mobile-bottom-nav.md, docs/feat/feat_20261120_console_local_cache.md.

Decisions
- One page-size constant for the three callers: the poll's answer is Solo's first page, so two sizes would flip Solo between "more" and "no more".
- "More topics?" follows next_cursor alone.
- Side effect to know: pinned topics and search cover only loaded topics, so they now reach 50 back instead of 100 until older pages load.

Installs
- None.

Test result
- nsh check: pass.
- Touched Console test files (JOBS=6, WEB_TESTS=0): 6 files, 0 failed.
- Repo test test -z "$(gofmt -l .)" && go vet ./... && go test ./...: gofmt and vet pass; go test fails only in cmd/mistermorph/skillscmd (TestRemoteSkillInstallMovesTheFetchedFilesIn: folder mode -rwx------ want 0755). This is the machine's umask 0077, not this change: the same test fails the same way on origin/master. The Console change touches no Go code.
- The coder also ran the whole Console suite in headless Chrome: 254 files, 0 failed.

Not checked
- A real iPhone or Android device.
- The composer with the software keyboard up (the extra room should then be 0): the test tools cannot raise a keyboard in the full Console.
- Flag for the reviewer/owner: whether "tasks loaded in a topic" meant the conversation history page (CHAT_HISTORY_LIMIT, still 100) rather than the topic list. This build read it as the topic list's page size.

## factory · review · 2026-12-13 08:58
head: a15359002c580cfa29437023b2c7d38b740fc0b1
verdict: fix
fix:
- [P1] web/console-nsh/pages/chat/chatController.ts:187: point 1 is not done as written — the owner wrote "topic 中每次默认加载的 tasks 数量" (tasks loaded in a topic), and this change halved the *topic list* page size (TOPIC_PAGE_LIMIT 50) instead. Opening a topic still sends `/tasks?limit=100` (`CHAT_HISTORY_LIMIT`, line 3328). Set CHAT_HISTORY_LIMIT to 50 so opening a topic loads half the tasks. Confirm with the owner whether the topic list should stay at 50 (the plan flagged this reading).
- [P2] web/console-nsh/pages/chat/ChatPage.tsx:566, components/frame/mobileBar.tsx:29-31: Solo on a phone frees no space — the composer still sits 84pt above the window foot (50pt without a home indicator) and the panel under it is now blank except its handle, still growing 40→48pt at the largest font for a note that is no longer drawn. Shrink the panel to the handle plus a tap area and drop the PEEK_NOTE_LINE growth.
notes:
- [P3] docs/feat/feat_20261120_console_local_cache.md:110: still says `/topics?limit=100`; line 134 was updated, this one was not.
- [P3] web/console-nsh/lib/shell.ts:145-150, components/frame/MobileBottomNav.tsx:680,800-809: the panel's note code is now dead (its only caller passes ""); empty text node still drawn, comments still describe a footer line.
- [P3] web/console-nsh/components/chat/ChatComposer.tsx:142,1283: only the component gallery still uses `footerText`.
- [P3] web/console-nsh/pages/chat/ChatPage.tsx:55: no test covers "no room while the keyboard is up".
- Verified by running: gofmt/vet clean; go test fails only in skillscmd (umask 0077, fails on master too, no Go files touched); nsh check pass; scripts/test.sh 254 files 0 failed (313s). Load-older row verified with the real runtime over 1..101 topics (cursor only when another page exists, incl. exactly 50/100) — the row now shows for agents with 51-100 topics incl. filtered views. Safe area measured across iPhone/Android/iPad/desktop; job toolbars on iPhone moved from 8pt to 42pt clear of the indicator.
- Not checked: real device; on-screen keyboard over an open topic.

## factory · 2026-12-13 10:55

Built on factory/FT293-topic-list-and-composer-tweaks (round 2, 3 commits + a merge of master, head 4b912e33). Branch pushed.

What was built (fix round: the review's fix: list and owner notes since the last factory section)
- [P1] Point 1 now matches the owner's words: opening a topic loads half the tasks — CHAT_HISTORY_LIMIT in pages/chat/chatController.ts is 50. The topic list's own page size stays TOPIC_PAGE_LIMIT 50.
- [P1] Solo on a phone frees the room the note used to take: the sunk navigation panel is 24pt (handle + tap area) and the PEEK_NOTE_LINE font-size growth is gone. The composer sits 34pt above the window foot, 68pt with a home indicator (was 50pt / 84pt), still clear of the safe area.
- [P3] docs/feat/feat_20261120_console_local_cache.md now says 50 (both lines); docs/console/mobile-bottom-nav.md describes the new panel.
- [P3] Dead note code removed from lib/shell.ts, components/frame/MobileBottomNav.tsx and pages/chat/ChatPage.tsx; footerText removed from components/chat/ChatComposer.tsx and the component gallery demo (pages/ui-components/demos/chat.tsx).

Decisions
- Panel height 24pt: the handle plus a small tap area; without a home indicator 24pt is the whole target, under the 44pt the repo aims for — a taller panel would give back the freed space. Taken as the reasonable default.
- CACHE_VERSION in lib/cacheFiles.ts raised 1 → 2 (not on the review's list): the phone app keys stored conversations by page size, so old copies would otherwise outlive their topic. Cost: one launch with an empty cache.
- Reading of point 1 confirmed: it means the tasks loaded when a topic opens (CHAT_HISTORY_LIMIT), not the topic list's page size. Both are 50 now, so the ambiguity no longer changes the result.

Installs
- None.

Test result
- nsh check: pass. Console required run web/console-nsh/scripts/test.sh: 254 files, 0 failed (three files ran once more by themselves and passed).
- Repo test test -z "$(gofmt -l .)" && go vet ./... && go test ./...: gofmt and vet pass; go test fails only in cmd/mistermorph/skillscmd at insight_remote_skill_install_test.go:190 (skill folder mode -rwx------ want 0755). This is the machine's umask 0077, not this change: the same test fails the same way on origin/master, and the change touches no Go code (Console TS/JS and docs only). Passing under umask 022.
- The branch merges cleanly with origin/master; after merging master (FT295) nsh check and the 12 test files nearest the change pass.

Not checked
- A real iPhone or Android device, or a screen reader.
- The one-time cache clear has no test of its own.
- The composer with the software keyboard up (the extra room should then be 0): the test tools cannot raise a keyboard in the full Console.

## factory · review · 2026-12-13 12:43
head: 9fb19f63883a86d1c58df841156915bf505f6e58
verdict: pass
notes:
- [P3] web/console-nsh/lib/shortcuts.ts:61: Mod+2 still opens Contacts and Mod+3 Jobs, so the number shortcuts no longer follow the navigation order. The plan kept shortcuts as they were; changing them is the owner's call.
- [P3] web/console-nsh/components/frame/MobileBottomNav.tsx:297: in a window about 320–340pt high, More shows Contacts, Memories and Usage, then blank sheet with no scrollbar; Settings is reachable by scrolling but nothing shows it is below.
- [P3] web/console-nsh/tests/todo-job-bar.test.tsx:127: the comment "five slots on a 390pt phone" is out of date; the navigation has four (the width assertion is still right).
Verified: gofmt/vet clean; go test ./... 177 packages ok, the usual umask failure in cmd/mistermorph/skillscmd only (fails on clean master too); nsh check pass; web/console-nsh/scripts/test.sh 254 files, 0 failed (334s). Both items of the previous review's fix list are fixed: More's rows scroll (Settings reachable and pressable at 568x280–780x360 with touch), and the rotation test waits for the turned layout instead of 300ms. The branch merged with current origin/master (45bdef3e) without conflicts. Not checked: a real phone or native scrolling; a build that fills the sidebar's extension slots.
