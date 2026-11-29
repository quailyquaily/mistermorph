// The console's text sizes and line heights are theme tokens (theme.json's `text-*` and
// `leading-*`), so that the font size setting scales all of them (docs/console/font-size.md). This
// finds the classes that say a size of their own, which the setting does not reach, and with
// --write turns them into the tokens, adding the tokens theme.json lacks.
//
//   node scripts/type-scale.mjs            lists them, and fails when there are any
//   node scripts/type-scale.mjs --write    rewrites them (after merging work from before the tokens)
//
//   text-sm           → text-sm text-(--text-sm)   (the named class still gives its line height, a
//                                                   multiple of the size)
//   text-[13px]       → text-(--text-13)
//   leading-[17.4px]  → leading-(--leading-17-4)
//   leading-5         → leading-(--leading-20)     (Tailwind's steps of 4pt)
//   leading-normal    stays: a multiple of the size
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";

export const APP = dirname(dirname(fileURLToPath(import.meta.url)));
const DIRS = ["components", "pages", "lib"];
const SKIP = new Set(["vendor", "generated", "i18n"]);

/** Tailwind's named sizes the console uses, in points. */
export const NAMED = { xs: 12, sm: 14, base: 16, lg: 18, xl: 20, "2xl": 24, "3xl": 30 };

/** A size in points as a token's name has it: 17.4 → "17-4". */
export const tokenSuffix = (points) => String(Number(points)).replace(".", "-");

/** Every source file that can hold classes. */
export function sources(app = APP) {
  const out = [];
  const walk = (dir) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      if (entry.isDirectory()) {
        if (!SKIP.has(entry.name)) walk(join(dir, entry.name));
      } else if (/\.(tsx|ts|js)$/.test(entry.name) && !/\.test\./.test(entry.name)) out.push(join(dir, entry.name));
    }
  };
  for (const dir of DIRS) walk(join(app, dir));
  out.push(join(app, "App.tsx"));
  return out.sort();
}

// A class: not part of a longer word, of a path or of a token's name.
const START = "(?<![\\w:./(\\-])";
const END = "(?![\\w./\\-])";
const RULES = [
  {
    find: new RegExp(`${START}text-(xs|sm|base|lg|xl|[2-9]xl)${END}(?! text-\\(--text-\\1\\))`, "g"),
    to: (name, tokens) => {
      if (!NAMED[name]) throw new Error(`text-${name}: add its size to NAMED`);
      tokens.set(`text-${name}`, NAMED[name]);
      return `text-${name} text-(--text-${name})`;
    },
  },
  {
    find: new RegExp(`${START}text-\\[([\\d.]+)px\\]`, "g"),
    to: (size, tokens) => {
      tokens.set(`text-${tokenSuffix(size)}`, Number(size));
      return `text-(--text-${tokenSuffix(size)})`;
    },
  },
  {
    find: new RegExp(`${START}leading-\\[([\\d.]+)px\\]`, "g"),
    to: (size, tokens) => {
      tokens.set(`leading-${tokenSuffix(size)}`, Number(size));
      return `leading-(--leading-${tokenSuffix(size)})`;
    },
  },
  {
    find: new RegExp(`${START}leading-(\\d+)${END}`, "g"),
    to: (step, tokens) => {
      tokens.set(`leading-${Number(step) * 4}`, Number(step) * 4);
      return `leading-(--leading-${Number(step) * 4})`;
    },
  },
];

const isComment = (line) => /^\s*(\/\/|\/\*|\*|\{\/\*)/.test(line);

/** `text` with every class that says its own size turned into its token; what it found goes in `found`. */
export function scaled(text, tokens = new Map(), found = []) {
  return text
    .split("\n")
    .map((line, index) => {
      if (isComment(line)) return line;
      let out = line;
      for (const rule of RULES) {
        out = out.replace(rule.find, (match, value) => {
          found.push({ line: index + 1, match });
          return rule.to(value, tokens);
        });
      }
      return out;
    })
    .join("\n");
}

/** The tokens the sources name. */
export function namedTokens(text) {
  return [...text.matchAll(/\((?:length:)?--((?:text|leading)-[\w-]+)\)/g)].map((match) => match[1]);
}

/** theme.json with `tokens` added to its size tokens, which are kept in order of size. */
export function withTokens(theme, tokens) {
  const vars = theme.cssVars.theme;
  const all = new Map(Object.entries(vars).filter(([name]) => /^(text|leading)-/.test(name)));
  for (const [name, points] of tokens) if (!all.has(name)) all.set(name, `${points}px`);
  const size = (entry) => parseFloat(entry[1]);
  const group = (prefix) => [...all].filter(([name]) => name.startsWith(prefix)).sort((a, b) => size(a) - size(b) || (a[0] < b[0] ? -1 : 1));
  const rest = Object.entries(vars).filter(([name]) => !/^(text|leading)-/.test(name));
  const other = (cols) => rest.filter(([name]) => name.startsWith("col-") === cols);
  return { ...theme, cssVars: { ...theme.cssVars, theme: Object.fromEntries([...other(false), ...group("text-"), ...group("leading-"), ...other(true)]) } };
}

function main() {
  const write = process.argv.includes("--write");
  const tokens = new Map();
  let count = 0;
  for (const file of sources()) {
    const text = readFileSync(file, "utf8");
    const found = [];
    const next = scaled(text, tokens, found);
    count += found.length;
    if (write) {
      if (next !== text) writeFileSync(file, next);
    } else for (const { line, match } of found) console.error(`${relative(APP, file)}:${line}: ${match}`);
  }
  if (write) {
    const path = join(APP, "theme.json");
    writeFileSync(path, `${JSON.stringify(withTokens(JSON.parse(readFileSync(path, "utf8")), tokens), null, 2)}\n`);
    console.log(`${count} classes rewritten`);
  } else if (count) {
    console.error(`${count} classes say a size the font size setting does not reach: node scripts/type-scale.mjs --write`);
    process.exit(1);
  }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) main();
