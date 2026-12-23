// The first-run setup's data and requests (the Vue console's SetupView, its script half): how to
// address the user (saved to the Console itself), then the model, the persona and the soul, each
// saved to the route's endpoint, and where each step goes next. SetupPage.tsx draws it.
//
// A step's values are unknown until every read it needs has answered: until then, and after a read
// that failed, nothing on it can be changed or saved (`locked`).
//
// Next, in the ordinary Setup, goes past the steps that are set up already (setup-configured.ts).
// Opened again from Settings (`?reentry=`) it goes through them all, and a step opened from the last
// page's list (`?edit=overview`) is saved and left for that page. A repair goes back where it came from.
import { normalizeBenchmarkResults } from "../../lib/core/setup-benchmarks.js";
import { batch, cleanup, computed, effect, signal, untracked } from "nsh";
import type { Signal } from "nsh";
import { useXAIAuthFlow, type DeviceAuthStatus } from "../../components/settings/AuthDialogs";
import type { AdjustedImage } from "../../components/settings/ImageUploadField";
import type { SetupPickerItem } from "../../components/settings/SetupPickerDialog";
import type { ConnectionBenchmark } from "../../components/settings/SetupConnectionTestDialog";
import {
  authState,
  configureApiBase,
  currentLocale,
  endpointApiFetch,
  formatTime,
  loadEndpoints,
  runtimeApiDownloadForEndpoint,
  runtimeApiFetchForEndpoint,
  translate,
} from "../../lib/core/context.js";
import {
  CONSOLE_USER_NAME_MAX,
  consoleUserName,
  consoleUserNameSupported,
  loadConsoleUserName,
  normalizeConsoleUserName,
  saveConsoleUserName,
} from "../../lib/core/console-user.js";
import { CONSOLE_LOCAL_ENDPOINT_REF } from "../../lib/core/endpoints.js";
import { endpointPagePath, endpointRefFromRouteParam, endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import {
  isLLMFieldEnvManaged as isManagedLLMField,
  llmFieldEnvName as managedLLMFieldEnvName,
  llmFieldEnvRawValue as managedLLMFieldEnvRawValue,
  llmFieldManagedDisplayValue as managedLLMFieldDisplayValue,
  llmFieldManagedHeadline as managedLLMFieldHeadline,
  llmFieldValue as managedLLMFieldValue,
} from "../../lib/core/llm-env-managed.js";
import { dismissNotice, isNetworkErrorMessage, pushNotice, useNotice } from "../../lib/core/notices.js";
import {
  dispatchPersonaProfileImageUpdated,
  dispatchPersonaIdentityUpdated,
  loadPersonaRecord,
  PERSONA_PROFILE_IMAGE_ENDPOINT,
  savePersonaRecord,
} from "../../lib/core/persona-profile.js";
import { pickRandomPersonaSeed } from "../../lib/core/persona-seeds.js";
import { themeOf } from "../../lib/core/themes.js";
import { FONT_LEVELS } from "../../lib/core/typography.js";
import { openReentrantDialog } from "../../lib/core/reentrant-dialog.js";
import { llmSecretConfigPath } from "../../lib/core/secret-storage.js";
import {
  invalidateConsoleSetupReadiness,
  isSetupAppearanceDone,
  isSetupOverviewEditRoute,
  isSetupReentryRoute,
  isSetupResumeRoute,
  markSetupAppearanceDone,
  resolveConsoleSetupStage,
  SETUP_RESUME_QUERY,
  setupEditQuery,
  setupEntryStage,
  setupReentryFirstStage,
  setupReentryOrigin,
  setupReentryReturnPath,
  setupResumePath,
  setupStagePath,
  withoutSetupEdit,
} from "../../lib/core/setup.js";
import {
  OPENAI_COMPATIBLE_API_BASE_OPTIONS,
  normalizeSetupProviderChoice,
  resolveSetupAPIKeyHelp,
  SETUP_PROVIDER_BEDROCK,
  SETUP_PROVIDER_CLOUDFLARE,
  SETUP_PROVIDER_OPENAI_CODEX,
  SETUP_PROVIDER_OPTIONS,
  SETUP_PROVIDER_XAI_OAUTH,
  setupOpenAICodexUsesAPIKey,
  setupProviderEvaluateOnly,
  setupProviderSupportsAPIKey,
  setupProviderSupportsCustomAPIBase,
  setupProviderSupportsModelLookup,
} from "../../lib/core/setup-contract.js";
import { modelPickerItemsFromPayload } from "../../lib/core/setup-picker.js";
import { modelIDsFromPayload } from "../../lib/core/provider-models.js";
import { createProviderModelFill } from "../../components/settings/providerModelFill";
import { findSoulPreset, SOUL_PRESETS } from "../../lib/core/soul-presets.js";
import { endpointState, fontSizeState, themeState } from "../../lib/stores/index.js";
import { forgetSession } from "../../lib/logout";
import { canReopenConnectionChoice, isMobile, openExternal, reopenConnectionChoice, serverAddress } from "../../lib/platform";
import { REMOTE_SERVER_PATH } from "../login/RemoteServerPage";
import { currentPath, currentRoute, locationOf, navigate, route as shownRoute } from "../../lib/router";
import { uploadPersonaProfileImage } from "./profile-image-upload";
import {
  emptyLLMForm,
  isLLMConfigured,
  isPersonaConfigured,
  isSoulConfigured,
  LLM_FORM_FIELDS,
  llmCredentialField,
  llmFormFrom,
  llmViewComplete,
  llmViewHas,
  llmViewProvider,
  type LLMForm,
  type LLMFormField,
  type SecretFields,
} from "./setup-configured";

export type { LLMFormField } from "./setup-configured";

export const t = translate as (key: string, vars?: Record<string, unknown>) => string;

export type SetupStage = "user" | "appearance" | "llm" | "persona" | "soul" | "done";

/**
 * The steps in order. "user" (how to address the Console's user) is first on a Console whose
 * server keeps that name; a server from before it starts at the next one. "appearance" (the theme
 * and the font size, this device's own) comes before the agent's steps, so that they are read in it.
 */
const STEPS: SetupStage[] = ["appearance", "llm", "persona", "soul"];
export function setupSteps(withUser: boolean): SetupStage[] {
  return withUser ? ["user", ...STEPS] : STEPS;
}

export interface StageMeta {
  titleKey: string;
  introKey: string;
  tone: SetupStage;
  kickerKey?: string;
}

export const STAGE_META: Record<SetupStage, StageMeta> = {
  user: { titleKey: "setup_user_title", introKey: "setup_user_intro", tone: "user" },
  appearance: {
    titleKey: "setup_appearance_title",
    introKey: "setup_appearance_intro",
    tone: "appearance",
  },
  llm: { titleKey: "setup_llm_title", introKey: "setup_llm_intro", tone: "llm" },
  persona: {
    titleKey: "setup_persona_title",
    introKey: "setup_persona_intro",
    tone: "persona",
  },
  soul: { titleKey: "setup_soul_title", introKey: "setup_soul_intro", tone: "soul" },
  done: { titleKey: "setup_done_title", introKey: "setup_done_intro", tone: "done", kickerKey: "setup_stage_done" },
};

export interface PersonaForm {
  name: string;
  creature: string;
  vibe: string;
  emoji: string;
}

export function normalizeText(value: unknown) {
  return String(value || "").replace(/\r\n/g, "\n");
}

export function normalizeSoulDocument(raw: unknown) {
  const value = normalizeText(raw).trim();
  return value ? `${value}\n` : "";
}

export function buildCustomSoulDocument() {
  return normalizeSoulDocument(`# soul.md

## Core Truths

-

## Boundaries

-

## Vibe


## Continuity

`);
}

function buildDefaultPayload() {
  return {
    llm: { ...emptyLLMForm(), reasoning_effort: "", tools_emulation_mode: "" } as Record<string, unknown>,
    tools: {
      write_file: { enabled: true },
      spawn: { enabled: true },
      contacts_send: { enabled: true },
      job_manage: { enabled: true },
      plan_create: { enabled: false },
      url_fetch: { enabled: true },
      web_search: { enabled: true },
      bash: { enabled: true },
    } as Record<string, unknown>,
  };
}

function normalizePayload(data: any) {
  const base = buildDefaultPayload();
  return {
    llm: { ...base.llm, ...(data?.llm && typeof data.llm === "object" ? data.llm : {}) },
    tools: { ...base.tools, ...(data?.tools && typeof data.tools === "object" ? data.tools : {}) },
  };
}

export function normalizeStage(value: unknown): SetupStage {
  return value === "user" || value === "appearance" || value === "persona" || value === "soul" || value === "done" ? value : "llm";
}

export function resolveDoneGreetingKey(date = new Date()) {
  const hour = date.getHours();
  if (hour >= 5 && hour < 10) return "setup_done_greeting_morning";
  if (hour >= 10 && hour < 12) return "setup_done_greeting_day";
  if (hour >= 12 && hour < 19) return "setup_done_greeting_afternoon";
  return "setup_done_greeting_evening";
}

export interface SoulCard {
  id: string;
  icon: string;
  title: string;
  note: string;
  faceSrc?: unknown;
  spriteSrc?: unknown;
  spriteFrames?: number;
  spriteFrameWidth?: number;
  spriteFrameHeight?: number;
  spriteScale?: number;
  indexLabel?: string;
  stackIndex?: number;
}

const CODEX_EMPTY_STATUS: DeviceAuthStatus = {
  logged_in: false,
  access_token_present: false,
  refresh_token_present: false,
  access_token_expired: false,
  expires_at: "",
  account_id: "",
  file_mode_ok: true,
  file_mode_warning: "",
};

function errorMessage(error: unknown, fallbackKey: string) {
  return (error as Error)?.message || t(fallbackKey);
}

/** The setup's state and actions. Call once, in the page's body. */
export function useSetup() {
  const notice = useNotice();
  const setupEndpointRef = () => endpointRefFromRouteParam(currentRoute().params.endpoint_ref);
  const routeEndpointRef = () => untracked(setupEndpointRef);

  // Stored secrets can be revealed for this console's own config only.
  const setupSecretRevealPath = (field: string) =>
    setupEndpointRef() === CONSOLE_LOCAL_ENDPOINT_REF ? llmSecretConfigPath("llm", field) : "";

  const saving = signal(false);
  const err = signal("");
  // The address whose step has been read, and whether that worked. Until it is the open one the step
  // is loading; after a read that failed, what it holds is unknown, so the step is not saved (the
  // form's blanks and defaults would replace it) until a load succeeds.
  const settled = signal<{ at: string; ok: boolean } | null>(null);
  // The step is saved, but where Next goes could not be found out: pressed again, it looks again.
  const nextBlocked = signal(false);
  // The server's settings changed under the form: a save is refused until they are read again.
  const saveConflict = signal(false);
  // The picture could not be read, so it is not replaced or deleted either.
  const profileImageUnknown = signal(false);
  // The step whose last write failed: what the server has of it is not known, so it is written again
  // whatever the form reads.
  let failedWrite: SetupStage | "" = "";
  let alive = true;
  let routeSeq = 0;
  let loadSeq = 0;
  cleanup(() => {
    alive = false;
  });

  // A network failure is not about the form: it goes to the floating notice stack.
  effect(() => {
    const value = err();
    untracked(() => {
      if (isNetworkErrorMessage(value)) {
        pushNotice({ id: "setup-network", type: "error", text: value, timeout: 0 });
      } else {
        dismissNotice("setup-network");
      }
    });
  });
  cleanup(() => dismissNotice("setup-network"));

  const spriteTick = signal(0);
  const spriteTimer = setInterval(() => spriteTick.update((tick) => (tick + 1) % 240), 220);
  cleanup(() => clearInterval(spriteTimer));

  const loadedPayload = signal(buildDefaultPayload());
  const loadedConfigSource = signal("defaults");
  const configRevision = signal("");
  const llmEnvManaged = signal<Record<string, unknown>>({});
  const llmSecretFields = signal<SecretFields>({});
  // The model last set for each provider on this agent (its settings' `llm_last_models`).
  const llmLastModels = signal<Record<string, string>>({});
  // The persona as loaded: which API the runtime has, and the identity.yaml text on an old one.
  const loadedPersonaRecord = signal<any>(null);
  const loadedSoulRaw = signal<string | null>(null);
  const personaProfileImageURL = signal("");
  const personaProfileImageBusy = signal(false);
  const llmForm = signal<LLMForm>(emptyLLMForm());
  // The model form as the saved config filled it, null when nothing is saved: a step that still
  // reads so has nothing to save.
  const loadedLLMForm = signal<LLMForm | null>(null);
  const personaForm = signal<PersonaForm>({ name: "", creature: "", vibe: "", emoji: "" });
  // The name field of the first page: what is typed, saved only by Next (or Save).
  const userNameDraft = signal("");
  const soulSelectionContent = signal("");
  const soulEditorDraft = signal(buildCustomSoulDocument());
  const soulPresetId = signal("");
  const soulSelectionKind = signal<"" | "preset" | "custom">("");
  const soulEditMode = signal(false);
  const modelPickerOpen = signal(false);
  const modelPickerLoading = signal(false);
  const modelPickerError = signal("");
  const modelPickerItems = signal<SetupPickerItem[]>([]);
  const apiBasePickerOpen = signal(false);
  const testConnectionOpen = signal(false);
  const testConnectionLoading = signal(false);
  const testConnectionError = signal("");
  const testConnectionBenchmarks = signal<ConnectionBenchmark[]>([]);
  const testConnectionMeta = signal({ provider: "", apiBase: "", model: "" });
  const codexAuthLoading = signal(false);
  const codexAuthBusy = signal(false);
  const codexAuthError = signal("");
  const codexAuthDialogOpen = signal(false);
  const codexLoginSession = signal("");
  const codexLoginVerificationURL = signal("");
  const codexLoginUserCode = signal("");
  const codexLoginExpiresAt = signal("");
  const codexAuthStatus = signal<DeviceAuthStatus>({ ...CODEX_EMPTY_STATUS });
  let codexLoginPollTimer: ReturnType<typeof setTimeout> | undefined;
  let focusPersonaName: (() => void) | null = null;
  let focusUserName: (() => void) | null = null;

  const setLLMField = (field: LLMFormField, value: string) => {
    if (untracked(locked)) return;
    llmForm.update((form) => ({ ...form, [field]: value }));
  };
  const setPersonaField = (field: keyof PersonaForm, value: string) => {
    if (untracked(locked)) return;
    personaForm.update((form) => ({ ...form, [field]: value }));
  };
  const setUserName = (value: string) => {
    if (!untracked(locked)) userNameDraft.set(value);
  };
  const setSoulDraft = (value: string) => {
    if (!untracked(locked)) soulEditorDraft.set(value);
  };

  const xai = useXAIAuthFlow({
    getEndpointRef: routeEndpointRef,
    request: endpointApiFetch as never,
    async onSettingsUpdated() {
      await reloadLLM();
    },
  });

  /* ---------- the route ---------- */

  const routeStage = () => normalizeStage(currentRoute().meta?.setupStage);
  const repairKey = () => String(currentRoute().query?.repair || "").trim();
  const inRepairMode = () => repairKey() !== "";
  // Opened again from Settings on an agent that is set up (lib/core/setup.js): the same steps with
  // the saved values, every one of them, and a way back to Settings.
  const inReentryMode = () => isSetupReentryRoute(currentRoute());
  // One step, opened from the last page's list: Save goes back to that page.
  const inOverviewEdit = () => isSetupOverviewEditRoute(currentRoute());
  // The appearance is this device's own, and already shown: the step reads nothing.
  const readsNothing = () => currentRoute().meta?.setupStage === "appearance";
  const loading = () => !readsNothing() && settled()?.at !== currentRoute().fullPath;
  const loadFailed = () => !loading() && settled()?.ok === false;
  /** The step's values may not be changed or saved now. */
  const locked = () => loading() || loadFailed() || saving();
  const stageMeta = () => STAGE_META[routeStage()] || STAGE_META.llm;
  const setupName = () => String(personaForm().name || "").trim() || t("setup_done_name_fallback");
  const stageTitle = () => t(stageMeta().titleKey, { name: setupName() });
  const stageIntro = () =>
    String(t(stageMeta().introKey, { name: setupName(), greeting: t(resolveDoneGreetingKey()) })).trim();
  // The name page is a step where the server keeps the name, and wherever it is the open page.
  const steps = () => setupSteps(consoleUserNameSupported() || routeStage() === "user");
  /** A step's number, from 1; the last page counts as the last step. */
  const stageIndex = () => {
    const at = steps().indexOf(routeStage());
    return at < 0 ? steps().length : at + 1;
  };
  const previousStage = (): SetupStage | "" => {
    const at = steps().indexOf(routeStage());
    return at > 0 ? steps()[at - 1] : "";
  };
  const nextStage = (): SetupStage | "" => {
    const at = steps().indexOf(routeStage());
    if (at < 0) return "";
    return steps()[at + 1] || "done";
  };
  // Onboarding (docs/console/onboarding.md): before the first step is where the app connects, and
  // Previous goes back to it. The desktop app's choice on its local core; on a remote server, and in
  // the phone app, the Remote server page.
  const previousIsConnection = () => previousStage() === "" && !inReentryMode() && (isMobile() || canReopenConnectionChoice());
  const showPrevious = () => !inRepairMode() && !inOverviewEdit() && (previousStage() !== "" || previousIsConnection());
  const stageKicker = () =>
    `[[ ${t("setup_title")} // ${
      stageMeta().kickerKey ? t(stageMeta().kickerKey!) : t("setup_stage_short", { current: stageIndex() })
    } ]]`;
  const progressSteps = () =>
    Array.from({ length: steps().length }, (_, index) => ({ index: index + 1, active: index + 1 <= stageIndex() }));

  /* ---------- the user's name ---------- */

  const userNameCheck = () => normalizeConsoleUserName(userNameDraft());
  /** What is wrong with the typed name, said so it can be fixed; "" while nothing is typed. */
  const userNameError = () => {
    if (userNameDraft() === "") return "";
    const check = userNameCheck();
    if (check.error === "empty") return t("setup_user_name_error_empty");
    if (check.error === "invalid") return t("setup_user_name_error_invalid");
    if (check.error === "too_long") {
      return t("setup_user_name_error_too_long", { max: CONSOLE_USER_NAME_MAX, count: check.length });
    }
    return "";
  };
  const userSaveDisabled = () => locked() || userNameCheck().error !== "";

  /* ---------- the model ---------- */

  const llmFieldEnvName = (field: string) => managedLLMFieldEnvName(llmEnvManaged(), field);
  const llmFieldEnvRawValue = (field: string): string => managedLLMFieldEnvRawValue(llmEnvManaged(), field);
  const isLLMFieldEnvManaged = (field: string): boolean => isManagedLLMField(llmEnvManaged(), field);
  const llmFieldValue = (field: string): string => managedLLMFieldValue(llmForm(), llmEnvManaged(), field);
  const llmView = () => ({ form: llmForm(), envManaged: llmEnvManaged(), secretFields: llmSecretFields() });
  const hasLLMFieldValue = (field: string): boolean => llmViewHas(llmView(), field);
  const includeLLMSecret = (field: LLMFormField) => {
    const value = String(llmForm()[field] || "").trim();
    return value !== "" || llmSecretFields()?.[field]?.configured !== true ? value : undefined;
  };
  const llmSecretEditable = (field: string) => llmSecretFields()?.[field]?.editable !== false;
  const llmFieldManagedDisplayValue = (field: string) => managedLLMFieldDisplayValue(llmForm(), llmEnvManaged(), field);
  const llmFieldManagedHeadline = (field: string): string => managedLLMFieldHeadline(llmForm(), llmEnvManaged(), field);

  // Setup configures the main model, which cannot be an Evaluate-only provider.
  const providerItems = computed(() =>
    (SETUP_PROVIDER_OPTIONS as { title: string; value: string; group?: string; note?: string }[]).filter(
      (item) => !setupProviderEvaluateOnly(item.value),
    ),
  );
  const providerItem = () => providerItems().find((item) => item.value === llmForm().provider) || null;
  const providerManagedField = () => {
    if (isLLMFieldEnvManaged("inference_provider")) return "inference_provider";
    if (isLLMFieldEnvManaged("provider")) return "provider";
    return "";
  };
  const providerChoice = computed<string>(() => llmViewProvider(llmView()));
  const showCloudflareAccountField = () => providerChoice() === SETUP_PROVIDER_CLOUDFLARE;
  const showCodexOAuthFields = computed(() => providerChoice() === SETUP_PROVIDER_OPENAI_CODEX);
  const showXAIOAuthFields = computed(() => providerChoice() === SETUP_PROVIDER_XAI_OAUTH);
  const providerHasAuthAction = () => showCodexOAuthFields() || showXAIOAuthFields();
  const showBedrockFields = () => providerChoice() === SETUP_PROVIDER_BEDROCK;
  const showEndpointField = () => setupProviderSupportsCustomAPIBase(providerChoice());
  const showCredentialFields = () =>
    !showBedrockFields() &&
    !showXAIOAuthFields() &&
    (showCloudflareAccountField() || setupProviderSupportsAPIKey(providerChoice()));
  const credentialFieldName = (): LLMFormField => llmCredentialField(providerChoice());
  const credentialLabelKey = () =>
    showCloudflareAccountField() ? "settings_agent_cloudflare_api_token_label" : "settings_agent_api_key_label";
  const credentialPlaceholderKey = () =>
    showCloudflareAccountField() ? "settings_agent_cloudflare_api_token_placeholder" : "settings_agent_api_key_placeholder";
  const credentialHintKey = () => (showCloudflareAccountField() ? "setup_llm_api_token_hint" : "setup_llm_api_key_hint");
  const credentialHintPlainKey = () =>
    showCloudflareAccountField() ? "setup_llm_api_token_hint_plain" : "setup_llm_api_key_hint_plain";
  const showOpenAICompatibleHelpers = () => setupProviderSupportsModelLookup(providerChoice());

  const codexAuthSummary = () => {
    if (codexAuthLoading()) return t("settings_codex_auth_loading");
    return codexAuthStatus().logged_in ? t("settings_codex_auth_signed_in") : t("settings_codex_auth_signed_out");
  };
  const codexAuthButtonState = (): "loading" | "signed-in" | "signed-out" => {
    if (codexAuthLoading()) return "loading";
    return codexAuthStatus().logged_in ? "signed-in" : "signed-out";
  };
  const codexAuthNeedsLogin = () => codexAuthButtonState() === "signed-out";
  const codexUsesAPIKey = (): boolean => setupOpenAICodexUsesAPIKey(llmFieldValue("endpoint"), hasLLMFieldValue("api_key"));
  const codexAuthDisabled = () => locked() || (String(llmFieldValue("endpoint") || "").trim() !== "" && hasLLMFieldValue("api_key"));
  const codexAuthButtonTitle = () => `${t("settings_codex_auth_title")}: ${codexAuthSummary()}`;
  const codexLoginExpiresLabel = () => (codexLoginExpiresAt() ? formatTime(codexLoginExpiresAt()) : t("ttl_unknown"));

  const modelLookupDisabled = () =>
    locked() ||
    !showOpenAICompatibleHelpers() ||
    // Codex: signed in with the account, or a key of its own.
    (showCodexOAuthFields()
      ? codexAuthNeedsLogin() && !hasLLMFieldValue("api_key")
      : !hasLLMFieldValue(credentialFieldName())) ||
    (showCloudflareAccountField() && !hasLLMFieldValue("cloudflare_account_id"));
  const apiBasePickerItems = computed<SetupPickerItem[]>(() =>
    (OPENAI_COMPATIBLE_API_BASE_OPTIONS as { id: string; title: string; baseURL: string }[]).map((item) => ({
      id: item.id,
      title: item.title,
      value: item.baseURL,
      note: "",
    })),
  );
  const credentialHelp = (): { title: string; url?: string } | null => {
    const provider = providerChoice();
    if (provider === "" || showBedrockFields() || isLLMFieldEnvManaged(credentialFieldName())) {
      return null;
    }
    return resolveSetupAPIKeyHelp(provider, llmFieldValue("endpoint"));
  };
  const credentialHelpParts = () => {
    if (!credentialHelp()) return null;
    const marker = "__PROVIDER__";
    const template = String(t(credentialHintKey(), { provider: marker }) || "");
    const index = template.indexOf(marker);
    if (index === -1) return { before: template.trim(), after: "" };
    return { before: template.slice(0, index), after: template.slice(index + marker.length) };
  };

  // Not signed in with the account the provider needs, or not known to be yet.
  const authBlocked = () =>
    (showCodexOAuthFields() && !codexUsesAPIKey() && (codexAuthLoading() || !codexAuthStatus().logged_in)) ||
    (showXAIOAuthFields() && (xai.xaiAuthLoading() || !xai.xaiAuthReady()));
  const llmSaveDisabled = () => locked() || !llmViewComplete(llmView()) || authBlocked();
  const testConnectionDisabled = () =>
    llmSaveDisabled() || testConnectionLoading() || (showCloudflareAccountField() && !hasLLMFieldValue("cloudflare_api_token"));
  const personaSaveDisabled = () => locked() || String(personaForm().name || "").trim() === "";
  /** What saving the soul would keep: the document being edited, else the chosen one. "" is none. */
  const soulChoice = () => normalizeSoulDocument(soulEditMode() ? soulEditorDraft() : soulSelectionContent());
  // The saved soul, shown as it is: going on keeps it, and writes nothing.
  const soulKeepsSaved = () => !inRepairMode() && !soulEditMode() && soulSelectionKind() === "custom" && soulDocumentExists();
  const soulSaveDisabled = () =>
    locked() ||
    soulChoice() === "" ||
    (!soulEditMode() && !soulKeepsSaved() && String(soulPresetId() || "").trim() === "");

  /* ---------- the soul ---------- */

  const soulPresetCards = computed<SoulCard[]>(() =>
    (SOUL_PRESETS as (SoulCard & { titleKey: string; noteKey: string })[]).map((item, index) => ({
      ...item,
      indexLabel: String(index + 1).padStart(2, "0"),
      stackIndex: index,
      title: t(item.titleKey),
      note: t(item.noteKey),
    })),
  );
  const hasSoulSelection = () => soulSelectionKind() === "preset" || soulSelectionKind() === "custom";
  const isCustomSoulSelected = () => soulSelectionKind() === "custom";
  const soulDocumentExists = () => loadedSoulRaw() !== null;
  const customSoulCardIcon = () => (soulDocumentExists() ? "PhCpu" : "PhPlus");
  const selectedSoulCard = (): SoulCard | null => {
    if (soulSelectionKind() === "preset") return soulPresetCards().find((item) => item.id === soulPresetId()) || null;
    if (isCustomSoulSelected()) {
      return {
        id: "custom",
        icon: soulDocumentExists() ? "PhCpu" : "PhPlus",
        title: soulDocumentExists() ? t("setup_soul_existing_title") : t("setup_soul_custom_title"),
        note: "",
      };
    }
    return null;
  };
  const soulUsesCustomContent = () => soulDocumentExists();

  /* ---------- done ---------- */

  const doneStatusItems = () => [
    // The user's own name is shown as it is saved; the agent's parts say that they are ready.
    ...(consoleUserNameSupported()
      ? [
          {
            stage: "user" as SetupStage,
            icon: "PhUserCircle",
            key: t("setup_user_name_label"),
            value: consoleUserName() || t("setup_done_user_unset"),
            action: t("setup_action_edit_user"),
          },
        ]
      : []),
    {
      stage: "appearance" as SetupStage,
      icon: "PhPaintBrush",
      key: t("setup_appearance_label"),
      value: `${themeOf(themeState.theme).name} · ${t(FONT_LEVELS[fontSizeState.level - 1].nameKey)}`,
      action: t("setup_action_edit_appearance"),
    },
    {
      stage: "llm" as SetupStage,
      icon: "PhGearSix",
      key: t("settings_agent_provider_label"),
      value: t("setup_done_status_ready"),
      action: t("setup_action_edit_llm"),
    },
    {
      stage: "persona" as SetupStage,
      icon: "PhUsers",
      key: t("setup_done_identity_label"),
      value: t("setup_done_status_ready"),
      action: t("setup_action_edit_persona"),
    },
    {
      stage: "soul" as SetupStage,
      icon: "PhCube",
      key: t("setup_soul_editor_label"),
      value: t("setup_done_status_ready"),
      action: t("setup_action_edit_soul"),
    },
  ];

  async function enterChat() {
    await navigate(endpointRoutePath(routeEndpointRef(), "/chat"), { replace: true });
  }

  /** Leaves setup opened from Settings for the same agent's settings. Nothing is saved or cleared. */
  async function backToSettings() {
    const target = setupReentryReturnPath(routeEndpointRef(), untracked(() => setupReentryOrigin(currentRoute())));
    if (target) await navigate(target, { replace: true });
  }

  /* ---------- loading ---------- */

  function applyPersonaRecord(record: any) {
    loadedPersonaRecord.set(record);
    const parsed = record?.profile || {};
    personaForm.set({
      name: String(parsed.name || ""),
      creature: String(parsed.creature || ""),
      vibe: String(parsed.vibe || ""),
      emoji: String(parsed.emoji || ""),
    });
  }

  function applySoulContent(raw: string | null) {
    const next = normalizeSoulDocument(raw);
    batch(() => {
      loadedSoulRaw.set(raw === null ? null : next);
      soulSelectionContent.set(next);
      soulEditorDraft.set(raw === null ? buildCustomSoulDocument() : next);
      soulPresetId.set("");
      soulSelectionKind.set(raw === null ? "" : "custom");
      soulEditMode.set(false);
    });
  }

  let personaProfileImageObjectURL = "";
  function setPersonaProfileImageObjectURL(nextURL: string) {
    if (personaProfileImageObjectURL && personaProfileImageObjectURL.startsWith("blob:")) {
      URL.revokeObjectURL(personaProfileImageObjectURL);
    }
    personaProfileImageObjectURL = nextURL || "";
    personaProfileImageURL.set(personaProfileImageObjectURL);
  }
  cleanup(() => setPersonaProfileImageObjectURL(""));

  function loadSetupPersonaRecord() {
    const endpointRef = routeEndpointRef();
    return loadPersonaRecord((pathname: string, options?: any) => runtimeApiFetchForEndpoint(endpointRef, pathname, options));
  }

  function saveSetupPersonaRecord(change: { profile?: PersonaForm; soul?: string }) {
    const endpointRef = routeEndpointRef();
    return savePersonaRecord(
      (pathname: string, options?: any) => runtimeApiFetchForEndpoint(endpointRef, pathname, options),
      untracked(loadedPersonaRecord),
      change
    );
  }

  /** Reads the picture: none (404) is an answer, any other failure leaves it unknown. */
  async function loadPersonaProfileImage(current: () => boolean) {
    try {
      const blob = await runtimeApiDownloadForEndpoint(routeEndpointRef(), PERSONA_PROFILE_IMAGE_ENDPOINT);
      if (!current()) return;
      setPersonaProfileImageObjectURL(URL.createObjectURL(blob));
      profileImageUnknown.set(false);
    } catch (error) {
      if (!current()) return;
      const none = (error as { status?: number })?.status === 404;
      setPersonaProfileImageObjectURL("");
      profileImageUnknown.set(!none);
      if (!none) console.warn("setup profile image:", (error as Error)?.message || error);
    }
  }

  /** Reads the picture again, after a read that failed. */
  async function reloadPersonaProfileImage() {
    if (untracked(locked) || untracked(personaProfileImageBusy)) return;
    const { held } = hold();
    personaProfileImageBusy.set(true);
    await loadPersonaProfileImage(held);
    personaProfileImageBusy.set(false);
  }

  function applyLLMPayload(data: any) {
    const normalized = normalizePayload(data);
    const envManagedPayload = data?.env_managed && typeof data.env_managed === "object" ? data.env_managed : {};
    const llmEnvManagedPayload = envManagedPayload?.llm && typeof envManagedPayload.llm === "object" ? envManagedPayload.llm : {};
    const secretFieldsPayload = data?.secret_fields && typeof data.secret_fields === "object" ? data.secret_fields : {};
    batch(() => {
      loadedPayload.set(normalized);
      if (typeof data?.config_revision === "string") configRevision.set(data.config_revision);
      loadedConfigSource.set(String(data?.config_source || "defaults").trim() || "defaults");
      llmEnvManaged.set(llmEnvManagedPayload);
      llmSecretFields.set(secretFieldsPayload?.llm && typeof secretFieldsPayload.llm === "object" ? secretFieldsPayload.llm : {});
      llmLastModels.set(data?.llm_last_models && typeof data.llm_last_models === "object" ? data.llm_last_models : {});
      if (untracked(loadedConfigSource) !== "config") {
        llmForm.set(emptyLLMForm());
        loadedLLMForm.set(null);
        return;
      }
      const form = llmFormFrom(normalized.llm);
      llmForm.set(form);
      loadedLLMForm.set({ ...form });
    });
  }

  /**
   * The address shown now. `held`: this page is still at it. `here`: and nothing else is being opened,
   * so a request that answers now may go on from it.
   */
  function hold() {
    const seq = routeSeq;
    const at = untracked(currentRoute);
    const held = () => alive && seq === routeSeq;
    const here = () => held() && untracked(() => shownRoute()?.fullPath === at.fullPath && currentPath() === at.path);
    return { held, here };
  }

  // Each load is the only one: a later load, another step or another address overtakes it, and what
  // it answers then is dropped.
  async function loadStageForm(stage: SetupStage, current: () => boolean) {
    if (stage === "user") {
      // The saved name, read from the server each time the page opens: what was typed and not saved
      // on an earlier visit is gone, and a name saved from another client shows.
      const name = await loadConsoleUserName();
      if (current()) userNameDraft.set(name);
    } else if (stage === "llm") {
      const payload = await endpointApiFetch(routeEndpointRef(), "/settings/agent");
      if (current()) applyLLMPayload(payload);
    } else if (stage === "persona") {
      const [record] = await Promise.all([loadSetupPersonaRecord(), loadPersonaProfileImage(current)]);
      if (current()) applyPersonaRecord(record);
    } else if (stage === "soul") {
      const record = await loadSetupPersonaRecord();
      if (!current()) return;
      loadedPersonaRecord.set(record);
      applySoulContent(record.soulExists ? record.soul : null);
    } else if (stage === "done") {
      const record = await loadSetupPersonaRecord();
      if (current()) applyPersonaRecord(record);
    }
  }

  /** Reads the open step's saved values again, after a load that failed or a conflict. */
  function reloadStage() {
    if (untracked(loading) || untracked(saving)) return;
    void openRoute();
  }

  /** A sign-in changed the settings: reads the model step again, where it is the open one. */
  async function reloadLLM() {
    if (alive && untracked(routeStage) === "llm") await openRoute();
  }

  async function replaceRoute(path: string, query: Record<string, string>) {
    await navigate(locationOf(path, query), { replace: true });
  }

  /** Reads what the address shows, or, at Setup's entry, goes on to its step. */
  async function openRoute() {
    const seq = ++loadSeq;
    const { held, here } = hold();
    const current = () => held() && seq === loadSeq;
    const route = untracked(currentRoute);
    const at = route.fullPath;
    const endpointRef = routeEndpointRef();
    batch(() => {
      settled.set(null);
      err.set("");
      nextBlocked.set(false);
      saveConflict.set(false);
    });
    if (untracked(readsNothing)) return;
    try {
      if (!untracked(inRepairMode)) {
        await loadEndpoints();
        if (!current()) return;
      }
      if (!untracked(inRepairMode) && endpointPagePath(route.path) === "/setup") {
        // Setup's entry. Unfinished, it goes on at its first unfinished step (the name page while no
        // name is saved). Finished and opened by a person, it starts over at the name page, with the
        // saved name to edit; a flow that only comes back here (a finished repair) and a server that
        // keeps no name get the last page.
        const setupState = await resolveConsoleSetupStage(endpointState.items, { endpointRef });
        if (!current() || !here()) return;
        // The resume marker is used up here; the one of setup opened again from Settings stays, so
        // every step and a reload keep the way back.
        const { [SETUP_RESUME_QUERY]: _resume, ...query } = withoutSetupEdit(route.query);
        // Settings opened setup again: it starts over at its first step, whatever else the link says.
        const readyStage: SetupStage = isSetupReentryRoute(route)
          ? setupReentryFirstStage()
          : !isSetupResumeRoute(route) && consoleUserNameSupported()
            ? "user"
            : "done";
        // A flow that only comes back goes on at what is unfinished; a person starts with the appearance.
        const entry = isSetupResumeRoute(route) ? setupState.stage : setupEntryStage(setupState.stage);
        const target = setupStagePath(setupState.stage === "ready" ? readyStage : entry, endpointRef);
        await replaceRoute(target, query);
        return;
      }
      await loadStageForm(untracked(routeStage), current);
      if (!current()) return;
      failedWrite = "";
      settled.set({ at, ok: true });
    } catch (error) {
      if (!current()) return;
      batch(() => {
        err.set(errorMessage(error, "msg_load_failed"));
        settled.set({ at, ok: false });
      });
    }
  }

  /**
   * Whether `stage` is set up already, from its servers' values as they are now; nothing is shown or
   * written for it. Rejects when they cannot be read: that is neither set up nor not.
   */
  async function isStageConfigured(stage: SetupStage, persona: () => Promise<any>): Promise<boolean> {
    const endpointRef = routeEndpointRef();
    if (stage === "user") return (await loadConsoleUserName()) !== "";
    if (stage === "appearance") return isSetupAppearanceDone();
    if (stage === "persona") return isPersonaConfigured(await persona());
    if (stage === "soul") return isSoulConfigured(await persona());
    return isLLMConfigured(await endpointApiFetch(endpointRef, "/settings/agent"), async (path) => {
      try {
        return await endpointApiFetch(endpointRef, path);
      } catch (error) {
        // A runtime without the account's sign-in is not signed in: the model step says so.
        if ((error as { status?: number })?.status === 404) return null;
        throw error;
      }
    });
  }

  /** The first step after this one that still needs something, else the last page. */
  async function nextUnconfiguredStage(): Promise<SetupStage> {
    let record: Promise<any> | null = null;
    const persona = () => (record ??= loadSetupPersonaRecord());
    const order = untracked(steps);
    for (const stage of order.slice(order.indexOf(untracked(routeStage)) + 1)) {
      if (!(await isStageConfigured(stage, persona))) return stage;
    }
    return "done";
  }

  /** The step is saved: goes where it leads, unless the user has gone elsewhere meanwhile. */
  async function finishStep(here: () => boolean) {
    const endpointRef = routeEndpointRef();
    const query = untracked(currentRoute).query;
    if (untracked(inRepairMode)) {
      if (here()) await navigate(setupResumePath(endpointRef), { replace: true });
      return;
    }
    if (untracked(inOverviewEdit)) {
      if (here()) await replaceRoute(setupStagePath("done", endpointRef), withoutSetupEdit(query));
      return;
    }
    let next: SetupStage;
    try {
      next = untracked(inReentryMode) ? untracked(nextStage) || "done" : await nextUnconfiguredStage();
    } catch (error) {
      if (here()) {
        batch(() => {
          err.set(errorMessage(error, "msg_load_failed"));
          nextBlocked.set(true);
        });
      }
      return;
    }
    if (here()) await replaceRoute(setupStagePath(next, endpointRef), query);
  }

  /**
   * Next, or Save: writes the step where something changed (a repair always writes, to rewrite the
   * file it came to fix), then goes on. A write that failed keeps the draft and the step, and the
   * next try writes again. `write` is told whether the step is still the one shown, to take the answer.
   */
  async function commitStep(stage: SetupStage, unchanged: () => boolean, write: (held: () => boolean) => Promise<void>) {
    const { held, here } = hold();
    let left = false;
    batch(() => {
      saving.set(true);
      err.set("");
      nextBlocked.set(false);
      saveConflict.set(false);
    });
    try {
      if (untracked(inRepairMode) || failedWrite === stage || !untracked(unchanged)) {
        failedWrite = stage;
        try {
          await write(held);
        } finally {
          left = !held();
        }
        if (failedWrite === stage) failedWrite = "";
      }
      await finishStep(here);
    } catch (error) {
      const message = errorMessage(error, "msg_save_failed");
      if (held()) {
        batch(() => {
          err.set(message);
          saveConflict.set((error as { status?: number })?.status === 409);
        });
      } else {
        notice.error(message);
      }
    } finally {
      saving.set(false);
      // The step was left while it was being written: what is shown now may be from before the write.
      if (alive && left) void openRoute();
    }
  }

  /** Goes on from the appearance: each choice was kept as it was made, so there is nothing to save. */
  async function continueFromAppearance() {
    if (untracked(locked)) return;
    markSetupAppearanceDone();
    await commitStep("appearance", () => true, async () => {});
  }

  /* ---------- saving ---------- */

  function buildLLMSettingsPayload() {
    const form = untracked(llmForm);
    const payload: Record<string, unknown> = {};
    const provider = normalizeSetupProviderChoice(untracked(() => llmFieldValue("provider")), { allowEmpty: true });
    const useCloudflareCredentials = normalizeSetupProviderChoice(form.provider) === SETUP_PROVIDER_CLOUDFLARE;
    const managed = (field: string) => untracked(() => isLLMFieldEnvManaged(field));
    const secret = (field: LLMFormField) => untracked(() => includeLLMSecret(field));
    const providerRaw = untracked(() => llmFieldEnvRawValue("provider"));
    if (providerRaw !== "") payload.provider = providerRaw;
    if (!managed("inference_provider") && providerRaw === "") payload.inference_provider = form.provider;
    if (!managed("endpoint")) {
      payload.endpoint = setupProviderSupportsCustomAPIBase(provider) ? String(form.endpoint || "").trim() : "";
    }
    if (!managed("model")) payload.model = String(form.model || "").trim();
    const clear = (fields: string[]) => {
      for (const field of fields) if (!managed(field)) payload[field] = "";
    };
    if (provider === SETUP_PROVIDER_BEDROCK) {
      if (!managed("bedrock_aws_key")) payload.bedrock_aws_key = secret("bedrock_aws_key");
      if (!managed("bedrock_aws_secret")) payload.bedrock_aws_secret = secret("bedrock_aws_secret");
      if (!managed("bedrock_region")) payload.bedrock_region = String(form.bedrock_region || "").trim();
      if (!managed("bedrock_model_arn")) payload.bedrock_model_arn = String(form.bedrock_model_arn || "").trim();
    } else if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      if (!managed("cloudflare_api_token")) {
        payload.cloudflare_api_token = useCloudflareCredentials ? secret("cloudflare_api_token") : "";
      }
      if (!managed("cloudflare_account_id")) payload.cloudflare_account_id = String(form.cloudflare_account_id || "").trim();
    } else if (provider === SETUP_PROVIDER_OPENAI_CODEX) {
      // Codex signs in with the account: a key saved for it before goes.
      if (!managed("api_key")) payload.api_key = "";
      payload.cloudflare_api_token = "";
      payload.cloudflare_account_id = "";
      payload.bedrock_aws_key = "";
      payload.bedrock_aws_secret = "";
      payload.bedrock_region = "";
      payload.bedrock_model_arn = "";
    } else if (provider === SETUP_PROVIDER_XAI_OAUTH) {
      clear([
        "api_key",
        "cloudflare_api_token",
        "cloudflare_account_id",
        "bedrock_aws_key",
        "bedrock_aws_secret",
        "bedrock_region",
        "bedrock_model_arn",
      ]);
    } else if (!managed("api_key")) {
      payload.api_key = secret("api_key");
    }
    return payload;
  }

  function buildLLMTestPayload() {
    const form = untracked(llmForm);
    const payload: Record<string, unknown> = {};
    const managed = (field: string) => untracked(() => isLLMFieldEnvManaged(field));
    const provider = normalizeSetupProviderChoice(untracked(() => llmFieldValue("provider")), { allowEmpty: true });
    const inferenceProviderRaw = untracked(() => llmFieldEnvRawValue("inference_provider"));
    const providerRaw = untracked(() => llmFieldEnvRawValue("provider"));
    if (inferenceProviderRaw !== "") {
      payload.inference_provider = inferenceProviderRaw;
    } else if (providerRaw !== "") {
      payload.provider = providerRaw;
    } else if (!managed("inference_provider") && provider !== "") {
      payload.inference_provider = form.provider;
    }
    const copy = (field: LLMFormField) => {
      if (managed(field)) return;
      const value = String(form[field] || "").trim();
      if (value !== "") payload[field] = value;
    };
    if (!managed("endpoint")) {
      const endpoint = String(form.endpoint || "").trim();
      if (!setupProviderSupportsCustomAPIBase(provider)) payload.endpoint = "";
      else if (endpoint !== "") payload.endpoint = endpoint;
    }
    copy("model");
    const blank = ["cloudflare_api_token", "cloudflare_account_id", "bedrock_aws_key", "bedrock_aws_secret", "bedrock_region", "bedrock_model_arn"];
    if (provider === SETUP_PROVIDER_BEDROCK) {
      copy("bedrock_aws_key");
      copy("bedrock_aws_secret");
      copy("bedrock_region");
      copy("bedrock_model_arn");
    } else if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      copy("cloudflare_api_token");
      copy("cloudflare_account_id");
    } else if (provider === SETUP_PROVIDER_OPENAI_CODEX) {
      payload.api_key = "";
      for (const field of blank) payload[field] = "";
    } else if (provider === SETUP_PROVIDER_XAI_OAUTH) {
      payload.api_key = "";
      for (const field of blank) payload[field] = "";
    } else {
      copy("api_key");
    }
    return payload;
  }

  // Next on the name page: the name goes to the server, and the next step opens only once the
  // server has saved it. A failure stays here with what was typed, to press Next again.
  async function saveUser() {
    if (untracked(userSaveDisabled)) return;
    await commitStep(
      "user",
      () => consoleUserName() !== "" && userNameCheck().name === consoleUserName(),
      async (held) => {
        const name = await saveConsoleUserName(untracked(userNameDraft));
        if (held()) userNameDraft.set(name);
      },
    );
  }

  async function saveLLM() {
    if (untracked(llmSaveDisabled)) return;
    const llm = buildLLMSettingsPayload();
    await commitStep(
      "llm",
      () => {
        // The saved model, as it was loaded, or every field the environment's: nothing to write.
        const loaded = loadedLLMForm();
        const form = llmForm();
        return Object.keys(llm).length === 0 || (loaded !== null && LLM_FORM_FIELDS.every((field) => form[field] === loaded[field]));
      },
      async (held) => {
        if (Object.keys(llm).length === 0) return;
        const payload = await endpointApiFetch(routeEndpointRef(), "/settings/agent", {
          method: "PUT",
          body: { config_revision: untracked(configRevision), llm, tools: untracked(loadedPayload).tools },
        });
        if (held()) applyLLMPayload(payload);
        invalidateConsoleSetupReadiness();
      },
    );
  }

  function personaUnchanged() {
    const record = loadedPersonaRecord();
    if (record?.exists !== true) return false;
    const saved = record.profile || {};
    const form = personaForm();
    return (["name", "creature", "vibe", "emoji"] as const).every(
      (field) => String(form[field] || "").trim() === String(saved[field] || "").trim(),
    );
  }

  async function savePersona() {
    if (untracked(personaSaveDisabled)) return;
    await commitStep("persona", personaUnchanged, async (held) => {
      const record = await saveSetupPersonaRecord({ profile: untracked(personaForm) });
      if (held()) loadedPersonaRecord.set(record);
      dispatchPersonaIdentityUpdated();
      invalidateConsoleSetupReadiness();
    });
  }

  const profileImageLocked = () => locked() || personaProfileImageBusy() || profileImageUnknown();

  async function savePersonaProfileImage(image: AdjustedImage) {
    if (untracked(profileImageLocked)) return;
    const { held } = hold();
    batch(() => {
      personaProfileImageBusy.set(true);
      err.set("");
    });
    try {
      await uploadPersonaProfileImage(routeEndpointRef(), image);
      await loadPersonaProfileImage(held);
      dispatchPersonaProfileImageUpdated();
    } catch (error) {
      notice.error(errorMessage(error, "msg_save_failed"));
    } finally {
      personaProfileImageBusy.set(false);
    }
  }

  async function deletePersonaProfileImage() {
    if (untracked(profileImageLocked)) return;
    const { held } = hold();
    batch(() => {
      personaProfileImageBusy.set(true);
      err.set("");
    });
    try {
      await runtimeApiFetchForEndpoint(routeEndpointRef(), PERSONA_PROFILE_IMAGE_ENDPOINT, { method: "DELETE" });
      if (held()) setPersonaProfileImageObjectURL("");
      dispatchPersonaProfileImageUpdated();
    } catch (error) {
      notice.error(errorMessage(error, "msg_delete_failed"));
    } finally {
      personaProfileImageBusy.set(false);
    }
  }

  function fillRandomPersona() {
    if (untracked(locked)) return;
    const seed = pickRandomPersonaSeed();
    personaForm.set({ name: seed.name, emoji: seed.emoji, creature: seed.creature, vibe: seed.vibe });
    focusPersonaNameField();
  }

  async function saveSoul() {
    if (untracked(soulSaveDisabled)) return;
    const content = untracked(soulChoice);
    await commitStep(
      "soul",
      () => content === loadedSoulRaw(),
      async (held) => {
        const record = await saveSetupPersonaRecord({ soul: content });
        // Only what the server took is the saved soul: a failed write keeps the draft as a draft.
        if (held()) {
          batch(() => {
            loadedPersonaRecord.set(record);
            applySoulContent(content);
          });
        }
        invalidateConsoleSetupReadiness();
      },
    );
  }

  /** Next, pressed again after what comes after this step could not be read. */
  function retryNext() {
    const stage = untracked(routeStage);
    if (stage === "user") void saveUser();
    else if (stage === "appearance") void continueFromAppearance();
    else if (stage === "llm") void saveLLM();
    else if (stage === "persona") void savePersona();
    else if (stage === "soul") void saveSoul();
  }

  /* ---------- the provider and the pickers ---------- */

  function onProviderChange(item: { value?: string } | null) {
    if (untracked(locked)) return;
    const items = untracked(providerItems);
    const nextProvider = String(item?.value || "").trim() || items[0].value;
    const form = untracked(llmForm);
    const previousProvider = form.provider;
    const currentEndpoint = String(form.endpoint || "").trim();
    const next: LLMForm = { ...form, provider: nextProvider };
    if (!setupProviderSupportsCustomAPIBase(nextProvider)) {
      next.endpoint = "";
    } else if (!setupProviderSupportsCustomAPIBase(previousProvider) || currentEndpoint === "") {
      next.endpoint = "";
    }
    const normalizedProvider = normalizeSetupProviderChoice(nextProvider, { allowEmpty: true });
    // The providers that sign in with an account take no API base or key of their own.
    if (normalizedProvider === SETUP_PROVIDER_XAI_OAUTH || normalizedProvider === SETUP_PROVIDER_OPENAI_CODEX) {
      Object.assign(next, {
        endpoint: "",
        api_key: "",
        cloudflare_api_token: "",
        cloudflare_account_id: "",
        bedrock_aws_key: "",
        bedrock_aws_secret: "",
        bedrock_region: "",
        bedrock_model_arn: "",
      });
    } else if (normalizedProvider === SETUP_PROVIDER_BEDROCK) {
      Object.assign(next, { api_key: "", cloudflare_api_token: "", cloudflare_account_id: "" });
    }
    llmForm.set(next);
    // Another provider: its own model, the one last set for it or its default, checked against
    // its list where it has one.
    if (normalizedProvider !== normalizeSetupProviderChoice(previousProvider, { allowEmpty: true })) {
      modelFill.providerChanged("", normalizedProvider);
    }
  }

  /** What the models route takes for the form as it is: the provider and what it signs in with. */
  function modelLookupBody() {
    const provider = untracked(providerChoice);
    const credential = untracked(credentialFieldName);
    const apiKeyRaw = untracked(() => llmFieldEnvRawValue(credential));
    return {
      inference_provider: provider,
      cloudflare_account_id: untracked(showCloudflareAccountField) ? untracked(() => llmFieldValue("cloudflare_account_id")) : "",
      endpoint: setupProviderSupportsCustomAPIBase(provider) ? untracked(() => llmFieldValue("endpoint")) : "",
      api_key: apiKeyRaw || untracked(() => llmFieldValue(credential)),
    };
  }

  const modelFill = createProviderModelFill({
    lastModels: llmLastModels,
    providerTitle: (provider) => untracked(providerItems).find((item) => item.value === provider)?.title || provider,
    canList: () => !modelLookupDisabled(),
    listModels: async () => {
      const { held } = hold();
      const seq = loadSeq;
      const payload = await endpointApiFetch(routeEndpointRef(), "/settings/agent/models", { method: "POST", body: modelLookupBody() });
      // The form was read again, or left: the list says nothing about what it holds now.
      if (!held() || seq !== loadSeq) throw new Error("the form changed while the models loaded");
      return modelIDsFromPayload(payload);
    },
    provider: () => providerChoice(),
    model: () => String(llmForm().model || "").trim(),
    setModel: (_target, model) => setLLMField("model", model),
    choose: () => void openModelPicker(),
  });

  function openAPIBasePicker() {
    if (!untracked(showOpenAICompatibleHelpers) || untracked(locked)) return;
    apiBasePickerOpen.set(true);
  }

  function applyAPIBaseOption(item: SetupPickerItem) {
    setLLMField("endpoint", String(item?.value || "").trim());
  }

  async function openModelPicker() {
    if (untracked(modelLookupDisabled)) return;
    batch(() => {
      modelPickerOpen.set(true);
      modelPickerLoading.set(true);
      modelPickerError.set("");
      modelPickerItems.set([]);
    });
    try {
      const payload = await endpointApiFetch(routeEndpointRef(), "/settings/agent/models", { method: "POST", body: modelLookupBody() });
      modelPickerItems.set(modelPickerItemsFromPayload(payload, currentLocale()));
    } catch (error) {
      modelPickerError.set(errorMessage(error, "msg_load_failed"));
    } finally {
      modelPickerLoading.set(false);
    }
  }

  function applyModelOption(item: SetupPickerItem) {
    setLLMField("model", String(item?.value || "").trim());
  }

  /* ---------- the connection test ---------- */

  function primeConnectionTestState(nextPayload: Record<string, unknown> | null = null) {
    const payload = nextPayload || buildLLMTestPayload();
    const targetProviderChoice = normalizeSetupProviderChoice(untracked(() => llmFieldValue("provider")), { allowEmpty: true });
    const targetEndpoint = untracked(() => llmFieldValue("endpoint"));
    const targetModel = untracked(() => llmFieldValue("model"));
    batch(() => {
      testConnectionError.set("");
      testConnectionBenchmarks.set([]);
      testConnectionMeta.set({
        provider: targetProviderChoice,
        apiBase: String(targetEndpoint || "").trim(),
        model: String(targetModel || "").trim() || String(payload.model || "").trim(),
      });
    });
    return payload;
  }

  async function openTestConnection() {
    if (untracked(testConnectionDisabled)) return;
    primeConnectionTestState();
    await openReentrantDialog(testConnectionOpen);
    await runConnectionTest();
  }

  async function runConnectionTest() {
    if (untracked(testConnectionLoading)) return;
    const nextPayload = primeConnectionTestState(buildLLMTestPayload());
    const shouldReloadCodexAuthStatus = untracked(showCodexOAuthFields) && !untracked(codexUsesAPIKey);
    testConnectionLoading.set(true);
    try {
      const payload = await endpointApiFetch(routeEndpointRef(), "/settings/agent/test", {
        method: "POST",
        body: { llm: nextPayload },
      });
      const resolvedAPIBase = String(payload?.api_base || "").trim();
      const items = Array.isArray(payload?.benchmarks) ? payload.benchmarks : [];
      batch(() => {
        testConnectionMeta.update((meta) => ({
          provider: String(payload?.provider || "").trim(),
          apiBase: resolvedAPIBase !== "" ? resolvedAPIBase : meta.apiBase,
          model: String(payload?.model || "").trim(),
        }));
        testConnectionBenchmarks.set(
          normalizeBenchmarkResults(items),
        );
      });
    } catch (error) {
      testConnectionError.set(errorMessage(error, "msg_load_failed"));
    } finally {
      testConnectionLoading.set(false);
      if (shouldReloadCodexAuthStatus) void loadCodexAuthStatus();
    }
  }

  /* ---------- Codex sign-in ---------- */

  function applyCodexAuthStatus(payload: any) {
    const status = payload && typeof payload.status === "object" ? payload.status : payload;
    codexAuthStatus.set({
      logged_in: status?.logged_in === true,
      access_token_present: status?.access_token_present === true,
      refresh_token_present: status?.refresh_token_present === true,
      access_token_expired: status?.access_token_expired === true,
      expires_at: typeof status?.expires_at === "string" ? status.expires_at : "",
      account_id: typeof status?.account_id === "string" ? status.account_id : "",
      file_mode_ok: status?.file_mode_ok !== false,
      file_mode_warning: typeof status?.file_mode_warning === "string" ? status.file_mode_warning : "",
    });
    // Signed in now: the model the form took for Codex can be checked against its list.
    modelFill.settle("");
  }

  async function loadCodexAuthStatus() {
    batch(() => {
      codexAuthLoading.set(true);
      codexAuthError.set("");
    });
    try {
      let payload = await endpointApiFetch(routeEndpointRef(), "/auth/codex/status");
      applyCodexAuthStatus(payload);
      const status = payload && typeof payload.status === "object" ? payload.status : payload;
      if (
        !untracked(codexUsesAPIKey) &&
        status?.refresh_token_present === true &&
        (status?.access_token_present !== true || status?.access_token_expired === true)
      ) {
        payload = await endpointApiFetch(routeEndpointRef(), "/auth/codex/refresh", { method: "POST" });
        applyCodexAuthStatus(payload);
      }
    } catch (error) {
      codexAuthError.set(errorMessage(error, "msg_load_failed"));
    } finally {
      codexAuthLoading.set(false);
    }
  }

  function clearCodexLoginTimer() {
    if (codexLoginPollTimer) {
      clearTimeout(codexLoginPollTimer);
      codexLoginPollTimer = undefined;
    }
  }
  cleanup(clearCodexLoginTimer);

  function resetCodexLoginSession() {
    clearCodexLoginTimer();
    batch(() => {
      codexLoginSession.set("");
      codexLoginVerificationURL.set("");
      codexLoginUserCode.set("");
      codexLoginExpiresAt.set("");
    });
  }

  function scheduleCodexLoginPoll(intervalSeconds: unknown = 5) {
    clearCodexLoginTimer();
    const delay = Math.max(2, Number(intervalSeconds) || 5) * 1000;
    codexLoginPollTimer = setTimeout(() => void pollCodexLogin(), delay);
  }

  async function startCodexLogin() {
    if (untracked(codexAuthBusy)) return;
    batch(() => {
      codexAuthBusy.set(true);
      codexAuthError.set("");
    });
    resetCodexLoginSession();
    try {
      const payload = await endpointApiFetch(routeEndpointRef(), "/auth/codex/login/start", { method: "POST" });
      const verificationURL = String(payload?.verification_url || "").trim();
      batch(() => {
        codexLoginSession.set(String(payload?.session_id || "").trim());
        codexLoginVerificationURL.set(verificationURL);
        codexLoginUserCode.set(String(payload?.user_code || "").trim());
        codexLoginExpiresAt.set(String(payload?.expires_at || "").trim());
      });
      if (verificationURL) openExternal(verificationURL);
      scheduleCodexLoginPoll(payload?.interval_seconds);
    } catch (error) {
      codexAuthError.set(errorMessage(error, "msg_load_failed"));
    } finally {
      codexAuthBusy.set(false);
    }
  }

  async function pollCodexLogin() {
    const sessionID = untracked(codexLoginSession);
    if (!sessionID || untracked(codexAuthBusy)) return;
    batch(() => {
      codexAuthBusy.set(true);
      codexAuthError.set("");
    });
    try {
      const payload = await endpointApiFetch(routeEndpointRef(), "/auth/codex/login/poll", {
        method: "POST",
        body: { session_id: sessionID, set_default: false },
      });
      if (payload?.pending === true) {
        scheduleCodexLoginPoll(5);
        return;
      }
      applyCodexAuthStatus(payload);
      resetCodexLoginSession();
      if (payload?.settings_updated === true) {
        invalidateConsoleSetupReadiness();
        await reloadLLM();
      }
    } catch (error) {
      codexAuthError.set(errorMessage(error, "msg_load_failed"));
    } finally {
      codexAuthBusy.set(false);
    }
  }

  async function openCodexAuthDialog() {
    if (untracked(codexAuthDisabled)) return;
    const shouldStartLogin = untracked(codexAuthNeedsLogin) && !untracked(codexLoginSession) && !untracked(codexAuthBusy);
    await openReentrantDialog(codexAuthDialogOpen);
    void loadCodexAuthStatus();
    if (shouldStartLogin) void startCodexLogin();
  }

  async function logoutCodexAuth() {
    if (untracked(codexAuthBusy)) return;
    batch(() => {
      codexAuthBusy.set(true);
      codexAuthError.set("");
    });
    try {
      const payload = await endpointApiFetch(routeEndpointRef(), "/auth/codex/logout", { method: "POST" });
      applyCodexAuthStatus(payload);
      resetCodexLoginSession();
    } catch (error) {
      codexAuthError.set(errorMessage(error, "msg_delete_failed"));
    } finally {
      codexAuthBusy.set(false);
    }
  }

  /* ---------- the soul's choices ---------- */

  function applySoulPreset(id: string) {
    if (untracked(locked)) return;
    const preset = findSoulPreset(id);
    batch(() => {
      soulSelectionKind.set("preset");
      soulPresetId.set(preset.id);
      soulSelectionContent.set(preset.content);
    });
  }

  function selectCustomSoul() {
    if (untracked(locked)) return;
    const customSource = untracked(soulUsesCustomContent)
      ? untracked(loadedSoulRaw)
      : untracked(isCustomSoulSelected)
        ? untracked(soulSelectionContent)
        : buildCustomSoulDocument();
    batch(() => {
      soulSelectionKind.set("custom");
      soulPresetId.set("");
      soulSelectionContent.set(normalizeSoulDocument(customSource));
    });
  }

  function openSoulEditor() {
    if (untracked(locked)) return;
    const source = untracked(hasSoulSelection) ? untracked(soulSelectionContent) : buildCustomSoulDocument();
    batch(() => {
      soulSelectionContent.set(source);
      soulEditorDraft.set(source);
      soulEditMode.set(true);
    });
  }

  function cancelSoulEditor() {
    if (untracked(locked)) return;
    batch(() => {
      soulEditorDraft.set(untracked(soulSelectionContent));
      soulEditMode.set(false);
    });
  }

  /** Opens a step from the last page's list, to come back to it. */
  function editStage(stage: SetupStage) {
    void navigate(locationOf(setupStagePath(stage, routeEndpointRef()), setupEditQuery(untracked(currentRoute).query)));
  }

  function goPrevious() {
    if (untracked(saving)) return;
    if (untracked(previousIsConnection)) {
      const remote = serverAddress();
      // A remote server's session means nothing to the place chosen next.
      if (remote) {
        authState.clear();
        forgetSession();
      }
      reopenConnectionChoice();
      configureApiBase();
      void navigate(remote ? locationOf(REMOTE_SERVER_PATH, { server: remote }) : "/connection-choice", { replace: true });
      return;
    }
    const previous = untracked(previousStage);
    if (!previous) return;
    void navigate(locationOf(setupStagePath(previous, routeEndpointRef()), untracked(currentRoute).query));
  }

  function focusPersonaNameField() {
    if (untracked(routeStage) !== "persona") return;
    setTimeout(() => focusPersonaName?.(), 0);
  }

  function focusUserNameField() {
    if (untracked(routeStage) !== "user") return;
    setTimeout(() => focusUserName?.(), 0);
  }

  /* ---------- watchers ---------- */

  effect(() => {
    void currentRoute().fullPath;
    untracked(() => {
      routeSeq += 1;
      void openRoute();
    });
  });

  // The first field takes the focus once its value is there.
  effect(() => {
    if (loading() || loadFailed()) return;
    if (routeStage() === "persona") untracked(focusPersonaNameField);
    if (routeStage() === "user") untracked(focusUserNameField);
  });

  // Closing the Codex dialog abandons the sign-in.
  let codexDialogWasOpen = false;
  effect(() => {
    const open = codexAuthDialogOpen();
    untracked(() => {
      if (codexDialogWasOpen && !open) {
        resetCodexLoginSession();
        codexAuthError.set("");
      }
      codexDialogWasOpen = open;
    });
  });

  effect(() => {
    const visible = showCodexOAuthFields();
    untracked(() => {
      if (visible) {
        void loadCodexAuthStatus();
      } else {
        resetCodexLoginSession();
        codexAuthError.set("");
      }
    });
  });

  effect(() => {
    const visible = showXAIOAuthFields();
    untracked(() => {
      if (visible) void xai.loadXAIAuthStatus();
      else xai.resetXAIAuthFlow();
    });
  });

  return {
    // state
    loading,
    saving,
    locked,
    err,
    nextBlocked,
    saveConflict,
    profileImageUnknown,
    spriteTick,
    llmForm,
    personaForm,
    userNameDraft,
    setUserName,
    soulEditorDraft,
    setSoulDraft,
    soulPresetId,
    soulEditMode,
    personaProfileImageURL,
    personaProfileImageBusy,
    llmSecretFields,
    modelPickerOpen,
    modelPickerLoading,
    modelPickerError,
    modelPickerItems,
    apiBasePickerOpen,
    apiBasePickerItems,
    testConnectionOpen,
    testConnectionLoading,
    testConnectionError,
    testConnectionBenchmarks,
    testConnectionMeta,
    codexAuthLoading,
    codexAuthBusy,
    codexAuthError,
    codexAuthDialogOpen,
    codexAuthStatus,
    codexLoginSession,
    codexLoginVerificationURL,
    codexLoginUserCode,
    xai,
    // derived
    setupEndpointRef,
    routeStage,
    continueFromAppearance,
    stageMeta,
    stageTitle,
    stageIntro,
    stageKicker,
    progressSteps,
    showPrevious,
    inReentryMode,
    inOverviewEdit,
    loadFailed,
    providerItems,
    providerItem,
    providerManagedField,
    providerChoice,
    showCloudflareAccountField,
    showCodexOAuthFields,
    showXAIOAuthFields,
    providerHasAuthAction,
    showBedrockFields,
    showEndpointField,
    showCredentialFields,
    showOpenAICompatibleHelpers,
    credentialLabelKey,
    credentialPlaceholderKey,
    credentialHelp,
    credentialHelpParts,
    credentialHintPlainKey,
    codexAuthSummary,
    codexAuthButtonState,
    codexAuthNeedsLogin,
    codexAuthDisabled,
    codexAuthButtonTitle,
    codexLoginExpiresLabel,
    modelLookupDisabled,
    modelFill,
    llmFieldEnvName,
    isLLMFieldEnvManaged,
    llmFieldValue,
    llmFieldManagedDisplayValue,
    llmFieldManagedHeadline,
    llmSecretEditable,
    setupSecretRevealPath,
    llmSaveDisabled,
    testConnectionDisabled,
    personaSaveDisabled,
    userSaveDisabled,
    userNameError,
    soulSaveDisabled,
    soulPresetCards,
    selectedSoulCard,
    isCustomSoulSelected,
    customSoulCardIcon,
    doneStatusItems,
    // actions
    setLLMField,
    setPersonaField,
    setFocusPersonaName: (fn: () => void) => {
      focusPersonaName = fn;
    },
    setFocusUserName: (fn: () => void) => {
      focusUserName = fn;
    },
    saveUser,
    onProviderChange,
    openAPIBasePicker,
    applyAPIBaseOption,
    openModelPicker,
    applyModelOption,
    openTestConnection,
    runConnectionTest,
    openCodexAuthDialog,
    logoutCodexAuth,
    saveLLM,
    savePersona,
    savePersonaProfileImage,
    deletePersonaProfileImage,
    reloadPersonaProfileImage,
    profileImageLocked,
    fillRandomPersona,
    saveSoul,
    applySoulPreset,
    selectCustomSoul,
    openSoulEditor,
    cancelSoulEditor,
    goPrevious,
    editStage,
    enterChat,
    backToSettings,
    reloadStage,
    retryNext,
    openExternal,
  };
}

export type SetupState = ReturnType<typeof useSetup>;
export type { Signal };
