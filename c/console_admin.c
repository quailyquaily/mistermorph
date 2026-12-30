#include <sys/wait.h>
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

int runtime_directory(morph_runtime *rt, const char *name) {
    pthread_mutex_lock(&rt->lock);
    topic *p;
    int fd = !runtime_topic(rt, name, &p)
                 ? -1
                 : fcntl(p && p->workspace ? p->dir : rt->engine->dir, F_DUPFD_CLOEXEC, 3);
    pthread_mutex_unlock(&rt->lock);
    return fd;
}
static int switch_workspace(morph_runtime *rt, const char *name, const char *path, char **out) {
    int status = runtime_workspace(rt, name, NULL, path);
    if (status == 200) *out = runtime_settings(rt, true, name);
    return status;
}

static int save_upload(int dir, const char *name, const void *data, size_t len, char path[256]) {
    if (dir < 0) return 403;
    if (!name || !*name || strlen(name) > 160 || *name == '.' || strpbrk(name, "/\\\r\n") || !len) return 400;
    if (len > 768 * 1024) return 413;
    char salt[65];
    if (!random_hex_32(salt)) return 500;
    snprintf(path, 256, "upload-%.16s-%s", salt, name);
    return workspace_create(dir, path, data, len) ? 200 : 500;
}

// NSH sends one file per multipart request. Bound each part before reading
// headers, and keep file bytes separate from the NUL-terminated JSON routes.
int upload_form(morph_runtime *rt, bool audio, const char *body, size_t len, char **out) {
    const char *end = body + len, *first = memmem(body, len, "\r\n", 2);
    if (!first || first - body > 72 || first - body < 3) return 400;
    char marker[75] = "\r\n";
    size_t width = 2 + (size_t)(first - body);
    memcpy(marker + 2, body, width - 2);
    const char *p = first + 2, *file = NULL;
    size_t bytes = 0;
    char name[161] = {0}, topic_id[129] = {0}, workspace_dir[1025] = {0};
    for (int part = 0;; part++) {
        if (part >= 8 || p >= end) return 400;
        const char *headers = memmem(p, end - p, "\r\n\r\n", 4);
        if (!headers || headers - p > 4096 || memchr(p, 0, headers - p)) return 400;
        const char *data = headers + 4, *next = memmem(data, end - data, marker, width);
        if (!next) return 400;
        char *h = strndup(p, headers - p);
        if (!h) return 500;
        char *field = strstr(h, audio ? "name=\"audio\"" : "name=\"files\""),
             *filename = strstr(h, "filename=\"");
        bool valid = true;
        if (field || filename) {
            valid = field && filename && !file;
            if (valid) {
                filename += 10;
                char *stop = strchr(filename, '"');
                valid = stop && stop > filename && stop - filename <= 160;
                if (valid) memcpy(name, filename, stop - filename);
                file = data;
                bytes = next - data;
            }
        } else if (!audio && next > data) {
            bool topic_field = strstr(h, "name=\"topic_id\"") != NULL;
            if (topic_field || strstr(h, "name=\"workspace_dir\"")) {
                char *dest = topic_field ? topic_id : workspace_dir;
                size_t length = next - data;
                valid = !*dest && !memchr(data, 0, length) &&
                        length < (topic_field ? sizeof topic_id : sizeof workspace_dir);
                if (valid) memcpy(dest, data, length);
            }
        }
        free(h);
        if (!valid) return 400;
        p = next + width;
        if (end - p < 2) return 400;
        if (!memcmp(p, "--", 2)) break;
        if (memcmp(p, "\r\n", 2)) return 400;
        p += 2;
    }
    if (!file || !bytes) return 400;
    if (audio) return voice_route(rt, false, true, file, bytes, name, out);
    char target[256];
    pthread_mutex_lock(&rt->lock);
    topic *owner;
    if (!runtime_topic(rt, topic_id, &owner)) {
        pthread_mutex_unlock(&rt->lock);
        return 403;
    }
    const char *active = owner && owner->workspace ? owner->workspace : rt->workspace;
    if (!active || eq(active, ".")) active = rt->engine->cfg.directory;
    int dir = fcntl(owner && owner->workspace ? owner->dir : rt->engine->dir, F_DUPFD_CLOEXEC, 3);
    bool matches = !*workspace_dir || (active && eq(active, workspace_dir));
    pthread_mutex_unlock(&rt->lock);
    if (dir < 0) return 403;
    int rc = matches ? save_upload(dir, name, file, bytes, target) : 409;
    if (rc != 200) {
        close(dir);
        return rc;
    }
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *item = yyjson_mut_arr_add_obj(d, yyjson_mut_obj_add_arr(d, root, "files"));
    yyjson_mut_obj_add_str(d, item, "name", name);
    yyjson_mut_obj_add_str(d, item, "path", target);
    yyjson_mut_obj_add_str(d, item, "dir_name", "workspace_dir");
    yyjson_mut_obj_add_uint(d, item, "size_bytes", bytes);
    *out = yyjson_mut_val_write(root, 0, NULL);
    yyjson_mut_doc_free(d);
    if (!*out) unlinkat(dir, target, 0);
    close(dir);
    return *out ? 200 : 500;
}

static int workspace(morph_runtime *rt, const char *resource, V *v, char **out) {
    morph_engine *e = rt->engine;
    if (e->dir < 0 || e->acp_config) return 403;
    const char *path = json_string(v, "path");
    if (!path || !*path || strlen(path) > 1024 || strpbrk(path, "\r\n")) return 400;
    if (eq(resource, "workspace")) return switch_workspace(rt, json_string(v, "topic_id"), path, out);
    bool upload = eq(resource, "attachments");
    const size_t cap = 768 * 1024;
    unsigned char *raw = malloc(cap + 1);
    size_t len = 0;
    if (!raw) return 500;
    char target[256];
    int status = 400, fd = -1;
    int dir = runtime_directory(rt, json_string(v, "topic_id"));
    if (dir < 0) {
        free(raw);
        return 403;
    }
    char *base = NULL;
    if (upload) {
        const char *data = json_string(v, "data");
        if (!data || mbedtls_base64_decode(raw, cap, &len, (const unsigned char *)data, strlen(data)))
            goto done;
        status = save_upload(dir, path, raw, len, target);
        if (status != 200) goto done;
        path = target;
    } else {
        if (denied_path(e->settings, "read_file", path)) {
            status = 403;
            goto done;
        }
        fd = workspace_open(dir, path, O_RDONLY);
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
    close(dir);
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

static int workspace_route(morph_runtime *rt, const cli_options *o, const char *method, char *resource,
                           const char *body, char **out) {
    bool read = eq(method, "GET") || eq(method, "HEAD");
    char *query = strchr(resource, '?');
    if (query) *query++ = 0;
    if (eq(resource, "workspace")) {
        if (read) {
            const char *name = NULL;
            if (query) {
                if (strncmp(query, "topic_id=", 9) || !decode_component(query + 9)) return 400;
                name = query + 9;
            }
            *out = runtime_settings(rt, true, name);
            return *out ? 200 : 500;
        }
        if (!eq(method, "PUT")) return 405;
        yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
        int status = switch_workspace(rt, json_string(yyjson_doc_get_root(doc), "topic_id"),
                                      json_string(yyjson_doc_get_root(doc), "workspace_dir"), out);
        yyjson_doc_free(doc);
        return status;
    }
    bool browse = eq(resource, "workspace/browse"), tree = eq(resource, "workspace/tree"),
         known = eq(resource, "workspace/known"), create = eq(resource, "workspace/directory");
    if (!browse && !tree && !known && !create) return 404;
    if ((create && !eq(method, "POST")) || ((tree || browse) && !read)) return 405;
    const char *path = "";
    const char *topic_id = NULL;
    bool hidden = false;
    while (query) {
        char *arg = strsep(&query, "&"), *key = strsep(&arg, "=");
        if (!arg || !decode_component(arg)) return 400;
        if (eq(key, "path"))
            path = arg;
        else if (eq(key, "show_hidden"))
            hidden = eq(arg, "true");
        else if (eq(key, "topic_id"))
            topic_id = arg;
        else
            return 400;
    }
    morph_engine *engine = rt->engine;
    int pinned = tree ? runtime_directory(rt, topic_id) : -1;
    int root = tree ? pinned : rt->workspace_root;
    if (root < 0 || engine->acp_config) return 403;
    yyjson_doc *input = eq(method, "POST") ? yyjson_read(body, strlen(body), 0) : NULL;
    V *v = yyjson_doc_get_root(input);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *reply = yyjson_mut_obj(d);
    int status = 400;
    if (create) path = json_string(v, "parent_path") ?: "";
    if (known && eq(method, "POST")) path = json_string(v, "path");
    if (!path || strlen(path) > 1024) goto done;
    if (known) {
        char *file = NULL;
        yyjson_mut_doc *registry = console_registry(o, "console/workspaces.json", &file);
        J *recent = yyjson_mut_doc_get_root(registry), *value;
        size_t i, n;
        status = 500;
        if (!recent) goto cleanup;
        if (!read) {
            bool add = eq(method, "POST");
            status = 400;
            if (!*path || (!add && !eq(method, "DELETE"))) goto cleanup;
            if (add) {
                int fd = workspace_open(root, path, O_DIRECTORY | O_RDONLY);
                if (fd < 0) {
                    status = 404;
                    goto cleanup;
                }
                close(fd);
            }
            each(recent, i, n, value) if (yyjson_mut_equals_str(value, path)) {
                yyjson_mut_arr_remove(recent, i);
                break;
            }
            if (add) {
                yyjson_mut_arr_prepend(recent, yyjson_mut_str(registry, path));
                if (count(recent) > 64) yyjson_mut_arr_remove_last(recent);
            }
            if (!console_save(file, recent)) {
                status = 500;
                goto cleanup;
            }
        }
        J *items = yyjson_mut_obj_add_arr(d, reply, "workspaces");
        for (i = 0; i <= count(recent); i++) {
            const char *name = i ? yyjson_mut_get_str(at(recent, i - 1)) : ".";
            if (!name) continue;
            int fd = i ? workspace_open(root, name, O_DIRECTORY | O_RDONLY) : -1;
            J *row = yyjson_mut_arr_add_obj(d, items);
            yyjson_mut_obj_add_strcpy(d, row, "path", name);
            yyjson_mut_obj_add_bool(d, row, "exists", !i || fd >= 0);
            yyjson_mut_arr_add_str(d, yyjson_mut_obj_add_arr(d, row, "kinds"), i ? "recent" : "default");
            if (fd >= 0) close(fd);
        }
        status = 200;
    cleanup:
        yyjson_mut_doc_free(registry);
        free(file);
    } else {
        if (eq(path, ".")) path = "";
        int fd = *path ? workspace_open(root, path, O_DIRECTORY | O_RDONLY)
                       : openat(root, ".", O_DIRECTORY | O_RDONLY | O_CLOEXEC);
        if (fd < 0) {
            status = 404;
            goto done;
        }
        if (create) {
            const char *name = json_string(v, "name");
            if (name && *name && !eq(name, ".") && !eq(name, "..") && !strpbrk(name, "/\\\r\n")) {
                char *child = NULL;
                if (asprintf(&child, "%s%s%s", path, *path ? "/" : "", name) < 0)
                    status = 500;
                else if (mkdirat(fd, name, 0700))
                    status = errno == EEXIST ? 409 : 400;
                else {
                    yyjson_mut_obj_add_strcpy(d, reply, "path", child);
                    status = 200;
                }
                free(child);
            }
            close(fd);
        } else
            status = directory_entries(fd, path, browse ? WORKSPACE_DIRS : WORKSPACE_TREE, hidden, d, reply);
    }
done:
    if (pinned >= 0) close(pinned);
    if (status == 200) {
        *out = yyjson_mut_val_write(reply, 0, NULL);
        if (!*out) status = 500;
    }
    yyjson_mut_doc_free(d);
    yyjson_doc_free(input);
    return status;
}

static int open_workspace_file(morph_runtime *rt, const char *body, char **out) {
    yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
    V *v = yyjson_doc_get_root(doc);
    const char *name = json_string(v, "topic_id"), *path = json_string(v, "path");
    int status = 400;
    if (!name || !*name || !path || !*path || denied_path(rt->engine->settings, "read_file", path)) goto done;
    int root = runtime_directory(rt, name);
    int file = workspace_open(root, path, O_RDONLY);
    if (root >= 0) close(root);
    status = 404;
    if (file < 0) goto done;
    struct stat st;
    if (!fstat(file, &st) && ((S_ISREG(st.st_mode) && st.st_nlink == 1) || S_ISDIR(st.st_mode))) {
        status = 503;
        if (getenv("DISPLAY") || getenv("WAYLAND_DISPLAY")) {
            char target[64];
            snprintf(target, sizeof target, "/proc/%d/fd/%d", getpid(), file);
            char *real = realpath(target, NULL);
            if (real) {
                pid_t pid = fork();
                if (!pid) {
                    execl("/usr/bin/xdg-open", "xdg-open", real, (char *)NULL);
                    _exit(127);
                }
                if (pid > 0) {
                    long end = now_ms() + 3000;
                    int rc = 0;
                    while (now_ms() < end) {
                        pid_t child = waitpid(pid, &rc, WNOHANG);
                        if (child == pid || child < 0) {
                            if (child == pid && !rc) {
                                *out = strdup("{\"ok\":true}");
                                status = 200;
                            }
                            pid = -1;
                            break;
                        }
                        usleep(10000);
                    }
                    if (pid > 0) {
                        kill(pid, SIGKILL);
                        waitpid(pid, NULL, 0);
                    }
                }
                free(real);
            }
        }
    }
    close(file);
done:
    yyjson_doc_free(doc);
    return status;
}

// The paired transport carries JSON. Convert file bytes only at the browser boundary.
static int download_file(int fd, morph_runtime *rt, const cli_options *o, const char *ref, char *query,
                         bool head) {
    const char *name = NULL, *path = NULL, *dir = NULL;
    while (query) {
        char *v = strsep(&query, "&"), *key = strsep(&v, "=");
        if (!v || !decode_component(v)) return 400;
        if (eq(key, "topic_id"))
            name = v;
        else if (eq(key, "path"))
            path = v;
        else if (eq(key, "dir_name"))
            dir = v;
    }
    if (!dir || !eq(dir, "workspace_dir") || !path || !*path) return 400;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *obj = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, obj, "path", path);
    if (name) yyjson_mut_obj_add_str(d, obj, "topic_id", name);
    char *body = yyjson_mut_val_write(obj, 0, NULL), *reply = NULL;
    char route[] = "artifacts/preview";
    int status = !body                     ? 500
                 : eq(ref, LOCAL_ENDPOINT) ? console_admin(rt, o, true, route, body, &reply)
                                           : paired_proxy(o, ref, "POST", route, body, &reply);
    free(body);
    yyjson_mut_doc_free(d);
    if (status == 200) {
        yyjson_doc *json = reply ? yyjson_read(reply, strlen(reply), 0) : NULL;
        const char *data = json_string(yyjson_doc_get_root(json), "data");
        size_t n = 0;
        unsigned char *bytes = data ? malloc(strlen(data) + 1) : NULL;
        status = 502;
        if (bytes &&
            !mbedtls_base64_decode(bytes, strlen(data) + 1, &n, (const unsigned char *)data, strlen(data))) {
            char header[256];
            int length = snprintf(
                header, sizeof header,
                "HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\nContent-Disposition: "
                "attachment\r\nContent-Length: %zu\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n",
                n);
            if (send_all(fd, header, length) && !head) send_all(fd, bytes, n);
            status = 0;
        }
        free(bytes);
        yyjson_doc_free(json);
    }
    free(reply);
    return status;
}
int console_proxy(int fd, morph_runtime *rt, cli_options *o, const char *method, char *resource,
                  const char *body, size_t multipart, char **out) {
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
    if (read && !strncmp(path, "files/download?", 15))
        return download_file(fd, rt, o, ref, path + 15, eq(method, "HEAD"));
    if (eq(ref, LOCAL_ENDPOINT) && eq(path, "workspace/open"))
        return post ? open_workspace_file(rt, body, out) : 405;
    if (multipart) {
        bool audio = eq(path, "voice/transcribe");
        if (!post || !eq(ref, LOCAL_ENDPOINT) || (!audio && !eq(path, "files/upload"))) return 400;
        if (!audio && multipart > 1048576) return 413;
        return upload_form(rt, audio, body, multipart, out);
    }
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
    return endpoint_route(rt, o, method, path, body, out);
}
int endpoint_route(morph_runtime *rt, cli_options *o, const char *method, char *path, const char *body,
                   char **out) {
    bool post = eq(method, "POST"), read = eq(method, "GET") || eq(method, "HEAD");
#ifdef MORPH_SQLITE
    if (!strncmp(path, "todo/tasks/", 11)) return scheduler_route(rt, o, method, path, body, out);
#endif
    if (eq(path, "attachments") || eq(path, "artifacts/preview") || eq(path, "settings/config") ||
        !strncmp(path, "settings/config?profile=", 24)) {
        if (!read && !post) return 405;
        return console_admin(rt, o, post, path, body, out);
    }
    if (eq(path, "settings/agent")) {
        bool changed = false;
        return console_preferences(o, method, path, body, out, &changed);
    }
    if (eq(path, "settings/agent/models") || eq(path, "settings/agent/test"))
        return post ? console_model_check(o, eq(path, "settings/agent/models"), body, out) : 405;
    if (eq(path, "workspace") || !strncmp(path, "workspace?", 10) || !strncmp(path, "workspace/", 10))
        return workspace_route(rt, o, method, path, body, out);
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
