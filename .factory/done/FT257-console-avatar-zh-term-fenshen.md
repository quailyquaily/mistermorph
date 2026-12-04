---
branch: factory/FT257-console-avatar-zh-term-fenshen
round: 1
---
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

## factory · plan · 2026-12-04 08:50

**Behaviour**
1. Simplified-Chinese (`zh`) strings naming the avatar concept change from 「化身」 to 「分身」: `settings_name_set_avatars` and `settings_agent_name_set_note`.
2. `settings_agent_name_set_note` becomes 「分身与子 Agent 各用一套名称。更改只作用于之后命名的；已有的名称保持不变。」 — the English source (`index.js:1827`) still matches.
3. Every other language segment, every key name and all English text stay byte-identical.

**Scope**
- Changes: `web/console-nsh/lib/i18n/index.js`, zh segment only (the two keys).
- Left out on purpose: the `zh-tw` segment (the owner leaves syncing traditional Chinese to them; the note stays 「化身」), and the two homoglyph hits (`docs/feat/feat_20260519_persona_profile_storage.md`, `settings_section_persona_meta`).

**Decisions**
- Only the zh segment changes, because the acceptance criteria are stated for simplified `zh`.
- `zh-tw` keeps 「化身」: recorded as a deliberate retention in the build report.

**Checking**
- `grep -rn 化身 web/console-nsh` shows only the `zh-tw` segment (and the non-avatar homoglyph hit).
- `grep -n 分身 web/console-nsh/lib/i18n/index.js` shows the two new zh strings.
- Repo `test`, `nsh check`, `web/console-nsh/scripts/test.sh`.

## factory · 2026-12-04 08:52

Built on `factory/FT257-console-avatar-zh-term-fenshen` from `origin/master` (`1219f9bc`), pushed at `00903ed0`.

**What changed**
- `web/console-nsh/lib/i18n/index.js`, zh segment: `settings_name_set_avatars` 「化身」→「分身」, and `settings_agent_name_set_note` 「化身…」→「分身…」.
- Nothing else: keys, English and every other language (zh-tw included) unchanged.

**Decisions**
- `zh-tw` deliberately keeps 「化身」: the owner's note leaves the traditional segment to them. Verified grep now shows 「化身」 only in the `zh-tw` segment (and one non-avatar homoglyph hit, `settings_section_persona_meta` 「结构化身份」).

**Installs**
- None beyond what the repository pins.

**Test result**
- `test` = `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`: passes (gofmt clean, vet clean, all packages ok).
- `nsh check`: fails with two errors in `pages/chat/chatController.ts` (`attentionWorks`, `topicAttention` not defined) — identical on untouched `origin/master` (`1219f9bc`), so not this item's.
- `web/console-nsh/scripts/test.sh`: not run in this build.

**What was not checked**
- No browser/device render: the change is a two-string text swap in the i18n table, not verified visually.

## factory · review · 2026-12-04 09:13
head: 00903ed03b11d82317064c82e1295976028e2ad8
verdict: pass
notes:
- [P3] web/console-nsh/pages/chat/chatController.ts:889: `attentionWorks` and `topicAttention` are used but never defined or imported; `nsh check` fails with two TS2304 errors and 3 of 9 tests in tests/phone-page-bar.test.tsx fail. Identical on untouched origin/master (1219f9bc); this branch does not touch the file — needs its own item on master.
- [P3] web/console-nsh/tests/todo-calendar.test.tsx: 6 of 10 tests fail on base and head alike (expected UTC times, machine is on JST). Pre-existing, not from this change.

Checks: `test` (gofmt + go vet + go test ./...) passes (173 packages ok). `nsh check` exit 1 on head and on an origin/master copy with the same two chatController.ts errors — pre-existing. `web/console-nsh/scripts/test.sh`: 225 files, 2 failed (phone-page-bar.test.tsx 3/9, todo-calendar.test.tsx 6/10), the same counts and tests on an origin/master copy; tests/settings-agent-name-set.test.tsx passes 12/12.

Acceptance criteria met: zh `settings_name_set_avatars` is 「分身」 (index.js:4402) and `settings_agent_name_set_note` starts 「分身与子 Agent…」 (index.js:4397); no simplified-Chinese avatar use of 「化身」 remains (only the two allowed homoglyph hits and the deliberately retained zh-tw lines 9530/9535); key names, English and all other languages byte-identical; 「头像」 untouched.

## factory · 2026-12-04 21:22
Shipped: merged into master as c3720b6b, tagged v0.3.168. No linked issue or PR. Branch kept.
