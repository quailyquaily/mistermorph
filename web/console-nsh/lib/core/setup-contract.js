import { cronTemplate, heartbeatTemplate, identityTemplate, soulTemplate } from "../generated/config-templates.js";
import { profileBenchmarkIds } from "./setup-benchmarks.js";

const SETUP_PROVIDER_NONE = "";
const SETUP_PROVIDER_OPENAI = "openai";
const SETUP_PROVIDER_MAGPIE = "magpie";
const SETUP_PROVIDER_CC_SWITCH = "cc_switch";
const SETUP_PROVIDER_OPENAI_CHAT_COMPATIBLE = "openai_chat_compatible";
const SETUP_PROVIDER_OPENAI_RESPONSE_COMPATIBLE = "openai_response_compatible";
const SETUP_PROVIDER_ANTHROPIC_COMPATIBLE = "anthropic_compatible";
const SETUP_PROVIDER_OPENAI_COMPATIBLE = SETUP_PROVIDER_OPENAI_CHAT_COMPATIBLE;
const SETUP_PROVIDER_GEMINI = "gemini";
const SETUP_PROVIDER_ANTHROPIC = "anthropic";
const SETUP_PROVIDER_BEDROCK = "bedrock";
const SETUP_PROVIDER_CLOUDFLARE = "cloudflare";
const SETUP_PROVIDER_OPENAI_CODEX = "openai_codex";
const SETUP_PROVIDER_XAI_OAUTH = "xai_oauth";
const SETUP_PROVIDER_XAI = "xai";
const SETUP_PROVIDER_META = "meta";
const SETUP_PROVIDER_DEEPSEEK = "deepseek";
const SETUP_PROVIDER_KIMI = "kimi";
const SETUP_PROVIDER_QWEN = "qwen";
const SETUP_PROVIDER_OPENROUTER = "openrouter";
const SETUP_PROVIDER_GROQ = "groq";
const SETUP_PROVIDER_SAKANA = "sakana";
const SETUP_PROVIDER_AIAPI_NETWORK = "aiapi_network";
const SETUP_PROVIDER_TYPESAFE = "typesafe";

const SETUP_PROVIDER_OPTIONS = [
  { title: "OpenAI", value: SETUP_PROVIDER_OPENAI, group: "api" },
  { title: "Magpie", value: SETUP_PROVIDER_MAGPIE, group: "local_gateway" },
  { title: "CC Switch", value: SETUP_PROVIDER_CC_SWITCH, group: "local_gateway" },
  { title: "OpenAI Codex", value: SETUP_PROVIDER_OPENAI_CODEX, group: "account" },
  { title: "xAI Grok OAuth", value: SETUP_PROVIDER_XAI_OAUTH, group: "account" },
  { title: "Google Gemini", value: SETUP_PROVIDER_GEMINI, group: "api" },
  { title: "Claude AI", value: SETUP_PROVIDER_ANTHROPIC, group: "api" },
  { title: "AWS Bedrock", value: SETUP_PROVIDER_BEDROCK, group: "api" },
  { title: "Cloudflare", value: SETUP_PROVIDER_CLOUDFLARE, group: "api" },
  { title: "xAI", value: SETUP_PROVIDER_XAI, group: "api" },
  { title: "Meta", value: SETUP_PROVIDER_META, group: "api" },
  { title: "Deepseek", value: SETUP_PROVIDER_DEEPSEEK, group: "api" },
  { title: "Kimi", value: SETUP_PROVIDER_KIMI, group: "api" },
  { title: "Qwen", value: SETUP_PROVIDER_QWEN, group: "api" },
  { title: "OpenRouter", value: SETUP_PROVIDER_OPENROUTER, group: "api" },
  { title: "Groq", value: SETUP_PROVIDER_GROQ, group: "api" },
  { title: "Sakana AI", value: SETUP_PROVIDER_SAKANA, group: "api" },
  { title: "AI API (aiapi.network)", value: SETUP_PROVIDER_AIAPI_NETWORK, group: "api" },
  { title: "OpenAI Chat Compatible", value: SETUP_PROVIDER_OPENAI_CHAT_COMPATIBLE, group: "compatible" },
  { title: "OpenAI Response Compatible", value: SETUP_PROVIDER_OPENAI_RESPONSE_COMPATIBLE, group: "compatible" },
  { title: "Claude AI Compatible", value: SETUP_PROVIDER_ANTHROPIC_COMPATIBLE, group: "compatible" },
  { title: "TypeSafe", value: SETUP_PROVIDER_TYPESAFE, group: "api" },
];

const SETUP_PROVIDER_UI_META = {
  [SETUP_PROVIDER_OPENAI]: { supportsModelLookup: true },
  [SETUP_PROVIDER_MAGPIE]: { supportsCustomAPIBase: true, supportsAPIKey: true, supportsModelLookup: true },
  [SETUP_PROVIDER_CC_SWITCH]: { supportsCustomAPIBase: true, supportsAPIKey: true, supportsModelLookup: true },
  // Signed in with the account, as xAI Grok OAuth: no API base or key of its own in the forms.
  // Its models are the account's, listed by the local Codex CLI.
  [SETUP_PROVIDER_OPENAI_CODEX]: { supportsModelLookup: true },
  [SETUP_PROVIDER_XAI_OAUTH]: {},
  [SETUP_PROVIDER_GEMINI]: { supportsModelLookup: true },
  [SETUP_PROVIDER_ANTHROPIC]: { supportsModelLookup: true },
  [SETUP_PROVIDER_BEDROCK]: {},
  [SETUP_PROVIDER_CLOUDFLARE]: { supportsModelLookup: true },
  [SETUP_PROVIDER_XAI]: { supportsModelLookup: true },
  [SETUP_PROVIDER_META]: { supportsModelLookup: true },
  [SETUP_PROVIDER_DEEPSEEK]: { supportsModelLookup: true },
  [SETUP_PROVIDER_KIMI]: { supportsModelLookup: true },
  // Alibaba Cloud Model Studio: each workspace has an address of its own, by region, so the API
  // base is asked for. Its docs name no route that lists models.
  [SETUP_PROVIDER_QWEN]: { requiresAPIBase: true, apiBasePlaceholder: "https://<workspace-id>.<region>.maas.aliyuncs.com/compatible-mode/v1" },
  [SETUP_PROVIDER_OPENROUTER]: { supportsModelLookup: true },
  [SETUP_PROVIDER_GROQ]: { supportsModelLookup: true },
  [SETUP_PROVIDER_SAKANA]: { supportsModelLookup: true },
  [SETUP_PROVIDER_AIAPI_NETWORK]: { supportsModelLookup: true },
  [SETUP_PROVIDER_OPENAI_CHAT_COMPATIBLE]: { requiresAPIBase: true, supportsModelLookup: true },
  [SETUP_PROVIDER_OPENAI_RESPONSE_COMPATIBLE]: { requiresAPIBase: true, supportsModelLookup: true },
  [SETUP_PROVIDER_ANTHROPIC_COMPATIBLE]: { requiresAPIBase: true, supportsModelLookup: true },
  // Evaluate only: a profile for the decision route, which cannot chat.
  [SETUP_PROVIDER_TYPESAFE]: { supportsCustomAPIBase: true, evaluateOnly: true },
};

const OPENAI_COMPATIBLE_API_BASE_OPTIONS = [
  {
    id: "openai",
    title: "OpenAI",
    baseURL: "https://api.openai.com",
    dashboardURL: "https://platform.openai.com/settings",
  },
  {
    id: "xai",
    title: "xAI",
    baseURL: "https://api.x.ai",
    dashboardURL: "https://console.x.ai/",
  },
  {
    id: "meta",
    title: "Meta",
    baseURL: "https://api.meta.ai/v1",
    dashboardURL: "https://dev.meta.ai/",
  },
  {
    id: "moonshot",
    title: "Kimi / Moonshot",
    baseURL: "https://api.moonshot.cn",
    dashboardURL: "https://platform.moonshot.cn/",
  },
  {
    id: "minimax",
    title: "MiniMax",
    baseURL: "https://api.minimaxi.com/v1",
    dashboardURL: "https://platform.minimaxi.com/",
  },
  {
    id: "zai",
    title: "GLM / Z.AI",
    baseURL: "https://api.z.ai/api/paas/v4",
    dashboardURL: "https://docs.z.ai/guides",
  },
  {
    id: "deepseek",
    title: "DeepSeek",
    baseURL: "https://api.deepseek.com",
    dashboardURL: "https://platform.deepseek.com/",
  },
  {
    id: "openrouter",
    title: "OpenRouter",
    baseURL: "https://openrouter.ai/api/v1",
    dashboardURL: "https://openrouter.ai/settings",
  },
  {
    id: "groq",
    title: "Groq",
    baseURL: "https://api.groq.com/openai/v1",
    dashboardURL: "https://console.groq.com/keys/",
  },
];

const DIRECT_PROVIDER_API_KEY_HELP = {
  [SETUP_PROVIDER_OPENAI]: {
    title: "OpenAI",
    url: "https://platform.openai.com/settings",
  },
  [SETUP_PROVIDER_GEMINI]: {
    title: "Google AI Studio",
    url: "https://ai.google.dev/gemini-api/docs/api-key",
  },
  [SETUP_PROVIDER_ANTHROPIC]: {
    title: "Anthropic Console",
    url: "https://console.anthropic.com/settings/keys",
  },
  [SETUP_PROVIDER_CLOUDFLARE]: {
    title: "Cloudflare Dashboard",
    url: "https://dash.cloudflare.com/profile/api-tokens",
  },
  [SETUP_PROVIDER_XAI]: {
    title: "xAI",
    url: "https://console.x.ai/",
  },
  [SETUP_PROVIDER_META]: {
    title: "Meta Model API",
    url: "https://dev.meta.ai/",
  },
  [SETUP_PROVIDER_DEEPSEEK]: {
    title: "DeepSeek",
    url: "https://platform.deepseek.com/",
  },
  [SETUP_PROVIDER_KIMI]: {
    title: "Kimi / Moonshot",
    url: "https://platform.moonshot.cn/",
  },
  [SETUP_PROVIDER_QWEN]: {
    title: "Alibaba Cloud Model Studio",
    url: "https://modelstudio.console.alibabacloud.com/model/settings/api-key",
  },
  [SETUP_PROVIDER_OPENROUTER]: {
    title: "OpenRouter",
    url: "https://openrouter.ai/settings",
  },
  [SETUP_PROVIDER_GROQ]: {
    title: "Groq",
    url: "https://console.groq.com/keys/",
  },
  [SETUP_PROVIDER_SAKANA]: {
    title: "Sakana AI",
    url: "https://console.sakana.ai/",
  },
  [SETUP_PROVIDER_AIAPI_NETWORK]: {
    title: "AI API (aiapi.network)",
    url: "https://aiapi.network/keys",
  },
};

const SETUP_REQUIRED_MARKDOWN_FILES = [
  { name: "HEARTBEAT.md", content: heartbeatTemplate },
  { name: "cron.yaml", content: cronTemplate },
  { name: "identity.yaml", content: identityTemplate },
  { name: "soul.md", content: soulTemplate },
];

function normalizeSetupProviderChoice(provider, options = {}) {
  const allowEmpty = options && options.allowEmpty === true;
  switch (String(provider || "").trim().toLowerCase()) {
    case "":
      return allowEmpty ? SETUP_PROVIDER_NONE : SETUP_PROVIDER_OPENAI_COMPATIBLE;
    case "openai_compatible":
    case SETUP_PROVIDER_OPENAI_CHAT_COMPATIBLE:
      return SETUP_PROVIDER_OPENAI_CHAT_COMPATIBLE;
    case "openai_resp":
    case SETUP_PROVIDER_OPENAI:
      return SETUP_PROVIDER_OPENAI;
    case SETUP_PROVIDER_OPENAI_RESPONSE_COMPATIBLE:
      return SETUP_PROVIDER_OPENAI_RESPONSE_COMPATIBLE;
    case SETUP_PROVIDER_MAGPIE:
      return SETUP_PROVIDER_MAGPIE;
    case SETUP_PROVIDER_CC_SWITCH:
      return SETUP_PROVIDER_CC_SWITCH;
    case SETUP_PROVIDER_GEMINI:
      return SETUP_PROVIDER_GEMINI;
    case SETUP_PROVIDER_ANTHROPIC:
      return SETUP_PROVIDER_ANTHROPIC;
    case SETUP_PROVIDER_BEDROCK:
      return SETUP_PROVIDER_BEDROCK;
    case SETUP_PROVIDER_CLOUDFLARE:
      return SETUP_PROVIDER_CLOUDFLARE;
    case SETUP_PROVIDER_OPENAI_CODEX:
      return SETUP_PROVIDER_OPENAI_CODEX;
    case SETUP_PROVIDER_XAI_OAUTH:
      return SETUP_PROVIDER_XAI_OAUTH;
    case SETUP_PROVIDER_XAI:
      return SETUP_PROVIDER_XAI;
    case SETUP_PROVIDER_META:
      return SETUP_PROVIDER_META;
    case SETUP_PROVIDER_DEEPSEEK:
      return SETUP_PROVIDER_DEEPSEEK;
    case SETUP_PROVIDER_KIMI:
      return SETUP_PROVIDER_KIMI;
    case SETUP_PROVIDER_QWEN:
      return SETUP_PROVIDER_QWEN;
    case SETUP_PROVIDER_OPENROUTER:
    case "open_router":
      return SETUP_PROVIDER_OPENROUTER;
    case SETUP_PROVIDER_GROQ:
      return SETUP_PROVIDER_GROQ;
    case SETUP_PROVIDER_SAKANA:
      return SETUP_PROVIDER_SAKANA;
    case SETUP_PROVIDER_AIAPI_NETWORK:
      return SETUP_PROVIDER_AIAPI_NETWORK;
    case SETUP_PROVIDER_TYPESAFE:
      return SETUP_PROVIDER_TYPESAFE;
    case "claude_compatible":
    case "claude_ai_compatible":
    case SETUP_PROVIDER_ANTHROPIC_COMPATIBLE:
      return SETUP_PROVIDER_ANTHROPIC_COMPATIBLE;
    default:
      return SETUP_PROVIDER_OPENAI_COMPATIBLE;
  }
}

function setupProviderRequiresAPIBase(choice) {
  const provider = normalizeSetupProviderChoice(choice, { allowEmpty: true });
  return SETUP_PROVIDER_UI_META[provider]?.requiresAPIBase === true;
}

/** The shape of the API base a provider asks for, "" when it has none of its own to show. */
function setupProviderAPIBasePlaceholder(choice) {
  const provider = normalizeSetupProviderChoice(choice, { allowEmpty: true });
  return SETUP_PROVIDER_UI_META[provider]?.apiBasePlaceholder || "";
}

function setupProviderSupportsCustomAPIBase(choice) {
  const provider = normalizeSetupProviderChoice(choice, { allowEmpty: true });
  const meta = SETUP_PROVIDER_UI_META[provider];
  return meta?.supportsCustomAPIBase === true || meta?.requiresAPIBase === true;
}

function setupProviderSupportsAPIKey(choice) {
  const provider = normalizeSetupProviderChoice(choice, { allowEmpty: true });
  return SETUP_PROVIDER_UI_META[provider]?.supportsAPIKey === true || setupProviderRequiresAPIKey(provider);
}

// The forms no longer offer Codex an API base and key of its own (the account signs in): a saved
// pair is cleared with the next save, so Codex never counts as using a key.
function setupOpenAICodexUsesAPIKey(endpoint, hasAPIKey) {
  void endpoint;
  void hasAPIKey;
  return false;
}

function setupProviderSupportsModelLookup(choice) {
  const provider = normalizeSetupProviderChoice(choice, { allowEmpty: true });
  return SETUP_PROVIDER_UI_META[provider]?.supportsModelLookup === true;
}

// Evaluate-only providers serve the decision route; they cannot run chats or the main loop.
function setupProviderEvaluateOnly(choice) {
  const provider = normalizeSetupProviderChoice(choice, { allowEmpty: true });
  return SETUP_PROVIDER_UI_META[provider]?.evaluateOnly === true;
}

// A profile's abilities as the form shows them: none means text, and Evaluate-only providers
// (TypeSafe) have only decision. raw is a list or a comma-separated string.
function setupProfileAbilities(choice, raw) {
  if (setupProviderEvaluateOnly(choice)) {
    return ["decision"];
  }
  const list = (Array.isArray(raw) ? raw : String(raw || "").split(","))
    .map((item) => String(item || "").trim().toLowerCase())
    .filter(Boolean);
  return list.length > 0 ? [...new Set(list)] : ["text"];
}

// A decision-only profile (decision without text, or TypeSafe) answers only Evaluate requests and
// serves only the decision route.
function setupProfileDecisionOnly(choice, raw) {
  const abilities = setupProfileAbilities(choice, raw);
  return abilities.includes("decision") && !abilities.includes("text");
}

// The benchmarks a profile runs (see profileBenchmarkIds).
function setupProfileBenchmarkIds(choice, raw) {
  return profileBenchmarkIds(setupProfileAbilities(choice, raw), setupProfileDecisionOnly(choice, raw));
}

function setupProviderRequiresAPIKey(choice) {
  const provider = normalizeSetupProviderChoice(choice, { allowEmpty: true });
  return ![
    SETUP_PROVIDER_MAGPIE,
    SETUP_PROVIDER_CC_SWITCH,
    SETUP_PROVIDER_CLOUDFLARE,
    SETUP_PROVIDER_BEDROCK,
    SETUP_PROVIDER_OPENAI_CODEX,
    SETUP_PROVIDER_XAI_OAUTH,
  ].includes(provider);
}

function resolveSetupAPIKeyHelp(choice, endpoint) {
  void endpoint;
  const normalizedChoice = normalizeSetupProviderChoice(choice, { allowEmpty: true });
  if (normalizedChoice === SETUP_PROVIDER_OPENAI_CODEX || normalizedChoice === SETUP_PROVIDER_XAI_OAUTH) {
    return null;
  }
  // A compatible provider's keys come from wherever its API base points: there is no page to name.
  return DIRECT_PROVIDER_API_KEY_HELP[normalizedChoice] || null;
}

export {
  OPENAI_COMPATIBLE_API_BASE_OPTIONS,
  SETUP_PROVIDER_NONE,
  SETUP_PROVIDER_AIAPI_NETWORK,
  SETUP_PROVIDER_ANTHROPIC,
  SETUP_PROVIDER_ANTHROPIC_COMPATIBLE,
  SETUP_PROVIDER_BEDROCK,
  SETUP_PROVIDER_CLOUDFLARE,
  SETUP_PROVIDER_DEEPSEEK,
  SETUP_PROVIDER_GEMINI,
  SETUP_PROVIDER_GROQ,
  SETUP_PROVIDER_KIMI,
  SETUP_PROVIDER_QWEN,
  SETUP_PROVIDER_META,
  SETUP_PROVIDER_MAGPIE,
  SETUP_PROVIDER_CC_SWITCH,
  SETUP_PROVIDER_OPENAI,
  SETUP_PROVIDER_OPENAI_CHAT_COMPATIBLE,
  SETUP_PROVIDER_OPENAI_CODEX,
  SETUP_PROVIDER_XAI_OAUTH,
  SETUP_PROVIDER_OPENAI_COMPATIBLE,
  SETUP_PROVIDER_OPENAI_RESPONSE_COMPATIBLE,
  SETUP_PROVIDER_OPENROUTER,
  SETUP_PROVIDER_OPTIONS,
  SETUP_PROVIDER_SAKANA,
  SETUP_PROVIDER_TYPESAFE,
  SETUP_PROVIDER_XAI,
  SETUP_REQUIRED_MARKDOWN_FILES,
  normalizeSetupProviderChoice,
  resolveSetupAPIKeyHelp,
  setupProviderEvaluateOnly,
  setupProfileAbilities,
  setupProfileBenchmarkIds,
  setupProfileDecisionOnly,
  setupProviderRequiresAPIBase,
  setupProviderAPIBasePlaceholder,
  setupProviderRequiresAPIKey,
  setupProviderSupportsCustomAPIBase,
  setupProviderSupportsAPIKey,
  setupProviderSupportsModelLookup,
  setupOpenAICodexUsesAPIKey,
};
