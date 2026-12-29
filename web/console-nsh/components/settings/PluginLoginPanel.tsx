// The interactive sign-in of a channel plugin (the manifest's `channel.login`): a QR code to scan,
// or a link to open and a code to type.
//
// The agent runs every step (POST /settings/plugins/login/start, .../poll, .../logout) and saves
// the credentials itself, so no token and nothing of the login's state reaches the app: the panel
// draws what the plugin gave to show, asks again until the sign-in ends, and tells its parent to
// read the plugin's settings again.
import { cleanup, signal, Text, untracked, View } from "nsh";
import { openExternal } from "../../lib/platform";
import { Button, TextField } from "../ui";
import { t } from "./DialogShell";
import { CARD_CORNERS } from "../corners";
import { BoundRow, type ChannelRequest, Messages, QRCode, useConfirmPress } from "./ChannelLoginPanels";

/** `channel.login` of a plugin as GET /settings/plugins lists it. */
export interface PluginLoginSpec {
  mode: "qr" | "code" | string;
  account_key?: string;
  secret_key?: string;
  title?: string;
  description?: string;
}

export interface PluginLoginPanelProps {
  request: ChannelRequest;
  endpointRef?: string;
  pluginName: string;
  login: PluginLoginSpec;
  /** The plugin's settings as the list gives them (`config` and `config_secrets`). */
  values?: Record<string, unknown>;
  secrets?: Record<string, { configured?: boolean } | undefined>;
  disabled?: boolean;
  /** The wait between two polls, in milliseconds (a long poll on the agent's side takes it up). */
  pollMs?: number;
  /** A sign-in or a sign-out changed the saved settings: read the plugin again. */
  onChanged?: () => void;
}

const POLL_MS = 2000;

/** The signed-in account's name, "" when the plugin names no setting for it or it is empty. */
export function pluginLoginAccount(login: PluginLoginSpec | undefined, values?: Record<string, unknown>): string {
  const key = login?.account_key || "";
  const value = key ? values?.[key] : "";
  return typeof value === "string" ? value.trim() : "";
}

/** Signed in: the login's secret is set; a login that names no secret goes by its account. */
export function pluginLoginBound(
  login: PluginLoginSpec | undefined,
  values?: Record<string, unknown>,
  secrets?: Record<string, { configured?: boolean } | undefined>,
): boolean {
  if (!login) return false;
  if (login.secret_key) return secrets?.[login.secret_key]?.configured === true;
  return pluginLoginAccount(login, values) !== "";
}

const errorText = (error: unknown, key: string) => (error as Error)?.message || t(key);

export function PluginLoginPanel(props: PluginLoginPanelProps) {
  const sessionID = signal("");
  const qrText = signal("");
  const authURL = signal("");
  const userCode = signal("");
  const status = signal("");
  // What the plugin said last, shown in place of the status's own line.
  const message = signal("");
  const verifyCode = signal("");
  const error = signal("");
  const notice = signal("");
  const busy = signal(false);
  const signOutConfirm = useConfirmPress();
  // Bumped to abandon a sign-in: a poll that returns for an older generation is ignored.
  let generation = 0;
  let waitTimer: ReturnType<typeof setTimeout> | null = null;
  let wake: (() => void) | null = null;
  function stopWaiting() {
    if (waitTimer) clearTimeout(waitTimer);
    waitTimer = null;
    wake?.();
    wake = null;
  }
  cleanup(() => {
    generation += 1;
    stopWaiting();
  });

  const isQR = () => props.login.mode === "qr";
  const bound = () => pluginLoginBound(props.login, props.values, props.secrets);
  const account = () => pluginLoginAccount(props.login, props.values);
  const needsCode = () => status() === "need_code";
  const endpointRef = () => untracked(() => props.endpointRef || "");
  const pluginName = () => untracked(() => props.pluginName);
  const statusText = () => {
    if (message()) return message();
    switch (status()) {
      case "scanned":
        return t("settings_plugin_login_status_scanned");
      case "need_code":
        return t("settings_plugin_login_status_need_code");
      case "expired":
        return t("settings_plugin_login_status_expired");
      case "error":
        return t("settings_plugin_login_status_error");
      default:
        return t(isQR() ? "settings_plugin_login_status_wait_qr" : "settings_plugin_login_status_wait_code");
    }
  };

  function stop() {
    generation += 1;
    stopWaiting();
    sessionID.set("");
    qrText.set("");
    authURL.set("");
    userCode.set("");
    status.set("");
    message.set("");
    verifyCode.set("");
  }

  /** Waits out the rest of the poll interval; false when the sign-in was abandoned meanwhile. */
  function pause(current: number, since: number): Promise<boolean> {
    const rest = Math.max(0, untracked(() => props.pollMs ?? POLL_MS) - (Date.now() - since));
    return new Promise((resolve) => {
      wake = () => resolve(false);
      waitTimer = setTimeout(() => {
        waitTimer = null;
        wake = null;
        resolve(current === generation);
      }, rest);
    });
  }

  async function start() {
    if (untracked(busy) || untracked(() => props.disabled)) return;
    stop();
    const current = generation;
    busy.set(true);
    error.set("");
    notice.set("");
    try {
      const payload = await props.request(endpointRef(), "/settings/plugins/login/start", { method: "POST", body: { name: pluginName() } });
      if (current !== generation) return;
      sessionID.set(String(payload?.session_id || ""));
      qrText.set(String(payload?.qr_text || ""));
      authURL.set(String(payload?.auth_url || ""));
      userCode.set(String(payload?.user_code || ""));
      message.set(String(payload?.message || ""));
      status.set("wait");
      void poll(current, "");
    } catch (e) {
      if (current === generation) {
        error.set(errorText(e, "msg_load_failed"));
        stop();
      }
    } finally {
      busy.set(false);
    }
  }

  async function poll(current: number, code: string) {
    while (current === generation && untracked(sessionID)) {
      const since = Date.now();
      let payload: any;
      try {
        payload = await props.request(endpointRef(), "/settings/plugins/login/poll", {
          method: "POST",
          body: code ? { name: pluginName(), session_id: untracked(sessionID), verify_code: code } : { name: pluginName(), session_id: untracked(sessionID) },
        });
      } catch (e) {
        if (current === generation) {
          error.set(errorText(e, "msg_load_failed"));
          stop();
        }
        return;
      }
      code = "";
      if (current !== generation) return;
      const next = String(payload?.status || "wait");
      const said = String(payload?.message || "");
      // The line loginStart gave stays while the sign-in only waits; a new status brings its own.
      if (said || next !== untracked(status)) message.set(said);
      status.set(next);
      if (payload?.done !== true) {
        if (next === "need_code") return; // resumes when the code is submitted
        if (!(await pause(current, since))) return;
        continue;
      }
      if (payload?.connected === true) {
        const who = String(payload?.account || "").trim();
        notice.set(who ? t("settings_plugin_login_connected_as", { account: who }) : t("settings_plugin_login_connected"));
        stop();
        props.onChanged?.();
      } else {
        error.set(untracked(statusText));
        stop();
      }
      return;
    }
  }

  function submitCode() {
    const code = untracked(verifyCode).trim();
    if (!code || !untracked(sessionID)) return;
    status.set("wait");
    message.set("");
    verifyCode.set("");
    void poll(generation, code);
  }

  function cancel() {
    stop();
    error.set("");
  }

  async function signOut() {
    if (untracked(busy) || !signOutConfirm.press()) return;
    stop();
    busy.set(true);
    error.set("");
    notice.set("");
    try {
      await props.request(endpointRef(), "/settings/plugins/login/logout", { method: "POST", body: { name: pluginName() } });
      notice.set(t("settings_plugin_login_signed_out"));
      props.onChanged?.();
    } catch (e) {
      error.set(errorText(e, "msg_delete_failed"));
    } finally {
      busy.set(false);
    }
  }

  return (
    <View class="gap-2.5" testID="plugin-login">
      <View class="gap-0.5">
        <Text class="text-sm text-(--text-sm) font-medium text-foreground" testID="plugin-login-title">
          {props.login.title || t("settings_plugin_login_title")}
        </Text>
        <If when={props.login.description}>
          <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground">{props.login.description ?? ""}</Text>
        </If>
      </View>
      <If
        when={sessionID()}
        else={
          <If
            when={bound()}
            else={
              <View class="flex-row">
                <Button
                  variant="primary"
                  label={t(isQR() ? "settings_plugin_login_start_qr" : "settings_plugin_login_start_code")}
                  loading={busy()}
                  disabled={props.disabled || busy()}
                  onPress={() => void start()}
                  testID="plugin-login-start"
                />
              </View>
            }
          >
            <View testID="plugin-login-bound">
              <BoundRow label={t(account() ? "settings_plugin_login_bound_as" : "settings_plugin_login_bound")} id={account()}>
                <Button
                  variant="plain"
                  size="xs"
                  label={t("settings_plugin_login_rebind")}
                  loading={busy()}
                  disabled={props.disabled || busy()}
                  onPress={() => void start()}
                  testID="plugin-login-rebind"
                />
                <Button
                  variant="ghost-danger"
                  size="xs"
                  label={signOutConfirm.confirming() ? t("settings_plugin_login_sign_out_confirm") : t("settings_plugin_login_sign_out")}
                  disabled={props.disabled || busy()}
                  onPress={() => void signOut()}
                  testID="plugin-login-sign-out"
                />
              </BoundRow>
            </View>
          </If>
        }
      >
        <View class={`items-center gap-2.5 ${CARD_CORNERS} border border-line-faint p-4`} testID="plugin-login-session">
          <If when={isQR() && (qrText() || authURL())}>
            <QRCode text={qrText() || authURL()} label={t("settings_plugin_login_qr_alt")} testID="plugin-login-qr" />
          </If>
          <If when={userCode()}>
            <View class="items-center gap-0.5">
              <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("settings_plugin_login_user_code")}</Text>
              <View selectable>
                <Text class="font-mono text-xl text-(--text-xl) font-semibold text-foreground" testID="plugin-login-user-code">
                  {userCode()}
                </Text>
              </View>
            </View>
          </If>
          <Text class="text-center text-xs text-(--text-xs) text-foreground" testID="plugin-login-status">
            {statusText()}
          </Text>
          <If when={needsCode()}>
            <View class="w-full max-w-72 flex-row items-start gap-2">
              <TextField
                class="flex-1"
                value={verifyCode()}
                clearable={Boolean(verifyCode())}
                placeholder={t("settings_plugin_login_code_placeholder")}
                onChange={(value) => verifyCode.set(value)}
                onSubmit={submitCode}
                testID="plugin-login-code"
              />
              <Button
                variant="primary"
                label={t("settings_plugin_login_code_submit")}
                disabled={!verifyCode().trim()}
                onPress={submitCode}
                testID="plugin-login-code-submit"
              />
            </View>
          </If>
          <View class="flex-row flex-wrap gap-1">
            <If when={authURL() || (isQR() && /^https?:\/\//i.test(qrText()))}>
              <Button
                variant={isQR() ? "plain" : "primary"}
                size="xs"
                label={t("settings_plugin_login_open_link")}
                onPress={() => openExternal(untracked(() => authURL() || qrText()))}
                testID="plugin-login-open-link"
              />
            </If>
            <Button variant="plain" size="xs" label={t("action_cancel")} onPress={cancel} testID="plugin-login-cancel" />
          </View>
        </View>
      </If>
      <Messages notice={notice()} error={error()} />
    </View>
  );
}
