// The composer's mode (lib/stores/composerModeStore.js): Text unless Voice was chosen, kept on this
// device under its own key, and read back as the app starts.
import { expect, test } from "nsh/test";
import { COMPOSER_MODE_STORAGE_KEY, normalizeComposerMode } from "../lib/stores/composerModeStore.js";
import { openConsole } from "./harness";

test("the mode is Text unless it is Voice: a missing or unknown value reads as Text", () => {
  expect(COMPOSER_MODE_STORAGE_KEY).toBe("mistermorph.composerMode");
  for (const [raw, mode] of [
    [undefined, "text"],
    [null, "text"],
    ["", "text"],
    ["text", "text"],
    ["voice", "voice"],
    [" Voice ", "voice"],
    ["VOICE", "voice"],
    ["speech", "text"],
    ["solo", "text"],
    [1, "text"],
    [{}, "text"],
  ] as const) {
    expect(normalizeComposerMode(raw)).toBe(mode);
  }
});

const kvSets = (app: { host: { calls(): { name: string; data: unknown }[] } }) =>
  app.host
    .calls()
    .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === COMPOSER_MODE_STORAGE_KEY)
    .map((call) => (call.data as any)?.value);

for (const [name, kv, shown] of [
  ["nothing saved", {}, "Text"],
  ["Voice saved", { [COMPOSER_MODE_STORAGE_KEY]: "voice" }, "Voice"],
  ["an unknown value saved", { [COMPOSER_MODE_STORAGE_KEY]: "walkie-talkie" }, "Text"],
] as const) {
  test(`the app starts with the saved mode: ${name} shows ${shown}, and reading it writes nothing`, async () => {
    const { app } = await openConsole({ location: "/e/default/settings/general", kv });
    await app.waitFor("id:settings-composer-mode-name");
    expect(app.shows(`id:settings-composer-mode-row >> text:/^${shown}$/`)).toBe(true);
    expect(kvSets(app)).toEqual([]);
  });
}

test("choosing a mode saves it under the mode's key, and nothing else of the device's", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/general" });
  await app.waitFor("id:settings-composer-mode-row");
  await app.press("id:settings-composer-mode-row");
  await app.waitFor("id:settings-composer-mode-option-voice");
  await app.press("id:settings-composer-mode-option-voice");
  await app.waitUntil(() => kvSets(app).length === 1);
  expect(kvSets(app)).toEqual(["voice"]);
  await app.press("id:settings-composer-mode-option-text");
  await app.waitUntil(() => kvSets(app).length === 2);
  expect(kvSets(app)).toEqual(["voice", "text"]);
  // The chat's mode is another setting.
  expect(app.host.calls().some((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.chatMode")).toBe(false);
});
