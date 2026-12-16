//! Stdio JSON-lines protocol, framing limits, JS bridge helpers, and navigation sandbox policy.
//! Pure Rust with no GTK or WebKit dependencies so every invariant unit-tests anywhere.

use std::io::{BufRead, Write};

use serde::{Deserialize, Serialize};

/// Maximum incoming stdin JSON line length (2 MiB, roomy enough for 1 MiB HTML payloads).
pub const MAX_STDIN_LINE: usize = 2 * 1024 * 1024;
/// Maximum outgoing stdout JSON line length (128 KiB).
pub const MAX_STDOUT_LINE: usize = 128 * 1024;
/// Maximum page-to-Console `message` payload length (`CANVAS_MESSAGE_MAX`, 64 KiB).
pub const CANVAS_MESSAGE_MAX: usize = 64 * 1024;
/// Allowed synthetic origin suffix for plugin canvases (`CANVAS_HOST`).
pub const CANVAS_HOST_SUFFIX: &str = ".plugin-canvas.invalid";

/// Injected at document start (top frame only) to expose `window.nsh.postMessage`.
pub const BRIDGE_SCRIPT: &str =
    "window.nsh = window.nsh || { postMessage: function (data) { window.webkit.messageHandlers.nsh.postMessage(String(data)); } };";

/// Incoming commands from `MrMorph` over stdin (one UTF-8 JSON object per line).
#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum Incoming {
    Open {
        #[serde(default)]
        title: String,
        #[serde(default)]
        html: String,
        #[serde(default)]
        base_url: String,
    },
    Post {
        #[serde(default)]
        data: String,
    },
    Focus,
    Close,
}

/// Error codes emitted to `MrMorph` over stdout.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum ErrorCode {
    MissingWebkit,
    NavigationDenied,
    LoadFailed,
}

/// Outgoing events sent to `MrMorph` over stdout (one UTF-8 JSON object per line).
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum Outgoing<'a> {
    Ready,
    Message { data: &'a str },
    Error { code: ErrorCode, message: &'a str },
    Closed,
}

/// Result of reading a single `\n`-delimited line with a strict byte ceiling.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum LineRead {
    Line(String),
    TooLong,
    Eof,
}

/// Reads one `\n`-delimited UTF-8 line without buffering more than `max_bytes` in memory.
/// If a line exceeds `max_bytes`, drains the remainder of that line up to `\n` (or EOF)
/// and returns [`LineRead::TooLong`] so subsequent lines remain aligned.
pub fn read_bounded_line<R: BufRead>(reader: &mut R, max_bytes: usize) -> std::io::Result<LineRead> {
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

/// Parses one JSON command line from stdin.
pub fn parse_command(line: &str) -> Result<Incoming, serde_json::Error> {
    serde_json::from_str(line)
}

/// Builds the serialized JSON line (without trailing `\n`) for `ready`.
pub fn frame_ready() -> String {
    serde_json::to_string(&Outgoing::Ready).expect("ready frame serializes")
}

/// Builds the serialized JSON line for `closed`.
pub fn frame_closed() -> String {
    serde_json::to_string(&Outgoing::Closed).expect("closed frame serializes")
}

/// Builds the serialized JSON line for a page `message`, returning `None` if `data` exceeds
/// [`CANVAS_MESSAGE_MAX`] or the resulting JSON line exceeds [`MAX_STDOUT_LINE`].
pub fn frame_message(data: &str) -> Option<String> {
    if data.len() > CANVAS_MESSAGE_MAX {
        return None;
    }
    let line = serde_json::to_string(&Outgoing::Message { data }).ok()?;
    if line.len() > MAX_STDOUT_LINE {
        return None;
    }
    Some(line)
}

/// Builds the serialized JSON line for an `error` frame, truncating `message` if necessary
/// so the frame never exceeds [`MAX_STDOUT_LINE`].
pub fn frame_error(code: ErrorCode, message: &str) -> String {
    let mut msg = message;
    if let Ok(line) = serde_json::to_string(&Outgoing::Error { code, message: msg })
        && line.len() <= MAX_STDOUT_LINE
    {
        return line;
    }
    // Truncate conservatively on a UTF-8 char boundary so JSON escaping still fits.
    let cap = MAX_STDOUT_LINE / 8;
    let mut end = msg.len().min(cap);
    while end > 0 && !msg.is_char_boundary(end) {
        end -= 1;
    }
    msg = &msg[..end];
    serde_json::to_string(&Outgoing::Error { code, message: msg }).expect("error frame serializes")
}

/// Writes a single pre-serialized JSON frame followed by `\n` and flushes.
pub fn write_frame<W: Write>(writer: &mut W, frame: &str) -> std::io::Result<()> {
    if frame.len() > MAX_STDOUT_LINE {
        return Ok(());
    }
    writer.write_all(frame.as_bytes())?;
    writer.write_all(b"\n")?;
    writer.flush()
}

/// Decides whether a top-level navigation target is permitted inside the canvas sandbox.
///
/// Permits only:
/// - `about:blank`
/// - `data:` URIs
/// - `https://<subdomain>.plugin-canvas.invalid/...` (strict host validation, no userinfo/port)
pub fn is_allowed_navigation(uri: &str) -> bool {
    let uri = uri.trim();
    if uri == "about:blank" || uri.starts_with("data:") {
        return true;
    }
    let Some(rest) = uri.strip_prefix("https://") else {
        return false;
    };
    let authority_end = rest.find(['/', '?', '#']).unwrap_or(rest.len());
    let authority = &rest[..authority_end];
    if authority.is_empty() || authority.contains('@') || authority.contains(':') {
        return false;
    }
    let host = authority.to_ascii_lowercase();
    let Some(prefix) = host.strip_suffix(CANVAS_HOST_SUFFIX) else {
        return false;
    };
    if prefix.is_empty() {
        return false;
    }
    // Validate every DNS label in the subdomain prefix.
    prefix.split('.').all(|label| {
        !label.is_empty()
            && label.len() <= 63
            && !label.starts_with('-')
            && !label.ends_with('-')
            && label.bytes().all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
    })
}

/// Escapes `s` as a JavaScript string literal suitable for embedding in `evaluate_javascript`.
pub fn js_string(s: &str) -> String {
    let mut out = String::with_capacity(s.len() + 2);
    out.push('"');
    for ch in s.chars() {
        match ch {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '<' => out.push_str("\\u003c"),
            '\u{2028}' => out.push_str("\\u2028"),
            '\u{2029}' => out.push_str("\\u2029"),
            c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
            c => out.push(c),
        }
    }
    out.push('"');
    out
}

/// Builds the JS snippet that dispatches a `MessageEvent('message', { data })` on `window`.
pub fn post_message_script(data: &str) -> String {
    format!("window.dispatchEvent(new MessageEvent('message', {{ data: {} }}));", js_string(data))
}

#[cfg(test)]
mod tests {
    use std::io::Cursor;

    use super::*;

    #[test]
    fn navigation_policy_allows_only_canvas_sandbox_origins() {
        for allowed in [
            "about:blank",
            "data:text/html,<p>ok</p>",
            "data:text/plain;base64,SGVsbG8=",
            "https://c0123456789abcdef.plugin-canvas.invalid/",
            "https://c0123456789abcdef.plugin-canvas.invalid",
            "https://c0123456789abcdef.plugin-canvas.invalid/#section",
            "https://c0123456789abcdef.plugin-canvas.invalid/index.html?x=1",
            "https://sub.c1.plugin-canvas.invalid/",
            "https://C0123456789ABCDEF.PLUGIN-CANVAS.INVALID/",
        ] {
            assert!(is_allowed_navigation(allowed), "expected allowed: {allowed}");
        }

        for denied in [
            "",
            "about:srcdoc",
            "about:blank/extra",
            "http://c0123456789abcdef.plugin-canvas.invalid/",
            "https://plugin-canvas.invalid/",
            "https://.plugin-canvas.invalid/",
            "https://-bad.plugin-canvas.invalid/",
            "https://bad-.plugin-canvas.invalid/",
            "https://a..b.plugin-canvas.invalid/",
            "https://c1.plugin-canvas.invalid:8443/",
            "https://c1.plugin-canvas.invalid@evil.example/",
            "https://evil.example/https://c1.plugin-canvas.invalid/",
            "https://c1.plugin-canvas.invalid.evil.example/",
            "https://example.com/",
            "file:///etc/passwd",
            "javascript:alert(1)",
            "blob:https://example.com/123",
        ] {
            assert!(!is_allowed_navigation(denied), "expected denied: {denied}");
        }
    }

    #[test]
    fn bounded_line_reader_enforces_cap_and_recovers() {
        let input = format!("{}\n{}\n{}\n", "a".repeat(10), "b".repeat(25), "c".repeat(12));
        let mut cursor = Cursor::new(input.as_bytes());
        assert_eq!(read_bounded_line(&mut cursor, 16).unwrap(), LineRead::Line("a".repeat(10)));
        assert_eq!(read_bounded_line(&mut cursor, 16).unwrap(), LineRead::TooLong);
        assert_eq!(read_bounded_line(&mut cursor, 16).unwrap(), LineRead::Line("c".repeat(12)));
        assert_eq!(read_bounded_line(&mut cursor, 16).unwrap(), LineRead::Eof);

        // Exact boundary fits; one byte past fails.
        let exact = format!("{}\n{}\n", "x".repeat(16), "y".repeat(17));
        let mut cursor = Cursor::new(exact.as_bytes());
        assert_eq!(read_bounded_line(&mut cursor, 16).unwrap(), LineRead::Line("x".repeat(16)));
        assert_eq!(read_bounded_line(&mut cursor, 16).unwrap(), LineRead::TooLong);
        assert_eq!(read_bounded_line(&mut cursor, 16).unwrap(), LineRead::Eof);

        // CRLF stripping and EOF without trailing newline.
        let mut cursor = Cursor::new(b"{\"type\":\"focus\"}\r\n{\"type\":\"close\"}".as_slice());
        assert_eq!(read_bounded_line(&mut cursor, MAX_STDIN_LINE).unwrap(), LineRead::Line("{\"type\":\"focus\"}".into()));
        assert_eq!(read_bounded_line(&mut cursor, MAX_STDIN_LINE).unwrap(), LineRead::Line("{\"type\":\"close\"}".into()));
        assert_eq!(read_bounded_line(&mut cursor, MAX_STDIN_LINE).unwrap(), LineRead::Eof);
    }

    #[test]
    fn parses_all_incoming_commands() {
        assert_eq!(
            parse_command(r#"{"type":"open","title":"Board","html":"<p>Hi</p>","base_url":"https://c1.plugin-canvas.invalid/"}"#).unwrap(),
            Incoming::Open {
                title: "Board".into(),
                html: "<p>Hi</p>".into(),
                base_url: "https://c1.plugin-canvas.invalid/".into(),
            }
        );
        assert_eq!(
            parse_command(r#"{"type":"post","data":"{\"type\":\"init\"}"}"#).unwrap(),
            Incoming::Post { data: r#"{"type":"init"}"#.into() }
        );
        assert_eq!(parse_command(r#"{"type":"focus"}"#).unwrap(), Incoming::Focus);
        assert_eq!(parse_command(r#"{"type":"close"}"#).unwrap(), Incoming::Close);
        assert!(parse_command(r#"{"type":"unknown"}"#).is_err());
    }

    #[test]
    fn frame_builders_and_message_size_caps() {
        assert_eq!(frame_ready(), r#"{"type":"ready"}"#);
        assert_eq!(frame_closed(), r#"{"type":"closed"}"#);
        assert_eq!(
            frame_error(ErrorCode::MissingWebkit, "libwebkit2gtk-4.1.so.0 not found"),
            r#"{"type":"error","code":"missing_webkit","message":"libwebkit2gtk-4.1.so.0 not found"}"#
        );
        assert_eq!(
            frame_error(ErrorCode::NavigationDenied, "blocked https://example.com"),
            r#"{"type":"error","code":"navigation_denied","message":"blocked https://example.com"}"#
        );
        assert_eq!(
            frame_error(ErrorCode::LoadFailed, "boom"),
            r#"{"type":"error","code":"load_failed","message":"boom"}"#
        );

        // Exactly CANVAS_MESSAGE_MAX passes; one byte over is dropped.
        let at_max = "x".repeat(CANVAS_MESSAGE_MAX);
        let built = frame_message(&at_max).expect("at-max message builds");
        assert!(built.len() <= MAX_STDOUT_LINE);
        assert!(frame_message(&"x".repeat(CANVAS_MESSAGE_MAX + 1)).is_none());

        // Pathological escaping that would push JSON past MAX_STDOUT_LINE is also dropped.
        let many_controls = "\u{0001}".repeat(CANVAS_MESSAGE_MAX);
        assert!(frame_message(&many_controls).is_none());

        // Oversized error messages are truncated to fit within MAX_STDOUT_LINE.
        let huge_err = frame_error(ErrorCode::LoadFailed, &"e".repeat(MAX_STDOUT_LINE * 2));
        assert!(huge_err.len() <= MAX_STDOUT_LINE);
        let parsed: serde_json::Value = serde_json::from_str(&huge_err).unwrap();
        assert_eq!(parsed["type"], "error");
        assert_eq!(parsed["code"], "load_failed");
    }

    #[test]
    fn post_message_script_escapes_special_characters() {
        let script = post_message_script("{\"a\":\"x\\\"y\n</script>\u{2028}\u{2029}\"}");
        assert!(script.starts_with("window.dispatchEvent(new MessageEvent('message', { data: \""));
        assert!(script.ends_with("\" }));"));
        assert!(!script.contains('\n'));
        assert!(!script.contains("</script>"));
        assert!(script.contains("\\u003c/script>"));
        assert!(script.contains("\\u2028"));
        assert!(script.contains("\\u2029"));
    }
}
