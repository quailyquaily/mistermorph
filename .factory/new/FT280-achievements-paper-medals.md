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
