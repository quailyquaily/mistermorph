//! Local files named by a paste into the composer (`morph.file.paste`, feature `filePaste`): the
//! `file:` URLs of a file manager's copy, or text that is nothing but absolute local paths or
//! `file:` URLs, an entry each (the Console frames them, web/console-nsh/components/chat/filePaste.ts).
//!
//! This is not the drop (`files::classify_drop`): another machine's file is never asked for, and
//! what is not a readable regular file of this device, or a directory of it that lists (asked with
//! `directories`, feature `pasteIntent`), answers nothing at all, for the whole paste (its text stays
//! text). Entries are literal: nothing is expanded, no shell is run, percent signs of a plain path
//! are the name's own.
use std::{
    collections::HashSet,
    fs::File,
    io::{Error, ErrorKind, Read, Seek, SeekFrom},
    path::{Component, Path, PathBuf},
};

use serde_json::{Value, json};

use crate::files::{PREVIEW_MAX_BYTES, Picked, dropped_name};

/// The most files one paste names; more are text.
pub const MAX_ENTRIES: usize = 100;
/// How many bytes of a file's start and end the Console is told (it checks what claims to be an image).
pub const EDGE_BYTES: u64 = 64;
/// How a pasted file that is gone, or can no longer be read, at its upload is said to the Console.
pub const UNAVAILABLE: &str = "pasted_file_unavailable";
/// Symbolic links followed in one path before it is taken for a loop.
const MAX_LINKS: usize = 40;

/// The path of this device `entry` names, by its words alone (the disk is not read): an absolute
/// plain path, or a `file:` URL. `windows`: whether drive-rooted paths (or, without it, `/` ones)
/// are the host's.
fn local_path(entry: &str, windows: bool) -> Option<PathBuf> {
    if entry.chars().any(char::is_control) {
        return None;
    }
    let bytes = match entry.get(..5) {
        Some(scheme) if scheme.eq_ignore_ascii_case("file:") => url_path(&entry[5..], windows)?,
        _ => entry.as_bytes().to_vec(),
    };
    if windows { windows_path(std::str::from_utf8(&bytes).ok()?) } else { unix_path(bytes) }
}

/// The path bytes of a `file:` URL, after its scheme: no remote host, no query or fragment, each
/// percent escape well formed and decoded once.
fn url_path(rest: &str, windows: bool) -> Option<Vec<u8>> {
    if rest.contains(['?', '#', '\\']) || rest.chars().any(char::is_whitespace) {
        return None;
    }
    let path = match rest.strip_prefix("//") {
        Some(rest) => {
            let (host, _) = rest.split_once('/')?;
            if !host.is_empty() && !host.eq_ignore_ascii_case("localhost") {
                return None;
            }
            &rest[host.len()..]
        }
        None => rest,
    };
    if !path.starts_with('/') || path.starts_with("//") {
        return None;
    }
    let mut out = Vec::with_capacity(path.len());
    let mut bytes = path.bytes();
    while let Some(byte) = bytes.next() {
        if byte != b'%' {
            out.push(byte);
            continue;
        }
        let hex = |b: u8| (b as char).to_digit(16);
        let decoded = (hex(bytes.next()?)? * 16 + hex(bytes.next()?)?) as u8;
        // An encoded separator or control character is part of no name.
        if decoded < 0x20 || decoded == 0x7f || decoded == b'/' || (windows && decoded == b'\\') {
            return None;
        }
        out.push(decoded);
    }
    if std::str::from_utf8(&out).is_ok_and(|text| text.chars().any(char::is_control)) {
        return None;
    }
    if windows {
        out.remove(0);
    }
    Some(out)
}

fn unix_path(bytes: Vec<u8>) -> Option<PathBuf> {
    let segments = bytes.strip_prefix(b"/")?.split(|b| *b == b'/');
    for segment in segments {
        // Empty: a `//host` share, a doubled slash, or a trailing one (a directory).
        if segment.is_empty() || segment == b"." || segment == b".." {
            return None;
        }
    }
    #[cfg(unix)]
    return Some(PathBuf::from(<std::ffi::OsString as std::os::unix::ffi::OsStringExt>::from_vec(bytes)));
    #[cfg(not(unix))]
    String::from_utf8(bytes).ok().map(PathBuf::from)
}

/// A drive-rooted path (`C:\a`, `C:/a`): no UNC, device or verbatim prefix, no stream, no name
/// Windows reads as another one (`CON`, a trailing dot or space).
fn windows_path(text: &str) -> Option<PathBuf> {
    let bytes = text.as_bytes();
    if bytes.len() < 4 || !bytes[0].is_ascii_alphabetic() || bytes[1] != b':' || !matches!(bytes[2], b'\\' | b'/') {
        return None;
    }
    for segment in text[3..].split(['\\', '/']) {
        if segment.is_empty() || segment.ends_with(['.', ' ']) || segment.contains(['<', '>', ':', '"', '|', '?', '*']) {
            return None;
        }
        let stem = segment.split('.').next().unwrap_or("").trim_end().to_uppercase();
        let numbered = ["COM", "LPT"].iter().any(|device| {
            stem.strip_prefix(device).is_some_and(|rest| rest.chars().count() == 1 && rest.contains(|c: char| c.is_ascii_digit() || "¹²³".contains(c)))
        });
        if numbered || ["CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"].contains(&stem.as_str()) {
            return None;
        }
    }
    Some(PathBuf::from(text))
}

/// Whether `prefix` is a drive or volume of this device (a mapped network drive is not).
fn local_prefix(prefix: std::path::Prefix) -> bool {
    use std::path::Prefix;
    match prefix {
        Prefix::Disk(letter) | Prefix::VerbatimDisk(letter) => local_drive(letter),
        Prefix::Verbatim(name) => name.to_string_lossy().starts_with("Volume{"),
        Prefix::UNC(..) | Prefix::VerbatimUNC(..) | Prefix::DeviceNS(_) => false,
    }
}

#[cfg(windows)]
fn local_drive(letter: u8) -> bool {
    #[link(name = "kernel32")]
    unsafe extern "system" {
        fn GetDriveTypeW(root: *const u16) -> u32;
    }
    let root = [u16::from(letter), u16::from(b':'), u16::from(b'\\'), 0];
    // DRIVE_REMOVABLE, DRIVE_FIXED, DRIVE_CDROM, DRIVE_RAMDISK; not DRIVE_REMOTE (4), nothing
    // unknown. It answers from the drive table, without asking the network.
    matches!(unsafe { GetDriveTypeW(root.as_ptr()) }, 2 | 3 | 5 | 6)
}

#[cfg(not(windows))]
fn local_drive(_letter: u8) -> bool {
    false
}

/// Whether every step of `path`, its symbolic links read one by one, stays on this device: a link
/// to a share is refused before anything asks the share.
fn stays_local(path: &Path) -> bool {
    let mut path = path.to_path_buf();
    let mut links = 0;
    'walk: loop {
        let mut at = PathBuf::new();
        let mut components = path.components();
        while let Some(component) = components.next() {
            match component {
                Component::Prefix(prefix) if !local_prefix(prefix.kind()) => return false,
                Component::Prefix(_) | Component::RootDir => at.push(component),
                Component::CurDir => {}
                Component::ParentDir => {
                    at.pop();
                }
                Component::Normal(_) => {
                    let parent = at.clone();
                    at.push(component);
                    match std::fs::symlink_metadata(&at) {
                        Ok(meta) if meta.file_type().is_symlink() => {
                            links += 1;
                            let Ok(target) = std::fs::read_link(&at) else {
                                return false;
                            };
                            if links > MAX_LINKS {
                                return false;
                            }
                            let rest = components.as_path().to_path_buf();
                            path = parent.join(target).join(rest);
                            if !path.is_absolute() {
                                return false;
                            }
                            continue 'walk;
                        }
                        Ok(_) => {}
                        Err(_) => return false,
                    }
                }
            }
        }
        return true;
    }
}

/// Opens `path` for reading if it is a regular file (a symbolic link is what it points to): a
/// pipe, a device or a socket is never opened, and one put there meanwhile is never waited for.
pub fn open_regular(path: &Path) -> std::io::Result<File> {
    let not_regular = || Error::new(ErrorKind::InvalidInput, "not a regular file");
    if !std::fs::metadata(path)?.is_file() {
        return Err(not_regular());
    }
    let mut options = std::fs::OpenOptions::new();
    options.read(true);
    #[cfg(unix)]
    std::os::unix::fs::OpenOptionsExt::custom_flags(&mut options, libc::O_NONBLOCK | libc::O_NOCTTY);
    let file = options.open(path)?;
    if file.metadata()?.is_file() { Ok(file) } else { Err(not_regular()) }
}

/// A file a paste named, with the bytes at its ends.
#[derive(Debug)]
pub struct Pasted {
    pub file: Picked,
    pub head: Vec<u8>,
    pub tail: Vec<u8>,
}

fn describe(path: &Path, size: u64) -> Picked {
    Picked {
        path: path.to_path_buf(),
        name: path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default(),
        size,
        mime: mime_guess::from_path(path).first_raw().unwrap_or("").to_owned(),
    }
}

fn edges(file: &mut File, size: u64) -> std::io::Result<(Vec<u8>, Vec<u8>)> {
    let mut head = Vec::new();
    file.by_ref().take(EDGE_BYTES).read_to_end(&mut head)?;
    if size <= EDGE_BYTES {
        return Ok((head.clone(), head));
    }
    let mut tail = Vec::new();
    file.seek(SeekFrom::Start(size - EDGE_BYTES))?;
    file.by_ref().take(EDGE_BYTES).read_to_end(&mut tail)?;
    Ok((head, tail))
}

/// The files alone, as they are asked for without directories.
#[cfg(test)]
pub fn resolve(entries: &[String]) -> Option<Vec<Pasted>> {
    named(entries, false).map(|named| named.files)
}

/// What the entries of a paste are: its files, and its directories (as `morph.file.drop` writes one).
#[derive(Debug, Default)]
pub struct Named {
    pub files: Vec<Pasted>,
    pub directories: Vec<String>,
}

/// The files `entries` name, in their order, each once (a link and its file, or a path and its
/// URL, are one file): all of them readable regular files of this device, or none. Reads at most
/// [`EDGE_BYTES`] at each end. With `directories`, the directories among them too: each listable, in
/// their order and once, never read further.
pub fn named(entries: &[String], directories: bool) -> Option<Named> {
    if entries.is_empty() || entries.len() > MAX_ENTRIES {
        return None;
    }
    // Words first: nothing of the disk is read for a paste with an entry that is no local path.
    let paths = entries.iter().map(|entry| local_path(entry, cfg!(windows))).collect::<Option<Vec<_>>>()?;
    let mut seen = HashSet::new();
    let mut out = Named::default();
    for path in paths {
        if !stays_local(&path) {
            return None;
        }
        if directories && std::fs::metadata(&path).ok()?.is_dir() {
            std::fs::read_dir(&path).ok()?;
            // The platform's own separators; a path that is not Unicode cannot be told as text.
            let told = path.components().collect::<PathBuf>().to_str()?.to_owned();
            if seen.insert(std::fs::canonicalize(&path).ok()?) {
                out.directories.push(told);
            }
            continue;
        }
        let mut file = open_regular(&path).ok()?;
        if !seen.insert(std::fs::canonicalize(&path).ok()?) {
            continue;
        }
        let size = file.metadata().ok()?.len();
        let (head, tail) = edges(&mut file, size).ok()?;
        out.files.push(Pasted { file: describe(&path, size), head, tail });
    }
    Some(out)
}

/// The field whose pastes the Console holds until it knows what they are (the chat's composer).
#[cfg_attr(target_os = "linux", allow(dead_code))]
const HOLDING_FIELD: &str = "chat-composer-input";

/// Whether a paste of `text` alone (no file, no copied path) into the field `test_id` goes in at once,
/// as any paste does, though the Console holds that field's pastes: all but one whole local path,
/// which the Console asks about first. Only the words are looked at. (nsh-platform-gpui's
/// `set_paste_gate`, desktop/nsh/patches/nsh-paste-intent.patch: macOS and Windows. nsh's GTK
/// backend has no gate, so on Linux the Console does not hold pastes, `pasteIntent` in src/host.rs.)
#[cfg_attr(target_os = "linux", allow(dead_code))]
pub fn goes_in_at_once(test_id: Option<&str>, text: &str) -> bool {
    test_id == Some(HOLDING_FIELD) && !names_one_path(text, cfg!(windows))
}

/// Whether all of `text` is one local path, or `file:` URL, in at most one pair of quotes (the
/// Console's `pastedPathEntries`, which decides).
#[cfg_attr(target_os = "linux", allow(dead_code))]
fn names_one_path(text: &str, windows: bool) -> bool {
    let mut lines = text.split('\n').map(|line| line.strip_suffix('\r').unwrap_or(line)).filter(|line| !line.trim().is_empty());
    let (Some(line), None) = (lines.next(), lines.next()) else {
        return false;
    };
    let entry = ['"', '\''].iter().find_map(|quote| line.strip_prefix(*quote)?.strip_suffix(*quote)).unwrap_or(line);
    local_path(entry, windows).is_some()
}

/// The pasted file at `path` as it is now, for its upload: gone, replaced by something that is no
/// regular file of this device, or unreadable is [`UNAVAILABLE`].
pub fn recheck(path: &Path) -> Result<Picked, String> {
    let unavailable = |_| UNAVAILABLE.to_owned();
    if !stays_local(path) {
        return Err(UNAVAILABLE.to_owned());
    }
    let size = open_regular(path).and_then(|file| file.metadata()).map_err(unavailable)?.len();
    Ok(describe(path, size))
}

/// What `morph.file.paste` answers (`resolvePastedPaths` in platform.ts): the files, given ids by
/// `register`, and the one directory's path, or that there are none. Nothing else of the paste is
/// told back, but the names of several directories, of which none is used. Previews are left out
/// once the paste's images pass what one preview may carry.
pub fn answer(named: Option<Named>, mut register: impl FnMut(Picked) -> String) -> Value {
    let Some(Named { files: pasted, mut directories }) = named else {
        return json!({ "ok": false });
    };
    if directories.len() > 1 {
        let names: Vec<String> = directories.iter().map(|dir| dropped_name(Path::new(dir))).collect();
        return json!({ "ok": false, "reason": "multiple_directories", "names": names });
    }
    let mut room = PREVIEW_MAX_BYTES;
    let files: Vec<Value> = pasted
        .into_iter()
        .map(|Pasted { file, head, tail }| {
            let mut value = json!({ "name": file.name, "size": file.size, "type": file.mime, "preview": "" });
            if file.size <= room {
                let preview = file.preview();
                if !preview.is_empty() {
                    room -= file.size;
                    value["preview"] = json!(preview);
                }
            }
            value["head"] = json!(head);
            value["tail"] = json!(tail);
            value["id"] = json!(register(file));
            value
        })
        .collect();
    json!({ "ok": true, "files": files, "directory": directories.pop().unwrap_or_default() })
}

/// What a file manager's copy is told to the Console as.
#[cfg(test)]
#[path = "../vendor/nsh-platform-gpui/src/paste_paths.rs"]
mod paste_paths;

#[cfg(test)]
mod tests {
    use super::paste_paths::{NO_FILE, pasted_url};
    use super::*;

    fn dir(name: &str) -> tempfile::TempDir {
        tempfile::Builder::new().prefix(name).tempdir().unwrap()
    }

    fn words(path: &Path) -> String {
        path.to_str().unwrap().to_owned()
    }

    fn names(entries: &[String]) -> Option<Vec<String>> {
        resolve(entries).map(|files| files.into_iter().map(|f| f.file.name).collect())
    }

    #[test]
    fn plain_paths_are_literal_and_absolute() {
        let unix = |text: &str| local_path(text, false).map(|p| p.to_string_lossy().into_owned());
        for good in ["/tmp/a b.txt", "/tmp/文 📁.txt", "/tmp/100%.txt", "/tmp/a%20b", "/tmp/it's", "/tmp/$HOME/*.txt", "/a\\ b", "/tmp/ends in space "] {
            assert_eq!(unix(good).as_deref(), Some(good));
        }
        for bad in [
            "", "/", "a.txt", "./a", "../a", "~/a", "~", "$HOME/a", "%HOME%\\a", "*.txt", "//server/share/a", "\\\\server\\share\\a", "C:\\a.txt",
            "/tmp/", "/tmp//a", "/tmp/./a", "/tmp/../a", "/tmp/a\0b", "/tmp/a\nb", "/tmp/a\u{85}b", " /tmp/a", "\"/tmp/a\"", "see /tmp/a",
            "https://example.com/a", "data:text/plain,hi", "javascript:alert(1)", "smb://server/a", "content://media/1",
        ] {
            assert_eq!(unix(bad), None, "{bad:?}");
        }
    }

    #[test]
    fn file_urls_name_this_device_and_decode_once() {
        let unix = |text: &str| local_path(text, false).map(|p| p.to_string_lossy().into_owned());
        for (good, path) in [
            ("file:///tmp/a%20b/%E6%96%87.txt", "/tmp/a b/文.txt"),
            ("FILE:///tmp/a%23b%25.txt", "/tmp/a#b%.txt"),
            ("file:///tmp/a%2520b", "/tmp/a%20b"),
            ("file://localhost/tmp/a", "/tmp/a"),
            ("file:/tmp/a", "/tmp/a"),
            ("file:///tmp/文.txt", "/tmp/文.txt"),
        ] {
            assert_eq!(unix(good).as_deref(), Some(path), "{good}");
        }
        for bad in [
            "file:", "file://", "file:///", "file:a", "file://server/share/a", "file://127.0.0.1/a", "file://user@localhost/a", "file://localhost:80/a",
            "file:////server/share/a", "file:\\\\server\\a", "file:///tmp/%zz", "file:///tmp/%2", "file:///tmp/%", "file:///tmp/a%00b", "file:///tmp/a%0Ab",
            "file:///tmp%2Fa", "file:///tmp/a?x", "file:///tmp/a#x", "file:///tmp/a b", "file:///tmp/../a", "file:///tmp/%2e%2e/a", "file:///tmp/a%C2%85b",
        ] {
            assert_eq!(unix(bad), None, "{bad:?}");
        }
    }

    #[test]
    fn windows_paths_are_drive_rooted() {
        let windows = |text: &str| local_path(text, true).map(|p| p.to_string_lossy().into_owned());
        for (good, path) in [
            ("C:\\Users\\a b\\文.txt", "C:\\Users\\a b\\文.txt"),
            ("d:/a%20b.txt", "d:/a%20b.txt"),
            ("file:///C:/Users/a%20b.txt", "C:/Users/a b.txt"),
            ("file://localhost/C:/a", "C:/a"),
            ("C:\\console.txt", "C:\\console.txt"),
            ("C:\\com10.txt", "C:\\com10.txt"),
        ] {
            assert_eq!(windows(good).as_deref(), Some(path), "{good}");
        }
        for bad in [
            "C:", "C:\\", "C:a.txt", "\\a.txt", "/tmp/a", "\\\\server\\share\\a", "//server/share/a", "\\\\?\\C:\\a", "\\\\.\\pipe\\a", "C:\\a:stream", "C:\\*.txt",
            "C:\\a\\..\\b", "C:\\\\server\\a", "C:\\NUL", "C:\\a\\con.txt", "C:\\COM1", "C:\\LPT¹.txt", "C:\\a. ", "C:\\a.", "C:\\a\\", "%USERPROFILE%\\a",
            "file://server/share/a", "file:////server/share/a", "file:///tmp/a", "file:///C:/a%5Cb", "file:///C|/a", "file:///C:/a%2Fb", "file:///%5C%5Cserver/a",
        ] {
            assert_eq!(windows(bad), None, "{bad:?}");
        }
    }

    #[test]
    fn real_files_resolve_in_order_and_once() {
        let root = dir("morph-paste-");
        let spaced = root.path().join("a b 文档.txt");
        let percent = root.path().join("100%25 done");
        let empty = root.path().join("empty.bin");
        std::fs::write(&spaced, b"spaced").unwrap();
        std::fs::write(&percent, (0..200u8).collect::<Vec<_>>()).unwrap();
        std::fs::write(&empty, b"").unwrap();
        let url = url::Url::from_file_path(&spaced).unwrap().to_string();

        let files = resolve(&[words(&percent), url.clone(), words(&empty), words(&spaced)]).unwrap();
        // The path and the URL of one file are one attachment.
        assert_eq!(files.iter().map(|f| (f.file.name.as_str(), f.file.size)).collect::<Vec<_>>(), [("100%25 done", 200), ("a b 文档.txt", 6), ("empty.bin", 0)]);
        assert_eq!((files[0].head.clone(), files[0].tail.clone()), ((0..64).collect(), (136..200).collect()));
        assert_eq!((files[1].head.as_slice(), files[1].tail.as_slice()), (&b"spaced"[..], &b"spaced"[..]));
        assert!(files[2].head.is_empty());
        assert_eq!(files[1].file.mime, "text/plain");
        // Files of one name in two folders stay two.
        let other = root.path().join("other");
        std::fs::create_dir(&other).unwrap();
        std::fs::write(other.join("empty.bin"), b"x").unwrap();
        assert_eq!(names(&[words(&empty), words(&other.join("empty.bin"))]).unwrap(), ["empty.bin", "empty.bin"]);
        // The same paste again is its own.
        assert_eq!(names(&[url.clone()]).unwrap().len(), 1);
        assert_eq!(names(&[url]).unwrap().len(), 1);
    }

    /// A copied file's URL names that file, whatever other file its name could be read as.
    #[test]
    fn the_url_of_a_copied_file_is_that_file() {
        let root = dir("morph-paste-copied-");
        let names: &[&str] = if cfg!(windows) { &["a b.txt", "100%.txt", "a%5Cb.txt", "a%2Fb.txt", "文 📁.txt", "x#y.txt"] } else { &["a b.txt", "100%.txt", "a%5Cb.txt", "a%2Fb.txt", "文 📁.txt", "x#y?.txt", "a\\b.txt", "\\\\server\\share", "C:\\a.txt"] };
        // What a `\` made a `/`, or an escape decoded twice, would name instead.
        for decoy in ["a", "server", "C:"] {
            if !(cfg!(windows) && decoy.contains(':')) {
                std::fs::create_dir(root.path().join(decoy)).unwrap();
            }
        }
        for decoy in ["a/b.txt", "server/share", "C:/a.txt"] {
            if !(cfg!(windows) && decoy.contains(':')) {
                std::fs::write(root.path().join(decoy), b"another file").unwrap();
            }
        }
        for name in names {
            std::fs::write(root.path().join(name), name.as_bytes()).unwrap();
        }
        for name in names {
            let path = root.path().join(name);
            let found = resolve(&[pasted_url(&path)]).unwrap_or_else(|| panic!("{name} was not found"));
            assert_eq!((found[0].file.path.as_path(), found[0].file.name.as_str(), found[0].head.as_slice()), (path.as_path(), *name, name.as_bytes()));
        }
        // Gone, its URL names nothing: never the file it could be read as.
        for name in ["a b.txt", "a%5Cb.txt", "a\\b.txt", "\\\\server\\share", "C:\\a.txt"] {
            if names.contains(&name) {
                std::fs::remove_file(root.path().join(name)).unwrap();
                assert!(resolve(&[pasted_url(&root.path().join(name))]).is_none(), "{name}");
            }
        }
        // A path without a URL refuses the files copied with it.
        let good = pasted_url(&root.path().join("100%.txt"));
        assert!(resolve(&[good.clone()]).is_some());
        for path in ["relative.txt", "//server/share/a.txt", "\\\\server\\share\\a.txt"] {
            assert_eq!(pasted_url(Path::new(path)), NO_FILE, "{path}");
            assert!(resolve(&[good.clone(), pasted_url(Path::new(path))]).is_none(), "{path}");
        }
        // The plain path of such a name is taken as it was.
        #[cfg(unix)]
        {
            std::fs::write(root.path().join("a\\b.txt"), b"it").unwrap();
            assert_eq!(resolve(&[words(&root.path().join("a\\b.txt"))]).unwrap()[0].head, b"it");
        }
        #[cfg(unix)]
        if std::fs::write(root.path().join(<std::ffi::OsStr as std::os::unix::ffi::OsStrExt>::from_bytes(b"n\xff")), b"raw").is_ok() {
            let raw = root.path().join(<std::ffi::OsStr as std::os::unix::ffi::OsStrExt>::from_bytes(b"n\xff"));
            assert_eq!(resolve(&[pasted_url(&raw)]).unwrap()[0].head, b"raw");
        }
    }

    #[test]
    fn one_bad_entry_refuses_the_whole_paste() {
        let root = dir("morph-paste-bad-");
        let file = root.path().join("real.txt");
        std::fs::write(&file, b"x").unwrap();
        let sub = root.path().join("folder");
        std::fs::create_dir(&sub).unwrap();
        assert!(resolve(&[words(&file)]).is_some());
        for bad in [words(&root.path().join("gone.txt")), words(&sub), "real.txt".to_owned(), "file://server/share/a".to_owned(), format!("{}/*.txt", words(root.path()))] {
            assert!(resolve(&[words(&file), bad.clone()]).is_none(), "{bad}");
            assert!(resolve(&[bad.clone()]).is_none(), "{bad}");
        }
        assert!(resolve(&[]).is_none());
        assert!(resolve(&vec![words(&file); MAX_ENTRIES]).is_some());
        assert!(resolve(&vec![words(&file); MAX_ENTRIES + 1]).is_none());
    }

    #[cfg(unix)]
    #[test]
    fn links_count_as_their_file_and_nothing_special_is_opened() {
        use std::os::unix::fs::{PermissionsExt, symlink};
        let root = dir("morph-paste-unix-");
        let at = |name: &str| root.path().join(name);
        std::fs::write(at("real.txt"), b"text").unwrap();
        std::fs::create_dir(at("folder")).unwrap();
        std::fs::write(at("folder/inner.txt"), b"in").unwrap();
        symlink("real.txt", at("link.txt")).unwrap();
        symlink(at("link.txt"), at("link2.txt")).unwrap();
        symlink(at("folder"), at("linked-folder")).unwrap();
        symlink(at("nowhere"), at("dangling")).unwrap();
        symlink(at("loop"), at("loop")).unwrap();
        // A link keeps its own name, and is one source with its file.
        assert_eq!(names(&[words(&at("link2.txt")), words(&at("real.txt"))]).unwrap(), ["link2.txt"]);
        assert_eq!(names(&[words(&at("linked-folder/inner.txt"))]).unwrap(), ["inner.txt"]);
        // Hard links are two names of their own.
        std::fs::hard_link(at("real.txt"), at("hard.txt")).unwrap();
        assert_eq!(names(&[words(&at("real.txt")), words(&at("hard.txt"))]).unwrap().len(), 2);

        let pipe = std::ffi::CString::new(words(&at("pipe"))).unwrap();
        assert_eq!(unsafe { libc::mkfifo(pipe.as_ptr(), 0o600) }, 0);
        symlink(at("pipe"), at("pipe-link")).unwrap();
        for bad in ["linked-folder", "dangling", "loop", "pipe", "pipe-link"] {
            // Never opened: a pipe would wait for its writer.
            assert!(resolve(&[words(&at(bad))]).is_none(), "{bad}");
        }
        assert!(resolve(&["/dev/null".to_owned()]).is_none());
        assert!(resolve(&["/dev/zero".to_owned()]).is_none());

        std::fs::write(at("secret.txt"), b"x").unwrap();
        std::fs::set_permissions(at("secret.txt"), std::fs::Permissions::from_mode(0o000)).unwrap();
        // (Root reads everything: nothing to check then.)
        if File::open(at("secret.txt")).is_err() {
            assert!(resolve(&[words(&at("real.txt")), words(&at("secret.txt"))]).is_none());
        }
        // A name that is not Unicode, through its URL.
        let raw = root.path().join(<std::ffi::OsStr as std::os::unix::ffi::OsStrExt>::from_bytes(b"a\xff.txt"));
        if std::fs::write(&raw, b"raw").is_ok() {
            assert_eq!(resolve(&[format!("file://{}/a%FF.txt", words(root.path()))]).unwrap()[0].file.size, 3);
        }
    }

    #[test]
    fn directories_are_told_when_asked_for_and_never_read() {
        let root = dir("morph-paste-dirs-");
        let (a, b, file) = (root.path().join("a b 文"), root.path().join("b"), root.path().join("f.txt"));
        std::fs::create_dir(&a).unwrap();
        std::fs::create_dir(&b).unwrap();
        std::fs::write(a.join("inner.txt"), b"in").unwrap();
        std::fs::write(&file, b"x").unwrap();
        // Not asked for, a directory is no file, as before.
        assert!(named(&[words(&a)], false).is_none());
        let url = url::Url::from_file_path(&a).unwrap().to_string();
        let found = named(&[words(&a), url, words(&file)], true).unwrap();
        // Once, whole, and nothing of what is in it.
        assert_eq!((found.directories.as_slice(), found.files.len()), ([words(&a)].as_slice(), 1));
        let value = answer(named(&[words(&a)], true), |_| panic!("registered"));
        assert_eq!(value, json!({ "ok": true, "files": [], "directory": words(&a) }));
        // Several are none, by their names, and the files with them are not held.
        let value = answer(named(&[words(&a), words(&file), words(&b)], true), |_| panic!("registered"));
        assert_eq!(value, json!({ "ok": false, "reason": "multiple_directories", "names": ["a b 文", "b"] }));
        // One bad entry is still the whole paste's.
        for bad in [words(&root.path().join("gone")), format!("{}/", words(&a)), format!("{}/../b", words(&a)), "b".to_owned(), "//server/share".to_owned()] {
            assert!(named(&[words(&a), bad.clone()], true).is_none(), "{bad}");
            assert!(named(&[bad.clone()], true).is_none(), "{bad}");
        }
        std::fs::remove_dir(&b).unwrap();
        assert!(named(&[words(&b)], true).is_none());
        #[cfg(unix)]
        {
            use std::os::unix::fs::{PermissionsExt, symlink};
            symlink(&a, root.path().join("link")).unwrap();
            // A link counts as what it points to, under its own path.
            assert_eq!(named(&[words(&root.path().join("link")), words(&a)], true).unwrap().directories, [words(&root.path().join("link"))]);
            std::fs::create_dir(&b).unwrap();
            std::fs::set_permissions(&b, std::fs::Permissions::from_mode(0o000)).unwrap();
            if std::fs::read_dir(&b).is_err() {
                assert!(named(&[words(&b)], true).is_none());
            }
            assert!(named(&["/dev/null".to_owned()], true).is_none());
        }
    }

    #[test]
    fn only_one_whole_path_waits_for_the_console() {
        let unix = |text: &str| names_one_path(text, false);
        for held in ["/tmp/a", "/tmp/a b.txt\n", "\r\n\"/tmp/a b\"\r\n", "'/tmp/文'", "file:///tmp/a%20b", "/bin/ls -la"] {
            assert!(unix(held), "{held:?}");
        }
        for text in ["", " ", "hello", "see /tmp/a", "/tmp/a\n/tmp/b", "/tmp/a\nand this", "~/a", "./a", "/", "//server/a", "/tmp/", "file://server/a", "https://a.b/c", "\"/tmp/a", "/tmp/\ta"] {
            assert!(!unix(text), "{text:?}");
        }
        assert!(names_one_path("C:\\a b.txt", true) && !names_one_path("\\\\server\\a", true) && !names_one_path("/tmp/a", true));
        // Of the composer alone: any other field keeps what it asked of nsh.
        assert!(goes_in_at_once(Some("chat-composer-input"), "hello"));
        assert!(!goes_in_at_once(Some("other"), "hello") && !goes_in_at_once(None, "hello"));
        if !cfg!(windows) {
            assert!(!goes_in_at_once(Some("chat-composer-input"), "/tmp/a"));
        }
    }

    #[test]
    fn a_file_is_checked_again_at_its_upload() {
        let root = dir("morph-paste-recheck-");
        let file = root.path().join("notes.txt");
        std::fs::write(&file, b"one").unwrap();
        let path = resolve(&[words(&file)]).unwrap().remove(0).file.path;
        std::fs::write(&file, b"longer now").unwrap();
        assert_eq!(recheck(&path).unwrap().size, 10);
        std::fs::remove_file(&file).unwrap();
        assert_eq!(recheck(&path).unwrap_err(), UNAVAILABLE);
        std::fs::create_dir(&file).unwrap();
        assert_eq!(recheck(&path).unwrap_err(), UNAVAILABLE);
        #[cfg(unix)]
        {
            std::fs::remove_dir(&file).unwrap();
            let pipe = std::ffi::CString::new(words(&file)).unwrap();
            assert_eq!(unsafe { libc::mkfifo(pipe.as_ptr(), 0o600) }, 0);
            assert_eq!(recheck(&path).unwrap_err(), UNAVAILABLE);
            assert!(open_regular(&path).is_err());
        }
    }

    #[test]
    fn an_answer_registers_all_or_nothing_and_bounds_its_previews() {
        let root = dir("morph-paste-answer-");
        let mut entries = Vec::new();
        for (name, size) in [("a.png", PREVIEW_MAX_BYTES - 10), ("b.png", 11), ("c.png", 10)] {
            let path = root.path().join(name);
            File::create(&path).unwrap().set_len(size).unwrap();
            entries.push(words(&path));
        }
        let mut registered = Vec::new();
        assert_eq!(answer(None, |_| panic!("registered")), json!({ "ok": false }));
        let value = answer(named(&entries, false), |file| {
            registered.push(file.name);
            registered.len().to_string()
        });
        assert_eq!(registered, ["a.png", "b.png", "c.png"]);
        let previews: Vec<bool> = value["files"].as_array().unwrap().iter().map(|f| f["preview"] != "").collect();
        assert_eq!(previews, [true, false, true]);
        assert_eq!((&value["ok"], &value["files"][1]["id"], &value["files"][1]["size"]), (&json!(true), &json!("2"), &json!(11)));
        // No path is told to the app.
        assert!(!value.to_string().contains(root.path().to_str().unwrap()));
    }
}
