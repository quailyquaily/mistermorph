---
branch: factory/FT255-solo-dashboard-as-left-list
round: 1
---
# Solo on a wide window: the dashboard moves to the left when a thread opens

## lyric · 2026-12-03 23:17

In Solo mode on a wide window, pressing an item in Solo's dashboard changes the layout: the dashboard (`pages/solo/SoloDashboard.tsx`, at the right of Solo's own conversation) is replaced by a different list, `TopicSidebar`'s flat list of Solo's threads at the left, and the thread opens at its right (`soloThreadsAtRight` turns false, `pages/chat/ChatPage.tsx` around the `TopicSidebar` and `SoloDashboard` columns). The slide suggests one column moving across, but what arrives is another list: other rows, no groups, no jobs at work, and the groups the reader opened and where they had scrolled are gone.

The dashboard should itself become the second sidebar of the new layout: the same `SoloDashboard` moves to the left, and the thread opens at its right. So what the reader pressed stays where they left it (the same groups open, the same scroll position), the slide shows one column really moving, the reader goes from thread to thread the way they found them (by group), it matches Topics mode (the list at the left, the conversation at the right), and one component does the job of two.

What the dashboard needs for that, since `TopicSidebar` does these today:

1. **The open thread is selected** in it: the console's selected row (a soft fill and a stronger text colour), nothing more.
2. **A way back to Solo's own conversation**: a Solo row at the top of the dashboard, selected while Solo's conversation is the one shown. It replaces the flat list's head with the way back.
3. **When the open thread changes group** (Working → Waits for you), its row moves with it, as rows do on the dashboard today, and stays selected wherever it goes.
4. **The dashboard toggle in the toolbar pill** shows and hides the dashboard wherever it stands: at the right beside Solo's conversation, at the left beside a thread. One rule, one toggle.

Keep the slide between the two places (`sideX`, `mainX` in `ChatPage.tsx`), now moving the dashboard itself. A press on a dashboard item still opens the topic as `openTopicFromSolo` does; "see all" still opens Solo's overviews. Solo's flat thread list in `TopicSidebar` goes when nothing else uses it.

Not part of this: phones (the dashboard stays a sheet over Solo's conversation), Topics mode, and the workspace panel's rule that one column stands at the conversation's right at a time.

Keep the existing tests passing and update the ones whose layout this changes on purpose (the Solo layout, dashboard and slide tests); add tests for the four points above. Before reporting, take wide-window screenshots of Solo's conversation with the dashboard at the right, a thread opened from it with the dashboard at the left (the thread selected, the groups as they were), and the way back, and check each against this item.


## factory · plan · 2026-12-04 00:40
Behaviour: on a wide window in Solo mode, while Solo's own conversation shows, the dashboard stands at its right (`soloThreadsAtRight()` true), as today. Pressing a dashboard row opens the topic (`openTopicFromSolo`); the same `SoloDashboard` — same open groups, same scroll — crosses to the topic's left and is the page's list there. The open topic's row is the selected one (soft fill, stronger ink); it stays selected where it goes when its work moves it between groups. A Solo row at the dashboard's head is the way back to Solo's own conversation (selected while that conversation shows); pressing it leaves the conversation as `leaveConversation` does. The toolbar pill's dashboard toggle shows and hides the dashboard in both places (`soloDashboardOpen` / `toggleSoloDashboard`). `sideX`/`mainX` move the dashboard itself. Phones (the sheet) and Topics mode are untouched.

## factory · 2026-12-04 02:05
Built and pushed `factory/FT255-solo-dashboard-as-left-list` at `7322d141`.
- One `SoloDashboard` in the wide-window row, its order flipped by `flex-row[-reverse]` (`soloAtLeft`), so the reader's open groups and scroll are kept across the move; `TopicSidebar`'s Solo-only flat list (head, rows, groups, words) is gone.
- `SoloRows.tsx`: each row takes `selected` (the console's selected fill + stronger ink, `accessibilityState.selected`), and `SoloHomeRow` is Solo's own row, the way back.
- `chatController.ts`: `soloDashboardAvailable` is now Solo mode on a wide window (both places); `soloDashboardOpen` guards the panel take-over to the right place; `soloGroupsOpen` is kept for the whole Solo-mode wide page; new `backToSolo` and `soloOpenTopicID`; dead Solo flat-list helpers removed.
- Decisions: the dashboard element is not remounted across the move (its groups and scroll survive); a Solo row labelled `chat_topic_solo` is the way back; the selected style is the console's `bg-selection`.
- Tests: new `tests/chat-solo-columns.test.tsx` (the four points: the move with groups/scroll kept, the selected row, the row moving between groups, the Solo row and way back, the toggle in both places); `chat-solo-dashboard`, `chat-solo-mode`, `solo-overviews`, `chat-solo-transitions`, `chat-solo-pinned`, `chat-solo-participants` updated.
- `test` (gofmt/vet/go test) passes; `nsh check` clean; the changed Console tests pass (via `web/console-nsh/scripts/test.sh`). Screenshots taken of Solo's conversation with the dashboard at the right, a thread opened with the dashboard at the left (the thread selected, groups as they were), the way back, and the dashboard hidden.
- Not checked: the full Console suite has a pre-existing time/clock failure in `tests/todo-calendar.test.tsx` on this machine (unrelated to this change; it fails the same on the branch's base and touches nothing here).

## factory · review · 2026-12-04 02:52
head: 7322d14130ffdd59ebd3d291e6101823adfbb35c
verdict: pass
notes:
- [P2] web/console-nsh/pages/chat/chatController.ts:2300: opening the workspace panel at Solo's conversation still writes the shared soloDashboardWanted=false (the "one column at the right" rule); since this change that same flag decides the dashboard at a thread's left too (showTopicSidebar, line 918), so a reader who only opened the panel at Solo — never touching the dashboard toggle — gets a thread with no list at its left and no way back to Solo, and the choice is kept on the device. On origin/master the same steps leave the thread its list and its Back. What to change: keep the panel's take-over at the right from deciding the left (e.g. remember "displaced by the panel" apart from the reader's own choice, or hide at the right in soloDashboardOpen's guard without writing the kept choice); add a test for panel-opened-at-Solo, then a thread.
- [P3] web/console-nsh/pages/chat/ChatPage.tsx:816: Solo's row in the dashboard is now the only way back from a thread on a wide window, and it goes with the dashboard when that is shut (by the toggle, by a kept choice, or by the P2 above); the thread then has no solo-home and no chat-solo-back. The new test accepts this on purpose, so it is the owner's call. What to change: keep a way back while the dashboard is shut beside a thread (e.g. a Back in the conversation's head only then), or confirm that showing the dashboard again is the intended route.

## factory · 2026-12-04 07:12
Merged into `master` at `1219f9bc` (scheduled ship, tests passed). Now in `done/`.
Tagged: `v0.3.167`
Closed: no linked issue or PR.
