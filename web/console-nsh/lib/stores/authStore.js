import { computed } from "nsh";
import { localStore } from "../platform";
import { isLaterExpiry } from "../core/session-activity.js";
import { reactiveRecord } from "./reactive-record.js";

const AUTH_STORAGE_KEY = "mistermorph_console_auth_v1";
// Set when the user logs out by hand, kept across launches, and gone with the next login: until
// then a console without a password does not log in by itself (lib/core/context.js
// `ensureConsoleSession`). Only a press of Log in does.
const LOGGED_OUT_KEY = "mistermorph_console_logged_out_v1";

const authState = reactiveRecord(
  { token: "", expiresAt: "", account: "console" },
  {
    save() {
      localStore.setItem(
        AUTH_STORAGE_KEY,
        JSON.stringify({ token: this.token, expiresAt: this.expiresAt, account: this.account }),
      );
      // Logged in again: automatic logins come back.
      localStore.removeItem(LOGGED_OUT_KEY);
    },
    /** Atomically updates and persists a newly issued session before reactive effects observe it. */
    applySession({ token, expiresAt, account = "console" }) {
      this.token = typeof token === "string" ? token : "";
      this.expiresAt = typeof expiresAt === "string" ? expiresAt : "";
      this.account = typeof account === "string" && account ? account : "console";
      this.save();
    },
    /** The user logged out by hand: no automatic login until they log in again. */
    markLoggedOut() {
      localStore.setItem(LOGGED_OUT_KEY, "1");
    },
    /** Whether the user logged out by hand and has not logged in since. */
    loggedOut() {
      return localStore.getItem(LOGGED_OUT_KEY) === "1";
    },
    clearInMemory() {
      this.token = "";
      this.expiresAt = "";
      this.account = "console";
    },
    clear() {
      this.clearInMemory();
      localStore.removeItem(AUTH_STORAGE_KEY);
    },
    /** Monotonically applies a renewed expiry for the currently active token only. */
    applyExpiry(token, expiresAt) {
      if (!token || token !== this.token) {
        return false;
      }
      if (!isLaterExpiry(expiresAt, this.expiresAt)) {
        return false;
      }
      this.expiresAt = expiresAt;
      this.save();
      return true;
    },
    /** Applies GET /auth/me fields for the matching token without moving expiresAt backward. */
    applyFromMe(token, me) {
      if (token && token !== this.token) {
        return false;
      }
      const nextAccount = typeof me?.account === "string" && me.account ? me.account : "console";
      const nextExpiresAt = isLaterExpiry(me?.expires_at, this.expiresAt) ? me.expires_at : this.expiresAt;
      if (nextAccount === this.account && nextExpiresAt === this.expiresAt) {
        return false;
      }
      this.account = nextAccount;
      this.expiresAt = nextExpiresAt;
      if (this.token) {
        this.save();
      }
      return true;
    },
    /**
     * Reconciles in-memory auth state with localStore (e.g. after another tab renewed, logged in,
     * or logged out) without writing back to localStore.
     * Returns "cleared" | "renewed" | "switched" | "unchanged".
     */
    syncFromStorage() {
      const raw = localStore.getItem(AUTH_STORAGE_KEY);
      if (!raw) {
        if (this.token || this.expiresAt) {
          this.clearInMemory();
          return "cleared";
        }
        return "unchanged";
      }
      let parsed;
      try {
        parsed = JSON.parse(raw);
      } catch {
        return "unchanged";
      }
      const nextToken = typeof parsed?.token === "string" ? parsed.token : "";
      const nextExpiresAt = typeof parsed?.expiresAt === "string" ? parsed.expiresAt : "";
      const nextAccount = typeof parsed?.account === "string" && parsed.account ? parsed.account : "console";
      if (!nextToken) {
        if (this.token || this.expiresAt) {
          this.clearInMemory();
          return "cleared";
        }
        return "unchanged";
      }
      if (nextToken !== this.token) {
        this.token = nextToken;
        this.expiresAt = nextExpiresAt;
        this.account = nextAccount;
        return "switched";
      }
      const extended = isLaterExpiry(nextExpiresAt, this.expiresAt);
      if (extended) {
        this.expiresAt = nextExpiresAt;
      }
      if (nextAccount !== this.account) {
        this.account = nextAccount;
      }
      return extended ? "renewed" : "unchanged";
    },
    hydrate() {
      const raw = localStore.getItem(AUTH_STORAGE_KEY);
      if (!raw) {
        return;
      }
      try {
        const parsed = JSON.parse(raw);
        this.token = typeof parsed.token === "string" ? parsed.token : "";
        this.expiresAt = typeof parsed.expiresAt === "string" ? parsed.expiresAt : "";
        this.account = typeof parsed.account === "string" ? parsed.account : "console";
      } catch {
        this.clear();
      }
    },
  },
);

const expiresMs = computed(() => {
  if (!authState.token || !authState.expiresAt) {
    return Number.NaN;
  }
  return new Date(authState.expiresAt).getTime();
});

// `.value` as the Vue computed had it; read it in a binding to follow token/expiry updates while
// comparing against the live clock (`Date.now()` itself is not a reactive signal).
const authValid = {
  get value() {
    const ts = expiresMs();
    return Number.isFinite(ts) && ts > Date.now();
  },
};

export { AUTH_STORAGE_KEY, authState, authValid };
