// The console server the app talks to: where `morph console serve` runs. The phone app has no server
// of its own (lib/mobileHost.ts), so the login page opens this dialog to enter or change the address.
// The desktop app has one, its local core: here it chooses between that one ("This computer") and a
// remote server, which it then opens on without starting the local core (lib/platform.ts
// `setServer`, `useLocalServer`). Saving a remote address checks that a console answers there first.
// On the desktop app's first launch no local core runs yet (ConnectionChoicePage.tsx): the dialog
// opens on the remote server, and "This computer" there asks the host to start the local core.
//
// The address is typed, or read from a QR code: "Scan QR code" shows the camera in the field's
// place (QrScanner.tsx) and puts what a code holds into the field, when it is a server address by
// the typed address's rules. That is all a scan does: the address is a draft like a typed one, and
// only Save checks, saves and goes on. A code that holds no address, a refused or missing camera
// and a device without a scanner say so and leave the field as it was, to type in or scan again.
// The desktop app has no scanner: its address is typed.
import { effect, signal, Text, untracked, View } from "nsh";
import { Button, Modal, Tabs, TextField } from "../../components/ui";
import { authState, configureApiBase, translate as t } from "../../lib/core/context.js";
import { forgetSession } from "../../lib/logout";
import { parseServer } from "../../lib/mobileHost";
import { awaitingConnectionChoice, isMobile, serverAddress, setServer, useLocalServer } from "../../lib/platform";
import { type ScanEvent, type ScanFailure, scannedServer } from "../../lib/qrScan";
import { QrScanner } from "./QrScanner";
import { WEB_SAFE_CARD_CORNERS } from "../../components/corners";

/** How long a server may take to answer the check. */
const CHECK_TIMEOUT_MS = 8000;

async function checkServer(address: string): Promise<string> {
  const server = parseServer(address);
  if (!server) return t("login_server_invalid");
  const base = server.basePath === "/" ? "" : server.basePath;
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), CHECK_TIMEOUT_MS);
  try {
    const response = await fetch(`${server.origin}${base}/api/auth/config`, { signal: controller.signal });
    if (!response.ok) return t("login_server_unreachable", { address: server.address, error: `HTTP ${response.status}` });
    return "";
  } catch (error) {
    const reason = controller.signal.aborted ? "timeout" : (error as Error)?.message || String(error);
    return t("login_server_unreachable", { address: server.address, error: reason });
  } finally {
    clearTimeout(timer);
  }
}

/** What a scan that gave no code says. */
const SCAN_FAILURES: Record<ScanFailure, string> = {
  unsupported: "login_scan_unsupported",
  denied: "login_scan_denied",
  no_camera: "login_scan_no_camera",
  busy: "login_scan_busy",
  interrupted: "login_scan_interrupted",
  failed: "login_scan_failed",
};

/** The camera's box: tall enough to aim with, short enough for a small phone's sheet. */
const CAMERA_HEIGHT = 240;

/** The desktop app's two places: its own local core, or a remote server. */
type Place = "local" | "remote";

export function ServerDialog(props: { open: boolean; onClose: () => void; onSaved: (address: string) => void }) {
  // The desktop app chooses where; the phone app only has a remote server.
  const choosing = !isMobile();
  // Without a saved address the desktop app is on its local core, except on its first launch,
  // which came for a remote server (ConnectionChoicePage.tsx): no local core runs there.
  const startPlace = (): Place => (choosing && !serverAddress() && !awaitingConnectionChoice() ? "local" : "remote");
  const place = signal<Place>(startPlace());
  const address = signal(serverAddress());
  const err = signal("");
  const busy = signal(false);
  // A scan runs: the camera is in the field's place.
  const scanning = signal(false);
  const cameraReady = signal(false);
  // What the last scan came to, under the field until the address is edited or another scan starts.
  const scanNote = signal<{ text: string; failed: boolean } | null>(null);

  // Each opening starts from the saved address; closing ends a scan (and with it the camera).
  effect(() => {
    const open = props.open;
    untracked(() => {
      scanning.set(false);
      cameraReady.set(false);
      if (!open) return;
      place.set(startPlace());
      address.set(serverAddress());
      err.set("");
      busy.set(false);
      scanNote.set(null);
    });
  });

  function startScan() {
    if (busy() || scanning()) return;
    scanNote.set(null);
    cameraReady.set(false);
    scanning.set(true);
  }

  function stopScan() {
    scanning.set(false);
    cameraReady.set(false);
  }

  // What the scanner says (lib/qrScan.ts): nothing more comes after a code or a failure.
  function onScan(event: ScanEvent) {
    if (!scanning()) return;
    if (event.type === "ready") {
      cameraReady.set(true);
      return;
    }
    stopScan();
    if (event.type === "error") {
      scanNote.set({ text: t(SCAN_FAILURES[event.code] || SCAN_FAILURES.failed), failed: true });
      return;
    }
    const scanned = scannedServer(event.text);
    if (!scanned) {
      // Not an address: the field keeps what it had.
      scanNote.set({ text: t("login_scan_invalid"), failed: true });
      return;
    }
    // A draft, as if typed: Save is the user's to press.
    address.set(scanned);
    err.set("");
    scanNote.set({ text: t("login_scan_filled"), failed: false });
  }

  /** The desktop app back on its local core: at once when it runs, else after the app starts it. */
  async function saveLocal() {
    if (!serverAddress() && !awaitingConnectionChoice()) {
      // Already there.
      props.onSaved("");
      return;
    }
    busy.set(true);
    err.set("");
    // The remote server's session and what it showed mean nothing to the local core.
    authState.clear();
    forgetSession();
    try {
      if ((await useLocalServer()) === "here") {
        configureApiBase();
        busy.set(false);
        props.onSaved("");
      }
      // Otherwise the app opens again on the local core once it has started: the dialog stays busy.
    } catch (e) {
      busy.set(false);
      err.set((e as Error)?.message || String(e));
    }
  }

  async function save() {
    if (busy() || scanning()) return;
    if (place() === "local") {
      await saveLocal();
      return;
    }
    const parsed = parseServer(address());
    if (!parsed) {
      err.set(t("login_server_invalid"));
      return;
    }
    busy.set(true);
    err.set("");
    const problem = await checkServer(parsed.address);
    busy.set(false);
    if (problem) {
      err.set(problem);
      return;
    }
    const before = serverAddress();
    const saved = setServer(parsed.address);
    if (!saved) {
      err.set(t("login_server_invalid"));
      return;
    }
    if (saved !== before) {
      // Another server: the old one's session means nothing there.
      authState.clear();
      configureApiBase();
      // Nor does what it showed, or the drafts written for its agents.
      forgetSession();
    }
    props.onSaved(saved);
  }

  return (
    <Modal
      open={props.open}
      onClose={() => (busy() ? undefined : props.onClose())}
      title={t("login_server_title")}
      description={t(choosing ? "login_server_desktop_description" : "login_server_description")}
      size="sm"
      // A short body: no scroll view, which would scroll the field under its label as the
      // keyboard opens.
      scroll={false}
      closeLabel={t("action_close")}
      testID="login-server-dialog"
      footer={
        <If
          when={scanning()}
          else={
            <>
              <Button variant="outlined" label={t("action_cancel")} disabled={busy()} onPress={props.onClose} />
              <Button
                variant="primary"
                label={t("action_save")}
                loading={busy()}
                disabled={busy() || (place() === "remote" && address().trim() === "")}
                testID="login-server-save"
                onPress={() => void save()}
              />
            </>
          }
        >
          <Button variant="outlined" label={t("login_scan_stop")} testID="login-server-scan-stop" onPress={stopScan} />
        </If>
      }
    >
      <If
        when={scanning()}
        else={
          <View class="gap-3">
            <If when={choosing}>
              <Tabs
                class="self-stretch"
                equal
                testID="login-server-place"
                accessibilityLabel={t("login_server_title")}
                items={[
                  { id: "local", label: t("login_server_local"), testID: "login-server-place-local" },
                  { id: "remote", label: t("login_server_remote"), testID: "login-server-place-remote" },
                ]}
                value={place()}
                onChange={(id) => {
                  if (busy()) return;
                  place.set(id === "local" ? "local" : "remote");
                  err.set("");
                }}
              />
            </If>
            <If
              when={place() === "remote"}
              else={
                <View class="gap-2">
                  <Text class="text-sm text-(--text-sm) leading-normal text-subtle" testID="login-server-local-hint">
                    {t("login_server_local_hint")}
                  </Text>
                  <If when={err()}>
                    <Text role="alert" class="text-xs text-(--text-xs) leading-(--leading-17-4) text-danger" testID="login-server-local-error">
                      {err()}
                    </Text>
                  </If>
                </View>
              }
            >
            <TextField
              label={t("login_server_address")}
              value={address()}
              onChange={(value) => {
                address.set(value);
                err.set("");
                scanNote.set(null);
              }}
              onSubmit={() => void save()}
              placeholder={t("login_server_placeholder")}
              hint={t("login_server_hint")}
              keyboardType="url"
              mono
              // After a scan the note under the field is what to read: the keyboard stays down.
              autoFocus={!scanNote()}
              clearable
              disabled={busy()}
              error={err()}
              testID="login-server-input"
            />
            </If>
            {/* What a scan came to is read out as it appears. */}
            <If when={!choosing}>
            <View class="gap-2" android={{ accessibilityLiveRegion: "polite" }}>
              <Button
                variant="outlined"
                block
                label={t("login_scan_button")}
                disabled={busy()}
                testID="login-server-scan"
                onPress={startScan}
              />
              <If
                when={scanNote()}
                else={
                  <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground" testID="login-server-scan-help">
                    {t("login_scan_help")}
                  </Text>
                }
              >
                <Text
                  role={scanNote()?.failed ? "alert" : undefined}
                  class={`text-xs text-(--text-xs) leading-(--leading-17-4) ${scanNote()?.failed ? "text-danger" : "text-foreground"}`}
                  testID={scanNote()?.failed ? "login-server-scan-error" : "login-server-scan-filled"}
                >
                  {scanNote()?.text}
                </Text>
              </If>
            </View>
            </If>
          </View>
        }
      >
        <View class="gap-3" android={{ accessibilityLiveRegion: "polite" }} testID="login-server-scanner">
          <View class={`overflow-hidden ${WEB_SAFE_CARD_CORNERS} border border-line-soft bg-[#111318]`} style={{ height: CAMERA_HEIGHT }}>
            <QrScanner onEvent={onScan} accessibilityLabel={t("login_scan_camera")} class="flex-1" testID="login-server-camera" />
          </View>
          <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground" testID="login-server-scan-status">
            {t(cameraReady() ? "login_scan_aim" : "login_scan_starting")}
          </Text>
        </View>
      </If>
    </Modal>
  );
}
