---
branch: feat/share-target
round: 1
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
