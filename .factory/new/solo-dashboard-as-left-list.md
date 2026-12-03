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
