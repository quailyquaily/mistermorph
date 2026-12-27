---
branch: factory/FT371-solo-dashboard-working-group-default-open
round: 1
---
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

## factory · plan · 2026-12-27 09:29
**Behaviour**

1. The Solo dashboard's "Current threads" groups are open or shut as `soloGroupsDerived` says. For each group: the reader's recorded choice (`soloGroupsOpen()[id]`, true or false) when there is one; otherwise the default.
2. The default becomes: `waiting` ("Wait for you") and `working` ("Working") are open while at least one thread is in the group; `other` ("Other threads") is shut whatever is in it.
3. First showing, a running thread, no choice made: Working is open and its rows show without a press. With threads in both, both are open.
4. A default-open group whose last thread leaves shuts by itself (as Wait for you does today), and opens again when a thread comes in, as long as the reader made no choice about it.
5. A press on a group title records only what that press changed (`chooseSoloGroups`, unchanged). A group shut by hand stays shut across polls and across threads moving between groups; a group opened by hand stays open when it empties and then shows its empty text.
6. Empty and first-run cases: with no thread in a group it is shut by default, so an empty dashboard looks as it does today; opened by hand, the groups say "Nothing waits for you." / "No thread is working." as today. Before the first activity read, and when it failed, the groups hold no rows, so nothing opens by default and "Not known yet." shows only when opened by hand, as today.
7. Another agent, another mode, or on a phone another conversation: the choices are forgotten (the existing scope effect), and the defaults apply again.

**Design**

- State stays where it is: the chat controller (`pages/chat/chatController.ts`) owns `soloGroupsOpen` (the reader's choices) and derives `soloGroupsDerived`; `SoloDashboard` only shows what it is given through `open` / `onOpenChange`. No new state, signal or prop.
- The only logic change is the default predicate in `soloGroupsDerived`: from `id === "waiting"` to "`id` is `waiting` or `working`", still and-ed with `soloThreadsOfGroup(id).length > 0`.
- Invariants: a recorded choice always wins over the default; an empty group is never opened by default; `other` is never opened by default; `chooseSoloGroups` records only the groups whose state a press changed, comparing against the derived state, so default-open groups that a press did not touch stay "not chosen about" and keep following their threads.

**Scope**

- `web/console-nsh/pages/chat/chatController.ts`: the predicate, and the comment above `soloGroupsOpen` so it names both default-open groups.
- `web/console-nsh/pages/solo/SoloDashboard.tsx`: the header comment names both default-open groups (mention FT371 beside FT227).
- `web/console-nsh/tests/chat-solo-dashboard.test.tsx` (and `chat-solo-pinned.test.tsx` / `chat-solo-mode.test.tsx` only where they fail): assertions that assumed Working starts shut, test titles that say so, and helpers that open groups by pressing titles when they assume a shut start.
- Left out on purpose: grouping, ordering, `SOLO_PREVIEW_ROWS`, "See all", the overview pages, `chooseSoloGroups`, the scope effect, the server, config, Go code and docs.

**Decisions**

- Working shuts by itself when its last thread leaves, when the reader made no choice: this is "the same default as Wait for you" and keeps empty panels as today.
- No list of default-open groups is exported or made configurable: the request is one fixed rule, and a small local set (or two comparisons) in the controller is enough.
- Tests that need Working shut to read a count or another group's state shut it by hand, or assert the new default, rather than weakening what they check.

**Checking**

- Add a test that pins the default: a running thread, no press: `working` is open on first showing and its row is visible; `other` stays shut though it holds threads; with nothing running Working is shut, and opened by hand says "No thread is working.".
- Add or extend a test that Working shut by hand stays shut across polls and while threads move between groups, and that the default returns after the scope resets.
- `nsh check` in `web/console-nsh`; `web/console-nsh/scripts/test.sh` (headless and Chrome); the repository's `test` command.
- By hand (not done by the factory): look at the dashboard in a running Console with a thread at work.

## factory · 2026-12-27 09:29
Built on `factory/FT371-solo-dashboard-working-group-default-open`, head `4af06150dc8445372fda4473ace3b29139cfb0a1` (one commit on `origin/master` `9c02ea241`), coder: Claude Code.

**Built**

- `web/console-nsh/pages/chat/chatController.ts`: the default in `soloGroupsDerived` covers `waiting` and `working`, still guarded by `soloThreadsOfGroup(id).length > 0`; the comment above `soloGroupsOpen` names both groups. `chooseSoloGroups` and the scope effect are unchanged.
- `web/console-nsh/pages/solo/SoloDashboard.tsx`: the header comment names both default-open groups (FT227, FT371).
- `web/console-nsh/tests/chat-solo-dashboard.test.tsx`: four tests that assumed Working starts shut are updated, and one new test pins the default: a running thread's row shows with no press, Other threads stays shut though it holds threads, Working shuts when its last thread leaves and opens with the next, shut by hand it stays shut across polls and while threads move between groups, the default returns after a fresh visit, and with nothing running it is shut and says "No thread is working." when opened by hand.
- `web/console-nsh/tests/chat-solo-columns.test.tsx`, `tests/solo-overviews.test.tsx`: outside the three files the item names, these also assumed Working starts shut and failed on the first full run; the columns test now expects all three groups open, the overviews test checks "shut in the dashboard" against Other threads. `tests/soloWorkStub.ts`: a comment only.
- `chat-solo-pinned.test.tsx` and `chat-solo-mode.test.tsx` needed no change.

**Decisions**

- Working, with no choice made about it, shuts by itself when its last thread leaves (the same rule as Wait for you).
- The default is two comparisons in the controller; nothing is exported or made configurable.
- In the "reader's choice survives" test, Working is shut and opened again by hand so that it is a recorded choice, instead of weakening what the test checks.

**Installs**

None.

**Tests** (run again by the manager on the pushed head, under a throwaway HOME with the user's Rust toolchain)

- `nsh check` in `web/console-nsh`: no type errors.
- `JOBS=12 scripts/test.sh` in `web/console-nsh`: 270 files, 0 failed (headless files and the 18 runs in Chrome).
- `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`: passed, 179 packages ok, 0 failed.
- The coder reports that with the old predicate put back, 5 dashboard tests fail, the new one among them (not repeated by the manager).

**Not checked**

- The UI changed and was not looked at: nobody opened the dashboard in a running Console with a real thread at work.
- The new default has no test in Chrome: the Solo dashboard tests are headless files, and the Chrome run covers only `tests/web/*` and the image-paste file. The item's "verified in the headless and Chrome runs" holds only as "the whole suite passes in both".

## factory · review · 2026-12-27 10:31
head: 4af06150dc8445372fda4473ace3b29139cfb0a1
verdict: pass
Tests: coder (Codex) ran the full Go gate (gofmt/vet/go test ./...) PASS, `nsh check` PASS, and `JOBS=16 scripts/test.sh` PASS (270 files, 0 failed; Solo dashboard 34/34); `git diff --check origin/master...HEAD` PASS and no never-path changed. Manager verified clean worktree at the same head, diff limited to the planned files plus chat-solo-columns/solo-overviews test fixes and a soloWorkStub comment, and a clean merge-tree against origin/master. Not checked: the UI was not looked at in a running Console with a real thread at work, and the predicate-reverted failure count was not reproduced. Installs: none.

## factory · 2026-12-27 18:01
Merged into `master` at `27bbde46d9c67de15ff9bdc554c2840d86c60d4c`.
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT371-solo-dashboard-working-group-default-open` not deleted (ship has no `clean` action).
