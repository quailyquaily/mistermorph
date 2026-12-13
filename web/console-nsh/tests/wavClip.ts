// WAV clips the voice tests make, as POST /voice/speech answers them.

/** A 16-bit mono WAV of `samples` at `rate`, in base64; `open` leaves its lengths unsaid, as a streamed file does. */
export function wav(samples: number[], rate: number, open = false): string {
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

/** A clip that is as loud as `parts` say, one after the other: for so many ms, so much of full scale. */
export function clipOf(parts: [ms: number, loud: number][]): string {
  return wav(parts.flatMap(([ms, loud]) => Array(ms).fill(Math.round(loud * 32767))), 1000);
}
