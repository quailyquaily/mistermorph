// What counts as a step of Setup that is set up already, from values as the servers have them. Setup
// goes past such a step on Next (setup-state.ts). Nothing here reads, writes or shows anything.
import {
  hasLLMFieldValue,
  isLLMFieldEnvManaged,
  llmFieldEnvValue,
  llmFieldValue,
} from "../../lib/core/llm-env-managed.js";
import {
  normalizeSetupProviderChoice,
  SETUP_PROVIDER_BEDROCK,
  SETUP_PROVIDER_CLOUDFLARE,
  SETUP_PROVIDER_OPENAI_CODEX,
  SETUP_PROVIDER_OPENAI_COMPATIBLE,
  SETUP_PROVIDER_XAI_OAUTH,
  setupProviderEvaluateOnly,
  setupProviderRequiresAPIBase,
  setupProviderRequiresAPIKey,
} from "../../lib/core/setup-contract.js";

export const LLM_FORM_FIELDS = [
  "provider",
  "endpoint",
  "model",
  "api_key",
  "bedrock_aws_key",
  "bedrock_aws_secret",
  "bedrock_region",
  "bedrock_model_arn",
  "cloudflare_api_token",
  "cloudflare_account_id",
] as const;
export type LLMFormField = (typeof LLM_FORM_FIELDS)[number];
export type LLMForm = Record<LLMFormField, string>;
export type SecretFields = Record<string, { configured?: boolean; editable?: boolean; source?: string }>;

/** A model form's values and what else counts as a value: the environment's, and a secret that is only said to be there. */
export interface LLMView {
  form: LLMForm;
  envManaged: Record<string, unknown>;
  secretFields: SecretFields;
}

const record = (value: any): Record<string, any> => (value && typeof value === "object" ? value : {});

export function emptyLLMForm(): LLMForm {
  return {
    provider: SETUP_PROVIDER_OPENAI_COMPATIBLE,
    endpoint: "",
    model: "",
    api_key: "",
    bedrock_aws_key: "",
    bedrock_aws_secret: "",
    bedrock_region: "",
    bedrock_model_arn: "",
    cloudflare_api_token: "",
    cloudflare_account_id: "",
  };
}

/** The form as a settings answer's `llm` fills it. */
export function llmFormFrom(llm: Record<string, unknown>): LLMForm {
  const form = Object.fromEntries(LLM_FORM_FIELDS.map((field) => [field, String(llm[field] || "").trim()])) as LLMForm;
  form.provider = normalizeSetupProviderChoice(llm.inference_provider || llm.provider, { allowEmpty: true });
  return form;
}

/** Whether the field has a value: typed or saved, the environment's, or a stored secret. */
export function llmViewHas(view: LLMView, field: string): boolean {
  return hasLLMFieldValue(view.form, view.envManaged, field) || view.secretFields?.[field]?.configured === true;
}

/** The provider in use. */
export function llmViewProvider(view: LLMView): string {
  const provider = isLLMFieldEnvManaged(view.envManaged, "inference_provider")
    ? llmFieldEnvValue(view.envManaged, "inference_provider")
    : llmFieldValue(view.form, view.envManaged, "provider");
  return normalizeSetupProviderChoice(provider, { allowEmpty: true });
}

/** The field that holds the provider's key. */
export const llmCredentialField = (provider: string): LLMFormField =>
  provider === SETUP_PROVIDER_CLOUDFLARE ? "cloudflare_api_token" : "api_key";

/** Whether the model form can be saved: every field its provider needs, but for its account's sign-in. */
export function llmViewComplete(view: LLMView): boolean {
  const has = (field: string) => llmViewHas(view, field);
  const provider = llmViewProvider(view);
  if ((provider === "" && !has("provider")) || !has("model")) return false;
  if (provider === SETUP_PROVIDER_BEDROCK) return has("bedrock_aws_key") && has("bedrock_aws_secret") && has("bedrock_region");
  if (provider === SETUP_PROVIDER_CLOUDFLARE) return has("cloudflare_account_id");
  if (provider === SETUP_PROVIDER_OPENAI_CODEX || provider === SETUP_PROVIDER_XAI_OAUTH) return true;
  return !setupProviderRequiresAPIKey(provider) || has("api_key");
}

/** Reads an account's sign-in status. */
export type AuthStatusReader = (path: "/auth/codex/status" | "/auth/xai/status") => Promise<any>;

/**
 * Whether a settings answer (GET /settings/agent) has a model set up that can be gone past: every
 * value its provider needs, and the sign-in of an account provider, which is asked for and waited for.
 * The form's own defaults are no choice, so a config with nothing saved has only what the environment sets.
 */
export async function isLLMConfigured(payload: any, readAuth: AuthStatusReader): Promise<boolean> {
  const saved = String(payload?.config_source || "defaults").trim() !== "defaults";
  const view: LLMView = {
    form: llmFormFrom(saved ? record(payload?.llm) : {}),
    envManaged: record(record(payload?.env_managed).llm),
    secretFields: record(record(payload?.secret_fields).llm),
  };
  const provider = llmViewProvider(view);
  if (provider === "" || setupProviderEvaluateOnly(provider) || !llmViewComplete(view)) return false;
  if (setupProviderRequiresAPIBase(provider) && !llmViewHas(view, "endpoint")) return false;
  if (provider === SETUP_PROVIDER_CLOUDFLARE && !llmViewHas(view, "cloudflare_api_token")) return false;
  if (provider !== SETUP_PROVIDER_OPENAI_CODEX && provider !== SETUP_PROVIDER_XAI_OAUTH) return true;
  const answer = await readAuth(provider === SETUP_PROVIDER_OPENAI_CODEX ? "/auth/codex/status" : "/auth/xai/status");
  const status = answer && typeof answer.status === "object" ? answer.status : answer;
  if (status?.logged_in !== true) return false;
  return provider === SETUP_PROVIDER_OPENAI_CODEX || status?.file_mode_ok !== false;
}

/** Whether a persona record (lib/core/persona-profile.js) has the name the persona step asks for. */
export function isPersonaConfigured(persona: any): boolean {
  return persona?.exists === true && String(persona?.profile?.name || "").trim() !== "";
}

/** Whether a persona record has a soul with words in it: an empty file is none. */
export function isSoulConfigured(persona: any): boolean {
  return persona?.soulExists === true && String(persona?.soul || "").trim() !== "";
}
