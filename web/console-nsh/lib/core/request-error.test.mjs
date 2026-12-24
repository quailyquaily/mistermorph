import assert from "node:assert/strict";
import test from "node:test";

import { ApiError, classifyLoginFailure, connectionDiagnosis, httpFailure, isTailscaleAddress, networkFailure } from "./request-error.js";

test("a request that got no answer is a network failure, whatever was thrown", () => {
  const cause = new TypeError('Unable to resolve host "nest.example.ts.net": No address associated with hostname');
  const error = networkFailure(cause);
  assert.ok(error instanceof ApiError && error instanceof Error);
  assert.equal(error.kind, "network");
  assert.equal(error.status, undefined);
  assert.equal(error.message, cause.message);
  assert.equal(error.cause, cause);
  assert.equal(networkFailure("offline").message, "offline");
  assert.equal(networkFailure(undefined).kind, "network");
  // Already typed: kept as it is.
  assert.equal(networkFailure(error), error);
});

test("an answer that is not a success carries its status, the server's words and its code", () => {
  const rejected = httpFailure(401, { error: "invalid credentials" });
  assert.deepEqual([rejected.kind, rejected.status, rejected.message, rejected.code], ["http", 401, "invalid credentials", undefined]);
  const named = httpFailure(404, { error: "no such path", code: "path_not_found" });
  assert.equal(named.code, "path_not_found");
  assert.equal(httpFailure(502, {}).message, "HTTP 502");
  assert.equal(httpFailure(500, null).message, "HTTP 500");
});

test("a host's diagnosis is one of the known kinds, or unknown", () => {
  assert.deepEqual(connectionDiagnosis({ kind: "dns", detail: "java.net.UnknownHostException: x" }), { kind: "dns", status: 0, detail: "java.net.UnknownHostException: x" });
  assert.deepEqual(connectionDiagnosis({ kind: "http", status: 200 }), { kind: "http", status: 200, detail: "" });
  assert.equal(connectionDiagnosis({ kind: "weather" }).kind, "unknown");
  assert.equal(connectionDiagnosis({}).kind, "unknown");
  assert.equal(connectionDiagnosis({ kind: "dns", detail: 7 }).detail, "");
  for (const none of [null, undefined, "dns", 3]) assert.equal(connectionDiagnosis(none), null);
});

test("only a password that is not taken belongs to the password field", () => {
  const at = (status) => classifyLoginFailure(httpFailure(status, { error: "said" }));
  assert.deepEqual([at(401).field, at(401).reason], ["password", "rejected"]);
  // Too many attempts is the server refusing logins, not this password rejected.
  assert.deepEqual([at(429).field, at(429).reason, at(429).status], ["server", "unknown", 429]);
  for (const status of [500, 502, 503, 504, 599]) assert.deepEqual([at(status).field, at(status).reason, at(status).status], ["server", "server_error", status]);
  // A server that cannot read its saved password says so by a code, whatever its words.
  const locked = classifyLoginFailure(httpFailure(503, { error: "said", code: "config_unavailable" }));
  assert.deepEqual([locked.field, locked.reason, locked.status], ["server", "config_unavailable", 503]);
  assert.equal(classifyLoginFailure(httpFailure(401, { error: "said", code: "config_unavailable" })).field, "password");
  // Not a status a login gives: not recognised, so the server's.
  for (const status of [400, 403, 404, 405, 418, 429]) assert.deepEqual([at(status).field, at(status).reason], ["server", "unknown"]);
});

test("a connection that failed belongs to the server, named as the host diagnosed it", () => {
  const offline = networkFailure(new TypeError("whatever the transport says"));
  for (const kind of ["dns", "timeout", "refused", "tls"]) {
    const found = classifyLoginFailure(offline, connectionDiagnosis({ kind, detail: `java.net.X: ${kind}` }));
    assert.deepEqual([found.field, found.reason], ["server", kind]);
    assert.equal(found.detail, `whatever the transport says\njava.net.X: ${kind}`);
  }
  // No host told, the host did not know, or the server answered the host's own attempt.
  for (const diagnosis of [null, undefined, connectionDiagnosis({ kind: "unknown" }), connectionDiagnosis({ kind: "http", status: 200 })]) {
    assert.deepEqual([classifyLoginFailure(offline, diagnosis).field, classifyLoginFailure(offline, diagnosis).reason], ["server", "unreachable"]);
  }
  assert.equal(classifyLoginFailure(offline).detail, "whatever the transport says");
});

test("the words of an error decide nothing", () => {
  // A transport that says "401" or "invalid password" is still a connection that failed.
  for (const words of ["HTTP 401", "invalid password", "unauthorized", "Connection refused", "timeout"]) {
    assert.deepEqual([classifyLoginFailure(networkFailure(new Error(words))).field, classifyLoginFailure(networkFailure(new Error(words))).reason], ["server", "unreachable"]);
  }
  // A server that words its 401 as a DNS failure rejected the password all the same.
  assert.equal(classifyLoginFailure(httpFailure(401, { error: "Unable to resolve host" })).field, "password");
  // And one that words its 502 as a wrong password is a server error.
  assert.deepEqual(
    [classifyLoginFailure(httpFailure(502, { error: "invalid password" })).field, classifyLoginFailure(httpFailure(502, { error: "invalid password" })).reason],
    ["server", "server_error"],
  );
  // A diagnosis does not move an answer the server gave.
  assert.equal(classifyLoginFailure(httpFailure(401, {}), connectionDiagnosis({ kind: "dns" })).field, "password");
});

test("what is not recognised falls back to the server", () => {
  for (const error of [new Error("boom"), new TypeError("x"), "text", null, undefined, { status: 401 }, Object.assign(new Error("HTTP 401"), { status: 401 })]) {
    const found = classifyLoginFailure(error);
    assert.deepEqual([found.field, found.reason], ["server", "unknown"]);
  }
  assert.equal(classifyLoginFailure(new Error("boom")).detail, "boom");
});

test("the details are the raw error", () => {
  assert.equal(classifyLoginFailure(httpFailure(502, { error: "bad gateway" })).detail, "HTTP 502: bad gateway");
  assert.equal(classifyLoginFailure(httpFailure(503, {})).detail, "HTTP 503");
  // The transport's words and the host's, once when they are the same.
  const same = classifyLoginFailure(networkFailure(new Error("no route")), connectionDiagnosis({ kind: "refused", detail: "no route" }));
  assert.equal(same.detail, "no route");
});

test("a Tailscale name is told by its host, not by the text around it", () => {
  for (const address of ["nest.tail5e263.ts.net:10060", "https://nest.tail5e263.ts.net", "http://NEST.Tail5e263.TS.NET:10060/base", "http://a.ts.net./"]) {
    assert.equal(isTailscaleAddress(address), true, address);
  }
  for (const address of ["", "http://console.test", "192.168.1.5:9080", "http://ts.net", "http://example.com/a.ts.net", "http://a.ts.net.example.com", "http://evil.test/?q=.ts.net", "not a url at all"]) {
    assert.equal(isTailscaleAddress(address), false, address);
  }
});
