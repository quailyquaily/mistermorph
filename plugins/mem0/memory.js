// Mem0 (https://mem0.ai) as the agent's memory, through its hosted API.
//
// Each scope the runtime names ("owner", "contact-<id>", "group-<key>") is a Mem0 user ID, after
// the namespace setting. Every call names that user, so one person's memories are never read or
// written for another.

function userId(host, scope) {
  const ns = String(host.config.namespace || "").trim();
  return ns ? ns + "-" + scope : scope;
}

async function call(host, method, path, body) {
  const base = String(host.config.base_url || "https://api.mem0.ai").replace(/\/+$/, "");
  const res = await host.fetch(base + path, {
    method,
    headers: {
      Authorization: "Token " + host.config.api_key,
      "Content-Type": "application/json",
      Accept: "application/json",
    },
    body: body === undefined ? "" : JSON.stringify(body),
    timeoutMs: 25000,
  });
  if (!res.ok) throw new Error("Mem0 answered " + res.status);
  return res.text ? res.json() : null;
}

function resultsOf(data) {
  if (Array.isArray(data)) return data;
  return (data && data.results) || [];
}

export async function search(host, req) {
  const data = await call(host, "POST", "/v3/memories/search/", {
    query: req.query,
    filters: { user_id: userId(host, req.scope) },
    top_k: req.limit,
  });
  return resultsOf(data)
    .filter((m) => m && m.memory)
    .map((m) => ({ id: m.id || "", text: m.memory }));
}

// A fact the agent chose to keep is stored as written: Mem0 does not pick from it.
export async function add(host, req) {
  const data = await call(host, "POST", "/v3/memories/add/", {
    messages: [{ role: "user", content: req.text }],
    user_id: userId(host, req.scope),
    infer: false,
    metadata: { source: "mistermorph" },
  });
  const first = resultsOf(data)[0];
  return { id: (first && first.id) || "" };
}

// An exchange is sent whole, for Mem0 to pick what to keep, guided by the instructions setting.
export async function ingest(host, req) {
  const body = {
    messages: req.messages,
    user_id: userId(host, req.scope),
    metadata: { source: "mistermorph", session: req.session || "" },
  };
  const instructions = String(host.config.instructions || "").trim();
  if (instructions) body.custom_instructions = instructions;
  await call(host, "POST", "/v3/memories/add/", body);
}

// A memory is deleted only when it is this scope's: Mem0 deletes by ID alone.
export async function forget(host, req) {
  const path = "/v1/memories/" + encodeURIComponent(req.id) + "/";
  let memory = null;
  try {
    memory = await call(host, "GET", path);
  } catch (_) {
    memory = null;
  }
  if (!memory || memory.user_id !== userId(host, req.scope)) {
    throw new Error("no memory with that id here");
  }
  await call(host, "DELETE", path);
}
