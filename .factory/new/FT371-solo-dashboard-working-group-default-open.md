# Console Solo dashboard: the Working group defaults open, like Wait for you

## lyric · 2026-12-27 08:09

Owner, in their words:

> 「morph solo 模式 right panel 的 current threads 里 wait for you 和 working 默认展开。加到 new/」

## Current behaviour (verified on `origin/master`)

Solo mode's right panel is the dashboard (`pages/solo/SoloDashboard.tsx`). Its
"Current threads" section lists work threads in three accordion groups
(`lib/core/solo-overview.js` / `pages/solo/soloWork.ts`): `waiting` ("Wait for
you"), `working` ("Working") and `other` ("Other threads").

Which groups are open is derived in `pages/chat/chatController.ts`
(`soloGroupsDerived`):

```ts
const soloGroupsDerived = computed(() =>
  (SOLO_THREAD_GROUPS as SoloThreadGroup[]).filter((id) => soloGroupsOpen()[id] ?? (id === "waiting" && soloThreadsOfGroup(id).length > 0)),
);
```

So today:

- **Wait for you** defaults open only while at least one thread is in it
  (FT227), unless the reader has shut it.
- **Working** defaults closed. The reader must open it by hand to see which
  threads are running, even though that is usually the first thing they look
  for in the panel.
- **Other threads** defaults closed.

`SoloDashboard` only shows; the open/closed state is owned by the chat
controller and threaded in as `open` / `onOpenChange`, with the reader's
choices recorded through `chooseSoloGroups` and forgotten when the scope
changes (another agent / another mode / another conversation on a phone).

## Required behaviour

- **Working** gets the same default as **Wait for you**: it is open by default
  while at least one thread is in it, unless the reader has shut it.
- The reader can still shut either group by hand, and that choice sticks for
  the current scope (existing `chooseSoloGroups` / `soloGroupsOpen` semantics
  unchanged: only what a press changed is recorded).
- **Other threads** stays closed by default, as today.
- An empty group shows its existing empty state; the default-open rule must
  not force-open an empty group in a way that changes today's empty panels
  ("Nothing waits for you." / "No thread is working.").

Concretely, extend the default in `soloGroupsDerived` from `waiting` alone to
`waiting` and `working`, keeping the `soloThreadsOfGroup(id).length > 0`
guard. Update the comment in `SoloDashboard.tsx` ("A group is shut until the
reader opens it, but the one that waits for them is open while a thread is in
it") to name both default-open groups.

Keep the grouping, ordering, preview-row cap (`SOLO_PREVIEW_ROWS`) and
"See all" behaviour unchanged; this item is only about the default
open/closed state.

## Acceptance

- With at least one running thread and no manual choice, the Working group is
  open on first showing the dashboard; its rows are visible without pressing
  the group title.
- Wait for you keeps its current default (open while non-empty, unless shut).
- Shutting Working (or Wait for you) by hand keeps it shut across polls and
  across threads moving between groups, until the scope resets as today.
- Other threads remains shut by default even when non-empty.
- Empty dashboard: both groups still show their existing empty text when
  opened by hand; `tests/chat-solo-dashboard.test.tsx`,
  `tests/chat-solo-pinned.test.tsx` and `tests/chat-solo-mode.test.tsx` pass
  (update any assertions that assumed Working starts shut, and add one that
  pins Working default-open with a running thread present).
- Verified in the headless and Chrome runs of the console-nsh suite. No
  server, no config and no backend change.
