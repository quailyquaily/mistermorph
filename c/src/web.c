#include "transport.h"
#include <sys/socket.h>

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
    char *out = NULL, *query = NULL;
    channel io = {.fd = -1};
    limit l = {r, r->deadline};
    if (!web_endpoint(url, false)) goto done;
    if (search) {
        if (!q || !*q || asprintf(&query, "q=%s", q) < 0) goto done;
    } else {
        size_t n = strlen(cfg->fetch_origin);
        if (strncmp(url, cfg->fetch_origin, n) || (url[n] && url[n] != '/')) goto done;
    }
    char *argv[] = {"curl",           "-q",    "--silent", "--fail", "--globoff", "--proto", "=https",
                    "--max-filesize", "65536", "--get",    "-K",     "-",         NULL};
    if (!channel_launch(&io, argv, NULL) || !curl_option(&io, l, "url = ", url) ||
        (cfg->model.ca_file && !curl_option(&io, l, "cacert = ", cfg->model.ca_file)) ||
        (query && !curl_option(&io, l, "data-urlencode = ", query)) || shutdown(io.fd, SHUT_WR))
        goto done;
    out = curl_response(&io, l, 65536);
done:
    channel_stop(&io);
    free(query);
    yyjson_doc_free(doc);
    return out ?: strdup("request failed or URL not allowed");
}
