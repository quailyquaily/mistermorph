import assert from "node:assert/strict";
import test from "node:test";

import { compactDuration } from "./config-fields.js";
import { durationSeconds, durationText, formatDuration, readDays, sameDuration, splitDuration, wholeDays, writeDays } from "./duration.js";

test("durationSeconds reads h/m/s durations and rejects the rest", () => {
  const cases = [
    ["90s", 90], ["1m30s", 90], ["1h", 3600], ["1h30m", 5400], ["720h", 2592000],
    ["0s", 0], ["0", 0], ["1.5h", 5400], ["", null], ["500ms", null], ["1d", null], ["5 m", null],
  ];
  for (const [text, want] of cases) assert.equal(durationSeconds(text), want, text);
});

test("formatDuration matches the compact form the panel shows for Go durations", () => {
  for (const goText of ["1m30s", "1h0m0s", "168h0m0s", "72h0m0s", "30s", "3m0s", "0s", "1h30m0s"]) {
    const shown = compactDuration(goText);
    assert.equal(formatDuration(durationSeconds(shown)), shown, goText);
  }
});

test("splitDuration picks the largest whole unit", () => {
  assert.deepEqual(splitDuration(90), { amount: "90", unit: 1 });
  assert.deepEqual(splitDuration(120), { amount: "2", unit: 60 });
  assert.deepEqual(splitDuration(5400), { amount: "90", unit: 60 });
  assert.deepEqual(splitDuration(3600), { amount: "1", unit: 3600 });
  assert.deepEqual(splitDuration(604800), { amount: "7", unit: 86400 });
});

test("an amount and unit save as Go duration text", () => {
  assert.equal(formatDuration(7 * 86400), "168h");
  assert.equal(formatDuration(1.5 * 3600), "1h30m");
  assert.equal(formatDuration(45 * 60), "45m");
});

test("durationText keeps fractions of a second instead of rounding them", () => {
  const cases = [
    [90, "1m30s"], [0, "0s"], [7 * 86400, "168h"], [1.1 * 3600, "1h6m"], [0.1 * 60, "6s"],
    [1.5, "1.5s"], [0.4, "0.4s"], [0.33 * 60, "19.8s"], [-1, ""], [-0.5, ""], [Number.NaN, ""], [Infinity, ""],
  ];
  for (const [seconds, want] of cases) assert.equal(durationText(seconds), want, String(seconds));
  for (const text of ["1.5s", "0.4s", "19.8s"]) assert.equal(durationText(durationSeconds(text)), text);
});

test("sameDuration compares lengths, not texts, and never text that is no duration", () => {
  for (const [a, b] of [["90s", "1m30s"], ["1h", "60m"], ["24h", "1440m"], ["0", "0s"]]) assert.equal(sameDuration(a, b), true, `${a} ${b}`);
  for (const [a, b] of [["90s", "90m"], ["", ""], ["off", "off"], ["500ms", "500ms"], ["", "0s"]]) assert.equal(sameDuration(a, b), false, `${a} ${b}`);
});

test("whole days are exact: equivalent units convert, anything else is not days", () => {
  const cases = [
    ["2", 86400, 2], ["48", 3600, 2], ["2880", 60, 2], ["172800", 1, 2], ["0", 3600, 0], ["0", 86400, 0],
    ["2.0", 86400, 2], ["1.", 86400, 1], ["0.5", 86400, null], ["36", 3600, null], ["1", 1, null],
    ["1.00000000000000000001", 86400, null], ["99999999999999999999", 86400, null], ["1.5", 3600 * 16, 1],
    ["", 86400, null], [".", 86400, null], ["-1", 86400, null], ["1e3", 86400, null],
  ];
  for (const [amount, unit, want] of cases) assert.equal(wholeDays(amount, unit), want, `${amount} x ${unit}`);
});

test("a field of whole days reads and writes integers, and refusable text for the rest", () => {
  for (const days of ["0", "1", "7", "365", "3650000"]) {
    const shown = readDays(days);
    assert.deepEqual(shown, { amount: days, unit: 86400 });
    assert.equal(writeDays(shown.amount, shown.unit), days);
  }
  assert.deepEqual(readDays(""), { amount: "", unit: 86400 });
  assert.equal(writeDays("", 3600), "");
  assert.deepEqual(readDays("36h"), { amount: "36", unit: 3600 });
  assert.equal(readDays("-3"), null);
  for (const [amount, unit] of [["36", 3600], ["0.5", 86400], ["0.0000000001", 1], ["1", 1], [".", 86400], ["9".repeat(400), 3600]]) {
    const text = writeDays(amount, unit);
    assert.ok(text !== "" && !(/^\d+$/.test(text) && Number.isSafeInteger(Number(text))), `${amount} x ${unit}: ${text.slice(0, 30)}`);
  }
});
