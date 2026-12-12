---
branch: factory/FT293-topic-list-and-composer-tweaks
round: 1
---
# Topic list load size, hide "load old" button, drop composer disclaimer

## lyric · 2026-12-13 06:22
morph fix，合并为一个任务处理以下三点：

1. topic 中每次默认加载的 tasks 数量缩减到现在的一半。
2. 对于明显不存在更多 topics 的情况（比如本次加载数量小于请求加载的最大数量），topics 列表不需显示 "load old topic" 按钮。
3. 去掉 AI composer 下面的文案 "XXX can make mistakes..."，对应的空间可以释放，不过移动端依然要留出合适的空间给 safe area。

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
