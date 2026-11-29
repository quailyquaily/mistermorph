// Every text size and line height in the console's sources is one of theme.json's size tokens, so
// that the font size setting reaches it (docs/console/font-size.md). After merging work from before
// the tokens: `node scripts/type-scale.mjs --write`.
//   node --test scripts/type-scale.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join, relative } from "node:path";
import test from "node:test";
import { APP, NAMED, namedTokens, scaled, sources, tokenSuffix } from "./type-scale.mjs";

const theme = JSON.parse(readFileSync(join(APP, "theme.json"), "utf8")).cssVars.theme;
const files = sources().map((file) => [relative(APP, file), readFileSync(file, "utf8")]);

test("no class says a text size or a line height in points", () => {
  const all = [];
  for (const [file, text] of files) {
    const found = [];
    scaled(text, new Map(), found);
    all.push(...found.map(({ line, match }) => `${file}:${line}: ${match}`));
  }
  assert.deepEqual(all, [], "run node scripts/type-scale.mjs --write");
});

test("no style or prop says one either", () => {
  const all = [];
  for (const [file, text] of files) {
    for (const match of text.matchAll(/\b(?:fontSize|lineHeight)(?::\s*|=\{)\d[\d.]*/g)) {
      all.push(`${file}:${text.slice(0, match.index).split("\n").length}: ${match[0]}`);
    }
  }
  assert.deepEqual(all, [], "use a class, or textPoints() (lib/stores/fontSizeStore.js)");
});

test("the tokens the classes name are in the theme, each with the size its name says", () => {
  for (const [file, text] of files) {
    for (const name of namedTokens(text)) assert.ok(name in theme, `${file}: --${name} is not in theme.json`);
  }
  for (const [name, value] of Object.entries(theme)) {
    const size = /^(?:text|leading|col)-(.+)$/.exec(name)?.[1];
    if (!size) continue;
    assert.equal(value, `${NAMED[size] ?? Number(size.replace("-", "."))}px`, name);
  }
});

test("a class is turned into its token once, and other classes stay", () => {
  const cases = [
    ['class="text-xs text-muted-foreground"', 'class="text-xs text-(--text-xs) text-muted-foreground"'],
    ['class="text-xs text-(--text-xs)"', 'class="text-xs text-(--text-xs)"'],
    ["`${a} text-[11.5px] leading-[17.4px]`", "`${a} text-(--text-11-5) leading-(--leading-17-4)`"],
    ['"leading-5 text-2xl"', '"leading-(--leading-20) text-2xl text-(--text-2xl)"'],
    ['"leading-normal leading-none text-center text-danger"', '"leading-normal leading-none text-center text-danger"'],
    ['"placeholder:text-placeholder text-subtle"', '"placeholder:text-placeholder text-subtle"'],
    ["// text-sm in a comment", "// text-sm in a comment"],
  ];
  for (const [from, to] of cases) {
    assert.equal(scaled(from), to);
    assert.equal(scaled(to), to);
  }
  assert.equal(tokenSuffix(17.4), "17-4");
});
