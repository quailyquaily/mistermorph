// The console server the app talks to: where `morph console serve` runs. The phone app has no server
// of its own (lib/mobileHost.ts): the login page opens this dialog to change the address. The desktop
// app has one, its local core: here it chooses between that one ("This computer") and a remote
// server, which it then opens on without starting the local core (lib/platform.ts `setServer`,
// `useLocalServer`). Saving a remote address checks that a console answers there first. A first
// launch enters its server on onboarding's own pages instead (ConnectionChoicePage.tsx,
// RemoteServerPage.tsx), and the login page sends it there.
//
// The address is typed, or read from a QR code on the phone (serverEntry.tsx): only Save checks,
// saves and goes on. The desktop app has no scanner: its address is typed.
import { effect, signal, Text, untracked, View } from "nsh";
import { Button, Modal, Tabs } from "../../components/ui";
import { authState, configureApiBase, translate as t } from "../../lib/core/context.js";
import { forgetSession } from "../../lib/logout";
import { awaitingConnectionChoice, isMobile, lastServerAddress, serverAddress, useLocalServer } from "../../lib/platform";
import { ServerAddressFields, ServerScanner, useServerEntry } from "./serverEntry";

/** The desktop app's two places: its own local core, or a remote server. */
type Place = "local" | "remote";

const PREFIX = "login-server";

export function ServerDialog(props: { open: boolean; onClose: () => void; onSaved: (address: string) => void }) {
  // The desktop app chooses where; the phone app only has a remote server.
  const choosing = !isMobile();
  // Without a saved address the desktop app is on its local core, except while it chooses where to
  // connect (ConnectionChoicePage.tsx): no local core may run then.
  const startPlace = (): Place => (choosing && !serverAddress() && !awaitingConnectionChoice() ? "local" : "remote");
  const place = signal<Place>(startPlace());
  const e = useServerEntry();
  const { err, busy, scanning } = e;

  // Each opening starts from the saved address, or on the local core from the remote server last
  // connected to; closing ends a scan (and with it the camera).
  effect(() => {
    const open = props.open;
    untracked(() => {
      e.stopScan();
      if (!open) return;
      place.set(startPlace());
      e.reset(lastServerAddress());
    });
  });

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
    } catch (error) {
      busy.set(false);
      err.set((error as Error)?.message || String(error));
    }
  }

  async function save() {
    if (busy() || scanning()) return;
    if (place() === "local") {
      await saveLocal();
      return;
    }
    const saved = await e.save();
    if (saved !== null) props.onSaved(saved);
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
                disabled={busy() || (place() === "remote" && e.address().trim() === "")}
                testID="login-server-save"
                onPress={() => void save()}
              />
            </>
          }
        >
          <Button variant="outlined" label={t("login_scan_stop")} testID="login-server-scan-stop" onPress={e.stopScan} />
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
              <ServerAddressFields e={e} scan={!choosing} prefix={PREFIX} onSubmit={() => void save()} />
            </If>
          </View>
        }
      >
        <ServerScanner e={e} prefix={PREFIX} />
      </If>
    </Modal>
  );
}
