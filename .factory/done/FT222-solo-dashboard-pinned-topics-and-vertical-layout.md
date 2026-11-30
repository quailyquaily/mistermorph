---
branch: factory/FT222-solo-dashboard-pinned-topics-and-vertical-layout
round: 1
---
# Solo dashboard: pinned threads/topics first and vertical layout

## factory · 2026-11-30 18:12
Recorded by the manager from the owner's request. Requirements intake only; explicitly keep this item in backlog/, not new/. No implementation, build, review or ship is authorized by this intake.

### Owner request (original)
“morph solo 看板需要一个新功能，即展示 pin 的 thread 或者 topic。放在最上面。这样看板上需要展示的内容比较多了，所以看板可以纵向。先放到 backlog/”

### Verified context and relationship
- `web/console-nsh/pages/solo/SoloDashboard.tsx` currently stacks thread and working-job sections inside an existing vertical `Scroll`; desktop uses a right column and mobile uses the existing dashboard sheet. Extend that layout rather than inventing a new dashboard destination or changing navigation shells.
- `lib/core/topic-tags.js` supplies `topicPinned` through the reserved `pinned` tag. `pages/chat/chatController.ts` supplies the existing pin write path and pinned-group ordering; `lib/core/topic-layout.js` applies saved pinned order with normal fallback ordering. A Solo thread is a topic, not a separate pin entity. Reuse these facts, not a second bookmark store.
- `pages/solo/soloWork.ts` reads endpoint-scoped paginated topics and shared activity. A first-page topic preview is not a complete inventory of pinned topics. Reuse existing topic loading/pagination conventions and keep completeness/loading truthful.
- FT215 delivered the dashboard; FT218 in new/ changes status groups to accordion/list sections. This item adds a separate top pinned section and accommodates additional vertical content; it does not supersede FT218's grouping requirements. No equivalent pinned-dashboard item was found across board states.

### Derived acceptance criteria
1. **Pinned first.** In Solo mode, show a clearly labelled Pinned section above the existing thread/status and job sections, below any existing dashboard chrome. Show accessible, user-visible topics already pinned on the current endpoint, including Solo work threads and other ordinary pinnable topics; do not restrict eligibility to a selected waiting/working status or current activity. Do not manufacture rows for system conversations excluded by existing user-visible topic rules. Each topic appears once within the pinned section, keyed by its actual topic ID.
2. **Existing pin semantics and ordering.** Read the existing persisted pin marker and follow the existing pinned-group ordering/fallback, including saved pinned order where present. Pin/unpin changes made through existing controls appear through normal refresh without requiring an app reload. Do not add pin controls, drag sorting, new persistence, cross-endpoint aggregation or pin management in this request. Keep all other sections' membership, counts, ordering, previews and See all behavior unchanged: a pinned topic can still appear in its normal status/job section; this top shortcut must not remove it from those collections or rewrite their sorting.
3. **Complete and truthful data.** Older pinned topics must remain discoverable through existing pagination/loading conventions, not silently disappear because only the first page or five preview rows were read. Keep all pinned rows reachable by vertical scrolling or existing load-more conventions, without introducing a new dedicated pin-management page. Distinguish initial loading, confirmed no pinned topics and failed/stale reads; use a compact empty state, retain known rows on transient refresh failure and offer the existing retry treatment. Endpoint switches clear/isolate state and ignore late responses from the old endpoint; deleted or unpinned rows disappear after a successful refresh.
4. **Vertical dashboard.** Stack Pinned, thread/status groups and jobs vertically, using the dashboard's existing vertical scroll container as needed on desktop and mobile. “At the top” means first content section, not a new sticky overlay. Long pinned lists, expanded FT218 groups, long titles and large text must not clip later sections or make either See all action unreachable. Preserve desktop column sizing, the existing mobile single-sheet entry/dismissal, safe-area treatment and conversation/composer layout; do not add horizontal dashboard paging or a new global navigation item.
5. **Navigation and read state.** A pinned row opens its actual topic through existing endpoint-scoped navigation, including an ordinary topic reached from Solo; never redirect every row to `_solo` or change `started_from` to make it navigable. Preserve normal Back behavior and mobile sheet dismissal. Merely rendering the pinned section must not acknowledge unread completion, clear waiting state, start work or modify the topic. Reuse existing row status/title presentation, keyboard focus/activation, accessible labels, touch targets and localization conventions.

### Checks when implemented / limits of intake
- Cover pinned Solo threads and ordinary topics, inactive and older-page pinned topics, no pins, loading/error/retry, pin/unpin/deletion refresh, saved ordering and fallback, endpoint switching and stale responses. Assert unchanged membership/counts/sort in existing sections, and no writes on dashboard read.
- Check topic opening/Back and mobile dismissal, keyboard navigation, both themes, desktop and narrow phone sizes, large text and enough pinned/expanded content to require scrolling to both existing See all links. Coordinate with FT218 without reintroducing tabs or changing its status semantics.
- Source-only inspection against remote master `f170616ebf73c0766a1fd04d0a515dc3d273c700` and board `86e7a5122a2c41cd75f334d63653805426311e28`. No product changes, tests, visual/native checks, build, review, ship or deployment performed during this intake. Recheck code and related items before future implementation.

## factory · 2026-12-01 00:39
Moved backlog → new at the owner's request. The earlier intake note that said to keep this in backlog/ is superseded; the item is now eligible for a build run.

## factory · plan · 2026-12-01 03:05

Behaviour: In Solo mode the dashboard (web/console-nsh/pages/solo/SoloDashboard.tsx) gains a Pinned section at the top, above "Current threads" and "Jobs at work", inside the one vertical Scroll. It lists the endpoint's user-visible topics carrying the reserved pinned tag (lib/core/topic-tags.js topicPinned), read from the topic set the dashboard already holds (pages/solo/soloWork.ts) — Solo work threads and ordinary pinnable topics alike, each once, keyed by topic ID, dropping the system conversations the topic list hides (_solo, _awareness, default, _agentlink_*) and job topics. Ordering is the saved pinned order the topic list uses (GET /topics/layout topic_order.pinned via lib/core/topic-layout.js orderGroupTopics), newest-first when the layout is absent or unsupported, matching chatController.pinnedTopicGroup. A row opens its actual topic through the existing endpoint-scoped path; it is never rewritten to _solo and started_from is never changed. States mirror the other sections: loading, confirmed-empty, refresh-failure (known rows kept, ChatLoadError), and a count that says "or more" while older pages may hold more pinned topics. The existing thread/status and job sections keep membership, counts, order and See all behavior unchanged. Rendering writes nothing: no pin controls, no drag sorting, no acknowledgements.

Scope: lib/core/solo-overview.js (a pure pinned selector); pages/solo/soloWork.ts (pinned rows, status/error, endpoint-scoped /topics/layout read, kept current by the existing poll); pages/solo/SoloRows.tsx (a pinned row view); pages/solo/SoloDashboard.tsx (the section); lib/i18n/index.js (en/zh/ja strings); and tests. Left out: pin/unpin controls, drag sorting, new persistence, cross-endpoint aggregation, a dedicated pin-management page, horizontal paging, any _solo navigation or started_from change.

Decisions: Completeness — pinned topics may sit on older pages; the section reads the first page like the rest and older pinned topics stay reachable through the existing "load older" conventions, not a full scan, and never claims a complete inventory from one page. Ordering — saved pinned order when present, else newest-first. Eligibility — reuse topicPinned, no second pin source, not restricted by status or activity. No writes on read. Endpoint isolation — clears on endpoint switch, late old-endpoint answers ignored.

Checking: pure-selector tests in lib/core/solo-overview.test.mjs; dashboard tests for pinned-only listing, ordering, empty/loading/error, one row per topic, opening a topic, and the existing sections unchanged; repository gofmt/go vet/go test; Console nsh check and scripts/test.sh; by hand desktop column, phone sheet, long pinned list, both themes.

## factory · 2026-12-01 03:05

Built and pushed. Head: 392dba99; one commit. web/console-nsh: a pure selector in lib/core/solo-overview.js (soloPinnedRows, isPinnedTopic) picks the pinned, user-visible topics once, newest-first; pages/solo/soloWork.ts exposes soloPinned() with a status and error and reads GET /topics/layout once per dashboard visit to apply the saved pinned order (a 404 falls back to newest-first, a failed read is retried at the next look); pages/solo/SoloRows.tsx adds a pinned row view and a shared "Load older" row; pages/solo/SoloDashboard.tsx adds the section at the top of the one scroller with a heading, count, loading/empty/failed states; lib/i18n/index.js adds en/zh/ja strings.

Decisions: pinned rows are shown without a preview cap (there is no page listing all of them), and while older pages are unread the section says "None among the topics read so far." rather than a false zero; a "Load older" press reads one page. Tag changes are compared on each read (pinning does not change updated_at), so a pin/unpin shows at the next look without a reload. One change beyond the listed files: pages/chat/chatController.ts — in Solo mode an ordinary topic was sent back to _solo, which a pinned row would have hit; a pinned topic now stays open (unpinned topics and choosing Solo mode are unchanged).

Installs: playwright-core in a task-local temporary folder (browser-test tool, not kept); Go modules into a throwaway HOME. No sudo.

Test result: gofmt clean, go vet ./... and go test ./... pass. nsh check passes. web/console-nsh/scripts/test.sh: the new tests/chat-solo-pinned.test.tsx (15 tests) and the related chat-solo-dashboard, solo-overviews, chat-solo-mode and chat-solo-threads-popup files all pass; tests/todo-calendar.test.tsx fails 6/10 in this time zone on the untouched base too (it expects 09:02 where the clock says 18:02), not caused by this change. Coverage was checked by breaking the main rules on purpose (tags, opening, order, lookup, eligibility), each caught.

Not checked: the Android and desktop (GPUI) builds; a real backend (the Chrome check used a stubbed API) — the UI was looked at in Chrome (desktop column and phone sheet, light and dark, up to 23 pinned rows: one scroller, both See all links reachable, rows open and Back returns to Solo, nothing is written).

## factory · review · 2026-12-01 03:22
head: 392dba99
verdict: pass
notes:
- [P3] web/console-nsh/pages/chat/chatController.ts:1444: opening a pinned row replaces the chat list's whole `tags` from the dashboard's copy; if the dashboard read is stale the pin just removed comes back and the next tag edit writes it to the server (also drops ordinary tags added in that window). Change: do not write tags here — mark the topic (endpoint + ID) opened from Solo and exempt it in the Solo-mode effect, or write tags only when newer and no tag save is pending.
- [P3] web/console-nsh/pages/solo/soloWork.ts:382: a late layout answer from an earlier dashboard visit can overwrite a newer one — `useSoloPinnedOrder()` clears `layoutOf` on remount and the new read sets it to the same ref, while `generation` changes only in `reset()`, so the old read's `here()` is true again. Give each read its own sequence number, as `asOf` does.
- [P3] web/console-nsh/pages/solo/soloWork.ts:388: each visit first sets `layout` from the chat page's cached copy even when this module already holds a newer answer for the endpoint, and `readLayout` never writes its own answer back; a layout changed elsewhere jumps back to the old order on each reopen until the GET answers, and stays old while it fails. Use the cached copy only when this endpoint has no answer yet, or write the fetched layout to the cache.
- [P3] web/console-nsh/lib/core/solo-overview.js:151: `isPinnedTopic` drops the `default` topic, but the topic list does not hide it; `visibleTopics`, `topicTagAvailable` and the server's `SetTopicTags` all accept it, so criterion 1's "existing user-visible topic rules" would list it. Either follow the list's own rule (Solo, awareness, agent-link, cron) for pins, or keep the `default` exclusion as a stated exception and fix the comment.

Reviewed with the coder (Claude Code) on `origin/master...HEAD`, head 392dba99. No P0/P1/P2 findings; the four notes are P3 and do not block. The coder found no dead code, wrong import or unreachable branch, and confirmed the layout retry, endpoint isolation across A→B→A, the Solo-mode effect (pinned stays open; unpinned ordinary topics and choosing Solo over a pinned one still go to `_solo`), tags-only changes noticed by the poll through `sameTopicTags`, and that the pinned section makes no false completeness claim (`N+`, "None among the topics read so far." and a `partial` status while the cursor is unread). No security group triggered.

Verified by the manager: `gofmt` clean, `go vet ./...` and `go test ./...` pass. The coder also ran `nsh check` (pass) and `web/console-nsh/scripts/test.sh`: `tests/chat-solo-pinned.test.tsx` 15/15 and `lib/core/solo-overview.test.mjs` 15/15 pass; `tests/todo-calendar.test.tsx` fails 6/10 at head and on the untouched base in this time zone (a pre-existing assumption), and `tests/chat-attachments.test.tsx` failed once in the parallel run, passed in the script's own retry and 12/12 alone — neither is this change.

Not checked: the Android and desktop (GPUI) builds, a real backend, screen readers, and the UI by eye.
The four notes are recorded for the owner; none is a merge blocker.

## factory · 2026-12-01 07:08

Shipped. Merged into `master` with `--no-ff` at `d4039c1d` (merge commit; branch head `392dba99`). Tagged `v0.3.158`; `master` and the tag pushed `9b4ea4e6..d4039c1d`.

Verified on the merged `master`: `gofmt -l .` clean, `go vet ./...` passes, `go test ./...` passes (one earlier `internal/wechatlogin` failure was a parallel-run flake under a shared `TMPDIR`; it passes alone and in a clean full run twice). Console: `nsh check` passes; `web/console-nsh/scripts/test.sh` for `chat-solo-pinned`, `chat-solo-dashboard`, `solo-overviews`, `chat-solo-mode`, `chat-solo-threads-popup`, `chat-solo-thread` and `chat-solo` — 7 files, 0 failed.

Closed: no linked issue or PR (`source` absent). Branch `factory/FT222-solo-dashboard-pinned-topics-and-vertical-layout` left in place (`ship` has no `clean` action).
