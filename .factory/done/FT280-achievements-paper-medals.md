---
branch: factory/FT280-achievements-paper-medals
round: 1
---
# Achievements plugin: a wall of layered paper medals, with 64 badges

## lyric · 2026-12-10 21:40
the archivment plugin, its page design should be awesome and better, like apple watch archiement badges, click to zoom in and show the details, and can drag to change viewport.

glass and metal are not so good. Layered paper is better. use it

do not use the sheid like badge. all badges shapes should be central symmetry

remove the going for it and ask agent buttons

the layers, should have thickness. When i drag the badge and rotate 90deg at Y, you can see the zero thickness for each layer. add thickness at the side of the layers

the uncovered badges, just show a shape, no details, keep secret.s

do not use black on the side. it's not nature

design 64 archivements

## factory · 2026-12-10 21:40
The owner's words above are from a conversation on 2026-12-10, put together in order; where an earlier wish was replaced by a later one (metal, then glass, then paper; a progress ring, then none), only the last is kept. The design is in the repository at `docs/feat/feat_20261210_achievements_page_medals.html` (master, commit d5431f3c). Its two boards and its catalogue work: build the plugin's page and its badges from it, and match its values, pictures and tables.

What it asks for, in short:
- The page of the built-in `achievements` plugin (`internal/plugins/builtin/achievements/canvas/index.html`) becomes a wall of medals that is moved by dragging (with coasting, give at the edges, wheel and trackpad), on a plain pale grey ground, with the count and the totals held at the top.
- A medal is four layers of thick paper (white card, deep ground, the coloured parts, the pale and white parts), each casting a soft shadow. No simulated metal, glass or light, and no black: the doc gives the tones for grounds, cut edges and shadows.
- Every outline has central symmetry (round, square, diamond, six, eight or ten sides, scallop, bursts). No shield and no odd number of sides.
- Pressing a medal brings it forward and parts its layers; dragging turns and tips it; a press turns it over to the bare card with the day. Opened, each layer is a solid slab with real side walls built along every outline, so it has thickness edge on. Stacked flat copies are not enough.
- A badge not yet earned is secret: only its outline, the card and a grey ground. No picture, name, caption, count or progress, on the wall or opened ("Not yet" / "Earn it to see what it is.").
- "Go for it" and "Ask my agent" are removed, and with them the goal's flag and the goal-first order. The page no longer sends `set_goal` or `ask`.
- 64 badges instead of 12: the doc's `BADGES` table has each one's id, name, condition, target, outline and colour, and `ART` its picture. The twelve of today keep their ids, names and conditions.

Open points, to decide while building and record in the plan:
- The hook script (`hooks/achievements.sh`) needs the 52 new conditions. All of them can be told from the events it already gets (a message with its time, conversation and length; a lookup; a file), but it must keep more of each event than it does now (the hour and the length of a message) and count by day and by conversation. What it already logged before this change has no hour or length: decide what the old lines count for.
- With the buttons gone, decide what becomes of the `goal` command, the `set_goal` and `ask` actions and the canvas instructions in `.morph-plugin/plugin.json`, and of `goal` in `state.json`. Nothing was checked for other users of them.
- `state.json` is sent to the page with every badge's name and condition. The page hides them for badges not yet earned; whether the state should leave them out too is open. The `show` skill prints all badges today: decide whether it keeps doing so.
- The page must stay one HTML file under 256 KB, inside the plugin page's Content-Security-Policy (inline only, no network).
- The design was looked at in Chrome only, as still pictures with reduced motion on: the feel of dragging, opening and turning was never judged, and it was not tried in the desktop web view or on Android. An opened medal is a few hundred small elements; check that turning it stays smooth on a phone.
- The design draws a light page only; a dark theme is not in scope.
- Bump the plugin's version, and update `docs/plugins.md` or the plugin's own notes where they describe the page or the badges.

## factory · plan · 2026-12-10 21:53

Behaviour: the page becomes the design in `docs/feat/feat_20261210_achievements_page_medals.html` — a pale-grey wall of layered-paper medals moved by dragging (coast, edge give, wheel), count and totals pinned on top. Pressing a medal brings it forward and parts its layers; dragging turns/tips it; a press turns it to the bare card with the day. Opened layers are solid slabs with real side walls along every outline. Earned medals show picture, name/condition and day; unearned show only outline, card and grey ground (opened: "Not yet" / "Earn it to see what it is."), with no name, count or progress anywhere. No black edges, no metal/glass, every outline centrally symmetric.

Scope: page (`canvas/index.html`), hook (`hooks/achievements.sh`, 64 badges), `canvas/state.json`, `plugin.json` (version bump), `show` skill wording, `docs/plugins.md`, Go tests. Out: Console changes, dark theme, new config keys, the design doc itself.

Decisions (defaults taken): old 2-field `messages.log` lines count for totals/days/conversations but never for hour/length badges (unknown stays unknown, length empty rather than 0). `state` sends name/how only for earned badges; `show` lists earned only plus a count of the rest. `goal`/`set_goal`/`ask` removed entirely (existing `goal` data file left untouched and ignored). Streaks derived from the log (longest run ever; totals.streak is the current run), streak file read only when the log is empty. Lookup/file events unlock badges too, announced with the next message. Anniversary = message on/after the same month-day a year after the first; one-month-in/half-a-year = last message day ≥30/≥180 days after the first. Page stays one inline file under 256 KB; side walls built only for the opened medal.

Checking: repo test command; page size/CSP/external-ref and syntax checks; synthetic-log hook scenarios in Go tests; headless-Chrome look at the page if available. Desktop GPUI and Android web views and drag feel on a phone are expected to remain unchecked and will be said so.

## factory · 2026-12-10 22:10
Built on `factory/FT280-achievements-paper-medals` (a2ba74b1, 30351bf2), pushed. Page (48,624 bytes) ported from the design doc without its catalogue/demo boards/font link: draggable wall with coast/edge-give/wheel, opened medal parts into solid slabs with side walls, press turns it to the bare card with the day; unearned medals are outline-only and opened show "Not yet". Hook now logs hour+length per message and derives all 64 badges from the logs; lookup/file events unlock too (announced with the next message). `goal`/`set_goal`/`ask` removed from page, hook, state and manifest (version 1.2.0); an existing `goal` file is ignored. `state` and `show` reveal name/how only for earned badges. Docs (`docs/plugins.md`, `canvas.go` example) updated; `canvas/state.json` regenerated.

Decisions beyond the plan: unknown message length stays empty (not 0), so unreadable messages cannot earn "Short and sweet"; the page table holds only id/outline/colour and takes names from state when earned; earned medals show no count/target (the design shows none); side walls are hidden seen straight from behind (Chrome draws some through the back card), and the page uses `overflow: clip` so a focused off-screen medal cannot scroll the page. Definitions: anniversary = message on/after the same month-day a year after the first; welcome-back/long-time-no-see = ≥7/≥30 days between message days; completionist = 63 earned not counting itself. Consequence on upgrade: existing history earns its new badges on the next event, all dated that day.

No installs. Tests: `go test ./...` passes with a throwaway HOME under umask 022 (manager re-ran `internal/plugins` and `skillscmd` green; the coder's one `skillscmd` failure was the sandbox umask 077 on an untouched package). gofmt and `go vet` clean; page checked in headless Chrome under the plugin CSP at desktop and phone sizes (drag/coast/wheel, open/turn/flip, malformed states), no console errors or network requests. Not checked: desktop GPUI and Android web views (backdrop-filter, 3D, drag smoothness on a phone), drag feel by hand, macOS BSD tools/bash 3.2. Moved to `review/`.

## factory · review · 2026-12-10 22:19
head: 30351bf24ae95e5949500a51bcaea9798473ae71
verdict: pass
notes:
- [P3] internal/plugins/builtin/achievements/canvas/index.html:555: an unearned medal still carries its badge's own colour in --hue (also set at :353 and :658-659), so the keyboard focus rings at :33 and :52 are drawn in that colour and give away the badge's set; set --hue to a neutral grey (e.g. #8a909c) when badge.earned is empty, on the tile, the medal and the zoom/card. Verified in headless Chrome: tab to unearned `first-words` shows an amber 2px ring (rgb(242,160,36)); opening unearned `whirlwind` shows a cyan Close ring (rgb(31,182,207)). The design says an unearned medal gives away no colour; mouse/touch users never see the ring, hence P3.

Reviewer ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` in the worktree (TMPDIR under the review dir, throwaway HOME, umask 022): exit 0, gofmt/vet clean, 177 packages ok. No `never` path changed; `web/console-nsh` unchanged. Hook checked directly (mawk and busybox awk identical; fresh message 0.26s, 12,000-message old-format history 0.54s; old/malformed lines earn no hour/length badges; concurrency unlocks once). Page checked in headless Chromium under the canvas CSP at desktop/phone sizes: 48,624 bytes, no console errors or network requests, drag/wheel/flip/open work, hostile state strings shown as text; unearned state/show reveal no name/how. No installs; worktree left clean, no commits. Not checked: bash 3.2/BSD tools and gawk on macOS, non-UTF-8 locale message length (`wc -m` may count bytes), desktop GPUI/Android web views, Firefox/Safari, touch/reduced-motion feel. Three new table cases cover about 35 of 64 conditions (round-the-clock, long streaks, high tiers, Halfway and Completionist never earned in a test) — recorded as residual risk, not a finding.

## factory · 2026-12-10 22:39
Shipped on the owner's word ("ship ready items, but do not add new tag"). Merged into master as dc208e76; master pushed at dc208e76. No tag, as asked. No linked issue or PR to close. The branch is kept.
