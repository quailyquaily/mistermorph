// A Graphiti knowledge graph (https://github.com/getzep/graphiti) as the agent's memory, through
// the tools of the Graphiti MCP server you run, called over its streamable HTTP address.
//
// Each scope the runtime names ("owner", "contact-<id>", "group-<key>") is a Graphiti group, after
// the namespace setting. Every tool of the server names its group, and every call here names the
// scope's, so one person's memories are never read or written for another. A group ID has letters,
// digits, "-" and "_" only, and an audience's ID can have anything, so the name is written with
// ident: each audience keeps a group of its own.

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

function groupOf(host, scope) {
  const ns = String(host.config.namespace || "").trim();
  return ident(ns ? ns + "-" + scope : scope);
}

let session = null;
let nextId = 1;

// rpc sends one JSON-RPC message. The server answers with JSON, or with an event stream whose
// last "data:" line is the reply.
async function rpc(host, message, timeoutMs) {
  const headers = { "Content-Type": "application/json", Accept: "application/json, text/event-stream" };
  if (session) headers["Mcp-Session-Id"] = session;
  const res = await host.fetch(String(host.config.url || "http://localhost:8000/mcp/"), {
    method: "POST",
    headers,
    body: JSON.stringify(message),
    timeoutMs,
  });
  if (!res.ok) {
    const err = new Error("the Graphiti MCP server answered " + res.status);
    err.status = res.status;
    throw err;
  }
  if (res.headers["mcp-session-id"]) session = res.headers["mcp-session-id"];
  let text = res.text || "";
  if (String(res.headers["content-type"] || "").indexOf("text/event-stream") >= 0) {
    const data = text.split(/\r?\n/).filter((line) => line.indexOf("data:") === 0);
    text = data.length ? data[data.length - 1].slice(5).trim() : "";
  }
  return text ? JSON.parse(text) : null;
}

async function open(host) {
  session = null;
  await rpc(host, {
    jsonrpc: "2.0",
    id: nextId++,
    method: "initialize",
    params: { protocolVersion: "2025-03-26", capabilities: {}, clientInfo: { name: "mistermorph-graphiti", version: "0.2.0" } },
  }, 10000);
  await rpc(host, { jsonrpc: "2.0", method: "notifications/initialized" }, 10000);
}

// tool calls one of the server's tools and returns its result: the server gives it as structured
// content, or as JSON in a text block. A session the server no longer knows is opened again once.
async function tool(host, name, args) {
  let reply;
  for (let attempt = 0; ; attempt++) {
    try {
      if (!session) await open(host);
      reply = await rpc(host, { jsonrpc: "2.0", id: nextId++, method: "tools/call", params: { name, arguments: args } }, 45000);
      break;
    } catch (err) {
      session = null;
      if (attempt > 0 || !err.status) throw err;
    }
  }
  if (!reply || reply.error) throw new Error((reply && reply.error && reply.error.message) || "no reply from the Graphiti MCP server");
  const result = reply.result || {};
  let out = result.structuredContent;
  if (!out) {
    const block = (result.content || []).find((c) => c && c.type === "text");
    try {
      out = block ? JSON.parse(block.text) : {};
    } catch (_) {
      out = { message: block.text };
    }
  }
  if (out && out.result && typeof out.result === "object") out = out.result;
  if (result.isError || (out && out.error)) throw new Error((out && (out.error || out.message)) || "the tool failed");
  return out || {};
}

// Facts that stopped being true, or were superseded, are left out.
export async function search(host, req) {
  const out = await tool(host, "search_memory_facts", {
    query: req.query,
    group_ids: [groupOf(host, req.scope)],
    max_facts: req.limit,
  });
  return (out.facts || [])
    .filter((f) => f && f.fact && !f.invalid_at && !f.expired_at)
    .map((f) => ({ id: f.uuid || "", text: f.fact }));
}

export async function add(host, req) {
  await tool(host, "add_memory", {
    name: "Note",
    episode_body: req.text,
    group_id: groupOf(host, req.scope),
    source: "text",
    source_description: "mistermorph note",
  });
}

// An exchange is added as one "message" episode, a "speaker: text" line group per message.
export async function ingest(host, req) {
  await tool(host, "add_memory", {
    name: "Conversation " + new Date().toISOString().slice(0, 16).replace("T", " "),
    episode_body: req.messages.map((m) => m.role + ": " + m.content).join("\n"),
    group_id: groupOf(host, req.scope),
    source: "message",
    source_description: "mistermorph conversation",
  });
}

// The server deletes a fact only when it is in the group it is told.
export async function forget(host, req) {
  await tool(host, "delete_entity_edge", { uuid: req.id, group_id: groupOf(host, req.scope) });
}
