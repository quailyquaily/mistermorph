#include "websocket.h"
#include "src/transport.h"
#include <errno.h>
#include <strings.h>
#include <sys/random.h>
#include <sys/socket.h>
#include <netdb.h>
#include <mbedtls/base64.h>
#include <mbedtls/ssl.h>
#include <psa/crypto.h>

struct ws_client {
    int fd;
    bool tls, replaced;
    long deadline;
    atomic_bool *stop;
    mbedtls_ssl_context ssl;
    mbedtls_ssl_config conf;
    mbedtls_x509_crt ca;
};

static int random_bytes(void *ctx, unsigned char *p, size_t n) {
    (void)ctx;
    return getrandom(p, n, 0) == (ssize_t)n ? 0 : -1;
}
static int socket_send(void *ctx, const unsigned char *p, size_t n) {
    ws_client *s = ctx;
    int rc = send(s->fd, p, n, MSG_NOSIGNAL);
    return rc < 0 && (errno == EAGAIN || errno == EINTR) ? MBEDTLS_ERR_SSL_WANT_WRITE : rc;
}
static int socket_recv(void *ctx, unsigned char *p, size_t n) {
    ws_client *s = ctx;
    int rc = recv(s->fd, p, n, 0);
    return rc < 0 && (errno == EAGAIN || errno == EINTR) ? MBEDTLS_ERR_SSL_WANT_READ : rc;
}
static bool wait_socket(ws_client *s, int result) {
    if (result != MBEDTLS_ERR_SSL_WANT_READ && result != MBEDTLS_ERR_SSL_WANT_WRITE) return false;
    struct pollfd fd = {s->fd, result == MBEDTLS_ERR_SSL_WANT_READ ? POLLIN : POLLOUT, 0};
    while (now_ms() < s->deadline && (!s->stop || !atomic_load(s->stop))) {
        int n = poll(&fd, 1, 200);
        if (n > 0) return true;
        if (n < 0 && errno != EINTR) break;
    }
    return false;
}
static bool transfer_bytes(ws_client *s, bool write_data, void *data, size_t n) {
    unsigned char *p = data;
    while (n) {
        if (s->stop && atomic_load(s->stop)) return false;
        size_t chunk = n < 8192 ? n : 8192;
        int rc =
            s->tls ? (write_data ? mbedtls_ssl_write(&s->ssl, p, chunk) : mbedtls_ssl_read(&s->ssl, p, chunk))
                   : (write_data ? socket_send(s, p, chunk) : socket_recv(s, p, chunk));
        if (rc <= 0) {
            if (!wait_socket(s, rc)) return false;
            continue;
        }
        n -= rc;
        p += rc;
    }
    return true;
}

static bool secure_socket(ws_client *s, const char *host) {
    const char *file = getenv("SSL_CERT_FILE") ?: "/etc/ssl/certs/ca-certificates.crt";
    if (psa_crypto_init() != PSA_SUCCESS || mbedtls_x509_crt_parse_file(&s->ca, file) < 0 ||
        mbedtls_ssl_config_defaults(&s->conf, MBEDTLS_SSL_IS_CLIENT, MBEDTLS_SSL_TRANSPORT_STREAM,
                                    MBEDTLS_SSL_PRESET_DEFAULT))
        return false;
    mbedtls_ssl_conf_ca_chain(&s->conf, &s->ca, NULL);
    mbedtls_ssl_conf_authmode(&s->conf, MBEDTLS_SSL_VERIFY_REQUIRED);
    mbedtls_ssl_conf_rng(&s->conf, random_bytes, NULL);
    if (mbedtls_ssl_setup(&s->ssl, &s->conf) || mbedtls_ssl_set_hostname(&s->ssl, host)) return false;
    mbedtls_ssl_set_bio(&s->ssl, s, socket_send, socket_recv, NULL);
    int rc;
    while ((rc = mbedtls_ssl_handshake(&s->ssl)))
        if (!wait_socket(s, rc)) return false;
    return !mbedtls_ssl_get_verify_result(&s->ssl);
}

void ws_close(ws_client *s) {
    if (!s) return;
    if (s->fd >= 0) close(s->fd);
    mbedtls_ssl_free(&s->ssl);
    mbedtls_ssl_config_free(&s->conf);
    mbedtls_x509_crt_free(&s->ca);
    free(s);
}
ws_client *ws_dial(const char *base, const char *path, const char *token, atomic_bool *stop) {
    bool tls = !strncmp(base, "https://", 8) || !strncmp(base, "wss://", 6);
    if (!tls && strncmp(base, "http://", 7) && strncmp(base, "ws://", 5)) return NULL;
    if (strlen(base) > 2048 || strpbrk(base, "@?# \t\r\n\\") || (token && strpbrk(token, "\r\n")))
        return NULL;
    const char *authority = strstr(base, "://") + 3, *prefix = authority + strcspn(authority, "/");
    size_t length = prefix - authority;
    if (!length || length >= 256) return NULL;
    char host[256];
    memcpy(host, authority, length);
    host[length] = 0;
    char *port = strchr(host, ':');
    if (port)
        *port++ = 0;
    else
        port = tls ? "443" : "80";
    if (!*host || !*port || port[strspn(port, "0123456789")] || strtol(port, NULL, 10) > 65535) return NULL;
    if (!tls && !eq(host, "127.0.0.1") && !eq(host, "localhost")) return NULL;
    struct addrinfo hints = {.ai_family = AF_INET, .ai_socktype = SOCK_STREAM}, *addresses = NULL;
    if (getaddrinfo(eq(host, "localhost") ? "127.0.0.1" : host, port, &hints, &addresses)) return NULL;
    ws_client *s = calloc(1, sizeof(*s));
    if (!s) {
        freeaddrinfo(addresses);
        return NULL;
    }
    s->tls = tls;
    s->fd = -1;
    s->stop = stop;
    s->deadline = now_ms() + 12000;
    mbedtls_ssl_init(&s->ssl);
    mbedtls_ssl_config_init(&s->conf);
    mbedtls_x509_crt_init(&s->ca);
    for (struct addrinfo *a = addresses; a; a = a->ai_next) {
        s->fd = socket(a->ai_family, SOCK_STREAM | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
        if (s->fd < 0) continue;
        if (!connect(s->fd, a->ai_addr, a->ai_addrlen)) break;
        int err;
        socklen_t size = sizeof(err);
        if (errno == EINPROGRESS && wait_socket(s, MBEDTLS_ERR_SSL_WANT_WRITE) &&
            !getsockopt(s->fd, SOL_SOCKET, SO_ERROR, &err, &size) && !err)
            break;
        close(s->fd);
        s->fd = -1;
    }
    freeaddrinfo(addresses);
    if (s->fd < 0 || (tls && !secure_socket(s, host))) goto fail;
    unsigned char random[16], key[32];
    size_t k;
    char expected[32], header[8192];
    if (random_bytes(NULL, random, 16) || mbedtls_base64_encode(key, 32, &k, random, 16) ||
        !ws_accept(expected, (char *)key))
        goto fail;
    int plen = strlen(prefix);
    while (plen && prefix[plen - 1] == '/') plen--;
    int n = snprintf(header, sizeof(header),
                     "GET %.*s%s HTTP/1.1\r\nHost: %.*s\r\nConnection: Upgrade\r\nUpgrade: "
                     "websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n%s%s%s\r\n",
                     plen, prefix, path, (int)length, authority, key, token ? "Authorization: Bearer " : "",
                     token ?: "", token ? "\r\n" : "");
    if (n < 0 || (size_t)n >= sizeof(header) || !transfer_bytes(s, true, header, n)) goto fail;
    size_t used = 0;
    while (used < sizeof(header) - 1) {
        if (!transfer_bytes(s, false, header + used, 1)) goto fail;
        if (++used >= 4 && !memcmp(header + used - 4, "\r\n\r\n", 4)) break;
    }
    header[used] = 0;
    if (strncmp(header, "HTTP/1.1 101 ", 13) || used == sizeof(header) - 1) goto fail;
    char *next = header;
    while (next) {
        char *line = strsep(&next, "\r\n");
        if (!strncasecmp(line, "Sec-WebSocket-Accept:", 21) &&
            eq(line + 21 + strspn(line + 21, " \t"), expected))
            return s;
    }
fail:
    ws_close(s);
    return NULL;
}

bool ws_send(ws_client *s, int op, const void *data, size_t n) {
    s->deadline = now_ms() + 45000;
    unsigned char h[14] = {128 | op, 128};
    size_t k = 2;
    if (n < 126)
        h[1] |= n;
    else {
        k = n <= 65535 ? 4 : 10;
        h[1] |= k == 4 ? 126 : 127;
        for (size_t i = 2; i < k; i++) h[i] = n >> (8 * (k - i - 1));
    }
    if (random_bytes(NULL, h + k, 4) || !transfer_bytes(s, true, h, k + 4)) return false;
    unsigned char buf[8192];
    for (size_t i = 0; i < n;) {
        size_t count = n - i < sizeof(buf) ? n - i : sizeof(buf);
        for (size_t j = 0; j < count; j++) buf[j] = ((const unsigned char *)data)[i + j] ^ h[k + (j % 4)];
        if (!transfer_bytes(s, true, buf, count)) return false;
        i += count;
    }
    return true;
}

char *ws_receive(ws_client *s, int op, size_t *length) {
    s->deadline = now_ms() + 45000;
    size_t size = 0;
    char *out = NULL;
    for (;;) {
        unsigned char h[10];
        if (!transfer_bytes(s, false, h, 2) || (h[0] & 112) || (h[1] & 128)) break;
        size_t n = h[1];
        if (n >= 126) {
            size_t k = n == 126 ? 2 : 8;
            if (!transfer_bytes(s, false, h + 2, k)) break;
            n = 0;
            for (size_t i = 0; i < k; i++) n = (n << 8) | h[i + 2];
        }
        int kind = h[0] & 15;
        if (kind == 8) {
            unsigned char code[2];
            if (n >= 2 && transfer_bytes(s, false, code, 2)) s->replaced = code[0] == 15 && code[1] == 160;
            break;
        }
        if (kind == 9 || kind == 10) {
            long deadline = s->deadline;
            char ping[125];
            if (n > 125 || !(h[0] & 128) || !transfer_bytes(s, false, ping, n) ||
                (kind == 9 && !ws_send(s, 10, ping, n)))
                break;
            s->deadline = s->stop ? now_ms() + 45000 : deadline;
            continue;
        }
        if (kind != (out ? 0 : op) || n > 4194304 - size) break;
        char *p = realloc(out, size + n + 1);
        if (!p) break;
        out = p;
        if (!transfer_bytes(s, false, out + size, n)) break;
        size += n;
        out[size] = 0;
        if (h[0] & 128) {
            *length = size;
            return out;
        }
    }
    free(out);
    return NULL;
}

bool ws_replaced(ws_client *s) { return s && s->replaced; }

size_t ws_header(unsigned char h[10], int op, size_t n) {
    h[0] = op | 128;
    size_t k = 2;
    if (n < 126)
        h[1] = n;
    else {
        h[1] = n <= 65535 ? 126 : 127;
        k = n <= 65535 ? 4 : 10;
        for (size_t i = 2; i < k; i++) h[i] = n >> ((k - 1 - i) * 8);
    }
    return k;
}
