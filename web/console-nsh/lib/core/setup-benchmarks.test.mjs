import assert from "node:assert/strict";
import test from "node:test";

import { normalizeBenchmarkResults, profileBenchmarkIds } from "./setup-benchmarks.js";

const CHAT = ["text_reply", "json_response", "tool_calling", "evaluate", "speed"];

test("a profile's benchmarks follow its abilities, as the server picks them", () => {
  const cases = [
    { abilities: [], decisionOnly: false, want: CHAT },
    { abilities: ["text", "image"], decisionOnly: false, want: CHAT },
    { abilities: ["transcription"], decisionOnly: false, want: ["transcription"] },
    { abilities: ["text", "transcription"], decisionOnly: false, want: [...CHAT, "transcription"] },
    { abilities: ["decision"], decisionOnly: true, want: ["evaluate"] },
    { abilities: ["decision", "transcription"], decisionOnly: true, want: ["evaluate", "transcription"] },
    { abilities: ["image"], decisionOnly: false, want: CHAT },
  ];
  for (const { abilities, decisionOnly, want } of cases) {
    assert.deepEqual(profileBenchmarkIds(abilities, decisionOnly), want, abilities.join(","));
  }
});

test("a test's benchmarks keep the speed measurements that were taken", () => {
  const [text, speed, unmeasured] = normalizeBenchmarkResults([
    { id: " text_reply ", ok: true, duration_ms: 420, detail: "OK" },
    { id: "speed", ok: true, duration_ms: 2680, first_token_ms: 1900, tokens_per_second: 370.9, output_tokens: 994 },
    { id: "speed", ok: true, duration_ms: 900, first_token_ms: 0, tokens_per_second: null },
  ]);
  assert.deepEqual(text, { id: "text_reply", ok: true, duration_ms: 420, detail: "OK", error: "", raw_response: "" });
  assert.equal(speed.first_token_ms, 1900);
  assert.equal(speed.tokens_per_second, 370.9);
  assert.equal(speed.output_tokens, 994);
  assert.equal("first_token_ms" in unmeasured || "tokens_per_second" in unmeasured, false);
  assert.deepEqual(normalizeBenchmarkResults(null), []);
});
