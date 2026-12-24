// Settings, Console: the devices that are logged in (ConsoleDevicesPanel.tsx).
import { expect, test } from "nsh/test";
import { type ApiHandler, openConsole } from "./harness";
import { deviceIdentity } from "../lib/platform";

const THIS = { id: "d-this", name: "", platform: "web", browser: "Chrome", system: "macOS", last_ip: "10.0.0.5", last_seen_at: "2026-12-24T10:00:00Z", current: true };
const PHONE = { id: "d-phone", name: "Pixel 9", platform: "android", browser: "Chrome", system: "Android", last_ip: "10.0.0.7", last_seen_at: "2026-12-23T08:00:00Z", current: false };
const OLD = { id: "d-old", name: "", platform: "", browser: "", system: "", last_ip: "", last_seen_at: "2026-12-20T08:00:00Z", current: false };
const APP = { id: "d-app", name: "", platform: "desktop", browser: "", system: "", last_ip: "", last_seen_at: "", current: false };

function devicesApi(items: Record<string, unknown>[], managed = true) {
  const revoked: unknown[] = [];
  let left = items;
  const api: Record<string, ApiHandler> = {
    "GET /auth/devices": () => ({ body: { managed, items: left } }),
    "POST /auth/devices/revoke": (request) => {
      const body = request.json as { id?: string; others?: boolean };
      revoked.push(body);
      left = body.others ? left.filter((item) => item.current) : left.filter((item) => item.id !== body.id);
      return { body: { ok: true, revoked: 1 } };
    },
  };
  return { api, revoked };
}

test("each device is named by what is known of it, this one is marked, and another can be logged out", async () => {
  const { api, revoked } = devicesApi([THIS, PHONE, OLD, APP]);
  const { app } = await openConsole({ location: "/e/default/settings/console", api });
  await app.waitFor("id:console-device-d-this");
  // Its own name; else browser and system; else its kind; else unknown.
  expect(app.shows("id:console-device-d-phone >> text:Pixel 9")).toBe(true);
  expect(app.shows("id:console-device-d-this >> text:Chrome · macOS")).toBe(true);
  expect(app.shows("id:console-device-d-app >> text:Desktop app")).toBe(true);
  expect(app.shows("id:console-device-d-old >> text:Unknown device")).toBe(true);
  // This device says so and has no button; the others have one.
  expect(app.shows("id:console-device-d-this >> text:This device")).toBe(true);
  expect(app.count("id:console-device-log-out-d-this")).toBe(0);
  expect(app.count("id:console-device-current")).toBe(1);

  await app.press("id:console-device-log-out-d-phone");
  await app.waitFor("id:console-devices-dialog >> text:Pixel 9 will have to log in again.");
  await app.press("id:console-devices-confirm");
  await app.waitFor("id:console-device-d-phone", { state: "gone" });
  expect(revoked).toEqual([{ id: "d-phone" }]);
  expect(app.shows("id:console-device-d-old")).toBe(true);
});

test("a trusted device says so, and only it", async () => {
  const { api } = devicesApi([THIS, { ...PHONE, trusted: true }]);
  const { app } = await openConsole({ location: "/e/default/settings/console", api });
  await app.waitFor("id:console-device-d-phone");
  expect(app.texts().filter((text) => text.includes("Trusted"))).toHaveLength(1);
  expect(app.texts().some((text) => text.startsWith("Android app · Trusted · "))).toBe(true);
});

test("one action logs out every other device, and is not offered when this is the only one", async () => {
  const { api, revoked } = devicesApi([THIS, PHONE, OLD]);
  const { app } = await openConsole({ location: "/e/default/settings/console", api });
  await app.waitFor("id:console-devices-log-out-others");
  await app.press("id:console-devices-log-out-others");
  await app.waitFor("id:console-devices-dialog >> text:Every device but this one will have to log in again.");
  await app.press("id:console-devices-confirm");
  await app.waitFor("id:console-device-d-old", { state: "gone" });
  expect(revoked).toEqual([{ others: true }]);
  expect(app.shows("id:console-device-d-this")).toBe(true);
  expect(app.count("id:console-devices-log-out-others")).toBe(0);
});

test("a device that could not be logged out says so in the dialog, which stays open", async () => {
  const { api } = devicesApi([THIS, PHONE]);
  api["POST /auth/devices/revoke"] = { status: 500, body: { error: "failed" } };
  const { app } = await openConsole({ location: "/e/default/settings/console", api });
  await app.waitFor("id:console-device-log-out-d-phone");
  await app.press("id:console-device-log-out-d-phone");
  await app.press("id:console-devices-confirm");
  await app.waitFor("id:console-devices-error");
  expect(app.shows("id:console-devices-dialog >> text:Couldn't log out the device.")).toBe(true);
  expect(app.shows("id:console-device-d-phone")).toBe(true);
});

test("a console without a password shows no devices panel", async () => {
  const { api } = devicesApi([], false);
  const { app } = await openConsole({ location: "/e/default/settings/console", api });
  await app.waitFor("id:console-password");
  await app.waitFor("id:console-devices", { state: "gone" });
});

test("this client names itself the same way at every login", async () => {
  await openConsole({ location: "/e/default/settings/console", api: devicesApi([THIS]).api });
  const first = deviceIdentity();
  expect(first.id).toMatch(/^[0-9a-f]{32}$/);
  expect(deviceIdentity()).toEqual(first);
  expect(["web", "desktop", "android", "ios"]).toContain(first.platform);
});
