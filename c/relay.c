#include "websocket.h"
#include "cli.h"
#include "src/transport.h"
#include <arpa/inet.h>
#include <errno.h>
#include <signal.h>
#include <strings.h>
#include <sys/random.h>
#include <mbedtls/base64.h>
#include <mbedtls/sha1.h>

// A single poll loop owns the connections.
// A paired WebSocket refers to the other end. Detach before reusing a slot.
enum { LIMIT = 256 };
typedef struct {
    char *p;
    size_t n;
} relay_buffer;
typedef struct relay_peer {
    int fd;
    enum { HTTP, CONTROL, WAITING, PAIRED, CLOSING } kind;
    char id[65], sid[33], accept[32];
    struct relay_peer *owner;
    relay_buffer in, out, mux;
    unsigned opcode;
    long deadline;
    bool fragmented;
} relay_peer;
static relay_peer peers[LIMIT];
static volatile sig_atomic_t stopped;
static void stop_relay(int sig) {
    (void)sig;
    stopped = 1;
}

static bool push(relay_buffer *b, const void *p, size_t n) { return !n || append_text(&b->p, &b->n, p, n); }
static void consume(relay_buffer *b, size_t n) {
    b->n -= n;
    if (!b->n) {
        free(b->p);
        b->p = NULL;
    } else
        memmove(b->p, b->p + n, b->n + 1);
}

static bool frame(relay_peer *p, int op, const void *data, size_t n) {
    unsigned char h[10];
    size_t k = ws_header(h, op, n);
    if (!push(&p->out, h, k)) return false;
    if (push(&p->out, data, n)) return true;
    p->out.n -= k;
    p->out.p[p->out.n] = 0;
    return false;
}
static void finish(relay_peer *p) {
    p->kind = CLOSING;
    p->deadline = now_ms() + 3000;
}
static void error_reply(relay_peer *p, int status, const char *message) {
    char text[512];
    int n = snprintf(text, sizeof(text),
                     "HTTP/1.1 %d Error\r\nContent-Type: application/json\r\nConnection: "
                     "close\r\n\r\n{\"error\":\"%s\"}\n",
                     status, message);
    if (n > 0 && (size_t)n < sizeof(text)) push(&p->out, text, n);
    finish(p);
}

static void release_peer(relay_peer *p) {
    for (relay_peer *q = peers; q < peers + LIMIT; q++)
        if (q->owner == p) {
            q->owner = NULL;
            if (q->kind == WAITING)
                error_reply(q, 503, "endpoint offline");
            else
                finish(q);
        }
    close(p->fd);
    free(p->in.p);
    free(p->out.p);
    free(p->mux.p);
    *p = (relay_peer){.fd = -1};
}

static bool frames(relay_peer *p) {
    relay_buffer *b = &p->in;
    while (b->n >= 2) {
        unsigned char *h = (unsigned char *)b->p;
        int op = h[0] & 15;
        bool fin = h[0] & 128;
        if ((h[0] & 112) || !(h[1] & 128)) return false;
        size_t n = h[1] & 127, k = 2;
        if (n >= 126) {
            k = n == 126 ? 4 : 10;
            if (b->n < k) return true;
            n = 0;
            for (size_t i = 2; i < k; i++) n = (n << 8) | h[i];
        }
        if (n > 4 * 1024 * 1024 - 14 || (op >= 8 && (!fin || n > 125))) return false;
        if (b->n < k + 4 + n) return true;
        char *v = b->p + k + 4;
        for (size_t i = 0; i < n; i++) v[i] ^= h[k + (i % 4)];
        if (op == 8) {
            if (p->kind == PAIRED) frame(p->owner, 8, v, n);
            frame(p, 8, v, n);
            finish(p);
            return true;
        } else if (op == 9) {
            if (!frame(p, 10, v, n)) return false;
        } else if (op != 10) {
            if (op > 2 || ((op == 0) != p->fragmented)) return false;
            p->fragmented = !fin;
            if (p->kind == PAIRED) {
                // Reframe each message for the server side of the opposite WebSocket.
                if (!fin || op == 0) {
                    if (op) p->opcode = op;
                    if (!push(&p->mux, v, n)) return false;
                    if (fin) {
                        if (!frame(p->owner, p->opcode, p->mux.p, p->mux.n)) return false;
                        consume(&p->mux, p->mux.n);
                    }
                } else if (!frame(p->owner, op, v, n))
                    return false;
            }
        }
        consume(b, k + 4 + n);
    }
    return true;
}
static bool hex_id(const char *s, size_t n) {
    return s && strlen(s) == n && strspn(s, "0123456789abcdef") == n;
}
static relay_peer *lookup_peer(int kind, const char *id) {
    for (relay_peer *q = peers; q < peers + LIMIT; q++)
        if (q->fd >= 0 && (int)q->kind == kind && eq(q->id, id)) return q;
    return NULL;
}
bool ws_accept(char accept[32], const char *key) {
    unsigned char digest[20], decoded[20];
    size_t len;
    if (!key || strlen(key) != 24 ||
        mbedtls_base64_decode(decoded, sizeof(decoded), &len, (const unsigned char *)key, 24) || len != 16)
        return false;
    char raw[64];
    snprintf(raw, sizeof(raw), "%s258EAFA5-E914-47DA-95CA-C5AB0DC85B11", key);
    return !mbedtls_sha1((const unsigned char *)raw, strlen(raw), digest) &&
           !mbedtls_base64_encode((unsigned char *)accept, 32, &len, digest, sizeof(digest));
}
static bool upgrade(relay_peer *p) {
    char text[256];
    int n = snprintf(text, sizeof(text),
                     "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: "
                     "Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
                     p->accept);
    return n > 0 && (size_t)n < sizeof(text) && push(&p->out, text, n);
}

static void register_ws(relay_peer *p, char *path, bool auth, bool ws) {
    char *query = strchr(path, '?'), *id = NULL, *sid = NULL;
    if (query) *query++ = 0;
    bool client = eq(path, "/v1/e2e/client");
    if (!client && !eq(path, "/v1/e2e/host")) return error_reply(p, 404, "not found");
    if (!client && !auth) return error_reply(p, 401, "unauthorized");
    while (query) {
        char *item = strsep(&query, "&"), *key = strsep(&item, "=");
        if (eq(key, "rid")) id = item;
        if (eq(key, "sid")) sid = item;
    }
    if (!hex_id(id, 64)) return error_reply(p, 400, "invalid rid");
    if (sid && *sid && !hex_id(sid, 32)) return error_reply(p, 400, "invalid sid");
    if (!ws) return error_reply(p, client ? 426 : 400, "websocket upgrade required");
    relay_peer *old = lookup_peer(CONTROL, id);
    strcpy(p->id, id);
    if (client) {
        if (!old) return error_reply(p, 503, "endpoint offline");
        unsigned char bytes[16];
        if (getrandom(bytes, 16, 0) != 16) return error_reply(p, 503, "no stream id");
        for (int i = 0; i < 16; i++) snprintf(p->sid + 2 * i, 3, "%02x", bytes[i]);
        char msg[96];
        int n = snprintf(msg, sizeof(msg), "{\"t\":\"accept\",\"sid\":\"%s\"}", p->sid);
        if (!frame(old, 1, msg, n)) return error_reply(p, 503, "endpoint busy");
        p->kind = WAITING;
        p->owner = old;
        p->deadline = now_ms() + 10000;
        return;
    }
    if (sid && *sid) {
        if (old)
            for (relay_peer *q = peers; q < peers + LIMIT; q++)
                if (q->kind == WAITING && q->owner == old && eq(q->sid, sid)) {
                    p->owner = q;
                    q->owner = p;
                    p->kind = q->kind = PAIRED;
                    if (!upgrade(p) || !upgrade(q)) {
                        finish(q);
                        finish(p);
                    }
                    return;
                }
        return error_reply(p, 404, "host not registered");
    }
    if (!upgrade(p)) return finish(p);
    if (old) {
        frame(old, 8, "\x0f\xa0replaced", 10);
        finish(old);
    }
    p->kind = CONTROL;
    p->deadline = now_ms() + 20000;
}

static bool handshake(relay_peer *p, const char *token) {
    char *end = strstr(p->in.p, "\r\n\r\n");
    if (!end) return p->in.n < 16384;
    size_t used = end + 4 - p->in.p;
    if (used > 16384) return false;
    *end = 0;
    char *cursor = p->in.p, *line = strsep(&cursor, "\r"), *method = strsep(&line, " "),
         *path = strsep(&line, " ");
    if (!line || !path || !eq(line, "HTTP/1.1")) return false;
    bool auth = false, ws = false, version = false;
    char *key = NULL;
    while (cursor) {
        if (*cursor++ != '\n') return false;
        char *value = strsep(&cursor, "\r"), *name = strsep(&value, ":");
        if (!value || !*name ||
            name[strspn(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_")])
            return false;
        value += strspn(value, " \t");
        if (!strcasecmp(name, "Authorization") && !strncmp(value, "Bearer ", 7)) {
            size_t nt = strlen(token);
            unsigned diff = 0;
            if (strlen(value + 7) == nt) {
                for (size_t i = 0; i < nt; i++) diff |= (unsigned char)value[i + 7] ^ (unsigned char)token[i];
                auth = !diff;
            }
        }
        if (!strcasecmp(name, "Sec-WebSocket-Key")) key = value;
        if (!strcasecmp(name, "Sec-WebSocket-Version")) version = eq(value, "13");
        if (!strcasecmp(name, "Upgrade")) ws = !strcasecmp(value, "websocket");
    }
    if (eq(path, "/health") && (eq(method, "GET") || eq(method, "HEAD"))) {
        const char *ok = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n";
        const char *body = "{\"ok\":true,\"mode\":\"relay\"}\n";
        push(&p->out, ok, strlen(ok));
        if (eq(method, "GET")) push(&p->out, body, strlen(body));
        finish(p);
    } else if (!eq(method, "GET"))
        error_reply(p, 405, "method not allowed");
    else
        register_ws(p, path, auth, ws && version && ws_accept(p->accept, key));
    consume(&p->in, used);
    return true;
}

static bool service(relay_peer *p, int events, const char *token) {
    if (events & POLLOUT) {
        ssize_t n = send(p->fd, p->out.p, p->out.n, MSG_NOSIGNAL);
        if (n > 0) {
            consume(&p->out, n);
        } else if (errno != EAGAIN && errno != EINTR)
            return false;
    }
    if (p->kind == CLOSING) return p->out.n && now_ms() < p->deadline;
    if (events & (POLLERR | POLLNVAL)) return false;
    if ((events & POLLHUP) && !(events & POLLIN)) return false;
    if (p->kind == HTTP && now_ms() > p->deadline) return false;
    if (p->kind == WAITING && now_ms() > p->deadline) {
        error_reply(p, 503, "endpoint offline");
        return true;
    }
    if ((p->kind == CONTROL || p->kind == PAIRED) && now_ms() > p->deadline) {
        if (!frame(p, 9, NULL, 0)) return false;
        p->deadline = now_ms() + 20000;
    }
    if (events & POLLIN) {
        char raw[32768];
        ssize_t n = recv(p->fd, raw, sizeof(raw), 0);
        if (n <= 0) return n < 0 && (errno == EAGAIN || errno == EINTR);
        if (!push(&p->in, raw, n)) return false;
    }
    if (p->kind == HTTP && p->in.n && !handshake(p, token)) return false;
    if (p->kind == PAIRED || p->kind == CONTROL) return frames(p);
    return true;
}

static int listen_on(const char *addr) {
    char host[128];
    const char *colon = strrchr(addr, ':');
    if (!colon || (size_t)(colon - addr) >= sizeof(host) || !colon[1] ||
        colon[1 + strspn(colon + 1, "0123456789")])
        return -1;
    long port = strtol(colon + 1, NULL, 10);
    if (port > 65535) return -1;
    snprintf(host, sizeof(host), "%.*s", (int)(colon - addr), addr);
    struct sockaddr_in a = {.sin_family = AF_INET, .sin_port = htons(port)};
    if (inet_pton(AF_INET, eq(host, "localhost") ? "127.0.0.1" : *host ? host : "0.0.0.0", &a.sin_addr) != 1)
        return -1;
    int fd = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, 0);
    if (fd < 0) return -1;
    int one = 1;
    setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof(one));
    if (bind(fd, (void *)&a, sizeof(a)) || listen(fd, 64)) {
        close(fd);
        return -1;
    }
    return fd;
}

int relay_serve(cli_options *o) {
    yyjson_doc *doc = o->config ? read_config(o->config) : NULL;
    const char *log_error = configure_log(o, doc);
    if (log_error || (o->config && !doc)) {
        CLI_LOG(o, MORPH_ERR, "config_error", .error = log_error ?: "invalid relay configuration");
        yyjson_doc_free(doc);
        return 1;
    }
    V *cfg = yyjson_obj_get(yyjson_doc_get_root(doc), "relay");
    const char *token = o->relay_token ?: getenv("MISTER_MORPH_RELAY_TOKEN") ?: json_string(cfg, "token");
    const char *addr=o->listen?:getenv("MISTER_MORPH_RELAY_LISTEN")?:json_string(cfg,"listen")?:"127.0.0.1:9090";
    if (!token || !*token) {
        CLI_LOG(o, MORPH_ERR, "config_error", .error = "relay token is required");
        yyjson_doc_free(doc);
        return 1;
    }
    int sock = listen_on(addr);
    if (sock < 0) {
        CLI_LOG(o, MORPH_ERR, "listen_failed", .listen = addr);
        yyjson_doc_free(doc);
        return 1;
    }
    struct sigaction action = {.sa_handler = stop_relay};
    sigaction(SIGINT, &action, NULL);
    sigaction(SIGTERM, &action, NULL);
    for (int i = 0; i < LIMIT; i++) peers[i].fd = -1;
    CLI_LOG(o, MORPH_INFO, "relay_listening", .listen = addr);
    while (!stopped) {
        struct pollfd f[LIMIT + 1] = {{sock, POLLIN, 0}};
        for (int i = 0; i < LIMIT; i++) {
            relay_peer *p = &peers[i];
            bool pause = p->kind == WAITING || p->kind == CLOSING;
            f[i + 1] = (struct pollfd){p->fd, (pause ? 0 : POLLIN) | (p->out.n ? POLLOUT : 0), 0};
        }
        if (poll(f, LIMIT + 1, 200) < 0 && errno != EINTR) break;
        for (int i = 0; i < LIMIT; i++)
            if (peers[i].fd >= 0 && !service(peers + i, f[i + 1].revents, token)) release_peer(peers + i);
        if (f[0].revents & POLLIN) {
            int fd = accept4(sock, NULL, NULL, SOCK_NONBLOCK | SOCK_CLOEXEC);
            if (fd < 0) continue;
            int i = 0;
            while (i < LIMIT && peers[i].fd >= 0) i++;
            if (i == LIMIT)
                close(fd);
            else
                peers[i] = (relay_peer){.fd = fd, .deadline = now_ms() + 10000};
        }
    }
    for (int i = 0; i < LIMIT; i++)
        if (peers[i].fd >= 0) release_peer(peers + i);
    close(sock);
    yyjson_doc_free(doc);
    return 0;
}
