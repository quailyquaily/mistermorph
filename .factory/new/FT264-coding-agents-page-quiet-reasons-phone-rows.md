# Coding agents page: quiet reasons, no card for a missing CLI, and rows on a phone

## lyric · 2026-12-05 23:55

Three changes to the Coding agents page (`web/console-nsh/pages/coders/CodersPage.tsx`, helpers in `components/observe/coder-quota.ts`, tests in `tests/stats-coder-quota.test.tsx`). Console only; the server's routes and payload stay as they are.

### 1. A failed read says why quietly

Today a read that failed shows its reason in a red box with red text (`InlineNotice type="error"`), and a coder with nothing to read shows a note in a blue box. Seen on a machine where Claude Code runs on an API key ("claude /usage reported no subscription limits: Total cost: $0.0000") and `agy` has no sign-in: two red boxes for what is not an alarm.

- The reason, an error or a note, is one plain line of grey text (`text-muted-foreground`, the size of "Nothing reported yet.", one step smaller on a phone): no box, no border, no red, no `role="alert"`.
- When a panel has a reason, it does not also say "Nothing reported yet.": the reason is all it says. With no reason and no quota it says "Nothing reported yet." as today.
- A panel that has tanks from an earlier read keeps them, with the reason under them, as today.
- Keep the test ids (`stats-coder-<backend>-error`, `-note`, `-empty`).

### 2. No card for a coder that is not installed

Today a card shows when the CLI is installed here or a quota of it was saved earlier (`shownCoders`). Show a card only when the CLI is installed (`available[backend] === true`). A saved quota of a CLI that is gone has no card. The Usage page's Coding agents button uses the same list, so it follows: no button when no coder is installed (it still shows when the request itself failed, as today).

A CLI that is installed but cannot be read (not signed in, an API key) still has its card, with its reason: that is change 1.

### 3. Rows on a phone

Today, when the panels do not fit in one row, they stack, one a row, in the fixed order. That wastes space: Codex and Grok Build have one tank each and take a full row each.

When the panels do not fit in one row:

- Order them by their number of tanks, most first; the fixed order (Codex, Claude Code, Antigravity CLI, Grok Build) among equals; a panel without tanks (only a reason, or "Nothing reported yet.") last.
- Fill each row with as many panels as fit at their least width (a tank's least width times its tanks, with the gaps and the panel's padding, as `panelNeeds` counts it; a panel without tanks counts as one tank), then start the next. A panel always gets a row, however narrow the page.
- In a row the panels share the width in proportion to their least widths and are equally tall.
- So on a phone 390 wide: Claude Code (2 or 3 tanks) has the first row; Codex and Grok Build are side by side under it, equally wide, together as wide as Claude Code's panel; a panel with only a reason comes after them.
- The wide layout (all panels in one row) keeps the fixed order and looks as today.

### Tests and checking

Update the tests that assert the old behaviour (a saved quota without its CLI showing a card; "Nothing reported yet." beside an error). Add: the row packing as a pure function; a phone-width (`platform: "android"`) layout test with Claude Code, Codex, Grok Build and an Antigravity CLI that failed, checking positions and widths; no `role="alert"` inside a panel. Take a screenshot of the page at phone width and at desktop width with those four and look at it before reporting: text in a half-width panel must not clip, and the two side-by-side panels must line up.

Update the header comment of `CodersPage.tsx` and the Coding agents part of the docs if it describes the red reason or the stacking.

A draft of all three exists as a stash in my working copy ("coding agents page draft"); the factory builds its own from this text.
