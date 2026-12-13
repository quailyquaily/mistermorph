//! What `morph.visibility` tells the console: whether the main window is shown and has the
//! keyboard. GPUI's `Window::is_visible` and `Window::is_window_active` are caches filled when an
//! activation or occlusion callback runs. That callback is registered after the window exists and
//! is delivered later, so a notification that fired first never runs again and the cache can stay
//! false while the window is key. The console then never treats the open thread as viewed.
//!
//! Each send reads the platform now. macOS: key is `isKeyWindow`, shown is `isVisible &&
//! !isMiniaturized`. Windows: focused is this window equaling `GetForegroundWindow` (no foreground
//! window falls back to the GPUI cache); shown is `IsWindowVisible && !IsIconic`. Linux keeps the
//! GPUI cache: a native shown check is not reliable there.

use nsh_platform_gpui::gpui::Window;

/// The payload fields, under the names `web/console-nsh/lib/platform.ts` already reads.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct Attention {
    pub visible: bool,
    pub focused: bool,
}

/// GPUI's cached bits at the moment of a send (`Window::is_visible`, `Window::is_window_active`).
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct GpuiAttention {
    pub visible: bool,
    pub focused: bool,
}

/// A native reading taken for one send. `Cached` is Linux, or a window whose native handle is not
/// there to read.
///
/// The other platforms' variants are constructed in tests on every host, and only the current
/// platform constructs them in the app.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
#[cfg_attr(not(test), allow(dead_code))]
pub(crate) enum NativeAttention {
    Mac {
        key: bool,
        visible: bool,
        miniaturized: bool,
    },
    /// `foreground` is `GetForegroundWindow` (`None` when it returns no window). `hwnd` is this
    /// window. `window_visible` is `IsWindowVisible` and `iconic` is `IsIconic`, both `None` when
    /// this window's handle is missing.
    Windows {
        foreground: Option<isize>,
        hwnd: Option<isize>,
        window_visible: Option<bool>,
        iconic: Option<bool>,
    },
    Cached,
}

/// The host event for one native reading and the GPUI cache beside it.
pub(crate) fn map_attention(native: NativeAttention, cache: GpuiAttention) -> Attention {
    match native {
        NativeAttention::Mac {
            key,
            visible,
            miniaturized,
        } => Attention {
            focused: key,
            visible: visible && !miniaturized,
        },
        NativeAttention::Windows {
            foreground,
            hwnd,
            window_visible,
            iconic,
        } => Attention {
            // No foreground window, or no handle of our own to compare with it: the cache.
            focused: match (foreground, hwnd) {
                (Some(foreground), Some(hwnd)) => foreground == hwnd,
                _ => cache.focused,
            },
            visible: match (window_visible, iconic) {
                (Some(visible), Some(iconic)) => visible && !iconic,
                _ => cache.visible,
            },
        },
        NativeAttention::Cached => Attention {
            visible: cache.visible,
            focused: cache.focused,
        },
    }
}

/// Live attention for `window`, read now. Call this on every send, including a visibility-only
/// observer: it does not reuse a previous reading.
pub(crate) fn for_window(window: &Window) -> Attention {
    map_attention(
        live(window),
        GpuiAttention {
            visible: window.is_visible(),
            focused: window.is_window_active(),
        },
    )
}

#[cfg(target_os = "macos")]
fn live(window: &Window) -> NativeAttention {
    use objc2_app_kit::NSView;
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};

    let native = (|| {
        let handle = HasWindowHandle::window_handle(window).ok()?;
        let RawWindowHandle::AppKit(handle) = handle.as_raw() else {
            return None;
        };
        // SAFETY: GPUI owns this live NSView, and these sends run on AppKit's main thread. The
        // borrowed view does not outlive this call; `window()` retains the NSWindow.
        let view = unsafe { &*handle.ns_view.as_ptr().cast::<NSView>() };
        view.window()
    })();
    let Some(native) = native else {
        return NativeAttention::Cached;
    };
    NativeAttention::Mac {
        key: native.isKeyWindow(),
        visible: native.isVisible(),
        miniaturized: native.isMiniaturized(),
    }
}

#[cfg(windows)]
fn live(window: &Window) -> NativeAttention {
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};
    use windows_sys::Win32::{
        Foundation::HWND,
        UI::WindowsAndMessaging::{GetForegroundWindow, IsIconic, IsWindowVisible},
    };

    let hwnd = (|| {
        let handle = HasWindowHandle::window_handle(window).ok()?;
        let RawWindowHandle::Win32(handle) = handle.as_raw() else {
            return None;
        };
        Some(handle.hwnd.get() as HWND)
    })();
    // SAFETY: a plain query. Null when no window is in the foreground.
    let foreground = unsafe { GetForegroundWindow() };
    let foreground = if foreground.is_null() {
        None
    } else {
        Some(foreground as isize)
    };
    let (window_visible, iconic) = match hwnd {
        Some(hwnd) => {
            // SAFETY: plain queries on the window GPUI handed us. A window that has gone answers
            // not visible.
            let visible = unsafe { IsWindowVisible(hwnd) != 0 };
            let iconic = unsafe { IsIconic(hwnd) != 0 };
            (Some(visible), Some(iconic))
        }
        None => (None, None),
    };
    NativeAttention::Windows {
        foreground,
        hwnd: hwnd.map(|hwnd| hwnd as isize),
        window_visible,
        iconic,
    }
}

#[cfg(not(any(target_os = "macos", windows)))]
fn live(_window: &Window) -> NativeAttention {
    NativeAttention::Cached
}

#[cfg(test)]
mod tests {
    use super::*;

    fn cache(visible: bool, focused: bool) -> GpuiAttention {
        GpuiAttention { visible, focused }
    }

    #[test]
    fn macos_reports_the_live_key_window_not_the_gpui_cache() {
        // The cache still says hidden and unfocused: the activation callback never landed.
        let stale = cache(false, false);
        assert_eq!(
            map_attention(
                NativeAttention::Mac {
                    key: true,
                    visible: true,
                    miniaturized: false
                },
                stale
            ),
            Attention {
                visible: true,
                focused: true
            },
        );
        // And the other way: a cache that still says key does not keep a window that resigned.
        assert_eq!(
            map_attention(
                NativeAttention::Mac {
                    key: false,
                    visible: true,
                    miniaturized: false
                },
                cache(true, true)
            ),
            Attention {
                visible: true,
                focused: false
            },
        );
    }

    #[test]
    fn macos_shown_is_visible_and_not_miniaturized() {
        let key = NativeAttention::Mac {
            key: true,
            visible: true,
            miniaturized: true,
        };
        assert_eq!(
            map_attention(key, cache(true, true)),
            Attention {
                visible: false,
                focused: true
            }
        );
        let hidden = NativeAttention::Mac {
            key: true,
            visible: false,
            miniaturized: false,
        };
        assert_eq!(
            map_attention(hidden, cache(true, false)),
            Attention {
                visible: false,
                focused: true
            }
        );
    }

    #[test]
    fn a_later_send_rereads_live_macos_attention_while_the_gpui_cache_stays_stale() {
        // A visibility-only observer sends again. The cache is still the missed activation.
        let stale = cache(false, false);
        let before = map_attention(
            NativeAttention::Mac {
                key: false,
                visible: false,
                miniaturized: false,
            },
            stale,
        );
        let after = map_attention(
            NativeAttention::Mac {
                key: true,
                visible: true,
                miniaturized: false,
            },
            stale,
        );
        assert_eq!(
            before,
            Attention {
                visible: false,
                focused: false
            }
        );
        assert_eq!(
            after,
            Attention {
                visible: true,
                focused: true
            }
        );
    }

    #[test]
    fn windows_foreground_and_shown_are_live_and_a_missing_foreground_uses_the_cache() {
        let ours = 7isize;
        let shown = NativeAttention::Windows {
            foreground: Some(ours),
            hwnd: Some(ours),
            window_visible: Some(true),
            iconic: Some(false),
        };
        assert_eq!(
            map_attention(shown, cache(false, false)),
            Attention {
                visible: true,
                focused: true
            }
        );

        let other = NativeAttention::Windows {
            foreground: Some(9),
            hwnd: Some(ours),
            window_visible: Some(true),
            iconic: Some(false),
        };
        assert_eq!(
            map_attention(other, cache(true, true)),
            Attention {
                visible: true,
                focused: false
            }
        );

        let iconic = NativeAttention::Windows {
            foreground: Some(ours),
            hwnd: Some(ours),
            window_visible: Some(true),
            iconic: Some(true),
        };
        assert_eq!(
            map_attention(iconic, cache(true, false)),
            Attention {
                visible: false,
                focused: true
            }
        );

        let covered = NativeAttention::Windows {
            foreground: Some(ours),
            hwnd: Some(ours),
            window_visible: Some(false),
            iconic: Some(false),
        };
        assert_eq!(
            map_attention(covered, cache(true, true)),
            Attention {
                visible: false,
                focused: true
            }
        );

        // GetForegroundWindow returned no window: focused follows the cache. Shown stays live.
        let no_foreground = NativeAttention::Windows {
            foreground: None,
            hwnd: Some(ours),
            window_visible: Some(true),
            iconic: Some(false),
        };
        assert_eq!(
            map_attention(no_foreground, cache(false, true)),
            Attention {
                visible: true,
                focused: true
            }
        );
        assert_eq!(
            map_attention(no_foreground, cache(true, false)),
            Attention {
                visible: true,
                focused: false
            }
        );

        // No handle of our own: nothing live to compare, so the cache stands for both bits.
        let no_hwnd = NativeAttention::Windows {
            foreground: Some(ours),
            hwnd: None,
            window_visible: None,
            iconic: None,
        };
        assert_eq!(
            map_attention(no_hwnd, cache(false, true)),
            Attention {
                visible: false,
                focused: true
            }
        );
    }

    #[test]
    fn linux_keeps_the_gpui_cache() {
        assert_eq!(
            map_attention(NativeAttention::Cached, cache(false, true)),
            Attention {
                visible: false,
                focused: true
            }
        );
        assert_eq!(
            map_attention(NativeAttention::Cached, cache(true, false)),
            Attention {
                visible: true,
                focused: false
            }
        );
    }
}
