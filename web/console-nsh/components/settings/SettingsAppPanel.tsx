// Settings' App section (the Vue console's SettingsAppPanel: install this agent as an app) and the
// Updates card of the System section: a head that says where things stand with the one action it
// needs (the design is the "Updates panel redesign" canvas), the shell's and the core's versions
// below it, what is new in the release found, and automatic updates (the desktop app's own: only it
// downloads in the background). The desktop app installs a downloaded update itself, on a press of
// "Restart to update".
import { cleanup, computed, effect, Image, signal, Text, untracked, View } from "nsh";
import appLogo from "../../assets/images/app_logo_current.svg";
import { endpointApiFetch, endpointState, localeState, runtimeEndpointByRef } from "../../lib/core/context.js";
import { canCheckDesktopUpdate } from "../../lib/core/desktop-runtime.js";
import { endpointDisplayItem } from "../../lib/core/endpoints.js";
import { pushNotice } from "../../lib/core/notices.js";
import {
  canInstallDesktopUpdate,
  checkDesktopUpdate,
  copyText,
  downloadTarget,
  getDesktopAutoUpdate,
  hasDesktopAutoUpdate,
  installDesktopUpdate,
  isDesktop,
  onRemoteServer,
  openExternal,
  origin,
  setDesktopAutoUpdate,
  shellInfo,
} from "../../lib/platform";
import { shellCheck, shellReleaseAnswer } from "../../lib/updateTargets";
import { type DownloadFile, type DownloadTarget, downloadChoice, downloadQuery, systemName, UNKNOWN_TARGET } from "../../lib/downloadTarget";
import { Button, confirm, Markdown } from "../ui";
import { isMobile } from "../../lib/shell";
import { SettingRow, SettingsCard, SettingSwitch } from "../settings-page/parts";
import { createImageUse, ImageOf } from "../shared/usableImage";
import { t } from "./DialogShell";

const UPDATE_RELEASES_URL = "https://mistermorph.com/releases/";
// The release source every check reads. The card offers no channel to pick: a check names this one
// itself, whatever channel the server's settings hold, and never saves it there.
const UPDATE_CHANNEL = "community";

/* ---------- App ---------- */

/** Whether a browser would offer to install from this origin: HTTPS or a loopback address. */
function secureOrigin() {
  try {
    const url = new URL(origin());
    return url.protocol === "https:" || ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
  } catch {
    return false;
  }
}

/** The agent's profile image as the app's icon, or the app's logo until one can be shown. */
function AppIcon(props: { image: string }) {
  const image = createImageUse(() => props.image);
  return (
    <View class="overflow-hidden rounded-[14px] border border-line/70 bg-paper" style={{ width: 56, height: 56 }} testID="settings-app-icon">
      <If when={!image.usable()}>
        <Image src={appLogo} accessibilityElementsHidden class="absolute left-0 top-0 overflow-hidden" style={{ width: 54, height: 54 }} />
      </If>
      <ImageOf use={image} class="absolute left-0 top-0" style={{ width: 54, height: 54 }} />
    </View>
  );
}

/**
 * Installs the console as an app for the selected agent, named after it and with its profile image.
 * The browser's install offer (`beforeinstallprompt`) does not reach an nsh app, so the panel says
 * how to install from the browser's own menu ("waiting") or why it cannot ("insecure"). Only a web
 * browser shows it (General checks `isBrowser`): the desktop and phone apps are installed already.
 */
export function SettingsAppPanel() {
  const agent = () => {
    const item = runtimeEndpointByRef(endpointState.selectedRef);
    if (!item) return null;
    return {
      name: String(item.agent_name || "").trim() || endpointDisplayItem(item, t).title,
      image: String(item.profile_image_url || "").trim(),
    };
  };
  const mode = () => (secureOrigin() ? "waiting" : "insecure");
  const hint = () => t(`settings_app_hint_${mode()}`);

  return (
    <View class="gap-4" testID="settings-app">
      <SettingsCard title={t("settings_app_title")}>
        <If when={agent()} else={<Text class="text-sm text-(--text-sm) text-muted-foreground">{t("settings_app_no_agent")}</Text>}>
          {(current) => (
            <View class="flex-row flex-wrap items-center gap-3.5">
              <AppIcon image={current().image} />
              <View class="min-w-0 flex-1 gap-1">
                <Text class="text-base text-(--text-base) font-semibold text-subtle" style={{ numberOfLines: 1 }}>
                  {current().name}
                </Text>
                <Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground" testID="settings-app-hint">
                  {hint()}
                </Text>
              </View>
              <If when={mode() === "waiting"}>
                <Button variant="primary" size="xs" icon="PhDownloadSimple" label={t("settings_app_install")} disabled />
              </If>
            </View>
          )}
        </If>
      </SettingsCard>
    </View>
  );
}

/* ---------- Updates ---------- */

export interface SettingsUpdatePanelProps {
  /** The endpoint whose /settings/auto-update is shown: the console's own (`ep_console_local`). */
  endpointRef: string;
  /** The Settings page's config revision (`settingsConfigRevision`), sent with a change. */
  configRevision?: string;
  /** A change saved: the config file's new revision, for the page's other saves. */
  onConfigRevision?: (revision: string) => void;
}

interface UpdateResult {
  status?: string;
  channel?: string;
  channel_switch?: boolean;
  update_available?: boolean;
  current_version?: string;
  latest_version?: string;
  release_date?: string;
  release_notes?: string;
  checksum?: string;
  asset_url?: string;
  /** The server's own platform (`linux-amd64`), which `asset_url` and `checksum` are for. */
  platform?: string;
  /** The file for the machine the Console runs on (`download_os` in the check). */
  download?: unknown;
  /**
   * The desktop app's own check only: the update is downloaded and the app can install it itself
   * (`morph.desktop.installUpdate`). Otherwise `install_reason` says why not (`no_key`,
   * `unsigned`, `bad_signature`, `not_newer`, `package_format`, `translocated`, `not_writable`,
   * `not_downloaded`, `unsupported_os`), and the card offers the download as before.
   */
  installable?: boolean;
  install_reason?: string;
}

const trim = (value: unknown) => String(value ?? "").trim();

function displayVersion(version: unknown) {
  const value = trim(version);
  if (!value || value.toLowerCase() === "dev") return "dev";
  return value.startsWith("v") ? value : `v${value}`;
}

function channelLabel(channel: unknown) {
  const value = trim(channel);
  return value === "community" || value === "pro" ? t(`settings_update_channel_${value}`) : value;
}

/** The release notes as a plain list: no "## Changelog" heading, short commit hashes. */
export function releaseNotesSource(notes: unknown) {
  return String(notes || "")
    .replace(/^\s*#{1,6}\s*changelog\s*$/im, "")
    .replace(/^(\s*[-*+]\s+)([0-9a-f]{40})\b/gim, (_, bullet: string, sha: string) => `${bullet}\`${sha.slice(0, 7)}\``)
    .trim();
}

/** One entry of the shared release notes: a release, and the components whose check found it. */
export interface ReleaseNote {
  key: string;
  targets: UpdateTarget[];
  version: string;
  date: string;
  notes: string;
}

/**
 * The releases the checks found as one list of notes. Components that found the same version with
 * the same notes (apart from spacing) share one entry; a different version, or other notes for the
 * same version, is its own entry. In the order given.
 */
export function releaseNoteEntries(found: { target: UpdateTarget; version: unknown; date?: unknown; notes?: unknown }[]): ReleaseNote[] {
  const entries: ReleaseNote[] = [];
  for (const item of found) {
    const version = trim(item.version);
    if (!version) continue;
    const notes = releaseNotesSource(item.notes);
    const key = `${displayVersion(version)}\n${notes.replace(/\s+/g, " ")}`;
    const same = entries.find((entry) => entry.key === key);
    if (same) {
      if (!same.targets.includes(item.target)) same.targets.push(item.target);
      if (!same.date) same.date = trim(item.date);
      continue;
    }
    entries.push({ key, targets: [item.target], version: displayVersion(version), date: trim(item.date), notes });
  }
  return entries;
}

function formatReleaseDate(raw: string) {
  const date = raw ? new Date(raw) : null;
  if (!date || Number.isNaN(date.getTime())) return "";
  try {
    return new Intl.DateTimeFormat(localeState.lang || undefined, { dateStyle: "medium" }).format(date);
  } catch {
    return date.toISOString().slice(0, 10);
  }
}

const Row = SettingRow;

/** Which version a row of the Updates card is about: the installed app's (`shell`) or the connected server's. */
export type UpdateTarget = "shell" | "server";

/**
 * One target's update check: whether it runs, its answer or error, and what the answer's download
 * is for (the desktop app's own check, a device's system, or none: a server-only check).
 */
function createUpdateCheck() {
  const checking = signal(false);
  const result = signal<UpdateResult | null>(null);
  const error = signal("");
  const native = signal(false);
  const device = signal<DownloadTarget>(UNKNOWN_TARGET);
  // The check asked for no device's file (the server's check from a native app): the release box
  // points at the releases page for the server's builds.
  const serverOnly = signal(false);
  const copied = signal(false);
  // "Restart to update": the install is running (the app closes when it is done), or what it
  // failed with. A new check starts over.
  const installing = signal(false);
  const installError = signal("");
  return {
    installing,
    installError,
    checking,
    result,
    error,
    native,
    device,
    serverOnly,
    copied,
    reset() {
      checking.set(false);
      result.set(null);
      error.set("");
      copied.set(false);
      installing.set(false);
      installError.set("");
    },
    // idle: not checked yet; current, available, unknown (a dev build), or error after a check.
    state: computed(() => {
      if (checking()) return "checking";
      if (error()) return "error";
      const current = result();
      if (!current) return "idle";
      if (current.update_available === true || current.channel_switch === true) return "available";
      if (current.status === "current_version_unknown") return "unknown";
      return "current";
    }),
  };
}
type UpdateCheck = ReturnType<typeof createUpdateCheck>;

/**
 * The Updates card. Its head (the app's logo, a title, a line under it, one action) tells the check
 * that matters most (`lead`): a release found, else a failed check, one running, a development
 * build, one not run, and last "Up to date". Below it, a row per component with its installed
 * version and, when its check found one, the release (`v0.3.206 → v0.3.207`); a failed check says
 * so in its row. Each version comes from its own source and has its own check:
 * - Shell version: the installed app the Console runs in (lib/platform.ts `shellInfo`), absent in a
 *   browser. The desktop app checks for itself; the Android app compares its installed version with
 *   the release's (the server's check with `download_os=android` reads the release feed and finds the
 *   APK); elsewhere, or without a known installed version, the row says checking is unavailable.
 * - Core version: the connected console server's (`GET /settings/auto-update`), checked by the
 *   server (`POST /settings/auto-update/check`). In a browser that check also names this device's
 *   download (`download_os`), as there is no shell to update.
 * A failed or missing lookup of one is "Unknown" there, never the other's version.
 * The card checks by itself when it opens, except the desktop app's own check while automatic
 * updates are off: that check downloads the release, so the head offers it instead.
 * What the checks found is told once, below the rows: the release notes as a list (each release
 * under its name when the shell and the core found different ones), with the releases page at
 * the section's top right.
 * Automatic updates are the desktop app's: it alone downloads a new version in the background, so
 * the switch is there only in it. A browser and the phone apps show no switch at all.
 */
export function SettingsUpdatePanel(props: SettingsUpdatePanelProps) {
  const loading = signal(false);
  const buildChannel = signal("");
  const enabled = signal(false);
  const revision = signal("");
  const saving = signal(false);
  // The server's version: "loading" until its lookup answers, then "known" or "unknown" (failed,
  // or an answer without one). Each load starts over, so another server never shows the last one's.
  const serverLookup = signal<"loading" | "known" | "unknown">("loading");
  const serverVersion = signal("");
  // The shell is the host's, fixed for this run; null in a browser.
  const shell = shellInfo();
  const shellMode = shell ? shellCheck(shell, { checkUpdate: canCheckDesktopUpdate() }) : null;
  const checks: Record<UpdateTarget, UpdateCheck> = { shell: createUpdateCheck(), server: createUpdateCheck() };
  let seq = 0;
  const copiedTimers: Partial<Record<UpdateTarget, ReturnType<typeof setTimeout>>> = {};
  cleanup(() => {
    seq += 1;
    for (const timer of Object.values(copiedTimers)) if (timer) clearTimeout(timer);
  });

  const endpointRef = () => untracked(() => trim(props.endpointRef));
  const isCurrent = (requestSeq: number, target: string) => requestSeq === seq && target === endpointRef();

  function apply(payload: any) {
    const settings = payload?.auto_update || {};
    enabled.set(settings.enabled === true);
    const next = trim(payload?.config_revision);
    if (next) revision.set(next);
  }

  /** Reads the server's settings; true when they came. */
  async function load(): Promise<boolean> {
    const requestSeq = ++seq;
    const target = endpointRef();
    loading.set(true);
    serverLookup.set("loading");
    serverVersion.set("");
    buildChannel.set("");
    checks.shell.reset();
    checks.server.reset();
    const localAutoUpdate = hasDesktopAutoUpdate();
    const desktopPrefPromise = localAutoUpdate ? getDesktopAutoUpdate().catch(() => null) : Promise.resolve(null);
    try {
      const [data, desktopPref] = await Promise.all([
        endpointApiFetch(target, "/settings/auto-update"),
        desktopPrefPromise,
      ]);
      if (!isCurrent(requestSeq, target)) return false;
      const version = trim(data?.current_version);
      serverVersion.set(version);
      serverLookup.set(version ? "known" : "unknown");
      buildChannel.set(trim(data?.build_channel));
      if (localAutoUpdate) {
        const next = trim(data?.config_revision);
        if (next) revision.set(next);
        enabled.set(desktopPref ? desktopPref.enabled === true : data?.auto_update?.enabled === true);
      } else {
        apply(data);
      }
      return true;
    } catch (e) {
      const desktopPref = await desktopPrefPromise;
      if (!isCurrent(requestSeq, target)) return false;
      if (localAutoUpdate && desktopPref) {
        enabled.set(desktopPref.enabled === true);
      }
      serverLookup.set("unknown");
      pushNotice({ type: "error", text: (e as Error)?.message || t("msg_load_failed") });
      return false;
    } finally {
      if (isCurrent(requestSeq, target)) loading.set(false);
    }
  }

  async function save(change: Record<string, unknown>) {
    const target = endpointRef();
    saving.set(true);
    try {
      const payload = await endpointApiFetch(target, "/settings/auto-update", {
        method: "PUT",
        body: { config_revision: untracked(() => props.configRevision) || untracked(revision), auto_update: change },
      });
      if (target !== endpointRef()) return;
      apply({ ...payload, build_channel: untracked(buildChannel) });
      // Keep the page's other System saves on the new revision of the same config file.
      const next = trim(payload?.config_revision);
      if (next) props.onConfigRevision?.(next);
    } catch (e) {
      pushNotice({ type: "error", text: (e as Error)?.message || t("msg_save_failed") });
      await load();
    } finally {
      saving.set(false);
    }
  }

  async function saveDesktopAutoUpdate(value: boolean, previous: boolean) {
    saving.set(true);
    try {
      const saved = await setDesktopAutoUpdate({ enabled: value });
      enabled.set(saved?.enabled === true);
    } catch (e) {
      enabled.set(previous);
      pushNotice({ type: "error", text: (e as Error)?.message || t("msg_save_failed") });
    } finally {
      saving.set(false);
    }
  }

  function setEnabled(value: boolean) {
    const previous = untracked(enabled);
    if (value === previous) return;
    if (hasDesktopAutoUpdate()) {
      enabled.set(value);
      void saveDesktopAutoUpdate(value, previous);
      return;
    }
    if (onRemoteServer()) return;
    enabled.set(value);
    void save({ enabled: value });
  }

  const shellCheckable = () => Boolean(shellMode && shellMode.mode !== "unavailable");
  /** The components there is a check for: the server always, the shell when it has one. */
  const checkable = (): UpdateTarget[] => (shellCheckable() ? ["shell", "server"] : ["server"]);
  const checkingAny = () => checks.shell.checking() || checks.server.checking();
  const checkDisabled = () => loading() || checkingAny();

  /** The server's check: its release, with the file for `device` when one is named. */
  async function serverCheck(target: string, device: DownloadTarget | null) {
    const query = [`channel=${encodeURIComponent(UPDATE_CHANNEL)}`, device ? downloadQuery(device) : ""].filter(Boolean).join("&");
    return (await endpointApiFetch(target, `/settings/auto-update/check?${query}`, { method: "POST" })) as UpdateResult;
  }

  /** Every check there is, side by side. Each ends for itself, so one's failure leaves the other's answer. */
  async function checkAll() {
    if (untracked(checkDisabled)) return;
    await Promise.all(checkable().map((which) => runCheck(which)));
  }

  async function runCheck(which: UpdateTarget) {
    const check = checks[which];
    if (untracked(() => loading() || check.checking())) return;
    if (which === "shell" && (!shell || !shellMode || shellMode.mode === "unavailable")) return;
    check.checking.set(true);
    check.error.set("");
    check.copied.set(false);
    check.installError.set("");
    const requestSeq = seq;
    const target = endpointRef();
    try {
      let device = UNKNOWN_TARGET;
      let native = false;
      let serverOnly = false;
      let answer: UpdateResult;
      if (which === "shell" && shellMode?.mode === "native") {
        // The desktop app checks for itself: its own version against its release.
        native = true;
        answer = (await checkDesktopUpdate(UPDATE_CHANNEL)) as UpdateResult;
      } else if (which === "shell" && shellMode?.mode === "release" && shell) {
        // The release's file for this app's system, its version compared with the installed one.
        device = { os: shellMode.os, arch: "" };
        answer = shellReleaseAnswer(shell.version, await serverCheck(target, device));
      } else if (!shell) {
        // A browser has no shell: the server's check also names this device's download.
        device = await downloadTarget();
        answer = await serverCheck(target, device);
      } else {
        serverOnly = true;
        answer = await serverCheck(target, null);
      }
      if (!isCurrent(requestSeq, target)) return;
      check.native.set(native);
      check.device.set(device);
      check.serverOnly.set(serverOnly);
      check.result.set(answer);
      if (which === "server") {
        const version = trim(answer?.current_version);
        if (version) {
          serverVersion.set(version);
          serverLookup.set("known");
        }
      }
    } catch (e) {
      if (isCurrent(requestSeq, target)) {
        check.result.set(null);
        check.error.set((e as Error)?.message || t("msg_load_failed"));
      }
    } finally {
      if (isCurrent(requestSeq, target)) check.checking.set(false);
    }
  }

  // Where the core runs: inside the desktop app, or on the server the Console talks to.
  const coreHost = () => {
    try {
      return new URL(origin()).host;
    } catch {
      return "";
    }
  };
  const coreLocal = () => isDesktop() && !onRemoteServer();
  const coreNote = () => (coreLocal() ? t("settings_update_core_local") : coreHost() ? t("settings_update_core_on", { host: coreHost() }) : "");
  const shellNote = () => {
    if (!shell) return "";
    if (shellMode?.mode === "unavailable") {
      if (shellMode.reason === "store") return t("settings_update_shell_store");
      return shellMode.reason === "unknown_version" ? t("settings_update_shell_unknown_version") : t("settings_update_shell_unsupported");
    }
    return t(`settings_update_shell_${shell.kind}`);
  };
  const versionOrUnknown = (version: string) => (version ? displayVersion(version) : t("settings_update_version_unknown"));
  // The installed app's version, from its host only; "Unknown" when the host cannot tell.
  const shellVersion = () => {
    if (!shell) return "";
    const fromCheck = checks.shell.native() ? trim(checks.shell.result()?.current_version) : "";
    return versionOrUnknown(shell.version || fromCheck);
  };
  // The core's version, from its server only. A build of another channel than the one the checks
  // read says so, as its check then offers a switch.
  const coreVersion = () => {
    if (serverLookup() === "loading") return t("settings_update_version_loading");
    if (serverLookup() === "unknown") return versionOrUnknown("");
    const built = buildChannel();
    const version = displayVersion(serverVersion());
    return built && built !== UPDATE_CHANNEL ? `${version} · ${channelLabel(built)}` : version;
  };

  /**
   * The check the head of the card is about. A shell not checked yet comes first: its check waits
   * for a press (the desktop app's downloads the release), and the head is where that press is.
   * Then the first that found a release, else the first that failed, one still running, a
   * development build, and last an up-to-date one. The shell comes before the core: updating the
   * app is what this device can do itself.
   */
  const lead = computed((): UpdateTarget => {
    const targets = checkable();
    if (targets.includes("shell") && checks.shell.state() === "idle") return "shell";
    const first = (state: string) => targets.find((which) => checks[which].state() === state);
    return first("available") ?? first("error") ?? first("checking") ?? first("unknown") ?? first("idle") ?? first("current") ?? "server";
  });
  // From opening until the checks that run by themselves have started, the head says it checks.
  const starting = signal(true);
  const leadState = () => (loading() || starting() ? "checking" : checks[lead()].state());
  const leadResult = () => checks[lead()].result();
  // The desktop app's own download, ready for "Restart to update".
  const installable = (which: UpdateTarget) => {
    const check = checks[which];
    return which === "shell" && check.native() && canInstallDesktopUpdate() && check.result()?.installable === true && !check.installError();
  };
  const heroTitle = () => {
    const current = leadResult();
    const version = displayVersion(current?.latest_version);
    switch (leadState()) {
      case "checking":
        return t("settings_update_checking");
      case "error":
        return t("settings_update_check_failed");
      case "available":
        if (current?.channel_switch === true) return t("settings_update_switch_available", { channel: channelLabel(current?.channel), version });
        if (installable(lead())) return t("settings_update_ready", { version });
        return lead() === "server" && shell ? t("settings_update_core_available", { version }) : t("settings_update_available", { version });
      case "unknown":
        return t("settings_update_dev_title");
      case "current":
        return t("settings_update_up_to_date");
      default:
        return t("settings_update_not_checked");
    }
  };
  // The line under the head's title: what the release is waiting on. The download's own notes
  // (installing, a failure, why there is no file) are the release's, below it.
  const heroNote = () => {
    const which = lead();
    const check = checks[which];
    const state = leadState();
    if (state === "unknown") return t("settings_update_dev_note", { version: displayVersion(leadResult()?.latest_version) });
    if (state !== "available" || check.installing() || check.installError()) return "";
    if (installable(which)) return t("settings_update_ready_note");
    if (which === "shell" && check.native() && trim(leadResult()?.install_reason)) return t("settings_update_cannot_install");
    if (which === "server" && check.serverOnly()) return coreLocal() || !coreHost() ? t("settings_update_core_where") : t("settings_update_core_where_on", { host: coreHost() });
    return "";
  };

  /** A component's row: its name, what it is, its installed version and the release its check found. */
  function versionRow(which: UpdateTarget, first: boolean) {
    const check = checks[which];
    const newer = () => (check.state() === "available" ? displayVersion(check.result()?.latest_version) : "");
    return (
      <Row
        first={first}
        inline
        title={t(which === "shell" ? "settings_update_shell_title" : "settings_update_core_title")}
        note={which === "shell" ? shellNote() : coreNote()}
        testID={`settings-update-${which}`}
        status={
          <If when={check.error()}>
            <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-danger" testID={`settings-update-${which}-error`}>
              {t("settings_update_failed", { error: check.error() })}
            </Text>
          </If>
        }
      >
        <View class="shrink-0 flex-row items-center gap-1.5" testID={`settings-update-${which}-state`}>
          <Text class="text-sm text-(--text-sm) leading-(--leading-18-9) tabular-nums text-foreground" testID={`settings-update-${which}-version`}>
            {which === "shell" ? shellVersion() : coreVersion()}
          </Text>
          <If when={newer()}>
            <Text class="text-sm text-(--text-sm) leading-(--leading-18-9) tabular-nums text-ink" testID={`settings-update-${which}-latest`}>
              {`→ ${newer()}`}
            </Text>
          </If>
        </View>
      </Row>
    );
  }

  // What the checks found, for the notes: the shell's first.
  const noteEntries = computed(() => {
    const found = [];
    for (const which of ["shell", "server"] as const) {
      const check = checks[which];
      const state = check.state();
      const current = check.result();
      if ((state === "available" || state === "unknown") && trim(current?.latest_version)) {
        found.push({ target: which, version: current?.latest_version, date: current?.release_date, notes: current?.release_notes });
      }
    }
    return releaseNoteEntries(found);
  });
  const noteTitle = (entry: ReleaseNote) =>
    t("settings_update_notes_entry", {
      component: t(entry.targets.length > 1 ? "settings_update_component_both" : `settings_update_component_${entry.targets[0]}`),
      version: entry.version,
    });
  // One release: its version is the section's title and its date stands beside it. Several (the
  // shell and the core found different ones): each is named above its notes.
  const singleNote = () => (noteEntries().length === 1 ? noteEntries()[0] : null);
  const notesTitle = () => {
    const single = singleNote();
    return single ? t("settings_update_whats_new_in", { version: single.version }) : t("settings_update_whats_new");
  };
  const runAll = () => void checkAll();

  // Loads when shown and when the endpoint changes, then checks what costs nothing to check: the
  // desktop app's own check downloads the release, so it runs by itself only while automatic
  // updates are on. Otherwise the head offers the check.
  effect(() => {
    void props.endpointRef;
    untracked(() => {
      starting.set(true);
      const loaded = load();
      const requestSeq = seq;
      // A server that could not be read is not checked by itself either: the head offers the check.
      void loaded.then((ok) => {
        if (requestSeq !== seq) return;
        if (ok) {
          const native = shellMode?.mode === "native";
          const auto = checkable().filter((which) => !(which === "shell" && native && !untracked(enabled)));
          // Each check marks itself running before it awaits anything.
          void Promise.all(auto.map((which) => runCheck(which)));
        }
        starting.set(false);
      });
    });
  });

  const heroAction = (which: UpdateTarget) => (
    <If
      when={leadState() === "available"}
      else={
        <If when={leadState() === "error" || leadState() === "idle"}>
          <Button
            variant="outlined"
            size="xs"
            label={t(leadState() === "error" ? "settings_update_retry" : "settings_update_check_action")}
            disabled={checkDisabled()}
            onPress={runAll}
            testID="settings-update-check"
          />
        </If>
      }
    >
      <ReleaseAction target={which} check={checks[which]} installable={() => installable(which)} />
    </If>
  );

  return (
    <SettingsCard title={t("settings_auto_update_card_title")} list>
      <View testID="settings-update">
        <View class="flex-row flex-wrap items-center gap-x-3.5 gap-y-3 py-3" testID="settings-update-head">
          <View class="overflow-hidden rounded-[14px] border border-line/70 bg-paper" style={{ width: 56, height: 56 }}>
            <Image src={appLogo} accessibilityElementsHidden class="absolute left-0 top-0 overflow-hidden" style={{ width: 54, height: 54 }} />
          </View>
          <View class="min-w-[180px] flex-1 gap-1">
            <Text role="header" class="text-base text-(--text-base) font-semibold text-subtle" testID="settings-update-title">
              {heroTitle()}
            </Text>
            <If when={heroNote()}>
              <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground" testID="settings-update-note">
                {heroNote()}
              </Text>
            </If>
            <If when={leadState() === "available"}>
              <If when={lead() === "shell"} else={<ReleaseDetails target="server" check={checks.server} installable={() => installable("server")} timers={copiedTimers} />}>
                <ReleaseDetails target="shell" check={checks.shell} installable={() => installable("shell")} timers={copiedTimers} />
              </If>
            </If>
          </View>
          <If when={lead() === "shell"} else={heroAction("server")}>
            {heroAction("shell")}
          </If>
        </View>
        <If when={shell}>{versionRow("shell", false)}</If>
        {versionRow("server", false)}
        <If when={noteEntries().length > 0}>
          <View class="gap-2.5 border-t border-line-soft pb-4 pt-3" testID="settings-update-notes">
            <View class="min-h-8 flex-row items-center gap-3">
              <Text role="header" class="min-w-0 flex-1 text-sm text-(--text-sm) font-medium text-foreground">
                {notesTitle()}
              </Text>
              <If when={singleNote() && formatReleaseDate(singleNote()!.date)}>
                <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="settings-update-notes-date">
                  {formatReleaseDate(singleNote()?.date ?? "")}
                </Text>
              </If>
              <Button
                variant="outlined"
                size="xs"
                icon="PhArrowUpRight"
                label={t("settings_update_all_releases")}
                onPress={() => openExternal(`${UPDATE_RELEASES_URL}?channel=${UPDATE_CHANNEL}`)}
                testID="settings-update-all-releases"
              />
            </View>
            <Each of={noteEntries()} key={(entry) => entry.key}>
              {(entry) => (
                <View class="gap-1.5" testID="settings-update-note-entry">
                  <If when={!singleNote()}>
                    <View class="flex-row flex-wrap items-center gap-x-2 gap-y-1">
                      <Text class="text-xs text-(--text-xs) font-semibold text-subtle" testID="settings-update-note-title">
                        {noteTitle(entry())}
                      </Text>
                      <If when={formatReleaseDate(entry().date)}>
                        <Text class="text-xs text-(--text-xs) text-muted-foreground">{formatReleaseDate(entry().date)}</Text>
                      </If>
                    </View>
                  </If>
                  <If when={entry().notes} else={<Text class="text-xs text-(--text-xs) text-muted-foreground">{t("settings_desktop_update_changelog_empty")}</Text>}>
                    <Markdown source={entry().notes} class="text-xs text-(--text-xs)" />
                  </If>
                </View>
              )}
            </Each>
          </View>
        </If>
        <If when={isDesktop() && (hasDesktopAutoUpdate() || !onRemoteServer())}>
          <Row inline title={t("settings_update_auto_title")} note={t("settings_update_auto_hint")}>
            <SettingSwitch
              checked={enabled()}
              disabled={loading() || saving()}
              onChange={setEnabled}
              accessibilityLabel={t("settings_update_auto_title")}
              testID="settings-update-auto"
            />
          </Row>
        </If>
      </View>
    </SettingsCard>
  );
}

/** The download a check found: one file, a pick of several, or none (and why). */
function releaseChoice(check: UpdateCheck) {
  return computed(() => (check.serverOnly() ? ({ kind: "none", reason: "server" } as const) : downloadChoice(check.result(), check.device(), check.native())));
}

/**
 * Under the head's title, for a release that waits on a download by hand: why there is no file to
 * download (or that one must be picked), the install's progress or failure, and the checksum of the
 * one file offered (never the server's own when the download is another's). A release the desktop
 * app installs itself shows no checksum: the app checks the file's signature.
 */
function ReleaseDetails(props: {
  target: UpdateTarget;
  check: UpdateCheck;
  installable: () => boolean;
  timers: Partial<Record<UpdateTarget, ReturnType<typeof setTimeout>>>;
}) {
  const check = props.check;
  const id = (name: string) => `settings-update-${props.target}-${name}`;
  const choice = releaseChoice(check);
  const downloadNote = () => {
    const current = choice();
    if (current.kind === "choose") return t("settings_update_download_choose");
    if (current.kind !== "none") return "";
    const device = check.device();
    const system = systemName(device.os, device.arch, t("settings_update_arch_apple_silicon"));
    switch (current.reason) {
      case "server":
        return "";
      case "unknown_platform":
        return t("settings_update_download_unknown");
      case "unreachable":
        return t("settings_update_download_unreachable");
      case "not_published":
        return system ? t("settings_update_download_missing", { system }) : t("settings_update_download_pick");
      default:
        return t("settings_update_download_pick");
    }
  };
  const checksum = () => {
    const current = choice();
    return props.installable() || current.kind !== "file" ? "" : trim(current.file.checksum);
  };
  const checksumShort = () => {
    const value = checksum().replace(/^sha256:/i, "");
    return value.length > 24 ? `${value.slice(0, 12)}…${value.slice(-8)}` : value;
  };

  async function copyChecksum() {
    const value = untracked(checksum);
    if (!value) return;
    try {
      await copyText(value);
      check.copied.set(true);
      pushNotice({ type: "success", text: t("settings_desktop_update_checksum_copied") });
      const timer = props.timers[props.target];
      if (timer) clearTimeout(timer);
      props.timers[props.target] = setTimeout(() => {
        check.copied.set(false);
        props.timers[props.target] = undefined;
      }, 1200);
    } catch (e) {
      pushNotice({ type: "error", text: (e as Error)?.message || t("msg_save_failed") });
    }
  }

  const noteClass = "text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground";
  return (
    <>
      <If when={check.installing()}>
        <Text class={noteClass} testID={id("install-progress")}>
          {t("settings_update_installing")}
        </Text>
      </If>
      <If when={check.installError()}>
        <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-danger" testID={id("install-error")}>
          {t("settings_update_install_failed", { error: check.installError() })}
        </Text>
      </If>
      <If when={!props.installable() && downloadNote()}>
        <Text class={noteClass} testID={id("download-note")}>
          {downloadNote()}
        </Text>
      </If>
      <If when={checksum()}>
        {/* The checksum is read as text; the button beside it copies it. */}
        <View class="flex-row items-center gap-1.5" testID={id("release")}>
          <Text class="text-xs text-(--text-xs) text-muted-foreground">SHA256</Text>
          <Text class="font-mono text-xs text-(--text-xs) text-foreground" testID={id("checksum-value")}>
            {checksumShort()}
          </Text>
          <Button
            variant="plain"
            size="xxs"
            iconOnly
            icon={check.copied() ? "PhCheckCircle" : "PhCopy"}
            label={`${t("action_copy")} SHA256`}
            title={checksum()}
            onPress={() => void copyChecksum()}
            testID={id("checksum")}
          />
        </View>
      </If>
    </>
  );
}

/**
 * The head's action for a release: "Restart to update" when the desktop app has the release
 * downloaded and can install it (`installable`: its check says so and the app has the host method,
 * `canInstallDesktopUpdate`), the file for this device, a download per build to pick from, or the
 * releases page. The press of "Restart to update" asks first, as it closes the app; while it
 * installs the button is busy; a failure is told under the title and the download comes back.
 * Nothing installs without that press.
 */
function ReleaseAction(props: { target: UpdateTarget; check: UpdateCheck; installable: () => boolean }) {
  const check = props.check;
  const id = (name: string) => `settings-update-${props.target}-${name}`;
  const result = () => check.result();
  const choice = releaseChoice(check);
  const singleFiles = () => {
    const current = choice();
    return current.kind === "file" ? [current.file] : [];
  };
  const choiceFiles = () => {
    const current = choice();
    return current.kind === "choose" ? current.files : [];
  };
  const fileLabel = (file: DownloadFile) => {
    const system = systemName(file.os, file.arch, t("settings_update_arch_apple_silicon"));
    return system ? t("settings_update_download_for", { system }) : t("settings_desktop_update_download_action");
  };

  async function install() {
    if (untracked(check.installing)) return;
    const ok = await confirm({
      title: t("settings_update_install_confirm_title"),
      text: t("settings_update_install_confirm_text", { version: displayVersion(untracked(result)?.latest_version) }),
      confirmLabel: t("settings_update_install_action"),
      cancelLabel: t("action_cancel"),
    });
    if (!ok || untracked(check.installing)) return;
    check.installing.set(true);
    check.installError.set("");
    try {
      // Resolved: the new app is in place and this one is closing. It stays busy until then.
      await installDesktopUpdate();
    } catch (e) {
      check.installing.set(false);
      check.installError.set((e as Error)?.message || String(e));
    }
  }

  function openReleases() {
    openExternal(`${UPDATE_RELEASES_URL}?channel=${encodeURIComponent(trim(untracked(result)?.channel) || UPDATE_CHANNEL)}`);
  }

  // A download names the system it is for on its own label. A button shows a glyph or text, not
  // both (ui.tsx Button), so these read as text alone.
  const downloadButton = (file: DownloadFile, testID: string) => (
    <Button variant="outlined" size="xs" label={fileLabel(file)} onPress={() => openExternal(file.url)} testID={testID} />
  );

  return (
    <View class={isMobile() ? "w-full items-start gap-2" : "items-end gap-2"} testID={id("downloads")}>
      <If
        when={props.installable()}
        else={
          <If
            when={choice().kind === "file"}
            else={
              <If
                when={choice().kind === "choose"}
                else={
                  <Button variant="outlined" size="xs" label={t("settings_update_open_releases")} onPress={openReleases} testID={id("open-releases")} />
                }
              >
                <Each of={choiceFiles()} key={(file) => file.url}>
                  {(file) => downloadButton(file(), id(`download-${file().os}-${file().arch}`))}
                </Each>
              </If>
            }
          >
            <Each of={singleFiles()} key={(file) => file.url}>
              {(file) => downloadButton(file(), id("download"))}
            </Each>
          </If>
        }
      >
        <Button
          variant="primary"
          size="xs"
          label={t("settings_update_install_action")}
          loading={check.installing()}
          disabled={check.installing()}
          onPress={() => void install()}
          testID={id("install")}
        />
      </If>
    </View>
  );
}
