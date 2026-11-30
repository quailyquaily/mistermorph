---
date: 2026-11-29
title: Pasting files and local file paths into the chat composer
status: implemented (no real clipboard, file manager, desktop OS or device checked); what a paste means was changed by feat_20261130_composer_paste_intent.md
---

# Pasting files and local file paths into the chat composer

Builds on image pastes (`feat_20261128_composer_image_paste.md`): its image checks, upload budgets,
transport and model rules hold unchanged unless this page says otherwise.

**Superseded in part by `feat_20261130_composer_paste_intent.md`**: where it attaches the files of
pasted path text at once, keeps the text of a paste beside its files, and takes no directory, this page
says how it was. Its checks, grammar, limits, order and the browser's ids still hold.

## Behaviour

A paste into the focused chat composer attaches the ordinary files the platform delivers, and, in the
desktop app, the local files the paste names. They become pending attachments of the draft through the
upload every picked, dropped or pasted-image file takes (pill, preview, Retry, Remove,
`file_references`). The paste's text goes into the field as before **and stays there**, a path's own
text too. A paste never sends, starts a task, or changes a workspace. The rules are in
`web/console-nsh/components/chat/filePaste.ts` (`createComposerPaste`); the controller gives it the
draft, the upload and the notices.

### Delivered files (every platform)

- A file that is held to be an image (`imagePaste.ts` `heldAsImage`) is checked, named or refused as
  FT197 says: one of an image type; of an image extension, whatever its type; without a name and
  without a type; or named, without a type, and starting with PNG, JPEG, WebP or GIF bytes.
- Any other file is attached as it is, an empty one too: PDF, text, HTML, archives, files without an
  extension or type. `BM`, a TIFF header and markup do not make an image of a named file without a
  type (text that starts with "BM", camera raws, XML). Nothing attached is run; HTML is previewed as
  text, as any attached HTML was. A file that came without a name is `clipboard-file-<n>` with the
  extension of its type.

### Named files (the desktop app)

- `file:` URLs of a file manager's copy (macOS, Windows), or a paste whose whole text is absolute local
  paths or local `file:` URLs, one a line (blank lines aside, at most 100). A path may stand in one
  matching pair of quotes. A path is literal: spaces, Unicode, `%`, `*`, `$` and a trailing space are
  the name's own; nothing is expanded or run. `file:` URLs are decoded once; a malformed escape, an
  encoded separator or control character, a query, a fragment, white space or a host other than
  `localhost` makes it text. Relative paths, `~`, variables, prose, UNC paths, `//host` paths, `.` and
  `..` steps and every other scheme are text, and the host is not asked. Drive-rooted paths are taken
  on Windows alone, `/` paths elsewhere.
- The host (`morph.file.paste`, feature `filePaste`, `desktop/nsh/src/paste.rs`) checks the words again,
  then the disk: every step of the path and each symbolic link is read in turn and must stay on this
  device (on Windows no share, device, stream, reserved name or mapped network drive), and the file
  must be a regular one that opens for reading, which it reads 64 bytes of at each end. Directories,
  pipes, devices and sockets are never opened. All entries or none; nothing is logged or said of the
  rest. It answers ids, never paths, and one file named twice (a link, a URL and a path) once.
- A named file with an image extension is checked like an image (one `.png` that holds a JPEG is
  uploaded as `.jpg`; a GIF is refused); any other is attached as it is.
- At its upload a pasted file is looked at again. Gone, replaced or unreadable, the pill says to copy
  and paste again, without Retry. Other failures are as for any upload.
- The bytes go to the selected agent, local or remote; a path never does (but for the text the user
  pasted and sends).

### What is an ordinary paste, in silence

A browser, a phone app or a desktop app without `filePaste` (nothing is asked); text that is not
only paths; a missing, unreadable or special file, a folder, or one such entry among good ones; a
composer that takes no files now (an edit, a send under way, no agent), the TODO list; a disk that does
not answer in 10 seconds (a later answer goes back). Delivered files a composer cannot take are
refused with the reason, as images were.

### One source, order, budgets

- Files delivered with bytes are all a paste attaches, then its URLs, and only a paste of neither has
  its text looked at: whether a path beside a delivered file is the same file cannot be told, and a
  name proves nothing. A path pasted together with an image or file is therefore only text. The same
  paste made twice attaches twice.
- 128 MiB a file; 256 MiB a paste, ordinary files and images together, after the host counted a file
  named twice once. In the paste's order: one that would pass it is refused and named, a later one
  that fits is taken. Two uploads at once, as before.
- Pastes are taken one after another, in the order they were made. One whose draft (agent, topic, sent
  draft, page, the workspace chosen for the next message, the topic's workspace changed here) is no
  longer on screen is dropped without a word, its files given back to the host; one still waiting then
  asks the host nothing. The files are uploaded to the agent of the draft the paste was made in, or to
  none: a page that was left uploads nothing.

### When a paste is made (browsers)

In a browser nsh's runtime reads a paste's files (`arrayBuffer`) and only then raises `onPaste`, to the
field's handler of the time of the paste, which may be of a page left since. So the page's host
(`host.js` `watchPastes`, a capturing `paste` listener) tells the app of a paste with files during the
ClipboardEvent (`morph.paste.start`, an id; nothing of the clipboard). The controller takes the draft,
the agent, what blocks the composer and the paste's place in the order there. The id goes with the
paste as the first of its `file:` URLs (`file:#morph-paste-<id>`): the event's `clipboardData` is
answered by the browser's own, but for that list and the reads of its files, which are known to their
end (`morph.paste.end`).

- A paste that comes with an id the composer was not told of, or whose draft, agent or page changed
  since, attaches nothing and says nothing. Its text is in the field it was pasted into.
- A later paste waits for an earlier one of the same draft, however long that is read; one of another
  draft holds up none. One that ends without coming (a read that failed, another field's paste, a
  field without `onPaste`) holds up none. A failed read is, as before, only in the browser's console.
- A message sent while a paste is still read goes without its file.
- Only a browser's page marks pastes, and only there is the mark looked at. On the desktop, Android and
  iOS the platform reads the clipboard itself, on its user interface's thread, and raises `onPaste`
  with the bytes: what the user does after a paste comes after it. A draft the app changes by itself
  during such a read is not told apart (from the sources, not exercised).

## Decisions and limits

- **File systems mounted on the device** (NFS, SMB or FUSE mounts on Linux and macOS) are paths of the
  device and cannot be told from local ones by the path: they are taken, within the 10 seconds.
  Windows' mapped drives say they are remote and are refused.
- A command that is nothing but an absolute path (`/bin/ls`) is a path.
- **A copied file's URL names exactly that file** (`desktop/nsh/patches/nsh-paste-paths.patch`,
  `paste_paths.rs` of the vendored nsh-platform-gpui). nsh's conversion made every `\` a `/`, so a
  macOS file named `a\b` was told as the file `b` of the folder `a`, which could have been attached
  instead. A Unix path's bytes are now percent-encoded as they are (`\` is `%5C`, `%` is `%25`, Unicode
  and other bytes too), and the host decodes them once to the same path. On Windows a drive's path is
  a URL of `/`s; a share, device, verbatim or relative path has none. A path without a URL is told as
  `file:`, so nothing of that copy is attached, nor is its text taken for a path. No file or network
  is looked at to make a URL. A file manager's copy whose paths GPUI itself cannot read (a Windows
  name that is not UTF-16, a macOS name UTF-8 cannot hold) is missing those files: GPUI leaves them
  out before nsh sees them.
- Files dragged onto the composer (FT195) still take nsh's conversion: a dropped file with a `\` in
  its name, outside Windows, is told as another path. Not changed here.
- Windows and macOS copies of several files without a text of their own: GPUI makes the pasted text of
  the paths one after another without a separator, which goes into the field as it did before.
- The notices for an image's refusal are FT197's; "pasting images" became "pasting files" where it
  covers both.

## Platforms

"Headless" is nsh's test host handing the field a paste event, "Chrome" a script-made `ClipboardEvent`
with a `DataTransfer` in headless Chrome. Neither is the operating system's clipboard. GPUI's reading
is from gpui-fast 0.1.17's sources.

| Platform | Producer, trigger | What is delivered | Evidence |
| --- | --- | --- | --- |
| Chrome (Linux) | script ClipboardEvent with files | files with bytes | 8/8 pass with `nsh test --target web` |
| Chrome (Linux) | script ClipboardEvent with files whose reads wait | the paste's id at the event, its files when they are read | 7/7 pass with `nsh test --target web`; the whole Console as below |
| Firefox, Safari, mobile browsers | as above | the same standard event and its `clipboardData` | NOT TESTED |
| Chrome (Linux) | script ClipboardEvent with a path or file URL as text | text, nothing asked | pass (as above) |
| Any browser | real file-manager copy, Ctrl/Cmd+V or menu | the browser's files, when it delivers them | NOT TESTED |
| Windows desktop | Explorer copy, Ctrl+V / menu | `CF_HDROP` as `file:` URLs | host's and the URL conversion's Windows code type-checked for x86_64-pc-windows-gnu, their path grammar unit-tested on Linux; NOT TESTED on Windows |
| macOS desktop | Finder copy, Command+V / menu | `NSFilenamesPboardType` as `file:` URLs, and the pasteboard's text | the Unix conversion and its resolution tested on Linux (test window, real files); NOT TESTED on macOS, its pasteboard and Finder included |
| Linux X11 and Wayland desktop | file-manager copy | GPUI reads no `text/uri-list`: the copy's plain text, when the file manager offers one (paths or `file:` URLs, a line each) | host tested on a real file system; the clipboard NOT TESTED; a copy offering only `text/uri-list` or private formats is UNSUPPORTED |
| Desktop | a path copied as text | text | headless with a stand-in host, and the host on a real Linux file system; NOT TESTED in a window |
| Android | paste | files with bytes: images only (InputBox reads `image/*` content URIs) | an ordinary delivered File is attached (headless); another content URI is UNSUPPORTED (the runtime hands images over as bare bytes, without a name or type; what `coerceToText` makes of it is the paste's text); `file:` URIs and path text stay text |
| iOS | paste | files with bytes: images only (nsh-platform-ios `system.rs` `pasted`) | as Android; file references and their grants UNSUPPORTED; the packaged runtime not inspected |

## Tests

- `desktop/nsh/src/paste.rs`, `files.rs`, `host.rs` (`cargo test`, real file system on Linux): the
  grammar for both hosts; order and one source; spaces, Unicode, `%`; links to files, folders, nothing
  and themselves; pipes and devices never opened; permissions; one bad entry refuses all; the check at
  the upload; the uploaded bytes and name; what an answer registers, previews and tells. The URL of a
  copied file resolves to that file with files beside it that its name could be read as (`\`, `%5C`,
  `%2F`, `\\server\share`, `C:\a`, Unicode, other bytes), and to nothing once it is gone.
- The vendored crate's `paste_paths.rs` tests and, in a GPUI test window with GPUI's test clipboard,
  `copied_files_are_pasted_as_the_urls_of_those_files` (`tests.rs`; not part of the app's
  `cargo test`): it fails with nsh's conversion. Not the system's clipboard.
- `web/console-nsh/tests/chat-file-paste.test.tsx`: the grammar, the classes of files, budgets, order,
  one source, silence, staleness and release, typing while the host looks, and the console in a
  browser, the desktop app (current and older), Android and iOS.
  And a browser's pastes told as they are made: read in any order, read across a topic, agent or page
  change or a send, never read; `watchPastes` on its own.
- `web/console-nsh/tests/chat-image-paste-web.test.tsx`: ordinary files and path text in Chrome.
- `web/console-nsh/tests/web/chat-paste-reads.test.tsx`: in Chrome, with the runtime, `host.js` and the
  paste handling as they are, and reads of files that wait for the test. All fail without
  `watchPastes`.
- By hand, the built Console in headless Chrome with a stand-in API and delayed reads (a script's
  ClipboardEvents): with the agent switched while a PDF was read for 1.5 s, the topic switched (a
  delayed PDF; two 110 MiB archives without any delay), the page left, or the message sent, no upload
  is made, where the build before uploaded the files to the other agent, topic or draft; a small paste
  after a slow one is uploaded after it. Not the system's clipboard, nor a slow disk.
