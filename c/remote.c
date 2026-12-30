#include "cli.h"
#include "src/transport.h"
#include <sys/socket.h>

bool valid_relay_url(const char *base) {
    if (!base || strlen(base) > 2048) return false;
    if (strpbrk(base, "?#@\\ \t\r\n")) goto invalid;
    if (!strncmp(base, "http://", 7)) {
        const char *host = base + 7;
        size_t n = strcspn(host, ":/");
        if (n != 9 || (strncmp(host, "127.0.0.1", 9) && strncmp(host, "localhost", 9))) goto invalid;
        if (host[n] == ':') {
            const char *port = host + n + 1;
            size_t digits = strspn(port, "0123456789");
            if (!digits || (port[digits] && port[digits] != '/')) goto invalid;
        }
    } else if (!web_endpoint(base, false))
        goto invalid;
    return true;
invalid:
    return false;
}

bool remote_valid(const char *base) {
    if (!valid_relay_url(base)) goto invalid;
    if (getenv("MISTER_MORPH_CONNECT_CODE")) return true;
    const char *token = getenv("MISTERMORPH_RUNTIME_TOKEN");
    if (strncmp(base, "http://", 7) || !strchr(base + 7, '/') || !eq(strchr(base + 7, '/'), "/runtime")) {
        fprintf(stderr, "remote endpoints require MISTER_MORPH_CONNECT_CODE\n");
        return false;
    }
    if (token && *token && !strpbrk(token, "\r\n")) return true;
    fprintf(stderr, "set MISTERMORPH_RUNTIME_TOKEN to the Console server.auth_token\n");
    return false;
invalid:
    fprintf(
        stderr,
        "invalid --runtime-url: use HTTPS or a loopback HTTP URL without credentials, query or fragment\n");
    return false;
}

static yyjson_doc *request(const char *url, const char *token, const char *body) {
    channel io = {.fd = -1};
    limit l = {.deadline = now_ms() + 30000};
    char *auth = NULL, *out = NULL;
    char *argv[] = {"curl",       "-q",        "-fsS",
                    "--globoff",  "--noproxy", "*",
                    "--max-time", "30",        "--max-filesize",
                    "4194304",    "--header",  "Content-Type: application/json",
                    "-K",         "-",         NULL};
    if (asprintf(&auth, "Authorization: Bearer %s", token) < 0) {

        return NULL;
    }
    if (channel_launch(&io, argv, NULL) && curl_option(&io, l, "url = ", url) &&
        curl_option(&io, l, "header = ", auth) &&
        (!body || curl_option(&io, l, "data-raw = ", body ?: "{}")) && !shutdown(io.fd, SHUT_WR))
        out = curl_response(&io, l, 4194304);

    channel_stop(&io);
    free(auth);

    yyjson_doc *result = out ? yyjson_read(out, strlen(out), 0) : NULL;
    free(out);
    return result;
}

int stop_console(const cli_options *o) {
    char *path = state_path(o, "console/runtime.json");
    yyjson_doc *d = path ? yyjson_read_file(path, 0, NULL, NULL) : NULL;
    free(path);
    V *root = yyjson_doc_get_root(d);
    const char *url = json_string(root, "url"), *token = json_string(root, "token");
    char *endpoint = NULL;
    yyjson_doc *reply = NULL;
    const char *port = url && !strncmp(url, "http://127.0.0.1:", 17) ? url + 17 : NULL;
    if (port && *port >= '1' && *port <= '9' && strspn(port, "0123456789") <= 5 && atoi(port) <= 65535 &&
        eq(port + strspn(port, "0123456789"), "/runtime") && token && *token && !strpbrk(token, "\r\n") &&
        asprintf(&endpoint, "%s/shutdown", url) >= 0) {
        reply = request(endpoint, token, "{}");
        free(endpoint);
    }
    bool ok = reply != NULL;
    yyjson_doc_free(reply);
    yyjson_doc_free(d);
    if (!ok) fprintf(stderr, "Could not stop local Console\n");
    return !ok;
}
yyjson_doc *remote_api(paired *session, const char *base, const char *resource, const char *body) {
    if (session) base = "/api";
    size_t n = strlen(base);
    while (n && base[n - 1] == '/') n--;
    char *url = NULL;
    if (asprintf(&url, "%.*s/%s", (int)n, base, resource) < 0) return NULL;
    yyjson_doc *doc = NULL;
    if (session) {
        char *raw = NULL;
        int status = endpoint_request(session, body ? "POST" : "GET", url, body, &raw);
        if (status / 100 == 2 && raw) doc = yyjson_read(raw, strlen(raw), 0);
        free(raw);
    } else
        doc = request(url, getenv("MISTERMORPH_RUNTIME_TOKEN"), body);
    free(url);
    return doc;
}

yyjson_doc *remote_task(paired *session, const char *base, const char *id, const char *topic,
                        const char *text, bool stop) {
    if (id && (!*id || strlen(id) > 128 ||
               id[strspn(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-")] ||
               eq(id, ".") || eq(id, "..")))
        return NULL;
    char path[160];
    snprintf(path, sizeof path, "tasks%s%s%s", id ? "/" : "", id ?: "",
             stop         ? "/stop"
             : id && text ? "/steer"
                          : "");
    if (stop || !text) return remote_api(session, base, path, stop ? "{}" : NULL);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *o = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, o, "task", text);
    if (topic && !id) yyjson_mut_obj_add_str(d, o, "topic_id", topic);
    char *body = yyjson_mut_val_write(o, 0, NULL);
    yyjson_mut_doc_free(d);
    yyjson_doc *result = body ? remote_api(session, base, path, body) : NULL;
    free(body);
    return result;
}
