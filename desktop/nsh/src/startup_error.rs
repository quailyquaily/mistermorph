//! What the window shows when the backend does not start (as the Wails app did).
use serde::Serialize;

#[derive(Debug, Clone, Serialize, PartialEq, Eq)]
pub struct StartupError {
    pub kind: &'static str,
    pub title: String,
    pub message: String,
    pub detail: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub log_path: String,
    /// The explicit network proxy the app runs with, by type, host and port; empty without one.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub proxy: String,
}

impl StartupError {
    pub fn classify(detail: &str, log_path: Option<&std::path::Path>) -> StartupError {
        let detail = detail.trim().to_owned();
        let (kind, message) = if detail.contains("cannot find runnable mistermorph backend binary") {
            ("backend_missing", "The bundled backend binary was not found or is not executable.")
        } else if detail.contains("exited before readiness") {
            ("backend_exited", "The backend process exited before it became ready.")
        } else if detail.contains("did not become ready before timeout") {
            ("backend_timeout", "The backend process started but did not become ready in time.")
        } else if detail.contains("start desktop console host") {
            ("backend_start_failed", "The desktop app could not launch the backend process.")
        } else if detail.contains("listen") || detail.contains("loopback") {
            ("loopback_failed", "The desktop app could not reserve a local loopback port.")
        } else {
            ("unknown", "The desktop app could not start its local backend.")
        };
        StartupError {
            kind,
            title: "MisterMorph could not start".to_owned(),
            message: message.to_owned(),
            detail,
            log_path: log_path.map(|p| p.display().to_string()).unwrap_or_default(),
            proxy: String::new(),
        }
    }

    /// A made-up failure that `classify` reads as `kind`, for `--startup-error`; none for a kind it
    /// does not know (`PREVIEW_KINDS` lists them).
    pub fn preview_detail(kind: &str) -> Option<&'static str> {
        Some(match kind {
            "backend_missing" => "preview: cannot find runnable mistermorph backend binary",
            "backend_exited" => "preview: backend exited before readiness (exit status 1)",
            "backend_timeout" => "preview: backend did not become ready before timeout",
            "backend_start_failed" => "preview: start desktop console host: permission denied",
            "loopback_failed" => "preview: listen tcp 127.0.0.1:0: address already in use",
            "unknown" => "preview: something else went wrong",
            _ => return None,
        })
    }

    /// Names the explicit network proxy the start failed under.
    pub fn with_proxy(mut self, proxy: Option<String>) -> StartupError {
        self.proxy = proxy.unwrap_or_default();
        self
    }

    /// What "Copy Diagnostics" copies.
    pub fn diagnostics(&self) -> String {
        serde_json::to_string_pretty(self).unwrap_or_else(|_| "failed to encode startup diagnostics".to_owned())
    }
}

/// The kinds `--startup-error` takes.
pub const PREVIEW_KINDS: [&str; 6] = ["backend_missing", "backend_exited", "backend_timeout", "backend_start_failed", "loopback_failed", "unknown"];

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn each_preview_reads_as_its_kind() {
        for kind in PREVIEW_KINDS {
            let detail = StartupError::preview_detail(kind).unwrap();
            assert_eq!(StartupError::classify(detail, None).kind, kind);
        }
        assert_eq!(StartupError::preview_detail("nope"), None);
    }

    #[test]
    fn classifies() {
        let cases = [
            ("cannot find runnable mistermorph backend binary; set X", "backend_missing"),
            ("desktop console host exited before readiness: exit status 1", "backend_exited"),
            ("desktop console host did not become ready before timeout (25s)", "backend_timeout"),
            ("start desktop console host: permission denied", "backend_start_failed"),
            ("reserve loopback listen addr: denied", "loopback_failed"),
            ("something else", "unknown"),
        ];
        for (detail, kind) in cases {
            assert_eq!(StartupError::classify(detail, None).kind, kind, "{detail}");
        }
    }

    #[test]
    fn diagnostics_name_the_log() {
        let info = StartupError::classify("x", Some(std::path::Path::new("/l/desktop.log")));
        let json: serde_json::Value = serde_json::from_str(&info.diagnostics()).unwrap();
        assert_eq!(json["log_path"], "/l/desktop.log");
        assert_eq!(json["kind"], "unknown");
        let none = StartupError::classify("x", None).diagnostics();
        assert!(!none.contains("log_path"));
        assert!(!none.contains("proxy"));
    }

    #[test]
    fn diagnostics_name_the_running_proxy() {
        let info = StartupError::classify("x", None).with_proxy(Some("SOCKS5 proxy.example:1080".to_owned()));
        let json: serde_json::Value = serde_json::from_str(&info.diagnostics()).unwrap();
        assert_eq!(json["proxy"], "SOCKS5 proxy.example:1080");
    }
}
