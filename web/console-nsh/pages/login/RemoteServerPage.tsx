// Onboarding's Remote server page (docs/console/onboarding.md): the address of the console server
// the app connects to, before logging in there. The desktop app comes here from its connection
// choice (ConnectionChoicePage.tsx) for a remote server; the phone app, which has no server of its
// own, opens here while none is saved (the login page sends it). Setup's first step comes back here
// with the address it was on (`?server=`), to enter another. Otherwise the field starts from the
// server last connected to (lib/platform.ts `lastServerAddress`), so it need not be typed again.
//
// The choice page's frame, quiet: a title, one line of what goes in, the address field (the QR scan
// inside its end on the phone), then Next, which checks the address, saves it and goes on to the login page. Nothing is saved
// before a console answered there. The desktop app has Back to its choice, the outlined round button
// in the top left corner; the phone app has nowhere to go back to.
//
// `preview` (`/__onboarding_route_remote`, `/__onboarding_route_remote_phone`): the page as the
// desktop or the phone app shows it, in any Console. It never redirects and saves nothing: Next
// checks the address and goes on to the login page of the Console it runs in (`/login?stay`), and
// Back to the choice's preview. A browser reaches another origin only where its server allows it
// (CORS), so this Console's own address is the one that passes the check there.
import { effect, Scroll, Text, untracked, View, windowSize } from "nsh";
import { BackButton, Button } from "../../components/ui";
import { translate as t } from "../../lib/core/context.js";
import { awaitingConnectionChoice, isDesktop, isMobile, lastServerAddress } from "../../lib/platform";
import { currentRoute, navigate } from "../../lib/router";
import { ServerAddressFields, ServerScanner, useServerEntry } from "./serverEntry";

/** This page's address. */
export const REMOTE_SERVER_PATH = "/connection-remote";

/** Onboarding's previews (lib/router.ts): the choice, and this page as each app shows it. */
export const ONBOARDING_PREVIEW = {
  choice: "/__onboarding_route_choice",
  remote: "/__onboarding_route_remote",
  remotePhone: "/__onboarding_route_remote_phone",
};

const PREFIX = "remote-server";

export function RemoteServerPage(props: { preview?: "desktop" | "phone" }) {
  const e = useServerEntry("onboarding_scan_filled");
  const { busy, scanning } = e;
  const preview = props.preview;
  const scan = preview ? preview === "phone" : isMobile();
  const back = preview ? preview === "desktop" : isDesktop();

  // Only the phone app, and the desktop app while it chooses where to connect, enter a server here:
  // anywhere else the address opens the app as "/" does. A preview stays, saved address or not.
  effect(() =>
    untracked(() => {
      if (!preview && !isMobile() && !awaitingConnectionChoice()) {
        void navigate("/", { replace: true });
        return;
      }
      e.reset(String(currentRoute().query.server || "") || (preview ? "" : lastServerAddress()));
    }),
  );

  async function next() {
    if (busy() || scanning()) return;
    if (preview) {
      if ((await e.check()) !== null) await navigate("/login?stay=1");
      return;
    }
    if ((await e.save()) !== null) await navigate("/login", { replace: true });
  }

  const phone = () => windowSize().width <= 480;
  const goBack = () => void (preview ? navigate(ONBOARDING_PREVIEW.choice) : navigate("/connection-choice", { replace: true }));
  return (
    <View class="flex-1" testID="remote-server">
      {/* The desktop app came from its choice: the way back, in the page's top left corner. The phone
          app has nowhere to go back to. */}
      <If when={back}>
        <View style={{ position: "absolute", left: phone() ? 16 : 24, top: phone() ? 16 : 24, zIndex: 1 }}>
          <BackButton outlined title={t("action_back")} onPress={() => (busy() ? undefined : goBack())} testID="remote-server-back" />
        </View>
      </If>
      <Scroll class="flex-1" contentClass="grow">
        <View
          class={`grow items-center px-4 ${phone() ? "" : "justify-center"}`}
          style={phone() ? { paddingTop: windowSize().height * 0.12, paddingBottom: 24 } : { paddingTop: 24, paddingBottom: windowSize().height * 0.1 }}
        >
          <View class="w-full gap-5" style={{ maxWidth: 400 }}>
            <View class="gap-2">
              <Text role="header" class="text-center text-lg text-(--text-lg) font-semibold leading-(--leading-24) text-foreground" testID="remote-server-title">
                {t("login_server_remote")}
              </Text>
              <Text class="text-center text-sm text-(--text-sm) leading-normal text-muted-foreground" testID="remote-server-description">
                {t("onboarding_remote_subtitle")}
              </Text>
            </View>
            <If
              when={scanning()}
              else={
                <View class="gap-3">
                  <ServerAddressFields e={e} scan={scan} prefix={PREFIX} quiet onSubmit={() => void next()} />
                </View>
              }
            >
              <ServerScanner e={e} prefix={PREFIX} />
            </If>
            <If
              when={scanning()}
              else={
                <View class="gap-2">
                  <Button
                    variant="primary"
                    size="md"
                    block
                    label={t("action_next")}
                    loading={busy()}
                    disabled={busy() || e.address().trim() === ""}
                    testID="remote-server-next"
                    onPress={() => void next()}
                  />
                </View>
              }
            >
              <Button variant="outlined" size="md" block label={t("login_scan_stop")} testID="remote-server-scan-stop" onPress={e.stopScan} />
            </If>
          </View>
        </View>
      </Scroll>
    </View>
  );
}
