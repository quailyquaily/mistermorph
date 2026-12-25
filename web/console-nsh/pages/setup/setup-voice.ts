// Optional Voice Input (transcription) and Voice Output (speech) setup helpers.
// Transcription routes through `llm.routes.transcription` to a profile with `abilities: ["transcription"]`
// (canonically `ears`); speech routes through `llm.routes.speech` to a profile with `abilities: ["speech"]`
// (canonically `voice`), with shared timbre in `llm.speech.voice`.
import { routeFromValue, routeIsUnset } from "../../lib/core/model-routes.js";
import {
  normalizeSetupProviderChoice,
  SETUP_PROVIDER_CLOUDFLARE,
  SETUP_PROVIDER_OPENAI_COMPATIBLE,
  SETUP_PROVIDER_OPTIONS,
} from "../../lib/core/setup-contract.js";
import type { SetupPickerItem } from "../../components/settings/SetupPickerDialog";
import type { LLMView, SecretFields } from "./setup-configured";
import { llmViewHas, llmViewProvider } from "./setup-configured";
import { llmFieldValue as managedLLMFieldValue } from "../../lib/core/llm-env-managed.js";

export type VoiceSource = "reuse" | "custom";

export interface VoiceChannelDraft {
  enabled: boolean;
  source: VoiceSource;
  profileName: string;
  existingProfile: boolean;
  existingMatchesDefault: boolean;
  provider: string;
  endpoint: string;
  model: string;
  apiKey: string;
  cloudflareAccountId: string;
  cloudflareApiToken: string;
  secretFields: SecretFields;
}

export interface VoiceDraft {
  stt: VoiceChannelDraft;
  tts: VoiceChannelDraft;
  ttsVoice: string;
}

export const SPEECH_VOICE_OPTIONS = [
  "",
  "marin",
  "cedar",
  "alloy",
  "ash",
  "ballad",
  "coral",
  "echo",
  "sage",
  "shimmer",
  "verse",
] as const;

const STT_PROVIDER_VALUES = new Set(["openai", "groq", SETUP_PROVIDER_CLOUDFLARE, SETUP_PROVIDER_OPENAI_COMPATIBLE]);
const TTS_PROVIDER_VALUES = new Set(["openai", SETUP_PROVIDER_OPENAI_COMPATIBLE]);

export function normalizeVoiceProvider(raw: unknown): string {
  const normalized = normalizeSetupProviderChoice(String(raw || "").trim(), { allowEmpty: true });
  if (normalized === "openai_chat_compatible" || normalized === "openai_response_compatible") {
    return SETUP_PROVIDER_OPENAI_COMPATIBLE;
  }
  return normalized;
}

export function toInferenceProviderValue(provider: string): string {
  const normalized = normalizeVoiceProvider(provider);
  if (normalized === SETUP_PROVIDER_OPENAI_COMPATIBLE) return "openai_chat_compatible";
  return normalized;
}

export function canProviderTranscribe(provider: string): boolean {
  return STT_PROVIDER_VALUES.has(normalizeVoiceProvider(provider));
}

export function canProviderSpeak(provider: string): boolean {
  return TTS_PROVIDER_VALUES.has(normalizeVoiceProvider(provider));
}

export function sttProviderOptions() {
  return (SETUP_PROVIDER_OPTIONS as { title: string; value: string; group?: string; note?: string }[]).filter((item) =>
    STT_PROVIDER_VALUES.has(normalizeVoiceProvider(item.value)),
  );
}

export function ttsProviderOptions() {
  return (SETUP_PROVIDER_OPTIONS as { title: string; value: string; group?: string; note?: string }[]).filter((item) =>
    TTS_PROVIDER_VALUES.has(normalizeVoiceProvider(item.value)),
  );
}

export function defaultSTTModel(provider: string): string {
  switch (normalizeVoiceProvider(provider)) {
    case "groq":
      return "whisper-large-v3-turbo";
    case SETUP_PROVIDER_CLOUDFLARE:
      return "@cf/openai/whisper-large-v3-turbo";
    case SETUP_PROVIDER_OPENAI_COMPATIBLE:
      return "whisper-1";
    default:
      return "gpt-4o-mini-transcribe";
  }
}

export function defaultTTSModel(): string {
  return "gpt-realtime-2.1-mini";
}

export function sttPresetModelItems(provider: string): SetupPickerItem[] {
  const p = normalizeVoiceProvider(provider);
  const models =
    p === "groq"
      ? ["whisper-large-v3-turbo", "whisper-large-v3"]
      : p === SETUP_PROVIDER_CLOUDFLARE
        ? ["@cf/openai/whisper-large-v3-turbo", "@cf/openai/whisper"]
        : ["gpt-4o-mini-transcribe", "gpt-4o-transcribe", "whisper-1"];
  return models.map((id) => ({ id, title: id, value: id }));
}

export function ttsPresetModelItems(): SetupPickerItem[] {
  return [
    "gpt-realtime-2.1-mini",
    "gpt-realtime-2.1",
    "gpt-4o-mini-realtime-preview",
    "gpt-4o-realtime-preview",
  ].map((id) => ({ id, title: id, value: id }));
}

export function emptyVoiceChannelDraft(kind: "stt" | "tts", canReuse: boolean, defaultProvider: string): VoiceChannelDraft {
  const fallbackProvider = kind === "stt" ? "openai" : "openai";
  const reuseProvider = canReuse ? normalizeVoiceProvider(defaultProvider) : fallbackProvider;
  return {
    enabled: false,
    source: canReuse ? "reuse" : "custom",
    profileName: kind === "stt" ? "ears" : "voice",
    existingProfile: false,
    existingMatchesDefault: false,
    provider: fallbackProvider,
    endpoint: "",
    model: kind === "stt" ? defaultSTTModel(reuseProvider) : defaultTTSModel(),
    apiKey: "",
    cloudflareAccountId: "",
    cloudflareApiToken: "",
    secretFields: {},
  };
}

export function emptyVoiceDraft(): VoiceDraft {
  return {
    stt: emptyVoiceChannelDraft("stt", false, ""),
    tts: emptyVoiceChannelDraft("tts", false, ""),
    ttsVoice: "",
  };
}

export function isVoiceConfiguredInPayload(payload: any): boolean {
  const values = payload?.config_values && typeof payload.config_values === "object" ? payload.config_values : {};
  const stt = routeFromValue(values["llm.routes.transcription"]);
  const tts = routeFromValue(values["llm.routes.speech"]);
  return !routeIsUnset(stt) || !routeIsUnset(tts);
}

function defaultLLMConnection(view: LLMView) {
  const provider = normalizeVoiceProvider(llmViewProvider(view));
  const endpoint = String(managedLLMFieldValue(view.form, view.envManaged, "endpoint") || "").trim();
  const cloudflareAccountId = String(managedLLMFieldValue(view.form, view.envManaged, "cloudflare_account_id") || "").trim();
  return { provider, endpoint, cloudflareAccountId };
}

export function parseVoiceDraftFromPayload(payload: any, defaultView: LLMView): VoiceDraft {
  const values = payload?.config_values && typeof payload.config_values === "object" ? payload.config_values : {};
  const profiles: Record<string, any>[] = Array.isArray(payload?.llm?.profiles) ? payload.llm.profiles : [];
  const profileSecretsRoot =
    payload?.secret_fields?.llm_profiles && typeof payload.secret_fields.llm_profiles === "object"
      ? payload.secret_fields.llm_profiles
      : {};
  const def = defaultLLMConnection(defaultView);
  const canReuseSTT = canProviderTranscribe(def.provider);
  const canReuseTTS = canProviderSpeak(def.provider);

  const buildChannel = (kind: "stt" | "tts", routeRaw: unknown, canReuse: boolean): VoiceChannelDraft => {
    const canonicalName = kind === "stt" ? "ears" : "voice";
    const route = routeFromValue(routeRaw);
    const routedName = route.mode === "profile" && route.profile && route.profile !== "default" ? route.profile : "";
    const targetName = routedName || canonicalName;
    const found = profiles.find((item) => String(item?.name || "").trim() === targetName) || null;
    const secrets: SecretFields =
      found && profileSecretsRoot[targetName] && typeof profileSecretsRoot[targetName] === "object"
        ? profileSecretsRoot[targetName]
        : {};
    if (!found) {
      return {
        ...emptyVoiceChannelDraft(kind, canReuse, def.provider),
        enabled: false,
        profileName: targetName,
      };
    }
    const foundProvider = normalizeVoiceProvider(found.inference_provider || found.provider);
    const foundEndpoint = String(found.endpoint || "").trim();
    const foundCfAccount = String(found.cloudflare_account_id || "").trim();
    const matchesDefault =
      canReuse &&
      foundProvider === def.provider &&
      foundEndpoint === def.endpoint &&
      (foundProvider !== SETUP_PROVIDER_CLOUDFLARE || foundCfAccount === def.cloudflareAccountId);
    const source: VoiceSource = matchesDefault ? "reuse" : "custom";
    const supportedCustomProvider =
      (kind === "stt" ? canProviderTranscribe(foundProvider) : canProviderSpeak(foundProvider)) ? foundProvider : "openai";
    return {
      enabled: Boolean(routedName),
      source,
      profileName: targetName,
      existingProfile: true,
      existingMatchesDefault: matchesDefault,
      provider: supportedCustomProvider,
      endpoint: matchesDefault ? "" : foundEndpoint,
      model:
        String(found.model || "").trim() ||
        (kind === "stt" ? defaultSTTModel(matchesDefault ? def.provider : supportedCustomProvider) : defaultTTSModel()),
      apiKey: "",
      cloudflareAccountId: matchesDefault ? "" : foundCfAccount,
      cloudflareApiToken: "",
      secretFields: secrets,
    };
  };

  return {
    stt: buildChannel("stt", values["llm.routes.transcription"], canReuseSTT),
    tts: buildChannel("tts", values["llm.routes.speech"], canReuseTTS),
    ttsVoice: typeof values["llm.speech.voice"] === "string" ? values["llm.speech.voice"].trim() : "",
  };
}

export function voiceChannelComplete(channel: VoiceChannelDraft, kind: "stt" | "tts", defaultView: LLMView): boolean {
  if (!channel.enabled) return true;
  if (String(channel.model || "").trim() === "") return false;
  const def = defaultLLMConnection(defaultView);
  const canReuse = kind === "stt" ? canProviderTranscribe(def.provider) : canProviderSpeak(def.provider);
  if (channel.source === "reuse") {
    if (!canReuse) return false;
    if (def.provider === SETUP_PROVIDER_OPENAI_COMPATIBLE && def.endpoint === "") return false;
    if (def.provider === SETUP_PROVIDER_CLOUDFLARE) {
      return def.cloudflareAccountId !== "" && llmViewHas(defaultView, "cloudflare_api_token");
    }
    return llmViewHas(defaultView, "api_key");
  }
  const provider = normalizeVoiceProvider(channel.provider);
  if (!(kind === "stt" ? canProviderTranscribe(provider) : canProviderSpeak(provider))) return false;
  if (provider === SETUP_PROVIDER_OPENAI_COMPATIBLE && String(channel.endpoint || "").trim() === "") return false;
  if (provider === SETUP_PROVIDER_CLOUDFLARE) {
    const hasToken =
      String(channel.cloudflareApiToken || "").trim() !== "" || channel.secretFields?.cloudflare_api_token?.configured === true;
    return String(channel.cloudflareAccountId || "").trim() !== "" && hasToken;
  }
  return String(channel.apiKey || "").trim() !== "" || channel.secretFields?.api_key?.configured === true;
}

export function isVoiceDraftComplete(draft: VoiceDraft, defaultView: LLMView): boolean {
  return voiceChannelComplete(draft.stt, "stt", defaultView) && voiceChannelComplete(draft.tts, "tts", defaultView);
}

export function serializeVoiceSnapshot(draft: VoiceDraft): string {
  const norm = (c: VoiceChannelDraft) =>
    !c.enabled
      ? { enabled: false }
      : {
          enabled: true,
          source: c.source,
          profileName: c.profileName,
          provider: c.source === "reuse" ? "" : normalizeVoiceProvider(c.provider),
          endpoint: c.source === "reuse" ? "" : String(c.endpoint || "").trim(),
          model: String(c.model || "").trim(),
          apiKey: c.source === "reuse" ? "" : String(c.apiKey || "").trim(),
          cloudflareAccountId: c.source === "reuse" ? "" : String(c.cloudflareAccountId || "").trim(),
          cloudflareApiToken: c.source === "reuse" ? "" : String(c.cloudflareApiToken || "").trim(),
        };
  return JSON.stringify({
    stt: norm(draft.stt),
    tts: norm(draft.tts),
    ttsVoice: draft.tts.enabled ? String(draft.ttsVoice || "").trim() : "",
  });
}

export interface VoiceProfileStep {
  deleteProfile?: string;
  profile?: Record<string, unknown>;
}

export interface VoiceTestRequestItem {
  benchmarkId: "transcription" | "speech";
  provider: string;
  apiBase: string;
  model: string;
  body: { target_profile?: string; llm: Record<string, unknown> };
}

export function buildVoiceTestPlan(draft: VoiceDraft, defaultView: LLMView): VoiceTestRequestItem[] {
  const def = defaultLLMConnection(defaultView);
  const out: VoiceTestRequestItem[] = [];

  const add = (c: VoiceChannelDraft, ability: "transcription" | "speech") => {
    if (!c.enabled) return;
    const model = String(c.model || "").trim();
    if (c.source === "reuse") {
      const llm: Record<string, unknown> = {
        abilities: [ability],
        inference_provider: toInferenceProviderValue(def.provider),
        endpoint: def.provider === SETUP_PROVIDER_OPENAI_COMPATIBLE ? def.endpoint : "",
        model,
      };
      if (def.provider === SETUP_PROVIDER_CLOUDFLARE) {
        if (def.cloudflareAccountId) llm.cloudflare_account_id = def.cloudflareAccountId;
        const typedToken = String(defaultView.form.cloudflare_api_token || "").trim();
        if (typedToken) llm.cloudflare_api_token = typedToken;
      } else {
        const typedKey = String(defaultView.form.api_key || "").trim();
        if (typedKey) llm.api_key = typedKey;
      }
      out.push({
        benchmarkId: ability,
        provider: def.provider,
        apiBase: def.provider === SETUP_PROVIDER_OPENAI_COMPATIBLE ? def.endpoint : "",
        model,
        body: { llm },
      });
      return;
    }

    const provider = normalizeVoiceProvider(c.provider);
    const endpoint = provider === SETUP_PROVIDER_OPENAI_COMPATIBLE ? String(c.endpoint || "").trim() : "";
    const fields: Record<string, unknown> = {
      abilities: [ability],
      inference_provider: toInferenceProviderValue(provider),
      endpoint,
      model,
    };
    if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      const acct = String(c.cloudflareAccountId || "").trim();
      if (acct) fields.cloudflare_account_id = acct;
      const token = String(c.cloudflareApiToken || "").trim();
      if (token) fields.cloudflare_api_token = token;
    } else {
      const key = String(c.apiKey || "").trim();
      if (key) fields.api_key = key;
    }

    if (c.existingProfile && c.profileName) {
      out.push({
        benchmarkId: ability,
        provider,
        apiBase: endpoint,
        model,
        body: {
          target_profile: c.profileName,
          llm: { profiles: [{ name: c.profileName, ...fields }] },
        },
      });
      return;
    }
    out.push({
      benchmarkId: ability,
      provider,
      apiBase: endpoint,
      model,
      body: { llm: fields },
    });
  };

  add(draft.stt, "transcription");
  add(draft.tts, "speech");
  return out;
}

export function buildVoiceSavePlan(
  draft: VoiceDraft,
  defaultView: LLMView,
): { profileSteps: VoiceProfileStep[]; configChanges: Record<string, unknown> } {
  const def = defaultLLMConnection(defaultView);
  const steps: VoiceProfileStep[] = [];

  const planChannel = (c: VoiceChannelDraft, ability: "transcription" | "speech") => {
    if (!c.enabled) return;
    const name = c.profileName || (ability === "transcription" ? "ears" : "voice");
    if (c.source === "reuse") {
      // `copy_secret_from: "default"` applies when creating a profile (`original_name === ""`).
      // If an older profile under `name` used a different provider/secret, remove it first so the recreated profile inherits `default`'s secret cleanly.
      const needsRecreate = c.existingProfile && !c.existingMatchesDefault;
      if (needsRecreate) steps.push({ deleteProfile: name });
      const creating = !c.existingProfile || needsRecreate;
      steps.push({
        profile: {
          original_name: creating ? "" : name,
          ...(creating ? { copy_secret_from: "default" } : {}),
          name,
          abilities: [ability],
          inference_provider: toInferenceProviderValue(def.provider),
          endpoint: def.provider === SETUP_PROVIDER_OPENAI_COMPATIBLE ? def.endpoint : "",
          cloudflare_account_id: def.provider === SETUP_PROVIDER_CLOUDFLARE ? def.cloudflareAccountId : "",
          model: String(c.model || "").trim(),
        },
      });
      return;
    }
    const provider = normalizeVoiceProvider(c.provider);
    const profile: Record<string, unknown> = {
      original_name: c.existingProfile ? name : "",
      name,
      abilities: [ability],
      inference_provider: toInferenceProviderValue(provider),
      endpoint: provider === SETUP_PROVIDER_OPENAI_COMPATIBLE ? String(c.endpoint || "").trim() : "",
      cloudflare_account_id: provider === SETUP_PROVIDER_CLOUDFLARE ? String(c.cloudflareAccountId || "").trim() : "",
      model: String(c.model || "").trim(),
    };
    if (provider === SETUP_PROVIDER_CLOUDFLARE) {
      const token = String(c.cloudflareApiToken || "").trim();
      if (token !== "" || c.secretFields?.cloudflare_api_token?.configured !== true) {
        profile.cloudflare_api_token = token;
      }
      profile.api_key = "";
    } else {
      const key = String(c.apiKey || "").trim();
      if (key !== "" || c.secretFields?.api_key?.configured !== true) {
        profile.api_key = key;
      }
      profile.cloudflare_api_token = "";
    }
    steps.push({ profile });
  };

  planChannel(draft.stt, "transcription");
  planChannel(draft.tts, "speech");

  const sttName = draft.stt.profileName || "ears";
  const ttsName = draft.tts.profileName || "voice";
  const configChanges: Record<string, unknown> = {
    "llm.routes.transcription": draft.stt.enabled ? { profile: sttName } : {},
    "llm.routes.speech": draft.tts.enabled ? { profile: ttsName } : {},
  };
  if (draft.tts.enabled) {
    configChanges["llm.speech.voice"] = String(draft.ttsVoice || "").trim();
  }
  return { profileSteps: steps, configChanges };
}
