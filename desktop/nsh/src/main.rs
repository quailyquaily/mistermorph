//! The Mister Morph desktop app: the console in web/console-nsh, drawn by nsh's GTK backend on
//! Linux and by GPUI on macOS and Windows (src/shell), talking to the
//! bundled backend (`morph console serve`) that this process starts, owns and stops.
#![cfg_attr(all(windows, not(debug_assertions)), windows_subsystem = "windows")]

#[cfg(not(target_os = "linux"))]
mod attention;
mod backend;
mod config;
mod connection;
mod desktop_log;
mod files;
mod host;
mod http;
mod notify;
mod paste;
mod paths;
mod proxy;
mod proxy_secret;
mod redact;
mod shell;
mod speaker;
mod startup_error;
mod store;
mod update;
mod update_install;
mod voice;
mod window_state;

use std::{path::PathBuf, process::ExitCode, sync::Arc, time::Instant};

use nsh_engine::Bundle;

const BUNDLE: &str = include_str!(concat!(env!("OUT_DIR"), "/app/bundle.js"));
const SOURCE_MAP: &str = include_str!(concat!(env!("OUT_DIR"), "/app/bundle.js.map"));
const CAPABILITIES: &str = include_str!(concat!(env!("OUT_DIR"), "/app/capabilities.json"));
const NSH_APP_ID: &str = "com.mistermorph.console";
#[cfg(any(target_os = "linux", test))]
const WEBKIT_DISABLE_DMABUF_ENV: &str = "WEBKIT_DISABLE_DMABUF_RENDERER";

/// Default `WEBKIT_DISABLE_DMABUF_RENDERER` value for the Linux GTK shell when the caller did not
/// set the variable explicitly. WebKitGTK 6.0's DMA-BUF backing store can fail GBM/EGL buffer
/// presentation under GTK 4's Vulkan renderer and Wayland compositors (e.g. Hyprland), leaving
/// `<WebView>` plugin canvases blank white without emitting an error signal.
#[cfg(any(target_os = "linux", test))]
fn linux_webkit_dmabuf_default(inherited: Option<&std::ffi::OsStr>) -> Option<&'static str> {
    if inherited.is_none() { Some("1") } else { None }
}

mod embedded {
    include!(concat!(env!("OUT_DIR"), "/app/assets.rs"));
}

fn main() -> ExitCode {
    // The network proxy first, before any thread starts: the inherited environment is kept as a
    // snapshot, the saved setting is loaded, and this process's proxy variables are set for it,
    // once. Every request the app makes afterwards (the update check, the backend download, the
    // Console) follows them; every backend environment is built from the snapshot.
    let launch = Arc::new(proxy::Launch::from_system());
    // SAFETY: nothing has started a thread that reads the environment yet.
    unsafe {
        launch.apply_process_env();
        #[cfg(target_os = "linux")]
        if let Some(val) = linux_webkit_dmabuf_default(std::env::var_os(WEBKIT_DISABLE_DMABUF_ENV).as_deref()) {
            std::env::set_var(WEBKIT_DISABLE_DMABUF_ENV, val);
        }
    }

    env_logger::Builder::from_env(env_logger::Env::default().default_filter_or("warn")).init();
    let started_at = Instant::now();
    let args: Vec<String> = std::env::args().skip(1).collect();
    let (config_path, explicit) = config::resolve_config_path(&args);
    config::print_config_path(config_path.as_deref(), explicit);
    let local_auto_update = config::load_local_auto_update(paths::auto_update_file().as_deref());
    let auto_update = match local_auto_update {
        Some(local) => Ok(local),
        None => config::load_auto_update(config_path.as_deref()),
    };

    if config::has_check_update_arg(&args) {
        if let Some(blocked) = launch.blocked() {
            // No request while the saved proxy cannot be loaded.
            eprintln!("check update failed: {} {}", blocked.message(), blocked.advice());
            return ExitCode::FAILURE;
        }
        return check_update_command(auto_update);
    }
    // Previews, for debugging a page: `--route <path>` opens the Console there, and
    // `--startup-error <kind>` shows the startup error view without starting the backend.
    let route = config::extract_route(&args);
    let preview_error = match config::extract_startup_error(&args) {
        Some(kind) => match startup_error::StartupError::preview_detail(&kind) {
            Some(detail) => Some(detail),
            None => {
                eprintln!("unknown --startup-error kind {kind:?}; one of: {}", startup_error::PREVIEW_KINDS.join(", "));
                return ExitCode::FAILURE;
            }
        },
        None => None,
    };
    let auto_update = auto_update.unwrap_or_else(|err| {
        eprintln!("warning: load desktop config failed: {err}");
        config::AutoUpdate::default()
    });

    let bundle = match Bundle::source(BUNDLE.to_owned())
        .with_source_map(SOURCE_MAP)
        .with_app_id(Some(NSH_APP_ID))
        // Embedding apps grant what they pass here: without it the app would be unrestricted.
        .with_capabilities_json(Some(CAPABILITIES))
    {
        Ok(bundle) => bundle,
        Err(err) => {
            eprintln!("the embedded app's capabilities are invalid: {err}");
            return ExitCode::FAILURE;
        }
    };

    let log = Arc::new(desktop_log::DesktopLog::open(launch.redactor()));
    log.line(&launch.log_line());
    // What an earlier "Restart to update" left beside the app: the old app, a half-written file.
    {
        let log = log.clone();
        std::thread::spawn(move || {
            let removed = update_install::clean_leftovers(&update_install::Package::running());
            if removed > 0 {
                log.line(&format!("desktop_update removed {removed} leftover(s) of an earlier install"));
            }
        });
    }
    // Only a config named with --config is passed on: without it the backend keeps the config in
    // agent.db.
    let backend_config = if explicit { config_path.clone() } else { None };
    let supervisor =
        backend::Supervisor::spawn(backend::BackendConfig::new(backend_config).with_env(launch.backend_env()), log.clone());
    let (ui_tx, ui_rx) = futures::channel::mpsc::unbounded();
    let desktop =
        Arc::new(host::Desktop::new(log.clone(), started_at, config_path, auto_update, supervisor, launch.clone(), ui_tx));
    // The backend starts while the window opens; not at all while the saved proxy blocks the
    // start (the window shows why, src/shell), nor when the Console chose a remote server on its
    // login page: the window then opens the Console on that server at once, and the local core
    // starts only when the user goes back to it (`morph.desktop.useLocal`). Nor on a first
    // launch (src/connection.rs): the window opens the Console on the choice between the local
    // core and a remote server, and the local core starts only once it is chosen.
    let blocked = launch.blocked().is_some();
    let remote = !blocked && desktop.remote_server().is_some();
    // `--route /connection-choice` is a first launch: the choice works as it would then (and
    // what is chosen is saved).
    let choose_route = route.as_deref().is_some_and(|route| route.split(['?', '#']).next() == Some(host::CONNECTION_CHOICE_LOCATION));
    let choosing = choose_route || connection::needs_choice(
        blocked,
        remote,
        desktop.connection_choice().is_some(),
        connection::local_installed(
            desktop.config_path.as_deref(),
            &paths::default_config_path(),
            std::env::var(connection::STATE_DIR_ENV).ok().as_deref(),
        ),
    );
    if let Some(route) = route.filter(|_| !choose_route) {
        desktop.log.line(&format!("desktop_window opens on {route} (--route)"));
        desktop.open_at(route);
    }
    if let Some(detail) = preview_error {
        desktop.log.line("desktop_window shows the startup error view (--startup-error); the backend is not started");
        desktop.ui(host::Ui::BackendFailed(detail.to_owned()));
    } else if !blocked {
        if choosing {
            desktop.ask_connection_choice();
            desktop.ui(host::Ui::OpenChoice);
        } else if remote {
            desktop.ui(host::Ui::OpenRemote);
        } else {
            shell::start_backend(&desktop);
        }
    }
    let assets = extract_assets(&log);
    let stopper = desktop.clone();
    let ok = shell::run(desktop, bundle, assets, ui_rx, shell::UpdateCheck::new(remote, explicit));
    // Quitting on GPUI stopped them already; this covers GTK, and a run that ended another way.
    stopper.voice.shutdown();
    stopper.speaker.shutdown();
    stopper.supervisor.stop();
    if ok { ExitCode::SUCCESS } else { ExitCode::FAILURE }
}

/// `--check-update`: checks once, prints the result as JSON and exits.
fn check_update_command(cfg: Result<config::AutoUpdate, String>) -> ExitCode {
    match cfg.and_then(|cfg| update::check(&update::Options::desktop(&cfg))) {
        Ok(result) => {
            println!("{}", serde_json::to_string_pretty(&result).unwrap_or_default());
            ExitCode::SUCCESS
        }
        Err(err) => {
            eprintln!("check update failed: {err}");
            ExitCode::FAILURE
        }
    }
}

/// Writes the bundle's assets (fonts, icons) to the cache once per build: nsh reads them from disk.
fn extract_assets(log: &desktop_log::DesktopLog) -> Option<PathBuf> {
    use sha2::{Digest, Sha256};
    if embedded::ASSETS.is_empty() {
        return None;
    }
    let mut hasher = Sha256::new();
    for (path, bytes) in embedded::ASSETS {
        hasher.update(path.as_bytes());
        hasher.update((bytes.len() as u64).to_le_bytes());
        hasher.update(bytes);
    }
    let hash = hex::encode(hasher.finalize());
    let root = paths::cache_root().unwrap_or_else(|| std::env::temp_dir().join("mistermorph-desktop"));
    let dir = root.join("nsh-assets").join(&hash[..16]);
    let marker = dir.join(".complete");
    if marker.exists() {
        return Some(dir);
    }
    let written = (|| -> std::io::Result<()> {
        for (path, bytes) in embedded::ASSETS {
            let file = dir.join(path);
            if let Some(parent) = file.parent() {
                std::fs::create_dir_all(parent)?;
            }
            std::fs::write(file, bytes)?;
        }
        std::fs::write(&marker, b"")
    })();
    match written {
        Ok(()) => Some(dir),
        Err(err) => {
            log.line(&format!("desktop_window cannot write the app's assets to {}: {err}", dir.display()));
            None
        }
    }
}

#[cfg(test)]
mod tests {
    use std::ffi::OsStr;

    use super::{WEBKIT_DISABLE_DMABUF_ENV, linux_webkit_dmabuf_default};

    #[test]
    fn linux_webkit_disables_dmabuf_unless_caller_set_it() {
        assert_eq!(WEBKIT_DISABLE_DMABUF_ENV, "WEBKIT_DISABLE_DMABUF_RENDERER");
        assert_eq!(linux_webkit_dmabuf_default(None), Some("1"));
        assert_eq!(linux_webkit_dmabuf_default(Some(OsStr::new("0"))), None);
        assert_eq!(linux_webkit_dmabuf_default(Some(OsStr::new("1"))), None);
        assert_eq!(linux_webkit_dmabuf_default(Some(OsStr::new(""))), None);
    }
}
