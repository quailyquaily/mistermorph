#include "pair.h"
#include "src/transport.h"
#include "src/runtime_internal.h"
#include <errno.h>
#include <mbedtls/base64.h>
#include <sys/stat.h>

// A single listener owns these small registries. Failed reads must not
// turn into writes of an empty list.
yyjson_mut_doc *console_registry(const cli_options *o, const char *file, char **path) {
    *path = state_path(o, file);
    if (!*path) return NULL;
    struct stat st;
    if (lstat(*path, &st)) {
        if (errno != ENOENT) return NULL;
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        yyjson_mut_doc_set_root(d, yyjson_mut_arr(d));
        return d;
    }
    if (!S_ISREG(st.st_mode) || st.st_size > 1048576 || (st.st_mode & 077)) return NULL;
    yyjson_doc *src = yyjson_read_file(*path, 0, NULL, NULL);
    yyjson_mut_doc *d = yyjson_is_arr(yyjson_doc_get_root(src)) ? yyjson_doc_mut_copy(src, NULL) : NULL;
    yyjson_doc_free(src);
    return d;
}
bool console_save(const char *path, J *rows) {
    char *text = yyjson_mut_val_write(rows, 0, NULL);
    bool ok = text && strlen(text) <= 1048576 && write_atomic(path, text, 0600);
    free(text);
    return ok;
}

static bool add_endpoint(yyjson_mut_doc *d, J *rows, const char *id, const char *url, const char *code) {
    char rid[65];
    if (!id || !*id || eq(id, LOCAL_ENDPOINT) || strlen(id) > 48 ||
        id[strspn(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")] ||
        !valid_relay_url(url) || !code || !routing_id(code, rid) || count(rows) >= 64)
        return false;
    size_t i, n;
    J *row;
    each(rows, i, n, row) if (eq(str(row, "endpoint_ref"), id)) return false;
    row = yyjson_mut_arr_add_obj(d, rows);
    return row && yyjson_mut_obj_add_str(d, row, "endpoint_ref", id) &&
           yyjson_mut_obj_add_str(d, row, "url", url) && yyjson_mut_obj_add_str(d, row, "code", code);
}

// A pairing code must never be exposed as an HTTP bearer token to a Go runtime.
static yyjson_mut_doc *endpoint_registry(const cli_options *o, char **file) {
#ifdef MORPH_SQLITE
    if (o->state && !o->config) {
        yyjson_mut_doc *saved = NULL;
        if (!load_paired_endpoints(o->state, &saved)) return NULL;
        if (saved) return saved;
    }
#endif
    return console_registry(o, "console/endpoints.json", file);
}

// The HTTP listener is single threaded. Probe on use so a slow relay never stalls the endpoint list.
static struct {
    long checked;
    bool connected;
} health[64];

static int paired_proxy(const cli_options *o, const char *ref, const char *method, const char *path,
                        const char *body, char **out) {
    if (!ref || !path || !paired_resource(method, path)) return 400;
    char *file = NULL;
    yyjson_mut_doc *d = endpoint_registry(o, &file);
    J *rows = yyjson_mut_doc_get_root(d), *row;
    int status = rows ? 404 : 500;
    size_t i, n;
    each(rows, i, n, row) if (eq(str(row, "endpoint_ref"), ref)) {
        char uri[910];
        snprintf(uri, sizeof uri, "/api/%s", path);
        paired *p = connect_endpoint(str(row, "url"), str(row, "code"));
        status = p ? endpoint_request(p, method, uri, body, out) : 502;
        if (p) pair_close(p);
        if (i < 64) {
            health[i].connected = status != 502;
            health[i].checked = now_ms();
        }
        break;
    }
    yyjson_mut_doc_free(d);
    free(file);
    return status;
}

static bool save_endpoints(const cli_options *o, const char *file, J *rows, int revision) {
    memset(health, 0, sizeof health);
#ifdef MORPH_SQLITE
    if (o->state && !o->config) return save_paired_endpoints(o->state_dir, rows, revision);
#else
    (void)o;
    (void)revision;
#endif
    return file && console_save(file, rows);
}

int endpoint_preferences(const cli_options *o, yyjson_mut_doc *d, J *reply, V *changes, int revision) {
    char *file = NULL;
    yyjson_mut_doc *registry = endpoint_registry(o, &file);
    J *rows = yyjson_mut_doc_get_root(registry), *row;
    size_t i, n;
    int status = 500;
    if (!rows) goto done;
    if (changes) {
        status = 400;
        if (!yyjson_is_arr(changes) || yyjson_arr_size(changes) > 64) goto done;
        J *next = yyjson_mut_arr(registry);
        V *item;
        yyjson_arr_foreach(changes, i, n, item) {
            const char *id = json_string(item, "name"), *url = json_string(item, "url"),
                       *code = json_string(item, "auth_token");
            const char *original = json_string(item, "original_name");
            if (!code || !*code) {
                size_t j, m;
                each(rows, j, m, row) if (original && eq(original, str(row, "endpoint_ref")) && url &&
                                          eq(url, str(row, "url"))) {
                    code = str(row, "code");
                    break;
                }
            }
            if (!add_endpoint(registry, next, id, url, code)) goto done;
        }
        status = save_endpoints(o, file, next, revision) ? 200 : errno == EAGAIN ? 409 : 500;
    } else {
        J *list = yyjson_mut_obj_add_arr(d, reply, "endpoints");
        each(rows, i, n, row) {
            J *ep = yyjson_mut_arr_add_obj(d, list);
            yyjson_mut_obj_add_strcpy(d, ep, "name", str(row, "endpoint_ref"));
            yyjson_mut_obj_add_strcpy(d, ep, "url", str(row, "url"));
            yyjson_mut_obj_add_bool(d, ep, "auth_token_configured", *str(row, "code") != 0);
        }
        status = 200;
    }
done:
    yyjson_mut_doc_free(registry);
    free(file);
    return status;
}

static int endpoints(const cli_options *o, bool post, const char *resource, V *v, char **out) {
    if (eq(resource, "proxy")) {
        V *data = yyjson_obj_get(v, "body");
        if (!post || (data && !yyjson_is_obj(data))) return 400;
        char *body = data ? yyjson_val_write(data, 0, NULL) : NULL;
        if (data && !body) return 500;
        int rc = paired_proxy(o, json_string(v, "endpoint_ref"), body ? "POST" : "GET",
                              json_string(v, "path"), body, out);
        free(body);
        return rc;
    }
    char *file = NULL;
    yyjson_mut_doc *d = endpoint_registry(o, &file);
    J *rows = yyjson_mut_doc_get_root(d), *row, *found = NULL;
    int status = 500;
    if (!rows) goto done;
    const char *id = json_string(v, "endpoint_ref") ?: "";
    size_t i, n, pos = 0;
    each(rows, i, n, row) if (eq(str(row, "endpoint_ref"), id)) {
        found = row;
        pos = i;
        break;
    }
    if (post) {
        status = 400;
        if (yyjson_is_true(yyjson_obj_get(v, "remove"))) {
            if (!found) goto done;
            yyjson_mut_arr_remove(rows, pos);
        } else {
            const char *url = json_string(v, "url"), *code = json_string(v, "code");
            if (found) yyjson_mut_arr_remove(rows, pos);
            if (!add_endpoint(d, rows, id, url, code)) goto done;
        }
        if (!save_endpoints(o, file, rows, -1)) {
            status = 500;
            goto done;
        }
    }
    J *root = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, root, "items");
    for (i = 0; i <= count(rows); i++) {
        row = i ? at(rows, i - 1) : NULL;
        J *r = yyjson_mut_arr_add_obj(d, items);
        const char *ref = row ? str(row, "endpoint_ref") : LOCAL_ENDPOINT;
        yyjson_mut_obj_add_str(d, r, "endpoint_ref", ref);
        yyjson_mut_obj_add_str(d, r, "name", row ? ref : "Morph");
        yyjson_mut_obj_add_bool(d, r, "can_submit", true);
        yyjson_mut_obj_add_str(d, r, "submit_endpoint_ref", ref);
        yyjson_mut_obj_add_str(d, r, "mode", row ? "e2e" : "console");
        if (row) {
            bool pending = i > 64 || !health[i - 1].checked || now_ms() - health[i - 1].checked > 30000;
            yyjson_mut_obj_add_bool(d, r, "health_pending", pending);
            yyjson_mut_obj_add_bool(d, r, "connected", !pending && health[i - 1].connected);
            yyjson_mut_obj_add_str(d, r, "url", str(row, "url"));
        } else {
            yyjson_mut_obj_add_str(d, r, "url", "in-process://console-local");
            yyjson_mut_obj_add_bool(d, r, "connected", true);
            yyjson_mut_obj_add_bool(d, r, "health_pending", false);
            const char *raw = o->cfg.identity;
            yyjson_doc *identity = raw ? yyjson_read(raw, strlen(raw), 0) : NULL;
            const char *name = json_string(yyjson_doc_get_root(identity), "name");
            yyjson_mut_obj_add_strcpy(d, r, "agent_name", name && *name ? name : "Morph");
            yyjson_doc_free(identity);
        }
    }
    *out = yyjson_mut_val_write(root, 0, NULL);
    status = *out ? 200 : 500;
done:
    free(file);
    yyjson_mut_doc_free(d);
    return status;
}

static int workspace(morph_runtime *rt, const char *resource, V *v, char **out) {
    morph_engine *e = rt->engine;
    if (e->dir < 0 || e->acp_config) return 403;
    const char *path = json_string(v, "path");
    if (!path || !*path || strlen(path) > 1024 || strpbrk(path, "\r\n")) return 400;
    if (eq(resource, "workspace")) {
        // Anchor all switches to the descriptor opened at startup, even if
        // another process renames a directory during the session.
        if (rt->workspace_root < 0) rt->workspace_root = fcntl(e->dir, F_DUPFD_CLOEXEC, 3);
        int root = fcntl(rt->workspace_root, F_DUPFD_CLOEXEC, 3);
        if (root < 0) return 404;
        int fd = root;
        if (!eq(path, ".")) {
            fd = workspace_open(root, path, O_RDONLY | O_DIRECTORY);
            close(root);
        }
        if (fd < 0) return 404;
        char *name = strdup(path);
        pthread_mutex_lock(&rt->lock);
        bool busy = false;
        for (task *t = rt->first; t; t = t->next)
            if (t->status < DONE) busy = true;
        if (!busy && name) {
            close(e->dir);
            e->dir = fd;
            free(rt->workspace);
            rt->workspace = name;
        }
        pthread_mutex_unlock(&rt->lock);
        if (busy || !name) {
            close(fd);
            free(name);
            return 409;
        }
        *out = morph_settings_json(rt, true);
        return 200;
    }
    bool upload = eq(resource, "attachments");
    const size_t cap = 768 * 1024;
    unsigned char *raw = malloc(cap + 1);
    size_t len = 0;
    if (!raw) return 500;
    char target[256];
    int status = 400, fd = -1;
    char *base = NULL;
    if (upload) {
        const char *data = json_string(v, "data");
        char salt[65];
        if (strlen(path) > 160 || *path == '.' || strpbrk(path, "/\\") || !data || !*data ||
            mbedtls_base64_decode(raw, cap, &len, (const unsigned char *)data, strlen(data)) || !len ||
            !random_hex_32(salt))
            goto done;
        snprintf(target, sizeof target, "upload-%.16s-%s", salt, path);
        path = target;
        fd = workspace_open(e->dir, path, O_WRONLY | O_CREAT | O_EXCL);
        if (fd < 0) goto done;
        size_t off = 0;
        while (off < len) {
            ssize_t k = write(fd, raw + off, len - off);
            if (k <= 0) {
                unlinkat(e->dir, path, 0);
                status = 500;
                goto done;
            }
            off += k;
        }
    } else {
        fd = workspace_open(e->dir, path, O_RDONLY);
        struct stat st;
        status = 404;
        if (fd < 0 || fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_nlink != 1) goto done;
        if (st.st_size < 0 || (size_t)st.st_size > cap) {
            status = 413;
            goto done;
        }
        while (len < (size_t)st.st_size) {
            ssize_t k = read(fd, raw + len, st.st_size - len);
            if (k <= 0) goto done;
            len += k;
        }
        size_t size = 4 * ((len + 2) / 3) + 1, n;
        base = calloc(1, size);
        if (!base || mbedtls_base64_encode((unsigned char *)base, size, &n, raw, len)) goto done;
    }
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *result = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, result, "path", path);
    yyjson_mut_obj_add_uint(d, result, "size", len);
    if (base) yyjson_mut_obj_add_str(d, result, "data", base);
    *out = yyjson_mut_val_write(result, 0, NULL);
    yyjson_mut_doc_free(d);
    status = *out ? 200 : 500;
done:
    if (fd >= 0) close(fd);
    free(raw);
    free(base);
    return status;
}

static bool layout_keys(V *list, size_t limit) {
    if (!yyjson_is_arr(list) || yyjson_arr_size(list) > limit) return false;
    size_t i, n;
    V *v;
    yyjson_arr_foreach(list, i, n, v) {
        if (!yyjson_is_str(v) || !yyjson_get_len(v) || yyjson_get_len(v) > 160) return false;
    }
    return true;
}

static int topic_layout(const cli_options *o, const char *method, const char *body, char **out) {
    char *dir = state_path(o, "topics"), *file = state_path(o, "topics/layout.json");
    int status = 500;
    if (!dir || !file || !ensure_directory(dir)) goto done;
    if (eq(method, "GET")) {
        struct stat st;
        if (lstat(file, &st)) {
            if (errno == ENOENT) *out = strdup("{\"tag_order\":[],\"topic_order\":{}}");
        } else if (S_ISREG(st.st_mode) && st.st_size <= 1048576)
            *out = read_document(file);
    } else if (eq(method, "PUT")) {
        yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
        V *root = yyjson_doc_get_root(doc), *groups = yyjson_obj_get(root, "topic_order"), *k, *v;
        bool ok = layout_keys(yyjson_obj_get(root, "tag_order"), 500) && yyjson_is_obj(groups) &&
                  yyjson_obj_size(groups) <= 500;
        size_t i, n;
        yyjson_obj_foreach(groups, i, n, k, v) if (yyjson_get_len(k) > 160 || !layout_keys(v, 2000)) ok =
            false;
        if (ok && write_atomic(file, body, 0600)) *out = strdup(body);
        if (!ok) status = 400;
        yyjson_doc_free(doc);
    } else
        status = 405;
done:
    free(dir);
    free(file);
    return *out ? 200 : status;
}

int console_admin(morph_runtime *rt, const cli_options *o, bool post, char *resource, const char *body,
                  char **out) {
    bool settings_path = eq(resource, "settings/config") ||
                         !strncmp(resource, "settings/config?profile=", 24) || eq(resource, "secrets/keys") ||
                         eq(resource, "secrets/reveal");
    bool endpoint_path = eq(resource, "endpoints") || eq(resource, "proxy");
    bool file_path = post && (eq(resource, "workspace") || eq(resource, "attachments") ||
                              eq(resource, "artifacts/preview"));
    if (!settings_path && !endpoint_path && !file_path) return runtime_route(rt, post, resource, body, out);
    yyjson_doc *doc = post ? yyjson_read(body, strlen(body), 0) : NULL;
    V *v = yyjson_doc_get_root(doc);
    int status;
    if (settings_path)
        status = console_settings(o, post, v, resource, out);
    else if (endpoint_path)
        status = endpoints(o, post, resource, v, out);
    else
        status = workspace(rt, resource, v, out);
    yyjson_doc_free(doc);
    return status;
}

// Decode one URLSearchParams component. Nested query escapes belong to the target URI.
bool decode_component(char *s) {
    char *out = s;
    while (*s) {
        unsigned char ch = *s++;
        if (ch == '%') {
            if (strspn(s, "0123456789abcdefABCDEF") < 2) return false;
            char digits[3] = {s[0], s[1], 0};
            ch = strtoul(digits, NULL, 16);
            s += 2;
        } else if (ch == '+')
            ch = ' ';
        if (ch < 32 || ch == 127) return false;
        *out++ = ch;
    }
    *out = 0;
    return true;
}

int console_proxy(int fd, morph_runtime *rt, const cli_options *o, const char *method, char *resource,
                  const char *body, char **out) {
    char *q = strchr(resource, '?'), *ref = NULL, *path = NULL;
    if (!q) return 400;
    *q++ = 0;
    bool download = eq(resource, "proxy/download");
    while (q) {
        char *arg = strsep(&q, "&"), *key = strsep(&arg, "=");
        if (!arg || !decode_component(arg)) return 400;
        if (eq(key, "endpoint") && !ref)
            ref = arg;
        else if (eq(key, "uri") && !path)
            path = arg;
        else
            return 400;
    }
    if (!ref || !*ref || !path || *path++ != '/' || !*path || *path == '/' || strstr(path, "..") ||
        strpbrk(path, "#\\"))
        return 400;
    bool post = eq(method, "POST"), read = eq(method, "GET") || eq(method, "HEAD");
    if (download && !read) return 405;
    if (!eq(ref, LOCAL_ENDPOINT))
        return paired_proxy(o, ref, read ? "GET" : method, path, read ? NULL : body, out);
    if (!strncmp(path, "shutdown", 8)) return 403;
    if (download && eq(path, "persona/profile_image")) {
        cli_options files = *o;
        files.static_dir = o->state_dir;
        char image[] = "persona/profile_image.webp";
        return console_asset(fd, &files, image, eq(method, "HEAD"));
    }
    if (download) return 404;
    if (read && (!strncmp(path, "logs/", 5) || !strncmp(path, "audit/", 6)))
        return console_logs(o, path, out);
    if (eq(path, "llm/profiles") && read) return console_settings(o, false, NULL, path, out);
    if (eq(path, "topics/layout")) return topic_layout(o, method, body, out);
    if (!strncmp(path, "topics/", 7) && !post && !read)
        return topic_change_route(rt, method, path, body, out);
#ifdef MORPH_SQLITE
    int status = console_state(o, method, path, body, out);
    if (status) return status;
#endif
    if (!post && !read) return 405;
    return runtime_route(rt, post, path, body, out);
}
