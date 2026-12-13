// The UI component gallery (/__ui-components, pages/ui-components): a testing page with a route and
// no navigation entry, guarded as any page, showing the console's reused UI components from
// synthetic data, in each language, without talking to the console or an agent. Its head is quiet:
// the title, the theme and the language as dropdowns, and the filter.
import { expect, test } from "nsh/test";
import { LANGUAGES } from "../components/LanguageSelector";
import { CHROME_BAR_HEIGHT } from "../components/frame/metrics";
import { NOTICE_TONES } from "../components/ui";
import { NAV_ITEMS_META } from "../lib/navOrder";
import { DEMOS } from "../pages/ui-components/demos";
import { GALLERY_CARDS, GALLERY_ENTRIES, GALLERY_GROUPS } from "../pages/ui-components/inventory.js";
import { NSH_NAMES, TINT_HUES } from "../pages/ui-components/colorRules.js";
import { themeOf } from "../lib/core/themes.js";
import theme from "../theme.json";
import { MOBILE_LOCATION_KEY, openConsole } from "./harness";

const PATH = "/__ui-components";
/** The gallery's address before it moved: an unknown address now, with no redirect. */
const OLD_PATH = "/ui-components";
const AUTH_KEY = "mistermorph_console_auth_v1";
/** A saved session, so a console that asks for a password opens the gallery at once. */
const session = () => ({
  [AUTH_KEY]: JSON.stringify({ token: "token-1", expiresAt: new Date(Date.now() + 86400000).toISOString(), account: "console" }),
});

type HostCalls = { host: { calls(): { name: string; data: any }[] } };
/** What the app wrote to the address bar, in order. */
const historyWrites = (app: HostCalls) => app.host.calls().filter((call) => call.name === "morph.history").map((call) => call.data as { op: string; url: string });
/** The last location the app wrote to the address bar. */
function lastLocation(app: HostCalls) {
  return String(historyWrites(app).at(-1)?.url || "");
}
/** What the app last saved under `key` on the web (`morph.kv.set`; null when it removed it), or undefined when it did not write it. */
function lastSaved(app: HostCalls, key: string) {
  const sets = app.host.calls().filter((call) => call.name === "morph.kv.set" && call.data?.key === key);
  return sets.length ? (sets.at(-1)!.data.value as string | null) : undefined;
}
const requests = (calls: { method: string; path: string; uri?: string }[]) => calls.map((call) => `${call.method} ${call.path}${call.uri ? `:${call.uri.split("?")[0]}` : ""}`);
/** What the route guard and the frame ask on any page: nothing else may be asked here. */
const BOOT = new Set([
  "GET /auth/config",
  "POST /auth/login",
  "GET /auth/me",
  "GET /setup/integrity",
  "GET /endpoints",
  "POST /stream/ticket",
  "GET /proxy:/state/files",
  "GET /proxy:/persona/identity",
  "GET /proxy/download:/persona/profile_image",
  "GET /proxy:/contacts/list",
]);
/**
 * What was asked after the page loaded. The app's notification stream asks for a new ticket each
 * time it reconnects, on every page (the tests have no stream to connect to): that is the frame's,
 * not the gallery's.
 */
const afterLoad = (calls: { method: string; path: string; uri?: string }[], loaded: number) =>
  requests(calls.slice(loaded)).filter((request) => request !== "POST /stream/ticket");
/**
 * Brings a component's card to the top of the page by filtering for its name: a demo is mounted
 * only near the visible part of the page (pages/ui-components/UiComponentsPage.tsx `DemoCard`).
 */
async function find(app: { clear(selector: string): Promise<void>; type(selector: string, text: string): Promise<void>; waitFor(selector: string, options?: any): Promise<unknown> }, name: string, id = name) {
  await app.clear("id:uig-filter");
  await app.type("id:uig-filter", name);
  await app.waitFor(`id:uig-demo-${id}`);
  await app.waitFor(`id:uig-demo-away-${id}`, { state: "gone" });
}
const writes = (calls: { method: string; path: string }[]) => calls.filter((call) => call.method !== "GET" && !["/auth/login", "/stream/ticket"].includes(call.path));

test("the address opens the gallery directly, behind the session guard, with no frame around it", async () => {
  const { app } = await openConsole({ location: PATH });
  await app.waitFor("id:ui-components-page");
  expect(lastLocation(app)).toBe(PATH);
  expect(app.shows("text:UI components")).toBe(true);
  // A page of its own: no sidebar, no navigation.
  expect(app.shows("id:sidebar")).toBe(false);
  expect(app.shows("id:nav-chat")).toBe(false);
});

test("without a session the gallery asks for the password first, then opens", async () => {
  const { app } = await openConsole({ location: PATH, password: true });
  await app.waitFor("id:login-password");
  expect(app.shows("id:ui-components-page")).toBe(false);
  expect(lastLocation(app)).toBe(`/login?redirect=${encodeURIComponent(PATH)}`);
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:ui-components-page");
  expect(lastLocation(app)).toBe(PATH);
});

test("an agent that is not set up yet gets its setup, not the gallery", async () => {
  const { app } = await openConsole({ location: PATH, api: { "GET /proxy:/state/files": { body: { items: [] } }, "GET /proxy:/persona/identity": { body: { exists: false } } } });
  await app.waitUntil(() => lastLocation(app).includes("/setup"));
  expect(app.shows("id:ui-components-page")).toBe(false);
});

test("the old address no longer opens the gallery: it is an unknown address, with no redirect", async () => {
  const { app } = await openConsole({ location: OLD_PATH });
  await app.waitFor(`text:${OLD_PATH}`);
  expect(app.shows("id:ui-components-page")).toBe(false);
  expect(app.shows("id:uig-title")).toBe(false);
  expect(historyWrites(app).some((write) => write.url.startsWith(PATH))).toBe(false);
  // The same without a session: the login page asks for the old address, not for the gallery.
  const locked = await openConsole({ location: OLD_PATH, password: true });
  await locked.app.waitFor("id:login-password");
  expect(lastLocation(locked.app)).toBe(`/login?redirect=${encodeURIComponent(OLD_PATH)}`);
  await locked.app.type("id:login-password", "secret");
  await locked.app.press("role:button[Log in]");
  await locked.app.waitFor(`text:${OLD_PATH}`);
  expect(locked.app.shows("id:ui-components-page")).toBe(false);
});

type GalleryApp = Awaited<ReturnType<typeof openConsole>>["app"];
/** Chooses `name` in one of the head's dropdowns (`uig-theme-select`, `uig-language-select`). */
async function choose(app: GalleryApp, select: string, name: string) {
  await app.press(`id:${select}`);
  // A menu on a desktop; on a phone the shared floating list, whose rows are named by their titles.
  const inMenu = `role:menuitemcheckbox[${name}]`;
  const inList = `id:${select}-popup >> label:${name}`;
  await app.waitUntil(() => app.count(inMenu) + app.count(inList) > 0);
  await app.press(app.count(inMenu) > 0 ? inMenu : inList);
  await app.waitFor(`id:${select} >> text:${name}`);
}
const chooseTheme = (app: GalleryApp, name: string) => choose(app, "uig-theme-select", name);
const chooseLanguage = (app: GalleryApp, name: string) => choose(app, "uig-language-select", name);

test("the head is quiet: the title, the theme and the language as dropdowns and the filter, inside the window on a 360pt and a 390pt phone and on a desktop", async () => {
  const check = async (app: GalleryApp) => {
    await app.waitFor("id:ui-components-page");
    // No demo on the page: what is left of these texts is the head's.
    await app.type("id:uig-filter", "no such component");
    await app.waitFor("id:uig-empty");
    for (const name of ["Midnight", "S.P.Q.R.", "Aojashin"]) {
      await chooseTheme(app, name);
      // Laid out inside the window (a text past its right edge is not listed) and not covered.
      for (const text of ["UI components", name, "English"]) expect(app.texts()).toContain(text);
      expect(app.shows("id:uig-theme")).toBe(true);
      expect(app.shows("id:uig-language")).toBe(true);
    }
    // Nothing else in the head: no description, no label on the theme, no logout, no count and no
    // note of the last action beside the filter, and the other languages only in the dropdown.
    expect(app.count("id:uig-logout")).toBe(0);
    expect(app.count("id:uig-count")).toBe(0);
    expect(app.count("id:uig-last-action")).toBe(0);
    for (const text of ["Logout", "Theme", ...LANGUAGES.slice(1).map((item) => item.label)]) expect(app.texts()).not.toContain(text);
    expect(app.texts().some((text) => text.includes("A testing page") || text.includes("No demo control") || /\d+ components/.test(text))).toBe(false);
  };
  for (const width of [360, 390]) await check((await openConsole({ location: PATH, platform: "android", width, height: 780 })).app);
  await check((await openConsole({ location: PATH })).app);
});

test("the public preview stub is a different address and stays what it was", async () => {
  const { app } = await openConsole({ location: "/__components" });
  await app.waitFor("text:/__components");
  expect(app.shows("id:ui-components-page")).toBe(false);
});

test("no navigation leads to the gallery: not the sidebar, not the phone's bar or its More sheet", async () => {
  expect(NAV_ITEMS_META.some((item) => String(item.id).includes("ui-components"))).toBe(false);
  const desktop = await openConsole({ location: "/e/default/todo" });
  await desktop.app.waitFor("id:nav-todo");
  expect(desktop.app.texts().some((text) => /UI components/i.test(text))).toBe(false);
  const phone = await openConsole({ location: "/e/default/todo", platform: "android" });
  await phone.app.waitFor("id:mobile-bottom-nav");
  await phone.app.press("id:mobile-nav-more");
  await phone.app.waitFor("id:mobile-more-sheet");
  expect(phone.app.texts().some((text) => /UI components/i.test(text))).toBe(false);
});

test("every inventory entry is on the page once, in its card, and nothing else is", async () => {
  // The demos and the inventory name the same cards.
  expect(GALLERY_CARDS.filter((card) => !DEMOS[card.id]).map((card) => card.id)).toEqual([]);
  expect(Object.keys(DEMOS).filter((id) => !GALLERY_CARDS.some((card) => card.id === id))).toEqual([]);
  const { app } = await openConsole({ location: PATH });
  await app.waitFor("id:ui-components-page");
  expect(app.shows(`id:uig-head.${GALLERY_ENTRIES.length}-of-${GALLERY_ENTRIES.length}`)).toBe(true);
  for (const group of GALLERY_GROUPS) {
    expect(app.shows(`id:uig-group-${group.id}`)).toBe(true);
    expect(app.shows(`id:uig-index-${group.id}`)).toBe(true);
  }
  for (const card of GALLERY_CARDS) expect(app.count(`id:uig-demo-${card.id}`)).toBe(1);
  // A component of a family has no card of its own.
  for (const id of ["PageBar", "BackButton", "Modal", "MessageDialog", "Blocks"]) {
    expect(app.count(`id:uig-demo-${id}`)).toBe(0);
  }
  // Only reused components are listed: a page's own part, a feature's part and the frame are not.
  for (const id of ["Sidebar", "ChatHistoryItem", "TodoTaskEditor", "SettingsPage"]) expect(app.count(`id:uig-demo-${id}`)).toBe(0);
  expect(app.count("text:Not mounted here")).toBe(0);
});

test("a family's card names each of its components once: its parts by name, with their files where they differ", async () => {
  const { app } = await openConsole({ location: PATH });
  await app.waitFor("id:ui-components-page");
  // The same job in three files: one card, a part for each, each with its file.
  await find(app, "InlineNotice");
  for (const entry of GALLERY_ENTRIES.filter((item) => item.card === "InlineNotice")) {
    expect(app.count(`id:uig-part-${entry.id}`)).toBe(1);
    expect(app.shows(`id:uig-part-${entry.id} >> text:${entry.file}`)).toBe(true);
  }
  // A component with its parts, all in one file: the card's head has the file, the component the
  // card is named after has no part of its own.
  await find(app, "PageBar", "Page");
  expect(app.count("id:uig-demo-Page >> text:components/ui.tsx")).toBe(1);
  expect(app.count("id:uig-part-Page")).toBe(0);
  expect(app.count("id:uig-part-PageBar")).toBe(1);
  expect(app.count("id:uig-part-BackButton")).toBe(1);
  // A card of one component has no parts.
  await find(app, "Button");
  expect(app.count("id:uig-demo-Button >> id:uig-part-Button")).toBe(0);
  // A section's count is in the index alone.
  await app.clear("id:uig-filter");
  await app.waitFor("id:uig-group-buttons");
  const buttons = GALLERY_ENTRIES.filter((entry) => entry.group === "buttons").length;
  expect(app.shows(`id:uig-index-buttons >> text:${buttons}`)).toBe(true);
  expect(app.count(`id:uig-group-buttons >> text:Buttons · ${buttons}`)).toBe(0);
});

test("the colour scheme is on the page: every token with its value, in the theme shown, which the page's own select changes", async () => {
  const vars = (theme as { cssVars: Record<string, Record<string, string>> }).cssVars;
  const { app } = await openConsole({ location: PATH });
  await app.waitFor("id:ui-components-page");
  // A section of its own in the index: `All` is the components.
  expect(app.count("id:uig-group-colors")).toBe(0);
  await app.press("id:uig-index-colors");
  await app.waitFor("id:uig-group-colors");
  await app.waitFor("id:uig-group-buttons", { state: "gone" });
  // Every token the two palettes share, each with the light palette's value.
  const names = Object.keys(vars.light);
  expect(app.shows(`id:uig-index-colors >> text:${names.length}`)).toBe(true);
  for (const name of names) expect(app.count(`id:uig-color-${name}`)).toBe(1);
  expect(app.shows(`id:uig-color-primary >> text:${vars.light.primary.toLowerCase()}`)).toBe(true);
  // nsh's names say which of the console's tokens to use; the console's own say only their value.
  for (const [name, ours] of Object.entries(NSH_NAMES)) expect(app.shows(`id:uig-color-${name} >> text:${vars.light[name].toLowerCase()} · use ${ours}`)).toBe(true);
  expect(app.count("id:uig-color-paper >> text:use")).toBe(0);
  // The tints: a row per colour, its fills and borders at each step.
  for (const hue of TINT_HUES) expect(app.count(`id:uig-tint-${hue}`)).toBe(1);
  expect(app.shows("id:uig-colors-tints >> text:hover on a tint")).toBe(true);
  // The theme is the console's own: every theme Settings offers is here, the values are the chosen
  // theme's, and the choice is kept.
  await chooseTheme(app, "Bunkō");
  await app.waitFor(`id:uig-color-primary >> text:${String(themeOf("bunko").vars.primary).toLowerCase()}`);
  await chooseTheme(app, "Midnight");
  await app.waitFor(`id:uig-color-primary >> text:${vars.dark.primary.toLowerCase()}`);
  expect(app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.theme").map((call) => (call.data as any)?.value).at(-1)).toBe("midnight");
  // The filter by a token's name.
  await app.type("id:uig-filter", "blue-l");
  await app.waitFor("id:uig-color-primary", { state: "gone" });
  expect(app.count("id:uig-color-blue-light")).toBe(1);
  expect(app.count("id:uig-color-blue-lighter")).toBe(1);
  expect(app.count("id:uig-colors-tints")).toBe(0);
  await chooseTheme(app, "Aojashin");
  await app.waitFor(`id:uig-color-blue-light >> text:${vars.light["blue-light"].toLowerCase()}`);
  // The tints by their colour's name.
  await app.clear("id:uig-filter");
  await app.type("id:uig-filter", "dang");
  await app.waitFor("id:uig-tint-blue", { state: "gone" });
  expect(app.count("id:uig-tint-danger")).toBe(1);
});

test("only the demos near the visible part of the page are mounted, and scrolling mounts the next ones", async () => {
  const { app } = await openConsole({ location: PATH });
  await app.waitFor("id:ui-components-page");
  const demos = GALLERY_CARDS;
  const away = () => demos.filter((entry) => app.shows(`id:uig-demo-away-${entry.id}`)).map((entry) => entry.id);
  // The first card is there with its demo; the last section's are cards without one.
  await app.waitFor("id:uig-demo-away-Button", { state: "gone" });
  const last = demos.at(-1)!.id;
  expect(app.shows(`id:uig-demo-${last}`)).toBe(true);
  expect(away()).toContain(last);
  expect(away().length).toBeGreaterThan(demos.length / 2);
  // Far down the page the first card gives its demo up and keeps its place.
  const before = away().length;
  await app.scroll("id:uig-scroll", 6000);
  await app.waitFor("id:uig-demo-away-Button");
  expect(app.shows("id:uig-demo-Button")).toBe(true);
  expect(away().length).toBeLessThan(demos.length);
  expect(Math.abs(away().length - before)).toBeLessThan(demos.length / 2);
  await app.scroll("id:uig-scroll", -6000);
  await app.waitFor("id:uig-demo-away-Button", { state: "gone" });
  // Choosing a section shows it from its start, wherever the page was.
  await app.scroll("id:uig-scroll", 6000);
  await app.waitFor("id:uig-demo-away-Button");
  await app.press("id:uig-index-buttons");
  await app.waitFor("id:uig-group-feedback", { state: "gone" });
  await app.waitFor("id:uig-demo-away-Button", { state: "gone" });
});

test("the index shows one section, the filter finds components by name or file, and an empty result says how to get back", async () => {
  const { app } = await openConsole({ location: PATH });
  await app.waitFor("id:ui-components-page");
  await app.press("id:uig-index-motion");
  await app.waitFor("id:uig-group-buttons", { state: "gone" });
  expect(app.shows("id:uig-group-motion")).toBe(true);
  expect(app.shows("id:uig-demo-FadeText")).toBe(true);
  expect(app.shows("id:uig-demo-Button")).toBe(false);
  // A name that is in another section: nothing here, and the way back.
  await app.type("id:uig-filter", "ChatComposer");
  await app.waitFor("id:uig-empty");
  expect(app.shows("id:uig-empty >> text:No component matches")).toBe(true);
  expect(app.texts().some((text) => text.includes("“ChatComposer”") && text.includes("Clear the filter"))).toBe(true);
  await app.press("id:uig-empty-reset");
  await app.waitFor("id:uig-group-buttons");
  expect(app.shows("id:uig-empty")).toBe(false);
  expect(app.shows(`id:uig-head.${GALLERY_ENTRIES.length}-of-${GALLERY_ENTRIES.length}`)).toBe(true);
  // By name across every section, then by file.
  await app.type("id:uig-filter", "composer");
  await app.waitFor("id:uig-demo-Button", { state: "gone" });
  expect(app.shows("id:uig-demo-ChatComposer")).toBe(true);
  const named = GALLERY_ENTRIES.filter((entry) => [entry.name, entry.id, entry.file].some((text) => text.toLowerCase().includes("composer"))).length;
  // A family by its title, and by any one of its components.
  await app.clear("id:uig-filter");
  await app.type("id:uig-filter", "loading placeholders");
  await app.waitFor("id:uig-demo-Placeholders");
  expect(app.shows(`id:uig-head.3-of-${GALLERY_ENTRIES.length}`)).toBe(true);
  await app.clear("id:uig-filter");
  await app.type("id:uig-filter", "composer");
  await app.waitFor("id:uig-demo-ChatComposer");
  expect(app.shows(`id:uig-head.${named}-of-${GALLERY_ENTRIES.length}`)).toBe(true);
});

test("the address can name the section and the filter to start with", async () => {
  const { app } = await openConsole({ location: `${PATH}?group=overlays&q=modal` });
  await app.waitFor("id:uig-demo-Dialogs");
  expect(app.shows("id:uig-group-buttons")).toBe(false);
  expect(app.shows("id:uig-demo-SidePane")).toBe(false);
});

test("the language control is the console's own: every language, the page and the examples change in place", async () => {
  expect(LANGUAGES.map((item) => item.value)).toEqual(["en", "zh", "zh-tw", "ja", "es", "ko", "fr"]);
  const { app } = await openConsole({ location: PATH });
  await app.waitFor("id:ui-components-page");
  expect(app.shows("id:uig-language >> text:English")).toBe(true);
  const before = lastLocation(app);
  // A production component's string.
  const examples = async (save: string) => {
    await find(app, "Button");
    expect(app.shows(`id:uig-demo-Button >> text:${save}`)).toBe(true);
    await app.clear("id:uig-filter");
  };
  // English: the page's own strings and a production component's string.
  await examples("Save");
  for (const [name, title, save] of [
    ["中文", "UI 组件", "保存"],
    ["繁體中文（台灣）", "UI 元件", "儲存"],
    ["Español", "Componentes de UI", "Guardar"],
    ["한국어", "UI 구성 요소", "저장"],
    ["Français", "Composants d'interface", "Enregistrer"],
    ["日本語", "UI コンポーネント", "保存"],
  ]) {
    await chooseLanguage(app, name);
    await app.waitFor(`text:${title}`);
    await examples(save);
  }
  // The same page, still: no navigation, and the choice is the console's saved language.
  expect(lastLocation(app)).toBe(before);
  expect(app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "quail-language").map((call) => (call.data as any)?.value).at(-1)).toBe("ja");
  await chooseLanguage(app, "English");
  await app.waitFor("text:UI components");
});

test("a saved language opens the gallery in it", async () => {
  const { app } = await openConsole({ location: PATH, kv: { "quail-language": "ja" } });
  await app.waitFor("text:UI コンポーネント");
});

test("a saved language with a region's own script opens the gallery in it, apart from the other", async () => {
  for (const [lang, title] of [["zh", "UI 组件"], ["zh-tw", "UI 元件"]]) {
    const { app } = await openConsole({ location: PATH, kv: { "quail-language": lang } });
    await app.waitFor(`text:${title}`);
  }
});

test("the controls work on local state, the overlays open and close, and nothing is asked of the console", async () => {
  const { app, calls } = await openConsole({ location: PATH });
  await app.waitFor("id:ui-components-page");
  await app.waitFor("id:uig-demo-ChatComposer");
  const loaded = calls.length;
  expect(requests(calls).filter((request) => !BOOT.has(request))).toEqual([]);
  expect(app.shows("id:uig-action.0.")).toBe(true);

  // A button, a switch, a field, a busy state and its reset.
  await find(app, "Button");
  await app.press("id:uig-button-danger");
  await app.waitFor("id:uig-action.1.Button-danger");
  // The demo shows text buttons and icon buttons apart, none with both: the icon button of a
  // variant is named for its tooltip and draws no label, and the selected example is a glyph.
  await app.press("id:uig-button-icon-danger");
  await app.waitFor("id:uig-action.2.Button-danger");
  expect(app.count("id:uig-button-selected")).toBe(1);
  // The outlined danger button sits beside the others, as a text and an icon button, and in every
  // size; its glyphs are red (their test ids name the tint).
  await app.press("id:uig-button-outlined-danger");
  await app.waitFor("id:uig-action.3.Button-outlined-danger");
  await app.press("id:uig-button-icon-outlined-danger");
  await app.waitFor("id:uig-action.4.Button-outlined-danger");
  expect(app.count("id:uig-button-icon-outlined-danger-glyph.danger")).toBe(1);
  for (const size of ["md", "sm", "xs", "xxs"]) {
    expect(app.count(`id:uig-button-outlined-danger-${size}`)).toBe(1);
    expect(app.count(`id:uig-button-outlined-danger-icon-${size}-glyph.danger`)).toBe(1);
  }
  expect(app.count("id:uig-button-outlined-danger-selected")).toBe(1);
  expect(app.count("label:Sample switch")).toBeGreaterThan(0);
  expect(app.texts()).not.toContain("Sample switch");
  expect(app.shows("id:uig-button-icon-busy-loading")).toBe(true);
  await find(app, "Toggle");
  expect(app.shows("text:On")).toBe(true);
  await app.press("id:uig-toggle");
  await app.waitFor("text:Off");
  await find(app, "TextField");
  await app.type("id:uig-textfield-name", "Quill");
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("Value: ") && text.includes("Quill")));
  await find(app, "ProgressBar");
  await app.press("id:uig-progress-more");
  await app.waitFor("text:50% done");

  // A dialog, a message and a notice: each opens and closes.
  await find(app, "Modal", "Dialogs");
  await app.press("id:uig-modal-open-md");
  await app.waitFor("id:uig-modal");
  await app.press("id:uig-modal-cancel");
  await app.waitFor("id:uig-modal", { state: "gone" });
  await find(app, "MessageDialog", "Dialogs");
  await app.press("id:uig-message-open-danger");
  await app.waitFor("id:uig-message");
  await app.press("id:dialog-action-cancel");
  await app.waitFor("id:uig-message", { state: "gone" });
  // The inline notice demos show the same sentence twice already; the notice stack adds one.
  await find(app, "NoticeHost");
  const NOTICE = "A sample warning notice from the gallery.";
  const shownNotices = () => app.texts().filter((text) => text === NOTICE).length;
  const inline = shownNotices();
  await app.press("id:uig-notice-warning");
  await app.waitUntil(() => shownNotices() === inline + 1);
  await app.press("id:uig-notice-clear");
  await app.waitUntil(() => shownNotices() === inline);
  await find(app, "DialogShell", "Dialogs");
  await app.press("id:uig-dialog-DialogShell");
  await app.waitFor("id:uig-dialogshell");
  await app.press("id:uig-dialogshell-done");
  await app.waitFor("id:uig-dialogshell", { state: "gone" });

  // What would send, save or approve in the console only notes the action here.
  await find(app, "ChatComposer");
  await app.type("id:uig-composer-default >> id:chat-composer-input", "hello from the gallery");
  await app.press("id:uig-composer-default >> id:chat-composer-send");
  // The note is in the head's test id (`uig-action.<count>.<action>`), whatever the count by now.
  await app.waitUntil(() => Array.from({ length: 60 }, (_, n) => n).some((n) => app.count(`id:uig-action.${n}.ChatComposer-send-hello-from-the-gallery`) > 0));

  expect(afterLoad(calls, loaded)).toEqual([]);
  expect(writes(calls)).toEqual([]);
  expect(lastLocation(app)).toBe(PATH);
});

// The floating notices (design/DESIGN.md §7, Notices): a status line each, not a banner. A view's
// border cannot be read back headless: the frame is checked through the classes it is built from.
const NOTICE_KINDS = [
  { type: "error", colour: "danger" },
  { type: "warning", colour: "warn" },
  { type: "info", colour: "blue" },
  { type: "success", colour: "ok" },
] as const;
/** The middle of a box's height, to the whole point (an odd mark on an even line sits half a point off). */
const middle = (box: { y: number; height: number }) => Math.floor(box.y + box.height / 2);

test("a notice is a status line: the square mark and the hairline in the type's colour, then only its message, on plain paper", async () => {
  const { app } = await openConsole({ location: `${PATH}?q=NoticeHost` });
  await app.waitFor("id:uig-notice-error");
  const rgba = (token: string) => `${(theme.cssVars.light as Record<string, string>)[token].toLowerCase()}ff`;
  const message = (type: string) => `A sample ${type} notice from the gallery.`;
  const before = app.texts();
  for (const { type } of NOTICE_KINDS) await app.press(`id:uig-notice-${type}`);
  await app.waitFor("id:notice-success");
  // Its message is all it says: no word names the type.
  expect(app.texts().slice(before.length)).toEqual(NOTICE_KINDS.map(({ type }) => message(type)));
  const host = app.layout("id:notice-host")!;
  for (const { type, colour } of NOTICE_KINDS) {
    const notice = `id:notice-host >> id:notice-${type}`;
    // The mark: a 7pt square, filled, in the type's colour.
    const mark = app.layout(`${notice} >> id:notice-mark`)!;
    expect([mark.width, mark.height]).toEqual([7, 7]);
    expect(app.viewStyle(`${notice} >> id:notice-mark`)?.backgroundColor?.toLowerCase()).toBe(rgba(colour));
    // The message: UI text in the ink.
    expect(app.spanStyle(`${notice} >> text:${message(type)}`)).toMatchObject({ color: rgba("foreground"), fontSize: 14 });
    // The frame: one hairline mixed from the colour. No tint on the paper, no shadow, no side bar.
    expect(NOTICE_TONES[type]).toEqual({ frame: `border-${colour}/45`, mark: `bg-${colour}` });
    expect(app.viewStyle(notice)?.backgroundColor?.toLowerCase()).toBe(rgba("paper"));
    // One line of the stack: as wide as the others, the mark centred on the message's line, 10pt before it.
    const line = app.layout(notice)!;
    expect([line.x, line.width]).toEqual([host.x, host.width]);
    expect(line.height).toBe(38);
    const text = app.layout(`${notice} >> id:notice-text`)!;
    expect(middle(mark)).toBe(middle(text));
    expect(text.x - (mark.x + mark.width)).toBe(10);
  }
  // At the bottom right of the window, 16pt in.
  expect([host.x + host.width, host.y + host.height]).toEqual([1280 - 16, 800 - 16]);

  // Its own plain X takes one notice away and leaves the others.
  const dismiss = "id:notice-host >> id:notice-info >> role:button[Dismiss]";
  expect(app.viewStyle(dismiss)?.backgroundColor ?? null).toBe(null);
  await app.press(dismiss);
  await app.waitFor("id:notice-info", { state: "gone" });
  expect(NOTICE_KINDS.map(({ type }) => app.count(`id:notice-${type}`))).toEqual([1, 1, 0, 1]);
});

test("a long notice wraps beside its mark, within 480pt; a network failure is said in plain words", async () => {
  const { app } = await openConsole({ location: `${PATH}?q=NoticeHost` });
  await app.waitFor("id:uig-notice-long");
  await app.press("id:uig-notice-long");
  await app.waitFor("id:notice-warning");
  expect(app.layout("id:notice-host")!.width).toBe(480);
  expect(app.layout("id:notice-warning")!.height).toBeGreaterThan(38);
  // The mark and the X stay centred on the message's first line.
  const top = app.layout("id:notice-warning >> id:notice-text")!.y;
  for (const part of ["id:notice-mark", "role:button[Dismiss]"]) expect(middle(app.layout(`id:notice-warning >> ${part}`)!)).toBe(top + 10);

  await app.press("id:uig-notice-network");
  await app.waitFor("id:notice-error >> text:Can't reach the server. Check the connection and try again.");
  // The browser's own message is the tooltip's.
  expect(app.texts()).not.toContain("Failed to fetch");
  await app.hover("id:notice-error >> id:notice-text");
  await app.waitUntil(() => app.texts().includes("Failed to fetch"));
});

test("on a phone the notices are under the top bar, the window's width less the gutter, the mark on the first line of text of any size", async () => {
  for (const [level, line] of [["2", 20], ["5", 30]] as const) {
    const { app } = await openConsole({ location: `${PATH}?q=NoticeHost`, width: 360, height: 760, kv: { "mistermorph.fontSize": level } });
    await app.waitFor("id:uig-notice-error");
    await app.press("id:uig-notice-error");
    await app.waitFor("id:notice-error");
    expect(app.layout("id:notice-host")).toMatchObject({ x: 12, y: CHROME_BAR_HEIGHT + 8, width: 336 });
    const mark = app.layout("id:notice-error >> id:notice-mark")!;
    const text = app.layout("id:notice-error >> id:notice-text")!;
    expect(middle(mark)).toBe(text.y + line / 2);
    expect(text.x).toBe(mark.x + mark.width + 10);
  }
});

test("on a phone the gallery is one column inside the window, and its dialogs open and close", async () => {
  const { app, calls } = await openConsole({ location: PATH, platform: "android" });
  await app.waitFor("id:ui-components-page");
  await app.waitFor("id:uig-demo-Button");
  expect(app.shows("id:mobile-bottom-nav")).toBe(false);
  const loaded = calls.length;
  await app.press("id:uig-index-overlays");
  await app.waitFor("id:uig-demo-Dialogs");
  await app.press("id:uig-modal-open-md");
  await app.waitFor("id:uig-modal");
  await app.press("id:uig-modal-cancel");
  await app.waitFor("id:uig-modal", { state: "gone" });
  await chooseLanguage(app, "中文");
  await app.waitFor("text:UI 组件");
  expect(afterLoad(calls, loaded)).toEqual([]);
});
