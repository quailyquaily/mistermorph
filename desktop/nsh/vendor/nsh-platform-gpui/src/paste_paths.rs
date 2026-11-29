//! A copied file's path as `onPaste` hands it to the app (`PasteEvent::uris`).
//!
//! The URL must name exactly the file that was copied: the app may read it.
//! `nsh_core::platform::clipboard::file_url` makes every `\` a `/` and every
//! path text first, so outside Windows the URL of `a\b` names the file `b` of
//! the folder `a`. Here the path's own bytes are percent-encoded on Unix,
//! where `\` is a character of a name; on Windows, where it is the separator,
//! a drive's path becomes a URL of `/`s. A path with no such URL (a share, a
//! device, a relative path, a name that is not Unicode on Windows) becomes
//! [`NO_FILE`], which names nothing, so a paste holding one is never taken for
//! the rest of it or for its text. No file or network is looked at.

use std::path::Path;

/// The stand-in for a path that has no URL here: no path follows its scheme.
pub(crate) const NO_FILE: &str = "file:";

/// The `file:` URL of `path` on this device, or [`NO_FILE`].
pub(crate) fn pasted_url(path: &Path) -> String {
    #[cfg(windows)]
    let url = path.to_str().and_then(drive_url);
    #[cfg(unix)]
    let url = unix_url(std::os::unix::ffi::OsStrExt::as_bytes(path.as_os_str()));
    #[cfg(not(any(unix, windows)))]
    let url = path.to_str().and_then(|path| unix_url(path.as_bytes()));
    url.unwrap_or_else(|| NO_FILE.to_owned())
}

/// The URL of an absolute Unix path, from its bytes as they are.
#[cfg_attr(windows, allow(dead_code))]
fn unix_url(path: &[u8]) -> Option<String> {
    // `//host` may name a share to a reader of the URL.
    (path.starts_with(b"/") && !path.starts_with(b"//")).then(|| format!("file://{}", escaped(path)))
}

/// The URL of a drive's path (`C:\a`); no share, device or verbatim path.
#[cfg_attr(not(windows), allow(dead_code))]
fn drive_url(path: &str) -> Option<String> {
    let bytes = path.as_bytes();
    let drive = bytes.len() > 2 && bytes[0].is_ascii_alphabetic() && bytes[1] == b':' && matches!(bytes[2], b'\\' | b'/');
    drive.then(|| format!("file:///{}{}", &path[..2], escaped(path[2..].replace('\\', "/").as_bytes())))
}

/// `path` with every byte percent-encoded but the unreserved ones and `/`.
fn escaped(path: &[u8]) -> String {
    let mut out = String::with_capacity(path.len());
    for &byte in path {
        match byte {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'.' | b'_' | b'~' | b'/' => out.push(byte as char),
            _ => out.push_str(&format!("%{byte:02X}")),
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_unix_path_keeps_every_byte_of_its_name() {
        let url = |path: &[u8]| unix_url(path);
        assert_eq!(url(br"/tmp/a\b.txt").as_deref(), Some("file:///tmp/a%5Cb.txt"));
        assert_eq!(url(b"/tmp/a/b.txt").as_deref(), Some("file:///tmp/a/b.txt"));
        assert_eq!(url(br"/tmp/\\server\share").as_deref(), Some("file:///tmp/%5C%5Cserver%5Cshare"));
        assert_eq!(url("/tmp/文 📁?#.txt".as_bytes()).as_deref(), Some("file:///tmp/%E6%96%87%20%F0%9F%93%81%3F%23.txt"));
        // Percent signs of the name, an escape's look-alike too, are encoded once.
        assert_eq!(url(b"/tmp/100%/a%5Cb%20").as_deref(), Some("file:///tmp/100%25/a%255Cb%2520"));
        // A name's bytes, not a replacement for those that are no Unicode.
        assert_eq!(url(b"/tmp/a\xff\n").as_deref(), Some("file:///tmp/a%FF%0A"));
        assert_eq!(url(br"/C:\a").as_deref(), Some("file:///C%3A%5Ca"));
        for none in [&b""[..], b"relative", br"\\server\share\a", b"//server/share/a"] {
            assert_eq!(url(none), None);
        }
    }

    #[test]
    fn a_windows_path_is_a_drives() {
        assert_eq!(drive_url(r"C:\Users\a b%5C\文.txt").as_deref(), Some("file:///C:/Users/a%20b%255C/%E6%96%87.txt"));
        assert_eq!(drive_url("d:/a.txt").as_deref(), Some("file:///d:/a.txt"));
        for none in ["", "C:", "C:a.txt", r"\a", r"\\server\share\a", "//server/share/a", r"\\?\C:\a", r"\\?\UNC\server\share\a", r"\\.\pipe\a", "/tmp/a"] {
            assert_eq!(drive_url(none), None, "{none}");
        }
    }

    #[test]
    fn a_path_without_a_url_names_nothing() {
        assert_eq!(pasted_url(Path::new("relative.txt")), NO_FILE);
        assert_eq!(pasted_url(Path::new("//server/share/a")), NO_FILE);
        assert_eq!(pasted_url(Path::new("")), NO_FILE);
        let (path, url) = if cfg!(windows) { (r"C:\tmp\a b", "file:///C:/tmp/a%20b") } else { (r"/tmp/a\ b", "file:///tmp/a%5C%20b") };
        assert_eq!(pasted_url(Path::new(path)), url);
    }
}
