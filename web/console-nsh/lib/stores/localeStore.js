import { localStore, languages } from "../platform";
import { reactiveRecord } from "./reactive-record.js";

const LANGUAGE_STORAGE_KEY = "quail-language";

// The languages that are their own language subtag; Chinese has two (below).
const LANGUAGES = ["en", "ja", "es", "ko", "fr"];
// The Chinese tags written in Traditional characters: by script, or by the region that implies it.
const TRADITIONAL_CHINESE = ["hant", "tw", "hk", "mo"];

/** The console's language of a saved value or a locale tag (`fr-CA`, `zh-Hant-TW`, `zh_TW.UTF-8`). */
function normalizeLang(raw) {
  const [language, ...subtags] = String(raw || "").trim().toLowerCase().split(/[-_.@]/);
  if (language === "zh") {
    // A script decides before a region does (`zh-Hans-HK`).
    const traditional = !subtags.includes("hans") && subtags.some((tag) => TRADITIONAL_CHINESE.includes(tag));
    return traditional ? "zh-tw" : "zh";
  }
  return LANGUAGES.includes(language) ? language : "en";
}

const localeState = reactiveRecord(
  { lang: "en" },
  {
    setLanguage(lang) {
      this.lang = normalizeLang(lang);
      localStore.setItem(LANGUAGE_STORAGE_KEY, this.lang);
    },
    hydrateLanguage() {
      const fromStorage = localStore.getItem(LANGUAGE_STORAGE_KEY);
      if (fromStorage) {
        this.lang = normalizeLang(fromStorage);
        return;
      }
      this.lang = normalizeLang(languages()[0] || "");
      localStore.setItem(LANGUAGE_STORAGE_KEY, this.lang);
    },
    applyLanguageChange(item) {
      if (item && typeof item === "object" && "value" in item) {
        this.setLanguage(item.value);
        return;
      }
      this.setLanguage(item);
    },
  },
);

export { localeState, normalizeLang };
