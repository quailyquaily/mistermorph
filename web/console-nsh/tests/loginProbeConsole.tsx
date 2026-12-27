// A test entry (tests/harness.ts `openConsole({ loginProbe: true })`): the console, telling the test
// where the login card's parts are (`morph.fixture.login`: { part, x, y, w, h }, each in its
// parent; pages/login/LoginPage.tsx) and standing in for the QR scanner's page, which a headless
// web view does not run (lib/qrScannerPage.js; its own test is lib/qrScannerPage.test.mjs).
// `app.host.send("morph.fixture.scan.say", { message })` speaks as the newest scan's page would
// (`scan`: an earlier one, from 0), and `app.host.send("morph.fixture.scans")` is answered with a
// `morph.fixture.scans` post: every scan so far, its state and what its page was told.
// `app.host.send("morph.fixture.navigate", { to })` leaves for another page, as a link would.
import { host } from "nsh";
import {
  b64uToBytes,
  bytesToB64U,
  CipherPair,
  computeECDH,
  computeReplacedProof,
  constantTimeEqual,
  decodeInnerFrame,
  deriveRoutingID,
  deriveSessionKeys,
  encodeInnerFrame,
  transcriptHash,
} from "../lib/core/relayE2E.js";
import { setE2EWebSocketFactory } from "../lib/e2eTransport";
import { type Scan, watchScans } from "../lib/qrScan";
import { watchLoginLayout } from "../pages/login/LoginPage";
import { navigate } from "../lib/router";
import "../App";

const scans: { scan: Scan; told: string[]; attached: boolean }[] = [];

watchLoginLayout((part, frame) =>
  host.post("morph.fixture.login", { part, x: frame.origin.x, y: frame.origin.y, w: frame.size.width, h: frame.size.height }),
);
watchScans((scan) => {
  const entry = { scan, told: [] as string[], attached: false };
  scans.push(entry);
  // What the web view's page is told goes through here on its way to the web view.
  const attach = scan.attach;
  scan.attach = (post) => {
    entry.attached = true;
    attach((message) => {
      entry.told.push(message);
      post(message);
    });
  };
});
host.on("morph.fixture.scan.say", (data) => {
  const { message, scan } = (data || {}) as { message?: unknown; scan?: number };
  const entry = scans[scan ?? scans.length - 1];
  entry?.scan.receive(typeof message === "string" ? message : JSON.stringify(message));
});
host.on("morph.fixture.scans", () =>
  host.post(
    "morph.fixture.scans",
    scans.map((entry) => ({ state: entry.scan.state(), told: [...entry.told], attached: entry.attached })),
  ),
);
host.on("morph.fixture.navigate", (data) => void navigate(String((data as { to?: unknown })?.to || "/")));

let e2eFixture: { activeCode: string; retiredCodes: string[] } | null = null;

class FixtureE2EWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;

  url: string;
  binaryType = "arraybuffer";
  readyState = 0;
  onopen: ((ev?: any) => void) | null = null;
  onmessage: ((ev: { data: any }) => void) | null = null;
  onerror: ((ev?: any) => void) | null = null;
  onclose: ((ev: { code: number; reason: string }) => void) | null = null;
  private _onClientData: (data: any) => Promise<void>;
  private _chain: Promise<void> = Promise.resolve();

  constructor(url: string) {
    this.url = url;
    this._onClientData = createFixtureResponder(this);
    queueMicrotask(() => {
      if (this.readyState === 0) {
        this.readyState = 1;
        this.onopen?.({});
      }
    });
  }

  send(data: any) {
    if (this.readyState !== 1) return;
    this._chain = this._chain
      .then(() => this._onClientData(data))
      .catch((err) => {
        console.warn("FixtureE2EWebSocket responder error:", (err as Error)?.message || err);
      });
  }

  close(code = 1000, reason = "") {
    if (this.readyState === 3) return;
    this.readyState = 3;
    queueMicrotask(() => this.onclose?.({ code, reason }));
  }
}

function createFixtureResponder(ws: FixtureE2EWebSocket) {
  let state = "expect_hi";
  let cipher: any = null;
  let expectedCI: Uint8Array | null = null;
  const reqs = new Map<string, { header: any; chunks: Uint8Array[] }>();

  const drop = (code = 1000, reason = "") => {
    if (ws.readyState === 3) return;
    ws.readyState = 3;
    ws.onclose?.({ code, reason });
  };

  return async (data: any) => {
    if (ws.readyState !== 1 || !e2eFixture) {
      drop(1006, "offline");
      return;
    }
    if (state === "expect_hi") {
      const hi = JSON.parse(String(data));
      const epkClient = b64uToBytes(hi.epk)!;
      const nonceClient = b64uToBytes(hi.n)!;
      const parsed = new URL(ws.url);
      const rid = parsed.searchParams.get("rid") || "";

      for (const old of e2eFixture.retiredCodes) {
        if ((await deriveRoutingID(old)) === rid) {
          const proof = await computeReplacedProof(old, nonceClient);
          ws.onmessage?.({ data: JSON.stringify({ t: "err", message: "pairing-replaced", proof }) });
          drop(1000, "pairing-replaced");
          return;
        }
      }

      const kp = await globalThis.crypto.subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, false, ["deriveBits"]);
      const epkHost = new Uint8Array(await globalThis.crypto.subtle.exportKey("raw", kp.publicKey));
      const nonceHost = new Uint8Array(16);
      globalThis.crypto.getRandomValues(nonceHost);

      const dh = await computeECDH(kp.privateKey, epkClient);
      const tr = await transcriptHash(epkClient, epkHost, nonceClient, nonceHost);
      const keys = await deriveSessionKeys(dh, e2eFixture.activeCode, tr);
      expectedCI = keys.ci;
      cipher = await CipherPair.create(keys.s2c, keys.c2s);
      state = "expect_ok";
      ws.onmessage?.({
        data: JSON.stringify({
          t: "hi",
          epk: bytesToB64U(epkHost),
          n: bytesToB64U(nonceHost),
          cr: bytesToB64U(keys.cr),
          bin: 1,
        }),
      });
      return;
    }

    if (state === "expect_ok") {
      const ok = JSON.parse(String(data));
      const gotCI = b64uToBytes(ok.ci);
      if (!gotCI || !expectedCI || !constantTimeEqual(gotCI, expectedCI)) {
        drop(1008, "auth-failed");
        return;
      }
      state = "ready";
      return;
    }

    const pt = await cipher.open(data);
    if (!pt) return;
    const { header, payload } = decodeInnerFrame(pt);
    const sendInner = async (hdr: Record<string, unknown>, bodyBytes?: Uint8Array) => {
      if (ws.readyState !== 1) return;
      const sealed = await cipher.seal(encodeInnerFrame(hdr, bodyBytes));
      ws.onmessage?.({ data: sealed });
    };

    if (header.t === "hreq") {
      reqs.set(header.id, { header, chunks: [] });
    } else if (header.t === "hbody") {
      const req = reqs.get(header.id);
      if (req) {
        req.chunks.push(new Uint8Array(payload));
        await sendInner({ t: "hack", id: header.id, n: payload.length });
      }
    } else if (header.t === "hreqend") {
      const req = reqs.get(header.id);
      reqs.delete(header.id);
      if (!req) return;
      const sendJson = async (status: number, obj: unknown) => {
        const body = new TextEncoder().encode(JSON.stringify(obj));
        await sendInner({ t: "hres", id: header.id, status, headers: { "Content-Type": ["application/json"] } });
        await sendInner({ t: "hchunk", id: header.id }, body);
        await sendInner({ t: "hend", id: header.id });
      };
      const path = String(req.header.path || "");
      if (path === "/__morph_lan__") {
        await sendJson(200, { port: 23019, hosts: ["192.168.1.20"], tailnet: [] });
        return;
      }
      if (path === "/api/auth/config") {
        await sendJson(200, { password_required: false, e2e_paired: true });
        return;
      }
      if (path === "/api/auth/login") {
        await sendJson(200, { ok: true, access_token: "token-e2e-paired", expires_at: "2099-01-01T00:00:00Z", account: "console" });
        return;
      }
      // Forward all other inner HTTP requests to the test harness's http://console.test API stub!
      const total = req.chunks.reduce((acc, c) => acc + c.length, 0);
      const bodyBytes = new Uint8Array(total);
      let offset = 0;
      for (const c of req.chunks) {
        bodyBytes.set(c, offset);
        offset += c.length;
      }
      const flatHeaders: Record<string, string> = {};
      for (const [k, v] of Object.entries(req.header.headers || {})) {
        flatHeaders[k] = Array.isArray(v) ? String(v[0] || "") : String(v || "");
      }
      const method = String(req.header.method || "GET").toUpperCase();
      const resp = await fetch(`http://console.test${path}`, {
        method,
        headers: flatHeaders,
        body: method === "GET" || method === "HEAD" || total === 0 ? undefined : new TextDecoder().decode(bodyBytes),
      });
      const respBytes = new Uint8Array(await resp.arrayBuffer());
      const respHeaders: Record<string, string[]> = {};
      if (resp.headers && typeof resp.headers.forEach === "function") {
        resp.headers.forEach((value: string, key: string) => {
          respHeaders[key] = [value];
        });
      } else if (resp.headers && typeof (resp.headers as any).entries === "function") {
        for (const [key, value] of (resp.headers as any).entries()) {
          respHeaders[String(key)] = [String(value)];
        }
      }
      await sendInner({ t: "hres", id: header.id, status: resp.status, headers: respHeaders });
      if (respBytes.length > 0) {
        await sendInner({ t: "hchunk", id: header.id }, respBytes);
      }
      await sendInner({ t: "hend", id: header.id });
    } else if (header.t === "wopen") {
      await sendInner({ t: "wopened", id: header.id, protocol: "" });
    } else if (header.t === "wclose") {
      await sendInner({ t: "wclose", id: header.id, code: header.code || 1000, reason: "" });
    }
  };
}

host.on("morph.fixture.e2e.configure", (data) => {
  const cfg = (data || {}) as { activeCode?: string; retiredCodes?: string[] };
  if (!cfg.activeCode) {
    e2eFixture = null;
    setE2EWebSocketFactory(null);
    return;
  }
  e2eFixture = {
    activeCode: String(cfg.activeCode),
    retiredCodes: Array.isArray(cfg.retiredCodes) ? cfg.retiredCodes.map(String) : [],
  };
  setE2EWebSocketFactory(FixtureE2EWebSocket);
});
