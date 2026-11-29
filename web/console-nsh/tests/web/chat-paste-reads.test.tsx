// FT205, in Chrome: the page's runtime reads a pasted file's bytes before it hands the paste to the
// field (`onPaste`). What the paste was made in, and its place among the pastes, are what they were at
// the ClipboardEvent itself: host.js `watchPastes` tells of it there, and the paste comes with that
// id. Here the reads wait for the test (fixtures/paste-page). Not the operating system's clipboard.
// Run: `node scripts/make-paste-fixtures.mjs`, then `nsh test --target web
// tests/web/chat-paste-reads.test.tsx` (scripts/test.sh does with the whole suite).
import { expect, open, test, type App } from "nsh/test";

const file = (name: string) => `tests/fixtures/paste/${name}`;
const PDF = "a:report.pdf|application/pdf|15";
const FIELD = "id:field";

function state(app: App, name: string): any {
  const line = app.texts().find((text) => text.startsWith(`${name}=`));
  return line === undefined ? undefined : JSON.parse(line.slice(name.length + 1));
}

async function openField() {
  const app = await open("../fixtures/paste-page/App.tsx", { width: 900, height: 600, locale: "en-US" });
  await app.waitFor(FIELD);
  return app;
}

async function told(app: App, count: number) {
  await app.waitUntil(() => state(app, "told")?.length === count);
}

test("a paste with files is told as it is made and comes with its id; text alone is not", async () => {
  const app = await openField();
  await app.paste(FIELD, { text: "words" });
  await app.paste(FIELD, { text: " and", files: [file("report.pdf"), file("red.png")] });
  await app.waitUntil(() => state(app, "attached")?.length === 2);
  expect(state(app, "attached")).toEqual([PDF, "a:red.png|image/png|78"]);
  expect([state(app, "told"), state(app, "came")]).toEqual([["1"], ["1"]]);
  await app.waitUntil(() => state(app, "field") === "words and");
  expect(state(app, "refusals")).toEqual([]);
});

test("pastes are attached as they were made, though the last one is read first; the text goes on being typed", async () => {
  const app = await openField();
  await app.press("id:hold");
  await app.paste(FIELD, { text: "a ", files: [file("report.pdf")] });
  await app.paste(FIELD, { files: [file("notes.txt")] });
  await app.paste(FIELD, { text: "b", files: [file("red.png")] });
  await told(app, 3);
  await app.waitUntil(() => state(app, "field") === "a b");
  await app.press("id:read-last");
  await app.press("id:read-last");
  await app.waitUntil(() => state(app, "came")?.length === 2);
  expect(state(app, "came")).toEqual(["3", "2"]);
  await app.type(FIELD, " c");
  expect(state(app, "attached")).toEqual([]);
  await app.press("id:read-first");
  await app.waitUntil(() => state(app, "attached")?.length === 3);
  expect(state(app, "attached").map((name: string) => name.split("|")[0])).toEqual(["a:report.pdf", "a:notes.txt", "a:red.png"]);
  expect(state(app, "field")).toBe("a b c");
});

for (const [what, press] of [
  ["draft", "id:next-draft"],
  ["agent", "id:next-agent"],
  ["page", "id:leave-page"],
] as const) {
  test(`a paste whose ${what} changed while its file was read attaches nothing, and says nothing; its text stays`, async () => {
    const app = await openField();
    await app.press("id:hold");
    await app.paste(FIELD, { text: "kept", files: [file("report.pdf")] });
    await told(app, 1);
    await app.press(press);
    await app.press("id:read-first");
    await app.waitUntil(() => state(app, "came")?.length === 1);
    expect(state(app, "came")).toEqual(["1"]);
    await app.wait(300);
    expect([state(app, "attached"), state(app, "refusals")]).toEqual([[], []]);
    expect(state(app, "field")).toBe("kept");
    // The next paste is the new draft's, or nothing where there is none.
    await app.paste(FIELD, { files: [file("notes.txt")] });
    await told(app, 2);
    await app.press("id:read-first");
    await app.waitUntil(() => state(app, "came")?.length === 2);
    if (what !== "page") await app.waitUntil(() => state(app, "attached")?.length === 1);
    else await app.wait(300);
    expect(state(app, "attached")).toEqual(what === "page" ? [] : [`${what === "agent" ? "b" : "a"}:notes.txt|text/plain|12`]);
    expect(state(app, "refusals")).toEqual([]);
  });
}

test("a file still read for an earlier draft holds up none of the next draft's", async () => {
  const app = await openField();
  await app.press("id:hold");
  await app.paste(FIELD, { files: [file("report.pdf")] });
  await told(app, 1);
  await app.press("id:next-draft");
  await app.paste(FIELD, { files: [file("red.png")] });
  await told(app, 2);
  await app.press("id:read-last");
  await app.waitUntil(() => state(app, "attached")?.length === 1);
  await app.press("id:read-first");
  await app.waitUntil(() => state(app, "came")?.length === 2);
  await app.wait(200);
  expect(state(app, "attached")).toEqual(["a:red.png|image/png|78"]);
});

test("a file that cannot be read ends its paste: the one after it is attached", async () => {
  const app = await openField();
  await app.press("id:hold");
  await app.paste(FIELD, { files: [file("report.pdf")] });
  await app.paste(FIELD, { files: [file("red.png")] });
  await told(app, 2);
  await app.press("id:read-last");
  await app.waitUntil(() => state(app, "came")?.length === 1);
  await app.wait(100);
  expect(state(app, "attached")).toEqual([]);
  await app.press("id:fail-first");
  await app.waitUntil(() => state(app, "attached")?.length === 1);
  expect(state(app, "attached")).toEqual(["a:red.png|image/png|78"]);
  expect(state(app, "came")).toEqual(["2"]);
});
