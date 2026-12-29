// The test entry of tests/settings-integrations*.test.tsx: mounts one of the settings integration
// components (host.params.view) with the console's API helpers, and reports each callback the
// component makes as a `morph.fixture.event` post ({ name, data }) the test reads.
import type { JSX } from "nsh";
import { effect, host, mount, signal, Text, untracked, View } from "nsh";
import { authState, configureApiBase, endpointApiFetch, endpointState } from "../../lib/core/context.js";
import { boot, hasFeature } from "../../lib/platform";
import { themeState } from "../../lib/stores/themeStore.js";
import { Button, ConfirmHost, NoticeHost } from "../../components/ui";
import { CodexAuthDialog, useXAIAuthFlow, XAIAuthDialog } from "../../components/settings/AuthDialogs";
import { WeChatLoginPanel } from "../../components/settings/ChannelLoginPanels";
import { PluginLoginPanel } from "../../components/settings/PluginLoginPanel";
import { MCPSettingsPanel, type MCPServer } from "../../components/settings/MCPSettingsPanel";
import { PluginsPanel } from "../../components/settings/PluginsPanel";
import { ConsoleEndpointsPanel, type ConsoleEndpointConfig } from "../../components/settings/ConsoleEndpointsPanel";
import { ConsolePasswordPanel } from "../../components/settings/ConsolePasswordPanel";
import { NetworkProxySetting } from "../../components/settings/NetworkProxySetting";
import { SettingsAppPanel, SettingsUpdatePanel } from "../../components/settings/SettingsAppPanel";
import { SettingsCreditsPanel } from "../../components/settings/SettingsCreditsPanel";
import { TopicNotificationSetting } from "../../components/settings/TopicNotificationSetting";
import { ImageUploadField } from "../../components/settings/ImageUploadField";
import { SetupConnectionTestDialog, type ConnectionBenchmark } from "../../components/settings/SetupConnectionTestDialog";
import { SetupPickerDialog, type SetupPickerItem } from "../../components/settings/SetupPickerDialog";
import { createPaneTarget, type PaneSave, type PaneSaves, PaneSavesContext, PaneOutlet } from "../../components/settings/PaneTarget";
import { SettingsSaveBar } from "../../components/settings-page/SaveBar";
import { openSidePanes } from "../../components/shared/sidePaneOver";

const LOCAL = "ep_console_local";
const params = (host.params || {}) as Record<string, any>;

function report(name: string, data: unknown = null) {
  host.post("morph.fixture.event", { name, data: data === undefined ? null : JSON.parse(JSON.stringify(data)) });
}

/** The scenario's parameters, for the parts a test sets up front. */
const option = <T,>(name: string, fallback: T): T => (params[name] === undefined ? fallback : (params[name] as T));

function AuthScenario() {
  // The page's endpoint; a test switches it with `app.host.send("morph.fixture.endpoint", ref)`.
  const endpointRef = signal(LOCAL);
  host.on("morph.fixture.endpoint", (ref: unknown) => endpointRef.set(String(ref || "")));
  const xai = useXAIAuthFlow({
    request: endpointApiFetch,
    getEndpointRef: () => endpointRef(),
    onSettingsUpdated: (payload) => report("xai.settingsUpdated", payload),
  });
  const codexOpen = signal(false);
  return (
    <View class="gap-2 p-4">
      <Button label="Open xAI" onPress={() => void xai.openXAIAuthDialog()} />
      <Button label="Load xAI" onPress={() => void xai.loadXAIAuthStatus()} />
      <Button label="Open Codex" onPress={() => codexOpen.set(true)} />
      <Text testID="xai-state">{`xai:${xai.xaiAuthButtonState()}`}</Text>
      <Text testID="xai-default">{`default:${xai.xaiSetDefault()}`}</Text>
      <XAIAuthDialog
        open={xai.xaiAuthDialogOpen()}
        onOpenChange={(open) => xai.xaiAuthDialogOpen.set(open)}
        setDefault={xai.xaiSetDefault()}
        onSetDefaultChange={(value) => xai.xaiSetDefault.set(value)}
        loading={xai.xaiAuthLoading()}
        busy={xai.xaiAuthBusy()}
        error={xai.xaiAuthError()}
        status={xai.xaiAuthStatus()}
        summary={xai.xaiAuthSummary()}
        loginSession={xai.xaiLoginSession()}
        verificationURL={xai.xaiLoginVerificationURL()}
        userCode={xai.xaiLoginUserCode()}
        loginExpiresLabel={xai.xaiLoginExpiresLabel()}
        onLogin={() => xai.reloginXAIAuth()}
        onLogout={() => void xai.logoutXAIAuth()}
      />
      <CodexAuthDialog
        open={codexOpen()}
        onOpenChange={(open) => codexOpen.set(open)}
        status={{ logged_in: true, account_id: "acct-42", file_mode_ok: false, file_mode_warning: "auth.json is world-readable" }}
        summary="Signed in"
        onLogout={() => report("codex.logout")}
      />
    </View>
  );
}

function ChannelsScenario() {
  const configured = signal(option("configured", false));
  return (
    <View class="gap-6 p-4">
      <WeChatLoginPanel
        request={endpointApiFetch}
        endpointRef={LOCAL}
        configured={configured()}
        botId={configured() ? "bot-7" : ""}
        onChanged={() => {
          report("wechat.changed");
          configured.set(!untracked(configured));
        }}
      />
    </View>
  );
}

/**
 * A channel plugin's sign-in panel on its own. `bound` and `account` are the plugin's settings up
 * front; each change the panel reports flips them, as reading the plugin again would.
 */
function PluginLoginScenario() {
  const bound = signal(option("bound", false));
  const login = {
    mode: option("mode", "qr"),
    account_key: option("accountKey", "account"),
    secret_key: option("secretKey", "bot_token"),
    title: option("title", ""),
    description: option("description", ""),
  };
  const account = option("account", "bot-7");
  return (
    <View class="gap-6 p-4">
      <PluginLoginPanel
        request={endpointApiFetch}
        endpointRef={LOCAL}
        pluginName="qr-chat"
        login={login}
        values={bound() ? { account } : {}}
        secrets={{ bot_token: { configured: bound() } }}
        disabled={option("disabled", false)}
        pollMs={option("pollMs", 20)}
        onChanged={() => {
          report("plugin-login.changed");
          bound.set(!untracked(bound));
        }}
      />
    </View>
  );
}

/** The Settings page's save bar, for the panes a scenario mounts without the page. */
function WithPaneSaves(props: { children?: JSX.Element }) {
  const entries = signal<Map<string, PaneSave>>(new Map());
  const failed = signal("");
  const saving = signal(false);
  const dirty = () => [...entries().values()].filter((entry) => entry.dirty());
  const saves: PaneSaves = {
    register: (entry) => entries.update((map) => new Map(map).set(entry.key, entry)),
    unregister: (key) =>
      entries.update((map) => {
        const next = new Map(map);
        next.delete(key);
        return next;
      }),
    barShown: () => dirty().length > 0 || Boolean(failed()),
  };
  async function save() {
    saving.set(true);
    failed.set("");
    try {
      for (const entry of untracked(dirty)) {
        if (!(await entry.save())) {
          failed.set(entry.label());
          return;
        }
      }
    } finally {
      saving.set(false);
    }
  }
  return (
    <PaneSavesContext.Provider value={saves}>
      {props.children}
      <SettingsSaveBar
        visible={saves.barShown()}
        items={dirty().map((entry) => entry.label())}
        failed={failed()}
        saving={saving()}
        busy={saving()}
        onSave={() => void save()}
        overSheet={openSidePanes() > 0}
      />
    </PaneSavesContext.Provider>
  );
}

function MCPScenario() {
  const servers = signal<MCPServer[]>(option("servers", []));
  const saving = signal(false);
  const pane = createPaneTarget();
  return (
    <View class="flex-1 flex-row">
      <View class="flex-1 p-4">
        <MCPSettingsPanel
          servers={servers()}
          saving={saving()}
          loading={option("loading", false)}
          readOnly={option("readOnly", false)}
          blocked={option("blocked", false)}
          readOnlyMessage="Settings are read-only."
          validationError={option("validationError", "")}
          paneTarget={option("outlet", false) ? pane : undefined}
          onSave={(next) => {
            report("mcp.save", next);
            servers.set(next);
          }}
          onPaneChange={(open) => report("mcp.pane", open)}
        />
      </View>
      <PaneOutlet target={pane} />
    </View>
  );
}

function EndpointsScenario() {
  const endpoints = signal<ConsoleEndpointConfig[]>(option("endpoints", []));
  const saving = signal(false);
  const addRequested = signal(option("addRequested", false));
  const failSave = option("failSave", "");
  return (
    <View class="flex-1 p-4">
      <ConsoleEndpointsPanel
        endpoints={endpoints()}
        runtimeEndpoints={option("runtimeEndpoints", [])}
        saving={saving()}
        addRequested={addRequested()}
        onAddOpened={() => {
          report("endpoints.addOpened");
          addRequested.set(false);
        }}
        onPaneChange={(open) => report("endpoints.pane", open)}
        onSave={(values, done) => {
          report("endpoints.save", values);
          saving.set(true);
          setTimeout(() => {
            saving.set(false);
            if (failSave) {
              done(failSave);
              return;
            }
            endpoints.set(
              values.map((value) => ({ name: value.name, url: value.url, auth_token_configured: true })),
            );
            done();
          }, 10);
        }}
      />
    </View>
  );
}

function PasswordScenario() {
  return (
    <View class="p-4">
      <ConsolePasswordPanel configured={option("configured", false)} onSave={(values) => report("password.save", values)} />
    </View>
  );
}

function AppScenario() {
  const endpoints = option<any[]>("endpoints", []);
  if (endpoints.length) {
    endpointState.items = endpoints;
    endpointState.selectedRef = endpoints[0].endpoint_ref;
  }
  // The Updates card's server; a test switches it with `app.host.send("morph.fixture.endpoint", ref)`.
  const updateEndpoint = signal(LOCAL);
  host.on("morph.fixture.endpoint", (ref: unknown) => updateEndpoint.set(String(ref || "")));
  return (
    <View class="gap-4 p-4">
      <SettingsAppPanel />
      <SettingsUpdatePanel
        endpointRef={updateEndpoint()}
        configRevision="rev-1"
        onConfigRevision={(revision) => report("update.revision", revision)}
      />
      {/* "Restart to update" asks first. */}
      <ConfirmHost />
    </View>
  );
}

function ImageScenario() {
  const preview = signal(option("previewUrl", ""));
  return (
    <View class="p-4">
      <ImageUploadField
        previewUrl={preview()}
        crop
        outputSize={512}
        dialogTitle="ProfileImage"
        maxBytes={option("maxBytes", 10 * 1024 * 1024)}
        onSave={(image) => report("image.save", image)}
        onDelete={() => {
          report("image.delete");
          preview.set("");
        }}
      />
    </View>
  );
}

function ConnectionScenario() {
  const open = signal(false);
  const loading = signal(false);
  const error = signal("");
  const benchmarks = signal<ConnectionBenchmark[]>([]);
  const run = () => {
    loading.set(true);
    error.set("");
    benchmarks.set([]);
    report("connection.retry");
  };
  // The test ends the run (`app.host.send("morph.fixture.finish")`), so it can look at it running.
  host.on("morph.fixture.finish", () => {
    loading.set(false);
    const result = option<ConnectionBenchmark[] | null>("benchmarks", null);
    if (result) benchmarks.set(result);
    else error.set("connection refused");
  });
  return (
    <View class="p-4">
      <Button
        label="Test connection"
        onPress={() => {
          open.set(true);
          run();
        }}
      />
      <SetupConnectionTestDialog
        open={open()}
        onOpenChange={(value) => open.set(value)}
        loading={loading()}
        error={error()}
        benchmarks={benchmarks()}
        provider={option("provider", "openai")}
        apiBase="https://api.openai.com/v1"
        model="gpt-5.2"
      />
    </View>
  );
}

function PickerScenario() {
  const open = signal(false);
  const items = option<SetupPickerItem[]>("items", []);
  const selected = signal(option("selectedValue", ""));
  return (
    <View class="p-4">
      <Button label="Pick model" onPress={() => open.set(true)} />
      <Text testID="picked">{selected()}</Text>
      <SetupPickerDialog
        open={open()}
        onOpenChange={(value) => open.set(value)}
        title="Choose a model"
        items={items}
        error={option("error", "")}
        filterPlaceholder="Filter models"
        emptyText="No models"
        selectedValue={selected()}
        groupByPrefix={option("groupByPrefix", false)}
        allowCustom
        customLabel="Use {value}"
        onSelect={(item) => {
          report("picker.select", item);
          selected.set(String(item.value || ""));
        }}
      />
    </View>
  );
}

function PluginsScenario() {
  const pane = createPaneTarget();
  return (
    <View class="flex-1 flex-row">
      <View class="flex-1 p-4">
        <PluginsPanel endpointRef={option("endpointRef", LOCAL)} paneTarget={pane} />
      </View>
      <PaneOutlet target={pane} />
    </View>
  );
}

const SCENARIOS: Record<string, () => JSX.Element> = {
  plugins: () => (
    <WithPaneSaves>
      <PluginsScenario />
    </WithPaneSaves>
  ),
  auth: AuthScenario,
  channels: ChannelsScenario,
  "plugin-login": PluginLoginScenario,
  mcp: () => (
    <WithPaneSaves>
      <MCPScenario />
    </WithPaneSaves>
  ),
  endpoints: () => (
    <WithPaneSaves>
      <EndpointsScenario />
    </WithPaneSaves>
  ),
  password: PasswordScenario,
  app: AppScenario,
  credits: () => (
    <View class="p-4">
      <SettingsCreditsPanel />
    </View>
  ),
  notifications: () => (
    <View class="p-4">
      <TopicNotificationSetting />
    </View>
  ),
  // The row is shown where the host has the feature, as General shows it.
  "network-proxy": () => (
    <View class="p-4">
      <If when={hasFeature("networkProxy")} else={<Text testID="no-network-proxy">no network proxy setting</Text>}>
        <NetworkProxySetting />
      </If>
      <ConfirmHost />
    </View>
  ),
  image: ImageScenario,
  connection: ConnectionScenario,
  picker: PickerScenario,
};

function Fixture() {
  const Scenario = SCENARIOS[String(params.view || "")] ?? (() => <Text>unknown view</Text>);
  effect(() => untracked(() => report("ready")));
  return (
    <View class="flex-1 bg-paper" testID="fixture-ground">
      <Scenario />
      <NoticeHost />
    </View>
  );
}

async function start() {
  await boot();
  // `theme` shows the scenario in one of the console's themes (the default one without it).
  if (params.theme) themeState.setTheme(String(params.theme));
  configureApiBase();
  authState.token = "token-1";
  mount(Fixture);
}

void start();
