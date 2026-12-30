#include "cli.h"
#include "src/runtime_internal.h"
#include <dirent.h>
#include <fcntl.h>
#include <sys/stat.h>
#include <sys/random.h>

static const char fields[] =
#include "fields.inc"
    ;
static pthread_mutex_t config_lock = PTHREAD_MUTEX_INITIALIZER;
static bool valid_value(V *field, V *v) {
    const char *type = json_string(field, "type");
    if (!type) return false;
    V *choices = yyjson_obj_get(field, "allowed_values");
    if (yyjson_arr_size(choices)) {
        size_t i, n;
        V *item;
        yyjson_arr_foreach(choices, i, n, item) if (yyjson_equals(item, v)) return true;
        return false;
    }
    if (eq(type, "bool")) return yyjson_is_bool(v);
    if (eq(type, "string") || eq(type, "duration")) {
        const char *s = yyjson_get_str(v);
        return s && strlen(s) == yyjson_get_len(v) && (!eq(type, "duration") || duration_ms(s) > 0);
    }
    if (!(eq(type, "int") ? yyjson_is_int(v) : eq(type, "float") && yyjson_is_num(v))) return false;
    V *lo = yyjson_obj_get(field, "min"), *hi = yyjson_obj_get(field, "max");
    return (!lo || yyjson_get_num(v) >= yyjson_get_num(lo)) &&
           (!hi || yyjson_get_num(v) <= yyjson_get_num(hi));
}
static char *config_tool(cli_options *o, const char *args, bool write) {
    yyjson_doc *doc = yyjson_read(args, strlen(args), 0),
               *catalog = yyjson_read(fields, sizeof fields - 1, 0), *cfg = NULL;
    V *a = yyjson_doc_get_root(doc), *all = yyjson_doc_get_root(catalog), *val = yyjson_obj_get(a, "value");
    const char *path = json_string(a, "path");
    V *field = path ? yyjson_obj_get(all, path) : NULL;
    bool unset = yyjson_is_true(yyjson_obj_get(a, "unset"));
    char *out = NULL;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *reply = yyjson_mut_obj(d);
    yyjson_doc *parsed = NULL;
    if (write && yyjson_is_str(val) && field &&
        !yyjson_equals_str(yyjson_obj_get(field, "type"), "duration")) {
        const char *text = json_string(a, "value");
        J *value = text ? parse_value(d, text) : NULL;
        if (value) {
            parsed = yyjson_mut_val_imut_copy(value, NULL);
            val = yyjson_doc_get_root(parsed);
        }
    }
    pthread_mutex_lock(&config_lock);
    if (!write && !yyjson_obj_get(a, "path")) {
        J *keys = yyjson_mut_obj_add_arr(d, reply, "keys");
        size_t i, n;
        V *k, *v;
        yyjson_obj_foreach(all, i, n, k, v) yyjson_mut_arr_add_str(d, keys, yyjson_get_str(k));
        goto result;
    }
    if (!field || !path || yyjson_is_true(yyjson_obj_get(field, "sensitive"))) goto done;
    if (write && (!yyjson_is_true(yyjson_obj_get(field, "settable")) ||
                  (unset ? val != NULL : !valid_value(field, val))))
        goto done;
    int revision = 0;
    (void)revision;
    if (o->config) {
        if (eq(o->config, "-")) goto done;
        cfg = read_config(o->config);
    }
#ifdef MORPH_SQLITE
    else if (o->state_dir)
        cfg = load_settings(o->state_dir, NULL, &revision);
#endif
    if (write && !cfg) goto done;
    J *root = yyjson_val_mut_copy(d, cfg ? yyjson_doc_get_root(cfg) : o->settings), *value = NULL;
    if (write) {
        J *newval = unset ? yyjson_mut_null(d) : yyjson_val_mut_copy(d, val);
        if (o->config) {
            if (!change_value(d, root, path, newval, unset, NULL)) goto done;
            const char *ext = strrchr(o->config, '.');
            char *text = encode_config(root, ext && eq(ext, ".json"));
            bool ok = text && write_atomic(o->config, text, 0600);
            free(text);
            if (!ok) goto done;
        }
#ifdef MORPH_SQLITE
        else {
            J *patch = yyjson_mut_obj(d);
            yyjson_mut_obj_add_val(d, patch, path, newval);
            yyjson_doc *changes = yyjson_mut_val_imut_copy(patch, NULL);
            bool ok = changes &&
                      patch_settings(o->state_dir, NULL, yyjson_doc_get_root(changes), "agent", revision);
            yyjson_doc_free(changes);
            if (!ok) goto done;
        }
#endif
        yyjson_mut_obj_add_bool(d, reply, "changed", true);
        yyjson_mut_obj_add_str(d, reply, "apply_mode", json_string(field, "apply_mode") ?: "runtime_restart");
        value = unset ? NULL : newval;
    } else
        change_value(d, root, path, NULL, false, &value);
    J *key = yyjson_val_mut_copy(d, field);
    yyjson_mut_obj_remove_key(key, "value");
    yyjson_mut_obj_remove_key(key, "set");
    yyjson_mut_obj_add_bool(d, key, "set", value != NULL);
    if (value && !yyjson_mut_is_ctn(value))
        yyjson_mut_obj_add_val(d, key, "value", yyjson_mut_val_mut_copy(d, value));
    yyjson_mut_obj_add_val(d, reply, "key", key);
result:
    out = yyjson_mut_val_write(reply, 0, NULL);
done:
    pthread_mutex_unlock(&config_lock);
    yyjson_mut_doc_free(d);
    yyjson_doc_free(parsed);
    yyjson_doc_free(cfg);
    yyjson_doc_free(catalog);
    yyjson_doc_free(doc);
    return out ?: strdup("unsupported, sensitive or invalid configuration field");
}
static char *config_read(morph_run *r, const char *args, void *data) {
    (void)r;
    return config_tool(data, args, false);
}
static char *config_write(morph_run *r, const char *args, void *data) {
    return r->managed ? config_tool(data, args, true) : strdup("approval required");
}

static char *owner_tool(morph_run *r, const char *args, void *data) {
    const char *name = data;
    morph_runtime *rt = r->runtime;
    if (!rt || !r->topic) return strdup("console task required");
    yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
    V *a = yyjson_doc_get_root(doc);
    const char *id = json_string(a, "topic_id");
    size_t limit = yyjson_get_uint(yyjson_obj_get(a, "limit"));
    if (!limit || limit > 100) limit = 20;
    char *out = NULL;
    if (eq(name, "ask_user")) {
        const char *answer = str(r->state, "user_answer");
        if (*answer) out = strdup(answer);
        yyjson_mut_obj_remove_key(r->state, "user_answer");
    } else if (eq(name, "workspace_use")) {
        if (runtime_workspace(rt, r->topic, r, json_string(a, "path")) == 200) {
            char *topic_json = runtime_settings(rt, true, r->topic);
            yyjson_doc *topic = topic_json ? yyjson_read(topic_json, strlen(topic_json), 0) : NULL;
            const char *own = json_string(yyjson_doc_get_root(topic), "relative_dir") ?: ".";
            const char *active = str(r->state, "workspace_use");
            yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
            J *result = yyjson_mut_obj(d);
            yyjson_mut_obj_add_str(d, result, "workspace_dir", active);
            yyjson_mut_obj_add_str(d, result, "display", active);
            yyjson_mut_obj_add_str(d, result, "topic_workspace", own);
            yyjson_mut_obj_add_bool(d, result, "is_topic_own", eq(own, active));
            out = yyjson_mut_val_write(result, 0, NULL);
            yyjson_mut_doc_free(d);
            yyjson_doc_free(topic);
            free(topic_json);
        }
    } else if (eq(name, "workspace_list")) {
        pthread_mutex_lock(&rt->lock);
        int fd = openat(rt->workspace_root < 0 ? rt->engine->dir : rt->workspace_root, ".",
                        O_DIRECTORY | O_RDONLY | O_CLOEXEC);
        pthread_mutex_unlock(&rt->lock);
        DIR *dir = fd >= 0 ? fdopendir(fd) : NULL;
        if (dir) {
            yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
            J *obj = yyjson_mut_obj(d), *list = yyjson_mut_obj_add_arr(d, obj, "workspaces");
            struct dirent *ent;
            while (count(list) < limit && (ent = readdir(dir))) {
                struct stat st;
                if (ent->d_name[0] == '.' || fstatat(fd, ent->d_name, &st, AT_SYMLINK_NOFOLLOW) ||
                    !S_ISDIR(st.st_mode))
                    continue;
                J *row = yyjson_mut_arr_add_obj(d, list);
                yyjson_mut_obj_add_strcpy(d, row, "path", ent->d_name);
                yyjson_mut_obj_add_strcpy(d, row, "display", ent->d_name);
                yyjson_mut_obj_add_bool(d, row, "exists", true);
                struct stat active;
                if (!fstat(r->dir, &active) && st.st_ino == active.st_ino && st.st_dev == active.st_dev)
                    yyjson_mut_obj_add_bool(d, row, "current", true);
            }
            yyjson_mut_obj_add_bool(d, obj, "has_more", count(list) == limit && readdir(dir) != NULL);
            out = yyjson_mut_val_write(obj, 0, NULL);
            yyjson_mut_doc_free(d);
            closedir(dir);
        } else if (fd >= 0)
            close(fd);
    } else if (eq(name, "topic_read")) {
        if (id && *id) {
            char *page = morph_page_json(rt, false, id, NULL, limit, json_string(a, "cursor")),
                 *info = morph_topic_json(rt, id);
            yyjson_doc *src = page ? yyjson_read(page, strlen(page), 0) : NULL,
                       *meta = info ? yyjson_read(info, strlen(info), 0) : NULL;
            yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
            J *obj = yyjson_mut_obj(d), *turns = yyjson_mut_obj_add_arr(d, obj, "turns");
            V *root = yyjson_doc_get_root(src), *row;
            size_t i, n;
            if (meta)
                yyjson_mut_obj_add_val(d, obj, "topic", yyjson_val_mut_copy(d, yyjson_doc_get_root(meta)));
            const char *cursor = json_string(root, "next_cursor");
            if (cursor) yyjson_mut_obj_add_str(d, obj, "next_cursor", cursor);
            yyjson_arr_foreach(yyjson_obj_get(root, "items"), i, n, row) {
                J *turn = yyjson_mut_arr_add_obj(d, turns);
                yyjson_mut_obj_add_str(d, turn, "task_id", json_string(row, "id") ?: "");
                yyjson_mut_obj_add_str(d, turn, "time", json_string(row, "created_at") ?: "");
                yyjson_mut_obj_add_str(d, turn, "status", json_string(row, "status") ?: "");
                yyjson_mut_obj_add_str(d, turn, "message", json_string(row, "task") ?: "");
                const char *reply =
                    json_string(yyjson_obj_get(yyjson_obj_get(row, "result"), "final"), "output");
                if (reply) yyjson_mut_obj_add_str(d, turn, "reply", reply);
            }
            if (meta && src) out = yyjson_mut_val_write(obj, 0, NULL);
            yyjson_mut_doc_free(d);
            yyjson_doc_free(meta);
            yyjson_doc_free(src);
            free(page);
            free(info);
        }
    } else if (eq(name, "topic_search")) {
        const char *query = json_string(a, "query"), *tag = json_string(a, "tag");
        char *page = morph_page_json(rt, true, NULL, NULL, 100, NULL);
        yyjson_doc *src = page ? yyjson_read(page, strlen(page), 0) : NULL;
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        J *obj = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, obj, "topics");
        size_t i, n;
        V *item;
        yyjson_arr_foreach(yyjson_obj_get(yyjson_doc_get_root(src), "items"), i, n, item) {
            if (count(items) >= limit) break;
            if (tag && *tag) {
                bool matched = false;
                size_t k, m;
                V *value;
                yyjson_arr_foreach(yyjson_obj_get(item, "tags"), k, m,
                                   value) if (yyjson_equals_str(value, tag)) matched = true;
                if (!matched) continue;
            }
            if (query && !strcasestr(json_string(item, "title") ?: "", query) &&
                !strcasestr(json_string(item, "id") ?: "", query) &&
                !strcasestr(json_string(item, "last_message") ?: "", query))
                continue;
            J *row = yyjson_val_mut_copy(d, item);
            const char *key = str(row, "id");
            yyjson_mut_obj_add_str(d, row, "kind",
                                   !strncmp(key, "_cron_", 6)         ? "todo"
                                   : !strncmp(key, "_agentlink_", 11) ? "agent_link"
                                   : eq(key, "_awareness")            ? "awareness"
                                                                      : "topic");
            yyjson_mut_arr_append(items, row);
        }
        yyjson_mut_obj_add_bool(d, obj, "has_more",
                                i < n ||
                                    yyjson_is_true(yyjson_obj_get(yyjson_doc_get_root(src), "has_next")));
        out = yyjson_mut_val_write(obj, 0, NULL);
        yyjson_mut_doc_free(d);
        yyjson_doc_free(src);
        free(page);
    } else if (eq(name, "work_thread")) {
        const char *task = json_string(a, "task"), *path = json_string(a, "workspace");
        char topic_id[40];
        uint64_t x;
        if (!id && getrandom(&x, sizeof x, 0) == sizeof x) {
            snprintf(topic_id, sizeof topic_id, "topic-%016llx", (unsigned long long)x);
            id = topic_id;
        }
        if (id && *id && task && *task && !eq(id, r->topic) && !yyjson_obj_get(a, "coder") &&
            !yyjson_is_true(yyjson_obj_get(a, "worktree")) &&
            (!path || runtime_workspace(rt, id, NULL, path) == 200)) {
            char *tid = runtime_submit(rt, id, task, 0, json_string(a, "model_profile"), false);
            if (tid) {
                yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
                J *result = yyjson_mut_obj(d);
                yyjson_mut_obj_add_str(d, result, "topic_id", id);
                yyjson_mut_obj_add_str(d, result, "task_id", tid);
                yyjson_mut_obj_add_str(d, result, "workspace", path ?: "");
                yyjson_mut_obj_add_str(d, result, "state", "running");
                yyjson_mut_obj_add_bool(d, result, "continued", json_string(a, "topic_id") != NULL);
                const char *title = json_string(a, "title");
                char *change = NULL;
                if (title && *title && morph_change_topic(rt, id, title, &change) == 200)
                    yyjson_mut_obj_add_str(d, result, "title", title);
                free(change);
                out = yyjson_mut_val_write(result, 0, NULL);
                yyjson_mut_doc_free(d);
            }
            free(tid);
        }
    }
    yyjson_doc_free(doc);
    return out ?: strdup("invalid or unavailable owner operation");
}
bool install_owner_tools(morph_engine *e, cli_options *o, bool server) {
    if (!register_builtin(e, "config_get", config_read, o, false, false)) return false;
    if (!server) return true;
    if (!register_builtin(e, "config_set", config_write, o, false, false)) return false;
    static const char *names[] = {"workspace_use", "workspace_list", "ask_user",
                                  "work_thread",   "topic_search",   "topic_read"};
    for (size_t i = 0; i < sizeof names / sizeof *names; i++)
        if (!register_builtin(e, names[i], owner_tool, (void *)names[i], false, false)) return false;
    return true;
}
