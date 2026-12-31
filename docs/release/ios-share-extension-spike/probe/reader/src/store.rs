//! The shares the probe's extension staged (`../../ShareViewController.swift`), as the app reads
//! them: `<App Group container>/shared/<id>/{text,subject,ready}`. The directory is the only
//! state: nothing is kept in memory, so what `pending` answers is what is on disk.
//!
//! As the Android app's store (`web/console-nsh/android/src/.../SharedFiles.java`):
//! - a share counts once its `ready` file is there (the writer writes it last);
//! - `pending` takes nothing: a share waits until `release` deletes it;
//! - a share without `ready` after [`STAGING_MS`], and any share after [`KEEP_MS`], is removed;
//! - text is cut to [`MAX_TEXT_BYTES`] and a subject to [`MAX_SUBJECT_BYTES`] at a whole
//!   character, again on reading, whatever the writer left.
//!
//! Only the standard library, so it is tested where no iOS SDK is:
//! `rustc --edition 2021 --test src/store.rs -o store-tests && ./store-tests`.

use std::fs;
use std::io::Read;
use std::path::Path;

/// A share waits this long for the app to take it.
pub const KEEP_MS: u64 = 3 * 24 * 60 * 60 * 1000;
/// A share still without its `ready` after this long was cut short.
pub const STAGING_MS: u64 = 30 * 60 * 1000;
/// UTF-8 bytes of a share's text and of its subject.
pub const MAX_TEXT_BYTES: usize = 64 * 1024;
pub const MAX_SUBJECT_BYTES: usize = 1024;

/// One staged share. Text only in this iteration: it never has files.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Share {
    pub id: String,
    /// Empty when the share has none.
    pub text: String,
    pub subject: String,
}

/// Whether `id` names a share: 8 to 40 lower-case hex digits, so never a path (`..`, `/`).
pub fn valid_id(id: &str) -> bool {
    (8..=40).contains(&id.len()) && id.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
}

/// When the share came, in milliseconds: an id's first twelve hex digits. 0 for a shorter id,
/// which is then too old to wait.
fn came(id: &str) -> u64 {
    id.get(..12).and_then(|head| u64::from_str_radix(head, 16).ok()).unwrap_or(0)
}

/// The shares that wait in `shared`, oldest first. Removes shares cut short and shares too old
/// to wait; a share that is ready and not too old is never touched here. No directory, or one
/// that cannot be read, is no shares.
pub fn pending(shared: &Path, now_ms: u64) -> Vec<Share> {
    let mut ids: Vec<String> = match fs::read_dir(shared) {
        Ok(entries) => entries
            .filter_map(|entry| entry.ok())
            .filter_map(|entry| entry.file_name().into_string().ok())
            .filter(|name| valid_id(name))
            .collect(),
        Err(_) => return Vec::new(),
    };
    // Ids sort by when the share came.
    ids.sort();
    let mut shares = Vec::new();
    for id in ids {
        let dir = shared.join(&id);
        // A real directory only: a link is not followed, and is left as it is.
        if !fs::symlink_metadata(&dir).map(|meta| meta.is_dir()).unwrap_or(false) {
            continue;
        }
        let came = came(&id);
        if !is_file(&dir.join("ready")) {
            if came > now_ms || now_ms - came > STAGING_MS {
                let _ = fs::remove_dir_all(&dir);
            }
            continue;
        }
        if came <= now_ms && now_ms - came > KEEP_MS {
            let _ = fs::remove_dir_all(&dir);
            continue;
        }
        shares.push(Share {
            text: read_text(&dir.join("text"), MAX_TEXT_BYTES),
            subject: read_text(&dir.join("subject"), MAX_SUBJECT_BYTES),
            id,
        });
    }
    shares
}

/// Lets the share `id` go: its directory is deleted. Answers whether one was deleted, so a second
/// release, an unknown id and anything that is not an id (`..`, a path, upper case) do nothing.
pub fn release(shared: &Path, id: &str) -> bool {
    if !valid_id(id) {
        return false;
    }
    let dir = shared.join(id);
    if !fs::symlink_metadata(&dir).map(|meta| meta.is_dir()).unwrap_or(false) {
        return false;
    }
    fs::remove_dir_all(&dir).is_ok()
}

/// `shares` as the JSON `morph.share.pending` answers (lib/mobileHost.ts `sharePending`):
/// `[{"id":…,"files":[],"text":…,"subject":…}]`, `text` and `subject` only when there is one.
pub fn to_json(shares: &[Share]) -> String {
    let mut out = String::from("[");
    for (index, share) in shares.iter().enumerate() {
        if index > 0 {
            out.push(',');
        }
        out.push_str("{\"id\":");
        quote(&share.id, &mut out);
        out.push_str(",\"files\":[]");
        if !share.text.is_empty() {
            out.push_str(",\"text\":");
            quote(&share.text, &mut out);
        }
        if !share.subject.is_empty() {
            out.push_str(",\"subject\":");
            quote(&share.subject, &mut out);
        }
        out.push('}');
    }
    out.push(']');
    out
}

fn quote(text: &str, out: &mut String) {
    out.push('"');
    for c in text.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            // The other control characters, and the two line ends JSON allows but JS source does not.
            c if (c as u32) < 0x20 || c == '\u{2028}' || c == '\u{2029}' => {
                out.push_str(&format!("\\u{:04x}", c as u32));
            }
            c => out.push(c),
        }
    }
    out.push('"');
}

fn is_file(path: &Path) -> bool {
    fs::symlink_metadata(path).map(|meta| meta.is_file()).unwrap_or(false)
}

/// `text` within `max` UTF-8 bytes, cut at a whole character.
pub fn bounded(text: &str, max: usize) -> &str {
    if text.len() <= max {
        return text;
    }
    let mut end = max;
    while end > 0 && !text.is_char_boundary(end) {
        end -= 1;
    }
    &text[..end]
}

/// A kept text as it was written, or "": no file, or only white space. No more than `max` bytes
/// (and one character's worth) are read whatever is in the file; bytes that are not UTF-8 become
/// U+FFFD, and the result is cut to `max` bytes again.
fn read_text(path: &Path, max: usize) -> String {
    if !is_file(path) {
        return String::new();
    }
    let mut bytes = Vec::new();
    let read = fs::File::open(path).and_then(|file| file.take(max as u64 + 4).read_to_end(&mut bytes));
    if read.is_err() {
        return String::new();
    }
    // A cut inside the last character leaves a broken tail: drop it before decoding, so the cap
    // does not itself make a U+FFFD.
    let cut = bytes.len() > max;
    let mut text = String::from_utf8_lossy(&bytes).into_owned();
    if cut {
        while text.ends_with('\u{fffd}') && text.len() > max {
            text.pop();
        }
    }
    let text = bounded(&text, max);
    if text.trim().is_empty() { String::new() } else { text.to_owned() }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::path::PathBuf;
    use std::sync::atomic::{AtomicU32, Ordering};

    static NEXT: AtomicU32 = AtomicU32::new(0);
    const NOW: u64 = 0x0190_0000_0000; // twelve hex digits of milliseconds

    /// A fresh `shared` directory under the system's temporary one ($TMPDIR).
    struct Root(PathBuf);
    impl Root {
        fn new() -> Root {
            let dir = std::env::temp_dir().join(format!(
                "morph-share-probe-{}-{}",
                std::process::id(),
                NEXT.fetch_add(1, Ordering::SeqCst)
            ));
            fs::create_dir_all(dir.join("shared")).unwrap();
            Root(dir)
        }
        fn shared(&self) -> PathBuf {
            self.0.join("shared")
        }
        /// Stages a share as the extension does: `text`, `subject`, then `ready` when asked.
        fn stage(&self, id: &str, text: Option<&[u8]>, subject: Option<&[u8]>, ready: bool) {
            let dir = self.shared().join(id);
            fs::create_dir_all(&dir).unwrap();
            if let Some(text) = text {
                fs::write(dir.join("text"), text).unwrap();
            }
            if let Some(subject) = subject {
                fs::write(dir.join("subject"), subject).unwrap();
            }
            if ready {
                fs::write(dir.join("ready"), b"1").unwrap();
            }
        }
        fn has(&self, id: &str) -> bool {
            self.shared().join(id).exists()
        }
    }
    impl Drop for Root {
        fn drop(&mut self) {
            let _ = fs::remove_dir_all(&self.0);
        }
    }

    /// An id as the extension makes it: the time and sixteen more hex digits.
    fn id(at: u64, tail: &str) -> String {
        format!("{at:012x}{tail:0>16}")
    }

    #[test]
    fn ids_are_hex_of_a_bounded_length_and_never_a_path() {
        assert!(valid_id("0123abcd"));
        assert!(valid_id(&"a".repeat(40)));
        for bad in ["", "0123abc", &"a".repeat(41), "0123ABCD", "0123abcg", "../0123abcd", "0123abcd/..", "0123abcd/1", "..", ".", "0123 abcd", "0123abcd\n", "０１２３４５６７"] {
            assert!(!valid_id(bad), "{bad:?}");
        }
    }

    #[test]
    fn no_directory_is_no_shares() {
        let root = Root::new();
        assert_eq!(pending(&root.0.join("missing"), NOW), vec![]);
        assert_eq!(pending(&root.shared(), NOW), vec![]);
        // A file where the directory should be.
        fs::write(root.0.join("file"), b"x").unwrap();
        assert_eq!(pending(&root.0.join("file"), NOW), vec![]);
        assert!(!release(&root.0.join("missing"), "0123abcd"));
    }

    #[test]
    fn shares_come_oldest_first_with_their_text_and_subject() {
        let root = Root::new();
        let (first, second, third) = (id(NOW - 3000, "b"), id(NOW - 2000, "a"), id(NOW - 1000, "c"));
        root.stage(&third, Some(b"third"), None, true);
        root.stage(&first, Some("https://example.com/a?b=c&d=é".as_bytes()), Some(b"A page"), true);
        root.stage(&second, None, Some(b"Only a title"), true);
        let shares = pending(&root.shared(), NOW);
        assert_eq!(
            shares,
            vec![
                Share { id: first.clone(), text: "https://example.com/a?b=c&d=é".into(), subject: "A page".into() },
                Share { id: second.clone(), text: "".into(), subject: "Only a title".into() },
                Share { id: third.clone(), text: "third".into(), subject: "".into() },
            ]
        );
        // Asking takes nothing: the same answer again, and everything still on disk.
        assert_eq!(pending(&root.shared(), NOW), shares);
        assert!(root.has(&first) && root.has(&second) && root.has(&third));
    }

    #[test]
    fn a_share_without_ready_is_not_seen_and_goes_once_it_is_stale() {
        let root = Root::new();
        let fresh = id(NOW - STAGING_MS, "1");
        let stale = id(NOW - STAGING_MS - 1, "2");
        let future = id(NOW + 1, "3");
        root.stage(&fresh, Some(b"half"), None, false);
        root.stage(&stale, Some(b"half"), None, false);
        root.stage(&future, Some(b"half"), None, false);
        assert_eq!(pending(&root.shared(), NOW), vec![]);
        assert!(root.has(&fresh));
        assert!(!root.has(&stale));
        assert!(!root.has(&future));
        // Once its `ready` is written it is seen.
        fs::write(root.shared().join(&fresh).join("ready"), b"1").unwrap();
        assert_eq!(pending(&root.shared(), NOW).len(), 1);
    }

    #[test]
    fn a_ready_share_waits_three_days_and_no_longer() {
        let root = Root::new();
        let kept = id(NOW - KEEP_MS, "1");
        let old = id(NOW - KEEP_MS - 1, "2");
        let short = "0123abcd"; // no time in it: too old to wait
        root.stage(&kept, Some(b"kept"), None, true);
        root.stage(&old, Some(b"old"), None, true);
        root.stage(short, Some(b"short"), None, true);
        let shares = pending(&root.shared(), NOW);
        assert_eq!(shares.iter().map(|share| share.id.as_str()).collect::<Vec<_>>(), vec![kept.as_str()]);
        assert!(root.has(&kept));
        assert!(!root.has(&old));
        assert!(!root.has(short));
        // A clock that went back does not delete a share that is ready.
        let ahead = id(NOW + 60_000, "3");
        root.stage(&ahead, Some(b"ahead"), None, true);
        assert_eq!(pending(&root.shared(), NOW).len(), 2);
        assert!(root.has(&ahead));
    }

    #[test]
    fn names_that_are_no_ids_are_skipped_and_left() {
        let root = Root::new();
        root.stage("NOTANID0", Some(b"x"), None, true);
        root.stage("notes", Some(b"x"), None, true);
        fs::write(root.shared().join(id(NOW, "f")), b"a file, not a share").unwrap();
        assert_eq!(pending(&root.shared(), NOW), vec![]);
        assert!(root.has("NOTANID0") && root.has("notes") && root.has(&id(NOW, "f")));
        assert!(!release(&root.shared(), &id(NOW, "f")));
        assert!(root.has(&id(NOW, "f")));
    }

    #[test]
    fn text_and_subject_are_cut_at_a_whole_character_on_reading() {
        let root = Root::new();
        let share = id(NOW, "1");
        // Three-byte characters: 64 KiB is not a multiple of three, nor is 1 KiB.
        let long_text = "語".repeat(MAX_TEXT_BYTES);
        let long_subject = "é".repeat(MAX_SUBJECT_BYTES) + "x";
        root.stage(&share, Some(long_text.as_bytes()), Some(format!("x{long_subject}").as_bytes()), true);
        let shares = pending(&root.shared(), NOW);
        let (text, subject) = (&shares[0].text, &shares[0].subject);
        assert_eq!(text.len(), MAX_TEXT_BYTES - MAX_TEXT_BYTES % 3);
        assert!(text.chars().all(|c| c == '語'));
        assert_eq!(subject.len(), MAX_SUBJECT_BYTES - 1);
        assert!(subject.starts_with('x') && subject[1..].chars().all(|c| c == 'é'));
        // At the bound exactly nothing is cut.
        let exact = "a".repeat(MAX_TEXT_BYTES);
        let other = id(NOW, "2");
        root.stage(&other, Some(exact.as_bytes()), None, true);
        assert_eq!(pending(&root.shared(), NOW)[1].text, exact);
        assert_eq!(bounded("añ", 2), "a");
        assert_eq!(bounded("añ", 3), "añ");
        assert_eq!(bounded("😀", 3), "");
    }

    #[test]
    fn white_space_alone_and_bytes_that_are_no_text_are_handled() {
        let root = Root::new();
        let blank = id(NOW, "1");
        let broken = id(NOW, "2");
        root.stage(&blank, Some(b" \n\t "), Some(b"\n"), true);
        root.stage(&broken, Some(b"ok \xff\xfe end"), None, true);
        // A directory where a text should be is no text.
        fs::create_dir_all(root.shared().join(&broken).join("subject")).unwrap();
        let shares = pending(&root.shared(), NOW);
        assert_eq!(shares[0], Share { id: blank, text: "".into(), subject: "".into() });
        assert_eq!(shares[1].text, "ok \u{fffd}\u{fffd} end");
        assert_eq!(shares[1].subject, "");
    }

    #[test]
    fn release_deletes_one_share_once() {
        let root = Root::new();
        let (first, second) = (id(NOW - 2, "1"), id(NOW - 1, "2"));
        root.stage(&first, Some(b"one"), None, true);
        root.stage(&second, Some(b"two"), None, true);
        assert!(release(&root.shared(), &first));
        assert!(!root.has(&first));
        assert!(root.has(&second));
        assert_eq!(pending(&root.shared(), NOW).len(), 1);
        // Again, and an id nothing has: nothing happens.
        assert!(!release(&root.shared(), &first));
        assert!(!release(&root.shared(), &id(NOW, "9")));
        assert!(root.has(&second));
    }

    #[test]
    fn release_refuses_what_is_not_an_id() {
        let root = Root::new();
        let share = id(NOW, "abc");
        root.stage(&share, Some(b"kept"), None, true);
        // Something beside `shared` that a path out of it would reach.
        let outside = root.0.join("0123abcd");
        fs::create_dir_all(&outside).unwrap();
        fs::write(root.0.join("keep.txt"), b"keep").unwrap();
        for bad in ["", ".", "..", "../0123abcd", &format!("{share}/.."), &format!("../shared/{share}"), &format!("{share}/"), &format!("/{share}"), &share.to_uppercase(), &format!("{share}\0"), "*"] {
            assert!(!release(&root.shared(), bad), "{bad:?}");
        }
        assert!(root.has(&share));
        assert!(outside.is_dir());
        assert!(root.0.join("keep.txt").is_file());
        assert!(root.shared().is_dir());
    }

    #[cfg(unix)]
    #[test]
    fn a_link_is_neither_read_nor_followed() {
        let root = Root::new();
        let target = root.0.join("target");
        fs::create_dir_all(&target).unwrap();
        fs::write(target.join("text"), b"elsewhere").unwrap();
        fs::write(target.join("ready"), b"1").unwrap();
        let link = id(NOW, "1");
        std::os::unix::fs::symlink(&target, root.shared().join(&link)).unwrap();
        assert_eq!(pending(&root.shared(), NOW), vec![]);
        assert!(!release(&root.shared(), &link));
        assert!(target.join("text").is_file());
        // A share whose text is a link to a file elsewhere has no text.
        let share = id(NOW, "2");
        root.stage(&share, None, Some(b"title"), true);
        std::os::unix::fs::symlink(target.join("text"), root.shared().join(&share).join("text")).unwrap();
        assert_eq!(pending(&root.shared(), NOW), vec![Share { id: share, text: "".into(), subject: "title".into() }]);
    }

    #[test]
    fn the_answer_is_json_without_empty_text_or_subject() {
        assert_eq!(to_json(&[]), "[]");
        let shares = vec![
            Share { id: "0123abcd".into(), text: "a \"quoted\" \\ line\nnext\ttab \u{1} \u{2028}é😀".into(), subject: "".into() },
            Share { id: "0123abce".into(), text: "".into(), subject: "Title".into() },
            Share { id: "0123abcf".into(), text: "".into(), subject: "".into() },
        ];
        assert_eq!(
            to_json(&shares),
            concat!(
                r#"[{"id":"0123abcd","files":[],"text":"a \"quoted\" \\ line\nnext\ttab \u0001 \u2028é😀"},"#,
                r#"{"id":"0123abce","files":[],"subject":"Title"},"#,
                r#"{"id":"0123abcf","files":[]}]"#
            )
        );
    }
}
