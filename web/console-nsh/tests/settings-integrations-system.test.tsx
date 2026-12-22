// The App and Updates panels (SettingsAppPanel.tsx), Credits (SettingsCreditsPanel.tsx) and the
// notifications row (TopicNotificationSetting.tsx). Where General shows App (a web browser only):
// settings-page-sections.test.tsx.
import { expect, test } from "nsh/test";
import { openFixture } from "./fixtures/integrations-harness";

const SHA = "0123456789abcdef0123456789abcdef01234567";
const AUTO_UPDATE = {
  auto_update: { enabled: false, channel: "community" },
  build_channel: "community",
  current_version: "0.9.0",
  config_revision: "r-1",
};

test("App: names the selected agent and says how to install it from the browser", async () => {
  const { app } = await openFixture({
    view: "app",
    origin: "https://console.example",
    params: { endpoints: [{ endpoint_ref: "ep_1", agent_name: "Morph", name: "Console", connected: true }] },
    api: { "GET /settings/auto-update": { body: AUTO_UPDATE } },
  });
  await app.waitFor("Morph");
  expect(app.texts().some((text) => text.startsWith("The browser has not offered to install yet."))).toBe(true);
  expect(app.enabled("Install")).toBe(false);
});

test("App: without an agent it asks for one; on an insecure origin it says installing needs HTTPS", async () => {
  const none = await openFixture({ view: "app", api: { "GET /settings/auto-update": { body: AUTO_UPDATE } } });
  await none.app.waitFor("Select an agent to install it as an app.");
  const insecure = await openFixture({
    view: "app",
    origin: "http://10.0.0.5:9080",
    params: { endpoints: [{ endpoint_ref: "ep_1", agent_name: "Morph", connected: true }] },
    api: { "GET /settings/auto-update": { body: AUTO_UPDATE } },
  });
  await insecure.app.waitFor("Installing needs HTTPS (or localhost). Open the console over HTTPS to install it.");
  expect(insecure.app.shows("Install")).toBe(false);
});

// What host.js reads from a browser (`morph.client.platform`).
const BROWSER = {
  macChrome: { userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", platform: "MacIntel", uaPlatform: "macOS", architecture: "arm", bitness: "64" },
  android: { userAgent: "Mozilla/5.0 (Linux; Android 14; Pixel 8) Chrome/129.0 Mobile", platform: "Linux armv8l", uaPlatform: "Android" },
  linuxNoArch: { userAgent: "Mozilla/5.0 (X11; Linux)", platform: "Linux" },
  linuxAmd64: { userAgent: "Mozilla/5.0 (X11; Linux x86_64)", platform: "Linux x86_64" },
};
const RELEASE = {
  update_available: true,
  channel: "community",
  current_version: "0.9.0",
  latest_version: "1.0.0",
  release_date: "2026-10-01T00:00:00Z",
  release_notes: `## Changelog\n- ${SHA} Faster startup`,
};
// The server's own file: a Linux server's.
const SERVER_ASSET = { platform: "linux-amd64", asset_url: "https://downloads.example/MrMorph-linux-amd64.tar.gz", checksum: "sha256:" + "f".repeat(64) };
const APK = "https://downloads.example/MrMorph-android.apk";

/** The core's version shown: the card has read the server's settings. */
const LOADED = "id:settings-update-server-state >> text:v0.9.0";
/** Whether a component's row (its version, the release found, a failed check, its note) reads `text`. */
const says = (app: { shows(selector: string): boolean }, target: "shell" | "server", text: string) =>
  app.shows(`id:settings-update-${target} >> text:${text}`);
/** Whether the card's head (its title, the line under it) reads `text`. */
const heads = (app: { shows(selector: string): boolean }, text: string) => app.shows(`id:settings-update-head >> text:${text}`);
/** The card's texts, one per line: the notes' items are among them. */
const notesText = (app: { texts(): string[] }) => app.texts().join("\n");
/** The names heading each release in the notes ("Shell · v2.0.0"), in order: none while one release is the section's own title. */
const noteTitles = (app: { texts(): string[] }) => app.texts().filter((text) => /^(Shell|Core|Shell and core) · v/.test(text));

test("Updates: checks by itself, opens this device's download and copies its checksum; what's new is a list", async () => {
  const { app, calls } = await openFixture({
    view: "app",
    host: { "morph.client.platform": BROWSER.macChrome },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": {
        body: {
          ...RELEASE,
          ...SERVER_ASSET,
          download: {
            status: "available",
            os: "darwin",
            arch: "arm64",
            url: "https://downloads.example/morph-1.0.0.dmg",
            checksum: "sha256:aaaaaaaaaaaabbbbbbbbbbbbccccccccdddddddd",
          },
        },
      },
    },
  });
  await app.waitFor(LOADED);
  // No button to ask: the check runs as the card opens.
  await app.waitFor("Download for macOS (Apple silicon)");
  expect(app.count("id:settings-update-check")).toBe(0);
  const check = calls.find((call) => call.path === "/settings/auto-update/check");
  expect(check?.query.get("channel")).toBe("community");
  expect(check?.query.get("download_os")).toBe("darwin");
  expect(check?.query.get("download_arch")).toBe("arm64");
  expect(heads(app, "v1.0.0 is available")).toBe(true);
  expect(says(app, "server", "→ v1.0.0")).toBe(true);
  // One release: its version is the section's title, its date beside it, its notes a list.
  expect(app.texts()).toContain("What's new in v1.0.0");
  expect(app.shows("id:settings-update-notes-date")).toBe(true);
  expect(noteTitles(app)).toEqual([]);
  expect(notesText(app)).toContain("Faster startup");
  expect(app.count("id:settings-update-note-entry")).toBe(1);
  expect(app.texts().some((text) => text.includes("Changelog"))).toBe(false);
  await app.press("id:settings-update-server-download");
  expect(app.openedUrls()).toContain("https://downloads.example/morph-1.0.0.dmg");
  expect(app.openedUrls()).not.toContain(SERVER_ASSET.asset_url);
  // An icon button at the section's top right, named by its label.
  expect(app.texts()).not.toContain("All releases");
  await app.press("label:All releases");
  expect(app.openedUrls()).toContain("https://mistermorph.com/releases/?channel=community");
  // The checksum is text under the title, beside its copy button.
  expect(app.texts()).toContain("SHA256");
  expect(app.shows("id:settings-update-server-checksum-value")).toBe(true);
  await app.press("id:settings-update-server-checksum");
  await app.waitFor("Checksum copied.");
  expect(app.clipboard()).toBe("sha256:aaaaaaaaaaaabbbbbbbbbbbbccccccccdddddddd");
});

test("Updates: Android in a browser on a Linux server downloads the Android app, never the server's file", async () => {
  const { app, calls } = await openFixture({
    view: "app",
    host: { "morph.client.platform": BROWSER.android },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": {
        body: { ...RELEASE, ...SERVER_ASSET, download: { status: "available", os: "android", url: APK, checksum: "sha256:" + "a".repeat(64) } },
      },
    },
  });
  await app.waitFor("Download for Android");
  const check = calls.find((call) => call.path === "/settings/auto-update/check");
  expect(check?.query.get("download_os")).toBe("android");
  expect(check?.query.has("download_arch")).toBe(false);
  await app.press("id:settings-update-server-download");
  expect(app.openedUrls()).toEqual([APK]);
  await app.press("id:settings-update-server-checksum");
  await app.waitFor("Checksum copied.");
  expect(app.clipboard()).toBe("sha256:" + "a".repeat(64));
});

test("Updates: an older server without a download offers its file only to the same platform", async () => {
  // The server answers as before this change: only its own file, for linux-amd64.
  const api = { "GET /settings/auto-update": { body: AUTO_UPDATE }, "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET } } };
  const android = await openFixture({ view: "app", host: { "morph.client.platform": BROWSER.android }, api });
  await android.app.waitFor("Pick a download for this device on the releases page.");
  expect(android.app.shows("id:settings-update-server-download")).toBe(false);
  expect(android.app.shows("id:settings-update-server-checksum")).toBe(false);
  await android.app.press("id:settings-update-server-open-releases");
  expect(android.app.openedUrls()).toEqual(["https://mistermorph.com/releases/?channel=community"]);

  const linux = await openFixture({ view: "app", host: { "morph.client.platform": BROWSER.linuxAmd64 }, api });
  await linux.app.waitFor("Download for Linux (x86-64)");
  await linux.app.press("id:settings-update-server-download");
  expect(linux.app.openedUrls()).toEqual([SERVER_ASSET.asset_url]);
});

test("Updates: a system of unknown architecture picks its build; each opens its own file", async () => {
  const { app, calls } = await openFixture({
    view: "app",
    host: { "morph.client.platform": BROWSER.linuxNoArch },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": {
        body: {
          ...RELEASE,
          ...SERVER_ASSET,
          download: {
            status: "choose",
            os: "linux",
            options: [
              { platform: "linux-amd64", os: "linux", arch: "amd64", url: "https://downloads.example/MrMorph-linux-amd64.tar.gz", checksum: "sha256:1" },
              { platform: "linux-arm64", os: "linux", arch: "arm64", url: "https://downloads.example/MrMorph-linux-arm64.tar.gz", checksum: "sha256:2" },
            ],
          },
        },
      },
    },
  });
  await app.waitFor("Pick the build for this device.");
  expect(calls.find((call) => call.path === "/settings/auto-update/check")?.query.has("download_arch")).toBe(false);
  expect(app.texts()).toContain("Download for Linux (x86-64)");
  expect(app.texts()).toContain("Download for Linux (ARM64)");
  // No single file, so no single checksum.
  expect(app.shows("id:settings-update-server-checksum")).toBe(false);
  await app.press("id:settings-update-server-download-linux-arm64");
  expect(app.openedUrls()).toEqual(["https://downloads.example/MrMorph-linux-arm64.tar.gz"]);
});

test("Updates: no download for an unknown system or an unpublished one; the releases page instead", async () => {
  const open = (download: Record<string, unknown>) =>
    openFixture({
      view: "app",
      // No `morph.client.platform`: the host cannot tell.
      api: {
        "GET /settings/auto-update": { body: AUTO_UPDATE },
        "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET, download } },
      },
    });
  const unknown = await open({ status: "unavailable", reason: "unknown_platform" });
  await unknown.app.waitFor("Couldn't tell which system this device runs. Pick a download on the releases page.");
  expect(unknown.calls.find((call) => call.path === "/settings/auto-update/check")?.query.get("download_os")).toBe("");
  expect(unknown.app.shows("id:settings-update-server-download")).toBe(false);
  expect(unknown.app.shows("id:settings-update-server-checksum")).toBe(false);
  await unknown.app.press("id:settings-update-server-open-releases");
  expect(unknown.app.openedUrls()).toEqual(["https://mistermorph.com/releases/?channel=community"]);

  const unreachable = await open({ status: "unavailable", reason: "unreachable", os: "android" });
  await unreachable.app.waitFor("Couldn't load this release's downloads. Pick one on the releases page.");
  expect(unreachable.app.shows("id:settings-update-server-download")).toBe(false);
});

test("Updates: the Android app's own message for a release without the app", async () => {
  const { app } = await openFixture({
    view: "app",
    host: { "morph.client.platform": BROWSER.android },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET, download: { status: "unavailable", reason: "not_published", os: "android" } } },
    },
  });
  await app.waitFor("This release has no download for Android.");
  expect(app.shows("id:settings-update-server-download")).toBe(false);
  expect(app.shows("id:settings-update-server-open-releases")).toBe(true);
});

test("Updates: a failed check says why and offers Try again, which finds the release with its download and notes", async () => {
  let fail = true;
  const { app } = await openFixture({
    view: "app",
    host: { "morph.client.platform": BROWSER.android },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": () =>
        fail
          ? { status: 502, body: { error: "release feed unreachable" } }
          : { body: { ...RELEASE, ...SERVER_ASSET, download: { status: "available", os: "android", url: APK } } },
    },
  });
  await app.waitFor("Couldn't check for updates: release feed unreachable");
  expect(heads(app, "Couldn't check for updates")).toBe(true);
  expect(app.texts()).toContain("Try again");
  expect(app.shows("id:settings-update-server-download")).toBe(false);
  expect(app.shows("id:settings-update-server-open-releases")).toBe(false);
  expect(app.shows("id:settings-update-notes")).toBe(false);

  fail = false;
  await app.press("id:settings-update-check");
  await app.waitFor("Download for Android");
  expect(app.shows("id:settings-update-notes")).toBe(true);
  expect(says(app, "server", "Couldn't check for updates: release feed unreachable")).toBe(false);
  expect(app.count("id:settings-update-check")).toBe(0);
});

test("Updates: a failed check says why; up to date says so", async () => {
  let fail = true;
  const { app } = await openFixture({
    view: "app",
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": () =>
        fail ? { status: 500, body: { error: "release feed unreachable" } } : { body: { channel: "community", latest_version: "0.9.0" } },
    },
  });
  await app.waitFor("Couldn't check for updates: release feed unreachable");
  fail = false;
  await app.press("id:settings-update-check");
  await app.waitUntil(() => heads(app, "Up to date"));
  expect(app.shows("id:settings-update-server-release")).toBe(false);
  expect(app.shows("id:settings-update-notes")).toBe(false);
  expect(app.count("id:settings-update-check")).toBe(0);
});

// The switch is the desktop app's (tests/desktop-update-install.test.tsx: absent elsewhere).
test("Updates: automatic updates save with the page's revision; a failed save reloads", async () => {
  let puts = 0;
  const { app, calls, eventsNamed } = await openFixture({
    view: "app",
    runtime: "desktop",
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "PUT /settings/auto-update": (request) => {
        puts += 1;
        return puts === 1
          ? { body: { auto_update: request.json.auto_update, config_revision: "r-2" } }
          : { status: 409, body: { error: "config changed on disk" } };
      },
    },
  });
  await app.waitFor(LOADED);
  await app.press("id:settings-update-auto");
  await app.waitUntil(() => eventsNamed("update.revision").length === 1);
  const put = calls.find((call) => call.method === "PUT");
  expect(put?.json).toEqual({ config_revision: "rev-1", auto_update: { enabled: true } });
  expect(eventsNamed("update.revision")[0].data).toBe("r-2");
  await app.press("id:settings-update-auto");
  await app.waitFor("config changed on disk");
  await app.waitUntil(() => calls.filter((call) => call.method === "GET" && call.path === "/settings/auto-update").length === 2);
});

const DESKTOP_CHECK = {
  status: "current_version_unknown",
  channel: "pro",
  latest_version: "2.0.0",
  current_version: "dev",
  platform: "macos-arm64",
  asset_url: "https://downloads.example/MrMorph-darwin-arm64.tar.gz",
  checksum: "sha256:desktop",
};

test("Updates: the desktop app's version is the shell's, the core's its own; the app's check waits for a press while automatic updates are off", async () => {
  const { app, calls } = await openFixture({
    view: "app",
    runtime: "desktop",
    features: ["checkUpdate"],
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET } },
    },
    host: { "morph.desktop.checkUpdate": DESKTOP_CHECK },
  });
  await app.waitFor("id:settings-update-shell-state >> text:v1.2.3");
  expect(says(app, "shell", "Desktop app")).toBe(true);
  expect(app.shows(LOADED)).toBe(true);
  expect(says(app, "server", "Built into this app")).toBe(true);
  expect(app.texts()).toContain("Shell version");
  expect(app.texts()).toContain("Core version");
  // The core's check costs nothing and runs by itself; the app's own downloads, so it waits.
  await app.waitUntil(() => says(app, "server", "→ v1.0.0"));
  expect(heads(app, "Not checked yet")).toBe(true);
  expect(app.host.calls().some((call) => call.name === "morph.desktop.checkUpdate")).toBe(false);
  await app.press("id:settings-update-check");
  await app.waitUntil(() => app.host.calls().some((call) => call.name === "morph.desktop.checkUpdate"));
  // The app is a development build; the core's release is the head's, with the releases page.
  await app.waitUntil(() => heads(app, "v1.0.0 is available for the core"));
  expect(heads(app, "The core updates where it runs.")).toBe(true);
  expect(app.host.calls().filter((call) => call.name === "morph.desktop.checkUpdate")).toHaveLength(1);
  const checks = calls.filter((call) => call.path === "/settings/auto-update/check");
  // Once by itself, once with the press. Neither names a device: there is a shell to update here.
  expect(checks).toHaveLength(2);
  expect(checks.some((call) => call.query.has("download_os"))).toBe(false);
  expect(app.host.calls().some((call) => call.name === "morph.client.platform")).toBe(false);
  // The core's file is not this machine's: the releases page, never the server's own file.
  expect(app.shows("id:settings-update-server-download")).toBe(false);
  expect(app.openedUrls()).toEqual([]);
  await app.press("id:settings-update-server-open-releases");
  expect(app.openedUrls()).toContain("https://mistermorph.com/releases/?channel=community");
  // The versions stay where they came from.
  expect(app.shows("id:settings-update-shell-state >> text:v1.2.3")).toBe(true);
  expect(app.shows(LOADED)).toBe(true);
});

test("Updates: no channel to pick and no Pro; every check reads Community, whatever channel is saved", async () => {
  const { app, calls } = await openFixture({
    view: "app",
    runtime: "desktop",
    features: ["checkUpdate"],
    api: {
      // A server whose settings hold the Pro channel.
      "GET /settings/auto-update": { body: { ...AUTO_UPDATE, auto_update: { enabled: false, channel: "pro" } } },
      "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET } },
    },
    host: { "morph.desktop.checkUpdate": { ...DESKTOP_CHECK, channel: "community" } },
  });
  await app.waitFor(LOADED);
  expect(app.shows("id:settings-update-channel")).toBe(false);
  expect(app.count("label:Release channel")).toBe(0);
  expect(app.texts().some((text) => /\bPro\b|Release channel|Community/.test(text))).toBe(false);
  // One control checks: no check button of the shell's or the core's own.
  await app.waitUntil(() => app.enabled("id:settings-update-check"));
  expect(app.count("label:Check for updates")).toBe(1);
  expect(app.shows("id:settings-update-shell-check")).toBe(false);
  expect(app.shows("id:settings-update-server-check")).toBe(false);
  await app.press("id:settings-update-check");
  await app.waitUntil(() => says(app, "server", "→ v1.0.0"));
  await app.waitUntil(() => app.host.calls().some((call) => call.name === "morph.desktop.checkUpdate"));
  expect(calls.filter((call) => call.path === "/settings/auto-update/check").every((call) => call.query.get("channel") === "community")).toBe(true);
  expect(app.host.calls().find((call) => call.name === "morph.desktop.checkUpdate")?.data).toEqual({ channel: "community" });
  // Checking saved nothing: the stored channel is as it was.
  expect(calls.some((call) => call.method === "PUT")).toBe(false);
  // The automatic-updates switch saves itself only, never a channel.
  await app.press("id:settings-update-auto");
  await app.waitUntil(() => calls.some((call) => call.method === "PUT"));
  expect(calls.find((call) => call.method === "PUT")?.json.auto_update).toEqual({ enabled: true });
});

test("Updates: Check for updates is off while a check runs; a press then asks nothing again", async () => {
  const { app, calls } = await openFixture({
    view: "app",
    runtime: "desktop",
    features: ["checkUpdate"],
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      // The server takes its time; the shell's host answers at once.
      "POST /settings/auto-update/check": () => new Promise((resolve) => setTimeout(() => resolve({ body: { ...RELEASE, ...SERVER_ASSET } }), 400)),
    },
    host: { "morph.desktop.checkUpdate": DESKTOP_CHECK },
  });
  const serverChecks = () => calls.filter((call) => call.path === "/settings/auto-update/check");
  const shellChecks = () => app.host.calls().filter((call) => call.name === "morph.desktop.checkUpdate");
  await app.waitFor(LOADED);
  // The core's own check runs as the card opens; the button waits for it.
  await app.waitFor("id:settings-update-check");
  expect(app.enabled("id:settings-update-check")).toBe(false);
  await app.press("id:settings-update-check").catch(() => {});
  await app.waitUntil(() => says(app, "server", "→ v1.0.0"));
  expect(serverChecks()).toHaveLength(1);
  expect(shellChecks()).toHaveLength(0);
  // Then a press is a round of every check: each asked once more.
  await app.waitUntil(() => app.enabled("id:settings-update-check"));
  await app.press("id:settings-update-check");
  await app.waitUntil(() => serverChecks().length === 2 && shellChecks().length === 1);
  await app.waitUntil(() => heads(app, "v1.0.0 is available for the core"));
  expect(serverChecks()).toHaveLength(2);
  expect(shellChecks()).toHaveLength(1);
});

test("Updates: the core's check failing leaves the shell's answer, its download and its notes", async () => {
  const { app } = await openFixture({
    view: "app",
    runtime: "desktop",
    features: ["checkUpdate"],
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { status: 502, body: { error: "release feed unreachable" } },
    },
    host: { "morph.desktop.checkUpdate": { ...DESKTOP_CHECK, status: "update_available", update_available: true, current_version: "1.2.3", release_notes: "- Shell fix" } },
  });
  await app.waitUntil(() => says(app, "server", "Couldn't check for updates: release feed unreachable"));
  await app.press("id:settings-update-check");
  await app.waitUntil(() => says(app, "shell", "→ v2.0.0"));
  expect(heads(app, "v2.0.0 is available")).toBe(true);
  expect(app.shows("id:settings-update-shell-download")).toBe(true);
  expect(app.shows("id:settings-update-server-release")).toBe(false);
  expect(says(app, "server", "Couldn't check for updates: release feed unreachable")).toBe(true);
  expect(app.texts()).toContain("What's new in v2.0.0");
  expect(notesText(app)).toContain("Shell fix");
});

test("Updates: the shell's check failing leaves the core's answer and its notes", async () => {
  const { app } = await openFixture({
    view: "app",
    runtime: "desktop",
    features: ["checkUpdate"],
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET } },
    },
    // No `morph.desktop.checkUpdate`: the host's check fails.
  });
  await app.waitUntil(() => says(app, "server", "→ v1.0.0"));
  await app.press("id:settings-update-check");
  await app.waitUntil(() => app.shows("id:settings-update-shell >> text:/^Couldn't check for updates: /"));
  // A release found comes before a failed check in the head.
  expect(heads(app, "v1.0.0 is available for the core")).toBe(true);
  expect(app.shows("id:settings-update-shell-release")).toBe(false);
  expect(app.shows("id:settings-update-server-open-releases")).toBe(true);
  expect(app.texts()).toContain("What's new in v1.0.0");
  expect(notesText(app)).toContain("Faster startup");
});

/** A desktop app whose own check answers `shellAnswer`, checked with a press beside the core's. */
async function openBoth(shellAnswer: Record<string, unknown>) {
  const opened = await openFixture({
    view: "app",
    runtime: "desktop",
    features: ["checkUpdate"],
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET } },
    },
    host: { "morph.desktop.checkUpdate": shellAnswer },
  });
  await opened.app.waitUntil(() => opened.app.enabled("id:settings-update-check"));
  await opened.app.press("id:settings-update-check");
  await opened.app.waitUntil(() => opened.app.shows("id:settings-update-shell-state >> text:/^→ /"));
  return opened.app;
}

test("Updates: one release for both is told once, for both; different releases each have their entry", async () => {
  const shellAnswer = {
    ...DESKTOP_CHECK,
    status: "update_available",
    update_available: true,
    channel: "community",
    current_version: "0.9.0",
    latest_version: "1.0.0",
    // The same notes, spaced otherwise.
    release_notes: `## Changelog\n\n-   ${SHA}   Faster startup\n`,
  };
  const same = await openBoth(shellAnswer);
  expect(says(same, "shell", "→ v1.0.0") && says(same, "server", "→ v1.0.0")).toBe(true);
  expect(same.texts()).toContain("What's new in v1.0.0");
  expect(noteTitles(same)).toEqual([]);
  expect(notesText(same).split("Faster startup")).toHaveLength(2);
  expect(same.count("id:settings-update-all-releases")).toBe(1);
  // The head is the shell's: its download.
  expect(same.shows("id:settings-update-shell-download")).toBe(true);

  // Another version for the shell: its own entry, the shell's first.
  const other = await openBoth({ ...shellAnswer, latest_version: "2.0.0", release_notes: "- New window" });
  expect(other.texts()).toContain("What's new");
  expect(noteTitles(other)).toEqual(["Shell · v2.0.0", "Core · v1.0.0"]);
  expect(notesText(other)).toContain("New window");
  expect(notesText(other).split("Faster startup")).toHaveLength(2);

  // The same version with other notes is not passed off as one release.
  const notes = await openBoth({ ...shellAnswer, release_notes: "- Shell only fix" });
  expect(notesText(notes)).toContain("Shell only fix");
  expect(noteTitles(notes)).toEqual(["Shell · v1.0.0", "Core · v1.0.0"]);
});

test("Updates: a server that cannot be read is Unknown, never the desktop app's version", async () => {
  const { app } = await openFixture({
    view: "app",
    runtime: "desktop",
    features: ["checkUpdate"],
    api: { "GET /settings/auto-update": { status: 502, body: { error: "backend unreachable" } } },
    host: { "morph.desktop.checkUpdate": DESKTOP_CHECK },
  });
  await app.waitFor("backend unreachable");
  expect(app.shows("id:settings-update-shell-state >> text:v1.2.3")).toBe(true);
  await app.waitUntil(() => app.shows("id:settings-update-server-state >> text:Unknown"));
  expect(app.texts().filter((text) => text.includes("v1.2.3"))).toEqual(["v1.2.3"]);
});

test("Updates: a desktop host that does not tell its version is Unknown, never the core's; without a check it says so", async () => {
  const { app, calls } = await openFixture({
    view: "app",
    runtime: "desktop",
    // An older desktop host: no update check.
    features: [],
    boot: { desktopVersion: "" },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: { channel: "community", latest_version: "0.9.0" } },
    },
  });
  await app.waitFor(LOADED);
  expect(app.shows("id:settings-update-shell-state >> text:Unknown")).toBe(true);
  expect(says(app, "shell", "Update checks aren't available for this app.")).toBe(true);
  // What can be checked is checked by itself: the core only.
  await app.waitUntil(() => heads(app, "Up to date"));
  expect(says(app, "shell", "Update checks aren't available for this app.")).toBe(true);
  expect(calls.filter((call) => call.path === "/settings/auto-update/check")).toHaveLength(1);
  expect(app.host.calls().some((call) => call.name === "morph.desktop.checkUpdate")).toBe(false);
  expect(app.shows("id:settings-update-shell-release")).toBe(false);
});

test("Updates: a host's `shell` is the shell's version", async () => {
  const { app } = await openFixture({
    view: "app",
    runtime: "desktop",
    features: ["checkUpdate"],
    boot: { desktopVersion: "", shell: { version: "1.4.0", build: "7" } },
    api: { "GET /settings/auto-update": { body: AUTO_UPDATE } },
    host: { "morph.desktop.checkUpdate": DESKTOP_CHECK },
  });
  await app.waitFor("id:settings-update-shell-state >> text:v1.4.0");
});

test("Updates: a browser has no shell: only the core's version and check", async () => {
  const { app, calls } = await openFixture({
    view: "app",
    host: { "morph.client.platform": BROWSER.linuxAmd64 },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET } },
    },
  });
  await app.waitFor(LOADED);
  expect(app.texts()).toContain("Core version");
  expect(app.texts()).not.toContain("Shell version");
  expect(app.shows("id:settings-update-shell")).toBe(false);
  expect(app.texts().some((text) => text.includes("Desktop app") || text.includes("Android app") || text.includes("iOS app"))).toBe(false);
  await app.waitUntil(() => says(app, "server", "→ v1.0.0"));
  expect(says(app, "server", "On console.test")).toBe(true);
  expect(app.count("id:settings-update-check")).toBe(0);
  // The browser's check still names this device's download, and it is the only check.
  expect(calls.filter((call) => call.path === "/settings/auto-update/check")).toHaveLength(1);
  expect(calls.find((call) => call.path === "/settings/auto-update/check")?.query.get("download_os")).toBe("linux");
  expect(app.texts()).toContain("What's new in v1.0.0");
});

test("Updates: another server starts over: its own version and check, no last server's result, Unknown when it fails", async () => {
  const { app } = await openFixture({
    view: "app",
    host: { "morph.client.platform": BROWSER.linuxAmd64 },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: { ...RELEASE, ...SERVER_ASSET } },
      "GET /proxy": (request) => {
        if (request.query.get("uri") !== "/settings/auto-update") return { status: 404, body: { error: "no stub" } };
        return request.query.get("endpoint") === "ep_new"
          ? { body: { ...AUTO_UPDATE, current_version: "1.1.0", build_channel: "pro" } }
          : { status: 502, body: { error: "server unreachable" } };
      },
      "POST /proxy": (request) =>
        String(request.query.get("uri")).startsWith("/settings/auto-update/check")
          ? { body: { ...RELEASE, current_version: "1.1.0", latest_version: "1.2.0", download: { status: "available", os: "linux", arch: "amd64", url: "https://downloads.example/v1.2.0/MrMorph-linux-amd64.tar.gz" } } }
          : { status: 404, body: { error: "no stub" } },
    },
  });
  await app.waitUntil(() => says(app, "server", "→ v1.0.0"));
  await app.waitFor("id:settings-update-server-release");

  await app.host.send("morph.fixture.endpoint", "ep_new");
  // A build of another channel than the one checked says so beside its version.
  await app.waitFor("id:settings-update-server-state >> text:v1.1.0 · Pro");
  expect(says(app, "server", "v0.9.0")).toBe(false);
  // Its own check, run as it loads: its own release and file, none of the last server's.
  await app.waitUntil(() => says(app, "server", "→ v1.2.0"));
  expect(says(app, "server", "→ v1.0.0")).toBe(false);
  await app.press("id:settings-update-server-download");
  expect(app.openedUrls()).toEqual(["https://downloads.example/v1.2.0/MrMorph-linux-amd64.tar.gz"]);

  await app.host.send("morph.fixture.endpoint", "ep_gone");
  await app.waitFor("server unreachable");
  await app.waitUntil(() => app.shows("id:settings-update-server-state >> text:Unknown"));
  expect(app.texts().some((text) => text.includes("v1.1.0") || text.includes("v0.9.0") || text.includes("v1.2.0"))).toBe(false);
  expect(app.shows("id:settings-update-notes")).toBe(false);
});

test("Updates: a failed load shows a notice", async () => {
  const { app } = await openFixture({
    view: "app",
    api: { "GET /settings/auto-update": { status: 500, body: { error: "settings unavailable" } } },
  });
  await app.waitFor("settings unavailable");
});

test("Credits: contributors and projects, sorted by name; links open", async () => {
  const { app } = await openFixture({
    view: "credits",
    api: {
      "GET /settings/credits": {
        body: {
          contributors: [{ id: "c1", name: "Ada Lovelace", link: "https://example.org/ada" }],
          open_source: [
            { id: "p2", name: "zod", license: "MIT", summary: "Schemas", link: "https://zod.dev" },
            { id: "p1", name: "Axios", license: "MIT", summary: "HTTP", link: "" },
          ],
        },
      },
    },
  });
  await app.waitFor("Ada Lovelace");
  expect(app.texts()).toContain("AL");
  const texts = app.texts();
  expect(texts.indexOf("Axios")).toBeLessThan(texts.indexOf("zod"));
  await app.press("label:Open profile: Ada Lovelace");
  expect(app.openedUrls()).toContain("https://example.org/ada");
  await app.press("label:Open project");
  expect(app.openedUrls()).toContain("https://zod.dev");
});

test("Credits: empty lists and a failed load say so", async () => {
  const empty = await openFixture({ view: "credits", api: { "GET /settings/credits": { body: {} } } });
  await empty.app.waitFor("No contributor entries.");
  expect(empty.app.texts()).toContain("No open source entries.");
  const failed = await openFixture({ view: "credits", api: { "GET /settings/credits": { status: 500, body: { error: "credits broke" } } } });
  await failed.app.waitFor("id:settings-credits-error");
  expect(failed.app.texts()).toContain("credits broke");
});

// The row says its state once, on its button (Enable notifications, Enabled, Blocked, Unavailable);
// its one note is what the setting does, or, blocked or unavailable, what to do about it.
const HINT = "Notify when a topic task succeeds or fails while Console is in the background. Only the topic's name and status are shown.";
const BUTTON = "id:topic-notifications-enable";

test("Notifications: asks for the permission and shows the answer on the button", async () => {
  const { app } = await openFixture({ view: "notifications", host: { "morph.notify.request": "granted" } });
  await app.waitFor(`${BUTTON} >> text:Enable notifications`);
  expect(app.enabled(BUTTON)).toBe(true);
  expect(app.count("id:topic-notifications-note.default")).toBe(1);
  expect(app.texts()).toContain(HINT);
  await app.press(BUTTON);
  await app.waitFor(`${BUTTON} >> text:Enabled`);
  expect(app.enabled(BUTTON)).toBe(false);
  // Still the one note, and no line for the state.
  expect(app.count("id:topic-notifications-note.granted")).toBe(1);
  expect(app.texts()).toContain(HINT);
  expect(app.count("id:topic-notifications-state")).toBe(0);
  for (const text of ["Notifications are enabled.", "Notification permission has not been granted."]) expect(app.texts()).not.toContain(text);
});

test("Notifications: blocked and unavailable states keep the button off, and the note says what to do", async () => {
  const denied = await openFixture({ view: "notifications", host: { "morph.notify.state": "denied" } });
  await denied.app.waitFor(`${BUTTON} >> text:Blocked`);
  expect(denied.app.enabled(BUTTON)).toBe(false);
  expect(denied.app.count("id:topic-notifications-note.denied")).toBe(1);
  expect(denied.app.texts()).toContain("Notifications are blocked. Change the permission in browser settings.");
  // In place of the hint, not under it.
  expect(denied.app.texts()).not.toContain(HINT);
  const unsupported = await openFixture({ view: "notifications", host: { "morph.notify.state": "unsupported" } });
  await unsupported.app.waitFor(`${BUTTON} >> text:Unavailable`);
  expect(unsupported.app.count("id:topic-notifications-note.unsupported")).toBe(1);
  expect(unsupported.app.texts()).toContain("Background notifications are unavailable in this browser context.");
});

test("Notifications on the desktop: the system's service answers, or its absence is said so", async () => {
  // The desktop app asks for no permission: a notification service that answers is "granted".
  const granted = await openFixture({ view: "notifications", runtime: "desktop", features: ["notifications"], host: { "morph.notify.state": "granted" } });
  await granted.app.waitFor(`${BUTTON} >> text:Enabled`);
  expect(granted.app.enabled(BUTTON)).toBe(false);
  const missing = await openFixture({ view: "notifications", runtime: "desktop", features: ["notifications"], host: { "morph.notify.state": "unsupported" } });
  await missing.app.waitFor("Notifications are unavailable: the system's notification service did not answer.");
  expect(missing.app.enabled(BUTTON)).toBe(false);
  expect(missing.app.shows(`${BUTTON} >> text:Unavailable`)).toBe(true);
  expect(missing.app.texts()).not.toContain("Background notifications are unavailable in this browser context.");
});
