// Verifies that dev-proxy.mjs preserves matching Host and Origin headers on WebSocket upgrades for
// both upstreams: nsh's dev server (`/ws`) and `morph console`'s API (`/api/stream/ws`,
// `sameOriginRequest` in cmd/mistermorph/consolecmd/streaming.go).
//   node --test scripts/dev-proxy.test.mjs
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import crypto from "node:crypto";
import http from "node:http";
import net from "node:net";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const proxyScript = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "dev-proxy.mjs");

function sameOriginUpgradeServer() {
  const seen = [];
  const server = http.createServer((_req, res) => {
    res.writeHead(200);
    res.end("ok");
  });
  server.on("upgrade", (req, socket) => {
    const origin = String(req.headers.origin || "");
    const originHost = origin ? new URL(origin).host : "";
    const host = String(req.headers.host || "");
    seen.push({ url: req.url, host, originHost });
    if (origin && originHost.toLowerCase() !== host.toLowerCase()) {
      socket.write("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n");
      socket.destroy();
      return;
    }
    const accept = crypto
      .createHash("sha1")
      .update(`${req.headers["sec-websocket-key"]}258EAFA5-E914-47DA-95CA-C5AB0DC85B11`)
      .digest("base64");
    socket.write(
      [
        "HTTP/1.1 101 Switching Protocols",
        "Upgrade: websocket",
        "Connection: Upgrade",
        `Sec-WebSocket-Accept: ${accept}`,
        "\r\n",
      ].join("\r\n"),
    );
    socket.end();
  });
  return { server, seen };
}

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address();
      srv.close((err) => (err ? reject(err) : resolve(port)));
    });
  });
}

function requestUpgrade(port, reqPath) {
  return new Promise((resolve, reject) => {
    const req = http.request({
      host: "127.0.0.1",
      port,
      path: reqPath,
      headers: {
        Host: `localhost:${port}`,
        Origin: `http://localhost:${port}`,
        Connection: "Upgrade",
        Upgrade: "websocket",
        "Sec-WebSocket-Version": "13",
        "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==",
      },
    });
    req.on("upgrade", (res, socket) => {
      socket.destroy();
      resolve(res.statusCode || 101);
    });
    req.on("response", (res) => {
      res.resume();
      resolve(res.statusCode || 0);
    });
    req.on("error", reject);
    req.end();
  });
}

test("dev-proxy preserves Host and Origin on Console login and WebSocket upgrades", async () => {
  const apiUpstream = sameOriginUpgradeServer();
  const appUpstream = sameOriginUpgradeServer();
  await new Promise((r) => apiUpstream.server.listen(0, "127.0.0.1", r));
  await new Promise((r) => appUpstream.server.listen(0, "127.0.0.1", r));
  const apiPort = apiUpstream.server.address().port;
  const appPort = appUpstream.server.address().port;
  const proxyPort = await freePort();

  const proxy = spawn(
    process.execPath,
    [proxyScript, "--port", String(proxyPort), "--api", `127.0.0.1:${apiPort}`, "--app", `127.0.0.1:${appPort}`],
    { stdio: ["ignore", "pipe", "pipe"] },
  );

  try {
    await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error("dev-proxy did not start in time")), 5000);
      proxy.stdout.on("data", (chunk) => {
        if (String(chunk).includes("dev proxy:")) {
          clearTimeout(timer);
          resolve();
        }
      });
      proxy.on("exit", (code) => {
        clearTimeout(timer);
        reject(new Error(`dev-proxy exited early (${code})`));
      });
    });

    const host = `localhost:${proxyPort}`;
    let login;
    apiUpstream.server.once("request", (req) => { login = req.headers; });
    await new Promise((resolve, reject) => {
      const req = http.request({
        host: "127.0.0.1", port: proxyPort, path: "/api/auth/login", method: "POST",
        headers: { Host: host, Origin: `http://${host}`, "Content-Length": "2" },
      }, (res) => {
        res.resume();
        res.on("end", resolve);
      });
      req.on("error", reject);
      req.end("{}");
    });
    assert.equal(login.host, host);
    assert.equal(login.origin, `http://${host}`);

    const appStatus = await requestUpgrade(proxyPort, "/ws");
    const apiStatus = await requestUpgrade(proxyPort, "/api/stream/ws?ticket=t1&task_id=task-1");

    assert.equal(appStatus, 101);
    assert.equal(apiStatus, 101);
    assert.equal(appUpstream.seen.length, 1);
    assert.equal(apiUpstream.seen.length, 1);
    assert.equal(apiUpstream.seen[0].host, `localhost:${proxyPort}`);
    assert.equal(apiUpstream.seen[0].originHost, `localhost:${proxyPort}`);
  } finally {
    proxy.kill("SIGTERM");
    apiUpstream.server.close();
    appUpstream.server.close();
  }
});
