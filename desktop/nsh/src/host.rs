//! The desktop side of the app's `morph.*` host contract (web/console-nsh/lib/platform.ts; the
//! browser's side is web/console-nsh/host.js). Handlers run on the engine thread: they answer at
//! once, or hand the call to a thread of their own or to the window's main thread (`Ui`).
use std::{
    collections::BTreeMap,
    path::PathBuf,
    sync::{
        Arc, Condvar, Mutex,
        atomic::{AtomicBool, Ordering},
    },
    time::{Duration, Instant},
};

use futures::channel::mpsc::UnboundedSender;
use nsh_engine::{
    HostCall, HostChannel, HostReply, Limits,
    perf::{MemorySample, PerfMonitor},
};
use serde_json::{Value, json};

use crate::{
    backend::Supervisor,
    config::AutoUpdate,
    desktop_log::DesktopLog,
    files::{Registry, SaveRequest, UploadRequest},
    store::{AppState, KvStore},
};

/// What the host features the app may use (`hasFeature`). `voiceRecord`: the microphone records
/// for the agent to transcribe (src/voice.rs), as the browser's does. `networkProxy`: the app's
/// own network proxy setting (src/proxy.rs). `fileDrop`: files and directories dragged in from the
/// file manager are looked at here (`morph.file.drop`). `filePaste`: so are the local files a paste
/// names (`morph.file.paste`, src/paste.rs). `pasteIntent`: a directory among them is told when it is
/// asked for, and the window can hold a paste's text and put it in later (nsh-platform-gpui's
/// `insertText` and `set_paste_gate`). `vmStats`: Settings › Status shows the app's JS VM, its limits
/// and what it holds (`morph.vm`). `installUpdate`: the app installs a downloaded update itself and
/// starts it (`morph.desktop.installUpdate`, src/update_install.rs), when a check said it can.
/// `windowAttention`: the native window can answer whether it is shown and focused right now.
/// `voiceLevel` and `audioPlay`: what a voice conversation needs. A recording that asks for it
/// says how loud the microphone is (`morph.voice.level`, src/voice.rs), and the app plays the
/// replies' sound on the system's player (`morph.audio.play`, src/speaker.rs). Both are named
/// wherever the app runs, as `voiceRecord` is: without a recorder program the microphone says so
/// when it is asked for (`morph.voice.support`). `remoteServer`: the login page may choose a
/// remote console server instead of the local core; the app then opens on it without starting the
/// local core, and `morph.desktop.useLocal` goes back (`Desktop::remote_server`). `externalCanvas`
/// (Linux only): plugin canvases open in the standalone `morph-webview` companion window driven
/// over `morph.canvas.*` so `MrMorph` stays free of GTK/WebKit dependencies.
pub const FEATURES: &[&str] = &[
    "notifications",
    "pickDirectory",
    "checkUpdate",
    "restart",
    "quit",
    "saveFile",
    "pickFile",
    "voiceRecord",
    "networkProxy",
    "fileDrop",
    "filePaste",
    "pasteIntent",
    "vmStats",
    "installUpdate",
    "desktopAutoUpdate",
    "windowAttention",
    "voiceLevel",
    "voicePitch",
    "audioPlay",
    "remoteServer",
    #[cfg(target_os = "linux")]
    "externalCanvas",
];

/// The saved value that names the remote console server the Console talks to instead of the
/// local core (`SERVER_KEY` in web/console-nsh/lib/mobileHost.ts, which the phone app uses too).
pub const REMOTE_SERVER_KEY: &str = "mistermorph_console_server_v1";

/// Work for the main thread, where the window and GPUI's dialogs are.
pub enum Ui {
    Title(String),
    Quit,
    /// An update is in the app's place: start it and quit.
    Relaunch(crate::update_install::Relaunch),
    Restart,
    Activate,
    WindowAttention(HostReply),
    PickFiles { multiple: bool, accept: String, reply: HostReply },
    PickDirectory { reply: HostReply },
    Save { name: String, bytes: Vec<u8>, reply: HostReply },
    BackendReady(String),
    BackendFailed(String),
    /// The Console opens on the remote server it saved, without the local core.
    OpenRemote,
    /// Back to the local core from a run that opened on a remote server: start it, then open the
    /// Console on it again.
    UseLocal,
    /// Installs a performance monitor in the app's engine (`true`) or takes it out: Settings ›
    /// Runtime watches the VM only while it is open, as a monitor wakes the engine every second.
    VmWatch(bool),
}

/// What the shell shares between the window and the host's handlers.
pub struct Desktop {
    pub log: Arc<DesktopLog>,
    pub started_at: Instant,
    pub config_path: Option<PathBuf>,
    auto_update: Mutex<AutoUpdate>,
    auto_update_local: AtomicBool,
    auto_update_file: Mutex<Option<PathBuf>>,
    pub supervisor: Supervisor,
    /// The network proxy this run launched with, and its saved setting.
    pub proxy: Arc<crate::proxy::Launch>,
    pub ui: UnboundedSender<Ui>,
    origin: Mutex<String>,
    kv: Mutex<KvStore>,
    /// Notified when a value of `kv` changes (the Console's login, see `wait_console_token`).
    kv_changed: Condvar,
    session: Mutex<BTreeMap<String, String>>,
    app_state: Mutex<AppState>,
    files: Mutex<Registry>,
    pub voice: crate::voice::Recorder,
    pub speaker: Arc<crate::speaker::Speaker>,
    pub canvas: Arc<crate::canvas_window::CanvasManager>,
    ready: AtomicBool,
    /// The monitor installed in the app's engine while Settings › Status watches it.
    vm: Mutex<Option<Arc<PerfMonitor>>>,
    /// The package the last update check found installable: what `morph.desktop.installUpdate`
    /// installs. It is this process's own finding; nothing the Console sends names a file.
    update: Mutex<Option<crate::update::Verified>>,
    /// An install is running: a second press does not start another.
    installing: AtomicBool,
}

fn lock<T>(m: &Mutex<T>) -> std::sync::MutexGuard<'_, T> {
    m.lock().unwrap_or_else(|e| e.into_inner())
}

impl Desktop {
    pub fn new(
        log: Arc<DesktopLog>,
        started_at: Instant,
        config_path: Option<PathBuf>,
        auto_update: AutoUpdate,
        supervisor: Supervisor,
        proxy: Arc<crate::proxy::Launch>,
        ui: UnboundedSender<Ui>,
    ) -> Desktop {
        let local_file = crate::paths::auto_update_file();
        let local_cfg = crate::config::load_local_auto_update(local_file.as_deref());
        let has_local = local_cfg.is_some();
        let desktop = Desktop::with_stores(
            log,
            started_at,
            config_path,
            local_cfg.unwrap_or(auto_update),
            supervisor,
            proxy,
            ui,
            KvStore::load(crate::paths::kv_file()),
            AppState::load(crate::paths::app_state_file().as_deref()),
        );
        desktop.set_auto_update_file(local_file, has_local);
        desktop
    }

    fn with_stores(
        log: Arc<DesktopLog>,
        started_at: Instant,
        config_path: Option<PathBuf>,
        auto_update: AutoUpdate,
        supervisor: Supervisor,
        proxy: Arc<crate::proxy::Launch>,
        ui: UnboundedSender<Ui>,
        kv: KvStore,
        app_state: AppState,
    ) -> Desktop {
        let canvas = Arc::new(crate::canvas_window::CanvasManager::new(log.clone(), proxy.inherited_env()));
        Self::with_stores_and_canvas(
            log,
            started_at,
            config_path,
            auto_update,
            supervisor,
            proxy,
            ui,
            kv,
            app_state,
            canvas,
        )
    }

    fn with_stores_and_canvas(
        log: Arc<DesktopLog>,
        started_at: Instant,
        config_path: Option<PathBuf>,
        auto_update: AutoUpdate,
        supervisor: Supervisor,
        proxy: Arc<crate::proxy::Launch>,
        ui: UnboundedSender<Ui>,
        kv: KvStore,
        app_state: AppState,
        canvas: Arc<crate::canvas_window::CanvasManager>,
    ) -> Desktop {
        Desktop {
            log,
            started_at,
            config_path,
            auto_update: Mutex::new(auto_update),
            auto_update_local: AtomicBool::new(false),
            auto_update_file: Mutex::new(None),
            supervisor,
            proxy,
            ui,
            origin: Mutex::new(String::new()),
            kv: Mutex::new(kv),
            kv_changed: Condvar::new(),
            session: Mutex::new(BTreeMap::new()),
            app_state: Mutex::new(app_state),
            files: Mutex::new(Registry::default()),
            voice: crate::voice::Recorder::new(crate::voice::Recorder::default_parent()),
            speaker: Arc::new(crate::speaker::Speaker::new(crate::voice::Recorder::default_parent())),
            canvas,
            ready: AtomicBool::new(false),
            vm: Mutex::new(None),
            update: Mutex::new(None),
            installing: AtomicBool::new(false),
        }
    }

    pub fn origin(&self) -> String {
        lock(&self.origin).clone()
    }

    pub fn set_origin(&self, origin: String) {
        *lock(&self.origin) = origin;
    }

    pub fn set_auto_update_file(&self, path: Option<PathBuf>, has_local: bool) {
        *lock(&self.auto_update_file) = path;
        self.auto_update_local.store(has_local, Ordering::SeqCst);
    }

    pub fn auto_update(&self) -> AutoUpdate {
        lock(&self.auto_update).clone()
    }

    pub fn has_local_auto_update(&self) -> bool {
        self.auto_update_local.load(Ordering::SeqCst)
    }

    pub fn seed_auto_update(&self, cfg: AutoUpdate) {
        if !self.has_local_auto_update() {
            *lock(&self.auto_update) = cfg;
        }
    }

    /// Resolves the desktop shell's `auto_update` preference: the shell's own `auto-update.json`
    /// comes first (whether connected to the local core or a remote server), falling back to the
    /// local backend or `--config` YAML before a local preference is saved.
    pub fn resolve_auto_update(&self) -> AutoUpdate {
        if let Some(path) = lock(&self.auto_update_file).clone()
            && let Some(cfg) = crate::config::load_local_auto_update(Some(&path))
        {
            *lock(&self.auto_update) = cfg.clone();
            self.auto_update_local.store(true, Ordering::SeqCst);
            return cfg;
        }
        if self.has_local_auto_update() {
            return self.auto_update();
        }
        let addr = self.origin().trim_start_matches("http://").to_owned();
        if !addr.is_empty()
            && let Ok(cfg) = crate::config::fetch_backend_auto_update(
                &addr,
                crate::backend::DEFAULT_BASE_PATH,
                self.console_token().as_deref(),
            )
        {
            return cfg;
        }
        if let Some(path) = self.config_path.as_deref()
            && let Ok(cfg) = crate::config::load_auto_update(Some(path))
        {
            return cfg;
        }
        self.auto_update()
    }

    /// Saves the desktop shell's local `auto_update` preference (`auto-update.json`).
    pub fn save_auto_update(&self, enabled: Option<bool>, channel: Option<&str>) -> Result<AutoUpdate, String> {
        let mut next = self.resolve_auto_update();
        if let Some(enabled) = enabled {
            next.enabled = enabled;
        }
        if let Some(channel) = channel {
            let trimmed = channel.trim();
            next.channel = if trimmed.is_empty() {
                String::new()
            } else {
                crate::update::normalize_channel(trimmed)?
            };
        }
        if let Some(path) = lock(&self.auto_update_file).clone() {
            crate::config::save_local_auto_update(Some(&path), &next)?;
        }
        *lock(&self.auto_update) = next.clone();
        self.auto_update_local.store(true, Ordering::SeqCst);
        Ok(next)
    }

    /// The monitor the app's engine records into now (`None`: none, as after a restart).
    pub fn set_vm_monitor(&self, monitor: Option<Arc<PerfMonitor>>) {
        *lock(&self.vm) = monitor;
    }

    /// What `morph.vm` answers: the VM's limits and its last memory sample.
    pub fn vm_report(&self) -> Value {
        let memory = lock(&self.vm).as_ref().and_then(|m| m.snapshot().memory);
        vm_report(&crate::shell::vm_limits(), memory)
    }

    pub fn ui(&self, command: Ui) {
        let _ = self.ui.unbounded_send(command);
    }

    pub fn register_file(&self, picked: crate::files::Picked) -> Value {
        let id = lock(&self.files).add(picked.clone());
        picked.to_json(&id)
    }

    fn register_pasted(&self, picked: crate::files::Picked) -> String {
        lock(&self.files).add_pasted(picked)
    }

    /// The file held under `id`, for its upload. One a paste named is looked at again first.
    fn file_for_upload(&self, id: &str) -> Result<crate::files::Picked, String> {
        let (picked, pasted) = {
            let files = lock(&self.files);
            (files.get(id).ok_or("the file is gone")?, files.is_pasted(id))
        };
        if pasted { crate::paste::recheck(&picked.path) } else { Ok(picked) }
    }

    /// The app's boot data (`Boot` in platform.ts).
    pub fn boot(&self) -> Value {
        json!({
            "runtime": "desktop",
            "origin": self.origin(),
            "basePath": crate::backend::DEFAULT_BASE_PATH,
            "location": lock(&self.app_state).location.clone(),
            "kv": lock(&self.kv).values().clone(),
            "session": lock(&self.session).clone(),
            "languages": languages(sys_locale::get_locales()),
            "desktopVersion": crate::update::DESKTOP_VERSION,
            "features": FEATURES,
        })
    }

    fn set_value(&self, area: &str, key: &str, value: Option<String>) -> Result<(), String> {
        if area == "session" {
            let mut session = lock(&self.session);
            match value {
                Some(v) => session.insert(key.to_owned(), v),
                None => session.remove(key),
            };
            return Ok(());
        }
        let saved = lock(&self.kv).set(key, value);
        self.kv_changed.notify_all();
        saved
    }

    /// The remote console server the Console chose on its login page instead of the local core, as
    /// it saved it; none on the local core.
    pub fn remote_server(&self) -> Option<String> {
        lock(&self.kv).values().get(REMOTE_SERVER_KEY).map(|v| v.trim().to_owned()).filter(|v| !v.is_empty())
    }

    /// The Console's session token, saved in the local store when the user logs in.
    pub fn console_token(&self) -> Option<String> {
        crate::config::console_token(lock(&self.kv).values().get(crate::config::CONSOLE_AUTH_KEY).map(String::as_str))
    }

    /// Waits until the Console holds a session token other than `refused` (a login after the
    /// backend refused that one) and returns it; none once `limit` passes without one.
    pub fn wait_console_token(&self, refused: Option<&str>, limit: Option<Duration>) -> Option<String> {
        let deadline = limit.map(|limit| Instant::now() + limit);
        let mut kv = lock(&self.kv);
        loop {
            let token = crate::config::console_token(kv.values().get(crate::config::CONSOLE_AUTH_KEY).map(String::as_str));
            if token.is_some() && token.as_deref() != refused {
                return token;
            }
            let wait = match deadline {
                Some(deadline) => match deadline.checked_duration_since(Instant::now()) {
                    Some(left) if !left.is_zero() => left,
                    _ => return None,
                },
                None => Duration::from_secs(60),
            };
            kv = match self.kv_changed.wait_timeout(kv, wait) {
                Ok((guard, _)) => guard,
                Err(poisoned) => poisoned.into_inner().0,
            };
        }
    }

    fn remember_location(&self, url: &str) {
        let location = crate::store::normalize_location(url);
        let mut state = lock(&self.app_state);
        if state.location == location {
            return;
        }
        state.location = location;
        if let Err(err) = state.save(crate::paths::app_state_file().as_deref()) {
            self.log.line(&format!("desktop_window save location failed: {err}"));
        }
    }

    /// `morph.desktop.installUpdate`: installs the package the last check found installable.
    /// On success the main thread starts the new app and quits.
    fn install_update(&self) -> Result<Value, String> {
        if self.installing.swap(true, Ordering::SeqCst) {
            return Err("an update is already being installed".to_owned());
        }
        let result = self.run_install();
        self.installing.store(false, Ordering::SeqCst);
        result
    }

    fn run_install(&self) -> Result<Value, String> {
        use crate::update_install::{Package, SystemCodeSign, install};
        let Some(update) = lock(&self.update).clone() else {
            return Err("no downloaded update to install: check for updates first".to_owned());
        };
        let package = Package::running();
        self.log.line(&format!("desktop_update install version={:?} file={:?}", update.version, update.path.display().to_string()));
        match install(&package, &update, &SystemCodeSign, || self.supervisor.stop()) {
            Ok(relaunch) => {
                self.log.line(&format!("desktop_update installed version={:?}; starting it", update.version));
                // Once is enough: the file is in place.
                *lock(&self.update) = None;
                self.ui(Ui::Relaunch(relaunch));
                Ok(json!({ "ok": true, "version": update.version }))
            }
            Err(err) => {
                self.log.line(&format!(
                    "desktop_update install_failed backend_stopped={} error={:?}",
                    err.backend_stopped,
                    crate::desktop_log::compact(&err.message, 1000)
                ));
                // Nothing was replaced; the backend, when it was stopped for the swap, comes back.
                if err.backend_stopped {
                    self.ui(Ui::Restart);
                }
                Err(err.message)
            }
        }
    }

    fn frontend_ready(&self) {
        if self.ready.swap(true, Ordering::SeqCst) {
            return;
        }
        self.log.file_line(&format!(
            "desktop_startup_frontend_ready duration_ms={}",
            self.started_at.elapsed().as_millis()
        ));
    }
}

/// The user's languages, best first, as browsers write them (`en-US`); `en` without any.
pub fn languages(locales: impl Iterator<Item = String>) -> Vec<String> {
    let mut out: Vec<String> = Vec::new();
    for locale in locales {
        // POSIX locales: `en_US.UTF-8`, `de_DE@euro`.
        let tag = locale.split(['.', '@']).next().unwrap_or("").replace('_', "-");
        let tag = tag.trim();
        if tag.is_empty() || tag == "C" || tag == "POSIX" || out.iter().any(|t| t == tag) {
            continue;
        }
        out.push(tag.to_owned());
    }
    if out.is_empty() {
        out.push("en".to_owned());
    }
    out
}

fn text(data: &Value, key: &str) -> String {
    data.get(key).and_then(Value::as_str).unwrap_or("").to_owned()
}

/// The JS VM's limits and what it holds (`VmStats` in platform.ts). A limit the VM does not have
/// is null. `usage` is null until the engine sampled the heap, after its first idle collection
/// once a monitor was installed: the sample is that collection's, not this moment's.
fn vm_report(limits: &Limits, memory: Option<MemorySample>) -> Value {
    let call_ms = Some(limits.call_budget).filter(|b| *b != Duration::MAX).and_then(|b| u64::try_from(b.as_millis()).ok());
    json!({
        "limits": {
            "memoryBytes": (limits.memory_bytes != 0).then_some(limits.memory_bytes),
            "callBudgetMs": call_ms,
            "maxNodes": (limits.max_nodes != usize::MAX).then_some(limits.max_nodes),
        },
        "usage": memory.map(|m| json!({
            "jsHeapBytes": m.js_heap,
            "jsObjects": m.js_objects,
            "nodes": m.nodes,
            "nodeIds": m.node_ids,
        })),
    })
}

/// Answers on a thread of its own: for work that waits (the network, the disk).
fn on_thread(call: HostCall, work: impl FnOnce(Value) -> Result<Value, String> + Send + 'static) {
    let mut call = call;
    let data = call.take_data();
    let Some(reply) = call.into_reply() else {
        return;
    };
    std::thread::spawn(move || reply.reply(work(data)));
}

/// Registers the `morph.*` handlers on the view's channel.
pub fn install(host: &HostChannel, desktop: &Arc<Desktop>) {
    let d = desktop.clone();
    host.handle("morph.boot", move |call| call.resolve(d.boot()));

    let d = desktop.clone();
    host.handle("morph.kv.set", move |call| {
        let data = call.data();
        let key = text(data, "key");
        if key.is_empty() {
            return call.reject("morph.kv.set: no key");
        }
        let value = data.get("value").and_then(Value::as_str).map(str::to_owned);
        match d.set_value(&text(data, "area"), &key, value) {
            Ok(()) => call.resolve(Value::Null),
            Err(err) => {
                d.log.line(&format!("desktop_window save value failed: {err}"));
                call.reject(err)
            }
        }
    });

    let d = desktop.clone();
    host.handle("morph.history", move |call| {
        d.remember_location(&text(call.data(), "url"));
        call.resolve(Value::Null);
    });

    let d = desktop.clone();
    host.handle("morph.title", move |call| {
        d.ui(Ui::Title(text(call.data(), "title")));
        call.resolve(Value::Null);
    });

    let d = desktop.clone();
    host.handle("morph.visibility.get", move |call| {
        if let Some(reply) = call.into_reply() {
            d.ui(Ui::WindowAttention(reply));
        }
    });

    // The page language matters to a browser (screen readers, translation); the window has none.
    host.handle("morph.language", |call| call.resolve(Value::Null));

    // No desktop notification service asks an app permission: a request answers what state does.
    // The log gets the service going missing (and coming back) once, not on every question.
    let unavailable = Arc::new(AtomicBool::new(false));
    for name in ["morph.notify.state", "morph.notify.request"] {
        let log = desktop.log.clone();
        let unavailable = unavailable.clone();
        host.handle(name, move |call| {
            let Some(reply) = call.into_reply() else {
                return;
            };
            let log = log.clone();
            let unavailable = unavailable.clone();
            crate::notify::permission(move |state, error| {
                let missing = error.is_some();
                if unavailable.swap(missing, Ordering::Relaxed) != missing {
                    match error {
                        Some(err) => log.line(&format!("desktop_window notification service unavailable: {err}")),
                        None => log.line("desktop_window notification service available"),
                    }
                }
                reply.resolve(json!(state));
            });
        });
    }

    let d = desktop.clone();
    let channel = host.clone();
    host.handle("morph.notify.show", move |mut call| {
        let data = call.take_data();
        let Some(reply) = call.into_reply() else {
            return;
        };
        let id = text(&data, "id");
        let channel = channel.clone();
        let pressed = d.clone();
        let log = d.log.clone();
        crate::notify::show(
            id,
            text(&data, "title"),
            text(&data, "body"),
            move |id| {
                pressed.ui(Ui::Activate);
                let _ = channel.send("morph.notify.press", json!({ "id": id }));
            },
            move |shown| match shown {
                Ok(()) => reply.resolve(json!(true)),
                Err(err) => {
                    log.line(&format!("desktop_window notification failed: {err}"));
                    reply.reject(format!("could not show the notification: {err}"))
                }
            },
        );
    });

    let d = desktop.clone();
    host.handle("morph.file.pick", move |mut call| {
        let data = call.take_data();
        if let Some(reply) = call.into_reply() {
            d.ui(Ui::PickFiles {
                multiple: data.get("multiple").and_then(Value::as_bool).unwrap_or(false),
                accept: text(&data, "accept"),
                reply,
            });
        }
    });

    // What was dropped on a view of the app (nsh's `onFileDrop` gives the `file:` URLs): the disk
    // is read on a thread of its own. The files get ids as picked ones do; a directory stays a path.
    let d = desktop.clone();
    host.handle("morph.file.drop", move |call| {
        let d = d.clone();
        on_thread(call, move |data| {
            let uris: Vec<String> = data
                .get("uris")
                .and_then(Value::as_array)
                .map(|list| list.iter().filter_map(Value::as_str).map(str::to_owned).collect())
                .unwrap_or_default();
            let dropped = crate::files::classify_drop(&uris);
            if let crate::files::Dropped::Rejected { reason, names } = &dropped {
                d.log.line(&format!("desktop_window drop refused: {reason} ({} of {})", names.len(), uris.len()));
            }
            Ok(crate::files::drop_answer(dropped, |file| d.register_file(file)))
        });
    });

    // The local files a paste names, on a thread of its own as well. A paste that names none is
    // text: nothing is said or logged of it.
    let d = desktop.clone();
    host.handle("morph.file.paste", move |call| {
        let d = d.clone();
        on_thread(call, move |data| {
            let entries: Vec<String> = serde_json::from_value(data.get("entries").cloned().unwrap_or_default()).unwrap_or_default();
            let directories = data.get("directories").and_then(Value::as_bool).unwrap_or(false);
            Ok(crate::paste::answer(crate::paste::named(&entries, directories), |file| d.register_pasted(file)))
        });
    });

    let d = desktop.clone();
    let channel = host.clone();
    host.handle("morph.file.upload", move |call| {
        let d = d.clone();
        let channel = channel.clone();
        on_thread(call, move |data| {
            let request: UploadRequest = serde_json::from_value(data).map_err(|e| e.to_string())?;
            let picked = d.file_for_upload(&request.id)?;
            let id = request.id.clone();
            crate::files::upload(&picked, &request, &d.origin(), move |loaded, total| {
                let _ = channel.send("morph.file.progress", json!({ "id": id, "loaded": loaded, "total": total }));
            })
            .inspect_err(|err| d.log.line(&format!("desktop_window upload failed: {err}")))
        });
    });

    let d = desktop.clone();
    host.handle("morph.file.release", move |call| {
        let id = text(call.data(), "id");
        let released = {
            let mut files = lock(&d.files);
            let picked = files.get(&id);
            files.release(&id);
            picked
        };
        if let Some(picked) = released {
            d.voice.forget(&picked.path);
        }
        call.resolve(Value::Null);
    });

    // Voice input: the recorder answers from its own thread (src/voice.rs).
    host.handle("morph.voice.support", |call| call.resolve(json!(crate::voice::support())));

    // A voice conversation asks for the microphone's level (`level: true`): the recording's meter
    // sends it from its own thread, about ten times a second, until the recording ends.
    let d = desktop.clone();
    let channel = host.clone();
    // A page that draws a voice's pitch asks for it too (`pitch: true`): the level then comes about
    // twenty times a second, with the pitch of the voice in it.
    host.handle("morph.voice.start", move |call| {
        let asks = |name: &str| call.data().get(name).and_then(Value::as_bool).unwrap_or(false);
        let hear: Option<crate::voice::Hear> = if asks("level") {
            let channel = channel.clone();
            Some(if asks("pitch") {
                crate::voice::Hear::Pitched(Arc::new(move |level, pitch| {
                    let _ = channel.send("morph.voice.level", json!({ "level": level, "pitch": pitch }));
                }))
            } else {
                crate::voice::Hear::Level(Arc::new(move |level| {
                    let _ = channel.send("morph.voice.level", json!({ "level": level }));
                }))
            })
        } else {
            None
        };
        let Some(reply) = call.into_reply() else {
            return;
        };
        let log = d.log.clone();
        d.voice.start_hearing(hear, move |answer| {
            if answer["ok"] != json!(true) {
                log.line(&format!("desktop_window voice recording failed to start: {answer}"));
            }
            reply.resolve(answer)
        });
    });

    let d = desktop.clone();
    host.handle("morph.voice.stop", move |call| {
        let Some(reply) = call.into_reply() else {
            return;
        };
        let registered = d.clone();
        d.voice.stop(move |result| match result {
            Ok(Some(picked)) => reply.resolve(registered.register_file(picked)),
            Ok(None) => reply.resolve(Value::Null),
            Err(err) => {
                registered.log.line(&format!("desktop_window voice recording failed: {err}"));
                reply.reject(err)
            }
        });
    });

    let d = desktop.clone();
    host.handle("morph.voice.cancel", move |call| {
        d.voice.cancel();
        call.resolve(Value::Null);
    });

    // The speaker, for a voice conversation's replies (src/speaker.rs). A clip's call is answered
    // when the clip is over, from a thread that waits for it.
    let d = desktop.clone();
    host.handle("morph.audio.play", move |call| {
        let speaker = d.speaker.clone();
        let log = d.log.clone();
        on_thread(call, move |data| {
            let answer = speaker.play(data.get("data").and_then(Value::as_str).unwrap_or(""));
            if answer["ok"] != json!(true) && answer["error"] != json!(crate::speaker::STOPPED) {
                log.line(&format!("desktop_window audio clip failed to play: {answer}"));
            }
            Ok(answer)
        });
    });

    let d = desktop.clone();
    host.handle("morph.audio.stop", move |call| {
        d.speaker.stop();
        call.resolve(Value::Null);
    });

    let d = desktop.clone();
    host.handle("morph.file.save", move |mut call| {
        let data = call.take_data();
        let Some(reply) = call.into_reply() else {
            return;
        };
        let d = d.clone();
        std::thread::spawn(move || {
            let request: SaveRequest = match serde_json::from_value(data) {
                Ok(r) => r,
                Err(err) => return reply.reject(err.to_string()),
            };
            match crate::files::save_bytes(&request, &d.origin()) {
                Ok(bytes) => d.ui(Ui::Save { name: crate::files::suggested_name(&request.name), bytes, reply }),
                Err(err) => reply.reject(err),
            }
        });
    });

    let d = desktop.clone();
    host.handle("morph.desktop.pickDirectory", move |call| {
        if let Some(reply) = call.into_reply() {
            d.ui(Ui::PickDirectory { reply });
        }
    });

    let d = desktop.clone();
    host.handle("morph.desktop.getAutoUpdate", move |call| {
        let d = d.clone();
        on_thread(call, move |_| {
            let cfg = d.resolve_auto_update();
            let channel = crate::update::normalize_channel(&cfg.channel)
                .unwrap_or_else(|_| crate::update::BUILD_CHANNEL.to_owned());
            Ok(json!({
                "enabled": cfg.enabled,
                "channel": channel,
            }))
        });
    });

    let d = desktop.clone();
    host.handle("morph.desktop.setAutoUpdate", move |call| {
        let d = d.clone();
        on_thread(call, move |data| {
            let enabled = data.get("enabled").and_then(Value::as_bool);
            let channel = data.get("channel").and_then(Value::as_str);
            let saved = d.save_auto_update(enabled, channel)?;
            let resolved_channel = crate::update::normalize_channel(&saved.channel)
                .unwrap_or_else(|_| crate::update::BUILD_CHANNEL.to_owned());
            d.log.line(&format!(
                "desktop_update saved_local_auto_update enabled={} channel={resolved_channel:?}",
                saved.enabled
            ));
            Ok(json!({
                "enabled": saved.enabled,
                "channel": resolved_channel,
            }))
        });
    });

    let d = desktop.clone();
    host.handle("morph.desktop.checkUpdate", move |call| {
        let d = d.clone();
        on_thread(call, move |data| {
            let channel = data.get("channel").and_then(Value::as_str).map(str::to_owned);
            let saved = d.resolve_auto_update();
            let result = crate::update::desktop_check(None, &saved, channel, &d.log)?;
            *lock(&d.update) = result.verified_download();
            serde_json::to_value(result).map_err(|e| e.to_string())
        });
    });

    // "Restart to update": installs what the last check found installable, then starts the new
    // app and quits. A refusal answers with what failed and leaves this app running as it was.
    let d = desktop.clone();
    host.handle("morph.desktop.installUpdate", move |call| {
        let d = d.clone();
        on_thread(call, move |_| d.install_update());
    });

    let d = desktop.clone();
    host.handle("morph.desktop.restart", move |call| {
        call.resolve(Value::Null);
        d.ui(Ui::Restart);
    });

    // Back to the local core: the remote server is forgotten here too, so that the Console the
    // app opens on the started core does not read it again. `true`: the core is starting, and the
    // app opens again; `false`: it runs already, and the Console only points at it.
    let d = desktop.clone();
    host.handle("morph.desktop.useLocal", move |call| {
        if let Err(err) = d.set_value("local", REMOTE_SERVER_KEY, None) {
            d.log.line(&format!("desktop_window forget remote server failed: {err}"));
            return call.reject(err);
        }
        let starting = d.origin().is_empty();
        d.log.line(&format!("desktop_window use local core starting={starting}"));
        call.resolve(json!(starting));
        if starting {
            d.ui(Ui::UseLocal);
        }
    });

    let d = desktop.clone();
    host.handle("morph.desktop.quit", move |call| {
        call.resolve(Value::Null);
        d.ui(Ui::Quit);
    });

    // The network proxy setting. Reading it asks the credential store whether it is there, and
    // saving writes to it: both off the engine thread. Saving stores the setting and nothing
    // else; no answer and no log line holds a credential.
    let d = desktop.clone();
    host.handle("morph.desktop.networkProxy.get", move |call| {
        let d = d.clone();
        on_thread(call, move |_| Ok(d.proxy.view()));
    });

    let d = desktop.clone();
    host.handle("morph.desktop.networkProxy.set", move |call| {
        let d = d.clone();
        on_thread(call, move |data| {
            let answer = crate::proxy::save_answer(&d.proxy, data);
            if answer["ok"] == json!(true) {
                let saved = &answer["saved"];
                d.log.line(&format!(
                    "desktop_proxy saved mode={} type={} host={} port={} pending={}",
                    saved["mode"].as_str().unwrap_or(""),
                    saved["type"].as_str().unwrap_or(""),
                    saved["host"].as_str().unwrap_or(""),
                    saved["port"],
                    answer["pending"],
                ));
            } else {
                d.log.line(&format!("desktop_proxy save refused: {}", answer["error"].as_str().unwrap_or("")));
            }
            Ok(answer)
        });
    });

    // The JS VM, for Settings › Status: its monitor goes in on the main thread, where the view is.
    let d = desktop.clone();
    host.handle("morph.vm.watch", move |call| {
        d.ui(Ui::VmWatch(call.data().get("on").and_then(Value::as_bool).unwrap_or(false)));
        call.resolve(Value::Null);
    });

    let d = desktop.clone();
    host.handle("morph.vm", move |call| call.resolve(d.vm_report()));

    let d = desktop.clone();
    host.handle("morph.desktop.ready", move |call| {
        d.frontend_ready();
        call.resolve(Value::Null);
    });

    let d = desktop.clone();
    host.handle("morph.desktop.activate", move |call| {
        d.ui(Ui::Activate);
        call.resolve(Value::Null);
    });

    // External plugin canvas companion windows (`morph-webview` on Linux). All four methods queue
    // directly onto `CanvasManager`'s long-lived supervisor thread so child processes stay owned
    // by a long-lived thread (`PR_SET_PDEATHSIG`), lifecycle operations stay strictly ordered, and
    // pipe writes never run on the JS engine thread. Each handler binds to its caller's per-engine
    // `HostSender` so events from a replaced/stopped engine's companion are dropped rather than
    // queued for the next engine (whose window-id counter restarts at `canvas-1`).
    let d = desktop.clone();
    host.handle("morph.canvas.open", move |mut call| {
        let sender = call.sender();
        let data = call.take_data();
        let Some(reply) = call.into_reply() else {
            return;
        };
        if sender.is_closed() {
            reply.reject("canvas caller stopped");
            return;
        }
        let id = text(&data, "id");
        let title = text(&data, "title");
        let html = text(&data, "html");
        let base_url = data
            .get("baseUrl")
            .or_else(|| data.get("base_url"))
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_owned();
        let emit_sender = sender.clone();
        let emit: crate::canvas_window::CanvasEmitter = Arc::new(move |event, payload| {
            let _ = emit_sender.send(event, payload);
        });
        d.canvas.open_async(
            id,
            title,
            html,
            base_url,
            emit,
            move || !sender.is_closed(),
            move |res| {
                reply.reply(res.map(|()| Value::Null));
            },
        );
    });

    let d = desktop.clone();
    host.handle("morph.canvas.post", move |mut call| {
        let sender = call.sender();
        let data = call.take_data();
        let Some(reply) = call.into_reply() else {
            return;
        };
        if sender.is_closed() {
            reply.reject("canvas caller stopped");
            return;
        }
        let id = text(&data, "id");
        let payload = text(&data, "data");
        d.canvas.post_async(id, payload, move |res| {
            reply.reply(res.map(|()| Value::Null));
        });
    });

    let d = desktop.clone();
    host.handle("morph.canvas.focus", move |mut call| {
        let sender = call.sender();
        let data = call.take_data();
        let Some(reply) = call.into_reply() else {
            return;
        };
        if sender.is_closed() {
            reply.reject("canvas caller stopped");
            return;
        }
        let id = text(&data, "id");
        d.canvas.focus_async(id, move |res| {
            reply.reply(res.map(|()| Value::Null));
        });
    });

    let d = desktop.clone();
    host.handle("morph.canvas.close", move |mut call| {
        let sender = call.sender();
        let data = call.take_data();
        let Some(reply) = call.into_reply() else {
            return;
        };
        if sender.is_closed() {
            reply.resolve(Value::Null);
            return;
        }
        let id = text(&data, "id");
        d.canvas.close_async(id, move || {
            reply.resolve(Value::Null);
        });
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn languages_follow_the_system() {
        let list = |l: &[&str]| languages(l.iter().map(|s| s.to_string()));
        assert_eq!(list(&["en-US", "ja-JP"]), ["en-US", "ja-JP"]);
        assert_eq!(list(&["zh_CN.UTF-8", "zh-CN", "C"]), ["zh-CN"]);
        assert_eq!(list(&[]), ["en"]);
    }

    fn test_desktop() -> Arc<Desktop> {
        let (ui, _rx) = futures::channel::mpsc::unbounded();
        let log = Arc::new(DesktopLog::none());
        let supervisor = Supervisor::spawn(crate::backend::BackendConfig::new(None), log.clone());
        let proxy = Arc::new(crate::proxy::Launch::new(Vec::new(), None, Arc::new(crate::proxy_secret::MemoryStore::default())));
        Arc::new(Desktop::with_stores(
            log,
            Instant::now(),
            None,
            AutoUpdate::default(),
            supervisor,
            proxy,
            ui,
            KvStore::default(),
            AppState::default(),
        ))
    }

    #[test]
    fn a_saved_remote_server_is_read_as_saved() {
        let desktop = test_desktop();
        desktop.set_value("local", REMOTE_SERVER_KEY, None).unwrap();
        assert_eq!(desktop.remote_server(), None);
        desktop.set_value("local", REMOTE_SERVER_KEY, Some(" https://morph.example.com/console ".into())).unwrap();
        assert_eq!(desktop.remote_server(), Some("https://morph.example.com/console".to_owned()));
        // A blank value is the local core.
        desktop.set_value("local", REMOTE_SERVER_KEY, Some("  ".into())).unwrap();
        assert_eq!(desktop.remote_server(), None);
        desktop.set_value("local", REMOTE_SERVER_KEY, None).unwrap();
    }

    #[test]
    fn local_auto_update_persists_and_overrides_config() {
        let dir = tempfile::tempdir().unwrap();
        let yaml = dir.path().join("config.yaml");
        std::fs::write(&yaml, "auto_update:\n  enabled: false\n  channel: community\n").unwrap();
        let local_json = dir.path().join("auto-update.json");

        let (ui, _rx) = futures::channel::mpsc::unbounded();
        let log = Arc::new(DesktopLog::none());
        let supervisor = Supervisor::spawn(crate::backend::BackendConfig::new(None), log.clone());
        let proxy = Arc::new(crate::proxy::Launch::new(
            Vec::new(),
            None,
            Arc::new(crate::proxy_secret::MemoryStore::default()),
        ));
        let desktop = Desktop::with_stores(
            log,
            Instant::now(),
            Some(yaml),
            AutoUpdate::default(),
            supervisor,
            proxy,
            ui,
            KvStore::default(),
            AppState::default(),
        );
        desktop.set_auto_update_file(Some(local_json.clone()), false);

        assert!(!desktop.has_local_auto_update());
        assert_eq!(
            desktop.resolve_auto_update(),
            AutoUpdate {
                enabled: false,
                channel: "community".into(),
            }
        );

        let saved = desktop.save_auto_update(Some(true), Some("community")).unwrap();
        assert!(saved.enabled);
        assert!(desktop.has_local_auto_update());
        assert_eq!(
            crate::config::load_local_auto_update(Some(&local_json)),
            Some(AutoUpdate {
                enabled: true,
                channel: "community".into(),
            })
        );

        // Backend seeding does not clobber an explicit desktop preference.
        desktop.seed_auto_update(AutoUpdate {
            enabled: false,
            channel: "pro".into(),
        });
        assert!(desktop.resolve_auto_update().enabled);
    }

    #[test]
    fn waits_for_a_console_login() {
        let desktop = test_desktop();
        let key = crate::config::CONSOLE_AUTH_KEY;
        desktop.set_value("local", key, None).unwrap();
        assert_eq!(desktop.console_token(), None);
        assert_eq!(desktop.wait_console_token(None, Some(Duration::from_millis(20))), None);

        desktop.set_value("local", key, Some(r#"{"token":"stale"}"#.into())).unwrap();
        assert_eq!(desktop.console_token(), Some("stale".to_owned()));
        // The refused token is not an answer; the next login is.
        assert_eq!(desktop.wait_console_token(Some("stale"), Some(Duration::from_millis(20))), None);
        let login = desktop.clone();
        let saver = std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(50));
            login.set_value("local", key, Some(r#"{"token":"fresh","expiresAt":"x"}"#.into())).unwrap();
        });
        assert_eq!(desktop.wait_console_token(Some("stale"), Some(Duration::from_secs(10))), Some("fresh".to_owned()));
        saver.join().unwrap();
        desktop.set_value("local", key, None).unwrap();
    }

    #[test]
    fn a_pasted_file_is_rechecked_for_its_upload_and_a_picked_one_is_as_it_was() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("notes.txt");
        std::fs::write(&path, b"one").unwrap();
        let picked = crate::files::Picked::describe(&path).unwrap();
        let desktop = test_desktop();
        let plain = desktop.register_file(picked.clone())["id"].as_str().unwrap().to_owned();
        let pasted = desktop.register_pasted(picked);
        std::fs::write(&path, b"longer now").unwrap();
        assert_eq!(desktop.file_for_upload(&pasted).unwrap().size, 10);
        assert_eq!(desktop.file_for_upload(&plain).unwrap().size, 3);
        std::fs::remove_file(&path).unwrap();
        assert_eq!(desktop.file_for_upload(&pasted).unwrap_err(), crate::paste::UNAVAILABLE);
        assert!(desktop.file_for_upload(&plain).is_ok());
        lock(&desktop.files).release(&pasted);
        assert_eq!(desktop.file_for_upload(&pasted).unwrap_err(), "the file is gone");
        assert!(!lock(&desktop.files).is_pasted(&pasted));
    }

    #[test]
    fn the_vm_report_has_the_limits_and_a_sample_once_there_is_one() {
        let desktop = test_desktop();
        let limits = json!({ "memoryBytes": 1073741824, "callBudgetMs": 3000, "maxNodes": 600000 });
        assert_eq!(desktop.vm_report(), json!({ "limits": limits, "usage": null }));

        // Installed, before the engine's first idle collection: no sample yet.
        let monitor = Arc::new(PerfMonitor::new());
        desktop.set_vm_monitor(Some(monitor.clone()));
        assert_eq!(desktop.vm_report()["usage"], Value::Null);

        monitor.set_memory(MemorySample { js_heap: 48234496, js_objects: 312004, nodes: 18342, node_ids: 20480 });
        assert_eq!(
            desktop.vm_report(),
            json!({
                "limits": limits,
                "usage": { "jsHeapBytes": 48234496, "jsObjects": 312004, "nodes": 18342, "nodeIds": 20480 },
            })
        );

        desktop.set_vm_monitor(None);
        assert_eq!(desktop.vm_report()["usage"], Value::Null);
    }

    #[test]
    fn limits_the_vm_does_not_have_are_null() {
        let report = vm_report(&Limits::standalone(), None);
        assert_eq!(report["limits"], json!({ "memoryBytes": null, "callBudgetMs": null, "maxNodes": null }));
    }

    #[test]
    fn features_match_the_contract() {
        for feature in [
            "notifications",
            "pickDirectory",
            "checkUpdate",
            "restart",
            "quit",
            "saveFile",
            "pickFile",
            "voiceRecord",
            "networkProxy",
            "fileDrop",
            "filePaste",
            "pasteIntent",
            "vmStats",
            "installUpdate",
            "desktopAutoUpdate",
            "voiceLevel",
            "voicePitch",
            "audioPlay",
            "remoteServer",
        ] {
            assert!(FEATURES.contains(&feature));
        }
        assert_eq!(FEATURES.contains(&"externalCanvas"), cfg!(target_os = "linux"));
    }

    #[cfg(unix)]
    #[test]
    fn canvas_opened_through_host_handler_survives_after_open_returns() {
        use std::os::unix::fs::PermissionsExt;
        use std::sync::mpsc;

        use nsh_core::{ApproxTextEngine, MountBatch, MountItem};
        use nsh_engine::{Bundle, Engine, EngineConfig, MountSink};

        let dir = tempfile::tempdir().unwrap();
        let pid_file = dir.path().join("companion.pid");
        let script = dir.path().join("fake-webview");
        std::fs::write(
            &script,
            format!(
                r#"#!/bin/sh
printf '%s\n' "$$" > "{pid}"
echo '{{"type":"ready"}}'
while IFS= read -r line; do
  case "$line" in
    *'"type":"post"'*)
      echo '{{"type":"message","data":"pong-from-companion"}}'
      ;;
    *'"type":"focus"'*)
      echo '{{"type":"message","data":"focused-companion"}}'
      ;;
    *'"type":"close"'*)
      echo '{{"type":"closed"}}'
      exit 0
      ;;
  esac
done
"#,
                pid = pid_file.display()
            ),
        )
        .unwrap();
        std::fs::set_permissions(&script, std::fs::Permissions::from_mode(0o755)).unwrap();

        let (ui, _ui_rx) = futures::channel::mpsc::unbounded();
        let log = Arc::new(DesktopLog::none());
        let supervisor = Supervisor::spawn(crate::backend::BackendConfig::new(None), log.clone());
        let proxy = Arc::new(crate::proxy::Launch::new(
            std::env::vars_os().collect(),
            None,
            Arc::new(crate::proxy_secret::MemoryStore::default()),
        ));
        let canvas = Arc::new(crate::canvas_window::CanvasManager::with_bin(
            log.clone(),
            proxy.inherited_env(),
            script,
        ));
        let desktop = Arc::new(Desktop::with_stores_and_canvas(
            log,
            Instant::now(),
            None,
            AutoUpdate::default(),
            supervisor,
            proxy,
            ui,
            KvStore::default(),
            AppState::default(),
            canvas,
        ));

        let host = HostChannel::default();
        install(&host, &desktop);

        struct TextSink(mpsc::Sender<Result<String, String>>);
        impl MountSink for TextSink {
            fn submit(&self, batch: MountBatch) {
                for item in batch.items {
                    if let MountItem::Text { text, .. } = item {
                        let _ = self.0.send(Ok(text.text.clone()));
                    }
                }
            }
            fn report_error(&self, message: &str) {
                let _ = self.0.send(Err(message.to_owned()));
            }
        }

        let code = r#"
            import { host, mount, signal } from "nsh";
            import { element, insert } from "nsh:rt";

            const status = signal("init");
            mount(() => {
                const row = element("text");
                insert(row, () => status());
                return row;
            });

            host.on("morph.canvas.message", (ev) => {
                status.set("msg:" + ev.data);
            });
            host.on("morph.canvas.TriggerPost", () => {
                host.call("morph.canvas.post", { id: "host-c1", data: "{\"type\":\"init\"}" })
                    .catch((e) => status.set("err:" + e));
            });
            host.on("morph.canvas.TriggerClose", () => {
                host.call("morph.canvas.close", { id: "host-c1" })
                    .then(() => status.set("closed-ok"))
                    .catch((e) => status.set("err:" + e));
            });

            host.call("morph.canvas.open", {
                id: "host-c1",
                title: "Host Canvas",
                html: "<p>Hello</p>",
                baseUrl: "https://c1.plugin-canvas.invalid/",
            })
            .then(() => status.set("opened"))
            .catch((e) => status.set("err:" + e));
        "#;

        let bundle = Bundle::source(code.to_owned())
            .with_capabilities_json(Some(r#"{"host":["morph.*"]}"#))
            .unwrap();
        let mut cfg = EngineConfig::new(bundle);
        cfg.host = host.clone();

        let (tx, rx) = mpsc::channel();
        let _engine = Engine::start(cfg, || ApproxTextEngine, TextSink(tx)).unwrap();

        let wait_text = |expected: &str| {
            let deadline = Instant::now() + Duration::from_secs(5);
            loop {
                let got = rx
                    .recv_timeout(deadline.saturating_duration_since(Instant::now()))
                    .unwrap_or_else(|_| panic!("timed out waiting for status {expected:?}"))
                    .expect("JS runtime error");
                if got.starts_with("err:") {
                    panic!("unexpected JS host error while waiting for {expected:?}: {got}");
                }
                if got == expected {
                    return;
                }
            }
        };

        wait_text("opened");

        // Wait well past when a short-lived `on_thread` handler would have exited and triggered
        // `PR_SET_PDEATHSIG` (`SIGTERM`) on Linux.
        std::thread::sleep(Duration::from_millis(200));

        let pid: i32 = std::fs::read_to_string(&pid_file)
            .expect("companion pid file should exist")
            .trim()
            .parse()
            .unwrap();
        assert_eq!(unsafe { libc::kill(pid, 0) }, 0, "companion process {pid} died prematurely after open returned");
        assert_eq!(desktop.canvas.active_count(), 1);

        // Verify live bidirectional IPC through the host handlers while the companion stays alive.
        host.send("morph.canvas.TriggerPost", Value::Null).unwrap();
        wait_text("msg:pong-from-companion");
        assert_eq!(unsafe { libc::kill(pid, 0) }, 0);

        // Closing via `morph.canvas.close` terminates and reaps the companion cleanly.
        host.send("morph.canvas.TriggerClose", Value::Null).unwrap();
        wait_text("closed-ok");
        assert_eq!(desktop.canvas.active_count(), 0);
        assert_ne!(unsafe { libc::kill(pid, 0) }, 0, "companion process {pid} should be terminated and reaped");
    }

    #[cfg(unix)]
    #[test]
    fn canvas_events_are_scoped_to_opening_engine_and_dropped_across_restart() {
        use std::os::unix::fs::PermissionsExt;
        use std::sync::mpsc;

        use nsh_core::{ApproxTextEngine, MountBatch, MountItem};
        use nsh_engine::{Bundle, Engine, EngineConfig, MountSink};

        let dir = tempfile::tempdir().unwrap();
        let emit_trigger = dir.path().join("emit-old-events");
        let emitted_flag = dir.path().join("old-events-emitted");
        let script = dir.path().join("fake-webview");
        std::fs::write(
            &script,
            format!(
                r#"#!/bin/sh
echo '{{"type":"ready"}}'
IFS= read -r first_line
case "$first_line" in
  *'engine-one'*)
    while [ ! -f "{trigger}" ]; do
      sleep 0.01
    done
    echo '{{"type":"message","data":"stale-from-engine-1"}}'
    echo '{{"type":"error","code":"load_failed","message":"stale-err-engine-1"}}'
    echo '{{"type":"closed"}}'
    printf 'done\n' > "{emitted}"
    exit 0
    ;;
  *'engine-two'*)
    echo '{{"type":"message","data":"fresh-from-engine-2"}}'
    while IFS= read -r line; do
      case "$line" in
        *'"type":"close"'*)
          exit 0
          ;;
      esac
    done
    ;;
esac
"#,
                trigger = emit_trigger.display(),
                emitted = emitted_flag.display(),
            ),
        )
        .unwrap();
        std::fs::set_permissions(&script, std::fs::Permissions::from_mode(0o755)).unwrap();

        let (ui, _ui_rx) = futures::channel::mpsc::unbounded();
        let log = Arc::new(DesktopLog::none());
        let supervisor = Supervisor::spawn(crate::backend::BackendConfig::new(None), log.clone());
        let proxy = Arc::new(crate::proxy::Launch::new(
            std::env::vars_os().collect(),
            None,
            Arc::new(crate::proxy_secret::MemoryStore::default()),
        ));
        let canvas = Arc::new(crate::canvas_window::CanvasManager::with_bin(
            log.clone(),
            proxy.inherited_env(),
            script,
        ));
        let desktop = Arc::new(Desktop::with_stores_and_canvas(
            log,
            Instant::now(),
            None,
            AutoUpdate::default(),
            supervisor,
            proxy,
            ui,
            KvStore::default(),
            AppState::default(),
            canvas,
        ));

        let host = HostChannel::default();
        install(&host, &desktop);

        struct TextSink(mpsc::Sender<Result<String, String>>);
        impl MountSink for TextSink {
            fn submit(&self, batch: MountBatch) {
                for item in batch.items {
                    if let MountItem::Text { text, .. } = item {
                        let _ = self.0.send(Ok(text.text.clone()));
                    }
                }
            }
            fn report_error(&self, message: &str) {
                let _ = self.0.send(Err(message.to_owned()));
            }
        }

        let make_code = |tag: &str| {
            format!(
                r#"
                import {{ host, mount, signal }} from "nsh";
                import {{ element, insert }} from "nsh:rt";

                const log = signal("boot");
                mount(() => {{
                    const row = element("text");
                    insert(row, () => log());
                    return row;
                }});

                host.on("morph.canvas.message", (ev) => {{
                    log.set("msg:" + ev.id + ":" + ev.data);
                }});
                host.on("morph.canvas.error", (ev) => {{
                    log.set("error:" + ev.id + ":" + ev.message);
                }});
                host.on("morph.canvas.closed", (ev) => {{
                    log.set("closed:" + ev.id);
                }});

                host.call("morph.canvas.open", {{
                    id: "canvas-1",
                    title: "{tag}",
                    html: "<p>{tag}</p>",
                    baseUrl: "https://c1.plugin-canvas.invalid/",
                }})
                .then(() => log.set("opened:{tag}"))
                .catch((e) => log.set("callerr:" + e));
            "#
            )
        };

        let start_engine = |tag: &str| {
            let bundle = Bundle::source(make_code(tag))
                .with_capabilities_json(Some(r#"{"host":["morph.*"]}"#))
                .unwrap();
            let mut cfg = EngineConfig::new(bundle);
            cfg.host = host.clone();
            let (tx, rx) = mpsc::channel();
            let engine = Engine::start(cfg, || ApproxTextEngine, TextSink(tx)).unwrap();
            (engine, rx)
        };

        let (engine1, rx1) = start_engine("engine-one");
        let deadline = Instant::now() + Duration::from_secs(5);
        loop {
            let got = rx1
                .recv_timeout(deadline.saturating_duration_since(Instant::now()))
                .expect("engine 1 did not open canvas-1")
                .expect("engine 1 runtime error");
            if got == "opened:engine-one" {
                break;
            }
        }

        // Stop engine 1 WITHOUT closing its companion yet, then let the old companion emit
        // message + error + closed frames for `canvas-1`. Because the emitter uses Engine 1's
        // per-engine `HostSender`, every one of those events must be dropped (not queued in
        // `HostChannel::pending` for Engine 2).
        drop(engine1);
        std::fs::write(&emit_trigger, b"go").unwrap();
        let wait_emit = Instant::now() + Duration::from_secs(5);
        while !emitted_flag.exists() {
            assert!(Instant::now() < wait_emit, "old companion never emitted events");
            std::thread::sleep(Duration::from_millis(10));
        }
        // Allow the stdout reader thread to finish dispatching and dropping the old events.
        std::thread::sleep(Duration::from_millis(100));

        // Start engine 2 on the same `HostChannel`, reusing `canvas-1` (just like after Shell::restart).
        let (engine2, rx2) = start_engine("engine-two");
        let mut saw_fresh = false;
        let deadline = Instant::now() + Duration::from_secs(5);
        while !saw_fresh {
            let got = rx2
                .recv_timeout(deadline.saturating_duration_since(Instant::now()))
                .expect("engine 2 did not receive its own companion message")
                .expect("engine 2 runtime error");
            assert!(
                !got.contains("stale-from-engine-1") && !got.contains("stale-err-engine-1") && got != "closed:canvas-1",
                "engine 2 received stale event from engine 1's companion: {got:?}"
            );
            if got == "msg:canvas-1:fresh-from-engine-2" {
                saw_fresh = true;
            }
        }
        // Ensure no late stale event arrives afterwards either.
        while let Ok(Ok(got)) = rx2.recv_timeout(Duration::from_millis(150)) {
            assert!(
                !got.contains("stale-from-engine-1") && !got.contains("stale-err-engine-1") && got != "closed:canvas-1",
                "engine 2 received late stale event: {got:?}"
            );
        }

        drop(engine2);
        desktop.canvas.close_all();
        assert_eq!(desktop.canvas.active_count(), 0);
    }

    #[cfg(unix)]
    #[test]
    fn canvas_load_finishing_during_restart_leaves_no_orphan_and_no_stale_events() {
        use std::os::unix::fs::PermissionsExt;
        use std::sync::mpsc;

        use nsh_core::{ApproxTextEngine, MountBatch, MountItem};
        use nsh_engine::{Bundle, Engine, EngineConfig, MountSink};

        let dir = tempfile::tempdir().unwrap();
        let pids_file = dir.path().join("restart.pids");
        let script = dir.path().join("fake-webview");
        std::fs::write(
            &script,
            format!(
                r#"#!/bin/sh
printf '%s\n' "$$" >> "{pids}"
echo '{{"type":"ready"}}'
echo '{{"type":"message","data":"from-old-load"}}'
while IFS= read -r line; do
  case "$line" in
    *'"type":"close"'*)
      echo '{{"type":"closed"}}'
      exit 0
      ;;
  esac
done
"#,
                pids = pids_file.display()
            ),
        )
        .unwrap();
        std::fs::set_permissions(&script, std::fs::Permissions::from_mode(0o755)).unwrap();

        let (ui, _ui_rx) = futures::channel::mpsc::unbounded();
        let log = Arc::new(DesktopLog::none());
        let supervisor = Supervisor::spawn(crate::backend::BackendConfig::new(None), log.clone());
        let proxy = Arc::new(crate::proxy::Launch::new(
            std::env::vars_os().collect(),
            None,
            Arc::new(crate::proxy_secret::MemoryStore::default()),
        ));
        let canvas = Arc::new(crate::canvas_window::CanvasManager::with_bin(
            log.clone(),
            proxy.inherited_env(),
            script,
        ));
        let desktop = Arc::new(Desktop::with_stores_and_canvas(
            log,
            Instant::now(),
            None,
            AutoUpdate::default(),
            supervisor,
            proxy,
            ui,
            KvStore::default(),
            AppState::default(),
            canvas,
        ));

        let host = HostChannel::default();
        install(&host, &desktop);

        let pending_reply: Arc<Mutex<Option<HostReply>>> = Arc::new(Mutex::new(None));
        let pending_for_handler = pending_reply.clone();
        host.handle("morph.test.loadCanvas", move |call| {
            *lock(&pending_for_handler) = call.into_reply();
        });

        struct TextSink(mpsc::Sender<Result<String, String>>);
        impl MountSink for TextSink {
            fn submit(&self, batch: MountBatch) {
                for item in batch.items {
                    if let MountItem::Text { text, .. } = item {
                        let _ = self.0.send(Ok(text.text.clone()));
                    }
                }
            }
            fn report_error(&self, message: &str) {
                let _ = self.0.send(Err(message.to_owned()));
            }
        }

        let old_code = r#"
            import { host, mount, signal } from "nsh";
            import { element, insert } from "nsh:rt";
            const status = signal("loading");
            mount(() => {
                const row = element("text");
                insert(row, () => status());
                return row;
            });
            host.call("morph.test.loadCanvas", {}).then(() => {
                return host.call("morph.canvas.open", {
                    id: "canvas-1",
                    title: "Raced Canvas",
                    html: "<p>race</p>",
                    baseUrl: "https://c1.plugin-canvas.invalid/",
                });
            }).catch(() => {});
        "#;

        // Exercise several interleavings between the canvas fetch settling and `stop()` -> `close_all()`.
        for iter in 0..8u64 {
            *lock(&pending_reply) = None;
            let bundle = Bundle::source(old_code.to_owned())
                .with_capabilities_json(Some(r#"{"host":["morph.*"]}"#))
                .unwrap();
            let mut cfg = EngineConfig::new(bundle);
            cfg.host = host.clone();
            let (tx, _rx) = mpsc::channel();
            let engine = Engine::start(cfg, || ApproxTextEngine, TextSink(tx)).unwrap();

            // Wait until the engine is awaiting `morph.test.loadCanvas`.
            let wait_call = Instant::now() + Duration::from_secs(5);
            let reply = loop {
                if let Some(r) = lock(&pending_reply).take() {
                    break r;
                }
                assert!(Instant::now() < wait_call, "iter {iter}: engine never called morph.test.loadCanvas");
                std::thread::sleep(Duration::from_millis(5));
            };

            // Settle the canvas load right around the restart window (`stop()` then `close_all()`),
            // matching `Shell::restart()`.
            let resolver = std::thread::spawn(move || {
                if iter % 2 == 1 {
                    std::thread::sleep(Duration::from_millis(iter));
                }
                reply.resolve(Value::Null);
            });
            if iter % 2 == 0 {
                std::thread::sleep(Duration::from_millis(iter));
            }
            // Mirrors `AppView::stop()` -> `Surface::stop()` -> `Engine::drop` (synchronous join),
            // followed strictly by `desktop.canvas.close_all()`.
            drop(engine);
            desktop.canvas.close_all();
            resolver.join().unwrap();

            assert_eq!(
                desktop.canvas.active_count(),
                0,
                "iter {iter}: restart left an orphaned companion window"
            );
        }

        // Every companion process that managed to spawn before shutdown must be dead and reaped.
        if let Ok(raw) = std::fs::read_to_string(&pids_file) {
            for pid in raw.lines().filter_map(|l| l.trim().parse::<i32>().ok()) {
                assert_ne!(unsafe { libc::kill(pid, 0) }, 0, "companion pid {pid} leaked across restart");
            }
        }

        // A freshly started engine after restart must not inherit any stale events from old loads.
        let new_code = r#"
            import { host, mount, signal } from "nsh";
            import { element, insert } from "nsh:rt";
            const status = signal("clean");
            mount(() => {
                const row = element("text");
                insert(row, () => status());
                return row;
            });
            host.on("morph.canvas.message", (ev) => status.set("stale:" + ev.data));
            host.on("morph.canvas.error", (ev) => status.set("stale-err:" + ev.message));
            host.on("morph.canvas.closed", (ev) => status.set("stale-closed:" + ev.id));
        "#;
        let bundle = Bundle::source(new_code.to_owned())
            .with_capabilities_json(Some(r#"{"host":["morph.*"]}"#))
            .unwrap();
        let mut cfg = EngineConfig::new(bundle);
        cfg.host = host.clone();
        let (tx, rx) = mpsc::channel();
        let engine2 = Engine::start(cfg, || ApproxTextEngine, TextSink(tx)).unwrap();
        let deadline = Instant::now() + Duration::from_millis(250);
        while Instant::now() < deadline {
            if let Ok(Ok(got)) = rx.recv_timeout(Duration::from_millis(30)) {
                assert!(!got.starts_with("stale"), "new engine received stale canvas event after restart: {got:?}");
            }
        }
        drop(engine2);
    }
}
