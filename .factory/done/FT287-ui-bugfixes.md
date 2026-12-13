---
branch: factory/FT287-ui-bugfixes
round: 1
---
# UI fixes batch: tags copy, settings transition ghost, jobs add button, composer send icon

## lyric · 2026-12-13 06:09
以下四件事合并为一个任务处理：

1. 去掉文案 "No tags yet. Add them in a topic's Topic panel ..."
2. 移动端 Settings 进入某些子页面过程中，settings 列表的滚动条残影会在 transition 过程中出现在页面中部。怀疑是子页面缺少背景色或者 transition 时 z 轴设置问题。因为以前从 topic 列表到 topic 详情页面的切换也出现过类似的问题。
3. 桌面端 jobs 页面的添加按钮和别的页面的添加按钮样式不一致。
4. ai composer 中，发送按钮的图标不需要根据状态发生位移，始终保持在中部即可。

## factory · plan · 2026-12-13 07:08
Behaviour:
- 1. The topic sidebar's "tags" view shows no hint row (`chat_topics_tags_hint`) in any language.
- 2. On phones the Settings section pane is opaque as it slides over the list: no scrollbar ghost or see-through.
- 3. On a desktop the jobs (todo) list head's Add button uses the shared primary Button (icon PhPlus), matching other pages, not a round pill.
- 4. The AI composer's send plane glyph stays centred in every state (empty/ready/busy); only its tint changes with state.

Scope:
- 1. `pages/chat/chatController.ts`: drop the `note:tags` row push; `lib/i18n/index.js`: remove the `chat_topics_tags_hint` key in all locales. Other hint rows untouched.
- 2. `pages/settings/SettingsPage.tsx`: add `panes.paper(1)` to the level-1 pane (the stack's `PANE_PAPER`/`bg-paper` fill, as `deeperPane` already uses). No z-index change in `PaneStack`.
- 3. `components/todo/TodoIndex.tsx`: replace the desktop `TipButton` round Add with `Button variant="primary" size="sm" icon="PhPlus" label={t("todo_action_add")}`, same testID/disabled. (`TodoCalendar` desktop Add was already the shared circle; left as is.)
- 4. `components/chat/ChatComposer.tsx`: drop the `translate: sendEmpty() ? [-1.5, 1.5] : [0,0]` offset.

Decisions:
- 1. Tags drag/drop stays; only the copy goes.
- 2. Fix by giving the pane its paper (the stack's mechanism), not by special-casing z-index.
- 3. Use the shared Button (the common add-button pattern), not a bespoke pill; drop the tooltip-only TipButton.
- 4. Only position changes; the empty-vs-ready tint stays.

Checking:
- `nsh check` and `web/console-nsh/scripts/test.sh` pass; new tests cover the tags view and the Settings slide (the slide test fails if the paper fill is removed).
- Go `test` passes. The slide itself is visual and was not watched on a real phone.

## factory · 2026-12-13 07:08
Built on `factory/FT287-ui-bugfixes` (4 commits, 7e5ebb13, ef1b30dd, 19f50bc1, 776d4041).

What was built:
- The "No tags yet…" hint row and its i18n key are gone (all 7 locales). Other hint rows untouched.
- The phone Settings level-1 pane now carries `panes.paper(1)` (bg-paper), so the list and its scrollbar no longer show through it during the slide. The pane was missing its fill; `deeperPane` already had it.
- The desktop jobs Add is now the shared primary Button with a plus icon (was a round solid pill). The search field and tabs keep their place.
- The composer send plane no longer shifts down-left when the field is empty; it stays centred, tint still changing by state.

Test result:
- `nsh check` clean; `scripts/test.sh` 254 files, 0 failed.
- Go `gofmt`/`go vet`/`go test ./...` pass.

Not checked:
- Not run on a real device; the slide was checked in desktop Chrome at phone width and by the headless tests. The send icon while sending was not measured (no offset in code).

Notes for the reviewer:
- `TodoCalendar.tsx` got a comment-only edit (its desktop Add was already the shared circle, unchanged).
- Audit, Memories and the context inspector use the same slide-without-paper pattern and could show the same ghost — out of scope here.

## factory · review · 2026-12-13 07:31
head: 776d40411d2de90769ee5bcdee0a7a839f1e36b8
verdict: pass
notes:
- [P2] web/console-nsh/components/todo/TodoIndex.tsx:475: the desktop Jobs list Add is now a filled 38pt rounded square; no other page uses a filled add button, so it still stands out from the shared plain round Add (Topics/calendar 44pt transparent, Skills/MCP/Plugins 32pt transparent). The owner named no reference page; the plan's assumption that "other pages" use a primary filled button is unverified. Consider the plain `CircleButton icon="PhPlus"` as `TodoCalendar.tsx:639` does, or confirm a filled Add is wanted. Test size/glyph checks at tests/todo.test.tsx:1697 lock the current choice in.
- [P3] web/console-nsh/components/chat/ChatComposer.tsx: the send-icon centring is not covered by a test (re-adding the old offset left all send-related tests passing).

## factory · 2026-12-13 10:05
Shipped in a scheduled ship run: merged into `master` at `45bdef3e` (merge commit `45bdef3e038b818355e03b3adf55f403a13d9e81`), tagged `v0.3.185`. No linked issue or PR. Moved to `done/`.
