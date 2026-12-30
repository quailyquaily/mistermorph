#include "internal.h"
#include <sys/stat.h>
#include <dirent.h>
#include <sys/file.h>
#include <strings.h>
#include <errno.h>

static void search_dir(morph_run *r, int fd, const char *prefix, const char *query, yyjson_mut_doc *doc,
                       J *list, int depth) {
    DIR *dir = fdopendir(fd);
    if (!dir) {
        close(fd);
        return;
    }
    struct dirent *entry;
    while (count(list) < 100 && morph_remaining_ms(r) && (entry = readdir(dir))) {
        const char *name = entry->d_name;
        if (*name == '.') continue;
        struct stat st;
        if (fstatat(fd, name, &st, AT_SYMLINK_NOFOLLOW)) continue;
        char path[1024];
        if (snprintf(path, sizeof(path), "%s%s%s", prefix, *prefix ? "/" : "", name) >= (int)sizeof(path))
            continue;
        if (S_ISDIR(st.st_mode) && depth < DIRECTORY_DEPTH) {
            int child = openat(fd, name, O_DIRECTORY | O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
            if (child >= 0) search_dir(r, child, path, query, doc, list, depth + 1);
        } else if (S_ISREG(st.st_mode) && st.st_nlink == 1 && strstr(path, query))
            yyjson_mut_arr_add_strcpy(doc, list, path);
    }
    closedir(dir);
}

static char *search_files(morph_run *r, const char *args, void *data) {
    (void)data;
    yyjson_doc *input = yyjson_read(args, strlen(args), 0);
    const char *query = json_string(yyjson_doc_get_root(input), "query");
    yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
    J *list = yyjson_mut_arr(doc);
    int fd = openat(r->dir, ".", O_DIRECTORY | O_RDONLY | O_CLOEXEC);
    if (fd >= 0) search_dir(r, fd, "", query ?: "", doc, list, 0);
    char *out = yyjson_mut_val_write(list, 0, NULL);
    yyjson_doc_free(input);
    yyjson_mut_doc_free(doc);
    return out;
}

static char *replacement(int fd, off_t size, V *args) {
    const char *old = json_string(args, "old_text"), *next = json_string(args, "new_text");
    if (!old || !*old || !next || size < 1 || size > 65536) return NULL;
    char *text = malloc(size + 1), *out = NULL;
    if (!text) return NULL;
    if (pread(fd, text, size, 0) == size && !memchr(text, 0, size)) {
        text[size] = 0;
        char *match = strstr(text, old);
        if (match && !strstr(match + 1, old)) {
            *match = 0;
            if (asprintf(&out, "%s%s%s", text, next, match + strlen(old)) < 0) out = NULL;
        }
    }
    free(text);
    return out;
}

// Resolve every directory relative to an open descriptor. Never follow links.
int workspace_open(int root, const char *path, int flags) {
    if (root < 0 || !path || !*path || *path == '/') return -1;
    char *copy = strdup(path), *rest = copy, *part;
    if (!copy) return -1;
    int dir = root, fd = -1;
    while ((part = strsep(&rest, "/"))) {
        if (!*part || eq(part, "..") || eq(part, ".")) break;
        int next = openat(
            dir, part, O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK | (rest ? O_DIRECTORY | O_RDONLY : flags), 0600);
        if (next < 0 || !rest) {
            fd = next;
            break;
        }
        if (dir != root) close(dir);
        dir = next;
    }
    if (dir != root) close(dir);
    free(copy);
    return fd;
}

// Only unlink a partial file through the same open parent directory.
bool workspace_create(int root, const char *path, const void *data, size_t bytes) {
    if (!path || !*path || *path == '/') return false;
    const char *name = strrchr(path, '/');
    int dir = root;
    if (name) {
        char *parent = strndup(path, name - path);
        dir = workspace_open(root, parent, O_RDONLY | O_DIRECTORY);
        free(parent);
        name++;
    } else
        name = path;
    int fd = workspace_open(dir, name, O_WRONLY | O_CREAT | O_EXCL);
    size_t used = 0;
    while (fd >= 0 && used < bytes) {
        ssize_t n = write(fd, (const char *)data + used, bytes - used);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) break;
        used += n;
    }
    bool ok = fd >= 0 && !close(fd) && used == bytes;
    if (fd >= 0 && !ok) unlinkat(dir, name, 0);
    if (dir >= 0 && dir != root) close(dir);
    return ok;
}

static char *read_lines(morph_run *run, int fd, const char *skill, V *args) {
    V *a = yyjson_obj_get(args, "start_line"), *b = yyjson_obj_get(args, "end_line");
    uint64_t start = a ? yyjson_get_uint(a) : 1, end = b ? yyjson_get_uint(b) : UINT64_MAX;
    if (!start || end < start) return strdup("invalid start_line or end_line");
    char *buf = malloc(65537);
    if (!buf) return NULL;
    char block[8192];
    size_t offset = 0, used = 0;
    uint64_t lines = 0, last = 0;
    bool newline = true, full = false;
    for (;;) {
        if (!morph_remaining_ms(run)) goto fail;
        ssize_t len = skill ? (ssize_t)strnlen(skill + offset, sizeof block) : read(fd, block, sizeof block);
        if (len < 0) goto fail;
        if (!len) break;
        const char *bytes = skill ? skill + offset : block;
        offset += len;
        for (ssize_t i = 0; i < len; i++) {
            if (!bytes[i]) goto fail;
            if (newline) {
                lines++;
                if (!full && lines >= start && lines <= end && lines - start < 2000) {
                    if (used + 32 >= 65536)
                        full = true;
                    else {
                        used += snprintf(buf + used, 32, "\n%llu\t", (unsigned long long)lines);
                        last = lines;
                    }
                }
            }
            newline = bytes[i] == '\n';
            if (!full && lines == last && !newline) {
                if (used < 65440)
                    buf[used++] = bytes[i];
                else
                    full = true;
            }
            if (newline && used && buf[used - 1] == '\r') used--;
        }
    }
    buf[used] = 0;
    char *result = NULL;
    if (asprintf(&result, "Showing lines %llu-%llu of %llu:%s", (unsigned long long)(last ? start : 0),
                 (unsigned long long)last, (unsigned long long)lines, buf) < 0)
        result = NULL;
    free(buf);
    return result;
fail:
    free(buf);
    return NULL;
}

bool denied_path(V *settings, const char *tool, const char *path) {
    const char *base = strrchr(path, '/');
    base = base ? base + 1 : path;
    V *deny = yyjson_obj_get(yyjson_obj_get(yyjson_obj_get(settings, "tools"), tool), "deny_paths");
    const char *defaults[] = {"agent.db", "jobs.db", "config.yaml.imported", "config.yaml"};
    for (size_t i = 0; i < 4 + yyjson_arr_size(deny); i++) {
        const char *key = i < 4 ? defaults[i] : yyjson_get_str(yyjson_arr_get(deny, i - 4));
        if (!key || !*key) continue;
        if (!eq(tool, "read_file") && strstr(path, key)) return true;
        const char *value = strchr(key, '/') ? path : base;
        size_t len = strlen(key);
        if (strncmp(value, key, len)) continue;
        const char *suffix = value + len;
        if (!*suffix || eq(suffix, "-wal") || eq(suffix, "-shm") || eq(suffix, "-journal")) return true;
    }
    return false;
}

static char *file_tool(morph_run *r, const char *args, void *write_mode) {
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    yyjson_val *v = yyjson_doc_get_root(d);
    const char *path = json_string(v, "path"), *content = json_string(v, "content");
    bool paged = yyjson_obj_get(v, "start_line") || yyjson_obj_get(v, "end_line");
    const char *mode = json_string(v, "mode");
    bool append = mode && !strcasecmp(mode, "append");
    bool edit = write_mode && eq((char *)write_mode, "edit");
    char *out = NULL, *changed = NULL;
    int fd = -1;
    if (!path || !*path || *path == '/' || (write_mode && !edit && !content)) goto done;
    if (!strncmp(path, SKILL_ROOT, sizeof(SKILL_ROOT) - 1)) {
        if (!write_mode) out = skill_read(r, path);
        if (out && paged) {
            char *text = out;
            out = read_lines(r, -1, text, v);
            free(text);
        }
        goto done;
    }
    V *settings = r->engine->settings;
    if (!r->engine->cfg.files || denied_path(settings, "read_file", path)) goto done;
    V *writer = yyjson_obj_get(yyjson_obj_get(settings, "tools"), "write_file");
    uint64_t max_bytes = yyjson_get_uint(yyjson_obj_get(writer, "max_bytes")) ?: 524288;
    if (write_mode &&
        (yyjson_is_false(yyjson_obj_get(writer, "enabled")) || (content && strlen(content) > max_bytes)))
        goto done;
    if (write_mode && !edit && yyjson_obj_get(v, "mode") &&
        (!mode || (*mode && !append && strcasecmp(mode, "overwrite"))))
        goto done;
    fd = workspace_open(r->dir, path, edit ? O_RDWR : write_mode ? O_WRONLY | O_CREAT : O_RDONLY);
    struct stat info;
    if (fd < 0 || fstat(fd, &info) || !S_ISREG(info.st_mode) || info.st_nlink != 1) goto done;
    if (write_mode) {
        if (flock(fd, LOCK_EX | LOCK_NB)) goto done;
        if (edit) {
            changed = replacement(fd, info.st_size, v);
            if (!changed) {
                out = strdup("edit requires a unique match in a text file up to 64 KiB");
                goto done;
            }
            content = changed;
        }
        if (append && !edit ? lseek(fd, 0, SEEK_END) < 0 : ftruncate(fd, 0)) goto done;
        size_t left = strlen(content), bytes = left;
        while (left) {
            ssize_t n = write(fd, content, left);
            if (n <= 0) goto done;
            content += n;
            left -= n;
        }
        if (edit)
            out = strdup("written");
        else {
            yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
            J *obj = yyjson_mut_obj(d);
            char base[64];
            snprintf(base, sizeof base, "/proc/self/fd/%d", r->dir);
            char *dir = realpath(base, NULL), *abs = NULL;
            if (dir && asprintf(&abs, "%s/%s", dir, path) >= 0)
                yyjson_mut_obj_add_str(d, obj, "abs_path", abs);
            yyjson_mut_obj_add_str(d, obj, "base_dir", dir ?: base);
            yyjson_mut_obj_add_str(d, obj, "path", path);
            yyjson_mut_obj_add_str(d, obj, "mode", append ? "append" : "overwrite");
            yyjson_mut_obj_add_uint(d, obj, "bytes", bytes);
            yyjson_mut_obj_add_uint(d, obj, "max_bytes", max_bytes);
            out = yyjson_mut_val_write(obj, 0, NULL);
            free(abs);
            free(dir);
            yyjson_mut_doc_free(d);
        }
    } else if (paged)
        out = read_lines(r, fd, NULL, v);
    else {
        out = calloc(65536 + 32, 1);
        if (!out) goto done;
        ssize_t n = read(fd, out, 65536);
        if (n < 0 || memchr(out, 0, n)) {
            free(out);
            out = NULL;
        } else if (info.st_size > n)
            strcpy(out + n, "\n[truncated]");
    }
done:
    if (fd >= 0) close(fd);
    free(changed);
    yyjson_doc_free(d);
    return out ? out : strdup("file unavailable or invalid path");
}

char *subtask_result(const char *id, const char *schema, const char *text, bool ok) {
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *result = yyjson_mut_obj(d);
    yyjson_doc *json = NULL;
    if (!text) {
        ok = false;
        text = "subtask failed";
    }
    if (ok && schema && *schema) {
        json = yyjson_read(text, strlen(text), 0);
        if (!json) {
            ok = false;
            text = "child returned invalid JSON";
        }
    }
    yyjson_mut_obj_add_str(d, result, "task_id", id ?: "");
    yyjson_mut_obj_add_str(d, result, "status", ok ? "done" : "failed");
    yyjson_mut_obj_add_str(d, result, "summary",
                           json                 ? "subtask completed with structured output"
                           : strlen(text) > 240 ? "subtask completed"
                                                : text);
    yyjson_mut_obj_add_str(d, result, "output_kind", json ? "json" : "text");
    yyjson_mut_obj_add_str(d, result, "output_schema", schema ?: "");
    if (json)
        yyjson_mut_obj_add_val(d, result, "output", yyjson_val_mut_copy(d, yyjson_doc_get_root(json)));
    else
        yyjson_mut_obj_add_str(d, result, "output", ok ? text : "");
    yyjson_mut_obj_add_str(d, result, "error", ok ? "" : text);
    char *out = yyjson_mut_val_write(result, 0, NULL);
    yyjson_doc_free(json);
    yyjson_mut_doc_free(d);
    return out;
}

static char *child_task(morph_run *parent, V *args) {
    const char *task = json_string(args, "task");
    V *tools = yyjson_obj_get(args, "tools");
    if (!task || !*task || (tools && !yyjson_is_arr(tools))) return strdup("invalid spawn arguments");
    const char *profile = json_string(args, "model_profile");
    chacha_config selected = parent->selected;
    if (profile && *profile) {
        morph_engine *e = parent->engine;
        selected = (chacha_config){0};
        V *v = yyjson_obj_get(e->profiles, profile);
        if (!v || !e->load_profile || !e->load_profile(&selected, v, false))
            return strdup("invalid model_profile");
    }
    const char *schema = json_string(args, "output_schema"), *observer = json_string(args, "observe_profile");
    if ((yyjson_obj_get(args, "model_profile") && !profile) ||
        (yyjson_obj_get(args, "output_schema") && !schema) ||
        (observer && *observer && !eq(observer, "default") && !eq(observer, "long_shell") &&
         !eq(observer, "web_extract")) ||
        yyjson_obj_get(args, "model"))
        return strdup("invalid model or unsupported observer profile");
    if (parent->allowed_tools && !tools) tools = parent->allowed_tools;
    size_t i, n;
    V *v;
    yyjson_arr_foreach(tools, i, n, v) {
        const char *name = yyjson_get_str(v);
        morph_tool *t = name ? lookup_tool(parent, name) : NULL;
        if (!t || !t->child_visible) return strdup("spawn tool not available to child");
    }
    morph_run *child = morph_start(parent->engine, task);
    if (!child) return NULL;
    if (schema && *schema) {
        char *instruction = NULL;
        if (asprintf(&instruction, "%s\nReturn JSON matching output schema %s.", task, schema) < 0) {
            morph_run_free(child);
            return NULL;
        }
        put(child, yyjson_mut_arr_get_last(child->history), "text", instruction);
        free(instruction);
    }
    if (parent->managed && observer) {
        if (eq(observer, "long_shell")) child->shell_observer = parent;
        if (eq(observer, "web_extract")) child->web_observer = parent;
    }
    child->dir = parent->dir;
    child->automated = parent->automated;
    child->selected = selected;
    child->profile_name = profile && *profile ? profile : parent->profile_name;
    child->allowed_tools = tools;
    child->depth = parent->depth + 1;
    child->task_id = parent->task_id;
    child->deadline = parent->deadline;
    close(child->wake[0]);
    close(child->wake[1]);
    child->wake[1] = fcntl(parent->wake[1], F_DUPFD_CLOEXEC, 3);
    child->wake[0] = fcntl(parent->wake[0], F_DUPFD_CLOEXEC, 3);
    char *out = NULL;
    if (child->wake[0] >= 0 && child->wake[1] >= 0) {
        morph_status s = morph_execute(child);
        const char *answer = s == MORPH_DONE ? morph_output(child) : "child task incomplete";
        char id[32];
        snprintf(id, sizeof id, "task-%016llx",
                 (unsigned long long)yyjson_mut_get_uint(get(child->state, "id")));
        out = tools || schema ? subtask_result(id, schema, answer, s == MORPH_DONE) : strdup(answer ?: "");
        pthread_mutex_lock(&parent->lock);
        parent->child_tokens += morph_tokens(child);
        pthread_mutex_unlock(&parent->lock);
    }
    morph_run_free(child);
    return out;
}

static char *builtin(morph_run *r, const char *args, void *data) {
    const char *name = data;
    yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
    yyjson_val *v = yyjson_doc_get_root(doc);
    char *out = NULL;
    if (eq(name, "bash") || eq(name, "coder") || eq(name, "powershell")) {
        out = run_shell(r, name, v);
    } else if (eq(name, "spawn")) {
        out = child_task(r, v);
    } else if (eq(name, "plan_create") && yyjson_obj_get(v, "task")) {
        out = create_plan(r, v);
    } else if (eq(name, "plan_create")) {
        yyjson_val *steps = yyjson_obj_get(v, "steps"), *step;
        bool valid = yyjson_arr_size(steps) > 0;
        size_t i, n;
        yyjson_arr_foreach(steps, i, n, step) {
            if (!yyjson_is_str(step) || !yyjson_get_len(step)) valid = false;
        }
        if (valid) {
            put(r, r->state, "plan", args);
            out = strdup("plan saved");
        }
    } else {
        const char *q = json_string(v, "query");
        yyjson_mut_doc *list = yyjson_mut_doc_new(NULL);
        J *root = yyjson_mut_obj(list), *names = yyjson_mut_obj_add_arr(list, root, "tools");
        J *servers = yyjson_mut_obj_add_arr(list, root, "servers");
        const char *server = json_string(v, "server");
        V *requested = yyjson_obj_get(v, "limit");
        uint64_t limit = requested ? yyjson_get_uint(requested) : 5;
        if (!q || !*q || !limit || limit > 10) {
            yyjson_doc_free(doc);
            yyjson_mut_doc_free(list);
            return strdup("tool_search requires query and a limit from 1 to 10");
        }
        bool more = false;
        for (size_t i = 0; q && i < r->engine->n; i++) {
            morph_tool *t = r->engine->tools + i;
            const char *name = t->definition.name, *desc = t->definition.description ?: "";
            if (!visible(r, t)) continue;
            const char *end = !strncmp(name, "mcp_", 4) ? strstr(name + 4, "__") : NULL;
            const char *hit = end ? strcasestr(name + 4, q) : NULL;
            if (hit && hit < end && (!server || !*server)) {
                size_t j, n;
                J *srv;
                each(servers, j, n, srv) if (strlen(str(srv, "name")) == (size_t)(end - name - 4) &&
                                             !strncmp(str(srv, "name"), name + 4, end - name - 4)) break;
                if (j == n && n < limit) {
                    srv = yyjson_mut_arr_add_obj(list, servers);
                    yyjson_mut_obj_add_strncpy(list, srv, "name", name + 4, end - name - 4);
                    yyjson_mut_obj_add_bool(list, srv, "connected", true);
                }
            }
            if (!strcasestr(name, q) && !strcasestr(desc, q)) continue;
            if (server && *server &&
                (strncmp(name, "mcp_", 4) || strncmp(name + 4, server, strlen(server)) ||
                 strncmp(name + 4 + strlen(server), "__", 2)))
                continue;
            if (count(names) >= limit) {
                more = true;
                break;
            }
            J *row = yyjson_mut_arr_add_obj(list, names);
            yyjson_mut_obj_add_str(list, row, "name", name);
            yyjson_mut_obj_add_str(list, row, "description", desc);
            if (end) yyjson_mut_obj_add_strncpy(list, row, "server", name + 4, end - name - 4);
            yyjson_mut_obj_add_bool(list, row, "already_visible", true);
        }
        yyjson_mut_obj_add_bool(list, root, "has_more", more);
        out = yyjson_mut_val_write(root, 0, NULL);
        yyjson_mut_doc_free(list);
    }
    yyjson_doc_free(doc);
    return out;
}

static const chacha_tool definitions[] = {
#include "tools.inc"
};

void tool_schemas(yyjson_mut_doc *d, J *root) {
    J *tools = yyjson_mut_obj_add_obj(d, root, "tools");
    J *channels = yyjson_mut_obj_add_obj(d, root, "channels"),
      *console = yyjson_mut_obj_add_arr(d, channels, "console");
    for (size_t i = 0; i < sizeof definitions / sizeof *definitions; i++) {
        const chacha_tool *t = definitions + i;
        J *row = (!strncmp(t->name, "skill_install", 13) || !strncmp(t->name, "workspace_", 10) ||
                  !strncmp(t->name, "topic_", 6) || eq(t->name, "ask_user") || eq(t->name, "work_thread"))
                     ? yyjson_mut_arr_add_obj(d, console)
                     : yyjson_mut_obj_add_obj(d, tools, t->name);
        yyjson_mut_obj_add_str(d, row, "name", t->name);
        yyjson_mut_obj_add_str(d, row, "description", t->description);
        yyjson_mut_obj_add_val(d, row, "parameters", yyjson_mut_raw(d, t->parameters_json));
    }
}

bool register_builtin(morph_engine *e, const char *name, char *(*fn)(morph_run *, const char *, void *),
                      void *data, bool parallel, bool child) {
    for (size_t i = 0; i < sizeof definitions / sizeof *definitions; i++)
        if (eq(definitions[i].name, name))
            return morph_register(e, (morph_tool){definitions[i], fn, data, parallel, child});
    return false;
}

bool install_tools(morph_engine *e) {
    if ((e->cfg.fetch_origin && !web_endpoint(e->cfg.fetch_origin, true)) ||
        (e->cfg.search_url && !web_endpoint(e->cfg.search_url, false)))
        return false;
    static const morph_tool extras[] = {
        {{"edit_file", "Replace one unique occurrence in a relative text file",
          "{\"type\":\"object\",\"properties\":{\"path\":{\"type\":\"string\"},\"old_text\":{\"type\":"
          "\"string\"},\"new_text\":{\"type\":\"string\"}},\"required\":[\"path\",\"old_text\",\"new_text\"]"
          "}",
          NULL, NULL},
         file_tool,
         "edit",
         false,
         false},
        {{"search_files", "Find up to 100 relative file paths containing query",
          "{\"type\":\"object\",\"properties\":{\"query\":{\"type\":\"string\"}},\"required\":[\"query\"]}",
          NULL, NULL},
         search_files,
         NULL,
         true,
         true}};
    if (e->cfg.files && (!morph_register(e, extras[0]) || !morph_register(e, extras[1]))) return false;
    return (!e->cfg.fetch_origin || register_builtin(e, "url_fetch", web_tool, NULL, false, false)) &&
           (!e->cfg.search_url || register_builtin(e, "web_search", web_tool, "search", true, false)) &&
           (!(e->cfg.files || e->skill_count) ||
            register_builtin(e, "read_file", file_tool, NULL, true, true)) &&
           (!e->cfg.files || register_builtin(e, "write_file", file_tool, "write", false, false)) &&
           (!e->cfg.shell || register_builtin(e, "bash", builtin, "bash", false, false)) &&
           (!e->cfg.powershell || register_builtin(e, "powershell", builtin, "powershell", false, false)) &&
           (!e->cfg.coder || register_builtin(e, "coder", builtin, "coder", false, false)) &&
           (!e->cfg.workers || register_builtin(e, "spawn", builtin, "spawn", true, true)) &&
           (!e->cfg.plan || register_builtin(e, "plan_create", builtin, "plan_create", false, true)) &&
           register_builtin(e, "tool_search", builtin, "tool_search", true, true);
}
