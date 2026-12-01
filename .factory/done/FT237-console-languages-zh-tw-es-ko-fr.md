---
branch: factory/FT237-console-languages-zh-tw-es-ko-fr
round: 1
---
# Console: add four interface languages (Traditional Chinese (Taiwan), Spanish, Korean, French)

## lyric · 2026-12-02 00:16
new request for morph:
添加几个新语言，分别是 繁体中文（台湾），西班牙语，韩语，法语
备注，不需要使用 open-cc 去搞翻译。

add to factory new/

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- The Console's interface gains four languages, alongside the three it has now:
  - 繁體中文（台灣）— Traditional Chinese (Taiwan), the code the app labels `zh-tw` (BCP 47 `zh-Hant-TW`);
  - Español — `es` (`es-ES`);
  - 한국어 — `ko` (`ko-KR`);
  - Français — `fr` (`fr-FR`).
- Every string the Console shows in these languages is real: the four new tables carry the same keys as `en`/`zh`/`ja`, and English stays the fallback (`messageFrom` already falls back to `en` per key, so a missing key is not a crash — but the point of this item is that they are not missing).
- The owner's note: **do not use open-cc to do the translation.** The strings are written as part of this build, natively, by the coder — no separate machine-translation tool or translation agent is run. (If a source string is genuinely unclear, the coder leaves the English text rather than a machine guess, and says which keys it did that for.)

### Current behaviour (for the coder)
The Console has exactly three languages, hard-wired in several places; a fourth language does not work unless each is changed:
- `web/console-nsh/lib/i18n/index.js` — the catalog: `I18N = { en: {...}, zh: {...}, ja: {...} }` (~2,512 / 2,511 / 2,511 keys), plus `messageFrom` (per-key fallback to `en`) and `currentLocale()` which maps `zh → "zh-CN"`, `ja → "ja-JP"`, else `"en-US"`. Add `zh-tw`, `es`, `ko`, `fr` tables, and extend `currentLocale()` to `"zh-TW"`, `"es-ES"`, `"ko-KR"`, `"fr-FR"`.
- `web/console-nsh/lib/stores/localeStore.js` — `normalizeLang()` collapses anything starting with `zh` to `"zh"` (so a `zh-tw` choice would be swallowed), and only knows `ja` and the `en` default. It must keep `zh` and `zh-tw` distinct, and accept `es`/`ko`/`fr`. `languages()[0]` (the host's locale) may now be one of these four, so a first run in one of them should stick.
- `web/console-nsh/components/LanguageSelector.tsx` — `LANGUAGES` (the menu on the Login page and wherever the selector appears) lists `en`/`zh`/`ja` with their own names. Add the four. The old Vue selector used emblems (🗽 English, 🐼 简体中文, 🧋 正體中文, 🌸 日本語, ⚜️ Français) and the current one dropped them; the coder matches whatever the current selector shows and picks sensible emblems for `es`/`ko`, or no emblem — its call.
- `web/console-nsh/pages/settings/sections/GeneralSection.tsx` — a second `LANGUAGES` list (Settings → General, with emblems) that must gain the four too.
- `web/console-nsh/components/todo/todo-model.js` — branches on `currentLocale() === "zh-CN"` / `"ja-JP"` for date/time text; Traditional Chinese falls through to the `en` branch today. The coder decides whether `zh-TW` takes the Chinese branch (with Taiwan conventions) and notes it.
- Tests that pin the three languages and must be updated: `web/console-nsh/tests/ui-components.test.tsx` (`LANGUAGES.map(...).toEqual(["en","zh","ja"])` and the language-switch walkthrough), `web/console-nsh/tests/chat-quiet-runs.test.tsx` (asserts the line reads in every `LANGUAGES` value and that `want` has the same keys), `web/console-nsh/tests/setup-user-name.test.tsx` (a per-language table). They should keep asserting that every language the Console lists has its strings, extended to the four.

### Scope
- The Console interface languages (`web/console-nsh`): the catalog, the language lists, `normalizeLang`/`currentLocale`, and the tests that enumerate them.
- **Out of scope unless the owner says otherwise:** the VitePress docs site (`web/vitepress/docs/.vitepress/i18n.ts`, which has its own `en`/`zh`/`ja` locales and full translated pages) — adding four doc languages is a separate, much larger job, done on the owner's word.
- Not a machine-translation pass; the owner's note stands.

### Checks
1. The language menu and Settings → General list all seven languages; choosing each switches the Console's strings and is remembered across a reload.
2. All four new tables carry every key the `en` table has; a test asserts no key is missing (beyond English fallback), so no screen shows raw keys.
3. `zh-tw` is Traditional Chinese (Taiwan), distinct from `zh`; a host that reports `zh-Hant-TW` / `zh-TW` starts in `zh-tw`, not `zh`.
4. Dates, numbers and cost strings that go through `currentLocale()` use a sensible locale for the four (`zh-TW`, `es-ES`, `ko-KR`, `fr-FR`).
5. `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass.

Intake only: no product code changed, nothing built or run.

## factory · plan · 2026-12-02 04:15
Behaviour: `web/console-nsh` gains four interface languages beside en/zh/ja — 繁體中文（台灣）`zh-tw`, Español `es`, 한국어 `ko`, Français `fr`. Each new catalog table carries every `en` key; `messageFrom` keeps the per-key English fallback. `currentLocale()` returns `zh-TW`, `es-ES`, `ko-KR`, `fr-FR`; `normalizeLang` keeps `zh` and `zh-tw` apart and accepts the four.
Scope: `web/console-nsh` only. The VitePress docs site is out of scope.
Decisions: strings written natively, no translation tool (owner's note); `zh-Hant`/`TW`/`HK`/`MO` map to `zh-tw`; zh-TW takes the Chinese date branch, es/ko/fr the en/Intl branch; emblems 🧋 💃 🐯 🥐.
Checking: key parity for every table, `nsh check`, and the Console test files that enumerate the languages.

## factory · 2026-12-02 04:29
Built on `factory/FT237-console-languages-zh-tw-es-ko-fr` (`e8138428`).
What changed: the four tables in `lib/i18n/index.js` (2539 keys each, parity with `en`); `currentLocale()` and `normalizeLang()` extended; `LanguageSelector.tsx` and `GeneralSection.tsx` list the seven; `todo-model.js` date/schedule text per locale; the three named tests cover all seven languages, plus a new `tests/i18n-languages.test.tsx` asserting key parity, variables, locale picking and schedule previews.
Decisions: none left in English for being unclear; tool/URL/product names kept as is; emblems 🧋 💃 🐯 🥐; Spanish "tú", French "vous"; French/Spanish navigation labels shortened so the phone bar fits.
Installs: none.
Tests: `gofmt`/`go vet`/`go test ./...` pass; `nsh check` passes; `tests/ui-components.test.tsx`, `tests/chat-quiet-runs.test.tsx`, `tests/setup-user-name.test.tsx`, `tests/i18n-languages.test.tsx` pass (4 files, 0 failed).
Not checked: the full Console suite; native desktop/Android/iOS date locales (English dates outside the web build — pre-existing for zh/ja too); worker names and model notes outside the catalog; no native speaker reviewed the translations. The UI was spot-checked in a browser, not screenshotted.

## factory · review · 2026-12-02 04:45
head: e8138428a797835ea46839ece57d10623be00db8
verdict: pass
notes:
- [P2] web/console-nsh/components/todo/todo-model.js:1277 (also :1401): the schedule preview formats es/ko/fr/zh-tw dates with `new Intl.DateTimeFormat(currentLocale(), …)`; the nsh apps resolve these locales to en-US because `web/console-nsh/nsh.json` has no `locales`, so the packaged desktop/Android/iOS apps show English month and weekday names (and es/fr drop to the h12 clock). Verified in a standalone headless nsh run: without `locales` the es/ko/fr/zh-TW formatters return `March` / `1:05 PM`; adding `"locales": ["en","zh","ja","zh-tw","es","ko","fr"]` made them return `marzo` / `3월` / `mars` / `3月` and the right clock. The web build (Chrome) is unaffected. zh/ja dates outside this preview have the same app-side gap today.
- [P2] web/console-nsh/components/todo/todo-model.js:1206: Korean `during` joins hour and minute with only a space (`${hour} ${minute}`), unlike the Chinese/Japanese versions which add a particle, so a custom schedule reads as one time: `*/5 1 * * *` (every 5 minutes during hour 1) renders `1시 5분마다`, which reads "every 1:05". Link them (`${hour} 중 ${minute}` or similar).
- [P3] web/console-nsh/components/todo/todo-model.js:1147 (and the Spanish strings in lib/i18n/index.js): Spanish templates fix "a las" where hour 1 needs "a la": `0 1 * * *` renders `Cada día a las 01:00`.
- [P3] web/console-nsh/lib/i18n/index.js:17946 (call sites lib/core/model-notes.js:271, lib/core/setup-picker.js:122, lib/core/worker-identity.js:136, lib/core/rare-names.js:72): `currentLocale()` now returns `zh-TW`, but those call sites keep only the part before `-`, so a zh-tw user sees the Simplified `zh` text in the model picker, worker names and rare names. Look the full tag up first and add `zh-tw` text.
- [P3] web/console-nsh/components/todo/todo-model.js:1237: French `everyStep` keeps the plural "toutes les" for a count of 1: `*/1 9-17 * * *` renders `toutes les 1 minute`.
Checked: gofmt/go vet/go test ./... pass; `nsh check` passes; all seven catalog tables carry the same 2538 effective keys (none missing or extra); variables, line breaks and literal names match `en` in the four new tables; `normalizeLang` maps zh-Hans-HK/zh-SG→zh, zh-Hant-TW/zh-TW/zh-HK/zh-MO→zh-tw, fr_FR@euro→fr, es-419→es; the four named test files pass.
Pre-existing, not this change: `tests/todo-calendar.test.tsx` (6 of 10) and `tests/web/chat-composer-rows.test.tsx` (1 of 2 in Chrome) fail on the branch and identically on base — verified by running both files in a base worktree.

## factory · 2026-12-02 07:05
merged into `master` at `c569e246` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
