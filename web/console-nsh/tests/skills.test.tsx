// Skills (the `skills` section of Settings, /settings/skills; components/settings/SkillsPanel.tsx)
// against the agent's /settings/agent/skills routes: the list with a switch each under Load skills,
// one skill (or the link that adds one) in the page's pane, each change sent as it is made. The old
// page's addresses (/skills, /skills/store) open the section.
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

const SKILL_MD = "---\nname: Weather\ndescription: Forecasts\n---\n# Weather skill\n\nAsk for the weather.\n";
const SECTION = "/e/default/settings/skills";

function skill(overrides: Record<string, unknown> = {}) {
  return {
    id: "weather",
    name: "Weather",
    description: "Forecasts",
    dir: "/home/me/.morph/skills/weather",
    loaded: true,
    requirements: ["curl"],
    files: [
      { path: "SKILL.md", size: 120 },
      { path: "scripts/run.sh", size: 30 },
    ],
    ...overrides,
  };
}

function catalog(skills: unknown[], overrides: Record<string, unknown> = {}) {
  return { enabled: true, load: [], roots: ["/home/me/.morph/skills"], config_revision: "rev-1", skills, ...overrides };
}

const BASE = {
  "GET /settings/agent/skills/detail": { body: { content: SKILL_MD, revision: "doc-1" } },
};

test("the list has a switch per skill under Load skills; a skill opens in the pane with its facts and SKILL.md", async () => {
  const { app, calls } = await openConsole({
    location: SECTION,
    api: {
      ...BASE,
      "GET /settings/agent/skills": { body: catalog([skill(), skill({ id: "notes", name: "Notes", description: "Keeps notes", loaded: false })]) },
    },
  });
  await app.waitFor("id:skill-row:notes");
  expect(app.shows("id:settings-skills-enabled")).toBe(true);
  expect(app.shows("text:Keeps notes")).toBe(true);
  // No skill is open until one is pressed, and the store is gone.
  expect(app.shows("id:skills-pane")).toBe(false);
  expect(app.shows("id:skills-store")).toBe(false);
  expect(calls.some((call) => call.path === "/settings/agent/skills/store")).toBe(false);

  await app.press("id:skill-row:weather");
  await app.waitFor("id:skills-pane");
  await app.waitFor("text:Weather skill");
  expect(app.shows("text:name: Weather")).toBe(false);
  expect(app.texts()).toContain("/home/me/.morph/skills/weather");
  expect(app.shows("text:curl")).toBe(true);
  expect(calls.some((call) => call.path === "/settings/agent/skills/detail" && call.query.get("id") === "weather")).toBe(true);
  // Nothing here is a draft.
  expect(app.shows("id:settings-save-bar")).toBe(false);
  await app.press("id:skills-pane-close");
  await app.waitFor("id:skills-pane", { state: "gone" });
});

test("the section is in the Capabilities group with Tools, MCP, Plugins and Channels; Skills has left the navigation", async () => {
  const { app } = await openConsole({
    location: SECTION,
    api: { ...BASE, "GET /settings/agent/skills": { body: catalog([skill()]) } },
  });
  await app.waitFor("id:skill-row:weather");
  const texts = app.texts();
  const order = ["CAPABILITIES", "Tools", "Skills", "MCP", "Plugins", "Channels", "SERVER"];
  for (const text of order) expect(app.shows(`id:settings-index >> text:${text}`)).toBe(true);
  const at = order.map((text) => texts.indexOf(text));
  expect(at).toEqual([...at].sort((a, b) => a - b));
  expect(app.shows("text:SKILLs & MCP")).toBe(false);
  expect(app.shows("id:nav-item:/skills")).toBe(false);
});

test("a skill's switch saves the load list at once and reads the list again; a failed save shows why", async () => {
  let saved: any = null;
  let fail = false;
  const { app, calls } = await openConsole({
    location: SECTION,
    api: {
      ...BASE,
      "GET /settings/agent/skills": () => ({
        body: catalog(
          [skill({ loaded: !saved || saved.skills.load.includes("weather") }), skill({ id: "notes", name: "Notes" })],
          saved ? { load: saved.skills.load } : {},
        ),
      }),
      "PUT /settings/agent": (request) => {
        if (fail) return { status: 500, body: { error: "disk full" } };
        saved = request.json;
        return { body: { config_revision: "rev-2" } };
      },
    },
  });
  const reads = () => calls.filter((call) => call.path === "/settings/agent/skills").length;
  await app.waitFor("id:skill-loaded:weather");
  await app.press("id:skill-loaded:weather");
  await app.waitUntil(() => saved !== null);
  expect(saved).toEqual({ config_revision: "rev-1", skills: { enabled: true, load: ["notes"] } });
  await app.waitUntil(() => reads() === 2 && app.enabled("id:skill-loaded:weather"));

  // A failed save says why and reads the list again, which shows the stored value: the switch is
  // still off, so the next press turns the skill on (every skill loads: an empty list).
  fail = true;
  const before = saved;
  await app.press("id:skill-loaded:weather");
  await app.waitFor("text:disk full");
  expect(saved).toBe(before);
  await app.waitUntil(() => reads() === 3 && app.enabled("id:skill-loaded:weather"));
  fail = false;
  await app.press("id:skill-loaded:weather");
  await app.waitUntil(() => saved !== before);
  expect(saved.skills).toEqual({ enabled: true, load: [] });
});

test("Load skills saves at once, with no save bar; off, every skill's switch is off", async () => {
  let enabled = true;
  const puts: any[] = [];
  const { app } = await openConsole({
    location: SECTION,
    api: {
      ...BASE,
      "GET /settings/agent/skills": () => ({ body: catalog([skill()], { enabled, load: ["weather"] }) }),
      "PUT /settings/agent": (request) => {
        puts.push(request.json);
        enabled = request.json.skills.enabled;
        return { body: { config_revision: "rev-2" } };
      },
    },
  });
  await app.waitFor("id:skill-loaded:weather");
  expect(app.count("label:Load skills")).toBe(1);
  await app.press("label:Load skills");
  await app.waitUntil(() => puts.length === 1);
  expect(puts[0]).toEqual({ config_revision: "rev-1", skills: { enabled: false, load: ["weather"] } });
  expect(app.shows("id:settings-save-bar")).toBe(false);
  // Off, the skill's switch is off too: pressing it turns skills on with that one.
  await app.waitUntil(() => app.enabled("id:skill-loaded:weather"));
  await app.press("id:skill-loaded:weather");
  await app.waitUntil(() => puts.length === 2);
  expect(puts[1].skills).toEqual({ enabled: true, load: [] });
});

test("an agent that does not report skills.enabled has no Load skills; read-only skills cannot change", async () => {
  const { enabled: _enabled, ...unreported } = catalog([skill()]);
  const old = await openConsole({ location: SECTION, api: { ...BASE, "GET /settings/agent/skills": { body: unreported } } });
  await old.app.waitFor("id:skill-row:weather");
  expect(old.app.shows("id:settings-skills-enabled")).toBe(false);

  const managed = await openConsole({
    location: SECTION,
    api: { ...BASE, "GET /settings/agent/skills": { body: catalog([skill()], { read_only: true, read_only_reason: "Managed by the host." }) } },
  });
  await managed.app.waitFor("text:Managed by the host.");
  expect(managed.app.enabled("label:Load skills")).toBe(false);
  expect(managed.app.enabled("id:skill-loaded:weather")).toBe(false);
});

test("an agent without skills routes says so; an empty list says where skills go; a 500 is shown", async () => {
  const unsupported = await openConsole({
    location: SECTION,
    api: { ...BASE, "GET /settings/agent/skills": { status: 404, body: { error: "not found" } } },
  });
  await unsupported.app.waitFor("text:This agent does not report its skills yet. Update it to manage skills here.");
  expect(unsupported.app.enabled("id:skills-add")).toBe(false);

  const empty = await openConsole({
    location: SECTION,
    api: { ...BASE, "GET /settings/agent/skills": { body: catalog([]) } },
  });
  await empty.app.waitFor("text:Add one from a link, or put a folder with a SKILL.md under /home/me/.morph/skills.");
  await empty.app.waitFor("text:No skills yet");

  const broken = await openConsole({
    location: SECTION,
    api: { ...BASE, "GET /settings/agent/skills": { status: 500, body: { error: "agent exploded" } } },
  });
  await broken.app.waitFor("text:agent exploded");
});

test("the old addresses open the section: /skills with its skill in the pane, and the store's", async () => {
  const api = { ...BASE, "GET /settings/agent/skills": { body: catalog([skill()]) } };
  const named = await openConsole({ location: "/e/default/skills?skill=weather", api });
  await named.app.waitFor("id:settings-skills");
  await named.app.waitFor("id:skills-pane");
  await named.app.waitFor("text:Weather skill");

  const store = await openConsole({ location: "/e/default/skills/store", api });
  await store.app.waitFor("id:skill-row:weather");
  expect(store.app.shows("id:settings-skills")).toBe(true);
});

test("the file tree opens folders and shows a file as plain text, then goes back to SKILL.md", async () => {
  const { app } = await openConsole({
    location: `${SECTION}?skill=weather`,
    api: {
      ...BASE,
      "GET /settings/agent/skills": { body: catalog([skill()]) },
      "GET /settings/agent/skills/dir": (request) =>
        request.query.get("path") === "scripts"
          ? { body: { path: "scripts", entries: [{ name: "run.sh", kind: "file", size: 30 }, { name: "big.bin", kind: "file", size: 999999 }] } }
          : {
              body: {
                path: "",
                entries: [
                  { name: "SKILL.md", kind: "file", size: 120 },
                  { name: "scripts", kind: "dir" },
                  { name: "link", kind: "symlink" },
                ],
              },
            },
      "GET /settings/agent/skills/file": (request) =>
        request.query.get("path") === "scripts/run.sh"
          ? { body: { path: "scripts/run.sh", kind: "text", size: 30, content: "<b>echo hi</b>" } }
          : { body: { path: "scripts/big.bin", kind: "too_large", size: 999999, limit: 262144 } },
    },
  });
  await app.waitFor("text:2 files · 150 B");
  await app.press("id:skill-files-toggle");
  await app.waitFor("id:skill-file:scripts");
  expect(app.shows("text:link, not followed")).toBe(true);
  await app.press("id:skill-file:scripts");
  await app.waitFor("id:skill-file:scripts/run.sh");
  await app.press("id:skill-file:scripts/run.sh");
  // The markup is shown as it is, not rendered.
  await app.waitFor("text:<b>echo hi</b>");
  expect(app.shows("text:Weather skill")).toBe(false);

  await app.press("id:skill-file:scripts/big.bin");
  await app.waitFor("text:This file is 977 KiB; files over 256 KiB are not shown here.");

  await app.press("id:skill-file-back");
  await app.waitFor("text:Weather skill");
});

test("an agent that cannot browse folders shows the catalog's flat list", async () => {
  const { app } = await openConsole({
    location: `${SECTION}?skill=weather`,
    api: {
      ...BASE,
      "GET /settings/agent/skills": { body: catalog([skill()]) },
      "GET /settings/agent/skills/dir": { status: 404, body: { error: "not found" } },
    },
  });
  await app.waitFor("id:skill-files-toggle");
  await app.press("id:skill-files-toggle");
  await app.waitFor("text:This agent cannot browse skill files yet. Update it to open them here.");
  expect(app.shows("text:scripts/run.sh")).toBe(true);
});

test("SKILL.md is edited and saved from the save bar with its revision; a refused save keeps the editor and says why", async () => {
  let body: any = null;
  let refuse = true;
  const { app } = await openConsole({
    location: `${SECTION}?skill=weather`,
    api: {
      ...BASE,
      "GET /settings/agent/skills": { body: catalog([skill()]) },
      "POST /settings/agent/skills/update": (request) => {
        body = request.json;
        if (refuse) return { status: 409, body: { error: "SKILL.md changed on the agent" } };
        return { body: { content: request.json.content, revision: "doc-2" } };
      },
    },
  });
  await app.waitFor("id:skill-edit");
  // Reading a skill, or editing it with nothing typed, there is nothing to save.
  expect(app.shows("id:settings-save-bar")).toBe(false);
  await app.press("id:skill-edit");
  await app.waitFor("id:skill-editor");
  expect(app.shows("id:settings-save-bar")).toBe(false);
  await app.type("id:skill-editor", "More.");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("text:SKILL.md changed on the agent");
  expect(body.id).toBe("weather");
  expect(body.revision).toBe("doc-1");
  // The whole SKILL.md goes back, frontmatter included, with the typed text (where the caret was).
  expect(body.content.replace("More.", "")).toBe(SKILL_MD);

  refuse = false;
  await app.press("id:settings-save-bar-save");
  await app.waitFor("id:skill-edit");
  expect(app.shows("id:skill-editor")).toBe(false);
  await app.waitUntil(() => app.texts().some((text) => text.includes("More.")));
});

test("closing the pane over an unsaved edit asks first; Cancel drops the edit", async () => {
  const { app } = await openConsole({
    location: `${SECTION}?skill=weather`,
    api: { ...BASE, "GET /settings/agent/skills": { body: catalog([skill()]) } },
  });
  await app.waitFor("id:skill-edit");
  await app.press("id:skill-edit");
  await app.type("id:skill-editor", "More.");
  await app.press("id:skills-pane-close");
  await app.waitFor("id:skills-discard-dialog");
  await app.press("id:dialog-action-stay");
  await app.waitFor("id:skills-discard-dialog", { state: "gone" });
  expect(app.shows("id:skill-editor")).toBe(true);

  await app.press("id:skills-pane-close");
  await app.press("id:dialog-action-discard");
  await app.waitFor("id:skills-pane", { state: "gone" });

  // An edit with nothing typed, or one cancelled, closes without asking.
  await app.press("id:skill-row:weather");
  await app.waitFor("id:skill-edit");
  await app.press("id:skill-edit");
  await app.type("id:skill-editor", "More.");
  await app.press("id:skill-edit-cancel");
  await app.waitFor("id:skill-edit");
  await app.press("id:skills-pane-close");
  await app.waitFor("id:skills-pane", { state: "gone" });
});

test("a skill is removed through the pane's menu and a confirmation", async () => {
  let removed = "";
  const { app } = await openConsole({
    location: `${SECTION}?skill=weather`,
    api: {
      ...BASE,
      "GET /settings/agent/skills": () => ({ body: catalog(removed ? [] : [skill({ source: { kind: "github", url: "https://github.com/a/b", repo: "a/b", commit: "0123456789abcdef" } })]) }),
      "POST /settings/agent/skills/remove": (request) => {
        removed = request.json.id;
        return { body: {} };
      },
    },
  });
  await app.waitFor("text:a/b @ 0123456");
  expect(app.shows("id:skill-actions")).toBe(false);
  await app.press("id:skills-pane-menu");
  await app.press("role:menuitem[Remove]");
  await app.waitFor("text:Remove Weather?");
  await app.press("id:dialog-action-remove");
  await app.waitUntil(() => removed === "weather");
  await app.waitFor("id:skills-pane", { state: "gone" });
  await app.waitFor("text:No skills yet");
});

test("Add skill checks the link in its pane, then the save bar starts a review task and opens its chat", async () => {
  let task = "";
  const { app } = await openConsole({
    location: SECTION,
    api: {
      ...BASE,
      "GET /settings/agent/skills": { body: catalog([skill()]) },
      "POST /proxy:/tasks": (request) => {
        task = request.json.task;
        return { body: { topic_id: "topic-9", task_id: "task-1" } };
      },
      "GET /proxy:/topics/topic-9": { body: {} },
    },
  });
  await app.waitFor("id:skills-add");
  await app.press("id:skills-add");
  await app.waitFor("id:skills-add-link");
  await app.type("id:skills-add-link", "http://example.com/x");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("text:Enter an https link.");
  expect(task).toBe("");
  await app.clear("id:skills-add-link");
  await app.type("id:skills-add-link", "https://github.com/a/b/tree/main/skills/x");
  await app.press("id:settings-save-bar-save");
  await app.waitUntil(() => task !== "");
  expect(task).toContain("https://github.com/a/b/tree/main/skills/x");
  await app.waitFor("id:settings-skills", { state: "gone" });
});

test("a failed task start keeps the pane open with the error", async () => {
  const { app } = await openConsole({
    location: SECTION,
    api: {
      ...BASE,
      "GET /settings/agent/skills": { body: catalog([skill()]) },
      "POST /proxy:/tasks": { status: 500, body: { error: "agent busy" } },
    },
  });
  await app.waitFor("id:skills-add");
  await app.press("id:skills-add");
  await app.type("id:skills-add-link", "https://github.com/a/b");
  await app.press("id:settings-save-bar-save");
  await app.waitFor("text:agent busy");
  expect(app.shows("id:skills-add-link")).toBe(true);
});

test("search appears for long lists and filters by name and description", async () => {
  const many = Array.from({ length: 10 }, (_, index) => skill({ id: `s${index}`, name: `Skill ${index}`, description: index === 7 ? "Finds planets" : "Other" }));
  const { app } = await openConsole({
    location: SECTION,
    api: { ...BASE, "GET /settings/agent/skills": { body: catalog(many) } },
  });
  await app.waitFor("id:skills-search");
  await app.type("id:skills-search", "planets");
  await app.waitFor("id:skill-row:s3", { state: "gone" });
  expect(app.shows("id:skill-row:s7")).toBe(true);
  await app.type("id:skills-search", "zzz");
  await app.waitFor("text:No skills match.");
});

test("the settings search finds Load skills and opens Skills", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/general",
    api: { ...BASE, "GET /settings/agent/skills": { body: catalog([skill()]) } },
  });
  await app.waitFor("id:settings-search");
  await app.type("id:settings-search", "load skills");
  await app.waitFor("id:settings-search-results");
  await app.press("role:option[Load skills]");
  await app.waitFor("id:settings-skills");
  await app.waitFor("id:settings-skills-enabled");
});

test("Suggest reusable skills after complex tasks toggle saves via PUT /settings/agent and disables when Load skills is off", async () => {
  let enabled = true;
  let autoExtract = false;
  const puts: any[] = [];
  const { app } = await openConsole({
    location: SECTION,
    api: {
      ...BASE,
      "GET /settings/agent/skills": () => ({
        body: catalog([skill()], { enabled, auto_extract: { enabled: autoExtract, min_tool_calls: 5 } }),
      }),
      "PUT /settings/agent": (request) => {
        puts.push(request.json);
        if (typeof request.json?.skills?.enabled === "boolean") enabled = request.json.skills.enabled;
        if (typeof request.json?.skills?.auto_extract?.enabled === "boolean") {
          autoExtract = request.json.skills.auto_extract.enabled;
        }
        return { body: { config_revision: "rev-2" } };
      },
    },
  });
  await app.waitFor("id:settings-skills-auto-extract");
  expect(app.shows("text:Suggest reusable skills after complex tasks")).toBe(true);
  expect(app.enabled("label:Suggest reusable skills after complex tasks")).toBe(true);

  await app.press("label:Suggest reusable skills after complex tasks");
  await app.waitUntil(() => puts.length === 1);
  expect(puts[0]).toEqual({ config_revision: "rev-1", skills: { auto_extract: { enabled: true } } });

  // Turning off Load skills disables the auto-extract toggle as well.
  await app.waitUntil(() => app.enabled("label:Load skills"));
  await app.press("label:Load skills");
  await app.waitUntil(() => puts.length === 2 && !app.enabled("label:Suggest reusable skills after complex tasks"));
});

test("on a phone the section lists the skills and one opens in a drawer", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings",
    width: 420,
    height: 800,
    api: { ...BASE, "GET /settings/agent/skills": { body: catalog([skill()]) } },
  });
  await app.waitFor("id:settings-index");
  await app.press("id:settings-section-skills");
  await app.waitFor("id:skill-row:weather");
  expect(app.shows("id:skills-pane")).toBe(false);
  await app.press("id:skill-row:weather");
  await app.waitFor("id:skills-pane");
  await app.waitFor("text:Weather skill");
  await app.press("id:skills-pane-close");
  await app.waitFor("id:skills-pane", { state: "gone" });
  expect(app.shows("id:skill-row:weather")).toBe(true);
});
