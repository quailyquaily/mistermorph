#include "mcp.h"
#include <errno.h>
#include <sys/socket.h>
#include <sys/wait.h>
#include <strings.h>

static bool header(server *s, limit l, const char *key, const char *val) {
    if (!key || !*key || strpbrk(key, ":\r\n \t") || !val) return false;
    char *pair;
    if (asprintf(&pair, "%s: %s", key, val) < 0) return false;
    bool ok = curl_option(&s->io, l, "header = ", pair);
    free(pair);
    return ok;
}

bool mcp_send(server *s, limit l, const char *json) {
    if (!s->url) return send_text(&s->io, l, json) && send_text(&s->io, l, "\n");
    channel_stop(&s->io);
    char *argv[] = {"curl",
                    "-q",
                    "-sS",
                    "-i",
                    "-N",
                    "--globoff",
                    "--proto",
                    "=http,https",
                    "--suppress-connect-headers",
                    "-H",
                    "Content-Type: application/json",
                    "-H",
                    "Accept: application/json, text/event-stream",
                    "-H",
                    "Expect:",
                    "-K",
                    "-",
                    NULL};
    if (!channel_launch(&s->io, argv, NULL) || !curl_option(&s->io, l, "url = ", s->url)) return false;
    if (json ? !curl_option(&s->io, l, "data-raw = ", json) : !send_text(&s->io, l, "request = DELETE\n"))
        return false;
    if (*s->version && !header(s, l, "MCP-Protocol-Version", s->version)) return false;
    if (*s->session && !header(s, l, "Mcp-Session-Id", s->session)) return false;
    V *headers = yyjson_obj_get(s->config, "headers");
    if (headers && !yyjson_is_obj(headers)) return false;
    size_t i, n;
    V *k, *v;
    yyjson_obj_foreach(headers, i, n, k, v) {
        const char *val = yyjson_get_str(v);
        if (!val || strlen(val) != yyjson_get_len(v)) return false;
        const char *ref = strstr(val, "${");
        char *expanded = NULL;
        if (ref) {
            const char *end = strchr(ref + 2, '}');
            if (!end || end == ref + 2) return false;
            char *name = strndup(ref + 2, end - ref - 2);
            const char *value = name ? getenv(name) : NULL;
            free(name);
            if (!value || asprintf(&expanded, "%.*s%s%s", (int)(ref - val), val, value, end + 1) < 0)
                return false;
            val = expanded;
        }
        bool ok = header(s, l, yyjson_get_str(k), val);
        free(expanded);
        if (!ok) return false;
    }
    if (shutdown(s->io.fd, SHUT_WR)) return false;
    char *p = read_line(&s->io, l, NULL);
    int status = 0;
    if (p) sscanf(p, "HTTP/%*s %d", &status);
    free(p);
    if (status < 200 || status >= 300) return false;
    s->sse = false;
    while ((p = read_line(&s->io, l, NULL))) {
        if (!*p) {
            free(p);
            return true;
        }
        char *value = strchr(p, ':');
        if (value) {
            *value++ = 0;
            value += strspn(value, " \t");
            if (!strcasecmp(p, "mcp-session-id") && !*s->version) {
                if (strlen(value) >= sizeof(s->session)) {
                    free(p);
                    return false;
                }
                strcpy(s->session, value);
            }
            if (!strcasecmp(p, "content-type")) s->sse = !strncasecmp(value, "text/event-stream", 17);
        }
        free(p);
    }
    return false;
}

char *mcp_receive(server *s, limit l) {
    if (!s->url) return read_line(&s->io, l, NULL);
    char *body = NULL;
    size_t len = 0;
    bool eof = false;
    while (!eof) {
        char *p = read_line(&s->io, l, &eof);
        if (!p) {
            if (eof) break;
            goto fail;
        }
        if (s->sse && !*p && len) {
            free(p);
            return body;
        }
        if (!s->sse || !strncmp(p, "data:", 5)) {
            const char *value = s->sse ? p + 5 : p;
            if (*value == ' ') value++;
            bool ok = append_text(&body, &len, value, strlen(value)) && append_text(&body, &len, "\n", 1);
            free(p);
            if (!ok) goto fail;
        } else
            free(p);
    }
    int status = 0;
    pid_t child;
    do {
        child = waitpid(s->io.pid, &status, 0);
    } while (child < 0 && errno == EINTR);
    s->io.pid = 0;
    if (child < 0 || status) goto fail;
    return body;
fail:
    free(body);
    return NULL;
}
