#include "transport.h"
#include <sys/socket.h>
#include <strings.h>

// The host chooses a literal HTTPS authority. Neither redirects, curl config
// files nor model-supplied headers may expand this grant.
bool web_endpoint(const char *url, bool origin) {
    if (!url || strncmp(url, "https://", 8)) return false;
    const char *host = url + 8;
    size_t n = strspn(host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.:-");
    return n && (!host[n] || (!origin && host[n] == '/')) && !strpbrk(url, "\r\n\t \\");
}

char *web_tool(morph_run *r, const char *args, void *data) {
    morph_config *cfg = &r->engine->cfg;
    bool search = data != NULL;
    yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
    V *root = yyjson_doc_get_root(doc);
    const char *url = search ? cfg->search_url : json_string(root, "url");
    const char *q = json_string(root, "query");
    char *out = NULL, *query = NULL, *json = NULL;
    const char *body = NULL, *method = "GET";
    V *headers = NULL;
    channel io = {.fd = -1};
    limit l = {r, r->deadline};
    if (!web_endpoint(url, false)) goto done;
    if (search) {
        if (!q || !*q || asprintf(&query, "q=%s", q) < 0) goto done;
    } else {
        size_t n = strlen(cfg->fetch_origin);
        if (strncmp(url, cfg->fetch_origin, n) || (url[n] && url[n] != '/')) goto done;
        if (yyjson_obj_get(root, "auth_profile") || yyjson_obj_get(root, "download_path")) goto done;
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
    char *argv[] = {"curl",           "-q",    "--silent", "--fail", "--globoff", "--proto", "=https",
                    "--max-filesize", "65536", "-K",       "-",      NULL};
    if (!channel_launch(&io, argv, NULL)) goto done;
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
    out = curl_response(&io, l, 65536);
done:
    channel_stop(&io);
    free(query);
    free(json);
    yyjson_doc_free(doc);
    return out ?: strdup("request failed or URL not allowed");
}
