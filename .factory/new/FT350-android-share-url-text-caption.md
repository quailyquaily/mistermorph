# Android share target: accept URLs, text, and captions, not only files

## lyric · 2026-12-25 23:18

Support URLs in the Morph mobile share target, and align iOS later (FT351/FT352). Android first.

Current state (verified against `origin/master@0b8f8dd86`): Android already receives files via `ShareReceiveActivity` (`ACTION_SEND` / `ACTION_SEND_MULTIPLE`, MIME `*/*`, staging under `SharedFiles.java`), routing to a new topic in Topics mode or to Solo in Solo mode, without auto-sending. But it only reads `EXTRA_STREAM` and ClipData `content:` URIs. A share with no file URI is dropped with a "files only" notice. `EXTRA_TEXT`, `EXTRA_SUBJECT` / `EXTRA_TITLE`, and ClipData text are never read, so:

- pure URL / link shares: rejected
- pure text shares: rejected
- file + caption shares: file kept, caption/subject silently lost

### Required behaviour

1. Read `EXTRA_TEXT` (body), `EXTRA_SUBJECT` falling back to `EXTRA_TITLE` (subject/title), and ClipData item text as fallback when no `EXTRA_TEXT`. Do not read `EXTRA_HTML_TEXT`.
2. Stage text alongside files: extend the staging record (`SharedFiles` on native, `IncomingShare` in host/TS) with optional `text` and `subject`. Keep the files-only mimes/uri staging unchanged.
3. Composer insertion: if the draft is empty, fill it with the shared text; if non-empty, append without overwriting. When subject/title is present and not already contained in the text, compose `subject\ntext`. When files are attached and the composer would otherwise be empty, keep the existing default body ("Please review the attached files." localized equivalent already in use). Text presence suppresses that default.
4. Routing unchanged: Topics mode -> new-topic draft; Solo mode -> `_solo` draft. No auto-send. Existing draft protection unchanged.
5. File + caption: caption becomes body text per (3); files still attach.
6. Pure text/URL share with no files must not be dropped and must not create an empty topic.
7. Limits and safety: cap shared text (64 KiB, truncate with visible products behaviour consistent with the app — at minimum do not crash or silently send an unbounded body). Treat URLs as plain text: no fetching, no preview expansion, no scheme allowlist/blocklist (the app does not open it), no background download. Keep the existing 128 MiB per-file / 32-file incoming limits for files.
8. Temporary staging for a text-only share may be released once written into the draft; document the accepted loss if the process dies in between.

### Out of scope

- iOS share extension (FT351 spike, FT352 implementation).
- Changing the file-share flow, upload limits, or model image rules (max 3 images, 5 MiB each, JPEG/PNG/WebP).
- Auto-submitting on share, or opening/fetching shared URLs.
- `EXTRA_HTML_TEXT` rich text.

### Acceptance

- Android Chrome share of a web page (title + URL) while Morph is closed, foreground, and background: composer shows `title\nURL`, nothing auto-sent, destination follows Topics/Solo mode.
- Pure text share and file+caption share both land correctly; caption no longer lost.
- Existing file shares (single/multiple, FT347 behaviour) unchanged; existing unsent draft is never overwritten.
- No network request to the shared URL is made at any point between share and send (verifiable in tests/logs by construction: no fetch code path for shared text).
- Oversized text is truncated safely; empty everything is a no-op with the existing notice.
- Relevant tests pass: Android manifest/host tests, console-nsh checks (`nsh check`, `web/console-nsh/scripts/test.sh` per factory rules) for the share/composer paths touched.

### References

- CC investigation 2026-12-25 on `origin/master@0b8f8dd86`: `scripts/android-manifest.mjs` (share filters already `*/*`), `ShareReceiveActivity`, `SharedFiles.java`, console-nsh `IncomingShare` / composer pending-share handling.
- Prior file-share item: FT347 (done).
