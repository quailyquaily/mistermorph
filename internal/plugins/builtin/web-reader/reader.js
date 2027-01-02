const WECHAT_USER_AGENT = "Mozilla/5.0 (X11; Linux x86_64; rv:109.0) Gecko/20100101 Firefox/119.0";
const DEFUDDLE_BASE = "https://defuddle.md/";
const JINA_BASE = "https://r.jina.ai/";

function parseHTTPSURL(raw) {
  const value = String(raw || "").trim();
  const match = value.match(/^([A-Za-z][A-Za-z0-9+.-]*):\/\/([^/?#]+)([^?#]*)(\?[^#]*)?(#.*)?$/);
  if (!match) return null;
  const scheme = match[1].toLowerCase();
  if (scheme !== "https") return null;
  const authority = match[2];
  if (authority.includes("@")) return null;
  let host = authority;
  let port = "";
  const colonIdx = authority.lastIndexOf(":");
  if (colonIdx >= 0 && !authority.endsWith("]")) {
    host = authority.slice(0, colonIdx);
    port = authority.slice(colonIdx + 1);
  }
  if (port && port !== "443") return null;
  host = host.toLowerCase().replace(/\.$/, "");
  if (!host) return null;
  const path = match[3] || "/";
  const query = match[4] || "";
  const withoutFragment = `${scheme}://${authority}${match[3] || ""}${query}`;
  return { scheme, authority, host, port, path, query, withoutFragment };
}

function hostMatchesDomain(host, domain) {
  return Boolean(host && domain && (host === domain || host.endsWith("." + domain)));
}

function queryParam(query, key) {
  if (!query || !query.startsWith("?")) return "";
  for (const pair of query.slice(1).split("&")) {
    if (!pair) continue;
    const eq = pair.indexOf("=");
    const k = eq >= 0 ? pair.slice(0, eq) : pair;
    const v = eq >= 0 ? pair.slice(eq + 1) : "";
    if (k === key) {
      try {
        return decodeURIComponent(v.replace(/\+/g, " ")).trim();
      } catch {
        return v.trim();
      }
    }
  }
  return "";
}

export function isWeChatArticleURL(raw) {
  const u = parseHTTPSURL(raw);
  if (!u || u.host !== "mp.weixin.qq.com") return false;
  const trimmed = u.path.replace(/\/$/, "");
  return trimmed === "/s" || trimmed.startsWith("/s/");
}

export function isReaderAllowlistedURL(raw) {
  const u = parseHTTPSURL(raw);
  if (!u) return false;
  const host = u.host;
  const lowerPath = u.path.toLowerCase();
  const parts = lowerPath.replace(/^\/+|\/+$/g, "").split("/").filter(Boolean);

  if (host === "x.com" || host === "www.x.com" || host === "twitter.com" || host === "www.twitter.com") {
    return parts.length >= 3 && parts[0] !== "" && parts[1] === "status" && parts[2] !== "";
  }
  if (host === "t.co") {
    return lowerPath.replace(/^\/+|\/+$/g, "") !== "";
  }
  if (hostMatchesDomain(host, "reddit.com")) {
    for (let i = 0; i + 1 < parts.length; i++) {
      if (parts[i] === "comments" && parts[i + 1] !== "") return true;
    }
    return false;
  }
  if (host === "redd.it") {
    return lowerPath.replace(/^\/+|\/+$/g, "") !== "";
  }
  if (host === "chatgpt.com" || host === "claude.ai" || host === "grok.com") {
    return lowerPath.startsWith("/share/") && lowerPath.slice("/share/".length) !== "";
  }
  if (host === "g.co") {
    return lowerPath.startsWith("/gemini/share/") && lowerPath.slice("/gemini/share/".length) !== "";
  }
  if (hostMatchesDomain(host, "linkedin.com")) {
    return (
      (lowerPath.startsWith("/posts/") && lowerPath.slice("/posts/".length) !== "") ||
      (lowerPath.startsWith("/feed/update/") && lowerPath.slice("/feed/update/".length) !== "")
    );
  }
  if (hostMatchesDomain(host, "threads.net") || hostMatchesDomain(host, "threads.com")) {
    return parts.length >= 3 && parts[0].startsWith("@") && parts[1] === "post" && parts[2] !== "";
  }
  if (hostMatchesDomain(host, "youtube.com")) {
    if (lowerPath === "/watch") return queryParam(u.query, "v") !== "";
    return (
      (lowerPath.startsWith("/shorts/") && lowerPath.slice("/shorts/".length) !== "") ||
      (lowerPath.startsWith("/live/") && lowerPath.slice("/live/".length) !== "")
    );
  }
  if (host === "youtu.be") {
    return lowerPath.replace(/^\/+|\/+$/g, "") !== "";
  }
  if (hostMatchesDomain(host, "bilibili.com")) {
    return lowerPath.startsWith("/video/bv") && lowerPath.slice("/video/bv".length) !== "";
  }
  if (host === "medium.com") {
    return parts.length >= 2;
  }
  if (host.endsWith(".medium.com")) {
    return lowerPath.replace(/^\/+|\/+$/g, "") !== "";
  }
  if (host === "substack.com") {
    return (
      (parts.length >= 3 && parts[0].startsWith("@") && parts[1] === "note") ||
      (parts.length >= 3 && parts[0] === "home" && parts[1] === "post" && parts[2].startsWith("p-"))
    );
  }
  if (host.endsWith(".substack.com")) {
    return parts.length >= 2 && parts[0] === "p";
  }
  return false;
}

export function prepareFetch(host, req) {
  if (!req || req.method !== "GET") return null;
  const cfg = host?.config || {};
  const wechatOn = cfg.wechat_article_extractor !== false;
  const externalOn = cfg.external_markdown_readers !== false;
  const out = {};

  if (wechatOn && !req.has_user_agent && isWeChatArticleURL(req.url)) {
    out.user_agent = WECHAT_USER_AGENT;
  }
  if (externalOn && !req.is_download && !req.has_body && !req.has_headers && isReaderAllowlistedURL(req.url)) {
    const parsed = parseHTTPSURL(req.url);
    if (parsed) {
      out.reader_candidates = [DEFUDDLE_BASE + parsed.withoutFragment, JINA_BASE + parsed.withoutFragment];
    }
  }
  return Object.keys(out).length > 0 ? out : null;
}

// ---------------------------------------------------------------------------
// Lightweight HTML DOM parser & WeChat #js_content Markdown renderer
// ---------------------------------------------------------------------------

const VOID_TAGS = new Set(["area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"]);
const RAW_TEXT_TAGS = new Set(["script", "style"]);
const IGNORED_TAGS = new Set(["script", "style", "noscript", "svg", "canvas", "iframe"]);
const IGNORED_IDS = new Set(["js_pc_qr_code", "page_bottom_area", "meta_content"]);
const IGNORED_CLASSES = new Set(["appmsg_card_context", "mp_profile_iframe_wrp"]);

const NAMED_ENTITIES = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: " ",
  mdash: "—",
  ndash: "–",
  hellip: "…",
  ldquo: "“",
  rdquo: "”",
  lsquo: "‘",
  rsquo: "’",
};

function decodeEntities(text) {
  if (!text || !text.includes("&")) return text || "";
  return text.replace(/&(#x[0-9a-fA-F]+|#[0-9]+|[a-zA-Z0-9]+);/g, (full, entity) => {
    if (entity[0] === "#") {
      const code = entity[1] === "x" || entity[1] === "X" ? parseInt(entity.slice(2), 16) : parseInt(entity.slice(1), 10);
      if (Number.isFinite(code) && code > 0 && code <= 0x10ffff) {
        try {
          return String.fromCodePoint(code);
        } catch {
          return full;
        }
      }
      return full;
    }
    const lower = entity.toLowerCase();
    return Object.prototype.hasOwnProperty.call(NAMED_ENTITIES, lower) ? NAMED_ENTITIES[lower] : full;
  });
}

function parseAttributes(attrText) {
  const attrs = {};
  const re = /([^\s=/>"']+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
  let m;
  while ((m = re.exec(attrText)) !== null) {
    const key = m[1].toLowerCase();
    const val = m[2] !== undefined ? m[2] : m[3] !== undefined ? m[3] : m[4] !== undefined ? m[4] : "";
    attrs[key] = decodeEntities(val);
  }
  return attrs;
}

function parseHTML(html) {
  const root = { type: "element", tag: "root", attrs: {}, children: [] };
  const stack = [root];
  let i = 0;
  const len = html.length;

  while (i < len) {
    const lt = html.indexOf("<", i);
    if (lt < 0) {
      const text = decodeEntities(html.slice(i));
      if (text) stack[stack.length - 1].children.push({ type: "text", data: text });
      break;
    }
    if (lt > i) {
      const text = decodeEntities(html.slice(i, lt));
      if (text) stack[stack.length - 1].children.push({ type: "text", data: text });
    }
    if (html.startsWith("<!--", lt)) {
      const endComment = html.indexOf("-->", lt + 4);
      i = endComment >= 0 ? endComment + 3 : len;
      continue;
    }
    if (html.startsWith("<!", lt) || html.startsWith("<?", lt)) {
      const gt = html.indexOf(">", lt + 2);
      i = gt >= 0 ? gt + 1 : len;
      continue;
    }
    const gt = html.indexOf(">", lt + 1);
    if (gt < 0) break;

    const rawTag = html.slice(lt + 1, gt).trim();
    i = gt + 1;
    if (!rawTag) continue;

    if (rawTag[0] === "/") {
      const closeName = rawTag.slice(1).trim().split(/\s+/)[0].toLowerCase();
      for (let s = stack.length - 1; s > 0; s--) {
        if (stack[s].tag === closeName) {
          stack.length = s;
          break;
        }
      }
      continue;
    }

    const selfClosing = rawTag.endsWith("/");
    const cleanTag = selfClosing ? rawTag.slice(0, -1).trim() : rawTag;
    const spaceIdx = cleanTag.search(/\s/);
    const tag = (spaceIdx >= 0 ? cleanTag.slice(0, spaceIdx) : cleanTag).toLowerCase();
    const attrText = spaceIdx >= 0 ? cleanTag.slice(spaceIdx + 1) : "";
    const node = { type: "element", tag, attrs: parseAttributes(attrText), children: [] };
    stack[stack.length - 1].children.push(node);

    if (RAW_TEXT_TAGS.has(tag) && !selfClosing) {
      const closeRe = new RegExp(`</${tag}\\s*>`, "ig");
      closeRe.lastIndex = i;
      const closeMatch = closeRe.exec(html);
      if (closeMatch) {
        const rawInner = html.slice(i, closeMatch.index);
        if (rawInner) node.children.push({ type: "text", data: rawInner });
        i = closeMatch.index + closeMatch[0].length;
      } else {
        i = len;
      }
      continue;
    }

    if (!selfClosing && !VOID_TAGS.has(tag)) {
      stack.push(node);
    }
  }
  return root;
}

function isIgnored(node) {
  if (!node || node.type !== "element") return false;
  if (IGNORED_TAGS.has(node.tag)) return true;
  const id = (node.attrs.id || "").trim();
  if (id && IGNORED_IDS.has(id)) return true;
  const cls = (node.attrs.class || "").trim();
  if (cls) {
    for (const c of cls.split(/\s+/)) {
      if (IGNORED_CLASSES.has(c)) return true;
    }
  }
  return false;
}

function findById(node, id) {
  if (!node || node.type !== "element") return null;
  if ((node.attrs.id || "").trim() === id) return node;
  for (const child of node.children) {
    const found = findById(child, id);
    if (found) return found;
  }
  return null;
}

function findMetaProperty(node, prop) {
  if (!node || node.type !== "element") return "";
  if (node.tag === "meta" && (node.attrs.property || "").trim().toLowerCase() === prop.toLowerCase()) {
    return (node.attrs.content || "").trim();
  }
  for (const child of node.children) {
    const found = findMetaProperty(child, prop);
    if (found) return found;
  }
  return "";
}

function collapseSpaces(value) {
  return String(value || "").trim().replace(/\s+/g, " ");
}

function elementText(node) {
  if (!node) return "";
  const parts = [];
  function walk(cur) {
    if (!cur || isIgnored(cur)) return;
    if (cur.type === "text") {
      const t = collapseSpaces(cur.data);
      if (t) parts.push(t);
      return;
    }
    for (const child of cur.children || []) walk(child);
  }
  walk(node);
  return collapseSpaces(parts.join(" "));
}

function rawText(node) {
  if (!node) return "";
  let out = "";
  function walk(cur) {
    if (!cur || isIgnored(cur)) return;
    if (cur.type === "text") {
      out += cur.data;
      return;
    }
    for (const child of cur.children || []) walk(child);
  }
  walk(node);
  return out;
}

function resolveResourceURL(raw, baseStr) {
  const val = String(raw || "").trim();
  if (!val) return "";
  if (/^https?:\/\//i.test(val)) return val;
  if (val.startsWith("data:") || val.startsWith("javascript:") || val.startsWith("mailto:")) return "";
  const base = parseHTTPSURL(baseStr);
  if (!base) return "";
  if (val.startsWith("//")) return `${base.scheme}:${val}`;
  if (val.startsWith("/")) return `${base.scheme}://${base.authority}${val}`;
  const dir = base.path.includes("/") ? base.path.slice(0, base.path.lastIndexOf("/") + 1) : "/";
  return `${base.scheme}://${base.authority}${dir}${val}`;
}

function normalizeTextNode(data) {
  const raw = String(data || "");
  if (!raw.trim()) return "";
  const leading = /^\s/.test(raw);
  const trailing = /\s$/.test(raw);
  let collapsed = raw.trim().replace(/\s+/g, " ");
  if (leading) collapsed = " " + collapsed;
  if (trailing) collapsed += " ";
  return collapsed;
}

function normalizeMarkdown(md) {
  const lines = String(md || "").replace(/\r\n?/g, "\n").split("\n");
  const cleaned = [];
  let blank = false;
  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line) {
      if (blank || cleaned.length === 0) continue;
      blank = true;
      cleaned.push("");
      continue;
    }
    blank = false;
    cleaned.push(line);
  }
  while (cleaned.length > 0 && cleaned[cleaned.length - 1] === "") cleaned.pop();
  return cleaned.join("\n");
}

function escapeAlt(value) {
  return String(value || "").replace(/\\/g, "\\\\").replace(/\[/g, "\\[").replace(/\]/g, "\\]");
}

function wrapInline(marker, text) {
  const trimmed = String(text || "").trim();
  return trimmed ? `${marker}${trimmed}${marker}` : "";
}

function renderList(node, baseURL, ordered) {
  const lines = [];
  let index = 1;
  for (const child of node.children || []) {
    if (child.type !== "element" || child.tag !== "li" || isIgnored(child)) continue;
    const text = normalizeMarkdown(renderChildren(child, baseURL));
    if (!text) continue;
    const prefix = ordered ? `${index}. ` : "- ";
    const itemLines = text.split("\n");
    lines.push(prefix + itemLines[0]);
    for (let i = 1; i < itemLines.length; i++) {
      lines.push(itemLines[i] ? "   " + itemLines[i] : "");
    }
    index++;
  }
  return lines.length > 0 ? "\n\n" + lines.join("\n") + "\n\n" : "";
}

function renderNode(node, baseURL) {
  if (!node || isIgnored(node)) return "";
  if (node.type === "text") return normalizeTextNode(node.data);
  if (node.type !== "element") return renderChildren(node, baseURL);

  const tag = node.tag;
  switch (tag) {
    case "br":
      return "\n";
    case "img": {
      const candidate = (node.attrs["data-src"] || "").trim() || (node.attrs.src || "").trim();
      const src = resolveResourceURL(candidate, baseURL);
      if (!src) return "";
      const alt = collapseSpaces(node.attrs.alt || "");
      return `![${escapeAlt(alt)}](${src})`;
    }
    case "a": {
      const text = renderChildren(node, baseURL).trim();
      const href = resolveResourceURL(node.attrs.href || "", baseURL);
      if (!href) return text;
      return `[${text || href}](${href})`;
    }
    case "strong":
    case "b":
      return wrapInline("**", renderChildren(node, baseURL));
    case "em":
    case "i":
      return wrapInline("_", renderChildren(node, baseURL));
    case "del":
    case "s":
    case "strike":
      return wrapInline("~~", renderChildren(node, baseURL));
    case "code": {
      const t = elementText(node);
      return t ? "`" + t.replace(/`/g, "\\`") + "`" : "";
    }
    case "pre": {
      const t = rawText(node).trim();
      if (!t) return "";
      const fence = t.includes("```") ? "````" : "```";
      return `\n\n${fence}\n${t}\n${fence}\n\n`;
    }
    case "h1":
    case "h2":
    case "h3":
    case "h4":
    case "h5":
    case "h6": {
      const level = Number(tag[1]);
      const t = renderChildren(node, baseURL).trim();
      return t ? `\n\n${"#".repeat(level)} ${t}\n\n` : "";
    }
    case "p":
    case "div":
    case "section":
    case "article":
    case "header":
    case "footer":
    case "figure":
    case "figcaption": {
      const t = renderChildren(node, baseURL).trim();
      return t ? `\n\n${t}\n\n` : "";
    }
    case "blockquote": {
      const t = normalizeMarkdown(renderChildren(node, baseURL));
      if (!t) return "";
      const quoted = t.split("\n").map((l) => (l ? "> " + l : ">")).join("\n");
      return `\n\n${quoted}\n\n`;
    }
    case "ul":
      return renderList(node, baseURL, false);
    case "ol":
      return renderList(node, baseURL, true);
    default:
      return renderChildren(node, baseURL);
  }
}

function renderChildren(node, baseURL) {
  let out = "";
  for (const child of node.children || []) {
    out += renderNode(child, baseURL);
  }
  return out;
}

export function extractHTML(host, req) {
  if (!req || typeof req.html !== "string" || !req.html) return null;
  const cfg = host?.config || {};
  if (cfg.wechat_article_extractor === false || !isWeChatArticleURL(req.url)) {
    return null;
  }

  const doc = parseHTML(req.html);
  const content = findById(doc, "js_content");
  if (!content) return null;

  const markdown = normalizeMarkdown(renderChildren(content, req.url));
  if (!markdown) return null;

  const title = findMetaProperty(doc, "og:title") || elementText(findById(doc, "activity-name"));
  let publishedAt = elementText(findById(doc, "publish_time"));
  if (!publishedAt) {
    const m = req.html.match(/\bvar\s+createTime\s*=\s*['"]([^'"]+)['"]\s*;/);
    if (m && m[1]) publishedAt = m[1];
  }
  const coverImage = resolveResourceURL(findMetaProperty(doc, "og:image"), req.url);

  return {
    extracted: true,
    source_type: "wechat_article",
    title: collapseSpaces(title),
    channel: collapseSpaces(elementText(findById(doc, "js_name"))),
    published_at: collapseSpaces(publishedAt),
    description: collapseSpaces(findMetaProperty(doc, "og:description")),
    cover_image: coverImage,
    markdown,
  };
}
