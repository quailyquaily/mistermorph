// Settings > Remote Control: zero-knowledge E2EE pairing (morph-relay-e2e/v1), LAN Direct listener
// controls, SVG QR code, copyable pairing link, code rotation, and 4000 takeover reconnect.
import { Buffer } from "buffer";
import { cleanup, computed, effect, Image, signal, Text, untracked, View } from "nsh";
import { redactPairingURI } from "../../lib/core/relayE2E.js";
import { useNotice } from "../../lib/core/notices.js";
import { copyText } from "../../lib/platform";
import { toString as qrToString } from "../../lib/vendor/qrcode.js";
import { CARD_CORNERS } from "../corners";
import { SettingField, SettingsCard, SettingToggleRow } from "../settings-page/parts";
import { Button, StatusMark, TextField } from "../ui";
import { DialogShell, t } from "./DialogShell";
import type { SettingsStore } from "../../pages/settings/store";

const PAIRING_POLL_CONNECTING_MS = 1500;
const PAIRING_POLL_SETTLED_MS = 5000;
const QR_FRAME_SIZE = 184;

function pairingQrSvgDataURL(uri: string): string {
  if (!uri) return "";
  try {
    let svg = "";
    (qrToString as any)(
      uri,
      { type: "svg", errorCorrectionLevel: "M", margin: 2, color: { dark: "#111318", light: "#ffffff" } },
      (_err: unknown, markup: string) => {
        svg = typeof markup === "string" ? markup : "";
      },
    );
    if (!svg) return "";
    return `data:image/svg+xml;base64,${Buffer.from(svg, "utf8").toString("base64")}`;
  } catch {
    return "";
  }
}

export function ConsolePairingPanel(props: { s: SettingsStore }) {
  const notice = useNotice();
  const copied = signal(false);
  const rotateOpen = signal(false);
  const rotating = signal(false);
  const reconnecting = signal(false);
  const portDraft = signal("");
  const portEdited = signal(false);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;
  cleanup(() => {
    if (copyTimer !== null) clearTimeout(copyTimer);
  });

  const st = () => props.s.consolePairingStatus();
  const busy = () => props.s.consoleLoading() || props.s.consoleSaving() || rotating() || reconnecting();

  const configuredEnabled = () => {
    const raw = props.s.consoleConfigValues()["console.pairing.enabled"];
    return typeof raw === "boolean" ? raw : st().enabled;
  };
  const configuredLANDirect = () => {
    const raw = props.s.consoleConfigValues()["console.pairing.lan_direct"];
    return typeof raw === "boolean" ? raw : st().lan_direct;
  };
  const configuredLANPort = () => {
    const raw = Number(props.s.consoleConfigValues()["console.pairing.lan_port"]);
    if (Number.isFinite(raw) && raw >= 0) return Math.trunc(raw);
    return st().lan_port || 23019;
  };

  effect(() => {
    const next = String(configuredLANPort());
    if (!untracked(portEdited)) {
      portDraft.set(next);
    }
  });

  // Poll live status while pairing is enabled and not stood down ("replaced").
  const pollDelay = computed(() => {
    const current = st();
    if (!current.enabled || current.state === "replaced") return 0;
    return current.state === "connecting" ? PAIRING_POLL_CONNECTING_MS : PAIRING_POLL_SETTLED_MS;
  });
  effect(() => {
    const delay = pollDelay();
    if (delay <= 0) return;
    const timer = setInterval(() => {
      void props.s.refreshConsolePairingStatus();
    }, delay);
    cleanup(() => clearInterval(timer));
  });

  const statusMark = () => {
    const state = st().state;
    if (state === "connected_relay" || state === "listening_lan") return "on" as const;
    if (state === "connecting") return "pending" as const;
    if (state === "error" || state === "replaced") return "error" as const;
    return "off" as const;
  };

  const statusLabel = () => {
    const state = st().state;
    if (state === "connected_relay") return t("remote_pairing_status_connected_relay");
    if (state === "listening_lan") return t("remote_pairing_status_listening_lan");
    if (state === "connecting") return t("remote_pairing_status_connecting");
    if (state === "replaced") return t("remote_pairing_status_replaced");
    if (state === "error") return t("remote_pairing_status_error");
    return t("remote_pairing_status_disabled");
  };

  const directAddresses = computed(() => {
    const current = st();
    if (!current.enabled || !current.lan_direct || !(current.lan_port > 0)) return [] as string[];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const host of [...current.lan_hosts, ...current.tailnet_hosts]) {
      if (!host || seen.has(host)) continue;
      seen.add(host);
      out.push(host.includes(":") ? `[${host}]:${current.lan_port}` : `${host}:${current.lan_port}`);
    }
    return out;
  });

  const qrDataURL = computed(() => pairingQrSvgDataURL(st().pairing_uri));
  const redactedURI = computed(() => redactPairingURI(st().pairing_uri));

  const parsedPort = () => {
    const trimmed = portDraft().trim();
    if (!/^\d+$/.test(trimmed)) return null;
    const num = Number(trimmed);
    if (!Number.isInteger(num) || num < 0 || num > 65535) return null;
    return num;
  };
  const portDirty = () => {
    const next = parsedPort();
    return portEdited() && next !== null && next !== configuredLANPort();
  };

  async function toggleEnabled(next: boolean) {
    await props.s.saveConfigSettings("console", {
      config_changes: { "console.pairing.enabled": next },
    });
  }

  async function toggleLANDirect(next: boolean) {
    await props.s.saveConfigSettings("console", {
      config_changes: { "console.pairing.lan_direct": next },
    });
  }

  async function savePort() {
    const next = parsedPort();
    if (next === null || next === configuredLANPort()) return;
    const ok = await props.s.saveConfigSettings("console", {
      config_changes: { "console.pairing.lan_port": next },
    });
    if (ok) {
      portEdited.set(false);
    }
  }

  async function handleCopyLink() {
    const uri = st().pairing_uri;
    if (!uri) return;
    try {
      await copyText(uri);
      copied.set(true);
      if (copyTimer !== null) clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copyTimer = null;
        copied.set(false);
      }, 2000);
    } catch {
      notice.error(t("contacts_copy_failed"));
    }
  }

  async function confirmRotate() {
    if (rotating()) return;
    rotating.set(true);
    try {
      if (await props.s.rotateConsolePairingCode()) {
        rotateOpen.set(false);
        copied.set(false);
      }
    } finally {
      rotating.set(false);
    }
  }

  async function handleReconnect() {
    if (reconnecting()) return;
    reconnecting.set(true);
    try {
      await props.s.reconnectConsolePairing();
    } finally {
      reconnecting.set(false);
    }
  }

  return (
    <View testID="console-pairing">
      <SettingsCard
        title={t("remote_pairing_title")}
        metaLead={
          <View class="flex-row items-center gap-1.5" testID="console-pairing-status">
            <StatusMark state={statusMark()} />
            <Text class="text-xs text-(--text-xs) text-muted-foreground" testID="console-pairing-status-label">
              {statusLabel()}
            </Text>
          </View>
        }
      >
        <SettingToggleRow
          first
          title={t("remote_pairing_enable")}
          note={t("remote_pairing_note")}
          checked={configuredEnabled()}
          disabled={busy()}
          onChange={(next) => void toggleEnabled(next)}
          testID="console-pairing-enable"
        />

        <If when={Boolean(st().error)}>
          <Text class="text-xs text-(--text-xs) text-danger" role="alert" testID="console-pairing-error">
            {st().error}
          </Text>
        </If>

        <If when={st().state === "replaced"}>
          <View
            class={`flex-row flex-wrap items-center justify-between gap-3 ${CARD_CORNERS} border border-danger/35 bg-danger/6 px-3 py-2.5`}
            testID="console-pairing-replaced"
          >
            <Text class="min-w-0 flex-1 text-xs text-(--text-xs) leading-(--leading-17-4) text-foreground">
              {t("remote_pairing_replaced_hint")}
            </Text>
            <Button
              variant="outlined"
              size="xs"
              label={t("remote_pairing_use_this_computer")}
              loading={reconnecting()}
              disabled={busy()}
              onPress={() => void handleReconnect()}
              testID="console-pairing-reconnect"
            />
          </View>
        </If>

        <If when={configuredEnabled() || st().enabled}>
          <SettingToggleRow
            title={t("remote_pairing_lan_direct")}
            note={t("remote_pairing_lan_direct_note")}
            checked={configuredLANDirect()}
            disabled={busy()}
            onChange={(next) => void toggleLANDirect(next)}
            testID="console-pairing-lan-direct"
          />

          <If when={configuredLANDirect()}>
            <View class="gap-3">
              <SettingField label={t("remote_pairing_lan_port")}>
                <View class="flex-row items-center gap-2">
                  <View class="w-[140px]">
                    <TextField
                      accessibilityLabel={t("remote_pairing_lan_port")}
                      value={portDraft()}
                      onChange={(value) => {
                        portEdited.set(true);
                        portDraft.set(value);
                      }}
                      onSubmit={() => void savePort()}
                      keyboardType="numeric"
                      mono
                      disabled={busy()}
                      invalid={portEdited() && parsedPort() === null}
                      testID="console-pairing-lan-port"
                    />
                  </View>
                  <If when={portDirty()}>
                    <Button
                      variant="outlined"
                      size="sm"
                      label={t("action_save")}
                      disabled={busy()}
                      onPress={() => void savePort()}
                      testID="console-pairing-lan-port-save"
                    />
                  </If>
                </View>
              </SettingField>

              <If when={directAddresses().length > 0}>
                <View class={`gap-1 ${CARD_CORNERS} border border-line-soft bg-paper px-3 py-2`} testID="console-pairing-addresses">
                  <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("remote_pairing_lan_addresses")}</Text>
                  <Text class="font-mono text-xs text-(--text-xs) text-foreground">{directAddresses().join(" · ")}</Text>
                </View>
              </If>
            </View>
          </If>

          <If when={Boolean(st().pairing_uri)}>
            <View class={`items-center gap-3 ${CARD_CORNERS} border border-line-soft bg-paper p-4`} testID="console-pairing-card">
              <If when={Boolean(qrDataURL())}>
                <View
                  class={`items-center justify-center overflow-hidden ${CARD_CORNERS} border border-line-faint bg-[#ffffff] p-2`}
                  style={{ width: QR_FRAME_SIZE + 16, height: QR_FRAME_SIZE + 16 }}
                >
                  <Image
                    class="overflow-hidden"
                    src={qrDataURL()}
                    accessibilityLabel={t("remote_pairing_qr_alt")}
                    style={{ width: QR_FRAME_SIZE, height: QR_FRAME_SIZE }}
                    testID="console-pairing-qr"
                  />
                </View>
              </If>

              <Text
                class="max-w-full text-center font-mono text-xs text-(--text-xs) text-muted-foreground line-clamp-1"
                testID="console-pairing-uri"
              >
                {redactedURI()}
              </Text>

              <View class="flex-row flex-wrap items-center justify-center gap-2">
                <Button
                  variant="outlined"
                  size="xs"
                  pill
                  label={copied() ? t("settings_env_managed_copied") : t("remote_pairing_copy_link")}
                  onPress={() => void handleCopyLink()}
                  testID="console-pairing-copy"
                />
                <Button
                  variant="outlined"
                  size="xs"
                  pill
                  label={t("remote_pairing_rotate")}
                  disabled={busy()}
                  onPress={() => rotateOpen.set(true)}
                  testID="console-pairing-rotate"
                />
              </View>
            </View>
          </If>
        </If>
      </SettingsCard>

      <DialogShell
        open={rotateOpen()}
        title={t("remote_pairing_rotate_title")}
        size="sm"
        closeDisabled={rotating()}
        onClose={() => rotateOpen.set(false)}
        testID="console-pairing-rotate-dialog"
        footer={
          <>
            <Button variant="outlined" label={t("action_cancel")} disabled={rotating()} onPress={() => rotateOpen.set(false)} />
            <Button
              variant="danger"
              label={t("remote_pairing_rotate")}
              loading={rotating()}
              disabled={rotating()}
              onPress={() => void confirmRotate()}
              testID="console-pairing-rotate-confirm"
            />
          </>
        }
      >
        <Text class="text-sm text-(--text-sm) text-foreground">{t("remote_pairing_rotate_confirm")}</Text>
      </DialogShell>
    </View>
  );
}
