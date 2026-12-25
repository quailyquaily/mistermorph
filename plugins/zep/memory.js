// Zep (https://www.getzep.com) as the agent's memory, through its hosted v4 API.
//
// Each scope the runtime names ("owner", "contact-<id>", "group-<key>") is a Zep user, with a
// graph of its own: searches, episodes and deletes all name that graph in their address, so one
// person's memories are never read or written for another. A user is made the first time
// something is kept for it. The user ID is the namespace setting and the scope, written with
// ident in characters that are safe in an ID and an address: each audience keeps a user of its own.

// ident writes s in letters, digits, "-", "." and "@", one way only: any other character, and "_"
// itself, becomes "_" and two hex digits for each of its UTF-8 bytes ("a:b" is "a_3Ab", "a_b" is
// "a_5Fb"). Two different strings never give the same one; putting "_" in a character's place,
// as was done before, gave "a:b" and "a_b" the same.
function ident(s) {
  return String(s).replace(/[^A-Za-z0-9.@-]/gu, (c) => {
    const escaped = encodeURIComponent(c);
    return (escaped === c ? "%" + c.charCodeAt(0).toString(16).toUpperCase() : escaped).replace(/%/g, "_");
  });
}

function userId(host, scope) {
  const ns = String(host.config.namespace || "").trim();
  return ident(ns ? ns + "-" + scope : scope);
}

async function call(host, method, path, body) {
  const base = String(host.config.base_url || "https://api.getzep.com/api/v4").replace(/\/+$/, "");
  const res = await host.fetch(base + path, {
    method,
    headers: {
      Authorization: "Api-Key " + host.config.api_key,
      "Content-Type": "application/json",
      Accept: "application/json",
    },
    body: body === undefined ? "" : JSON.stringify(body),
    timeoutMs: 25000,
  });
  if (!res.ok) {
    const err = new Error("Zep answered " + res.status);
    err.status = res.status;
    throw err;
  }
  return res.text ? res.json() : null;
}

async function lookup(host, id) {
  try {
    const user = await call(host, "POST", "/users/lookup", { user_id: id });
    return (user && user.uuid) || "";
  } catch (err) {
    if (err.status === 404) return "";
    throw err;
  }
}

// graphOf returns the UUID Zep gave the scope's user, which is also its graph's address; "" when
// Zep does not know the user and make is false. It is looked up once and kept.
async function graphOf(host, scope, make) {
  const id = userId(host, scope);
  const key = "user:" + id;
  let uuid = await host.storage.get(key);
  if (uuid) return uuid;
  uuid = await lookup(host, id);
  if (!uuid && make) {
    try {
      const user = await call(host, "POST", "/users", { user_id: id, metadata: { source: "mistermorph" } });
      uuid = (user && user.uuid) || "";
    } catch (err) {
      // Another run made it in the meantime.
      if (err.status !== 409) throw err;
      uuid = await lookup(host, id);
    }
  }
  if (uuid) await host.storage.set(key, uuid);
  return uuid;
}

// Facts that stopped being true, or were superseded, are left out.
export async function search(host, req) {
  const graph = await graphOf(host, req.scope, false);
  if (!graph) return [];
  const data = await call(host, "POST", "/graphs/" + graph + "/search/edges?page_size=" + req.limit, { query: req.query });
  return ((data && data.items) || [])
    .filter((e) => e && e.fact && !e.invalid_at && !e.expired_at)
    .map((e) => ({ id: e.uuid || "", text: e.fact }));
}

export async function add(host, req) {
  const graph = await graphOf(host, req.scope, true);
  await call(host, "POST", "/graphs/" + graph + "/episodes", {
    data: req.text,
    type: "text",
    source_description: "mistermorph note",
    metadata: { source: "mistermorph" },
  });
}

// An exchange is sent as one "message" episode, a "speaker: text" line group per message.
export async function ingest(host, req) {
  const graph = await graphOf(host, req.scope, true);
  await call(host, "POST", "/graphs/" + graph + "/episodes", {
    data: req.messages.map((m) => m.role + ": " + m.content).join("\n"),
    type: "message",
    source_description: "mistermorph conversation",
    metadata: { source: "mistermorph", session: req.session || "" },
  });
}

export async function forget(host, req) {
  const graph = await graphOf(host, req.scope, false);
  if (!graph) throw new Error("no memory with that id here");
  await call(host, "DELETE", "/graphs/" + graph + "/edges/" + encodeURIComponent(req.id));
}
