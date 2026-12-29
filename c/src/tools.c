#include "internal.h"
#include <sys/stat.h>
#include <errno.h>

static const char *field(yyjson_val *v, const char *name) {
    yyjson_val *item = yyjson_obj_get(v, name);
    const char *s = yyjson_get_str(item);
    return s && strlen(s) == yyjson_get_len(item) ? s : NULL;
}

// Resolve every directory relative to an open descriptor. Never follow links.
static char *file_tool(morph_run *r, const char *args, void *write_mode) {
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    yyjson_val *v = yyjson_doc_get_root(d);
    const char *path = field(v, "path"), *content = field(v, "content");
    char *copy = NULL, *out = NULL;
    int dir = -1, fd = -1;
    if (!path || !*path || *path == '/' || (write_mode && !content)) goto done;
    copy = strdup(path);
    if (!copy) goto done;
    dir = fcntl(r->engine->dir, F_DUPFD_CLOEXEC, 3);
    char *part = copy;
    while (dir >= 0) {
        char *slash = strchr(part, '/');
        if (slash) *slash = 0;
        if (!*part || eq(part, "..") || eq(part, ".")) goto done;
        if (!slash) break;
        int next = openat(dir, part, O_DIRECTORY | O_NOFOLLOW | O_RDONLY | O_CLOEXEC);
        close(dir);
        dir = next;
        part = slash + 1;
    }
    if (dir < 0) goto done;
    int flags = O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK;
    fd = openat(dir, part, flags | (write_mode ? O_WRONLY | O_CREAT : O_RDONLY), 0600);
    struct stat info;
    if (fd < 0 || fstat(fd, &info) || !S_ISREG(info.st_mode) || info.st_nlink != 1) goto done;
    if (write_mode) {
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
    if (dir >= 0) close(dir);
    free(copy);
    yyjson_doc_free(d);
    return out ? out : strdup("file unavailable or invalid path");
}

static char *child_task(morph_run *parent, const char *task) {
    morph_run *child = morph_start(parent->engine, task);
    if (!child) return NULL;
    child->depth = parent->depth + 1;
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
        const char *cmd = field(v, "command");
        if (cmd && *cmd) out = run_shell(r, cmd);
    } else if (eq(name, "spawn")) {
        out = child_task(r, field(v, "task"));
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
        const char *q = field(v, "query");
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
    static const morph_tool tools[] = {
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
    const bool enabled[] = {e->cfg.files, e->cfg.files, e->cfg.shell, e->cfg.workers, e->cfg.plan, true};
    for (size_t i = 0; i < sizeof(enabled) / sizeof(*enabled); i++)
        if (enabled[i] && !morph_register(e, tools[i])) return false;
    return true;
}
