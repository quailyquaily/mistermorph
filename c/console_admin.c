#include "pair.h"
#include "src/runtime_internal.h"
#include <errno.h>
#include <mbedtls/base64.h>
#include <sys/stat.h>

// Only expose fields understood by the C configuration reader. Never serialize
// the source document into a response (it can also contain arbitrary MCP env).
static const struct field {
    const char *path, *kind;
} fields[] = {{"llm.model", "text"},
              {"llm.provider", "text"},
              {"llm.endpoint", "text"},
              {"llm.api_key", "secret"},
              {"llm.context_window_tokens", "number"},
              {"llm.request_timeout", "duration"},
              {"fallback.provider", "text"},
              {"fallback.model", "text"},
              {"fallback.endpoint", "text"},
              {"fallback.api_key", "secret"},
              {"timeout", "duration"},
              {"max_steps", "number"},
              {"console.listen", "listen"},
              {"console.base_path", "path"},
              {"console.session_ttl", "duration"},
              {"console.password", "secret"},
              {"console.pairing.enabled", "bool"},
              {"server.auth_token", "secret"},
              {"server.relay.enabled", "bool"},
              {"server.relay.url", "relay"},
              {"server.relay.token", "secret"},
              {"logging.level", "level"},
              {"logging.add_source", "bool"},
              {"logging.include_thoughts", "bool"},
              {"logging.include_tool_params", "bool"},
              {"logging.include_skill_contents", "bool"},
              {"logging.max_thought_chars", "number"},
              {"logging.max_json_bytes", "number"},
              {"logging.max_string_value_chars", "number"},
              {"logging.max_skill_content_chars", "number"},
              {"logging.format", "format"},
              {"logging.file.max_age", "duration"}};

static bool valid_field(const char *kind, V *v) {
    if (yyjson_is_null(v)) return true;
    if (eq(kind, "number"))
        return yyjson_is_uint(v) && yyjson_get_uint(v) > 0 && yyjson_get_uint(v) <= 2147483647;
    if (eq(kind, "bool")) return yyjson_is_bool(v);
    const char *s = yyjson_get_str(v);
    if (!s || strlen(s) != yyjson_get_len(v) || strlen(s) > 8192 || strpbrk(s, "\r\n")) return false;
    if (eq(kind, "level") || eq(kind, "format")) return log_choice(kind, s) >= 0;
    if (!*s) return false;
    if (eq(kind, "duration")) return duration_ms(s) > 0;
    if (eq(kind, "relay")) return valid_relay_url(s);
    if (eq(kind, "path")) return *s == '/' && !strpbrk(s, "?# \\") && !strstr(s, "..");
    if (eq(kind, "listen")) {
        if (strncmp(s, "127.0.0.1:", 10) && strncmp(s, "localhost:", 10)) return false;
        char *end;
        long port = strtol(s + 10, &end, 10);
        return !*end && port > 0 && port <= 65535;
    }
    return true;
}

static int settings(const cli_options *o, bool post, V *input, const char *resource, char **out) {
    char *dir = state_path(o, "");
    if (!dir) return 500;
    dir[strlen(dir) - 1] = 0;

    yyjson_doc *src = NULL;
    if (o->config && eq(o->config, "-")) {
        free(dir);
        return 409;
    }
    if (o->config) src = read_config(o->config);
#ifdef MORPH_SQLITE
    else
        src = load_settings(dir, NULL);
#endif
    int status = 409;
    yyjson_mut_doc *d = src ? yyjson_doc_mut_copy(src, NULL) : yyjson_mut_doc_new(NULL);
    yyjson_doc_free(src);

    J *root = yyjson_mut_doc_get_root(d);
    if (!yyjson_mut_is_obj(root)) goto done;
    J *reply = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, reply, "items");
    V *v;
    J *profiles = get(get(root, "llm"), "profiles");
    J *names = yyjson_mut_obj_add_arr(d, reply, "profiles"), *key, *record;
    size_t idx, len;
    yyjson_mut_obj_foreach(profiles, idx, len, key, record) {
        const char *name = yyjson_mut_get_str(key);
        if (*name && strlen(name) <= 80 &&
            !name[strspn(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")])
            yyjson_mut_arr_add_str(d, names, name);
    }
    const char *profile =
        !post && strchr(resource, '?') ? strchr(resource, '?') + 9 : json_string(input, "profile");
    if (profile && *profile) {
        if (!get(profiles, profile) || strlen(profile) > 80 ||
            profile[strspn(profile, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")])
            goto done;
    }
    status = 400;
    V *changes = yyjson_obj_get(input, "changes");
    if (post && (!yyjson_is_obj(changes) || !yyjson_obj_size(changes))) goto done;
    size_t applied = 0;
    for (size_t j = 0; j < sizeof fields / sizeof *fields; j++) {
        const struct field f = fields[j];
        if (strncmp(resource, "secrets/", 8) == 0 && !eq(f.kind, "secret")) continue;
        J *value = NULL;
        char path[192];
        if (profile && *profile) {
            if (strncmp(f.path, "llm.", 4)) continue;
            snprintf(path, sizeof path, "llm.profiles.%s.%s", profile, f.path + 4);
        } else
            snprintf(path, sizeof path, "%s", f.path);
        if (post) {
            v = yyjson_obj_get(changes, f.path);
            if (!v) continue;
            if (!valid_field(f.kind, v) ||
                !change_value(d, root, path, yyjson_val_mut_copy(d, v), yyjson_is_null(v), NULL))
                goto done;
            applied++;
        } else {
            J *row = yyjson_mut_arr_add_obj(d, items);
            yyjson_mut_obj_add_str(d, row, "path", f.path);
            yyjson_mut_obj_add_str(d, row, "kind", f.kind);
            change_value(d, root, path, NULL, false, &value);
            yyjson_mut_obj_add_bool(d, row, "configured", value != NULL);
            if (value && !eq(f.kind, "secret") && !yyjson_mut_is_ctn(value))
                yyjson_mut_obj_add_val(d, row, "value", yyjson_mut_val_mut_copy(d, value));
        }
    }
    if (post) {
        if (applied != yyjson_obj_size(changes)) goto done;
        J *relay = get(get(root, "server"), "relay");
        if (yyjson_mut_is_true(get(relay, "enabled")) && !*str(relay, "url")) goto done;
        bool ok = false;
        if (o->config) {
            const char *ext = strrchr(o->config, '.');
            char *text = encode_config(root, ext && eq(ext, ".json"));
            ok = text && write_atomic(o->config, text, 0600);
            free(text);
        }
#ifdef MORPH_SQLITE
        else
            ok = patch_settings(dir, profile, changes, "console");
#endif
        if (!ok) {
            status = 500;
            goto done;
        }
        yyjson_mut_obj_add_bool(d, reply, "restart_required", true);
    }
    *out = yyjson_mut_val_write(reply, 0, NULL);
    status = *out ? 200 : 500;
done:
    yyjson_mut_doc_free(d);
    free(dir);
    return status;
}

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

static int endpoints(const cli_options *o, bool post, const char *resource, V *v, char **out) {
    char *file = NULL;
    yyjson_mut_doc *d = console_registry(o, "console/endpoints.json", &file);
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
    if (eq(resource, "proxy")) {
        const char *path = json_string(v, "path") ?: "";
        V *data = yyjson_obj_get(v, "body");
        size_t len = strcspn(path, "/?");
        if (!post || !found || strlen(path) > 900 || strstr(path, "..") || strpbrk(path, "#%\\ \r\n") ||
            !((len == 5 && !strncmp(path, "tasks", 5)) || (len == 6 && !strncmp(path, "topics", 6)) ||
              (len == 9 && !strncmp(path, "approvals", 9))) ||
            (data && !yyjson_is_obj(data))) {
            status = 400;
            goto done;
        }
        char *body = data ? yyjson_val_write(data, 0, NULL) : NULL;
        paired *p = connect_endpoint(str(found, "url"), str(found, "code"));
        yyjson_doc *reply = p && (!data || body) ? remote_api(p, NULL, path, body) : NULL;
        if (reply) *out = yyjson_val_write(yyjson_doc_get_root(reply), 0, NULL);
        yyjson_doc_free(reply);
        if (p) pair_close(p);
        free(body);
        status = *out ? 200 : 502;
        goto done;
    }
    if (post) {
        status = 400;
        if (!*id || eq(id, "default") || strlen(id) > 48 ||
            id[strspn(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")])
            goto done;
        if (yyjson_is_true(yyjson_obj_get(v, "remove"))) {
            if (!found) goto done;
            yyjson_mut_arr_remove(rows, pos);
        } else {
            const char *url = json_string(v, "url"), *code = json_string(v, "code");
            char rid[65];
            if (!valid_relay_url(url) || !code || !routing_id(code, rid) || (!found && count(rows) >= 64))
                goto done;
            if (found) yyjson_mut_arr_remove(rows, pos);
            row = yyjson_mut_arr_add_obj(d, rows);
            yyjson_mut_obj_add_str(d, row, "endpoint_ref", id);
            yyjson_mut_obj_add_str(d, row, "url", url);
            yyjson_mut_obj_add_str(d, row, "code", code);
        }
        if (!console_save(file, rows)) {
            status = 500;
            goto done;
        }
    }
    J *root = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, root, "items");
    for (i = 0; i <= count(rows); i++) {
        row = i ? at(rows, i - 1) : NULL;
        J *r = yyjson_mut_arr_add_obj(d, items);
        const char *ref = row ? str(row, "endpoint_ref") : "default";
        yyjson_mut_obj_add_str(d, r, "endpoint_ref", ref);
        yyjson_mut_obj_add_str(d, r, "name", row ? ref : "Morph");
        yyjson_mut_obj_add_bool(d, r, "can_submit", true);
        yyjson_mut_obj_add_str(d, r, "submit_endpoint_ref", ref);
        yyjson_mut_obj_add_str(d, r, "mode", row ? "e2e" : "console");
        if (row)
            yyjson_mut_obj_add_str(d, r, "url", str(row, "url"));
        else
            yyjson_mut_obj_add_bool(d, r, "connected", true);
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
            !console_secret(salt))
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

int console_admin(morph_runtime *rt, const cli_options *o, bool post, char *resource, const char *body,
                  char **out) {
    bool settings_path = eq(resource, "settings/config") ||
                         !strncmp(resource, "settings/config?profile=", 24) || eq(resource, "secrets/keys") ||
                         eq(resource, "secrets/info");
    bool endpoint_path = eq(resource, "endpoints") || eq(resource, "proxy");
    bool file_path = post && (eq(resource, "workspace") || eq(resource, "attachments") ||
                              eq(resource, "artifacts/preview"));
    if (!settings_path && !endpoint_path && !file_path) return runtime_route(rt, post, resource, body, out);
    yyjson_doc *doc = post ? yyjson_read(body, strlen(body), 0) : NULL;
    V *v = yyjson_doc_get_root(doc);
    int status;
    if (settings_path)
        status = settings(o, post, v, resource, out);
    else if (endpoint_path)
        status = endpoints(o, post, resource, v, out);
    else
        status = workspace(rt, resource, v, out);
    yyjson_doc_free(doc);
    return status;
}
