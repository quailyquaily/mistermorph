//! Linux standalone companion WebView manager (`morph-webview`).
//!
//! Spawns and supervises `morph-webview` child processes from a single long-lived worker thread
//! (so Linux `PR_SET_PDEATHSIG` tracks the application lifetime rather than a transient request
//! thread), serializes window lifecycle transitions (`open`/`replace`/`close`/`close_all`), moves
//! all pipe writes onto dedicated per-window writer threads so a full pipe never stalls the JS
//! engine or shutdown, enforces outgoing (2 MiB) and incoming (128 KiB / 64 KiB) framing caps, and
//! strips AppImage loader state and proxy environment variables from the renderer process.

use std::{
    collections::HashMap,
    ffi::OsStr,
    io::{BufRead, BufReader, Read, Write},
    path::{Path, PathBuf},
    process::{Child, ChildStdin, Command, ExitStatus, Stdio},
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, AtomicUsize, Ordering},
        mpsc,
    },
    thread::JoinHandle,
    time::{Duration, Instant},
};

use serde_json::{Value, json};

use crate::desktop_log::DesktopLog;

/// Env override pointing to the `morph-webview` executable (primarily for tests).
pub const WEBVIEW_BIN_ENV: &str = "MISTERMORPH_DESKTOP_WEBVIEW_BIN";
/// Maximum incoming page message payload (`CANVAS_MESSAGE_MAX`, 64 KiB).
pub const CANVAS_MESSAGE_MAX: usize = 64 * 1024;
/// Maximum outgoing stdin JSON line sent to `morph-webview` (2 MiB, matching `morph-webview`'s cap).
pub const MAX_STDIN_LINE: usize = 2 * 1024 * 1024;
/// Maximum stdout JSON line read from `morph-webview` (128 KiB).
pub const MAX_STDOUT_LINE: usize = 128 * 1024;

/// Maximum buffered stdin bytes queued in userspace per window when a child falls behind.
const MAX_QUEUED_STDIN_BYTES: usize = 8 * MAX_STDIN_LINE;
/// Total deadline for graceful `close` + EOF before `SIGKILL` and reaping.
const SHUTDOWN_TIMEOUT: Duration = Duration::from_millis(500);
/// Maximum startup stderr bytes retained in memory for failure classification (8 KiB).
const MAX_STARTUP_STDERR: usize = 8 * 1024;
/// Bounded wait for `canvas-stderr` to reach EOF after a companion exits before `ready`.
const STDERR_DRAIN_TIMEOUT: Duration = Duration::from_millis(250);

const WEBVIEW_BIN_NAME: &str = "morph-webview";
const PROXY_ENV_NAMES: [&str; 9] = [
    "HTTP_PROXY",
    "HTTPS_PROXY",
    "ALL_PROXY",
    "NO_PROXY",
    "http_proxy",
    "https_proxy",
    "all_proxy",
    "no_proxy",
    crate::proxy::MARKER_ENV,
];

/// Callback that delivers `morph.canvas.*` host events to the Console.
pub type CanvasEmitter = Arc<dyn Fn(&str, Value) + Send + Sync>;

enum WriteCmd {
    Data(Vec<u8>),
    Close(Vec<u8>),
}

struct ChildState {
    proc: Option<Child>,
    exit_status: Option<ExitStatus>,
}

impl ChildState {
    fn new(proc: Child) -> Self {
        Self {
            proc: Some(proc),
            exit_status: None,
        }
    }

    fn try_reap(&mut self) -> Option<ExitStatus> {
        if let Some(proc) = self.proc.as_mut() {
            match proc.try_wait() {
                Ok(Some(status)) => {
                    self.exit_status = Some(status);
                    self.proc = None;
                }
                Ok(None) => return None,
                Err(_) => {
                    self.proc = None;
                }
            }
        }
        self.exit_status
    }

    fn has_exited(&mut self) -> bool {
        self.try_reap().is_some() || self.proc.is_none()
    }

    fn kill_and_wait(&mut self) -> Option<ExitStatus> {
        if let Some(mut proc) = self.proc.take() {
            let _ = proc.kill();
            if let Ok(status) = proc.wait() {
                self.exit_status = Some(status);
            }
        }
        self.exit_status
    }
}

struct CanvasWindow {
    generation: u64,
    writer: Option<mpsc::Sender<WriteCmd>>,
    queued_bytes: Arc<AtomicUsize>,
    writer_closed: Arc<AtomicBool>,
    child: Arc<Mutex<ChildState>>,
    closing: Arc<AtomicBool>,
}

enum Request {
    Open {
        id: String,
        title: String,
        html: String,
        base_url: String,
        emit: CanvasEmitter,
        alive: Option<Box<dyn Fn() -> bool + Send>>,
        reply: Box<dyn FnOnce(Result<(), String>) + Send>,
    },
    Post {
        id: String,
        data: String,
        reply: Box<dyn FnOnce(Result<(), String>) + Send>,
    },
    Focus {
        id: String,
        reply: Box<dyn FnOnce(Result<(), String>) + Send>,
    },
    Close {
        id: String,
        reply: Box<dyn FnOnce() + Send>,
    },
    CloseAll {
        reply: mpsc::Sender<()>,
    },
    Exited {
        id: String,
        generation: u64,
    },
    #[cfg(test)]
    ActiveCount {
        reply: mpsc::Sender<usize>,
    },
    Shutdown {
        reply: mpsc::Sender<()>,
    },
}

/// Manages active external canvas companion processes (`morph-webview`) on a long-lived worker
/// thread that serializes window lifecycle and owns child processes for `PR_SET_PDEATHSIG`.
pub struct CanvasManager {
    tx: Mutex<Option<mpsc::Sender<Request>>>,
    worker: Mutex<Option<JoinHandle<()>>>,
}

fn lock<T>(m: &Mutex<T>) -> std::sync::MutexGuard<'_, T> {
    m.lock().unwrap_or_else(|e| e.into_inner())
}

/// Builds the environment for `morph-webview`: applies `backend::child_env` (stripping AppImage's
/// `APPDIR`, `APPIMAGE`, `LD_LIBRARY_PATH`, `LD_PRELOAD`, etc.) and unconditionally removes all
/// proxy variables so no proxy credentials or AppImage libraries enter the renderer process.
pub fn canvas_env(base: crate::proxy::Env) -> crate::proxy::Env {
    let cleaned = crate::backend::child_env(base);
    cleaned
        .into_iter()
        .filter(|(key, _)| !is_proxy_var(key))
        .collect()
}

fn is_proxy_var(key: &OsStr) -> bool {
    if let Some(s) = key.to_str() {
        PROXY_ENV_NAMES.iter().any(|name| s.eq_ignore_ascii_case(name))
    } else {
        false
    }
}

/// Resolves the `morph-webview` binary: `MISTERMORPH_DESKTOP_WEBVIEW_BIN` when set, otherwise
/// `morph-webview` right next to `current_exe()`.
pub fn resolve_webview_bin_from(exe: &Path, explicit: Option<&str>) -> Result<PathBuf, String> {
    if let Some(path) = explicit.map(str::trim).filter(|s| !s.is_empty()) {
        let candidate = PathBuf::from(path);
        if is_executable(&candidate) {
            return Ok(candidate);
        }
        return Err(format!("{WEBVIEW_BIN_ENV} is not executable: {}", candidate.display()));
    }
    let sibling = exe.parent().unwrap_or_else(|| Path::new(".")).join(WEBVIEW_BIN_NAME);
    if is_executable(&sibling) {
        return Ok(sibling);
    }
    Err(format!(
        "cannot find runnable {WEBVIEW_BIN_NAME} binary next to {} (or set {WEBVIEW_BIN_ENV})",
        exe.display()
    ))
}

fn is_executable(path: &Path) -> bool {
    let Ok(meta) = std::fs::metadata(path) else {
        return false;
    };
    if !meta.is_file() {
        return false;
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        meta.permissions().mode() & 0o111 != 0
    }
    #[cfg(not(unix))]
    {
        true
    }
}

#[cfg(target_os = "linux")]
fn apply_child_attrs(command: &mut Command) {
    use std::os::unix::process::CommandExt;
    // `PR_SET_PDEATHSIG` tracks the calling OS thread, so children must only be spawned from the
    // long-lived `canvas-supervisor` thread (never a transient per-call thread).
    unsafe {
        command.pre_exec(|| {
            libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM);
            Ok(())
        });
    }
}

#[cfg(not(target_os = "linux"))]
fn apply_child_attrs(_command: &mut Command) {}

enum LineRead {
    Line(String),
    TooLong,
    Eof,
}

fn read_bounded_line<R: BufRead>(reader: &mut R, max_bytes: usize) -> std::io::Result<LineRead> {
    let mut buf = Vec::new();
    let mut oversized = false;
    let mut any_bytes = false;

    loop {
        let available = reader.fill_buf()?;
        if available.is_empty() {
            if !any_bytes {
                return Ok(LineRead::Eof);
            }
            break;
        }
        any_bytes = true;

        let newline_pos = available.iter().position(|&b| b == b'\n');
        let chunk = match newline_pos {
            Some(pos) => &available[..pos],
            None => available,
        };

        if !oversized {
            if buf.len().saturating_add(chunk.len()) > max_bytes {
                oversized = true;
                buf.clear();
            } else {
                buf.extend_from_slice(chunk);
            }
        }

        let consume = match newline_pos {
            Some(pos) => pos + 1,
            None => available.len(),
        };
        reader.consume(consume);

        if newline_pos.is_some() {
            break;
        }
    }

    if oversized {
        return Ok(LineRead::TooLong);
    }
    if buf.last() == Some(&b'\r') {
        buf.pop();
    }
    match String::from_utf8(buf) {
        Ok(line) => Ok(LineRead::Line(line)),
        Err(_) => Ok(LineRead::TooLong),
    }
}

/// Serializes one outgoing JSON command line and verifies its UTF-8 byte length (before `\n`)
/// fits within [`MAX_STDIN_LINE`] (`morph-webview`'s 2 MiB stdin line limit).
pub fn encode_stdin_frame(action: &str, value: &Value) -> Result<Vec<u8>, String> {
    let mut line = serde_json::to_string(value).map_err(|e| format!("morph.canvas.{action}: serialize frame: {e}"))?;
    if line.len() > MAX_STDIN_LINE {
        return Err(format!(
            "morph.canvas.{action}: frame exceeds maximum size ({} bytes > {MAX_STDIN_LINE} bytes)",
            line.len()
        ));
    }
    line.push('\n');
    Ok(line.into_bytes())
}

fn spawn_stdin_writer(
    mut stdin: ChildStdin,
    queued_bytes: Arc<AtomicUsize>,
    writer_closed: Arc<AtomicBool>,
    closing: Arc<AtomicBool>,
) -> mpsc::Sender<WriteCmd> {
    let (tx, rx) = mpsc::channel::<WriteCmd>();
    let _ = std::thread::Builder::new().name("canvas-stdin".into()).spawn(move || {
        while let Ok(cmd) = rx.recv() {
            match cmd {
                WriteCmd::Data(bytes) => {
                    let len = bytes.len();
                    if closing.load(Ordering::SeqCst) {
                        queued_bytes.fetch_sub(len, Ordering::SeqCst);
                        continue;
                    }
                    let res = stdin.write_all(&bytes).and_then(|()| stdin.flush());
                    queued_bytes.fetch_sub(len, Ordering::SeqCst);
                    if res.is_err() {
                        writer_closed.store(true, Ordering::SeqCst);
                        break;
                    }
                }
                WriteCmd::Close(bytes) => {
                    let _ = stdin.write_all(&bytes).and_then(|()| stdin.flush());
                    break;
                }
            }
        }
        writer_closed.store(true, Ordering::SeqCst);
        drop(stdin);
    });
    tx
}

fn enqueue_frame(window: &CanvasWindow, bytes: Vec<u8>) -> Result<(), String> {
    if window.closing.load(Ordering::SeqCst) || window.writer_closed.load(Ordering::SeqCst) {
        return Err("canvas window is closed".to_owned());
    }
    let Some(tx) = &window.writer else {
        return Err("canvas window is closed".to_owned());
    };
    let len = bytes.len();
    let prev = window.queued_bytes.fetch_add(len, Ordering::SeqCst);
    if prev.saturating_add(len) > MAX_QUEUED_STDIN_BYTES {
        window.queued_bytes.fetch_sub(len, Ordering::SeqCst);
        return Err("canvas window stdin queue is full".to_owned());
    }
    if tx.send(WriteCmd::Data(bytes)).is_err() {
        window.queued_bytes.fetch_sub(len, Ordering::SeqCst);
        window.writer_closed.store(true, Ordering::SeqCst);
        return Err("canvas window is closed".to_owned());
    }
    Ok(())
}

fn child_has_exited(child: &Mutex<ChildState>) -> bool {
    lock(child).has_exited()
}

fn reap_with_deadline(child: &Mutex<ChildState>, deadline: Instant) -> Option<ExitStatus> {
    loop {
        {
            let mut guard = lock(child);
            if guard.has_exited() {
                return guard.exit_status;
            }
            if Instant::now() >= deadline {
                return guard.kill_and_wait();
            }
        }
        std::thread::sleep(Duration::from_millis(15));
    }
}

/// Gracefully closes and reaps `windows` within a single shared [`SHUTDOWN_TIMEOUT`] budget that
/// covers queueing `close`, dropping `stdin`, and waiting for exit (falling back to `SIGKILL` +
/// `wait` when a wedged child has stopped reading a full pipe).
fn shutdown_windows(mut windows: Vec<CanvasWindow>) {
    if windows.is_empty() {
        return;
    }
    let deadline = Instant::now() + SHUTDOWN_TIMEOUT;
    let close_frame = encode_stdin_frame("close", &json!({ "type": "close" })).ok();
    for window in &mut windows {
        window.closing.store(true, Ordering::SeqCst);
        if let Some(tx) = window.writer.take() {
            if let Some(bytes) = &close_frame {
                let _ = tx.send(WriteCmd::Close(bytes.clone()));
            }
            drop(tx);
        }
    }

    loop {
        let mut any_alive = false;
        let expired = Instant::now() >= deadline;
        for window in &windows {
            let mut guard = lock(&window.child);
            if guard.has_exited() {
                continue;
            }
            if expired {
                let _ = guard.kill_and_wait();
            } else {
                any_alive = true;
            }
        }
        if !any_alive {
            break;
        }
        std::thread::sleep(Duration::from_millis(15));
    }
}

struct StderrCapture {
    buf: Arc<Mutex<Vec<u8>>>,
    done: mpsc::Receiver<()>,
}

impl StderrCapture {
    fn collect(self, log: &DesktopLog) -> String {
        let _ = self.done.recv_timeout(STDERR_DRAIN_TIMEOUT);
        let raw = String::from_utf8_lossy(&lock(&self.buf)).into_owned();
        log.redactor().text(raw.trim())
    }
}

fn pipe_stderr(stream: Option<impl Read + Send + 'static>, log: &Arc<DesktopLog>) -> StderrCapture {
    let capture = Arc::new(Mutex::new(Vec::new()));
    let (done_tx, done_rx) = mpsc::channel();
    let Some(mut stream) = stream else {
        let _ = done_tx.send(());
        return StderrCapture {
            buf: capture,
            done: done_rx,
        };
    };
    let log = log.clone();
    let capture_writer = capture.clone();
    let _ = std::thread::Builder::new().name("canvas-stderr".into()).spawn(move || {
        let mut lines = log.redactor().lines();
        let mut buf = [0u8; 4096];
        loop {
            match stream.read(&mut buf) {
                Ok(0) | Err(_) => break,
                Ok(n) => {
                    {
                        let mut captured = lock(&capture_writer);
                        if captured.len() < MAX_STARTUP_STDERR {
                            let take = (MAX_STARTUP_STDERR - captured.len()).min(n);
                            captured.extend_from_slice(&buf[..take]);
                        }
                    }
                    let ready = lines.push(&buf[..n]);
                    if !ready.is_empty() {
                        log.output(&ready, true);
                    }
                }
            }
        }
        let rest = lines.finish();
        if !rest.is_empty() {
            log.output(&rest, true);
        }
        let _ = done_tx.send(());
    });
    StderrCapture {
        buf: capture,
        done: done_rx,
    }
}

/// Classifies a companion process that exited before emitting `{"type":"ready"}` or a structured
/// `{"type":"error"}` frame. Dynamic-linker failures (`exit 127` with `libwebkit2gtk` / GTK on
/// `stderr`) map to `missing_webkit`; other non-zero startup exits map to `load_failed`.
fn classify_startup_failure(status: Option<ExitStatus>, stderr: &str) -> Option<(&'static str, String)> {
    let detail = crate::desktop_log::compact(stderr, 1000);
    let lower = detail.to_ascii_lowercase();
    let code = status.and_then(|s| s.code());
    let mentions_webkit = lower.contains("libwebkit2gtk")
        || lower.contains("webkit2gtk")
        || lower.contains("libjavascriptcoregtk")
        || lower.contains("libgtk-3");
    let mentions_missing_lib = lower.contains("cannot open shared object")
        || lower.contains("error while loading shared libraries")
        || lower.contains("no such file")
        || lower.contains("not found");

    if (code == Some(127) && mentions_webkit)
        || (code.is_some_and(|c| c != 0) && mentions_webkit && mentions_missing_lib)
    {
        let message = if detail.is_empty() {
            "libwebkit2gtk-4.1.so.0 not found".to_owned()
        } else {
            detail
        };
        return Some(("missing_webkit", message));
    }

    if let Some(st) = status
        && !st.success()
    {
        let message = if detail.is_empty() {
            match st.code() {
                Some(c) => format!("morph-webview exited before ready (exit code {c})"),
                None => format!("morph-webview exited before ready ({st})"),
            }
        } else {
            detail
        };
        return Some(("load_failed", message));
    }

    None
}

struct SupervisorWorker {
    windows: HashMap<String, CanvasWindow>,
    next_gen: u64,
    log: Arc<DesktopLog>,
    base_env: crate::proxy::Env,
    bin_override: Option<PathBuf>,
    self_tx: mpsc::Sender<Request>,
}

impl SupervisorWorker {
    fn resolve_bin(&self) -> Result<PathBuf, String> {
        if let Some(bin) = &self.bin_override {
            if is_executable(bin) {
                return Ok(bin.clone());
            }
            return Err(format!("canvas webview binary is not executable: {}", bin.display()));
        }
        let exe = std::env::current_exe().map_err(|e| format!("resolve executable path: {e}"))?;
        let explicit = std::env::var(WEBVIEW_BIN_ENV).ok();
        resolve_webview_bin_from(&exe, explicit.as_deref())
    }

    fn handle_open(
        &mut self,
        id: &str,
        title: &str,
        html: &str,
        base_url: &str,
        emit: CanvasEmitter,
        alive: Option<&(dyn Fn() -> bool + Send)>,
    ) -> Result<(), String> {
        if alive.is_some_and(|check| !check()) {
            return Err("canvas caller stopped".to_owned());
        }
        let id = id.trim();
        if id.is_empty() {
            return Err("morph.canvas.open: id is required".to_owned());
        }
        if let Some(existing) = self.windows.remove(id) {
            shutdown_windows(vec![existing]);
        }

        let open_frame = json!({
            "type": "open",
            "title": title,
            "html": html,
            "base_url": base_url,
        });
        let open_bytes = encode_stdin_frame("open", &open_frame)?;

        let bin = self.resolve_bin()?;
        let mut command = Command::new(&bin);
        command
            .env_clear()
            .envs(canvas_env(self.base_env.clone()))
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        apply_child_attrs(&mut command);

        let mut child = command
            .spawn()
            .map_err(|e| format!("spawn {}: {e}", bin.display()))?;
        let Some(stdin) = child.stdin.take() else {
            let _ = child.kill();
            let _ = child.wait();
            return Err("failed to open morph-webview stdin".to_owned());
        };
        let Some(stdout) = child.stdout.take() else {
            let _ = child.kill();
            let _ = child.wait();
            return Err("failed to open morph-webview stdout".to_owned());
        };
        let stderr_capture = pipe_stderr(child.stderr.take(), &self.log);

        let generation = self.next_gen;
        self.next_gen += 1;
        let queued_bytes = Arc::new(AtomicUsize::new(0));
        let writer_closed = Arc::new(AtomicBool::new(false));
        let closing = Arc::new(AtomicBool::new(false));
        let child = Arc::new(Mutex::new(ChildState::new(child)));
        let writer = spawn_stdin_writer(stdin, queued_bytes.clone(), writer_closed.clone(), closing.clone());

        let window = CanvasWindow {
            generation,
            writer: Some(writer),
            queued_bytes,
            writer_closed,
            child: child.clone(),
            closing: closing.clone(),
        };

        if let Err(err) = enqueue_frame(&window, open_bytes) {
            // If `morph-webview` exited immediately (e.g. after writing a `missing_webkit` error
            // frame or failing dynamic linking before reading stdin), let the stdout reader
            // classify and deliver that error cleanly; otherwise reap the failed child right away.
            if !child_has_exited(&window.child) {
                shutdown_windows(vec![window]);
                return Err(format!("send open to morph-webview: {err}"));
            }
        }

        let canvas_id = id.to_owned();
        let log = self.log.clone();
        let notify_tx = self.self_tx.clone();
        let _ = std::thread::Builder::new().name("canvas-stdout".into()).spawn(move || {
            let mut reader = BufReader::new(stdout);
            let mut saw_ready = false;
            let mut closed_emitted = false;
            let mut error_emitted = false;
            let mut missing_webkit = false;

            loop {
                match read_bounded_line(&mut reader, MAX_STDOUT_LINE) {
                    Ok(LineRead::Line(line)) => {
                        let trimmed = line.trim();
                        if trimmed.is_empty() {
                            continue;
                        }
                        let Ok(frame) = serde_json::from_str::<Value>(trimmed) else {
                            continue;
                        };
                        match frame.get("type").and_then(Value::as_str) {
                            Some("ready") => {
                                saw_ready = true;
                            }
                            Some("message") => {
                                if let Some(data) = frame.get("data").and_then(Value::as_str)
                                    && data.len() <= CANVAS_MESSAGE_MAX
                                {
                                    emit("morph.canvas.message", json!({ "id": canvas_id, "data": data }));
                                }
                            }
                            Some("error") => {
                                let code = frame.get("code").and_then(Value::as_str).unwrap_or("load_failed");
                                let message = frame.get("message").and_then(Value::as_str).unwrap_or("");
                                error_emitted = true;
                                if code == "missing_webkit" {
                                    missing_webkit = true;
                                }
                                log.line(&format!("desktop_canvas error id={canvas_id} code={code} message={message}"));
                                emit(
                                    "morph.canvas.error",
                                    json!({ "id": canvas_id, "code": code, "message": message }),
                                );
                            }
                            Some("closed") => {
                                if !closed_emitted && !closing.load(Ordering::SeqCst) {
                                    closed_emitted = true;
                                    emit("morph.canvas.closed", json!({ "id": canvas_id }));
                                }
                            }
                            _ => {}
                        }
                    }
                    Ok(LineRead::TooLong) => continue,
                    Ok(LineRead::Eof) | Err(_) => break,
                }
            }

            // Reap the child within a bounded deadline if explicit shutdown hasn't already done so.
            let exit_status = reap_with_deadline(&child, Instant::now() + SHUTDOWN_TIMEOUT);
            let _ = notify_tx.send(Request::Exited {
                id: canvas_id.clone(),
                generation,
            });
            if closing.load(Ordering::SeqCst) || closed_emitted {
                return;
            }
            if !saw_ready && !error_emitted {
                let stderr_detail = stderr_capture.collect(&log);
                if let Some((code, message)) = classify_startup_failure(exit_status, &stderr_detail) {
                    log.line(&format!("desktop_canvas error id={canvas_id} code={code} message={message}"));
                    emit(
                        "morph.canvas.error",
                        json!({ "id": canvas_id, "code": code, "message": message }),
                    );
                    return;
                }
            }
            if !missing_webkit && (saw_ready || !error_emitted) {
                emit("morph.canvas.closed", json!({ "id": canvas_id }));
            }
        });

        self.windows.insert(id.to_owned(), window);
        Ok(())
    }

    fn handle_send(&mut self, action: &str, id: &str, payload: Value) -> Result<(), String> {
        let bytes = encode_stdin_frame(action, &payload)?;
        let Some(window) = self.windows.get(id) else {
            return Err(format!("canvas window not open: {id}"));
        };
        if child_has_exited(&window.child) {
            self.windows.remove(id);
            return Err(format!("canvas window not open: {id}"));
        }
        match enqueue_frame(window, bytes) {
            Ok(()) => Ok(()),
            Err(err) => {
                if child_has_exited(&window.child) || window.writer_closed.load(Ordering::SeqCst) {
                    self.windows.remove(id);
                    return Err(format!("canvas window not open: {id}"));
                }
                Err(err)
            }
        }
    }

    fn handle_close(&mut self, id: &str) {
        if let Some(window) = self.windows.remove(id) {
            shutdown_windows(vec![window]);
        }
    }

    fn handle_close_all(&mut self) {
        let drained: Vec<CanvasWindow> = self.windows.drain().map(|(_, w)| w).collect();
        shutdown_windows(drained);
    }

    fn run(mut self, rx: mpsc::Receiver<Request>) {
        while let Ok(request) = rx.recv() {
            match request {
                Request::Open {
                    id,
                    title,
                    html,
                    base_url,
                    emit,
                    alive,
                    reply,
                } => {
                    reply(self.handle_open(&id, &title, &html, &base_url, emit, alive.as_deref()));
                }
                Request::Post { id, data, reply } => {
                    reply(self.handle_send("post", &id, json!({ "type": "post", "data": data })));
                }
                Request::Focus { id, reply } => {
                    reply(self.handle_send("focus", &id, json!({ "type": "focus" })));
                }
                Request::Close { id, reply } => {
                    self.handle_close(&id);
                    reply();
                }
                Request::CloseAll { reply } => {
                    self.handle_close_all();
                    let _ = reply.send(());
                }
                Request::Exited { id, generation } => {
                    if self.windows.get(&id).is_some_and(|w| w.generation == generation) {
                        self.windows.remove(&id);
                    }
                }
                #[cfg(test)]
                Request::ActiveCount { reply } => {
                    self.windows.retain(|_, w| !child_has_exited(&w.child));
                    let _ = reply.send(self.windows.len());
                }
                Request::Shutdown { reply } => {
                    self.handle_close_all();
                    let _ = reply.send(());
                    break;
                }
            }
        }
        self.handle_close_all();
    }
}

impl CanvasManager {
    pub fn new(log: Arc<DesktopLog>, base_env: crate::proxy::Env) -> Self {
        Self::spawn_worker(log, base_env, None)
    }

    #[cfg(test)]
    pub fn with_bin(log: Arc<DesktopLog>, base_env: crate::proxy::Env, bin: PathBuf) -> Self {
        Self::spawn_worker(log, base_env, Some(bin))
    }

    fn spawn_worker(log: Arc<DesktopLog>, base_env: crate::proxy::Env, bin_override: Option<PathBuf>) -> Self {
        let (tx, rx) = mpsc::channel::<Request>();
        let worker_tx = tx.clone();
        let handle = std::thread::Builder::new()
            .name("canvas-supervisor".into())
            .spawn(move || {
                let worker = SupervisorWorker {
                    windows: HashMap::new(),
                    next_gen: 1,
                    log,
                    base_env,
                    bin_override,
                    self_tx: worker_tx,
                };
                worker.run(rx);
            })
            .expect("spawn canvas-supervisor thread");
        CanvasManager {
            tx: Mutex::new(Some(tx)),
            worker: Mutex::new(Some(handle)),
        }
    }

    fn send(&self, req: Request) -> Result<(), String> {
        let guard = lock(&self.tx);
        let Some(tx) = guard.as_ref() else {
            return Err("canvas supervisor stopped".to_owned());
        };
        tx.send(req).map_err(|_| "canvas supervisor stopped".to_owned())
    }

    /// Asynchronously opens (or replaces) a companion WebView window for `id` without blocking
    /// the calling thread. If `alive` returns `false` by the time the supervisor thread dequeues
    /// the request (e.g. the requesting engine already stopped), no child process is spawned.
    pub fn open_async(
        &self,
        id: String,
        title: String,
        html: String,
        base_url: String,
        emit: CanvasEmitter,
        alive: impl Fn() -> bool + Send + 'static,
        reply: impl FnOnce(Result<(), String>) + Send + 'static,
    ) {
        let reply = Arc::new(Mutex::new(Some(reply)));
        let reply_err = reply.clone();
        if let Err(err) = self.send(Request::Open {
            id,
            title,
            html,
            base_url,
            emit,
            alive: Some(Box::new(alive)),
            reply: Box::new(move |r| {
                if let Some(cb) = lock(&reply).take() {
                    cb(r);
                }
            }),
        }) && let Some(cb) = lock(&reply_err).take()
        {
            cb(Err(err));
        }
    }

    /// Opens (or replaces) a companion WebView window for `id` and waits for the result.
    #[cfg(test)]
    pub fn open(&self, id: &str, title: &str, html: &str, base_url: &str, emit: CanvasEmitter) -> Result<(), String> {
        let (tx, rx) = mpsc::channel();
        self.send(Request::Open {
            id: id.to_owned(),
            title: title.to_owned(),
            html: html.to_owned(),
            base_url: base_url.to_owned(),
            emit,
            alive: None,
            reply: Box::new(move |res| {
                let _ = tx.send(res);
            }),
        })?;
        rx.recv().map_err(|_| "canvas supervisor stopped".to_owned())?
    }

    /// Asynchronously posts a raw JSON string to the canvas page's `window` `message` event off
    /// the calling thread.
    pub fn post_async(&self, id: String, data: String, reply: impl FnOnce(Result<(), String>) + Send + 'static) {
        let reply = Arc::new(Mutex::new(Some(reply)));
        let reply_err = reply.clone();
        if let Err(err) = self.send(Request::Post {
            id,
            data,
            reply: Box::new(move |res| {
                if let Some(cb) = lock(&reply).take() {
                    cb(res);
                }
            }),
        }) && let Some(cb) = lock(&reply_err).take()
        {
            cb(Err(err));
        }
    }

    /// Posts a raw JSON string to the canvas page's `window` `message` event.
    #[cfg(test)]
    pub fn post(&self, id: &str, data: &str) -> Result<(), String> {
        let (tx, rx) = mpsc::channel();
        self.post_async(id.to_owned(), data.to_owned(), move |res| {
            let _ = tx.send(res);
        });
        rx.recv().map_err(|_| "canvas supervisor stopped".to_owned())?
    }

    /// Asynchronously brings the companion window to the front off the calling thread.
    pub fn focus_async(&self, id: String, reply: impl FnOnce(Result<(), String>) + Send + 'static) {
        let reply = Arc::new(Mutex::new(Some(reply)));
        let reply_err = reply.clone();
        if let Err(err) = self.send(Request::Focus {
            id,
            reply: Box::new(move |res| {
                if let Some(cb) = lock(&reply).take() {
                    cb(res);
                }
            }),
        }) && let Some(cb) = lock(&reply_err).take()
        {
            cb(Err(err));
        }
    }

    /// Brings the companion window to the front.
    #[cfg(test)]
    pub fn focus(&self, id: &str) -> Result<(), String> {
        let (tx, rx) = mpsc::channel();
        self.focus_async(id.to_owned(), move |res| {
            let _ = tx.send(res);
        });
        rx.recv().map_err(|_| "canvas supervisor stopped".to_owned())?
    }

    /// Asynchronously closes a single companion window off the calling thread.
    pub fn close_async(&self, id: String, reply: impl FnOnce() + Send + 'static) {
        let reply = Arc::new(Mutex::new(Some(reply)));
        let reply_err = reply.clone();
        if self
            .send(Request::Close {
                id,
                reply: Box::new(move || {
                    if let Some(cb) = lock(&reply).take() {
                        cb();
                    }
                }),
            })
            .is_err()
            && let Some(cb) = lock(&reply_err).take()
        {
            cb();
        }
    }

    /// Closes a single companion window cleanly.
    #[cfg(test)]
    pub fn close(&self, id: &str) {
        let (tx, rx) = mpsc::channel();
        self.close_async(id.to_owned(), move || {
            let _ = tx.send(());
        });
        let _ = rx.recv();
    }

    /// Closes and reaps every open companion window (called on app quit and `Shell::restart`).
    pub fn close_all(&self) {
        let (tx, rx) = mpsc::channel();
        if self.send(Request::CloseAll { reply: tx }).is_ok() {
            let _ = rx.recv();
        }
    }

    #[cfg(test)]
    pub fn active_count(&self) -> usize {
        let (tx, rx) = mpsc::channel();
        if self.send(Request::ActiveCount { reply: tx }).is_ok() {
            rx.recv().unwrap_or(0)
        } else {
            0
        }
    }
}

impl Drop for CanvasManager {
    fn drop(&mut self) {
        let tx = lock(&self.tx).take();
        if let Some(tx) = tx {
            let (done_tx, done_rx) = mpsc::channel();
            if tx.send(Request::Shutdown { reply: done_tx }).is_ok() {
                let _ = done_rx.recv();
            }
            drop(tx);
        }
        if let Some(handle) = lock(&self.worker).take() {
            let _ = handle.join();
        }
    }
}

#[cfg(test)]
mod tests {
    use std::sync::mpsc;

    use super::*;

    fn write_script(dir: &Path, name: &str, body: &str) -> PathBuf {
        let path = dir.join(name);
        std::fs::write(&path, body).unwrap();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mut perms = std::fs::metadata(&path).unwrap().permissions();
            perms.set_mode(0o755);
            std::fs::set_permissions(&path, perms).unwrap();
        }
        path
    }

    fn collector() -> (CanvasEmitter, mpsc::Receiver<(String, Value)>) {
        let (tx, rx) = mpsc::channel();
        let emit: CanvasEmitter = Arc::new(move |event, payload| {
            let _ = tx.send((event.to_owned(), payload));
        });
        (emit, rx)
    }

    fn recv_event(rx: &mpsc::Receiver<(String, Value)>) -> (String, Value) {
        rx.recv_timeout(Duration::from_secs(5)).expect("timed out waiting for canvas event")
    }

    #[cfg(unix)]
    fn pid_is_alive(pid: i32) -> bool {
        unsafe { libc::kill(pid, 0) == 0 }
    }

    #[test]
    fn canvas_env_strips_appimage_and_all_proxy_variables() {
        let base: crate::proxy::Env = vec![
            ("APPDIR".into(), "/tmp/.mount_MrMorph".into()),
            ("APPIMAGE".into(), "/opt/MrMorph.AppImage".into()),
            ("APPDIR_EXEC_PATH".into(), "/tmp/.mount_MrMorph/usr/bin/MrMorph".into()),
            ("ARGV0".into(), "MrMorph".into()),
            ("OWD".into(), "/home/user".into()),
            ("LD_LIBRARY_PATH".into(), "/tmp/.mount_MrMorph/usr/lib".into()),
            ("LD_PRELOAD".into(), "/tmp/evil.so".into()),
            ("HTTP_PROXY".into(), "http://user:secret@proxy:8080".into()),
            ("HTTPS_PROXY".into(), "http://user:secret@proxy:8080".into()),
            ("ALL_PROXY".into(), "socks5://user:secret@proxy:1080".into()),
            ("NO_PROXY".into(), "localhost".into()),
            ("http_proxy".into(), "http://user:secret@proxy:8080".into()),
            ("https_proxy".into(), "http://user:secret@proxy:8080".into()),
            ("all_proxy".into(), "socks5://user:secret@proxy:1080".into()),
            ("no_proxy".into(), "localhost".into()),
            (crate::proxy::MARKER_ENV.into(), "1".into()),
            ("WAYLAND_DISPLAY".into(), "wayland-0".into()),
            ("DISPLAY".into(), ":0".into()),
            ("PATH".into(), "/usr/bin:/bin".into()),
        ];

        let cleaned = canvas_env(base);
        let keys: Vec<String> = cleaned.iter().map(|(k, _)| k.to_string_lossy().into_owned()).collect();
        for forbidden in [
            "APPDIR",
            "APPIMAGE",
            "APPDIR_EXEC_PATH",
            "ARGV0",
            "OWD",
            "LD_LIBRARY_PATH",
            "LD_PRELOAD",
            "HTTP_PROXY",
            "HTTPS_PROXY",
            "ALL_PROXY",
            "NO_PROXY",
            "http_proxy",
            "https_proxy",
            "all_proxy",
            "no_proxy",
            crate::proxy::MARKER_ENV,
        ] {
            assert!(!keys.iter().any(|k| k == forbidden), "expected {forbidden} to be stripped, got {keys:?}");
        }
        assert!(keys.iter().any(|k| k == "WAYLAND_DISPLAY"));
        assert!(keys.iter().any(|k| k == "DISPLAY"));
        assert!(keys.iter().any(|k| k == "PATH"));
    }

    #[test]
    fn resolves_sibling_or_env_override() {
        let dir = tempfile::tempdir().unwrap();
        let fake_exe = dir.path().join("MrMorph");
        std::fs::write(&fake_exe, b"").unwrap();
        let sibling = write_script(dir.path(), WEBVIEW_BIN_NAME, "#!/bin/sh\nexit 0\n");
        let override_bin = write_script(dir.path(), "custom-webview", "#!/bin/sh\nexit 0\n");

        assert_eq!(resolve_webview_bin_from(&fake_exe, None).unwrap(), sibling);
        assert_eq!(
            resolve_webview_bin_from(&fake_exe, Some(override_bin.to_str().unwrap())).unwrap(),
            override_bin
        );
        assert!(resolve_webview_bin_from(&fake_exe, Some("/nonexistent/morph-webview")).is_err());
    }

    #[cfg(unix)]
    #[test]
    fn ipc_roundtrip_and_env_stripping_with_fake_binary() {
        let dir = tempfile::tempdir().unwrap();
        let log_file = dir.path().join("commands.log");
        let script = write_script(
            dir.path(),
            "fake-webview",
            &format!(
                r#"#!/bin/sh
echo '{{"type":"ready"}}'
echo "{{\"type\":\"message\",\"data\":\"env:APPDIR=$APPDIR;HTTP_PROXY=$HTTP_PROXY;http_proxy=$http_proxy;KEEP=$KEEP_ME\"}}"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "{log}"
  case "$line" in
    *'"type":"post"'*)
      echo '{{"type":"message","data":"got-post"}}'
      ;;
    *'"type":"focus"'*)
      echo '{{"type":"message","data":"got-focus"}}'
      ;;
    *'"type":"close"'*)
      echo '{{"type":"closed"}}'
      exit 0
      ;;
  esac
done
"#,
                log = log_file.display()
            ),
        );

        let mut env: crate::proxy::Env = std::env::vars_os().collect();
        env.push(("APPDIR".into(), "/tmp/.mount_test".into()));
        env.push(("APPIMAGE".into(), "/tmp/test.AppImage".into()));
        env.push(("LD_LIBRARY_PATH".into(), "/tmp/.mount_test/usr/lib".into()));
        env.push(("HTTP_PROXY".into(), "http://secret@proxy:8080".into()));
        env.push(("http_proxy".into(), "http://secret@proxy:8080".into()));
        env.push(("KEEP_ME".into(), "alive".into()));

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), env, script);
        let (emit, rx) = collector();

        mgr.open("c1", "Board", "<p>Hi</p>", "https://c1.plugin-canvas.invalid/", emit).unwrap();
        assert_eq!(mgr.active_count(), 1);

        let (ev, payload) = recv_event(&rx);
        assert_eq!(ev, "morph.canvas.message");
        assert_eq!(payload["id"], "c1");
        assert_eq!(payload["data"], "env:APPDIR=;HTTP_PROXY=;http_proxy=;KEEP=alive");

        mgr.post("c1", r#"{"type":"init"}"#).unwrap();
        let (ev, payload) = recv_event(&rx);
        assert_eq!(ev, "morph.canvas.message");
        assert_eq!(payload["data"], "got-post");

        mgr.focus("c1").unwrap();
        let (ev, payload) = recv_event(&rx);
        assert_eq!(ev, "morph.canvas.message");
        assert_eq!(payload["data"], "got-focus");

        mgr.close("c1");
        assert_eq!(mgr.active_count(), 0);

        let logged = std::fs::read_to_string(&log_file).unwrap();
        assert!(logged.contains(r#""type":"open""#));
        assert!(logged.contains(r#""type":"post""#));
        assert!(logged.contains(r#""type":"focus""#));
        assert!(logged.contains(r#""type":"close""#));
    }

    #[cfg(unix)]
    #[test]
    fn enforces_64kb_message_cap_and_keeps_stream_aligned() {
        let dir = tempfile::tempdir().unwrap();
        let script = write_script(
            dir.path(),
            "cap-webview",
            r#"#!/usr/bin/env python3
import json, sys
max_bytes = 64 * 1024
print(json.dumps({"type": "ready"}), flush=True)
print(json.dumps({"type": "message", "data": "a" * max_bytes}), flush=True)
print(json.dumps({"type": "message", "data": "b" * (max_bytes + 1)}), flush=True)
print(json.dumps({"type": "message", "data": "after-oversized"}), flush=True)
print(json.dumps({"type": "closed"}), flush=True)
"#,
        );

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), std::env::vars_os().collect(), script);
        let (emit, rx) = collector();
        mgr.open("c-cap", "Cap", "<p/>", "https://c1.plugin-canvas.invalid/", emit).unwrap();

        let (ev1, p1) = recv_event(&rx);
        assert_eq!(ev1, "morph.canvas.message");
        assert_eq!(p1["data"].as_str().unwrap().len(), CANVAS_MESSAGE_MAX);

        let (ev2, p2) = recv_event(&rx);
        assert_eq!(ev2, "morph.canvas.message");
        assert_eq!(p2["data"], "after-oversized");

        let (ev3, p3) = recv_event(&rx);
        assert_eq!(ev3, "morph.canvas.closed");
        assert_eq!(p3["id"], "c-cap");
    }

    #[cfg(unix)]
    #[test]
    fn missing_webkit_emits_error_without_spurious_closed_event() {
        let dir = tempfile::tempdir().unwrap();
        let script = write_script(
            dir.path(),
            "missing-webkit",
            r#"#!/bin/sh
echo '{"type":"error","code":"missing_webkit","message":"libwebkit2gtk-4.1.so.0 not found"}'
exit 0
"#,
        );

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), std::env::vars_os().collect(), script);
        let (emit, rx) = collector();
        mgr.open("c-miss", "Board", "<p/>", "https://c1.plugin-canvas.invalid/", emit).unwrap();

        let (ev, payload) = recv_event(&rx);
        assert_eq!(ev, "morph.canvas.error");
        assert_eq!(payload["id"], "c-miss");
        assert_eq!(payload["code"], "missing_webkit");

        // No trailing `morph.canvas.closed` should overwrite the missing_webkit state.
        assert!(rx.recv_timeout(Duration::from_millis(200)).is_err());
        assert_eq!(mgr.active_count(), 0);
    }

    #[cfg(unix)]
    #[test]
    fn close_all_tears_down_all_windows_on_quit_or_restart() {
        let dir = tempfile::tempdir().unwrap();
        let script = write_script(
            dir.path(),
            "long-lived-webview",
            r#"#!/bin/sh
echo '{"type":"ready"}'
while IFS= read -r line; do
  case "$line" in
    *'"type":"close"'*)
      exit 0
      ;;
  esac
done
"#,
        );

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), std::env::vars_os().collect(), script);
        let (emit1, _rx1) = collector();
        let (emit2, _rx2) = collector();
        mgr.open("w1", "One", "<p>1</p>", "https://c1.plugin-canvas.invalid/", emit1).unwrap();
        mgr.open("w2", "Two", "<p>2</p>", "https://c2.plugin-canvas.invalid/", emit2).unwrap();
        assert_eq!(mgr.active_count(), 2);

        mgr.close_all();
        assert_eq!(mgr.active_count(), 0);
        assert!(mgr.post("w1", "{}").is_err());
        assert!(mgr.focus("w2").is_err());
    }

    #[cfg(unix)]
    #[test]
    fn concurrent_open_replace_and_close_leave_zero_orphaned_processes() {
        let dir = tempfile::tempdir().unwrap();
        let pids_file = dir.path().join("spawned.pids");
        let script = write_script(
            dir.path(),
            "race-webview",
            &format!(
                r#"#!/bin/sh
printf '%s\n' "$$" >> "{pids}"
echo '{{"type":"ready"}}'
while IFS= read -r line; do
  case "$line" in
    *'"type":"close"'*)
      exit 0
      ;;
  esac
done
"#,
                pids = pids_file.display()
            ),
        );

        let mgr = Arc::new(CanvasManager::with_bin(
            Arc::new(DesktopLog::none()),
            std::env::vars_os().collect(),
            script,
        ));

        let mut threads = Vec::new();
        for i in 0..8 {
            let mgr = mgr.clone();
            threads.push(std::thread::spawn(move || {
                let (emit, _rx) = collector();
                let _ = mgr.open("same-id", &format!("Win {i}"), "<p>race</p>", "https://c1.plugin-canvas.invalid/", emit);
                if i % 2 == 1 {
                    mgr.close("same-id");
                }
            }));
        }
        for t in threads {
            t.join().unwrap();
        }

        mgr.close_all();
        assert_eq!(mgr.active_count(), 0);

        let pids_raw = std::fs::read_to_string(&pids_file).unwrap_or_default();
        let pids: Vec<i32> = pids_raw.lines().filter_map(|l| l.trim().parse::<i32>().ok()).collect();
        assert!(!pids.is_empty(), "expected at least one child process to have spawned");
        for pid in pids {
            assert!(!pid_is_alive(pid), "spawned child pid {pid} leaked as an orphan");
        }
    }

    #[cfg(unix)]
    #[test]
    fn shutdown_kills_and_reaps_wedged_child_with_full_stdin_pipe_within_deadline() {
        let dir = tempfile::tempdir().unwrap();
        let pid_file = dir.path().join("wedged.pid");
        // Ignore SIGTERM and never read stdin so the OS pipe buffer fills completely.
        let script = write_script(
            dir.path(),
            "wedged-webview",
            &format!(
                r#"#!/bin/sh
trap '' TERM
printf '%s\n' "$$" > "{pid}"
echo '{{"type":"ready"}}'
while :; do
  sleep 1
done
"#,
                pid = pid_file.display()
            ),
        );

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), std::env::vars_os().collect(), script);
        let (emit, _rx) = collector();
        mgr.open("wedged", "Wedged", "<p>Hi</p>", "https://c1.plugin-canvas.invalid/", emit)
            .unwrap();

        let deadline = Instant::now() + Duration::from_secs(3);
        let pid: i32 = loop {
            if let Ok(raw) = std::fs::read_to_string(&pid_file)
                && let Ok(parsed) = raw.trim().parse::<i32>()
            {
                break parsed;
            }
            assert!(Instant::now() < deadline, "wedged script never wrote pid");
            std::thread::sleep(Duration::from_millis(10));
        };
        assert!(pid_is_alive(pid));

        // Flood more than 2 MiB into stdin so the kernel pipe buffer is 100% full and the writer
        // thread blocks inside `write_all`.
        let chunk = "x".repeat(128 * 1024);
        for _ in 0..20 {
            let _ = mgr.post("wedged", &chunk);
        }
        std::thread::sleep(Duration::from_millis(50));

        let started = Instant::now();
        mgr.close_all();
        let elapsed = started.elapsed();

        assert!(
            elapsed < Duration::from_secs(2),
            "close_all took {elapsed:?}; expected bounded ~500ms shutdown"
        );
        assert_eq!(mgr.active_count(), 0);
        assert!(!pid_is_alive(pid), "wedged child pid {pid} must be killed and reaped");
    }

    #[cfg(unix)]
    #[test]
    fn rejects_outgoing_frames_past_2mib_cap_and_reaps_existing_window() {
        let dir = tempfile::tempdir().unwrap();
        let pid_file = dir.path().join("first.pid");
        let script = write_script(
            dir.path(),
            "size-webview",
            &format!(
                r#"#!/bin/sh
printf '%s\n' "$$" >> "{pid}"
echo '{{"type":"ready"}}'
while IFS= read -r line; do
  case "$line" in
    *'"type":"post"'*)
      echo '{{"type":"message","data":"post-ok"}}'
      ;;
    *'"type":"close"'*)
      exit 0
      ;;
  esac
done
"#,
                pid = pid_file.display()
            ),
        );

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), std::env::vars_os().collect(), script);
        let (emit1, _rx1) = collector();
        mgr.open("c-size", "Small", "<p>ok</p>", "https://c1.plugin-canvas.invalid/", emit1)
            .unwrap();
        assert_eq!(mgr.active_count(), 1);

        let wait_pid = Instant::now() + Duration::from_secs(3);
        let first_pid: i32 = loop {
            if let Ok(raw) = std::fs::read_to_string(&pid_file)
                && let Some(parsed) = raw.lines().next().and_then(|l| l.trim().parse::<i32>().ok())
            {
                break parsed;
            }
            assert!(Instant::now() < wait_pid, "first window never wrote pid");
            std::thread::sleep(Duration::from_millis(10));
        };

        // 1.1 MiB raw HTML containing quotes escapes past 2.2 MiB in JSON (> MAX_STDIN_LINE = 2 MiB).
        let escaped_heavy_html = "\"".repeat(1_100_000);
        assert_eq!(escaped_heavy_html.len(), 1_100_000);
        let (emit2, _rx2) = collector();
        let open_err = mgr
            .open("c-size", "TooBig", &escaped_heavy_html, "https://c1.plugin-canvas.invalid/", emit2)
            .expect_err("expected oversized JSON open frame to be rejected");
        assert!(open_err.contains("exceeds maximum size"), "unexpected error: {open_err}");
        assert_eq!(mgr.active_count(), 0);
        assert!(!pid_is_alive(first_pid), "previous process must be reaped when replacement open fails");

        // Open a fresh valid window and verify oversized `post` is rejected cleanly without
        // breaking subsequent valid `post` frames.
        let (emit3, rx3) = collector();
        mgr.open("c-post", "Valid", "<p>ok</p>", "https://c1.plugin-canvas.invalid/", emit3)
            .unwrap();
        let post_err = mgr
            .post("c-post", &"\"".repeat(1_100_000))
            .expect_err("expected oversized JSON post frame to be rejected");
        assert!(post_err.contains("exceeds maximum size"), "unexpected error: {post_err}");

        mgr.post("c-post", r#"{"type":"init"}"#).unwrap();
        let (ev, payload) = recv_event(&rx3);
        assert_eq!(ev, "morph.canvas.message");
        assert_eq!(payload["data"], "post-ok");
        mgr.close("c-post");
    }

    #[cfg(unix)]
    #[test]
    fn missing_webkit_linker_exit_127_before_ready_emits_error_with_stderr_detail() {
        let dir = tempfile::tempdir().unwrap();
        let script = write_script(
            dir.path(),
            "ld-missing-webkit",
            r#"#!/bin/sh
echo 'morph-webview: error while loading shared libraries: libwebkit2gtk-4.1.so.0: cannot open shared object file: No such file or directory' >&2
exit 127
"#,
        );

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), std::env::vars_os().collect(), script);
        let (emit, rx) = collector();
        mgr.open("c-ld127", "Board", "<p/>", "https://c1.plugin-canvas.invalid/", emit)
            .unwrap();

        let (ev, payload) = recv_event(&rx);
        assert_eq!(ev, "morph.canvas.error");
        assert_eq!(payload["id"], "c-ld127");
        assert_eq!(payload["code"], "missing_webkit");
        let msg = payload["message"].as_str().unwrap_or("");
        assert!(msg.contains("libwebkit2gtk-4.1.so.0"), "expected linker detail, got {msg:?}");
        assert!(msg.contains("cannot open shared object file"), "expected linker detail, got {msg:?}");

        // Must not overwrite `missing_webkit` with a trailing `morph.canvas.closed`.
        assert!(rx.recv_timeout(Duration::from_millis(200)).is_err());
        assert_eq!(mgr.active_count(), 0);
    }

    #[cfg(unix)]
    #[test]
    fn crash_before_ready_emits_load_failed_with_stderr_instead_of_closed() {
        let dir = tempfile::tempdir().unwrap();
        let script = write_script(
            dir.path(),
            "crash-before-ready",
            r#"#!/bin/sh
echo 'cannot open display: :99' >&2
exit 1
"#,
        );

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), std::env::vars_os().collect(), script);
        let (emit, rx) = collector();
        mgr.open("c-crash", "Board", "<p/>", "https://c1.plugin-canvas.invalid/", emit)
            .unwrap();

        let (ev, payload) = recv_event(&rx);
        assert_eq!(ev, "morph.canvas.error");
        assert_eq!(payload["id"], "c-crash");
        assert_eq!(payload["code"], "load_failed");
        let msg = payload["message"].as_str().unwrap_or("");
        assert!(msg.contains("cannot open display"), "expected stderr detail, got {msg:?}");

        assert!(rx.recv_timeout(Duration::from_millis(200)).is_err());
        assert_eq!(mgr.active_count(), 0);
    }

    #[cfg(unix)]
    #[test]
    fn exit_after_ready_without_closed_frame_still_emits_closed() {
        let dir = tempfile::tempdir().unwrap();
        let script = write_script(
            dir.path(),
            "ready-then-exit",
            r#"#!/bin/sh
echo '{"type":"ready"}'
exit 0
"#,
        );

        let mgr = CanvasManager::with_bin(Arc::new(DesktopLog::none()), std::env::vars_os().collect(), script);
        let (emit, rx) = collector();
        mgr.open("c-ready-exit", "Board", "<p/>", "https://c1.plugin-canvas.invalid/", emit)
            .unwrap();

        let (ev, payload) = recv_event(&rx);
        assert_eq!(ev, "morph.canvas.closed");
        assert_eq!(payload["id"], "c-ready-exit");
        assert_eq!(mgr.active_count(), 0);
    }
}
