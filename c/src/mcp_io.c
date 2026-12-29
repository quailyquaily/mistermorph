#include "mcp.h"
#include <errno.h>
#include <sys/socket.h>
#include <sys/wait.h>
#include <strings.h>

const char *mcp_string(V *obj, const char *key) {
    V *v = yyjson_obj_get(obj, key);
    const char *p = yyjson_get_str(v);
    return p && strlen(p) == yyjson_get_len(v) ? p : NULL;
}

static bool launch(server *s, char **argv, V *env) {
    if (env && !yyjson_is_obj(env)) return false;
    char **vars = calloc(yyjson_obj_size(env) + 2, sizeof(*vars));
    if (!vars) return false;
    size_t i, n;
    V *k, *v;
    bool path = false;
    yyjson_obj_foreach(env, i, n, k, v) {
        const char *key = yyjson_get_str(k), *val = yyjson_get_str(v);
        if (!*key || strchr(key, '=') || strlen(key) != yyjson_get_len(k) || !val ||
            strlen(val) != yyjson_get_len(v) || asprintf(&vars[i], "%s=%s", key, val) < 0)
            goto done;
        if (eq(key, "PATH")) path = true;
    }
    if (!path && asprintf(&vars[yyjson_obj_size(env)], "PATH=%s", getenv("PATH") ?: "/usr/bin:/bin") < 0)
        goto done;
    int fd[2];
    if (socketpair(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0, fd)) goto done;
    s->pid = start_process(-1, argv, vars, fd[1], fd[1], false);
    close(fd[1]);
    if (s->pid <= 0)
        close(fd[0]);
    else
        s->fd = fd[0];
    s->pos = s->end = 0;
done:
    for (i = 0; vars[i]; i++) free(vars[i]);
    free(vars);
    return s->fd >= 0;
}

bool mcp_start(server *s) {
    if (s->url) return true;
    V *cfg = s->config, *args = yyjson_obj_get(cfg, "args");
    const char *cmd = mcp_string(cfg, "command");
    if (!cmd || !*cmd || (args && !yyjson_is_arr(args))) return false;
    char **argv = calloc(yyjson_arr_size(args) + 2, sizeof(*argv));
    if (!argv) return false;
    argv[0] = (char *)cmd;
    size_t i, n;
    V *v;
    yyjson_arr_foreach(args, i, n, v) {
        argv[i + 1] = (char *)yyjson_get_str(v);
        if (!argv[i + 1] || strlen(argv[i + 1]) != yyjson_get_len(v)) {
            free(argv);
            return false;
        }
    }
    bool ok = launch(s, argv, yyjson_obj_get(cfg, "env"));
    free(argv);
    return ok;
}

void mcp_stop(server *s) {
    if (s->fd >= 0) close(s->fd);
    if (s->pid > 0) stop_process(s->pid, false, 0);
    s->pid = 0;
    s->fd = -1;
}

static bool ready(server *s, limit l, short events) {
    struct pollfd f[] = {{s->fd, events, 0}, {l.run ? l.run->wake[0] : -1, POLLIN, 0}};
    for (;;) {
        long left = l.deadline - now_ms();
        if (left <= 0) return false;
        int n = poll(f, 2, (int)left);
        if (n < 0 && errno == EINTR) continue;
        return n > 0 && !f[1].revents && (f[0].revents & (events | POLLHUP));
    }
}

static bool send_text(server *s, limit l, const char *p) {
    size_t len = strlen(p);
    while (len) {
        if (!ready(s, l, POLLOUT)) return false;
        ssize_t n = send(s->fd, p, len, MSG_NOSIGNAL | MSG_DONTWAIT);
        if (n < 0 && (errno == EAGAIN || errno == EINTR)) continue;
        if (n <= 0) return false;
        len -= n;
        p += n;
    }
    return true;
}

static bool append(char **p, size_t *length, const char *data, size_t n) {
    if (n > 4 * 1024 * 1024 - *length) return false;
    char *next = realloc(*p, *length + n + 1);
    if (!next) return false;
    memcpy(next + *length, data, n);
    *length += n;
    next[*length] = 0;
    *p = next;
    return true;
}

static char *line(server *s, limit l, bool *eof) {
    char *out = NULL;
    size_t len = 0;
    for (;;) {
        if (s->pos == s->end) {
            if (!ready(s, l, POLLIN)) break;
            ssize_t n = recv(s->fd, s->buffer, sizeof(s->buffer), MSG_DONTWAIT);
            if (n < 0 && (errno == EINTR || errno == EAGAIN)) continue;
            if (n <= 0) {
                if (!n && eof) {
                    *eof = true;
                    return out;
                }
                break;
            }
            s->pos = 0;
            s->end = n;
        }
        const char *p = s->buffer + s->pos;
        size_t n = s->end - s->pos;
        const char *nl = memchr(p, '\n', n);
        if (nl) n = nl - p;
        if (memchr(p, 0, n) || !append(&out, &len, p, n)) break;
        s->pos += n;
        if (nl) {
            s->pos++;
            if (len && out[len - 1] == '\r') out[len - 1] = 0;
            return out;
        }
    }
    free(out);
    return NULL;
}

// Feed curl config on stdin to keep headers and tool arguments out of argv.
static bool option(server *s, limit l, const char *key, const char *value) {
    if (!value || strpbrk(value, "\r\n")) return false;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    char *quoted = yyjson_mut_val_write(yyjson_mut_str(d, value), 0, NULL);
    bool ok = quoted && send_text(s, l, key) && send_text(s, l, quoted) && send_text(s, l, "\n");
    free(quoted);
    yyjson_mut_doc_free(d);
    return ok;
}

static bool header(server *s, limit l, const char *key, const char *val) {
    if (!key || !*key || strpbrk(key, ":\r\n \t") || !val) return false;
    char *pair;
    if (asprintf(&pair, "%s: %s", key, val) < 0) return false;
    bool ok = option(s, l, "header = ", pair);
    free(pair);
    return ok;
}

bool mcp_send(server *s, limit l, const char *json) {
    if (!s->url) return send_text(s, l, json) && send_text(s, l, "\n");
    mcp_stop(s);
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
    if (!launch(s, argv, NULL) || !option(s, l, "url = ", s->url)) return false;
    if (json ? !option(s, l, "data-raw = ", json) : !send_text(s, l, "request = DELETE\n")) return false;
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
    if (shutdown(s->fd, SHUT_WR)) return false;
    char *p = line(s, l, NULL);
    int status = 0;
    if (p) sscanf(p, "HTTP/%*s %d", &status);
    free(p);
    if (status < 200 || status >= 300) return false;
    s->sse = false;
    while ((p = line(s, l, NULL))) {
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
    if (!s->url) return line(s, l, NULL);
    char *body = NULL;
    size_t len = 0;
    bool eof = false;
    while (!eof) {
        char *p = line(s, l, &eof);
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
            bool ok = append(&body, &len, value, strlen(value)) && append(&body, &len, "\n", 1);
            free(p);
            if (!ok) goto fail;
        } else
            free(p);
    }
    int status = 0;
    pid_t child;
    do {
        child = waitpid(s->pid, &status, 0);
    } while (child < 0 && errno == EINTR);
    s->pid = 0;
    if (child < 0 || status) goto fail;
    return body;
fail:
    free(body);
    return NULL;
}
