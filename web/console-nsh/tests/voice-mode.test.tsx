// The voice mode (components/frame/VoiceMode.tsx): the layer a voice conversation puts over the
// window, and how loud a clip is as it plays (components/chat/clipLevels.ts), which moves it.
import { expect, open, test } from "nsh/test";
import { clipLevels } from "../components/chat/clipLevels";

/** A 16-bit mono WAV of `samples` at `rate`, in base64; `open` leaves its lengths unsaid, as a streamed file does. */
function wav(samples: number[], rate: number, open = false): string {
  const bytes = new Uint8Array(44 + samples.length * 2);
  const view = new DataView(bytes.buffer);
  const text = (at: number, value: string) => [...value].forEach((letter, i) => view.setUint8(at + i, letter.charCodeAt(0)));
  text(0, "RIFF");
  view.setUint32(4, open ? 0xffffffff : 36 + samples.length * 2, true);
  text(8, "WAVE");
  text(12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, rate, true);
  view.setUint32(28, rate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  text(36, "data");
  view.setUint32(40, open ? 0xffffffff : samples.length * 2, true);
  samples.forEach((sample, i) => view.setInt16(44 + i * 2, sample, true));
  return Buffer.from(bytes).toString("base64");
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

test("the voice mode lies over the window, says what the conversation does, and takes the press and the end", async () => {
  const app = await open("./fixtures/voice-mode-app.tsx", { width: 900, height: 700, locale: "en-US", platform: "linux" } as any);
  await app.waitFor("id:voice-mode");
  await app.waitFor("id:voice-mode-field");
  // What it does now stands as a kicker: capitals, without the sentence's dots, brackets or a mark.
  await app.waitFor("LISTENING");
  expect(app.texts().some((text) => text.includes("["))).toBe(false);
  expect(app.count("id:voice-mode-mark.listening")).toBe(1);

  await app.press("id:next");
  await app.waitFor("HEARING YOU");
  await app.waitFor("Tap to send");
  await app.press("id:voice-mode-mark.hearing");
  await app.waitFor("heard=interrupt");

  await app.press("id:next");
  await app.waitFor("THINKING");
  await app.waitFor("What is on today?");

  await app.press("id:next");
  await app.waitFor("SPEAKING");
  await app.waitFor("It is ten past nine.");
  await app.waitFor("label:End voice conversation");
  await app.press("id:voice-mode-end");
  await app.waitFor("heard=interrupt,end");
  expect(app.count("id:voice-mode")).toBe(0);
});

test("the mode goes out as a motion: the layer stays with what it said last until it is out; a conversation that starts meanwhile turns it back", async () => {
  const app = await open("./fixtures/voice-mode-app.tsx", { width: 900, height: 700, locale: "en-US", platform: "linux" } as any);
  await app.waitFor("id:voice-mode");
  // The fixture holds the layer on its way out until `release`.
  await app.press("id:hold");
  for (const status of ["HEARING YOU", "THINKING", "SPEAKING"]) {
    await app.press("id:next");
    await app.waitFor(status);
  }
  // Off: on its way out the page still reads as it did.
  await app.press("id:next");
  await app.waitFor("held=yes");
  expect(app.count("id:voice-mode")).toBe(0);
  expect(app.count("id:voice-mode-leaving")).toBe(1);
  expect(app.count("id:voice-mode-mark.speaking")).toBe(1);
  expect(app.count("id:voice-mode-leaving >> text:SPEAKING")).toBe(1);
  expect(app.count("id:voice-mode-leaving >> text:It is ten past nine.")).toBe(1);
  // Out: the layer is gone.
  await app.press("id:release");
  await app.waitFor("held=no");
  expect(app.count("id:voice-mode") + app.count("id:voice-mode-leaving")).toBe(0);
  expect(app.count("text:SPEAKING")).toBe(0);

  // In again, out, and in again before it is out: the same layer turns back, and nothing takes it away.
  await app.press("id:next");
  await app.waitFor("LISTENING");
  for (let i = 0; i < 4; i += 1) await app.press("id:next");
  await app.waitFor("held=yes");
  expect(app.count("id:voice-mode-leaving")).toBe(1);
  await app.press("id:next");
  await app.waitFor("held=no");
  await app.waitFor("LISTENING");
  expect(app.count("id:voice-mode")).toBe(1);
  expect(app.count("id:voice-mode-leaving")).toBe(0);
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
    for (const status of ["HEARING YOU", "THINKING", "SPEAKING"]) {
      await app.press("id:next");
      await app.waitFor(status);
    }
    // Off, and on again: listening.
    await app.press("id:next");
    await app.press("id:next");
    await app.waitFor("LISTENING");
  }
});

test("with reduced motion every visual is drawn still", async () => {
  const app = await open("./fixtures/voice-mode-app.tsx", { width: 390, height: 844, locale: "en-US", platform: "android", reduceMotion: true } as any);
  await app.waitFor("id:voice-mode-field");
  for (const visual of ["vector", "oscilloscope", "ridgelines"]) {
    await app.waitFor(`id:voice-mode-visual.${visual}`);
    await app.press("id:next");
    await app.press("id:next");
    await app.waitFor("THINKING");
    await app.press("id:next");
    await app.press("id:next");
    // Off: the layer is gone at once, with no motion out.
    expect(app.count("id:voice-mode") + app.count("id:voice-mode-leaving")).toBe(0);
    await app.press("id:next");
    await app.waitFor("LISTENING");
    await app.press("id:visual");
  }
});
