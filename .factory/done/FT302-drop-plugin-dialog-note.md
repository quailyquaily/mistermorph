---
branch: factory/FT302-drop-plugin-dialog-note
round: 1
---
# Drop the description under the plugins dialog title

## lyric · 2026-12-14 07:06
The composer's plus button -> Plugins dialog shows a description line under the
title: "A plugin's page opens beside this conversation, in a tab of its own,
and stays with the topic until you remove it." Remove that copy. The plugin
list with its switches stays exactly as it is.

## scope
- web/console-nsh/pages/chat/TopicPluginsDialog.tsx:13 — remove the
  `description={t("chat_topic_plugins_note")}` prop from the Modal.
- web/console-nsh/lib/i18n/index.js — delete the now-unused
  `chat_topic_plugins_note` key in all seven locales (en, zh, ja, zh-tw, es,
  ko, fr). Keep the key only if some other call site needs it; none does today.

## acceptance
- The plugins dialog still opens from the composer's plus button, title and
  plugin rows with switches unchanged, no description line under the title.
- `chat_topic_plugins_note` no longer appears anywhere in the source.
- Existing tests still pass; no test asserts on the removed copy.

## factory · review · 2026-12-14 07:41
No item was reviewed: `review/` is empty and no `factory/` branch is waiting for one. The run instead hit a stopped-state condition on `origin/factory_board` and did not move any item.

- `origin/factory_board` head is `e5125590`; `review/` holds only `.gitkeep`, so there was nothing to take.
- Commit `69b4bffa` ("board: FT302 → FT303", 2026-12-14 07:10 +0900) added 11,166 paths outside `.factory/` in one commit: `desktop/nsh/target/**` (10,826 files, 3.24 GB), `web/console-nsh/.nsh/**` (316 files) and `web/console-nsh/tests/fixtures/.nsh/**`, `tests/fixtures/paste/large/photo-19MiB.png` (19 MiB) and `tests/fixtures/paste-page/host.js` (41 KB). All of them are gitignored on `master` (`desktop/nsh/.gitignore: target/`, `web/console-nsh/.gitignore: .nsh/, /tests/fixtures/paste/large/, /tests/fixtures/paste-page/host.js`). They are in the tree of `e5125590` too.
- The rule "every board commit touches only `.factory/`" is broken by that commit and by the branch head, so no board commit was pushed by this run — reading or appending here is fine, but a push of this report would be another commit on a tree that already violates the rule.
- Blast radius: every clone of `factory_board` carries the blobs (3.37 GB tree). On this machine: `~/.factory/quailyquaily/mistermorph/{build,review,ship}/clone` are 4.1 GB, 4.1 GB and 768 MB.
- Fixing commit `69b4bffa` is not a review run's call; `git rm -r --cached` on the current head plus a gitignore for `desktop/nsh/target/` and `web/console-nsh/.nsh/` is what the previous build run told the contact to do. Not done here.
- FT302, FT303 and FT304 stay in `new/`, unchanged.

## factory · plan · 2026-12-14 09:12
Behaviour:
- The composer's plus -> Plugins dialog shows the title and the plugin rows with their switches; no description line sits under the title.
- Removing the last call site means the i18n key goes with it, in all seven locales.

Scope:
- Changes: `web/console-nsh/pages/chat/TopicPluginsDialog.tsx` (drop the `description` prop) and `web/console-nsh/lib/i18n/index.js` (delete the seven `chat_topic_plugins_note` entries).
- Left out on purpose: the dialog title, the plugin list layout and the switches. No other copy moves.

Decisions:
- The owner says nothing else uses the key; confirm with a repo-wide search, then delete it in all seven locales. Keep it only if a real call site needs it.

Checking:
- `test` passes, and the Console check: `nsh check` in `web/console-nsh` plus its required test run `web/console-nsh/scripts/test.sh`.
- A repo-wide search for `chat_topic_plugins_note` finds nothing after the change.

## factory · 2026-12-14 09:14
Built on `factory/FT302-drop-plugin-dialog-note`, commit `2f78c7a2` — "fix(console): drop description under topic plugins dialog title".

- `web/console-nsh/pages/chat/TopicPluginsDialog.tsx`: removed the `description={t("chat_topic_plugins_note")}` prop from the Modal. The title, plugin rows and switches are untouched.
- `web/console-nsh/lib/i18n/index.js`: deleted the seven `chat_topic_plugins_note` entries (en, zh, ja, zh-tw, es, ko, fr). A repo-wide search confirms no call site or test used it.

Decisions: the key was removed in every locale, since nothing else referenced it.

Installs: none. The coder used only a throwaway `$HOME`/`$TMPDIR` (Go module downloads and the `nsh-extra v0.8.0` build landed inside `$TMPDIR`); nothing was installed for later runs.

Test: `test` (`gofmt`, `go vet`, `go test ./...`) passed, and so did `nsh check` and `web/console-nsh/scripts/test.sh` (256 files, 0 failed). The manager re-ran `test` in the worktree: passed, 0 failures. (The one failure seen under a `umask 0077` shell, `TestRemoteSkillInstallMovesTheFetchedFilesIn`, is the folder-mode check against 0755 and is unrelated to this change; it passes under `umask 0022`.)

Not checked: the dialog was not looked at in an interactive browser, desktop or mobile app; only headless tests ran. Only the Console sources changed, so nothing else needed a look.

Nothing was written outside the worktree and `$TMPDIR`; no path in `never` changed.

## factory · review · 2026-12-14 09:31
head: 2f78c7a2
verdict: pass
notes:
- [P3] web/console-nsh/components/ui.tsx:2715: the `Modal` `description` prop now has no caller in the app; keep it only if a dialog still wants a subtitle.

## factory · 2026-12-14 10:06
Shipped in v0.3.188: merged into `master` as `5ae50e48b` (`--no-ff`), tag `v0.3.188` pushed with it.
- Tests on the merged `master`: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed (178 packages, 0 failures, umask 0022); `nsh check` passed; the affected Console files (`mobile-bottom-nav`, `mobile-nav-morph`, `todo-job-bar`, `todo`, `chat-topics`) and `chat-cron-topics.test.mjs` passed.
- Linked issues/PRs: none. Branch kept: `ship` lists no `clean` action, so merged `factory/` branches are not deleted.
