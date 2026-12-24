// A trusted device: the phone app logs in to its console again without the password. The owner
// trusts the phone once, at a password login; the phone then holds a key for that console
// (lib/mobileHost.ts `trustEnroll`, android/src/.../AndroidDeviceTrust.java) and the console its
// public half. A login is the phone's signature of the console's challenge, made behind the
// screen lock (`POST /auth/trust/challenge`, then `/auth/trust/login`).
//
// What is kept here is only that this console trusts this phone, and the id the console gave
// itself then: nothing that logs in. The phone signs for that id alone, so another server at the
// same address gets no signature.
import { apiFetch } from "./core/context.js";
import { ApiError } from "./core/request-error.js";
import { deviceIdentity, localStore, serverAddress, trustEnroll, trustForget, trustSign, trustSupported } from "./platform";

const TRUST_KEY = "morph-console-device-trust";
/** What heads the lines a device signs (cmd/mistermorph/consolecmd/device_trust.go). */
const MESSAGE_PREFIX = "mistermorph-console-device-trust-v1";

function saved(): Record<string, string> {
  try {
    const parsed = JSON.parse(localStore.getItem(TRUST_KEY) || "{}");
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : {};
  } catch {
    return {};
  }
}

function save(server: string, serverID: string | null) {
  const all = saved();
  if (serverID) all[server] = serverID;
  else delete all[server];
  localStore.setItem(TRUST_KEY, JSON.stringify(all));
}

/** Whether the console at the saved address trusts this phone, as far as the phone knows. */
export function trustedHere(): boolean {
  const server = serverAddress();
  return Boolean(server && saved()[server]);
}

/** Whether this phone can be trusted at all: the phone app, on a phone that can hold the key. */
export async function trustAvailable(): Promise<boolean> {
  return Boolean(serverAddress()) && (await trustSupported());
}

/**
 * Has the console trust this phone: makes the key and gives the console its public half, with the
 * password just used to log in. Needs the session of that login. False when it did not happen:
 * the login itself stands either way.
 */
export async function trustThisDevice(password: string): Promise<boolean> {
  const server = serverAddress();
  if (!server) return false;
  const publicKey = await trustEnroll(server);
  if (!publicKey) return false;
  try {
    const body = await apiFetch("/auth/devices/trust", { method: "POST", body: { password, public_key: publicKey } });
    if (body?.trusted !== true || typeof body.server_id !== "string" || !body.server_id) throw new Error("not trusted");
    save(server, body.server_id);
    return true;
  } catch (error) {
    console.warn("trust this device:", (error as Error)?.message || error);
    await trustForget(server);
    save(server, null);
    return false;
  }
}

/** Forgets that the console at the saved address trusts this phone, and deletes the key for it. */
export async function forgetTrustHere(): Promise<void> {
  const server = serverAddress();
  if (!server || !saved()[server]) return;
  save(server, null);
  await trustForget(server);
}

/**
 * How a trusted login ended:
 *   "ok"         logged in: `session` is what `/auth/login` answers too;
 *   "none"       this phone is not trusted here: nothing was asked;
 *   "cancelled"  the user dismissed the screen lock's prompt;
 *   "rejected"   the console no longer trusts this phone, or the key is gone: forgotten here too;
 *   "failed"     anything else (the console could not be reached, the prompt failed).
 */
export type TrustedLogin = { result: "ok"; session: { access_token: string; expires_at: string } } | { result: "none" | "cancelled" | "rejected" | "failed" };

/** Logs in with this phone's key. `words` are the screen lock's prompt's. */
export async function trustedLogin(words: { title: string; subtitle: string }): Promise<TrustedLogin> {
  const server = serverAddress();
  const serverID = server ? saved()[server] : "";
  if (!server || !serverID) return { result: "none" };
  const device = deviceIdentity();
  try {
    const asked = await apiFetch("/auth/trust/challenge", { method: "POST", body: { device_id: device.id }, noAuth: true });
    const challenge = typeof asked?.challenge === "string" ? asked.challenge : "";
    // Another console answers at this address than the one that was trusted: it gets no signature.
    if (!challenge || asked?.server_id !== serverID) {
      await forgetTrustHere();
      return { result: "rejected" };
    }
    const signed = await trustSign(server, [MESSAGE_PREFIX, serverID, device.id, challenge].join("\n"), words);
    if ("error" in signed) {
      if (signed.error === "cancelled") return { result: "cancelled" };
      if (signed.error === "no_key" || signed.error === "unavailable") {
        await forgetTrustHere();
        return { result: "rejected" };
      }
      return { result: "failed" };
    }
    const body = await apiFetch("/auth/trust/login", { method: "POST", body: { device, challenge, signature: signed.signature }, noAuth: true });
    const token = typeof body?.access_token === "string" ? body.access_token : "";
    if (!token) return { result: "failed" };
    return { result: "ok", session: { access_token: token, expires_at: typeof body.expires_at === "string" ? body.expires_at : "" } };
  } catch (error) {
    // The console says so itself: it does not trust this phone (any more), or trusts no device.
    if (error instanceof ApiError && error.kind === "http" && (error.code === "trust_rejected" || error.status === 409)) {
      await forgetTrustHere();
      return { result: "rejected" };
    }
    return { result: "failed" };
  }
}
