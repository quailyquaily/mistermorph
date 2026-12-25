// Relative ES module imported by channel.js to demonstrate multi-file linking in moejs (QuickJS).

const MAX_OUTBOX = 25;

export function nowISO() {
  return new Date().toISOString();
}

export function clipText(text, maxLen = 280) {
  const clean = String(text ?? "").trim();
  if (clean.length <= maxLen) return clean;
  return clean.slice(0, maxLen - 1) + "…";
}

export async function recordOutbox(host, entry) {
  const current = (await host.storage.get("outbox")) || [];
  const list = Array.isArray(current) ? current : [];
  const next = [
    {
      id: entry.id || "msg_" + host.crypto.randomHex(6),
      ts: nowISO(),
      kind: entry.kind || "text",
      target: entry.target || "",
      text: clipText(entry.text || "", 320),
      meta: entry.meta || null,
    },
    ...list,
  ].slice(0, MAX_OUTBOX);
  await host.storage.set("outbox", next);
  return next[0];
}
