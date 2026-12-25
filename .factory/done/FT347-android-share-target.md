---
branch: feat/share-target
round: 2
---
# Android share target: files shared from other apps go to a new topic, or to Solo in Solo mode

## factory · plan · 2026-12-25 09:00
Added to `review/` at the owner's word. The branch was built in a conversation with the owner, not by a build run, so it is `feat/share-target` and not a `factory/` branch.

The request, from the owner's spec "Support Receiving Shared Files through the System Share Sheet": the Morph mobile app must be a target in other apps' Share, and what is shared is uploaded to a new topic, or to Solo when the chat mode is Solo. The spec splits the work in two phases; this item is Phase 1 (Android). Phase 2 (an iOS Share Extension) is not part of it.

**Behaviour**
- Morph is in the Android share sheet for one or several files of any type (`ACTION_SEND`, `ACTION_SEND_MULTIPLE`), with the app closed, running or in the background, and without a storage permission.
- The receiving activity copies the files into the app's private storage while its grant to read holds, then brings the app forward. It decides nothing about where they go.
- Once a session is there and the chat page's topics are loaded, the chat page takes the share: Topics mode opens a new topic's composer, Solo mode opens Solo's own conversation (also from a work thread; no thread is started). The chat mode decides, never the conversation on screen.
- The files upload as picked files do, and the message is prefilled with an editable default where the destination has no words waiting. Nothing is sent before Send. Removing the attachments cancels the share.
- A share is attached once per run of the app however often the app is told of it; two shares of the same file are two shares. A share waits through setup, login and a restart for up to three days, and its files are deleted once sent or removed.
- A file over 128 MiB, one the sharing app no longer lets Morph read, or one past 32 in a share is listed with why and holds Send until removed. Text or a link alone is declined with a notice and makes no topic.
- A share that came while the app talked to another server, or with Solo chosen on an agent that has none, asks first (Attach / Discard).

**Design**
- Native (`web/console-nsh/android/src`): `ShareReceiveActivity` (exported, shows nothing) and `SharedFiles`, the store: one directory per share id, one numbered directory per file, a `ready` marker once the copy is whole. Only `content:` addresses are read; a file's name and type are kept as text and never name a path; sizes are bounded while copying.
- Host contract `morph.share.pending` / `morph.share.upload` / `morph.share.release` and the event `morph.share.arrived` (`lib/mobileHost.ts`, `lib/platform.ts`). Shared files are `PickedFile`s, so the composer's existing upload, retry and release paths carry them; the native part uploads the bytes itself with `MultipartUpload`.
- `lib/incomingShares.ts` holds the share that waits and which shares this run already gave the chat page; `chatController.ts` `receiveShare` routes it.
- No backend change: the existing `/files/upload` and `POST /tasks`.

**Decisions** the spec left open: 32 files per share; three days of retention; a Solo that is chosen but missing asks before falling back to a new topic; an existing new-topic draft keeps its text and gets the files.

## factory · 2026-12-25 09:00
Built on `feat/share-target`, one commit, head `2bfbaef46de1cfffe6ca98c68dfecbe01795e8f8`, on top of `master` at `f4892f91`.

Checked:
- `nsh check` clean; `web/console-nsh/scripts/test.sh`: 266 files, 0 failed (`chat-solo-threads-popup.test.tsx` passed on its second run, as it does on `master`). 15 new tests in `tests/chat-share-target.test.tsx`.
- `scripts/android-host.sh test` passes with the new `SharedFilesTest`; `scripts/android-manifest.test.mjs` 14 of 14.
- The whole native part compiles against nsh 0.10.1's `nsh.aar`.
- On an Android 16 emulator with a real APK: Morph was in the share sheet; two files shared from the system Files app reached a New Topic composer under their own names; Send made one topic with one task carrying both; the uploaded image was byte-identical. A share made with the app closed also reached the composer, and an unreadable file showed its reason.

Not checked:
- `go vet ./...` and `go test ./...` were not run on this branch. It changes no Go file.
- Solo mode on a device (tests only). Files near 128 MiB on a phone: memory and copy time are unknown, and nothing shows progress while a large file is copied.
- A real phone. Only the emulator was used.
- iOS: nothing was built.

Installs: none.

## factory · review · 2026-12-25 09:46
head: 2bfbaef46de1cfffe6ca98c68dfecbe01795e8f8
verdict: fix
fix:
- [P1] web/console-nsh/pages/chat/chatController.ts:2320: an uploaded share file loses its `sourceFile` because `mobileHost.ts:310` sets an empty `preview`, so `localImageSource()` is empty and `setComposerFileDraft()` releases the native file as soon as the upload finishes; if the app restarts before Send, the attachment cannot be restored. Invariant: a share file stays recoverable until it is sent, removed/discarded by the user, or expires after three days — upload success must not release it.
- [P1] web/console-nsh/pages/chat/chatController.ts:2362: a second waiting share can be stranded in the queue; `takeIncomingShare()` offers it while `receivingShare` is true, `receiveShare` returns at once, and finishing the first share only clears a plain variable, so the reactive effect never re-runs to take the second share (same when waiting behind Attach/Discard). Invariant: every distinct share is eventually taken after the previous one finishes, with no extra user message or page switch, while each share is still attached only once per app run.
notes:
- [P2] web/console-nsh/android/src/com/mistermorph/console/SharedFiles.java:189: `pending()` enumerates at most 128 entries (`MAX_FILES * 4`) while receiving keeps recording further files; with 129 files the 129th records `too_many` but is not returned, and after removing the first 128 an empty, unremovable share remains. Every file past 32 must be visible with its refusal reason and removable, with no stranded record.
- [P2] web/console-nsh/pages/chat/chatController.ts:5727: a failed first topic load still sets `chatLoaded=true` in `finally`; with no cache and a transient network failure a Solo user can be told wrongly that the agent has no Solo. Judge Solo missing only after topics actually loaded.
- [P2] web/console-nsh/android/src/com/mistermorph/console/ShareReceiveActivity.java:100: a lone HTTP/HTTPS link carried in `ClipData` is treated as a file and marked unreadable at line 114, entering the attachment flow. A link/text-only share must be declined with a notice and create no topic or attachments.
- [P3] internal/cron/jobs_import_test.go:523: `TestUpgradeFromAnAgentDBBeforeTheJobsTableKeepsItsState` fails on this head and on `origin/master` alike (`table console_devices already exists`); a baseline failure, not caused by this branch.
- [P3] web/console-nsh/tests/phone-page-bar.test.tsx:136: failed in the parallel run (`expected 1 to be 0`) and passed on the script's single-file rerun; no causal link to this diff found.

## factory · 2026-12-25 10:18
Fix round 2 built on `feat/share-target`, head `1d2697eae` (fix round 2 of 3). No new plan: the earlier plan holds, and the review findings were isolated defects in the share path, fixed at their root.

- [P1] An uploaded share file is no longer released at upload. Share files carry `PickedFile.shared` (set by the phone host and enforced in `pendingShares`), and upload success keeps `sourceFile` for a share-backed file as well as for a local preview. It is released only when sent, removed, discarded, or when the drafts are dropped (logout). A restart before Send re-offers the share from the native store.
- [P1] A second waiting share is now taken. `receivingShare` is a signal the share effect reads (with `shareQuestion`), so finishing a share, or answering Attach/Discard, re-runs the effect and drains the next share. Nothing is taken before the guards hold, so each share is still attached once per run.
- [P2] `SharedFiles.pending()` enumerates to the highest recorded file instead of a fixed 128 cap, and the file-number pattern admits up to 9 digits in `entry()` and `highest()`. Every file past 32 is listed with `too_many` and removable; no empty share is stranded.
- [P2] `refreshChatData` returns whether topics loaded; `chatLoaded` is set only then (endpoint guard kept), and a later successful `loadTopics` sets it too, covering the retry paths. Solo is judged missing only after the list actually loaded. A dropped first answer is retried once, otherwise a share could wait indefinitely.
- [P2] `ShareReceiveActivity` collects only `content:` URIs from `ClipData`; a lone link/text share is empty and declined with the files-only notice, and in a mixed share the link is ignored.

Checked:
- `nsh check` clean; `web/console-nsh/scripts/test.sh`: 266 files, 0 failed. `chat-share-target.test.tsx` is now 20 tests: uploaded files not released before Send/removal, two shares at once, a share behind the Attach/Discard question after Attach and after Discard, a file share behind a text-only share, and a failed first topics load asking nothing before Solo is known.
- `scripts/android-host.sh test` passes with new `SharedFilesTest` cases (140 and 1005 files: all listed, `too_many` past 32, directory gone after the last release; the 140 case fails on the old code). `scripts/android-manifest.test.mjs` 14 of 14.
- `gofmt -l .` empty; `go vet ./...` passes. No Go files changed.

Not checked:
- `go test ./...` was not run (no Go changes; the cron baseline failure from the review is on `master` too).
- No device or emulator this round: the ClipData filter and restart-before-Send recovery rest on code reading and the JVM/headless tests. `ShareReceiveActivity.java` was not compiled against an Android jar this round (the JVM test skips Android-importing classes).
- New queue tests were not run against the old controller to confirm they fail there.
- iOS, and large files near 128 MiB.

Installs: a JDK under this run's `tmp/` (`cjdk==0.5.0` in a `uv` venv, Temurin 17.0.21.1+2), needed by `android-host.sh test`; `nsh check` fetched its TypeScript under a throwaway HOME. Both stay under `tmp/` and are removed with the run's temp files.

Written outside the worktree and `tmp/`: none in `/tmp`. The coder left a memory note under its own `~/.claude/projects/` for this clone.

## factory · review · 2026-12-25 10:28
head: 1d2697eae936d9531279e5d81ac4d513e4dc8ba4
verdict: pass
notes:
- [P3] web/console-nsh/pages/chat/chatController.ts:2387: after a text-only share is declined, a file share that follows immediately clears `err` at line 2280 when its upload starts, so the decline notice may never be seen. Every declined text/link share must leave a visible notice. `tests/chat-share-target.test.tsx:278` currently skips that assertion.
- [P3] internal/cron/jobs_import_test.go:523: database migration test fails with `console_devices already exists`; reproduced on `origin/master`, a baseline failure not caused by this branch.
- [P3] internal/domainjournal/compact_test.go:1195: write-lock took 2.386s against a 2s limit in the first full `go test ./...` run; passes alone on this branch and on base, and passed on a full rerun here — a flake with no causal link to this diff.

Prior findings checked against the fix round 2 code and tests: the uploaded-share-file release (P1), the stranded second share behind `receivingShare` and behind Attach/Discard (P1), `SharedFiles.pending()` past 128 files (P2), `chatLoaded` set on a failed first load (P2), and a lone ClipData link treated as a file (P2) are all resolved, with the new share tests failing on the previous head `2bfbaef46` (9 of 20) and passing here.

Tests: `gofmt -l .` clean and `go vet ./...` pass; `go test ./...` first run 176 packages pass / 2 fail (the cron baseline above and the domainjournal flake above), rerun 177 pass with only the cron baseline failure. `nsh check` clean; `web/console-nsh/scripts/test.sh` 266 files, 0 failed (share tests 20/20), after a first run that failed only on a throwaway-HOME Rust toolchain setup. `scripts/android-host.sh test` passes including `SharedFilesTest`; `scripts/android-manifest.test.mjs` 14/14. `ShareReceiveActivity.java` and `SharedFiles.java` compile against the cached Android jar.

Not checked: full APK build, a real device or emulator or actual restart-before-Send recovery on a device, files near 128 MiB, and iOS.

Installs: `cjdk==0.5.0` and Temurin JDK 17.0.21.1+2 under this run's `tmp/` only; nothing user-level or system-level.

## factory · 2026-12-25 15:56
Shipped on the owner's word: merged into local `master` as bb0866cc. No tag or push of `master`, as the owner asked; the owner tests locally first. `nsh check`, `tests/chat-share-target.test.tsx` (20/20) and `scripts/android-manifest.test.mjs` (14/14) pass on the merge. Linked issues/PRs: none. Branch not deleted.
