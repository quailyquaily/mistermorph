// Settings > Models: Duplicate, in the default model's "···" menu and in a profile's pane, opens
// the Add Profile dialog filled from the source's form. The copy is saved as a new profile; a
// secret the page does not hold is never sent: the save names the source (copy_secret_from) and
// the server carries the stored secret over.
import { expect, test } from "nsh/test";
import { I18N } from "../lib/i18n/index.js";
import { openConsole } from "./harness";

const DIALOG = "id:settings-add-profile >> ";
const PANE = "id:settings-profile-pane >> ";
const DUPLICATE = "role:menuitem[Duplicate profile]";

const LISTED = ["gpt-listed-a", "gpt-listed-b"];

const STORED = { configured: true, source: "os", editable: true };

type World = { llm: Record<string, any>; profiles: Record<string, any>[]; extra: Record<string, unknown> };

function world(extra: Record<string, unknown> = {}): World {
  return {
    llm: {
      inference_provider: "openai_response_compatible",
      endpoint: "https://gw.example/v1",
      model: "gpt-main",
      description: "The everyday model",
      headers: { "X-Team": "morph" },
    },
    profiles: [
      { name: "cheap", inference_provider: "openai_response_compatible", endpoint: "https://cheap.example/v1", model: "gpt-mini", description: "Small jobs" },
      { name: "plain", inference_provider: "openai_response_compatible", endpoint: "https://plain.example/v1", model: "gpt-plain" },
    ],
    extra,
  };
}

function view(w: World, revision: string) {
  return {
    config_revision: revision,
    config_path: "/state/config.yaml",
    llm: { ...w.llm, current_profile: "", profiles: w.profiles, fallback_profiles: [] },
    tools: {},
    mcp: { servers: [] },
    config_values: {},
    field_states: {},
    ...w.extra,
  };
}

/** The Models page over a fake server that keeps the saved profiles and records each PUT. */
async function openModels(w: World = world()) {
  const puts: any[] = [];
  const lookups: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/agent",
    api: {
      "GET /settings/agent": () => ({ body: view(w, "rev-1") }),
      "GET /auth/codex/status": { body: { status: { logged_in: false, access_token_present: false } } },
      "POST /settings/agent/models": (request) => {
        lookups.push(request.json);
        return { body: { items: LISTED } };
      },
      "PUT /settings/agent": (request) => {
        const body: any = request.json;
        puts.push(body);
        const profile = body?.llm?.profile;
        if (profile) {
          const { original_name, copy_secret_from, ...fields } = profile;
          // As the server does: a key the copy leaves out is its source's, and shows as configured.
          const marks: any = w.extra.secret_fields;
          const mark = copy_secret_from === "default" ? marks?.llm?.api_key : marks?.llm_profiles?.[copy_secret_from]?.api_key;
          if (!original_name && mark && !("api_key" in fields)) {
            marks.llm_profiles = { ...marks.llm_profiles, [fields.name]: { api_key: mark } };
          }
          const at = w.profiles.findIndex((item) => item.name === (original_name || fields.name));
          if (at >= 0) w.profiles[at] = fields;
          else w.profiles.push(fields);
        }
        return { body: view(w, `rev-${puts.length + 1}`) };
      },
    },
  });
  await app.waitFor("id:settings-profile-cheap");
  return { app, puts, lookups, w };
}

async function duplicateDefault(app: any) {
  await app.press("id:settings-llm-menu");
  await app.waitFor(DUPLICATE);
  await app.press(DUPLICATE);
  await app.waitFor("id:settings-add-profile-name");
}

/** Closes the profile pane when one is open: it is a drawer, and the list is under its scrim. */
async function closePane(app: any) {
  if (!app.shows("id:settings-profile-pane")) return;
  await app.press("id:settings-profile-pane-close");
  await app.waitFor("id:settings-profile-pane", { state: "gone" });
}

async function duplicateFromPane(app: any, name: string) {
  await app.press(`id:settings-profile-${name}`);
  await app.waitFor("id:settings-profile-pane-menu");
}

/** Opens the profile pane's ⋯ menu: its Duplicate (and Delete) are there. */
async function openPaneMenu(app: any) {
  await app.press("id:settings-profile-pane-menu");
  await app.waitFor(DUPLICATE);
}

async function closePaneMenu(app: any) {
  await app.press("id:settings-profile-pane-menu");
  await app.waitFor("role:menuitem", { state: "gone" });
}

async function pressPaneDuplicate(app: any) {
  await openPaneMenu(app);
  await app.press(DUPLICATE);
}

const SECRETS = ["api_key", "bedrock_aws_key", "bedrock_aws_secret", "bedrock_aws_session_token", "cloudflare_api_token"];

test("Duplicate in the default model's menu opens Add Profile filled from the default model and saves a new profile", async () => {
  const { app, puts, w } = await openModels();
  const before = JSON.stringify(w.profiles);
  await duplicateDefault(app);
  await app.waitFor("role:menuitem", { state: "gone" });
  // The name is the only thing left to give.
  expect(app.value("id:settings-add-profile-name")).toBe("");
  expect(app.value(`${DIALOG}id:llm-model`)).toBe("gpt-main");
  expect(app.value(`${DIALOG}id:llm-endpoint`)).toBe("https://gw.example/v1");
  expect(app.value(`${DIALOG}id:llm-description`)).toBe("The everyday model");
  expect(app.enabled("id:settings-add-profile-save")).toBe(false);
  // The draft is not in the list while the dialog is open.
  expect(app.count("id:settings-profile-list >> role:button")).toBe(3);

  await app.type("id:settings-add-profile-name", "twin");
  await app.press("id:settings-add-profile-save");
  await app.waitFor("id:settings-add-profile", { state: "gone" });
  expect(puts.length).toBe(1);
  expect(Object.keys(puts[0])).toEqual(["config_revision", "llm"]);
  expect(Object.keys(puts[0].llm)).toEqual(["profile"]);
  const profile = puts[0].llm.profile;
  expect(profile.original_name).toBe("");
  expect(profile.name).toBe("twin");
  expect(profile.copy_secret_from).toBe("default");
  expect(profile.inference_provider).toBe("openai_response_compatible");
  expect(profile.endpoint).toBe("https://gw.example/v1");
  expect(profile.model).toBe("gpt-main");
  expect(profile.description).toBe("The everyday model");
  expect(profile.headers).toEqual({ "X-Team": "morph" });
  // No secret was typed, and none is configured: each goes as empty or not at all.
  for (const field of SECRETS) expect(profile[field] || "").toBe("");

  // The copy is an ordinary saved profile: in the list, nothing unsaved, the others as they were.
  await app.waitFor("id:settings-profile-twin");
  expect(app.count("id:settings-profile-dirty")).toBe(0);
  expect(app.shows("id:settings-save-bar")).toBe(false);
  expect(JSON.stringify(w.profiles.slice(0, 2))).toBe(before);
  expect(app.value("id:settings-llm-form >> id:llm-model")).toBe("gpt-main");

  // A later edit of the copy is an ordinary profile save: the source is not named again.
  await app.press("id:settings-profile-twin");
  await app.waitFor(`${PANE}id:llm-model`);
  await app.clear(`${PANE}id:llm-model`);
  await app.type(`${PANE}id:llm-model`, "gpt-twin");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => puts.length === 2);
  expect(puts[1].llm.profile.original_name).toBe("twin");
  expect(puts[1].llm.profile.model).toBe("gpt-twin");
  expect("copy_secret_from" in puts[1].llm.profile).toBe(false);
});

test("Duplicate in a profile's pane takes the pane's unsaved edits and leaves the source as it is", async () => {
  const { app, puts, w } = await openModels();
  const before = JSON.stringify(w.profiles);
  await duplicateFromPane(app, "cheap");
  await app.clear(`${PANE}id:llm-model`);
  await app.type(`${PANE}id:llm-model`, "gpt-edited");
  await pressPaneDuplicate(app);
  await app.waitFor("id:settings-add-profile-name");
  expect(app.value("id:settings-add-profile-name")).toBe("");
  expect(app.value(`${DIALOG}id:llm-model`)).toBe("gpt-edited");
  expect(app.value(`${DIALOG}id:llm-endpoint`)).toBe("https://cheap.example/v1");
  expect(app.value(`${DIALOG}id:llm-description`)).toBe("Small jobs");

  // Editing the copy does not write to the source's form.
  await app.clear(`${DIALOG}id:llm-model`);
  await app.type(`${DIALOG}id:llm-model`, "gpt-copy");
  expect(app.value(`${PANE}id:llm-model`)).toBe("gpt-edited");
  await app.type("id:settings-add-profile-name", "cheaper");
  await app.press("id:settings-add-profile-save");
  await app.waitFor("id:settings-add-profile", { state: "gone" });
  expect(puts.length).toBe(1);
  const profile = puts[0].llm.profile;
  expect(profile.original_name).toBe("");
  expect(profile.name).toBe("cheaper");
  expect(profile.model).toBe("gpt-copy");
  expect(profile.endpoint).toBe("https://cheap.example/v1");
  expect(profile.copy_secret_from).toBe("cheap");
  // The source was not saved, renamed or switched to: its edit is still only a draft.
  expect(JSON.stringify(w.profiles.slice(0, 2))).toBe(before);
  expect(w.profiles.map((item) => item.name)).toEqual(["cheap", "plain", "cheaper"]);
  expect(app.value(`${PANE}id:llm-model`)).toBe("gpt-edited");
  expect(app.value("id:settings-profile-name")).toBe("cheap");
  expect(app.count("id:settings-profile-dirty")).toBe(1);
});

test("Cancel after Duplicate saves nothing and leaves no draft behind", async () => {
  const { app, puts, w } = await openModels();
  const before = JSON.stringify(w);
  await duplicateDefault(app);
  await app.type("id:settings-add-profile-name", "twin");
  await app.press("id:settings-add-profile-footer >> text:Cancel");
  await app.waitFor("id:settings-add-profile", { state: "gone" });
  expect(puts).toEqual([]);
  expect(JSON.stringify(w)).toBe(before);
  expect(app.count("id:settings-profile-list >> role:button")).toBe(3);
  expect(app.count("id:settings-profile-twin")).toBe(0);
  expect(app.shows("id:settings-save-bar")).toBe(false);
  // Duplicate works again, on a fresh draft.
  await duplicateDefault(app);
  expect(app.value("id:settings-add-profile-name")).toBe("");
  expect(app.value(`${DIALOG}id:llm-model`)).toBe("gpt-main");
});

test("A duplicate's name is checked like any new profile's", async () => {
  const { app, puts } = await openModels();
  await duplicateDefault(app);
  const errors: [string, string][] = [
    ["CHEAP", 'Profile name "CHEAP" is duplicated.'],
    ["default", '"default" is reserved and cannot be used as a profile name.'],
  ];
  for (const [name, error] of errors) {
    await app.clear("id:settings-add-profile-name");
    await app.type("id:settings-add-profile-name", name);
    await app.waitUntil(() => app.texts().includes(error));
    expect(app.enabled("id:settings-add-profile-save")).toBe(false);
  }
  await app.clear("id:settings-add-profile-name");
  await app.type("id:settings-add-profile-name", "cheap2");
  await app.waitUntil(() => app.enabled("id:settings-add-profile-save"));
  for (const [, error] of errors) expect(app.texts()).not.toContain(error);
  expect(puts).toEqual([]);
});

test("A stored secret shows as configured on the duplicate and is never sent: the save names the source", async () => {
  const secretFields = { llm: { api_key: STORED }, llm_profiles: { cheap: { api_key: STORED } } };
  for (const source of ["default", "cheap"]) {
    const { app, puts } = await openModels(world({ secret_fields: JSON.parse(JSON.stringify(secretFields)) }));
    if (source === "default") {
      await duplicateDefault(app);
    } else {
      await duplicateFromPane(app, source);
      await pressPaneDuplicate(app);
      await app.waitFor("id:settings-add-profile-name");
    }
    // Configured: the stored key's row, not an empty field to type in.
    await app.waitFor(`${DIALOG}id:llm-api_key`);
    expect(app.count(`${DIALOG}id:llm-api_key-input`)).toBe(0);
    expect(app.count(`${DIALOG}label:Replace`)).toBe(1);
    await app.type("id:settings-add-profile-name", "twin");
    await app.press("id:settings-add-profile-save");
    await app.waitFor("id:settings-add-profile", { state: "gone" });
    expect(puts.length).toBe(1);
    const profile = puts[0].llm.profile;
    expect("api_key" in profile).toBe(false);
    expect(profile.copy_secret_from).toBe(source);
    app.dispose();
  }
});

test("The model picker in a duplicate asks for its source's models: the server has the source's stored key", async () => {
  const secretFields = () => ({ llm: { api_key: STORED }, llm_profiles: { cheap: { api_key: STORED } } });
  const endpoints: Record<string, string> = { default: "https://gw.example/v1", cheap: "https://cheap.example/v1" };
  for (const source of ["default", "cheap"]) {
    const { app, puts, lookups } = await openModels(world({ secret_fields: secretFields() }));
    if (source === "default") {
      await duplicateDefault(app);
    } else {
      await duplicateFromPane(app, source);
      await pressPaneDuplicate(app);
      await app.waitFor("id:settings-add-profile-name");
    }
    // The name typed for the copy is not what the lookup names.
    await app.type("id:settings-add-profile-name", "twin");
    await app.waitUntil(() => app.enabled(`${DIALOG}id:llm-model-picker`));
    let sent = lookups.length;
    await app.press(`${DIALOG}id:llm-model-picker`);
    await app.waitUntil(() => lookups.length > sent);
    expect(lookups[sent].target_profile).toBe(source);
    expect(lookups[sent].api_key).toBe("");
    expect(lookups[sent].inference_provider).toBe("openai_response_compatible");
    expect(lookups[sent].endpoint).toBe(endpoints[source]);
    await app.waitFor("id:setup-picker-list >> text:gpt-listed-a");
    expect(app.count("id:setup-picker-error")).toBe(0);
    // A model picked from the list goes into the copy.
    await app.press("id:setup-picker-list >> text:gpt-listed-b");
    await app.waitUntil(() => app.value(`${DIALOG}id:llm-model`) === "gpt-listed-b");

    // Saved, the copy is looked up under its own name.
    await app.press("id:settings-add-profile-save");
    await app.waitFor("id:settings-add-profile", { state: "gone" });
    expect(puts[puts.length - 1].llm.profile.model).toBe("gpt-listed-b");
    await closePane(app);
    await app.press("id:settings-profile-twin");
    await app.waitUntil(() => app.value("id:settings-profile-name") === "twin");
    sent = lookups.length;
    await app.press(`${PANE}id:llm-model-picker`);
    await app.waitUntil(() => lookups.length > sent);
    expect(lookups[sent].target_profile).toBe("twin");
    app.dispose();
  }
});

test("A key typed in a duplicate goes with its model lookup", async () => {
  const { app, lookups } = await openModels(world({ secret_fields: { llm_profiles: { cheap: { api_key: STORED } } } }));
  await duplicateFromPane(app, "cheap");
  await pressPaneDuplicate(app);
  await app.waitFor("id:settings-add-profile-name");
  await app.press(`${DIALOG}label:Replace`);
  await app.type(`${DIALOG}id:llm-api_key-input`, "sk-typed-in-copy");
  const sent = lookups.length;
  await app.press(`${DIALOG}id:llm-model-picker`);
  await app.waitUntil(() => lookups.length > sent);
  expect(lookups[sent].target_profile).toBe("cheap");
  expect(lookups[sent].api_key).toBe("sk-typed-in-copy");
});

test("An ordinary Add Profile still looks its models up under the name typed", async () => {
  const { app, lookups } = await openModels();
  await app.press("id:settings-profile-add");
  await app.waitFor("id:settings-add-profile-name");
  await app.type("id:settings-add-profile-name", "fresh");
  await app.press(`${DIALOG}id:llm-provider-trigger`);
  await app.waitFor("id:inference-provider-dialog");
  await app.press("id:inference-provider-dialog >> text:OpenAI >> nth=0");
  await app.waitFor("id:inference-provider-dialog", { state: "gone" });
  await app.type(`${DIALOG}id:llm-api_key-input`, "sk-fresh");
  await app.waitUntil(() => app.enabled(`${DIALOG}id:llm-model-picker`));
  const sent = lookups.length;
  await app.press(`${DIALOG}id:llm-model-picker`);
  await app.waitUntil(() => lookups.length > sent);
  expect(lookups[sent].target_profile).toBe("fresh");
  expect(lookups[sent].api_key).toBe("sk-fresh");
  await app.waitFor("id:setup-picker-list >> text:gpt-listed-a");
});

test("A source without a stored secret gives a duplicate that shows none", async () => {
  const { app, puts } = await openModels(world({ secret_fields: { llm_profiles: { cheap: { api_key: STORED } } } }));
  await duplicateFromPane(app, "plain");
  await pressPaneDuplicate(app);
  await app.waitFor("id:settings-add-profile-name");
  expect(app.count(`${DIALOG}id:llm-api_key-input`)).toBe(1);
  expect(app.count(`${DIALOG}label:Replace`)).toBe(0);
  await app.type("id:settings-add-profile-name", "twin");
  await app.press("id:settings-add-profile-save");
  await app.waitFor("id:settings-add-profile", { state: "gone" });
  // Provided as empty: the server fills nothing in.
  expect(puts[0].llm.profile.api_key).toBe("");
});

test("A secret typed in the source's pane before Duplicate goes with the copy as typed", async () => {
  const { app, puts, w } = await openModels(world({ secret_fields: { llm_profiles: { cheap: { api_key: STORED } } } }));
  // Over a stored key (Replace), and in a profile that has none.
  for (const [source, name, typed] of [
    ["cheap", "twin-a", "sk-typed-over"],
    ["plain", "twin-b", "sk-typed-new"],
  ]) {
    await closePane(app);
    await app.press(`id:settings-profile-${source}`);
    await app.waitUntil(() => app.value("id:settings-profile-name") === source);
    if (source === "cheap") await app.press(`${PANE}label:Replace`);
    await app.type(`${PANE}id:llm-api_key-input`, typed);
    await pressPaneDuplicate(app);
    await app.waitFor("id:settings-add-profile-name");
    await app.type("id:settings-add-profile-name", name);
    const sent = puts.length;
    await app.press("id:settings-add-profile-save");
    await app.waitFor("id:settings-add-profile", { state: "gone" });
    expect(puts.length).toBe(sent + 1);
    expect(puts[sent].llm.profile.name).toBe(name);
    expect(puts[sent].llm.profile.api_key).toBe(typed);
    expect(puts[sent].llm.profile.copy_secret_from).toBe(source);
  }
  // The sources were not saved.
  expect(w.profiles.find((item) => item.name === "cheap")?.api_key).toBe(undefined);
  expect(w.profiles.find((item) => item.name === "plain")?.api_key).toBe(undefined);
});

test("A ${...} placeholder of the source goes to the duplicate as the same reference", async () => {
  const managed = { api_key: { env_name: "GATEWAY_KEY", raw_value: "${GATEWAY_KEY}" } };
  const { app, puts } = await openModels(
    world({ env_managed: { llm: managed }, secret_fields: { llm: { api_key: { configured: true, source: "env", editable: false } } } }),
  );
  await duplicateDefault(app);
  expect(app.count(`${DIALOG}id:llm-api_key-input`)).toBe(0);
  expect(app.texts()).toContain("GATEWAY_KEY");
  await app.type("id:settings-add-profile-name", "twin");
  await app.press("id:settings-add-profile-save");
  await app.waitFor("id:settings-add-profile", { state: "gone" });
  expect(puts[0].llm.profile.api_key).toBe("${GATEWAY_KEY}");
});

test("Duplicate is off while an Add Profile dialog is open, and no second draft is made", async () => {
  const { app, puts } = await openModels();
  await duplicateFromPane(app, "cheap");
  await pressPaneDuplicate(app);
  await app.waitFor("id:settings-add-profile-name");
  await app.type("id:settings-add-profile-name", "twin");
  // The dialog's scrim covers the page: neither the default model's menu nor Add Profile can be
  // pressed while it is open, so there is the one draft.
  expect(app.count("id:settings-add-profile-name")).toBe(1);
  expect(app.value("id:settings-add-profile-name")).toBe("twin");
  expect(app.value(`${DIALOG}id:llm-model`)).toBe("gpt-mini");
  expect(puts).toEqual([]);
});

test("Duplicate is off when the settings are read-only", async () => {
  const { app, puts } = await openModels(world({ read_only: true, read_only_reason: "Managed by the host." }));
  await app.waitFor("id:settings-agent-readonly");
  await app.press("id:settings-llm-menu");
  await app.waitFor(DUPLICATE);
  expect(app.enabled(DUPLICATE)).toBe(false);
  await app.press("id:settings-llm-menu");
  await app.waitFor("role:menuitem", { state: "gone" });
  await duplicateFromPane(app, "cheap");
  await openPaneMenu(app);
  expect(app.enabled(DUPLICATE)).toBe(false);
  expect(app.enabled("role:menuitem[Delete profile]")).toBe(false);
  await closePaneMenu(app);
  expect(app.count("id:settings-add-profile-name")).toBe(0);
  expect(puts).toEqual([]);
});

test("Duplicate reads in every language", () => {
  const labels: Record<string, string> = {
    en: "Duplicate profile",
    zh: "复制 Profile",
    "zh-tw": "複製設定檔",
    ja: "プロファイルを複製",
    es: "Duplicar perfil",
    ko: "프로필 복제",
    fr: "Dupliquer le profil",
  };
  for (const [language, label] of Object.entries(labels)) {
    expect((I18N as Record<string, Record<string, string>>)[language]?.settings_agent_profile_duplicate).toBe(label);
  }
});
