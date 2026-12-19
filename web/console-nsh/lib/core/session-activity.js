// Client-side sliding session renewal on genuine user activity.
// Passive polling and long-lived sockets never call noteActivity(); only explicit user gestures
// (pointer/touch presses, keyboard input, wheel scrolling, user-initiated navigation, and chat
// submissions) do, throttled per token so active users stay signed in without write/request churn.

export const CLIENT_RENEW_MAX_INTERVAL_MS = 15 * 60 * 1000;
export const CLIENT_RENEW_MIN_INTERVAL_MS = 1000;
export const CLIENT_RENEW_ERROR_BACKOFF_MS = 30 * 1000;

export function parseExpiryMs(raw) {
  if (typeof raw !== "string" || !raw.trim()) return Number.NaN;
  const ms = Date.parse(raw);
  return Number.isFinite(ms) ? ms : Number.NaN;
}

/** True when `candidate` is a valid timestamp strictly later than `current` (or `current` is empty/invalid). */
export function isLaterExpiry(candidate, current) {
  const nextMs = parseExpiryMs(candidate);
  if (!Number.isFinite(nextMs)) return false;
  const curMs = parseExpiryMs(current);
  return !Number.isFinite(curMs) || nextMs > curMs;
}

/**
 * How often genuine activity triggers POST /auth/renew: 1/4 of remaining lifetime, bounded to
 * [1s, 15m]. The server's write threshold is min(10m, ttl/5), so a throttled client renewal after
 * a baseline always crosses the server's persistence threshold on the first request.
 */
export function computeRenewIntervalMs(remainingMs) {
  if (!Number.isFinite(remainingMs) || remainingMs <= 0) {
    return CLIENT_RENEW_MIN_INTERVAL_MS;
  }
  return Math.max(
    CLIENT_RENEW_MIN_INTERVAL_MS,
    Math.min(CLIENT_RENEW_MAX_INTERVAL_MS, Math.floor(remainingMs / 4)),
  );
}

export function createSessionActivityTracker({
  getAuth,
  isVisible = () => true,
  applyExpiry,
  renew,
  now = () => Date.now(),
}) {
  let trackedToken = "";
  let baselineAt = 0;
  let retryAfterAt = 0;
  let activeFlightId = 0;
  let inFlight = false;
  let loggingOut = false;

  function syncToken(token) {
    if (token !== trackedToken) {
      trackedToken = token;
      baselineAt = 0;
      retryAfterAt = 0;
      activeFlightId += 1;
      inFlight = false;
    }
  }

  /** Records a fresh baseline (after login or an external tab renewal) so immediate clicks do not churn. */
  function markBaseline(token, at = now()) {
    const clean = typeof token === "string" ? token : "";
    trackedToken = clean;
    baselineAt = clean ? at : 0;
    retryAfterAt = 0;
    activeFlightId += 1;
    inFlight = false;
  }

  function beginLogout() {
    loggingOut = true;
    baselineAt = 0;
    retryAfterAt = 0;
    activeFlightId += 1;
    inFlight = false;
  }

  function endLogout() {
    loggingOut = false;
  }

  function reset() {
    trackedToken = "";
    baselineAt = 0;
    retryAfterAt = 0;
    activeFlightId += 1;
    inFlight = false;
    loggingOut = false;
  }

  function noteActivity() {
    if (loggingOut || inFlight || !isVisible()) {
      return false;
    }
    const auth = getAuth();
    const token = typeof auth?.token === "string" ? auth.token : "";
    const expiresAt = typeof auth?.expiresAt === "string" ? auth.expiresAt : "";
    if (!token || !expiresAt) {
      syncToken("");
      return false;
    }
    syncToken(token);

    const currentMs = now();
    const expiryMs = parseExpiryMs(expiresAt);
    const remainingMs = expiryMs - currentMs;
    if (!Number.isFinite(remainingMs) || remainingMs <= 0) {
      return false;
    }
    if (retryAfterAt > 0 && currentMs < retryAfterAt) {
      return false;
    }
    const intervalMs = computeRenewIntervalMs(remainingMs);
    if (baselineAt > 0 && currentMs - baselineAt < intervalMs) {
      return false;
    }

    const flightId = ++activeFlightId;
    inFlight = true;
    const sentToken = token;
    let request;
    try {
      request = Promise.resolve(renew(sentToken));
    } catch (error) {
      request = Promise.reject(error);
    }
    void request
      .then((payload) => {
        if (loggingOut || flightId !== activeFlightId) return;
        const latest = getAuth();
        if (latest?.token !== sentToken) return;
        trackedToken = sentToken;
        baselineAt = now();
        retryAfterAt = 0;
        const nextExpiry = typeof payload?.expires_at === "string" ? payload.expires_at : "";
        if (nextExpiry) {
          applyExpiry(sentToken, nextExpiry);
        }
      })
      .catch(() => {
        if (loggingOut || flightId !== activeFlightId) return;
        const latest = getAuth();
        if (latest?.token !== sentToken) return;
        const failedAt = now();
        const latestRemaining = parseExpiryMs(latest?.expiresAt) - failedAt;
        const backoff =
          Number.isFinite(latestRemaining) && latestRemaining > 0
            ? Math.min(CLIENT_RENEW_ERROR_BACKOFF_MS, computeRenewIntervalMs(latestRemaining))
            : CLIENT_RENEW_ERROR_BACKOFF_MS;
        retryAfterAt = failedAt + backoff;
      })
      .finally(() => {
        if (flightId === activeFlightId) {
          inFlight = false;
        }
      });
    return true;
  }

  return {
    noteActivity,
    markBaseline,
    beginLogout,
    endLogout,
    reset,
    isInFlight: () => inFlight,
  };
}
