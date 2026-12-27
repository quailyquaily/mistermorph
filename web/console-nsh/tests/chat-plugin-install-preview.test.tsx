// A plugin_install approval card shows the preview it would install: the source pinned to its
// commit, the skills, what it sets in the environment and every hook command; and it cannot be
// approved when the install would fail. The fixture: tests/fixtures/plugin-install-preview-app.tsx.
import { expect, open, test } from "nsh/test";

const openCard = () => open("./fixtures/plugin-install-preview-app.tsx", { width: 1280, height: 800, platform: "linux", locale: "en-US" });

test("plugin_install: the card lists the source, skills, environment and every hook command, and approves", async () => {
  const app = await openCard();
  await app.waitFor("id:chat-plugin-preview");
  const texts = app.texts();
  for (const want of [
    "adeck",
    "1.136.1",
    "https://github.com/Innei/artideck.git",
    "@279b4970c1f6",
    "adeck:artifacts\nadeck:route",
    "RYUGI_HOSTS_CONFIG=${MORPH_PLUGIN_ROOT}/.morph-plugin/hosts.json",
    "SessionStart (startup)",
    '"${MORPH_PLUGIN_ROOT}/hooks/run-hook.cmd" session-start',
    "Stop",
    '"${MORPH_PLUGIN_ROOT}/hooks/run-hook.cmd" stop',
    // Its MCP server's program is listed with the hook commands.
    "MCP (notes)",
    "uvx notes-mcp-server",
    // The module that keeps the agent's memories is listed too.
    "Memories",
    "memory/notes.js",
    // Embedded JS tools and automatic background service modules are shown before approval.
    "Tools",
    "tools/notes.js",
    "Service",
    "service/worker.js",
  ]) {
    expect(texts).toContain(want);
  }
  // The call's raw parameters are not repeated under the preview.
  expect(texts).not.toContain("preview_id");
  await app.press("Approve");
  await app.waitFor("text:approved:1");

  // A service declaration error is surfaced on the approval card instead of being silently dropped.
  await app.press("id:case-service_error");
  await app.waitFor('text:monitors, service.entry "service/worker.js" does not exist');
  expect(app.texts()).not.toContain("service/worker.js");

  // With replace: true, upgrading an installed plugin explains what it replaces and can be approved.
  await app.press("id:case-replace");
  await app.waitFor("text:Replaces the installed plugin adeck 1.135.0 (https://github.com/Innei/artideck.git) (keeps its data).");
  await app.press("Approve");
  await app.waitFor("text:approved:2");
});

test("plugin_install: an install that would fail says why and cannot be approved", async () => {
  const app = await openCard();
  for (const [name, message] of [
    ["installed", "A plugin named adeck is installed already. Update or remove it in Settings › Plugins."],
    ["builtin", "Plugin adeck comes with the program and cannot be replaced."],
    ["mismatch", "This install does not match its preview (name, source or commit differ), so approving would fail. Deny, then ask again."],
    ["expired", "This plugin's preview has expired or was already used, so approving would fail. Deny, then ask again to preview it."],
  ]) {
    await app.press(`id:case-${name}`);
    await app.waitFor(message);
    // A disabled button takes no press.
    await expect(app.press("Approve")).rejects.toThrow("is disabled");
  }
});
