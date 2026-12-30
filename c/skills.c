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

static J *skill_meta(yyjson_mut_doc *doc, char *text) {
    char *end = strstr(text, "\n---\n");
    J *meta = NULL;
    if (!strncmp(text, "---\n", 4) && end && end > text + 4) {
        *end = 0;
        meta = parse_value(doc, text + 4);
        *end = '\n';
    }
    const char *name = str(meta, "name");
    if (!*name || strlen(name) > 100 ||
        name[strspn(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")])
        return NULL;
    return meta;
}

// Resolve GitHub links to a single instruction file. Never execute checkout hooks.
static char *skill_url(const char *link) {
    const char *prefix = "https://github.com/";
    if (!link) return NULL;
    if (strncmp(link, prefix, strlen(prefix))) return strdup(link);
    char *copy = strdup(link + strlen(prefix)), *p = copy, *out = NULL;
    if (!copy) return NULL;
    char *owner = strsep(&p, "/"), *repo = strsep(&p, "/"), *kind = strsep(&p, "/"),
         *ref = kind ? strsep(&p, "/") : "HEAD";
    if (*owner && repo && *repo && ref && *ref && (!kind || eq(kind, "tree") || eq(kind, "blob")) &&
        !strstr(link, "..") && !strpbrk(link, "?#\\ \r\n")) {
        if (asprintf(&out, "https://raw.githubusercontent.com/%s/%s/%s/%s%s%s", owner, repo, ref, p ?: "",
                     p && *p && !eq(kind, "blob") ? "/" : "", eq(kind ?: "", "blob") ? "" : "SKILL.md") < 0)
            out = NULL;
    }
    free(copy);
    return out;
}

static const char *index_url(morph_engine *e) {
    const char *url =
        json_string(yyjson_obj_get(yyjson_obj_get(e->settings, "skills"), "store"), "index_url");
    return url && *url ? url
                       : "https://raw.githubusercontent.com/quailyquaily/morph-skill-store/master/index.json";
}
static yyjson_doc *load_index(morph_engine *e, int ms) {
    char *data = download_text(index_url(e), ms, 4 * 1024 * 1024);
    yyjson_doc *d = data ? yyjson_read(data, strlen(data), 0) : NULL;
    free(data);
    V *root = yyjson_doc_get_root(d);
    const char *repo = json_string(root, "repo");
    if (!repo || !strchr(repo, '/') || strchr(strchr(repo, '/') + 1, '/') || strstr(repo, "..") ||
        repo[strspn(repo, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ._-/")] ||
        !yyjson_is_arr(yyjson_obj_get(root, "skills"))) {
        yyjson_doc_free(d);
        return NULL;
    }
    return d;
}
static bool valid_store_skill(V *item) {
    const char *id = json_string(item, "id"), *path = json_string(item, "path"),
               *commit = json_string(item, "commit");
    return id && *id && !id[strspn(id, "0123456789abcdefghijklmnopqrstuvwxyz._-")] && path && *path &&
           !strstr(path, "..") && !strpbrk(path, "\\?#\r\n") && commit && strlen(commit) == 40 &&
           strspn(commit, "0123456789abcdefABCDEF") == 40 &&
           json_string(yyjson_obj_get(item, "files"), "SKILL.md");
}
int skill_store(morph_engine *e, char **out) {
    yyjson_doc *index = load_index(e, 10000);
    if (!index) return 502;
    V *root = yyjson_doc_get_root(index);
    yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
    J *o = yyjson_mut_obj(doc), *list = yyjson_mut_obj_add_arr(doc, o, "skills");
    yyjson_mut_obj_add_str(doc, o, "repo", json_string(root, "repo"));
    yyjson_mut_obj_add_str(doc, o, "index_url", index_url(e));
    char stamp[32];
    struct tm tm;
    time_t now = time(NULL);
    gmtime_r(&now, &tm);
    strftime(stamp, sizeof stamp, "%FT%TZ", &tm);
    yyjson_mut_obj_add_str(doc, o, "fetched_at", stamp);
    size_t i, n;
    V *item;
    yyjson_arr_foreach(yyjson_obj_get(root, "skills"), i, n, item) {
        if (!valid_store_skill(item)) continue;
        J *row = yyjson_val_mut_copy(doc, item);
        bool installed = false;
        for (size_t j = 0; j < e->skill_count; j++)
            if (eq(e->catalog[j].id, json_string(item, "id"))) installed = true;
        yyjson_mut_obj_add_bool(doc, row, "installed", installed);
        yyjson_mut_arr_append(list, row);
    }
    *out = yyjson_mut_val_write(o, 0, NULL);
    yyjson_mut_doc_free(doc);
    yyjson_doc_free(index);
    return *out ? 200 : 500;
}

static int remote_skill(cli_options *o, const char *dest) {
    if (o->dest && strcmp(o->dest, dest)) return 1;
    char *resolved = skill_url(o->args[0]);
    if (!resolved) return 1;
    char *text = download_text(resolved, o->cfg.timeout_ms ?: 20000, o->max_bytes ?: 524288);
    free(resolved);
    if (!text) return 1;
    yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
    const char *name = str(skill_meta(doc, text), "name");
    bool ok = false;
    if (!*name) goto done;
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
    if (list) return directory_entries(fd, path, SKILL_FILES, false, doc, result);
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

// A preview belongs to one run. Re-fetch only the recorded source and
// compare its digest before replacing any instructions.
static char *skill_tool(morph_run *r, const char *args, void *install) {
    yyjson_doc *input = yyjson_read(args, strlen(args), 0);
    V *v = yyjson_doc_get_root(input);
    const char *url = json_string(v, install ? "source" : "link");
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    char *text = NULL, *out = NULL;
    char hash[65], id[65];
    int root = -1, dir = -1;
    char *resolved = NULL;
    yyjson_doc *index = NULL;
    const char *store = json_string(v, "store_id"), *expected = NULL;
    if (store) {
        if (url || install || !*store) goto done;
        int remaining = morph_remaining_ms(r);
        if (remaining <= 0) goto done;
        index = load_index(r->engine, remaining < 10000 ? remaining : 10000);
        if (!index) goto done;
        V *catalog = yyjson_doc_get_root(index), *item;
        size_t i, n;
        yyjson_arr_foreach(yyjson_obj_get(catalog, "skills"), i, n, item) {
            if (!valid_store_skill(item) || !yyjson_equals_str(yyjson_obj_get(item, "id"), store)) continue;
            V *files = yyjson_obj_get(item, "files");
            if (yyjson_obj_size(files) != 1) goto done;
            expected = json_string(files, "SKILL.md");
            if (asprintf(&resolved, "https://raw.githubusercontent.com/%s/%s/%s/SKILL.md",
                         json_string(catalog, "repo"), json_string(item, "commit"),
                         json_string(item, "path")) < 0)
                resolved = NULL;
            break;
        }
    } else
        resolved = skill_url(url);
    url = resolved;
    if (!url || !web_endpoint(url, false)) goto done;
    if (install && (!yyjson_equals_str(yyjson_obj_get(v, "preview_id"), str(r->state, "skill_preview")) ||
                    !eq(url, str(r->state, "skill_source")) || *(json_string(v, "commit") ?: "") ||
                    (uint64_t)time(NULL) >= yyjson_mut_get_uint(get(r->state, "skill_expires"))))
        goto done;
    int ms = morph_remaining_ms(r);
    if (!ms) goto done;
    text = download_text(url, ms < 20000 ? ms : 20000, 524288);
    if (!text) goto done;
    J *meta = skill_meta(d, text);
    if (!meta) goto done;
    const char *name = str(meta, "name");
    skill_revision(text, hash);
    if (expected && strcasecmp(expected, hash)) goto done;
    J *reply = yyjson_mut_obj(d);
    if (!install) {
        if (!random_hex_32(id)) goto done;
        time_t expiry = time(NULL) + 600;
        put(r, r->state, "skill_preview", id);
        put(r, r->state, "skill_hash", hash);
        put(r, r->state, "skill_source", url);
        number(r, r->state, "skill_expires", expiry);
        J *preview = yyjson_mut_obj_add_obj(d, reply, "preview"),
          *source = yyjson_mut_obj_add_obj(d, preview, "source");
        yyjson_mut_obj_add_str(d, preview, "preview_id", id);
        yyjson_mut_obj_add_str(d, preview, "name", name);
        yyjson_mut_obj_add_str(d, preview, "skill_id", name);
        yyjson_mut_obj_add_str(d, preview, "description", str(meta, "description"));
        yyjson_mut_obj_add_str(d, preview, "content", text);
        yyjson_mut_obj_add_uint(d, preview, "total_bytes", strlen(text));
        yyjson_mut_obj_add_str(d, source, "kind", "url");
        yyjson_mut_obj_add_str(d, source, "url", url);
        yyjson_mut_obj_add_str(d, source, "commit", "");
        char stamp[32];
        struct tm utc;
        gmtime_r(&expiry, &utc);
        strftime(stamp, sizeof stamp, "%FT%TZ", &utc);
        yyjson_mut_obj_add_strcpy(d, preview, "expires_at", stamp);
        yyjson_mut_obj_add_str(d, reply, "next_step",
                               "Review the untrusted SKILL.md content. Installation requires approval.");
    } else {
        if (!yyjson_equals_str(yyjson_obj_get(v, "name"), name) || !eq(hash, str(r->state, "skill_hash")) ||
            !morph_remaining_ms(r))
            goto done;
        const char *base = r->engine->cfg.skill_roots[0];
        if (!ensure_directory(base)) goto done;
        root = open(base, O_RDONLY | O_NOFOLLOW | O_DIRECTORY | O_CLOEXEC);
        if (root < 0) goto done;
        if (mkdirat(root, name, 0700) && (errno != EEXIST || !yyjson_is_true(yyjson_obj_get(v, "replace"))))
            goto done;
        dir = workspace_open(root, name, O_RDONLY | O_DIRECTORY);
        if (dir < 0 || !write_atomic_at(dir, "SKILL.md", text, 0600)) goto done;
        number(r, r->state, "skill_expires", 0);
        yyjson_mut_obj_add_bool(d, reply, "installed", true);
        yyjson_mut_obj_add_str(d, reply, "name", name);
        yyjson_mut_obj_add_bool(d, reply, "restart_required", true);
    }
    out = yyjson_mut_val_write(reply, 0, NULL);
done:
    free(resolved);
    yyjson_doc_free(index);
    if (dir >= 0) close(dir);
    if (root >= 0) close(root);
    free(text);
    yyjson_doc_free(input);
    yyjson_mut_doc_free(d);
    return out ?: strdup("invalid, changed or expired skill preview, or inaccessible SKILL.md");
}

bool install_skill_tools(morph_engine *e) {
    return register_builtin(e, "skill_install_preview", skill_tool, NULL, false, false) &&
           register_builtin(e, "skill_install", skill_tool, "install", false, false);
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
