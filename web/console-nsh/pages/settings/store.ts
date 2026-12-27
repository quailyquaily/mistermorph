// The Settings page's state and requests (the setup() of the Vue console's SettingsView.js): the
// drafts of every section, what was loaded (to tell what changed), loading and saving, and the
// section save bar. One store per page; the page hands it to its sections.
//
// Drafts are reactive records (lib/stores/reactive-record.js): `state.telegram.bot_token = "x"`
// writes a signal, so the copied logic reads as it did. Arrays are replaced, never mutated.
import { normalizeBenchmarkResults } from "../../lib/core/setup-benchmarks.js";
import { batch, computed, effect, signal, untracked } from "nsh";
import {
  apiFetch,
  currentLocale,
  endpointApiFetch,
  endpointState,
  loadEndpoints,
  runtimeApiDownloadForEndpoint,
  runtimeApiFetchForEndpoint,
  runtimeEndpointByRef,
} from "../../lib/core/context.js";
import { modelVendorMeta } from "../../lib/core/model-vendor.js";
import { useNotice } from "../../lib/core/notices.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { navigate } from "../../lib/router";
import type { PluginItem } from "../../components/settings/PluginsPanel";
import type { PluginConfigSavePayload } from "../../components/settings/PluginConfigSection";
import { captureUnsavedScopes, mergeConfigUpdates, restoreUnsavedScopes } from "../../lib/core/settings-save.js";
import {
  clearCodexLLMFields,
  clearUnmanagedLLMFields,
  hasLLMFieldValue,
  isLLMFieldEnvManaged,
  isLLMFieldManaged,
  llmFieldEnvRawValue,
  llmFieldValue,
} from "../../lib/core/llm-env-managed.js";
import { isSecretReference, pickedReference } from "../../lib/core/secret-keys.js";
import {
  OPENAI_COMPATIBLE_API_BASE_OPTIONS,
  normalizeSetupProviderChoice,
  SETUP_PROVIDER_BEDROCK,
  SETUP_PROVIDER_CLOUDFLARE,
  SETUP_PROVIDER_OPENAI_CODEX,
  SETUP_PROVIDER_OPTIONS,
  SETUP_PROVIDER_XAI_OAUTH,
  setupOpenAICodexUsesAPIKey,
  setupProviderSupportsModelLookup,
  setupProfileBenchmarkIds,
  setupProfileDecisionOnly,
  setupProviderEvaluateOnly,
  setupProviderRequiresAPIKey,
  setupProviderSupportsCustomAPIBase,
} from "../../lib/core/setup-contract.js";
import { invalidateConsoleSetupReadiness } from "../../lib/core/setup.js";
import { openReentrantDialog } from "../../lib/core/reentrant-dialog.js";
import {
  CHANNEL_CONFIG_GROUPS,
  DEFAULT_MODEL_ADVANCED_CONFIG_GROUPS,
  SECURITY_CONFIG_GROUPS,
  TOOL_ADVANCED_CONFIG_GROUPS,
} from "../../lib/core/config-field-groups.js";
import {
  buildEmptyPersonaIdentityState,
  buildPersonaIdentitySnapshot,
  dispatchPersonaProfileImageUpdated,
  dispatchPersonaIdentityUpdated,
  loadPersonaRecord,
  normalizeSoulDocument,
  PERSONA_PROFILE_IMAGE_ENDPOINT,
  savePersonaRecord,
} from "../../lib/core/persona-profile.js";
import { modelPickerItemsFromPayload } from "../../lib/core/setup-picker.js";
import { modelIDsFromPayload, withConfigRecords } from "../../lib/core/provider-models.js";
import { createProviderModelFill } from "../../components/settings/providerModelFill";
import type { PaneSave, PaneSaves } from "../../components/settings/PaneTarget";
import { reactiveRecord } from "../../lib/stores/reactive-record.js";
import { DEFAULT_WORKER_NAME_SET, normalizeWorkerNameSet, WORKER_NAME_SETS } from "../../lib/core/worker-identity.js";
import { DEFAULT_AVATAR_NAME_SET } from "../../lib/core/avatar-identity.js";
import { createRoleSets, ROLE_SET_OPTION_PREFIX } from "./roleSets";
import { availableCodersOf, roleProfileItems as buildRoleProfileItems } from "./roleProfile";

/** The set value names, or the avatars' default for a missing or unknown one (avatars.name_set). */
function normalizeAvatarNameSet(value: unknown) {
  const set = String(value ?? "").trim().toLowerCase();
  return (WORKER_NAME_SETS as readonly string[]).includes(set) ? set : DEFAULT_AVATAR_NAME_SET;
}
import { hasFeature, isDesktop, onRemoteServer, restartDesktopApp } from "../../lib/platform";
import { shortcutsEligible } from "../../lib/shortcutPolicy";
import { createLogout } from "../../lib/logout";
import { createDeviceAuthFlow } from "./device-auth";
import { t } from "./i18n";
import {
  CHANNEL_GROUP_TRIGGER_VALUES,
  CHANNEL_ITEMS,
  CHANNEL_LOGOS,
  LOCAL_CONSOLE_ENDPOINT_REF,
  MANAGED_RUNTIME_ITEMS,
  TOOL_CHANNELS,
  type SettingsSection,
  type ToolChannel,
  type ToolItem,
} from "./constants";

/* ---------- plain helpers (as in SettingsView.js) ---------- */

export function trimText(value: unknown) {
  return String(value || "").trim();
}

function splitAbilities(value: unknown) {
  return String(value || "")
    .split(",")
    .map((item) => item.trim())
    .filter(Boolean);
}

function normalizeText(value: unknown) {
  return String(value || "").replace(/\r\n/g, "\n");
}

export function lineCount(value: unknown) {
  const text = String(value || "");
  if (!text) return 0;
  return text.split(/\r?\n/).length;
}

function normalizeNamedList(values: unknown): string[] {
  if (!Array.isArray(values)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const value of values) {
    const name = trimText(value);
    if (!name) continue;
    const key = name.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(name);
  }
  return out;
}

export function normalizeConsoleGroupTriggerMode(value: unknown) {
  const next = String(value || "").trim().toLowerCase();
  return CHANNEL_GROUP_TRIGGER_VALUES.includes(next) ? next : "talkative";
}

function parseConfigListText(value: unknown) {
  return normalizeNamedList(String(value || "").split(/\r?\n|,/));
}

function formatConfigList(values: unknown) {
  return normalizeNamedList(Array.isArray(values) ? values : []).join("\n");
}

function toolEnabledValue(entry: any) {
  return !!(entry && typeof entry === "object" && entry.enabled === true);
}

function str(value: unknown) {
  return typeof value === "string" ? value : "";
}

function obj(value: unknown): Record<string, any> {
  return value && typeof value === "object" ? (value as Record<string, any>) : {};
}

function buildEmptyLLMForm() {
  return {
    description: "",
    abilities: "",
    inference_provider: "",
    provider: "",
    endpoint: "",
    model: "",
    context_window_tokens: "",
    supports_image_parts: "",
    headers_text: "{}",
    cache_ttl: "",
    cache_key_prefix: "",
    request_timeout: "",
    temperature: "",
    reasoning_budget_tokens: "",
    api_key: "",
    azure_deployment: "",
    bedrock_aws_key: "",
    bedrock_aws_secret: "",
    bedrock_aws_session_token: "",
    bedrock_aws_profile: "",
    bedrock_region: "",
    bedrock_model_arn: "",
    cloudflare_api_token: "",
    cloudflare_account_id: "",
    reasoning_effort: "",
    tools_emulation_mode: "",
  };
}

const EMPTY_CHANNELS = {
  telegram: () => ({ bot_token: "", allowed_chat_ids_text: "", group_trigger_mode: "talkative" }),
  slack: () => ({ bot_token: "", app_token: "", allowed_team_ids_text: "", allowed_channel_ids_text: "", group_trigger_mode: "talkative" }),
  line: () => ({ channel_access_token: "", channel_secret: "", allowed_group_ids_text: "", group_trigger_mode: "talkative" }),
  lark: () => ({ app_id: "", app_secret: "", allowed_chat_ids_text: "", group_trigger_mode: "talkative" }),
  // WeChat has nothing to edit: the bot comes from QR login (its token never reaches the browser),
  // and bot_id shows which bot is connected.
  wechat: () => ({ bot_id: "" }),
  whatsapp: () => ({ api_token: "" }),
  bluesky: () => ({ service_url: "", identifier: "", app_password: "" }),
  mixin: () => ({ keystore_file: "", allowed_conversation_ids_text: "" }),
  guard: () => ({
    enabled: true,
    url_fetch_allowed_url_prefixes_text: "https://",
    deny_private_ips: true,
    follow_redirects: false,
    allow_proxy: true,
    redaction_enabled: true,
    approvals_enabled: false,
  }),
};

const DEFAULT_TOOLS = {
  write_file: true,
  spawn: true,
  coder: false,
  contacts_send: true,
  job_manage: true,
  plan_create: false,
  codemode: true,
  tool_search: true,
  url_fetch: true,
  web_search: true,
  bash: true,
  powershell: false,
  image_generate: true,
  image_edit: true,
};

// Tools that had another name: an agent of an earlier version reports and takes their switch under
// the earlier one (todo_update is job_manage now).
const LEGACY_TOOL_IDS: Record<string, string[]> = {
  job_manage: ["todo_update"],
};

const MANAGED_RUNTIME_DEFAULTS = Object.fromEntries(MANAGED_RUNTIME_ITEMS.map((item) => [item.id, false])) as Record<string, boolean>;

let llmProfileKeySeed = 0;
let mcpSettingsKeySeed = 0;

function nextLLMProfileKey() {
  llmProfileKeySeed += 1;
  return `llm-profile-${Date.now()}-${llmProfileKeySeed}`;
}

export function serializeLLMProfile(profile: any) {
  return {
    name: trimText(profile?.name),
    description: trimText(profile?.description),
    abilities: trimText(profile?.abilities),
    inference_provider: trimText(profile?.inference_provider),
    provider: trimText(profile?.provider),
    endpoint: trimText(profile?.endpoint),
    model: trimText(profile?.model),
    context_window_tokens: trimText(profile?.context_window_tokens),
    supports_image_parts: trimText(profile?.supports_image_parts),
    headers_text: normalizeText(profile?.headers_text || "{}"),
    cache_ttl: trimText(profile?.cache_ttl),
    cache_key_prefix: trimText(profile?.cache_key_prefix),
    request_timeout: trimText(profile?.request_timeout),
    temperature: trimText(profile?.temperature),
    reasoning_budget_tokens: trimText(profile?.reasoning_budget_tokens),
    api_key: trimText(profile?.api_key),
    azure_deployment: trimText(profile?.azure_deployment),
    bedrock_aws_key: trimText(profile?.bedrock_aws_key),
    bedrock_aws_secret: trimText(profile?.bedrock_aws_secret),
    bedrock_aws_session_token: trimText(profile?.bedrock_aws_session_token),
    bedrock_aws_profile: trimText(profile?.bedrock_aws_profile),
    bedrock_region: trimText(profile?.bedrock_region),
    bedrock_model_arn: trimText(profile?.bedrock_model_arn),
    cloudflare_api_token: trimText(profile?.cloudflare_api_token),
    cloudflare_account_id: trimText(profile?.cloudflare_account_id),
    reasoning_effort: trimText(profile?.reasoning_effort),
    tools_emulation_mode: trimText(profile?.tools_emulation_mode),
  };
}

/** The fields a model form keeps per provider within one visit (Settings > Model): those a provider shows. */
const PROVIDER_DRAFT_FIELDS = [
  "endpoint",
  "model",
  "api_key",
  "cloudflare_api_token",
  "cloudflare_account_id",
  "bedrock_aws_key",
  "bedrock_aws_secret",
  "bedrock_aws_session_token",
  "bedrock_aws_profile",
  "bedrock_region",
  "bedrock_model_arn",
  "azure_deployment",
];
/** What a form arriving at a provider that signs in with an account (Codex, xAI) empties. */
const ACCOUNT_PROVIDER_CLEARED_FIELDS = [
  "api_key",
  "cloudflare_api_token",
  "cloudflare_account_id",
  "bedrock_aws_key",
  "bedrock_aws_secret",
  "bedrock_aws_session_token",
  "bedrock_aws_profile",
  "bedrock_region",
  "bedrock_model_arn",
];

/** A profile's draft: a reactive record, each field a signal. `_secretDirty` is replaced, not mutated. */
export type LLMProfile = ReturnType<typeof buildEmptyLLMForm> & {
  _key: string;
  _envManaged: Record<string, any>;
  _secretFields: Record<string, any>;
  _secretDirty: Set<string>;
  _savedName: string;
  _savedSnapshot: string;
  _draft: boolean;
  /** A duplicate's source, until it is saved: "default" or a saved profile's name. The save sends it as `copy_secret_from`. */
  _copySecretFrom: string;
  name: string;
  headers?: unknown;
};

function buildLLMProfileState(data: Record<string, any> = {}): LLMProfile {
  const initial: any = {
    _key: nextLLMProfileKey(),
    _envManaged: {},
    _secretFields: {},
    _secretDirty: new Set<string>(),
    _savedName: "",
    _savedSnapshot: "",
    _draft: false,
    _copySecretFrom: "",
    name: "",
    ...buildEmptyLLMForm(),
    ...(data && typeof data === "object" ? data : {}),
  };
  initial.headers_text = JSON.stringify(data?.headers && typeof data.headers === "object" ? data.headers : {}, null, 2);
  initial._savedName = trimText(initial.name);
  initial._savedSnapshot = JSON.stringify(serializeLLMProfile(initial));
  return reactiveRecord(initial) as LLMProfile;
}

function nextMCPSettingsKey(prefix: string) {
  mcpSettingsKeySeed += 1;
  return `mcp-${prefix}-${mcpSettingsKeySeed}`;
}

function buildMCPPairRows(values: unknown) {
  if (!values || typeof values !== "object" || Array.isArray(values)) return [];
  return Object.entries(values).map(([key, value]) => ({
    _key: nextMCPSettingsKey("pair"),
    key: String(key || ""),
    value: String(value ?? ""),
  }));
}

export function buildMCPServerState(server: any) {
  const value = server && typeof server === "object" ? server : {};
  return {
    _key: nextMCPSettingsKey("server"),
    name: trimText(value.name),
    enable: value.enable !== false,
    on_demand: value.on_demand === true,
    description: typeof value.description === "string" ? value.description : "",
    type: trimText(value.type).toLowerCase() === "http" ? "http" : "stdio",
    command: typeof value.command === "string" ? value.command : "",
    args_text: Array.isArray(value.args) ? value.args.map((item: unknown) => String(item ?? "")).join("\n") : "",
    env_rows: buildMCPPairRows(value.env),
    url: typeof value.url === "string" ? value.url : "",
    header_rows: buildMCPPairRows(value.headers),
    allowed_tools_text: Array.isArray(value.allowed_tools)
      ? value.allowed_tools.map((item: unknown) => String(item ?? "")).join("\n")
      : "",
  };
}

function parseMCPLineList(value: unknown) {
  return String(value || "")
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean);
}

function serializeMCPPairs(rows: unknown) {
  const values: Record<string, string> = {};
  for (const row of Array.isArray(rows) ? rows : []) {
    const key = trimText(row?.key);
    if (key) values[key] = String(row?.value ?? "");
  }
  return values;
}

export function serializeMCPServer(server: any) {
  return {
    name: trimText(server?.name),
    enable: server?.enable !== false,
    on_demand: server?.on_demand === true,
    description: trimText(server?.description),
    type: server?.type === "http" ? "http" : "stdio",
    command: trimText(server?.command),
    args: parseMCPLineList(server?.args_text),
    env: serializeMCPPairs(server?.env_rows),
    url: trimText(server?.url),
    headers: serializeMCPPairs(server?.header_rows),
    allowed_tools: parseMCPLineList(server?.allowed_tools_text),
  };
}

function sleep(ms: number) {
  return new Promise<void>((resolve) => setTimeout(resolve, ms));
}

/** A unit of the section save bar: one request (or one combined config save) with its label. */
export interface SaveUnit {
  key: string;
  label: string;
  save?: () => Promise<boolean>;
  scope?: string;
  panels?: SaveRegistryEntry[];
  consoleTargets?: string[];
}

/** What a config panel registers so the section save bar saves it (ConfigSettingsPanel's saveScope). */
export interface SaveRegistryEntry {
  key: string;
  scope: string;
  label: () => string;
  dirty: () => boolean;
  collectUpdate: () => { config_changes: Record<string, unknown>; reset: string[]; [key: string]: unknown } | null;
  /** Puts the panel's fields back to what was loaded (the save bar's Discard). */
  discard?: () => void;
}

type ConfigUpdate = { config_changes: Record<string, unknown>; reset: string[]; [key: string]: unknown };

/* ---------- the store ---------- */

import { noteAwayRecapConsoleConfigValues } from "../../lib/awayRecapConfig";

export function createSettingsStore() {
  const notice = useNotice();

  // Log out (Settings › General): the console's one logout (lib/logout.ts), busy while it runs.
  const logoutControl = createLogout();
  const loggingOut = logoutControl.busy;
  const logout = logoutControl.run;

  /* --- endpoint --- */
  const settingsEndpointRef = computed(() => trimText(endpointState.selectedRef) || LOCAL_CONSOLE_ENDPOINT_REF);
  const consoleRuntimeEndpoints = computed(() =>
    settingsEndpointRef() === LOCAL_CONSOLE_ENDPOINT_REF ? (endpointState.items as any[]) : [],
  );
  // Stored secrets can be revealed for this console's own config only: a remote runtime's secrets
  // are in its own config. The secret picker is offered on the same terms.
  const secretRevealLocal = computed(() => settingsEndpointRef() === LOCAL_CONSOLE_ENDPOINT_REF);
  const selectedEndpointIsConsole = computed(
    () =>
      settingsEndpointRef() === LOCAL_CONSOLE_ENDPOINT_REF ||
      trimText((runtimeEndpointByRef(settingsEndpointRef()) as any)?.mode).toLowerCase() === "console",
  );
  const consoleEndpointRef = computed(() => (selectedEndpointIsConsole() ? settingsEndpointRef() : LOCAL_CONSOLE_ENDPOINT_REF));
  const currentRef = () => untracked(settingsEndpointRef);

  /* --- drafts --- */
  const state = {
    persona: reactiveRecord(buildEmptyPersonaIdentityState()) as unknown as Record<string, string>,
    llm: reactiveRecord({
      ...buildEmptyLLMForm(),
      current_profile: "",
      profiles: [] as LLMProfile[],
      fallback_profiles: [] as string[],
    }) as ReturnType<typeof buildEmptyLLMForm> & { current_profile: string; profiles: LLMProfile[]; fallback_profiles: string[] },
    tools: reactiveRecord({ ...DEFAULT_TOOLS }) as unknown as Record<string, boolean>,
    mcp: reactiveRecord({ servers: [] as any[] }),
    managedRuntimes: reactiveRecord({ ...MANAGED_RUNTIME_DEFAULTS }) as unknown as Record<string, boolean>,
    telegram: reactiveRecord(EMPTY_CHANNELS.telegram()) as Record<string, any>,
    slack: reactiveRecord(EMPTY_CHANNELS.slack()) as Record<string, any>,
    line: reactiveRecord(EMPTY_CHANNELS.line()) as Record<string, any>,
    lark: reactiveRecord(EMPTY_CHANNELS.lark()) as Record<string, any>,
    mixin: reactiveRecord(EMPTY_CHANNELS.mixin()) as Record<string, any>,
    wechat: reactiveRecord(EMPTY_CHANNELS.wechat()) as Record<string, any>,
    whatsapp: reactiveRecord(EMPTY_CHANNELS.whatsapp()) as Record<string, any>,
    bluesky: reactiveRecord(EMPTY_CHANNELS.bluesky()) as Record<string, any>,
    guard: reactiveRecord(EMPTY_CHANNELS.guard()) as Record<string, any>,
  };
  // The Persona page's name sets: the subagents' (tools.agent_name_set, shared by spawn and coder)
  // and the avatars' (avatars.name_set), never the same one. A missing or unknown stored value reads
  // as each one's default.
  const agentNameSet = signal(DEFAULT_WORKER_NAME_SET);
  const avatarNameSet = signal(DEFAULT_AVATAR_NAME_SET);
  // False for a runtime too old to report a set: it would ignore one sent to it.
  const agentNameSetSupported = signal(true);
  const avatarNameSetSupported = signal(true);
  type ChannelKind = "telegram" | "slack" | "line" | "lark" | "mixin" | "wechat" | "whatsapp" | "bluesky" | "guard";
  const channelState = (kind: string) => (state as any)[kind] as Record<string, any> | undefined;

  /* --- agent --- */
  const agentLoading = signal(false);
  const agentSaving = signal(false);
  const agentSavingTarget = signal("");
  const agentSettingsReadOnly = signal(false);
  // The Persona page's role sets and which of them the avatars and the subagents are on
  // (avatars.role_set, tools.agent_role_set): saved with the name sets.
  const roleSets = createRoleSets({
    readOnly: agentSettingsReadOnly,
    newSetName: () => t("settings_role_set_new"),
    newRoleName: () => t("settings_role_new"),
  });
  // The coding agents the endpoint's machine has, for the roles' profile picker: what the composer's
  // picker reads too (GET /stats/coder/quota, `available`). Empty until read, and for an endpoint
  // that does not say: the picker then lists the models alone, and a role keeps a coding agent it has.
  const roleCoders = signal<Record<string, boolean>>({});
  let roleCodersRef = "";
  let roleCodersSeq = 0;
  async function loadRoleCoders(endpointRef: string) {
    const target = trimText(endpointRef) || LOCAL_CONSOLE_ENDPOINT_REF;
    if (roleCodersRef === target) return;
    roleCodersRef = target;
    const seq = ++roleCodersSeq;
    try {
      const data: any = await runtimeApiFetchForEndpoint(target, "/stats/coder/quota");
      if (seq === roleCodersSeq) roleCoders.set(availableCodersOf(data?.available));
    } catch {
      if (seq !== roleCodersSeq) return;
      roleCoders.set({});
      // A failed read is asked again when the page is next opened.
      roleCodersRef = "";
    }
  }
  function resetRoleCoders() {
    roleCodersSeq += 1;
    roleCodersRef = "";
    roleCoders.set({});
  }
  // Set when a remote endpoint has no /settings/agent routes (HTTP 404): the agent, routes, tools
  // and MCP sections then show a hint instead of an editable form.
  const agentSettingsUnsupported = signal(false);
  const agentSettingsReadOnlyReason = signal("");
  // Why the agent's settings could not be read, "" when they were. General says it in its Setup row.
  const agentSettingsError = signal("");
  const agentSettingsReadOnlyMessage = computed(
    () => trimText(agentSettingsReadOnlyReason()) || t("settings_agent_llm_hint_read_only"),
  );
  const agentBusyReason = computed(() => {
    if (agentLoading()) return "agentLoading";
    if (!agentSaving()) return "";
    const target = trimText(agentSavingTarget());
    return target ? `agentSaving:${target}` : "agentSaving";
  });
  const agentFormDisabledReason = computed(() => (agentSettingsReadOnly() ? agentSettingsReadOnlyMessage() : agentBusyReason()));
  const agentValidationVisible = signal(false);
  const llmConfigPath = signal("");
  const settingsConfigRevision = signal("");
  const agentConfigValues = signal<Record<string, any>>({});
  const agentFieldStates = signal<Record<string, any>>({});
  const loadedLLMSnapshot = signal("");
  const loadedToolsSnapshot = signal("");
  // The subagent name set: the Persona page's, saved on its own (tools.agent_name_set).
  const loadedNameSetSnapshot = signal("");
  const loadedMCPSnapshot = signal("");
  const agentSettingsLoaded = signal(false);
  const llmEnvManaged = signal<Record<string, any>>({});
  const llmSecretFields = signal<Record<string, any>>({});
  // The model last set for each provider on this agent (its settings' `llm_last_models`), and the
  // API base (`llm_last_api_bases`).
  const llmLastModels = signal<Record<string, string>>({});
  const llmLastAPIBases = signal<Record<string, string>>({});
  // What the loaded config says for each place (the default model, then each profile): its
  // provider, model and API base. They count as the last set for that provider where the agent's
  // record has none (a config kept in a file has no record).
  const loadedProviderPlaces = signal<{ provider: string; model: string; endpoint: string }[]>([]);
  // What a form had for each provider in this visit, so that switching away and back gives it back.
  // By form ("" the default model's, else a profile's key), then by provider. Keys stay here only
  // (never sent, never recorded), each with whether it was edited: a key that was not keeps the
  // saved one when its provider comes back.
  const providerDrafts = new Map<string, Map<string, { values: Record<string, string>; edited: Set<string> }>>();
  const llmSecretDirty = signal<Set<string>>(new Set());

  /* --- console --- */
  const consoleLoading = signal(false);
  const consoleSaving = signal(false);
  const consoleSavingTarget = signal("");
  const consoleConfigPath = signal("");
  const systemConfigPath = signal("");
  const consoleConfigValues = signal<Record<string, any>>({});
  const consoleFieldStates = signal<Record<string, any>>({});
  const consoleEndpoints = signal<any[]>([]);
  const consoleRelayStatus = signal<{
    enabled: boolean;
    state: string;
    endpoint_id: string;
    endpoint_url: string;
    instance_id: string;
    error: string;
  }>({
    enabled: false,
    state: "disabled",
    endpoint_id: "",
    endpoint_url: "",
    instance_id: "",
    error: "",
  });
  const normalizeRelayStatus = (raw: any) => {
    const r = obj(raw);
    return {
      enabled: r.enabled === true,
      state: trimText(r.state) || "disabled",
      endpoint_id: trimText(r.endpoint_id),
      endpoint_url: trimText(r.endpoint_url),
      instance_id: trimText(r.instance_id),
      error: trimText(r.error),
    };
  };
  const consolePairingStatus = signal<{
    enabled: boolean;
    state: string;
    lan_direct: boolean;
    lan_port: number;
    lan_hosts: string[];
    tailnet_hosts: string[];
    relay_enabled: boolean;
    relay_url: string;
    relay_state: string;
    active_sessions: number;
    pairing_uri: string;
    error: string;
  }>({
    enabled: false,
    state: "disabled",
    lan_direct: true,
    lan_port: 23019,
    lan_hosts: [],
    tailnet_hosts: [],
    relay_enabled: false,
    relay_url: "",
    relay_state: "disabled",
    active_sessions: 0,
    pairing_uri: "",
    error: "",
  });
  const normalizePairingStatus = (raw: any) => {
    const r = obj(raw);
    const portNum = Number(r.lan_port);
    return {
      enabled: r.enabled === true,
      state: trimText(r.state) || "disabled",
      lan_direct: typeof r.lan_direct === "boolean" ? r.lan_direct : true,
      lan_port: Number.isFinite(portNum) && portNum >= 0 ? Math.trunc(portNum) : 23019,
      lan_hosts: Array.isArray(r.lan_hosts) ? r.lan_hosts.map(trimText).filter(Boolean) : [],
      tailnet_hosts: Array.isArray(r.tailnet_hosts) ? r.tailnet_hosts.map(trimText).filter(Boolean) : [],
      relay_enabled: r.relay_enabled === true,
      relay_url: trimText(r.relay_url),
      relay_state: trimText(r.relay_state) || "disabled",
      active_sessions: Number.isFinite(Number(r.active_sessions)) ? Math.max(0, Math.trunc(Number(r.active_sessions))) : 0,
      pairing_uri: trimText(r.pairing_uri),
      error: trimText(r.error),
    };
  };
  const consoleDevicesRevision = signal(0);
  const consoleEndpointErrorOpen = signal(false);
  const consoleEndpointError = signal("");
  const consoleEndpointErrorTitle = signal("");
  const authProfiles = signal<any[]>([]);
  // Allowed auth profiles are picked from the profiles defined above them.
  const securityConfigGroups = computed(() => {
    const names = authProfiles()
      .map((profile) => trimText(profile?.name))
      .filter(Boolean);
    return (SECURITY_CONFIG_GROUPS as any[]).map((group) => ({
      ...group,
      fields: group.fields.map((field: any) => (field.path === "secrets.allow_profiles" ? { ...field, options: names } : field)),
    }));
  });
  const consoleSettingsLoaded = signal(false);
  const consoleEnvManaged = signal<Record<string, any>>({});
  const consoleSecretFields = signal<Record<string, any>>({});
  const consoleSecretDirty = signal<Set<string>>(new Set());
  const channelPlugins = signal<PluginItem[]>([]);
  const pluginManagedRuntimes = signal<Record<string, boolean>>({});
  const loadedPluginManagedRuntimes = signal<Record<string, boolean>>({});
  const pluginChannelConfigError = signal("");
  const pluginChannelWorking = signal(false);
  const loadedConsole: Record<string, ReturnType<typeof signal<string>>> = {};
  for (const scope of ["runtimes", "telegram", "slack", "line", "lark", "mixin", "whatsapp", "bluesky", "guard"]) {
    loadedConsole[scope] = signal("");
  }

  /* --- persona --- */
  const personaLoading = signal(false);
  const personaSaving = signal(false);
  const personaSavingTarget = signal("");
  const personaErr = signal("");
  const personaOk = signal("");
  // The persona as loaded: which API the runtime has, and the identity.yaml text on an old one.
  const loadedPersonaRecord = signal<any>(null);
  // The empty persona's own snapshot, as `resetPersonaSettingsState` sets it: a persona that was
  // never loaded has no unsaved changes (Settings can open on another section and come to this one
  // without a load, as when the Keyboard shortcuts section goes: the leave guard must not ask).
  const loadedIdentitySnapshot = signal(untracked(() => buildPersonaIdentitySnapshot(state.persona)));
  const loadedSoulSnapshot = signal("");
  const personaSettingsLoaded = signal(false);
  const soulContent = signal("");
  const personaProfileImageURL = signal("");
  const personaProfileImageBusy = signal(false);
  let personaProfileImageObjectURL = "";

  /* --- system and updates --- */
  const systemLoading = signal(false);
  const systemSaving = signal(false);
  const systemSettingsLoaded = signal(false);
  const systemConfigValues = signal<Record<string, any>>({});
  const systemFieldStates = signal<Record<string, any>>({});

  /* --- pickers, dialogs --- */
  const apiBasePickerOpen = signal(false);
  const modelPickerOpen = signal(false);
  const modelPickerTargetProfileKey = signal("");
  const modelPickerLoading = signal(false);
  const modelPickerError = signal("");
  const modelPickerItems = signal<any[]>([]);
  // The model in use by what the picker was opened for: a profile, or the default model.
  const modelPickerSelectedValue = computed(() => {
    const target = state.llm.profiles.find((profile) => profile._key === modelPickerTargetProfileKey()) || null;
    return trimText(target ? target.model : state.llm.model);
  });
  const testConnectionOpen = signal(false);
  const testConnectionLoading = signal(false);
  const testConnectionError = signal("");
  const testConnectionBenchmarks = signal<any[]>([]);
  const testConnectionMeta = reactiveRecord({
    provider: "",
    evaluateOnly: false,
    benchmarkIds: [] as string[],
    apiBase: "",
    model: "",
  });
  const testConnectionTargetProfileKey = signal("");
  const deleteProfileDialogOpen = signal(false);
  const deleteProfileTargetKey = signal("");
  const advancedSettingsOpen = signal(false);
  const advancedSettingsTitle = signal("");
  const advancedSettingsScope = signal("agent");
  const advancedSettingsGroups = signal<any[]>([]);
  const advancedSettingsDirty = signal(false);
  /** The Advanced dialog's panel registers its save function here (the Vue page's ref). */
  let advancedPanelSave: (() => void) | null = null;

  /* --- saved apply modes and the restart banner --- */
  // apply_mode of each successful save since the last reset, so a combined save can report the
  // strongest outcome (a restart beats a plain save) in one message.
  let savedApplyModes: string[] = [];
  function noteSavedApplyMode(payload: any) {
    savedApplyModes.push(trimText(payload?.apply_mode));
  }
  function takeSavedApplyMode() {
    const order = ["process_restart", "runtime_restart", "next_generation"];
    const strongest = order.find((mode) => savedApplyModes.includes(mode)) || "";
    savedApplyModes = [];
    return strongest;
  }

  // A saved change that needs a restart shows the restart banner until the process restarts.
  const restartState = reactiveRecord({ pending: false, busy: false, restarting: false, tasksRunning: false, error: "" });
  let disposed = false;

  async function restartProcess(force = false) {
    batch(() => {
      restartState.busy = true;
      restartState.error = "";
    });
    try {
      if (isDesktop() && hasFeature("restart") && !onRemoteServer()) {
        // The desktop app restarts the backend it runs; it does not ask about running tasks. On a
        // remote server it asks that server, as a browser does.
        await restartDesktopApp();
      } else {
        await apiFetch("/system/restart", { method: "POST", body: { force } });
      }
    } catch (err: any) {
      batch(() => {
        restartState.busy = false;
        if (err?.status === 409) {
          restartState.tasksRunning = true;
        } else {
          restartState.error = String(err?.message || err || "");
        }
      });
      return;
    }
    batch(() => {
      restartState.tasksRunning = false;
      restartState.restarting = true;
    });
    // The old server answers for a moment before it stops; then wait until the new one answers.
    await sleep(1500);
    for (let attempt = 0; attempt < 90 && !disposed; attempt += 1) {
      try {
        await apiFetch("/auth/config", { noAuth: true, perfSource: "bootstrap" });
        // The Vue page reloaded the browser page here; this app reloads what Settings shows.
        reloadAfterRestart();
        return;
      } catch {
        await sleep(1000);
      }
    }
    batch(() => {
      restartState.restarting = false;
      restartState.busy = false;
      restartState.error = t("settings_restart_timeout");
    });
  }

  function reloadAfterRestart() {
    batch(() => {
      restartState.pending = false;
      restartState.busy = false;
      restartState.restarting = false;
      restartState.tasksRunning = false;
      restartState.error = "";
    });
    discardSettingsDrafts();
    void loadEndpoints().catch((error: Error) => console.warn("settings: endpoints after restart", error?.message));
    ensureSettingsSectionData(untracked(selectedSectionID));
  }

  function settingsSavedMessage(payload: any) {
    if (["process_restart", "runtime_restart"].includes(trimText(payload?.apply_mode))) {
      restartState.pending = true;
    }
    switch (trimText(payload?.apply_mode)) {
      case "process_restart":
        return t("msg_save_process_restart");
      case "runtime_restart":
        return t("msg_save_runtime_restart");
      case "next_generation":
        return t("msg_save_next_generation");
      default:
        return t("msg_save_success");
    }
  }

  /* --- snapshots and dirty state --- */

  function buildLLMSnapshot() {
    const llm = state.llm;
    return JSON.stringify({
      llm: {
        inference_provider: trimText(llm.inference_provider),
        provider: trimText(llm.provider),
        endpoint: trimText(llm.endpoint),
        model: trimText(llm.model),
        description: trimText(llm.description),
        abilities: trimText(llm.abilities),
        api_key: trimText(llm.api_key),
        bedrock_aws_key: trimText(llm.bedrock_aws_key),
        bedrock_aws_secret: trimText(llm.bedrock_aws_secret),
        bedrock_region: trimText(llm.bedrock_region),
        bedrock_model_arn: trimText(llm.bedrock_model_arn),
        cloudflare_api_token: trimText(llm.cloudflare_api_token),
        cloudflare_account_id: trimText(llm.cloudflare_account_id),
        fallback_profiles: normalizeNamedList(llm.fallback_profiles),
      },
    });
  }

  function buildToolsSnapshot() {
    return JSON.stringify({
      tools: Object.fromEntries(Object.keys(DEFAULT_TOOLS).map((id) => [id, !!state.tools[id]])),
    });
  }

  function buildNameSetSnapshot() {
    return JSON.stringify({
      agent_name_set: agentNameSet(),
      avatar_name_set: avatarNameSet(),
      roles: roleSets.supported() ? roleSets.snapshot() : "",
    });
  }

  function buildMCPSnapshot() {
    return JSON.stringify({ servers: (Array.isArray(state.mcp.servers) ? state.mcp.servers : []).map(serializeMCPServer) });
  }

  const CONSOLE_SNAPSHOTS: Record<string, () => string> = {
    runtimes: () => JSON.stringify(enabledManagedRuntimes()),
    telegram: () =>
      JSON.stringify({
        bot_token: trimText(state.telegram.bot_token),
        allowed_chat_ids: parseConfigListText(state.telegram.allowed_chat_ids_text),
        group_trigger_mode: normalizeConsoleGroupTriggerMode(state.telegram.group_trigger_mode),
      }),
    slack: () =>
      JSON.stringify({
        bot_token: trimText(state.slack.bot_token),
        app_token: trimText(state.slack.app_token),
        allowed_team_ids: parseConfigListText(state.slack.allowed_team_ids_text),
        allowed_channel_ids: parseConfigListText(state.slack.allowed_channel_ids_text),
        group_trigger_mode: normalizeConsoleGroupTriggerMode(state.slack.group_trigger_mode),
      }),
    line: () =>
      JSON.stringify({
        channel_access_token: trimText(state.line.channel_access_token),
        channel_secret: trimText(state.line.channel_secret),
        allowed_group_ids: parseConfigListText(state.line.allowed_group_ids_text),
        group_trigger_mode: normalizeConsoleGroupTriggerMode(state.line.group_trigger_mode),
      }),
    lark: () =>
      JSON.stringify({
        app_id: trimText(state.lark.app_id),
        app_secret: trimText(state.lark.app_secret),
        allowed_chat_ids: parseConfigListText(state.lark.allowed_chat_ids_text),
        group_trigger_mode: normalizeConsoleGroupTriggerMode(state.lark.group_trigger_mode),
      }),
    mixin: () =>
      JSON.stringify({
        keystore_file: trimText(state.mixin.keystore_file),
        allowed_conversation_ids: parseConfigListText(state.mixin.allowed_conversation_ids_text),
      }),
    whatsapp: () => JSON.stringify({ api_token: trimText(state.whatsapp.api_token) }),
    bluesky: () =>
      JSON.stringify({
        service_url: trimText(state.bluesky.service_url),
        identifier: trimText(state.bluesky.identifier),
        app_password: trimText(state.bluesky.app_password),
      }),
    guard: () =>
      JSON.stringify({
        enabled: !!state.guard.enabled,
        network: {
          url_fetch: {
            allowed_url_prefixes: parseConfigListText(state.guard.url_fetch_allowed_url_prefixes_text),
            deny_private_ips: !!state.guard.deny_private_ips,
            follow_redirects: !!state.guard.follow_redirects,
            allow_proxy: !!state.guard.allow_proxy,
          },
        },
        redaction: { enabled: !!state.guard.redaction_enabled },
        approvals: { enabled: !!state.guard.approvals_enabled },
      }),
  };
  // Secret fields whose edit alone makes a scope dirty (a stored secret shows no value to compare).
  const CONSOLE_SECRET_KEYS: Record<string, string[]> = {
    telegram: ["telegram.bot_token"],
    slack: ["slack.bot_token", "slack.app_token"],
    line: ["line.channel_access_token", "line.channel_secret"],
    lark: ["lark.app_secret"],
    whatsapp: ["whatsapp.api_token"],
    bluesky: ["bluesky.app_password"],
  };
  const consoleDirtyOf: Record<string, () => boolean> = {};
  for (const scope of Object.keys(CONSOLE_SNAPSHOTS)) {
    consoleDirtyOf[scope] = computed(() => {
      const loaded = loadedConsole[scope]();
      if (!loaded) return false;
      const secrets = consoleSecretDirty();
      return (CONSOLE_SECRET_KEYS[scope] || []).some((key) => secrets.has(key)) || CONSOLE_SNAPSHOTS[scope]() !== loaded;
    });
  }
  const consoleDirty = computed(() => Object.values(consoleDirtyOf).some((dirty) => dirty()));

  function setLoadedConsoleSnapshots() {
    batch(() => {
      for (const scope of Object.keys(CONSOLE_SNAPSHOTS)) {
        loadedConsole[scope].set(untracked(CONSOLE_SNAPSHOTS[scope]));
      }
    });
  }

  function clearLoadedConsoleSnapshots() {
    batch(() => {
      for (const scope of Object.keys(CONSOLE_SNAPSHOTS)) loadedConsole[scope].set("");
      consoleSettingsLoaded.set(false);
    });
  }

  const llmDirty = computed(() => {
    const loaded = loadedLLMSnapshot();
    if (!loaded) return false;
    return llmSecretDirty().size > 0 || buildLLMSnapshot() !== loaded;
  });
  const toolsDirty = computed(() => {
    const loaded = loadedToolsSnapshot();
    return !!loaded && buildToolsSnapshot() !== loaded;
  });
  const nameSetDirty = computed(() => {
    const loaded = loadedNameSetSnapshot();
    return !!loaded && (agentNameSetSupported() || avatarNameSetSupported()) && buildNameSetSnapshot() !== loaded;
  });
  const mcpDirty = computed(() => {
    const loaded = loadedMCPSnapshot();
    return !!loaded && buildMCPSnapshot() !== loaded;
  });

  function clearLoadedAgentSnapshots() {
    batch(() => {
      loadedLLMSnapshot.set("");
      loadedToolsSnapshot.set("");
      loadedNameSetSnapshot.set("");
      loadedMCPSnapshot.set("");
      agentSettingsLoaded.set(false);
    });
  }

  function currentAgentSnapshotScope(sectionID = untracked(selectedSectionID)) {
    switch (sectionID) {
      case "agent":
        return "agent";
      case "tools":
        return "tools";
      case "persona":
        return "name_set";
      case "mcp":
        return "mcp";
      default:
        return "";
    }
  }

  function setLoadedAgentSnapshots(scope = "all") {
    const normalizedScope = String(scope || "all");
    untracked(() =>
      batch(() => {
        if (normalizedScope === "all" || normalizedScope === "agent" || normalizedScope === "llm") {
          loadedLLMSnapshot.set(buildLLMSnapshot());
        }
        if (normalizedScope === "all" || normalizedScope === "tools") {
          loadedToolsSnapshot.set(buildToolsSnapshot());
        }
        if (normalizedScope === "all" || normalizedScope === "name_set") {
          loadedNameSetSnapshot.set(buildNameSetSnapshot());
        }
        if (normalizedScope === "all" || normalizedScope === "mcp") {
          loadedMCPSnapshot.set(buildMCPSnapshot());
        }
      }),
    );
  }

  function ensureLoadedAgentSnapshotsForSection(sectionID: string) {
    if (!untracked(agentSettingsLoaded)) return;
    const scope = currentAgentSnapshotScope(sectionID);
    if (scope === "agent") {
      if (!untracked(loadedLLMSnapshot)) setLoadedAgentSnapshots("llm");
    } else if (scope === "tools" && !untracked(loadedToolsSnapshot)) {
      setLoadedAgentSnapshots("tools");
    } else if (scope === "name_set" && !untracked(loadedNameSetSnapshot)) {
      setLoadedAgentSnapshots("name_set");
    } else if (scope === "mcp" && !untracked(loadedMCPSnapshot)) {
      setLoadedAgentSnapshots("mcp");
    }
  }

  function updateLoadedFallbackProfile(originalName: string, nextName: string) {
    const original = trimText(originalName);
    const loaded = untracked(loadedLLMSnapshot);
    if (!original || !loaded) return;
    try {
      const snapshot = JSON.parse(loaded);
      const values = Array.isArray(snapshot?.llm?.fallback_profiles) ? snapshot.llm.fallback_profiles : [];
      snapshot.llm.fallback_profiles = nextName
        ? values.map((value: string) => (trimText(value).toLowerCase() === original.toLowerCase() ? trimText(nextName) : value))
        : values.filter((value: string) => trimText(value).toLowerCase() !== original.toLowerCase());
      loadedLLMSnapshot.set(JSON.stringify(snapshot));
    } catch {
      // A missing snapshot only affects the disabled state of the page-level save button.
    }
  }

  /* --- persona dirty --- */
  const personaIdentityDirty = computed(() => buildPersonaIdentitySnapshot(state.persona) !== loadedIdentitySnapshot());
  const personaSoulDirty = computed(() => normalizeSoulDocument(soulContent()) !== loadedSoulSnapshot());
  const personaDirty = computed(() => personaIdentityDirty() || personaSoulDirty());
  const personaSaveDisabled = computed(() => personaLoading() || personaSaving() || !personaDirty());
  const personaProfileImageDisabled = computed(() => personaLoading() || personaSaving() || personaProfileImageBusy());
  const personaEditorMeta = computed(() =>
    t("settings_persona_soul_editor_meta", { lines: lineCount(soulContent()), chars: soulContent().length }),
  );

  /* --- providers --- */
  const providerItems = SETUP_PROVIDER_OPTIONS as { title: string; value: string; group?: string }[];
  // The default LLM runs the main loop, so it cannot be an Evaluate-only provider.
  const defaultLLMProviderItems = providerItems.filter((item) => !setupProviderEvaluateOnly(item.value));
  const apiBasePickerItems = (OPENAI_COMPATIBLE_API_BASE_OPTIONS as any[]).map((item) => ({
    id: item.id,
    title: item.title,
    value: item.baseURL,
    note: "",
  }));
  const reasoningEffortItems = computed(() => [
    { title: t("settings_llm_reasoning_none"), value: "" },
    { title: t("settings_llm_reasoning_minimal"), value: "minimal" },
    { title: t("settings_llm_reasoning_low"), value: "low" },
    { title: t("settings_llm_reasoning_medium"), value: "medium" },
    { title: t("settings_llm_reasoning_high"), value: "high" },
    { title: t("settings_llm_reasoning_max"), value: "max" },
    { title: t("settings_llm_reasoning_xhigh"), value: "xhigh" },
  ]);
  const toolsEmulationItems = computed(() => [
    { title: t("settings_llm_tools_emulation_off"), value: "off" },
    { title: t("settings_llm_tools_emulation_fallback"), value: "fallback" },
    { title: t("settings_llm_tools_emulation_force"), value: "force" },
  ]);
  const groupTriggerItems = computed(() => [
    { title: t("settings_console_group_trigger_smart"), value: "smart" },
    { title: t("settings_console_group_trigger_strict"), value: "strict" },
    { title: t("settings_console_group_trigger_talkative"), value: "talkative" },
  ]);

  /* --- the auth flows --- */
  const codexAuth = createDeviceAuthFlow({
    kind: "codex",
    getEndpointRef: () => untracked(settingsEndpointRef),
    onSettingsUpdated: async (_payload, endpointRef) => {
      await loadAgentSettings(endpointRef);
    },
    refreshWhen: () => untracked(codexOAuthInUse),
  });
  const xaiAuth = createDeviceAuthFlow({
    kind: "xai",
    getEndpointRef: () => untracked(settingsEndpointRef),
    onSettingsUpdated: async (_payload, endpointRef) => {
      await loadAgentSettings(endpointRef);
    },
  });

  /* --- sections --- */
  const selectedSectionID = signal("persona");
  const settingsSections = computed<SettingsSection[]>(() => {
    const isConsole = selectedEndpointIsConsole();
    const items: SettingsSection[] = [
      { id: "persona", group: "agent", icon: "PhUserCircle", title: t("settings_persona_title"), meta: t("settings_section_persona_meta"), saveKind: "persona" },
      { id: "agent", group: "agent", icon: "PhRobot", title: t("settings_agent_block_title"), meta: t("settings_section_agent_meta"), saveKind: "agent" },
      // What the agent can use, and where it can be reached.
      { id: "tools", group: "capabilities", icon: "PhToolbox", title: t("settings_tools_title"), meta: t("settings_section_tools_meta"), saveKind: "agent" },
      // In Skills and Plugins each change is its own request: no draft, no save bar.
      { id: "skills", group: "capabilities", icon: "PhMagicWand", title: t("skills_title"), meta: t("settings_section_skills_meta"), saveKind: "" },
      { id: "mcp", group: "capabilities", icon: "PhPlugsConnected", title: t("settings_mcp_title"), meta: t("settings_section_mcp_meta"), saveKind: "agent" },
      { id: "plugins", group: "capabilities", icon: "PhPuzzlePiece", title: t("settings_plugins_title"), meta: t("settings_section_plugins_meta"), saveKind: "" },
    ];
    if (isConsole) {
      items.push({ id: "channels", group: "capabilities", icon: "PhChats", title: t("settings_console_channels_title"), saveKind: "console" });
    }
    if (isConsole) {
      items.push({
        id: "automation",
        group: "agent",
        icon: "PhCalendarCheck",
        title: t("settings_automation_title"),
        meta: t("settings_section_automation_meta"),
        saveKind: "console-config",
      });
    }
    // The selected agent's health: shown for any agent, first among the server's sections.
    items.push({ id: "usage", group: "server", icon: "PhPulse", title: t("settings_status_title"), saveKind: "" });
    if (isConsole) {
      items.push({ id: "security", group: "server", icon: "PhShieldCheck", title: t("settings_console_guard_title"), meta: t("settings_section_guard_meta"), saveKind: "console" });
    }
    // The guard's audit files and the task feed (pages/audit), for any agent: after Security where there is one.
    items.push({ id: "audit", group: "server", icon: "PhFingerprint", title: t("nav_audit"), saveKind: "" });
    if (isConsole) {
      items.push({ id: "console", group: "server", icon: "PhNetwork", title: t("settings_console_title"), meta: t("settings_section_console_meta"), saveKind: "" });
      items.push({ id: "system", group: "server", icon: "PhGearSix", title: t("settings_system_title"), meta: t("settings_section_system_meta"), saveKind: "system-config" });
    }
    items.push({ id: "general", group: "device", icon: "PhAppWindow", title: t("settings_general_title"), meta: t("settings_section_general_meta"), saveKind: "" });
    // Keyboard shortcuts: only where they are on (lib/shortcutPolicy.ts). Without the section its
    // address opens the first one instead (SettingsPage), also when it goes while it is open.
    if (shortcutsEligible()) {
      items.push({ id: "shortcuts", group: "device", icon: "PhKeyboard", title: t("shortcuts_title"), meta: t("shortcuts_section_meta"), saveKind: "" });
    }
    items.push({ id: "credits", group: "device", icon: "PhInfo", title: t("settings_credits_title"), saveKind: "" });
    return items;
  });
  const selectedSection = computed(
    () => settingsSections().find((item) => item.id === selectedSectionID()) || settingsSections()[0] || null,
  );
  const activeSaveKind = computed(() => String(selectedSection()?.saveKind || ""));
  const consolePasswordConfigured = computed(
    () =>
      consoleFieldStates()?.["console.password_hash"]?.configured === true ||
      consoleFieldStates()?.["console.password"]?.configured === true,
  );
  // Browse only makes sense for this machine's settings: a picked folder is a local path.
  // A folder of this computer: only for the desktop app's own agent on its local core.
  const canBrowsePaths = computed(
    () => settingsEndpointRef() === LOCAL_CONSOLE_ENDPOINT_REF && isDesktop() && !onRemoteServer() && hasFeature("pickDirectory"),
  );

  /* --- what panes hand the save bar (components/settings/PaneTarget.tsx usePaneSave) --- */
  const paneSaveEntries = signal<Map<string, PaneSave>>(new Map());
  const paneSaves: PaneSaves = {
    register(entry) {
      paneSaveEntries.update((map) => new Map(map).set(entry.key, entry));
    },
    unregister(key) {
      paneSaveEntries.update((map) => {
        if (!map.has(key)) return map;
        const next = new Map(map);
        next.delete(key);
        return next;
      });
    },
    barShown: () => saveBarVisible(),
  };

  /* --- the save registry (ConfigSettingsPanel with a saveScope) --- */
  const saveRegistryEntries = signal<Map<string, SaveRegistryEntry>>(new Map());
  const saveRegistry = {
    register(entry: SaveRegistryEntry) {
      saveRegistryEntries.update((map) => new Map(map).set(entry.key, entry));
    },
    unregister(key: string) {
      saveRegistryEntries.update((map) => {
        if (!map.has(key)) return map;
        const next = new Map(map);
        next.delete(key);
        return next;
      });
    },
  };

  /* --- channels --- */
  const CONSOLE_SECTION_TARGETS: Record<string, [string, string][]> = {
    channels: [
      ["telegram", "settings_console_telegram_title"],
      ["slack", "settings_console_slack_title"],
      ["line", "settings_console_line_title"],
      ["lark", "settings_console_lark_title"],
      ["mixin", "settings_console_mixin_title"],
      ["whatsapp", "settings_console_whatsapp_title"],
      ["bluesky", "settings_console_bluesky_title"],
      ["runtimes", "settings_channel_run_in_console"],
    ],
    security: [["guard", "settings_console_guard_title"]],
    runtimes: [["runtimes", ""]],
  };

  // Channels: a tile per channel, and the channel's settings in a panel from the right.
  const openChannel = signal("");

  function consoleFieldEntry(kind: string, field: string) {
    const key = String(field || "").trim();
    const group = consoleEnvManaged()?.[String(kind || "").trim()];
    if (!key || !group || typeof group !== "object") return null;
    const entry = group[key];
    return entry && typeof entry === "object" ? entry : null;
  }
  function consoleFieldRawValue(group: any, field: string) {
    const key = String(field || "").trim();
    if (!key || !group || typeof group !== "object") return "";
    const entry = group[key];
    return typeof entry?.raw_value === "string" ? entry.raw_value.trim() : "";
  }
  function consoleFieldEnvManaged(kind: string, field: string) {
    const envName = consoleFieldEntry(kind, field)?.env_name;
    return typeof envName === "string" && envName.trim() !== "";
  }
  function consoleSecretField(kind: string, field: string) {
    const group = consoleSecretFields()?.[kind];
    const entry = group && typeof group === "object" ? group[field] : null;
    return entry && typeof entry === "object" ? entry : null;
  }
  function secretConfigured(fields: any, field: string) {
    return fields?.[field]?.configured === true;
  }
  function includeConsoleSecretValue(kind: string, field: string, value: unknown) {
    const key = `${kind}.${field}`;
    return untracked(consoleSecretDirty).has(key) || !secretConfigured(untracked(consoleSecretFields)?.[kind] || {}, field)
      ? trimText(value)
      : undefined;
  }
  function markConsoleSecretDirty(kind: string, field: string) {
    if (untracked(() => consoleSecretField(kind, field))) {
      consoleSecretDirty.update((set) => new Set(set).add(`${kind}.${field}`));
    }
  }
  function consoleSecretEditable(kind: string, field: string) {
    return consoleSecretField(kind, field)?.editable !== false;
  }
  function consoleFieldManagedHeadline(kind: string, field: string) {
    const entry = consoleFieldEntry(kind, field);
    const envName = typeof entry?.env_name === "string" ? entry.env_name.trim() : "";
    if (!envName) return "";
    const value = typeof entry?.value === "string" ? entry.value.trim() : "";
    return value === "" ? envName : `${envName}=${value}`;
  }
  function consoleSecretRevealPath(kind: string, field: string) {
    return secretRevealLocal() ? `${kind}.${field}` : "";
  }

  function channelFieldSet(kind: string, field: string): boolean {
    if (kind === "wecom") {
      const path = `wecom.${field}`;
      return !!consoleFieldStates()[path]?.configured || trimText(consoleConfigValues()[path]) !== "";
    }
    return (
      trimText(channelState(kind)?.[field]) !== "" || consoleSecretField(kind, field)?.configured === true || consoleFieldEnvManaged(kind, field)
    );
  }
  function isPluginChannelId(id: string) {
    return String(id || "").startsWith("plugin:");
  }
  // A plugin that is turned off has no entry on the Channels page: no tile, no pane, no menu.
  // The tiles and every pane lookup read this one list, so they cannot disagree.
  function enabledChannelPlugins() {
    return channelPlugins().filter((p) => Boolean(p?.channel?.id) && p.enabled !== false);
  }
  function findPluginChannel(id: string): PluginItem | null {
    if (!isPluginChannelId(id)) return null;
    const channelId = id.slice("plugin:".length);
    return enabledChannelPlugins().find((p) => p?.channel?.id === channelId) || null;
  }
  const openPluginChannel = computed(() => findPluginChannel(openChannel()));
  function channelManagedItem(id: string) {
    if (isPluginChannelId(id)) {
      const p = findPluginChannel(id);
      return p ? { id, titleKey: "", noteKey: "" } : null;
    }
    return MANAGED_RUNTIME_ITEMS.find((item) => item.id === id) || null;
  }
  function isManagedRuntimeEnabled(id: string) {
    if (isPluginChannelId(id)) return !!pluginManagedRuntimes()[id];
    return !!(state.managedRuntimes as Record<string, boolean>)[id];
  }
  const channelTiles = computed(() => {
    const builtIn = CHANNEL_ITEMS.map((item) => {
      const configured = item.required.every((field) => channelFieldSet(item.id, field));
      return {
        ...item,
        title: "",
        iconDataUrl: "",
        isPlugin: false,
        configured,
        running: configured && !!channelManagedItem(item.id) && !!state.managedRuntimes[item.id],
        dirty: !!consoleDirtyOf[item.id]?.(),
      };
    });
    const pluginItems = enabledChannelPlugins().map((p) => {
      const ch = p.channel!;
      const id = `plugin:${ch.id}`;
      const missing = Array.isArray(p.config_missing) ? p.config_missing : [];
      const configured = !p.error && !p.channel_problem && missing.length === 0;
      const runtimeEnabled = !!pluginManagedRuntimes()[id];
      const loadedEnabled = !!loadedPluginManagedRuntimes()[id];
      return {
        id,
        titleKey: "",
        title: trimText(ch.title) || p.name,
        iconDataUrl: trimText(ch.icon_data_url),
        isPlugin: true,
        required: [] as string[],
        configured,
        running: configured && runtimeEnabled,
        dirty: runtimeEnabled !== loadedEnabled,
      };
    });
    return [...builtIn, ...pluginItems];
  });
  // Configured channels first, then the ones not set up; an empty group is not shown.
  const channelGroups = computed(() =>
    [
      { id: "configured", titleKey: "settings_channel_group_configured", items: channelTiles().filter((item) => item.configured) },
      { id: "unconfigured", titleKey: "settings_channel_group_unconfigured", items: channelTiles().filter((item) => !item.configured) },
    ].filter((group) => group.items.length > 0),
  );
  // Each threshold is read in one trigger mode only: confidence in smart, interject in talkative;
  // strict reads neither. "Record all group messages" applies in every mode.
  function channelTriggerHiddenPaths(id: string) {
    const mode = normalizeConsoleGroupTriggerMode(channelState(id)?.group_trigger_mode);
    const confidence = `${id}.addressing_confidence_threshold`;
    const interject = `${id}.addressing_interject_threshold`;
    if (mode === "smart") return [interject];
    if (mode === "talkative") return [confidence];
    return [confidence, interject];
  }
  const openChannelTitleKey = computed(
    () => CHANNEL_ITEMS.find((item) => item.id === openChannel())?.titleKey || "settings_console_channels_title",
  );
  const openChannelLabel = computed(() => {
    const p = openPluginChannel();
    if (p) return trimText(p.channel?.title) || p.name;
    return t(openChannelTitleKey());
  });
  // Closing keeps the draft: it stays in the save bar, and the tile shows it is unsaved.
  function openChannelPane(id: string) {
    openChannel.update((current) => (current === id ? "" : id));
  }
  function closeChannelPane() {
    openChannel.set("");
  }

  /* --- models (profiles) --- */
  const openProfileKey = signal("");
  const openedProfile = computed(() => state.llm.profiles.find((item) => item._key === openProfileKey() && !item._draft) || null);
  function openProfilePane(key: string) {
    openProfileKey.update((current) => (current === key ? "" : key));
  }
  function closeProfilePane() {
    openProfileKey.set("");
  }

  function llmProfileEnvManaged(profile: any) {
    return profile?._envManaged && typeof profile._envManaged === "object" ? profile._envManaged : {};
  }
  function llmProfileSecretFields(profile: any) {
    return profile?._secretFields && typeof profile._secretFields === "object" ? profile._secretFields : {};
  }
  function hasLLMFieldOrSecretValue(config: any, envManaged: any, secretFields: any, field: string) {
    return hasLLMFieldValue(config, envManaged, field) || secretConfigured(secretFields, field);
  }
  function includeSecretValue(value: unknown, fields: any, dirty: Set<string>, field: string) {
    return dirty.has(field) || !secretConfigured(fields, field) ? trimText(value) : undefined;
  }
  function profileProviderChoice(profile: any): string {
    const envManaged = llmProfileEnvManaged(profile);
    return normalizeSetupProviderChoice(
      llmFieldValue(profile, envManaged, "inference_provider") || llmFieldValue(profile, envManaged, "provider"),
      { allowEmpty: true },
    );
  }
  // Provider and model in one line, for the list and the panel header.
  function profileSummary(profile: any) {
    const choice = profileProviderChoice(profile);
    const provider = providerItems.find((item) => item.value === choice)?.title || "";
    const model = trimText(profile?.model);
    return [provider, model].filter(Boolean).join(" · ");
  }
  // The mark of a profile row: its model's vendor's (lib/core/model-vendor.js), as the composer's
  // profile list picks it, whatever the provider. A model of no known vendor, or none, has no mark
  // (`src` null, no initials): the row draws a chip.
  function profileLogo(profile: any) {
    const meta = modelVendorMeta(trimText(profile?.model)) as { vendor: string; icon: any };
    return { src: meta.icon || null, vendor: meta.icon ? meta.vendor : "", className: meta.icon ? `is-${meta.vendor}` : "is-fallback", text: "" };
  }

  const defaultProviderChoice = computed<string>(() =>
    normalizeSetupProviderChoice(
      llmFieldValue(state.llm, llmEnvManaged(), "inference_provider") || llmFieldValue(state.llm, llmEnvManaged(), "provider"),
      { allowEmpty: true },
    ),
  );
  const defaultIsCodexProvider = computed(() => defaultProviderChoice() === SETUP_PROVIDER_OPENAI_CODEX);
  const defaultCodexUsesAPIKey = computed(() =>
    setupOpenAICodexUsesAPIKey(
      llmFieldValue(state.llm, llmEnvManaged(), "endpoint"),
      hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), "api_key"),
    ),
  );
  const defaultCodexAuthDisabled = computed(() => false);
  const defaultIsXAIProvider = computed(() => defaultProviderChoice() === SETUP_PROVIDER_XAI_OAUTH);

  function profileUsesCodexAPIKey(profile: any) {
    const envManaged = llmProfileEnvManaged(profile);
    return (
      profileProviderChoice(profile) === SETUP_PROVIDER_OPENAI_CODEX &&
      setupOpenAICodexUsesAPIKey(
        llmFieldValue(profile, envManaged, "endpoint"),
        hasLLMFieldOrSecretValue(profile, envManaged, llmProfileSecretFields(profile), "api_key"),
      )
    );
  }
  const codexOAuthInUse = computed(
    () =>
      (defaultIsCodexProvider() && !defaultCodexUsesAPIKey()) ||
      state.llm.profiles.some(
        (profile) => profileProviderChoice(profile) === SETUP_PROVIDER_OPENAI_CODEX && !profileUsesCodexAPIKey(profile),
      ),
  );
  // General reads the agent's settings only to open its setup: no sign-in is looked up for that.
  const showCodexAuthCard = computed(
    () =>
      selectedSectionID() !== "general" &&
      (defaultIsCodexProvider() || state.llm.profiles.some((profile) => profileProviderChoice(profile) === SETUP_PROVIDER_OPENAI_CODEX)),
  );
  const showXAIAuthCard = computed(() => {
    if (!selectedEndpointIsConsole() || selectedSectionID() === "general") return false;
    if (defaultIsXAIProvider()) return true;
    return state.llm.profiles.some((profile) => profileProviderChoice(profile) === SETUP_PROVIDER_XAI_OAUTH);
  });
  const defaultShowCloudflareAccountField = computed(() => defaultProviderChoice() === SETUP_PROVIDER_CLOUDFLARE);
  const defaultShowBedrockFields = computed(() => defaultProviderChoice() === SETUP_PROVIDER_BEDROCK);
  const defaultCredentialFieldName = computed(() => (defaultShowCloudflareAccountField() ? "cloudflare_api_token" : "api_key"));

  const profileOptions = computed(() =>
    state.llm.profiles
      .filter((profile) => !profile._draft)
      .map((profile) => ({
        id: profile._key,
        title: trimText(profile.name) || t("settings_agent_profile_placeholder"),
        value: trimText(profile.name),
        note: trimText(profile.model),
        abilities: splitAbilities(profile.abilities),
      }))
      .filter((item) => item.value !== ""),
  );
  // The rows of a role's profile picker (the Jobs page's list): the default with the default
  // model under it, the saved profiles, and the coding agents the machine has.
  const roleProfileItems = computed(() =>
    buildRoleProfileItems(
      trimText(state.llm.model),
      state.llm.profiles.filter((profile) => !profile._draft).map((profile) => ({ name: trimText(profile.name), model: trimText(profile.model) })),
      roleCoders(),
    ),
  );
  // Routes can also name the top-level model, which is the "default" profile.
  const routeProfileOptions = computed(() => [
    { title: "default", value: "default", note: trimText(state.llm.model), abilities: splitAbilities(state.llm.abilities) },
    ...profileOptions().filter((item) => item.value !== "default"),
  ]);

  function profileValidationError(profile: any) {
    const name = trimText(profile?.name);
    if (!name) return t("settings_agent_profile_name_required");
    if (name.toLowerCase() === "default") return t("settings_agent_profile_name_reserved");
    const matches = state.llm.profiles.filter(
      (item) => item._key !== profile?._key && trimText(item?.name).toLowerCase() === name.toLowerCase(),
    );
    if (matches.length > 0) return t("settings_agent_profile_name_duplicate", { name });
    if (profileProviderChoice(profile) === "") return t("settings_agent_profile_provider_required");
    try {
      const headers = JSON.parse(profile.headers_text || "{}");
      if (!headers || Array.isArray(headers) || typeof headers !== "object") return "HTTP headers must be a JSON object.";
    } catch {
      return "HTTP headers must be valid JSON.";
    }
    return "";
  }
  function profileDirty(profile: any) {
    return profile?._secretDirty?.size > 0 || JSON.stringify(serializeLLMProfile(profile)) !== String(profile?._savedSnapshot || "");
  }
  function profileIsInUse(profile: any) {
    const currentProfile = trimText(state.llm.current_profile);
    const savedProfileName = trimText(profile?._savedName);
    return currentProfile !== "" && savedProfileName !== "" && savedProfileName === currentProfile;
  }
  const agentValidationError = computed(() => {
    if (!hasLLMFieldValue(state.llm, llmEnvManaged(), "inference_provider") && !hasLLMFieldValue(state.llm, llmEnvManaged(), "provider")) {
      return "";
    }
    if (defaultIsCodexProvider() && !defaultCodexUsesAPIKey() && !codexAuth.status().logged_in) {
      return t("settings_codex_auth_status_needs_login");
    }
    const seen = new Set<string>();
    for (const profile of state.llm.profiles) {
      const savedName = trimText(profile?._savedName);
      if (savedName) seen.add(savedName.toLowerCase());
    }
    for (const fallback of state.llm.fallback_profiles) {
      const name = trimText(fallback);
      if (!name) return t("settings_agent_fallback_required");
      if (!seen.has(name.toLowerCase())) return t("settings_agent_fallback_unknown", { name });
    }
    return "";
  });
  const deleteProfileTarget = computed(() => state.llm.profiles.find((item) => item._key === deleteProfileTargetKey()) || null);
  const deleteProfileDialogText = computed(() =>
    t("settings_agent_profile_delete_confirm", {
      name: trimText(deleteProfileTarget()?.name) || t("settings_agent_profile_placeholder"),
    }),
  );

  const xaiReady = () => xaiAuth.ready();
  const codexLoggedIn = () => codexAuth.status().logged_in;

  const testConnectionDisabled = computed(
    () =>
      testConnectionLoading() ||
      agentLoading() ||
      agentSaving() ||
      defaultProviderChoice() === "" ||
      !hasLLMFieldValue(state.llm, llmEnvManaged(), "model") ||
      (defaultIsCodexProvider() && !defaultCodexUsesAPIKey() && !codexLoggedIn()) ||
      (selectedEndpointIsConsole() && defaultIsXAIProvider() && !xaiReady()) ||
      (setupProviderRequiresAPIKey(defaultProviderChoice()) &&
        !hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), defaultCredentialFieldName())) ||
      (defaultShowBedrockFields() && !hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), "bedrock_aws_key")) ||
      (defaultShowBedrockFields() && !hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), "bedrock_aws_secret")) ||
      (defaultShowBedrockFields() && !hasLLMFieldValue(state.llm, llmEnvManaged(), "bedrock_region")) ||
      (defaultShowCloudflareAccountField() &&
        !hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), "cloudflare_api_token")) ||
      (defaultShowCloudflareAccountField() && !hasLLMFieldValue(state.llm, llmEnvManaged(), "cloudflare_account_id")),
  );
  const currentTestTargetProfile = computed(
    () => state.llm.profiles.find((item) => item._key === testConnectionTargetProfileKey()) || null,
  );
  const llmSaveDisabled = computed(
    () =>
      agentLoading() ||
      agentSaving() ||
      agentSettingsReadOnly() ||
      defaultProviderChoice() === "" ||
      !llmDirty() ||
      (defaultIsCodexProvider() && !defaultCodexUsesAPIKey() && !codexLoggedIn()) ||
      (selectedEndpointIsConsole() && defaultIsXAIProvider() && !xaiReady()) ||
      (setupProviderRequiresAPIKey(defaultProviderChoice()) &&
        !hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), defaultCredentialFieldName())) ||
      (defaultShowBedrockFields() && !hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), "bedrock_aws_key")) ||
      (defaultShowBedrockFields() && !hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), "bedrock_aws_secret")) ||
      (defaultShowBedrockFields() && !hasLLMFieldValue(state.llm, llmEnvManaged(), "bedrock_region")) ||
      (defaultShowCloudflareAccountField() &&
        !hasLLMFieldOrSecretValue(state.llm, llmEnvManaged(), llmSecretFields(), "cloudflare_api_token")) ||
      (defaultShowCloudflareAccountField() && !hasLLMFieldValue(state.llm, llmEnvManaged(), "cloudflare_account_id")),
  );
  function profileSaveDisabled(profile: any) {
    const provider = profileProviderChoice(profile);
    return (
      agentLoading() ||
      agentSaving() ||
      agentSettingsReadOnly() ||
      !profileDirty(profile) ||
      profileValidationError(profile) !== "" ||
      (provider === SETUP_PROVIDER_OPENAI_CODEX && !profileUsesCodexAPIKey(profile) && !codexLoggedIn()) ||
      (selectedEndpointIsConsole() && provider === SETUP_PROVIDER_XAI_OAUTH && !xaiReady())
    );
  }
  const toolsSaveDisabled = computed(() => agentLoading() || agentSaving() || agentSettingsReadOnly() || !toolsDirty());
  const mcpValidationError = computed(() => {
    const names = new Set<string>();
    for (const server of state.mcp.servers) {
      const name = trimText(server?.name);
      if (!name) return t("settings_mcp_error_name_required");
      const nameKey = name.toLowerCase();
      if (names.has(nameKey)) return t("settings_mcp_error_name_duplicate", { name });
      names.add(nameKey);
      if (server?.enable !== false && server?.type === "http" && !trimText(server?.url)) {
        return t("settings_mcp_error_url_required", { name });
      }
      if (server?.enable !== false && server?.type !== "http" && !trimText(server?.command)) {
        return t("settings_mcp_error_command_required", { name });
      }
      for (const rows of [server?.env_rows, server?.header_rows]) {
        const keys = new Set<string>();
        for (const row of Array.isArray(rows) ? rows : []) {
          const key = trimText(row?.key);
          if (!key) return t("settings_mcp_error_key_required", { name });
          const normalized = key.toLowerCase();
          if (keys.has(normalized)) return t("settings_mcp_error_key_duplicate", { name, key });
          keys.add(normalized);
        }
      }
    }
    return "";
  });
  const mcpSaveDisabled = computed(
    () => agentLoading() || agentSaving() || agentSettingsReadOnly() || !mcpDirty() || mcpValidationError() !== "",
  );
  const consoleTargetSaveDisabled = (target: string) => consoleLoading() || consoleSaving() || !consoleDirtyOf[target]?.();

  /* --- the section save bar --- */
  const sectionSaveUnits = computed<SaveUnit[]>(() => {
    const id = selectedSection()?.id || "";
    const title = selectedSection()?.title || "";
    const units: SaveUnit[] = [];
    if (id === "persona" && personaDirty()) {
      units.push({ key: "persona", label: t("settings_persona_title"), save: () => savePersona({ notify: false }) });
    }
    if (id === "persona" && nameSetDirty()) {
      units.push({ key: "name_set", label: t("settings_agent_name_set_group"), save: () => saveAgentSettings("name_set", { notify: false }) });
    }
    if (id === "agent") {
      if (llmDirty()) {
        units.push({ key: "llm", label: title, save: () => saveAgentSettings("llm", { notify: false }) });
      }
      for (const profile of state.llm.profiles) {
        if (!profile._draft && profileDirty(profile)) {
          const key = profile._key;
          units.push({
            key: `profile:${key}`,
            label: trimText(profile.name) || title,
            save: () => saveLLMProfile(key, null, { notify: false }),
          });
        }
      }
    }
    if (id === "tools" && toolsDirty()) {
      units.push({ key: "tools", label: title, save: () => saveAgentSettings("tools", { notify: false }) });
    }
    const dirtyTargets = (CONSOLE_SECTION_TARGETS[id] || []).filter(([target]) => consoleDirtyOf[target]());
    if (dirtyTargets.length) {
      const targets = dirtyTargets.map(([target]) => target);
      units.push({
        key: `console:${targets.join(",")}`,
        label: dirtyTargets.map(([, labelKey]) => (labelKey ? t(labelKey) : title)).join(", "),
        consoleTargets: targets,
        // One request for all of the section's console targets.
        save: () => saveConsoleSettings(targets, { notify: false }),
      });
    }
    for (const entry of paneSaveEntries().values()) {
      if (entry.dirty()) units.push({ key: `pane:${entry.key}`, label: entry.label(), save: entry.save });
    }
    for (const scope of ["console", "agent", "system"]) {
      const panels = [...saveRegistryEntries().values()].filter((entry) => entry.scope === scope && entry.dirty());
      if (panels.length) {
        units.push({ key: `config:${scope}`, label: panels.map((entry) => entry.label()).join(", "), scope, panels });
      }
    }
    return units;
  });

  const sectionSaving = signal(false);
  const sectionSaveFailed = signal("");
  const sectionSaveBusy = computed(
    () =>
      sectionSaving() ||
      agentLoading() ||
      agentSaving() ||
      consoleLoading() ||
      consoleSaving() ||
      personaLoading() ||
      personaSaving() ||
      systemLoading() ||
      systemSaving(),
  );
  const saveBarVisible = computed(() => sectionSaveUnits().length > 0 || Boolean(sectionSaveFailed()));

  async function saveSection() {
    const units = untracked(sectionSaveUnits);
    if (untracked(sectionSaveBusy) || units.length === 0) return;
    batch(() => {
      sectionSaving.set(true);
      sectionSaveFailed.set("");
    });
    takeSavedApplyMode();
    try {
      // Collect every panel's changes before anything is sent: a save response replaces the shared
      // config values, which would otherwise reset the drafts of panels not yet saved.
      const configSaves: { unit: SaveUnit; update: ConfigUpdate }[] = [];
      for (const unit of units.filter((item) => item.panels)) {
        try {
          configSaves.push({ unit, update: mergeConfigUpdates(unit.panels!.map((panel) => panel.collectUpdate())) as ConfigUpdate });
        } catch (error) {
          console.warn("settings: a panel's changes are invalid", (error as Error)?.message || error);
          sectionSaveFailed.set(unit.label);
          return;
        }
      }
      // Merge console targets (e.g. managed_runtimes) with console config_changes/reset into one
      // revision-checked PUT /settings/console so enabling a channel cannot commit without its config.
      const consoleUnit = units.find((item) => item.consoleTargets?.length);
      const consoleConfigIdx = consoleUnit ? configSaves.findIndex(({ unit }) => unit.scope === "console") : -1;
      const mergedConsoleConfig = consoleConfigIdx >= 0 ? configSaves.splice(consoleConfigIdx, 1)[0] : null;
      for (const unit of units.filter((item) => !item.panels)) {
        if (unit === consoleUnit && mergedConsoleConfig) {
          if (!(await saveConsoleSettings(unit.consoleTargets!, { notify: false, configUpdate: mergedConsoleConfig.update }))) {
            sectionSaveFailed.set([unit.label, mergedConsoleConfig.unit.label].filter(Boolean).join(", "));
            return;
          }
          continue;
        }
        if (!(await unit.save!())) {
          sectionSaveFailed.set(unit.label);
          return;
        }
      }
      for (const { unit, update } of configSaves) {
        if (!(await saveConfigSettings(unit.scope!, update, { notify: false }))) {
          sectionSaveFailed.set(unit.label);
          return;
        }
      }
      notice.success(settingsSavedMessage({ apply_mode: takeSavedApplyMode() }));
    } finally {
      sectionSaving.set(false);
    }
  }

  /** Throws away the section's unsaved changes and loads it again (the save bar's Discard). */
  function discardSection() {
    if (untracked(sectionSaving)) return;
    for (const entry of untracked(saveRegistryEntries).values()) {
      try {
        entry.discard?.();
      } catch (error) {
        console.warn("settings: discard", entry.key, (error as Error)?.message || error);
      }
    }
    sectionSaveFailed.set("");
    discardSettingsDrafts();
    ensureSettingsSectionData(untracked(selectedSectionID));
  }

  /* --- request bookkeeping --- */
  let agentSettingsRequestSeq = 0;
  let personaSettingsRequestSeq = 0;
  let consoleSettingsRequestSeq = 0;
  const isCurrentAgent = (seq: number, ref: string) => seq === agentSettingsRequestSeq && trimText(ref) === currentRef();
  const isCurrentPersona = (seq: number, ref: string) => seq === personaSettingsRequestSeq && trimText(ref) === currentRef();
  const isCurrentConsole = (seq: number, ref: string) => seq === consoleSettingsRequestSeq && trimText(ref) === currentRef();

  function isAgentSettingsUnsupportedError(err: any, endpointRef: string) {
    return trimText(endpointRef) !== LOCAL_CONSOLE_ENDPOINT_REF && err?.status === 404;
  }
  function agentSettingsErrorMessage(err: any, endpointRef: string, fallbackKey: string) {
    if (isAgentSettingsUnsupportedError(err, endpointRef)) return t("settings_agent_endpoint_unsupported");
    return err?.message || t(fallbackKey);
  }

  /* --- agent: load, apply, reset --- */

  function resetAgentSettingsState() {
    batch(() => {
      Object.assign(state.llm, buildEmptyLLMForm());
      state.llm.current_profile = "";
      state.llm.profiles = [];
      state.llm.fallback_profiles = [];
      Object.assign(state.tools, DEFAULT_TOOLS);
      agentNameSet.set(DEFAULT_WORKER_NAME_SET);
      agentNameSetSupported.set(true);
      avatarNameSet.set(DEFAULT_AVATAR_NAME_SET);
      avatarNameSetSupported.set(true);
      roleSets.reset();
      state.mcp.servers = [];
      llmEnvManaged.set({});
      llmSecretFields.set({});
      llmSecretDirty.set(new Set());
      agentSettingsReadOnly.set(false);
      agentSettingsReadOnlyReason.set("");
      agentSettingsUnsupported.set(false);
      agentSettingsError.set("");
      llmConfigPath.set("");
      settingsConfigRevision.set("");
      agentConfigValues.set({});
      agentFieldStates.set({});
      agentValidationVisible.set(false);
      clearLoadedAgentSnapshots();
    });
  }

  function applyMCPPayload(mcp: any) {
    const payload = obj(mcp);
    state.mcp.servers = (Array.isArray(payload.servers) ? payload.servers : []).map(buildMCPServerState);
  }

  function applyPayload(data: any, options: { snapshotScope?: string } = {}) {
    const snapshotScope = String(options?.snapshotScope || currentAgentSnapshotScope());
    const llm = obj(data?.llm);
    const envManagedPayload = obj(data?.env_managed);
    const llmProfileEnvManagedPayload = obj(envManagedPayload.llm_profiles);
    const secretFieldsPayload = obj(data?.secret_fields);
    const llmProfileSecretFieldsPayload = obj(secretFieldsPayload.llm_profiles);
    const tools = obj(data?.tools);
    const profiles = Array.isArray(llm.profiles) ? llm.profiles : [];
    batch(() => {
      agentSettingsReadOnly.set(data?.read_only === true);
      agentSettingsReadOnlyReason.set(data?.read_only === true ? trimText(data?.read_only_reason) : "");
      if (typeof data?.config_revision === "string") settingsConfigRevision.set(data.config_revision);
      const configValues = { ...obj(data?.config_values) };
      agentFieldStates.set(obj(data?.field_states));

      state.llm.inference_provider = normalizeSetupProviderChoice(llm.inference_provider || llm.provider, { allowEmpty: true });
      state.llm.provider = str(llm.provider);
      state.llm.endpoint = str(llm.endpoint);
      state.llm.model = str(llm.model);
      state.llm.description = str(llm.description);
      state.llm.abilities = Array.isArray(llm.abilities) ? llm.abilities.join(",") : "";
      state.llm.context_window_tokens = str(llm.context_window_tokens);
      state.llm.supports_image_parts = str(llm.supports_image_parts);
      configValues["llm.supports_image_parts"] = state.llm.supports_image_parts;
      agentConfigValues.set(configValues);
      state.llm.headers_text = JSON.stringify(llm.headers && typeof llm.headers === "object" ? llm.headers : {}, null, 2);
      state.llm.cache_ttl = str(llm.cache_ttl);
      state.llm.cache_key_prefix = str(llm.cache_key_prefix);
      state.llm.request_timeout = str(llm.request_timeout);
      state.llm.temperature = str(llm.temperature);
      state.llm.reasoning_budget_tokens = str(llm.reasoning_budget_tokens);
      state.llm.api_key = str(llm.api_key);
      state.llm.azure_deployment = str(llm.azure_deployment);
      state.llm.bedrock_aws_key = str(llm.bedrock_aws_key);
      state.llm.bedrock_aws_secret = str(llm.bedrock_aws_secret);
      state.llm.bedrock_aws_session_token = str(llm.bedrock_aws_session_token);
      state.llm.bedrock_aws_profile = str(llm.bedrock_aws_profile);
      state.llm.bedrock_region = str(llm.bedrock_region);
      state.llm.bedrock_model_arn = str(llm.bedrock_model_arn);
      state.llm.cloudflare_api_token = str(llm.cloudflare_api_token);
      state.llm.cloudflare_account_id = str(llm.cloudflare_account_id);
      state.llm.reasoning_effort = str(llm.reasoning_effort);
      state.llm.tools_emulation_mode = typeof llm.tools_emulation_mode === "string" ? llm.tools_emulation_mode : "off";
      state.llm.current_profile = str(llm.current_profile);
      state.llm.profiles = profiles.map((profile: any) => {
        const name = trimText(profile?.name);
        return buildLLMProfileState({
          name,
          _envManaged: obj(llmProfileEnvManagedPayload[name]),
          _secretFields: obj(llmProfileSecretFieldsPayload[name]),
          description: str(profile?.description),
          abilities: Array.isArray(profile?.abilities) ? profile.abilities.join(",") : "",
          inference_provider: normalizeSetupProviderChoice(profile?.inference_provider || profile?.provider, { allowEmpty: true }),
          provider: str(profile?.provider),
          endpoint: str(profile?.endpoint),
          model: str(profile?.model),
          context_window_tokens: str(profile?.context_window_tokens),
          supports_image_parts: str(profile?.supports_image_parts),
          headers: profile?.headers && typeof profile.headers === "object" ? profile.headers : {},
          cache_ttl: str(profile?.cache_ttl),
          cache_key_prefix: str(profile?.cache_key_prefix),
          request_timeout: str(profile?.request_timeout),
          temperature: str(profile?.temperature),
          reasoning_budget_tokens: str(profile?.reasoning_budget_tokens),
          api_key: str(profile?.api_key),
          azure_deployment: str(profile?.azure_deployment),
          bedrock_aws_key: str(profile?.bedrock_aws_key),
          bedrock_aws_secret: str(profile?.bedrock_aws_secret),
          bedrock_aws_session_token: str(profile?.bedrock_aws_session_token),
          bedrock_aws_profile: str(profile?.bedrock_aws_profile),
          bedrock_region: str(profile?.bedrock_region),
          bedrock_model_arn: str(profile?.bedrock_model_arn),
          cloudflare_api_token: str(profile?.cloudflare_api_token),
          cloudflare_account_id: str(profile?.cloudflare_account_id),
          reasoning_effort: str(profile?.reasoning_effort),
          tools_emulation_mode: str(profile?.tools_emulation_mode),
        });
      });
      state.llm.fallback_profiles = normalizeNamedList(llm.fallback_profiles);
      for (const id of Object.keys(DEFAULT_TOOLS)) state.tools[id] = toolEnabledValue(tools[id] ?? LEGACY_TOOL_IDS[id]?.map((legacy) => tools[legacy]).find((entry) => entry !== undefined));
      agentNameSet.set(normalizeWorkerNameSet(tools.agent_name_set));
      agentNameSetSupported.set(typeof tools.agent_name_set === "string");
      avatarNameSet.set(normalizeAvatarNameSet(data?.avatars?.name_set));
      avatarNameSetSupported.set(typeof data?.avatars?.name_set === "string");
      roleSets.apply(data);
      applyMCPPayload(data?.mcp);
      llmEnvManaged.set(obj(envManagedPayload.llm));
      llmSecretFields.set(obj(secretFieldsPayload.llm));
      llmLastModels.set(obj(data?.llm_last_models) as Record<string, string>);
      llmLastAPIBases.set(obj(data?.llm_last_api_bases) as Record<string, string>);
      loadedProviderPlaces.set(
        [state.llm, ...state.llm.profiles].map((place: any) => ({
          provider: trimText(place.inference_provider),
          model: trimText(place.model),
          endpoint: setupProviderSupportsCustomAPIBase(place.inference_provider) ? trimText(place.endpoint) : "",
        })),
      );
      // The default model's form was loaded again: what it kept per provider is gone with the
      // draft it came from. (A profile's form is named by a key a load makes anew.)
      providerDrafts.delete("");
      llmSecretDirty.set(new Set());
      agentValidationVisible.set(false);
      agentSettingsLoaded.set(true);
      setLoadedAgentSnapshots(snapshotScope);
    });
  }

  async function loadAgentSettings(endpointRef = currentRef()) {
    const requestSeq = ++agentSettingsRequestSeq;
    const target = trimText(endpointRef) || LOCAL_CONSOLE_ENDPOINT_REF;
    batch(() => {
      agentLoading.set(true);
      agentSettingsError.set("");
      agentSettingsReadOnly.set(false);
      agentSettingsReadOnlyReason.set("");
    });
    try {
      const data: any = await endpointApiFetch(target, "/settings/agent");
      if (!isCurrentAgent(requestSeq, target)) return;
      batch(() => {
        agentSettingsUnsupported.set(false);
        llmConfigPath.set(str(data?.config_path));
        applyPayload(data);
      });
    } catch (e: any) {
      if (!isCurrentAgent(requestSeq, target)) return;
      if (isAgentSettingsUnsupportedError(e, target)) {
        agentSettingsUnsupported.set(true);
        return;
      }
      const message = agentSettingsErrorMessage(e, target, "msg_load_failed");
      agentSettingsError.set(message);
      // General and Persona read the agent's settings for a row or a panel of their own (Setup; the
      // name sets): their pages stand without them, and say nothing of a failed read.
      if (!["general", "persona"].includes(untracked(selectedSectionID))) notice.error(message);
    } finally {
      if (isCurrentAgent(requestSeq, target)) agentLoading.set(false);
    }
  }

  /* --- agent: field edits --- */

  function updateDefaultLLMField({ field, value }: { field: string; value: unknown }) {
    if (untracked(agentSettingsReadOnly)) return;
    const key = String(field || "").trim();
    if (!key || !Object.prototype.hasOwnProperty.call(state.llm, key)) return;
    const nextValue = String(value || "");
    if (untracked(() => (state.llm as any)[key]) === nextValue) return;
    batch(() => {
      (state.llm as any)[key] = nextValue;
      if (Object.prototype.hasOwnProperty.call(untracked(llmSecretFields), key)) {
        llmSecretDirty.update((set) => new Set(set).add(key));
      }
    });
  }

  function updateProfileField(profileKey: string, { field, value }: { field: string; value: unknown }) {
    if (untracked(agentSettingsReadOnly)) return;
    const profile = untracked(() => state.llm.profiles.find((item) => item._key === profileKey));
    const key = String(field || "").trim();
    if (!profile || !key || !Object.prototype.hasOwnProperty.call(profile, key)) return;
    const nextValue = String(value || "");
    if (untracked(() => (profile as any)[key]) === nextValue) return;
    batch(() => {
      (profile as any)[key] = nextValue;
      if (Object.prototype.hasOwnProperty.call(untracked(() => llmProfileSecretFields(profile)), key)) {
        profile._secretDirty = new Set(untracked(() => profile._secretDirty)).add(key);
      }
    });
  }

  // The Add Profile dialog, shared by Models and Model Routes. The new profile lives in the list as
  // a draft (so the form, model picker and sign-in dialogs work by its key) but stays out of the
  // list, the save bar and route choices until Create saves it; Cancel removes it.
  const addProfileKey = signal("");
  const addProfileDraft = computed(() => state.llm.profiles.find((item) => item._key === addProfileKey() && item._draft) || null);
  const addProfileOpen = computed(() => Boolean(addProfileDraft()));
  const addProfileError = computed(() => {
    const draft = addProfileDraft();
    return draft && trimText(draft.name) ? profileValidationError(draft) : "";
  });
  const addProfileSaving = computed(() => Boolean(addProfileDraft()) && agentSavingTarget() === `profile:${addProfileDraft()!._key}`);
  const addProfileSaveDisabled = computed(() => {
    const draft = addProfileDraft();
    return !draft || !trimText(draft.name) || profileSaveDisabled(draft);
  });

  // Opens the dialog on a new draft: an empty one, or one `seed` fills.
  function openProfileDraft(seed: ((profile: LLMProfile) => void) | null = null, data: Record<string, any> = {}) {
    if (untracked(agentSettingsReadOnly) || untracked(agentLoading) || untracked(addProfileDraft)) return;
    const profile = buildLLMProfileState(data);
    profile._draft = true;
    seed?.(profile);
    batch(() => {
      state.llm.profiles = [...untracked(() => state.llm.profiles), profile];
      addProfileKey.set(profile._key);
    });
  }

  function openAddProfileDialog() {
    openProfileDraft();
  }

  const duplicateProfileDisabled = computed(() => agentLoading() || agentSaving() || agentSettingsReadOnly() || addProfileOpen());

  // Duplicate: the Add Profile dialog on a draft filled from the default model's form ("") or a
  // saved profile's, as the form is now (unsaved edits too). The source is only read. Secrets the
  // page does not hold stay with the server: the draft takes the source's "configured" marks and
  // ${...} placeholders, and names the source so the save carries its stored secrets over.
  function duplicateProfile(profileKey = "") {
    if (untracked(duplicateProfileDisabled)) return;
    const key = String(profileKey || "").trim();
    const source: any = key ? untracked(() => state.llm.profiles.find((item) => item._key === key && !item._draft)) : state.llm;
    if (!source) return;
    const values = untracked(() => serializeLLMProfile(source));
    let headers: unknown = {};
    try {
      headers = JSON.parse(values.headers_text || "{}");
    } catch {
      headers = null;
    }
    const copy = (value: unknown) => JSON.parse(JSON.stringify(obj(value)));
    openProfileDraft(
      (profile) => {
        // Headers that are not valid JSON stay as typed, for the dialog to refuse.
        if (headers === null) profile.headers_text = values.headers_text;
        profile._envManaged = copy(untracked(() => (key ? llmProfileEnvManaged(source) : llmEnvManaged())));
        profile._secretFields = copy(untracked(() => (key ? llmProfileSecretFields(source) : llmSecretFields())));
        profile._secretDirty = new Set(untracked(() => (key ? source._secretDirty : llmSecretDirty())) || []);
        profile._copySecretFrom = key ? untracked(() => trimText(source._savedName)) : "default";
      },
      { ...values, name: "", headers },
    );
  }

  function cancelAddProfile() {
    const key = untracked(addProfileKey);
    batch(() => {
      state.llm.profiles = untracked(() => state.llm.profiles).filter((item) => !(item._key === key && item._draft));
      addProfileKey.set("");
    });
  }

  async function createProfile() {
    const draft = untracked(addProfileDraft);
    if (!draft) return;
    if (await saveLLMProfile(draft._key)) {
      batch(() => {
        draft._draft = false;
        addProfileKey.set("");
      });
    }
  }

  function confirmRemoveLLMProfile(profileKey: string) {
    if (untracked(agentSettingsReadOnly)) return;
    const key = String(profileKey || "").trim();
    batch(() => {
      deleteProfileTargetKey.set(key);
      deleteProfileDialogOpen.set(key !== "");
    });
  }

  function closeDeleteProfileDialog() {
    batch(() => {
      deleteProfileDialogOpen.set(false);
      deleteProfileTargetKey.set("");
    });
  }

  function removeLLMProfile(profileKey: string) {
    if (untracked(agentSettingsReadOnly)) return;
    const profiles = untracked(() => state.llm.profiles);
    const removed = profiles.find((item) => item._key === profileKey);
    if (!removed) return;
    const removedNames = new Set(
      [untracked(() => trimText(removed.name)), untracked(() => trimText(removed._savedName))].filter(Boolean).map((name) => name.toLowerCase()),
    );
    batch(() => {
      state.llm.profiles = profiles.filter((item) => item._key !== profileKey);
      state.llm.fallback_profiles = untracked(() => state.llm.fallback_profiles).filter((item) => {
        const name = trimText(item);
        return name !== "" && !removedNames.has(name.toLowerCase());
      });
    });
  }

  async function deleteLLMProfile() {
    const profileKey = untracked(deleteProfileTargetKey);
    const profile = untracked(() => state.llm.profiles.find((item) => item._key === profileKey)) || null;
    closeDeleteProfileDialog();
    if (!profile) return;
    const savedName = untracked(() => trimText(profile._savedName));
    if (!savedName) {
      removeLLMProfile(profileKey);
      return;
    }
    if (untracked(agentLoading) || untracked(agentSaving) || untracked(agentSettingsReadOnly)) return;
    batch(() => {
      agentSaving.set(true);
      agentSavingTarget.set(`profile:${profileKey}`);
    });
    const target = currentRef();
    try {
      const payload: any = await endpointApiFetch(target, "/settings/agent", {
        method: "PUT",
        body: { config_revision: untracked(settingsConfigRevision), llm: { delete_profile: savedName } },
      });
      if (target !== currentRef()) return;
      batch(() => {
        if (typeof payload?.config_path === "string") llmConfigPath.set(payload.config_path);
        settingsConfigRevision.set(trimText(payload?.config_revision) || untracked(settingsConfigRevision));
        if (untracked(openProfileKey) === profileKey) openProfileKey.set("");
        removeLLMProfile(profileKey);
        updateLoadedFallbackProfile(savedName, "");
      });
      if (target === LOCAL_CONSOLE_ENDPOINT_REF) invalidateConsoleSetupReadiness();
      await loadEndpoints();
      notice.success(t("msg_delete_success"));
    } catch (e) {
      notice.error(agentSettingsErrorMessage(e, target, "msg_delete_failed"));
    } finally {
      batch(() => {
        agentSaving.set(false);
        agentSavingTarget.set("");
      });
    }
  }

  function addFallbackProfile() {
    if (untracked(agentSettingsReadOnly)) return;
    const firstProfile = untracked(profileOptions)[0]?.value || "";
    if (!firstProfile) return;
    state.llm.fallback_profiles = [...untracked(() => state.llm.fallback_profiles), firstProfile];
  }

  function updateFallbackProfile(index: number, value: string) {
    if (untracked(agentSettingsReadOnly)) return;
    const items = [...untracked(() => state.llm.fallback_profiles)];
    if (index < 0 || index >= items.length) return;
    items[index] = trimText(value);
    state.llm.fallback_profiles = items;
  }

  function removeFallbackProfile(index: number) {
    if (untracked(agentSettingsReadOnly)) return;
    const items = [...untracked(() => state.llm.fallback_profiles)];
    if (index < 0 || index >= items.length) return;
    items.splice(index, 1);
    state.llm.fallback_profiles = items;
  }

  function moveFallbackProfile(index: number, delta: number) {
    if (untracked(agentSettingsReadOnly)) return;
    const items = [...untracked(() => state.llm.fallback_profiles)];
    const nextIndex = index + delta;
    if (index < 0 || index >= items.length || nextIndex < 0 || nextIndex >= items.length) return;
    const [current] = items.splice(index, 1);
    items.splice(nextIndex, 0, current);
    state.llm.fallback_profiles = items;
  }

  /* --- agent: payloads --- */

  function buildProfilePayload(profile: any) {
    const envManaged = llmProfileEnvManaged(profile);
    const provider = profileProviderChoice(profile);
    const inferenceProviderRaw = llmFieldEnvRawValue(envManaged, "inference_provider");
    const providerRaw = llmFieldEnvRawValue(envManaged, "provider");
    const secretFields = llmProfileSecretFields(profile);
    const secretDirty: Set<string> = profile._secretDirty || new Set();
    const payload: Record<string, any> = {
      name: trimText(profile.name),
      description: trimText(profile.description),
      // TypeSafe profiles have only the decision ability.
      abilities: setupProviderEvaluateOnly(provider) ? ["decision"] : splitAbilities(profile.abilities),
      inference_provider: providerRaw === "" ? inferenceProviderRaw || trimText(profile.inference_provider) : inferenceProviderRaw,
      provider: providerRaw,
      endpoint: setupProviderSupportsCustomAPIBase(provider) ? llmFieldEnvRawValue(envManaged, "endpoint") || trimText(profile.endpoint) : "",
      model: llmFieldEnvRawValue(envManaged, "model") || trimText(profile.model),
      context_window_tokens: llmFieldEnvRawValue(envManaged, "context_window_tokens") || trimText(profile.context_window_tokens),
      supports_image_parts: trimText(profile.supports_image_parts),
      headers: JSON.parse(profile.headers_text || "{}"),
      cache_ttl: trimText(profile.cache_ttl),
      cache_key_prefix: trimText(profile.cache_key_prefix),
      request_timeout: trimText(profile.request_timeout),
      temperature: trimText(profile.temperature),
      reasoning_budget_tokens: trimText(profile.reasoning_budget_tokens),
      azure_deployment: trimText(profile.azure_deployment),
      reasoning_effort: llmFieldEnvRawValue(envManaged, "reasoning_effort") || trimText(profile.reasoning_effort),
      tools_emulation_mode: llmFieldEnvRawValue(envManaged, "tools_emulation_mode") || trimText(profile.tools_emulation_mode),
    };
    // A duplicate not saved yet: its untouched secrets come from the source, on the server.
    if (trimText(profile._copySecretFrom)) payload.copy_secret_from = trimText(profile._copySecretFrom);
    const secret = (field: string) =>
      pickedReference(llmFieldEnvRawValue(envManaged, field), profile[field]) ||
      includeSecretValue(profile[field], secretFields, secretDirty, field);
    // A managed field is not cleared: an unused ${...} placeholder stays as it is.
    const clear = (...fields: string[]) => clearUnmanagedLLMFields(payload, envManaged, fields);
    if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      payload.cloudflare_api_token = secret("cloudflare_api_token");
      payload.cloudflare_account_id = llmFieldEnvRawValue(envManaged, "cloudflare_account_id") || trimText(profile.cloudflare_account_id);
      clear("api_key", "bedrock_aws_key", "bedrock_aws_secret", "bedrock_aws_session_token", "bedrock_aws_profile", "bedrock_region", "bedrock_model_arn");
    } else if (provider === SETUP_PROVIDER_BEDROCK) {
      payload.bedrock_aws_key = secret("bedrock_aws_key");
      payload.bedrock_aws_secret = secret("bedrock_aws_secret");
      payload.bedrock_aws_session_token = secret("bedrock_aws_session_token");
      payload.bedrock_aws_profile = trimText(profile.bedrock_aws_profile);
      payload.bedrock_region = llmFieldEnvRawValue(envManaged, "bedrock_region") || trimText(profile.bedrock_region);
      payload.bedrock_model_arn = llmFieldEnvRawValue(envManaged, "bedrock_model_arn") || trimText(profile.bedrock_model_arn);
      clear("api_key", "cloudflare_api_token", "cloudflare_account_id");
    } else if (provider === SETUP_PROVIDER_OPENAI_CODEX) {
      // Codex signs in with the account: a key saved for it before goes, a ${...} placeholder too.
      clearCodexLLMFields(payload, envManaged, [
        "api_key",
        "cloudflare_api_token",
        "cloudflare_account_id",
        "bedrock_aws_key",
        "bedrock_aws_secret",
        "bedrock_aws_session_token",
        "bedrock_aws_profile",
        "bedrock_region",
        "bedrock_model_arn",
      ]);
    } else if (provider === SETUP_PROVIDER_XAI_OAUTH) {
      clear(
        "api_key",
        "cloudflare_api_token",
        "cloudflare_account_id",
        "bedrock_aws_key",
        "bedrock_aws_secret",
        "bedrock_aws_session_token",
        "bedrock_aws_profile",
        "bedrock_region",
        "bedrock_model_arn",
      );
    } else {
      payload.api_key = secret("api_key");
      clear(
        "bedrock_aws_key",
        "bedrock_aws_secret",
        "bedrock_aws_session_token",
        "bedrock_aws_profile",
        "bedrock_region",
        "bedrock_model_arn",
        "cloudflare_api_token",
        "cloudflare_account_id",
      );
    }
    return payload;
  }

  function buildDefaultLLMTestPayload() {
    const env = untracked(llmEnvManaged);
    const llm: any = state.llm;
    const payload: Record<string, any> = {};
    const provider = normalizeSetupProviderChoice(llmFieldValue(llm, env, "inference_provider") || llmFieldValue(llm, env, "provider"), {
      allowEmpty: true,
    });
    const inferenceProviderRaw = llmFieldEnvRawValue(env, "inference_provider");
    const providerRaw = llmFieldEnvRawValue(env, "provider");
    if (inferenceProviderRaw !== "") payload.inference_provider = inferenceProviderRaw;
    else if (providerRaw !== "") payload.provider = providerRaw;
    else if (!isLLMFieldEnvManaged(env, "inference_provider") && provider !== "") payload.inference_provider = llm.inference_provider;
    const endpointRaw = llmFieldEnvRawValue(env, "endpoint");
    if (endpointRaw !== "") payload.endpoint = endpointRaw;
    else if (!setupProviderSupportsCustomAPIBase(provider)) payload.endpoint = "";
    else if (!isLLMFieldEnvManaged(env, "endpoint")) {
      const endpoint = trimText(llm.endpoint);
      if (endpoint !== "") payload.endpoint = endpoint;
    }
    // A field set by the environment sends its raw value; one in config sends the draft.
    const plain = (field: string) => {
      const raw = llmFieldEnvRawValue(env, field);
      if (raw !== "") payload[field] = raw;
      else if (!isLLMFieldEnvManaged(env, field)) {
        const value = trimText(llm[field]);
        if (value !== "") payload[field] = value;
      }
    };
    const secret = (field: string) => {
      const raw = pickedReference(llmFieldEnvRawValue(env, field), llm[field]);
      if (raw !== "") payload[field] = raw;
      else if (!isLLMFieldEnvManaged(env, field)) {
        const value = trimText(llm[field]);
        if (value !== "") payload[field] = value;
      }
    };
    plain("model");
    plain("context_window_tokens");
    plain("reasoning_effort");
    plain("tools_emulation_mode");
    // A managed field is not cleared: an unused ${...} placeholder stays as it is.
    const clear = (...fields: string[]) => clearUnmanagedLLMFields(payload, env, fields);
    if (provider === SETUP_PROVIDER_BEDROCK) {
      secret("bedrock_aws_key");
      secret("bedrock_aws_secret");
      plain("bedrock_region");
      plain("bedrock_model_arn");
    } else if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      secret("cloudflare_api_token");
      plain("cloudflare_account_id");
    } else if (provider === SETUP_PROVIDER_OPENAI_CODEX) {
      // A ${...} placeholder for the key is cleared too: Codex would send the key it holds.
      clearCodexLLMFields(payload, env, [
        "api_key",
        "cloudflare_api_token",
        "cloudflare_account_id",
        "bedrock_aws_key",
        "bedrock_aws_secret",
        "bedrock_region",
        "bedrock_model_arn",
      ]);
    } else if (provider === SETUP_PROVIDER_XAI_OAUTH) {
      clear("api_key", "cloudflare_api_token", "cloudflare_account_id", "bedrock_aws_key", "bedrock_aws_secret", "bedrock_region", "bedrock_model_arn");
    } else {
      secret("api_key");
    }
    return payload;
  }

  function buildLLMSettingsPayload() {
    const env = untracked(llmEnvManaged);
    const secretFields = untracked(llmSecretFields);
    const secretDirty = untracked(llmSecretDirty);
    const llm: any = state.llm;
    const payload: Record<string, any> = {};
    const provider = normalizeSetupProviderChoice(llmFieldValue(llm, env, "inference_provider") || llmFieldValue(llm, env, "provider"), {
      allowEmpty: true,
    });
    const inferenceProviderRaw = llmFieldEnvRawValue(env, "inference_provider");
    const providerRaw = llmFieldEnvRawValue(env, "provider");
    if (inferenceProviderRaw !== "") payload.inference_provider = inferenceProviderRaw;
    else if (providerRaw !== "") payload.provider = providerRaw;
    else if (!isLLMFieldEnvManaged(env, "inference_provider")) payload.inference_provider = llm.inference_provider;
    if (!isLLMFieldEnvManaged(env, "endpoint")) {
      payload.endpoint = setupProviderSupportsCustomAPIBase(provider) ? trimText(llm.endpoint) : "";
    }
    if (!isLLMFieldEnvManaged(env, "model")) payload.model = trimText(llm.model);
    payload.description = trimText(llm.description);
    payload.abilities = splitAbilities(llm.abilities);
    const secret = (field: string) => {
      if (!isLLMFieldEnvManaged(env, field) || isSecretReference(llm[field])) {
        payload[field] = includeSecretValue(llm[field], secretFields, secretDirty, field);
      }
    };
    const plain = (field: string) => {
      if (!isLLMFieldEnvManaged(env, field)) payload[field] = trimText(llm[field]);
    };
    // A managed field is not cleared: an unused ${...} placeholder stays as it is.
    const clear = (...fields: string[]) => clearUnmanagedLLMFields(payload, env, fields);
    if (provider === SETUP_PROVIDER_BEDROCK) {
      secret("bedrock_aws_key");
      secret("bedrock_aws_secret");
      plain("bedrock_region");
      plain("bedrock_model_arn");
    } else if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      secret("cloudflare_api_token");
      plain("cloudflare_account_id");
    } else if (provider === SETUP_PROVIDER_OPENAI_CODEX) {
      // A ${...} placeholder for the key is cleared too: Codex would send the key it holds.
      clearCodexLLMFields(payload, env, [
        "api_key",
        "cloudflare_api_token",
        "cloudflare_account_id",
        "bedrock_aws_key",
        "bedrock_aws_secret",
        "bedrock_region",
        "bedrock_model_arn",
      ]);
    } else if (provider === SETUP_PROVIDER_XAI_OAUTH) {
      clear("api_key", "cloudflare_api_token", "cloudflare_account_id", "bedrock_aws_key", "bedrock_aws_secret", "bedrock_region", "bedrock_model_arn");
    } else {
      secret("api_key");
    }
    payload.fallback_profiles = normalizeNamedList(llm.fallback_profiles);
    return payload;
  }

  function buildSavePayload(target = "all") {
    const tools: Record<string, unknown> = Object.fromEntries(Object.keys(DEFAULT_TOOLS).map((id) => [id, { enabled: !!state.tools[id] }]));
    // An agent of an earlier version knows a renamed tool's switch by its earlier name only.
    for (const [id, legacyIDs] of Object.entries(LEGACY_TOOL_IDS)) {
      for (const legacy of legacyIDs) tools[legacy] = { enabled: !!state.tools[id] };
    }
    // The name sets are the Persona page's: saved on their own, and with everything.
    // A kind on a role set keeps its name set's value beside it. The list of role sets goes only
    // when it has changed.
    const roles = roleSets.supported() ? roleSets.payload(roleSets.setsDirty()) : null;
    const nameSet = agentNameSetSupported() ? { agent_name_set: agentNameSet(), ...(roles ? { agent_role_set: roles.agent_role_set } : {}) } : {};
    const avatars = avatarNameSetSupported()
      ? { avatars: { name_set: avatarNameSet(), ...(roles ? { role_set: roles.avatar_role_set } : {}) } }
      : {};
    const sets = roles?.role_sets ? { role_sets: roles.role_sets } : {};
    savedRoleSetKeys = roles ? roles.keys : new Map();
    if (target === "llm") return { llm: buildLLMSettingsPayload() };
    if (target === "tools") return { tools };
    if (target === "name_set") return { tools: nameSet, ...avatars, ...sets };
    Object.assign(tools, nameSet);
    const mcp = { servers: state.mcp.servers.map(serializeMCPServer) };
    if (target === "mcp") return { mcp };
    // Skills are not here: the Skills section saves them itself (SkillsPanel).
    return { llm: buildLLMSettingsPayload(), tools, ...avatars, ...sets, mcp };
  }
  // Each role set draft's key and the id the save now on its way gives it.
  let savedRoleSetKeys = new Map<string, string>();

  function buildProfileTestPayload(profile: any) {
    return { profiles: [{ ...buildProfilePayload(profile), name: trimText(profile._savedName) || trimText(profile.name) }] };
  }

  function profileUsesCodexProvider(profile: any) {
    return profileProviderChoice(profile) === SETUP_PROVIDER_OPENAI_CODEX;
  }
  // Codex has no key of its own in the forms any more, so its sign-in is never off for one.
  function profileCodexAuthDisabled(_profile: any) {
    return false;
  }
  function profileUsesXAIProvider(profile: any) {
    return selectedEndpointIsConsole() && profileProviderChoice(profile) === SETUP_PROVIDER_XAI_OAUTH;
  }
  function hasResolvableProfileTestTarget(profile: any) {
    const name = trimText(profile?.name);
    if (name === "" || name.toLowerCase() === "default") return false;
    return state.llm.profiles.filter((item) => trimText(item?.name).toLowerCase() === name.toLowerCase()).length === 1;
  }
  function profileModelLookupCredentialsReady(profile: any) {
    const provider = profileProviderChoice(profile);
    const envManaged = llmProfileEnvManaged(profile);
    if (provider === SETUP_PROVIDER_OPENAI_CODEX) return profileUsesCodexAPIKey(profile) || codexLoggedIn();
    if (provider === SETUP_PROVIDER_XAI_OAUTH) return !selectedEndpointIsConsole() || xaiReady();
    if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      return (
        hasLLMFieldOrSecretValue(profile, envManaged, llmProfileSecretFields(profile), "cloudflare_api_token") &&
        hasLLMFieldValue(profile, envManaged, "cloudflare_account_id")
      );
    }
    if (!setupProviderRequiresAPIKey(provider)) return true;
    return hasLLMFieldOrSecretValue(profile, envManaged, llmProfileSecretFields(profile), "api_key");
  }
  function testConnectionDisabledForProfile(profile: any) {
    const provider = profileProviderChoice(profile);
    const envManaged = llmProfileEnvManaged(profile);
    const secrets = llmProfileSecretFields(profile);
    if (testConnectionLoading() || agentLoading() || agentSaving()) return true;
    if (!hasResolvableProfileTestTarget(profile) || provider === "") return true;
    if (!hasLLMFieldValue(profile, envManaged, "model")) return true;
    if (provider === SETUP_PROVIDER_OPENAI_CODEX) return !profileUsesCodexAPIKey(profile) && !codexLoggedIn();
    if (provider === SETUP_PROVIDER_XAI_OAUTH) return selectedEndpointIsConsole() && !xaiReady();
    if (provider === SETUP_PROVIDER_BEDROCK) {
      return (
        !hasLLMFieldOrSecretValue(profile, envManaged, secrets, "bedrock_aws_key") ||
        !hasLLMFieldOrSecretValue(profile, envManaged, secrets, "bedrock_aws_secret") ||
        !hasLLMFieldValue(profile, envManaged, "bedrock_region")
      );
    }
    if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      return (
        !hasLLMFieldOrSecretValue(profile, envManaged, secrets, "cloudflare_api_token") ||
        !hasLLMFieldValue(profile, envManaged, "cloudflare_account_id")
      );
    }
    return setupProviderRequiresAPIKey(provider) && !hasLLMFieldOrSecretValue(profile, envManaged, secrets, "api_key");
  }

  /* --- advanced settings dialog --- */

  function openConfigAdvancedSettings(name: string, scope: string, groups: any[]) {
    batch(() => {
      advancedSettingsTitle.set(`${name} · ${t("settings_advanced_action")}`);
      advancedSettingsScope.set(scope);
      advancedSettingsGroups.set(groups);
      advancedSettingsDirty.set(false);
      advancedSettingsOpen.set(true);
    });
  }
  function openDefaultLLMAdvancedSettings() {
    openConfigAdvancedSettings(t("settings_agent_default_profile_label"), "agent", DEFAULT_MODEL_ADVANCED_CONFIG_GROUPS as any[]);
  }
  function openToolAdvancedSettings(item: ToolItem | undefined) {
    const groups = item ? (TOOL_ADVANCED_CONFIG_GROUPS as Record<string, any[]>)[item.id] : null;
    if (!groups || !item) return;
    openConfigAdvancedSettings(t(item.titleKey), "agent", groups);
  }
  function openChannelAdvancedSettings(channel: string) {
    const group = (CHANNEL_CONFIG_GROUPS as any[]).find((item) => item.id === channel);
    if (!group) return;
    openConfigAdvancedSettings(String(group.title).replace(/ behavior$/, ""), "console", [group]);
  }
  function closeAdvancedSettings() {
    batch(() => {
      advancedSettingsOpen.set(false);
      advancedSettingsGroups.set([]);
      advancedSettingsDirty.set(false);
    });
  }
  const advancedSettingsValues = computed(() => (advancedSettingsScope() === "console" ? consoleConfigValues() : agentConfigValues()));
  const advancedSettingsFieldStates = computed(() => (advancedSettingsScope() === "console" ? consoleFieldStates() : agentFieldStates()));
  const advancedSettingsLoading = computed(() => (advancedSettingsScope() === "console" ? consoleLoading() : agentLoading()));
  const advancedSettingsSaving = computed(() =>
    advancedSettingsScope() === "console"
      ? consoleSaving() && consoleSavingTarget() === "config"
      : agentSaving() && agentSavingTarget() === "config",
  );
  const advancedSettingsSaveDisabled = computed(() => advancedSettingsLoading() || advancedSettingsSaving() || !advancedSettingsDirty());

  async function saveAdvancedConfigSettings(update: ConfigUpdate) {
    // This tri-state field belongs to the LLM API, not the generic config schema.
    const imagePartsPath = "llm.supports_image_parts";
    const scope = untracked(advancedSettingsScope);
    let next = { config_changes: { ...(update?.config_changes || {}) }, reset: [...(update?.reset || [])] } as ConfigUpdate;
    if (scope === "agent" && (Object.prototype.hasOwnProperty.call(next.config_changes, imagePartsPath) || next.reset.includes(imagePartsPath))) {
      const { [imagePartsPath]: imageParts, ...changes } = next.config_changes;
      next = {
        ...next,
        config_changes: changes,
        reset: next.reset.filter((path) => path !== imagePartsPath),
        llm: { supports_image_parts: update.reset?.includes(imagePartsPath) ? "" : imageParts },
      };
    }
    if (await saveConfigSettings(scope, next)) closeAdvancedSettings();
  }
  function registerAdvancedPanelSave(save: (() => void) | null) {
    advancedPanelSave = save;
  }
  function saveAdvancedSettings() {
    advancedPanelSave?.();
  }

  // The default model's "···" menu. A profile's actions are in its panel.
  const llmActionMenuItems = computed(() => [
    {
      id: "advanced",
      label: t("settings_advanced_action"),
      disabled: agentLoading() || agentSaving(),
      onSelect: () => openDefaultLLMAdvancedSettings(),
    },
    { id: "benchmark", label: t("setup_llm_test_button"), disabled: testConnectionDisabled(), onSelect: () => void openTestConnection() },
    { id: "duplicate", label: t("settings_agent_profile_duplicate"), disabled: duplicateProfileDisabled(), onSelect: () => duplicateProfile() },
  ]);
  function channelActionMenuItems(channel: string) {
    if (isPluginChannelId(channel)) {
      if (!findPluginChannel(channel)) return [];
      return [
        {
          id: "plugins",
          label: t("settings_plugins_title"),
          disabled: consoleLoading() || consoleSaving(),
          onSelect: () => {
            closeChannelPane();
            navigate(endpointRoutePath(untracked(settingsEndpointRef), "/settings/plugins"));
          },
        },
      ];
    }
    return [
      {
        id: "advanced",
        label: t("settings_advanced_action"),
        disabled: consoleLoading() || consoleSaving(),
        onSelect: () => openChannelAdvancedSettings(channel),
      },
    ];
  }

  /* --- connection test --- */

  function primeConnectionTestState(targetProfile: any, nextPayload: any = null) {
    const payload = nextPayload || (targetProfile ? buildProfileTestPayload(targetProfile) : buildDefaultLLMTestPayload());
    const env = untracked(llmEnvManaged);
    const profileEnvManaged = targetProfile ? llmProfileEnvManaged(targetProfile) : null;
    const targetProviderChoice = targetProfile
      ? profileProviderChoice(targetProfile)
      : normalizeSetupProviderChoice(llmFieldValue(state.llm, env, "inference_provider") || llmFieldValue(state.llm, env, "provider"), {
          allowEmpty: true,
        });
    const targetEndpoint = targetProfile ? llmFieldValue(targetProfile, profileEnvManaged, "endpoint") : llmFieldValue(state.llm, env, "endpoint");
    const targetModel = targetProfile ? llmFieldValue(targetProfile, profileEnvManaged, "model") : llmFieldValue(state.llm, env, "model");
    batch(() => {
      testConnectionError.set("");
      testConnectionBenchmarks.set([]);
      testConnectionMeta.provider = targetProviderChoice;
      testConnectionMeta.evaluateOnly = targetProfile
        ? setupProfileDecisionOnly(targetProviderChoice, targetProfile.abilities)
        : setupProviderEvaluateOnly(targetProviderChoice);
      // The main model's test sends no abilities, so it runs as a chat model.
      testConnectionMeta.benchmarkIds = setupProfileBenchmarkIds(targetProviderChoice, targetProfile ? targetProfile.abilities : "");
      testConnectionMeta.apiBase = trimText(targetEndpoint);
      testConnectionMeta.model = trimText(targetModel) || String(payload.model || "").trim();
    });
    return payload;
  }

  async function openTestConnection(profileKey = "") {
    const targetProfile = untracked(() => state.llm.profiles.find((item) => item._key === profileKey)) || null;
    if (!targetProfile && untracked(testConnectionDisabled)) return;
    if (targetProfile && untracked(() => testConnectionDisabledForProfile(targetProfile))) return;
    testConnectionTargetProfileKey.set(targetProfile?._key || "");
    untracked(() => primeConnectionTestState(targetProfile));
    await openReentrantDialog(testConnectionOpen);
    await runConnectionTest();
  }

  async function runConnectionTest() {
    if (untracked(testConnectionLoading)) return;
    const targetProfile = untracked(currentTestTargetProfile);
    const targetProfileName = untracked(() => trimText(targetProfile?.name));
    if (untracked(testConnectionTargetProfileKey) !== "" && targetProfileName === "") {
      testConnectionError.set(t("settings_agent_profile_name_required"));
      return;
    }
    const nextPayload = untracked(() =>
      primeConnectionTestState(targetProfile, targetProfile ? buildProfileTestPayload(targetProfile) : buildDefaultLLMTestPayload()),
    );
    const shouldReloadCodexAuthStatus = untracked(() =>
      targetProfile
        ? profileUsesCodexProvider(targetProfile) && !profileUsesCodexAPIKey(targetProfile)
        : defaultIsCodexProvider() && !defaultCodexUsesAPIKey(),
    );
    const target = currentRef();
    testConnectionLoading.set(true);
    try {
      const body: Record<string, any> = { llm: nextPayload };
      if (targetProfileName !== "") body.target_profile = untracked(() => trimText(targetProfile!._savedName)) || targetProfileName;
      const payload: any = await endpointApiFetch(target, "/settings/agent/test", { method: "POST", body });
      batch(() => {
        testConnectionMeta.provider = String(payload?.provider || "").trim();
        const resolvedAPIBase = String(payload?.api_base || "").trim();
        if (resolvedAPIBase !== "") testConnectionMeta.apiBase = resolvedAPIBase;
        testConnectionMeta.model = String(payload?.model || "").trim();
        const items = Array.isArray(payload?.benchmarks) ? payload.benchmarks : [];
        testConnectionBenchmarks.set(
          normalizeBenchmarkResults(items),
        );
      });
    } catch (e) {
      testConnectionError.set(agentSettingsErrorMessage(e, target, "msg_load_failed"));
    } finally {
      testConnectionLoading.set(false);
      if (shouldReloadCodexAuthStatus) void codexAuth.loadStatus(target);
    }
  }

  /* --- pickers --- */

  function openAPIBasePicker() {
    if (untracked(agentLoading) || untracked(agentSaving) || untracked(agentSettingsReadOnly)) return;
    apiBasePickerOpen.set(true);
  }
  function applyAPIBaseOption(item: { value?: string } | null) {
    if (untracked(agentSettingsReadOnly)) return;
    const nextEndpoint = String(item?.value || "").trim();
    if (untracked(() => state.llm.endpoint) === nextEndpoint) return;
    state.llm.endpoint = nextEndpoint;
  }

  /** What the models route takes for the default model's form, or a profile's: the provider and what it signs in with. */
  function modelLookupBody(targetProfile: any) {
    return untracked(() => {
      const env = llmEnvManaged();
      const targetEnv = targetProfile ? llmProfileEnvManaged(targetProfile) : null;
      const provider = targetProfile
        ? profileProviderChoice(targetProfile)
        : llmFieldValue(state.llm, env, "inference_provider") || llmFieldValue(state.llm, env, "provider");
      const providerChoice = normalizeSetupProviderChoice(provider, { allowEmpty: true });
      const endpoint = targetProfile ? llmFieldValue(targetProfile, targetEnv, "endpoint") : llmFieldValue(state.llm, env, "endpoint");
      const credentialField = providerChoice === SETUP_PROVIDER_CLOUDFLARE ? "cloudflare_api_token" : "api_key";
      const apiKey = targetProfile ? llmFieldValue(targetProfile, targetEnv, credentialField) : llmFieldValue(state.llm, env, credentialField);
      const apiKeyRaw = targetProfile ? llmFieldEnvRawValue(targetEnv, credentialField) : llmFieldEnvRawValue(env, credentialField);
      return {
        // A duplicate not saved yet names its source: the server has the source's stored key, and
        // uses it only while the provider and API base are still the source's.
        target_profile: targetProfile
          ? trimText(targetProfile._savedName) || trimText(targetProfile._copySecretFrom) || trimText(targetProfile.name)
          : "",
        inference_provider: providerChoice,
        cloudflare_account_id:
          providerChoice === SETUP_PROVIDER_CLOUDFLARE
            ? llmFieldValue(targetProfile || state.llm, targetEnv || env, "cloudflare_account_id")
            : "",
        endpoint: setupProviderSupportsCustomAPIBase(providerChoice) ? endpoint : "",
        api_key: apiKeyRaw || apiKey,
      };
    });
  }

  // A form's provider changed (LLMConfigForm): its model becomes the one last set for that
  // provider, or the provider's default, checked against the provider's list. The form is named by
  // its profile's key; "" is the default model's.
  const profileByKey = (key: string) => (key ? state.llm.profiles.find((profile) => profile._key === key) || null : null);
  const defaultModelLookupReady = () => {
    const provider = defaultProviderChoice();
    const env = llmEnvManaged();
    if (provider === SETUP_PROVIDER_OPENAI_CODEX) return codexLoggedIn();
    if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      return hasLLMFieldOrSecretValue(state.llm, env, llmSecretFields(), "cloudflare_api_token") && hasLLMFieldValue(state.llm, env, "cloudflare_account_id");
    }
    if (!setupProviderRequiresAPIKey(provider)) return true;
    return hasLLMFieldOrSecretValue(state.llm, env, llmSecretFields(), "api_key");
  };
  // The record names a provider as the config did (an alias such as openai_compatible included);
  // the forms by its normalized id.
  const byProviderChoice = (record: Record<string, string>) =>
    Object.fromEntries(Object.entries(record || {}).map(([provider, value]) => [normalizeSetupProviderChoice(provider, { allowEmpty: true }), value]));
  const lastModels = computed(() =>
    withConfigRecords(
      byProviderChoice(llmLastModels()),
      loadedProviderPlaces().map((place) => ({ provider: place.provider, value: place.model })),
    ),
  );
  const lastAPIBases = computed(() =>
    withConfigRecords(
      byProviderChoice(llmLastAPIBases()),
      loadedProviderPlaces().map((place) => ({ provider: place.provider, value: place.endpoint })),
    ),
  );
  const modelFill = createProviderModelFill({
    lastModels,
    lastAPIBases,
    takesAPIBase: (provider) => Boolean(setupProviderSupportsCustomAPIBase(provider)),
    setAPIBase: (key, apiBase) => setFormField(key, "endpoint", apiBase),
    providerTitle: (provider) => providerItems.find((item) => item.value === provider)?.title || provider,
    canList: (key, provider) => {
      if (agentSettingsReadOnly() || !setupProviderSupportsModelLookup(provider)) return false;
      const profile = profileByKey(key);
      if (key && !profile) return false;
      return profile ? profileModelLookupCredentialsReady(profile) : defaultModelLookupReady();
    },
    listModels: async (key) =>
      modelIDsFromPayload(await endpointApiFetch(currentRef(), "/settings/agent/models", { method: "POST", body: modelLookupBody(untracked(() => profileByKey(key))) })),
    provider: (key) => {
      const profile = profileByKey(key);
      return key ? (profile ? profileProviderChoice(profile) : "") : defaultProviderChoice();
    },
    model: (key) => trimText(key ? profileByKey(key)?.model : state.llm.model),
    setModel: (key, model) => (key ? updateProfileField(key, { field: "model", value: model }) : updateDefaultLLMField({ field: "model", value: model })),
    choose: (key) => void openModelPicker(key),
  });
  function setFormField(key: string, field: string, value: string) {
    if (key) updateProfileField(key, { field, value });
    else updateDefaultLLMField({ field, value });
  }

  function keepProviderDraft(key: string, provider: string) {
    const form: any = key ? profileByKey(key) : state.llm;
    if (!form || !provider) return;
    const dirty: Set<string> = (key ? form._secretDirty : untracked(llmSecretDirty)) || new Set();
    const values: Record<string, string> = {};
    const edited = new Set<string>();
    for (const field of PROVIDER_DRAFT_FIELDS) {
      values[field] = String(form[field] ?? "");
      if (dirty.has(field)) edited.add(field);
    }
    if (!providerDrafts.has(key)) providerDrafts.set(key, new Map());
    providerDrafts.get(key)!.set(provider, { values, edited });
  }
  function restoreProviderDraft(key: string, provider: string) {
    const draft = providerDrafts.get(key)?.get(provider);
    const form: any = key ? profileByKey(key) : state.llm;
    if (!draft || !form) return false;
    batch(() => {
      for (const field of PROVIDER_DRAFT_FIELDS) form[field] = draft.values[field] ?? "";
      const keep = (set: Set<string>) => {
        const next = new Set(set);
        for (const field of PROVIDER_DRAFT_FIELDS) {
          if (draft.edited.has(field)) next.add(field);
          else next.delete(field);
        }
        return next;
      };
      if (key) form._secretDirty = keep(untracked(() => form._secretDirty) || new Set());
      else llmSecretDirty.update(keep);
    });
    return true;
  }

  /**
   * LLMConfigForm's `onProviderChanged`, for the default model's form ("") or a profile's: the
   * form's fields are kept for the provider left, then the new provider's are given back from this
   * visit, else filled from the agent's record (model and API base) or the provider's default.
   */
  function providerChanged(profileKey: string, provider: string, previous = "") {
    if (untracked(agentSettingsReadOnly)) return;
    const key = String(profileKey || "").trim();
    const form: any = key ? untracked(() => profileByKey(key)) : state.llm;
    if (!form) return;
    const next = normalizeSetupProviderChoice(provider, { allowEmpty: true }) as string;
    const left = normalizeSetupProviderChoice(previous, { allowEmpty: true }) as string;
    untracked(() => {
      keepProviderDraft(key, left);
      if (restoreProviderDraft(key, next)) {
        modelFill.forget(key);
        return;
      }
      // Not seen in this visit. An API base set for one provider that takes one stays for another
      // that does (the same server, another protocol); the providers that sign in with an account
      // take no API base or key of their own.
      const endpoint = trimText(form.endpoint);
      if (!(setupProviderSupportsCustomAPIBase(next) && setupProviderSupportsCustomAPIBase(left) && endpoint !== "")) {
        setFormField(key, "endpoint", "");
      }
      // A field config.yaml takes from the environment or a reference is not the form's to blank.
      if (next === SETUP_PROVIDER_XAI_OAUTH || next === SETUP_PROVIDER_OPENAI_CODEX) {
        const env = key ? llmProfileEnvManaged(form) : llmEnvManaged();
        for (const field of ACCOUNT_PROVIDER_CLEARED_FIELDS) {
          if (!isLLMFieldManaged(env, field)) setFormField(key, field, "");
        }
      }
      modelFill.providerChanged(key, next);
    });
  }
  // Signed in to Codex: the forms that took a Codex model meanwhile can check it against its list.
  effect(() => {
    if (!codexLoggedIn()) return;
    untracked(() => {
      modelFill.settle("");
      for (const profile of state.llm.profiles) modelFill.settle(profile._key);
    });
  });

  async function openModelPicker(profileKey = "") {
    if (untracked(agentLoading) || untracked(agentSaving) || untracked(agentSettingsReadOnly)) return;
    const normalizedProfileKey = String(profileKey || "").trim();
    const targetProfile = normalizedProfileKey
      ? untracked(() => state.llm.profiles.find((profile) => profile._key === normalizedProfileKey)) || null
      : null;
    if (normalizedProfileKey && !targetProfile) return;
    if (targetProfile && !untracked(() => profileModelLookupCredentialsReady(targetProfile))) return;
    batch(() => {
      modelPickerTargetProfileKey.set(targetProfile?._key || "");
      modelPickerOpen.set(true);
      modelPickerLoading.set(true);
      modelPickerError.set("");
      modelPickerItems.set([]);
    });
    const target = currentRef();
    const body = modelLookupBody(targetProfile);
    try {
      const payload = await endpointApiFetch(target, "/settings/agent/models", { method: "POST", body });
      modelPickerItems.set(modelPickerItemsFromPayload(payload, currentLocale()));
    } catch (e) {
      modelPickerError.set(agentSettingsErrorMessage(e, target, "msg_load_failed"));
    } finally {
      modelPickerLoading.set(false);
    }
  }

  function applyModelOption(item: { value?: string } | null) {
    if (untracked(agentSettingsReadOnly)) return;
    const nextModel = String(item?.value || "").trim();
    const targetProfile = untracked(() => state.llm.profiles.find((profile) => profile._key === modelPickerTargetProfileKey())) || null;
    if (targetProfile) {
      updateProfileField(targetProfile._key, { field: "model", value: nextModel });
      return;
    }
    if (untracked(() => state.llm.model) === nextModel) return;
    state.llm.model = nextModel;
  }

  /* --- tools --- */

  let toolSchemaCatalog: any = null;
  const toolSchemaPreview = reactiveRecord({ open: false, title: "", json: "" });
  async function showToolSchema(title: string, pick: (catalog: any) => unknown) {
    batch(() => {
      toolSchemaPreview.title = title;
      toolSchemaPreview.json = "";
      toolSchemaPreview.open = true;
    });
    try {
      if (!toolSchemaCatalog) toolSchemaCatalog = await apiFetch("/settings/tools/schemas");
      const value = pick(toolSchemaCatalog);
      toolSchemaPreview.json = value ? JSON.stringify(value, null, 2) : t("settings_tool_schema_missing");
    } catch (err: any) {
      toolSchemaPreview.json = String(err?.message || err || "");
    }
  }
  const toolChannels = computed<ToolChannel[]>(() => {
    const known = new Set(TOOL_CHANNELS.map((ch) => ch.id));
    const extras: ToolChannel[] = [];
    for (const p of channelPlugins()) {
      const ch = p?.channel;
      if (!ch?.id || p.enabled === false || known.has(ch.id)) continue;
      const caps = Array.isArray(ch.capabilities) ? ch.capabilities : [];
      const pluginTools: string[] = [];
      if (caps.includes("files")) pluginTools.push("send_file");
      if (caps.includes("reactions")) pluginTools.push("message_react");
      if (caps.includes("posts")) pluginTools.push("channel_post");
      if (pluginTools.length === 0) continue;
      known.add(ch.id);
      const iconDataUrl = trimText(ch.icon_data_url);
      extras.push({
        id: ch.id,
        title: trimText(ch.title) || p.name,
        logo: CHANNEL_LOGOS[ch.id],
        logoSrc: iconDataUrl || undefined,
        icon: !CHANNEL_LOGOS[ch.id] && !iconDataUrl ? "PhPuzzlePiece" : undefined,
        tools: pluginTools,
      });
    }
    return extras.length > 0 ? [...TOOL_CHANNELS, ...extras] : TOOL_CHANNELS;
  });

  function previewToolSchema(item: ToolItem) {
    return showToolSchema(item.id, (catalog) => catalog?.tools?.[item.id]);
  }
  function previewChannelToolSchema(channel: { id: string; title: string }, row: { id: string }) {
    return showToolSchema(`${row.id} · ${channel.title}`, (catalog) =>
      (catalog?.channels?.[channel.id] || []).find((tool: any) => tool.name === row.id) ||
      (row.id === "send_file" ? (catalog?.channels?.discord || []).find((tool: any) => tool.name === "send_file") : null) ||
      (row.id === "message_react" ? (catalog?.channels?.discord || []).find((tool: any) => tool.name === "message_react") : null) ||
      catalog?.tools?.[row.id] ||
      (catalog?.channels?.console || []).find((tool: any) => tool.name === row.id),
    );
  }
  function previewConsoleToolSchema(item: { id: string }) {
    return showToolSchema(item.id, (catalog) =>
      (catalog?.channels?.console || []).find((tool: any) => tool.name === item.id) || catalog?.tools?.[item.id],
    );
  }
  function setToolEnabled(id: string, value: boolean) {
    if (untracked(agentSettingsReadOnly)) return;
    if (!Object.prototype.hasOwnProperty.call(state.tools, id)) return;
    state.tools[id] = !!value;
  }
  function setAgentNameSet(value: string) {
    if (untracked(agentSettingsReadOnly)) return;
    agentNameSet.set(normalizeWorkerNameSet(value));
  }
  function setAvatarNameSet(value: string) {
    if (untracked(agentSettingsReadOnly)) return;
    avatarNameSet.set(normalizeAvatarNameSet(value));
  }
  // What each of the two selects shows and takes: a name set, or a role set as "role:<key>".
  const helperSetValue = (pick: string, nameSet: string) => (pick ? ROLE_SET_OPTION_PREFIX + pick : nameSet);
  const agentHelperSet = computed(() => helperSetValue(roleSets.agentPick(), agentNameSet()));
  const avatarHelperSet = computed(() => helperSetValue(roleSets.avatarPick(), avatarNameSet()));
  function setAgentHelperSet(value: string) {
    if (untracked(agentSettingsReadOnly)) return;
    batch(() => {
      if (value.startsWith(ROLE_SET_OPTION_PREFIX)) {
        roleSets.agentPick.set(value.slice(ROLE_SET_OPTION_PREFIX.length));
      } else {
        roleSets.agentPick.set("");
        setAgentNameSet(value);
      }
    });
  }
  function setAvatarHelperSet(value: string) {
    if (untracked(agentSettingsReadOnly)) return;
    batch(() => {
      if (value.startsWith(ROLE_SET_OPTION_PREFIX)) {
        roleSets.avatarPick.set(value.slice(ROLE_SET_OPTION_PREFIX.length));
      } else {
        roleSets.avatarPick.set("");
        setAvatarNameSet(value);
      }
    });
  }
  /**
   * Deletes a role set. A kind that was on it goes back to its name set; when that is the one
   * the other kind is on, it takes the first set that is free (the two never share a name set).
   */
  function removeRoleSet(key: string) {
    if (untracked(agentSettingsReadOnly)) return;
    untracked(() =>
      batch(() => {
        const freeOf = (taken: string) => (WORKER_NAME_SETS as readonly string[]).find((set) => set !== taken) || taken;
        const agentWasOn = roleSets.agentPick() === key;
        const avatarWasOn = roleSets.avatarPick() === key;
        roleSets.removeSet(key);
        const bothOnNames = !roleSets.agentPick() && !roleSets.avatarPick() && agentNameSetSupported() && avatarNameSetSupported();
        if (bothOnNames && agentNameSet() === avatarNameSet()) {
          if (avatarWasOn && !agentWasOn) avatarNameSet.set(freeOf(agentNameSet()));
          else agentNameSet.set(freeOf(avatarNameSet()));
        }
      }),
    );
  }

  /* --- MCP --- */

  async function saveMCPServers(servers: any[], options: { notify?: boolean } = {}) {
    if (untracked(agentSettingsReadOnly)) return false;
    state.mcp.servers = Array.isArray(servers) ? servers : [];
    return saveAgentSettings("mcp", options);
  }

  /* --- console: load, apply, reset --- */

  // Console scopes that keep their own draft in `state`. A save response rewrites all of them, so
  // edits in scopes that were not part of the save are captured first and put back afterwards.
  const CONSOLE_DRAFT_SCOPES = [
    { id: "runtimes", slice: () => state.managedRuntimes },
    { id: "telegram", slice: () => state.telegram },
    { id: "slack", slice: () => state.slack },
    { id: "line", slice: () => state.line },
    { id: "lark", slice: () => state.lark },
    { id: "mixin", slice: () => state.mixin },
    { id: "whatsapp", slice: () => state.whatsapp },
    { id: "bluesky", slice: () => state.bluesky },
    { id: "guard", slice: () => state.guard },
  ].map((scope) => ({ ...scope, dirty: () => untracked(consoleDirtyOf[scope.id]), sync: () => {} }));

  // savedScopes: omit for a fresh load (everything is replaced); pass the scopes a save covered to
  // keep unsaved edits in every other scope.
  function applyConsolePayload(data: any, { savedScopes = null as string[] | null } = {}) {
    const secretKeys = new Set(untracked(consoleSecretDirty));
    const unsaved = Array.isArray(savedScopes) ? captureUnsavedScopes(CONSOLE_DRAFT_SCOPES, savedScopes, secretKeys as any) : [];
    const preservePluginRuntimes =
      Array.isArray(savedScopes) && !savedScopes.includes("runtimes") && !!untracked(consoleDirtyOf.runtimes);
    const preservedPluginMap = preservePluginRuntimes ? { ...untracked(pluginManagedRuntimes) } : null;
    const values = Array.isArray(data?.managed_runtimes) ? data.managed_runtimes : [];
    const nextPluginRuntimes: Record<string, boolean> = {};
    for (const entry of values) {
      if (typeof entry === "string" && isPluginChannelId(entry)) {
        nextPluginRuntimes[entry] = true;
      } else if (entry === "discord" || entry === "x") {
        nextPluginRuntimes[`plugin:${entry}`] = true;
      }
    }
    const telegram = obj(data?.telegram);
    const slack = obj(data?.slack);
    const line = obj(data?.line);
    const lark = obj(data?.lark);
    const mixin = obj(data?.mixin);
    const wechat = obj(data?.wechat);
    const whatsapp = obj(data?.whatsapp);
    const bluesky = obj(data?.bluesky);
    const guard = obj(data?.guard);
    const guardURLFetch = obj(obj(guard.network).url_fetch);
    const guardRedaction = obj(guard.redaction);
    const guardApprovals = obj(guard.approvals);
    batch(() => {
      consoleEnvManaged.set(obj(data?.env_managed));
      consoleSecretFields.set(obj(data?.secret_fields));
      if (typeof data?.config_revision === "string") settingsConfigRevision.set(data.config_revision);
      const nextConsoleValues = obj(data?.config_values);
      consoleConfigValues.set(nextConsoleValues);
      noteAwayRecapConsoleConfigValues(nextConsoleValues);
      consoleFieldStates.set(obj(data?.field_states));
      consoleEndpoints.set(Array.isArray(data?.endpoints) ? data.endpoints : []);
      consoleRelayStatus.set(normalizeRelayStatus(data?.relay_status));
      consolePairingStatus.set(normalizePairingStatus(data?.pairing_status));
      authProfiles.set(Array.isArray(data?.auth_profiles) ? data.auth_profiles : []);
      for (const item of MANAGED_RUNTIME_ITEMS) state.managedRuntimes[item.id] = values.includes(item.id);
      loadedPluginManagedRuntimes.set({ ...nextPluginRuntimes });
      pluginManagedRuntimes.set(preservedPluginMap || { ...nextPluginRuntimes });
      state.telegram.bot_token = str(telegram.bot_token);
      state.telegram.allowed_chat_ids_text = formatConfigList(telegram.allowed_chat_ids);
      state.telegram.group_trigger_mode = normalizeConsoleGroupTriggerMode(telegram.group_trigger_mode);
      state.slack.bot_token = str(slack.bot_token);
      state.slack.app_token = str(slack.app_token);
      state.slack.allowed_team_ids_text = formatConfigList(slack.allowed_team_ids);
      state.slack.allowed_channel_ids_text = formatConfigList(slack.allowed_channel_ids);
      state.slack.group_trigger_mode = normalizeConsoleGroupTriggerMode(slack.group_trigger_mode);
      state.line.channel_access_token = str(line.channel_access_token);
      state.line.channel_secret = str(line.channel_secret);
      state.line.allowed_group_ids_text = formatConfigList(line.allowed_group_ids);
      state.line.group_trigger_mode = normalizeConsoleGroupTriggerMode(line.group_trigger_mode);
      state.lark.app_id = str(lark.app_id);
      state.lark.app_secret = str(lark.app_secret);
      state.lark.allowed_chat_ids_text = formatConfigList(lark.allowed_chat_ids);
      state.lark.group_trigger_mode = normalizeConsoleGroupTriggerMode(lark.group_trigger_mode);
      state.mixin.keystore_file = str(mixin.keystore_file);
      state.mixin.allowed_conversation_ids_text = formatConfigList(mixin.allowed_conversation_ids);
      state.wechat.bot_id = str(wechat.bot_id);
      state.whatsapp.api_token = str(whatsapp.api_token);
      state.bluesky.service_url = str(bluesky.service_url);
      state.bluesky.identifier = str(bluesky.identifier);
      state.bluesky.app_password = str(bluesky.app_password);
      state.guard.enabled = typeof guard.enabled === "boolean" ? guard.enabled : true;
      state.guard.url_fetch_allowed_url_prefixes_text = formatConfigList(guardURLFetch.allowed_url_prefixes);
      state.guard.deny_private_ips = typeof guardURLFetch.deny_private_ips === "boolean" ? guardURLFetch.deny_private_ips : true;
      state.guard.follow_redirects = typeof guardURLFetch.follow_redirects === "boolean" ? guardURLFetch.follow_redirects : false;
      state.guard.allow_proxy = typeof guardURLFetch.allow_proxy === "boolean" ? guardURLFetch.allow_proxy : true;
      state.guard.redaction_enabled = typeof guardRedaction.enabled === "boolean" ? guardRedaction.enabled : true;
      state.guard.approvals_enabled = typeof guardApprovals.enabled === "boolean" ? guardApprovals.enabled : false;
      consoleSettingsLoaded.set(true);
      setLoadedConsoleSnapshots();
      const restored = new Set<string>();
      restoreUnsavedScopes(unsaved, restored);
      consoleSecretDirty.set(restored);
    });
  }

  function resetConsoleSettingsState() {
    consoleSettingsRequestSeq += 1;
    batch(() => {
      consoleLoading.set(false);
      consoleSaving.set(false);
      consoleSavingTarget.set("");
      Object.assign(state.managedRuntimes, MANAGED_RUNTIME_DEFAULTS);
      pluginManagedRuntimes.set({});
      loadedPluginManagedRuntimes.set({});
      channelPlugins.set([]);
      pluginChannelConfigError.set("");
      for (const kind of Object.keys(EMPTY_CHANNELS) as (keyof typeof EMPTY_CHANNELS)[]) {
        Object.assign((state as any)[kind], EMPTY_CHANNELS[kind]());
      }
      consoleEnvManaged.set({});
      consoleSecretFields.set({});
      consoleSecretDirty.set(new Set());
      consoleConfigPath.set("");
      consoleConfigValues.set({});
      consoleFieldStates.set({});
      consoleEndpoints.set([]);
      consoleRelayStatus.set(normalizeRelayStatus(null));
      consolePairingStatus.set(normalizePairingStatus(null));
      authProfiles.set([]);
      clearLoadedConsoleSnapshots();
    });
  }

  function resetSystemSettingsState() {
    batch(() => {
      systemLoading.set(false);
      systemSaving.set(false);
      systemSettingsLoaded.set(false);
      systemConfigValues.set({});
      systemFieldStates.set({});
    });
  }

  let channelPluginsSeq = 0;
  async function loadChannelPlugins() {
    if (!untracked(selectedEndpointIsConsole)) return;
    const seq = ++channelPluginsSeq;
    const target = currentRef();
    try {
      const payload: any = await endpointApiFetch(target, "/settings/plugins");
      if (seq !== channelPluginsSeq || target !== currentRef()) return;
      const all: PluginItem[] = Array.isArray(payload?.items) ? payload.items : [];
      channelPlugins.set(all.filter((item) => Boolean(item?.channel?.id)));
    } catch {
      if (seq === channelPluginsSeq && target === currentRef()) {
        channelPlugins.set([]);
      }
    }
  }

  async function savePluginChannelConfig(pluginName: string, payload: PluginConfigSavePayload): Promise<boolean> {
    const target = currentRef();
    pluginChannelConfigError.set("");
    try {
      const res: any = await endpointApiFetch(target, "/settings/plugins/config", {
        method: "POST",
        body: { name: pluginName, values: payload.values, secrets: payload.secrets },
      });
      if (target === currentRef() && Array.isArray(res?.items)) {
        channelPlugins.set((res.items as PluginItem[]).filter((item) => Boolean(item?.channel?.id)));
      }
      return true;
    } catch (err: any) {
      if (target === currentRef()) pluginChannelConfigError.set(String(err?.message || err));
      return false;
    }
  }

  async function setPluginChannelEnabled(pluginName: string, enabled: boolean): Promise<boolean> {
    if (untracked(pluginChannelWorking)) return false;
    const target = currentRef();
    batch(() => {
      pluginChannelWorking.set(true);
      pluginChannelConfigError.set("");
    });
    try {
      const res: any = await endpointApiFetch(target, "/settings/plugins/enable", {
        method: "POST",
        body: { name: pluginName, enabled },
      });
      if (target === currentRef() && Array.isArray(res?.items)) {
        channelPlugins.set((res.items as PluginItem[]).filter((item) => Boolean(item?.channel?.id)));
      }
      return true;
    } catch (err: any) {
      if (target === currentRef()) pluginChannelConfigError.set(String(err?.message || err));
      return false;
    } finally {
      pluginChannelWorking.set(false);
    }
  }

  async function loadConsoleSettings() {
    if (!untracked(selectedEndpointIsConsole)) return;
    const requestSeq = ++consoleSettingsRequestSeq;
    const target = currentRef();
    consoleLoading.set(true);
    void loadChannelPlugins();
    try {
      const data: any = await endpointApiFetch(target, "/settings/console");
      if (!isCurrentConsole(requestSeq, target)) return;
      batch(() => {
        consoleConfigPath.set(str(data?.config_path));
        applyConsolePayload(data);
      });
    } catch (e: any) {
      if (isCurrentConsole(requestSeq, target)) notice.error(e?.message || t("msg_load_failed"));
    } finally {
      if (isCurrentConsole(requestSeq, target)) consoleLoading.set(false);
    }
  }

  async function refreshConsoleRelayStatus() {
    if (!untracked(selectedEndpointIsConsole)) return;
    const target = currentRef();
    try {
      const data: any = await endpointApiFetch(target, "/settings/console/relay-status");
      if (target !== currentRef()) return;
      consoleRelayStatus.set(normalizeRelayStatus(data));
    } catch {
      // Transient poll failure; next refresh or page load will try again.
    }
  }

  async function refreshConsolePairingStatus() {
    if (!untracked(selectedEndpointIsConsole)) return;
    const target = currentRef();
    try {
      const data: any = await endpointApiFetch(target, "/settings/console/pairing-status");
      if (target !== currentRef()) return;
      const prev = untracked(consolePairingStatus);
      const next = normalizePairingStatus(data);
      batch(() => {
        consolePairingStatus.set(next);
        if (prev.enabled !== next.enabled || prev.active_sessions !== next.active_sessions) {
          consoleDevicesRevision.update((v) => v + 1);
        }
      });
    } catch {
      // Transient poll failure; next refresh or page load will try again.
    }
  }

  async function rotateConsolePairingCode(): Promise<boolean> {
    if (!untracked(selectedEndpointIsConsole)) return false;
    const target = currentRef();
    try {
      const data: any = await endpointApiFetch(target, "/settings/console/pairing/rotate", { method: "POST" });
      if (target !== currentRef()) return false;
      batch(() => {
        consolePairingStatus.set(normalizePairingStatus(data));
        consoleDevicesRevision.update((v) => v + 1);
      });
      return true;
    } catch (e: any) {
      if (target === currentRef()) notice.error(e?.message || t("msg_save_failed"));
      return false;
    }
  }

  async function reconnectConsolePairing(): Promise<boolean> {
    if (!untracked(selectedEndpointIsConsole)) return false;
    const target = currentRef();
    try {
      const data: any = await endpointApiFetch(target, "/settings/console/pairing/reconnect", { method: "POST" });
      if (target !== currentRef()) return false;
      batch(() => {
        if (data && "pairing_status" in data) {
          consolePairingStatus.set(normalizePairingStatus(data.pairing_status));
        }
        if (data && "relay_status" in data) {
          consoleRelayStatus.set(normalizeRelayStatus(data.relay_status));
        }
      });
      return true;
    } catch (e: any) {
      if (target === currentRef()) notice.error(e?.message || t("msg_save_failed"));
      return false;
    }
  }

  async function loadSystemSettings() {
    const target = currentRef();
    systemLoading.set(true);
    try {
      const data: any = await endpointApiFetch(target, "/settings/system");
      if (target !== currentRef()) return;
      batch(() => {
        settingsConfigRevision.set(trimText(data?.config_revision) || untracked(settingsConfigRevision));
        systemConfigValues.set(obj(data?.config_values));
        systemFieldStates.set(obj(data?.field_states));
        systemConfigPath.set(str(data?.config_path));
        systemSettingsLoaded.set(true);
      });
    } catch (e: any) {
      if (target === currentRef()) notice.error(e?.message || t("msg_load_failed"));
    } finally {
      if (target === currentRef()) systemLoading.set(false);
    }
  }

  /* --- persona --- */

  function applyPersonaRecord(record: any) {
    batch(() => {
      loadedPersonaRecord.set(record);
      Object.assign(state.persona, record.profile);
      loadedIdentitySnapshot.set(untracked(() => buildPersonaIdentitySnapshot(state.persona)));
      soulContent.set(record.soul);
      loadedSoulSnapshot.set(record.soul);
    });
  }

  function updatePersonaSoulContent(value: string) {
    batch(() => {
      soulContent.set(String(value || ""));
      personaOk.set("");
    });
  }

  function updatePersonaField(field: string, value: string) {
    if (!Object.prototype.hasOwnProperty.call(state.persona, field)) return;
    state.persona[field] = String(value ?? "");
  }

  function setPersonaProfileImageObjectURL(nextURL: string) {
    if (personaProfileImageObjectURL && personaProfileImageObjectURL.startsWith("blob:")) {
      try {
        URL.revokeObjectURL(personaProfileImageObjectURL);
      } catch (error) {
        console.warn("settings: revoke profile image url", (error as Error)?.message);
      }
    }
    personaProfileImageObjectURL = nextURL || "";
    personaProfileImageURL.set(personaProfileImageObjectURL);
  }

  function resetPersonaSettingsState() {
    batch(() => {
      Object.assign(state.persona, buildEmptyPersonaIdentityState());
      soulContent.set("");
      loadedPersonaRecord.set(null);
      loadedIdentitySnapshot.set(untracked(() => buildPersonaIdentitySnapshot(state.persona)));
      loadedSoulSnapshot.set("");
      personaSettingsLoaded.set(false);
      setPersonaProfileImageObjectURL("");
    });
  }

  const personaFetch = (endpointRef: string) => (pathname: string, options?: any) =>
    runtimeApiFetchForEndpoint(endpointRef, pathname, options);

  async function loadPersonaProfileImage(endpointRef: string, requestSeq = personaSettingsRequestSeq) {
    try {
      const blob = (await runtimeApiDownloadForEndpoint(endpointRef, PERSONA_PROFILE_IMAGE_ENDPOINT)) as Blob;
      const nextURL = URL.createObjectURL(blob);
      if (!isCurrentPersona(requestSeq, endpointRef)) {
        URL.revokeObjectURL(nextURL);
        return;
      }
      setPersonaProfileImageObjectURL(nextURL);
    } catch (e: any) {
      if (!isCurrentPersona(requestSeq, endpointRef)) return;
      if (e?.status === 404) {
        setPersonaProfileImageObjectURL("");
        return;
      }
      throw e;
    }
  }

  async function loadPersonaSettings(endpointRef = currentRef()) {
    const requestSeq = ++personaSettingsRequestSeq;
    const target = trimText(endpointRef) || LOCAL_CONSOLE_ENDPOINT_REF;
    batch(() => {
      personaLoading.set(true);
      personaErr.set("");
      personaOk.set("");
    });
    try {
      const record = await loadPersonaRecord(personaFetch(target));
      if (!isCurrentPersona(requestSeq, target)) return;
      applyPersonaRecord(record);
      await loadPersonaProfileImage(target, requestSeq);
      if (!isCurrentPersona(requestSeq, target)) return;
      personaSettingsLoaded.set(true);
    } catch (e: any) {
      if (!isCurrentPersona(requestSeq, target)) return;
      personaErr.set(e?.message || t("msg_load_failed"));
      notice.error(untracked(personaErr));
    } finally {
      if (isCurrentPersona(requestSeq, target)) personaLoading.set(false);
    }
  }

  async function savePersona({ notify = true } = {}) {
    if (untracked(personaSaveDisabled)) return false;
    batch(() => {
      personaSaving.set(true);
      personaSavingTarget.set("persona");
      personaErr.set("");
      personaOk.set("");
    });
    const target = currentRef();
    let setupReadinessDirty = false;
    try {
      const identityDirty = untracked(personaIdentityDirty);
      const soulDirty = untracked(personaSoulDirty);
      if (identityDirty || soulDirty) {
        const saved = await savePersonaRecord(personaFetch(target), untracked(loadedPersonaRecord), {
          profile: identityDirty ? untracked(() => ({ ...state.persona })) : undefined,
          soul: soulDirty ? untracked(soulContent) : undefined,
        });
        if (target !== currentRef()) return false;
        applyPersonaRecord(saved);
        if (identityDirty) dispatchPersonaIdentityUpdated();
        setupReadinessDirty = true;
      }
      if (setupReadinessDirty) invalidateConsoleSetupReadiness();
      personaOk.set(t("msg_save_success"));
      noteSavedApplyMode(null);
      if (notify) notice.success(untracked(personaOk));
      return true;
    } catch (e: any) {
      personaErr.set(e?.message || t("msg_save_failed"));
      notice.error(untracked(personaErr));
      return false;
    } finally {
      batch(() => {
        personaSaving.set(false);
        personaSavingTarget.set("");
      });
    }
  }

  /** Uploads the profile image: `upload(endpointRef)` sends the bytes (the image field owns them). */
  async function savePersonaProfileImage(upload: (endpointRef: string) => Promise<void>) {
    batch(() => {
      personaProfileImageBusy.set(true);
      personaErr.set("");
      personaOk.set("");
    });
    const target = currentRef();
    try {
      await upload(target);
      if (target !== currentRef()) return;
      await loadPersonaProfileImage(target);
      dispatchPersonaProfileImageUpdated();
      personaOk.set(t("msg_save_success"));
      notice.success(untracked(personaOk));
    } catch (e: any) {
      personaErr.set(e?.message || t("msg_save_failed"));
      notice.error(untracked(personaErr));
    } finally {
      personaProfileImageBusy.set(false);
    }
  }

  async function deletePersonaProfileImage() {
    batch(() => {
      personaProfileImageBusy.set(true);
      personaErr.set("");
      personaOk.set("");
    });
    const target = currentRef();
    try {
      await runtimeApiFetchForEndpoint(target, PERSONA_PROFILE_IMAGE_ENDPOINT, { method: "DELETE" });
      if (target !== currentRef()) return;
      setPersonaProfileImageObjectURL("");
      dispatchPersonaProfileImageUpdated();
      personaOk.set(t("msg_delete_success"));
      notice.success(untracked(personaOk));
    } catch (e: any) {
      personaErr.set(e?.message || t("msg_delete_failed"));
      notice.error(untracked(personaErr));
    } finally {
      personaProfileImageBusy.set(false);
    }
  }

  /* --- console: edits and saves --- */

  function updateChannelField(kind: ChannelKind, field: string, value: unknown) {
    const draft = channelState(kind);
    const key = String(field || "").trim();
    if (!draft || !key || !Object.prototype.hasOwnProperty.call(draft, key)) return;
    batch(() => {
      if (kind === "guard") {
        draft[key] = typeof untracked(() => draft[key]) === "boolean" ? !!value : String(value || "");
      } else {
        draft[key] = String(value || "");
      }
      if (kind !== "mixin" && kind !== "guard") markConsoleSecretDirty(kind, key);
    });
  }
  function updateGroupTrigger(kind: ChannelKind, value: string) {
    updateChannelField(kind, "group_trigger_mode", value || "talkative");
  }

  function setManagedRuntimeEnabled(id: string, value: boolean) {
    if (isPluginChannelId(id)) {
      pluginManagedRuntimes.update((prev) => ({ ...prev, [id]: !!value }));
      return;
    }
    if (!Object.prototype.hasOwnProperty.call(state.managedRuntimes, id)) return;
    state.managedRuntimes[id] = !!value;
  }

  function enabledManagedRuntimes() {
    const builtIn = MANAGED_RUNTIME_ITEMS.filter((item) => state.managedRuntimes[item.id]).map((item) => item.id);
    const plugins = Object.keys(pluginManagedRuntimes())
      .filter((id) => isPluginChannelId(id) && pluginManagedRuntimes()[id])
      .sort();
    return [...builtIn, ...plugins];
  }

  function buildConsoleSavePayload(target = "all") {
    const env = untracked(consoleEnvManaged);
    const envOf = (kind: string) => obj(env?.[kind]);
    const secret = (kind: string, field: string) =>
      pickedReference(consoleFieldRawValue(envOf(kind), field), channelState(kind)?.[field]) ||
      includeConsoleSecretValue(kind, field, channelState(kind)?.[field]);
    const managed_runtimes = enabledManagedRuntimes();
    const telegram: Record<string, any> = {
      allowed_chat_ids: parseConfigListText(state.telegram.allowed_chat_ids_text),
      group_trigger_mode: normalizeConsoleGroupTriggerMode(state.telegram.group_trigger_mode),
    };
    telegram.bot_token = secret("telegram", "bot_token");
    const slack: Record<string, any> = {
      allowed_team_ids: parseConfigListText(state.slack.allowed_team_ids_text),
      allowed_channel_ids: parseConfigListText(state.slack.allowed_channel_ids_text),
      group_trigger_mode: normalizeConsoleGroupTriggerMode(state.slack.group_trigger_mode),
    };
    slack.bot_token = secret("slack", "bot_token");
    slack.app_token = secret("slack", "app_token");
    const line: Record<string, any> = {
      allowed_group_ids: parseConfigListText(state.line.allowed_group_ids_text),
      group_trigger_mode: normalizeConsoleGroupTriggerMode(state.line.group_trigger_mode),
    };
    line.channel_access_token = secret("line", "channel_access_token");
    line.channel_secret = secret("line", "channel_secret");
    const lark: Record<string, any> = {
      app_id: consoleFieldRawValue(envOf("lark"), "app_id") || trimText(state.lark.app_id),
      allowed_chat_ids: parseConfigListText(state.lark.allowed_chat_ids_text),
      group_trigger_mode: normalizeConsoleGroupTriggerMode(state.lark.group_trigger_mode),
    };
    lark.app_secret = secret("lark", "app_secret");
    const mixin = {
      keystore_file: consoleFieldRawValue(envOf("mixin"), "keystore_file") || trimText(state.mixin.keystore_file),
      allowed_conversation_ids: parseConfigListText(state.mixin.allowed_conversation_ids_text),
    };
    const whatsapp: Record<string, any> = {};
    whatsapp.api_token = secret("whatsapp", "api_token");
    const bluesky: Record<string, any> = {
      service_url: trimText(state.bluesky.service_url),
      identifier: trimText(state.bluesky.identifier),
    };
    bluesky.app_password = secret("bluesky", "app_password");
    const guard = {
      enabled: !!state.guard.enabled,
      network: {
        url_fetch: {
          allowed_url_prefixes: parseConfigListText(state.guard.url_fetch_allowed_url_prefixes_text),
          deny_private_ips: !!state.guard.deny_private_ips,
          follow_redirects: !!state.guard.follow_redirects,
          allow_proxy: !!state.guard.allow_proxy,
        },
      },
      redaction: { enabled: !!state.guard.redaction_enabled },
      approvals: { enabled: !!state.guard.approvals_enabled },
    };
    const all: Record<string, any> = { managed_runtimes, telegram, slack, line, lark, mixin, whatsapp, bluesky, guard };
    if (target === "runtimes") return { managed_runtimes };
    if (target in all) return { [target]: all[target] };
    return all;
  }

  async function saveConsoleSettings(
    target: string | string[] = "all",
    { notify = true, configUpdate = null as ConfigUpdate | null } = {},
  ) {
    const known = ["runtimes", "telegram", "slack", "line", "lark", "mixin", "whatsapp", "bluesky", "guard"];
    const requested = Array.isArray(target) ? target.map(String) : [String(target)];
    const targets = requested.includes("all") ? ["all"] : requested.filter((item) => known.includes(item));
    if (!untracked(selectedEndpointIsConsole) || targets.length === 0) return false;
    if (targets[0] === "all" && (untracked(consoleLoading) || untracked(consoleSaving) || !untracked(consoleDirty))) return false;
    if (targets[0] !== "all" && targets.some((item) => untracked(() => consoleTargetSaveDisabled(item)))) return false;
    batch(() => {
      consoleSaving.set(true);
      consoleSavingTarget.set(configUpdate || targets.length > 1 ? "multiple" : targets[0]);
    });
    const requestSeq = ++consoleSettingsRequestSeq;
    const ref = currentRef();
    try {
      // The endpoint takes one key per target, so several targets go out in a single request.
      const body: Record<string, any> = { config_revision: untracked(settingsConfigRevision) };
      untracked(() => {
        for (const item of targets) Object.assign(body, buildConsoleSavePayload(item));
      });
      if (configUpdate) Object.assign(body, configUpdate);
      const payload: any = await endpointApiFetch(ref, "/settings/console", { method: "PUT", body });
      if (!isCurrentConsole(requestSeq, ref)) return false;
      batch(() => {
        if (typeof payload?.config_path === "string") consoleConfigPath.set(payload.config_path);
        applyConsolePayload(payload, { savedScopes: targets[0] === "all" ? known : targets });
      });
      noteSavedApplyMode(payload);
      if (notify) notice.success(settingsSavedMessage(payload));
      return true;
    } catch (e: any) {
      if (isCurrentConsole(requestSeq, ref)) notice.error(e?.message || t("msg_save_failed"));
      return false;
    } finally {
      if (isCurrentConsole(requestSeq, ref)) {
        batch(() => {
          consoleSaving.set(false);
          consoleSavingTarget.set("");
        });
      }
    }
  }

  // WeChat and X login write config on the server. Reload it, keeping unsaved drafts.
  async function reloadConsoleSettingsAfterLogin() {
    const target = currentRef();
    try {
      const data = await endpointApiFetch(target, "/settings/console");
      if (currentRef() !== target) return;
      applyConsolePayload(data, { savedScopes: [] });
    } catch (e: any) {
      notice.error(e?.message || t("msg_load_failed"));
    }
  }

  async function saveConsoleCollection(target: string, values: unknown, onComplete?: (error?: string) => void, { notify = true } = {}) {
    if (untracked(consoleSaving)) return;
    const ref = currentRef();
    batch(() => {
      consoleSaving.set(true);
      consoleSavingTarget.set(target);
    });
    try {
      const payload: any = await endpointApiFetch(ref, "/settings/console", {
        method: "PUT",
        body: { config_revision: untracked(settingsConfigRevision), [target]: values },
      });
      if (ref !== currentRef()) return;
      applyConsolePayload(payload, { savedScopes: [] });
      onComplete?.();
      if (target === "endpoints") await loadEndpoints().catch((error: Error) => console.warn("settings: endpoints", error?.message));
      if (notify) notice.success(settingsSavedMessage(payload));
    } catch (e: any) {
      if (ref !== currentRef()) return;
      if (target === "endpoints") {
        if (onComplete) {
          onComplete(e?.message || t("msg_save_failed"));
          return;
        }
        batch(() => {
          consoleEndpointErrorTitle.set(t(e?.status === 502 ? "settings_endpoint_test_failed" : "msg_save_failed"));
          consoleEndpointError.set(`${t("settings_endpoints_not_saved")}\n\n${e?.message || t("msg_save_failed")}`);
        });
        await openReentrantDialog(consoleEndpointErrorOpen);
        return;
      }
      if (e?.status === 409) await loadConsoleSettings();
      notice.error(e?.message || t("msg_save_failed"));
    } finally {
      batch(() => {
        consoleSaving.set(false);
        consoleSavingTarget.set("");
      });
    }
  }

  /* --- agent saves --- */

  async function saveLLMProfile(profileKey: string, draft: any = null, { notify = true } = {}) {
    const storedProfile = untracked(() => state.llm.profiles.find((item) => item._key === profileKey)) || null;
    const profile = draft || storedProfile;
    if (!storedProfile || !profile || untracked(agentLoading) || untracked(agentSaving) || untracked(agentSettingsReadOnly)) return false;
    const validationError = untracked(() => profileValidationError(profile));
    if (validationError) {
      notice.error(validationError);
      return false;
    }
    if (untracked(() => profileSaveDisabled(profile))) return false;
    const originalName = untracked(() => trimText(profile._savedName));
    const nextName = untracked(() => trimText(profile.name));
    batch(() => {
      agentSaving.set(true);
      agentSavingTarget.set(`profile:${profileKey}`);
    });
    const target = currentRef();
    try {
      const body = untracked(() => ({
        config_revision: settingsConfigRevision(),
        llm: { profile: { original_name: originalName, ...buildProfilePayload(profile) } },
      }));
      const payload: any = await endpointApiFetch(target, "/settings/agent", { method: "PUT", body });
      if (target !== currentRef()) return false;
      batch(() => {
        if (profile !== storedProfile) {
          Object.assign(storedProfile, profile);
          storedProfile._secretDirty = new Set(untracked(() => profile._secretDirty) || []);
        }
        if (typeof payload?.config_path === "string") llmConfigPath.set(payload.config_path);
        settingsConfigRevision.set(trimText(payload?.config_revision) || untracked(settingsConfigRevision));
        storedProfile._envManaged = obj(payload?.env_managed?.llm_profiles?.[nextName]);
        storedProfile._secretFields = obj(payload?.secret_fields?.llm_profiles?.[nextName]);
        storedProfile.api_key = "";
        storedProfile.bedrock_aws_key = "";
        storedProfile.bedrock_aws_secret = "";
        storedProfile.bedrock_aws_session_token = "";
        storedProfile.cloudflare_api_token = "";
        storedProfile._secretDirty = new Set();
        // Saved: a duplicate is an ordinary profile now, with its own secrets.
        storedProfile._copySecretFrom = "";
        // Saved: what the form kept per provider came from the draft before it.
        providerDrafts.delete(profileKey);
        if (payload?.llm_last_models && typeof payload.llm_last_models === "object") llmLastModels.set(obj(payload.llm_last_models));
        if (payload?.llm_last_api_bases && typeof payload.llm_last_api_bases === "object") llmLastAPIBases.set(obj(payload.llm_last_api_bases));
        storedProfile._savedName = nextName;
        storedProfile._savedSnapshot = JSON.stringify(untracked(() => serializeLLMProfile(storedProfile)));
        if (originalName && originalName !== nextName) {
          state.llm.fallback_profiles = untracked(() => state.llm.fallback_profiles).map((item) =>
            trimText(item).toLowerCase() === originalName.toLowerCase() ? nextName : item,
          );
          updateLoadedFallbackProfile(originalName, nextName);
        }
      });
      if (target === LOCAL_CONSOLE_ENDPOINT_REF) invalidateConsoleSetupReadiness();
      await loadEndpoints();
      noteSavedApplyMode(payload);
      if (notify) notice.success(settingsSavedMessage(payload));
      return true;
    } catch (e) {
      notice.error(agentSettingsErrorMessage(e, target, "msg_save_failed"));
      return false;
    } finally {
      batch(() => {
        agentSaving.set(false);
        agentSavingTarget.set("");
      });
    }
  }

  async function saveAgentSettings(target = "all", { notify = true } = {}) {
    const normalizedTarget = ["all", "llm", "tools", "name_set", "mcp"].includes(String(target)) ? String(target) : "all";
    if (untracked(agentSettingsReadOnly)) return false;
    if ((normalizedTarget === "llm" || normalizedTarget === "all") && untracked(agentValidationError) !== "") {
      agentValidationVisible.set(true);
      return false;
    }
    if (normalizedTarget === "llm" && untracked(llmSaveDisabled)) return false;
    if (normalizedTarget === "tools" && untracked(toolsSaveDisabled)) return false;
    if (normalizedTarget === "mcp" && untracked(mcpSaveDisabled)) return false;
    if (normalizedTarget === "all" && untracked(agentLoading)) return false;
    batch(() => {
      agentSaving.set(true);
      agentSavingTarget.set(normalizedTarget);
      agentValidationVisible.set(false);
    });
    const ref = currentRef();
    try {
      const body = untracked(() => ({ config_revision: settingsConfigRevision(), ...buildSavePayload(normalizedTarget) }));
      const payload: any = await endpointApiFetch(ref, "/settings/agent", { method: "PUT", body });
      if (ref !== currentRef()) return false;
      if (typeof payload?.config_path === "string") llmConfigPath.set(payload.config_path);
      settingsConfigRevision.set(trimText(payload?.config_revision) || untracked(settingsConfigRevision));
      if (normalizedTarget === "llm" || normalizedTarget === "all") {
        if (ref === LOCAL_CONSOLE_ENDPOINT_REF) invalidateConsoleSetupReadiness();
        untracked(() => {
          const preservedProfiles = state.llm.profiles;
          const preservedTools = { ...state.tools };
          const preservedNameSet = agentNameSet();
          const preservedAvatarNameSet = avatarNameSet();
          const restoreRoleSets = roleSets.capture();
          const previousToolsSnapshot = loadedToolsSnapshot();
          const previousNameSetSnapshot = loadedNameSetSnapshot();
          batch(() => {
            applyPayload(payload, { snapshotScope: normalizedTarget === "llm" ? "llm" : "all" });
            state.llm.profiles = preservedProfiles;
            if (normalizedTarget === "llm") {
              Object.assign(state.tools, preservedTools);
              agentNameSet.set(preservedNameSet);
              avatarNameSet.set(preservedAvatarNameSet);
              restoreRoleSets();
              loadedToolsSnapshot.set(previousToolsSnapshot);
              loadedNameSetSnapshot.set(previousNameSetSnapshot);
            }
          });
        });
        await loadEndpoints();
      } else if (normalizedTarget === "tools") {
        loadedToolsSnapshot.set(untracked(buildToolsSnapshot));
      } else if (normalizedTarget === "name_set") {
        batch(() => {
          // The runtime's own list: a new set and its roles now have their ids.
          roleSets.applySaved(payload, savedRoleSetKeys);
          loadedNameSetSnapshot.set(untracked(buildNameSetSnapshot));
        });
      } else if (normalizedTarget === "mcp") {
        batch(() => {
          applyMCPPayload(payload?.mcp);
          loadedMCPSnapshot.set(untracked(buildMCPSnapshot));
        });
      }
      noteSavedApplyMode(payload);
      if (notify) notice.success(t("msg_save_success"));
      return true;
    } catch (e) {
      notice.error(agentSettingsErrorMessage(e, ref, "msg_save_failed"));
      return false;
    } finally {
      batch(() => {
        agentSaving.set(false);
        agentSavingTarget.set("");
      });
    }
  }

  function syncDefaultLLMAdvancedState(values: Record<string, any>) {
    const text = (path: string) => (values[path] === undefined || values[path] === null ? "" : String(values[path]));
    batch(() => {
      state.llm.context_window_tokens = text("llm.context_window_tokens");
      state.llm.supports_image_parts = text("llm.supports_image_parts");
      state.llm.cache_ttl = text("llm.cache_ttl");
      state.llm.cache_key_prefix = text("llm.cache_key_prefix");
      state.llm.request_timeout = text("llm.request_timeout");
      state.llm.temperature = text("llm.temperature");
      state.llm.reasoning_effort = text("llm.reasoning_effort");
      state.llm.reasoning_budget_tokens = text("llm.reasoning_budget_tokens");
      state.llm.tools_emulation_mode = text("llm.tools_emulation_mode") || "off";
      state.llm.headers_text = JSON.stringify(values["llm.headers"] && typeof values["llm.headers"] === "object" ? values["llm.headers"] : {}, null, 2);
    });
  }

  async function saveConfigSettings(scope: string, update: Record<string, any>, { notify = true } = {}) {
    const endpoint = scope === "agent" ? "/settings/agent" : scope === "console" ? "/settings/console" : "/settings/system";
    const ref = currentRef();
    batch(() => {
      if (scope === "agent") {
        agentSaving.set(true);
        agentSavingTarget.set("config");
      } else if (scope === "console") {
        consoleSaving.set(true);
        consoleSavingTarget.set("config");
      } else {
        systemSaving.set(true);
      }
    });
    try {
      const payload: any = await endpointApiFetch(ref, endpoint, {
        method: "PUT",
        body: { config_revision: untracked(settingsConfigRevision), ...update },
      });
      if (ref !== currentRef()) return false;
      const values = { ...obj(payload?.config_values) };
      const fieldStates = obj(payload?.field_states);
      batch(() => {
        settingsConfigRevision.set(trimText(payload?.config_revision) || untracked(settingsConfigRevision));
        if (scope === "agent") {
          values["llm.supports_image_parts"] = payload?.llm?.supports_image_parts ?? "";
          agentConfigValues.set(values);
          agentFieldStates.set(fieldStates);
          syncDefaultLLMAdvancedState(values);
        } else if (scope === "console") {
          consoleConfigValues.set(values);
          noteAwayRecapConsoleConfigValues(values);
          consoleFieldStates.set(fieldStates);
          if (payload && "relay_status" in payload) {
            consoleRelayStatus.set(normalizeRelayStatus(payload.relay_status));
          }
          let refreshDevices = Boolean(update.new_password !== undefined || update.clear_password);
          if (payload && "pairing_status" in payload) {
            const prevPairing = untracked(consolePairingStatus);
            const nextPairing = normalizePairingStatus(payload.pairing_status);
            consolePairingStatus.set(nextPairing);
            if (prevPairing.enabled !== nextPairing.enabled || prevPairing.active_sessions !== nextPairing.active_sessions) {
              refreshDevices = true;
            }
          }
          if (refreshDevices) {
            consoleDevicesRevision.update((v) => v + 1);
          }
        } else {
          systemConfigValues.set(values);
          systemFieldStates.set(fieldStates);
        }
      });
      noteSavedApplyMode(payload);
      if (notify) notice.success(settingsSavedMessage(payload));
      return true;
    } catch (e: any) {
      if (e?.status === 409 && ref === currentRef()) {
        if (scope === "agent") await loadAgentSettings(ref);
        else if (scope === "console") await loadConsoleSettings();
        else await loadSystemSettings();
      }
      notice.error(e?.message || t("msg_save_failed"));
      return false;
    } finally {
      batch(() => {
        if (scope === "agent") {
          agentSaving.set(false);
          agentSavingTarget.set("");
        } else if (scope === "console") {
          consoleSaving.set(false);
          consoleSavingTarget.set("");
        } else {
          systemSaving.set(false);
        }
      });
    }
  }

  /* --- loading a section, and dropping drafts --- */

  function ensureSettingsSectionData(sectionID: string) {
    untracked(() => {
      // General's Setup row opens the agent's setup, where its settings can be changed.
      if (["agent", "tools", "mcp", "general"].includes(sectionID)) {
        if (sectionID === "tools" && selectedEndpointIsConsole()) void loadChannelPlugins();
        if (!agentSettingsLoaded() && !agentLoading()) {
          void loadAgentSettings(settingsEndpointRef());
          return;
        }
        ensureLoadedAgentSnapshotsForSection(sectionID);
        return;
      }
      if (sectionID === "persona") {
        if (!personaSettingsLoaded() && !personaLoading()) void loadPersonaSettings(settingsEndpointRef());
        // The roles' profile picker lists the coding agents the machine has.
        void loadRoleCoders(settingsEndpointRef());
        // The subagent name set on the same page is an agent setting.
        if (!agentSettingsLoaded() && !agentLoading()) void loadAgentSettings(settingsEndpointRef());
        else ensureLoadedAgentSnapshotsForSection(sectionID);
        return;
      }
      if (["channels", "runtimes", "security", "automation", "console"].includes(sectionID)) {
        if (selectedEndpointIsConsole()) {
          if (!consoleSettingsLoaded() && !consoleLoading()) void loadConsoleSettings();
          else if (sectionID === "channels") void loadChannelPlugins();
        }
        return;
      }
      if (sectionID === "system") {
        if (selectedEndpointIsConsole() && !systemSettingsLoaded() && !systemLoading()) void loadSystemSettings();
      }
    });
  }

  function discardSettingsDrafts() {
    agentSettingsRequestSeq += 1;
    personaSettingsRequestSeq += 1;
    batch(() => {
      agentLoading.set(false);
      resetAgentSettingsState();
      resetRoleCoders();
      personaLoading.set(false);
      resetPersonaSettingsState();
      personaErr.set("");
      personaOk.set("");
      resetConsoleSettingsState();
      consoleEndpointErrorOpen.set(false);
      resetSystemSettingsState();
      apiBasePickerOpen.set(false);
      modelPickerOpen.set(false);
      modelPickerTargetProfileKey.set("");
      modelPickerError.set("");
      modelPickerItems.set([]);
      testConnectionOpen.set(false);
      testConnectionError.set("");
      testConnectionBenchmarks.set([]);
      testConnectionTargetProfileKey.set("");
      testConnectionMeta.provider = "";
      testConnectionMeta.evaluateOnly = false;
      testConnectionMeta.benchmarkIds = [];
      testConnectionMeta.apiBase = "";
      testConnectionMeta.model = "";
      addProfileKey.set("");
      openProfileKey.set("");
      closeDeleteProfileDialog();
      codexAuth.dialogOpen.set(false);
      xaiAuth.dialogOpen.set(false);
    });
  }

  /* --- watchers --- */

  // Leaving a section closes its panes and forgets a failed save.
  effect(() => {
    selectedSection()?.id;
    untracked(() =>
      batch(() => {
        openChannel.set("");
        openProfileKey.set("");
        sectionSaveFailed.set("");
      }),
    );
  });

  // A plugin channel whose plugin is gone or turned off has no entry, so a pane open on it shuts.
  effect(() => {
    const id = openChannel();
    if (isPluginChannelId(id) && !openPluginChannel()) untracked(() => openChannel.set(""));
  });

  // Another endpoint: its own settings, from scratch.
  let previousEndpointRef: string | undefined;
  effect(() => {
    const next = trimText(endpointState.selectedRef);
    untracked(() => {
      if (previousEndpointRef !== undefined && previousEndpointRef !== next) {
        codexAuth.resetEndpointState();
        xaiAuth.resetEndpointState();
        discardSettingsDrafts();
        ensureSettingsSectionData(selectedSectionID());
      }
      previousEndpointRef = next;
    });
  });

  effect(() => {
    if (!deleteProfileDialogOpen()) untracked(() => deleteProfileTargetKey.set(""));
  });

  // The sign-in cards load their status when a provider that needs one is chosen.
  let codexCardShown = false;
  effect(() => {
    const visible = showCodexAuthCard();
    untracked(() => {
      if (visible) void codexAuth.loadStatus();
      else if (codexCardShown) codexAuth.resetEndpointState();
      codexCardShown = visible;
    });
  });
  let xaiCardShown = false;
  effect(() => {
    const visible = showXAIAuthCard();
    untracked(() => {
      if (visible) void xaiAuth.loadStatus();
      else if (xaiCardShown) xaiAuth.resetFlow();
      xaiCardShown = visible;
    });
  });

  function dispose() {
    disposed = true;
    codexAuth.dispose();
    xaiAuth.dispose();
    discardSettingsDrafts();
    setPersonaProfileImageObjectURL("");
  }

  return {
    state,
    loggingOut,
    // where the config the page edits is kept: agent.db, or the file --config names
    configPath: computed(() => systemConfigPath() || consoleConfigPath() || llmConfigPath()),
    // endpoint
    settingsEndpointRef,
    consoleRuntimeEndpoints,
    secretRevealLocal,
    selectedEndpointIsConsole,
    consoleEndpointRef,
    canBrowsePaths,
    // sections
    selectedSectionID,
    settingsSections,
    selectedSection,
    activeSaveKind,
    ensureSettingsSectionData,
    discardSettingsDrafts,
    // save bar
    saveRegistry,
    paneSaves,
    sectionSaveUnits,
    sectionSaving,
    sectionSaveFailed,
    sectionSaveBusy,
    saveBarVisible,
    saveSection,
    discardSection,
    restartState,
    restartProcess,
    // agent
    agentLoading,
    agentSaving,
    agentSavingTarget,
    agentSettingsReadOnly,
    agentSettingsUnsupported,
    agentSettingsError,
    agentSettingsLoaded,
    agentSettingsReadOnlyMessage,
    agentFormDisabledReason,
    agentValidationVisible,
    agentValidationError,
    agentConfigValues,
    agentFieldStates,
    llmEnvManaged,
    llmSecretFields,
    llmDirty,
    toolsDirty,
    mcpDirty,
    loadAgentSettings,
    saveAgentSettings,
    saveConfigSettings,
    saveMCPServers,
    mcpValidationError,
    llmRevealPrefix(profile?: any) {
      if (!secretRevealLocal()) return "";
      if (!profile || profile === state.llm) return "llm";
      const name = trimText(profile._savedName);
      return name ? `llm.profiles.${name}` : "";
    },
    providerItems,
    defaultLLMProviderItems,
    reasoningEffortItems,
    toolsEmulationItems,
    groupTriggerItems,
    apiBasePickerItems,
    profileOptions,
    roleProfileItems,
    routeProfileOptions,
    updateDefaultLLMField,
    updateProfileField,
    llmProfileEnvManaged,
    llmProfileSecretFields,
    profileSummary,
    profileLogo,
    profileProviderChoice,
    profileDirty,
    profileIsInUse,
    profileSaveDisabled,
    profileModelLookupCredentialsReady,
    profileUsesCodexProvider,
    profileCodexAuthDisabled,
    profileUsesXAIProvider,
    defaultCodexAuthDisabled,
    openProfileKey,
    openedProfile,
    openProfilePane,
    closeProfilePane,
    addProfileDraft,
    addProfileOpen,
    addProfileError,
    addProfileSaving,
    addProfileSaveDisabled,
    openAddProfileDialog,
    duplicateProfile,
    duplicateProfileDisabled,
    cancelAddProfile,
    createProfile,
    saveLLMProfile,
    deleteProfileDialogOpen,
    deleteProfileDialogText,
    confirmRemoveLLMProfile,
    closeDeleteProfileDialog,
    deleteLLMProfile,
    addFallbackProfile,
    updateFallbackProfile,
    removeFallbackProfile,
    moveFallbackProfile,
    llmActionMenuItems,
    testConnectionDisabled,
    testConnectionDisabledForProfile,
    openTestConnection,
    runConnectionTest,
    testConnectionOpen,
    testConnectionLoading,
    testConnectionError,
    testConnectionBenchmarks,
    testConnectionMeta,
    apiBasePickerOpen,
    openAPIBasePicker,
    applyAPIBaseOption,
    modelPickerOpen,
    modelPickerLoading,
    modelPickerError,
    modelPickerItems,
    modelPickerSelectedValue,
    openModelPicker,
    modelFill,
    providerChanged,
    applyModelOption,
    codexAuth,
    xaiAuth,
    // advanced dialog
    advancedSettingsOpen,
    advancedSettingsTitle,
    advancedSettingsScope,
    advancedSettingsGroups,
    advancedSettingsDirty,
    advancedSettingsValues,
    advancedSettingsFieldStates,
    advancedSettingsLoading,
    advancedSettingsSaving,
    advancedSettingsSaveDisabled,
    openConfigAdvancedSettings,
    openDefaultLLMAdvancedSettings,
    openToolAdvancedSettings,
    openChannelAdvancedSettings,
    closeAdvancedSettings,
    saveAdvancedConfigSettings,
    registerAdvancedPanelSave,
    saveAdvancedSettings,
    // tools
    toolChannels,
    toolSchemaPreview,
    previewToolSchema,
    previewChannelToolSchema,
    previewConsoleToolSchema,
    setToolEnabled,
    agentNameSet,
    agentNameSetSupported,
    setAgentNameSet,
    avatarNameSet,
    avatarNameSetSupported,
    setAvatarNameSet,
    roleSets,
    agentHelperSet,
    avatarHelperSet,
    setAgentHelperSet,
    setAvatarHelperSet,
    removeRoleSet,
    // console
    consoleLoading,
    consoleSaving,
    consoleSavingTarget,
    consoleConfigValues,
    consoleFieldStates,
    consoleEndpoints,
    consoleRelayStatus,
    consolePairingStatus,
    consoleDevicesRevision,
    consoleSettingsLoaded,
    consoleEndpointErrorOpen,
    consoleEndpointError,
    consoleEndpointErrorTitle,
    authProfiles,
    securityConfigGroups,
    consolePasswordConfigured,
    consoleDirtyOf,
    loadConsoleSettings,
    refreshConsoleRelayStatus,
    refreshConsolePairingStatus,
    rotateConsolePairingCode,
    reconnectConsolePairing,
    saveConsoleSettings,
    saveConsoleCollection,
    reloadConsoleSettingsAfterLogin,
    updateChannelField,
    updateGroupTrigger,
    setManagedRuntimeEnabled,
    consoleFieldEnvManaged,
    consoleFieldManagedHeadline,
    consoleSecretField,
    consoleSecretEditable,
    consoleSecretRevealPath,
    channelTiles,
    channelGroups,
    channelTriggerHiddenPaths,
    channelManagedItem,
    isManagedRuntimeEnabled,
    channelActionMenuItems,
    openChannel,
    openChannelTitleKey,
    openChannelLabel,
    openPluginChannel,
    pluginChannelConfigError,
    pluginChannelWorking,
    loadChannelPlugins,
    savePluginChannelConfig,
    setPluginChannelEnabled,
    openChannelPane,
    closeChannelPane,
    // persona
    personaLoading,
    personaSaving,
    personaErr,
    personaOk,
    soulContent,
    personaProfileImageURL,
    personaProfileImageBusy,
    personaProfileImageDisabled,
    personaDirty,
    personaEditorMeta,
    updatePersonaField,
    updatePersonaSoulContent,
    savePersona,
    savePersonaProfileImage,
    deletePersonaProfileImage,
    loadPersonaSettings,
    // system
    systemLoading,
    systemSaving,
    systemConfigValues,
    systemFieldStates,
    settingsConfigRevision,
    logout,
    dispose,
  };
}

export type SettingsStore = ReturnType<typeof createSettingsStore>;
