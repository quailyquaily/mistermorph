// MCP (the `mcp` section, /settings/mcp): the agent's MCP servers alone, under the title "MCP".
// Load skills is the Skills section's (tests/skills.test.tsx). A server saves from its pane through the
// page's save bar, as `mcp` alone; the Tools page saves its tools alone.
import { expect, test } from "nsh/test";
import { type ApiHandler, openConsole } from "./harness";

const GITHUB = { name: "github", enable: true, type: "http", url: "https://mcp.github.example/mcp", headers: {} };

function agentSettings(options: { servers?: unknown[]; readOnly?: boolean } = {}) {
  return {
    config_revision: "rev-1",
    config_path: "/state/config.yaml",
    ...(options.readOnly ? { read_only: true, read_only_reason: "Managed by the host." } : {}),
    llm: { inference_provider: "openai", model: "gpt-5.2", current_profile: "", profiles: [], fallback_profiles: [] },
    tools: { write_file: { enabled: true }, bash: { enabled: true }, agent_name_set: "scientists" },
    skills: { enabled: true, load: ["weather"], loaded: [], available: [] },
    mcp: { servers: options.servers ?? [] },
    config_values: {},
    field_states: {},
  };
}

/** A runtime that keeps the MCP servers saved to it, and every PUT body. */
function runtime(initial: { servers?: unknown[]; readOnly?: boolean } = {}) {
  const saved = { servers: initial.servers ?? [] };
  const puts: any[] = [];
  const current = () => agentSettings({ servers: saved.servers, readOnly: initial.readOnly });
  const api: Record<string, ApiHandler> = {
    "GET /settings/agent": () => ({ body: current() }),
    "PUT /settings/agent": (request) => {
      puts.push(request.json);
      if (request.json.mcp) saved.servers = request.json.mcp.servers;
      return { body: current() };
    },
  };
  return { api, puts, saved };
}

const open = (api: Record<string, ApiHandler>, location = "/e/default/settings/mcp", kv?: Record<string, string>) =>
  openConsole({ location, api, kv });

for (const lang of ["en", "zh", "ja"]) {
  test(`${lang}: the section and its card say MCP, and Load skills is not there`, async () => {
    const { app } = await open(runtime().api, "/e/default/settings/mcp", { "quail-language": lang });
    await app.waitFor("id:mcp-add");
    expect(app.shows("id:settings-section-mcp >> text:MCP")).toBe(true);
    expect(app.shows("id:settings-mcp >> text:MCP")).toBe(true);
    expect(app.shows("text:SKILLs & MCP")).toBe(false);
    expect(app.shows("id:settings-skills-enabled")).toBe(false);
    expect(app.shows("id:settings-save-bar")).toBe(false);
  });
}

test("a server is added from the pane and saved from the save bar, as the servers alone", async () => {
  const rt = runtime();
  const { app } = await open(rt.api);
  await app.waitFor("No MCP servers");
  await app.press("id:mcp-add");
  await app.waitFor("id:mcp-pane");
  await app.type("id:mcp-name", "files");
  await app.type("id:mcp-command", "npx");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => rt.puts.length === 1);
  expect(rt.puts[0].skills).toBeUndefined();
  expect(rt.puts[0].tools).toBeUndefined();
  expect(rt.puts[0].mcp.servers.map((server: { name: string }) => server.name)).toEqual(["files"]);
  await app.waitFor("text:npx");

  // The new server's pane stays open; an edit there saves again.
  expect(app.value("id:mcp-command")).toBe("npx");
  await app.clear("id:mcp-command");
  await app.type("id:mcp-command", "uvx");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => rt.puts.length === 2);
  expect(rt.puts[1].mcp.servers[0].command).toBe("uvx");
  await app.waitFor("id:settings-save-bar", { state: "gone" });
});

test("a server's switch saves at once", async () => {
  const rt = runtime({ servers: [GITHUB] });
  const { app } = await open(rt.api);
  await app.waitFor("text:https://mcp.github.example/mcp");
  await app.press("id:mcp-enable-0");
  await app.waitUntil(() => rt.puts.length === 1);
  expect(rt.puts[0].mcp.servers[0].enable).toBe(false);
  expect(rt.puts[0].skills).toBeUndefined();
});

test("a saved server is removed from its pane's menu; a new one has nothing to remove", async () => {
  const rt = runtime({ servers: [GITHUB] });
  const { app } = await open(rt.api);
  await app.waitFor("text:https://mcp.github.example/mcp");
  await app.press("id:mcp-add");
  await app.waitFor("id:mcp-pane");
  expect(app.shows("id:mcp-pane-menu")).toBe(false);
  await app.press("id:mcp-pane-close");
  await app.waitFor("id:mcp-pane", { state: "gone" });

  await app.press("text:github");
  await app.waitFor("id:mcp-pane");
  // Nothing is changed: nothing to save.
  expect(app.shows("id:settings-save-bar")).toBe(false);
  // Removing asks first; Cancel leaves the server.
  await app.press("id:mcp-pane-menu");
  await app.press("role:menuitem[Remove]");
  await app.waitFor("text:Remove github?");
  await app.press("id:dialog-action-cancel");
  await app.waitFor("id:mcp-remove-dialog", { state: "gone" });
  expect(rt.puts.length).toBe(0);
  await app.press("id:mcp-pane-menu");
  await app.press("role:menuitem[Remove]");
  await app.press("id:dialog-action-remove");
  await app.waitUntil(() => rt.puts.length === 1);
  expect(rt.puts[0].mcp.servers).toEqual([]);
  await app.waitFor("id:mcp-pane", { state: "gone" });
  await app.waitFor("No MCP servers");
});

test("read-only settings: the servers are shown but cannot change", async () => {
  const { app } = await open(runtime({ servers: [GITHUB], readOnly: true }).api);
  await app.waitFor("text:Managed by the host.");
  expect(app.enabled("id:mcp-add")).toBe(false);
  expect(app.enabled("id:mcp-enable-0")).toBe(false);
});

test("the Tools page saves its tools alone, lists channel and Console tools separately, and has no Load skills", async () => {
  const rt = runtime();
  const { app } = await open(rt.api, "/e/default/settings/tools");
  await app.waitFor("id:settings-tool-channels");
  await app.waitFor("id:settings-tool-console");
  expect(app.shows("id:settings-agent-name-set")).toBe(false);
  expect(app.shows("id:settings-tool-matrix")).toBe(false);
  // Channel tools list their supported channel badges; Console-only tools live in their own group.
  for (const badge of ["send_file-console", "send_file-discord", "send_file-whatsapp", "ask_user-console", "ask_user-telegram", "ask_user-slack", "ask_user-lark", "channel_post-x"]) {
    expect(app.shows(`id:settings-tool-channel-${badge}`)).toBe(true);
  }
  expect(app.shows("id:settings-tool-channel-ask_user-mixin")).toBe(false);
  for (const consoleTool of ["workspace_list", "workspace_use", "topic_search", "topic_read", "work_thread", "skill_install", "plugin_install"]) {
    expect(app.shows(`id:settings-tool-${consoleTool}`)).toBe(true);
  }
  expect(app.shows("label:Load skills")).toBe(false);
  await app.press("label:bash");
  await app.waitFor("id:settings-save-bar");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => rt.puts.length === 1);
  expect(rt.puts[0].tools.bash).toEqual({ enabled: false });
  expect(rt.puts[0].skills).toBeUndefined();
  expect(rt.puts[0].mcp).toBeUndefined();
});

test("an agent without the settings routes says so under the MCP title", async () => {
  const { app } = await openConsole({
    location: "/e/ep_remote/settings/mcp",
    endpoints: [
      { endpoint_ref: "ep_remote", name: "Remote", url: "http://remote.test", connected: true, agent_name: "Remote", mode: "serve", can_submit: true },
    ],
    api: { "GET /proxy:/settings/agent": { status: 404, body: { error: "not found" } } },
  });
  await app.waitFor("id:settings-unsupported");
  expect(app.shows("id:settings-unsupported >> text:MCP")).toBe(true);
});
