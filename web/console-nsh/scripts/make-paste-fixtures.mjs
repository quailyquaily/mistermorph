// Writes what the paste tests in Chrome need and git ignores. scripts/test.sh runs this first; run it
// by hand before running one of those test files alone.
// - tests/fixtures/paste/large/ (tests/chat-image-paste-web.test.tsx, FT197): a valid 19 MiB PNG
//   (tests/fixtures/paste/red.png with a private ancillary chunk of padding, which decoders skip). The
//   same bytes every time.
// - tests/fixtures/paste-page/host.js (tests/web/chat-paste-reads.test.tsx, FT205): the console's
//   host.js as it is, under a `createHost` that can make the page's reads of files wait for the test.
import { mkdirSync, readFileSync, writeFileSync, existsSync, statSync } from "node:fs";
import { crc32 } from "node:zlib";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const app = join(dirname(fileURLToPath(import.meta.url)), "..");
const host = readFileSync(join(app, "host.js"), "utf8");
const pageHost = host.replace("export function createHost(", "function consoleHost(");
if (pageHost === host) throw new Error("host.js: no createHost");
writeFileSync(
  join(app, "tests/fixtures/paste-page/host.js"),
  `// Written by scripts/make-paste-fixtures.mjs from host.js.
${pageHost}
export function createHost(player) {
  const read = Blob.prototype.arrayBuffer;
  const held = [];
  let hold = false;
  Blob.prototype.arrayBuffer = function () {
    if (!hold || !(this instanceof File)) return read.call(this);
    return new Promise((resolve, reject) => held.push({ resolve, reject })).then(() => read.call(this));
  };
  const host = consoleHost(player);
  return {
    ...host,
    call(name, args) {
      if (name === "morph.test.hold") return void (hold = true);
      if (name !== "morph.test.read") return host.call(name, args);
      const [next] = held.splice(args.at, 1);
      if (args.fail) next?.reject(new DOMException("gone", "NotReadableError"));
      else next?.resolve();
    },
  };
}
`,
);

const SIZE = 19 * 1024 * 1024;
const out = join(app, "tests/fixtures/paste/large/photo-19MiB.png");
if (existsSync(out) && statSync(out).size === SIZE) process.exit(0);

const small = readFileSync(join(app, "tests/fixtures/paste/red.png"));
const iend = small.subarray(small.length - 12);
const body = small.subarray(0, small.length - 12);
const data = Buffer.alloc(SIZE - small.length - 12);
for (let i = 0; i < data.length; i++) data[i] = 97 + (i % 26);
const type = Buffer.from("ftPd");
const head = Buffer.alloc(8);
head.writeUInt32BE(data.length, 0);
type.copy(head, 4);
const crc = Buffer.alloc(4);
crc.writeUInt32BE(crc32(data, crc32(type)) >>> 0, 0);
mkdirSync(dirname(out), { recursive: true });
writeFileSync(out, Buffer.concat([body, head, data, crc, iend]));
if (statSync(out).size !== SIZE) throw new Error("wrong size");
