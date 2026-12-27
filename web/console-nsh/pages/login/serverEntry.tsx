// A remote console server's address as the user enters it: typed, or read from a QR code (the phone
// app). Shared by the login page's server dialog (ServerDialog.tsx) and onboarding's Remote server
// page (RemoteServerPage.tsx), each with its own test ids (`prefix`).
//
// "Scan QR code" shows the camera in the field's place (QrScanner.tsx) and puts what a code holds
// into the field, when it is a server address by the typed address's rules. That is all a scan does:
// the address is a draft like a typed one, and only saving checks, saves and goes on. A code that
// holds no address, a refused or missing camera and a device without a scanner say so and leave the
// field as it was, to type in or scan again.
import { signal, Text, View } from "nsh";
import { Button, TextField } from "../../components/ui";
import { WEB_SAFE_CARD_CORNERS } from "../../components/corners";
import { authState, configureApiBase, translate as t } from "../../lib/core/context.js";
import { isPairingURI, redactPairingURI } from "../../lib/core/relayE2E.js";
import { probePairingURI } from "../../lib/e2eTransport";
import { forgetSession } from "../../lib/logout";
import { parseServer } from "../../lib/mobileHost";
import { resolvePairingInput, serverAddress, setServer } from "../../lib/platform";
import { type ScanEvent, type ScanFailure, scannedServer } from "../../lib/qrScan";
import { QrScanner } from "./QrScanner";

/** The quiet field's placeholder: an example address, the same in every language. */
const QUIET_PLACEHOLDER = "192.168.1.5:9080";

/** The camera's box: tall enough to aim with, short enough for a small phone's sheet. */
const CAMERA_HEIGHT = 240;

/** How long a server may take to answer the check. */
const CHECK_TIMEOUT_MS = 8000;

/** Whether a console answers at `address`: "" when it does, else what to tell the user. */
export async function checkServer(address: string): Promise<string> {
  const pairing = resolvePairingInput(address);
  if (pairing.kind === "redacted_missing") {
    return t("pairing_error_redacted");
  }
  const effectiveAddress = pairing.kind === "full" ? pairing.fullURI : address;
  const server = parseServer(effectiveAddress);
  if (!server) return t("login_server_invalid");
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), CHECK_TIMEOUT_MS);
  if (server.e2e) {
    if (!server.fullURI || !isPairingURI(server.fullURI)) {
      clearTimeout(timer);
      return t("pairing_error_redacted");
    }
    try {
      const probe = await probePairingURI(server.fullURI, controller.signal);
      if (probe.ok) return "";
      if (probe.kind === "replaced") return t("pairing_error_replaced");
      if (probe.kind === "auth_failed") return t("pairing_error_auth_failed");
      return t("login_server_unreachable", { address: redactPairingURI(server.fullURI), error: probe.detail });
    } finally {
      clearTimeout(timer);
    }
  }
  const base = server.basePath === "/" ? "" : server.basePath;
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

export type ServerEntry = ReturnType<typeof useServerEntry>;

/**
 * The address being entered, a scan of it, and its save. `filledKey`: what a scan that filled the
 * field says (it names the button that saves).
 */
export function useServerEntry(filledKey = "login_scan_filled") {
  const address = signal("");
  const err = signal("");
  const busy = signal(false);
  // A scan runs: the camera is in the field's place.
  const scanning = signal(false);
  const cameraReady = signal(false);
  // What the last scan came to, under the field until the address is edited or another scan starts.
  const scanNote = signal<{ text: string; failed: boolean } | null>(null);

  /** Starts again from `value`, no scan running and nothing said. */
  function reset(value: string) {
    scanning.set(false);
    cameraReady.set(false);
    address.set(value);
    err.set("");
    busy.set(false);
    scanNote.set(null);
  }

  function edit(value: string) {
    address.set(value);
    err.set("");
    scanNote.set(null);
  }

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
    // A draft, as if typed: saving is the user's to do.
    address.set(scanned);
    err.set("");
    scanNote.set({ text: t(filledKey), failed: false });
  }

  /**
   * Checks that a console answers at the address, saving nothing. The address as checked, or null
   * when it is no address or no console answers there (`err` says which).
   */
  async function check(): Promise<string | null> {
    const pairing = resolvePairingInput(address());
    if (pairing.kind === "redacted_missing") {
      err.set(t("pairing_error_redacted"));
      return null;
    }
    const effective = pairing.kind === "full" ? pairing.fullURI : address();
    const parsed = parseServer(effective);
    if (!parsed) {
      err.set(t("login_server_invalid"));
      return null;
    }
    const targetToCheck = parsed.e2e ? parsed.fullURI || "" : parsed.address;
    if (!targetToCheck) {
      err.set(t("pairing_error_redacted"));
      return null;
    }
    busy.set(true);
    err.set("");
    const problem = await checkServer(targetToCheck);
    busy.set(false);
    if (problem) {
      err.set(problem);
      return null;
    }
    return targetToCheck;
  }

  /**
   * Checks the address, saves it and points the app at it. Another server than before drops the old
   * one's session, what it showed and the drafts written for its agents. The address as saved, or
   * null when it is no address or no console answers there (`err` says which).
   */
  async function save(): Promise<string | null> {
    const checked = await check();
    if (checked === null) return null;
    const before = serverAddress();
    const saved = setServer(checked);
    if (!saved) {
      err.set(t("login_server_invalid"));
      return null;
    }
    if (saved !== before) {
      authState.clear();
      configureApiBase();
      forgetSession();
    }
    return saved;
  }

  return { address, err, busy, scanning, cameraReady, scanNote, reset, edit, startScan, stopScan, onScan, check, save };
}

/** The address field, and on the phone the scan button inside its end, with what the last scan came to under it. */
export function ServerAddressFields(props: {
  e: ServerEntry;
  /** The QR scan: the phone app (the desktop app has no scanner). */
  scan: boolean;
  /** Test ids start with it: `<prefix>-input`, `<prefix>-scan`, … */
  prefix: string;
  onSubmit: () => void;
  /**
   * The onboarding page's quiet field (RemoteServerPage.tsx): its title already says what goes in,
   * so the field has no visible label, one example as its placeholder, no hint line, and no scan
   * help until a scan has something to say.
   */
  quiet?: boolean;
}) {
  const e = props.e;
  return (
    <>
      <TextField
        label={props.quiet ? undefined : t("login_server_address")}
        accessibilityLabel={t("login_server_address")}
        value={e.address()}
        onChange={e.edit}
        onSubmit={props.onSubmit}
        placeholder={props.quiet ? QUIET_PLACEHOLDER : t("login_server_placeholder")}
        hint={props.quiet ? undefined : t("login_server_hint")}
        keyboardType="url"
        mono
        // After a scan the note under the field is what to read: the keyboard stays down.
        autoFocus={!e.scanNote()}
        clearable
        disabled={e.busy()}
        error={e.err()}
        testID={`${props.prefix}-input`}
        trailing={
          props.scan ? (
            // Inside the field's end, as a secret field's buttons are (components/settings/SecretInput.tsx).
            <View class="shrink-0 flex-row items-center pr-1">
              <Button
                variant="plain"
                size="xs"
                iconOnly
                icon="PhQrCode"
                title={t("login_scan_button")}
                disabled={e.busy()}
                testID={`${props.prefix}-scan`}
                onPress={e.startScan}
              />
            </View>
          ) : undefined
        }
      />
      {/* What a scan came to is read out as it appears. */}
      <If when={props.scan && !(props.quiet && !e.scanNote())}>
        <View class="gap-2" android={{ accessibilityLiveRegion: "polite" }}>
          <If
            when={e.scanNote()}
            else={
              <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground" testID={`${props.prefix}-scan-help`}>
                {t("login_scan_help")}
              </Text>
            }
          >
            <Text
              role={e.scanNote()?.failed ? "alert" : undefined}
              class={`text-xs text-(--text-xs) leading-(--leading-17-4) ${e.scanNote()?.failed ? "text-danger" : "text-foreground"}`}
              testID={e.scanNote()?.failed ? `${props.prefix}-scan-error` : `${props.prefix}-scan-filled`}
            >
              {e.scanNote()?.text}
            </Text>
          </If>
        </View>
      </If>
    </>
  );
}

/** The camera, in the field's place while a scan runs, and what to do with it. */
export function ServerScanner(props: { e: ServerEntry; prefix: string }) {
  const e = props.e;
  return (
    <View class="gap-3" android={{ accessibilityLiveRegion: "polite" }} testID={`${props.prefix}-scanner`}>
      <View class={`overflow-hidden ${WEB_SAFE_CARD_CORNERS} border border-line-soft bg-[#111318]`} style={{ height: CAMERA_HEIGHT }}>
        <QrScanner onEvent={e.onScan} accessibilityLabel={t("login_scan_camera")} class="flex-1" testID={`${props.prefix}-camera`} />
      </View>
      <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground" testID={`${props.prefix}-scan-status`}>
        {t(e.cameraReady() ? "login_scan_aim" : "login_scan_starting")}
      </Text>
    </View>
  );
}
