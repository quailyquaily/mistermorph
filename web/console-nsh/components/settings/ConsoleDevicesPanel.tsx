// The devices that are logged in to this console (GET /auth/devices): each with when it was last
// used, and a way to log it out; one action logs out every device but this one. A console without
// a password has no devices to manage (`managed: false`), and the panel is not shown.
import { computed, effect, signal, Text, untracked, View } from "nsh";
import { apiFetch, formatTime } from "../../lib/core/context.js";
import { useNotice } from "../../lib/core/notices.js";
import { Button } from "../ui";
import { LoadingLine, SettingsCard } from "../settings-page/parts";
import { DialogShell, t } from "./DialogShell";

/** A device as the console lists it. */
export interface ConsoleDevice {
  id: string;
  /** What the device calls itself; "" for most. */
  name: string;
  /** "web", "desktop", "android", "ios", or "" for a login that did not say. */
  platform: string;
  /** The browser and the system its requests name, as proper names; "" when not recognised. */
  browser: string;
  system: string;
  last_ip: string;
  last_seen_at: string;
  current: boolean;
  /** It logs in without the password, by a key it holds (lib/deviceTrust.ts). */
  trusted: boolean;
  /** Paired via morph-relay-e2e/v1 E2EE QR or pairing link. */
  paired: boolean;
}

const PLATFORM_KEYS: Record<string, string> = {
  web: "devices_platform_web",
  desktop: "devices_platform_desktop",
  android: "devices_platform_android",
  ios: "devices_platform_ios",
};

/** What a device is called: its own name, else its browser and system, else its kind. */
export function deviceTitle(device: ConsoleDevice): string {
  if (device.name) return device.name;
  const told = [device.platform === "web" || !device.platform ? device.browser : "", device.system].filter(Boolean).join(" · ");
  if (told) return told;
  return PLATFORM_KEYS[device.platform] ? t(PLATFORM_KEYS[device.platform]) : t("devices_unknown");
}

/** The line under it: its kind (unless that is its title), when it was last used, and from where. */
export function deviceDetail(device: ConsoleDevice): string {
  const kind = PLATFORM_KEYS[device.platform] ? t(PLATFORM_KEYS[device.platform]) : "";
  return [
    kind === deviceTitle(device) ? "" : kind,
    device.paired ? t("devices_paired") : "",
    device.trusted ? t("devices_trusted") : "",
    device.last_seen_at ? t("devices_last_used", { time: formatTime(device.last_seen_at) }) : "",
    device.last_ip,
  ]
    .filter(Boolean)
    .join(" · ");
}

function normalizeDevice(item: any): ConsoleDevice {
  const text = (value: unknown) => (typeof value === "string" ? value : "");
  return {
    id: text(item?.id),
    name: text(item?.name),
    platform: text(item?.platform),
    browser: text(item?.browser),
    system: text(item?.system),
    last_ip: text(item?.last_ip),
    last_seen_at: text(item?.last_seen_at),
    current: item?.current === true,
    trusted: item?.trusted === true,
    paired: item?.paired === true,
  };
}

export function ConsoleDevicesPanel(props: { revision?: number; onRevoked?: () => void } = {}) {
  const notice = useNotice();
  const devices = signal<ConsoleDevice[]>([]);
  const managed = signal(false);
  const loading = signal(true);
  const busy = signal(false);
  // The device asked about, or "others" for every device but this one.
  const asking = signal<ConsoleDevice | "others" | null>(null);
  const error = signal("");
  const others = computed(() => devices().filter((device) => !device.current).length);
  let asked = 0;

  async function load() {
    const mine = ++asked;
    try {
      const body = await apiFetch("/auth/devices");
      if (mine !== asked) return;
      managed.set(body?.managed === true);
      devices.set((Array.isArray(body?.items) ? body.items : []).map(normalizeDevice).filter((device: ConsoleDevice) => device.id));
    } catch {
      if (mine !== asked) return;
      notice.error(t("devices_load_failed"));
    } finally {
      if (mine === asked) loading.set(false);
    }
  }
  void load();
  let lastRevision = untracked(() => props.revision ?? 0);
  effect(() => {
    const rev = props.revision ?? 0;
    if (rev !== lastRevision) {
      lastRevision = rev;
      void load();
    }
  });

  function ask(target: ConsoleDevice | "others") {
    error.set("");
    asking.set(target);
  }

  async function logOut() {
    const target = asking();
    if (!target || busy()) return;
    busy.set(true);
    error.set("");
    try {
      await apiFetch("/auth/devices/revoke", { method: "POST", body: target === "others" ? { others: true } : { id: target.id } });
      asking.set(null);
      props.onRevoked?.();
      await load();
    } catch {
      error.set(t(target === "others" ? "devices_log_out_others_failed" : "devices_log_out_failed"));
    } finally {
      busy.set(false);
    }
  }

  const askingTitle = () => {
    const target = asking();
    return target === "others" ? t("devices_log_out_others") : t("devices_log_out_title");
  };
  const askingText = () => {
    const target = asking();
    if (!target) return "";
    return target === "others" ? t("devices_log_out_others_confirm") : t("devices_log_out_confirm", { name: deviceTitle(target) });
  };

  return (
    <If when={loading() || managed()}>
      <View testID="console-devices">
        <SettingsCard
          title={t("devices_title")}
          list
          metaLead={
            <If when={!loading()}>
              <Text class="font-mono text-xs text-(--text-xs) font-semibold text-foreground">{String(devices().length)}</Text>
            </If>
          }
          actions={
            <If when={others() > 0}>
              <Button variant="plain" size="xs" label={t("devices_log_out_others")} disabled={busy()} onPress={() => ask("others")} testID="console-devices-log-out-others" />
            </If>
          }
        >
          <If when={loading()}>
            <LoadingLine />
          </If>
          <View>
            <Each of={devices()} key={(device) => device.id}>
              {(device, index) => (
                <View class={`flex-row items-center justify-between gap-3 px-2 py-2.5 ${index() > 0 ? "border-t border-line-soft" : ""}`} testID={`console-device-${device().id}`}>
                  <View class="min-w-0 flex-1 gap-1">
                    <Text class="text-sm text-(--text-sm) font-semibold text-foreground line-clamp-1">{deviceTitle(device())}</Text>
                    <If when={deviceDetail(device())}>
                      <Text class="text-xs text-(--text-xs) text-subtle line-clamp-1">{deviceDetail(device())}</Text>
                    </If>
                  </View>
                  <If
                    when={device().current}
                    else={<Button variant="outlined" size="xs" label={t("devices_log_out")} disabled={busy()} onPress={() => ask(device())} testID={`console-device-log-out-${device().id}`} />}
                  >
                    <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="console-device-current">
                      {t("devices_this")}
                    </Text>
                  </If>
                </View>
              )}
            </Each>
          </View>
        </SettingsCard>

        <DialogShell
          open={!!asking()}
          title={askingTitle()}
          size="sm"
          closeDisabled={busy()}
          onClose={() => asking.set(null)}
          testID="console-devices-dialog"
          footer={
            <>
              <Button variant="outlined" label={t("action_cancel")} disabled={busy()} onPress={() => asking.set(null)} />
              <Button variant="danger" label={t("devices_log_out")} loading={busy()} disabled={busy()} onPress={() => void logOut()} testID="console-devices-confirm" />
            </>
          }
        >
          <Text class="text-sm text-(--text-sm) text-foreground">{askingText()}</Text>
          <If when={error()}>
            <Text class="text-sm text-(--text-sm) text-danger" role="alert" testID="console-devices-error">
              {error()}
            </Text>
          </If>
        </DialogShell>
      </View>
    </If>
  );
}
