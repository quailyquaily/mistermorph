#!/usr/bin/env node
// Uploads the App Bundle that build_android_play.yml just built to a Google Play testing track, as
// testflight-submit.mjs sends the iOS build to TestFlight: one edit that uploads the bundle, puts it
// on the track as a release with notes, and is committed. Internal testing needs no review, so
// testers get it within minutes; production stays a press in the Play Console
// (docs/release/android_release.md, Part 9).
//
//   VERSION=0.3.188 PLAY_BUNDLE=dist/MrMorph.aab node scripts/play-upload.mjs
//
// Reads PLAY_SERVICE_ACCOUNT_JSON (a Google Cloud service account's JSON key, the file's text) or
// PLAY_SERVICE_ACCOUNT_FILE (its path), and optionally PLAY_PACKAGE_NAME (default
// com.mistermorph.console), PLAY_TRACK (default "internal") and PLAY_RELEASE_NOTES (default: a
// link to the release's notes).
//
// The service account signs its own token here (RS256), so its key goes to Google's token endpoint
// only, and no library is needed. Play takes uploads from the API only for an app whose first bundle
// was uploaded in the Play Console by hand (Part 7).
//
// A version code Play already has is a warning, not a failure: rerunning a release's upload changes
// nothing. An app Play still holds as a draft (never rolled out) takes only draft releases; the
// release is then made a draft, to roll out in the Play Console, with a warning.
import { createPrivateKey, sign } from "node:crypto";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const API = "https://androidpublisher.googleapis.com/androidpublisher/v3";
const UPLOAD = "https://androidpublisher.googleapis.com/upload/androidpublisher/v3";
const SCOPE = "https://www.googleapis.com/auth/androidpublisher";
const TOKEN_URI = "https://oauth2.googleapis.com/token";
// Play's limit for a release's notes, per language.
const NOTES_MOST = 500;

// The version code build-android.sh gives a version: major * 1000000 + minor * 1000 + patch.
export function versionCode(version) {
  const match = /^v?(\d+)\.(\d+)\.(\d+)/.exec(String(version ?? "").trim());
  if (!match) throw new Error(`not a version: ${JSON.stringify(version)}`);
  return String(Number(match[1]) * 1000000 + Number(match[2]) * 1000 + Number(match[3]));
}

export function shortVersion(version) {
  return /^v?(\d+\.\d+\.\d+)/.exec(String(version).trim())[1];
}

export function defaultReleaseNotes(version, repository) {
  const tag = `v${shortVersion(version)}`;
  if (!repository) return `Morph ${tag}.`;
  return `Morph ${tag}. What changed: https://github.com/${repository}/releases/tag/${tag}`;
}

/** The service account's key file, checked for what signing in needs. */
export function serviceAccount(text) {
  let key;
  try {
    key = JSON.parse(text);
  } catch {
    throw new Error("the service account key is not JSON: give the key file's whole text");
  }
  if (key?.type !== "service_account" || !key.client_email || !key.private_key) {
    throw new Error("the key is not a service account key (it needs type service_account, client_email and private_key)");
  }
  return { email: key.client_email, privateKey: key.private_key, tokenUri: key.token_uri || TOKEN_URI };
}

const base64url = (data) => Buffer.from(data).toString("base64url");

// The JWT a service account trades for an access token: RS256, an hour at most.
export function assertion({ email, privateKey, tokenUri }, now = Date.now()) {
  const iat = Math.floor(now / 1000);
  const head = base64url(JSON.stringify({ alg: "RS256", typ: "JWT" }));
  const body = base64url(JSON.stringify({ iss: email, scope: SCOPE, aud: tokenUri, iat, exp: iat + 3600 }));
  const signature = sign("sha256", Buffer.from(`${head}.${body}`), createPrivateKey(privateKey));
  return `${head}.${body}.${base64url(signature)}`;
}

export async function accessToken(account, { fetchImpl = fetch, now = Date.now() } = {}) {
  const response = await fetchImpl(account.tokenUri, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ grant_type: "urn:ietf:params:oauth:grant-type:jwt-bearer", assertion: assertion(account, now) }).toString(),
  });
  const parsed = await response.json().catch(() => null);
  if (!response.ok || !parsed?.access_token) {
    const why = parsed?.error_description || parsed?.error || `HTTP ${response.status}`;
    throw new Error(`Google refused the service account's sign-in: ${why}`);
  }
  return parsed.access_token;
}

export class ApiError extends Error {
  constructor(method, path, status, body) {
    const message = body?.error?.message || "";
    super(`${method} ${path}: HTTP ${status}${message ? `: ${message}` : ""}`);
    this.status = status;
    this.detail = message;
  }
}

/** Android Publisher calls for one app: `call(method, path, body)`, and `upload(path, bytes)` for a bundle. */
export function client({ token, packageName, fetchImpl = fetch }) {
  const app = `/applications/${encodeURIComponent(packageName)}`;
  async function send(method, url, path, init) {
    const response = await fetchImpl(url, { method, ...init, headers: { Authorization: `Bearer ${token}`, ...init.headers } });
    const text = await response.text();
    const parsed = text ? JSON.parse(text) : null;
    if (!response.ok) throw new ApiError(method, path, response.status, parsed);
    return parsed;
  }
  return {
    call(method, path, body) {
      return send(method, `${API}${app}${path}`, path, {
        headers: body ? { "Content-Type": "application/json" } : {},
        body: body ? JSON.stringify(body) : undefined,
      });
    },
    upload(path, bytes) {
      return send("POST", `${UPLOAD}${app}${path}?uploadType=media`, path, {
        headers: { "Content-Type": "application/octet-stream" },
        body: bytes,
      });
    },
  };
}

const alreadyUsed = (error) => error instanceof ApiError && /version code .*already been used|already been used/i.test(error.detail);
const draftApp = (error) => error instanceof ApiError && /draft app/i.test(error.detail);
const notSentForReview = (error) => error instanceof ApiError && /changesNotSentForReview/.test(error.detail);

export async function upload(api, options) {
  const { bundle, version, track, notes, log = console.log, warn = console.warn } = options;
  const code = versionCode(version);
  const edit = await api.call("POST", "/edits", {});
  const path = `/edits/${encodeURIComponent(edit.id)}`;
  let committed = false;
  try {
    let uploaded;
    try {
      uploaded = await api.upload(`${path}/bundles`, bundle);
    } catch (error) {
      if (!alreadyUsed(error)) throw error;
      warn(`Google Play already has version code ${code}: nothing uploaded`);
      return { versionCode: code, uploaded: false };
    }
    const got = String(uploaded?.versionCode ?? "");
    if (got !== code) throw new Error(`the bundle is version code ${got || "?"}, not ${code} (${shortVersion(version)}): was it built with VERSION=${shortVersion(version)}?`);
    log(`uploaded the bundle: version code ${code}`);

    const release = (status) => ({
      track,
      releases: [{ name: shortVersion(version), versionCodes: [code], status, releaseNotes: [{ language: "en-US", text: notes.slice(0, NOTES_MOST) }] }],
    });
    let status = "completed";
    try {
      await api.call("PUT", `${path}/tracks/${encodeURIComponent(track)}`, release(status));
    } catch (error) {
      if (!draftApp(error)) throw error;
      status = "draft";
      await api.call("PUT", `${path}/tracks/${encodeURIComponent(track)}`, release(status));
      warn(`Google Play holds the app as a draft, so ${shortVersion(version)} is a draft release on "${track}": roll it out in the Play Console`);
    }
    log(`release ${shortVersion(version)} on "${track}" (${status}); notes: ${notes.slice(0, NOTES_MOST)}`);

    try {
      await api.call("POST", `${path}:commit`);
    } catch (error) {
      if (!notSentForReview(error)) throw error;
      await api.call("POST", `${path}:commit?changesNotSentForReview=true`);
      warn("Google Play did not send the changes for review: send them on the Publishing overview page");
    }
    committed = true;
    log("committed");
    return { versionCode: code, uploaded: true, status };
  } finally {
    // An edit left open blocks nothing, but it is dropped so the Play Console shows no stale one.
    if (!committed) await api.call("DELETE", path).catch(() => {});
  }
}

async function main() {
  const env = process.env;
  const missing = ["VERSION", "PLAY_BUNDLE"].filter((name) => !String(env[name] ?? "").trim());
  const keyText = String(env.PLAY_SERVICE_ACCOUNT_JSON ?? "").trim() || (env.PLAY_SERVICE_ACCOUNT_FILE ? readFileSync(env.PLAY_SERVICE_ACCOUNT_FILE, "utf8") : "");
  if (!keyText) missing.push("PLAY_SERVICE_ACCOUNT_JSON or PLAY_SERVICE_ACCOUNT_FILE");
  if (missing.length) {
    console.error(`missing: ${missing.join(", ")}`);
    process.exit(1);
  }
  const account = serviceAccount(keyText);
  const packageName = (env.PLAY_PACKAGE_NAME || "com.mistermorph.console").trim();
  const api = client({ token: await accessToken(account), packageName });
  const { uploaded } = await upload(api, {
    bundle: readFileSync(env.PLAY_BUNDLE),
    version: env.VERSION,
    track: (env.PLAY_TRACK || "internal").trim(),
    notes: (env.PLAY_RELEASE_NOTES || "").trim() || defaultReleaseNotes(env.VERSION, env.GITHUB_REPOSITORY),
    // A GitHub Actions warning shows on the run's summary page.
    warn: (message) => console.log(env.GITHUB_ACTIONS ? `::warning::${message}` : `warning: ${message}`),
  });
  if (!uploaded) console.log("not uploaded; Play keeps the version it has");
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  main().catch((error) => {
    console.error(error.message);
    process.exit(1);
  });
}
