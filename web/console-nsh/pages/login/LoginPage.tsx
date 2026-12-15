// The login page: the console's password, then on to setup or the page that sent us here.
// Without a password the console logs in by itself and this page only passes through, except after
// the user logged out by hand: then it stays until Log in is pressed, which needs no password there.
import type { InputRef } from "nsh";
import { effect, Image, signal, Text, untracked, View, windowSize } from "nsh";
// The brand's 128px drawing (design/brand/icons/aojashin/icon-circle-128.svg): the logo here is
// 48pt, 96 device pixels on most screens, where the app's 64px drawing looks coarse.
import loginLogo from "../../assets/images/app_logo_128.svg";
import { LanguageSelector } from "../../components/LanguageSelector";
import { NetworkProxyEntry } from "../../components/settings/NetworkProxySetting";
import { Button, TextField } from "../../components/ui";
import { ObserveSection } from "../../components/observe/parts";
import {
  apiFetch,
  authState,
  endpointState,
  ensureConsoleSession,
  loadEndpoints,
  translate as t,
} from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { rootEntryEndpoint } from "../../lib/core/endpoints.js";
import { consoleSetupTargetEndpointRef, resolveConsoleSetupStage, setupEntryStage, setupStagePath } from "../../lib/core/setup.js";
import { canChooseServer, isMobile, origin, serverAddress } from "../../lib/platform";
import { currentRoute, locationOf, navigate } from "../../lib/router";
import { ServerDialog } from "./ServerDialog";

/** A field's label on the card: mono caps, as the section's title. */
const FIELD_LABEL = "font-mono text-(--text-11) font-medium uppercase leading-(--leading-15-4) tracking-[0.12em] text-muted-foreground";

type Frame = { origin: { x: number; y: number }; size: { width: number; height: number } };
let loginWatcher: ((part: string, frame: Frame) => void) | null = null;

/**
 * For tests: the frames of the card's parts, each in its parent, as they are laid out
 * ("column", "server", "server.change", "password.box", "password.end", "password.reveal",
 * "proxy", "language").
 * Read as the page is made; null stops it.
 */
export function watchLoginLayout(watcher: ((part: string, frame: Frame) => void) | null) {
  loginWatcher = watcher;
}

export function LoginPage() {
  const password = signal("");
  const busy = signal(false);
  const err = signal("");
  const showPassword = signal(false);
  let passwordInput: InputRef | undefined;
  const hostOf = () => {
    try {
      return new URL(origin()).host;
    } catch {
      return "";
    }
  };
  // The console's address as the page shows it: the phone app's as saved (its path too), the
  // browser's own origin, and in the desktop app the remote server's as saved, or "" for its own
  // local core (shown as This computer).
  const serverOf = () => (isMobile() || canChooseServer() ? serverAddress() : origin() || hostOf());
  const server = signal(serverOf());
  // The phone app has no server of its own, and the desktop app may use a remote one instead of its
  // own: the user chooses it in a dialog.
  const serverOpen = signal(false);
  const localCore = () => !isMobile() && canChooseServer() && !server();
  // /login?stay skips the automatic session check and redirect, e.g. to preview this page.
  const stay = () => {
    const value = currentRoute().query.stay;
    return value !== undefined && !["0", "false"].includes(String(value).toLowerCase());
  };

  const focusPassword = () => queueMicrotask(() => passwordInput?.focus());

  async function finishLogin() {
    await loadEndpoints();
    const setupState = await resolveConsoleSetupStage(endpointState.items);
    const redirect = currentRoute().query.redirect || "/overview";
    if (setupState.stage !== "ready") {
      const keep = redirect && redirect !== "/overview" && redirect !== "/";
      await navigate(locationOf(setupStagePath(setupEntryStage(setupState.stage)), keep ? { redirect } : {}), { replace: true });
      return;
    }
    if (redirect && redirect !== "/overview" && redirect !== "/") {
      await navigate(redirect, { replace: true });
      return;
    }
    // The Console's own endpoint's chat first, however many endpoints there are (as "/" opens);
    // without it, Setup's target endpoint, then the overview.
    const targetRef = rootEntryEndpoint(endpointState.items)?.endpoint_ref || consoleSetupTargetEndpointRef(setupState.setup);
    if (targetRef) {
      await navigate(endpointRoutePath(targetRef, "/chat"), { replace: true });
      return;
    }
    await navigate("/overview", { replace: true });
  }

  async function submit() {
    if (busy()) return;
    if (isMobile() && !serverAddress()) {
      serverOpen.set(true);
      return;
    }
    if (!password().trim()) {
      // A console without a password needs none: pressing Log in is enough, also after a logout.
      busy.set(true);
      err.set("");
      try {
        if (await ensureConsoleSession({ manual: true })) {
          await finishLogin();
          return;
        }
      } catch (e) {
        err.set((e as Error)?.message || t("login_failed"));
        busy.set(false);
        return;
      } finally {
        busy.set(false);
      }
    }
    if (!password().trim()) {
      err.set(t("login_required_password"));
      focusPassword();
      return;
    }
    busy.set(true);
    err.set("");
    try {
      const body = await apiFetch("/auth/login", { method: "POST", body: { password: password() }, noAuth: true });
      authState.token = body.access_token || "";
      authState.expiresAt = body.expires_at || "";
      authState.account = "console";
      authState.save();
      await finishLogin();
    } catch (e) {
      err.set((e as Error)?.message || t("login_failed"));
      busy.set(false);
      focusPassword();
      return;
    }
    busy.set(false);
  }

  // Once, after the page's elements exist: log in by itself when the console has no password.
  effect(() => untracked(() => void start()));
  async function start() {
    if (isMobile() && !serverAddress()) {
      serverOpen.set(true);
      return;
    }
    if (stay()) {
      focusPassword();
      return;
    }
    busy.set(true);
    err.set("");
    try {
      if (await ensureConsoleSession()) {
        await finishLogin();
      }
    } catch (e) {
      console.warn("automatic login failed", (e as Error)?.message);
    } finally {
      busy.set(false);
    }
    if (!authState.token) focusPassword();
  }

  // Vue: centred, 24/16 padding and 10vh under it; on phones (<=480) it sits 12vh from the top.
  const phone = () => windowSize().width <= 480;
  const probe = loginWatcher;
  return (
    <View
      class={`flex-1 items-center px-4 ${phone() ? "" : "justify-center"}`}
      style={phone() ? { paddingTop: windowSize().height * 0.12 } : { paddingTop: 24, paddingBottom: windowSize().height * 0.1 }}
    >
      <View class="w-full gap-4" style={{ maxWidth: 400 }} onLayout={probe ? (event) => probe("column", event.bounds) : undefined}>
        {/* The brand: the mark alone, centred over the card. Its name is what screen readers read. */}
        <View class="items-center pb-2">
          <Image
            class="overflow-hidden"
            src={loginLogo}
            role="header"
            accessibilityLabel="Mister Morph"
            testID="login-logo"
            style={{ width: 48, height: 48 }}
          />
        </View>
        {/* On the card's fill, as the settings panels are, not the page's paper. */}
        <ObserveSection variant="boxed" class="bg-card" title={t("login_subtitle")} gap={0}>
          {/* The section's own 16pt padding, no more: the labels start on the title's edge, and the
              body has as much room under it as above. */}
          <View class="gap-4">
            {/* The console this password is for: its address in full (This computer for the desktop
                app's own local core), and where it can be chosen (the phone app, which has no
                console of its own, and the desktop app) the button that sets or changes it. */}
            <View class="gap-2" testID="login-server" onLayout={probe ? (event) => probe("server", event.bounds) : undefined}>
              <Text class={FIELD_LABEL}>{t("login_server_label")}</Text>
              <View class="flex-row items-center gap-3">
                <Text
                  class={`min-w-0 flex-1 text-xs text-(--text-xs) leading-(--leading-17-4) line-clamp-3 ${localCore() ? "" : "font-mono"} ${server() || localCore() ? "text-foreground" : "text-muted-foreground"}`}
                  testID="login-server-address"
                >
                  {localCore() ? t("login_server_local") : server() || t("login_server_none")}
                </Text>
                <If when={canChooseServer()}>
                  <Button
                    variant="outlined"
                    size="xs"
                    label={t(server() || localCore() ? "login_server_change" : "login_server_set")}
                    disabled={busy()}
                    hitSlop={6}
                    class="shrink-0"
                    testID="login-server-open"
                    onLayout={probe ? (event) => probe("server.change", event.bounds) : undefined}
                    onPress={() => serverOpen.set(true)}
                  />
                </If>
              </View>
            </View>
            <View>
              <Text class={`mb-2 ${FIELD_LABEL}`}>{t("login_password_label")}</Text>
              {/* A fixed slot under the field, so an error never shifts the button. */}
              <View style={{ minHeight: 44 + 30 }}>
                <TextField
                  value={password()}
                  onChange={(value) => {
                    password.set(value);
                    err.set("");
                  }}
                  onSubmit={() => void submit()}
                  // No placeholder: the label above already says Password, the card's title Console.
                  accessibilityLabel={t("login_password_label")}
                  masked={!showPassword()}
                  disabled={busy()}
                  error={err()}
                  testID="login-password"
                  inputRef={(node) => (passwordInput = node)}
                  onBoxLayout={probe ? (event) => probe("password.box", event.bounds) : undefined}
                  trailing={
                    // The eye sits inside the field's end as far from its edge as from its top and
                    // bottom (a 32pt button in the 44pt box), so it is centred in its corner; the
                    // typed text ends before it, and showing the password moves nothing.
                    <View
                      class="shrink-0 flex-row items-center pr-[5px]"
                      onLayout={probe ? (event) => probe("password.end", event.bounds) : undefined}
                    >
                      <Button
                        variant="plain"
                        size="xs"
                        iconOnly
                        icon={showPassword() ? "PhEyeSlash" : "PhEye"}
                        title={t(showPassword() ? "login_hide_password" : "login_show_password")}
                        disabled={busy()}
                        selected={showPassword()}
                        // A 44pt target round the 32pt button.
                        hitSlop={6}
                        testID="login-password-reveal"
                        onLayout={probe ? (event) => probe("password.reveal", event.bounds) : undefined}
                        onPress={() => showPassword.update((v) => !v)}
                      />
                    </View>
                  }
                />
              </View>
              <Button variant="primary" size="md" block label={t("login_button")} loading={busy()} testID="login-submit" onPress={() => void submit()} />
            </View>
          </View>
        </ObserveSection>
        {/* Outside the card, on the card's edge as the brand mark is: the word ends where the card
            does, its hover pill (px-2) reaching past it. The desktop app's network proxy is the
            same on the card's other edge (nothing there in a browser or the phone app): a proxy
            may be what reaching the console needs, so it is set before logging in. */}
        <View class="-mx-1.5 flex-row flex-wrap items-center justify-between gap-2">
          <View class="shrink-0" onLayout={probe ? (event) => probe("proxy", event.bounds) : undefined}>
            <NetworkProxyEntry />
          </View>
          <View class="ml-auto shrink-0" onLayout={probe ? (event) => probe("language", event.bounds) : undefined}>
            <LanguageSelector />
          </View>
        </View>
      </View>
      <If when={canChooseServer()}>
        <ServerDialog
          open={serverOpen()}
          onClose={() => serverOpen.set(false)}
          onSaved={() => {
            serverOpen.set(false);
            server.set(serverOf());
            // A console without a password logs in by itself.
            void start();
          }}
        />
      </If>
    </View>
  );
}
