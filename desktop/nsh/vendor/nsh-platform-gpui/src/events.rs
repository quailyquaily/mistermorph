//! GPUI's input events into a surface's input handlers ([`crate::input`]).
//!
//! [`install`] runs in the surface element's paint (GPUI's mouse and key
//! listeners last one frame): mouse presses on the surface's hitbox, and
//! moves and releases while a press that began there lasts (GPUI captures
//! nothing: the listeners see every event of the window), wheel and
//! touchpad scrolls the hitbox should handle, and keys while the surface's
//! focus handle is in the focus path. Keys are heard in the bubble phase:
//! while one of the surface's native components has the focus, GPUI gives
//! it each key first (its bindings, then its listeners) and nsh sees only
//! what it let through ([`crate::input::component_key`]). Positions become root coordinates
//! (the surface's origin in the window subtracted); times are seconds of
//! the surface's clock. Each handler ends with [`crate::rt::flush`].
//!
//! GPUI takes the cursor from the frame (`set_cursor_style` while
//! painting): a move onto a view with another cursor draws the surface
//! again. Touchpad scrolls carry GPUI's phases into [`crate::input::touchpad`]
//! and touchpad pinches go to [`crate::input::touchpad_pinch`].

use std::rc::Rc;

use gpui::{
    App, Bounds, CursorStyle, DispatchPhase, FocusHandle, Hitbox, KeyDownEvent, KeyUpEvent,
    MouseButton, MouseDownEvent, MouseExitEvent, MouseMoveEvent, MouseUpEvent, PinchEvent, Pixels,
    ScrollDelta, ScrollEvent, TouchPhase, Window,
};

use crate::{
    input::{Cursor, GesturePhase, KeyEvent, PointerEvent, PointerKind, WheelEvent},
    surface::Surface,
};

/// How many points a wheel line scrolls. GPUI counts a notch as three
/// lines on Linux and Windows (the systems' default), which then scrolls
/// 48 points as the Windows backend does; macOS reports lines of its own
/// (about one per notch, accelerated), counted as the macOS backend does.
#[cfg(target_os = "macos")]
pub(crate) const LINE: f32 = 10.0;
#[cfg(not(target_os = "macos"))]
pub(crate) const LINE: f32 = 16.0;

/// GPUI multiplies Wayland's touchpad amounts by this (`gpui-fast-linux`,
/// `wl_pointer::Event::Axis`), so scrolling runs ahead of every other app.
const WAYLAND_TOUCHPAD_GAIN: f32 = if cfg!(target_os = "linux") { 3.0 } else { 1.0 };

/// How many times the system's amount a wheel notch or touchpad movement
/// scrolls. At 1 a notch scrolled 48 points (about two lines of the
/// console's text) and a touchpad followed the fingers, which felt slow;
/// at 2 a notch scrolls 96, close to the 100 pixels of browsers on Windows.
/// macOS reports its own accelerated amounts and keeps them.
const SCROLL_GAIN: f32 = if cfg!(target_os = "macos") { 1.0 } else { 2.0 };

/// GPUI's scroll delta as nsh's `(dx, dy, precise)`. GPUI's deltas move
/// the content (positive: down / right); nsh's scroll toward the end.
/// Ctrl + wheel pinches instead ([`crate::input::wheel`]): its amounts
/// keep the system's size, so zooming keeps its pace.
///
/// Pages (a wheel set to scroll one screen at a time) are the viewport's
/// width and height; `page`, the surface's size, stands for it, as a page
/// is on the web backend. Steps, like lines, and never multiplied: a page
/// is a page.
fn scroll_amounts(delta: ScrollDelta, ctrl: bool, page: (f32, f32)) -> (f32, f32, bool) {
    let gain = if ctrl { 1.0 } else { SCROLL_GAIN };
    match delta {
        ScrollDelta::Pixels(p) => (
            -f32::from(p.x) / WAYLAND_TOUCHPAD_GAIN * gain,
            -f32::from(p.y) / WAYLAND_TOUCHPAD_GAIN * gain,
            true,
        ),
        ScrollDelta::Lines(l) => (-l.x * LINE * gain, -l.y * LINE * gain, false),
        ScrollDelta::Pages(p) => (-p.x * page.0, -p.y * page.1, false),
    }
}

/// Whether a scroll is GPUI's Wayland client reporting the fingers'
/// lift: an empty precise move.
fn touchpad_lift(dx: f32, dy: f32, precise: bool) -> bool {
    precise && cfg!(target_os = "linux") && dx == 0.0 && dy == 0.0
}

fn gesture_phase(phase: TouchPhase) -> GesturePhase {
    match phase {
        TouchPhase::Started => GesturePhase::Began,
        TouchPhase::Moved => GesturePhase::Moved,
        TouchPhase::Ended => GesturePhase::Ended,
        TouchPhase::Cancelled => GesturePhase::Cancelled,
    }
}

/// Whether a press moves the window's focus to the surface. A press on
/// content that cannot take the focus leaves it where the host put it (an
/// editor next to an embedded surface keeps its caret, #1926); with nothing
/// focused, or on a focusable view, the surface takes it.
fn takes_focus(focused: bool, other: bool, focusable: impl FnOnce() -> bool) -> bool {
    !focused && (!other || focusable())
}

/// Points the surface's hitbox: the cursor over `(x, y)` (root
/// coordinates) for the next frame, which is drawn when it changed.
fn update_cursor(surface: &Rc<Surface>, x: f32, y: f32) {
    let c = crate::input::cursor(surface, x, y);
    if surface.input.cursor.replace(c) != c {
        surface.invalidate();
    }
}

fn button(b: MouseButton) -> Option<u8> {
    Some(match b {
        MouseButton::Left => 0,
        MouseButton::Right => 1,
        MouseButton::Middle => 2,
        MouseButton::Navigate(gpui::NavigationDirection::Back) => 3,
        MouseButton::Navigate(gpui::NavigationDirection::Forward) => 4,
    })
}

/// Ends the press of the primary button whose release never came (the
/// window lost it to another one, a system gesture took it).
fn cancel_press(surface: &Rc<Surface>, modifiers: &gpui::Modifiers) {
    surface.input_pressed.set(surface.input_pressed.get() & !1);
    crate::input::pointer(
        surface,
        PointerEvent {
            kind: PointerKind::Cancel,
            x: 0.0,
            y: 0.0,
            button: 0,
            pointer: 1,
            touch: false,
            pen: false,
            time: surface.clock(),
            modifiers: crate::keys::modifiers(modifiers),
            clicks: 0,
            pressed_button: None,
        },
    );
}

fn root_point(surface: &Surface, position: gpui::Point<Pixels>) -> (f32, f32) {
    let (ox, oy) = surface.origin.get();
    (f32::from(position.x) - ox, f32::from(position.y) - oy)
}

fn cursor_style(c: Cursor) -> CursorStyle {
    match c {
        Cursor::Arrow => CursorStyle::Arrow,
        Cursor::Hand => CursorStyle::PointingHand,
        Cursor::Text => CursorStyle::IBeam,
        Cursor::Crosshair => CursorStyle::Crosshair,
        Cursor::Move => CursorStyle::OpenHand,
        Cursor::NotAllowed => CursorStyle::OperationNotAllowed,
        Cursor::ResizeEw => CursorStyle::ResizeLeftRight,
        Cursor::ResizeNs => CursorStyle::ResizeUpDown,
        Cursor::ResizeNwse => CursorStyle::ResizeUpLeftDownRight,
        Cursor::ResizeNesw => CursorStyle::ResizeUpRightDownLeft,
        Cursor::ResizeColumn => CursorStyle::ResizeColumn,
        Cursor::ResizeRow => CursorStyle::ResizeRow,
        Cursor::ResizeUp => CursorStyle::ResizeUp,
        Cursor::ResizeDown => CursorStyle::ResizeDown,
        Cursor::ResizeLeft => CursorStyle::ResizeLeft,
        Cursor::ResizeRight => CursorStyle::ResizeRight,
        Cursor::Wait | Cursor::Progress | Cursor::Help => CursorStyle::Arrow,
        Cursor::Hidden => CursorStyle::Arrow,
    }
}

/// Listens to the window's input for `surface` this frame: the main
/// window's (`root` `None`), or that of the window of the app's own whose
/// root node is `root` ([`crate::window`]), whose listeners pick views in
/// that root.
#[allow(clippy::too_many_arguments)]
pub(crate) fn install<V: gpui::EntityInputHandler>(
    surface: &Rc<Surface>,
    root: Option<nsh_core::NodeId>,
    focus: &FocusHandle,
    view: &gpui::WeakEntity<V>,
    hitbox: &Hitbox,
    bounds: Bounds<Pixels>,
    window: &mut Window,
    cx: &mut App,
) {
    let _in = crate::window::enter(surface, root);
    if surface.window_focus_requested.take() && !focus.is_focused(window) {
        let focus = focus.clone();
        window.defer(cx, move |window, cx| window.focus(&focus, cx));
    }
    // The focused field's caret shows while the surface has the window's
    // focus; text and input methods come through the input handler.
    let has_focus = crate::window::is_active(window, cx) && focus.is_focused(window);
    if crate::text_input::window_focus(surface, has_focus) {
        window.refresh();
    }
    if crate::text_input::wants_text(surface)
        && let Some(view) = view.upgrade()
    {
        window.handle_input(focus, gpui::ElementInputHandler::new(bounds, view), cx);
    }

    if hitbox.is_hovered(window) {
        let (x, y) = root_point(surface, window.mouse_position());
        let c = crate::input::cursor(surface, x, y);
        surface.input.cursor.set(c);
        window.set_cursor_style(cursor_style(c), hitbox);
    }

    let s = surface.clone();
    let h = hitbox.clone();
    let f = focus.clone();
    window.on_mouse_event(move |e: &MouseDownEvent, phase, window, cx| {
        let _in = crate::window::enter(&s, root);
        // Hit tested at the event's own position against the frame on
        // screen: a press is the surface's whatever the window last saw
        // (no move since it opened, keyboard input since).
        if phase != DispatchPhase::Bubble || !h.is_hovered_at(e.position, window) {
            return;
        }
        let Some(button) = button(e.button) else {
            return;
        };
        // A modal window of the app's own over this one takes the press.
        if crate::window::blocked(&s, root, cx) {
            cx.stop_propagation();
            return;
        }
        let (x, y) = root_point(&s, e.position);
        if takes_focus(f.is_focused(window), window.focused(cx).is_some(), || {
            crate::input::focusable_at(&s, x, y)
        }) {
            window.focus(&f, cx);
        }
        if button == 0 && s.input_pressed.get() & 1 != 0 {
            cancel_press(&s, &e.modifiers);
        }
        if button == 0 && crate::input::window_drag(&s, x, y) {
            if crate::window::movable(&s, root) {
                window.start_window_move();
            }
            return;
        }
        if button == 0
            && let Some(part) = crate::input::window_part(&s, x, y)
        {
            crate::window::part_pressed(&s, root, part, window, cx);
            cx.stop_propagation();
            return;
        }
        s.input_pressed.set(s.input_pressed.get() | 1 << button);
        crate::input::pointer(
            &s,
            PointerEvent {
                kind: PointerKind::Down,
                x,
                y,
                button,
                pointer: 1,
                touch: false,
                pen: false,
                time: s.clock(),
                modifiers: crate::keys::modifiers(&e.modifiers),
                clicks: e.click_count as u32,
                pressed_button: None,
            },
        );
        cx.stop_propagation();
        crate::rt::flush(cx);
    });

    let s = surface.clone();
    window.on_mouse_event(move |e: &MouseUpEvent, phase, window, cx| {
        let _in = crate::window::enter(&s, root);
        if phase != DispatchPhase::Bubble {
            return;
        }
        let Some(button) = button(e.button) else {
            return;
        };
        // Whatever this release ends, the button held is no longer known
        // (one pressed outside the surface, a Control-click released as
        // the left button): the next move says it again.
        s.input.button.set(None);
        if button == 0 {
            let (x, y) = root_point(&s, e.position);
            if crate::window::part_released(&s, root, x, y, window, cx) {
                crate::rt::flush(cx);
                return;
            }
        }
        let pressed = s.input_pressed.get();
        // GPUI's macOS window turns a Control-click into a secondary press
        // but releases it as the left button: that release is the
        // secondary button's.
        #[cfg(target_os = "macos")]
        let button = if button == 0 && pressed & 1 == 0 && pressed & 1 << 1 != 0 {
            1
        } else {
            button
        };
        if pressed & 1 << button == 0 {
            return;
        }
        s.input_pressed.set(pressed & !(1 << button));
        let (x, y) = root_point(&s, e.position);
        crate::input::pointer(
            &s,
            PointerEvent {
                kind: PointerKind::Up,
                x,
                y,
                button,
                pointer: 1,
                touch: false,
                pen: false,
                time: s.clock(),
                modifiers: crate::keys::modifiers(&e.modifiers),
                clicks: e.click_count as u32,
                pressed_button: None,
            },
        );
        crate::rt::flush(cx);
    });

    let s = surface.clone();
    let h = hitbox.clone();
    window.on_mouse_event(move |e: &MouseMoveEvent, phase, window, cx| {
        let _in = crate::window::enter(&s, root);
        if phase != DispatchPhase::Bubble {
            return;
        }
        let hovered = h.is_hovered_at(e.position, window);
        if e.pressed_button.is_none() {
            if s.input_pressed.get() & 1 != 0 {
                cancel_press(&s, &e.modifiers);
            }
            if s.input_pressed.get() & ((1 << 1) | (1 << 2)) != 0 {
                crate::input::cancel_aux_standard_buttons(&s);
            }
        }
        let pressed = s.input_pressed.get() != 0;
        let (x, y) = root_point(&s, e.position);
        let kind = if hovered || pressed {
            s.input_hovered.set(true);
            PointerKind::Move
        } else if s.input_hovered.replace(false) {
            PointerKind::Leave
        } else {
            return;
        };
        if hovered {
            update_cursor(&s, x, y);
        }
        crate::input::pointer(
            &s,
            PointerEvent {
                kind,
                x,
                y,
                button: 0,
                pointer: 1,
                touch: false,
                pen: false,
                time: s.clock(),
                modifiers: crate::keys::modifiers(&e.modifiers),
                clicks: 0,
                pressed_button: e.pressed_button.and_then(button),
            },
        );
        crate::rt::flush(cx);
    });

    // The mouse left the window (moves outside it while a button is down
    // still come as moves).
    let s = surface.clone();
    window.on_mouse_event(move |e: &MouseExitEvent, phase, _window, cx| {
        let _in = crate::window::enter(&s, root);
        if phase != DispatchPhase::Bubble
            || s.input_pressed.get() != 0
            || !s.input_hovered.replace(false)
        {
            return;
        }
        let (x, y) = root_point(&s, e.position);
        crate::input::pointer(
            &s,
            PointerEvent {
                kind: PointerKind::Leave,
                x,
                y,
                button: 0,
                pointer: 1,
                touch: false,
                pen: false,
                time: s.clock(),
                modifiers: crate::keys::modifiers(&e.modifiers),
                clicks: 0,
                pressed_button: e.pressed_button.and_then(button),
            },
        );
        crate::rt::flush(cx);
    });

    let s = surface.clone();
    let h = hitbox.clone();
    window.on_mouse_event(move |e: &ScrollEvent, phase, window, cx| {
        let _in = crate::window::enter(&s, root);
        if phase != DispatchPhase::Bubble || !h.should_handle_scroll(window) {
            return;
        }
        let (x, y) = root_point(&s, e.position);
        let (dx, dy, precise) = scroll_amounts(e.delta, e.modifiers.control, s.size());
        let event = WheelEvent {
            x,
            y,
            dx,
            dy,
            precise,
            modifiers: crate::keys::modifiers(&e.modifiers),
            time: s.clock(),
        };
        // GPUI's Wayland client reports every touchpad scroll as `Moved` and the fingers' lift
        // as an empty one: that is the gesture's end.
        let lifted = touchpad_lift(dx, dy, precise);
        let phase = if lifted {
            GesturePhase::Ended
        } else {
            gesture_phase(e.touch_phase)
        };
        // `onWheel` keeps GPUI's unit, pages in points; positive toward the
        // end, as `dx`.
        let delta = match e.delta {
            ScrollDelta::Pixels(_) | ScrollDelta::Pages(_) => nsh_core::WheelDelta::Points(
                nsh_core::geometry::point(nsh_core::Points(dx), nsh_core::Points(dy)),
            ),
            ScrollDelta::Lines(l) => {
                nsh_core::WheelDelta::Lines(nsh_core::geometry::point(-l.x, -l.y))
            }
        };
        let handled = if crate::input::wheel_event(&s, &event, delta, precise.then_some(phase)) {
            // The view took it; a gesture going on elsewhere still ends.
            if precise && matches!(phase, GesturePhase::Ended | GesturePhase::Cancelled) {
                let end = WheelEvent {
                    dx: 0.0,
                    dy: 0.0,
                    ..event
                };
                if lifted {
                    crate::input::touchpad_lifted(&s, end);
                } else {
                    crate::input::touchpad(&s, end, phase);
                }
            }
            true
        } else if lifted {
            crate::input::touchpad_lifted(&s, event)
        } else if precise {
            crate::input::touchpad(&s, event, phase)
        } else {
            crate::input::wheel(&s, event)
        };
        // Unhandled, it goes on to what is under the surface: the host
        // view embedding it scrolls (#1927).
        if handled {
            cx.stop_propagation();
        }
        crate::rt::flush(cx);
    });

    let s = surface.clone();
    let h = hitbox.clone();
    window.on_mouse_event(move |e: &PinchEvent, phase, window, cx| {
        let _in = crate::window::enter(&s, root);
        if phase != DispatchPhase::Bubble {
            return;
        }
        // A pinch begins over the surface and is its own until it ends.
        let ours = s.input.pinching();
        if !ours && (e.phase != TouchPhase::Started || !h.is_hovered_at(e.position, window)) {
            return;
        }
        let (x, y) = root_point(&s, e.position);
        crate::input::touchpad_pinch(&s, x, y, e.delta, gesture_phase(e.phase));
        cx.stop_propagation();
        crate::rt::flush(cx);
    });

    let s = surface.clone();
    window.on_key_event(move |e: &KeyDownEvent, phase, window, cx| {
        let _in = crate::window::enter(&s, root);
        if phase != DispatchPhase::Bubble {
            return;
        }
        crate::chrome::key_pressed(&s);
        if crate::window::blocked(&s, root, cx) {
            return;
        }
        // The key as GPUI reported it. A printable key nsh has no virtual
        // key code for (`?`, `é`) still runs the app's bindings, by its
        // canonical stroke, and reaches the focused view; a key with a code
        // keeps the code's meaning. Only the keymap or a listener needs it.
        let vk = crate::keys::vk_of(&e.keystroke.key);
        // A binding of typed characters needs the text the key types.
        let wants_raw = crate::input::hears_keys(&s)
            || (vk.is_none() && crate::keymap::mounted(&s))
            || crate::keymap::takes_typed(&s);
        let raw = wants_raw.then(|| crate::keys::RawKey::down(&e.keystroke, e.is_held));
        let event = KeyEvent {
            vk: vk.unwrap_or(0),
            down: true,
            repeat: e.is_held,
            modifiers: crate::keys::modifiers(&e.keystroke.modifiers),
        };
        let handled = if crate::native::focused(&s, window) {
            crate::input::component_key(&s, event, raw.as_ref())
        } else {
            crate::input::window_key(&s, event, raw)
        };
        // Escape nothing took closes a window that says so.
        let handled = handled
            || (vk == Some(crate::keys::VK_ESCAPE)
                && !e.is_held
                && crate::window::escape(&s, root, window, cx));
        if handled {
            cx.stop_propagation();
            window.prevent_default();
        }
        crate::rt::flush(cx);
    });

    let s = surface.clone();
    window.on_key_event(move |e: &KeyUpEvent, phase, window, cx| {
        let _in = crate::window::enter(&s, root);
        if phase != DispatchPhase::Bubble {
            return;
        }
        let vk = crate::keys::vk_of(&e.keystroke.key);
        let wants_raw =
            crate::input::hears_keys(&s) || (vk.is_none() && crate::keymap::mounted(&s));
        let raw = wants_raw.then(|| crate::keys::RawKey::up(&e.keystroke));
        let event = KeyEvent {
            vk: vk.unwrap_or(0),
            down: false,
            repeat: false,
            modifiers: crate::keys::modifiers(&e.keystroke.modifiers),
        };
        // A release a capture rule took is kept from the window's own
        // handlers, as a captured press is; so is the Alt release the
        // window swallows once Alt + key was ours.
        let handled = if crate::native::focused(&s, window) {
            crate::input::component_key(&s, event, raw.as_ref())
        } else {
            crate::input::window_key(&s, event, raw)
        };
        if handled {
            cx.stop_propagation();
            window.prevent_default();
        }
        crate::rt::flush(cx);
    });
    // The keymap's held key (see `crate::keymap::forget_held`), Alt alone
    // showing a menu bar that hides itself, and the views under a resting
    // mouse told of the new modifiers (`onMouseMove`).
    let s = surface.clone();
    window.on_modifiers_changed(move |e, _, cx| {
        let _in = crate::window::enter(&s, root);
        crate::keymap::forget_held(&s);
        let modifiers = crate::keys::modifiers(&e.modifiers);
        crate::chrome::modifiers_changed(&s, &modifiers);
        crate::input::modifiers_changed(&s, modifiers);
        crate::rt::flush(cx);
    });
}

#[cfg(test)]
mod tests {
    use gpui::{point, px};

    use super::*;

    fn pixels(x: f32, y: f32) -> ScrollDelta {
        ScrollDelta::Pixels(point(px(x), px(y)))
    }

    /// The surface's size, which a page scroll moves by.
    const PAGE: (f32, f32) = (800.0, 600.0);

    #[test]
    fn a_page_scrolls_the_surface_size_whatever_the_gain() {
        for ctrl in [false, true] {
            let (dx, dy, precise) = scroll_amounts(ScrollDelta::Pages(point(0.0, -1.0)), ctrl, PAGE);
            assert_eq!((dx, dy, precise), (0.0, 600.0, false));
        }
    }

    #[test]
    fn wheel_lines_scroll_by_the_gain() {
        // A notch down is three lines up in GPUI's terms (content moves up).
        let (dx, dy, precise) = scroll_amounts(ScrollDelta::Lines(point(0.0, -3.0)), false, PAGE);
        assert!(!precise);
        assert_eq!(dx, 0.0);
        assert_eq!(dy, 3.0 * LINE * SCROLL_GAIN);
        let (dx, dy, _) = scroll_amounts(ScrollDelta::Lines(point(3.0, 3.0)), false, PAGE);
        assert_eq!(
            (dx, dy),
            (-3.0 * LINE * SCROLL_GAIN, -3.0 * LINE * SCROLL_GAIN)
        );
    }

    #[test]
    fn touchpad_pixels_scroll_by_the_gain_after_the_wayland_divide() {
        let (dx, dy, precise) = scroll_amounts(pixels(6.0, -12.0), false, PAGE);
        assert!(precise);
        assert_eq!(dx, -6.0 / WAYLAND_TOUCHPAD_GAIN * SCROLL_GAIN);
        assert_eq!(dy, 12.0 / WAYLAND_TOUCHPAD_GAIN * SCROLL_GAIN);
    }

    #[test]
    fn scrolls_faster_than_the_system_off_macos() {
        let k = if cfg!(target_os = "macos") { 1.0 } else { 2.0 };
        assert_eq!(SCROLL_GAIN, k);
        let (_, notch, _) = scroll_amounts(ScrollDelta::Lines(point(0.0, -3.0)), false, PAGE);
        assert_eq!(notch, 3.0 * LINE * k);
    }

    #[test]
    fn ctrl_keeps_the_systems_amounts_for_zooming() {
        let (_, dy, _) = scroll_amounts(ScrollDelta::Lines(point(0.0, -1.0)), true, PAGE);
        assert_eq!(dy, LINE);
        let (dx, dy, _) = scroll_amounts(pixels(-9.0, 9.0), true, PAGE);
        assert_eq!(
            (dx, dy),
            (9.0 / WAYLAND_TOUCHPAD_GAIN, -9.0 / WAYLAND_TOUCHPAD_GAIN)
        );
    }

    #[test]
    fn empty_moves_stay_empty_and_lift_the_fingers() {
        for ctrl in [false, true] {
            let (dx, dy, precise) = scroll_amounts(pixels(0.0, 0.0), ctrl, PAGE);
            assert_eq!((dx, dy), (0.0, 0.0));
            assert_eq!(touchpad_lift(dx, dy, precise), cfg!(target_os = "linux"));
            let (dx, dy, precise) = scroll_amounts(ScrollDelta::Lines(point(0.0, 0.0)), ctrl, PAGE);
            assert_eq!((dx, dy), (0.0, 0.0));
            assert!(!touchpad_lift(dx, dy, precise));
        }
        // The smallest move is still a move, not a lift.
        let (dx, dy, precise) = scroll_amounts(pixels(0.0, 0.01), false, PAGE);
        assert!(dy < 0.0);
        assert!(!touchpad_lift(dx, dy, precise));
    }

    #[test]
    fn press_keeps_the_hosts_focus_on_unfocusable_content() {
        // #1926: the host's editor keeps its focus.
        assert!(!takes_focus(false, true, || false));
        // A field, or nothing focused yet: the surface takes it.
        assert!(takes_focus(false, true, || true));
        assert!(takes_focus(false, false, || false));
        // Already focused: nothing to do.
        assert!(!takes_focus(true, false, || true));
    }
}
