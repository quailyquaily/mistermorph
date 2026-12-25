// Nowledge Mem (https://mem.nowledge.co) as the owner's memory, through Mem's local HTTP API.
//
// Mem is one person's memory: nothing in it keeps one person's memories from another's. So the
// plugin's manifest says it keeps memories for the owner only, and the runtime never calls this
// module for a contact or a group.

async function call(host, method, path, body) {
  const base = String(host.config.api_url || "http://127.0.0.1:14242").replace(/\/+$/, "");
  const headers = { "Content-Type": "application/json", Accept: "application/json", APP: "mistermorph" };
  const key = String(host.config.api_key || "").trim();
  if (key) headers.Authorization = "Bearer " + key;
  const res = await host.fetch(base + path, {
    method,
    headers,
    body: body === undefined ? "" : JSON.stringify(body),
    timeoutMs: 25000,
  });
  if (!res.ok) {
    const err = new Error("Mem answered " + res.status);
    err.status = res.status;
    throw err;
  }
  return res.text ? res.json() : null;
}

// ident writes s in letters, digits and "-", one way only: any other character, and "_"
// itself, becomes "_" and two hex digits for each of its UTF-8 bytes ("a:b" is "a_3Ab", "a_b" is
// "a_5Fb"). Two different strings never give the same one; putting "_" in a character's place,
// as was done before, gave "a:b" and "a_b" the same.
function ident(s) {
  return String(s).replace(/[^A-Za-z0-9-]/gu, (c) => {
    const escaped = encodeURIComponent(c);
    return (escaped === c ? "%" + c.charCodeAt(0).toString(16).toUpperCase() : escaped).replace(/%/g, "_");
  });
}

export async function search(host, req) {
  const data = await call(host, "GET", "/memories/search?mode=fast&limit=" + req.limit + "&q=" + encodeURIComponent(req.query));
  return ((data && data.memories) || [])
    .filter((m) => m && m.content)
    .map((m) => {
      const title = String(m.title || "").trim();
      const text = title && m.content.indexOf(title) !== 0 ? title + ": " + m.content : m.content;
      return { id: m.id || "", text };
    });
}

export async function add(host, req) {
  const data = await call(host, "POST", "/memories", { content: req.text, importance: 0.5, source: "mistermorph" });
  const memory = (data && data.memory) || {};
  return { id: memory.id || (data && (data.memory_id || data.id)) || "" };
}

// One thread per conversation: added to when it is there, made with this exchange when not. The
// conversation's name is written with ident, so two conversations never share a thread.
// Distilling a thread into memories is done in Mem.
export async function ingest(host, req) {
  const thread = "mistermorph-" + ident(req.session || "none");
  try {
    await call(host, "POST", "/threads/" + encodeURIComponent(thread) + "/append", { messages: req.messages, deduplicate: true });
  } catch (err) {
    if (err.status !== 404) throw err;
    const first = req.messages[0] ? req.messages[0].content : "";
    await call(host, "POST", "/threads", {
      thread_id: thread,
      title: first.replace(/\s+/g, " ").slice(0, 80) || "Conversation",
      messages: req.messages,
      source: "mistermorph",
    });
  }
}

export async function forget(host, req) {
  await call(host, "DELETE", "/memories/" + encodeURIComponent(req.id));
}
