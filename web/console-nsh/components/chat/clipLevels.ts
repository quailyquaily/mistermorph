// How loud a spoken clip is as it plays: the voice mode moves with the agent's voice
// (components/frame/VoiceMode.tsx), and no host says how loud its speaker is. The clips are WAV
// files of 16-bit samples (internal/voiceoutput), so their loudness is read from the file itself.

const ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
const VALUES = new Map([...ALPHABET].map((letter, index) => [letter, index]));

function bytesOf(base64: string): Uint8Array {
  const text = base64.replace(/[^A-Za-z0-9+/]/g, "");
  const bytes = new Uint8Array(Math.floor((text.length * 3) / 4));
  let at = 0;
  for (let i = 0; i + 1 < text.length; i += 4) {
    const a = VALUES.get(text[i]) ?? 0;
    const b = VALUES.get(text[i + 1]) ?? 0;
    const c = VALUES.get(text[i + 2] ?? "A") ?? 0;
    const d = VALUES.get(text[i + 3] ?? "A") ?? 0;
    bytes[at++] = (a << 2) | (b >> 4);
    if (i + 2 < text.length) bytes[at++] = ((b & 15) << 4) | (c >> 2);
    if (i + 3 < text.length) bytes[at++] = ((c & 3) << 6) | d;
  }
  return bytes.subarray(0, at);
}

export interface ClipLevels {
  /** The largest sample of each step, 0 (silence) to 1 (full scale). */
  levels: number[];
  /** How long a step lasts. */
  stepMs: number;
}

/** A WAV clip's loudness in steps of `stepMs`; no levels when `base64` is not 16-bit WAV. */
export function clipLevels(base64: string, stepMs = 80): ClipLevels {
  const none = { levels: [], stepMs };
  const bytes = bytesOf(String(base64 || ""));
  const tag = (at: number) => String.fromCharCode(bytes[at], bytes[at + 1], bytes[at + 2], bytes[at + 3]);
  const u16 = (at: number) => bytes[at] | (bytes[at + 1] << 8);
  const u32 = (at: number) => (bytes[at] | (bytes[at + 1] << 8) | (bytes[at + 2] << 16) | (bytes[at + 3] << 24)) >>> 0;
  if (bytes.length < 44 || tag(0) !== "RIFF" || tag(8) !== "WAVE") return none;
  let channels = 1;
  let rate = 0;
  let bits = 0;
  for (let at = 12; at + 8 <= bytes.length; ) {
    const size = u32(at + 4);
    if (tag(at) === "fmt ") {
      channels = Math.max(1, u16(at + 10));
      rate = u32(at + 12);
      bits = u16(at + 22);
    } else if (tag(at) === "data") {
      if (bits !== 16 || rate <= 0) return none;
      // A streamed file may say its data runs to the end without saying how long it is.
      const end = Math.min(bytes.length, at + 8 + size);
      const frame = 2 * channels;
      const perStep = Math.max(1, Math.round((rate * stepMs) / 1000)) * frame;
      const levels: number[] = [];
      for (let from = at + 8; from + 1 < end; from += perStep) {
        let peak = 0;
        // Every fourth frame says enough about a step's loudness.
        for (let i = from; i + 1 < Math.min(end, from + perStep); i += frame * 4) {
          const sample = (u16(i) << 16) >> 16;
          const loud = sample < 0 ? -sample : sample;
          if (loud > peak) peak = loud;
        }
        levels.push(Math.min(1, peak / 32768));
      }
      return { levels, stepMs };
    }
    at += 8 + size + (size % 2);
  }
  return none;
}
