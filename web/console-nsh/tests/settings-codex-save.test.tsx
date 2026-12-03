import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

test("Models: saving Codex asks for sign-in, then succeeds after the account signs in", async () => {
  let saved: any = null;
  let loggedIn = false;
  const settings = {
    config_revision: "rev-1",
    llm: { inference_provider: "openai", model: "", profiles: [], fallback_profiles: [] },
    config_values: {},
    field_states: {},
  };
  const { app } = await openConsole({
    location: "/e/default/settings/agent",
    api: {
      "GET /settings/agent": { body: settings },
      "GET /auth/codex/status": () => ({ body: { status: { logged_in: loggedIn, access_token_present: loggedIn } } }),
      "POST /auth/codex/login/start": { body: { session_id: "codex-login", user_code: "CODEX-1" } },
      "PUT /settings/agent": (request) => {
        saved = request.json;
        return { body: { ...settings, llm: { ...settings.llm, ...saved.llm } } };
      },
    },
  });
  await app.waitFor("id:llm-provider-trigger");
  await app.press("id:llm-provider-trigger");
  await app.press("role:tab[Account Sign-in]");
  await app.press("text:OpenAI Codex");
  await app.type("id:llm-model", "gpt-5.2");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("id:settings-save-bar-failed");
  expect(app.shows("id:settings-agent-validation >> text:Sign in to use openai_codex.")).toBe(true);
  expect(saved).toBe(null);
  loggedIn = true;
  await app.press("id:llm-codex-auth");
  await app.waitFor("id:codex-auth-dialog");
  await app.waitFor("text:Signed in");
  await app.press("id:codex-auth-dialog >> label:Close");
  await app.waitFor("label:OpenAI Codex OAuth: Signed in");
  expect(app.shows("id:settings-agent-validation")).toBe(false);
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => saved !== null);
  expect(saved.llm.inference_provider).toBe("openai_codex");
  expect(saved.llm.model).toBe("gpt-5.2");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
});
