// The benchmarks of a test's reply (`/settings/agent/test`), as the dialog shows them. The speed
// benchmark's measurements are kept only when they were taken.
export function normalizeBenchmarkResults(items) {
  if (!Array.isArray(items)) return [];
  return items.map((item) => {
    const result = {
      id: String(item?.id || "").trim(),
      ok: item?.ok === true,
      duration_ms: Number(item?.duration_ms || 0),
      detail: String(item?.detail || "").trim(),
      error: String(item?.error || "").trim(),
      raw_response: String(item?.raw_response || ""),
    };
    for (const key of ["first_token_ms", "tokens_per_second", "output_tokens"]) {
      const value = Number(item?.[key] || 0);
      if (Number.isFinite(value) && value > 0) result[key] = value;
    }
    return result;
  });
}

const CHAT_BENCHMARK_IDS = ["text_reply", "json_response", "tool_calling", "evaluate", "speed"];

// The benchmarks a profile runs, as the server picks them (llmbench.BenchmarkIDs): the chat ones
// for a profile that chats, Evaluate for a decision-only one, and transcription and speech for one
// with those abilities. A profile with only those runs just them. abilities are the form's (none means
// text); decisionOnly is a profile that answers only Evaluate requests.
export function profileBenchmarkIds(abilities, decisionOnly) {
  const list = Array.isArray(abilities) && abilities.length > 0 ? abilities : ["text"];
  let ids = [];
  if (decisionOnly) {
    ids = ["evaluate"];
  } else if (list.includes("text")) {
    ids = [...CHAT_BENCHMARK_IDS];
  }
  if (list.includes("transcription")) {
    ids.push("transcription");
  }
  if (list.includes("speech")) {
    ids.push("speech");
  }
  return ids.length > 0 ? ids : [...CHAT_BENCHMARK_IDS];
}
