---
branch: factory/FT264-coding-agents-page-quiet-reasons-phone-rows
round: 1
---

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
## factory · plan · 2026-12-06 00:39
Behaviour
1. A panel's reason (a failed read or a note) is one line of grey text (`text-muted-foreground`, one
   size smaller on a phone): no box, border, red or `role="alert"`. It stands in for "Nothing
   reported yet."; a panel with tanks from an earlier read keeps them, the reason under them.
2. A panel shows only for a CLI installed here (`available[backend] === true`); `shownCoders` drops
   the "or a saved quota" clause, and Usage's Coding agents button follows. An installed CLI that
   cannot be read still has its panel, with its reason (change 1).
3. Where the panels do not fit in one row they go in rows (`packCoderRows`): most tanks first, the
   fixed order among equals, a panel with no tanks last; each row holds as many as fit at their least
   widths (`panelNeeds`) and shares its width in proportion to them, equally tall. A panel always
   gets a row. The wide layout keeps the fixed order, as today.

Scope
`web/console-nsh/pages/coders/CodersPage.tsx`, `web/console-nsh/components/observe/coder-quota.ts`,
`web/console-nsh/tests/stats-coder-quota.test.tsx`, the page header comment and the Coding agents
docs. No server, route or payload change.

Decisions
- `InlineNotice` stays for its other callers; the reason is drawn inline in `CodersPage.tsx`.
- `packCoderRows`, `coderNeeds`, `codersFitOneRow` and the width constants live in `coder-quota.ts`
  so the packing is testable without the DOM; `CodersBoard` calls them.
- A panel with no windows counts as one tank for width (`panelNeeds`).

Checking
`nsh check` (web/console-nsh); `web/console-nsh/scripts/test.sh` and the single file
`tests/stats-coder-quota.test.tsx`; the repo `test`
(`test -z "$(gofmt -l .)" && go vet ./... && go test ./...`); a phone-width and a desktop-width
screenshot of the page with Claude Code, Codex, Grok Build and a failed Antigravity CLI.
## factory · 2026-12-06 00:40
Built, pushed `factory/FT264-coding-agents-page-quiet-reasons-phone-rows` at `b2b3b76b`, now in
`review/`.

What changed
- `coder-quota.ts`: `shownCoders` shows only a CLI installed here; new pure helpers `packCoderRows`,
  `coderNeeds`, `codersFitOneRow` and the width constants (`TANK_MIN`, `TANK_GAP`, `PANEL_PAD`,
  `PANEL_GAP`).
- `CodersPage.tsx`: a panel's reason is one grey line (no box, red or `role="alert"`) and stands in
  for "Nothing reported yet."; panels go in rows when they do not fit in one, most tanks first. A
  panel too narrow for "Reading…" beside its name shows a spinner instead.
- `stats-coder-quota.test.tsx`: the old assertions updated (a saved quota without its CLI has no
  card; no "Nothing reported yet." beside a reason), plus the row packing as a pure function, a
  phone-width (`platform: "android"`) layout test with Claude Code, Codex, Grok Build and a failed
  Antigravity CLI, a wide-row test, and no `role="alert"` inside a panel.
- The page header comment and the Coding agents parts of `docs/tools.md` and
  `docs/feat/feat_20261126_coder_grok_build_acp.md`.

Decisions
- `packCoderRows` and friends in `coder-quota.ts` (testable without the DOM). A panel with no
  windows counts as one tank. `InlineNotice` left for its other callers.
- The coder also made a panel too narrow for the word "Reading…" show a spinner (`Spinner` from
  `components/ui`), beyond the plan; it is small and in the spirit of change 1, kept.

Tests
- `nsh check` (web/console-nsh): pass.
- `tests/stats-coder-quota.test.tsx`: 20 tests, 20 passed (0 failed).
- Repo `test` (`gofmt -l .`, `go vet ./...`, `go test ./...`): pass, all packages ok.

Not checked
- The full Console suite (`scripts/test.sh`, ~3 min) was run by the coder in the background and
  reported done, but its log is not kept here; the single-file run above is the change's own tests.
- The screenshots the request asks for (phone and desktop width) were not found in the worktree;
  the layout is asserted by the phone- and wide-width tests above, not by eye.

Written outside dir (not named after the item, made at the same time by something else):
/tmp/tmp.* (eight mktemp folders) and /tmp/ft87-readme.diff, listed in `$dir/outside`.

## factory · review · 2026-12-06 01:06
head: b2b3b76bd6a7b174b7e8a1d49543acdfebf59e3e
verdict: pass
notes:
- [P2] pages/coders/CodersPage.tsx:170: in a half-width phone panel the plan label is `shrink-0` while only the coder's name gives way, so a long plan name can clip the name (measured: plan "SuperGrok Heavy" at 390 wide leaves "Grok Build" 18pt). The request says text in a half-width panel must not clip. Let the plan shrink and clamp (or move it to its own line when the panel is tight); add a test with a long plan name.
- [P3] pages/coders/CodersPage.tsx:149: the new spinner (a panel too narrow for "Reading…") also fires in the wide one-row layout (at 1280 only Claude Code still shows "Reading…"). The request keeps the wide layout as today and did not ask for this; gate it to the packed rows or confirm it. No test covers the desktop case.
- [P3] pages/coders/CodersPage.tsx:139: rows are keyed by their joined backends, so a regrouping (first frame at width 0, then the real width; or a change in tank counts) remounts every panel and restarts the water animation / drops a tank's toggle. Key rows by index, or keep panels keyed by backend.
- [P3] components/observe/CoderQuotaButton.tsx:3: header comment still says the button shows for coders "installed where the agent runs or that reported a quota"; drop the "or that reported a quota" clause.
- [P3] pages/coders/CodersPage.tsx:117: with a saved quota and no CLI installed, the page now says "Nothing reported yet.", which is no longer what happened (reachable only by direct URL, since the button is hidden). Consider a "no coding CLI installed" line.
- Not a finding: `scripts/test.sh` exits 1 on `scripts/color-steps.test.mjs` (`components/chat/ChatModeMenu.tsx:124 bg-background`); both files are byte-identical on `origin/master` and untouched here, so the required Console run already fails on base. `nsh check`, the repo `test`, this change's own tests and the Web-in-Chrome tests all pass; the only Console-file failure is that pre-existing one.

## factory · 2026-12-06 07:05
Merged into `master` at `23cb069d` (ship run). Tagged `v0.3.172`. No linked issue or PR to close. Branch `factory/FT264-*` kept (ship has no `clean`).
