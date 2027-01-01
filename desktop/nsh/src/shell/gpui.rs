//! The main window on macOS and Windows, drawn by GPUI (nsh-platform-gpui): the console (an nsh
//! `AppView`) once the backend is ready, "Starting" before, the startup error view when the
//! backend does not start, and the blocked view when the saved network proxy could not be loaded
//! (nothing is started then). Linux has its own, on GTK (gtk.rs).
use std::{
    path::PathBuf,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    time::Duration,
};

use futures::{StreamExt, channel::mpsc::UnboundedReceiver};
use nsh_engine::{HostReply, perf::PerfMonitor};
use nsh_platform_gpui::{
    App as NshApp, AppOptions, AppView, AssetBase, Bundle, CloseRequest,
    gpui::{
        self, AnyElement, App, ClipboardItem, Context, Entity, Focusable, FontWeight, IntoElement, PathPromptOptions,
        Render, SharedString, Subscription, Window, WindowHandle, div, prelude::*, px, rgb, rgba,
    },
    titlebar_options,
};
use serde_json::json;

use super::{APP_ID, SWITCH_WARNING, State, SwitchPrompt, TITLE, UpdateCheck, start_backend, vm_limits};
use crate::{
    host::{Desktop, Ui},
    startup_error::StartupError,
    window_state::{self, Area, WindowState},
};

pub struct Shell {
    desktop: Arc<Desktop>,
    app: Entity<AppView>,
    host: nsh_engine::HostChannel,
    bundle: Bundle,
    state: State,
    switch: SwitchPrompt,
    save_pending: Option<gpui::Task<()>>,
    _subscriptions: Vec<Subscription>,
}

/// Runs the app until it quits: the window, and the commands the host's handlers send it. False
/// when no window could be opened.
pub fn run(desktop: Arc<Desktop>, bundle: Bundle, assets: Option<PathBuf>, mut ui_rx: UnboundedReceiver<Ui>, mut updates: UpdateCheck) -> bool {
    // nsh-extra: the Console's bundle imports its Speech (Cargo.toml).
    nsh_platform_gpui::set_ui_sets(vec![nsh_base::registry(), nsh_extra::registry()]);
    nsh_platform_gpui::set_paste_gate(crate::paste::goes_in_at_once);
    let ok = Arc::new(AtomicBool::new(true));
    let result = ok.clone();
    gpui_platform::application().run(move |cx| {
        let quitting = desktop.clone();
        cx.on_app_quit(move |_| {
            quitting.voice.shutdown();
            quitting.speaker.shutdown();
            quitting.supervisor.stop();
            async {}
        })
        .detach();
        let opening = open(cx, desktop.clone(), bundle, assets);
        let desktop = desktop.clone();
        cx.spawn(async move |cx| {
            let handle = match opening.await {
                Ok(handle) => handle,
                Err(err) => {
                    desktop.log.line(&format!("cannot open a window: {err}"));
                    ok.store(false, Ordering::SeqCst);
                    cx.update(|cx| cx.quit());
                    return;
                }
            };
            updates.window_opened(&desktop);
            while let Some(command) = ui_rx.next().await {
                if let Ui::BackendReady(addr) = &command {
                    updates.backend_ready(&desktop, addr);
                }
                if handle.update(cx, |shell, window, cx| shell.command(command, window, cx)).is_err() {
                    break;
                }
            }
        })
        .detach();
        cx.activate(true);
    });
    result.load(Ordering::SeqCst)
}

/// Opens the main window where the Wails app left it. The window is there once the task ends:
/// since GPUI Fast 0.1.23 (nsh 0.10) opening one is asynchronous.
fn open(cx: &mut App, desktop: Arc<Desktop>, bundle: Bundle, assets: Option<PathBuf>) -> gpui::Task<anyhow::Result<WindowHandle<Shell>>> {
    let saved = window_state::load(crate::paths::window_state_file().as_deref());
    let area = cx.primary_display().map(|display| {
        let b = display.visible_bounds();
        Area {
            x: f32::from(b.origin.x) as i32,
            y: f32::from(b.origin.y) as i32,
            width: f32::from(b.size.width) as i32,
            height: f32::from(b.size.height) as i32,
        }
    });
    let state = saved.map(|s| area.and_then(|a| window_state::constrain(s, a)).unwrap_or(s));
    let (bounds, min) = match state {
        Some(s) => (
            gpui::Bounds::new(gpui::point(px(s.x as f32), px(s.y as f32)), gpui::size(px(s.width as f32), px(s.height as f32))),
            (window_state::MIN_WIDTH.min(s.width), window_state::MIN_HEIGHT.min(s.height)),
        ),
        None => (
            gpui::Bounds::centered(
                None,
                gpui::size(px(window_state::DEFAULT_WIDTH as f32), px(window_state::DEFAULT_HEIGHT as f32)),
                cx,
            ),
            (window_state::MIN_WIDTH, window_state::MIN_HEIGHT),
        ),
    };
    let options = app_options(
        (f32::from(bounds.size.width) as i32, f32::from(bounds.size.height) as i32),
        assets,
    );
    let window_options = gpui::WindowOptions {
        window_bounds: Some(gpui::WindowBounds::Windowed(bounds)),
        titlebar: Some(titlebar_options(TITLE)),
        app_id: Some(APP_ID.to_owned()),
        window_decorations: Some(gpui::WindowDecorations::Server),
        window_min_size: Some(gpui::size(px(min.0 as f32), px(min.1 as f32))),
        // Animations keep the display's rate while another window has the keyboard.
        inactive_frame_interval: None,
        // X11 shows it; Wayland and the desktop entry go by the app id.
        icon: window_icon(),
        ..Default::default()
    };
    cx.open_window(window_options, move |window, cx| {
        let app = cx.new(|cx| AppView::new(options, window, cx));
        super::gpui_canvas::register(app.read(cx));
        app.read(cx).own_window(window, cx);
        crate::host::install(&app.read(cx).host(), &desktop);
        let log = desktop.log.clone();
        app.read(cx).on_app_error(move |error| {
            log.line(&format!("desktop_window app_error {}", crate::desktop_log::compact(&error.to_string(), 2000)));
        });
        app.read(cx).on_close_request(move |request, window, cx| {
            save_window_state(window);
            match request {
                // macOS keeps the app running when its window closes; the dock brings it back.
                CloseRequest::Close if cfg!(target_os = "macos") => cx.hide(),
                _ => cx.quit(),
            }
        });
        cx.new(|cx| Shell::new(app, desktop, bundle, window, cx))
    })
}

fn app_options(size: (i32, i32), assets: Option<PathBuf>) -> AppOptions {
    AppOptions {
        app_id: APP_ID.to_owned(),
        title: TITLE.to_owned(),
        size,
        asset_base: assets.map(AssetBase::Directory),
        data_dir: crate::paths::nsh_data_dir(),
        limits: vm_limits(),
        // Mount the Console directly in Shell's window: nsh 0.8's default (`false`) leaves this
        // AppView empty and opens an implicit second GPUI window for the root view.
        inline_root: true,
        ..Default::default()
    }
}

/// The window icon: the 256 Linux icon, the tile filling its canvas (packaging/icons).
fn window_icon() -> Option<Arc<image::RgbaImage>> {
    const ICON: &[u8] = include_bytes!("../../packaging/icons/linux/hicolor/256x256/apps/icon.png");
    image::load_from_memory(ICON).ok().map(|i| Arc::new(i.to_rgba8()))
}

/// The window's bounds when it is not maximized, for the next launch.
fn save_window_state(window: &Window) {
    let b = match window.window_bounds() {
        gpui::WindowBounds::Windowed(b) | gpui::WindowBounds::Maximized(b) | gpui::WindowBounds::Fullscreen(b) => b,
    };
    let state = WindowState {
        x: f32::from(b.origin.x).round() as i32,
        y: f32::from(b.origin.y).round() as i32,
        width: f32::from(b.size.width).round() as i32,
        height: f32::from(b.size.height).round() as i32,
    };
    if let Err(err) = window_state::save(crate::paths::window_state_file().as_deref(), state) {
        eprintln!("save desktop window state failed: {err}");
    }
}

impl Shell {
    fn new(app: Entity<AppView>, desktop: Arc<Desktop>, bundle: Bundle, window: &mut Window, cx: &mut Context<Self>) -> Shell {
        let subscriptions = vec![
            cx.observe_window_activation(window, |this, window, _| this.send_visibility(window)),
            cx.observe_window_visibility(window, |this, _, window, _| this.send_visibility(window)),
            cx.observe_window_bounds(window, |this, window, cx| {
                // Every move and resize step reaches here: save once things settle.
                if this.save_pending.is_none() {
                    this.save_pending = Some(cx.spawn_in(window, async move |this, cx| {
                        cx.background_executor().timer(Duration::from_millis(400)).await;
                        let _ = this.update_in(cx, |this, window, _| {
                            this.save_pending = None;
                            save_window_state(window);
                        });
                    }));
                }
            }),
        ];
        let host = app.read(cx).host();
        let state = if desktop.proxy.blocked().is_some() { State::Blocked } else { State::Starting };
        Shell { desktop, app, host, bundle, state, switch: SwitchPrompt::Idle, save_pending: None, _subscriptions: subscriptions }
    }

    fn window_attention(window: &Window) -> serde_json::Value {
        let attention = crate::attention::for_window(window);
        json!({ "visible": attention.visible, "focused": attention.focused })
    }

    fn send_visibility(&self, window: &Window) {
        if matches!(self.state, State::Running) {
            // Read on this send. The activation observer and the visibility-only observer both
            // come here, as does the send when the backend becomes ready, so each of them reports
            // the window as it is now rather than GPUI's cached activation.
            let _ = self.host.send("morph.visibility", Self::window_attention(window));
        }
    }

    /// Restarts the backend, then the app: from the console after setup, the error view, or going
    /// back to the local core from a remote server (`Ui::UseLocal`).
    fn restart(&mut self, cx: &mut Context<Self>) {
        // A restart starts the backend with the launch's state again; a blocked start has none.
        if matches!(self.state, State::Starting | State::Blocked) {
            return;
        }
        self.switch = SwitchPrompt::Idle;
        self.desktop.log.line("desktop_window restart");
        self.state = State::Starting;
        // The app's next engine starts without the monitor: no sample of this one is shown as its.
        self.desktop.set_vm_monitor(None);
        self.app.read(cx).stop();
        cx.notify();
        let desktop = self.desktop.clone();
        std::thread::spawn(move || {
            desktop.supervisor.stop();
            start_backend(&desktop);
        });
    }

    fn command(&mut self, command: Ui, window: &mut Window, cx: &mut Context<Self>) {
        match command {
            Ui::Title(title) => window.set_window_title(if title.trim().is_empty() { TITLE } else { &title }),
            Ui::Quit => {
                save_window_state(window);
                cx.quit();
            }
            Ui::Relaunch(relaunch) => {
                save_window_state(window);
                match relaunch.spawn() {
                    Ok(()) => self.desktop.log.line("desktop_update started the new app; quitting"),
                    // The new app is in place all the same: it opens the next time.
                    Err(err) => self.desktop.log.line(&format!("desktop_update could not start the new app: {err}; quitting")),
                }
                cx.quit();
            }
            Ui::Restart => self.restart(cx),
            Ui::Activate => {
                window.activate_window();
                cx.activate(true);
            }
            Ui::WindowAttention(reply) => reply.resolve(Self::window_attention(window)),
            Ui::PickFiles { multiple, accept, reply } => self.pick_files(multiple, accept, reply, cx),
            Ui::PickDirectory { reply } => {
                let picked = cx.prompt_for_paths(PathPromptOptions { files: false, directories: true, multiple: false, prompt: None });
                std::thread::spawn(move || match futures::executor::block_on(picked) {
                    Ok(Ok(Some(paths))) => {
                        reply.resolve(json!(paths.first().map(|p| p.display().to_string()).unwrap_or_default()))
                    }
                    Ok(Err(err)) => reply.reject(err.to_string()),
                    _ => reply.resolve(json!("")),
                });
            }
            Ui::Save { name, bytes, reply } => self.save(name, bytes, reply, cx),
            Ui::BackendReady(addr) => {
                self.desktop.set_origin(format!("http://{addr}"));
                self.open_console(window, cx);
            }
            // Only from the start: no local core, the Console talks to the remote server it saved.
            Ui::OpenRemote => {
                if matches!(self.state, State::Starting) {
                    self.desktop.log.line("desktop_window opens on the remote server; the local core is not started");
                    self.open_console(window, cx);
                }
            }
            // Only from the start, on a first launch: no local core yet, the Console asks where to
            // connect (src/connection.rs).
            Ui::OpenChoice => {
                if matches!(self.state, State::Starting) {
                    self.desktop.log.line("desktop_window opens on the connection choice; the local core is not started");
                    self.open_console(window, cx);
                }
            }
            // The local core starts as after a restart, and the Console opens again on it.
            Ui::UseLocal => {
                if self.desktop.origin().is_empty() {
                    self.restart(cx);
                }
            }
            Ui::BackendFailed(detail) => {
                // The diagnostics go through the log's filter too.
                let detail = self.desktop.log.redactor().text(&detail);
                let info = StartupError::classify(&detail, self.desktop.log.path().map(|p| p.as_path()))
                    .with_proxy(self.desktop.proxy.running_label());
                self.state = State::Failed { info, copied: false };
                cx.notify();
            }
            // A new monitor each time, so a reading is never one from before the watch began.
            Ui::VmWatch(on) => {
                let monitor = on.then(|| Arc::new(PerfMonitor::new()));
                self.desktop.set_vm_monitor(monitor.clone());
                self.app.read(cx).set_perf_monitor(monitor);
            }
        }
    }

    /// Loads the Console (its boot data says which server it talks to) and shows it.
    fn open_console(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.app.read(cx).load(NshApp::Js(self.bundle.clone()));
        self.state = State::Running;
        let focus = self.app.read(cx).focus_handle(cx);
        window.focus(&focus, cx);
        self.send_visibility(window);
        cx.notify();
    }

    fn pick_files(&self, multiple: bool, accept: String, reply: HostReply, cx: &mut Context<Self>) {
        let picked = cx.prompt_for_paths(PathPromptOptions { files: true, directories: false, multiple, prompt: None });
        let desktop = self.desktop.clone();
        std::thread::spawn(move || match futures::executor::block_on(picked) {
            Ok(Ok(paths)) => reply.resolve(crate::files::pick_answer(
                paths,
                &accept,
                |file| desktop.register_file(file),
                |skipped| desktop.log.line(&format!("desktop_window pick skipped {skipped}")),
            )),
            Ok(Err(err)) => reply.reject(err.to_string()),
            Err(_) => reply.resolve(json!([])),
        });
    }

    fn save(&self, name: String, bytes: Vec<u8>, reply: HostReply, cx: &mut Context<Self>) {
        let dir = dirs::download_dir().or_else(dirs::home_dir).unwrap_or_else(|| PathBuf::from("."));
        let chosen = cx.prompt_for_new_path(&dir, Some(&name));
        std::thread::spawn(move || match futures::executor::block_on(chosen) {
            Ok(Ok(Some(path))) => match std::fs::write(&path, &bytes) {
                Ok(()) => reply.resolve(json!("saved")),
                Err(err) => reply.reject(format!("save {}: {err}", path.display())),
            },
            Ok(Err(err)) => reply.reject(err.to_string()),
            _ => reply.resolve(json!("cancelled")),
        });
    }

    /// Writes System default to the settings file and quits; the user reopens the app.
    fn switch_to_system_and_quit(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        match self.desktop.proxy.switch_to_system() {
            Ok(()) => {
                self.desktop.log.line("desktop_proxy switched to system default; quitting");
                save_window_state(window);
                cx.quit();
            }
            Err(err) => {
                self.desktop.log.line(&format!("desktop_proxy switch to system default failed: {err}"));
                self.switch = SwitchPrompt::Failed(err);
                cx.notify();
            }
        }
    }

    /// The switch's part of a view: the button, and once it was pressed the warning with its
    /// confirmation.
    fn render_switch(&self, cx: &mut Context<Self>) -> gpui::Div {
        let set = |prompt: SwitchPrompt| {
            cx.listener(move |this: &mut Shell, _: &gpui::ClickEvent, _, cx| {
                this.switch = prompt.clone();
                cx.notify();
            })
        };
        match &self.switch {
            SwitchPrompt::Confirming => div()
                .flex()
                .flex_col()
                .gap(px(10.))
                .child(div().id("switch-warning").text_size(px(13.)).text_color(rgb(0x7a4a00)).child(SWITCH_WARNING))
                .child(
                    div()
                        .flex()
                        .flex_wrap()
                        .gap(px(8.))
                        .child(
                            button("switch-confirm", "Switch and quit", true, false)
                                .on_click(cx.listener(|this, _, window, cx| this.switch_to_system_and_quit(window, cx))),
                        )
                        .child(button("switch-cancel", "Cancel", false, false).on_click(set(SwitchPrompt::Idle))),
                ),
            prompt => div()
                .flex()
                .flex_col()
                .gap(px(10.))
                .when_some(
                    match prompt {
                        SwitchPrompt::Failed(err) => Some(SharedString::from(format!("Could not switch to System default: {err}"))),
                        _ => None,
                    },
                    |view, err| view.child(div().text_size(px(13.)).text_color(rgb(0xa1261c)).child(err)),
                )
                .child(
                    div().flex().child(
                        button("switch-system", "Switch to System default and quit", false, false)
                            .on_click(set(SwitchPrompt::Confirming)),
                    ),
                ),
        }
    }

    /// The view of a blocked start: why the saved proxy could not be loaded, by type, host and
    /// port when they are known and never with a credential.
    fn render_blocked(&self, blocked: &crate::proxy::Blocked, cx: &mut Context<Self>) -> AnyElement {
        let has_log = self.desktop.log.path().is_some();
        let known = match &blocked.known {
            Some(proxy) => format!("Saved proxy: {proxy}"),
            None => "Saved proxy: not known".to_owned(),
        };
        let detail = format!("{}\n{known}\n{}", blocked.message(), blocked.advice());
        div()
            .size_full()
            .flex()
            .items_center()
            .justify_center()
            .px(px(24.))
            .py(px(24.))
            .bg(rgb(0xf8f9f7))
            .text_color(rgb(0x1f251f))
            .child(
                div()
                    .w_full()
                    .max_w(px(620.))
                    .flex()
                    .flex_col()
                    .gap(px(18.))
                    .child(
                        div()
                            .flex()
                            .flex_col()
                            .gap(px(12.))
                            .child(div().text_size(px(20.)).font_weight(FontWeight::SEMIBOLD).child("MisterMorph did not start"))
                            .child(div().text_size(px(14.)).text_color(rgb(0x566052)).child(
                                "The saved network proxy could not be loaded. Nothing was started and no connection was made: the app does not fall back to a direct connection by itself.",
                            )),
                    )
                    .child(
                        div()
                            .id("blocked-detail")
                            .p(px(12.))
                            .border_1()
                            .border_color(rgba(0x1f251f24))
                            .bg(rgb(0xffffff))
                            .text_color(rgb(0x2c332b))
                            .text_size(px(12.))
                            .font_family(MONO)
                            .child(SharedString::from(detail)),
                    )
                    .child(
                        div()
                            .flex()
                            .flex_wrap()
                            .gap(px(8.))
                            .child(button("quit", "Quit", true, false).on_click(cx.listener(|_, _, window, cx| {
                                save_window_state(window);
                                cx.quit();
                            })))
                            .child(
                                button("open-log", if has_log { "Open Log" } else { "Log Unavailable" }, false, !has_log)
                                    .when(has_log, |b| {
                                        b.on_click(cx.listener(|this, _, _, cx| {
                                            if let Some(path) = this.desktop.log.path() {
                                                cx.open_with_system(path);
                                            }
                                        }))
                                    }),
                            ),
                    )
                    .child(self.render_switch(cx)),
            )
            .into_any_element()
    }

    fn render_error(&self, info: &StartupError, copied: bool, cx: &mut Context<Self>) -> AnyElement {
        let has_log = !info.log_path.is_empty();
        let diagnostics = info.diagnostics();
        // Under an explicit proxy the view names it and offers the way out.
        let proxy = (!info.proxy.is_empty()).then(|| SharedString::from(format!("Network proxy in use: {}", info.proxy)));
        let switch = proxy.is_some().then(|| self.render_switch(cx));
        div()
            .size_full()
            .flex()
            .items_center()
            .justify_center()
            .px(px(24.))
            .py(px(24.))
            .bg(rgb(0xf8f9f7))
            .text_color(rgb(0x1f251f))
            .child(
                div()
                    .w_full()
                    .max_w(px(620.))
                    .flex()
                    .flex_col()
                    .gap(px(18.))
                    .child(
                        div()
                            .flex()
                            .flex_col()
                            .gap(px(12.))
                            .child(div().text_size(px(20.)).font_weight(FontWeight::SEMIBOLD).child(SharedString::from(info.title.clone())))
                            .child(div().text_size(px(14.)).text_color(rgb(0x566052)).child(SharedString::from(info.message.clone())))
                            .when_some(proxy, |view, proxy| {
                                view.child(div().id("error-proxy").text_size(px(14.)).text_color(rgb(0x566052)).child(proxy))
                            }),
                    )
                    .child(
                        div()
                            .id("detail")
                            .max_h(px(190.))
                            .overflow_y_scroll()
                            .p(px(12.))
                            .border_1()
                            .border_color(rgba(0x1f251f24))
                            .bg(rgb(0xffffff))
                            .text_color(rgb(0x2c332b))
                            .text_size(px(12.))
                            .font_family(MONO)
                            .child(SharedString::from(info.detail.clone())),
                    )
                    .child(
                        div()
                            .flex()
                            .flex_wrap()
                            .gap(px(8.))
                            .child(button("restart", "Restart", true, false).on_click(cx.listener(|this, _, _, cx| this.restart(cx))))
                            .child(
                                button("open-log", if has_log { "Open Log" } else { "Log Unavailable" }, false, !has_log)
                                    .when(has_log, |b| {
                                        b.on_click(cx.listener(|this, _, _, cx| {
                                            if let Some(path) = this.desktop.log.path() {
                                                cx.open_with_system(path);
                                            }
                                        }))
                                    }),
                            )
                            .child(button("copy", if copied { "Copied" } else { "Copy Diagnostics" }, false, false).on_click(
                                cx.listener(move |this, _, _, cx| {
                                    cx.write_to_clipboard(ClipboardItem::new_string(diagnostics.clone()));
                                    if let State::Failed { copied, .. } = &mut this.state {
                                        *copied = true;
                                    }
                                    cx.notify();
                                }),
                            ))
                            .child(button("quit", "Quit", false, false).on_click(cx.listener(|_, _, window, cx| {
                                save_window_state(window);
                                cx.quit();
                            }))),
                    )
                    .when_some(switch, |view, switch| view.child(switch)),
            )
            .into_any_element()
    }
}

const MONO: &str = if cfg!(target_os = "macos") {
    "Menlo"
} else if cfg!(windows) {
    "Consolas"
} else {
    "DejaVu Sans Mono"
};

fn button(id: &'static str, label: &'static str, primary: bool, disabled: bool) -> gpui::Stateful<gpui::Div> {
    let base = div()
        .id(id)
        .h(px(34.))
        .px(px(12.))
        .flex()
        .items_center()
        .rounded(px(6.))
        .border_1()
        .text_size(px(13.))
        .child(label);
    let base = if primary {
        base.border_color(rgb(0x2f6b45)).bg(rgb(0x2f6b45)).text_color(rgb(0xffffff))
    } else {
        base.border_color(rgba(0x1f251f29)).bg(rgb(0xffffff)).text_color(rgb(0x1f251f))
    };
    if disabled { base.opacity(0.52) } else { base.cursor_pointer() }
}

impl Render for Shell {
    fn render(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        match &self.state {
            State::Running => div().size_full().child(self.app.clone()).into_any_element(),
            State::Starting => div()
                .size_full()
                .flex()
                .items_center()
                .justify_center()
                .bg(rgb(0xedf3f8))
                .text_color(rgb(0x566052))
                .text_size(px(14.))
                .child("Starting MisterMorph…")
                .into_any_element(),
            State::Failed { info, copied } => {
                let (info, copied) = (info.clone(), *copied);
                self.render_error(&info, copied, cx)
            }
            State::Blocked => match self.desktop.proxy.blocked().cloned() {
                Some(blocked) => self.render_blocked(&blocked, cx),
                None => div().size_full().into_any_element(),
            },
        }
    }
}

#[cfg(test)]
mod tests {
    use std::time::Instant;

    use super::*;

    #[test]
    fn app_options_mount_the_console_inline_without_an_implicit_second_window() {
        use std::sync::mpsc;

        use nsh_core::{
            ApproxTextEngine, Command, MountBatch, MountItem, ROOT_ID,
            desktop::DesktopCommand,
            platform::{Environment, Idiom, Os},
        };
        use nsh_engine::{Engine, EngineConfig, MountSink};

        let options = app_options((1280, 820), None);
        assert!(options.inline_root);
        assert_eq!(options.app_id, APP_ID);
        assert_eq!(options.title, TITLE);
        assert_eq!(options.size, (1280, 820));
        assert_eq!(options.limits, vm_limits());

        struct BatchSink(mpsc::Sender<Result<MountBatch, String>>);

        impl MountSink for BatchSink {
            fn submit(&self, batch: MountBatch) {
                let _ = self.0.send(Ok(batch));
            }

            fn report_error(&self, message: &str) {
                let _ = self.0.send(Err(message.to_owned()));
            }
        }

        let bundle = Bundle::source(
            r#"
            import { mount } from "nsh";
            import { element, insert } from "nsh:rt";
            mount(() => {
                const text = element("text");
                insert(text, "Console ready");
                return text;
            });
            "#
            .to_owned(),
        );
        let mut config = EngineConfig::new(bundle);
        config.environment = Environment {
            os: Os::Linux,
            idiom: Idiom::Desktop,
            ..Environment::default()
        };
        if options.inline_root {
            config.context = nsh_engine::with_inline_root(config.context);
        }

        let (tx, rx) = mpsc::channel();
        let _engine = Engine::start(config, || ApproxTextEngine, BatchSink(tx)).unwrap();

        let deadline = Instant::now() + Duration::from_secs(5);
        let mut mounted_in_root = false;
        while !mounted_in_root {
            let batch = rx
                .recv_timeout(deadline.saturating_duration_since(Instant::now()))
                .expect("the desktop engine did not mount the root view")
                .expect("JavaScript runtime error");
            for item in &batch.items {
                if let MountItem::Command {
                    command: Command::Desktop(cmd),
                    ..
                } = item
                    && matches!(cmd.as_ref(), DesktopCommand::OpenWindow(_))
                {
                    panic!("the embedded Console opened an implicit second desktop window");
                }
                if let MountItem::Insert { parent: ROOT_ID, .. } = item {
                    mounted_in_root = true;
                }
            }
        }
    }
}
