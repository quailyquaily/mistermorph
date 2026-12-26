// Every elapsed time among the settings' fields uses the duration editor: an inventory against the
// fields themselves and against the backend's duration fields (internal/configsettings/fields.go).
import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import { fileURLToPath } from "node:url";

import * as groups from "./config-field-groups.js";

const fields = Object.values(groups)
  .flatMap((value) => (Array.isArray(value) ? value : Object.values(value).flat()))
  .flatMap((group) => group.fields || []);
const byPath = new Map(fields.map((field) => [field.path, field]));

const source = fs.readFileSync(fileURLToPath(new URL("../../../../internal/configsettings/fields.go", import.meta.url)), "utf8");
// `Path: "x"`, or `Path: channel + ".x"` in a loop over channels: matched by its end.
const backendDurations = [...source.matchAll(/Path: (channel \+ )?"([^"]+)", Kind: KindDuration/g)].map((match) => ({ path: match[2], suffix: Boolean(match[1]) }));
const CHANNELS = ["telegram", "slack", "line", "lark", "mixin", "wechat", "whatsapp", "bluesky"];

const usesDurationEditor = (field) => field.editor === "duration" || (field.type === "select" && field.allowCustom === true && field.duration === true);

test("every duration field the settings show uses the duration editor", () => {
  assert.ok(backendDurations.length > 25, "fields.go is read");
  const shown = fields.filter((field) => backendDurations.some((item) => (item.suffix ? field.path.endsWith(item.path) : field.path === item.path)));
  assert.deepEqual(shown.filter((field) => !usesDurationEditor(field)).map((field) => field.path), []);
});

test("no field named for an elapsed time is a plain input", () => {
  const named = fields.filter((field) => /(timeout|interval|ttl|max_age|cooldown|retention|_days|_hours|_minutes|_seconds|_ms)(_|$|\.)/i.test(field.path));
  const plain = named.filter((field) => !usesDurationEditor(field) && field.editor !== "days").map((field) => field.path);
  assert.deepEqual(plain, []);
});

test("the fields that hold durations are these", () => {
  const durations = fields.filter(usesDurationEditor).map((field) => field.path);
  const expected = [
    "llm.cache_ttl", "llm.request_timeout", "llm.image.request_timeout", "llm.transcription.request_timeout", "llm.speech.request_timeout", "timeout",
    "tools.coder.idle_sleep_timeout", "tools.codemode.timeout", "tools.url_fetch.timeout", "tools.web_search.timeout", "tools.bash.timeout",
    "tools.bash.elevation.approval_timeout", "tools.powershell.timeout", "tools.powershell.elevation.approval_timeout",
    "telegram.poll_timeout", ...CHANNELS.map((channel) => `${channel}.task_timeout`),
    "bluesky.dm.poll_interval", "bluesky.mentions.poll_interval",
    "heartbeat.interval", "logging.file.max_age", "file_cache.max_age", "contacts.proactive.failure_cooldown", "console.session_ttl",
  ];
  assert.deepEqual(durations.toSorted(), expected.toSorted());
  assert.deepEqual(fields.filter((field) => field.editor === "days").map((field) => field.path), ["stats.llm_usage.retention_days"]);
  assert.equal(byPath.get("stats.llm_usage.retention_days").type, "int");
  for (const channel of CHANNELS) assert.equal(byPath.get(`${channel}.task_timeout`).zeroLabel, "Same as run timeout");
});

test("counts, sizes, ratios and limits keep their own inputs", () => {
  for (const path of ["llm.context_window_tokens", "llm.reasoning_budget_tokens", "max_steps", "bus.max_inflight", "server.max_queue"]) {
    assert.equal(byPath.get(path).type, "int", path);
    assert.equal(byPath.get(path).editor, undefined, path);
  }
  assert.equal(byPath.get("llm.temperature").type, "float");
  assert.equal(byPath.get("file_cache.max_total_bytes").editor, "bytes");
  assert.equal(byPath.get("tools.codemode.max_memory_bytes").editor, "bytes");
  assert.equal(byPath.get("tools.codemode.max_memory_bytes").type, "int");
  assert.match(byPath.get("tools.codemode.max_memory_bytes").note, /64 MiB.*Approximate.*not a cap on process memory.*tool results/);
  assert.equal(byPath.get("context_compaction.trigger_ratio").editor, "percent");
  const maxTrigger = byPath.get("context_compaction.max_trigger_tokens");
  assert.equal(maxTrigger.type, "int");
  assert.equal(maxTrigger.editor, "limit");
  assert.equal(maxTrigger.defaultLimit, "320000");
  assert.equal(maxTrigger.dependsOn, "context_compaction.enabled");
  assert.equal(byPath.get("secrets.aws_secrets_manager.region").duration, undefined);
});
