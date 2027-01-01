//! The main window: the console (an nsh `AppView`) once the backend is ready, "Starting" before,
//! the startup error view when the backend does not start, and the blocked view when the saved
//! network proxy could not be loaded (nothing is started then).
//!
//! Two windows, one for each of nsh's desktop backends the app is built on: GTK 4 on Linux
//! (gtk.rs, nsh-platform-linux), GPUI on macOS and Windows (gpui.rs, nsh-platform-gpui). What they
//! share is here.
use std::{
    sync::Arc,
    time::{Duration, Instant},
};

use nsh_engine::Limits;

use crate::{
    host::{Desktop, Ui},
    startup_error::StartupError,
};

mod canvas;
#[cfg(not(target_os = "linux"))]
mod gpui;
#[cfg(not(target_os = "linux"))]
mod gpui_canvas;
#[cfg(target_os = "linux")]
mod gtk;
#[cfg(target_os = "linux")]
mod gtk_canvas;

#[cfg(not(target_os = "linux"))]
pub use gpui::run;
#[cfg(target_os = "linux")]
pub use gtk::run;

pub const APP_ID: &str = "com.mistermorph";
pub const TITLE: &str = "MisterMorph";

enum State {
    Starting,
    Running,
    Failed { info: StartupError, copied: bool },
    /// The saved network proxy could not be loaded: no backend, no Console, no request.
    Blocked,
}

/// "Switch to System default and quit": it says what it will do before it acts.
#[derive(Clone, PartialEq, Eq)]
enum SwitchPrompt {
    Idle,
    Confirming,
    Failed(String),
}

const SWITCH_WARNING: &str = "MisterMorph will then connect without the saved proxy: it follows the proxy settings of its environment, or connects directly when there are none. The saved fields and the stored password are kept. The app quits; reopen it afterwards.";

/// The JS VM's limits: a 1 GB heap, 3 s a call and 600,000 nodes, above nsh's defaults for an
/// embedded app (a 256 MB heap, 2 s a call, 200,000 nodes); every other limit is nsh's default.
/// Named here so that the window sets them and Settings › Status reports them from one place
/// (`morph.vm`).
pub fn vm_limits() -> Limits {
    Limits {
        memory_bytes: 1 << 30,
        call_budget: Duration::from_secs(3),
        max_nodes: 600_000,
        ..Limits::default()
    }
}

/// Starts the backend off the main thread and tells the window how it went.
pub fn start_backend(desktop: &Arc<Desktop>) {
    let desktop = desktop.clone();
    std::thread::spawn(move || {
        let began = Instant::now();
        match desktop.supervisor.start() {
            Ok(addr) => {
                desktop.log.file_line(&format!(
                    "desktop_startup_backend_ready duration_ms={} host_start_ms={}",
                    desktop.started_at.elapsed().as_millis(),
                    began.elapsed().as_millis()
                ));
                desktop.ui(Ui::BackendReady(addr));
            }
            Err(err) => {
                desktop.log.line(&format!("failed to start desktop host: {err}"));
                desktop.ui(Ui::BackendFailed(err));
            }
        }
    });
}

/// The update check a run starts once: when the local core first reports ready, or at once when
/// the Console opened on a remote server (no local core reports ready then).
pub struct UpdateCheck {
    /// The Console opened on a remote server.
    pub remote: bool,
    /// The run was given `--config`: its file has the update settings.
    pub explicit: bool,
    checked: bool,
}

impl UpdateCheck {
    pub fn new(remote: bool, explicit: bool) -> UpdateCheck {
        UpdateCheck { remote, explicit, checked: false }
    }

    /// The window is open. On a remote server the check starts now, with the launch's settings (a
    /// `--config` file's, or the defaults).
    fn window_opened(&mut self, desktop: &Arc<Desktop>) {
        if self.remote && !self.checked {
            self.checked = true;
            crate::update::start_auto_check(desktop.auto_update(), desktop.log.clone());
        }
    }

    /// The local core answers at `addr`.
    fn backend_ready(&mut self, desktop: &Arc<Desktop>, addr: &str) {
        if self.checked {
            return;
        }
        self.checked = true;
        if self.explicit || desktop.has_local_auto_update() {
            crate::update::start_auto_check(desktop.auto_update(), desktop.log.clone());
            return;
        }
        // The config is in agent.db: read auto_update from the backend, logged in as the Console
        // is. With a Console password and no valid login yet, the read waits for the user to log
        // in.
        let addr = addr.to_owned();
        let desktop = desktop.clone();
        std::thread::spawn(move || {
            let log = desktop.log.clone();
            let read = crate::config::read_backend_auto_update(
                desktop.console_token(),
                |token| crate::config::fetch_backend_auto_update(&addr, crate::backend::DEFAULT_BASE_PATH, token),
                |refused| {
                    log.line("desktop_update auto_update_settings_waiting_for_console_login");
                    desktop.wait_console_token(refused, None)
                },
            );
            match read {
                Ok(cfg) => desktop.seed_auto_update(cfg),
                Err(err) => {
                    log.line(&format!("desktop_update auto_update_settings_unavailable error={err:?}"));
                }
            };
            crate::update::start_auto_check(desktop.auto_update(), log);
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_vm_limits_are_1_gb_3_s_a_call_and_600_000_nodes_and_nsh_defaults_otherwise() {
        let limits = vm_limits();
        let defaults = Limits::default();
        assert_eq!(limits.memory_bytes, 1 << 30);
        assert_eq!(limits.memory_bytes, 1_073_741_824);
        assert_eq!(limits.call_budget, Duration::from_secs(3));
        assert_eq!(limits.max_nodes, 600_000);
        // The rest stays nsh's: the interpreter stack above all, which must stay below the
        // engine thread's stack.
        assert_eq!(limits.stack_bytes, defaults.stack_bytes);
        assert_eq!(limits.load_budget, defaults.load_budget);
        assert_eq!(limits.max_op_values, defaults.max_op_values);
        assert_eq!(limits.max_canvas_ops, defaults.max_canvas_ops);
        // And any field a later nsh adds.
        assert_eq!(
            limits,
            Limits {
                memory_bytes: 1 << 30,
                call_budget: Duration::from_secs(3),
                max_nodes: 600_000,
                ..defaults
            }
        );
    }
}
