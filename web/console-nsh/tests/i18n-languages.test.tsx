// The interface languages: every language's table is whole (the keys, variables and markup of the
// English one), a locale picks its own language, and the dates and schedules read in it.
import { expect, test } from "nsh/test";
import { LANGUAGES } from "../components/LanguageSelector";
import { currentLocale, I18N, localeState } from "../lib/i18n/index.js";
import { normalizeLang } from "../lib/stores/localeStore.js";
import * as todo from "../components/todo/todo-model.js";
import { openConsole } from "./harness";

const TABLES = I18N as Record<string, Record<string, string>>;
const EN = TABLES.en;
const OTHERS = LANGUAGES.map((item) => item.value).filter((lang) => lang !== "en");
/** The `{name}`s of a string, one entry each time it is there. */
const variables = (text: string) => [...text.matchAll(/\{\w+\}/g)].map((match) => match[0]).sort();
/** The tools, files and addresses a string names for the agent or the user to type: never translated. */
const literals = (text: string) =>
  [...text.matchAll(/\$[a-z][a-z_]*|`[^`]*`|https?:\/\/[^\s)]+[a-z0-9/]|\b[a-z]+_[a-z_]+\b|\b\w+\.(?:md|yaml|webp)\b/g)].map((match) => match[0]).sort();

test("the Console offers exactly the languages it has tables for", () => {
  expect(LANGUAGES.map((item) => item.value).sort()).toEqual(Object.keys(TABLES).sort());
});

for (const lang of OTHERS) {
  test(`${lang} has every English key and no other, none empty`, () => {
    const table = TABLES[lang];
    expect(Object.keys(EN).filter((key) => !Object.hasOwn(table, key))).toEqual([]);
    expect(Object.keys(table).filter((key) => !Object.hasOwn(EN, key))).toEqual([]);
    expect(Object.keys(table).filter((key) => typeof table[key] !== "string" || (EN[key].trim() && !table[key].trim()))).toEqual([]);
  });
}

for (const lang of ["zh-tw", "es", "ko", "fr"]) {
  test(`${lang} keeps each string's variables, line breaks and literal names`, () => {
    const table = TABLES[lang];
    const differ = (of: (text: string) => unknown) => Object.keys(EN).filter((key) => JSON.stringify(of(EN[key])) !== JSON.stringify(of(table[key])));
    expect(differ(variables)).toEqual([]);
    expect(differ((text) => text.split("\n").length)).toEqual([]);
    expect(differ(literals)).toEqual([]);
  });
}

test("each language formats with its own locale", () => {
  const before = localeState.lang;
  const locales: Record<string, string> = {};
  for (const { value } of LANGUAGES) {
    localeState.lang = value;
    locales[value] = currentLocale();
  }
  localeState.lang = before;
  expect(locales).toEqual({ en: "en-US", zh: "zh-CN", "zh-tw": "zh-TW", ja: "ja-JP", es: "es-ES", ko: "ko-KR", fr: "fr-FR" });
});

test("a saved value or a locale tag picks its language, and the two Chinese scripts stay apart", () => {
  for (const [lang, values] of Object.entries({
    en: ["en", "en-US", "", "C", "de-DE", "est", "kok-IN", null, undefined],
    zh: ["zh", "zh-CN", "zh_CN.UTF-8", "zh-Hans", "zh-Hans-TW", "zh-SG", " ZH "],
    "zh-tw": ["zh-tw", "zh-TW", "zh_TW.UTF-8", "zh-Hant", "zh-Hant-TW", "zh-HK", "zh-MO", "zh-Hant-HK"],
    ja: ["ja", "ja-JP"],
    es: ["es", "es-ES", "es-419", "es_MX.UTF-8"],
    ko: ["ko", "ko-KR"],
    fr: ["fr", "fr-FR", "fr-CA", "fr_FR@euro"],
  })) {
    expect({ lang, got: values.map((value) => normalizeLang(value)) }).toEqual({ lang, got: values.map(() => lang) });
  }
});

test("the first run takes the device's first language, saves it, and keeps it on the next run", async () => {
  for (const [tag, lang] of [["zh-Hant-TW", "zh-tw"], ["zh-CN", "zh"], ["es-MX", "es"], ["ko-KR", "ko"], ["fr-CA", "fr"], ["de-DE", "en"]]) {
    const title = TABLES[lang].uig_title;
    const boot = (kv: Record<string, string>, languages: string[]) => ({
      "morph.boot": { runtime: "web", origin: "http://127.0.0.1:9080", basePath: "/", location: "/__ui-components", kv, session: {}, languages, desktopVersion: "", features: [] },
    });
    const first = await openConsole({ location: "/__ui-components", host: boot({}, [tag, "en-US"]) });
    await first.app.waitFor(`text:${title}`);
    const saved = first.app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "quail-language").map((call) => (call.data as any)?.value);
    expect({ tag, saved }).toEqual({ tag, saved: [lang] });
    const next = await openConsole({ location: "/__ui-components", host: boot({ "quail-language": lang }, ["en-US"]) });
    await next.app.waitFor(`text:${title}`);
  }
});

test("Settings offers the same languages, each by its own name, and switches to one", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/general" });
  await app.waitFor("id:settings-language");
  await app.press("id:settings-language");
  await app.waitFor("text:/繁體中文（台灣）/");
  for (const { label } of LANGUAGES.filter((item) => item.value !== "zh")) expect(app.texts().some((text) => text.includes(label))).toBe(true);
  await app.press("text:/Français/");
  await app.waitFor("text:Langue");
});

test("a schedule reads in each language, down to a custom cron", () => {
  const before = localeState.lang;
  const reads = (lang: string) => {
    localeState.lang = lang;
    return ["5 9 * * *", "0 13 * * 1,3,5", "15 9 1 * *", "*/7 9-17 * * *", "0 9 1 * 2"].map((cron) =>
      todo.schedulePreviewText({ mode: "recurring", cron, repeat_kind: "custom", custom_cron: cron }).replaceAll("\u00a0", " "),
    );
  };
  const got = Object.fromEntries(LANGUAGES.map(({ value }) => [value, reads(value)]));
  localeState.lang = before;
  expect(got).toEqual({
    en: ["Every day at 9:05 AM", "Every Monday, Wednesday, and Friday at 1 PM", "Every month on day 1 at 9:15 AM", "every 7 minutes during hour 9 through hour 17", "At 9 AM when day of month is 1 and weekday is Tuesday"],
    zh: ["每天9点5分", "每周一、三和周五13点", "每月1日9点15分", "9点到17点的每 7 分钟", "9点，日期为1日和星期为周二时"],
    "zh-tw": ["每天9點5分", "每週一、三和週五13點", "每月1日9點15分", "9點到17點的每 7 分鐘", "9點，日期為1日和星期為週二時"],
    ja: ["毎日9時5分", "毎週月曜、水曜と金曜13時", "毎月1日9時15分", "9時から17時の7分ごと", "9時、日付が1日と曜日が火曜のとき"],
    es: ["Cada día a las 09:05", "Cada lunes, miércoles y viernes a las 13:00", "Cada mes el día 1 a las 09:15", "cada 7 minutos, desde la hora 9 hasta la hora 17", "A las 09:00 cuando el día del mes es 1 y el día de la semana es martes"],
    ko: ["매일 오전 9시 5분", "매주 월요일, 수요일 및 금요일 오후 1시", "매월 1일 오전 9시 15분", "9시부터 17시까지 7분마다", "오전 9시, 날짜가 1일 및 요일이 화요일일 때"],
    fr: ["Tous les jours à 9 h 05", "Chaque lundi, mercredi et vendredi à 13 h", "Tous les mois, le 1 à 9 h 15", "toutes les 7 minutes, 9 h à 17 h", "À 9 h quand le jour du mois est 1 et le jour de la semaine est mardi"],
  });
});

test("a chat's kind is named in each language", () => {
  const before = localeState.lang;
  const got = Object.fromEntries(
    LANGUAGES.map(({ value }) => {
      localeState.lang = value;
      return [value, (todo.chatMenuItems([{ type: "supergroup", chat_id: "tg:1" }])[1] as any).subtitle];
    }),
  );
  localeState.lang = before;
  expect(got).toEqual({ en: "Group chat", zh: "群聊", "zh-tw": "群組聊天", ja: "グループチャット", es: "Chat de grupo", ko: "그룹 채팅", fr: "Chat de groupe" });
});
