#include "transport.h"
#include <errno.h>
#include <sys/socket.h>
#include <sys/wait.h>
#include <strings.h>

bool channel_launch(channel *s, char **argv, V *env) {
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

bool channel_start(channel *s, V *cfg) {
    V *args = yyjson_obj_get(cfg, "args");
    const char *cmd = json_string(cfg, "command");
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
    bool ok = channel_launch(s, argv, yyjson_obj_get(cfg, "env"));
    free(argv);
    return ok;
}

void channel_stop(channel *s) {
    if (s->fd >= 0) close(s->fd);
    if (s->pid > 0) stop_process(s->pid, false, 0);
    s->pid = 0;
    s->fd = -1;
}

static bool ready(channel *s, limit l, short events) {
    struct pollfd f[] = {{s->fd, events, 0}, {l.run ? l.run->wake[0] : -1, POLLIN, 0}};
    for (;;) {
        long left = l.deadline - now_ms();
        if (left <= 0) return false;
        int n = poll(f, 2, (int)left);
        if (n < 0 && errno == EINTR) continue;
        return n > 0 && !f[1].revents && (f[0].revents & (events | POLLHUP));
    }
}

bool send_text(channel *s, limit l, const char *p) {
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

bool append_text(char **p, size_t *length, const char *data, size_t n) {
    const size_t max = 4 * 1024 * 1024;
    if (*length > max || n > max - *length) return false;
    char *next = realloc(*p, *length + n + 1);
    if (!next) return false;
    memcpy(next + *length, data, n);
    *length += n;
    next[*length] = 0;
    *p = next;
    return true;
}

char *read_line(channel *s, limit l, bool *eof) {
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
        if (memchr(p, 0, n) || !append_text(&out, &len, p, n)) break;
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
bool curl_header(channel *io, limit l, const char *key, const char *val) {
    if (!key || !*key ||
        key[strspn(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!#$%&'*+-.^_|`~")] ||
        !val)
        return false;
    char *pair;
    if (asprintf(&pair, "%s: %s", key, val) < 0) return false;
    bool ok = curl_option(io, l, "header = ", pair);
    free(pair);
    return ok;
}

bool curl_option(channel *s, limit l, const char *key, const char *value) {
    if (!value || strpbrk(value, "\r\n")) return false;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    char *quoted = yyjson_mut_val_write(yyjson_mut_str(d, value), 0, NULL);
    bool ok = quoted && send_text(s, l, key) && send_text(s, l, quoted) && send_text(s, l, "\n");
    free(quoted);
    yyjson_mut_doc_free(d);
    return ok;
}

char *curl_bytes(channel *io, limit l, size_t max_bytes, size_t *size) {
    if (max_bytes > 16 * 1024 * 1024) return NULL;
    char *out = malloc(max_bytes + 1);
    if (!out) return NULL;
    size_t len = 0;
    for (;;) {
        if (!ready(io, l, POLLIN)) goto failed;
        ssize_t n = recv(io->fd, out + len, max_bytes + 1 - len, MSG_DONTWAIT);
        if (n < 0 && (errno == EINTR || errno == EAGAIN)) continue;
        if (n < 0 || (size_t)n > max_bytes - len) goto failed;
        if (!n) break;
        len += n;
    }
    out[len] = 0;
    *size = len;
    int status;
    pid_t child;
    do {
        child = waitpid(io->pid, &status, 0);
    } while (child < 0 && errno == EINTR);
    io->pid = 0;
    if (child > 0 && status == 0) return out;
failed:
    free(out);
    return NULL;
}

char *curl_response(channel *io, limit l, size_t max_bytes) {
    size_t len;
    char *out = curl_bytes(io, l, max_bytes, &len);
    if (out && memchr(out, 0, len)) {
        free(out);
        return NULL;
    }
    return out;
}

char *download_text(const char *url, int timeout, int max_bytes) {
    if (!web_endpoint(url, false)) return NULL;
    channel io = {.fd = -1};
    limit l = {.deadline = now_ms() + timeout};
    char max[20];
    snprintf(max, sizeof(max), "%d", max_bytes);
    char *args[] = {"curl",           "-q", "-fsS", "--proto", "=https", "--globoff",
                    "--max-filesize", max,  "-K",   "-",       NULL};
    char *text = NULL;
    const char *ca = getenv("SSL_CERT_FILE");
    if (channel_launch(&io, args, NULL) && curl_option(&io, l, "url = ", url) &&
        (!ca || curl_option(&io, l, "cacert = ", ca)) && !shutdown(io.fd, SHUT_WR))
        text = curl_response(&io, l, max_bytes);
    channel_stop(&io);
    return text;
}
