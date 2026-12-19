//! Running an app with nothing of it on the screen
//! ([`crate::AppOptions::headless`]): as `nsh-platform-macos` and
//! `nsh-platform-windows` do, in GPUI's windows.

/// Runs the app headless from now on: on the main thread, before its first
/// window.
#[cfg(target_os = "macos")]
pub(crate) fn enable() {
    if let Some(mtm) = objc2::MainThreadMarker::new() {
        nsh_platform_apple::headless::enable(mtm);
    }
}

/// On Linux the app's display is the one nobody sees.
#[cfg(target_os = "linux")]
pub(crate) fn enable() {}

#[cfg(windows)]
pub(crate) use hide::{enable, owner};

/// A hook hides each top-level window of the main thread before it shows,
/// the system's for the app too (menus, message boxes).
///
/// A window GPUI draws has an empty region: the system shows none of it and
/// gives it no pointer, while GPUI draws it at full rate. GPUI gives a
/// cloaked window no frames (`is_window_presentable`), so only the system's
/// windows are cloaked. Such a window would still have a taskbar button; one
/// another window owns has none.
#[cfg(windows)]
mod hide {
    use std::sync::atomic::{AtomicPtr, Ordering};

    use windows_sys::{
        Win32::{
            Foundation::{HWND, LPARAM, LRESULT, WPARAM},
            Graphics::{
                Dwm::{DWMWA_CLOAK, DwmSetWindowAttribute},
                Gdi::{CreateRectRgn, DeleteObject, SetWindowRgn},
            },
            System::Threading::GetCurrentThreadId,
            UI::WindowsAndMessaging::{
                CWPSTRUCT, CallNextHookEx, CreateWindowExW, GWL_EXSTYLE, GWL_STYLE,
                GWLP_HWNDPARENT, GetClassNameW, GetPropW, GetWindowLongPtrW, HC_ACTION,
                SWP_SHOWWINDOW, SetPropW, SetWindowLongPtrW, SetWindowsHookExW, WH_CALLWNDPROC,
                WINDOWPOS, WM_CREATE, WM_SHOWWINDOW, WM_WINDOWPOSCHANGING, WS_CHILD,
                WS_EX_APPWINDOW, WS_EX_NOACTIVATE, WS_POPUP,
            },
        },
        core::w,
    };

    /// The class of the windows GPUI draws.
    const GPUI_WINDOW: &str = "GpuiFast::Window";

    /// A window that never shows, the owner of the app's windows. Null: the
    /// app does not run headless.
    static OWNER: AtomicPtr<std::ffi::c_void> = AtomicPtr::new(std::ptr::null_mut());

    /// The owner of a window the app gives none: null unless it runs
    /// headless.
    pub(crate) fn owner() -> HWND {
        OWNER.load(Ordering::Relaxed)
    }

    pub(crate) fn enable() {
        // SAFETY: a plain window of a system class, without a parent.
        let owner = unsafe {
            CreateWindowExW(
                WS_EX_NOACTIVATE,
                w!("Static"),
                std::ptr::null(),
                WS_POPUP,
                0,
                0,
                0,
                0,
                std::ptr::null_mut(),
                std::ptr::null_mut(),
                std::ptr::null_mut(),
                std::ptr::null(),
            )
        };
        OWNER.store(owner, Ordering::Relaxed);
        // SAFETY: a hook of this thread only, whose procedure is in this
        // program, as a hook without a module requires.
        let hook = unsafe {
            SetWindowsHookExW(
                WH_CALLWNDPROC,
                Some(sent),
                std::ptr::null_mut(),
                GetCurrentThreadId(),
            )
        };
        if owner.is_null() || hook.is_null() {
            log::error!(
                "a window may show although the app runs headless: {}",
                std::io::Error::last_os_error()
            );
        }
    }

    /// Sees a message before the window it is sent to does.
    unsafe extern "system" fn sent(code: i32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
        if code == HC_ACTION as i32 {
            // SAFETY: the message's description, as the hook documents.
            let sent = unsafe { &*(lparam as *const CWPSTRUCT) };
            let shows = match sent.message {
                WM_SHOWWINDOW => sent.wParam != 0,
                // SAFETY: what this message carries.
                WM_WINDOWPOSCHANGING => unsafe { (sent.lParam as *const WINDOWPOS).as_ref() }
                    .is_some_and(|to| to.flags & SWP_SHOWWINDOW != 0),
                _ => false,
            };
            if (shows || sent.message == WM_CREATE) && is_top_level(sent.hwnd) {
                if !is_gpui(sent.hwnd) {
                    cloak(sent.hwnd);
                } else if shows {
                    empty(sent.hwnd);
                }
            }
        }
        // SAFETY: passes the message on, as every hook does.
        unsafe { CallNextHookEx(std::ptr::null_mut(), code, wparam, lparam) }
    }

    fn is_top_level(hwnd: HWND) -> bool {
        // SAFETY: a query on a live window.
        unsafe { GetWindowLongPtrW(hwnd, GWL_STYLE) as u32 & WS_CHILD == 0 }
    }

    fn is_gpui(hwnd: HWND) -> bool {
        let mut name = [0u16; 32];
        // SAFETY: the name is written into a local of the length given.
        let len = unsafe { GetClassNameW(hwnd, name.as_mut_ptr(), name.len() as i32) };
        name[..usize::try_from(len).unwrap_or(0)]
            .iter()
            .copied()
            .eq(GPUI_WINDOW.encode_utf16())
    }

    fn cloak(hwnd: HWND) {
        let on: i32 = 1;
        // SAFETY: an attribute of a live window, of a BOOL's size.
        unsafe {
            DwmSetWindowAttribute(
                hwnd,
                DWMWA_CLOAK as u32,
                (&raw const on).cast(),
                size_of::<i32>() as u32,
            );
        }
    }

    /// Gives GPUI's window `hwnd` an empty region and an owner, once: it
    /// keeps them, and both send it messages this hook sees.
    fn empty(hwnd: HWND) {
        let done = w!("nsh.headless");
        // SAFETY: plain calls on a live window of this thread; the system
        // owns the region it took.
        unsafe {
            if !GetPropW(hwnd, done).is_null() {
                return;
            }
            SetPropW(hwnd, done, 1 as _);
            let region = CreateRectRgn(0, 0, 0, 0);
            if SetWindowRgn(hwnd, region, 0) == 0 {
                DeleteObject(region);
                log::error!("a window shows although the app runs headless");
            }
            let style = GetWindowLongPtrW(hwnd, GWL_EXSTYLE);
            SetWindowLongPtrW(hwnd, GWL_EXSTYLE, style & !(WS_EX_APPWINDOW as isize));
            if GetWindowLongPtrW(hwnd, GWLP_HWNDPARENT) == 0 {
                SetWindowLongPtrW(hwnd, GWLP_HWNDPARENT, owner() as isize);
            }
        }
    }
}
