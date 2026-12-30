#include <limits.h>
#include "websocket.h"
#include <mbedtls/sha256.h>
#include <mbedtls/base64.h>
#include <mbedtls/pk.h>
#include "src/internal.h"
#include <mbedtls/platform_util.h>
#include <sys/stat.h>
#include <sys/random.h>
#include <sys/socket.h>
#include <mbedtls/constant_time.h>

#include "console.inc"

typedef struct {
    char key[65], device[65];
    long expires;
} session;
static session sessions[64];
static long blocked_until;
static unsigned failures;

static bool matches(const char *actual, const char *expected) {
    return actual && expected && *expected && strlen(actual) == strlen(expected) &&
           !mbedtls_ct_memcmp(actual, expected, strlen(expected));
}

typedef struct {
    char id[65], nonce[65];
    long expires;
} challenge;
static challenge challenges[128];
static char server_id[65];

static bool trust_identity(const cli_options *o) {
    if (!*server_id) {
        char *file = state_path(o, "console/trust-id");
        char *saved = file ? read_document(file) : NULL;
        char key[65];
        bool valid = saved && strlen(saved) == 64 && strspn(saved, "0123456789abcdef") == 64;
        if (valid)
            strcpy(server_id, saved);
        else if (file && access(file, F_OK) && random_hex_32(key) && write_atomic(file, key, 0600))
            strcpy(server_id, key);
        free(saved);
        free(file);
    }
    return *server_id != 0;
}

static int challenge_issue(const cli_options *o, const char *body, char **out) {
    yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
    const char *id = json_string(yyjson_doc_get_root(doc), "device_id");
    int status = 400;
    if (!id || !*id || strlen(id) > 64 || strpbrk(id, "\r\n")) goto done;
    status = 500;
    if (!trust_identity(o)) goto done;
    challenge *c = challenges;
    for (size_t i = 1; i < 128; i++)
        if (challenges[i].expires < c->expires) c = challenges + i;
    if (!random_hex_32(c->nonce)) goto done;
    strcpy(c->id, id);
    c->expires = now_ms() + 120000;
    if (asprintf(out, "{\"challenge\":\"%s\",\"server_id\":\"%s\"}", c->nonce, server_id) < 0) *out = NULL;
    status = *out ? 200 : 500;
done:
    yyjson_doc_free(doc);
    return status;
}

static bool trust_key(const char *encoded, const char *id, V *login) {
    unsigned char der[384], sig[80], hash[32];
    size_t n;
    if (!encoded || strlen(encoded) > 512 ||
        mbedtls_base64_decode(der, sizeof der, &n, (const unsigned char *)encoded, strlen(encoded)))
        return false;
    mbedtls_pk_context key;
    mbedtls_pk_init(&key);
    bool valid = !mbedtls_pk_parse_public_key(&key, der, n) && mbedtls_pk_can_do(&key, MBEDTLS_PK_ECDSA) &&
                 mbedtls_ecp_keypair_get_group_id(mbedtls_pk_ec(key)) == MBEDTLS_ECP_DP_SECP256R1;
    if (valid && login) {
        valid = false;
        const char *nonce = json_string(login, "challenge"), *signature = json_string(login, "signature");
        for (size_t i = 0; i < 128; i++) {
            challenge *c = challenges + i;
            if (c->expires <= now_ms() || !matches(nonce, c->nonce) || !eq(id, c->id)) continue;
            c->expires = 0;
            char message[256];
            int len = snprintf(message, sizeof message, "mistermorph-console-device-trust-v1\n%s\n%s\n%s",
                               server_id, id, nonce);
            valid = len > 0 && len < (int)sizeof message && signature && strlen(signature) <= 112 &&
                    !mbedtls_base64_decode(sig, sizeof sig, &n, (const unsigned char *)signature,
                                           strlen(signature)) &&
                    n && !mbedtls_sha256((unsigned char *)message, len, hash, 0) &&
                    !mbedtls_pk_verify(&key, MBEDTLS_MD_SHA256, hash, sizeof hash, sig, n);
            break;
        }
    }
    mbedtls_pk_free(&key);
    return valid;
}

// musl crypt_blowfish writes a 60-byte bcrypt string and its terminator.
extern char *__crypt_blowfish(const char *, const char *, char *);
bool console_hash_password(const char *password, char hash[64]) {
    // bcrypt uses 21 full base64 digits and two significant bits in the last digit.
    static const char alphabet[] = "./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";
    unsigned char random[22];
    if (getrandom(random, sizeof random, 0) != sizeof random) return false;
    char salt[30] = "$2b$10$";
    random[21] &= 0x30;
    for (size_t i = 0; i < sizeof random; i++) salt[7 + i] = alphabet[random[i] & 63];
    return __crypt_blowfish(password, salt, hash) && strlen(hash) == 60;
}

static bool verify_password(const cli_options *o, const char *candidate) {
    if (!candidate) return false;
    if (!o->password_hash) return matches(candidate, o->password);
    if (strlen(candidate) > 72) return false;
    char data[64] = {0};
    const char *computed = __crypt_blowfish(candidate, o->password_hash, data);
    bool ok = matches(computed, o->password_hash);
    mbedtls_platform_zeroize(data, sizeof data);
    return ok;
}

static int devices(const cli_options *o, session *current, bool post, const char *resource, const char *body,
                   char **out) {
    char *file = NULL;
    yyjson_mut_doc *d = console_registry(o, "console/devices.json", &file);
    J *rows = yyjson_mut_doc_get_root(d), *row;
    yyjson_doc *doc = post ? yyjson_read(body, strlen(body), 0) : NULL;
    V *input = yyjson_doc_get_root(doc);
    const char *id = json_string(input, "id") ?: "";
    int status = 500;
    if (!rows) goto done;
    J *result = yyjson_mut_obj(d);
    size_t n, i;
    time_t now = time(NULL);
    char key[65];
    if (eq(resource, "auth/trust/login")) {
        status = 401;
        id = json_string(yyjson_obj_get(input, "device"), "id") ?: "";
        each(rows, i, n, row) if (eq(id, str(row, "id")) &&
                                  yyjson_mut_get_sint(get(row, "expires_at")) > now && strlen(id) == 64 &&
                                  trust_key(str(row, "public_key"), id, input)) {
            strcpy(current->device, id);
            status = 200;
            break;
        }
        goto done;
    }
    if (post && eq(resource, "auth/devices/trust")) {
        if (!verify_password(o, json_string(input, "password"))) {
            status = 403;
            goto done;
        }
        const char *public_key = json_string(input, "public_key");
        if (!trust_key(public_key, NULL, NULL)) {
            status = 400;
            goto done;
        }
        const char *name = json_string(input, "name") ?: "Browser";
        if (!name || !*name || strlen(name) > 96) {
            status = 400;
            goto done;
        }
        if (*current->device) {
            status = 409;
            goto done;
        }
        for (i = count(rows); i; i--)
            if (yyjson_mut_get_sint(get(at(rows, i - 1), "expires_at")) <= now)
                yyjson_mut_arr_remove(rows, i - 1);
        if (count(rows) >= 64 || !trust_identity(o) || !random_hex_32(key)) goto done;
        row = yyjson_mut_arr_add_obj(d, rows);
        yyjson_mut_obj_add_str(d, row, "name", name);
        yyjson_mut_obj_add_str(d, row, "id", key);
        yyjson_mut_obj_add_str(d, row, "public_key", public_key);
        yyjson_mut_obj_add_int(d, row, "expires_at", now + 90 * 86400);
        if (!console_save(file, rows)) goto done;
        strcpy(current->device, key);
        yyjson_mut_obj_add_str(d, result, "device_id", key);
        yyjson_mut_obj_add_bool(d, result, "trusted", true);
        yyjson_mut_obj_add_str(d, result, "server_id", server_id);
    } else if (post && eq(resource, "auth/devices/revoke")) {
        if (!*id) {
            status = 400;
            goto done;
        }
        each(rows, i, n, row) if (eq(str(row, "id"), id)) break;
        if (i >= count(rows)) {
            status = 404;
            goto done;
        }
        yyjson_mut_arr_remove(rows, i);
        if (!console_save(file, rows)) goto done;
        for (i = 0; i < 64; i++)
            if (eq(sessions[i].device, id)) memset(&sessions[i], 0, sizeof(session));
        yyjson_mut_obj_add_bool(d, result, "ok", true);
    } else if (!post && eq(resource, "auth/devices")) {
        J *items = yyjson_mut_obj_add_arr(d, result, "items");
        each(rows, i, n, row) {
            yyjson_mut_obj_remove_key(row, "public_key");
            yyjson_mut_obj_add_bool(d, row, "current", eq(current->device, str(row, "id")));
            yyjson_mut_arr_append(items, yyjson_mut_val_mut_copy(d, row));
        }
    } else {
        status = 404;
        goto done;
    }
    *out = yyjson_mut_val_write(result, 0, NULL);
    status = *out ? 200 : 500;
done:
    free(file);
    yyjson_doc_free(doc);
    yyjson_mut_doc_free(d);
    return status;
}

// Each ticket is single-use and bound to the issuing login session.
// The listener owns the sockets. A slow reader reconnects by HTTP.
typedef struct {
    session *owner;
    char key[65], ticket[65], task[32], *previous;
    long deadline, next;
    int fd;
} stream;
static stream streams[64];

static int stream_ticket(session *owner, const char *body, char **out) {
    yyjson_doc *d = yyjson_read(body, strlen(body), 0);
    V *v = yyjson_doc_get_root(d);
    const char *id = json_string(v, "task_id");
    int status = 400;
    if (!yyjson_is_obj(v) || (yyjson_obj_get(v, "task_id") && (!id || !*id || strlen(id) >= 32))) goto done;
    status = 503;
    for (size_t i = 0; i < 64; i++) {
        stream *s = streams + i;
        if (s->owner) continue;
        if (!random_hex_32(s->ticket)) break;
        s->owner = owner;
        s->deadline = now_ms() + 30000;
        s->fd = -1;
        strcpy(s->key, owner->key);
        strcpy(s->task, id ?: "");
        if (asprintf(out, "{\"ticket\":\"%s\",\"expires_in\":30}", s->ticket) < 0) *out = NULL;
        status = *out ? 200 : 500;
        break;
    }
done:
    yyjson_doc_free(d);
    return status;
}

int console_upgrade(int fd, const char *resource, const char *key) {
    char accept[32];
    if (!ws_accept(accept, key)) return 400;
    const char *query = strchr(resource, '?');
    if (!query || strncmp(query, "?ticket=", 8)) return 401;
    long now = now_ms();
    for (size_t i = 0; i < 64; i++) {
        stream *s = streams + i;
        if (!s->owner || s->fd >= 0 || s->deadline <= now || !matches(query + 8, s->ticket) ||
            s->owner->expires <= now || !matches(s->key, s->owner->key))
            continue;
        if ((*s->task && strncmp(resource, "stream/ws?", 10)) ||
            (!*s->task && strncmp(resource, "notifications/ws?", 17)))
            return 403;
        char header[256];
        int n = snprintf(header, sizeof header,
                         "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: "
                         "Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
                         accept);
        if (!send_all(fd, header, n)) return 0;
        s->fd = fcntl(fd, F_DUPFD_CLOEXEC, 3);
        s->ticket[0] = 0;
        return 0;
    }
    return 401;
}

static bool stream_update(stream *s, morph_runtime *rt, long now) {
    if (!rt || s->owner->expires <= now || !matches(s->key, s->owner->key)) return false;
    if (s->fd < 0) return now < s->deadline;
    if (now < s->next) return true;
    struct pollfd poller = {s->fd, POLLIN, 0};
    if (poll(&poller, 1, 0) > 0) return false;
    s->next = now + (*s->task ? 80 : 1000);
    char *json = *s->task ? morph_task_json(rt, s->task, false) : morph_notifications_json(rt);
    if (!json) return false;
    if (s->previous && eq(json, s->previous)) {
        free(json);
        return true;
    }
    free(s->previous);
    s->previous = json;
    unsigned char header[10];
    size_t n = strlen(json), k = ws_header(header, 1, n);
    struct iovec vec[] = {{header, k}, {json, n}};
    struct msghdr msg = {.msg_iov = vec, .msg_iovlen = 2};
    return sendmsg(s->fd, &msg, MSG_NOSIGNAL | MSG_DONTWAIT) == (ssize_t)(k + n);
}

int console_tick(morph_runtime *rt) {
    long now = now_ms();
    int timeout = 250;
    for (size_t i = 0; i < 64; i++) {
        stream *s = streams + i;
        if (!s->owner) continue;
        if (!stream_update(s, rt, now)) {
            if (s->fd >= 0) {
                send(s->fd, "\x88\x00", 2, MSG_DONTWAIT | MSG_NOSIGNAL);
                close(s->fd);
            }
            free(s->previous);
            *s = (stream){0};
        } else if (s->fd >= 0 && *s->task)
            timeout = 80;
    }
    return timeout;
}

static const char *mime(const char *);
static int send_asset(int, bool, int, const char *, size_t, const char *, bool);
typedef struct {
    char key[65], session_key[65], path[768];
    session *owner;
    int file;
    long expires;
} preview_ticket;
static preview_ticket previews[32];

static void expire_previews(long now) {
    for (size_t i = 0; i < 32; i++) {
        preview_ticket *t = &previews[i];
        if (!*t->key) continue;
        if (t->expires <= now ||
            (t->owner && (t->owner->expires <= now || !matches(t->session_key, t->owner->key)))) {
            close(t->file);
            memset(t, 0, sizeof *t);
        }
    }
}
void preview_close(void) { expire_previews(LONG_MAX); }
static int preview_read(int fd, char *resource, bool head) {
    expire_previews(now_ms());
    char *path = resource, *ticket = strsep(&path, "/");
    if (!path || !decode_component(path)) return 400;
    for (size_t i = 0; i < 32; i++) {
        preview_ticket *t = previews + i;
        if (!*t->key || !matches(ticket, t->key) || !eq(path, t->path)) continue;
        int input = fcntl(t->file, F_DUPFD_CLOEXEC, 3);
        struct stat st;
        if (input < 0) return 500;
        if (fstat(input, &st) || st.st_nlink != 1 || lseek(input, 0, SEEK_SET) < 0) {
            close(input);
            return 404;
        }
        return send_asset(fd, head, input, NULL, st.st_size, mime(path), true);
    }
    return 404;
}
static int preview_issue(morph_runtime *rt, const cli_options *o, session *owner, bool renew,
                         const char *body, char **out) {
    long now = now_ms();
    expire_previews(now);
    yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
    V *v = yyjson_doc_get_root(doc);
    const char *path = json_string(v, "path"), *ticket = json_string(v, "ticket"),
               *ref = json_string(v, "endpoint_ref");
    int status = 400;
    if (renew && !ticket) goto done;
    if (!renew && (!path || !*path || strlen(path) >= 768 || strpbrk(path, "\\%?#\r\n") || !mime(path) ||
                   denied_path(o->settings, "read_file", path) || (ref && !eq(ref, LOCAL_ENDPOINT)) ||
                   !yyjson_equals_str(yyjson_obj_get(v, "dir_name"), "workspace_dir")))
        goto done;
    status = renew ? 404 : 503;
    for (size_t i = 0; i < 32; i++) {
        preview_ticket *t = previews + i;
        if (renew) {
            if (!*t->key || !matches(ticket, t->key) || t->owner != owner) continue;
        } else {
            if (*t->key) continue;
            int dir = runtime_directory(rt, json_string(v, "topic_id"));
            if (dir < 0) {
                status = 403;
                break;
            }
            int file = workspace_open(dir, path, O_RDONLY);
            close(dir);
            struct stat st;
            status = 404;
            if (file < 0) break;
            if (fstat(file, &st) || !S_ISREG(st.st_mode) || st.st_nlink != 1 || !random_hex_32(t->key)) {
                close(file);
                break;
            }
            t->owner = owner;
            t->file = file;
            strcpy(t->path, path);
            if (owner) strcpy(t->session_key, owner->key);
        }
        t->expires = now + 300000;
        const char *base = o->base_path ?: "";
        size_t n = strlen(base);
        while (n && base[n - 1] == '/') n--;
        char *url = NULL;
        status = 500;
        if (asprintf(&url, "%.*s/api/artifacts/preview/%s/%s", (int)n, base, t->key, t->path) < 0) break;
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        J *result = yyjson_mut_obj(d);
        yyjson_mut_obj_add_str(d, result, "entry_url", url);
        yyjson_mut_obj_add_str(d, result, "ticket", t->key);
        yyjson_mut_obj_add_int(d, result, "expires_in", 300);
        *out = yyjson_mut_val_write(result, 0, NULL);
        yyjson_mut_doc_free(d);
        free(url);
        status = *out ? 200 : 500;
        break;
    }
done:
    yyjson_doc_free(doc);
    return status;
}
int console_api(int fd, morph_runtime *rt, endpoint *host, cli_options *o, const char *token,
                const char *bearer, const char *method, char *resource, const char *body, size_t multipart,
                char **out) {
    bool post = eq(method, "POST");
    bool change = eq(method, "PUT") || eq(method, "DELETE") || eq(method, "PATCH");
    if (change && strncmp(resource, "topics/", 7) && strncmp(resource, "proxy?", 6) &&
        !eq(resource, "setup/secret") && strncmp(resource, "setup/file?", 11) &&
        strncmp(resource, "settings/", 9))
        return 405;
    long now = now_ms();
    bool required = o->password || o->password_hash;
    if (post && eq(resource, "auth/trust/challenge")) return challenge_issue(o, body, out);
    bool trusted = post && eq(resource, "auth/trust/login");
    bool login = trusted || (post && eq(resource, "auth/login"));
    if (!post && eq(resource, "auth/config")) {
        *out = strdup(required ? "{\"password_required\":true}" : "{\"password_required\":false}");
        return 200;
    }
    session *current = NULL, *available = NULL;
    for (size_t i = 0; i < sizeof(sessions) / sizeof(*sessions); i++) {
        session *s = sessions + i;
        if (s->expires <= now)
            available = s;
        else if (matches(bearer, s->key))
            current = s;
    }
    if (!post && !change && !strncmp(resource, "artifacts/preview/", 18))
        return preview_read(fd, resource + 18, eq(method, "HEAD"));
    if (login) {
        if (now < blocked_until) return 429;
        if (!available) return 503;
        memset(available, 0, sizeof(*available));
        yyjson_doc *d = yyjson_read(body, strlen(body), 0);
        const char *password = json_string(yyjson_doc_get_root(d), "password");
        bool ok = trusted ? devices(o, available, post, resource, body, out) == 200
                          : !required || verify_password(o, password);
        yyjson_doc_free(d);
        if (!ok) {
            if (++failures >= 5) {
                blocked_until = now + 30000;
                failures = 0;
            }
            return 401;
        }
        failures = 0;
        if (!available || !random_hex_32(available->key)) return 503;
        current = available;
    }
    // Pairing exposes a reusable remote credential. Require a session even
    // when the local browser obtains that session without a password.
    bool pairing = !strncmp(resource, "settings/console/pairing", 24) || eq(resource, "pairing/reconnect");
    if ((required || pairing) && !current && !matches(bearer, token)) return 401;
    if (eq(resource, "artifacts/preview-ticket") || eq(resource, "artifacts/preview-ticket/renew"))
        return post ? preview_issue(rt, o, current, !!strstr(resource, "/renew"), body, out) : 405;
    if (eq(resource, "system/restart")) return post ? request_restart(rt, o, body, out) : 405;
    if (eq(resource, "setup/secret")) {
        if (!eq(method, "PUT") && !eq(method, "DELETE")) return 405;
        bool changed = false;
        return console_preferences(o, method, resource, body, out, &changed);
    }
    if (eq(resource, "secrets/info")) {
        if (post) return 405;
        if (asprintf(out, "{\"store\":\"%s\",\"password_required\":%s,\"reveal\":%s}",
                     o->config ? "file" : "sqlite", required ? "true" : "false",
                     o->config && !eq(o->config, "-") ? "true" : "false") < 0) {
            *out = NULL;
            return 500;
        }
        return 200;
    }
    if (eq(resource, "secrets/keys") && post) return 405;
    if (eq(resource, "secrets/reveal")) {
        if (!post) return 405;
        if (!current || !o->config || eq(o->config, "-")) return 403;
        if (now < blocked_until) return 429;
        yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
        bool valid = !required || verify_password(o, json_string(yyjson_doc_get_root(doc), "password"));
        yyjson_doc_free(doc);
        if (!valid) {
            if (++failures >= 5) {
                blocked_until = now + 30000;
                failures = 0;
            }
            return 403;
        }
        failures = 0;
        int status = console_admin(rt, o, post, resource, body, out);
        if (status == 200) CLI_LOG(o, MORPH_INFO, "console_secret_revealed", .source = "config");
        return status;
    }
    if (!strncmp(resource, "auth/codex/", 11) || !strncmp(resource, "auth/xai/", 9))
        return console_oauth(o, post, resource, body, out);
    if (!strncmp(resource, "proxy?", 6) || !strncmp(resource, "proxy/download?", 15))
        return console_proxy(fd, rt, o, method, resource, body, multipart, out);
    if (eq(resource, "settings/agent/models") || eq(resource, "settings/agent/test"))
        return post ? console_model_check(o, eq(resource, "settings/agent/models"), body, out) : 405;
    if (eq(resource, "settings/auto-update/check") || !strncmp(resource, "settings/auto-update/check?", 27))
        return post ? console_update_check(resource, out) : 405;
    if (eq(resource, "settings/console") || eq(resource, "settings/system") ||
        eq(resource, "settings/agent") || eq(resource, "settings/auto-update")) {
        bool changed = false;
        int status = console_preferences(o, method, resource, body, out, &changed);
        if (changed) {
            memset(challenges, 0, sizeof challenges);
            for (size_t i = 0; i < sizeof sessions / sizeof *sessions; i++)
                if (sessions + i != current) memset(sessions + i, 0, sizeof(session));
            if (current) current->device[0] = 0;
        }
        return status;
    }
#ifdef MORPH_SQLITE
    if (eq(resource, "setup/file?key=identity") || eq(resource, "setup/file?key=soul")) {
        char path[32];
        strcpy(path, eq(resource + 15, "identity") ? "persona/files/identity.yaml" : "persona/files/soul.md");
        int status = console_state(o, method, path, body, out);
        return status ?: 503;
    }
    if (eq(resource, "setup/integrity") && !post && !change) {
        int status = console_state(o, method, resource, body, out);
        return status ?: 503;
    }
#endif
    if (change) return topic_change_route(rt, method, resource, body, out);
    bool issue = login || (post && eq(resource, "auth/renew"));
    if (issue) {
        if (!current) return 401;
        current->expires = now + o->ttl;
    }
    bool whoami = !post && eq(resource, "auth/me");
    char stamp[32] = "";
    if ((issue || whoami) && current) {
        time_t when = time(NULL) + (current->expires - now) / 1000;
        struct tm utc;
        gmtime_r(&when, &utc);
        strftime(stamp, sizeof(stamp), "%Y-%m-%dT%H:%M:%SZ", &utc);
    }
    if (whoami) {
        yyjson_doc *profile = NULL;
        if (o->config && !eq(o->config, "-")) profile = read_config(o->config);
#ifdef MORPH_SQLITE
        else if (!o->config && o->state)
            profile = load_settings(o->state_dir, NULL, NULL);
#endif
        const char *user =
            (profile ? json_string(yyjson_obj_get(yyjson_doc_get_root(profile), "console"), "user_name")
                     : o->console_user)
                ?: "";
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        J *me = yyjson_mut_obj(d);
        yyjson_mut_obj_add_bool(d, me, "authenticated", true);
        yyjson_mut_obj_add_str(d, me, "account", "console");
        yyjson_mut_obj_add_str(d, me, "expires_at", stamp);
        yyjson_mut_obj_add_str(d, me, "user_name", user);
        yyjson_mut_obj_add_str(d, me, "display_name", *user ? user : "Console User");
        *out = yyjson_mut_val_write(me, 0, NULL);
        yyjson_doc_free(profile);
        yyjson_mut_doc_free(d);
        return *out ? 200 : 500;
    }
    if (issue) {
        if (asprintf(out,
                     "{\"ok\":true,\"authenticated\":true,\"access_token\":\"%s\",\"token_type\":\"Bearer\","
                     "\"expires_at\":\"%s\"}",
                     current->key, stamp) < 0) {
            *out = NULL;
            return 500;
        }
        return 200;
    }
    if (post && eq(resource, "auth/logout")) {
        if (current) memset(current, 0, sizeof(*current));
        *out = strdup("{\"ok\":true}");
        return 200;
    }
    if (!strncmp(resource, "auth/devices", 12))
        return current ? devices(o, current, post, resource, body, out) : 401;
    if (post && eq(resource, "stream/ticket")) return current ? stream_ticket(current, body, out) : 401;
    if (!post && eq(resource, "notifications/events")) {
        *out = morph_notifications_json(rt);
        return *out ? 200 : 500;
    }
    if (pairing || eq(resource, "settings/console/relay-status"))
        return pairing_api(host, post, resource, out);
    if (!strncmp(resource, "shutdown", 8)) return 403;
    return console_admin(rt, o, post, resource, body, out);
}

bool send_all(int fd, const void *data, size_t n) {
    const char *s = data;
    while (n) {
        ssize_t sent = send(fd, s, n, MSG_NOSIGNAL);
        if (sent <= 0) return false;
        s += sent;
        n -= sent;
    }
    return true;
}

static const char *mime(const char *file) {
    const char *ext = strrchr(file, '.');
    if (!ext) return NULL;
    if (eq(ext, ".html")) return "text/html; charset=utf-8";
    if (eq(ext, ".js") || eq(ext, ".mjs")) return "text/javascript";
    if (eq(ext, ".css")) return "text/css";
    if (eq(ext, ".woff2")) return "font/woff2";
    if (eq(ext, ".ico")) return "image/x-icon";
    if (eq(ext, ".svg")) return "image/svg+xml";
    if (eq(ext, ".webp")) return "image/webp";
    if (eq(ext, ".bin")) return "application/octet-stream";
    if (eq(ext, ".webmanifest")) return "application/manifest+json";
    if (eq(ext, ".jpg") || eq(ext, ".jpeg")) return "image/jpeg";
    if (eq(ext, ".gif")) return "image/gif";
    if (eq(ext, ".png")) return "image/png";
    if (eq(ext, ".wasm")) return "application/wasm";
    if (eq(ext, ".json")) return "application/json";
    return NULL;
}

static int send_asset(int fd, bool head, int input, const char *content, size_t n, const char *type,
                      bool preview) {
    char header[512];
    int len = snprintf(
        header, sizeof(header),
        "HTTP/1.1 200 OK\r\nContent-Type: %s\r\nContent-Length: %zu\r\nCache-Control: "
        "no-store\r\nX-Content-Type-Options: nosniff\r\n%sConnection: close\r\n\r\n",
        type, n,
        preview ? "Content-Security-Policy: sandbox allow-scripts; default-src 'none'; img-src data: blob:; "
                  "style-src 'unsafe-inline'; script-src 'unsafe-inline'\r\nReferrer-Policy: no-referrer\r\n"
                : "X-Frame-Options: DENY\r\n");
    if (send_all(fd, header, len) && !head) {
        if (input < 0)
            send_all(fd, content, n);
        else
            while (n) {
                char buf[16384];
                ssize_t got = read(input, buf, n < sizeof(buf) ? n : sizeof(buf));
                if (got <= 0 || !send_all(fd, buf, got)) break;
                n -= got;
            }
    }
    if (input >= 0) close(input);
    return 0;
}

// Static requests never follow links and never expose the state directory by default.
int console_asset(int fd, const cli_options *o, char *path, bool head) {
    path[strcspn(path, "?#")] = 0;
    if (strpbrk(path, "%\\") || *path == '.' || strstr(path, "/.")) return 404;
    const char *file = *path && strchr(path, '.') ? path : "index.html";
    const char *type = mime(file), *content = console_page;
    if (eq(path, "api/pwa/manifest.webmanifest")) {
        type = "application/manifest+json";
        content = console_manifest;
    } else if (eq(path, "api/pwa/icon")) {
        type = "image/svg+xml";
        content = console_icon;
    } else if (eq(path, "console_sw.js"))
        content = console_worker;
    if (!type) return 404;
    int input = -1;
    size_t n = strlen(content);
    if (o->static_dir && *o->static_dir) {
        input = open(o->static_dir, O_DIRECTORY | O_NOFOLLOW | O_RDONLY | O_CLOEXEC);
        if (input < 0) return 404;
        char copy[1024];
        if (strlen(file) >= sizeof(copy)) {
            close(input);
            return 404;
        }
        strcpy(copy, file);
        char *rest = copy, *part;
        while ((part = strsep(&rest, "/"))) {
            int next = openat(input, part,
                              O_RDONLY | O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK | (rest ? O_DIRECTORY : 0));
            close(input);
            if (next < 0) return 404;
            input = next;
        }
        struct stat st;
        if (fstat(input, &st) || !S_ISREG(st.st_mode) || st.st_nlink != 1) {
            close(input);
            return 404;
        }
        n = st.st_size;
    } else if (content == console_page && !eq(file, "index.html"))
        return 404;
    return send_asset(fd, head, input, content, n, type, false);
}
