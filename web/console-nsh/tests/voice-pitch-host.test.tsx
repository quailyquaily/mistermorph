// The browser host's pitch detector (host.js `detectPitch`): what it tells of a voice while a
// recording with `pitch: true` runs (feature "voicePitch").
import { expect, test } from "nsh/test";
import { detectPitch } from "../host.js";

const RATE = 48000;
const SIZE = 2048;

/** A window of a voice-like tone: the fundamental and two quieter harmonics, from a phase of its own. */
function tone(hz: number, rate = RATE, size = SIZE, gain = 0.3, phase = 0.7) {
  const out = new Float32Array(size);
  for (let i = 0; i < size; i += 1) {
    const at = (2 * Math.PI * hz * i) / rate + phase;
    out[i] = gain * (Math.sin(at) + 0.5 * Math.sin(2 * at) + 0.25 * Math.sin(3 * at));
  }
  return out;
}

// One test a tone: the test runner gives one call into the script two seconds, and a detection
// is slow in it (not in a browser).
for (const hz of [82.4, 110, 147, 196, 220, 261.6, 330, 440, 587, 740]) {
  test(`the pitch of a voiced window is its fundamental: ${hz} Hz`, () => {
    const heard = detectPitch(tone(hz), RATE);
    expect({ hz, near: Math.abs(heard - hz) / hz < 0.01, heard: Math.round(heard) }).toEqual({ hz, near: true, heard: Math.round(hz) });
  });
}

test("the same at the other rate a browser records at", () => {
  expect(Math.round(detectPitch(tone(196, 44100), 44100))).toBe(196);
});

test("a tone whose second harmonic is the loudest is heard at its fundamental, not an octave up", () => {
  const bright = new Float32Array(SIZE);
  for (let i = 0; i < SIZE; i += 1) {
    const at = (2 * Math.PI * 150 * i) / RATE;
    bright[i] = 0.15 * Math.sin(at) + 0.3 * Math.sin(2 * at);
  }
  expect(Math.round(detectPitch(bright, RATE))).toBe(150);
});

test("silence, a whisper below the gate and a window too short have no pitch", () => {
  expect(detectPitch(new Float32Array(SIZE), RATE)).toBe(0);
  expect(detectPitch(tone(196, RATE, SIZE, 0.002), RATE)).toBe(0);
  expect(detectPitch(tone(196, RATE, 32), RATE)).toBe(0);
  expect(detectPitch(tone(196), 0)).toBe(0);
});

test("noise has no pitch", () => {
  let seed = 12345;
  const noise = Float32Array.from({ length: SIZE }, () => {
    seed = (seed * 1103515245 + 12345) & 0x7fffffff;
    return (seed / 0x7fffffff - 0.5) * 0.6;
  });
  expect(detectPitch(noise, RATE)).toBe(0);
});

test("below what a voice does, nothing is made up", () => {
  expect(detectPitch(tone(30), RATE)).toBe(0);
});
