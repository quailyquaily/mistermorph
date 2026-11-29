import assert from "node:assert/strict";
import test from "node:test";

import { buildConfigUpdate, compactDuration, createConfigDraft } from "./config-fields.js";

test("compactDuration drops zero units from Go durations", () => {
  const cases = [
    ["30m0s", "30m"],
    ["1h0m0s", "1h"],
    ["1h30m0s", "1h30m"],
    ["45s", "45s"],
    ["0s", "0s"],
    ["30m", "30m"],
    ["", ""],
    ["not a duration", "not a duration"],
  ];
  for (const [input, want] of cases) {
    assert.equal(compactDuration(input), want, input);
  }
});

test("createConfigDraft compacts duration fields only", () => {
  const draft = createConfigDraft(
    { "heartbeat.interval": "30m0s", "llm.request_timeout": "1m0s" },
    [
      { path: "heartbeat.interval", type: "select", duration: true },
      { path: "llm.request_timeout", type: "string" },
    ],
  );
  assert.deepEqual(draft, { "heartbeat.interval": "30m", "llm.request_timeout": "1m0s" });
});

test("retention is saved as an integer of days, or not at all", () => {
  const path = "stats.llm_usage.retention_days";
  const fields = [{ path, label: "LLM usage retention", type: "int", editor: "days", validate: "days" }];
  const original = createConfigDraft({ [path]: 7 }, fields);
  const update = (text) => buildConfigUpdate({ [path]: text }, original, [], fields).config_changes;
  assert.deepEqual(update("7"), {});
  assert.deepEqual(update("2"), { [path]: 2 });
  assert.deepEqual(update("0"), { [path]: 0 });
  for (const bad of ["", "-1", "1.5", "36h", ".", "NaN", "Infinity", "1e3"]) {
    assert.throws(() => update(bad), /LLM usage retention must be a whole number of days, 0 or more/, bad);
  }
  assert.throws(() => update("99999999999999999999"), /safe integer/);
});

test("preset sentinels are saved as they are, and unset is not zero", () => {
  const fields = [{ path: "llm.cache_ttl", type: "select", duration: true }, { path: "llm.request_timeout", type: "string", duration: true }];
  for (const value of ["", "off", "short", "long", "OFF", "500ms"]) {
    const draft = createConfigDraft({ "llm.cache_ttl": value }, fields);
    assert.equal(draft["llm.cache_ttl"], value);
    assert.deepEqual(buildConfigUpdate(draft, { ...draft, "llm.cache_ttl": "5m" }, [], fields).config_changes, { "llm.cache_ttl": value });
  }
  const draft = createConfigDraft({ "llm.cache_ttl": "5m0s", "llm.request_timeout": "1m30s" }, fields);
  assert.deepEqual(buildConfigUpdate(draft, { ...draft }, [], fields), { config_changes: {}, reset: [] });
  const save = (text) => buildConfigUpdate({ ...draft, "llm.request_timeout": text }, draft, [], fields).config_changes;
  assert.deepEqual(save(""), { "llm.request_timeout": "" });
  assert.deepEqual(save("0s"), { "llm.request_timeout": "0s" });
});
