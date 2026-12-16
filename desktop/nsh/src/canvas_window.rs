//! Linux standalone companion WebView manager (`morph-webview`).
//!
//! Spawns a `morph-webview` child process per plugin canvas, drives it over stdio JSON-lines IPC,
//! strips AppImage loader state and all proxy environment variables from the child, enforces the
//! 64 KiB page-message cap, and tears down all active windows on quit or restart.

use std::{
    collections::HashMap,
    ffi::OsStr,
    io::{BufRead, BufReader, Read, Write},
    path::{Path, PathBuf},
    process::{Child, ChildStdin, Command, Stdio},
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, AtomicU64, Ordering},
    },
    time::{Duration, Instant},
};

use serde_json::{Value, json};

use crate::desktop_log::DesktopLog;

/// Env override pointing to the `morph-webview` executable (primarily for tests).
pub const WEBVIEW_BIN_ENV: &str = "MISTERMORPH_DESKTOP_WEBVIEW_BIN";
/// Maximum incoming page message payload (`CANVAS_MESSAGE_MAX`, 64 KiB).
pub const CANVAS_MESSAGE_MAX: usize = 64 * 1024;
/// Maximum stdout JSON line read from `morph-webview` (128 KiB).
pub const MAX_STDOUT_LINE: usize = 128 * 1024;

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

struct CanvasWindow {
    generation: u64,
    stdin: Arc<Mutex<Option<ChildStdin>>>,
    child: Arc<Mutex<Option<Child>>>,
    closing: Arc<AtomicBool>,
}

/// Manages active external canvas companion processes (`morph-webview`).
pub struct CanvasManager {
    windows: Arc<Mutex<HashMap<String, CanvasWindow>>>,
    next_gen: AtomicU64,
    log: Arc<DesktopLog>,
    base_env: crate::proxy::Env,
    bin_override: Option<PathBuf>,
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

fn write_json_line(stdin: &Mutex<Option<ChildStdin>>, value: &Value) -> std::io::Result<()> {
    let mut guard = lock(stdin);
    let Some(writer) = guard.as_mut() else {
        return Err(std::io::Error::new(std::io::ErrorKind::BrokenPipe, "canvas window is closed"));
    };
    let line = serde_json::to_string(value)
        .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
    writer.write_all(line.as_bytes())?;
    writer.write_all(b"\n")?;
    writer.flush()
}

fn shutdown_window(window: CanvasWindow) {
    window.closing.store(true, Ordering::SeqCst);
    let _ = write_json_line(&window.stdin, &json!({ "type": "close" }));
    // Drop stdin so EOF also triggers exit if the process missed the command.
    *lock(&window.stdin) = None;

    let mut child_guard = lock(&window.child);
    let Some(mut child) = child_guard.take() else {
        return;
    };
    drop(child_guard);

    let deadline = Instant::now() + Duration::from_millis(500);
    while Instant::now() < deadline {
        if let Ok(Some(_)) = child.try_wait() {
            return;
        }
        std::thread::sleep(Duration::from_millis(20));
    }
    let _ = child.kill();
    let _ = child.wait();
}

fn pipe_stderr(stream: Option<impl Read + Send + 'static>, log: &Arc<DesktopLog>) {
    let Some(mut stream) = stream else {
        return;
    };
    let log = log.clone();
    std::thread::spawn(move || {
        let mut lines = log.redactor().lines();
        let mut buf = [0u8; 4096];
        loop {
            match stream.read(&mut buf) {
                Ok(0) | Err(_) => break,
                Ok(n) => {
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
    });
}

impl CanvasManager {
    pub fn new(log: Arc<DesktopLog>, base_env: crate::proxy::Env) -> Self {
        CanvasManager {
            windows: Arc::new(Mutex::new(HashMap::new())),
            next_gen: AtomicU64::new(1),
            log,
            base_env,
            bin_override: None,
        }
    }

    #[cfg(test)]
    pub fn with_bin(log: Arc<DesktopLog>, base_env: crate::proxy::Env, bin: PathBuf) -> Self {
        CanvasManager {
            windows: Arc::new(Mutex::new(HashMap::new())),
            next_gen: AtomicU64::new(1),
            log,
            base_env,
            bin_override: Some(bin),
        }
    }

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

    /// Opens (or replaces) a companion WebView window for `id`.
    pub fn open(&self, id: &str, title: &str, html: &str, base_url: &str, emit: CanvasEmitter) -> Result<(), String> {
        let id = id.trim();
        if id.is_empty() {
            return Err("morph.canvas.open: id is required".to_owned());
        }
        if let Some(existing) = lock(&self.windows).remove(id) {
            shutdown_window(existing);
        }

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
        let stdin = child.stdin.take().ok_or("failed to open morph-webview stdin")?;
        let stdout = child.stdout.take().ok_or("failed to open morph-webview stdout")?;
        pipe_stderr(child.stderr.take(), &self.log);

        let generation = self.next_gen.fetch_add(1, Ordering::SeqCst);
        let stdin = Arc::new(Mutex::new(Some(stdin)));
        let child = Arc::new(Mutex::new(Some(child)));
        let closing = Arc::new(AtomicBool::new(false));

        lock(&self.windows).insert(
            id.to_owned(),
            CanvasWindow {
                generation,
                stdin: stdin.clone(),
                child: child.clone(),
                closing: closing.clone(),
            },
        );

        let windows = self.windows.clone();
        let canvas_id = id.to_owned();
        let log = self.log.clone();
        std::thread::spawn(move || {
            let mut reader = BufReader::new(stdout);
            let mut closed_emitted = false;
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
                            Some("ready") => {}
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

            // Reap the child if it hasn't been taken by explicit shutdown.
            if let Some(mut proc) = lock(&child).take() {
                let _ = proc.wait();
            }
            {
                let mut map = lock(&windows);
                if map.get(&canvas_id).is_some_and(|w| w.generation == generation) {
                    map.remove(&canvas_id);
                }
            }
            if !closed_emitted && !missing_webkit && !closing.load(Ordering::SeqCst) {
                emit("morph.canvas.closed", json!({ "id": canvas_id }));
            }
        });

        let open_frame = json!({
            "type": "open",
            "title": title,
            "html": html,
            "base_url": base_url,
        });
        if let Err(err) = write_json_line(&stdin, &open_frame) {
            // If `morph-webview` exited immediately (e.g. after writing a `missing_webkit` error
            // frame before reading stdin), let the stdout reader thread deliver that error cleanly.
            if err.kind() != std::io::ErrorKind::BrokenPipe {
                if let Some(window) = lock(&self.windows).remove(id) {
                    shutdown_window(window);
                }
                return Err(format!("send open to morph-webview: {err}"));
            }
        }

        Ok(())
    }

    /// Posts a raw JSON string to the canvas page's `window` `message` event.
    pub fn post(&self, id: &str, data: &str) -> Result<(), String> {
        let stdin = {
            let map = lock(&self.windows);
            map.get(id).map(|w| w.stdin.clone())
        };
        let Some(stdin) = stdin else {
            return Err(format!("canvas window not open: {id}"));
        };
        write_json_line(&stdin, &json!({ "type": "post", "data": data })).map_err(|e| e.to_string())
    }

    /// Brings the companion window to the front.
    pub fn focus(&self, id: &str) -> Result<(), String> {
        let stdin = {
            let map = lock(&self.windows);
            map.get(id).map(|w| w.stdin.clone())
        };
        let Some(stdin) = stdin else {
            return Err(format!("canvas window not open: {id}"));
        };
        write_json_line(&stdin, &json!({ "type": "focus" })).map_err(|e| e.to_string())
    }

    /// Closes a single companion window cleanly.
    pub fn close(&self, id: &str) {
        if let Some(window) = lock(&self.windows).remove(id) {
            shutdown_window(window);
        }
    }

    /// Closes and reaps every open companion window (called on app quit and `Shell::restart`).
    pub fn close_all(&self) {
        let drained: Vec<CanvasWindow> = {
            let mut map = lock(&self.windows);
            map.drain().map(|(_, w)| w).collect()
        };
        for window in drained {
            shutdown_window(window);
        }
    }

    #[cfg(test)]
    pub fn active_count(&self) -> usize {
        lock(&self.windows).len()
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
}
