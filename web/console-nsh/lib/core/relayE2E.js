// morph-relay-e2e/v1 zero-knowledge End-to-End Encryption, inner HTTP + WebSocket multiplexer,
// pairing URI parser, and automatic LAN/Tailnet direct upgrade transport in standard WebCrypto.

export const PROTOCOL_VERSION = "morph-relay-e2e/v1";
export const ROUTING_SALT = "morph-relay-e2e/v1/routing";
export const REPLACED_HMAC_PREFIX = "morph-pairing-replaced";
export const LAN_ENDPOINT_PATH = "/__morph_e2e__";
export const LAN_DISCOVERY_PATH = "/__morph_lan__";

export const CONNECT_CODE_BYTES = 32;
export const CONNECT_CODE_LEN = 43;
export const ROUTING_TOKEN_BYTES = 16;
export const ROUTING_ID_HEX_LEN = 64;
export const HANDSHAKE_NONCE_BYTES = 16;
export const P256_UNCOMPRESSED_PUB_BYTES = 65;
export const AEAD_KEY_BYTES = 32;
export const AEAD_NONCE_BYTES = 12;
export const AEAD_TAG_BYTES = 16;
export const REPLAY_WINDOW_BITS = 1024;

export const INNER_FRAME_VERSION = 0x00;
export const MUX_CHUNK_SIZE = 32 * 1024;
export const MUX_INITIAL_WINDOW = 256 * 1024;
export const DEFAULT_LAN_PROBE_TIMEOUT_MS = 1500;
export const DEFAULT_HANDSHAKE_TIMEOUT_MS = 10000;

const encoder = new TextEncoder();
const decoder = new TextDecoder();

function getCrypto() {
  const c = globalThis.crypto;
  if (!c || !c.subtle) {
    throw new Error("WebCrypto (crypto.subtle) is unavailable in this environment");
  }
  return c;
}

export function utf8Bytes(str) {
  return encoder.encode(String(str));
}

export function bytesToUtf8(bytes) {
  return decoder.decode(bytes);
}

export function concatBytes(...arrays) {
  let total = 0;
  for (const a of arrays) total += a.length;
  const out = new Uint8Array(total);
  let offset = 0;
  for (const a of arrays) {
    out.set(a, offset);
    offset += a.length;
  }
  return out;
}

const B64U_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
const B64U_LOOKUP = (() => {
  const table = new Int16Array(128).fill(-1);
  for (let i = 0; i < B64U_ALPHABET.length; i++) {
    table[B64U_ALPHABET.charCodeAt(i)] = i;
  }
  return table;
})();

export function bytesToB64U(bytes) {
  const u8 = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let out = "";
  let i = 0;
  for (; i + 2 < u8.length; i += 3) {
    const n = (u8[i] << 16) | (u8[i + 1] << 8) | u8[i + 2];
    out +=
      B64U_ALPHABET[(n >>> 18) & 63] +
      B64U_ALPHABET[(n >>> 12) & 63] +
      B64U_ALPHABET[(n >>> 6) & 63] +
      B64U_ALPHABET[n & 63];
  }
  const rem = u8.length - i;
  if (rem === 1) {
    const n = u8[i];
    out += B64U_ALPHABET[(n >>> 2) & 63] + B64U_ALPHABET[(n & 3) << 4];
  } else if (rem === 2) {
    const n = (u8[i] << 8) | u8[i + 1];
    out += B64U_ALPHABET[(n >>> 10) & 63] + B64U_ALPHABET[(n >>> 4) & 63] + B64U_ALPHABET[(n & 15) << 2];
  }
  return out;
}

export function b64uToBytes(str) {
  if (typeof str !== "string") return null;
  const len = str.length;
  if (len % 4 === 1) return null;
  const outLen = Math.floor((len * 3) / 4);
  const out = new Uint8Array(outLen);
  let outIdx = 0;
  let i = 0;
  for (; i + 3 < len; i += 4) {
    const c0 = str.charCodeAt(i);
    const c1 = str.charCodeAt(i + 1);
    const c2 = str.charCodeAt(i + 2);
    const c3 = str.charCodeAt(i + 3);
    if ((c0 | c1 | c2 | c3) >= 128) return null;
    const v0 = B64U_LOOKUP[c0];
    const v1 = B64U_LOOKUP[c1];
    const v2 = B64U_LOOKUP[c2];
    const v3 = B64U_LOOKUP[c3];
    if ((v0 | v1 | v2 | v3) < 0) return null;
    const n = (v0 << 18) | (v1 << 12) | (v2 << 6) | v3;
    out[outIdx++] = (n >>> 16) & 0xff;
    out[outIdx++] = (n >>> 8) & 0xff;
    out[outIdx++] = n & 0xff;
  }
  const rem = len - i;
  if (rem === 2) {
    const c0 = str.charCodeAt(i);
    const c1 = str.charCodeAt(i + 1);
    if ((c0 | c1) >= 128) return null;
    const v0 = B64U_LOOKUP[c0];
    const v1 = B64U_LOOKUP[c1];
    if ((v0 | v1) < 0 || (v1 & 0x0f) !== 0) return null;
    out[outIdx++] = ((v0 << 2) | (v1 >>> 4)) & 0xff;
  } else if (rem === 3) {
    const c0 = str.charCodeAt(i);
    const c1 = str.charCodeAt(i + 1);
    const c2 = str.charCodeAt(i + 2);
    if ((c0 | c1 | c2) >= 128) return null;
    const v0 = B64U_LOOKUP[c0];
    const v1 = B64U_LOOKUP[c1];
    const v2 = B64U_LOOKUP[c2];
    if ((v0 | v1 | v2) < 0 || (v2 & 0x03) !== 0) return null;
    const n = (v0 << 10) | (v1 << 4) | (v2 >>> 2);
    out[outIdx++] = (n >>> 8) & 0xff;
    out[outIdx++] = n & 0xff;
  }
  return out;
}

export function bytesToHex(bytes) {
  const u8 = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let out = "";
  for (let i = 0; i < u8.length; i++) {
    out += u8[i].toString(16).padStart(2, "0");
  }
  return out;
}

export function hexToBytes(hex) {
  if (typeof hex !== "string" || hex.length % 2 !== 0) return null;
  const out = new Uint8Array(hex.length / 2);
  for (let i = 0; i < out.length; i++) {
    const byte = Number.parseInt(hex.slice(i * 2, i * 2 + 2), 16);
    if (Number.isNaN(byte)) return null;
    out[i] = byte;
  }
  return out;
}

export function constantTimeEqual(a, b) {
  if (!(a instanceof Uint8Array) || !(b instanceof Uint8Array) || a.length !== b.length) {
    return false;
  }
  let diff = 0;
  for (let i = 0; i < a.length; i++) {
    diff |= a[i] ^ b[i];
  }
  return diff === 0;
}

export function validConnectCode(code) {
  if (typeof code !== "string" || code.length !== CONNECT_CODE_LEN) return false;
  const raw = b64uToBytes(code);
  return raw !== null && raw.length === CONNECT_CODE_BYTES && bytesToB64U(raw) === code;
}

export function validRoutingID(rid) {
  return typeof rid === "string" && /^[0-9a-f]{64}$/.test(rid);
}

export function generateConnectCode() {
  const buf = new Uint8Array(CONNECT_CODE_BYTES);
  getCrypto().getRandomValues(buf);
  return bytesToB64U(buf);
}

async function hkdfSHA256(ikmBytes, saltBytes, infoBytes, lengthBytes) {
  const { subtle } = getCrypto();
  const baseKey = await subtle.importKey("raw", ikmBytes, "HKDF", false, ["deriveBits"]);
  const bits = await subtle.deriveBits(
    {
      name: "HKDF",
      hash: "SHA-256",
      salt: saltBytes,
      info: infoBytes,
    },
    baseKey,
    lengthBytes * 8,
  );
  return new Uint8Array(bits);
}

export async function deriveRouting(connectCode) {
  if (!validConnectCode(connectCode)) {
    throw new Error("invalid connect code");
  }
  const { subtle } = getCrypto();
  const tokBytes = await hkdfSHA256(utf8Bytes(connectCode), utf8Bytes(ROUTING_SALT), new Uint8Array(0), ROUTING_TOKEN_BYTES);
  const routingToken = bytesToB64U(tokBytes);
  const digest = await subtle.digest("SHA-256", utf8Bytes(routingToken));
  const routingID = bytesToHex(new Uint8Array(digest));
  return { routingToken, routingID };
}

export async function deriveRoutingID(connectCode) {
  const { routingID } = await deriveRouting(connectCode);
  return routingID;
}

export async function transcriptHash(epkClient, epkHost, nonceClient, nonceHost) {
  if (
    !(epkClient instanceof Uint8Array) ||
    !(epkHost instanceof Uint8Array) ||
    epkClient.length !== P256_UNCOMPRESSED_PUB_BYTES ||
    epkHost.length !== P256_UNCOMPRESSED_PUB_BYTES
  ) {
    throw new Error("invalid P-256 public key length");
  }
  if (
    !(nonceClient instanceof Uint8Array) ||
    !(nonceHost instanceof Uint8Array) ||
    nonceClient.length !== HANDSHAKE_NONCE_BYTES ||
    nonceHost.length !== HANDSHAKE_NONCE_BYTES
  ) {
    throw new Error("invalid handshake nonce length");
  }
  const { subtle } = getCrypto();
  const input = concatBytes(utf8Bytes(PROTOCOL_VERSION), epkClient, epkHost, nonceClient, nonceHost);
  const digest = await subtle.digest("SHA-256", input);
  return new Uint8Array(digest);
}

export async function deriveSessionKeys(dhBytes, connectCode, transcriptBytes) {
  if (!(dhBytes instanceof Uint8Array) || dhBytes.length !== 32) {
    throw new Error("invalid ECDH shared secret");
  }
  if (!validConnectCode(connectCode)) {
    throw new Error("invalid connect code");
  }
  if (!(transcriptBytes instanceof Uint8Array) || transcriptBytes.length !== 32) {
    throw new Error("invalid transcript hash");
  }
  const salt = utf8Bytes(connectCode);
  const [c2s, s2c, cr, ci] = await Promise.all([
    hkdfSHA256(dhBytes, salt, concatBytes(utf8Bytes("c2s|"), transcriptBytes), AEAD_KEY_BYTES),
    hkdfSHA256(dhBytes, salt, concatBytes(utf8Bytes("s2c|"), transcriptBytes), AEAD_KEY_BYTES),
    hkdfSHA256(dhBytes, salt, concatBytes(utf8Bytes("confirm-r|"), transcriptBytes), AEAD_KEY_BYTES),
    hkdfSHA256(dhBytes, salt, concatBytes(utf8Bytes("confirm-i|"), transcriptBytes), AEAD_KEY_BYTES),
  ]);
  return { c2s, s2c, cr, ci };
}

export async function importP256PrivateKeyRaw(priv32B, pub65B) {
  if (!(priv32B instanceof Uint8Array) || priv32B.length !== 32) {
    throw new Error("invalid P-256 private scalar");
  }
  if (!(pub65B instanceof Uint8Array) || pub65B.length !== 65 || pub65B[0] !== 0x04) {
    throw new Error("invalid uncompressed P-256 public key");
  }
  const jwk = {
    kty: "EC",
    crv: "P-256",
    x: bytesToB64U(pub65B.subarray(1, 33)),
    y: bytesToB64U(pub65B.subarray(33, 65)),
    d: bytesToB64U(priv32B),
    ext: true,
  };
  return getCrypto().subtle.importKey("jwk", jwk, { name: "ECDH", namedCurve: "P-256" }, false, ["deriveBits"]);
}

export async function computeECDH(privateKey, peerPub65B) {
  if (!(peerPub65B instanceof Uint8Array) || peerPub65B.length !== P256_UNCOMPRESSED_PUB_BYTES || peerPub65B[0] !== 0x04) {
    throw new E2EAuthError("invalid P-256 public key");
  }
  const { subtle } = getCrypto();
  let peerKey;
  try {
    peerKey = await subtle.importKey("raw", peerPub65B, { name: "ECDH", namedCurve: "P-256" }, false, []);
  } catch {
    throw new E2EAuthError("invalid P-256 public key");
  }
  const bits = await subtle.deriveBits({ name: "ECDH", public: peerKey }, privateKey, 256);
  return new Uint8Array(bits);
}

export async function computeReplacedProof(oldCode, clientNonceRaw) {
  const { subtle } = getCrypto();
  const key = await subtle.importKey("raw", utf8Bytes(oldCode), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const sig = await subtle.sign("HMAC", key, concatBytes(utf8Bytes(REPLACED_HMAC_PREFIX), clientNonceRaw));
  return bytesToB64U(new Uint8Array(sig));
}

export async function verifyReplacedProof(oldCode, clientNonceRaw, proofB64U) {
  if (!validConnectCode(oldCode) || !(clientNonceRaw instanceof Uint8Array) || clientNonceRaw.length !== HANDSHAKE_NONCE_BYTES) {
    return false;
  }
  const got = b64uToBytes(proofB64U);
  if (!got || got.length !== 32 || bytesToB64U(got) !== proofB64U) {
    return false;
  }
  const { subtle } = getCrypto();
  const key = await subtle.importKey("raw", utf8Bytes(oldCode), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const want = new Uint8Array(await subtle.sign("HMAC", key, concatBytes(utf8Bytes(REPLACED_HMAC_PREFIX), clientNonceRaw)));
  return constantTimeEqual(got, want);
}

// ---------- Errors ----------

export class E2EAuthError extends Error {
  constructor(message = "auth-failed") {
    super(message);
    this.name = "E2EAuthError";
    this.code = "auth-failed";
  }
}

export class PairingReplacedError extends Error {
  constructor(message = "pairing-replaced") {
    super(message);
    this.name = "PairingReplacedError";
    this.code = "pairing-replaced";
    this.verified = true;
  }
}

// ---------- 1024-bit DTLS Sliding Replay Window & AES-256-GCM Data Plane ----------

const WINDOW_BIG = 1024n;
const MAX_UINT64 = 0xffffffffffffffffn;

export class ReplayWindow {
  constructor() {
    this.initialized = false;
    this.highest = 0n;
    this.words = new Uint32Array(32); // 32 * 32 = 1024 bits
  }

  accept(seqInput) {
    const seq = typeof seqInput === "bigint" ? seqInput : BigInt(seqInput);
    if (seq < 0n || seq > MAX_UINT64) return false;

    if (!this.initialized) {
      this.initialized = true;
      this.highest = seq;
      this.words.fill(0);
      this.words[0] = 1;
      return true;
    }

    if (seq > this.highest) {
      const shift = seq - this.highest;
      this._shiftLeft(shift);
      this.highest = seq;
      this.words[0] = (this.words[0] | 1) >>> 0;
      return true;
    }

    const diffBig = this.highest - seq;
    if (diffBig >= WINDOW_BIG) {
      return false;
    }
    const diff = Number(diffBig);
    const wordIdx = diff >>> 5;
    const bitMask = (1 << (diff & 31)) >>> 0;
    if ((this.words[wordIdx] & bitMask) !== 0) {
      return false;
    }
    this.words[wordIdx] = (this.words[wordIdx] | bitMask) >>> 0;
    return true;
  }

  _shiftLeft(shiftBig) {
    if (shiftBig >= WINDOW_BIG) {
      this.words.fill(0);
      return;
    }
    const shift = Number(shiftBig);
    const wordShift = shift >>> 5;
    const bitShift = shift & 31;
    const next = new Uint32Array(32);
    for (let i = 0; i < 32; i++) {
      const src = i - wordShift;
      if (src < 0) continue;
      let v = (this.words[src] << bitShift) >>> 0;
      if (bitShift > 0 && src - 1 >= 0) {
        v = (v | (this.words[src - 1] >>> (32 - bitShift))) >>> 0;
      }
      next[i] = v;
    }
    this.words = next;
  }
}

export function writeUint64BE(buf, offset, valueBig) {
  let v = typeof valueBig === "bigint" ? valueBig : BigInt(valueBig);
  for (let i = 7; i >= 0; i--) {
    buf[offset + i] = Number(v & 0xffn);
    v >>= 8n;
  }
}

export function readUint64BE(buf, offset) {
  let v = 0n;
  for (let i = 0; i < 8; i++) {
    v = (v << 8n) | BigInt(buf[offset + i]);
  }
  return v;
}

export async function sealWithCounter(rawKeyBytes, counterBig, plaintextBytes) {
  const { subtle } = getCrypto();
  const key = await subtle.importKey("raw", rawKeyBytes, { name: "AES-GCM" }, false, ["encrypt"]);
  const nonce = new Uint8Array(AEAD_NONCE_BYTES);
  writeUint64BE(nonce, 4, counterBig);
  const ct = new Uint8Array(await subtle.encrypt({ name: "AES-GCM", iv: nonce, tagLength: 128 }, key, plaintextBytes));
  return concatBytes(nonce, ct);
}

export class CipherPair {
  constructor(sendCryptoKey, recvCryptoKey) {
    this.sendKey = sendCryptoKey;
    this.recvKey = recvCryptoKey;
    this.sendCounter = 0n;
    this.sendClosed = false;
    this.replay = new ReplayWindow();
    this._openChain = Promise.resolve();
  }

  static async create(sendKeyBytes, recvKeyBytes) {
    const { subtle } = getCrypto();
    const [sendKey, recvKey] = await Promise.all([
      subtle.importKey("raw", sendKeyBytes, { name: "AES-GCM" }, false, ["encrypt"]),
      subtle.importKey("raw", recvKeyBytes, { name: "AES-GCM" }, false, ["decrypt"]),
    ]);
    return new CipherPair(sendKey, recvKey);
  }

  async seal(plaintext) {
    if (this.sendClosed) {
      throw new Error("AEAD counter exhausted");
    }
    const seq = this.sendCounter;
    if (seq === MAX_UINT64) {
      this.sendClosed = true;
    } else {
      this.sendCounter = seq + 1n;
    }
    const nonce = new Uint8Array(AEAD_NONCE_BYTES);
    writeUint64BE(nonce, 4, seq);
    const data = plaintext instanceof Uint8Array ? plaintext : new Uint8Array(plaintext);
    const ct = new Uint8Array(await getCrypto().subtle.encrypt({ name: "AES-GCM", iv: nonce, tagLength: 128 }, this.sendKey, data));
    return concatBytes(nonce, ct);
  }

  open(frameInput) {
    // Serialize opens so replay bitmap checks happen strictly in arrival order after GCM verification.
    const run = this._openChain.then(() => this._openOne(frameInput));
    this._openChain = run.catch(() => null);
    return run;
  }

  async _openOne(frameInput) {
    const frame = frameInput instanceof Uint8Array ? frameInput : new Uint8Array(frameInput);
    if (frame.length < AEAD_NONCE_BYTES + AEAD_TAG_BYTES) {
      return null;
    }
    if (frame[0] !== 0 || frame[1] !== 0 || frame[2] !== 0 || frame[3] !== 0) {
      return null;
    }
    const nonce = frame.subarray(0, AEAD_NONCE_BYTES);
    const seq = readUint64BE(nonce, 4);
    let pt;
    try {
      const dec = await getCrypto().subtle.decrypt(
        { name: "AES-GCM", iv: nonce, tagLength: 128 },
        this.recvKey,
        frame.subarray(AEAD_NONCE_BYTES),
      );
      pt = new Uint8Array(dec);
    } catch {
      // Tag verification failed: silently drop without touching the replay window.
      return null;
    }
    if (!this.replay.accept(seq)) {
      // Replayed or out-of-window frame: silently drop without tearing down the session.
      return null;
    }
    return pt;
  }
}

// ---------- Inner Binary Multiplexer Framing ----------

export function encodeInnerFrame(headerObj, payloadBytes) {
  const hdrBytes = utf8Bytes(JSON.stringify(headerObj));
  const payload = payloadBytes instanceof Uint8Array ? payloadBytes : payloadBytes ? new Uint8Array(payloadBytes) : new Uint8Array(0);
  const out = new Uint8Array(5 + hdrBytes.length + payload.length);
  out[0] = INNER_FRAME_VERSION;
  const len = hdrBytes.length >>> 0;
  out[1] = (len >>> 24) & 0xff;
  out[2] = (len >>> 16) & 0xff;
  out[3] = (len >>> 8) & 0xff;
  out[4] = len & 0xff;
  out.set(hdrBytes, 5);
  if (payload.length > 0) {
    out.set(payload, 5 + hdrBytes.length);
  }
  return out;
}

export function decodeInnerFrame(rawInput) {
  const frame = rawInput instanceof Uint8Array ? rawInput : new Uint8Array(rawInput);
  if (frame.length < 5) {
    throw new Error("inner frame too short");
  }
  if (frame[0] !== INNER_FRAME_VERSION) {
    throw new Error(`unsupported inner frame version ${frame[0]}`);
  }
  const hdrLen = ((frame[1] << 24) | (frame[2] << 16) | (frame[3] << 8) | frame[4]) >>> 0;
  if (hdrLen === 0 || 5 + hdrLen > frame.length) {
    throw new Error("invalid inner frame header length");
  }
  const header = JSON.parse(bytesToUtf8(frame.subarray(5, 5 + hdrLen)));
  const payload = frame.subarray(5 + hdrLen);
  return { header, payload };
}

// ---------- Pairing URI Parsing & Formatting ----------

const SHA256_K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

function sha256HexSync(inputBytes) {
  const msg = inputBytes instanceof Uint8Array ? inputBytes : utf8Bytes(String(inputBytes || ""));
  const bitLen = msg.length * 8;
  const padLen = (((msg.length + 9 + 63) >> 6) << 6);
  const padded = new Uint8Array(padLen);
  padded.set(msg);
  padded[msg.length] = 0x80;
  const view = new DataView(padded.buffer);
  view.setUint32(padLen - 8, Math.floor(bitLen / 0x100000000), false);
  view.setUint32(padLen - 4, bitLen >>> 0, false);

  let h0 = 0x6a09e667;
  let h1 = 0xbb67ae85;
  let h2 = 0x3c6ef372;
  let h3 = 0xa54ff53a;
  let h4 = 0x510e527f;
  let h5 = 0x9b05688c;
  let h6 = 0x1f83d9ab;
  let h7 = 0x5be0cd19;
  const w = new Uint32Array(64);

  for (let offset = 0; offset < padLen; offset += 64) {
    for (let i = 0; i < 16; i++) {
      w[i] = view.getUint32(offset + i * 4, false);
    }
    for (let i = 16; i < 64; i++) {
      const x = w[i - 15];
      const y = w[i - 2];
      const s0 = ((x >>> 7) | (x << 25)) ^ ((x >>> 18) | (x << 14)) ^ (x >>> 3);
      const s1 = ((y >>> 17) | (y << 15)) ^ ((y >>> 19) | (y << 13)) ^ (y >>> 10);
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }
    let a = h0, b = h1, c = h2, d = h3, e = h4, f = h5, g = h6, h = h7;
    for (let i = 0; i < 64; i++) {
      const S1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
      const ch = (e & f) ^ (~e & g);
      const temp1 = (h + S1 + ch + SHA256_K[i] + w[i]) >>> 0;
      const S0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) >>> 0;
      h = g; g = f; f = e;
      e = (d + temp1) >>> 0;
      d = c; c = b; b = a;
      a = (temp1 + temp2) >>> 0;
    }
    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
    h5 = (h5 + f) >>> 0;
    h6 = (h6 + g) >>> 0;
    h7 = (h7 + h) >>> 0;
  }

  const out = new Uint8Array(32);
  const outView = new DataView(out.buffer);
  outView.setUint32(0, h0, false);
  outView.setUint32(4, h1, false);
  outView.setUint32(8, h2, false);
  outView.setUint32(12, h3, false);
  outView.setUint32(16, h4, false);
  outView.setUint32(20, h5, false);
  outView.setUint32(24, h6, false);
  outView.setUint32(28, h7, false);
  return bytesToHex(out);
}

/** Derives an irreversible 16-hex non-secret server identifier from a connectCode. */
export function pairingServerID(connectCode) {
  if (!validConnectCode(connectCode)) return "";
  return sha256HexSync(utf8Bytes(`morph-pairing-server-id|${connectCode}`)).slice(0, 16);
}

function normalizeRelayBase(raw) {
  const text = String(raw || "").trim();
  if (!text || /[\s\u0000-\u001f\u007f]/.test(text)) return null;
  let u;
  try {
    u = new URL(text);
  } catch {
    return null;
  }
  if (u.username || u.password || u.search || u.hash || !u.host) return null;
  let scheme = "";
  const proto = u.protocol.toLowerCase();
  if (proto === "http:" || proto === "ws:") scheme = "http";
  else if (proto === "https:" || proto === "wss:") scheme = "https";
  else return null;
  let cleanPath = u.pathname.replace(/\/+$/, "");
  for (const suffix of ["/v1/tunnel", "/v1/e2e/host", "/v1/e2e/client", "/v1/e2e"]) {
    if (cleanPath.endsWith(suffix)) cleanPath = cleanPath.slice(0, -suffix.length);
  }
  return `${scheme}://${u.host.toLowerCase()}${cleanPath}`;
}

function normalizeLANTarget(raw) {
  let text = String(raw || "").trim();
  if (!text || /[\s\u0000-\u001f\u007f]/.test(text)) return null;
  if (!text.includes("://")) {
    text = `ws://${text}`;
  }
  let u;
  try {
    u = new URL(text);
  } catch {
    return null;
  }
  if (u.username || u.password || u.search || u.hash || !u.hostname || !u.port) return null;
  let scheme = "";
  const proto = u.protocol.toLowerCase();
  if (proto === "ws:" || proto === "http:") scheme = "ws";
  else if (proto === "wss:" || proto === "https:") scheme = "wss";
  else return null;
  let cleanPath = u.pathname.replace(/\/+$/, "");
  if (cleanPath.endsWith(LAN_ENDPOINT_PATH)) {
    cleanPath = cleanPath.slice(0, -LAN_ENDPOINT_PATH.length);
  }
  if (cleanPath !== "") return null;
  return `${scheme}://${u.host.toLowerCase()}`;
}

export function buildPairingURI({ relayURL = "", lanTargets = [], connectCode = "" } = {}) {
  if (!validConnectCode(connectCode)) return null;
  const r = relayURL ? normalizeRelayBase(relayURL) : null;
  if (relayURL && !r) return null;
  const lans = [];
  const seen = new Set();
  for (const item of Array.isArray(lanTargets) ? lanTargets : []) {
    if (!String(item || "").trim()) continue;
    const norm = normalizeLANTarget(item);
    if (!norm) continue;
    if (!seen.has(norm)) {
      seen.add(norm);
      lans.push(norm);
    }
  }
  if (!r && lans.length === 0) return null;
  const parts = [];
  if (r) {
    parts.push(`r=${encodeURIComponent(r)}`);
    parts.push(`k=${encodeURIComponent(connectCode)}`);
    parts.push("e2e=1");
    for (const l of lans) parts.push(`l=${encodeURIComponent(l)}`);
  } else {
    for (const l of lans) parts.push(`l=${encodeURIComponent(l)}`);
    parts.push(`k=${encodeURIComponent(connectCode)}`);
    parts.push("e2e=1");
  }
  return `morph://connect?${parts.join("&")}`;
}

export function parsePairingURI(raw) {
  if (typeof raw !== "string") return null;
  const text = raw.trim();
  if (!text || text.length > 2048 || /[\s\u0000-\u001f\u007f]/.test(text)) return null;
  const match = /^morph:\/\/connect\?([^#]+)$/i.exec(text);
  if (!match) return null;
  let params;
  try {
    params = new URLSearchParams(match[1]);
  } catch {
    return null;
  }
  if (params.get("e2e") !== "1") return null;
  const connectCode = params.get("k") || "";
  if (!validConnectCode(connectCode)) return null;

  let relayURL = "";
  const rRaw = params.get("r");
  if (rRaw !== null && rRaw.trim() !== "") {
    const norm = normalizeRelayBase(rRaw);
    if (!norm) return null;
    relayURL = norm;
  }

  const lanTargets = [];
  const seen = new Set();
  for (const lRaw of params.getAll("l")) {
    if (!lRaw || !lRaw.trim()) continue;
    const norm = normalizeLANTarget(lRaw);
    if (!norm) return null;
    if (!seen.has(norm)) {
      seen.add(norm);
      lanTargets.push(norm);
    }
  }

  if (!relayURL && lanTargets.length === 0) return null;
  const uri = buildPairingURI({ relayURL, lanTargets, connectCode });
  if (!uri) return null;
  return { relayURL, lanTargets, connectCode, uri };
}

export function isPairingURI(raw) {
  return parsePairingURI(raw) !== null;
}

export function buildRedactedPairingRef(rawOrTarget) {
  const full =
    typeof rawOrTarget === "string"
      ? parsePairingURI(rawOrTarget)
      : rawOrTarget && typeof rawOrTarget === "object" && validConnectCode(rawOrTarget.connectCode)
        ? parsePairingURI(
            buildPairingURI({
              relayURL: rawOrTarget.relayURL || "",
              lanTargets: rawOrTarget.lanTargets || [],
              connectCode: rawOrTarget.connectCode,
            }) || "",
          )
        : null;
  if (full) {
    const sid = pairingServerID(full.connectCode);
    const parts = [];
    if (full.relayURL) {
      parts.push(`r=${encodeURIComponent(full.relayURL)}`);
      parts.push("k=***");
      parts.push("e2e=1");
      for (const l of full.lanTargets) parts.push(`l=${encodeURIComponent(l)}`);
    } else {
      for (const l of full.lanTargets) parts.push(`l=${encodeURIComponent(l)}`);
      parts.push("k=***");
      parts.push("e2e=1");
    }
    if (sid) parts.push(`id=${sid}`);
    return `morph://connect?${parts.join("&")}`;
  }
  const existing = typeof rawOrTarget === "string" ? parseRedactedPairingURI(rawOrTarget) : null;
  return existing ? existing.uri : "";
}

export function parseRedactedPairingURI(raw) {
  if (typeof raw !== "string") return null;
  const text = raw.trim();
  if (!text || text.length > 2048 || /[\s\u0000-\u001f\u007f]/.test(text)) return null;
  const match = /^morph:\/\/connect\?([^#]+)$/i.exec(text);
  if (!match) return null;
  let params;
  try {
    params = new URLSearchParams(match[1]);
  } catch {
    return null;
  }
  if (params.get("e2e") !== "1") return null;
  const k = params.get("k") || "";
  if (!/^\*{3,}$/.test(k)) return null;

  let relayURL = "";
  const rRaw = params.get("r");
  if (rRaw !== null && rRaw.trim() !== "") {
    const norm = normalizeRelayBase(rRaw);
    if (!norm) return null;
    relayURL = norm;
  }

  const lanTargets = [];
  const seen = new Set();
  for (const lRaw of params.getAll("l")) {
    if (!lRaw || !lRaw.trim()) continue;
    const norm = normalizeLANTarget(lRaw);
    if (!norm) return null;
    if (!seen.has(norm)) {
      seen.add(norm);
      lanTargets.push(norm);
    }
  }
  if (!relayURL && lanTargets.length === 0) return null;

  const idRaw = (params.get("id") || "").trim().toLowerCase();
  if (idRaw && !/^[0-9a-f]{16}$/.test(idRaw)) return null;

  const parts = [];
  if (relayURL) {
    parts.push(`r=${encodeURIComponent(relayURL)}`);
    parts.push("k=***");
    parts.push("e2e=1");
    for (const l of lanTargets) parts.push(`l=${encodeURIComponent(l)}`);
  } else {
    for (const l of lanTargets) parts.push(`l=${encodeURIComponent(l)}`);
    parts.push("k=***");
    parts.push("e2e=1");
  }
  if (idRaw) parts.push(`id=${idRaw}`);
  return {
    relayURL,
    lanTargets,
    serverID: idRaw,
    uri: `morph://connect?${parts.join("&")}`,
    redacted: true,
  };
}

export function isRedactedPairingURI(raw) {
  return parseRedactedPairingURI(raw) !== null;
}

export function redactPairingURI(raw) {
  return String(raw || "")
    .replace(/([?&]k=)[^&#]*/gi, "$1***")
    .replace(/&id=[0-9a-f]{16}(?=&|$)/gi, "");
}

export function relayClientWSURL(relayURL, routingID) {
  const base = normalizeRelayBase(relayURL);
  if (!base || !validRoutingID(routingID)) return "";
  const wsBase = base.replace(/^http(s?):/i, "ws$1:");
  return `${wsBase}/v1/e2e/client?rid=${routingID}`;
}

export function lanClientWSURL(lanTarget, routingID) {
  const base = normalizeLANTarget(lanTarget);
  if (!base) return "";
  if (routingID && validRoutingID(routingID)) {
    return `${base}${LAN_ENDPOINT_PATH}?rid=${routingID}`;
  }
  return `${base}${LAN_ENDPOINT_PATH}`;
}

// ---------- Client Handshake & Multiplexed Session over WebSocket ----------

async function toBytesFromWSData(data) {
  if (data instanceof Uint8Array) return data;
  if (data instanceof ArrayBuffer) return new Uint8Array(data);
  if (ArrayBuffer.isView(data)) return new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
  if (typeof Blob !== "undefined" && data instanceof Blob) {
    return new Uint8Array(await data.arrayBuffer());
  }
  return null;
}

/**
 * Connects a WebSocket to wsURL and completes the 3-message morph-relay-e2e/v1 mutual ECDH handshake.
 * Resolves to an `E2EClientSession` once authenticated.
 */
export async function connectE2ESession(wsURL, connectCode, options = {}) {
  if (!validConnectCode(connectCode)) {
    throw new Error("invalid connect code");
  }
  const WebSocketImpl = options.WebSocket || globalThis.WebSocket;
  if (typeof WebSocketImpl !== "function") {
    throw new Error("WebSocket is unavailable");
  }
  const timeoutMs = Number(options.timeoutMs) > 0 ? Number(options.timeoutMs) : DEFAULT_HANDSHAKE_TIMEOUT_MS;
  const signal = options.signal || null;
  if (signal?.aborted) {
    throw new Error("aborted");
  }

  const c = getCrypto();
  const keyPair = await c.subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, false, ["deriveBits"]);
  const epkClient = new Uint8Array(await c.subtle.exportKey("raw", keyPair.publicKey));
  const nonceClient = new Uint8Array(HANDSHAKE_NONCE_BYTES);
  c.getRandomValues(nonceClient);

  const ws = new WebSocketImpl(wsURL);
  try {
    ws.binaryType = "arraybuffer";
  } catch {
    // Some custom WebSocket mocks omit binaryType setter.
  }

  return new Promise((resolve, reject) => {
    let settled = false;
    let session = null;
    let pendingHandshakeStep = null;

    const timer = setTimeout(() => {
      fail(new Error("handshake timeout"));
    }, timeoutMs);

    const onAbort = () => fail(new Error("aborted"));
    if (signal) {
      signal.addEventListener("abort", onAbort, { once: true });
    }

    const cleanupHandshake = () => {
      clearTimeout(timer);
      if (signal) signal.removeEventListener("abort", onAbort);
    };

    const fail = (err) => {
      if (settled) return;
      settled = true;
      cleanupHandshake();
      try {
        ws.close();
      } catch {
        // Ignore close errors.
      }
      reject(err);
    };

    ws.onopen = () => {
      if (settled) return;
      try {
        ws.send(
          JSON.stringify({
            t: "hi",
            epk: bytesToB64U(epkClient),
            n: bytesToB64U(nonceClient),
            bin: 1,
          }),
        );
      } catch (err) {
        fail(err);
      }
    };

    ws.onerror = () => {
      if (!settled) {
        fail(new Error("websocket connection failed"));
      }
    };

    ws.onclose = (ev) => {
      if (!settled) {
        const closeErr = new Error(`websocket closed (${ev?.code || 1006})`);
        if (pendingHandshakeStep) {
          void pendingHandshakeStep.finally(() => {
            if (!settled) fail(closeErr);
          });
          return;
        }
        fail(closeErr);
        return;
      }
      session?._handleTransportClose(ev?.code || 1006, ev?.reason || "");
    };

    ws.onmessage = (ev) => {
      if (settled && session) {
        void session._handleRawMessage(ev.data);
        return;
      }
      if (settled) return;
      const step = (async () => {
        try {
          if (typeof ev.data !== "string") {
            throw new E2EAuthError("unexpected binary frame during handshake");
          }
          const hostMsg = JSON.parse(ev.data);
          if (hostMsg?.t === "err") {
            if (
              hostMsg.message === "pairing-replaced" &&
              typeof hostMsg.proof === "string" &&
              (await verifyReplacedProof(connectCode, nonceClient, hostMsg.proof))
            ) {
              throw new PairingReplacedError();
            }
            throw new E2EAuthError();
          }
          if (hostMsg?.t !== "hi" || hostMsg?.bin !== 1) {
            throw new E2EAuthError("unexpected handshake response");
          }
          const epkHost = b64uToBytes(hostMsg.epk);
          const nonceHost = b64uToBytes(hostMsg.n);
          const gotCR = b64uToBytes(hostMsg.cr);
          if (
            !epkHost ||
            epkHost.length !== P256_UNCOMPRESSED_PUB_BYTES ||
            bytesToB64U(epkHost) !== hostMsg.epk ||
            !nonceHost ||
            nonceHost.length !== HANDSHAKE_NONCE_BYTES ||
            bytesToB64U(nonceHost) !== hostMsg.n ||
            !gotCR ||
            gotCR.length !== AEAD_KEY_BYTES ||
            bytesToB64U(gotCR) !== hostMsg.cr
          ) {
            throw new E2EAuthError("invalid handshake fields");
          }

          const dh = await computeECDH(keyPair.privateKey, epkHost);
          const transcript = await transcriptHash(epkClient, epkHost, nonceClient, nonceHost);
          const keys = await deriveSessionKeys(dh, connectCode, transcript);
          if (!constantTimeEqual(gotCR, keys.cr)) {
            throw new E2EAuthError();
          }

          const cipher = await CipherPair.create(keys.c2s, keys.s2c);
          ws.send(
            JSON.stringify({
              t: "ok",
              ci: bytesToB64U(keys.ci),
            }),
          );

          settled = true;
          cleanupHandshake();
          session = new E2EClientSession(ws, cipher, options.kind || "relay");
          resolve(session);
        } catch (err) {
          fail(err);
        }
      })();
      pendingHandshakeStep = step;
    };
  });
}

function quoteMultipartToken(value) {
  return String(value ?? "")
    .replace(/"/g, "%22")
    .replace(/\r/g, "%0D")
    .replace(/\n/g, "%0A");
}

/**
 * Encodes an RFC 7578 multipart/form-data payload directly into a Uint8Array without relying on
 * browser-only `Blob` or `Request` globals (which are absent in embedded `nsh-engine` runtimes).
 */
export function encodeMultipartFormData({ field, fields = {}, bytes, filename = "file", contentType = "application/octet-stream" }) {
  const randBytes = new Uint8Array(12);
  getCrypto().getRandomValues(randBytes);
  const boundary = `----MorphE2EBoundary${bytesToHex(randBytes)}`;
  const parts = [];
  for (const [k, v] of Object.entries(fields || {})) {
    if (v === undefined || v === null) continue;
    parts.push(
      utf8Bytes(
        `--${boundary}\r\nContent-Disposition: form-data; name="${quoteMultipartToken(k)}"\r\n\r\n${String(v)}\r\n`,
      ),
    );
  }
  const mime = String(contentType || "application/octet-stream").replace(/[\r\n]/g, "");
  parts.push(
    utf8Bytes(
      `--${boundary}\r\nContent-Disposition: form-data; name="${quoteMultipartToken(field)}"; filename="${quoteMultipartToken(filename)}"\r\nContent-Type: ${mime}\r\n\r\n`,
    ),
  );
  parts.push(bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes || 0));
  parts.push(utf8Bytes(`\r\n--${boundary}--\r\n`));
  return {
    body: concatBytes(...parts),
    contentType: `multipart/form-data; boundary=${boundary}`,
  };
}

async function serializeFormDataInstance(form) {
  const iter =
    typeof form.entries === "function"
      ? form.entries()
      : typeof form[Symbol.iterator] === "function"
        ? form[Symbol.iterator]()
        : null;
  if (!iter) {
    if (typeof Request === "function") {
      const req = new Request("http://morph.e2e/__serialize__", { method: "POST", body: form });
      return {
        body: new Uint8Array(await req.arrayBuffer()),
        contentType: req.headers.get("content-type") || "",
      };
    }
    return { body: utf8Bytes(String(form)), contentType: "" };
  }
  const randBytes = new Uint8Array(12);
  getCrypto().getRandomValues(randBytes);
  const boundary = `----MorphE2EBoundary${bytesToHex(randBytes)}`;
  const parts = [];
  for (const [name, value] of iter) {
    if (value && typeof value === "object" && typeof value.arrayBuffer === "function") {
      const fileBytes = new Uint8Array(await value.arrayBuffer());
      const filename = typeof value.name === "string" && value.name ? value.name : "blob";
      const mime = (typeof value.type === "string" && value.type ? value.type : "application/octet-stream").replace(/[\r\n]/g, "");
      parts.push(
        utf8Bytes(
          `--${boundary}\r\nContent-Disposition: form-data; name="${quoteMultipartToken(name)}"; filename="${quoteMultipartToken(filename)}"\r\nContent-Type: ${mime}\r\n\r\n`,
        ),
      );
      parts.push(fileBytes);
      parts.push(utf8Bytes("\r\n"));
    } else {
      parts.push(
        utf8Bytes(
          `--${boundary}\r\nContent-Disposition: form-data; name="${quoteMultipartToken(name)}"\r\n\r\n${String(value ?? "")}\r\n`,
        ),
      );
    }
  }
  parts.push(utf8Bytes(`--${boundary}--\r\n`));
  return {
    body: concatBytes(...parts),
    contentType: `multipart/form-data; boundary=${boundary}`,
  };
}

async function normalizeFetchBodyToBytes(body, headersOut) {
  if (body === undefined || body === null) {
    return new Uint8Array(0);
  }
  if (typeof body === "string") {
    return utf8Bytes(body);
  }
  if (body instanceof Uint8Array) {
    return body;
  }
  if (body instanceof ArrayBuffer) {
    return new Uint8Array(body);
  }
  if (ArrayBuffer.isView(body)) {
    return new Uint8Array(body.buffer, body.byteOffset, body.byteLength);
  }
  if (typeof URLSearchParams !== "undefined" && body instanceof URLSearchParams) {
    if (!hasHeaderCaseInsensitive(headersOut, "Content-Type")) {
      headersOut["Content-Type"] = ["application/x-www-form-urlencoded;charset=UTF-8"];
    }
    return utf8Bytes(body.toString());
  }
  if (body && typeof body === "object" && typeof body.arrayBuffer === "function" && !(typeof FormData !== "undefined" && body instanceof FormData)) {
    if (typeof body.type === "string" && body.type && !hasHeaderCaseInsensitive(headersOut, "Content-Type")) {
      headersOut["Content-Type"] = [body.type];
    }
    return new Uint8Array(await body.arrayBuffer());
  }
  if (typeof FormData !== "undefined" && body instanceof FormData) {
    const serialized = await serializeFormDataInstance(body);
    if (serialized.contentType && !hasHeaderCaseInsensitive(headersOut, "Content-Type")) {
      headersOut["Content-Type"] = [serialized.contentType];
    }
    return serialized.body;
  }
  return utf8Bytes(String(body));
}

function hasHeaderCaseInsensitive(map, target) {
  const lower = target.toLowerCase();
  return Object.keys(map).some((k) => k.toLowerCase() === lower);
}

export class E2EClientSession {
  constructor(ws, cipher, kind = "relay") {
    this.ws = ws;
    this.cipher = cipher;
    this.kind = kind;
    this.closed = false;
    this.closeCode = 0;
    this.closeReason = "";
    this.nextStreamID = 1;
    this.httpStreams = new Map();
    this.wsStreams = new Map();
    this.closeListeners = new Set();
    this._sendChain = Promise.resolve();
    this._recvChain = Promise.resolve();
  }

  onClose(listener) {
    this.closeListeners.add(listener);
    return () => this.closeListeners.delete(listener);
  }

  activeStreamCount() {
    return this.httpStreams.size + this.wsStreams.size;
  }

  close(code = 1000, reason = "") {
    if (this.closed) return;
    this._handleTransportClose(code, reason);
    try {
      this.ws.close(code, reason);
    } catch {
      try {
        this.ws.close();
      } catch {
        // Ignore.
      }
    }
  }

  _handleTransportClose(code, reason) {
    if (this.closed) return;
    this.closed = true;
    this.closeCode = code || 1006;
    this.closeReason = reason || "";
    const err = new Error(`E2EE session closed (${this.closeCode})`);
    err.closeCode = this.closeCode;

    for (const st of this.httpStreams.values()) {
      st.fail(err);
    }
    this.httpStreams.clear();

    for (const wsSt of this.wsStreams.values()) {
      wsSt._onRemoteClose(this.closeCode, this.closeReason);
    }
    this.wsStreams.clear();

    for (const fn of this.closeListeners) {
      try {
        fn(this.closeCode, this.closeReason);
      } catch {
        // Ignore listener error.
      }
    }
  }

  _sendInner(headerObj, payloadBytes) {
    if (this.closed) {
      return Promise.reject(new Error("E2EE session is closed"));
    }
    const op = this._sendChain.then(async () => {
      if (this.closed) throw new Error("E2EE session is closed");
      const inner = encodeInnerFrame(headerObj, payloadBytes);
      const sealed = await this.cipher.seal(inner);
      this.ws.send(sealed);
    });
    this._sendChain = op.catch(() => {});
    return op;
  }

  _handleRawMessage(rawData) {
    if (this.closed) return Promise.resolve();
    const op = this._recvChain.then(() => this._processRawMessage(rawData));
    this._recvChain = op.catch(() => {});
    return op;
  }

  async _processRawMessage(rawData) {
    if (this.closed) return;
    const bin = await toBytesFromWSData(rawData);
    if (!bin) return; // Non-binary frames post-handshake are ignored.
    const pt = await this.cipher.open(bin);
    if (!pt || this.closed) return;
    let decoded;
    try {
      decoded = decodeInnerFrame(pt);
    } catch {
      return;
    }
    this._dispatchInner(decoded.header, decoded.payload);
  }

  _dispatchInner(hdr, payload) {
    if (!hdr || typeof hdr.t !== "string") return;
    const id = hdr.id >>> 0;
    switch (hdr.t) {
      case "hack": {
        const st = this.httpStreams.get(id);
        if (st && Number(hdr.n) > 0) st.addCredit(Number(hdr.n));
        break;
      }
      case "hres": {
        const st = this.httpStreams.get(id);
        if (st) st.onResponseHeader(hdr);
        break;
      }
      case "hchunk": {
        const st = this.httpStreams.get(id);
        if (st && payload.length > 0) {
          st.onChunk(new Uint8Array(payload));
          void this._sendInner({ t: "hrack", id, n: payload.length }).catch(() => {});
        }
        break;
      }
      case "hend": {
        const st = this.httpStreams.get(id);
        if (st) {
          this.httpStreams.delete(id);
          st.onEnd(hdr.err || "");
        }
        break;
      }
      case "wopened": {
        const wsSt = this.wsStreams.get(id);
        if (wsSt) wsSt._onOpened(hdr.protocol || "");
        break;
      }
      case "wmsg": {
        const wsSt = this.wsStreams.get(id);
        if (wsSt) wsSt._onMessage(Boolean(hdr.bin), new Uint8Array(payload));
        break;
      }
      case "wclose": {
        const wsSt = this.wsStreams.get(id);
        if (wsSt) {
          this.wsStreams.delete(id);
          wsSt._onRemoteClose(hdr.code || 1000, hdr.reason || "");
        }
        break;
      }
    }
  }

  async fetch(pathOrURL, options = {}) {
    if (this.closed) {
      throw new Error("E2EE session is closed");
    }
    let reqPath = String(pathOrURL || "/");
    if (/^[a-z][a-z0-9+.-]*:\/\//i.test(reqPath)) {
      const u = new URL(reqPath);
      reqPath = `${u.pathname || "/"}${u.search || ""}`;
    } else if (!reqPath.startsWith("/")) {
      reqPath = `/${reqPath}`;
    }

    const signal = options.signal || null;
    if (signal?.aborted) {
      throw new Error("aborted");
    }

    const method = String(options.method || "GET").toUpperCase();
    const hdrMap = {};
    if (options.headers) {
      const entries =
        typeof Headers !== "undefined" && options.headers instanceof Headers
          ? [...options.headers.entries()]
          : Object.entries(options.headers);
      for (const [k, v] of entries) {
        if (v === undefined || v === null) continue;
        hdrMap[k] = Array.isArray(v) ? v.map(String) : [String(v)];
      }
    }
    const bodyBytes = await normalizeFetchBodyToBytes(options.body, hdrMap);
    const id = this.nextStreamID++;

    return new Promise((resolve, reject) => {
      let status = 200;
      let respHeaders = {};
      const chunks = [];
      let credit = MUX_INITIAL_WINDOW;
      const creditWaiters = [];
      let finished = false;

      const onAbort = () => {
        if (finished) return;
        this.httpStreams.delete(id);
        void this._sendInner({ t: "hcancel", id }).catch(() => {});
        st.fail(new Error("aborted"));
      };
      if (signal) {
        signal.addEventListener("abort", onAbort, { once: true });
      }

      const cleanupAbort = () => {
        if (signal) signal.removeEventListener("abort", onAbort);
      };

      const st = {
        addCredit(n) {
          credit += n;
          while (credit > 0 && creditWaiters.length > 0) {
            const w = creditWaiters.shift();
            w();
          }
        },
        waitForCredit() {
          if (finished) return Promise.reject(new Error("canceled"));
          if (credit > 0) return Promise.resolve();
          return new Promise((res) => creditWaiters.push(res));
        },
        onResponseHeader(hdr) {
          status = Number(hdr.status) || 200;
          respHeaders = hdr.headers || {};
        },
        onChunk(u8) {
          chunks.push(u8);
        },
        onEnd(errText) {
          if (finished) return;
          finished = true;
          cleanupAbort();
          while (creditWaiters.length > 0) creditWaiters.shift()();
          if (errText) {
            reject(new Error(errText));
            return;
          }
          try {
            const full = concatBytes(...chunks);
            resolve(buildFetchResponse(status, respHeaders, full));
          } catch (err) {
            reject(err);
          }
        },
        fail(err) {
          if (finished) return;
          finished = true;
          cleanupAbort();
          while (creditWaiters.length > 0) creditWaiters.shift()();
          reject(err);
        },
      };

      this.httpStreams.set(id, st);

      (async () => {
        try {
          await this._sendInner({
            t: "hreq",
            id,
            method,
            path: reqPath,
            headers: hdrMap,
          });
          let offset = 0;
          while (offset < bodyBytes.length && !finished) {
            await st.waitForCredit();
            if (finished) return;
            const take = Math.min(MUX_CHUNK_SIZE, credit, bodyBytes.length - offset);
            credit -= take;
            await this._sendInner({ t: "hbody", id }, bodyBytes.subarray(offset, offset + take));
            offset += take;
          }
          if (!finished) {
            await this._sendInner({ t: "hreqend", id });
          }
        } catch (err) {
          this.httpStreams.delete(id);
          st.fail(err);
        }
      })();
    });
  }

  openWebSocket(pathOrURL, protocols) {
    let wsPath = String(pathOrURL || "/");
    if (/^[a-z][a-z0-9+.-]*:\/\//i.test(wsPath)) {
      const u = new URL(wsPath);
      wsPath = `${u.pathname || "/"}${u.search || ""}`;
    } else if (!wsPath.startsWith("/")) {
      wsPath = `/${wsPath}`;
    }
    const id = this.nextStreamID++;
    const protoList = Array.isArray(protocols) ? protocols : typeof protocols === "string" && protocols ? [protocols] : [];
    const inner = new InnerMultiplexedWebSocket(this, id, wsPath, protoList);
    this.wsStreams.set(id, inner);
    void this._sendInner({
      t: "wopen",
      id,
      path: wsPath,
      protocols: protoList.length > 0 ? protoList : undefined,
    }).catch(() => {
      this.wsStreams.delete(id);
      inner._onRemoteClose(1006, "connect failed");
    });
    return inner;
  }
}

const NULL_BODY_STATUSES = new Set([101, 204, 205, 304]);

function buildFetchResponse(status, rawHeadersMap, bodyBytes) {
  const flatHeaders = [];
  for (const [k, vals] of Object.entries(rawHeadersMap || {})) {
    if (Array.isArray(vals)) {
      for (const v of vals) flatHeaders.push([k, String(v)]);
    } else if (vals !== undefined && vals !== null) {
      flatHeaders.push([k, String(vals)]);
    }
  }
  const isNullBody = NULL_BODY_STATUSES.has(status);
  if (typeof Response === "function") {
    return new Response(isNullBody ? null : bodyBytes, { status, headers: flatHeaders });
  }
  const effectiveBytes = isNullBody ? new Uint8Array(0) : bodyBytes;
  const lowerMap = new Map();
  for (const [k, v] of flatHeaders) {
    const lk = k.toLowerCase();
    lowerMap.set(lk, lowerMap.has(lk) ? `${lowerMap.get(lk)}, ${v}` : v);
  }
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: "",
    headers: {
      get: (name) => lowerMap.get(String(name || "").toLowerCase()) ?? null,
    },
    text: async () => bytesToUtf8(effectiveBytes),
    json: async () => JSON.parse(bytesToUtf8(effectiveBytes)),
    arrayBuffer: async () =>
      effectiveBytes.buffer.slice(effectiveBytes.byteOffset, effectiveBytes.byteOffset + effectiveBytes.byteLength),
    blob: async () =>
      typeof Blob === "function"
        ? new Blob([effectiveBytes], { type: lowerMap.get("content-type") || "application/octet-stream" })
        : effectiveBytes,
  };
}

export class InnerMultiplexedWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;

  constructor(session, id, url, protocols) {
    this.CONNECTING = 0;
    this.OPEN = 1;
    this.CLOSING = 2;
    this.CLOSED = 3;
    this._session = session;
    this._id = id;
    this.url = url;
    this.protocol = "";
    this.binaryType = "arraybuffer";
    this.readyState = 0;
    this.onopen = null;
    this.onmessage = null;
    this.onerror = null;
    this.onclose = null;
    this._listeners = { open: new Set(), message: new Set(), error: new Set(), close: new Set() };
    this._requestedProtocols = protocols;
  }

  addEventListener(type, fn) {
    this._listeners[type]?.add(fn);
  }

  removeEventListener(type, fn) {
    this._listeners[type]?.delete(fn);
  }

  _emit(type, ev) {
    const handler = this[`on${type}`];
    if (typeof handler === "function") {
      try {
        handler.call(this, ev);
      } catch {
        // Ignore user callback errors.
      }
    }
    const set = this._listeners[type];
    if (set) {
      for (const fn of [...set]) {
        try {
          fn.call(this, ev);
        } catch {
          // Ignore.
        }
      }
    }
  }

  _onOpened(protocol) {
    if (this.readyState !== 0) return;
    this.readyState = 1;
    this.protocol = protocol || "";
    this._emit("open", { type: "open", target: this });
  }

  _onMessage(isBin, bytes) {
    if (this.readyState !== 1) return;
    let data;
    if (!isBin) {
      data = bytesToUtf8(bytes);
    } else if (this.binaryType === "blob" && typeof Blob !== "undefined") {
      data = new Blob([bytes]);
    } else {
      data = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
    }
    this._emit("message", { type: "message", data, target: this });
  }

  _onRemoteClose(code, reason) {
    if (this.readyState === 3) return;
    const wasConnecting = this.readyState === 0;
    this.readyState = 3;
    if (wasConnecting) {
      this._emit("error", { type: "error", target: this });
    }
    this._emit("close", { type: "close", code: code || 1000, reason: reason || "", wasClean: code === 1000, target: this });
  }

  send(data) {
    if (this.readyState !== 1) {
      throw new Error("WebSocket is not open");
    }
    if (typeof data === "string") {
      void this._session._sendInner({ t: "wmsg", id: this._id, bin: false }, utf8Bytes(data)).catch(() => {});
      return;
    }
    let bytes;
    if (data instanceof Uint8Array) bytes = data;
    else if (data instanceof ArrayBuffer) bytes = new Uint8Array(data);
    else if (ArrayBuffer.isView(data)) bytes = new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
    else bytes = utf8Bytes(String(data));
    void this._session._sendInner({ t: "wmsg", id: this._id, bin: true }, bytes).catch(() => {});
  }

  close(code = 1000, reason = "") {
    if (this.readyState === 2 || this.readyState === 3) return;
    this.readyState = 2;
    this._session.wsStreams.delete(this._id);
    void this._session._sendInner({ t: "wclose", id: this._id, code, reason }).catch(() => {});
    this.readyState = 3;
    this._emit("close", { type: "close", code, reason, wasClean: true, target: this });
  }
}

// ---------- Persistent Client Transport Manager with Automatic LAN/Tailnet Direct Upgrade ----------

export class E2ETransportManager {
  constructor(pairingTarget, options = {}) {
    this.target = typeof pairingTarget === "string" ? parsePairingURI(pairingTarget) : pairingTarget;
    if (!this.target) {
      throw new Error("invalid pairing target");
    }
    this.options = options;
    this.activeSession = null;
    this.retiredSessions = new Set();
    this.connectingPromise = null;
    this.upgrading = false;
    this.pairingReplaced = false;
    this.deviceRevoked = false;
    this.closed = false;
    this.routingID = "";
    this._statusListeners = new Set();
  }

  onStatusChange(fn) {
    this._statusListeners.add(fn);
    return () => this._statusListeners.delete(fn);
  }

  _notifyStatus() {
    const st = this.status();
    for (const fn of this._statusListeners) {
      try {
        fn(st);
      } catch {
        // Ignore.
      }
    }
  }

  status() {
    if (this.pairingReplaced) return { state: "pairing-replaced", kind: "" };
    if (this.deviceRevoked) return { state: "device-revoked", kind: "" };
    if (this.closed) return { state: "closed", kind: "" };
    if (this.activeSession && !this.activeSession.closed) {
      return { state: "ready", kind: this.activeSession.kind };
    }
    if (this.connectingPromise) return { state: "connecting", kind: "" };
    return { state: "idle", kind: "" };
  }

  close() {
    this.closed = true;
    if (this.activeSession) {
      this.activeSession.close();
      this.activeSession = null;
    }
    for (const s of this.retiredSessions) {
      s.close();
    }
    this.retiredSessions.clear();
    this._notifyStatus();
  }

  async ensureSession(options = {}) {
    if (this.closed) throw new Error("transport closed");
    if (this.pairingReplaced) throw new PairingReplacedError();
    if (this.deviceRevoked) throw new E2EAuthError("device-revoked");
    if (this.activeSession && !this.activeSession.closed) {
      return this.activeSession;
    }
    if (this.connectingPromise) {
      return this.connectingPromise;
    }
    this.connectingPromise = this._connectInitial(options).finally(() => {
      this.connectingPromise = null;
      this._notifyStatus();
    });
    this._notifyStatus();
    return this.connectingPromise;
  }

  async _connectInitial(options = {}) {
    if (!this.routingID) {
      this.routingID = await deriveRoutingID(this.target.connectCode);
    }
    const { relayURL, lanTargets, connectCode } = this.target;
    let lastErr = null;

    if (relayURL) {
      const wsURL = relayClientWSURL(relayURL, this.routingID);
      try {
        const sess = await connectE2ESession(wsURL, connectCode, {
          WebSocket: this.options.WebSocket,
          timeoutMs: options.timeoutMs || this.options.handshakeTimeoutMs || DEFAULT_HANDSHAKE_TIMEOUT_MS,
          signal: options.signal,
          kind: "relay",
        });
        this._installSession(sess);
        // Trigger background LAN/Tailnet direct upgrade probe without blocking current request!
        void this._attemptDirectUpgrade(sess);
        return sess;
      } catch (err) {
        if (err instanceof PairingReplacedError) {
          this.pairingReplaced = true;
          throw err;
        }
        if (err instanceof E2EAuthError) {
          throw err;
        }
        lastErr = err;
      }
    }

    // Either LAN-only mode, or Relay was unreachable and URI includes LAN fallback hints.
    for (const lan of lanTargets) {
      const wsURL = lanClientWSURL(lan, this.routingID);
      try {
        const sess = await connectE2ESession(wsURL, connectCode, {
          WebSocket: this.options.WebSocket,
          timeoutMs: options.timeoutMs || this.options.lanProbeTimeoutMs || DEFAULT_LAN_PROBE_TIMEOUT_MS,
          signal: options.signal,
          kind: "lan",
        });
        this._installSession(sess);
        return sess;
      } catch (err) {
        if (err instanceof PairingReplacedError) {
          this.pairingReplaced = true;
          throw err;
        }
        if (err instanceof E2EAuthError) {
          throw err;
        }
        lastErr = err;
      }
    }

    throw lastErr || new Error("failed to connect E2EE session");
  }

  _installSession(sess) {
    const prev = this.activeSession;
    this.activeSession = sess;

    sess.onClose((code) => {
      if (code === 4001) {
        this.deviceRevoked = true;
      } else if (code === 4002) {
        // Pairing code was rotated: clear active session so next call checks retired proof or re-handshakes.
      }
      if (this.activeSession === sess) {
        this.activeSession = null;
        this._notifyStatus();
      }
      this.retiredSessions.delete(sess);
    });

    if (prev && prev !== sess && !prev.closed) {
      if (prev.activeStreamCount() === 0) {
        prev.close(1000, "upgraded");
      } else {
        this.retiredSessions.add(prev);
        // Let in-flight streams drain, closing once idle (or after 30s).
        const checkDrain = setInterval(() => {
          if (prev.closed || prev.activeStreamCount() === 0) {
            clearInterval(checkDrain);
            this.retiredSessions.delete(prev);
            prev.close(1000, "upgraded");
          }
        }, 500);
        if (typeof checkDrain?.unref === "function") checkDrain.unref();
      }
    }
    this._notifyStatus();
  }

  async _attemptDirectUpgrade(relaySession) {
    if (this.upgrading || this.closed || this.options.disableLANUpgrade) return;
    if (this.activeSession !== relaySession || relaySession.kind !== "relay") return;
    this.upgrading = true;
    try {
      const resp = await relaySession.fetch(LAN_DISCOVERY_PATH, { method: "GET" });
      if (!resp.ok || this.closed || this.activeSession !== relaySession) return;
      const info = await resp.json();
      const port = Number(info?.port) || 0;
      if (port <= 0) return;

      const hosts = Array.isArray(info?.hosts) ? info.hosts : [];
      const tailnet = Array.isArray(info?.tailnet) ? info.tailnet : [];
      const probeTimeout = Number(this.options.lanProbeTimeoutMs) > 0 ? Number(this.options.lanProbeTimeoutMs) : DEFAULT_LAN_PROBE_TIMEOUT_MS;

      // Probe physical LAN hosts first, then Tailnet candidates (~1.5s timeout each).
      const ordered = [
        ...hosts.map((h) => ({ host: String(h || "").trim(), kind: "lan" })),
        ...tailnet.map((h) => ({ host: String(h || "").trim(), kind: "tailnet" })),
      ].filter((item) => item.host);

      const seen = new Set();
      for (const item of ordered) {
        if (this.closed || this.activeSession !== relaySession) return;
        const formattedHost = item.host.includes(":") && !item.host.startsWith("[") ? `[${item.host}]` : item.host;
        const target = `ws://${formattedHost}:${port}`;
        if (seen.has(target)) continue;
        seen.add(target);
        const wsURL = lanClientWSURL(target, this.routingID);
        if (!wsURL) continue;
        try {
          const directSess = await connectE2ESession(wsURL, this.target.connectCode, {
            WebSocket: this.options.WebSocket,
            timeoutMs: probeTimeout,
            kind: item.kind,
          });
          if (this.closed || this.activeSession !== relaySession) {
            directSess.close();
            return;
          }
          this._installSession(directSess);
          return;
        } catch (err) {
          if (err instanceof PairingReplacedError) {
            this.pairingReplaced = true;
            relaySession.close();
            return;
          }
          // Unreachable LAN/Tailnet candidate: keep Relay session active and try next candidate.
        }
      }
    } catch {
      // /__morph_lan__ discovery failed; stay on Relay cleanly.
    } finally {
      this.upgrading = false;
    }
  }

  async fetch(pathOrURL, options = {}) {
    const sess = await this.ensureSession({ signal: options.signal });
    try {
      return await sess.fetch(pathOrURL, options);
    } catch (err) {
      // If a direct LAN/Tailnet socket just dropped before receiving a response on an idempotent GET/HEAD,
      // seamlessly fall back to Relay once!
      const method = String(options.method || "GET").toUpperCase();
      if (
        (sess.kind === "lan" || sess.kind === "tailnet") &&
        sess.closed &&
        !this.closed &&
        !this.pairingReplaced &&
        !this.deviceRevoked &&
        (method === "GET" || method === "HEAD")
      ) {
        const fallback = await this.ensureSession({ signal: options.signal });
        return fallback.fetch(pathOrURL, options);
      }
      throw err;
    }
  }

  openWebSocket(pathOrURL, protocols) {
    // WebSocket constructor is synchronous in browser APIs: create a proxy WebSocket that awaits ensureSession()
    // if not yet connected, or opens immediately on activeSession!
    if (this.activeSession && !this.activeSession.closed) {
      return this.activeSession.openWebSocket(pathOrURL, protocols);
    }
    return new DeferredE2EWebSocket(this, pathOrURL, protocols);
  }
}

class DeferredE2EWebSocket {
  constructor(manager, url, protocols) {
    this.CONNECTING = 0;
    this.OPEN = 1;
    this.CLOSING = 2;
    this.CLOSED = 3;
    this.url = url;
    this.protocol = "";
    this.binaryType = "arraybuffer";
    this.readyState = 0;
    this.onopen = null;
    this.onmessage = null;
    this.onerror = null;
    this.onclose = null;
    this._inner = null;
    this._closedEarly = false;
    this._listeners = { open: new Set(), message: new Set(), error: new Set(), close: new Set() };

    manager
      .ensureSession()
      .then((sess) => {
        if (this._closedEarly) return;
        const inner = sess.openWebSocket(url, protocols);
        inner.binaryType = this.binaryType;
        this._inner = inner;
        inner.onopen = (ev) => {
          this.readyState = 1;
          this.protocol = inner.protocol;
          this._emit("open", ev);
        };
        inner.onmessage = (ev) => this._emit("message", ev);
        inner.onerror = (ev) => this._emit("error", ev);
        inner.onclose = (ev) => {
          this.readyState = 3;
          this._emit("close", ev);
        };
      })
      .catch(() => {
        if (this._closedEarly) return;
        this.readyState = 3;
        this._emit("error", { type: "error", target: this });
        this._emit("close", { type: "close", code: 1006, reason: "connect failed", wasClean: false, target: this });
      });
  }

  addEventListener(type, fn) {
    this._listeners[type]?.add(fn);
  }

  removeEventListener(type, fn) {
    this._listeners[type]?.delete(fn);
  }

  _emit(type, ev) {
    const h = this[`on${type}`];
    if (typeof h === "function") h.call(this, ev);
    for (const fn of this._listeners[type] || []) fn.call(this, ev);
  }

  send(data) {
    if (!this._inner || this.readyState !== 1) throw new Error("WebSocket is not open");
    this._inner.send(data);
  }

  close(code = 1000, reason = "") {
    this._closedEarly = true;
    if (this._inner) {
      this._inner.close(code, reason);
      this.readyState = 3;
      return;
    }
    if (this.readyState === 3) return;
    this.readyState = 3;
    this._emit("close", { type: "close", code, reason, wasClean: true, target: this });
  }
}
