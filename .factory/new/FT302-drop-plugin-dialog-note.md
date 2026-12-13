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
