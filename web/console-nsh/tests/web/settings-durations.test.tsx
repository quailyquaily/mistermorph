// FT213, in Chrome: a preset field's custom duration inside a ConfigSettingsPanel. The web runtime
// makes a field again when its root changes while the panel makes it in a function call, which the
// headless runs do not: the custom editor must stay open and the page must not be made over and over.
// Run: `nsh test --target web tests/web/settings-durations.test.tsx` (scripts/test.sh does with the
// whole suite).
import { expect, open, test, type App } from "nsh/test";

async function choose(app: App, title: string) {
  await app.press(`text:${title} >> nth=${app.count(`text:${title}`) - 1}`);
}

const saved = (app: App) => app.texts().find((text) => text.startsWith("saved="))?.slice(6);

async function save(app: App) {
  await app.press("id:panel-save");
  await app.waitUntil(() => Boolean(saved(app)));
  return JSON.parse(saved(app)!);
}

test("a custom duration opens, takes an amount and gives way to a preset; stored text it cannot show stays", async () => {
  const app = await open("../fixtures/settings-durations-app.tsx", { width: 1000, height: 900, platform: "linux", locale: "en-US" });
  await app.waitFor("label:Cache TTL");
  expect(app.value("label:Raw TTL")).toBe("500ms");
  await app.press("label:Cache TTL");
  await choose(app, "Custom duration");
  await app.waitFor("label:Cache TTL (minutes)");
  await app.type("label:Cache TTL (minutes)", "20");
  // Its neighbours kept theirs.
  expect(app.value("label:Raw TTL")).toBe("500ms");
  expect(app.value("label:Timeout (seconds)")).toBe("90");
  await app.press("label:Heartbeat");
  await choose(app, "Custom duration");
  await app.waitFor("label:Heartbeat (minutes)");
  expect(app.value("label:Cache TTL (minutes)")).toBe("20");
  await app.clear("label:Heartbeat (minutes)");
  await app.type("label:Heartbeat (minutes)", "45");
  expect(await save(app)).toEqual({ "llm.cache_ttl": "20m", "heartbeat.interval": "45m" });
  // Reloaded, they show what is stored; a raw value gives way to a preset and comes back.
  await app.press("id:reload");
  await app.waitFor("text:Every 30 minutes");
  await app.waitFor("text:Short (5 minutes)");
  await app.press("label:Raw TTL: show choices");
  await choose(app, "Long (1 hour)");
  await app.waitFor("label:Raw TTL: show choices", { state: "gone" });
  await app.press("id:reload");
  await app.waitFor("label:Raw TTL: show choices");
  expect(app.value("label:Raw TTL")).toBe("500ms");
});

test("retention in hours is saved as whole days", async () => {
  const app = await open("../fixtures/settings-durations-app.tsx", { width: 1000, height: 900, platform: "linux", locale: "en-US" });
  await app.waitFor("label:Retention (days)");
  await app.clear("label:Retention (days)");
  await app.type("label:Retention (days)", "48");
  await app.press("label:Retention: unit, days");
  await choose(app, "hours");
  expect(await save(app)).toEqual({ days: 2 });
});
