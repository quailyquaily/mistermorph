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
/// local core, and `morph.desktop.useLocal` goes back (`Desktop::remote_server`).
pub const FEATURES: &[&str] = &[
    "nativeCanvas",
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
    // Both need what only the patched GPUI backend has (the paste gate, the engine's monitor):
    // nsh's GTK view offers neither to the app that embeds it.
    #[cfg(not(target_os = "linux"))]
    "pasteIntent",
    #[cfg(not(target_os = "linux"))]
    "vmStats",
    "installUpdate",
    "desktopAutoUpdate",
    "windowAttention",
    "voiceLevel",
    "voicePitch",
    "audioPlay",
    "remoteServer",
];

/// The saved value that names the remote console server the Console talks to instead of the
/// local core (`SERVER_KEY` in web/console-nsh/lib/mobileHost.ts, which the phone app uses too).
pub const REMOTE_SERVER_KEY: &str = "mistermorph_console_server_v1";

/// The saved value that says the local core was chosen (`"local"`), on the first launch's choice
/// page or later on the login page (`Desktop::use_local`). A remote server is its own record
/// ([`REMOTE_SERVER_KEY`]); with neither, and no local installation, a launch asks first
/// (src/connection.rs).
pub const CONNECTION_CHOICE_KEY: &str = "mistermorph_desktop_connection_v1";

/// Where the Console opens while a first launch asks where to connect (lib/router.ts).
pub const CONNECTION_CHOICE_LOCATION: &str = "/connection-choice";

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
    /// A first launch: the Console opens on the choice between the local core and a remote
    /// server, and nothing is started before it is made.
    OpenChoice,
    /// Back to the local core from a run that opened on a remote server: start it, then open the
    /// Console on it again.
    UseLocal,
    /// Installs a performance monitor in the app's engine (`true`) or takes it out: Settings ›
    /// Runtime watches the VM only while it is open, as a monitor wakes the engine every second.
    #[cfg_attr(target_os = "linux", allow(dead_code))]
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
    ready: AtomicBool,
    /// This launch is a first one that has not chosen where to connect yet (src/connection.rs).
    choosing: AtomicBool,
    /// `--route`: where the first boot opens, instead of where the app last was.
    start_route: Mutex<Option<String>>,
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
            ready: AtomicBool::new(false),
            choosing: AtomicBool::new(false),
            start_route: Mutex::new(None),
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

    /// The app's boot data (`Boot` in platform.ts). A first launch that has not chosen where to
    /// connect says so (`firstLaunchConnection`) and opens on the choice, wherever it last was.
    pub fn boot(&self) -> Value {
        let choosing = self.choosing();
        let start = lock(&self.start_route).take();
        let location = if choosing {
            CONNECTION_CHOICE_LOCATION.to_owned()
        } else {
            start.unwrap_or_else(|| lock(&self.app_state).location.clone())
        };
        let mut boot = json!({
            "runtime": "desktop",
            "origin": self.origin(),
            "basePath": crate::backend::DEFAULT_BASE_PATH,
            "location": location,
            "kv": lock(&self.kv).values().clone(),
            "session": lock(&self.session).clone(),
            "languages": languages(sys_locale::get_locales()),
            "desktopVersion": crate::update::DESKTOP_VERSION,
            "features": FEATURES,
        });
        if choosing {
            boot["firstLaunchConnection"] = json!(true);
        }
        boot
    }

    /// `--route`: the next boot opens on `route` (once), instead of where the app last was.
    pub fn open_at(&self, route: String) {
        *lock(&self.start_route) = Some(route);
    }

    /// Marks this launch as a first one that asks where to connect (main.rs, before the window).
    pub fn ask_connection_choice(&self) {
        self.choosing.store(true, Ordering::SeqCst);
    }

    /// Whether this launch still waits for the choice of where to connect.
    pub fn choosing(&self) -> bool {
        self.choosing.load(Ordering::SeqCst)
    }

    /// The saved choice of the local core (`"local"`); none when it was never made.
    pub fn connection_choice(&self) -> Option<String> {
        crate::connection::saved_choice(lock(&self.kv).values().get(CONNECTION_CHOICE_KEY).map(String::as_str))
    }

    /// `morph.desktop.useLocal`: the local core is the choice. The remote server is forgotten and
    /// the choice saved before the window hears of it, so that the Console the app opens on the
    /// started core reads neither a remote server nor a first launch. `true`: the core is not
    /// running; the window starts it and opens the Console again on it (`Ui::UseLocal`).
    pub fn use_local(&self) -> Result<bool, String> {
        self.set_value("local", REMOTE_SERVER_KEY, None)?;
        self.set_value("local", CONNECTION_CHOICE_KEY, Some("local".to_owned()))?;
        self.choosing.store(false, Ordering::SeqCst);
        let starting = self.origin().is_empty();
        self.log.line(&format!("desktop_window use local core starting={starting}"));
        if starting {
            self.ui(Ui::UseLocal);
        }
        Ok(starting)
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
        // A remote server saved, or a choice: the first launch's question is answered.
        let answered = (key == REMOTE_SERVER_KEY || key == CONNECTION_CHOICE_KEY) && value.as_deref().is_some_and(|v| !v.trim().is_empty());
        let saved = lock(&self.kv).set(key, value);
        self.kv_changed.notify_all();
        if answered && saved.is_ok() {
            self.choosing.store(false, Ordering::SeqCst);
        }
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
        // The first launch's choice is no place to come back to: a later launch opens where it was.
        if location.split(['?', '#']).next() == Some(CONNECTION_CHOICE_LOCATION) {
            return;
        }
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
    host.handle("morph.file.read", move |call| {
        let d = d.clone();
        on_thread(call, move |data| {
            let id = text(&data, "id");
            let name = text(&data, "name");
            let image: Option<crate::files::ImageTarget> = data
                .get("image")
                .filter(|v| !v.is_null())
                .cloned()
                .map(serde_json::from_value)
                .transpose()
                .map_err(|e| e.to_string())?;
            let picked = d.file_for_upload(&id)?;
            crate::files::read_for_js(&picked, &name, image.as_ref())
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

    // The local core, from a remote server or from the first launch's choice: the remote server
    // is forgotten here too, so that the Console the app opens on the started core does not read
    // it again. `true`: the core is starting, and the app opens again; `false`: it runs already,
    // and the Console only points at it.
    let d = desktop.clone();
    host.handle("morph.desktop.useLocal", move |call| match d.use_local() {
        Ok(starting) => call.resolve(json!(starting)),
        Err(err) => {
            d.log.line(&format!("desktop_window use local core failed: {err}"));
            call.reject(err)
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
    fn a_start_route_opens_the_first_boot_only() {
        let desktop = test_desktop();
        desktop.remember_location("/e/default/chat");
        desktop.open_at("/e/default/troubleshooting".into());
        assert_eq!(desktop.boot()["location"], "/e/default/troubleshooting");
        // A later boot (the Console loaded again) is back where the app was.
        assert_eq!(desktop.boot()["location"], "/e/default/chat");
    }

    #[test]
    fn a_first_launch_opens_on_the_choice_until_it_is_made() {
        let desktop = test_desktop();
        // Any other launch: no mark, and the place it was last at.
        desktop.remember_location("/e/default/chat");
        assert_eq!(desktop.boot()["location"], "/e/default/chat");
        assert!(desktop.boot().get("firstLaunchConnection").is_none());

        desktop.ask_connection_choice();
        assert_eq!(desktop.boot()["firstLaunchConnection"], true);
        assert_eq!(desktop.boot()["location"], CONNECTION_CHOICE_LOCATION);
        // The choice page is not remembered as the place to come back to.
        desktop.remember_location("/connection-choice");
        assert_eq!(lock(&desktop.app_state).location, "/e/default/chat");
        // Nothing that is not an answer ends it.
        desktop.set_value("local", "quail-language", Some("ja".into())).unwrap();
        desktop.set_value("local", REMOTE_SERVER_KEY, Some("  ".into())).unwrap();
        desktop.set_value("session", REMOTE_SERVER_KEY, Some("http://x".into())).unwrap();
        assert!(desktop.choosing());

        // A remote server saved is the answer; the local core was never asked for.
        desktop.set_value("local", REMOTE_SERVER_KEY, Some("https://morph.example.com".into())).unwrap();
        assert!(!desktop.choosing());
        assert!(desktop.boot().get("firstLaunchConnection").is_none());
        assert_eq!(desktop.boot()["location"], "/e/default/chat");
        assert_eq!(desktop.connection_choice(), None);
    }

    #[test]
    fn choosing_the_local_core_saves_the_choice_and_starts_it() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("kv.json");
        let (ui, mut rx) = futures::channel::mpsc::unbounded();
        let log = Arc::new(DesktopLog::none());
        let supervisor = Supervisor::spawn(crate::backend::BackendConfig::new(None), log.clone());
        let proxy = Arc::new(crate::proxy::Launch::new(Vec::new(), None, Arc::new(crate::proxy_secret::MemoryStore::default())));
        let desktop = Desktop::with_stores(
            log,
            Instant::now(),
            None,
            AutoUpdate::default(),
            supervisor,
            proxy,
            ui,
            KvStore::load(Some(file.clone())),
            AppState::default(),
        );
        desktop.set_value("local", REMOTE_SERVER_KEY, Some("https://morph.example.com".into())).unwrap();
        desktop.ask_connection_choice();
        assert_eq!(desktop.connection_choice(), None);
        // Nothing was sent to the window before the choice.
        assert!(rx.try_recv().is_err());

        // The core is not running: the window is told to start it, after the choice is on disk.
        assert_eq!(desktop.use_local(), Ok(true));
        assert!(matches!(rx.try_recv(), Ok(Ui::UseLocal)));
        assert!(!desktop.choosing());
        assert_eq!(desktop.connection_choice(), Some("local".to_owned()));
        assert_eq!(desktop.remote_server(), None);
        // The next launch reads the same: a choice, and no remote server.
        let again = KvStore::load(Some(file));
        assert_eq!(again.values().get(CONNECTION_CHOICE_KEY).map(String::as_str), Some("local"));
        assert!(!again.values().contains_key(REMOTE_SERVER_KEY));

        // The core runs already: the Console only points at it.
        desktop.set_origin("http://127.0.0.1:9080".to_owned());
        assert_eq!(desktop.use_local(), Ok(false));
        assert!(rx.try_recv().is_err());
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
            "installUpdate",
            "desktopAutoUpdate",
            "voiceLevel",
            "voicePitch",
            "audioPlay",
            "remoteServer",
        ] {
            assert!(FEATURES.contains(&feature));
        }
        for feature in ["pasteIntent", "vmStats"] {
            assert_eq!(FEATURES.contains(&feature), !cfg!(target_os = "linux"));
        }
    }
}
