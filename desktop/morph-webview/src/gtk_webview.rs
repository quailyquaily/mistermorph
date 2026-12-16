//! Thin runtime `dlopen` layer over GTK 3, GLib, GObject, JavaScriptCore, and WebKitGTK 4.1.
//! Compiled with zero C headers or `pkg-config` dependencies.

use std::{
    ffi::{CStr, CString, c_char, c_int, c_uint, c_ulong, c_void},
    io::{BufRead, Write},
    ptr,
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, Ordering},
    },
};

use libloading::Library;

use crate::protocol::{
    BRIDGE_SCRIPT, ErrorCode, Incoming, LineRead, MAX_STDIN_LINE, frame_closed, frame_error, frame_message,
    frame_ready, is_allowed_navigation, parse_command, post_message_script, read_bounded_line, write_frame,
};

const APP_ID: &str = "com.mistermorph";
const DEFAULT_WIDTH: c_int = 960;
const DEFAULT_HEIGHT: c_int = 720;
const MIN_WIDTH: c_int = 420;
const MIN_HEIGHT: c_int = 360;

const GTK_WINDOW_TOPLEVEL: c_int = 0;
const WEBKIT_USER_CONTENT_INJECT_TOP_FRAME: c_int = 1;
const WEBKIT_USER_SCRIPT_INJECT_AT_DOCUMENT_START: c_int = 0;
const WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION: c_int = 0;
const WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION: c_int = 1;
const WEBKIT_POLICY_ERROR_FRAME_LOAD_INTERRUPTED_BY_POLICY_CHANGE: c_int = 102;
const WEBKIT_NETWORK_ERROR_CANCELLED: c_int = 302;

#[repr(C)]
struct GError {
    _domain: u32,
    code: c_int,
    message: *const c_char,
}

/// Versioned runtime SONAMEs resolved with `dlopen`.
#[derive(Debug, Clone, Copy)]
pub struct Sonames<'a> {
    pub glib: &'a str,
    pub gobject: &'a str,
    pub gtk: &'a str,
    pub jsc: &'a str,
    pub webkit: &'a str,
}

pub const DEFAULT_SONAMES: Sonames<'static> = Sonames {
    glib: "libglib-2.0.so.0",
    gobject: "libgobject-2.0.so.0",
    gtk: "libgtk-3.so.0",
    jsc: "libjavascriptcoregtk-4.1.so.0",
    webkit: "libwebkit2gtk-4.1.so.0",
};

type GSetPrgname = unsafe extern "C" fn(*const c_char);
type GFree = unsafe extern "C" fn(*mut c_void);
type GIdleAdd = unsafe extern "C" fn(unsafe extern "C" fn(*mut c_void) -> c_int, *mut c_void) -> c_uint;

type GSignalConnectData = unsafe extern "C" fn(
    *mut c_void,
    *const c_char,
    *const c_void,
    *mut c_void,
    *const c_void,
    c_uint,
) -> c_ulong;
type GObjectUnref = unsafe extern "C" fn(*mut c_void);

type GtkInitCheck = unsafe extern "C" fn(*mut c_int, *mut *mut *mut c_char) -> c_int;
type GtkWindowNew = unsafe extern "C" fn(c_int) -> *mut c_void;
type GtkWindowSetTitle = unsafe extern "C" fn(*mut c_void, *const c_char);
type GtkWindowSetIconName = unsafe extern "C" fn(*mut c_void, *const c_char);
type GtkWindowSetDefaultSize = unsafe extern "C" fn(*mut c_void, c_int, c_int);
type GtkWindowPresent = unsafe extern "C" fn(*mut c_void);
type GtkWidgetSetSizeRequest = unsafe extern "C" fn(*mut c_void, c_int, c_int);
type GtkWidgetShowAll = unsafe extern "C" fn(*mut c_void);
type GtkWidgetDestroy = unsafe extern "C" fn(*mut c_void);
type GtkContainerAdd = unsafe extern "C" fn(*mut c_void, *mut c_void);
type GtkMain = unsafe extern "C" fn();
type GtkMainQuit = unsafe extern "C" fn();

type JscValueToString = unsafe extern "C" fn(*mut c_void) -> *mut c_char;

type WebkitWebContextNewEphemeral = unsafe extern "C" fn() -> *mut c_void;
type WebkitWebViewNewWithContext = unsafe extern "C" fn(*mut c_void) -> *mut c_void;
type WebkitWebViewGetUserContentManager = unsafe extern "C" fn(*mut c_void) -> *mut c_void;
type WebkitWebViewGetSettings = unsafe extern "C" fn(*mut c_void) -> *mut c_void;
type WebkitWebViewLoadHtml = unsafe extern "C" fn(*mut c_void, *const c_char, *const c_char);
type WebkitWebViewEvaluateJavascript = unsafe extern "C" fn(
    *mut c_void,
    *const c_char,
    isize,
    *const c_char,
    *const c_char,
    *mut c_void,
    *const c_void,
    *mut c_void,
);
type WebkitWebViewRunJavascript =
    unsafe extern "C" fn(*mut c_void, *const c_char, *mut c_void, *const c_void, *mut c_void);
type WebkitUserScriptNew =
    unsafe extern "C" fn(*const c_char, c_int, c_int, *const *const c_char, *const *const c_char) -> *mut c_void;
type WebkitUserScriptUnref = unsafe extern "C" fn(*mut c_void);
type WebkitUserContentManagerAddScript = unsafe extern "C" fn(*mut c_void, *mut c_void);
type WebkitUserContentManagerRegisterScriptMessageHandler = unsafe extern "C" fn(*mut c_void, *const c_char) -> c_int;
type WebkitSettingsSetEnableDeveloperExtras = unsafe extern "C" fn(*mut c_void, c_int);
type WebkitPolicyDecisionUse = unsafe extern "C" fn(*mut c_void);
type WebkitPolicyDecisionIgnore = unsafe extern "C" fn(*mut c_void);
type WebkitNavigationPolicyDecisionGetNavigationAction = unsafe extern "C" fn(*mut c_void) -> *mut c_void;
type WebkitNavigationActionGetRequest = unsafe extern "C" fn(*mut c_void) -> *mut c_void;
type WebkitUriRequestGetUri = unsafe extern "C" fn(*mut c_void) -> *const c_char;
type WebkitJavascriptResultGetJsValue = unsafe extern "C" fn(*mut c_void) -> *mut c_void;

pub struct Libs {
    // Keep loaded libraries alive for the lifetime of the resolved function pointers.
    _glib: Library,
    _gobject: Library,
    _gtk: Library,
    _jsc: Library,
    _webkit: Library,

    g_set_prgname: GSetPrgname,
    g_free: GFree,
    g_idle_add: GIdleAdd,

    g_signal_connect_data: GSignalConnectData,
    g_object_unref: GObjectUnref,

    gtk_init_check: GtkInitCheck,
    gtk_window_new: GtkWindowNew,
    gtk_window_set_title: GtkWindowSetTitle,
    gtk_window_set_icon_name: GtkWindowSetIconName,
    gtk_window_set_default_size: GtkWindowSetDefaultSize,
    gtk_window_present: GtkWindowPresent,
    gtk_widget_set_size_request: GtkWidgetSetSizeRequest,
    gtk_widget_show_all: GtkWidgetShowAll,
    gtk_widget_destroy: GtkWidgetDestroy,
    gtk_container_add: GtkContainerAdd,
    gtk_main: GtkMain,
    gtk_main_quit: GtkMainQuit,

    jsc_value_to_string: JscValueToString,

    webkit_web_context_new_ephemeral: WebkitWebContextNewEphemeral,
    webkit_web_view_new_with_context: WebkitWebViewNewWithContext,
    webkit_web_view_get_user_content_manager: WebkitWebViewGetUserContentManager,
    webkit_web_view_get_settings: WebkitWebViewGetSettings,
    webkit_web_view_load_html: WebkitWebViewLoadHtml,
    webkit_web_view_evaluate_javascript: Option<WebkitWebViewEvaluateJavascript>,
    webkit_web_view_run_javascript: Option<WebkitWebViewRunJavascript>,
    webkit_user_script_new: WebkitUserScriptNew,
    webkit_user_script_unref: WebkitUserScriptUnref,
    webkit_user_content_manager_add_script: WebkitUserContentManagerAddScript,
    webkit_user_content_manager_register_script_message_handler: WebkitUserContentManagerRegisterScriptMessageHandler,
    webkit_settings_set_enable_developer_extras: WebkitSettingsSetEnableDeveloperExtras,
    webkit_policy_decision_use: WebkitPolicyDecisionUse,
    webkit_policy_decision_ignore: WebkitPolicyDecisionIgnore,
    webkit_navigation_policy_decision_get_navigation_action: WebkitNavigationPolicyDecisionGetNavigationAction,
    webkit_navigation_action_get_request: WebkitNavigationActionGetRequest,
    webkit_uri_request_get_uri: WebkitUriRequestGetUri,
    webkit_javascript_result_get_js_value: WebkitJavascriptResultGetJsValue,
}

unsafe fn load_sym<T: Copy>(lib: &Library, lib_name: &str, name: &[u8]) -> Result<T, String> {
    let sym = unsafe { lib.get::<T>(name) }
        .map_err(|e| format!("missing symbol {} in {lib_name}: {e}", String::from_utf8_lossy(name).trim_end_matches('\0')))?;
    Ok(*sym)
}

impl Libs {
    /// Dynamically opens GTK 3, GLib, GObject, JavaScriptCore, and WebKitGTK 4.1.
    pub fn load(sonames: &Sonames<'_>) -> Result<Self, String> {
        let open = |name: &str| unsafe { Library::new(name) }.map_err(|e| format!("could not load {name}: {e}"));
        let glib = open(sonames.glib)?;
        let gobject = open(sonames.gobject)?;
        let gtk = open(sonames.gtk)?;
        let jsc = open(sonames.jsc)?;
        let webkit = open(sonames.webkit)?;

        unsafe {
            let eval_js = webkit.get::<WebkitWebViewEvaluateJavascript>(b"webkit_web_view_evaluate_javascript\0").ok().map(|s| *s);
            let run_js = webkit.get::<WebkitWebViewRunJavascript>(b"webkit_web_view_run_javascript\0").ok().map(|s| *s);
            if eval_js.is_none() && run_js.is_none() {
                return Err(format!(
                    "missing webkit_web_view_evaluate_javascript / webkit_web_view_run_javascript in {}",
                    sonames.webkit
                ));
            }
            Ok(Libs {
                g_set_prgname: load_sym(&glib, sonames.glib, b"g_set_prgname\0")?,
                g_free: load_sym(&glib, sonames.glib, b"g_free\0")?,
                g_idle_add: load_sym(&glib, sonames.glib, b"g_idle_add\0")?,

                g_signal_connect_data: load_sym(&gobject, sonames.gobject, b"g_signal_connect_data\0")?,
                g_object_unref: load_sym(&gobject, sonames.gobject, b"g_object_unref\0")?,

                gtk_init_check: load_sym(&gtk, sonames.gtk, b"gtk_init_check\0")?,
                gtk_window_new: load_sym(&gtk, sonames.gtk, b"gtk_window_new\0")?,
                gtk_window_set_title: load_sym(&gtk, sonames.gtk, b"gtk_window_set_title\0")?,
                gtk_window_set_icon_name: load_sym(&gtk, sonames.gtk, b"gtk_window_set_icon_name\0")?,
                gtk_window_set_default_size: load_sym(&gtk, sonames.gtk, b"gtk_window_set_default_size\0")?,
                gtk_window_present: load_sym(&gtk, sonames.gtk, b"gtk_window_present\0")?,
                gtk_widget_set_size_request: load_sym(&gtk, sonames.gtk, b"gtk_widget_set_size_request\0")?,
                gtk_widget_show_all: load_sym(&gtk, sonames.gtk, b"gtk_widget_show_all\0")?,
                gtk_widget_destroy: load_sym(&gtk, sonames.gtk, b"gtk_widget_destroy\0")?,
                gtk_container_add: load_sym(&gtk, sonames.gtk, b"gtk_container_add\0")?,
                gtk_main: load_sym(&gtk, sonames.gtk, b"gtk_main\0")?,
                gtk_main_quit: load_sym(&gtk, sonames.gtk, b"gtk_main_quit\0")?,

                jsc_value_to_string: load_sym(&jsc, sonames.jsc, b"jsc_value_to_string\0")?,

                webkit_web_context_new_ephemeral: load_sym(&webkit, sonames.webkit, b"webkit_web_context_new_ephemeral\0")?,
                webkit_web_view_new_with_context: load_sym(&webkit, sonames.webkit, b"webkit_web_view_new_with_context\0")?,
                webkit_web_view_get_user_content_manager: load_sym(&webkit, sonames.webkit, b"webkit_web_view_get_user_content_manager\0")?,
                webkit_web_view_get_settings: load_sym(&webkit, sonames.webkit, b"webkit_web_view_get_settings\0")?,
                webkit_web_view_load_html: load_sym(&webkit, sonames.webkit, b"webkit_web_view_load_html\0")?,
                webkit_web_view_evaluate_javascript: eval_js,
                webkit_web_view_run_javascript: run_js,
                webkit_user_script_new: load_sym(&webkit, sonames.webkit, b"webkit_user_script_new\0")?,
                webkit_user_script_unref: load_sym(&webkit, sonames.webkit, b"webkit_user_script_unref\0")?,
                webkit_user_content_manager_add_script: load_sym(&webkit, sonames.webkit, b"webkit_user_content_manager_add_script\0")?,
                webkit_user_content_manager_register_script_message_handler: load_sym(
                    &webkit,
                    sonames.webkit,
                    b"webkit_user_content_manager_register_script_message_handler\0",
                )?,
                webkit_settings_set_enable_developer_extras: load_sym(&webkit, sonames.webkit, b"webkit_settings_set_enable_developer_extras\0")?,
                webkit_policy_decision_use: load_sym(&webkit, sonames.webkit, b"webkit_policy_decision_use\0")?,
                webkit_policy_decision_ignore: load_sym(&webkit, sonames.webkit, b"webkit_policy_decision_ignore\0")?,
                webkit_navigation_policy_decision_get_navigation_action: load_sym(
                    &webkit,
                    sonames.webkit,
                    b"webkit_navigation_policy_decision_get_navigation_action\0",
                )?,
                webkit_navigation_action_get_request: load_sym(&webkit, sonames.webkit, b"webkit_navigation_action_get_request\0")?,
                webkit_uri_request_get_uri: load_sym(&webkit, sonames.webkit, b"webkit_uri_request_get_uri\0")?,
                webkit_javascript_result_get_js_value: load_sym(&webkit, sonames.webkit, b"webkit_javascript_result_get_js_value\0")?,

                _glib: glib,
                _gobject: gobject,
                _gtk: gtk,
                _jsc: jsc,
                _webkit: webkit,
            })
        }
    }
}

struct SharedOut {
    writer: Mutex<Box<dyn Write + Send>>,
    closed_sent: AtomicBool,
}

impl SharedOut {
    fn new(writer: Box<dyn Write + Send>) -> Arc<Self> {
        Arc::new(SharedOut {
            writer: Mutex::new(writer),
            closed_sent: AtomicBool::new(false),
        })
    }

    fn send(&self, frame: &str) {
        if let Ok(mut guard) = self.writer.lock() {
            let _ = write_frame(&mut *guard, frame);
        }
    }

    fn send_closed_once(&self) {
        if !self.closed_sent.swap(true, Ordering::SeqCst) {
            self.send(&frame_closed());
        }
    }
}

struct AppState {
    libs: Libs,
    window: *mut c_void,
    webview: *mut c_void,
    out: Arc<SharedOut>,
    destroyed: AtomicBool,
}

// GTK widgets are only touched on the GTK main thread; `g_idle_add` marshals commands from the stdin thread.
unsafe impl Send for AppState {}
unsafe impl Sync for AppState {}

enum UiCommand {
    Open { title: String, html: String, base_url: String },
    Post { data: String },
    Focus,
    Close,
}

struct IdleTask {
    state: *const AppState,
    cmd: UiCommand,
}

fn to_cstring(s: &str) -> CString {
    match CString::new(s) {
        Ok(c) => c,
        Err(_) => CString::new(s.replace('\0', "")).expect("nul-stripped string"),
    }
}

unsafe fn eval_js(libs: &Libs, webview: *mut c_void, script: &str) {
    let c_script = to_cstring(script);
    if let Some(eval) = libs.webkit_web_view_evaluate_javascript {
        unsafe {
            eval(
                webview,
                c_script.as_ptr(),
                c_script.as_bytes().len() as isize,
                ptr::null(),
                ptr::null(),
                ptr::null_mut(),
                ptr::null(),
                ptr::null_mut(),
            );
        }
    } else if let Some(run) = libs.webkit_web_view_run_javascript {
        unsafe {
            run(webview, c_script.as_ptr(), ptr::null_mut(), ptr::null(), ptr::null_mut());
        }
    }
}

unsafe extern "C" fn on_idle_command(data: *mut c_void) -> c_int {
    let task = unsafe { Box::from_raw(data as *mut IdleTask) };
    let state = unsafe { &*task.state };
    if state.destroyed.load(Ordering::SeqCst) {
        return 0;
    }
    match task.cmd {
        UiCommand::Open { title, html, base_url } => {
            let c_title = to_cstring(if title.trim().is_empty() { "MisterMorph" } else { &title });
            let c_html = to_cstring(&html);
            let c_base = (!base_url.trim().is_empty()).then(|| to_cstring(base_url.trim()));
            unsafe {
                (state.libs.gtk_window_set_title)(state.window, c_title.as_ptr());
                (state.libs.webkit_web_view_load_html)(
                    state.webview,
                    c_html.as_ptr(),
                    c_base.as_ref().map_or(ptr::null(), |b| b.as_ptr()),
                );
                (state.libs.gtk_widget_show_all)(state.window);
                (state.libs.gtk_window_present)(state.window);
            }
        }
        UiCommand::Post { data } => {
            let script = post_message_script(&data);
            unsafe { eval_js(&state.libs, state.webview, &script) };
        }
        UiCommand::Focus => unsafe {
            (state.libs.gtk_window_present)(state.window);
        },
        UiCommand::Close => {
            state.out.send_closed_once();
            if !state.destroyed.swap(true, Ordering::SeqCst) {
                unsafe {
                    (state.libs.gtk_widget_destroy)(state.window);
                    (state.libs.gtk_main_quit)();
                }
            }
        }
    }
    0 // G_SOURCE_REMOVE
}

unsafe extern "C" fn on_script_message(
    _manager: *mut c_void,
    js_result: *mut c_void,
    user_data: *mut c_void,
) {
    let state = unsafe { &*(user_data as *const AppState) };
    if js_result.is_null() {
        return;
    }
    let jsc_value = unsafe { (state.libs.webkit_javascript_result_get_js_value)(js_result) };
    if jsc_value.is_null() {
        return;
    }
    let raw = unsafe { (state.libs.jsc_value_to_string)(jsc_value) };
    if raw.is_null() {
        return;
    }
    let text = unsafe { CStr::from_ptr(raw) }.to_string_lossy().into_owned();
    unsafe { (state.libs.g_free)(raw as *mut c_void) };
    if let Some(frame) = frame_message(&text) {
        state.out.send(&frame);
    }
}

unsafe extern "C" fn on_decide_policy(
    _webview: *mut c_void,
    decision: *mut c_void,
    decision_type: c_int,
    user_data: *mut c_void,
) -> c_int {
    let state = unsafe { &*(user_data as *const AppState) };
    match decision_type {
        WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION => {
            let action = unsafe { (state.libs.webkit_navigation_policy_decision_get_navigation_action)(decision) };
            let uri = if !action.is_null() {
                let req = unsafe { (state.libs.webkit_navigation_action_get_request)(action) };
                if !req.is_null() {
                    let raw = unsafe { (state.libs.webkit_uri_request_get_uri)(req) };
                    if !raw.is_null() {
                        unsafe { CStr::from_ptr(raw) }.to_string_lossy().into_owned()
                    } else {
                        String::new()
                    }
                } else {
                    String::new()
                }
            } else {
                String::new()
            };

            if is_allowed_navigation(&uri) {
                unsafe { (state.libs.webkit_policy_decision_use)(decision) };
            } else {
                unsafe { (state.libs.webkit_policy_decision_ignore)(decision) };
                let msg = if uri.is_empty() {
                    "navigation denied".to_owned()
                } else {
                    format!("navigation denied: {uri}")
                };
                state.out.send(&frame_error(ErrorCode::NavigationDenied, &msg));
            }
            1
        }
        WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION => {
            unsafe { (state.libs.webkit_policy_decision_ignore)(decision) };
            state.out.send(&frame_error(ErrorCode::NavigationDenied, "popup window denied"));
            1
        }
        _ => 0,
    }
}

unsafe extern "C" fn on_create(
    _webview: *mut c_void,
    _navigation_action: *mut c_void,
    user_data: *mut c_void,
) -> *mut c_void {
    let state = unsafe { &*(user_data as *const AppState) };
    state.out.send(&frame_error(ErrorCode::NavigationDenied, "popup window denied"));
    ptr::null_mut()
}

unsafe extern "C" fn on_context_menu(
    _webview: *mut c_void,
    _menu: *mut c_void,
    _event: *mut c_void,
    _hit_test: *mut c_void,
    _user_data: *mut c_void,
) -> c_int {
    // Return TRUE to suppress the default context menu.
    1
}

unsafe extern "C" fn on_load_failed(
    _webview: *mut c_void,
    _load_event: c_int,
    failing_uri: *const c_char,
    error: *const GError,
    user_data: *mut c_void,
) -> c_int {
    let state = unsafe { &*(user_data as *const AppState) };
    if !error.is_null() {
        let code = unsafe { (*error).code };
        if code == WEBKIT_POLICY_ERROR_FRAME_LOAD_INTERRUPTED_BY_POLICY_CHANGE || code == WEBKIT_NETWORK_ERROR_CANCELLED {
            return 1;
        }
    }
    let detail = if !error.is_null() && !unsafe { (*error).message }.is_null() {
        unsafe { CStr::from_ptr((*error).message) }.to_string_lossy().into_owned()
    } else if !failing_uri.is_null() {
        format!("failed to load {}", unsafe { CStr::from_ptr(failing_uri) }.to_string_lossy())
    } else {
        "failed to load canvas".to_owned()
    };
    state.out.send(&frame_error(ErrorCode::LoadFailed, &detail));
    1
}

unsafe extern "C" fn on_window_destroy(_widget: *mut c_void, user_data: *mut c_void) {
    let state = unsafe { &*(user_data as *const AppState) };
    state.destroyed.store(true, Ordering::SeqCst);
    state.out.send_closed_once();
    unsafe { (state.libs.gtk_main_quit)() };
}

fn schedule(state_ptr: usize, g_idle_add: GIdleAdd, cmd: UiCommand) {
    let task = Box::new(IdleTask {
        state: state_ptr as *const AppState,
        cmd,
    });
    unsafe {
        g_idle_add(on_idle_command, Box::into_raw(task) as *mut c_void);
    }
}

/// Runs the companion window using the given SONAMEs and stdio streams.
/// Returns exit code 0 on all clean exits including `missing_webkit`.
pub fn run_with_sonames<R: BufRead + Send + 'static>(
    sonames: &Sonames<'_>,
    mut input: R,
    output: Box<dyn Write + Send>,
    devtools: bool,
) -> std::process::ExitCode {
    let out = SharedOut::new(output);
    let libs = match Libs::load(sonames) {
        Ok(libs) => libs,
        Err(err) => {
            out.send(&frame_error(ErrorCode::MissingWebkit, &err));
            return std::process::ExitCode::SUCCESS;
        }
    };

    unsafe {
        let prgname = to_cstring(APP_ID);
        (libs.g_set_prgname)(prgname.as_ptr());

        let mut argc: c_int = 0;
        let mut argv: *mut *mut c_char = ptr::null_mut();
        if (libs.gtk_init_check)(&mut argc, &mut argv) == 0 {
            out.send(&frame_error(
                ErrorCode::LoadFailed,
                "could not initialize GTK display (check WAYLAND_DISPLAY / DISPLAY)",
            ));
            return std::process::ExitCode::SUCCESS;
        }

        let window = (libs.gtk_window_new)(GTK_WINDOW_TOPLEVEL);
        if window.is_null() {
            out.send(&frame_error(ErrorCode::LoadFailed, "could not create GTK window"));
            return std::process::ExitCode::SUCCESS;
        }
        let icon = to_cstring(APP_ID);
        (libs.gtk_window_set_icon_name)(window, icon.as_ptr());
        (libs.gtk_window_set_default_size)(window, DEFAULT_WIDTH, DEFAULT_HEIGHT);
        (libs.gtk_widget_set_size_request)(window, MIN_WIDTH, MIN_HEIGHT);

        let context = (libs.webkit_web_context_new_ephemeral)();
        let webview = (libs.webkit_web_view_new_with_context)(context);
        if !context.is_null() {
            (libs.g_object_unref)(context);
        }
        if webview.is_null() {
            (libs.gtk_widget_destroy)(window);
            out.send(&frame_error(ErrorCode::LoadFailed, "could not create WebKitWebView"));
            return std::process::ExitCode::SUCCESS;
        }

        let ucm = (libs.webkit_web_view_get_user_content_manager)(webview);
        let bridge = to_cstring(BRIDGE_SCRIPT);
        let script = (libs.webkit_user_script_new)(
            bridge.as_ptr(),
            WEBKIT_USER_CONTENT_INJECT_TOP_FRAME,
            WEBKIT_USER_SCRIPT_INJECT_AT_DOCUMENT_START,
            ptr::null(),
            ptr::null(),
        );
        if !script.is_null() {
            (libs.webkit_user_content_manager_add_script)(ucm, script);
            (libs.webkit_user_script_unref)(script);
        }
        let handler_name = to_cstring("nsh");
        (libs.webkit_user_content_manager_register_script_message_handler)(ucm, handler_name.as_ptr());

        let settings = (libs.webkit_web_view_get_settings)(webview);
        if !settings.is_null() {
            (libs.webkit_settings_set_enable_developer_extras)(settings, if devtools { 1 } else { 0 });
        }

        let g_idle_add = libs.g_idle_add;
        let state = Box::new(AppState {
            libs,
            window,
            webview,
            out: out.clone(),
            destroyed: AtomicBool::new(false),
        });
        let state_ptr = Box::into_raw(state);

        let connect = |instance: *mut c_void, signal: &str, handler: *const c_void| {
            let sig = to_cstring(signal);
            ((*state_ptr).libs.g_signal_connect_data)(
                instance,
                sig.as_ptr(),
                handler,
                state_ptr as *mut c_void,
                ptr::null(),
                0,
            );
        };

        connect(ucm, "script-message-received::nsh", on_script_message as *const c_void);
        connect(webview, "decide-policy", on_decide_policy as *const c_void);
        connect(webview, "create", on_create as *const c_void);
        connect(webview, "load-failed", on_load_failed as *const c_void);
        if !devtools {
            connect(webview, "context-menu", on_context_menu as *const c_void);
        }
        connect(window, "destroy", on_window_destroy as *const c_void);

        ((*state_ptr).libs.gtk_container_add)(window, webview);

        out.send(&frame_ready());

        let state_addr = state_ptr as usize;
        std::thread::spawn(move || {
            loop {
                match read_bounded_line(&mut input, MAX_STDIN_LINE) {
                    Ok(LineRead::Line(line)) => {
                        let trimmed = line.trim();
                        if trimmed.is_empty() {
                            continue;
                        }
                        match parse_command(trimmed) {
                            Ok(Incoming::Open { title, html, base_url }) => {
                                schedule(state_addr, g_idle_add, UiCommand::Open { title, html, base_url });
                            }
                            Ok(Incoming::Post { data }) => {
                                schedule(state_addr, g_idle_add, UiCommand::Post { data });
                            }
                            Ok(Incoming::Focus) => {
                                schedule(state_addr, g_idle_add, UiCommand::Focus);
                            }
                            Ok(Incoming::Close) => {
                                schedule(state_addr, g_idle_add, UiCommand::Close);
                                break;
                            }
                            Err(_) => {}
                        }
                    }
                    Ok(LineRead::TooLong) => continue,
                    Ok(LineRead::Eof) | Err(_) => {
                        schedule(state_addr, g_idle_add, UiCommand::Close);
                        break;
                    }
                }
            }
        });

        ((*state_ptr).libs.gtk_main)();
        // Ensure `closed` is emitted even if the main loop exited another way.
        (*state_ptr).out.send_closed_once();
    }

    std::process::ExitCode::SUCCESS
}

#[cfg(test)]
mod tests {
    use std::io::Cursor;

    use super::*;

    #[test]
    fn missing_webkit_emits_structured_error_and_exits_zero() {
        let missing = Sonames {
            glib: "libnonexistent_morph_glib_test.so.0",
            gobject: "libnonexistent_morph_gobject_test.so.0",
            gtk: "libnonexistent_morph_gtk_test.so.0",
            jsc: "libnonexistent_morph_jsc_test.so.0",
            webkit: "libnonexistent_morph_webkit_test.so.0",
        };
        let buf = Arc::new(Mutex::new(Vec::<u8>::new()));
        struct SharedBuf(Arc<Mutex<Vec<u8>>>);
        impl Write for SharedBuf {
            fn write(&mut self, data: &[u8]) -> std::io::Result<usize> {
                self.0.lock().unwrap().extend_from_slice(data);
                Ok(data.len())
            }
            fn flush(&mut self) -> std::io::Result<()> {
                Ok(())
            }
        }

        let exit = run_with_sonames(&missing, Cursor::new(Vec::<u8>::new()), Box::new(SharedBuf(buf.clone())), false);
        assert_eq!(exit, std::process::ExitCode::SUCCESS);

        let text = String::from_utf8(buf.lock().unwrap().clone()).unwrap();
        let lines: Vec<&str> = text.lines().collect();
        assert_eq!(lines.len(), 1);
        let parsed: serde_json::Value = serde_json::from_str(lines[0]).unwrap();
        assert_eq!(parsed["type"], "error");
        assert_eq!(parsed["code"], "missing_webkit");
        assert!(!parsed["message"].as_str().unwrap_or("").is_empty());
    }

    #[test]
    fn resolves_all_symbols_when_webkit_is_present() {
        let have_all = [
            DEFAULT_SONAMES.glib,
            DEFAULT_SONAMES.gobject,
            DEFAULT_SONAMES.gtk,
            DEFAULT_SONAMES.jsc,
            DEFAULT_SONAMES.webkit,
        ]
        .iter()
        .all(|name| unsafe { Library::new(name) }.is_ok());
        if !have_all {
            return;
        }
        Libs::load(&DEFAULT_SONAMES).expect("every GTK3/WebKitGTK 4.1 symbol must resolve");
    }
}
