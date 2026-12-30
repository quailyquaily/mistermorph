#include <dirent.h>
#include <mbedtls/sha256.h>
#include "cli.h"
#include "src/transport.h"
#include <sys/stat.h>
#include <sys/socket.h>
#include <ctype.h>
#include <errno.h>

// Move an old installation aside before a clean install. A failed write
// never destroys the user's previous copy.
static bool start_skill(const cli_options *o, const char *dir) {
    if (o->dry_run) return true;
    struct stat st;
    if (!lstat(dir, &st)) {
        if (!S_ISDIR(st.st_mode)) return false;
        if (o->clean) {
            char *backup;
            const char *slash = strrchr(dir, '/');
            if (asprintf(&backup, "%.*s.backup.XXXXXX", slash ? (int)(slash - dir + 1) : 0, dir) < 0)
                return false;
            bool ok = mkdtemp(backup) && !rename(dir, backup);
            if (ok) fprintf(stderr, "Previous skill: %s\n", backup);
            free(backup);
            if (!ok) return false;
        }
    }
    return ensure_directory(dir);
}

static bool install_file(const cli_options *o, const char *dest, const char *name, const char *data) {
    char *path;
    if (asprintf(&path, "%s/%s", dest, name) < 0) return false;
    bool skip = o->skip_existing && !access(path, F_OK);
    printf("%s %s\n", skip ? "Skip" : o->dry_run ? "Would install" : "Install", path);
    bool ok = skip || o->dry_run || write_atomic(path, data, strstr(name, "/scripts/") ? 0700 : 0600);
    free(path);
    return ok;
}

static bool confirm(const cli_options *o, const char *name) {
    if (o->yes || o->dry_run || (!o->nargs && !isatty(STDIN_FILENO))) return true;
    char answer[16];
    fprintf(stderr, "Install %s? [y/N] ", name);
    return fgets(answer, sizeof(answer), stdin) && tolower((unsigned char)answer[0]) == 'y';
}

static int remote_skill(cli_options *o, const char *dest) {
    if (o->dest && strcmp(o->dest, dest)) return 1;
    char *text = download_text(o->args[0], o->cfg.timeout_ms ?: 20000, o->max_bytes ?: 524288);
    if (!text) return 1;
    char *end = strstr(text, "\n---\n");
    yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
    J *meta = NULL;
    if (!strncmp(text, "---\n", 4) && end && end > text + 4) {
        *end = 0;
        meta = parse_value(doc, text + 4);
        *end = '\n';
    }
    const char *name = str(meta, "name");
    bool ok = false;
    if (!*name || strlen(name) > 100 ||
        name[strspn(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")])
        goto done;
    fprintf(stderr, "Remote instruction file from %s. Review before enabling it.\n", o->args[0]);
    if (!o->yes)
        for (const unsigned char *p = (unsigned char *)text; *p; p++)
            fputc(*p == '\n' || *p >= 32 ? *p : ' ', stderr);
    char *dir = NULL;
    if (confirm(o, name) && asprintf(&dir, "%s/%s", dest, name) >= 0) {
        ok = start_skill(o, dir) && install_file(o, dir, "SKILL.md", text);
        free(dir);
    }
done:
    yyjson_mut_doc_free(doc);
    free(text);
    return !ok;
}

int install_skills(cli_options *o) {
    char *dest = NULL;
    if (!o->dest || o->nargs)
        dest = state_path(o, "skills");
    else if (*o->dest == '/')
        dest = strdup(o->dest);
    else if (!getenv("HOME") ||
             asprintf(&dest, "%s/%s", getenv("HOME"), !strncmp(o->dest, "~/", 2) ? o->dest + 2 : o->dest) < 0)
        return 1;
    if (!dest) return 1;
    if (o->nargs) {
        int status = remote_skill(o, dest);
        free(dest);
        return status;
    }
    bool ok = true, selected = false;
    char *previous = NULL;
    for (const skill_file *f = skill_files; ok && f->name; f++) {
        const char *slash = strchr(f->name, '/');
        if (!slash) continue;
        size_t n = slash - f->name;
        if (!previous || strlen(previous) != n || strncmp(previous, f->name, n)) {
            free(previous);
            previous = strndup(f->name, n);
            if (!previous) {
                ok = false;
                break;
            }
            selected = confirm(o, previous);
            if (!selected) continue;
            char *dir;
            if (asprintf(&dir, "%s/%s", dest, previous) < 0) {
                ok = false;
                break;
            }
            ok = start_skill(o, dir);
            free(dir);
        }
        if (ok && selected) ok = install_file(o, dest, f->name, f->data);
    }
    free(previous);
    free(dest);
    if (!ok) perror("install skills");
    return !ok;
}

// Open relative to the selected skill. workspace_open rejects symlinks and parent traversals.
static int skill_preview(int root, const char *path, bool list, yyjson_mut_doc *doc, J *result) {
    if (!*path && !list) return 400;
    int fd = *path ? workspace_open(root, path, O_RDONLY | (list ? O_DIRECTORY : 0)) : dup(root);
    if (fd < 0) return 404;
    yyjson_mut_obj_add_str(doc, result, "path", path);
    if (list) {
        DIR *dir = fdopendir(fd);
        if (!dir) {
            close(fd);
            return 500;
        }
        J *items = yyjson_mut_obj_add_arr(doc, result, "entries");
        struct dirent *entry;
        while ((entry = readdir(dir))) {
            if (entry->d_name[0] == '.') continue;
            struct stat st;
            if (fstatat(fd, entry->d_name, &st, AT_SYMLINK_NOFOLLOW)) continue;
            if (count(items) >= 2048) {
                closedir(dir);
                return 413;
            }
            J *item = yyjson_mut_arr_add_obj(doc, items);
            yyjson_mut_obj_add_strcpy(doc, item, "name", entry->d_name);
            yyjson_mut_obj_add_str(doc, item, "kind",
                                   S_ISLNK(st.st_mode)   ? "symlink"
                                   : S_ISDIR(st.st_mode) ? "dir"
                                                         : "file");
            yyjson_mut_obj_add_int(doc, item, "size", st.st_size);
        }
        closedir(dir);
        return 200;
    }
    struct stat st;
    int status = 404;
    if (!fstat(fd, &st) && S_ISREG(st.st_mode)) {
        enum { limit = 262144 };
        yyjson_mut_obj_add_int(doc, result, "size", st.st_size);
        yyjson_mut_obj_add_int(doc, result, "limit", limit);
        const char *kind = "too_large";
        status = 200;
        if (st.st_size <= limit) {
            size_t size = st.st_size;
            char *text = malloc(size + 1);
            if (!text || read(fd, text, size) != st.st_size)
                status = 500;
            else {
                text[size] = 0;
                kind = "binary";
                if (!memchr(text, 0, size)) {
                    char *encoded = yyjson_mut_val_write(yyjson_mut_str(doc, text), 0, NULL);
                    if (encoded) {
                        kind = "text";
                        yyjson_mut_obj_add_strcpy(doc, result, "content", text);
                    }
                    free(encoded);
                }
            }
            free(text);
        }
        yyjson_mut_obj_add_str(doc, result, "kind", kind);
    }
    close(fd);
    return status;
}

static void skill_revision(const char *text, char revision[65]) {
    unsigned char digest[32];
    mbedtls_sha256((const unsigned char *)text, strlen(text), digest, 0);
    for (size_t j = 0; j < 32; j++) snprintf(revision + 2 * j, 3, "%02x", digest[j]);
}

int console_skills(const morph_config *cfg, bool post, const char *action, char *query, const char *body,
                   char **out) {
    bool remove = eq(action, "/remove"), update = eq(action, "/update"), list = eq(action, "/dir"),
         file = eq(action, "/file");
    if (*action && !list && !file && !update && !remove && !eq(action, "/detail")) return 404;
    if (post != (remove || update)) return 405;
    const char *id = NULL, *path = "";
    while (query) {
        char *value = strsep(&query, "&"), *key = strsep(&value, "=");
        if (!value || !decode_component(value)) return 400;
        if (eq(key, "id"))
            id = value;
        else if (eq(key, "path"))
            path = value;
        else
            return 400;
    }
    yyjson_doc *request = post ? yyjson_read(body, strlen(body), 0) : NULL;
    V *input = yyjson_doc_get_root(request);
    if (post) id = json_string(input, "id");
    yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
    J *result = yyjson_mut_obj(doc);
    morph_engine catalog = {.cfg = *cfg};
    // Rescan the files without changing the engine while a task is using its prompt.
    catalog.cfg.skill_count = 0;
    int status = 500, dir = -1;
    char revision[65];
    if (!discover_skills(&catalog)) goto done;
    if (!*action) {
        J *items = yyjson_mut_obj_add_arr(doc, result, "skills"),
          *roots = yyjson_mut_obj_add_arr(doc, result, "roots");
        yyjson_mut_obj_add_bool(doc, result, "enabled", cfg->skill_root_count > 0);
        for (size_t i = 0; i < cfg->skill_root_count; i++)
            yyjson_mut_arr_add_str(doc, roots, cfg->skill_roots[i]);
        for (size_t i = 0; i < catalog.skill_count; i++) {
            skill *s = catalog.catalog + i;
            J *item = yyjson_mut_arr_add_obj(doc, items);
            yyjson_mut_obj_add_str(doc, item, "id", s->id);
            yyjson_mut_obj_add_str(doc, item, "name", s->name);
            yyjson_mut_obj_add_str(doc, item, "description", s->description);
            yyjson_mut_obj_add_str(doc, item, "dir", s->id);
            yyjson_mut_obj_add_str(doc, item, "skill_md", s->path);
            J *entry = yyjson_mut_arr_add_obj(doc, yyjson_mut_obj_add_arr(doc, item, "files"));
            yyjson_mut_obj_add_str(doc, entry, "path", "SKILL.md");
            yyjson_mut_obj_add_uint(doc, entry, "size", strlen(s->body));
            bool loaded = false;
            for (size_t j = 0; j < cfg->skill_count; j++)
                if (eq(cfg->skills[j], "*") || eq(cfg->skills[j], s->name) || eq(cfg->skills[j], s->id))
                    loaded = true;
            yyjson_mut_obj_add_bool(doc, item, "loaded", loaded);
        }
        status = 200;
        goto done;
    }
    status = 400;
    if (!id || !*id) goto done;
    size_t *index = map_slot(&catalog.skill_index, id, "id", false);
    if (!index) {
        status = 404;
        goto done;
    }
    skill *s = catalog.catalog + *index - 1;
    int root = open(cfg->skill_roots[s->rank], O_RDONLY | O_DIRECTORY | O_CLOEXEC);
    dir = s->root_skill ? root : workspace_open(root, s->id, O_RDONLY | O_DIRECTORY);
    if (!s->root_skill && root >= 0) close(root);
    if (dir < 0) {
        status = 404;
        goto done;
    }
    if (list || file) {
        status = skill_preview(dir, path, list, doc, result);
        goto done;
    }
    const char *content = s->body;
    skill_revision(content, revision);
    if (post) {
        const char *expected = json_string(input, "revision");
        if ((update && !expected) || (expected && !eq(expected, revision))) {
            status = 409;
            goto done;
        }
        if (remove) {
            for (size_t j = 0; j < cfg->skill_count; j++)
                if (eq(cfg->skills[j], s->name) || eq(cfg->skills[j], s->id)) {
                    status = 409;
                    goto done;
                }
            char backup[96], suffix[65];
            if (!random_hex_32(suffix)) {
                status = 500;
                goto done;
            }
            snprintf(backup, sizeof backup, ".SKILL.md.%s", suffix);
            status = renameat(dir, "SKILL.md", dir, backup) ? 500 : 200;
            yyjson_mut_obj_add_bool(doc, result, "ok", true);
            goto done;
        }
        content = json_string(input, "content");
        if (!content || !*content || strlen(content) > 65536) goto done;
        if (!write_atomic_at(dir, "SKILL.md", content, 0600)) {
            status = 500;
            goto done;
        }
        skill_revision(content, revision);
    }
    yyjson_mut_obj_add_str(doc, result, "revision", revision);
    yyjson_mut_obj_add_str(doc, result, "content", content);
    yyjson_mut_obj_add_bool(doc, result, "content_truncated", false);
    status = 200;
done:
    if (dir >= 0) close(dir);
    if (status == 200) {
        if (post) yyjson_mut_obj_add_bool(doc, result, "restart_required", true);
        *out = yyjson_mut_val_write(result, 0, NULL);
        if (!*out) status = 500;
    }
    free_skills(&catalog);
    yyjson_mut_doc_free(doc);
    yyjson_doc_free(request);
    return status;
}
