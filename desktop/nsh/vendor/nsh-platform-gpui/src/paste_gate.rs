//! Pastes an app holds, and the ones it lets go in at once.
//!
//! With `pasteBehavior="report"` the app puts a paste's text in itself, with `insertText`: after its
//! script heard the paste, so a key pressed right after it may come first. An app that holds a few
//! of a field's pastes only says which go in as any paste does, here on the window's thread
//! ([`set_paste_gate`]). Such a paste is still reported, marked by [`INSERTED`] as the first of its
//! URLs, so that the app does not put it in again.

use std::sync::OnceLock;

/// The mark of a reported paste that went in at once, among its URLs. It names no file.
pub(crate) const INSERTED: &str = "file:#morph-inserted";

/// Whether a paste of this text alone goes in at once, into the field with this `testID`.
pub type PasteGate = fn(Option<&str>, &str) -> bool;

static GATE: OnceLock<PasteGate> = OnceLock::new();

/// Says which pastes into fields with `pasteBehavior="report"` go in at once all the same (asked of
/// a paste that holds text and nothing else, into a field that listens to pastes). Once, before the
/// app opens; without it none do.
pub fn set_paste_gate(gate: PasteGate) {
    let _ = GATE.set(gate);
}

/// Whether `paste` goes in at once. Marks it if so.
pub(crate) fn lets_in(test_id: Option<&str>, paste: &mut nsh_core::PasteEvent) -> bool {
    let text_only = paste.files.is_empty() && paste.uris.is_empty() && !paste.text.is_empty();
    let lets = text_only && GATE.get().is_some_and(|gate| gate(test_id, &paste.text));
    if lets {
        paste.uris.push(INSERTED.to_owned());
    }
    lets
}
