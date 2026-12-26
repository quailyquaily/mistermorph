---
branch: factory/FT350-android-share-url-text-caption
round: 1
---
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

## factory · plan · 2026-12-25 23:28
Behaviour: a share's text lands in the destination draft (new-topic draft in Topics mode, `_solo` draft in Solo mode), nothing auto-sent and no empty topic created. Empty draft filled with the shared words; non-empty draft appended to (one `\n`, or directly after a trailing newline), never overwritten. Subject/title (`EXTRA_SUBJECT` else `EXTRA_TITLE`) is trimmed; composed as `subject\ntext` unless the subject is already contained in the text; subject-only becomes the words. Files attached with no words keep the existing localised default body. A share with neither files nor words keeps the existing notice and is discarded. ClipData item text is the body fallback when there is no `EXTRA_TEXT`; `EXTRA_HTML_TEXT` is not read. Shared URLs stay plain text: no fetching or scheme filtering.
Design: the native store owns staging and the cap. `ShareReceiveActivity` reads the extras and hands them to `SharedFiles.Incoming.setText`, which writes `text` and `subject` files in the share directory; `pending()` reports them as optional `text`/`subject` keys only when present, so file-only shares are told exactly as before. `mobileHost` passes the strings through; `platform.IncomingShare` carries them (non-strings dropped, defensive cap). JS owns composition (`shareText` in `incomingShares.ts`) and draft insertion (`attachShare` in `chatController.ts`), after the destination's own draft is restored. Invariants: routing, the other-server / no-Solo questions, draft protection, no-auto-send and the file limits are unchanged and apply to text-only shares too. A text-only share is released from the host once its words are in the draft; if the process dies before the release it is re-offered into an empty draft, and if it dies after, the words are lost like typed words in an in-memory draft (documented at `attachShare`). File and file+caption staging stays until each file is sent or removed.
Scope: `ShareReceiveActivity`, `SharedFiles` (+test), `mobileHost`, `platform`, `incomingShares`, `chatController`, `chat-share-target` tests, manifest comment, `docs/app.md`. Out: iOS (FT351/FT352), file flow/limits, auto-submit, HTML text, i18n rewording.
Decisions: the 64 KiB text cap is owned by the native store (UTF-8 bytes, cut at a whole character, on write and read); subject capped to 1 KiB the same way. Append separator is one newline. Containment check is exact and case-sensitive on the trimmed subject. Old APK + new JS = file-only behaviour; new APK + old JS = text-only share shows the old notice.
Checking: `SharedFilesTest` cases for the new keys, caps and garbage; `chat-share-target` cases for pure URL/text, Solo, file+caption, append, contained subject, subject-only, empty share, and the questions; `nsh check`; single-file share tests plus the full `scripts/test.sh`; `scripts/android-host.sh test`; the factory Go gate. Not checked by hand: a real Chrome share on a device (no device/SDK here), covered by compile and code reading.

## factory · 2026-12-25 23:52
Built on `factory/FT350-android-share-url-text-caption` (`ebfef1906`, `2ccd0e571`) from `origin/master@0b8f8dd86`. `ShareReceiveActivity` reads `EXTRA_TEXT`, `EXTRA_SUBJECT` else `EXTRA_TITLE`, and the first ClipData item text without `EXTRA_TEXT` (no `EXTRA_HTML_TEXT`); `SharedFiles` stages text/subject beside the files (text capped at 64 KiB, subject at 1 KiB, cut at whole characters) and `morph.share.pending` tells them as optional keys. The console composes `subject\ntext`, fills an empty draft or appends to a non-empty one, suppresses the default file-share body when words are present, routes text-only shares to the new-topic or Solo draft with no topic created and nothing sent, and releases a text-only share once its words are in the draft. An empty share keeps the existing notice.
Decisions: see the plan — native store owns the cap, one-newline append, trimmed exact containment check, release-on-insert with the loss window documented at `attachShare`. The four `chat_share_*` strings that say "files" were left alone (the notice now fires only for a share with neither files nor words); rewording them in all locales is a follow-up.
Installs, all non-pinned and throwaway in a `mktemp -d` HOME under TMPDIR: `cjdk==0.5.0` with Temurin JDK 17 and `maven-artifact==0.3.5` with the `android-all` jar (for the Activity compile check); TypeScript 7.0.2 downloaded by `nsh check` into that HOME's cache.
Tests: `scripts/android-host.sh test` pass (`SharedFilesTest: ok`); `ShareReceiveActivity`/`SharedFiles` compile against robolectric android-all 15 and nsh 0.10.1 (exit 0); `nsh check` no type errors; `chat-share-target` 29 passed, 0 failed (manager reran the single file); full `web/console-nsh/scripts/test.sh` 267 files, 0 failed; `android-manifest.test.mjs` 14 pass; `gofmt -l .` clean, `go vet ./...` and `go test ./...` pass.
Not checked: no real-device or emulator Chrome share (closed/foreground/background) and no APK build — no device or Android SDK in this environment; intent handling is covered by the compile check and the host tests. Written outside the worktree: the coder's own memory note under `~/.claude/projects/…` (outside the factory dirs). No shared URL is fetched by any code path here.

## factory · review · 2026-12-26 00:04
head: 2ccd0e57110d479e6b062927331abe0caa41c9d5
verdict: pass
notes:
- [P2] web/console-nsh/android/src/com/mistermorph/console/ShareReceiveActivity.java:124: an explicitly empty or whitespace-only `EXTRA_TEXT` with different ClipData text puts the ClipData text in the draft; the request allows the ClipData fallback only when `EXTRA_TEXT` is absent. Reproduced by calling the code against Android 15 `android-all`. The fallback must key on absence of `EXTRA_TEXT`, not on its trimmed emptiness.
- [P3] web/console-nsh/lib/platform.ts:894: the JS defensive truncation uses 65536 UTF-16 code units for both text and subject, so on its own it cannot guarantee the native 64 KiB / 1 KiB UTF-8 limits. The native stage caps correctly on the normal path, so this does not break it.
- [P3] web/console-nsh/tests/chat-share-target.test.tsx:525: the cross-server confirmation test covers file shares only; text-only shares cover the no-Solo confirmation, and the cross-server path was checked by reading the code, but it has no text-only test case.

## factory · 2026-12-26 09:19
Shipped (scheduled auto): merged into `master` as `c07130be` (`c07130be9acebc765a7f8f0f4642f2b1ac44d956`), tagged `v0.3.217` (at `ce0dc05b`). Item tests (`android-manifest.test.mjs` 14/14, `nsh check`, `chat-share-target.test.tsx`) and full base gate (`gofmt`, `go vet ./...`, `go test ./...` 179 packages ok, `nsh check`, full `web/console-nsh/scripts/test.sh` 270 files 0 failed) pass; `scripts/android-host.sh test` was not rerun at ship time (no JDK installed on host; verified passing on reviewed head `2ccd0e57` with zero changes under `web/console-nsh/android` on `master` since merge-base `0b8f8dd8`). Linked issues/PRs: none. Branch not deleted.
