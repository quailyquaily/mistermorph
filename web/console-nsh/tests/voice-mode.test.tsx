// The voice mode (components/frame/VoiceMode.tsx): the layer a voice conversation puts over the
// window, and how loud a clip is as it plays (components/chat/clipLevels.ts), which moves it.
import { expect, open, test, type App } from "nsh/test";
import { clipLevels } from "../components/chat/clipLevels";
import { createRidgelines, ridgeHeight, ridgeStrength } from "../components/frame/VoiceVisuals";
import { wav } from "./wavClip";

const USER = "voice-mode-user-words";
const AGENT = "voice-mode-agent-words";
// A visual is drawn again every frame, so each step waits its longest for the app to be quiet.
const SLOW_MS = 90_000;

/** The buttons in what `selector` names, by their labels. */
function buttons(app: App, selector: string) {
  type Node = { role?: string | null; label?: string | null; children?: Node[] | null };
  const all = (node: Node | null): string[] => (node ? [...(node.role === "button" ? [node.label ?? ""] : []), ...(node.children ?? []).flatMap(all)] : []);
  return all(app.accessibility(selector) as Node | null);
}

test("a clip's loudness is read from its samples, step by step", () => {
  // 100 ms of silence, 100 ms at half scale, 50 ms at full scale (negative), at 1 kHz.
  const samples = [...Array(100).fill(0), ...Array(100).fill(16384), ...Array(50).fill(-32768)];
  const { levels, stepMs } = clipLevels(wav(samples, 1000), 100);
  expect(stepMs).toBe(100);
  expect(levels).toEqual([0, 0.5, 1]);
  // A streamed file's data runs to the file's end.
  expect(clipLevels(wav(samples, 1000, true), 100).levels).toEqual([0, 0.5, 1]);
});

test("what is not a 16-bit WAV has no levels", () => {
  expect(clipLevels("").levels).toEqual([]);
  expect(clipLevels("AAAA").levels).toEqual([]);
  expect(clipLevels(Buffer.from("ID3 not a wave file, but long enough to hold a header of one").toString("base64")).levels).toEqual([]);
});

test("the voice mode lies over the window, says what the conversation does, and takes the end and no other press", async () => {
  const app = await open("./fixtures/voice-mode-app.tsx", { width: 900, height: 700, locale: "en-US", platform: "linux" } as any);
  await app.waitFor("id:voice-mode");
  await app.waitFor("id:voice-mode-field");
  // What it does now stands as a kicker: capitals, without the sentence's dots, brackets or a mark.
  await app.waitFor("LISTENING");
  expect(app.texts().some((text) => text.includes("["))).toBe(false);
  for (const status of ["HEARING YOU", "SENDING WHAT YOU SAID", "THINKING", "SPEAKING"]) {
    await app.press("id:next");
    await app.waitFor(status);
    expect(app.texts().some((text) => text.startsWith("Tap to"))).toBe(false);
  }
  // The cross is all there is to press: the drawing takes none.
  expect(buttons(app, "id:voice-mode")).toEqual(["End voice conversation"]);
  await app.press("id:voice-mode-end");
  await app.waitFor("heard=end");
  expect(app.count("id:voice-mode")).toBe(0);
}, SLOW_MS);

test("both sides' last words stay: the person's at the right, the agent's at the left, old ones dimmed, new ones fading in", async () => {
  const app = await open("./fixtures/voice-mode-app.tsx", { width: 390, height: 844, locale: "en-US", platform: "android", clock: {} } as any);
  await app.waitFor("id:voice-mode");
  /** How `side` says `text`: "full", "faded" (old) or "leaving"; "" when it does not say it. */
  const says = (side: string, text: string) =>
    ["full", "faded", "leaving"].filter((look) => app.count(`id:${side}${look === "leaving" ? "-leaving" : ""} >> text:${text}`) === 1 && app.count(`id:${side}.${look}`) === 1).join(",");

  await app.press("id:to-thinking");
  expect([says(USER, "What is on today?"), says(AGENT, "It is ten past nine.")]).toEqual(["full", ""]);
  await app.press("id:to-speaking");
  expect([says(USER, "What is on today?"), says(AGENT, "It is ten past nine.")]).toEqual(["full", "full"]);
  // A reply that is written on does not fade.
  await app.press("id:grow");
  expect([says(AGENT, "It is ten past nine. And on."), says(AGENT, "It is ten past nine.")]).toEqual(["full", ""]);

  // The next turn: nothing is blanked, and the person's old words are never shown as new.
  const reply = "It is ten past nine. And on.";
  await app.press("id:to-listening");
  expect([says(USER, "What is on today?"), says(AGENT, reply)]).toEqual(["full", "full"]);
  for (const state of ["hearing", "transcribing"]) {
    await app.press(`id:to-${state}`);
    expect([says(USER, "What is on today?"), says(AGENT, reply)]).toEqual(["faded", "full"]);
  }
  // Nothing was understood: they are the last words again.
  await app.press("id:to-listening");
  expect(says(USER, "What is on today?")).toBe("full");

  // Understood: the new words take the old ones' place, and the reply before is old until there is another.
  await app.press("id:to-thinking");
  await app.clock!.runFor(400);
  expect([says(USER, "yes"), says(USER, "What is on today?"), says(AGENT, reply)]).toEqual(["full", "", "faded"]);
  // While the new words come, the old ones go out in the same place.
  await app.press("id:hold-words");
  await app.press("id:to-speaking");
  expect([says(AGENT, "Done."), says(AGENT, reply)]).toEqual(["full", "leaving"]);
  // It goes by the turn: the same word again fades too.
  await app.press("id:to-thinking");
  expect(says(USER, "yes")).toBe("full,leaving");
}, SLOW_MS);

test("the ridgelines move up for the person and down for the agent, and turn round without a jump", () => {
  const ridgelines = createRidgelines();
  const seen = () => new Map(ridgelines.lines().map((line) => [line, [line.step, ridgeHeight(line), ridgeStrength(line)]]));
  // Up at full speed, turning round, down, and up again, a sixtieth of a second at a time.
  const speeds = [...Array(150).fill(1), ...Array.from({ length: 30 }, (_, i) => 1 - i / 15), ...Array(150).fill(-1), ...Array.from({ length: 30 }, (_, i) => -1 + i / 15), ...Array(150).fill(1)];
  let before = seen();
  for (const speed of speeds) {
    ridgelines.move((speed * 16.7) / 160, () => 1);
    const now = seen();
    for (const [line, at] of now) {
      const last = before.get(line);
      // A line that is new is not seen yet; the others go on from where they were.
      if (last) at.forEach((value, i) => expect(Math.abs(value - last[i])).toBeLessThan(0.21));
      else expect(at[2]).toBeLessThan(0.14);
    }
    // One that went was not seen any more.
    for (const [line, last] of before) if (!now.has(line)) expect(last[2]).toBeLessThan(0.14);
    const steps = ridgelines.lines().map((line) => line.step);
    steps.slice(1).forEach((step, i) => expect(Math.abs(steps[i] - step - 1)).toBeLessThan(1e-6));
    before = now;
  }
  // Born at the front on the way up, at the back on the way down; there they show within a step.
  const up = createRidgelines();
  up.move(1.5, () => 1);
  expect(up.lines().filter((line) => line.high > 0).map((line) => [line.step, line.fromBack])).toEqual([[0.5, false]]);
  const down = createRidgelines();
  down.move(-1.9, () => 1);
  const first = down.lines()[0];
  expect([first.fromBack, first.step > 9]).toEqual([true, true]);
  down.move(-1, () => 1);
  expect(ridgeStrength(first)).toBe(1);
});

test("the visual is the one this device chose: the vector scope unless another was chosen", async () => {
  const app = await open("./fixtures/voice-mode-app.tsx", { width: 900, height: 700, locale: "en-US", platform: "linux" } as any);
  await app.waitFor("id:voice-mode-field");
  await app.waitFor("id:voice-mode-visual.vector");
  // Each one takes the conversation through its states.
  for (const visual of ["oscilloscope", "ridgelines", "vector"]) {
    await app.press("id:visual");
    await app.waitFor(`visual=${visual}`);
    await app.waitFor(`id:voice-mode-visual.${visual}`);
    expect(app.count("id:voice-mode-visual.vector") + app.count("id:voice-mode-visual.oscilloscope") + app.count("id:voice-mode-visual.ridgelines")).toBe(1);
    for (const status of ["HEARING YOU", "SENDING WHAT YOU SAID", "THINKING", "SPEAKING"]) {
      await app.press("id:next");
      await app.waitFor(status);
    }
    // Off, and on again: listening.
    await app.press("id:next");
    await app.press("id:next");
    await app.waitFor("LISTENING");
  }
}, SLOW_MS);
