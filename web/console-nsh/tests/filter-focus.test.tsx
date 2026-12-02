// A list or dialog that opens with a filter: on desktop windows the filter takes the focus, so
// typing filters at once; with the phone's popups (lib/layout.ts `mobilePopups`: a phone upright or
// on its side, a narrow window) it does not, so the software keyboard comes up only once the
// filter is pressed (lib/layout.ts `filtersTakeFocus`). Three kinds: a PickerList with its default,
// the setup picker dialog and the Markdown editor's mention dialog. Entry:
// tests/fixtures/filter-focus-app.tsx.
//
// Headless runs draw no keyboard: the filter has the focus when a key typed lands in it.
import type { App, Platform } from "nsh/test";
import { expect, open, test } from "nsh/test";

async function openFixture(platform: Platform, width: number, height = 800) {
  const app = await open("./fixtures/filter-focus-app.tsx", { width, height, locale: "en-US", platform });
  await app.waitFor("id:elsewhere");
  return app;
}

/** Whether the filter has the focus (the keyboard would be up): a key typed lands in it. */
async function focused(app: App, filter: string) {
  const before = app.value(filter) ?? "";
  await app.keyboard.press("x");
  const after = app.value(filter) ?? "";
  if (after === before) return false;
  await app.keyboard.press("backspace");
  await app.waitUntil(() => (app.value(filter) ?? "") === before);
  return true;
}

const KINDS = [
  { name: "a picker list", open: "id:open-list", shown: "id:list-filter", filter: "id:list-filter" },
  { name: "the setup picker dialog", open: "id:open-setup", shown: "id:setup-picker", filter: "id:setup-picker-filter" },
  { name: "the mention dialog", open: "id:mention", shown: "id:mention-dialog", filter: "id:mention-filter" },
];

const WHERE: { where: string; platform: Platform; width: number; height?: number; focus: boolean }[] = [
  { where: "on a phone", platform: "android", width: 390, height: 844, focus: false },
  { where: "on a phone on its side", platform: "android", width: 900, height: 400, focus: false },
  { where: "on a narrow desktop window", platform: "linux", width: 600, focus: false },
  { where: "on a desktop window", platform: "linux", width: 1280, focus: true },
];

for (const { where, platform, width, height, focus } of WHERE) {
  for (const kind of KINDS) {
    test(`${where}, ${kind.name} ${focus ? "focuses" : "leaves unfocused"} its filter as it opens`, async () => {
      const app = await openFixture(platform, width, height);
      await app.press(kind.open);
      await app.waitFor(kind.shown);
      await app.waitFor(kind.filter);
      await app.wait(400);
      expect([kind.name, await focused(app, kind.filter)]).toEqual([kind.name, focus]);
      if (!focus) {
        // Typed into (a tap first: headless runs have no tap on a field alone), the filter has the
        // focus and filters.
        await app.type(kind.filter, "2");
        expect([kind.name, app.value(kind.filter)]).toEqual([kind.name, "2"]);
        expect([kind.name, await focused(app, kind.filter)]).toEqual([kind.name, true]);
      }
      app.dispose();
    });
  }
}
