import aiapiNetworkLogo from "../../assets/model-vendors/aiapi-network.svg";
import bedrockLogo from "../../assets/model-vendors/amazon-bedrock.svg";
import claudeLogo from "../../assets/model-vendors/claude.svg";
import cloudflareLogo from "../../assets/model-vendors/cloudflare.svg";
import deepseekLogo from "../../assets/model-vendors/deepseek.png";
import geminiLogo from "../../assets/model-vendors/gemini.png";
import groqLogo from "../../assets/model-vendors/groq.svg";
import kimiLogo from "../../assets/model-vendors/kimi.svg";
import magpieLogo from "../../assets/model-vendors/magpie.svg";
import ccSwitchLogo from "../../assets/model-vendors/cc-switch.svg";
import metaLogo from "../../assets/model-vendors/meta.svg";
import qwenLogo from "../../assets/model-vendors/qwen.svg";
import openAILogo from "../../assets/model-vendors/openai.svg";
import openRouterLogo from "../../assets/model-vendors/openrouter.svg";
import sakanaLogo from "../../assets/model-vendors/sakana.svg";
import typeSafeLogo from "../../assets/model-vendors/typesafe.svg";
import xAILogo from "../../assets/model-vendors/xai.svg";

const INFERENCE_PROVIDER_LOGOS = {
  openai: { src: openAILogo, className: "is-openai" },
  magpie: { src: magpieLogo, className: "is-magpie" },
  cc_switch: { src: ccSwitchLogo, className: "is-cc-switch" },
  openai_codex: { src: openAILogo, className: "is-openai" },
  xai_oauth: { src: xAILogo, className: "is-xai" },
  gemini: { src: geminiLogo, className: "is-gemini" },
  anthropic: { src: claudeLogo, className: "is-claude" },
  bedrock: { src: bedrockLogo, className: "is-bedrock" },
  cloudflare: { src: cloudflareLogo, className: "is-cloudflare" },
  xai: { src: xAILogo, className: "is-xai" },
  deepseek: { src: deepseekLogo, className: "is-deepseek" },
  kimi: { src: kimiLogo, className: "is-kimi" },
  qwen: { src: qwenLogo, className: "is-qwen" },
  meta: { src: metaLogo, className: "is-meta" },
  openrouter: { src: openRouterLogo, className: "is-openrouter" },
  groq: { src: groqLogo, className: "is-groq" },
  sakana: { src: sakanaLogo, className: "is-sakana" },
  aiapi_network: { src: aiapiNetworkLogo, className: "is-aiapi-network" },
  openai_chat_compatible: { src: openAILogo, className: "is-openai" },
  openai_response_compatible: { src: openAILogo, className: "is-openai" },
  anthropic_compatible: { src: claudeLogo, className: "is-claude" },
  // The names the config also takes for it (normalizeSetupProviderChoice).
  claude_compatible: { src: claudeLogo, className: "is-claude" },
  claude_ai_compatible: { src: claudeLogo, className: "is-claude" },
  typesafe: { src: typeSafeLogo, className: "is-typesafe" },
};

export function inferenceProviderLogo(value) {
  const provider = String(value || "")
    .trim()
    .toLowerCase();
  return INFERENCE_PROVIDER_LOGOS[provider] || { src: "", className: "is-fallback" };
}
