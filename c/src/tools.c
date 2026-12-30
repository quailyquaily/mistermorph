#include "internal.h"
#include <sys/stat.h>
#include <dirent.h>
#include <sys/file.h>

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
    int fd = openat(r->engine->dir, ".", O_DIRECTORY | O_RDONLY | O_CLOEXEC);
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

static char *file_tool(morph_run *r, const char *args, void *write_mode) {
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    yyjson_val *v = yyjson_doc_get_root(d);
    const char *path = json_string(v, "path"), *content = json_string(v, "content");
    bool edit = write_mode && eq((char *)write_mode, "edit");
    char *out = NULL, *changed = NULL;
    int fd = -1;
    if (!path || !*path || *path == '/' || (write_mode && !edit && !content)) goto done;
    if (!strncmp(path, SKILL_ROOT, sizeof(SKILL_ROOT) - 1)) {
        if (!write_mode) out = skill_read(r, path);
        goto done;
    }
    if (!r->engine->cfg.files) goto done;
    fd = workspace_open(r->engine->dir, path, edit ? O_RDWR : write_mode ? O_WRONLY | O_CREAT : O_RDONLY);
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
        if (ftruncate(fd, 0)) goto done;
        size_t left = strlen(content);
        while (left) {
            ssize_t n = write(fd, content, left);
            if (n <= 0) goto done;
            content += n;
            left -= n;
        }
        out = strdup("written");
    } else {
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

static char *child_task(morph_run *parent, const char *task) {
    morph_run *child = morph_start(parent->engine, task);
    if (!child) return NULL;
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
        out = strdup(s == MORPH_DONE ? morph_output(child) : "child task incomplete");
        number(parent, parent->state, "tokens", morph_tokens(parent) + morph_tokens(child));
    }
    morph_run_free(child);
    return out;
}

static char *builtin(morph_run *r, const char *args, void *data) {
    const char *name = data;
    yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
    yyjson_val *v = yyjson_doc_get_root(doc);
    char *out = NULL;
    if (eq(name, "bash")) {
        const char *cmd = json_string(v, "command");
        if (cmd && *cmd) out = run_shell(r, cmd);
    } else if (eq(name, "spawn")) {
        out = child_task(r, json_string(v, "task"));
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
        J *names = yyjson_mut_arr(list);
        for (size_t i = 0; q && i < r->engine->n; i++) {
            morph_tool *t = &r->engine->tools[i];
            if (visible(r, t) && strstr(t->definition.name, q))
                yyjson_mut_arr_add_str(list, names, t->definition.name);
        }
        out = yyjson_mut_val_write(names, 0, NULL);
        yyjson_mut_doc_free(list);
    }
    yyjson_doc_free(doc);
    return out;
}

#define ONE(k)                                                                                               \
    "{\"type\":\"object\",\"properties\":{\"" k "\":{\"type\":\"string\"}},\"required\":[\"" k "\"]}"
bool install_tools(morph_engine *e) {
    if ((e->cfg.fetch_origin && !web_endpoint(e->cfg.fetch_origin, true)) ||
        (e->cfg.search_url && !web_endpoint(e->cfg.search_url, false)))
        return false;
    static const morph_tool tools[] = {
        {{"edit_file", "Replace one unique occurrence in a relative text file",
          "{\"type\":\"object\",\"properties\":{\"path\":{\"type\":\"string\"},\"old_text\":{\"type\":"
          "\"string\"},"
          "\"new_text\":{\"type\":\"string\"}},\"required\":[\"path\",\"old_text\",\"new_text\"]}",
          NULL, NULL},
         file_tool,
         "edit",
         false,
         false},
        {{"search_files", "Find up to 100 relative file paths containing query", ONE("query"), NULL, NULL},
         search_files,
         NULL,
         true,
         true},
        {{"url_fetch", "Fetch text from the allowed HTTPS origin. Writes require an approval handler.",
          "{\"type\":\"object\",\"properties\":{\"url\":{\"type\":\"string\"},"
          "\"method\":{\"type\":\"string\",\"enum\":[\"GET\",\"HEAD\",\"POST\",\"PUT\",\"PATCH\",\"DELETE\"]}"
          ","
          "\"headers\":{\"type\":\"object\",\"additionalProperties\":{\"type\":\"string\"}},"
          "\"body\":{}},\"required\":[\"url\"]}",
          NULL, NULL},
         web_tool,
         NULL,
         false,
         false},
        {{"web_search", "Search the configured web endpoint", ONE("query"), NULL, NULL},
         web_tool,
         "search",
         true,
         false},
        {{"read_file", "Read a relative text file", ONE("path"), NULL, NULL}, file_tool, NULL, true, true},
        {{"write_file", "Write a relative text file",
          "{\"type\":\"object\",\"properties\":{\"path\":{\"type\":\"string\"},\"content\":{\"type\":"
          "\"string\"}},\"required\":[\"path\",\"content\"]}",
          NULL, NULL},
         file_tool,
         "write",
         false,
         false},
        {{"bash", "Run a shell command", ONE("command"), NULL, NULL}, builtin, "bash", false, false},
        {{"spawn", "Delegate a read-only task", ONE("task"), NULL, NULL}, builtin, "spawn", false, true},
        {{"plan_create", "Set or replace plan",
          "{\"type\":\"object\",\"properties\":{\"steps\":{\"type\":\"array\",\"items\":{\"type\":\"string\"}"
          "}},\"required\":[\"steps\"]}",
          NULL, NULL},
         builtin,
         "plan_create",
         false,
         true},
        {{"tool_search", "Find tools by name", ONE("query"), NULL, NULL},
         builtin,
         "tool_search",
         true,
         true}};
    const bool enabled[] = {e->cfg.files,
                            e->cfg.files,
                            e->cfg.fetch_origin != NULL,
                            e->cfg.search_url != NULL,
                            e->cfg.files || e->skill_count,
                            e->cfg.files,
                            e->cfg.shell,
                            e->cfg.workers,
                            e->cfg.plan,
                            true};
    for (size_t i = 0; i < sizeof(enabled) / sizeof(*enabled); i++)
        if (enabled[i] && !morph_register(e, tools[i])) return false;
    return true;
}
