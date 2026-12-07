import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

// config.yaml as the template leaves it: unset ${...} placeholders for the key and the Cloudflare token.
const PLACEHOLDERS = {
  api_key: { env_name: "OPENAI_API_KEY", raw_value: "${OPENAI_API_KEY}" },
  cloudflare_api_token: { env_name: "CLOUDFLARE_API_TOKEN", raw_value: "${CLOUDFLARE_API_TOKEN}" },
};

const COMPATIBLE = {
  inference_provider: "openai_response_compatible",
  endpoint: "",
  model: "gpt-5.5",
};

function agentSettings(profiles: any[]) {
  return {
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    llm: { ...COMPATIBLE, current_profile: "", profiles, fallback_profiles: [] },
    env_managed: { llm: PLACEHOLDERS, llm_profiles: { backup: PLACEHOLDERS } },
    tools: {},
    mcp: { servers: [] },
    config_values: {},
    field_states: {},
  };
}

async function openModels(profiles: any[]) {
  const puts: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/agent",
    api: {
      "GET /settings/agent": { body: agentSettings(profiles) },
      "GET /auth/codex/status": { body: { status: { logged_in: true, access_token_present: true } } },
      "PUT /settings/agent": (request) => {
        puts.push(request.json);
        return { body: agentSettings(profiles) };
      },
    },
  });
  await app.waitFor("id:settings-llm-form");
  return { app, puts };
}

const ACCOUNT_CREDENTIALS = [
  "api_key",
  "cloudflare_api_token",
  "cloudflare_account_id",
  "bedrock_aws_key",
  "bedrock_aws_secret",
  "bedrock_region",
  "bedrock_model_arn",
];

test("Models: switching to Codex does not clear the placeholders config.yaml keeps for unused credentials", async () => {
  const { app, puts } = await openModels([]);
  await app.press("id:llm-provider-trigger");
  await app.press("role:tab[Account Sign-in]");
  await app.press("text:OpenAI Codex");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > 0);
  const llm = puts[puts.length - 1].llm;
  expect(llm.inference_provider).toBe("openai_codex");
  // Managed: left out, so the server keeps them as they are.
  expect("api_key" in llm).toBe(false);
  expect("cloudflare_api_token" in llm).toBe(false);
  // Not managed: still cleared.
  for (const field of ACCOUNT_CREDENTIALS.filter((name) => !(name in PLACEHOLDERS))) expect(llm[field]).toBe("");
});

test("Models: switching a profile to Codex does not clear its placeholders either", async () => {
  const { app, puts } = await openModels([{ name: "backup", ...COMPATIBLE, headers: {} }]);
  await app.press("id:settings-profile-backup");
  await app.waitFor("id:settings-profile-pane");
  await app.press("id:settings-profile-pane >> id:llm-provider-trigger");
  await app.press("role:tab[Account Sign-in]");
  await app.press("text:OpenAI Codex");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length > 0);
  const profile = puts[puts.length - 1].llm.profile;
  expect(profile.inference_provider).toBe("openai_codex");
  expect("api_key" in profile).toBe(false);
  expect("cloudflare_api_token" in profile).toBe(false);
  for (const field of ACCOUNT_CREDENTIALS.filter((name) => !(name in PLACEHOLDERS))) expect(profile[field]).toBe("");
});
