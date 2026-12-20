// A screenshot's pixels (`app.screenshot()` under `nsh test --target web`: PNG bytes), for tests
// that must look at what is drawn mid-animation, where no layout figure tells it. The test
// runtime has no zlib and no image decoder, so this reads the PNG itself: 8-bit RGB or RGBA, not
// interlaced, which is what Chrome writes.

/** Inflates a zlib stream (RFC 1950/1951). */
function inflate(data: Uint8Array, size: number): Uint8Array {
  const out = new Uint8Array(size);
  let at = 2; // past the zlib header
  let bits = 0;
  let held = 0;
  let written = 0;
  const take = (count: number) => {
    while (held < count) {
      bits |= data[at++] << held;
      held += 8;
    }
    const value = bits & ((1 << count) - 1);
    bits >>>= count;
    held -= count;
    return value;
  };
  // A canonical Huffman table: how many codes of each length, and the symbols in code order.
  const table = (lengths: number[]) => {
    const counts = new Array<number>(16).fill(0);
    for (const length of lengths) counts[length] += 1;
    counts[0] = 0;
    const offsets = new Array<number>(16).fill(0);
    for (let n = 1; n < 16; n += 1) offsets[n] = offsets[n - 1] + counts[n - 1];
    const symbols = new Array<number>(lengths.length).fill(0);
    lengths.forEach((length, symbol) => {
      if (length) symbols[offsets[length]++] = symbol;
    });
    return { counts, symbols };
  };
  const decode = (codes: { counts: number[]; symbols: number[] }) => {
    let code = 0;
    let first = 0;
    let index = 0;
    for (let length = 1; length < 16; length += 1) {
      code |= take(1);
      const count = codes.counts[length];
      if (code - count < first) return codes.symbols[index + (code - first)];
      index += count;
      first = (first + count) << 1;
      code <<= 1;
    }
    throw new Error("png: bad Huffman code");
  };
  const LENGTH_BASE = [3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258];
  const LENGTH_EXTRA = [0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0];
  const DISTANCE_BASE = [1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577];
  const DISTANCE_EXTRA = [0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13];
  const ORDER = [16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15];
  const fixedLiterals = table([...new Array<number>(144).fill(8), ...new Array<number>(112).fill(9), ...new Array<number>(24).fill(7), ...new Array<number>(8).fill(8)]);
  const fixedDistances = table(new Array<number>(30).fill(5));
  for (let last = false; !last; ) {
    last = take(1) === 1;
    const type = take(2);
    if (type === 0) {
      bits = 0;
      held = 0;
      const length = data[at] | (data[at + 1] << 8);
      at += 4;
      out.set(data.subarray(at, at + length), written);
      written += length;
      at += length;
      continue;
    }
    if (type === 3) throw new Error("png: bad block");
    let literals = fixedLiterals;
    let distances = fixedDistances;
    if (type === 2) {
      const literalCount = take(5) + 257;
      const distanceCount = take(5) + 1;
      const codeCount = take(4) + 4;
      const codeLengths = new Array<number>(19).fill(0);
      for (let n = 0; n < codeCount; n += 1) codeLengths[ORDER[n]] = take(3);
      const codes = table(codeLengths);
      const lengths: number[] = [];
      while (lengths.length < literalCount + distanceCount) {
        const symbol = decode(codes);
        if (symbol < 16) lengths.push(symbol);
        else if (symbol === 16) {
          const previous = lengths[lengths.length - 1];
          for (let n = take(2) + 3; n > 0; n -= 1) lengths.push(previous);
        } else {
          for (let n = symbol === 17 ? take(3) + 3 : take(7) + 11; n > 0; n -= 1) lengths.push(0);
        }
      }
      literals = table(lengths.slice(0, literalCount));
      distances = table(lengths.slice(literalCount));
    }
    for (;;) {
      const symbol = decode(literals);
      if (symbol === 256) break;
      if (symbol < 256) {
        out[written++] = symbol;
        continue;
      }
      const length = LENGTH_BASE[symbol - 257] + take(LENGTH_EXTRA[symbol - 257]);
      const code = decode(distances);
      const distance = DISTANCE_BASE[code] + take(DISTANCE_EXTRA[code]);
      for (let n = 0; n < length; n += 1) {
        out[written] = out[written - distance];
        written += 1;
      }
    }
  }
  return out;
}

/** A picture's pixels: `at(x, y)` is that pixel's red, green and blue. */
export interface Pixels {
  width: number;
  height: number;
  at(x: number, y: number): [number, number, number];
}

/** Reads a PNG (8-bit RGB or RGBA, not interlaced). */
export function pngPixels(png: Uint8Array): Pixels {
  const word = (offset: number) => ((png[offset] << 24) | (png[offset + 1] << 16) | (png[offset + 2] << 8) | png[offset + 3]) >>> 0;
  const width = word(16);
  const height = word(20);
  const channels = png[25] === 6 ? 4 : png[25] === 2 ? 3 : 0;
  if (png[24] !== 8 || !channels || png[28] !== 0) throw new Error("png: not 8-bit RGB(A), or interlaced");
  const parts: Uint8Array[] = [];
  let total = 0;
  for (let offset = 8; offset < png.length; ) {
    const length = word(offset);
    if (String.fromCharCode(...png.subarray(offset + 4, offset + 8)) === "IDAT") {
      parts.push(png.subarray(offset + 8, offset + 8 + length));
      total += length;
    }
    offset += 12 + length;
  }
  const packed = new Uint8Array(total);
  let filled = 0;
  for (const part of parts) {
    packed.set(part, filled);
    filled += part.length;
  }
  const stride = width * channels;
  const raw = inflate(packed, (stride + 1) * height);
  const data = new Uint8Array(stride * height);
  for (let y = 0; y < height; y += 1) {
    const filter = raw[y * (stride + 1)];
    const from = y * (stride + 1) + 1;
    const to = y * stride;
    for (let x = 0; x < stride; x += 1) {
      const left = x >= channels ? data[to + x - channels] : 0;
      const up = y > 0 ? data[to + x - stride] : 0;
      const upLeft = y > 0 && x >= channels ? data[to + x - stride - channels] : 0;
      let predicted = 0;
      if (filter === 1) predicted = left;
      else if (filter === 2) predicted = up;
      else if (filter === 3) predicted = (left + up) >> 1;
      else if (filter === 4) {
        const p = left + up - upLeft;
        const a = Math.abs(p - left);
        const b = Math.abs(p - up);
        const c = Math.abs(p - upLeft);
        predicted = a <= b && a <= c ? left : b <= c ? up : upLeft;
      }
      data[to + x] = (raw[from + x] + predicted) & 255;
    }
  }
  return {
    width,
    height,
    at: (x, y) => {
      const offset = y * stride + x * channels;
      return [data[offset], data[offset + 1], data[offset + 2]];
    },
  };
}
