// The rare names: built from two parts, a prefix and a core, as a rare item's name in Diablo II is
// ("Frost Fox"), every prefix with every core. One of the name sets the agent's helpers are named
// from (internal/namesets): the avatars at work in topics take one set, the subagents and coders
// another (avatar-identity.js, worker-identity.js). The parts are slugs; each language has its words
// for them and its order for putting them together ("Frost Fox", 霜狐, 霜の狐). A rare name's index
// in its pool is prefix * RARE_NAME_CORES.length + core.

// The parts, by slug: the runtime's namesets.RarePrefixes and RareCores, every slug and in the same
// order (internal/taskdomain/topic_avatar_test.go reads these lists). They only grow.
export const RARE_NAME_PREFIXES = Object.freeze({
  amber: Object.freeze({ en: "Amber", zh: "琥珀", ja: "琥珀" }),
  silver: Object.freeze({ en: "Silver", zh: "银", ja: "銀" }),
  golden: Object.freeze({ en: "Golden", zh: "金", ja: "金" }),
  crimson: Object.freeze({ en: "Crimson", zh: "赤", ja: "紅" }),
  azure: Object.freeze({ en: "Azure", zh: "苍", ja: "蒼" }),
  jade: Object.freeze({ en: "Jade", zh: "翠", ja: "翡翠" }),
  ivory: Object.freeze({ en: "Ivory", zh: "象牙", ja: "象牙" }),
  ebony: Object.freeze({ en: "Ebony", zh: "玄", ja: "漆黒" }),
  coral: Object.freeze({ en: "Coral", zh: "珊瑚", ja: "珊瑚" }),
  frost: Object.freeze({ en: "Frost", zh: "霜", ja: "霜" }),
  ember: Object.freeze({ en: "Ember", zh: "烬", ja: "熾火" }),
  storm: Object.freeze({ en: "Storm", zh: "岚", ja: "嵐" }),
  dawn: Object.freeze({ en: "Dawn", zh: "晨", ja: "暁" }),
  dusk: Object.freeze({ en: "Dusk", zh: "暮", ja: "黄昏" }),
  moon: Object.freeze({ en: "Moon", zh: "月", ja: "月" }),
  star: Object.freeze({ en: "Star", zh: "星", ja: "星" }),
  river: Object.freeze({ en: "River", zh: "川", ja: "川" }),
  cloud: Object.freeze({ en: "Cloud", zh: "云", ja: "雲" }),
  rain: Object.freeze({ en: "Rain", zh: "雨", ja: "雨" }),
  snow: Object.freeze({ en: "Snow", zh: "雪", ja: "雪" }),
  wind: Object.freeze({ en: "Wind", zh: "风", ja: "風" }),
  thunder: Object.freeze({ en: "Thunder", zh: "雷", ja: "雷" }),
  mist: Object.freeze({ en: "Mist", zh: "雾", ja: "霧" }),
  iron: Object.freeze({ en: "Iron", zh: "铁", ja: "鉄" }),
});

export const RARE_NAME_CORES = Object.freeze({
  fox: Object.freeze({ en: "Fox", zh: "狐", ja: "狐" }),
  crane: Object.freeze({ en: "Crane", zh: "鹤", ja: "鶴" }),
  heron: Object.freeze({ en: "Heron", zh: "鹭", ja: "鷺" }),
  wolf: Object.freeze({ en: "Wolf", zh: "狼", ja: "狼" }),
  lynx: Object.freeze({ en: "Lynx", zh: "猞猁", ja: "山猫" }),
  raven: Object.freeze({ en: "Raven", zh: "鸦", ja: "鴉" }),
  owl: Object.freeze({ en: "Owl", zh: "鸮", ja: "梟" }),
  hare: Object.freeze({ en: "Hare", zh: "兔", ja: "兎" }),
  otter: Object.freeze({ en: "Otter", zh: "獭", ja: "獺" }),
  swallow: Object.freeze({ en: "Swallow", zh: "燕", ja: "燕" }),
  moth: Object.freeze({ en: "Moth", zh: "蛾", ja: "蛾" }),
  whale: Object.freeze({ en: "Whale", zh: "鲸", ja: "鯨" }),
  falcon: Object.freeze({ en: "Falcon", zh: "隼", ja: "隼" }),
  deer: Object.freeze({ en: "Deer", zh: "鹿", ja: "鹿" }),
  bear: Object.freeze({ en: "Bear", zh: "熊", ja: "熊" }),
  tiger: Object.freeze({ en: "Tiger", zh: "虎", ja: "虎" }),
  sparrow: Object.freeze({ en: "Sparrow", zh: "雀", ja: "雀" }),
  koi: Object.freeze({ en: "Koi", zh: "鲤", ja: "鯉" }),
  tortoise: Object.freeze({ en: "Tortoise", zh: "龟", ja: "亀" }),
  dragonfly: Object.freeze({ en: "Dragonfly", zh: "蜻蜓", ja: "蜻蛉" }),
  kite: Object.freeze({ en: "Kite", zh: "鸢", ja: "鳶" }),
  badger: Object.freeze({ en: "Badger", zh: "獾", ja: "穴熊" }),
  seal: Object.freeze({ en: "Seal", zh: "海豹", ja: "海豹" }),
  wren: Object.freeze({ en: "Wren", zh: "鹪鹩", ja: "鷦鷯" }),
});

// How each language puts the parts together.
const JOIN = Object.freeze({
  en: (prefix, core) => `${prefix} ${core}`,
  zh: (prefix, core) => `${prefix}${core}`,
  ja: (prefix, core) => `${prefix}の${core}`,
});

function langOf(lang) {
  const key = String(lang ?? "").trim().toLowerCase().split(/[-_]/u)[0];
  return Object.hasOwn(JOIN, key) ? key : "en";
}

const PREFIX_SLUGS = Object.keys(RARE_NAME_PREFIXES);
const CORE_SLUGS = Object.keys(RARE_NAME_CORES);

/** The rare name of two parts in lang. */
export function rareName(prefix, core, lang) {
  const key = langOf(lang);
  return JOIN[key](RARE_NAME_PREFIXES[prefix][key], RARE_NAME_CORES[core][key]);
}

/** The parts of a rare name's index, or null out of range. */
export function rareParts(index) {
  if (!Number.isSafeInteger(index) || index < 0 || index >= PREFIX_SLUGS.length * CORE_SLUGS.length) return null;
  return { prefix: PREFIX_SLUGS[Math.floor(index / CORE_SLUGS.length)], core: CORE_SLUGS[index % CORE_SLUGS.length] };
}

/** The index of the rare name of two parts, or null for parts the lists do not have. */
export function rareIndex(prefix, core) {
  const p = PREFIX_SLUGS.indexOf(String(prefix ?? ""));
  const c = CORE_SLUGS.indexOf(String(core ?? ""));
  return p < 0 || c < 0 ? null : p * CORE_SLUGS.length + c;
}

function pool(lang) {
  return Object.freeze(PREFIX_SLUGS.flatMap((prefix) => CORE_SLUGS.map((core) => rareName(prefix, core, lang))));
}

/** The rare names in each language, by index: a name set's pools (worker-identity.js). */
export const RARE_NAME_POOLS = Object.freeze({ en: pool("en"), zh: pool("zh"), ja: pool("ja") });
