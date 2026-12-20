# Sidebar: its edge meets the window and the list's line in arcs, not right angles

## lyric · 2026-12-20 23:47
On wide windows the sidebar's right edge is a straight line from the top of the window to the bottom, and it meets both at a right angle. The line above Usage in the navigation meets the edge at a right angle too. The selected row already does better: its band flares into the edge in a small arc (`BandEdge` in `web/console-nsh/components/motion/Sag.tsx`, used by `components/frame/Sidebar.tsx`). Give these three places arcs as well, so the page reads as a rounded sheet beside the sidebar.

The approved look is on this branch, in `.factory/references/sidebar-edge-arcs/`: `corners-before-after.png` (close-ups, now and wanted), `window.png` (light, folded) and `dark-open.png` (dark, unfolded). They are mockups drawn with the Console's colours and sizes; the avatar, topics and messages in them are placeholders, not part of this item.

This is not built yet. Where the notes below say how the code works, that comes from reading the source; check it before relying on it.

### Expected behavior
- **Top and bottom.** The edge line bends to the right into the top and the bottom of the frame, in an arc of 12pt (the card radius, `RADIUS.card` in `components/corners.ts`). The sidebar's own fill fills the small corner outside each arc, so the page looks like a sheet with a rounded top-left and bottom-left corner.
- **The line above Usage.** It bends up into the edge in the same 6pt arc as the selected row's band. Its left inset, its place and the room around it stay as they are, and it still scrolls with the list.
- **The agent switcher is left alone.** Its size, its hover and open fill, and the line under it stay exactly as they are: that line stays straight and meets the edge as it does today.
- **The rest of the edge stays.** The selected row's band, its flare and its glide to the next row do not change. Colours, widths, text positions and accessibility do not change.
- **One even line.** The line's colour is translucent in the light theme, so where a bent line joins the edge it must not be painted twice: no darker spot at the join. The arcs at the top and bottom run out into the frame's edge without a blunt end.
- **Nothing is taken from the page.** The arcs lie over the page's outermost 12pt corners. They take no presses, and the page's content does not move. Dragging, pressing and using the keyboard on the sidebar's edge work as before.
- **Everywhere the sidebar shows:** folded and unfolded, and while it folds (the arcs keep their shape and stay on the edge); light and dark; the web and every desktop app. Under the incognito bar or the insecure-connection banner the top arc ends at the bar's lower edge. With the workbench open the bottom arc still ends at the window's bottom.
- **Phones do not change:** they have no sidebar, and the same navigation list in the More menu keeps its straight line.

### Notes from reading the code
- `BandEdge` is a canvas as wide as the sidebar, so the arcs need it to reach 12pt past the edge, over the page. The sidebar is already above the page (`z-10`), and the canvas takes no pointer events.
- The line above Usage is a separator drawn by `NavList`, inside the scrolling list, while the edge is drawn outside it. If the edge's canvas draws the bent line, it has to follow the scroll as the band does and must not run over the agent switcher.

### Out of scope
The agent switcher; other dividers and docked panels; a setting for the radius; phones.

### Acceptance checks
- Tests for what can be measured without looking: the sidebar's, the switcher's, the rows' and the page's frames are unchanged; a press in the page's top-left and bottom-left corner still reaches the page; folding by drag, press and keyboard still works; the phone's list keeps its straight line.
- Screenshots in the build note, compared with the pictures above: light and dark, folded and unfolded, the incognito bar shown, the workbench open, the list scrolled in a short window, and close-ups of the three joins.
- `docs/console/corners.md` (rule 4, "Docked panels keep square edges") says that the page beside the sidebar is the exception, and why.
- The Console's checks and tests pass as the repository's rules say.
