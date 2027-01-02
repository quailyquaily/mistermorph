export const tools = [
  {
    name: "search",
    description:
      "Search the web via configured commercial search APIs (Tavily, Brave, Exa, Serper) with optional domain, recency, and depth controls.",
    schema: {
      type: "object",
      properties: {
        query: { type: "string", description: "Search query." },
        limit: { type: "integer", minimum: 1, maximum: 20, description: "Max results (1–20, default 5)." },
        provider: {
          type: "string",
          enum: ["auto", "tavily", "brave", "exa", "serper"],
          description: "Specific configured provider to query, or auto (default).",
        },
        include_domains: {
          type: "array",
          items: { type: "string" },
          description: "Optional domains to restrict search results to.",
        },
        exclude_domains: {
          type: "array",
          items: { type: "string" },
          description: "Optional domains to exclude from search results.",
        },
        days: {
          type: "integer",
          minimum: 1,
          maximum: 3650,
          description: "Optional recency filter in days.",
        },
        search_depth: {
          type: "string",
          enum: ["basic", "advanced"],
          description: "Search depth for providers that support deep retrieval (such as Tavily).",
        },
      },
      required: ["query"],
      additionalProperties: false,
    },
  },
];

function trimSnippet(value) {
  const clean = String(value || "").replace(/\s+/g, " ").trim();
  return clean.length > 600 ? clean.slice(0, 600) + "…" : clean;
}

function normalizeHits(items, limit) {
  const results = [];
  const seen = new Set();
  for (const raw of items || []) {
    const url = String(raw?.url || raw?.link || "").trim();
    if (!/^https?:\/\//i.test(url) || seen.has(url)) continue;
    seen.add(url);
    const title = String(raw?.title || "").trim() || url;
    const snippet = trimSnippet(raw?.content || raw?.description || raw?.snippet || (Array.isArray(raw?.highlights) ? raw.highlights.join(" ") : ""));
    results.push(snippet ? { title, url, snippet } : { title, url });
    if (results.length >= limit) break;
  }
  return results;
}

function configuredOrder(config, explicitProvider) {
  const keys = {
    tavily: String(config?.tavily_api_key || "").trim(),
    brave: String(config?.brave_api_key || "").trim(),
    exa: String(config?.exa_api_key || "").trim(),
    serper: String(config?.serper_api_key || "").trim(),
  };
  if (explicitProvider && explicitProvider !== "auto") {
    if (!keys[explicitProvider]) {
      throw new Error(`${explicitProvider} API key is not configured in web-search-ext`);
    }
    return [{ id: explicitProvider, key: keys[explicitProvider] }];
  }
  const rawOrder = String(config?.provider_order || "tavily,brave,exa,serper")
    .split(/[,\s]+/)
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
  const order = [];
  const seen = new Set();
  for (const id of [...rawOrder, "tavily", "brave", "exa", "serper"]) {
    if (seen.has(id) || !keys[id]) continue;
    seen.add(id);
    order.push({ id, key: keys[id] });
  }
  return order;
}

async function queryProvider(host, provider, key, opts) {
  const limit = Math.min(20, Math.max(1, Number(opts.limit) || 5));
  const query = String(opts.query || "").trim();

  switch (provider) {
    case "tavily": {
      const body = {
        query,
        max_results: limit,
        search_depth: opts.search_depth === "advanced" ? "advanced" : "basic",
      };
      if (Array.isArray(opts.include_domains) && opts.include_domains.length > 0) body.include_domains = opts.include_domains;
      if (Array.isArray(opts.exclude_domains) && opts.exclude_domains.length > 0) body.exclude_domains = opts.exclude_domains;
      if (Number(opts.days) > 0) body.days = Number(opts.days);
      const res = await host.fetch("https://api.tavily.com/search", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${key}`,
        },
        body: JSON.stringify(body),
      });
      if (!res.ok) throw new Error(`tavily HTTP ${res.status}`);
      const data = res.json();
      return normalizeHits(data?.results, limit);
    }

    case "brave": {
      let q = query;
      if (Array.isArray(opts.include_domains) && opts.include_domains.length > 0) {
        q += " " + opts.include_domains.map((d) => `site:${d}`).join(" OR ");
      }
      if (Array.isArray(opts.exclude_domains) && opts.exclude_domains.length > 0) {
        q += " " + opts.exclude_domains.map((d) => `-site:${d}`).join(" ");
      }
      let url = `https://api.search.brave.com/res/v1/web/search?q=${encodeURIComponent(q)}&count=${limit}`;
      const days = Number(opts.days) || 0;
      if (days > 0) {
        url += days <= 1 ? "&freshness=pd" : days <= 7 ? "&freshness=pw" : days <= 31 ? "&freshness=pm" : "&freshness=py";
      }
      const res = await host.fetch(url, {
        method: "GET",
        headers: {
          Accept: "application/json",
          "X-Subscription-Token": key,
        },
      });
      if (!res.ok) throw new Error(`brave HTTP ${res.status}`);
      const data = res.json();
      return normalizeHits(data?.web?.results, limit);
    }

    case "exa": {
      const body = {
        query,
        numResults: limit,
        contents: { highlights: { numSentences: 3 } },
      };
      if (Array.isArray(opts.include_domains) && opts.include_domains.length > 0) body.includeDomains = opts.include_domains;
      if (Array.isArray(opts.exclude_domains) && opts.exclude_domains.length > 0) body.excludeDomains = opts.exclude_domains;
      if (Number(opts.days) > 0) {
        body.startPublishedDate = new Date(Date.now() - Number(opts.days) * 86400 * 1000).toISOString();
      }
      const res = await host.fetch("https://api.exa.ai/search", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "x-api-key": key,
        },
        body: JSON.stringify(body),
      });
      if (!res.ok) throw new Error(`exa HTTP ${res.status}`);
      const data = res.json();
      return normalizeHits(data?.results, limit);
    }

    case "serper": {
      const body = { q: query, num: limit };
      if (Number(opts.days) > 0) {
        const d = Number(opts.days);
        body.tbs = d <= 1 ? "qdr:d" : d <= 7 ? "qdr:w" : d <= 31 ? "qdr:m" : "qdr:y";
      }
      const res = await host.fetch("https://google.serper.dev/search", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-API-KEY": key,
        },
        body: JSON.stringify(body),
      });
      if (!res.ok) throw new Error(`serper HTTP ${res.status}`);
      const data = res.json();
      return normalizeHits(data?.organic, limit);
    }

    default:
      throw new Error(`Unsupported provider: ${provider}`);
  }
}

export async function webSearch(host, req) {
  const providers = configuredOrder(host?.config, "auto");
  if (providers.length === 0) {
    return { handled: false };
  }
  const fallback = host?.config?.fallback_to_public !== false;
  const errors = [];
  for (const p of providers) {
    try {
      const results = await queryProvider(host, p.id, p.key, {
        query: req?.query,
        limit: req?.limit,
      });
      return {
        handled: true,
        engine: p.id,
        fallback_to_public: fallback,
        results,
      };
    } catch (err) {
      errors.push(`${p.id}: ${err?.message || err}`);
    }
  }
  return {
    handled: true,
    engine: providers[0].id,
    fallback_to_public: fallback,
    error: errors.join("; "),
  };
}

export async function execute(host, req) {
  if (req?.name !== "search") {
    throw new Error(`Unknown tool: ${req?.name}`);
  }
  const args = req?.args || req?.arguments || {};
  const query = String(args.query || "").trim();
  if (!query) throw new Error("query is required");
  const limit = Math.min(20, Math.max(1, Number(args.limit) || 5));
  const providers = configuredOrder(host?.config, args.provider || "auto");
  if (providers.length === 0) {
    throw new Error(
      "No commercial search API key configured. Set tavily_api_key, brave_api_key, exa_api_key, or serper_api_key in Settings > Plugins > Web Search Providers.",
    );
  }
  const errors = [];
  for (const p of providers) {
    try {
      const results = await queryProvider(host, p.id, p.key, { ...args, query, limit });
      return JSON.stringify({
        engine: p.id,
        query,
        result_count: results.length,
        results,
      });
    } catch (err) {
      errors.push(`${p.id}: ${err?.message || err}`);
    }
  }
  throw new Error(`Search failed (${errors.join("; ")})`);
}
