import assert from "node:assert/strict";
import test from "node:test";
import {
  CLIENT_RENEW_ERROR_BACKOFF_MS,
  CLIENT_RENEW_MAX_INTERVAL_MS,
  CLIENT_RENEW_MIN_INTERVAL_MS,
  computeRenewIntervalMs,
  createSessionActivityTracker,
  isLaterExpiry,
} from "./session-activity.js";

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

test("computeRenewIntervalMs scales with remaining lifetime and clamps to [1s, 15m]", () => {
  assert.equal(computeRenewIntervalMs(7 * 24 * 60 * 60 * 1000), CLIENT_RENEW_MAX_INTERVAL_MS);
  assert.equal(computeRenewIntervalMs(60 * 60 * 1000), CLIENT_RENEW_MAX_INTERVAL_MS);
  assert.equal(computeRenewIntervalMs(20 * 60 * 1000), 5 * 60 * 1000);
  assert.equal(computeRenewIntervalMs(20 * 1000), 5 * 1000);
  assert.equal(computeRenewIntervalMs(2000), CLIENT_RENEW_MIN_INTERVAL_MS);
  assert.equal(computeRenewIntervalMs(0), CLIENT_RENEW_MIN_INTERVAL_MS);
});

test("isLaterExpiry enforces monotonic expiry timestamps", () => {
  const t1 = "2026-12-01T12:00:00Z";
  const t2 = "2026-12-01T12:15:00Z";
  assert.equal(isLaterExpiry(t2, t1), true);
  assert.equal(isLaterExpiry(t1, t1), false);
  assert.equal(isLaterExpiry(t1, t2), false);
  assert.equal(isLaterExpiry(t1, ""), true);
  assert.equal(isLaterExpiry("not-a-date", t1), false);
});

test("throttles rapid activity, renews after interval, and deduplicates in-flight calls", async () => {
  let clock = Date.parse("2026-12-01T12:00:00Z");
  const ttlMs = 7 * 24 * 60 * 60 * 1000;
  const auth = { token: "tok-1", expiresAt: new Date(clock + ttlMs).toISOString() };
  const applied = [];
  const calls = [];
  let pending = null;

  const tracker = createSessionActivityTracker({
    getAuth: () => auth,
    isVisible: () => true,
    applyExpiry: (token, expiresAt) => {
      applied.push({ token, expiresAt });
      auth.expiresAt = expiresAt;
    },
    renew: (token) => {
      calls.push({ token, at: clock });
      pending = deferred();
      return pending.promise;
    },
    now: () => clock,
  });

  // Fresh login baseline: activity inside 15m does not send renew.
  tracker.markBaseline("tok-1", clock);
  clock += 5 * 60 * 1000;
  assert.equal(tracker.noteActivity(), false);
  assert.equal(calls.length, 0);

  // At 15m, first activity starts one renew; overlapping clicks are deduplicated.
  clock += 10 * 60 * 1000;
  assert.equal(tracker.noteActivity(), true);
  assert.equal(tracker.noteActivity(), false);
  assert.equal(calls.length, 1);

  const nextExpiry = new Date(clock + ttlMs).toISOString();
  pending.resolve({ expires_at: nextExpiry });
  await Promise.resolve();
  await Promise.resolve();

  assert.equal(applied.length, 1);
  assert.equal(auth.expiresAt, nextExpiry);

  // Immediate click after renewal is throttled for another 15m.
  clock += 60 * 1000;
  assert.equal(tracker.noteActivity(), false);
  assert.equal(calls.length, 1);
});

test("suppresses renewal while hidden, expired, or logging out, and ignores late responses", async () => {
  let clock = Date.parse("2026-12-01T12:00:00Z");
  let visible = false;
  const auth = { token: "tok-1", expiresAt: new Date(clock + 60_000).toISOString() };
  const applied = [];
  let pending = null;

  const tracker = createSessionActivityTracker({
    getAuth: () => auth,
    isVisible: () => visible,
    applyExpiry: (token, expiresAt) => {
      applied.push({ token, expiresAt });
      auth.expiresAt = expiresAt;
    },
    renew: () => {
      pending = deferred();
      return pending.promise;
    },
    now: () => clock,
  });

  // Hidden tab does not trigger renew.
  assert.equal(tracker.noteActivity(), false);
  assert.equal(pending, null);

  // Visible tab triggers renew; logout starts before renew resolves.
  visible = true;
  assert.equal(tracker.noteActivity(), true);
  tracker.beginLogout();
  auth.token = "";
  auth.expiresAt = "";
  pending.resolve({ expires_at: new Date(clock + 120_000).toISOString() });
  await Promise.resolve();
  await Promise.resolve();
  tracker.endLogout();

  assert.equal(applied.length, 0);
  assert.equal(auth.token, "");

  // Already-expired session does not trigger renew.
  auth.token = "tok-old";
  auth.expiresAt = new Date(clock - 1000).toISOString();
  assert.equal(tracker.noteActivity(), false);
});

test("backs off after transient network errors without clearing session", async () => {
  let clock = Date.parse("2026-12-01T12:00:00Z");
  const auth = { token: "tok-1", expiresAt: new Date(clock + 7 * 24 * 60 * 60 * 1000).toISOString() };
  let attempts = 0;

  const tracker = createSessionActivityTracker({
    getAuth: () => auth,
    isVisible: () => true,
    applyExpiry: (_token, expiresAt) => {
      auth.expiresAt = expiresAt;
    },
    renew: async () => {
      attempts += 1;
      if (attempts === 1) throw new Error("offline");
      return { expires_at: new Date(clock + 7 * 24 * 60 * 60 * 1000).toISOString() };
    },
    now: () => clock,
  });

  assert.equal(tracker.noteActivity(), true);
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(attempts, 1);

  // Within error backoff, activity does not hammer the server.
  clock += CLIENT_RENEW_ERROR_BACKOFF_MS - 1000;
  assert.equal(tracker.noteActivity(), false);

  // After backoff expires, activity retries and succeeds.
  clock += 1000;
  assert.equal(tracker.noteActivity(), true);
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(attempts, 2);
});
