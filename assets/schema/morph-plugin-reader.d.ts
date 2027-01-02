// A web-reader module (`"reader": { "entry": "reader.js" }` in `.morph-plugin/plugin.json`).
//
// Executed in the embedded moejs runtime by `url_fetch`. All network transport, guard policy,
// required proxy routing, redirect checks, and output redaction remain enforced by `url_fetch`.

import type { Host } from "./morph-plugin-host";

export interface ReaderPrepareRequest {
  /** Target HTTP(S) URL requested by url_fetch. */
  url: string;
  /** Upper-case HTTP method (for example "GET"). */
  method: string;
  /** True when the caller supplied explicit request headers. */
  has_headers: boolean;
  /** True when the caller supplied an explicit User-Agent header. */
  has_user_agent: boolean;
  /** True when the caller supplied a request body. */
  has_body: boolean;
  /** True when url_fetch is downloading to a file rather than returning inline text. */
  is_download: boolean;
}

export interface ReaderPrepareResult {
  /** Optional User-Agent override when the caller did not set one. */
  user_agent?: string;
  /**
   * Optional ordered list of reader URLs (such as Markdown reader proxies) to try before fetching
   * `url` directly. Each candidate is still checked against the active Network Guard and proxy.
   */
  reader_candidates?: string[];
}

export interface ReaderExtractHTMLRequest {
  /** Canonical target URL that was fetched. */
  url: string;
  /** HTTP status code of the response. */
  status: number;
  /** Content-Type header or sniffed MIME type. */
  content_type: string;
  /** Raw UTF-8 HTML document body (up to url_fetch max_bytes). */
  html: string;
  /** Maximum byte budget for extracted output. */
  max_bytes: number;
}

export interface ReaderExtractHTMLResult {
  /** True when the module recognized the page and extracted structured content. */
  extracted: boolean;
  /** Optional source kind label, e.g. "wechat_article". */
  source_type?: string;
  title?: string;
  channel?: string;
  published_at?: string;
  description?: string;
  cover_image?: string;
  /** Clean Markdown body for the article. */
  markdown?: string;
}

/** Optional pre-fetch hook customizing User-Agent or reader proxy candidate URLs. */
export declare function prepareFetch(
  host: Host,
  req: ReaderPrepareRequest,
): ReaderPrepareResult | null | Promise<ReaderPrepareResult | null>;

/** Optional HTML extractor returning clean Markdown + metadata, or null to fall back to default extraction. */
export declare function extractHTML(
  host: Host,
  req: ReaderExtractHTMLRequest,
): ReaderExtractHTMLResult | null | Promise<ReaderExtractHTMLResult | null>;
