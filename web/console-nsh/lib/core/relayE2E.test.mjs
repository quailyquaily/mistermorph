import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import {
  b64uToBytes,
  buildPairingURI,
  buildRedactedPairingRef,
  bytesToB64U,
  bytesToHex,
  bytesToUtf8,
  CipherPair,
  computeECDH,
  computeReplacedProof,
  constantTimeEqual,
  decodeInnerFrame,
  deriveRouting,
  deriveSessionKeys,
  E2EAuthError,
  E2ETransportManager,
  encodeInnerFrame,
  generateConnectCode,
  importP256PrivateKeyRaw,
  isRedactedPairingURI,
  PairingReplacedError,
  pairingServerID,
  parsePairingURI,
  parseRedactedPairingURI,
  redactPairingURI,
  ReplayWindow,
  sealWithCounter,
  transcriptHash,
  utf8Bytes,
  validConnectCode,
  verifyReplacedProof,
} from "./relayE2E.js";

const here = path.dirname(fileURLToPath(import.meta.url));
const vectorsPath = path.resolve(here, "../../../../internal/relaye2e/testdata/vectors.json");
const vectors = JSON.parse(fs.readFileSync(vectorsPath, "utf8"));

test("shared cross-language test vectors: HKDF routing ID, P-256 ECDH, key schedule, MITM, retired HMAC proof, AEAD, replay window, and URIs", async () => {
  // 1. Routing token and zero-knowledge routingID
  const routing = await deriveRouting(vectors.routing.connect_code);
  assert.equal(routing.routingToken, vectors.routing.routing_token);
  assert.equal(routing.routingID, vectors.routing.routing_id);

  // 2. Deterministic P-256 ECDH + transcript + HKDF session keys
  const hs = vectors.handshake;
  const epkClient = b64uToBytes(hs.client_epk_b64u);
  const epkHost = b64uToBytes(hs.host_epk_b64u);
  const nonceClient = b64uToBytes(hs.client_nonce_b64u);
  const nonceHost = b64uToBytes(hs.host_nonce_b64u);
  const clientPriv = await importP256PrivateKeyRaw(b64uToBytes(hs.client_priv_b64u), epkClient);
  const hostPriv = await importP256PrivateKeyRaw(b64uToBytes(hs.host_priv_b64u), epkHost);

  const dhClient = await computeECDH(clientPriv, epkHost);
  const dhHost = await computeECDH(hostPriv, epkClient);
  assert.equal(bytesToB64U(dhClient), hs.dh_b64u);
  assert.equal(bytesToB64U(dhHost), hs.dh_b64u);

  const tr = await transcriptHash(epkClient, epkHost, nonceClient, nonceHost);
  assert.equal(bytesToHex(tr), hs.transcript_hex);

  const keys = await deriveSessionKeys(dhClient, hs.connect_code, tr);
  assert.equal(bytesToB64U(keys.c2s), hs.c2s_b64u);
  assert.equal(bytesToB64U(keys.s2c), hs.s2c_b64u);
  assert.equal(bytesToB64U(keys.cr), hs.cr_b64u);
  assert.equal(bytesToB64U(keys.ci), hs.ci_b64u);

  // Wrong-code MITM produces distinct cr that fails constant-time verification
  const wrongKeys = await deriveSessionKeys(dhClient, hs.wrong_connect_code, tr);
  assert.equal(bytesToB64U(wrongKeys.cr), hs.wrong_cr_b64u);
  assert.equal(constantTimeEqual(wrongKeys.cr, keys.cr), false);

  // 3. Retired pairing code HMAC stand-down proof
  const ret = vectors.retired;
  const retNonce = b64uToBytes(ret.client_nonce_b64u);
  const retRouting = await deriveRouting(ret.old_connect_code);
  assert.equal(retRouting.routingID, ret.old_routing_id);
  const computedProof = await computeReplacedProof(ret.old_connect_code, retNonce);
  assert.equal(computedProof, ret.proof_b64u);
  assert.equal(await verifyReplacedProof(ret.old_connect_code, retNonce, ret.proof_b64u), true);
  assert.equal(await verifyReplacedProof(hs.connect_code, retNonce, ret.proof_b64u), false);
  assert.equal(await verifyReplacedProof(ret.old_connect_code, retNonce, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"), false);

  // 4. AEAD binary frames + inner mux frames + forged-frame non-advancement + replay drop
  const hostCipher = await CipherPair.create(keys.s2c, keys.c2s);
  const clientCipher = await CipherPair.create(keys.c2s, keys.s2c);

  // Inject forged high-counter frame before counter 0: must drop and NOT advance replay window!
  const forged = new Uint8Array(48);
  forged[8] = 0x00;
  forged[9] = 0x0f;
  forged[10] = 0x42;
  forged[11] = 0x3f; // counter = 999,999
  forged.fill(0xa5, 12);
  assert.equal(await hostCipher.open(forged), null);
  assert.equal(await clientCipher.open(forged), null);

  for (const af of vectors.aead_frames) {
    const expectedInner = b64uToBytes(af.inner_frame_b64u);
    const expectedCipher = b64uToBytes(af.cipher_frame_b64u);
    const keyBytes = af.direction === "c2s" ? keys.c2s : keys.s2c;
    const sealed = await sealWithCounter(keyBytes, BigInt(af.counter), expectedInner);
    assert.equal(bytesToB64U(sealed), af.cipher_frame_b64u);

    const receiver = af.direction === "c2s" ? hostCipher : clientCipher;
    const pt = await receiver.open(expectedCipher);
    assert.ok(pt !== null, `expected vector frame counter=${af.counter} to decrypt`);
    assert.equal(bytesToB64U(pt), af.inner_frame_b64u);

    // Exact replay is silently dropped
    assert.equal(await receiver.open(expectedCipher), null);

    const { header, payload } = decodeInnerFrame(pt);
    assert.equal(header.t, af.header.t);
    assert.equal(header.id, af.header.id);
    assert.equal(bytesToB64U(payload), af.payload_b64u);
  }

  // 5. 1024-bit DTLS replay window sequence trace
  const rw = new ReplayWindow();
  for (const step of vectors.replay_sequence) {
    assert.equal(rw.accept(BigInt(step.seq)), step.accept, `replay window seq=${step.seq}`);
  }

  // 6. Pairing URI parsing, building, and redaction
  const pRelay = parsePairingURI(vectors.pairing_uris.relay_and_lan);
  assert.ok(pRelay !== null);
  assert.equal(pRelay.relayURL, "https://relay.example.com");
  assert.equal(pRelay.connectCode, hs.connect_code);
  assert.deepEqual(pRelay.lanTargets, ["ws://192.168.1.42:23019"]);
  assert.ok(!redactPairingURI(pRelay.uri).includes(hs.connect_code));

  const pLAN = parsePairingURI(vectors.pairing_uris.lan_only);
  assert.ok(pLAN !== null);
  assert.equal(pLAN.relayURL, "");
  assert.deepEqual(pLAN.lanTargets, ["ws://192.168.1.42:23019", "ws://100.88.1.2:23019"]);

  for (const bad of vectors.pairing_uris.invalid) {
    assert.equal(parsePairingURI(bad), null, `expected invalid URI ${JSON.stringify(bad)} to be rejected`);
  }
});

// In-memory mock WebCrypto responder WebSocket factory to test full E2ETransportManager:
// handshake, wrong-code MITM, retired HMAC proof, multiplexed HTTP + WS, and automatic LAN direct upgrade + fallback.
function createMockE2ENetwork(serversByOrigin) {
  return class MockWebSocket {
    constructor(url) {
      this.url = url;
      this.binaryType = "arraybuffer";
      this.readyState = 0;
      this.onopen = null;
      this.onmessage = null;
      this.onerror = null;
      this.onclose = null;

      const parsed = new URL(url);
      const handler = serversByOrigin.get(`${parsed.protocol}//${parsed.host}`);
      if (!handler) {
        queueMicrotask(() => {
          this.readyState = 3;
          this.onerror?.({ type: "error" });
          this.onclose?.({ code: 1006, reason: "connection refused" });
        });
        return;
      }
      this._peer = handler(this, parsed);
    }

    send(data) {
      if (this.readyState !== 1) throw new Error("not open");
      queueMicrotask(() => this._peer?.onClientData(data));
    }

    close(code = 1000, reason = "") {
      if (this.readyState === 3) return;
      this.readyState = 3;
      queueMicrotask(() => {
        this._peer?.onClientClose?.(code, reason);
        this.onclose?.({ code, reason });
      });
    }
  };
}

function attachMockResponder(clientWS, { activeCode, retiredCode = "", wrongHostCode = "", label, lanInfo, onSocket }) {
  let state = "expect_hi";
  let cipher = null;
  let expectedCI = null;

  const peer = {
    dropServer(code = 1006, reason = "dropped") {
      if (clientWS.readyState === 3) return;
      clientWS.readyState = 3;
      clientWS.onclose?.({ code, reason });
    },
    async onClientData(data) {
      if (clientWS.readyState !== 1) return;
      if (state === "expect_hi") {
        const hi = JSON.parse(data);
        const epkClient = b64uToBytes(hi.epk);
        const nonceClient = b64uToBytes(hi.n);
        if (retiredCode) {
          const proof = await computeReplacedProof(retiredCode, nonceClient);
          clientWS.onmessage?.({
            data: JSON.stringify({ t: "err", message: "pairing-replaced", proof }),
          });
          peer.dropServer(1000, "pairing-replaced");
          return;
        }
        const hostCode = wrongHostCode || activeCode;
        const kp = await globalThis.crypto.subtle.generateKey({ name: "ECDH", namedCurve: "P-256" }, false, ["deriveBits"]);
        const epkHost = new Uint8Array(await globalThis.crypto.subtle.exportKey("raw", kp.publicKey));
        const nonceHost = new Uint8Array(16);
        globalThis.crypto.getRandomValues(nonceHost);

        const dh = await computeECDH(kp.privateKey, epkClient);
        const tr = await transcriptHash(epkClient, epkHost, nonceClient, nonceHost);
        const keys = await deriveSessionKeys(dh, hostCode, tr);
        expectedCI = keys.ci;
        cipher = await CipherPair.create(keys.s2c, keys.c2s);
        state = "expect_ok";
        clientWS.onmessage?.({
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
        const ok = JSON.parse(data);
        const gotCI = b64uToBytes(ok.ci);
        if (!gotCI || !constantTimeEqual(gotCI, expectedCI)) {
          peer.dropServer(1008, "auth-failed");
          return;
        }
        state = "ready";
        onSocket?.(peer);
        return;
      }

      // Ready: decrypt AEAD frame and answer inner mux HTTP & WS
      const pt = await cipher.open(data);
      if (!pt) return;
      const { header, payload } = decodeInnerFrame(pt);
      const sendInner = async (hdr, bodyBytes) => {
        if (clientWS.readyState !== 1) return;
        const inner = encodeInnerFrame(hdr, bodyBytes);
        const sealed = await cipher.seal(inner);
        clientWS.onmessage?.({ data: sealed });
      };

      if (header.t === "hreq") {
        peer._reqs = peer._reqs || new Map();
        peer._reqs.set(header.id, { header, chunks: [] });
      } else if (header.t === "hbody") {
        const req = peer._reqs?.get(header.id);
        if (req) {
          req.chunks.push(new Uint8Array(payload));
          await sendInner({ t: "hack", id: header.id, n: payload.length });
        }
      } else if (header.t === "hreqend") {
        const req = peer._reqs?.get(header.id);
        peer._reqs?.delete(header.id);
        if (!req) return;
        if (req.header.path === "/__morph_lan__") {
          const body = utf8Bytes(JSON.stringify(lanInfo || { port: 0, hosts: [], tailnet: [] }));
          await sendInner({ t: "hres", id: header.id, status: 200, headers: { "Content-Type": ["application/json"] } });
          await sendInner({ t: "hchunk", id: header.id }, body);
          await sendInner({ t: "hend", id: header.id });
          return;
        }
        const statusMatch = /^\/status\/(\d{3})$/.exec(String(req.header.path || ""));
        if (statusMatch) {
          const stCode = Number(statusMatch[1]);
          await sendInner({ t: "hres", id: header.id, status: stCode, headers: { ETag: ['"v1"'] } });
          await sendInner({ t: "hend", id: header.id });
          return;
        }
        let totalBytes = 0;
        for (const c of req.chunks) totalBytes += c.length;
        const body = utf8Bytes(JSON.stringify({ via: label, path: req.header.path, uploaded: totalBytes }));
        await sendInner({ t: "hres", id: header.id, status: 200, headers: { "Content-Type": ["application/json"] } });
        await sendInner({ t: "hchunk", id: header.id }, body);
        await sendInner({ t: "hend", id: header.id });
      } else if (header.t === "wopen") {
        await sendInner({ t: "wopened", id: header.id, protocol: "" });
      } else if (header.t === "wmsg") {
        const echo = utf8Bytes(`${label}:${bytesToUtf8(payload)}`);
        await sendInner({ t: "wmsg", id: header.id, bin: Boolean(header.bin) }, echo);
      } else if (header.t === "wclose") {
        await sendInner({ t: "wclose", id: header.id, code: header.code || 1000 });
      }
    },
  };

  queueMicrotask(() => {
    if (clientWS.readyState !== 0) return;
    clientWS.readyState = 1;
    clientWS.onopen?.({ type: "open" });
  });
  return peer;
}

test("E2ETransportManager: Relay E2EE -> automatic /__morph_lan__ direct LAN upgrade -> seamless fallback to Relay + inner WS + MITM/retired rejection", async () => {
  const code = generateConnectCode();
  assert.equal(validConnectCode(code), true);
  const wrongCode = generateConnectCode();

  let activeLANPeer = null;
  const servers = new Map();
  servers.set("wss://relay.example.com", (ws) =>
    attachMockResponder(ws, {
      activeCode: code,
      label: "relay",
      lanInfo: {
        port: 23019,
        hosts: ["unreachable.local", "192.168.1.50"],
        tailnet: ["100.88.1.2"],
      },
    }),
  );
  // 192.168.1.50:23019 is reachable on LAN! (unreachable.local is absent -> connection refused, skipped!)
  servers.set("ws://192.168.1.50:23019", (ws) =>
    attachMockResponder(ws, {
      activeCode: code,
      label: "lan-direct",
      onSocket: (p) => {
        activeLANPeer = p;
      },
    }),
  );

  const MockWS = createMockE2ENetwork(servers);
  const uri = buildPairingURI({ relayURL: "https://relay.example.com", connectCode: code });
  const mgr = new E2ETransportManager(uri, { WebSocket: MockWS, lanProbeTimeoutMs: 200 });

  // First request connects via Relay and triggers background /__morph_lan__ direct upgrade.
  const r1 = await mgr.fetch("/api/auth/config");
  const j1 = await r1.json();
  assert.ok(j1.via === "relay" || j1.via === "lan-direct");

  // Wait briefly for the background /__morph_lan__ probe to promote activeSession to LAN direct!
  const deadline = Date.now() + 2000;
  while (mgr.status().kind !== "lan" && Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 10));
  }
  assert.equal(mgr.status().state, "ready");
  assert.equal(mgr.status().kind, "lan");

  // Large upload (> 300 KiB, exercising 256 KiB hack flow credits) goes directly over LAN E2EE!
  const bigUpload = new Uint8Array(320 * 1024);
  const r2 = await mgr.fetch("/api/upload", { method: "POST", body: bigUpload });
  const j2 = await r2.json();
  assert.deepEqual(j2, { via: "lan-direct", path: "/api/upload", uploaded: 320 * 1024 });

  // Null-body HTTP statuses (204, 205, 304) settle cleanly with null body without throwing in Response constructor!
  for (const nullStatus of [204, 205, 304]) {
    const resp = await mgr.fetch(`/status/${nullStatus}`);
    assert.equal(resp.status, nullStatus);
    assert.equal(resp.headers.get("etag"), '"v1"');
    assert.equal(await resp.text(), "");
  }

  // Inner WebSocket over LAN E2EE works!
  const ws = mgr.openWebSocket("/api/stream/ws?ticket=t1&task_id=k1");
  const wsEcho = await new Promise((resolve, reject) => {
    ws.onopen = () => ws.send("ping");
    ws.onmessage = (ev) => resolve(ev.data);
    ws.onerror = () => reject(new Error("ws failed"));
  });
  assert.equal(wsEcho, "lan-direct:ping");
  ws.close();

  // Simulate Wi-Fi drop (remove LAN server & drop LAN socket): next fetch seamlessly falls back to Relay!
  servers.delete("ws://192.168.1.50:23019");
  activeLANPeer?.dropServer(1006, "wifi lost");
  const r3 = await mgr.fetch("/api/endpoints");
  const j3 = await r3.json();
  assert.equal(j3.via, "relay");
  mgr.close();

  // Wrong-code MITM on Relay is rejected with E2EAuthError
  const mitmServers = new Map([
    ["wss://mitm.example.com", (w) => attachMockResponder(w, { activeCode: code, wrongHostCode: wrongCode, label: "mitm" })],
  ]);
  const mitmMgr = new E2ETransportManager(buildPairingURI({ relayURL: "https://mitm.example.com", connectCode: code }), {
    WebSocket: createMockE2ENetwork(mitmServers),
  });
  await assert.rejects(() => mitmMgr.fetch("/api/auth/config"), E2EAuthError);

  // Retired code returns verified PairingReplacedError and enters pairing-replaced stand-down
  const retServers = new Map([
    ["wss://retired.example.com", (w) => attachMockResponder(w, { activeCode: wrongCode, retiredCode: code, label: "retired" })],
  ]);
  const retMgr = new E2ETransportManager(buildPairingURI({ relayURL: "https://retired.example.com", connectCode: code }), {
    WebSocket: createMockE2ENetwork(retServers),
  });
  await assert.rejects(() => retMgr.fetch("/api/auth/config"), PairingReplacedError);
  assert.equal(retMgr.status().state, "pairing-replaced");
});

test("Redacted pairing reference preserves server identity without exposing connectCode", () => {
  const code1 = generateConnectCode();
  const code2 = generateConnectCode();
  const uri1 = buildPairingURI({
    relayURL: "https://relay.example.com",
    connectCode: code1,
    lanTargets: ["ws://192.168.1.20:23019"],
  });
  const uri2 = buildPairingURI({
    relayURL: "https://relay.example.com",
    connectCode: code2,
    lanTargets: ["ws://192.168.1.20:23019"],
  });

  const ref1 = buildRedactedPairingRef(uri1);
  const ref2 = buildRedactedPairingRef(uri2);
  assert.equal(ref1.includes(code1), false);
  assert.equal(ref2.includes(code2), false);
  assert.notEqual(ref1, ref2);
  assert.equal(isRedactedPairingURI(ref1), true);
  assert.equal(parsePairingURI(ref1), null);

  const parsed1 = parseRedactedPairingURI(ref1);
  assert.equal(parsed1.relayURL, "https://relay.example.com");
  assert.deepEqual(parsed1.lanTargets, ["ws://192.168.1.20:23019"]);
  assert.equal(parsed1.serverID, pairingServerID(code1));
  assert.equal(parsed1.serverID.length, 16);

  // Display redaction strips internal &id=... parameter while keeping k=***
  const display = redactPairingURI(ref1);
  assert.equal(display.includes("&id="), false);
  assert.equal(display.includes("k=***"), true);
  assert.equal(isRedactedPairingURI(display), true);
});
