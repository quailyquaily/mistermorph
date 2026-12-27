// Credits' co-contributors: the row on Credits, the wall on its own address with its orders, a
// person in the panel at the right (wide windows) or as a level of the page (phones), and the
// addresses that name nothing.
import { expect, test } from "nsh/test";
import { MOBILE_LOCATION_KEY, openConsole } from "./harness";
import { CO_SORT_STORAGE_KEY, contributorProfileImageURL, idDiffers, normalizeCoContributors, sortCoContributors } from "../components/settings/CoContributors";

const SHA_A = "1707f05c83911431fa8b621681ca7a5485268b23";
const SHA_B = "3a50a38c784dad10e8558ff1170c457daacbe856";
const SHA_C = "799dfcd62a4aa748489f2b84da7444ae71bba409";
const commit = (sha: string) => ({ sha, url: `https://github.com/quailyquaily/mistermorph/commit/${sha}` });
const request = (id: string, summary: string, accepted_at: string, extra: Record<string, unknown> = {}) => ({
  id,
  summary,
  scope: "Desktop",
  accepted_at,
  attribution: "maintainer_verified",
  first_implementation: null,
  follow_ups: [],
  ...extra,
});

const PEOPLE = [
  { id: "zed", name: "Zed", link: "https://example.org/zed", requests: [request("z1", "Zed's only request.", "2026-01-05")] },
  {
    id: "ada",
    name: "Ada",
    link: "",
    requests: [
      request("proxy", "Set a proxy.", "2026-03-01", { first_implementation: commit(SHA_A) }),
      request("paste", "Paste an image.", "2026-06-01", { scope: "Web", first_implementation: commit(SHA_B), follow_ups: [commit(SHA_C)] }),
      request("drop", "Drop files.", "2026-09-01"),
    ],
  },
  { id: "mia", name: "Mia", link: "", requests: [request("m1", "Mia's first.", "2026-02-01"), request("m2", "Mia's second.", "2026-04-01")] },
];

const ABSENT = Symbol("absent");
const credits = (co_contributors: unknown = PEOPLE) => ({
  "GET /settings/credits": {
    body: { contributors: [{ id: "c1", name: "Grace Hopper", link: "https://example.org/grace" }], open_source: [], ...(co_contributors === ABSENT ? {} : { co_contributors }) },
  },
});
const wide = { width: 1280, height: 800 };
const order = (texts: string[], names: string[]) => names.map((name) => texts.indexOf(name));
const rising = (list: number[]) => list.every((at, index) => at >= 0 && (index === 0 || at > list[index - 1]));

test("the wall's orders: most requests, name, oldest and newest first; ties in name order", () => {
  const people = normalizeCoContributors([...PEOPLE, { id: "bob", name: "Bob", requests: [request("b1", "Bob's.", "2026-01-05")] }]);
  const ids = (sort: Parameters<typeof sortCoContributors>[1]) => sortCoContributors(people, sort).map((person) => person.id);
  expect(ids("requests")).toEqual(["ada", "mia", "bob", "zed"]);
  expect(ids("name")).toEqual(["ada", "bob", "mia", "zed"]);
  expect(ids("oldest")).toEqual(["bob", "zed", "mia", "ada"]);
  expect(ids("newest")).toEqual(["ada", "mia", "bob", "zed"]);
  // What an older server sends, and entries the page cannot show.
  expect(normalizeCoContributors(undefined)).toEqual([]);
  expect(normalizeCoContributors([{ id: "x", name: "No requests", requests: [] }, { name: "No id", requests: [request("r", "s", "")] }])).toEqual([]);
});

test("Credits has a row to the wall; the wall lists everyone by request count and remembers another order", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/credits", ...wide, api: credits() });
  await app.waitFor("id:settings-credits-co-open");
  // The people are on the wall's page, not on Credits.
  expect(app.count("id:co-contributor-ada")).toBe(0);
  await app.press("id:settings-credits-co-open");
  await app.waitFor("id:settings-credits-co-wall");
  expect(app.count("id:settings-credits")).toBe(0);
  expect(rising(order(app.texts(), ["Ada", "Mia", "Zed"]))).toBe(true);
  expect(app.texts()).toContain("3 requests");
  expect(app.texts()).toContain("1 request");

  await app.press("id:settings-credits-co-sort");
  await app.press("role:menuitemcheckbox[Oldest first]");
  await app.waitUntil(() => rising(order(app.texts(), ["Zed", "Mia", "Ada"])));

  await app.press("id:settings-credits-co-back");
  await app.waitFor("id:settings-credits");
  expect(app.count("id:settings-credits-co-wall")).toBe(0);
});

test("the wall opens in the order chosen before", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/credits/co-contributors", ...wide, api: credits(), kv: { [CO_SORT_STORAGE_KEY]: "oldest" } });
  await app.waitFor("id:co-contributor-ada");
  expect(rising(order(app.texts(), ["Zed", "Mia", "Ada"]))).toBe(true);
});

test("a tile opens the person at the right: requests newest first, each with the commit that first built it", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/credits/co-contributors", ...wide, api: credits() });
  await app.waitFor("id:co-contributor-ada");
  expect(app.count("id:co-contributor-panel")).toBe(0);
  await app.press("id:co-contributor-ada");
  await app.waitFor("id:co-contributor-panel");
  // The wall stays beside the panel.
  expect(app.shows("id:co-contributor-zed")).toBe(true);
  const texts = app.texts();
  expect(rising(order(texts, ["Drop files.", "Paste an image.", "Set a proxy."]))).toBe(true);
  // Each request is its sentence and the commit that first built it; none while that is not verified.
  expect(texts).toContain("1707f05");
  expect(texts).toContain("3a50a38");
  expect(texts).not.toContain("799dfcd");
  expect(texts).not.toContain("Desktop");
  expect(app.count("label:/^Open commit/")).toBe(2);
  await app.press("label:Open commit: 3a50a38");
  expect(app.openedUrls()).toContain(commit(SHA_B).url);
  // Ada gave no link; Zed did.
  expect(app.count("id:co-contributor-link")).toBe(0);

  await app.press("id:co-contributor-zed");
  await app.waitFor("Zed's only request.");
  await app.waitFor("Drop files.", { state: "gone" });
  await app.press("id:co-contributor-link");
  expect(app.openedUrls()).toContain("https://example.org/zed");

  await app.press("id:co-contributor-close");
  await app.waitFor("id:co-contributor-panel", { state: "gone" });
  expect(app.shows("id:co-contributor-zed")).toBe(true);
});

test("a person's address opens the wall with the panel; one that names no one opens the wall alone", async () => {
  const named = await openConsole({ location: "/e/default/settings/credits/co-contributors/mia", ...wide, api: credits() });
  await named.app.waitFor("id:co-contributor-panel");
  await named.app.waitFor("Mia's second.");

  const unknown = await openConsole({ location: "/e/default/settings/credits/co-contributors/nobody", ...wide, api: credits() });
  await unknown.app.waitFor("id:co-contributor-ada");
  expect(unknown.app.count("id:co-contributor-panel")).toBe(0);

  const otherPage = await openConsole({ location: "/e/default/settings/credits/elsewhere", ...wide, api: credits() });
  await otherPage.app.waitFor("id:settings-credits");
  expect(otherPage.app.count("id:settings-credits-co-wall")).toBe(0);
});

test("no co-contributors (or a server from before them): Credits has no row", async () => {
  for (const value of [ABSENT, []]) {
    const { app } = await openConsole({ location: "/e/default/settings/credits", ...wide, api: credits(value) });
    await app.waitFor("Grace Hopper");
    expect(app.count("id:settings-credits-co-open")).toBe(0);
  }
});

test("a phone: Credits, the wall and a person are levels of the page; Back goes up one at a time", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/settings/credits", api: credits() });
  const location = () => String(app.storage()[MOBILE_LOCATION_KEY] || "");
  await app.waitFor("id:settings-credits-co-open");
  await app.press("id:settings-credits-co-open");
  await app.waitFor("id:settings-co-wall-pane");
  await app.waitFor("id:settings-credits", { state: "gone" });
  await app.waitFor("id:co-contributor-ada");
  // The bar names the page; the wall's card has no head of its own there.
  expect(app.count("id:settings-credits-co-back")).toBe(0);

  await app.press("id:co-contributor-ada");
  await app.waitFor("id:settings-co-person-pane");
  await app.waitFor("Set a proxy.");
  await app.waitUntil(() => location() === "/e/default/settings/credits/co-contributors/ada");
  await app.waitFor("id:settings-co-wall-pane", { state: "gone" });
  expect(app.count("id:co-contributor-close")).toBe(0);

  await app.back();
  await app.waitFor("id:co-contributor-ada");
  await app.waitUntil(() => location() === "/e/default/settings/credits/co-contributors");
  await app.press("id:settings-co-wall-pane-back");
  await app.waitFor("id:settings-credits");
  await app.waitUntil(() => location() === "/e/default/settings/credits");
});

test("a phone opened on a person's address loads the people itself", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/settings/credits/co-contributors/mia", api: credits() });
  await app.waitFor("id:settings-co-person-pane");
  await app.waitFor("Mia's second.");
  await app.back();
  await app.waitFor("id:co-contributor-mia");
});

// Someone whose id is not their name: the id is told on their page, quiet and mono, under the name.
const KAI = { id: "kai-n", name: "Kai Nakamura", link: "https://example.org/kai", requests: [request("k1", "Kai's request.", "2026-05-01")] };
const withKai = () => credits([...PEOPLE, KAI]);

test("a person's page tells their id when it is not their name (wide panel), and never prints it twice", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/credits/co-contributors", ...wide, api: withKai() });
  await app.waitFor("id:co-contributor-kai-n");
  // The wall's tiles carry no id.
  expect(app.count("id:co-contributor-person-id")).toBe(0);
  expect(app.count("id:co-contributor-kai-n >> text:kai-n")).toBe(0);
  await app.press("id:co-contributor-kai-n");
  await app.waitFor("id:co-contributor-panel");
  await app.waitFor("id:co-contributor-person-id");
  expect(app.count("id:co-contributor-detail >> text:Kai Nakamura")).toBe(1);
  expect(app.count("id:co-contributor-detail >> text:kai-n")).toBe(1);
  // The header keeps its buttons beside the name and id.
  expect(app.shows("id:co-contributor-link")).toBe(true);
  expect(app.shows("id:co-contributor-close")).toBe(true);

  // Ada's id is her name, case aside (the shipped credits' ids are the names): not printed twice.
  await app.press("id:co-contributor-ada");
  await app.waitFor("Drop files.");
  await app.waitFor("id:co-contributor-person-id", { state: "gone" });
  expect(app.count("id:co-contributor-detail >> text:/^ada$/")).toBe(0);
});

test("a phone: a person's page tells their id when it is not their name, and not when it is", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/settings/credits/co-contributors/kai-n", api: withKai() });
  await app.waitFor("id:settings-co-person-pane");
  await app.waitFor("Kai's request.");
  await app.waitFor("id:co-contributor-person-id");
  expect(app.shows("id:co-contributor-person-id")).toBe(true);
  expect(app.count("id:co-contributor-detail >> text:kai-n")).toBe(1);
  expect(app.shows("id:co-contributor-link")).toBe(true);

  const same = await openConsole({ platform: "android", location: "/e/default/settings/credits/co-contributors/mia", api: withKai() });
  await same.app.waitFor("Mia's second.");
  expect(same.app.count("id:co-contributor-person-id")).toBe(0);
});

test("an id is told only when it is not the name, case and outer spaces aside", () => {
  expect(idDiffers({ id: "kai-n", name: "Kai Nakamura" })).toBe(true);
  expect(idDiffers({ id: "Lyric", name: "Lyric" })).toBe(false);
  expect(idDiffers({ id: "ada", name: "Ada" })).toBe(false);
  expect(idDiffers({ id: " Mia ", name: "mia" })).toBe(false);
  expect(idDiffers({ id: "", name: "Zed" })).toBe(false);
});

test("profile image URL prefers explicit https image and never borrows a GitHub repo owner's portrait", () => {
  expect(contributorProfileImageURL({ id: "ada", link: "https://github.com/ada" }, {})).toBe("https://github.com/ada.png?size=160");
  expect(contributorProfileImageURL({ id: "alma", link: "https://github.com/yetone/alma" }, {})).toBe("");
  expect(
    contributorProfileImageURL(
      { id: "alma", link: "https://github.com/yetone/alma", image: "https://example.org/alma.png" },
      {},
    ),
  ).toBe("https://example.org/alma.png");
  expect(
    contributorProfileImageURL(
      { id: "alma", link: "https://github.com/yetone/alma", image: "https://example.org/alma.png" },
      { alma: true },
    ),
  ).toBe("");
  const [normalized] = normalizeCoContributors([
    { id: "alma", name: "Alma", link: "https://github.com/yetone/alma", image: " https://example.org/alma.png ", requests: [request("r1", "Req.", "2026-12-27")] },
  ]);
  expect(normalized?.image).toBe("https://example.org/alma.png");
});
