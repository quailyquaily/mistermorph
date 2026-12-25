// @ts-check
// Relative ES module helper imported by `memory.js` to demonstrate multi-file `moejs` module
// linking inside a plugin memory provider.

/**
 * Normalizes a text query or memory into lowercase alphanumeric/CJK tokens for lightweight local
 * relevance scoring without external vector DB dependencies.
 * @param {string} text
 * @returns {string[]}
 */
export function tokenize(text) {
  const raw = String(text || "").toLowerCase();
  const matches = raw.match(/[a-z0-9_]{2,}|[\u4e00-\u9fff\u3040-\u30ff\uac00-\ud7af]/g);
  return matches ? Array.from(new Set(matches)) : [];
}

/**
 * Scores a stored memory against `query`. Higher is better; 0 means unrelated.
 * @param {string} memoryText
 * @param {string} query
 * @returns {number}
 */
export function scoreMemory(memoryText, query) {
  const hay = String(memoryText || "").toLowerCase();
  const needle = String(query || "").trim().toLowerCase();
  if (!needle || needle === "*") return 1;

  let score = 0;
  if (hay.includes(needle)) {
    score += 10;
  }
  const qTokens = tokenize(needle);
  if (qTokens.length === 0) {
    return score;
  }
  let hits = 0;
  for (const tok of qTokens) {
    if (hay.includes(tok)) hits += 1;
  }
  if (hits > 0) {
    score += (hits / qTokens.length) * 5 + hits;
  }
  return score;
}

/**
 * Extracts explicit "Remember: ..." / "记住：..." facts from user messages during background `ingest`
 * so developers can test automatic exchange distillation with zero external LLM/API calls.
 * @param {Array<{role: string, content: string}>} messages
 * @returns {string[]}
 */
export function extractRememberFacts(messages) {
  /** @type {string[]} */
  const facts = [];
  if (!Array.isArray(messages)) return facts;
  for (const msg of messages) {
    if (!msg || msg.role !== "user") continue;
    const lines = String(msg.content || "").split(/\r?\n/);
    for (const line of lines) {
      const m = line.match(/^\s*(?:remember\s*[:\-]|记住\s*[：:\-]?\s*)(.+)$/i);
      if (m && m[1]) {
        const clean = m[1].trim();
        if (clean) facts.push(clean);
      }
    }
  }
  return facts;
}
