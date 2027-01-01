//! The main window on Linux, on GTK 4 (nsh-platform-linux): the console (an nsh `AppView`, a GTK
//! widget) once the backend is ready, "Starting" before, the startup error view when the backend
//! does not start, and the blocked view when the saved network proxy could not be loaded (nothing
//! is started then). macOS and Windows have their own, on GPUI (gpui.rs).
//!
//! The window is a native Wayland window under Wayland and an X11 one under X11, as GTK chooses.
//! An HTML canvas is a web view inside it (WebKitGTK 6.0, which nsh loads when the first page
//! is shown: the app starts without it).
use std::{
    cell::{Cell, RefCell},
    path::PathBuf,
    rc::Rc,
    sync::Arc,
    time::Duration,
};

use futures::{StreamExt, channel::mpsc::UnboundedReceiver};
use gtk::{gdk, gio, glib, prelude::*};
use nsh_engine::{Bundle, HostChannel, HostReply};
use nsh_platform_linux::{App as NshApp, AppOptions, AppView, AssetBase, gtk4 as gtk};
use serde_json::json;

use super::{APP_ID, SWITCH_WARNING, State, SwitchPrompt, TITLE, UpdateCheck, start_backend, vm_limits};
use crate::{
    host::{Desktop, Ui},
    startup_error::StartupError,
    window_state::{self, Area, WindowState},
};

/// The stack's page of the Console, and the one of every other view.
const CONSOLE: &str = "console";
const NOTICE: &str = "notice";
/// Maximum content width of a notice view ("Starting", startup error, blocked start), with
/// `NOTICE_MARGIN` around it so narrow windows shrink down to `window_state::MIN_WIDTH` without
/// forcing the GTK window back up to 620pt or clipping against its edges.
const NOTICE_MAX_WIDTH: i32 = 620;
const NOTICE_MARGIN: i32 = 24;
const ROW_GAP: i32 = 8;

struct Shell {
    desktop: Arc<Desktop>,
    application: gtk::Application,
    window: gtk::ApplicationWindow,
    stack: gtk::Stack,
    /// Holds the view shown instead of the Console: "Starting", the error view, the blocked view.
    notice: gtk::Box,
    view: Rc<AppView>,
    host: HostChannel,
    bundle: Bundle,
    state: RefCell<State>,
    switch: RefCell<SwitchPrompt>,
    /// Where the saved state put the window. GTK 4 neither places a window nor says where it is
    /// (Wayland tells no app), so the position is kept as it was read.
    origin: (i32, i32),
    save_pending: Cell<bool>,
}

/// Runs the app until it quits: the window, and the commands the host's handlers send it. False
/// when GTK could not run it.
pub fn run(desktop: Arc<Desktop>, bundle: Bundle, assets: Option<PathBuf>, ui_rx: UnboundedReceiver<Ui>, updates: UpdateCheck) -> bool {
    // nsh-extra: the Console's bundle imports its Speech (Cargo.toml).
    nsh_platform_linux::set_ui_sets(vec![nsh_base::registry(), nsh_extra::registry()]);
    // X11's WM_CLASS is the program's name; Wayland's app id is the application's id. Both name
    // the desktop entry (packaging), whose icon the window then has.
    glib::set_prgname(Some(APP_ID));
    let application = gtk::Application::builder()
        .application_id(APP_ID)
        // Every launch is a run of its own, as before: none hands itself to another.
        .flags(gio::ApplicationFlags::NON_UNIQUE)
        .build();
    let start = RefCell::new(Some((desktop, bundle, assets, ui_rx, updates)));
    let shown: RefCell<Option<Rc<Shell>>> = RefCell::new(None);
    application.connect_activate(move |application| {
        let Some((desktop, bundle, assets, mut ui_rx, mut updates)) = start.borrow_mut().take() else {
            if let Some(shell) = &*shown.borrow() {
                shell.window.present();
            }
            return;
        };
        let shell = Shell::open(application, desktop, bundle, assets);
        *shown.borrow_mut() = Some(shell.clone());
        shell.window.present();
        updates.window_opened(&shell.desktop);
        glib::spawn_future_local(async move {
            while let Some(command) = ui_rx.next().await {
                if let Ui::BackendReady(addr) = &command {
                    updates.backend_ready(&shell.desktop, addr);
                }
                shell.command(command);
            }
        });
    });
    // No argument is GTK's: the app read its own (`--config`) already.
    application.run_with_args::<&str>(&[]) == glib::ExitCode::SUCCESS
}

fn app_options(size: (i32, i32), assets: Option<PathBuf>) -> AppOptions {
    AppOptions {
        app_id: APP_ID.to_owned(),
        title: TITLE.to_owned(),
        size,
        asset_base: assets.map(AssetBase::Directory),
        data_dir: crate::paths::nsh_data_dir(),
        limits: vm_limits(),
        ..Default::default()
    }
}

/// The first monitor's area, to fit a saved size on.
fn display_area() -> Option<Area> {
    let monitor = gdk::Display::default()?.monitors().item(0)?.downcast::<gdk::Monitor>().ok()?;
    let g = monitor.geometry();
    Some(Area { x: g.x(), y: g.y(), width: g.width(), height: g.height() })
}

fn files_of(list: &gio::ListModel) -> Vec<PathBuf> {
    (0..list.n_items())
        .filter_map(|i| list.item(i)?.downcast::<gio::File>().ok()?.path())
        .collect()
}

/// A dialog the user closed without choosing.
fn dismissed(err: &glib::Error) -> bool {
    err.matches(gtk::DialogError::Dismissed) || err.matches(gtk::DialogError::Cancelled)
}

fn label(text: &str, classes: &[&str]) -> gtk::Label {
    let label = gtk::Label::builder()
        .label(text)
        .wrap(true)
        .wrap_mode(gtk::pango::WrapMode::WordChar)
        .xalign(0.0)
        .build();
    for class in classes {
        label.add_css_class(class);
    }
    label
}

fn clamp_notice_width(avail_width: i32, child_min: i32) -> i32 {
    (avail_width - 2 * NOTICE_MARGIN).min(NOTICE_MAX_WIDTH).max(child_min)
}

/// Places `(width, height)` items left-to-right, wrapping onto a new row whenever an item after
/// the first on a row would exceed `avail_width`. Returns `(x, y, w, h)` for each item and the
/// total height.
fn wrap_row_frames(items: &[(i32, i32)], avail_width: i32, gap: i32) -> (Vec<(i32, i32, i32, i32)>, i32) {
    let mut frames = Vec::with_capacity(items.len());
    let mut x = 0;
    let mut y = 0;
    let mut row_h = 0;
    for &(w, h) in items {
        if x > 0 && avail_width > 0 && x + w > avail_width {
            y += row_h + gap;
            x = 0;
            row_h = 0;
        }
        frames.push((x, y, w, h));
        x += w + gap;
        row_h = row_h.max(h);
    }
    let total_h = if items.is_empty() { 0 } else { y + row_h };
    (frames, total_h)
}

mod layout {
    use super::{NOTICE_MARGIN, NOTICE_MAX_WIDTH, ROW_GAP, clamp_notice_width, gtk, wrap_row_frames};
    use gtk::{glib, graphene, gsk, prelude::*, subclass::prelude::*};

    fn layout_children(widget: &gtk::Widget) -> Vec<gtk::Widget> {
        let mut out = Vec::new();
        let mut next = widget.first_child();
        while let Some(child) = next {
            next = child.next_sibling();
            if child.should_layout() {
                out.push(child);
            }
        }
        out
    }

    mod imp {
        use super::*;

        #[derive(Default)]
        pub struct NoticeLayout;

        #[glib::object_subclass]
        impl ObjectSubclass for NoticeLayout {
            const NAME: &'static str = "MisterMorphNoticeLayout";
            type Type = super::NoticeLayout;
            type ParentType = gtk::LayoutManager;
        }

        impl ObjectImpl for NoticeLayout {}

        impl LayoutManagerImpl for NoticeLayout {
            fn request_mode(&self, _widget: &gtk::Widget) -> gtk::SizeRequestMode {
                gtk::SizeRequestMode::HeightForWidth
            }

            fn measure(&self, widget: &gtk::Widget, orientation: gtk::Orientation, for_size: i32) -> (i32, i32, i32, i32) {
                let Some(child) = layout_children(widget).into_iter().next() else {
                    return (0, 0, -1, -1);
                };
                match orientation {
                    gtk::Orientation::Horizontal => {
                        let (min, _nat, _, _) = child.measure(gtk::Orientation::Horizontal, -1);
                        (min + 2 * NOTICE_MARGIN, NOTICE_MAX_WIDTH.max(min) + 2 * NOTICE_MARGIN, -1, -1)
                    }
                    gtk::Orientation::Vertical => {
                        let (min_w, _, _, _) = child.measure(gtk::Orientation::Horizontal, -1);
                        let child_for = if for_size < 0 { -1 } else { clamp_notice_width(for_size, min_w) };
                        let (min_h, nat_h, _, _) = child.measure(gtk::Orientation::Vertical, child_for);
                        (min_h + 2 * NOTICE_MARGIN, nat_h + 2 * NOTICE_MARGIN, -1, -1)
                    }
                    _ => (0, 0, -1, -1),
                }
            }

            fn allocate(&self, widget: &gtk::Widget, width: i32, height: i32, _baseline: i32) {
                let Some(child) = layout_children(widget).into_iter().next() else {
                    return;
                };
                let (min_w, _, _, _) = child.measure(gtk::Orientation::Horizontal, -1);
                let child_w = clamp_notice_width(width, min_w);
                let (min_h, nat_h, _, _) = child.measure(gtk::Orientation::Vertical, child_w);
                let avail_h = (height - 2 * NOTICE_MARGIN).max(min_h);
                let child_h = avail_h.min(nat_h).max(min_h);
                let x = ((width - child_w) / 2).max(0);
                let y = ((height - child_h) / 2).max(0);
                let transform = gsk::Transform::new().translate(&graphene::Point::new(x as f32, y as f32));
                child.allocate(child_w, child_h, -1, Some(transform));
            }
        }

        #[derive(Default)]
        pub struct WrapRowLayout;

        #[glib::object_subclass]
        impl ObjectSubclass for WrapRowLayout {
            const NAME: &'static str = "MisterMorphWrapRowLayout";
            type Type = super::WrapRowLayout;
            type ParentType = gtk::LayoutManager;
        }

        impl ObjectImpl for WrapRowLayout {}

        impl LayoutManagerImpl for WrapRowLayout {
            fn request_mode(&self, _widget: &gtk::Widget) -> gtk::SizeRequestMode {
                gtk::SizeRequestMode::HeightForWidth
            }

            fn measure(&self, widget: &gtk::Widget, orientation: gtk::Orientation, for_size: i32) -> (i32, i32, i32, i32) {
                let children = layout_children(widget);
                if children.is_empty() {
                    return (0, 0, -1, -1);
                }
                match orientation {
                    gtk::Orientation::Horizontal => {
                        let mut min_total = 0;
                        let mut nat_total = 0;
                        for (i, child) in children.iter().enumerate() {
                            let (min_w, nat_w, _, _) = child.measure(gtk::Orientation::Horizontal, -1);
                            min_total = min_total.max(min_w);
                            if i > 0 {
                                nat_total += ROW_GAP;
                            }
                            nat_total += nat_w;
                        }
                        (min_total, nat_total.max(min_total), -1, -1)
                    }
                    gtk::Orientation::Vertical => {
                        let items = super::measure_items(&children, for_size);
                        let (_, total_h) = wrap_row_frames(&items, for_size, ROW_GAP);
                        (total_h, total_h, -1, -1)
                    }
                    _ => (0, 0, -1, -1),
                }
            }

            fn allocate(&self, widget: &gtk::Widget, width: i32, _height: i32, _baseline: i32) {
                let children = layout_children(widget);
                let items = super::measure_items(&children, width);
                let (frames, _) = wrap_row_frames(&items, width, ROW_GAP);
                for (child, (x, y, w, h)) in children.into_iter().zip(frames) {
                    let transform = gsk::Transform::new().translate(&graphene::Point::new(x as f32, y as f32));
                    child.allocate(w, h, -1, Some(transform));
                }
            }
        }
    }

    fn measure_items(children: &[gtk::Widget], avail_width: i32) -> Vec<(i32, i32)> {
        children
            .iter()
            .map(|child| {
                let (min_w, nat_w, _, _) = child.measure(gtk::Orientation::Horizontal, -1);
                let w = if avail_width < 0 { nat_w } else { nat_w.min(avail_width).max(min_w) };
                let (min_h, nat_h, _, _) = child.measure(gtk::Orientation::Vertical, w);
                (w, nat_h.max(min_h))
            })
            .collect()
    }

    glib::wrapper! {
        pub struct NoticeLayout(ObjectSubclass<imp::NoticeLayout>)
            @extends gtk::LayoutManager;
    }

    impl NoticeLayout {
        pub fn new() -> Self {
            glib::Object::new()
        }
    }

    glib::wrapper! {
        pub struct WrapRowLayout(ObjectSubclass<imp::WrapRowLayout>)
            @extends gtk::LayoutManager;
    }

    impl WrapRowLayout {
        pub fn new() -> Self {
            glib::Object::new()
        }
    }
}

fn row() -> gtk::Box {
    let row = gtk::Box::new(gtk::Orientation::Horizontal, ROW_GAP);
    row.set_layout_manager(Some(layout::WrapRowLayout::new()));
    row
}

/// A view's column: up to 620 wide, centered in the window (`NoticeLayout`).
fn column() -> gtk::Box {
    gtk::Box::new(gtk::Orientation::Vertical, 18)
}

/// A view's detail: monospaced, selectable, scrolling past `max_height`.
fn detail(text: &str, max_height: i32) -> gtk::Widget {
    let text = label(text, &["monospace"]);
    text.set_selectable(true);
    text.set_yalign(0.0);
    text.set_margin_top(12);
    text.set_margin_bottom(12);
    text.set_margin_start(12);
    text.set_margin_end(12);
    let scroller = gtk::ScrolledWindow::builder()
        .hscrollbar_policy(gtk::PolicyType::Never)
        .propagate_natural_height(true)
        .max_content_height(max_height)
        .child(&text)
        .build();
    scroller.add_css_class("frame");
    scroller.add_css_class("view");
    scroller.upcast()
}

impl Shell {
    /// Opens the main window with the size the last run left it.
    fn open(application: &gtk::Application, desktop: Arc<Desktop>, bundle: Bundle, assets: Option<PathBuf>) -> Rc<Shell> {
        let saved = window_state::load(crate::paths::window_state_file().as_deref());
        let state = saved.map(|s| display_area().and_then(|a| window_state::constrain(s, a)).unwrap_or(s));
        let (size, min) = match state {
            Some(s) => ((s.width, s.height), (window_state::MIN_WIDTH.min(s.width), window_state::MIN_HEIGHT.min(s.height))),
            None => ((window_state::DEFAULT_WIDTH, window_state::DEFAULT_HEIGHT), (window_state::MIN_WIDTH, window_state::MIN_HEIGHT)),
        };
        let window = gtk::ApplicationWindow::builder()
            .application(application)
            .title(TITLE)
            .default_width(size.0)
            .default_height(size.1)
            .build();
        window.set_size_request(min.0, min.1);
        // X11 shows it; Wayland and the desktop entry go by the app id.
        window.set_icon_name(Some(APP_ID));

        let view = AppView::new(app_options(size, assets));
        super::gtk_canvas::register(&view);
        let host = view.host();
        crate::host::install(&host, &desktop);

        let stack = gtk::Stack::new();
        stack.set_hhomogeneous(false);
        stack.set_vhomogeneous(false);
        let notice = gtk::Box::new(gtk::Orientation::Vertical, 0);
        notice.set_layout_manager(Some(layout::NoticeLayout::new()));
        let notice_scroller = gtk::ScrolledWindow::builder()
            .hscrollbar_policy(gtk::PolicyType::Never)
            .vscrollbar_policy(gtk::PolicyType::Automatic)
            .child(&notice)
            .build();
        stack.add_named(&notice_scroller, Some(NOTICE));
        stack.add_named(&view.widget(), Some(CONSOLE));
        window.set_child(Some(&stack));

        let blocked = desktop.proxy.blocked().is_some();
        let shell = Rc::new(Shell {
            desktop,
            application: application.clone(),
            window,
            stack,
            notice,
            view,
            host,
            bundle,
            state: RefCell::new(if blocked { State::Blocked } else { State::Starting }),
            switch: RefCell::new(SwitchPrompt::Idle),
            origin: saved.map(|s| (s.x, s.y)).unwrap_or((0, 0)),
            save_pending: Cell::new(false),
        });
        shell.show();

        let weak = Rc::downgrade(&shell);
        shell.window.connect_close_request(move |_| {
            if let Some(shell) = weak.upgrade() {
                shell.quit();
            }
            glib::Propagation::Proceed
        });
        // Every resize step reaches here: save once things settle.
        let resized = {
            let weak = Rc::downgrade(&shell);
            move |_: &gtk::ApplicationWindow| {
                let Some(shell) = weak.upgrade() else { return };
                if shell.save_pending.replace(true) {
                    return;
                }
                let weak = Rc::downgrade(&shell);
                glib::timeout_add_local_once(Duration::from_millis(400), move || {
                    if let Some(shell) = weak.upgrade() {
                        shell.save_pending.set(false);
                        shell.save_window_state();
                    }
                });
            }
        };
        shell.window.connect_default_width_notify(resized.clone());
        shell.window.connect_default_height_notify(resized);
        let weak = Rc::downgrade(&shell);
        shell.window.connect_is_active_notify(move |_| {
            if let Some(shell) = weak.upgrade() {
                shell.send_visibility();
            }
        });
        // Minimized or not is the toplevel's to say, which is there once the window is realized.
        let weak = Rc::downgrade(&shell);
        shell.window.connect_realize(move |window| {
            let Some(toplevel) = window.surface().and_then(|s| s.downcast::<gdk::Toplevel>().ok()) else {
                return;
            };
            let weak = weak.clone();
            toplevel.connect_state_notify(move |_| {
                if let Some(shell) = weak.upgrade() {
                    shell.send_visibility();
                }
            });
        });
        shell
    }

    /// The window's size when it is not maximized, for the next launch.
    fn save_window_state(&self) {
        let (width, height) = self.window.default_size();
        if width <= 0 || height <= 0 {
            return;
        }
        let state = WindowState { x: self.origin.0, y: self.origin.1, width, height };
        if let Err(err) = window_state::save(crate::paths::window_state_file().as_deref(), state) {
            eprintln!("save desktop window state failed: {err}");
        }
    }

    fn quit(&self) {
        self.save_window_state();
        self.view.stop();
        self.application.quit();
    }

    fn window_attention(&self) -> serde_json::Value {
        let minimized = self
            .window
            .surface()
            .and_then(|s| s.downcast::<gdk::Toplevel>().ok())
            .is_some_and(|toplevel| toplevel.state().contains(gdk::ToplevelState::MINIMIZED));
        json!({ "visible": self.window.is_visible() && !minimized, "focused": self.window.is_active() })
    }

    fn send_visibility(&self) {
        if matches!(*self.state.borrow(), State::Running) {
            let _ = self.host.send("morph.visibility", self.window_attention());
        }
    }

    /// Restarts the backend, then the app: from the console after setup, the error view, or going
    /// back to the local core from a remote server (`Ui::UseLocal`).
    fn restart(self: &Rc<Self>) {
        // A restart starts the backend with the launch's state again; a blocked start has none.
        if matches!(*self.state.borrow(), State::Starting | State::Blocked) {
            return;
        }
        *self.switch.borrow_mut() = SwitchPrompt::Idle;
        self.desktop.log.line("desktop_window restart");
        *self.state.borrow_mut() = State::Starting;
        self.desktop.set_vm_monitor(None);
        self.view.stop();
        self.show();
        let desktop = self.desktop.clone();
        std::thread::spawn(move || {
            desktop.supervisor.stop();
            start_backend(&desktop);
        });
    }

    fn command(self: &Rc<Self>, command: Ui) {
        match command {
            Ui::Title(title) => self.window.set_title(Some(if title.trim().is_empty() { TITLE } else { &title })),
            Ui::Quit => self.quit(),
            Ui::Relaunch(relaunch) => {
                match relaunch.spawn() {
                    Ok(()) => self.desktop.log.line("desktop_update started the new app; quitting"),
                    // The new app is in place all the same: it opens the next time.
                    Err(err) => self.desktop.log.line(&format!("desktop_update could not start the new app: {err}; quitting")),
                }
                self.quit();
            }
            Ui::Restart => self.restart(),
            Ui::Activate => self.window.present(),
            Ui::WindowAttention(reply) => reply.resolve(self.window_attention()),
            Ui::PickFiles { multiple, accept, reply } => self.pick_files(multiple, accept, reply),
            Ui::PickDirectory { reply } => {
                let dialog = gtk::FileDialog::builder().modal(true).build();
                let window = self.window.clone();
                glib::spawn_future_local(async move {
                    match dialog.select_folder_future(Some(&window)).await {
                        Ok(folder) => reply.resolve(json!(folder.path().map(|p| p.display().to_string()).unwrap_or_default())),
                        Err(err) if dismissed(&err) => reply.resolve(json!("")),
                        Err(err) => reply.reject(err.to_string()),
                    }
                });
            }
            Ui::Save { name, bytes, reply } => self.save(name, bytes, reply),
            Ui::BackendReady(addr) => {
                self.desktop.set_origin(format!("http://{addr}"));
                self.open_console();
            }
            // Only from the start: no local core, the Console talks to the remote server it saved.
            Ui::OpenRemote => {
                if matches!(*self.state.borrow(), State::Starting) {
                    self.desktop.log.line("desktop_window opens on the remote server; the local core is not started");
                    self.open_console();
                }
            }
            // Only from the start, on a first launch: no local core yet, the Console asks where to
            // connect (src/connection.rs).
            Ui::OpenChoice => {
                if matches!(*self.state.borrow(), State::Starting) {
                    self.desktop.log.line("desktop_window opens on the connection choice; the local core is not started");
                    self.open_console();
                }
            }
            // The local core starts as after a restart, and the Console opens again on it.
            Ui::UseLocal => {
                if self.desktop.origin().is_empty() {
                    self.restart();
                }
            }
            Ui::BackendFailed(detail) => {
                // The diagnostics go through the log's filter too.
                let detail = self.desktop.log.redactor().text(&detail);
                let info = StartupError::classify(&detail, self.desktop.log.path().map(|p| p.as_path()))
                    .with_proxy(self.desktop.proxy.running_label());
                *self.state.borrow_mut() = State::Failed { info, copied: false };
                self.show();
            }
            // nsh's GTK view takes no monitor from the app that embeds it: the host does not name
            // `vmStats` on Linux (src/host.rs), so the Console never asks.
            Ui::VmWatch(_) => {}
        }
    }

    /// Loads the Console (its boot data says which server it talks to) and shows it.
    fn open_console(self: &Rc<Self>) {
        self.view.load(NshApp::Js(self.bundle.clone()));
        *self.state.borrow_mut() = State::Running;
        self.show();
        self.send_visibility();
    }

    fn pick_files(&self, multiple: bool, accept: String, reply: HostReply) {
        let dialog = gtk::FileDialog::builder().modal(true).build();
        let window = self.window.clone();
        let desktop = self.desktop.clone();
        glib::spawn_future_local(async move {
            let picked = if multiple {
                dialog.open_multiple_future(Some(&window)).await.map(|list| files_of(&list))
            } else {
                dialog.open_future(Some(&window)).await.map(|file| file.path().into_iter().collect())
            };
            let paths = match picked {
                Ok(paths) => Some(paths),
                Err(err) if dismissed(&err) => None,
                Err(err) => return reply.reject(err.to_string()),
            };
            // Off the main thread: every file is looked at.
            std::thread::spawn(move || {
                reply.resolve(crate::files::pick_answer(
                    paths,
                    &accept,
                    |file| desktop.register_file(file),
                    |skipped| desktop.log.line(&format!("desktop_window pick skipped {skipped}")),
                ))
            });
        });
    }

    fn save(&self, name: String, bytes: Vec<u8>, reply: HostReply) {
        let dir = dirs::download_dir().or_else(dirs::home_dir).unwrap_or_else(|| PathBuf::from("."));
        let dialog = gtk::FileDialog::builder()
            .modal(true)
            .initial_folder(&gio::File::for_path(dir))
            .initial_name(name)
            .build();
        let window = self.window.clone();
        glib::spawn_future_local(async move {
            let path = match dialog.save_future(Some(&window)).await {
                Ok(file) => file.path(),
                Err(err) if dismissed(&err) => None,
                Err(err) => return reply.reject(err.to_string()),
            };
            let Some(path) = path else {
                return reply.resolve(json!("cancelled"));
            };
            std::thread::spawn(move || match std::fs::write(&path, &bytes) {
                Ok(()) => reply.resolve(json!("saved")),
                Err(err) => reply.reject(format!("save {}: {err}", path.display())),
            });
        });
    }

    /// Writes System default to the settings file and quits; the user reopens the app.
    fn switch_to_system_and_quit(self: &Rc<Self>) {
        match self.desktop.proxy.switch_to_system() {
            Ok(()) => {
                self.desktop.log.line("desktop_proxy switched to system default; quitting");
                self.quit();
            }
            Err(err) => {
                self.desktop.log.line(&format!("desktop_proxy switch to system default failed: {err}"));
                *self.switch.borrow_mut() = SwitchPrompt::Failed(err);
                self.show();
            }
        }
    }

    /// A button that calls `on` with the window's shell.
    fn button(self: &Rc<Self>, name: &str, text: &str, primary: bool, on: impl Fn(&Rc<Shell>) + 'static) -> gtk::Button {
        let button = gtk::Button::with_label(text);
        if let Some(label) = button.child().and_then(|c| c.downcast::<gtk::Label>().ok()) {
            label.set_wrap(true);
            label.set_wrap_mode(gtk::pango::WrapMode::WordChar);
        }
        button.set_widget_name(name);
        if primary {
            button.add_css_class("suggested-action");
        }
        let weak = Rc::downgrade(self);
        button.connect_clicked(move |_| {
            if let Some(shell) = weak.upgrade() {
                on(&shell);
            }
        });
        button
    }

    fn open_log_button(self: &Rc<Self>, has_log: bool) -> gtk::Button {
        let button = self.button("open-log", if has_log { "Open Log" } else { "Log Unavailable" }, false, |shell| {
            if let Some(path) = shell.desktop.log.path() {
                gtk::FileLauncher::new(Some(&gio::File::for_path(path))).launch(Some(&shell.window), gio::Cancellable::NONE, |_| {});
            }
        });
        button.set_sensitive(has_log);
        button
    }

    /// The switch's part of a view: the button, and once it was pressed the warning with its
    /// confirmation.
    fn switch_part(self: &Rc<Self>) -> gtk::Box {
        let set = |prompt: SwitchPrompt| {
            move |shell: &Rc<Shell>| {
                *shell.switch.borrow_mut() = prompt.clone();
                shell.show();
            }
        };
        let part = gtk::Box::new(gtk::Orientation::Vertical, 10);
        match &*self.switch.borrow() {
            SwitchPrompt::Confirming => {
                let warning = label(SWITCH_WARNING, &["warning"]);
                warning.set_widget_name("switch-warning");
                part.append(&warning);
                let buttons = row();
                buttons.append(&self.button("switch-confirm", "Switch and quit", true, |shell| shell.switch_to_system_and_quit()));
                buttons.append(&self.button("switch-cancel", "Cancel", false, set(SwitchPrompt::Idle)));
                part.append(&buttons);
            }
            prompt => {
                if let SwitchPrompt::Failed(err) = prompt {
                    part.append(&label(&format!("Could not switch to System default: {err}"), &["error"]));
                }
                let buttons = row();
                buttons.append(&self.button("switch-system", "Switch to System default and quit", false, set(SwitchPrompt::Confirming)));
                part.append(&buttons);
            }
        }
        part
    }

    /// The view of a blocked start: why the saved proxy could not be loaded, by type, host and
    /// port when they are known and never with a credential.
    fn blocked_view(self: &Rc<Self>, blocked: &crate::proxy::Blocked) -> gtk::Box {
        let has_log = self.desktop.log.path().is_some();
        let known = match &blocked.known {
            Some(proxy) => format!("Saved proxy: {proxy}"),
            None => "Saved proxy: not known".to_owned(),
        };
        let view = column();
        let head = gtk::Box::new(gtk::Orientation::Vertical, 12);
        head.append(&label("MisterMorph did not start", &["title-2"]));
        head.append(&label(
            "The saved network proxy could not be loaded. Nothing was started and no connection was made: the app does not fall back to a direct connection by itself.",
            &["dim-label"],
        ));
        view.append(&head);
        let text = detail(&format!("{}\n{known}\n{}", blocked.message(), blocked.advice()), 190);
        text.set_widget_name("blocked-detail");
        view.append(&text);
        let buttons = row();
        buttons.append(&self.button("quit", "Quit", true, |shell| shell.quit()));
        buttons.append(&self.open_log_button(has_log));
        view.append(&buttons);
        view.append(&self.switch_part());
        view
    }

    fn error_view(self: &Rc<Self>, info: &StartupError, copied: bool) -> gtk::Box {
        let has_log = !info.log_path.is_empty();
        let view = column();
        let head = gtk::Box::new(gtk::Orientation::Vertical, 12);
        head.append(&label(&info.title, &["title-2"]));
        head.append(&label(&info.message, &["dim-label"]));
        // Under an explicit proxy the view names it and offers the way out.
        let proxied = !info.proxy.is_empty();
        if proxied {
            let proxy = label(&format!("Network proxy in use: {}", info.proxy), &["dim-label"]);
            proxy.set_widget_name("error-proxy");
            head.append(&proxy);
        }
        view.append(&head);
        let text = detail(&info.detail, 190);
        text.set_widget_name("detail");
        view.append(&text);
        let buttons = row();
        buttons.append(&self.button("restart", "Restart", true, |shell| shell.restart()));
        buttons.append(&self.open_log_button(has_log));
        let diagnostics = info.diagnostics();
        buttons.append(&self.button("copy", if copied { "Copied" } else { "Copy Diagnostics" }, false, move |shell| {
            shell.window.clipboard().set_text(&diagnostics);
            if let State::Failed { copied, .. } = &mut *shell.state.borrow_mut() {
                *copied = true;
            }
            shell.show();
        }));
        buttons.append(&self.button("quit", "Quit", false, |shell| shell.quit()));
        view.append(&buttons);
        if proxied {
            view.append(&self.switch_part());
        }
        view
    }

    /// Shows the view of the state the window is in.
    fn show(self: &Rc<Self>) {
        let view: Option<gtk::Box> = match &*self.state.borrow() {
            State::Running => None,
            State::Starting => {
                let view = column();
                let starting = label("Starting MisterMorph…", &["dim-label"]);
                starting.set_halign(gtk::Align::Center);
                view.append(&starting);
                Some(view)
            }
            State::Failed { info, copied } => Some(self.error_view(info, *copied)),
            State::Blocked => self.desktop.proxy.blocked().map(|blocked| self.blocked_view(blocked)),
        };
        while let Some(old) = self.notice.first_child() {
            self.notice.remove(&old);
        }
        match view {
            Some(view) => {
                self.notice.append(&view);
                self.stack.set_visible_child_name(NOTICE);
                // A view built again loses the button that had the keyboard: GTK would give it to
                // the detail, whose text it then selects whole.
                gtk::prelude::GtkWindowExt::set_focus(&self.window, gtk::Widget::NONE);
            }
            None => {
                self.stack.set_visible_child_name(CONSOLE);
                self.view.widget().grab_focus();
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn notice_column_clamps_to_620_and_shrinks_with_narrow_windows() {
        assert_eq!(clamp_notice_width(1360, 140), 620);
        assert_eq!(clamp_notice_width(668, 140), 620);
        assert_eq!(clamp_notice_width(600, 140), 552);
        assert_eq!(clamp_notice_width(window_state::MIN_WIDTH, 140), 312);
        assert_eq!(clamp_notice_width(160, 140), 140);
    }

    #[test]
    fn button_row_stays_one_line_when_wide_and_wraps_when_narrow() {
        let items = [(80, 34), (135, 34), (145, 34), (60, 34)];
        let (wide, wide_h) = wrap_row_frames(&items, 620, ROW_GAP);
        assert_eq!(wide, vec![(0, 0, 80, 34), (88, 0, 135, 34), (231, 0, 145, 34), (384, 0, 60, 34)]);
        assert_eq!(wide_h, 34);

        let (narrow, narrow_h) = wrap_row_frames(&items, 312, ROW_GAP);
        assert_eq!(narrow, vec![(0, 0, 80, 34), (88, 0, 135, 34), (0, 42, 145, 34), (153, 42, 60, 34)]);
        assert_eq!(narrow_h, 76);
    }

    #[test]
    fn gtk_notice_widget_tree_measures_within_window_minima_when_display_is_present() {
        let (tx, rx) = std::sync::mpsc::channel();
        std::thread::spawn(move || {
            if gtk::init().is_err() {
                let has_display = ["DISPLAY", "WAYLAND_DISPLAY", "BROADWAY_DISPLAY"]
                    .into_iter()
                    .any(|k| std::env::var_os(k).is_some());
                assert!(!has_display, "GTK failed to initialize despite display environment");
                let _ = tx.send(Ok(None));
                return;
            }
            let res = std::panic::catch_unwind(|| {
                let stack = gtk::Stack::new();
                stack.set_hhomogeneous(false);
                stack.set_vhomogeneous(false);
                let notice = gtk::Box::new(gtk::Orientation::Vertical, 0);
                notice.set_layout_manager(Some(layout::NoticeLayout::new()));
                let scroller = gtk::ScrolledWindow::builder()
                    .hscrollbar_policy(gtk::PolicyType::Never)
                    .vscrollbar_policy(gtk::PolicyType::Automatic)
                    .child(&notice)
                    .build();
                stack.add_named(&scroller, Some(NOTICE));

                let col = column();
                col.append(&label("MisterMorph did not start", &["title-2"]));
                col.append(&label(SWITCH_WARNING, &["warning"]));
                col.append(&detail(
                    "/home/user/.cache/mistermorph/desktop/logs/very_long_unbroken_path_segment_for_narrow_window_test.log",
                    190,
                ));
                let buttons = row();
                for text in ["Restart", "Log Unavailable", "Copy Diagnostics", "Quit"] {
                    let b = gtk::Button::with_label(text);
                    if let Some(l) = b.child().and_then(|c| c.downcast::<gtk::Label>().ok()) {
                        l.set_wrap(true);
                        l.set_wrap_mode(gtk::pango::WrapMode::WordChar);
                    }
                    buttons.append(&b);
                }
                col.append(&buttons);
                notice.append(&col);
                stack.set_visible_child_name(NOTICE);

                let (min_w, nat_w, _, _) = stack.measure(gtk::Orientation::Horizontal, -1);
                let (min_h, _nat_h, _, _) = stack.measure(gtk::Orientation::Vertical, window_state::MIN_WIDTH);
                let (notice_min_w, notice_nat_w, _, _) = notice.measure(gtk::Orientation::Horizontal, -1);
                (min_w, nat_w, min_h, notice_min_w, notice_nat_w)
            });
            let _ = tx.send(res.map(Some));
        });
        let Some((min_w, _nat_w, min_h, notice_min_w, notice_nat_w)) = rx.recv().unwrap().unwrap() else {
            return;
        };
        assert!(
            min_w <= window_state::MIN_WIDTH,
            "notice stack min_width {min_w} exceeds MIN_WIDTH {}",
            window_state::MIN_WIDTH
        );
        assert!(
            min_h <= window_state::MIN_HEIGHT,
            "notice stack min_height {min_h} exceeds MIN_HEIGHT {}",
            window_state::MIN_HEIGHT
        );
        assert!(
            notice_min_w <= window_state::MIN_WIDTH,
            "notice box min_width {notice_min_w} exceeds MIN_WIDTH {}",
            window_state::MIN_WIDTH
        );
        assert_eq!(notice_nat_w, NOTICE_MAX_WIDTH + 2 * NOTICE_MARGIN);
    }
}
