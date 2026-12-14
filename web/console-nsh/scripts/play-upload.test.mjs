// node --test scripts/play-upload.test.mjs
import assert from "node:assert/strict";
import { generateKeyPairSync, verify } from "node:crypto";
import { test } from "node:test";
import { accessToken, assertion, client, defaultReleaseNotes, serviceAccount, upload, versionCode } from "./play-upload.mjs";

const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
const KEY = JSON.stringify({
  type: "service_account",
  client_email: "uploader@project.iam.gserviceaccount.com",
  private_key: privateKey.export({ type: "pkcs8", format: "pem" }),
  token_uri: "https://oauth2.googleapis.com/token",
});

test("version codes match build-android.sh's", () => {
  assert.equal(versionCode("0.3.188"), "3188");
  assert.equal(versionCode("v0.3.80"), "3080");
  assert.equal(versionCode("1.2.3-rc1"), "1002003");
  assert.throws(() => versionCode("main"));
});

test("release notes link the release", () => {
  assert.equal(defaultReleaseNotes("v0.3.188", "owner/repo"), "Morph v0.3.188. What changed: https://github.com/owner/repo/releases/tag/v0.3.188");
  assert.equal(defaultReleaseNotes("0.3.188", ""), "Morph v0.3.188.");
});

test("only a service account's key is taken", () => {
  assert.equal(serviceAccount(KEY).email, "uploader@project.iam.gserviceaccount.com");
  assert.throws(() => serviceAccount("not json"), /not JSON/);
  assert.throws(() => serviceAccount(JSON.stringify({ type: "authorized_user", client_id: "x" })), /not a service account/);
});

test("the sign-in is an RS256 JWT for the publisher scope, an hour at most", () => {
  const account = serviceAccount(KEY);
  const jwt = assertion(account, 1_700_000_000_000);
  const [head, body, signature] = jwt.split(".");
  assert.deepEqual(JSON.parse(Buffer.from(head, "base64url")), { alg: "RS256", typ: "JWT" });
  const claims = JSON.parse(Buffer.from(body, "base64url"));
  assert.equal(claims.iss, account.email);
  assert.equal(claims.aud, "https://oauth2.googleapis.com/token");
  assert.equal(claims.scope, "https://www.googleapis.com/auth/androidpublisher");
  assert.equal(claims.exp - claims.iat, 3600);
  assert.ok(verify("sha256", Buffer.from(`${head}.${body}`), publicKey, Buffer.from(signature, "base64url")));
});

test("the token exchange posts the JWT and returns the access token, or says why not", async () => {
  const account = serviceAccount(KEY);
  let sent;
  const token = await accessToken(account, {
    fetchImpl: async (url, init) => {
      sent = { url, init };
      return new Response(JSON.stringify({ access_token: "ya29.token", expires_in: 3599 }), { status: 200 });
    },
  });
  assert.equal(token, "ya29.token");
  assert.equal(sent.url, "https://oauth2.googleapis.com/token");
  const form = new URLSearchParams(sent.init.body);
  assert.equal(form.get("grant_type"), "urn:ietf:params:oauth:grant-type:jwt-bearer");
  assert.equal(form.get("assertion").split(".").length, 3);
  await assert.rejects(
    accessToken(account, { fetchImpl: async () => new Response(JSON.stringify({ error: "invalid_grant", error_description: "Invalid JWT Signature." }), { status: 400 }) }),
    /Invalid JWT Signature/,
  );
});

// A fake Android Publisher API: answers by method and path (no query), records each call.
function fakeApi(routes) {
  const calls = [];
  const fetchImpl = async (url, init) => {
    const { pathname, search } = new URL(url);
    const key = `${init.method} ${pathname}`;
    const body = init.body instanceof Uint8Array || Buffer.isBuffer(init.body) ? init.body : init.body ? JSON.parse(init.body) : undefined;
    calls.push({ key, search, auth: init.headers.Authorization, type: init.headers["Content-Type"], body });
    let route = routes[key];
    if (Array.isArray(route)) route = route.shift();
    if (typeof route === "function") route = route(body, search);
    if (!route) return new Response(JSON.stringify({ error: { message: `no route ${key}` } }), { status: 404 });
    return new Response(route.body === undefined ? "" : JSON.stringify(route.body), { status: route.status ?? 200 });
  };
  return { calls, api: client({ token: "ya29.token", packageName: "com.mistermorph.console", fetchImpl }) };
}

const APP = "/androidpublisher/v3/applications/com.mistermorph.console";
const UPLOAD = "/upload/androidpublisher/v3/applications/com.mistermorph.console";
const quiet = { log: () => {}, warn: () => {} };
const BUNDLE = Buffer.from("PK fake bundle");

test("one edit: upload the bundle, release it on the track with notes, commit", async () => {
  const { calls, api } = fakeApi({
    [`POST ${APP}/edits`]: { body: { id: "e1" } },
    [`POST ${UPLOAD}/edits/e1/bundles`]: { body: { versionCode: 3188, sha256: "ab" } },
    [`PUT ${APP}/edits/e1/tracks/internal`]: (body) => ({ body }),
    [`POST ${APP}/edits/e1:commit`]: { body: { id: "e1" } },
  });
  const result = await upload(api, { bundle: BUNDLE, version: "0.3.188", track: "internal", notes: "Morph v0.3.188.", ...quiet });
  assert.deepEqual(result, { versionCode: "3188", uploaded: true, status: "completed" });
  assert.deepEqual(
    calls.map((call) => call.key),
    [`POST ${APP}/edits`, `POST ${UPLOAD}/edits/e1/bundles`, `PUT ${APP}/edits/e1/tracks/internal`, `POST ${APP}/edits/e1:commit`],
  );
  assert.ok(calls.every((call) => call.auth === "Bearer ya29.token"));
  const sent = calls[1];
  assert.equal(sent.search, "?uploadType=media");
  assert.equal(sent.type, "application/octet-stream");
  assert.deepEqual(Buffer.from(sent.body), BUNDLE);
  assert.deepEqual(calls[2].body, {
    track: "internal",
    releases: [{ name: "0.3.188", versionCodes: ["3188"], status: "completed", releaseNotes: [{ language: "en-US", text: "Morph v0.3.188." }] }],
  });
});

test("a version code Play already has uploads nothing and drops the edit", async () => {
  const warnings = [];
  const { calls, api } = fakeApi({
    [`POST ${APP}/edits`]: { body: { id: "e2" } },
    [`POST ${UPLOAD}/edits/e2/bundles`]: { status: 403, body: { error: { message: "APK specifies a version code that has already been used." } } },
    [`DELETE ${APP}/edits/e2`]: { status: 204 },
  });
  const result = await upload(api, { bundle: BUNDLE, version: "0.3.188", track: "internal", notes: "n", log: () => {}, warn: (m) => warnings.push(m) });
  assert.deepEqual(result, { versionCode: "3188", uploaded: false });
  assert.match(warnings[0], /already has version code 3188/);
  assert.equal(calls.at(-1).key, `DELETE ${APP}/edits/e2`);
});

test("a bundle of another version is refused before anything is released", async () => {
  const { calls, api } = fakeApi({
    [`POST ${APP}/edits`]: { body: { id: "e3" } },
    [`POST ${UPLOAD}/edits/e3/bundles`]: { body: { versionCode: 3187 } },
    [`DELETE ${APP}/edits/e3`]: { status: 204 },
  });
  await assert.rejects(upload(api, { bundle: BUNDLE, version: "0.3.188", track: "internal", notes: "n", ...quiet }), /version code 3187, not 3188/);
  assert.ok(!calls.some((call) => call.key.includes("/tracks/")));
  assert.equal(calls.at(-1).key, `DELETE ${APP}/edits/e3`);
});

test("an app Play still holds as a draft gets a draft release, with a warning", async () => {
  const warnings = [];
  const { calls, api } = fakeApi({
    [`POST ${APP}/edits`]: { body: { id: "e4" } },
    [`POST ${UPLOAD}/edits/e4/bundles`]: { body: { versionCode: 3188 } },
    [`PUT ${APP}/edits/e4/tracks/internal`]: [
      { status: 400, body: { error: { message: "Only releases with status draft may be created on draft app." } } },
      (body) => ({ body }),
    ],
    [`POST ${APP}/edits/e4:commit`]: { body: { id: "e4" } },
  });
  const result = await upload(api, { bundle: BUNDLE, version: "0.3.188", track: "internal", notes: "n", log: () => {}, warn: (m) => warnings.push(m) });
  assert.equal(result.status, "draft");
  const puts = calls.filter((call) => call.key.endsWith("/tracks/internal"));
  assert.deepEqual(puts.map((call) => call.body.releases[0].status), ["completed", "draft"]);
  assert.match(warnings[0], /draft/);
});

test("changes Play will not send for review are committed without it, with a warning", async () => {
  const warnings = [];
  const { calls, api } = fakeApi({
    [`POST ${APP}/edits`]: { body: { id: "e5" } },
    [`POST ${UPLOAD}/edits/e5/bundles`]: { body: { versionCode: 3188 } },
    [`PUT ${APP}/edits/e5/tracks/internal`]: (body) => ({ body }),
    [`POST ${APP}/edits/e5:commit`]: [
      { status: 400, body: { error: { message: "Changes cannot be sent for review automatically. Please set the query parameter changesNotSentForReview to true." } } },
      { body: { id: "e5" } },
    ],
  });
  const result = await upload(api, { bundle: BUNDLE, version: "0.3.188", track: "internal", notes: "n", log: () => {}, warn: (m) => warnings.push(m) });
  assert.equal(result.uploaded, true);
  const commits = calls.filter((call) => call.key.endsWith(":commit"));
  assert.deepEqual(commits.map((call) => call.search), ["", "?changesNotSentForReview=true"]);
  assert.match(warnings[0], /not send the changes for review/);
});

test("notes are cut to Play's 500 characters", async () => {
  const { calls, api } = fakeApi({
    [`POST ${APP}/edits`]: { body: { id: "e6" } },
    [`POST ${UPLOAD}/edits/e6/bundles`]: { body: { versionCode: 3188 } },
    [`PUT ${APP}/edits/e6/tracks/internal`]: (body) => ({ body }),
    [`POST ${APP}/edits/e6:commit`]: { body: { id: "e6" } },
  });
  await upload(api, { bundle: BUNDLE, version: "0.3.188", track: "internal", notes: "x".repeat(600), ...quiet });
  assert.equal(calls[2].body.releases[0].releaseNotes[0].text.length, 500);
});

test("any other refusal fails with Play's message and drops the edit", async () => {
  const { calls, api } = fakeApi({
    [`POST ${APP}/edits`]: { body: { id: "e7" } },
    [`POST ${UPLOAD}/edits/e7/bundles`]: { status: 403, body: { error: { message: "The caller does not have permission" } } },
    [`DELETE ${APP}/edits/e7`]: { status: 204 },
  });
  await assert.rejects(upload(api, { bundle: BUNDLE, version: "0.3.188", track: "internal", notes: "n", ...quiet }), /HTTP 403: The caller does not have permission/);
  assert.equal(calls.at(-1).key, `DELETE ${APP}/edits/e7`);
});
