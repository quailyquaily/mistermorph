---
date: 2026-11-30
title: What a paste into the chat composer is meant as
status: implemented (no real clipboard, file manager, desktop OS or device checked)
---

# What a paste into the chat composer is meant as

Builds on `feat_20261129_composer_file_paste.md` (its checks, path grammar, budgets, transport, order)
and replaces its additive text: a file that was pasted is not also written in the draft, and a path
that is only text is asked about first. Nothing is sent by a paste.

## Behaviour

What the clipboard holds decides, never a name, an extension or the look of a path:

| The paste holds | What happens |
| --- | --- |
| Files with their bytes | Attached at once, as before. |
| Copied files (`file:` URLs the platform gives as such) | Attached at once, as before, through the desktop app's host. |
| One copied directory (with or without files) | The workspace of the next message, as a dropped one; the files go into it. |
| Text that is one whole absolute local path or `file:` URL, which the desktop app's host finds | The question. |
| Any other text, a missing or unreadable path, several paths, a browser or phone | Text, as before. |

A `file:` URL that is only text is a path as text.

### Text beside files

Text that only names what came with it is not put in (`textNamesPasted`): each line the path of another
one of the files (with URLs the paths are compared; delivered bytes have no path, so a path's last part
is compared with the file's name), or every one's bare name, or the paths one after another, as GPUI
writes several. Any other text is the user's own and goes in, whatever comes of the files. A copy that
the host cannot have (a share, a missing file) is the text it came with.

### The question

Two cards beside each other at every width, each a picture of the composer after it
(`components/chat/PasteIntentDialog.tsx`): **Upload file** or **Add workspace** on the left, **Insert
text** on the right. Pressing a card answers and closes; Escape, the close button, the scrim and
leaving do neither: no file, no workspace, no text. Upload takes the one file through the upload every
file takes, without its path; the workspace is looked at again and chosen as a dropped one; the text is
exactly what was pasted, put in once. A workspace that cannot be taken here (an agent on another
machine, a conversation without workspaces, one being changed) is a card that says why and takes no
press; a copied directory there is refused with the same reason and puts nothing in. A file that is
gone at its upload says so on its pill, as before; a directory that is gone says so in a notice.
Neither becomes text then.

### Holding the text

The field reports its pastes and puts nothing in (`pasteBehavior="report"`); the text goes in with
`insertText` when it is decided, or never (`components/chat/heldPaste.ts`). It goes where it was pasted:
the selection of that moment follows what is edited meanwhile, an edit over it leaves a caret there, and
the user's own caret stays where it went on. Nothing is inserted to be taken out again. Only the desktop
app with feature `pasteIntent` does this. Its window lets every paste that is text and not one path in
at once (`goes_in_at_once`), so ordinary pastes are as they were, also under a key pressed right after.

### Order and scope

Pastes wait for one another, a question included. Draft, agent, page and workspace are taken as the
paste is made. One that is no longer on screen (another topic, agent or page, a send, an edit, another
workspace) closes the question and drops the paste: its files go back to the host, its text goes
nowhere. A workspace taken by one paste keeps the ones that wait. A card pressed within 0.4 s of the
last answer does not answer the next question.

## Platforms

| Platform | Text of a paste | Evidence |
| --- | --- | --- |
| Desktop app with `pasteIntent` | held as above | headless with a stand-in host; host on a real Linux file system; `insertText` and the gate in a GPUI test window with GPUI's test clipboard; NOT TESTED with a system clipboard or file manager, on macOS or Windows |
| Desktop app without it | put in by the platform; copied files are attached beside it (as before), a path is only text | headless |
| Browser | put in by the browser, but text that only names the files delivered with it, in this composer (`host.js` `textNamesFiles`) | the host's listener in unit tests, Chrome with script-made ClipboardEvents; NOT TESTED in Firefox, Safari or with a system clipboard |
| Android, iOS | put in by the platform, always: a path beside a delivered image stays in the field (`insertText` is not there) | UNSUPPORTED, unchanged |

- On Linux GPUI reads no `text/uri-list`: a file manager's copy is text there, and asks.
- On macOS and Wayland GPUI gives a clipboard's text before its image (FT197): an image copied with its
  path as text is the path, and asks.
- Several paths as text are text: they were attached before.
- A path with a trailing separator is not in the grammar, and is text.
- The bytes of an unnamed image and a path to it cannot be told to be the same: both are kept.

## Tests

- `web/console-nsh/tests/chat-paste-intent.test.tsx`, `paste-intent-dialog.test.tsx` (headless),
  `tests/web/chat-held-paste.test.tsx` (Chrome: a real field's caret and selection).
- `desktop/nsh/src/paste.rs`; the vendored crate's `tests.rs`
  (`an_app_puts_in_the_pastes_it_holds_and_the_others_go_in_at_once`, not part of the app's `cargo test`).
