//! The Mister Morph desktop app: the console in web/console-nsh, drawn by GPUI, talking to the
//! bundled backend (`morph console serve`) that this process starts, owns and stops.
#![cfg_attr(all(windows, not(debug_assertions)), windows_subsystem = "windows")]

mod attention;
mod backend;
mod canvas_window;
mod config;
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

use std::{
    path::PathBuf,
    process::ExitCode,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    time::Instant,
};

use futures::StreamExt;
use nsh_platform_gpui::{Bundle, set_ui_sets};

const BUNDLE: &str = include_str!(concat!(env!("OUT_DIR"), "/app/bundle.js"));
const SOURCE_MAP: &str = include_str!(concat!(env!("OUT_DIR"), "/app/bundle.js.map"));
const CAPABILITIES: &str = include_str!(concat!(env!("OUT_DIR"), "/app/capabilities.json"));
const NSH_APP_ID: &str = "com.mistermorph.console";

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
    unsafe { launch.apply_process_env() };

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
    let (ui_tx, mut ui_rx) = futures::channel::mpsc::unbounded();
    let desktop =
        Arc::new(host::Desktop::new(log.clone(), started_at, config_path, auto_update, supervisor, launch.clone(), ui_tx));
    // The backend starts while the window opens; not at all while the saved proxy blocks the
    // start (the window shows why, src/shell.rs), nor when the Console chose a remote server on its
    // login page: the window then opens the Console on that server at once, and the local core
    // starts only when the user goes back to it (`morph.desktop.useLocal`).
    let remote = launch.blocked().is_none() && desktop.remote_server().is_some();
    if launch.blocked().is_none() {
        if remote {
            desktop.ui(host::Ui::OpenRemote);
        } else {
            shell::start_backend(&desktop);
        }
    }
    let assets = extract_assets(&log);
    // nsh-extra: the Console's bundle imports its Speech (Cargo.toml).
    set_ui_sets(vec![nsh_base::registry(), nsh_extra::registry()]);
    nsh_platform_gpui::set_paste_gate(paste::goes_in_at_once);

    let ok = Arc::new(AtomicBool::new(true));
    let result = ok.clone();
    let stopper = desktop.clone();
    gpui_platform::application().run(move |cx| {
        let quitting = desktop.clone();
        cx.on_app_quit(move |_| {
            quitting.canvas.close_all();
            quitting.voice.shutdown();
            quitting.speaker.shutdown();
            quitting.supervisor.stop();
            async {}
        })
        .detach();
        let opening = shell::open(cx, desktop.clone(), bundle, assets);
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
            // On a remote server no local core reports ready: the update check starts now, with the
            // launch's settings (a `--config` file's, or the defaults).
            let mut checked = remote;
            if remote {
                update::start_auto_check(desktop.auto_update(), desktop.log.clone());
            }
            while let Some(command) = ui_rx.next().await {
                if let host::Ui::BackendReady(addr) = &command {
                    if !checked {
                        checked = true;
                        if explicit || desktop.has_local_auto_update() {
                            update::start_auto_check(desktop.auto_update(), desktop.log.clone());
                        } else {
                            // The config is in agent.db: read auto_update from the backend, logged
                            // in as the Console is. With a Console password and no valid login yet,
                            // the read waits for the user to log in.
                            let addr = addr.clone();
                            let desktop = desktop.clone();
                            std::thread::spawn(move || {
                                let log = desktop.log.clone();
                                let read = config::read_backend_auto_update(
                                    desktop.console_token(),
                                    |token| config::fetch_backend_auto_update(&addr, backend::DEFAULT_BASE_PATH, token),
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
                                update::start_auto_check(desktop.auto_update(), log);
                            });
                        }
                    }
                }
                if handle.update(cx, |shell, window, cx| shell.command(command, window, cx)).is_err() {
                    break;
                }
            }
        })
        .detach();
        cx.activate(true);
    });
    // Quitting stopped them already; this covers a run that ended another way.
    stopper.canvas.close_all();
    stopper.voice.shutdown();
    stopper.speaker.shutdown();
    stopper.supervisor.stop();
    if result.load(Ordering::SeqCst) { ExitCode::SUCCESS } else { ExitCode::FAILURE }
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
