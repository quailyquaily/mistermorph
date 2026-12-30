#include "transport.h"
#include <sys/socket.h>
#include <strings.h>
#include <ctype.h>
#include <netdb.h>
#include <arpa/inet.h>

// The host chooses a literal HTTPS authority. Neither redirects, curl config
// files nor model-supplied headers may expand this grant.
bool web_endpoint(const char *url, bool origin) {
    if (!url || strncmp(url, "https://", 8)) return false;
    const char *host = url + 8;
    size_t n = strspn(host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.:-");
    return n && (!host[n] || (!origin && host[n] == '/')) && !strpbrk(url, "\r\n\t \\");
}

// DuckDuckGo's HTML endpoint uses anchors with class result__a. Keep
// non-HTML responses intact for hosts using a custom search endpoint.
static void html_text(char *text) {
    char *dst = text;
    for (char *p = text; *p;) {
        if (*p == '<') {
            char *end = strchr(p, '>');
            if (!end) break;
            p = end + 1;
        } else if (!strncmp(p, "&amp;", 5)) {
            *dst++ = '&';
            p += 5;
        } else if (!strncmp(p, "&quot;", 6)) {
            *dst++ = '"';
            p += 6;
        } else if (!strncmp(p, "&#39;", 5)) {
            *dst++ = 39;
            p += 5;
        } else if (!strncmp(p, "&lt;", 4)) {
            *dst++ = '<';
            p += 4;
        } else if (!strncmp(p, "&gt;", 4)) {
            *dst++ = '>';
            p += 4;
        } else
            *dst++ = *p++;
    }
    *dst = 0;
}

static void unescape_link(char *value) {
    char *dst = value;
    for (char *p = value; *p; p++) {
        if (*p == '%' && isxdigit((unsigned char)p[1]) && isxdigit((unsigned char)p[2])) {
            char hex[] = {p[1], p[2], 0};
            long byte = strtol(hex, NULL, 16);
            if (byte >= 32) {
                *dst++ = (char)byte;
                p += 2;
                continue;
            }
        }
        *dst++ = *p == '+' ? ' ' : *p;
    }
    *dst = 0;
}

static char *search_results(char *html, const char *query, uint64_t limit) {
    if (!html || !strchr(html, '<')) return html;
    if (!limit) limit = 5;
    if (limit > 20) limit = 20;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *rows = yyjson_mut_obj_add_arr(d, root, "results");
    yyjson_mut_obj_add_str(d, root, "engine", "duckduckgo_html");
    yyjson_mut_obj_add_str(d, root, "query", query);
    char *p = html;
    while (count(rows) < limit && (p = strcasestr(p, "<a "))) {
        char *tag = p, *end = strchr(p, '>');
        if (!end) break;
        *end = 0;
        p = end + 1;
        char *href = strcasestr(tag, "href=");
        if (!strstr(tag, "result__a") || !href) continue;
        href += 5;
        char quote = *href++;
        if (quote != 34 && quote != 39) continue;
        char *stop = strchr(href, quote), *close = strcasestr(p, "</a>");
        if (!stop || !close) continue;
        *stop = *close = 0;
        char *title = p;
        p = close + 4;
        html_text(title);
        html_text(href);
        if (!*title || !*href) continue;
        char *target = strstr(href, "uddg=");
        if (target && strstr(href, "/l/?")) {
            href = target + 5;
            href[strcspn(href, "&")] = 0;
            unescape_link(href);
        }
        J *item = yyjson_mut_arr_add_obj(d, rows);
        yyjson_mut_obj_add_str(d, item, "title", title);
        if (!strncmp(href, "//", 2)) {
            char *absolute = NULL;
            if (asprintf(&absolute, "https:%s", href) >= 0)
                yyjson_mut_obj_add_strcpy(d, item, "url", absolute);
            free(absolute);
        } else
            yyjson_mut_obj_add_str(d, item, "url", href);
    }
    yyjson_mut_obj_add_uint(d, root, "result_count", count(rows));
    char *out = yyjson_mut_val_write(root, 0, NULL);
    yyjson_mut_doc_free(d);
    free(html);
    return out;
}

static bool contains(V *items, const char *needle) {
    V *v;
    size_t i, n;
    yyjson_arr_foreach(items, i, n, v) if (yyjson_equals_str(v, needle)) return true;
    return false;
}

// Pin curl to the address checked here. Only public IPv4 addresses are
// supported for profiles that require private networks to be excluded.
static bool pin_public(channel *io, limit l, const char *url) {
    char host[256], entry[320], ip[INET_ADDRSTRLEN];
    size_t n = strcspn(url + 8, ":/");
    if (!n || n >= sizeof host) return false;
    memcpy(host, url + 8, n);
    host[n] = 0;
    long port = 443;
    if (url[8 + n] == ':') {
        char *end;
        port = strtol(url + 9 + n, &end, 10);
        if ((*end && *end != '/') || port < 1 || port > 65535) return false;
    }
    struct addrinfo hints = {.ai_family = AF_INET, .ai_socktype = SOCK_STREAM}, *addresses = NULL;
    if (getaddrinfo(host, NULL, &hints, &addresses)) return false;
    bool ok = false;
    for (struct addrinfo *p = addresses; p; p = p->ai_next) {
        struct sockaddr_in *addr = (struct sockaddr_in *)p->ai_addr;
        uint32_t x = ntohl(addr->sin_addr.s_addr);
        unsigned a = x >> 24, b = (x >> 16) & 255;
        if (!a || a == 10 || a == 127 || a >= 224 || (a == 100 && b >= 64 && b <= 127) ||
            (a == 169 && b == 254) || (a == 172 && b >= 16 && b <= 31) ||
            (a == 192 && (b == 0 || b == 168)) || (a == 198 && (b == 18 || b == 19)))
            continue;
        if (!inet_ntop(AF_INET, &addr->sin_addr, ip, sizeof ip)) continue;
        snprintf(entry, sizeof entry, "%s:%ld:%s", host, port, ip);
        ok = send_text(io, l, "ipv4\n") && curl_option(io, l, "resolve = ", entry);
        break;
    }
    freeaddrinfo(addresses);
    return ok;
}

static const char *authorize(channel *io, limit l, V *settings, const char *id, const char *url,
                             const char *method, V *headers) {
    V *secrets = yyjson_obj_get(settings, "secrets");
    if (!id || !*id || !contains(yyjson_obj_get(secrets, "allow_profiles"), id)) return NULL;
    V *profile = yyjson_obj_get(yyjson_obj_get(settings, "auth_profiles"), id);
    V *allow = yyjson_obj_get(profile, "allow"), *credential = yyjson_obj_get(profile, "credential");
    V *binding = yyjson_obj_get(yyjson_obj_get(profile, "bindings"), "url_fetch"),
      *inject = yyjson_obj_get(binding, "inject");
    const char *name = json_string(inject, "name"), *format = json_string(inject, "format") ?: "raw";
    if (!name || !yyjson_equals_str(yyjson_obj_get(inject, "location"), "header") ||
        !contains(yyjson_obj_get(allow, "methods"), method) || !strcasecmp(name, "Host") ||
        !strcasecmp(name, "Content-Length") || !strcasecmp(name, "Transfer-Encoding"))
        return NULL;
    size_t i, n;
    V *v, *key;
    yyjson_obj_foreach(headers, i, n, key, v) {
        if (!yyjson_is_true(yyjson_obj_get(binding, "allow_user_headers")) ||
            !strcasecmp(yyjson_get_str(key), name) ||
            !contains(yyjson_obj_get(binding, "user_header_allowlist"), yyjson_get_str(key)))
            return NULL;
    }
    size_t path_len = strcspn(url, "?");
    if (strstr(url, "/..") || strstr(url, "/./") || memchr(url, '%', path_len) || strchr(url, '#'))
        return NULL;
    bool allowed = false;
    yyjson_arr_foreach(yyjson_obj_get(allow, "url_prefixes"), i, n, v) {
        const char *prefix = yyjson_get_str(v);
        if (!web_endpoint(prefix, false)) continue;
        size_t len = strlen(prefix);
        if (!strncmp(url, prefix, len) &&
            (prefix[len - 1] == '/' || !url[len] || url[len] == '/' || url[len] == '?'))
            allowed = true;
    }
    if (!allowed || (!yyjson_is_false(yyjson_obj_get(allow, "deny_private_ips")) && !pin_public(io, l, url)))
        return NULL;
    const char *secret = json_string(credential, "secret");
    if (!secret || strncmp(secret, "${", 2) || strlen(secret) < 4 || secret[strlen(secret) - 1] != '}')
        return NULL;
    char *var = strndup(secret + 2, strlen(secret) - 3);
    secret = var ? getenv(var) : NULL;
    free(var);
    if (!secret || !*secret) return NULL;
    char *value = NULL;
    if (eq(format, "bearer")) {
        if (asprintf(&value, "Bearer %s", secret) < 0) return NULL;
    } else if (!eq(format, "raw"))
        return NULL;
    bool ok = curl_header(io, l, name, value ?: secret);
    free(value);
    return ok ? secret : NULL;
}

char *web_tool(morph_run *r, const char *args, void *data) {
    morph_config *cfg = &r->engine->cfg;
    bool search = data != NULL;
    yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
    V *root = yyjson_doc_get_root(doc);
    const char *url = search ? cfg->search_url : json_string(root, "url");
    const char *q = json_string(root, "q") ?: json_string(root, "query");
    char *out = NULL, *query = NULL, *json = NULL;
    const char *secret = NULL;
    const char *body = NULL, *method = "GET", *download = json_string(root, "download_path");
    V *headers = NULL;
    channel io = {.fd = -1};
    limit l = {r, r->deadline};
    uint64_t cap = 65536;
    if (yyjson_obj_get(root, "max_bytes")) {
        cap = yyjson_get_uint(yyjson_obj_get(root, "max_bytes"));
        if (!cap || cap > 1048576) goto done;
    }
    if (yyjson_obj_get(root, "timeout_seconds")) {
        uint64_t seconds = yyjson_get_uint(yyjson_obj_get(root, "timeout_seconds"));
        if (!seconds || seconds > 2147483) goto done;
        long until = now_ms() + seconds * 1000;
        if (until < l.deadline) l.deadline = until;
    }
    if (!web_endpoint(url, false)) goto done;
    if (search) {
        if (!q || !*q || asprintf(&query, "q=%s", q) < 0) goto done;
    } else {
        size_t n = strlen(cfg->fetch_origin);
        if (strncmp(url, cfg->fetch_origin, n) || (url[n] && url[n] != '/')) goto done;

        if (yyjson_obj_get(root, "download_path") && (!download || !*download || !cfg->files || !cfg->guard))
            goto done;
        if (yyjson_obj_get(root, "method")) {
            const char *m = json_string(root, "method");
            static const char *methods[] = {"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"};
            method = NULL;
            for (size_t i = 0; m && i < sizeof methods / sizeof *methods; i++)
                if (!strcasecmp(methods[i], m)) method = methods[i];
            if (!method) goto done;
        }
        bool takes_body = eq(method, "POST") || eq(method, "PUT") || eq(method, "PATCH");
        if ((takes_body || eq(method, "DELETE")) && !cfg->guard) goto done;
        V *v = yyjson_obj_get(root, "body");
        if (v && !yyjson_is_null(v)) {
            if (yyjson_is_str(v))
                body = json_string(root, "body");
            else
                body = json = yyjson_val_write(v, 0, NULL);
            if (!body || strlen(body) > 65536 || (!takes_body && *body)) goto done;
            if (!takes_body) body = NULL;
        }
        headers = yyjson_obj_get(root, "headers");
        if (headers && !yyjson_is_obj(headers)) goto done;
    }
    char maximum[24];
    snprintf(maximum, sizeof maximum, "%llu", (unsigned long long)cap);
    char *argv[] = {"curl",           "-q",    "--silent", "--fail", "--globoff", "--proto", "=https",
                    "--max-filesize", maximum, "-K",       "-",      NULL};
    if (!channel_launch(&io, argv, NULL)) goto done;
    if (!search && yyjson_obj_get(root, "auth_profile")) {
        secret =
            authorize(&io, l, r->engine->settings, json_string(root, "auth_profile"), url, method, headers);
        if (!secret || download) goto done;
    }
    if (download && eq(method, "HEAD")) goto done;
    bool content_type = false;
    V *key, *val;
    size_t i, n;
    yyjson_obj_foreach(headers, i, n, key, val) {
        const char *k = yyjson_get_str(key), *v = yyjson_get_str(val);
        if (!v || strlen(v) != yyjson_get_len(val) || strlen(k) != yyjson_get_len(key)) goto done;
        if (!strcasecmp(k, "Content-Type"))
            content_type = true;
        else if (strcasecmp(k, "Accept") && strcasecmp(k, "Accept-Language") && strcasecmp(k, "If-Match") &&
                 strcasecmp(k, "If-None-Match") && strcasecmp(k, "If-Modified-Since"))
            goto done;
        if (!curl_header(&io, l, k, v)) goto done;
    }
    // Supply the URL last so a rejected option cannot send a partial request.
    if ((json && !content_type && !curl_header(&io, l, "Content-Type", "application/json")) ||
        (eq(method, "HEAD") ? !send_text(&io, l, "head\n") : !curl_option(&io, l, "request = ", method)) ||
        (cfg->model.ca_file && !curl_option(&io, l, "cacert = ", cfg->model.ca_file)) ||
        (query && (!send_text(&io, l, "get\n") || !curl_option(&io, l, "data-urlencode = ", query))) ||
        (body && !curl_option(&io, l, "data-raw = ", body)) || !curl_option(&io, l, "url = ", url) ||
        shutdown(io.fd, SHUT_WR))
        goto done;
    if (download && !search) {
        size_t size;
        char *bytes = curl_bytes(&io, l, cap, &size);
        if (bytes && workspace_create(r->engine->dir, download, bytes, size)) {
            yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
            J *obj = yyjson_mut_obj(d);
            yyjson_mut_obj_add_bool(d, obj, "saved", true);
            yyjson_mut_obj_add_str(d, obj, "path", download);
            yyjson_mut_obj_add_str(d, obj, "download_path", download);
            yyjson_mut_obj_add_uint(d, obj, "bytes", size);
            out = yyjson_mut_val_write(obj, 0, NULL);
            yyjson_mut_doc_free(d);
        }
        free(bytes);
    } else
        out = curl_response(&io, l, cap);
    if (search) out = search_results(out, q, yyjson_get_uint(yyjson_obj_get(root, "max_results")));
    if (out && secret && strstr(out, secret)) {
        free(out);
        out = NULL;
    }
done:
    channel_stop(&io);
    free(query);
    free(json);
    yyjson_doc_free(doc);
    return out ?: strdup("request failed or URL not allowed");
}
