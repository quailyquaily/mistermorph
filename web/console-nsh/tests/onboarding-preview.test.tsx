// Onboarding's previews (`/__onboarding_route_*`, listed at `/__debug`; lib/router.ts; docs/console/onboarding.md): the
// connection choice and the Remote server page, as the desktop and the phone app show them, in the
// web Console. They never redirect, start nothing and save nothing: Next on the Remote server page
// only checks the address, then shows the login page of the Console they run in.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { MOBILE_SERVER_KEY, openConsole, ORIGIN } from "./harness";

const savedServer = (app: App) => app.storage()[MOBILE_SERVER_KEY];

test("the choice's preview: Remote server goes on to its page, whose Back returns, and nothing is saved or started", async () => {
  const { app } = await openConsole({ location: "/__onboarding_route_choice" });
  await app.waitFor("id:connection-choice");
  // A preview stays where it is, in the web Console too.
  await app.wait(300);
  expect(app.shows("id:connection-choice")).toBe(true);
  await app.press("id:connection-choice-option-remote");
  await app.press("id:connection-choice-next");
  await app.waitFor("id:remote-server");
  // As the desktop app shows it: Back, no scanner.
  await app.waitFor("id:remote-server-back");
  expect(app.shows("id:remote-server-scan")).toBe(false);
  // Quiet: the title, one line, the field with an example and no label or hint, then Next.
  await app.waitFor("text:The address of a running Morph.");
  expect(app.value("id:remote-server-input")).toBe("");
  expect(app.shows("text:Server address")).toBe(false);
  expect(app.shows("text:For example 192.168.1.5:9080 or https://morph.example.com")).toBe(false);
  await app.press("id:remote-server-back");
  await app.waitFor("id:connection-choice");
  expect(savedServer(app)).toBe(undefined);
  expect(app.host.calls().filter((call) => call.name === "morph.desktop.useLocal")).toHaveLength(0);
});

test("the choice's preview: This computer goes on to the Console it runs in", async () => {
  const { app } = await openConsole({ location: "/__onboarding_route_choice" });
  await app.waitFor("id:connection-choice");
  await app.press("id:connection-choice-option-local");
  await app.press("id:connection-choice-next");
  await app.waitFor("id:nav-chat");
});

test("the Remote server page's preview checks the address, saves nothing, and shows the login page", async () => {
  const { app, calls } = await openConsole({ location: "/__onboarding_route_remote", password: true });
  await app.waitFor("id:remote-server-input");
  expect(app.value("id:remote-server-input")).toBe("");
  // Not an address: said under the field, nothing asked.
  await app.type("id:remote-server-input", "ftp://files.example.com");
  await app.press("id:remote-server-next");
  await app.waitFor("Enter the console's address (http:// or https://)");
  await app.clear("id:remote-server-input");
  await app.type("id:remote-server-input", ORIGIN);
  await app.press("id:remote-server-next");
  await app.waitFor("id:login-password");
  expect(calls.some((call) => String(call.url) === `${ORIGIN}/api/auth/config`)).toBe(true);
  expect(savedServer(app)).toBe(undefined);
});

test("the phone's preview has the scanner and no Back", async () => {
  const { app } = await openConsole({ location: "/__onboarding_route_remote_phone" });
  await app.waitFor("id:remote-server-scan");
  await app.waitFor("text:The address of a running Morph.");
  // The scan is an icon in the field: no help under it until a scan has something to say.
  expect(app.shows("text:Scan a QR code that holds the address to fill it in. Nothing is saved until you press Save.")).toBe(false);
  expect(app.shows("id:remote-server-back")).toBe(false);
});

test("/__debug lists the previews, each opened from its row, without a login", async () => {
  const { app } = await openConsole({ location: "/__debug", password: true });
  await app.waitFor("id:debug-page");
  await app.waitFor("role:header[Debug]");
  await app.waitFor("id:debug-row-onboarding-choice >> text:/__onboarding_route_choice");
  await app.waitFor("id:debug-row-onboarding-remote >> text:/__onboarding_route_remote");
  await app.waitFor("id:debug-row-onboarding-remote-phone >> text:/__onboarding_route_remote_phone");
  await app.waitFor("id:debug-row-ui-components >> text:/__ui-components · Needs a login and a finished setup.");
  expect(app.shows("id:login-password")).toBe(false);
  await app.press("id:debug-open-onboarding-remote-phone");
  await app.waitFor("id:remote-server-scan");
  const again = await openConsole({ location: "/__debug" });
  await again.app.press("id:debug-open-onboarding-choice");
  await again.app.waitFor("id:connection-choice");
});
