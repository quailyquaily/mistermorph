# Console: 简体中文把 avatar 术语从「化身」改为「分身」

## lyric · 2026-12-04 07:20

把 Morph Console 里 avatar 的中文（简体）术语统一从「化身」改成「分身」。owner 认可「分身」在语义上更准：一个 avatar 就是「同一个我」被复制出去、在各自的 topic/工作区并行干活的实例，而「化身」偏「以另一种形态显现」；要点是它要和「子 Agent」形成对照——「分身 vs 子 Agent」＝「我 vs 下属」，比「化身 vs 子 Agent」清楚。

一次性全库替换，不留下两个词。英文键是 `avatar`，键名不动，只改中文文案。

### Verified key list (`origin/master` at `1219f9bc`)

只有一个文件：`web/console-nsh/lib/i18n/index.js`。全库 grep `化身` 只有它这一处（另有 2 处是同形字误命中：`docs/feat/feat_20260519_persona_profile_storage.md` 与 `settings_section_persona_meta` 里的「结构化身份」，与 avatar 无关，不要动）。

需要改的文案（简体 `zh` 段）：

- `settings_name_set_avatars: "化身"`（`index.js:4402`）→ `"分身"`
- `settings_agent_name_set_note: "化身与子 Agent 各用一套名称。更改只作用于之后命名的；已有的名称保持不变。"`（`index.js:4397`）→ 把「化身」改成「分身」。英文原句为 `"Avatars and subagents each take a set of their own. A change names those that come after it; names already given stay."`（`index.js:1826`），改后中文仍要对应这句。

仅键名含 `avatar`、文案不含「化身」的键（**不改文案**，仅列出以免误判）：

- `chat_solo_avatar_started` / `chat_solo_avatar_continued` / `chat_solo_avatar_ended_done` / `chat_solo_avatar_ended_failed` / `chat_solo_avatar_ended_canceled`（`index.js:3492-3496`）——文案是「{name} 开始工作」等，无「化身」。
- `chat_bar_avatar_working` / `chat_bar_avatar_last_active`（`index.js:3539-3540`）——文案是「{name} · 工作中」等，无「化身」。

### 语言覆盖

`index.js` 的语言段：`en`(5)、`zh`(2580)、`ja`(5146)、`zh-tw`(7721)、`es`(10279)、`ko`(12837)、`fr`(15395)。

- 只动简体 `zh` 段即可满足验收（简体 UI 不再出现「化身」）。
- 繁体 `zh-tw` 段现在也写作「化身」：`settings_name_set_avatars: "化身"`（`index.js:9535`）、`settings_agent_name_set_note: "化身與子代理各使用自己的名稱集。…"`（`index.js:9530`）。**是否同步改繁体由 owner 定**：若改，`zh-tw` 的对应词应为「分身」；若只按本次要求改简体，则保持 `zh-tw` 不动并在构建说明里注明「繁体仍为『化身』」这一有意保留。
- 其他语言（en/ja/es/ko/fr）不含「化身」，不动。

### Acceptance criteria

- 简体（`zh`）UI 里不再出现「化身」：`settings_name_set_avatars` 显示「分身」，`settings_agent_name_set_note` 里「化身」为「分身」。
- 全库 grep 简体中文串 `化身` 为 0（除上述两处同形字误命中）；grep `分身` 能命中新文案。
- 键名保持不变（仍是 `settings_name_set_avatars` 等），英文原句与其它语言不变。

### Risks / boundaries

- 只改 avatar 语境的「化身」。若发现别处（含 `web/console-nsh` 外的 TS/TSX 硬编码串）有「化身」但指 avatar，一并纳入；若指别的含义，不要动，并在条目里标注。
- 不要改键名、不要顺手改「头像」（`settings_persona_profile_image_title` 是 profile image 的另一术语，保持不动）。
- 改完 `web/console-nsh` 后按 factory.toml 的 rules：跑 `nsh check` 与 `web/console-nsh/scripts/test.sh`；`i18n-languages.test.tsx` 若有各语言键覆盖校验，确保通过。
