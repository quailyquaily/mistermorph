// Go duration text ("1h30m", "90s", "720h") to and from an amount and a unit for editing.

export const DURATION_UNITS = [
  { title: "seconds", value: 1 },
  { title: "minutes", value: 60 },
  { title: "hours", value: 3600 },
  { title: "days", value: 86400 },
];

const PART = /(\d+(?:\.\d+)?)(h|m|s)/g;
const UNIT_SECONDS = { h: 3600, m: 60, s: 1 };

// Total seconds of a Go duration made of h/m/s parts, or null when the text is anything else
// (such as "500ms"), which the editor then leaves as raw text.
export function durationSeconds(text) {
  const value = String(text ?? "").trim();
  if (value === "") return null;
  if (value === "0") return 0;
  let total = 0;
  let consumed = 0;
  for (const match of value.matchAll(PART)) {
    if (match.index !== consumed) return null;
    total += Number(match[1]) * UNIT_SECONDS[match[2]];
    consumed += match[0].length;
  }
  return consumed === value.length ? total : null;
}

// Go duration text for whole seconds, in the same compact form the settings panel shows
// ("1h30m", "1m30s", "720h"), so an unchanged value reads the same after a round trip.
export function formatDuration(seconds) {
  let rest = Math.round(Number(seconds));
  if (!Number.isFinite(rest) || rest < 0) return "";
  if (rest === 0) return "0s";
  const hours = Math.floor(rest / 3600);
  rest -= hours * 3600;
  const minutes = Math.floor(rest / 60);
  rest -= minutes * 60;
  return `${hours ? `${hours}h` : ""}${minutes ? `${minutes}m` : ""}${rest ? `${rest}s` : ""}`;
}

// Go duration text for any number of seconds: formatDuration's for whole ones, and the exact decimal
// Go also reads ("1.5s") for the rest, which formatDuration would round.
export function durationText(seconds) {
  const total = Number(seconds);
  // 1.1 hours is 3960.0000000000005 seconds.
  if (!Number.isFinite(total) || Math.abs(total - Math.round(total)) < 1e-9 * Math.max(1, total)) return formatDuration(total);
  return total < 0 ? "" : `${total.toFixed(9).replace(/0+$/, "")}s`;
}

// Whether two texts are the same length of time ("90s", "1m30s").
export function sameDuration(a, b) {
  const seconds = durationSeconds(a);
  return seconds !== null && seconds === durationSeconds(b);
}

const DAY = 86400;

// The whole days an amount of a unit (in seconds) makes, or null when it is not exactly a number of
// them. The amount is the typed text, read digit by digit: nothing is rounded.
export function wholeDays(amount, unit) {
  const match = /^(\d*)\.?(\d*)$/.exec(String(amount ?? "").trim());
  if (!match || match[1] + match[2] === "") return null;
  const fraction = match[2].replace(/0+$/, "");
  const digits = Number(match[1] + fraction);
  if (!Number.isSafeInteger(digits)) return null;
  if (fraction === "" && unit === DAY) return digits;
  const total = digits * unit;
  const day = DAY * 10 ** fraction.length;
  return Number.isSafeInteger(total) && Number.isSafeInteger(day) && total % day === 0 ? total / day : null;
}

// What a field of whole days shows for its stored text: the days, or (a draft that is not whole days,
// "36h") its duration; null for anything else.
export function readDays(text) {
  const value = String(text ?? "").trim();
  if (value === "" || /^\d+$/.test(value)) return { amount: value, unit: DAY };
  const seconds = durationSeconds(value);
  if (seconds === null) return null;
  return seconds === 0 ? { amount: "0", unit: DAY } : splitDuration(seconds);
}

// The text of a field of whole days: the integer, or text that is not one (the duration, "36h"), so
// the field's validation refuses it instead of a rounded number being saved.
export function writeDays(amount, unit) {
  if (amount === "") return "";
  const days = wholeDays(amount, unit);
  return days !== null ? String(days) : durationText(Number(amount) * unit) || amount;
}

// The largest unit that shows the duration as a whole number.
export function splitDuration(seconds) {
  const total = Number(seconds);
  if (!Number.isFinite(total) || total <= 0) return { amount: "", unit: 60 };
  const unit = [...DURATION_UNITS].reverse().find((item) => total % item.value === 0) || DURATION_UNITS[0];
  return { amount: String(total / unit.value), unit: unit.value };
}
