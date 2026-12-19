//! Scroll views: the GPUI side of [`nsh_core::scroll`], which holds
//! their offsets, wheel / touchpad / touch / keyboard scrolling with
//! momentum, snapping, zooming, the core's scroll requests and scroll
//! events.
//!
//! [`crate::render`] draws the children at [`ViewState::child_origin`],
//! which follows the offset, scaled by a zoomable view's zoom
//! ([`ViewState::child_matrix`], which hit tests and conversions follow
//! too). Every change of the offset or the zoom reaches
//! [`Host::moved`], which redraws, pins the sticky cells and feeds the
//! native scroll value in the same frame. Reports are coalesced to one per
//! frame by the view's frame client ([`Surface::on_frame`]), which also
//! runs glides, animated scrolls, the indicator's fade and the refresh
//! spinner, and stops when none of them is left; it tells the surface when
//! the motion next ends ([`nsh_core::scroll::deadline`]), so a scroll ends
//! and reports it on time while no frames are drawn.
//!
//! Here are what GPUI and the view tree do: drawing the indicator and
//! the refresh spinner, the sticky cells' views, and finding the scroll
//! view a key or a focused field moves. Mirrored (right to left)
//! horizontal lists keep their offsets left to right:
//! [`ViewState::child_origin`] places each child at the mirror image of
//! its frame, and keys are mirrored here.

use std::rc::Rc;

use nsh_core::{
    Color, Command, EventKind, EventPayload, NodeId, Point, Points, ScrollBehavior, Size,
    StickyCell, ViewKind,
    geometry::{Percentage, Radians, point},
    scroll::{self as shared, INDICATOR_THICK, KeyMove, ScrollHost, ScrollState},
};
use rustc_hash::FxHashSet;

use crate::{
    geom::Mat4,
    input::KeyEvent,
    render::DrawCx,
    surface::{Next, Surface},
    view::{NshView, ViewState},
};

/// A scroll view and its surface, as [`nsh_core::scroll`] drives them.
struct Host<'a> {
    surface: &'a Rc<Surface>,
    view: &'a NshView,
}

impl<'a> Host<'a> {
    fn new(surface: &'a Rc<Surface>, view: &'a NshView) -> Self {
        Self { surface, view }
    }
}

impl ScrollHost for Host<'_> {
    fn scroll<R>(&self, f: impl FnOnce(&ScrollState, Size<Points>) -> R) -> Option<R> {
        let state = self.view.state();
        let size = state.frame.size;
        state.scroll.as_ref().map(|s| f(s, size))
    }

    fn scroll_mut<R>(&self, f: impl FnOnce(&mut ScrollState, Size<Points>) -> R) -> Option<R> {
        let mut state = self.view.state_mut();
        let size = state.frame.size;
        state.scroll.as_mut().map(|s| f(s, size))
    }

    fn now(&self) -> f64 {
        self.surface.clock() * 1000.0
    }

    fn listens(&self, kind: EventKind) -> bool {
        self.view.state().events.contains(kind)
    }

    fn event(&self, kind: EventKind, payload: EventPayload) {
        self.surface.event(self.view.id(), kind, payload);
    }

    fn report(&self, offset: Point<Points>, applied: u32) {
        let id = self.view.id();
        self.surface.control(|c| c.scroll(id, offset, applied));
    }

    fn key_scrolled(&self, key_move: KeyMove) {
        let id = self.view.id();
        self.surface.control(|c| c.key_scrolled(id, key_move));
    }

    fn report_zoom(&self, scale: f32) {
        let id = self.view.id();
        self.surface.control(|c| c.zoom(id, scale));
    }

    fn moved(&self, offset: Point<Points>) {
        self.view.moved();
        pin_sticky(self.surface, self.view);
        let scrolled =
            self.surface
                .anim
                .borrow_mut()
                .scrolled(self.view.id(), offset.x.0, offset.y.0);
        if scrolled && self.surface.mounter.try_borrow().is_ok() {
            // While a batch is applied the surface writes animations after it.
            self.surface.write_animations();
        }
    }

    fn pulled(&self, distance: Points) {
        let pulled = self
            .surface
            .anim
            .borrow_mut()
            .pulled(self.view.id(), distance);
        if pulled && self.surface.mounter.try_borrow().is_ok() {
            self.surface.write_animations();
        }
    }

    fn relayout(&self) {
        self.view.moved();
        pin_sticky(self.surface, self.view);
    }

    fn redraw(&self) {
        self.view.changed();
    }

    fn attached(&self) -> bool {
        self.view.attached()
    }

    fn start_ticking(&self) {
        let view = self.view.clone();
        self.surface.on_frame(move |surface, now| {
            let host = Host::new(surface, &view);
            if !view.attached() {
                // Removed: nothing draws it; a later move starts again.
                shared::detached(&host);
                return Next::Done;
            }
            let now = now * 1000.0;
            if !shared::frame(&host, now) {
                return Next::Done;
            }
            // A glide's, an eased move's or a wheel's end; the indicator's
            // fade and the refresh spinner only draw.
            shared::deadline(&host, now).map_or(Next::Frame, |ms| Next::At(ms / 1000.0))
        });
    }

    fn wake_after(&self, ms: u64) -> bool {
        let weak = Rc::downgrade(self.surface);
        let view = self.view.clone();
        crate::rt::after_ms(ms, move || {
            if let Some(surface) = weak.upgrade() {
                shared::hold_ended(&Host::new(&surface, &view));
            }
        })
    }

    fn settled(&self) {
        let id = self.view.id();
        if self.surface.anim.borrow_mut().scroll_ended(id) {
            self.surface.ensure_ticking();
        }
    }
}

/// Whether `view` is a scroll view the user can scroll by `(dx, dy)`
/// ([`ScrollState::can_scroll`]). Input uses it to pick which of nested
/// scroll views a wheel moves.
pub(crate) fn can_scroll(view: &NshView, dx: f32, dy: f32) -> bool {
    let state = view.state();
    state
        .scroll
        .as_ref()
        .is_some_and(|s| s.can_scroll(state.frame.size, point(Points(dx), Points(dy))))
}

// Sticky cells.

/// Calls `f` with the view of node `id` in `view` (a child, or for a list
/// in the scroll view's viewport, the list's).
fn with_cell(surface: &Surface, view: &NshView, id: nsh_core::NodeId, f: impl FnOnce(&NshView)) {
    if let Ok(mounter) = surface.mounter.try_borrow() {
        if let Some(cell) = &mounter.views.get(id) {
            f(cell);
        }
        return;
    }
    // While a batch is applied: look among the children, then deeper (the
    // cells of a list in the scroll view's viewport are in the list).
    let mut views = view.with_children(|c| c.to_vec());
    if let Some(cell) = views.iter().find(|c| c.id() == id) {
        f(cell);
        return;
    }
    while let Some(v) = views.pop() {
        if v.id() == id {
            f(&v);
            return;
        }
        views.extend(v.with_children(|c| c.to_vec()));
    }
}

/// Translates the sticky cells to the offset.
fn pin_sticky(surface: &Surface, view: &NshView) {
    let state = view.state();
    let Some(s) = &state.scroll else { return };
    if s.sticky.is_empty() {
        return;
    }
    // An animated offset is the graph's (pinned again with its frames,
    // `pin_animated_sticky`, when it is being written).
    let anim = surface.anim.try_borrow().ok();
    let value = |n| anim.as_ref().map_or(0.0, |a| a.value(n));
    for (cell, shift) in s.sticky_shifts_with(value) {
        let shift = (shift.x.0, shift.y.0);
        with_cell(surface, view, cell, |cell| {
            let mut cs = cell.state_mut();
            if cs.shift != shift {
                cs.shift = shift;
                drop(cs);
                cell.moved();
            }
        });
    }
}

/// Pins again the sticky cells of the scroll views whose cells stick an
/// animated value further in, after the graph's values were written.
pub(crate) fn pin_animated_sticky(surface: &Surface) {
    let views: Vec<u32> = surface.anim.borrow().sticky_views().to_vec();
    for id in views {
        let view = surface
            .mounter
            .try_borrow()
            .ok()
            .and_then(|m| m.views.get(id));
        if let Some(view) = view {
            pin_sticky(surface, &view);
        }
    }
}

/// Whether scroll view `view` currently has any sticky cells.
pub(crate) fn has_sticky(view: &NshView) -> bool {
    view.state()
        .scroll
        .as_ref()
        .is_some_and(|s| !s.sticky.is_empty())
}

/// Keeps the sticky cells last among `view`'s children, so they draw (and
/// take pointers) above the other cells.
pub(crate) fn front_sticky(view: &NshView) {
    enum StickyIds {
        Small([NodeId; 8], usize),
        Set(FxHashSet<NodeId>),
    }
    let sticky = {
        let state = view.state();
        let Some(s) = &state.scroll else { return };
        if s.sticky.is_empty() {
            return;
        }
        if s.sticky.len() > 8 {
            StickyIds::Set(s.sticky.iter().map(|c| c.cell).collect())
        } else {
            let mut ids = [0; 8];
            for (dst, c) in ids.iter_mut().zip(&s.sticky) {
                *dst = c.cell;
            }
            StickyIds::Small(ids, s.sticky.len())
        }
    };
    view.move_children_to_end(|v| {
        let id = v.id();
        match &sticky {
            StickyIds::Small(ids, len) => ids[..*len].contains(&id),
            StickyIds::Set(set) => set.contains(&id),
        }
    });
}

// Mount items.

/// `ScrollConfig`.
pub(crate) fn config(
    surface: &Rc<Surface>,
    view: &NshView,
    horizontal: bool,
    indicator: bool,
    replaced: bool,
    mirrored: bool,
) {
    shared::config(
        &Host::new(surface, view),
        horizontal,
        indicator,
        replaced,
        mirrored,
    );
}

/// `ScrollContent`.
pub(crate) fn content(surface: &Rc<Surface>, view: &NshView, size: Size<Points>) {
    shared::content(&Host::new(surface, view), size);
}

/// `ScrollBy`.
pub(crate) fn scroll_by(surface: &Rc<Surface>, view: &NshView, dx: f32, dy: f32) {
    shared::scroll_by(&Host::new(surface, view), point(Points(dx), Points(dy)));
}

/// `StickyCells`. Returns whether `view` now has any sticky cells (caller
/// defers [`front_sticky`] to the end of the batch).
pub(crate) fn sticky(surface: &Rc<Surface>, view: &NshView, cells: Vec<StickyCell>) -> bool {
    let has_sticky = !cells.is_empty();
    let old = {
        let mut state = view.state_mut();
        let Some(s) = state.scroll.as_mut() else {
            return false;
        };
        std::mem::replace(&mut s.sticky, cells)
    };
    // Cells no longer sticky go back to their frames.
    for c in old {
        let still = view
            .state()
            .scroll
            .as_ref()
            .is_some_and(|s| s.sticky.iter().any(|n| n.cell == c.cell));
        if !still {
            with_cell(surface, view, c.cell, |cell| {
                cell.state_mut().shift = (0.0, 0.0);
                cell.moved();
            });
        }
    }
    pin_sticky(surface, view);
    has_sticky
}

/// `ScrollBehavior`.
pub(crate) fn behavior(surface: &Rc<Surface>, view: &NshView, behavior: &ScrollBehavior) {
    shared::behavior(&Host::new(surface, view), behavior);
}

/// `Refreshing`.
pub(crate) fn refreshing(surface: &Rc<Surface>, view: &NshView, refreshing: bool) {
    shared::refreshing(&Host::new(surface, view), refreshing);
}

/// `scrollTo`, `scrollToEnd` and `zoomTo`.
pub(crate) fn command(surface: &Rc<Surface>, view: &NshView, command: &Command) {
    shared::command(&Host::new(surface, view), command);
}

// Zooming.

/// Whether a pinch at `view` zooms it: a zoomable scroll view.
pub(crate) fn pinches(surface: &Rc<Surface>, view: &NshView) -> bool {
    view.kind() == ViewKind::Scroll && shared::pinches(&Host::new(surface, view))
}

/// A pinch (a touchpad's or two fingers') over `view`
/// ([`pinches`]) began.
pub(crate) fn pinch_begin(surface: &Rc<Surface>, view: &NshView) {
    shared::pinch_begin(&Host::new(surface, view));
}

/// The pinch is at `scale` times the zoom it began at, around `(x, y)`
/// (`view`'s coordinates); past the limits it rubber-bands.
pub(crate) fn pinch(surface: &Rc<Surface>, view: &NshView, scale: f32, x: f32, y: f32) {
    let at = point(Points(x), Points(y));
    shared::pinch(&Host::new(surface, view), scale, at);
}

/// The pinch around `(x, y)` ended: past the limits it springs back.
pub(crate) fn pinch_end(surface: &Rc<Surface>, view: &NshView, x: f32, y: f32) {
    shared::pinch_end(&Host::new(surface, view), point(Points(x), Points(y)));
}

// Input.

/// A finger or pen drag starts scrolling `view` (the mouse never drags
/// content).
pub(crate) fn drag_begin(surface: &Rc<Surface>, view: &NshView) {
    shared::drag_begin(&Host::new(surface, view));
}

/// The drag moved by `(dx, dy)` points since the last move (content
/// follows the pointer: positive scrolls toward the start).
pub(crate) fn drag_move(surface: &Rc<Surface>, view: &NshView, dx: f32, dy: f32) {
    shared::drag_move(&Host::new(surface, view), point(Points(dx), Points(dy)));
}

/// The drag ended with a velocity (points per second): a glide follows.
pub(crate) fn drag_end(surface: &Rc<Surface>, view: &NshView, vx: f32, vy: f32) {
    shared::drag_end(&Host::new(surface, view), vx, vy);
}

/// Whether a mouse press at `(x, y)` (view coordinates) grabs `view`'s
/// indicator, faded out or not: on the desktop it is a scroll bar.
pub(crate) fn grabs_thumb(view: &NshView, x: f32, y: f32) -> bool {
    let state = view.state();
    state.scroll.as_ref().is_some_and(|s| {
        s.grabs_thumb_within(
            state.frame.size,
            view.visible_bounds(),
            point(Points(x), Points(y)),
        )
    })
}

/// The mouse moved over `view`: its indicator shows (and fades again
/// once the mouse rests), as overlay scroll bars do.
pub(crate) fn hovered(surface: &Rc<Surface>, view: &NshView) {
    shared::hovered(&Host::new(surface, view));
}

/// The mouse grabbed `view`'s indicator ([`grabs_thumb`]).
pub(crate) fn thumb_begin(surface: &Rc<Surface>, view: &NshView) {
    shared::thumb_begin(&Host::new(surface, view));
}

/// The grabbed indicator was dragged by `(dx, dy)` points since it was
/// grabbed.
pub(crate) fn thumb_move(surface: &Rc<Surface>, view: &NshView, dx: f32, dy: f32) {
    shared::thumb_move(&Host::new(surface, view), point(Points(dx), Points(dy)));
}

/// The grabbed indicator was let go.
pub(crate) fn thumb_end(surface: &Rc<Surface>, view: &NshView) {
    shared::thumb_end(&Host::new(surface, view));
}

/// Draws a scroll view's indicator, over its content (inside its clip),
/// and the refresh spinner; the context is in the view's coordinates. The
/// indicator runs along what the views around `view` leave in sight of it
/// ([`NshView::visible_bounds`]).
pub(crate) fn draw_indicator(cx: &mut DrawCx<'_>, view: &NshView, state: &ViewState) {
    let Some(s) = &state.scroll else { return };
    let size = state.frame.size;
    if let Some((center, progress)) =
        s.spinner(size.width, state.events.contains(EventKind::Refresh))
    {
        draw_spinner(
            cx,
            center.x.0,
            center.y.0,
            progress,
            s.spinner_opacity(),
            s.live.spin,
        );
    }
    if !s.indicator || s.live.alpha <= 0.0 {
        return;
    }
    let Some((rect, _)) = s.thumb_within(size, view.visible_bounds()) else {
        return;
    };
    let (x, y, rw, rh) = (
        rect.origin.x.0,
        rect.origin.y.0,
        rect.size.width.0,
        rect.size.height.0,
    );
    // A knob with a thin border of the opposite tone, as UIKit's default
    // indicator style: the appearance says what the window is, not what
    // the content under the knob is, which may be light in a dark app.
    let a = s.live.alpha;
    let (knob, border) = if cx.dark {
        (
            Color::rgba(255, 255, 255, (140.0 * a) as u8),
            Color::rgba(0, 0, 0, (70.0 * a) as u8),
        )
    } else {
        (
            Color::rgba(0, 0, 0, (115.0 * a) as u8),
            Color::rgba(255, 255, 255, (110.0 * a) as u8),
        )
    };
    const RIM: f32 = 0.75;
    fill_rounded(
        cx,
        x - RIM,
        y - RIM,
        rw + 2.0 * RIM,
        rh + 2.0 * RIM,
        INDICATOR_THICK.0 / 2.0 + RIM,
        border,
    );
    fill_rounded(cx, x, y, rw, rh, INDICATOR_THICK.0 / 2.0, knob);
}

/// Bands a fading edge is drawn in at most: each costs a pass over the
/// content in sight, so more bands smooth the ramp for a linear cost.
const MAX_FADE_BANDS: u32 = 10;

/// The narrowest band of a fading edge, in device pixels: narrower ones
/// would not make the ramp look any smoother.
const MIN_FADE_BAND_PX: f32 = 2.0;

/// A scroll view's fading edges (`fadingEdgeLength`) this frame.
pub(crate) struct ContentFade {
    horizontal: bool,
    start: shared::EdgeFade,
    end: shared::EdgeFade,
    /// Children pinned to the viewport (a built-in scroll bar): chrome over
    /// the content, never faded.
    pinned: Vec<NodeId>,
}

/// The fades of a scroll view's content at the current offset, or `None`
/// when it fades nowhere (no `fadingEdgeLength`, or no content beyond
/// either edge): its children are then drawn as any view's.
pub(crate) fn content_fade(state: &ViewState) -> Option<ContentFade> {
    let s = state.scroll.as_ref()?;
    let fade = s.behavior.fading_edge;
    if fade.start.0 <= 0.0 && fade.end.0 <= 0.0 {
        return None;
    }
    let size = state.frame.size;
    let max = s.max(size);
    let (viewport, max, offset) = if s.horizontal {
        (size.width, max.x, s.x)
    } else {
        (size.height, max.y, s.y)
    };
    let (start, end) = shared::fading_edges(fade, viewport, viewport + max, offset);
    if !start.is_visible() && !end.is_visible() {
        return None;
    }
    let pinned = s
        .sticky
        .iter()
        .filter(|c| c.pinned)
        .map(|c| c.cell)
        .collect();
    Some(ContentFade {
        horizontal: s.horizontal,
        start,
        end,
        pinned,
    })
}

/// Draws a scroll view's children with its content faded toward the edges
/// of its axis; the context is in the view's coordinates, clipped to it.
///
/// GPUI has no alpha mask and no group opacity (no offscreen pass), so the
/// ramp is drawn in steps: the content is drawn once in each band across
/// the axis, clipped to the band (a content mask) at the band's opacity,
/// which every color, image and canvas is drawn with ([`DrawCx::color`]).
/// Bands are cut at device pixels, so each pixel is drawn in exactly one.
/// Each band is a pass over the children in sight; GPUI drops what falls
/// outside the band's mask. Pinned children (a built-in scroll bar) are
/// drawn after the bands at full opacity, as the indicator is.
pub(crate) fn draw_faded_children(
    cx: &mut DrawCx<'_>,
    view: &NshView,
    world: Mat4,
    fade: &ContentFade,
) {
    let unpinned = |child: &NshView| !fade.pinned.contains(&child.id());
    cx.set_transform(world);
    let size = view.state().frame.size;
    let window = cx.rect(0.0, 0.0, size.width.0, size.height.0);
    // Under a rotation or skew the bands' masks (rectangles of the window)
    // would overlap and draw the content twice: it is drawn unfaded.
    if !cx.axis_aligned() {
        crate::render::draw_children(cx, view, world, |_| true);
        return;
    }
    let [a, _, _, d, _, _] = cx.transform.affine();
    let (k, lo, hi) = if fade.horizontal {
        (a, f32::from(window.left()), f32::from(window.right()))
    } else {
        (d, f32::from(window.top()), f32::from(window.bottom()))
    };
    // A mirroring transform puts the view's start at the window's far side.
    let (first, last) = if k < 0.0 {
        (fade.end, fade.start)
    } else {
        (fade.start, fade.end)
    };
    let bands = fade_bands(lo, hi, k.abs(), cx.scale, first, last);
    let drawn = cx.drawn.len();
    for (from, to, opacity) in bands {
        let band = if fade.horizontal {
            gpui::Bounds::from_corners(
                gpui::point(gpui::px(from), cx.clip.origin.y),
                gpui::point(gpui::px(to), cx.clip.origin.y + cx.clip.size.height),
            )
        } else {
            gpui::Bounds::from_corners(
                gpui::point(cx.clip.origin.x, gpui::px(from)),
                gpui::point(cx.clip.origin.x + cx.clip.size.width, gpui::px(to)),
            )
        };
        cx.push_clip_window(band);
        cx.push_opacity(opacity);
        if !cx.culled() {
            crate::render::draw_children(cx, view, world, unpinned);
        }
        cx.pop();
        cx.pop();
    }
    // A hosted item (a web view) drawn in several bands is placed once.
    let mut i = drawn;
    while i < cx.drawn.len() {
        let item = cx.drawn[i].0.clone();
        if cx.drawn[drawn..i]
            .iter()
            .any(|(seen, _)| Rc::ptr_eq(seen, &item))
        {
            cx.drawn.remove(i);
        } else {
            i += 1;
        }
    }
    if !fade.pinned.is_empty() {
        crate::render::draw_children(cx, view, world, |child| !unpinned(child));
    }
}

/// The bands, `(from, to, opacity)` in window coordinates along the axis,
/// a view spanning `lo..hi` of the window (scaled by `k`, at `px` device
/// pixels a point) is drawn in, with fade `first` at `lo` and `last` at
/// `hi`: each fade in bands of stepped opacity, sampled at the band's
/// middle of the linear ramp, and the content between them whole.
fn fade_bands(
    lo: f32,
    hi: f32,
    k: f32,
    px: f32,
    first: shared::EdgeFade,
    last: shared::EdgeFade,
) -> Vec<(f32, f32, f32)> {
    let snap = |v: f32| (v * px).round() / px;
    // One edge's bands, from the edge at `edge` inward (`dir` ±1).
    let edge_bands = |fade: shared::EdgeFade, edge: f32, dir: f32| -> Vec<(f32, f32, f32)> {
        if !fade.is_visible() {
            return Vec::new();
        }
        let length = fade.length.0 * k;
        let n = ((length * px / MIN_FADE_BAND_PX).ceil() as u32).clamp(1, MAX_FADE_BANDS);
        let at = |i: u32| {
            if i == 0 {
                edge
            } else {
                snap(edge + dir * length * i as f32 / n as f32)
            }
        };
        let e = fade.edge_opacity();
        (0..n)
            .map(|i| {
                let opacity = e + (1.0 - e) * (i as f32 + 0.5) / n as f32;
                let (a, b) = (at(i), at(i + 1));
                (a.min(b), a.max(b), opacity)
            })
            .collect()
    };
    let mut bands = edge_bands(first, lo, 1.0);
    let mut tail = edge_bands(last, hi, -1.0);
    tail.reverse();
    let from = bands.last().map_or(lo, |b| b.1);
    // Fades held to half the viewport may meet; snapped, the end's first
    // band could reach a pixel into the start's last one.
    for band in &mut tail {
        band.0 = band.0.max(from);
        band.1 = band.1.max(from);
    }
    let to = tail.first().map_or(hi, |b| b.0);
    if to > from {
        bands.push((from, to, 1.0));
    }
    bands.extend(tail);
    bands.retain(|(a, b, _)| b > a);
    bands
}

/// Fills a rounded rectangle.
fn fill_rounded(cx: &mut DrawCx<'_>, x: f32, y: f32, w: f32, h: f32, radius: f32, color: Color) {
    cx.fill_rounded(x, y, w, h, radius, color);
}

/// The activity spinner's spokes ([`shared::spokes`]) at `(x, y)`.
fn draw_spinner(
    cx: &mut DrawCx<'_>,
    x: f32,
    y: f32,
    progress: Percentage,
    opacity: f32,
    spin: Radians,
) {
    let base = if cx.dark { 255.0 } else { 64.0 };
    let world = cx.transform;
    for (angle, fade) in shared::spokes(progress, spin) {
        let m = Mat4::new()
            .translate(x, y)
            .rotate(angle.0.to_degrees())
            .then(&world);
        cx.set_transform(m);
        let gray = base as u8;
        fill_rounded(
            cx,
            -1.25,
            -10.0,
            2.5,
            5.5,
            1.25,
            Color::rgba(gray, gray, gray, (fade * opacity * 255.0) as u8),
        );
    }
    cx.set_transform(world);
}

/// A wheel or touchpad scroll starts on `view` (a touchpad gesture: it
/// ends with [`wheel_end`]).
pub(crate) fn wheel_begin(surface: &Rc<Surface>, view: &NshView) {
    shared::wheel_begin(&Host::new(surface, view));
}

/// Scrolls `view` by `(dx, dy)` points (positive toward the end). Without
/// [`wheel_begin`] it is a mouse wheel, which settles when idle.
pub(crate) fn wheel(surface: &Rc<Surface>, view: &NshView, dx: f32, dy: f32) {
    shared::wheel(&Host::new(surface, view), point(Points(dx), Points(dy)));
}

/// A mouse wheel's notch of `(dx, dy)` points, `line` points a line along
/// each axis: in the view's own lines (`wheelLineHeight`), and gliding on
/// a `smoothWheel` view unless the system reduces motion. `None` once it
/// glides, else the notch for the platform's own wheel to take.
pub(crate) fn wheel_notch(
    surface: &Rc<Surface>,
    view: &NshView,
    dx: f32,
    dy: f32,
    line: Point<Points>,
) -> Option<(f32, f32)> {
    let host = Host::new(surface, view);
    let d = shared::wheel_line(&host, point(Points(dx), Points(dy)), line);
    if !surface.environment.get().reduce_motion && shared::smooth_wheel(&host) {
        shared::wheel_smooth(&host, d);
        return None;
    }
    Some((d.x.0, d.y.0))
}

/// The wheel scroll ended (velocity in points per second; 0 for wheels
/// without momentum).
pub(crate) fn wheel_end(surface: &Rc<Surface>, view: &NshView, vx: f32, vy: f32) {
    shared::wheel_end(&Host::new(surface, view), vx, vy);
}

// The keyboard.

/// What a key scrolls: whether along the horizontal axis, and how.
fn key_move(event: &KeyEvent) -> Option<(bool, KeyMove)> {
    let m = event.modifiers;
    if !event.down || m.alt || m.meta {
        return None;
    }
    // Ctrl+Home / Ctrl+End go to the edges, as in browsers; other Ctrl,
    // Alt and Windows key combinations are shortcuts (Alt+Left goes back).
    shared::vk_key_move(event.vk, m.shift, m.ctrl)
}

/// Scrolls the scroll views around `target` (animated) so that it shows,
/// as iOS and Android do for the focused field: text inputs call it when
/// they get the focus.
pub(crate) fn reveal(surface: &Rc<Surface>, target: &NshView) {
    let Some(bounds) = target.to_root().and_then(|m| {
        let s = target.state();
        m.bounds(0.0, 0.0, s.frame.size.width.0, s.frame.size.height.0)
    }) else {
        return;
    };
    // Content moved by the scroll views inside, which bounds measured now
    // do not show yet.
    let (mut moved_x, mut moved_y) = (0.0, 0.0);
    let mut current = target.parent_view();
    while let Some(view) = current {
        current = view.parent_view();
        if view.kind() != ViewKind::Scroll {
            continue;
        }
        let Some((ox, oy)) = view.to_root().and_then(|m| m.map(0.0, 0.0)) else {
            continue;
        };
        let Some(horizontal) = view.state().scroll.as_ref().map(|s| s.horizontal) else {
            continue;
        };
        let (start, len) = if horizontal {
            (bounds.0 - ox - moved_x, bounds.2)
        } else {
            (bounds.1 - oy - moved_y, bounds.3)
        };
        let moved = shared::reveal(&Host::new(surface, &view), Points(start), Points(len)).0;
        if horizontal {
            moved_x += moved;
        } else {
            moved_y += moved;
        }
    }
}

/// Keyboard scrolling (arrows by a line, Page Up / Page Down and Space /
/// Shift+Space by a page, Home / End to the edges) of the innermost
/// scroll view under `(x, y)` (root coordinates; the middle of the window
/// when the pointer is outside it) that can move that way. Fields keep
/// their keys, also those they do not use: Down in a one-line field is no
/// scroll. True when handled.
pub(crate) fn key(surface: &Rc<Surface>, event: &KeyEvent, x: f32, y: f32) -> bool {
    let Some((horizontal, m)) = key_move(event) else {
        return false;
    };
    if crate::text_input::focused(surface).is_some() {
        return false;
    }
    let root = &surface.input_root();
    let (w, h) = {
        let s = root.state();
        (s.frame.size.width.0, s.frame.size.height.0)
    };
    let (x, y) = if x >= 0.0 && y >= 0.0 && x < w && y < h {
        (x, y)
    } else {
        (w / 2.0, h / 2.0)
    };
    let Some(view) = pick(root, x, y).and_then(|v| key_scroll_view(&v, horizontal, m.sign()))
    else {
        return false;
    };
    // Left and Right follow what they show in a right-to-left list.
    shared::desktop_key_scroll(&Host::new(surface, &view), m, horizontal);
    true
}

/// The innermost scroll view from `view` outwards that a key moving
/// towards `sign` along an axis can move; for vertical keys one along
/// that axis first, then a horizontal one (as vertical wheels move those).
fn key_scroll_view(view: &NshView, horizontal: bool, sign: f32) -> Option<NshView> {
    let mut chain = Vec::new();
    let mut current = Some(view.clone());
    while let Some(v) = current {
        current = v.parent_view();
        if v.kind() != ViewKind::Scroll {
            continue;
        }
        let (dx, dy) = {
            let state = v.state();
            let mirrored = state.scroll.as_ref().is_some_and(|s| s.mirrored);
            if horizontal {
                // can_scroll mirrors horizontal deltas; keys are mirrored
                // in `key`, so undo it here.
                (if mirrored { -sign } else { sign }, 0.0)
            } else {
                (0.0, sign)
            }
        };
        if can_scroll(&v, dx, dy) {
            chain.push(v);
        }
    }
    let along = |v: &NshView| v.state().scroll.as_ref().is_some_and(|s| s.horizontal) == horizontal;
    let first = chain.iter().position(along).unwrap_or(0);
    chain.into_iter().nth(first)
}

/// The innermost view at `(x, y)` (`view`'s coordinates).
fn pick(view: &NshView, x: f32, y: f32) -> Option<NshView> {
    let state = view.state();
    if state.style.hidden || state.concealed {
        return None;
    }
    let inside =
        x >= 0.0 && y >= 0.0 && x < state.frame.size.width.0 && y < state.frame.size.height.0;
    if !inside && (state.clips() || state.overflow.is_none()) {
        return None;
    }
    // Outside its clip path, neither it nor anything in it.
    if state.style.clip_path().is_some_and(|c| {
        !c.contains(
            state.frame.size,
            nsh_core::geometry::point(Points(x), Points(y)),
        )
    }) {
        return None;
    }
    let hit = view.with_children(|children| {
        children.iter().rev().find_map(|child| {
            let local = state.child_matrix(&child.state());
            let (cx, cy) = local.unproject(x, y)?;
            pick(child, cx, cy)
        })
    });
    hit.or_else(|| inside.then(|| view.clone()))
}

#[cfg(test)]
mod tests {
    use nsh_core::{Bounds, Point, Points, Size, scroll::KEY_LINE};

    use super::*;
    use crate::{
        input::Modifiers,
        keys::{VK_DOWN, VK_END, VK_HOME, VK_LEFT, VK_NEXT, VK_SPACE},
    };

    fn scroll_view(w: f32, h: f32, content: (f32, f32), horizontal: bool) -> NshView {
        let view = NshView::new(2, ViewKind::Scroll);
        {
            let mut state = view.state_mut();
            state.frame = Bounds {
                origin: Point {
                    x: Points(0.0),
                    y: Points(0.0),
                },
                size: Size {
                    width: Points(w),
                    height: Points(h),
                },
            };
            let s = state.scroll.as_mut().unwrap();
            s.content = nsh_core::geometry::size(Points(content.0), Points(content.1));
            s.horizontal = horizontal;
        }
        view
    }

    #[test]
    fn content_fades_only_with_a_length_and_content_beyond_an_edge() {
        let view = scroll_view(300.0, 400.0, (300.0, 1000.0), false);
        // No `fadingEdgeLength`: drawn as any view's children, at no cost.
        assert!(content_fade(&view.state()).is_none());
        view.state_mut()
            .scroll
            .as_mut()
            .unwrap()
            .behavior
            .fading_edge = nsh_core::FadingEdge::both(Points(20.0));
        // At the top only the bottom fades.
        let fade = content_fade(&view.state()).unwrap();
        assert!(!fade.start.is_visible());
        assert_eq!((fade.end.length, fade.end.strength), (Points(20.0), 1.0));
        // Ten points down the top fade is half grown in.
        view.state_mut().scroll.as_mut().unwrap().y = Points(10.0);
        let fade = content_fade(&view.state()).unwrap();
        assert_eq!(fade.start.strength, 0.5);
        // Content that fits fades nowhere.
        let fits = scroll_view(300.0, 400.0, (300.0, 300.0), false);
        fits.state_mut()
            .scroll
            .as_mut()
            .unwrap()
            .behavior
            .fading_edge = nsh_core::FadingEdge::both(Points(20.0));
        assert!(content_fade(&fits.state()).is_none());
    }

    #[test]
    fn fade_bands_tile_the_view_and_ramp_toward_the_edges() {
        let fade = |length: f32, strength: f32| shared::EdgeFade {
            length: Points(length),
            strength,
        };
        // A view at 10..410 of the window, 2 device pixels a point: 20
        // points of fade are 40 pixels, ten bands of 2 points.
        let bands = fade_bands(10.0, 410.0, 1.0, 2.0, fade(20.0, 1.0), fade(20.0, 0.5));
        assert_eq!(bands.len(), 21);
        // Contiguous, without gaps or overlaps, from edge to edge.
        assert_eq!(bands[0].0, 10.0);
        assert_eq!(bands.last().unwrap().1, 410.0);
        for pair in bands.windows(2) {
            assert_eq!(pair[0].1, pair[1].0);
        }
        // Clear toward the start, half toward the end, whole between.
        assert!((bands[0].2 - 0.05).abs() < 1e-6);
        assert!(bands[..10].windows(2).all(|p| p[0].2 < p[1].2));
        assert_eq!(bands[10], (30.0, 390.0, 1.0));
        assert!((bands[20].2 - 0.525).abs() < 1e-6);
        // Inner edges fall on device pixels.
        assert!(bands.iter().all(|b| (b.0 * 2.0).fract() == 0.0));
        // No fade at the start: the content runs whole to it.
        let bands = fade_bands(0.0, 100.0, 1.0, 1.0, fade(10.0, 0.0), fade(10.0, 1.0));
        assert_eq!(bands[0], (0.0, 90.0, 1.0));
        // Fades that meet leave no band between them.
        let bands = fade_bands(0.0, 33.0, 1.0, 1.0, fade(16.5, 1.0), fade(16.5, 1.0));
        assert!(bands.iter().all(|b| b.2 < 1.0));
        for pair in bands.windows(2) {
            assert!(pair[0].1 <= pair[1].0);
        }
    }

    #[test]
    fn can_scroll_follows_edges_and_mirroring() {
        let view = scroll_view(300.0, 400.0, (300.0, 1000.0), false);
        view.state_mut().scroll.as_mut().unwrap().behavior.enabled = true;
        assert!(can_scroll(&view, 0.0, 10.0));
        assert!(!can_scroll(&view, 0.0, -10.0));
        view.state_mut().scroll.as_mut().unwrap().y = Points(600.0);
        assert!(!can_scroll(&view, 0.0, 10.0));
        view.state_mut().scroll.as_mut().unwrap().behavior.enabled = false;
        assert!(!can_scroll(&view, 0.0, -10.0));

        let row = scroll_view(300.0, 100.0, (1000.0, 100.0), true);
        {
            let mut state = row.state_mut();
            let s = state.scroll.as_mut().unwrap();
            s.behavior.enabled = true;
            s.mirrored = true;
        }
        // Right to left: content past the start is on the left.
        assert!(can_scroll(&row, -10.0, 0.0));
        assert!(!can_scroll(&row, 10.0, 0.0));
        // Vertical wheels move horizontal lists, unmirrored.
        assert!(can_scroll(&row, 0.0, 10.0));
        assert_eq!(key_scroll_view(&row, true, -1.0), None);
        assert_eq!(key_scroll_view(&row, true, 1.0), Some(row.clone()));
    }

    fn key(vk: u16, modifiers: Modifiers) -> KeyEvent {
        KeyEvent {
            vk,
            down: true,
            repeat: false,
            modifiers,
        }
    }

    #[test]
    fn scroll_keys() {
        let none = Modifiers::default();
        let shift = Modifiers {
            shift: true,
            ..none
        };
        let alt = Modifiers { alt: true, ..none };
        assert_eq!(
            key_move(&key(VK_DOWN, none)),
            Some((false, KeyMove::Points(KEY_LINE)))
        );
        assert_eq!(
            key_move(&key(VK_LEFT, none)),
            Some((true, KeyMove::Points(-KEY_LINE)))
        );
        assert_eq!(
            key_move(&key(VK_SPACE, shift)),
            Some((false, KeyMove::Pages(-1.0)))
        );
        assert_eq!(
            key_move(&key(VK_NEXT, none)),
            Some((false, KeyMove::Pages(1.0)))
        );
        assert_eq!(key_move(&key(VK_END, none)), Some((false, KeyMove::End)));
        assert_eq!(key_move(&key(VK_LEFT, alt)), None);
        assert_eq!(key_move(&key(b'A' as u16, none)), None);
        let ctrl = Modifiers { ctrl: true, ..none };
        assert_eq!(key_move(&key(VK_HOME, ctrl)), Some((false, KeyMove::Start)));
        assert_eq!(key_move(&key(VK_DOWN, ctrl)), None);
        let up = KeyEvent {
            down: false,
            ..key(VK_DOWN, none)
        };
        assert_eq!(key_move(&up), None);
    }

    #[test]
    fn pick_finds_scrolled_children() {
        let root = NshView::new(0, ViewKind::View);
        root.state_mut().frame = Bounds {
            origin: Point {
                x: Points(0.0),
                y: Points(0.0),
            },
            size: Size {
                width: Points(300.0),
                height: Points(400.0),
            },
        };
        let scroll = scroll_view(300.0, 400.0, (300.0, 1000.0), false);
        scroll.insert_before(&root, None);
        let cell = NshView::new(4, ViewKind::View);
        cell.state_mut().frame = Bounds {
            origin: Point {
                x: Points(0.0),
                y: Points(500.0),
            },
            size: Size {
                width: Points(300.0),
                height: Points(50.0),
            },
        };
        cell.insert_before(&scroll, None);
        assert_eq!(pick(&root, 10.0, 10.0), Some(scroll.clone()));
        scroll.state_mut().scroll.as_mut().unwrap().y = Points(480.0);
        assert_eq!(pick(&root, 10.0, 30.0), Some(cell.clone()));
    }

    fn sticky_cell(cell: nsh_core::NodeId, start: f32, end: f32) -> StickyCell {
        let mut s = StickyCell::default();
        s.cell = cell;
        s.start = Points(start);
        s.end = Points(end);
        s
    }

    #[test]
    fn sticky_cells_stay_on_top_after_batch_inserts() {
        use nsh_core::{MountItem, NodeId, ROOT_ID};

        let surface = Surface::new(Default::default());
        let apply_batch = |items: &[MountItem]| {
            let mut mounter = surface.mounter.borrow_mut();
            for item in items {
                mounter.apply(&surface, item);
            }
            mounter.end_batch(&surface);
        };
        let child_ids = |scroll: &NshView| -> Vec<NodeId> {
            scroll.with_children(|children| children.iter().map(NshView::id).collect())
        };

        apply_batch(&[
            MountItem::Create {
                id: 2,
                kind: ViewKind::Scroll,
            },
            MountItem::Insert {
                parent: ROOT_ID,
                child: 2,
                before: None,
            },
            MountItem::Create {
                id: 10,
                kind: ViewKind::View,
            },
            MountItem::Insert {
                parent: 2,
                child: 10,
                before: None,
            },
            MountItem::Create {
                id: 11,
                kind: ViewKind::View,
            },
            MountItem::Insert {
                parent: 2,
                child: 11,
                before: None,
            },
            MountItem::Create {
                id: 12,
                kind: ViewKind::View,
            },
            MountItem::Insert {
                parent: 2,
                child: 12,
                before: None,
            },
            MountItem::StickyCells {
                id: 2,
                cells: vec![sticky_cell(10, 0.0, 200.0), sticky_cell(12, 0.0, 1000.0)],
            },
        ]);
        let scroll = surface.mounter.borrow().views.get(2).unwrap();
        assert_eq!(child_ids(&scroll), vec![11, 10, 12]);

        apply_batch(&[
            MountItem::Create {
                id: 13,
                kind: ViewKind::View,
            },
            MountItem::Insert {
                parent: 2,
                child: 13,
                before: Some(12),
            },
            MountItem::Create {
                id: 14,
                kind: ViewKind::View,
            },
            MountItem::Insert {
                parent: 2,
                child: 14,
                before: None,
            },
            MountItem::Create {
                id: 15,
                kind: ViewKind::View,
            },
            MountItem::Insert {
                parent: 2,
                child: 15,
                before: None,
            },
        ]);
        assert_eq!(child_ids(&scroll), vec![11, 13, 14, 15, 10, 12]);

        apply_batch(&[
            MountItem::StickyCells {
                id: 2,
                cells: Vec::new(),
            },
            MountItem::Create {
                id: 16,
                kind: ViewKind::View,
            },
            MountItem::Insert {
                parent: 2,
                child: 16,
                before: None,
            },
        ]);
        assert_eq!(child_ids(&scroll), vec![11, 13, 14, 15, 10, 12, 16]);
    }

    #[test]
    #[ignore = "benchmark: sticky scroll batch inserts"]
    fn bench_sticky_insert_batch() {
        use std::time::Instant;

        use nsh_core::{MountItem, NodeId, ROOT_ID};

        let apply_batch = |surface: &Rc<Surface>, items: &[MountItem]| {
            let mut mounter = surface.mounter.borrow_mut();
            for item in items {
                mounter.apply(surface, item);
            }
            mounter.end_batch(surface);
        };
        let run_case = |rows: usize, stickies: usize, append_rows: usize| {
            let surface = Surface::new(Default::default());
            let mut init = vec![
                MountItem::Create {
                    id: 2,
                    kind: ViewKind::Scroll,
                },
                MountItem::Insert {
                    parent: ROOT_ID,
                    child: 2,
                    before: None,
                },
            ];
            let mut cells = Vec::with_capacity(stickies);
            for s in 0..stickies {
                let id = 10 + s as NodeId;
                init.push(MountItem::Create {
                    id,
                    kind: ViewKind::View,
                });
                init.push(MountItem::Insert {
                    parent: 2,
                    child: id,
                    before: None,
                });
                cells.push(sticky_cell(id, (s * 200) as f32, ((s + 1) * 200) as f32));
            }
            init.push(MountItem::StickyCells { id: 2, cells });
            apply_batch(&surface, &init);

            let base = 10 + stickies as NodeId;
            let mut batch = Vec::with_capacity(rows * 2);
            for i in 0..rows {
                let id = base + i as NodeId;
                batch.push(MountItem::Create {
                    id,
                    kind: ViewKind::View,
                });
                batch.push(MountItem::Insert {
                    parent: 2,
                    child: id,
                    before: None,
                });
            }
            let t0 = Instant::now();
            apply_batch(&surface, &batch);
            let mount_ms = t0.elapsed().as_secs_f64() * 1000.0;

            let scroll = surface.mounter.borrow().views.get(2).unwrap();
            scroll.with_children(|children| {
                let tail: Vec<NodeId> = children[children.len() - stickies..]
                    .iter()
                    .map(NshView::id)
                    .collect();
                let expected: Vec<NodeId> = (10..10 + stickies as NodeId).collect();
                assert_eq!(tail, expected);
            });

            let mut append = Vec::with_capacity(append_rows * 2);
            let append_base = base + rows as NodeId;
            for i in 0..append_rows {
                let id = append_base + i as NodeId;
                append.push(MountItem::Create {
                    id,
                    kind: ViewKind::View,
                });
                append.push(MountItem::Insert {
                    parent: 2,
                    child: id,
                    before: None,
                });
            }
            let t1 = Instant::now();
            apply_batch(&surface, &append);
            let append_ms = t1.elapsed().as_secs_f64() * 1000.0;
            (mount_ms, append_ms)
        };

        let _ = run_case(20, 4, 10);
        for (rows, stickies, append_rows) in [(1_000, 20, 200), (2_000, 20, 200)] {
            let (mount_ms, append_ms) = run_case(rows, stickies, append_rows);
            println!(
                "gpui rows={rows} sticky={stickies} mount_ms={mount_ms:.3} append_{append_rows}_ms={append_ms:.3}"
            );
        }
    }
}
