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
