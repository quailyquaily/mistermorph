// Starter web-reader module (`"reader": { "entry": "reader.js" }`).

export function prepareFetch(_host, req) {
  if (req.method !== "GET" || req.is_download || req.has_headers) {
    return null;
  }
  return null;
}

export function extractHTML(_host, _req) {
  return null;
}
