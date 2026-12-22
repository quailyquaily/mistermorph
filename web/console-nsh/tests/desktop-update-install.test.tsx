// The desktop app installs a downloaded update itself (Settings › System › Updates): when its own
// check says the update is downloaded and installable, the card's head says it is ready and has
// "Restart to update" in the download's place. The press asks first (it closes the app), then calls the host
// (`morph.desktop.installUpdate`); the card says it is installing, or what failed. Without the
// host's `installUpdate` feature (an older app), or when the check says the app cannot install it,
// the download link stays.
//
// And the automatic-updates switch is the desktop app's alone: a browser and the phone apps show
// none, and keep the versions, the notes and their own download.
import { expect, test } from "nsh/test";
import { openFixture } from "./fixtures/integrations-harness";
import { MOBILE_SERVER_KEY, openConsole } from "./harness";

const AUTO_UPDATE = {
  auto_update: { enabled: true, channel: "community" },
  build_channel: "community",
  current_version: "0.9.0",
  config_revision: "r-1",
};
const ASSET = "https://downloads.example/community/releases/v1.0.0/MrMorph-linux-amd64.AppImage";
/** The app's own check: a newer release, downloaded into its cache. */
const DOWNLOADED = {
  status: "downloaded",
  channel: "community",
  current_channel: "community",
  channel_switch: false,
  current_version: "0.9.0",
  latest_version: "1.0.0",
  platform: "linux-amd64",
  update_available: true,
  release_notes: "- Faster startup",
  asset_url: ASSET,
  checksum: "sha256:" + "a".repeat(64),
  downloaded: true,
  download_status: "downloaded",
  download_path: "/home/u/.cache/mistermorph/desktop/updates/community/1.0.0/MrMorph-linux-amd64.AppImage",
};
const INSTALLABLE = { ...DOWNLOADED, installable: true };
const SERVER = { update_available: false, channel: "community", current_version: "0.9.0", latest_version: "0.9.0", status: "up_to_date" };
const FEATURES = ["pickFile", "saveFile", "checkUpdate", "restart", "quit", "installUpdate"];

type Opened = Awaited<ReturnType<typeof openFixture>>;

async function openDesktop(options: { check: unknown; features?: string[]; install?: unknown }): Promise<Opened> {
  const fixture = await openFixture({
    view: "app",
    runtime: "desktop",
    features: options.features ?? FEATURES,
    host: {
      "morph.desktop.checkUpdate": options.check,
      "morph.desktop.installUpdate": options.install ?? { ok: true, version: "1.0.0" },
    },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: SERVER },
    },
  });
  await fixture.app.waitFor("id:settings-update-server-state >> text:v0.9.0");
  // Automatic updates are on, so the card checks by itself when it opens.
  await fixture.app.waitUntil(() => fixture.app.shows("id:settings-update-shell-state >> text:→ v1.0.0"));
  return fixture;
}

const installCalls = (app: Opened["app"]) => app.host.calls().filter((call) => call.name === "morph.desktop.installUpdate");

test("an installable update: Restart to update in the download's place, a confirm first, then the host installs", async () => {
  const { app } = await openDesktop({ check: INSTALLABLE });
  expect(app.shows("id:settings-update-head >> text:v1.0.0 is ready")).toBe(true);
  expect(app.shows("id:settings-update-head >> text:It downloaded in the background.")).toBe(true);
  expect(app.count("id:settings-update-shell-install")).toBe(1);
  expect(app.texts()).toContain("Restart to update");
  // In the link's place, not beside it.
  expect(app.count("id:settings-update-shell-download")).toBe(0);
  expect(app.count("id:settings-update-shell-open-releases")).toBe(0);
  // The app checks the file's signature itself: no checksum. What's new is told.
  expect(app.count("id:settings-update-shell-checksum-value")).toBe(0);
  expect(app.count("id:settings-update-notes")).toBe(1);
  expect(app.texts()).toContain("What's new in v1.0.0");
  expect(app.texts()).toContain("Faster startup");
  // Nothing installs before the press, or with it alone.
  expect(installCalls(app)).toHaveLength(0);
  await app.press("id:settings-update-shell-install");
  await app.waitFor("Restart to update?");
  expect(app.texts()).toContain("The app closes, installs v1.0.0 and opens again. Tasks that are running stop.");
  expect(installCalls(app)).toHaveLength(0);
  await app.press("id:dialog-action-cancel");
  await app.waitUntil(() => !app.texts().includes("Restart to update?"));
  expect(installCalls(app)).toHaveLength(0);
  expect(app.count("id:settings-update-shell-install")).toBe(1);
  expect(app.count("id:settings-update-shell-install-progress")).toBe(0);

  await app.press("id:settings-update-shell-install");
  await app.waitFor("Restart to update?");
  await app.press("id:dialog-action-confirm");
  await app.waitUntil(() => installCalls(app).length === 1);
  // The host names no file: it installs what its own check found.
  expect(installCalls(app)[0].data).toEqual({});
  // The app is closing: the card stays on the install, and nothing asks for it again.
  await app.waitFor("Installing the update…");
  expect(app.count("id:settings-update-shell-install-progress")).toBe(1);
  expect(app.count("id:settings-update-shell-install-error")).toBe(0);
  expect(app.count("id:settings-update-shell-download")).toBe(0);
  expect(installCalls(app)).toHaveLength(1);
});

test("a failed install is told in the card and the download comes back", async () => {
  const { app } = await openDesktop({
    check: INSTALLABLE,
    install: () => {
      throw new Error("codesign does not verify the new app: a sealed resource is missing");
    },
  });
  await app.press("id:settings-update-shell-install");
  await app.waitFor("Restart to update?");
  await app.press("id:dialog-action-confirm");
  await app.waitUntil(() => app.count("id:settings-update-shell-install-error") === 1);
  expect(app.texts().some((text) => text.startsWith("Couldn't install the update: ") && text.includes("a sealed resource is missing"))).toBe(true);
  // Not installing any more, and the link is back for a download by hand.
  expect(app.count("id:settings-update-shell-install-progress")).toBe(0);
  expect(app.count("id:settings-update-shell-install")).toBe(0);
  expect(app.count("id:settings-update-shell-download")).toBe(1);
  // The head no longer says it is ready; the file's checksum is there for a download by hand.
  expect(app.shows("id:settings-update-head >> text:v1.0.0 is available")).toBe(true);
  expect(app.shows("id:settings-update-shell-checksum-value")).toBe(true);
  await app.press("id:settings-update-shell-download");
  expect(app.openedUrls()).toEqual([ASSET]);
});

for (const reason of ["no_key", "unsigned", "bad_signature", "package_format", "translocated", "not_writable", "not_downloaded", "unsupported_os"]) {
  test(`an update the app cannot install (${reason}) keeps the download link`, async () => {
    const { app } = await openDesktop({ check: { ...DOWNLOADED, installable: false, install_reason: reason } });
    expect(app.count("id:settings-update-shell-install")).toBe(0);
    expect(app.texts()).not.toContain("Restart to update");
    expect(app.count("id:settings-update-shell-download")).toBe(1);
    // Its file's checksum, to check a download by hand.
    expect(app.shows("id:settings-update-shell-release >> text:aaaaaaaaaaaa…aaaaaaaa")).toBe(true);
    await app.press("id:settings-update-shell-download");
    expect(app.openedUrls()).toEqual([ASSET]);
    expect(installCalls(app)).toHaveLength(0);
  });
}

test("an app whose check tells nothing of installing, or that lacks the host method, keeps the download link", async () => {
  // A check's answer from before the app could install.
  const plain = await openDesktop({ check: DOWNLOADED });
  expect(plain.app.count("id:settings-update-shell-install")).toBe(0);
  expect(plain.app.count("id:settings-update-shell-download")).toBe(1);
  // An older app with a newer Console: no `installUpdate` feature, whatever an answer says.
  const older = await openDesktop({ check: INSTALLABLE, features: FEATURES.filter((name) => name !== "installUpdate") });
  expect(older.app.count("id:settings-update-shell-install")).toBe(0);
  expect(older.app.count("id:settings-update-shell-download")).toBe(1);
  expect(installCalls(older.app)).toHaveLength(0);
});

test("the automatic-updates switch is in the desktop app", async () => {
  const { app, calls } = await openDesktop({ check: INSTALLABLE });
  expect(app.count("id:settings-update-auto")).toBe(1);
  expect(app.texts()).toContain("Automatic updates");
  expect(app.texts()).toContain("Download new versions in the background when the app starts.");
  // It still only saves the setting: turning it off installs and downloads nothing.
  await app.press("id:settings-update-auto");
  await app.waitUntil(() => calls.some((call) => call.method === "PUT"));
  expect(calls.find((call) => call.method === "PUT")?.json.auto_update).toEqual({ enabled: false });
  expect(installCalls(app)).toHaveLength(0);
});

test("a browser has no automatic-updates switch, and keeps the versions, the notes and its download", async () => {
  const download = { status: "available", os: "linux", arch: "amd64", url: ASSET, checksum: "sha256:" + "a".repeat(64) };
  const { app, calls } = await openFixture({
    view: "app",
    host: { "morph.client.platform": { userAgent: "Mozilla/5.0 (X11; Linux x86_64)", platform: "Linux x86_64", uaPlatform: "Linux", architecture: "x86", bitness: "64" } },
    api: {
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": { body: { ...SERVER, update_available: true, latest_version: "1.0.0", release_notes: "- Faster startup", download } },
    },
  });
  await app.waitFor("id:settings-update-server-state >> text:v0.9.0");
  // Not there at all: no switch, no title, no hint, not a disabled one.
  expect(app.count("id:settings-update-auto")).toBe(0);
  expect(app.texts()).not.toContain("Automatic updates");
  expect(app.texts()).not.toContain("Download new versions in the background when the app starts.");
  expect(app.count("label:Automatic updates")).toBe(0);
  // The browser's check costs nothing: it runs by itself.
  await app.waitUntil(() => app.shows("id:settings-update-server-state >> text:→ v1.0.0"));
  expect(app.count("id:settings-update-auto")).toBe(0);
  expect(app.count("id:settings-update-notes")).toBe(1);
  await app.press("id:settings-update-server-download");
  expect(app.openedUrls()).toEqual([ASSET]);
  // A browser never installs: no button, and the setting is not written.
  expect(app.count("id:settings-update-server-install")).toBe(0);
  expect(calls.some((call) => call.method === "PUT")).toBe(false);
});

test("the phone app has no automatic-updates switch, and keeps the versions, the notes and the APK", async () => {
  const apk = "https://downloads.example/community/releases/v1.0.0/MrMorph-android.apk";
  const release = { update_available: true, channel: "community", current_version: "0.9.0", latest_version: "1.0.0", release_notes: "- Faster startup" };
  const { app } = await openConsole({
    platform: "android",
    location: "/e/default/settings/system",
    host: { "morph.file.pick": [], "morph.shell.info": { version: "0.8.0", build: "8000" } },
    api: {
      "GET /proxy:/todo/tasks": { body: { items: [] } },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/topics": { body: { items: [] } },
      "GET /settings/auto-update": { body: AUTO_UPDATE },
      "POST /settings/auto-update/check": (request) =>
        request.query.get("download_os") === "android"
          ? { body: { ...release, download: { status: "available", os: "android", platform: "android", url: apk } } }
          : { body: release },
    },
  });
  await app.waitFor("id:settings-update-server-state >> text:v0.9.0");
  expect(app.shows("id:settings-update-shell-state >> text:v0.8.0")).toBe(true);
  expect(app.texts()).toContain("Android app");
  expect(app.count("id:settings-update-auto")).toBe(0);
  expect(app.texts()).not.toContain("Automatic updates");
  expect(app.texts()).not.toContain("Download new versions in the background when the app starts.");
  await app.waitFor("Download for Android");
  expect(app.count("id:settings-update-auto")).toBe(0);
  expect(app.count("id:settings-update-shell-install")).toBe(0);
  expect(app.count("id:settings-update-notes")).toBe(1);
  await app.press("id:settings-update-shell-download");
  expect(app.openedUrls()).toEqual([apk]);
});

test("on a remote server an older desktop app without desktopAutoUpdate hides its automatic-updates switch", async () => {
  const { app, calls } = await openConsole({
    runtime: "desktop",
    features: [...FEATURES, "remoteServer"],
    kv: { [MOBILE_SERVER_KEY]: "https://morph.example.com" },
    location: "/e/default/settings/system",
    api: {
      "GET /proxy:/todo/tasks": { body: { items: [] } },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/topics": { body: { items: [] } },
      "GET /settings/auto-update": { body: AUTO_UPDATE },
    },
  });
  await app.waitFor("id:settings-update-server-state >> text:v0.9.0");
  expect(app.count("id:settings-update-auto")).toBe(0);
  expect(app.texts()).not.toContain("Automatic updates");
  expect(calls.some((call) => call.method === "PUT")).toBe(false);
});

test("with desktopAutoUpdate, the desktop app shows and saves automatic updates locally even on a remote server, and offers Restart to update", async () => {
  let savedEnabled = false;
  const { app, calls } = await openConsole({
    runtime: "desktop",
    features: [...FEATURES, "remoteServer", "desktopAutoUpdate"],
    kv: { [MOBILE_SERVER_KEY]: "https://morph.example.com" },
    location: "/e/default/settings/system",
    host: {
      "morph.desktop.getAutoUpdate": () => ({ enabled: savedEnabled, channel: "community" }),
      "morph.desktop.setAutoUpdate": (data: unknown) => {
        savedEnabled = Boolean((data as { enabled?: boolean })?.enabled);
        return { enabled: savedEnabled, channel: "community" };
      },
      "morph.desktop.checkUpdate": INSTALLABLE,
      "morph.desktop.installUpdate": { ok: true, version: "1.0.0" },
    },
    api: {
      "GET /proxy:/todo/tasks": { body: { items: [] } },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/topics": { body: { items: [] } },
      "GET /settings/auto-update": { body: { ...AUTO_UPDATE, auto_update: { enabled: true, channel: "community" } } },
      "POST /settings/auto-update/check": { body: SERVER },
    },
  });
  await app.waitFor("id:settings-update-server-state >> text:v0.9.0");
  expect(app.count("id:settings-update-auto")).toBe(1);
  // Automatic updates are off here: the app's own check (which downloads) waits for a press, and
  // nothing asked the host for it yet.
  await app.waitFor("id:settings-update-check");
  expect(app.shows("id:settings-update-head >> text:Not checked yet")).toBe(true);
  expect(app.host.calls().some((call) => call.name === "morph.desktop.checkUpdate")).toBe(false);
  expect(app.texts()).toContain("Automatic updates");

  // Toggling persists via desktop host RPC and never sends PUT /settings/auto-update to the remote server.
  await app.press("id:settings-update-auto");
  await app.waitUntil(() => app.host.calls().some((call) => call.name === "morph.desktop.setAutoUpdate"));
  expect(app.host.calls().find((call) => call.name === "morph.desktop.setAutoUpdate")?.data).toEqual({ enabled: true });
  expect(calls.some((call) => call.method === "PUT" && call.path === "/settings/auto-update")).toBe(false);

  // Check for updates offers in-place Restart to update even while connected to a remote server.
  await app.press("id:settings-update-check");
  await app.waitFor("Restart to update");
  expect(app.count("id:settings-update-shell-install")).toBe(1);
});
