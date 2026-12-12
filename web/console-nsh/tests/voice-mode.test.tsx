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
  await app.waitFor("MORPH");
  // The label stands in brackets and capitals, without the sentence's dots.
  await app.waitFor("[LISTENING]");
  expect(app.count("id:voice-mode-mark.listening")).toBe(1);

  await app.press("id:next");
  await app.waitFor("[HEARING YOU]");
  await app.waitFor("Tap to send");
  await app.press("id:voice-mode-mark.hearing");
  await app.waitFor("heard=interrupt");

  await app.press("id:next");
  await app.waitFor("[THINKING]");
  await app.waitFor("What is on today?");

  await app.press("id:next");
  await app.waitFor("[SPEAKING]");
  await app.waitFor("It is ten past nine.");
  await app.waitFor("label:End voice conversation");
  await app.press("id:voice-mode-end");
  await app.waitFor("heard=interrupt,end");
  expect(app.count("id:voice-mode")).toBe(0);
});

test("with reduced motion the field is drawn still", async () => {
  const app = await open("./fixtures/voice-mode-app.tsx", { width: 390, height: 844, locale: "en-US", platform: "android", reduceMotion: true } as any);
  await app.waitFor("id:voice-mode-field");
  await app.press("id:next");
  await app.press("id:next");
  await app.waitFor("[THINKING]");
});
