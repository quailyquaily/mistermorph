#include "internal.h"
#include "prompt.inc"
#include <ctype.h>
#include <dirent.h>
#include <errno.h>
#include <strings.h>
#include <sys/stat.h>

static char *trim(char *p) {
    while (isspace((unsigned char)*p)) ++p;
    size_t n = strlen(p);
    while (n && isspace((unsigned char)p[n - 1])) p[--n] = 0;
    return p;
}

// Configuration files are small text documents. Reject incomplete reads rather
// than silently dropping a trailing instruction.
static char *document(int dir, const char *name) {
    int fd = openat(dir, name, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC);
    if (fd < 0) return NULL;
    struct stat st;
    char *s = NULL;
    if (fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_size > 65536) goto done;
    size_t size = (size_t)st.st_size, pos = 0;
    s = malloc(size + 1);
    if (!s) goto done;
    while (pos < size) {
        ssize_t n = read(fd, s + pos, size - pos);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0 || memchr(s + pos, 0, n)) {
            free(s);
            s = NULL;
            goto done;
        }
        pos += n;
    }
    s[size] = 0;
done:
    close(fd);
    return s;
}

static char *scalar(char *p) {
    p = trim(p);
    size_t n = strlen(p);
    if (n >= 2 && (*p == '"' || *p == '\'') && p[n - 1] == *p) {
        p[n - 1] = 0;
        return p + 1;
    }
    char *comment = strstr(p, " #");
    if (comment) *comment = 0;
    return p;
}

// Only consume top-level display fields. Keep the full original document for
// read_file, including any provider-specific frontmatter.
static void metadata(skill *s) {
    const char *stop = strstr(s->body, "\n---");
    if (strncmp(s->body, "---", 3) || !stop) return;
    s->meta = strndup(s->body, stop - s->body + 4);
    if (!s->meta) return;
    char *next = s->meta;
    if (!eq(trim(strsep(&next, "\n")), "---")) return;
    while (next) {
        char *line = strsep(&next, "\n");
        if (!*line || isspace((unsigned char)*line)) continue;
        char *raw = strchr(line, ':');
        if (!raw) continue;
        *raw++ = 0;
        char *value = scalar(raw);
        bool list = eq(line, "auth_profiles");
        if ((list && !*value) || *value == '>' || *value == '|') {
            char *dst = value;
            while (next && (*next == ' ' || *next == '\t' || (list && !strncmp(next, "- ", 2)))) {
                char *item = trim(strsep(&next, "\n"));
                if (list && *item == '-') item = scalar(item + 1);
                if (!*item) continue;
                if (dst != value) {
                    if (list) *dst++ = ',';
                    *dst++ = ' ';
                }
                size_t n = strlen(item);
                memmove(dst, item, n);
                dst += n;
            }
            *dst = 0;
        } else if (list && *value == '[') {
            char *dst = value;
            for (char *p = value + 1; *p && *p != ']'; ++p)
                if (*p != '"' && *p != '\'') *dst++ = *p;
            *dst = 0;
        }
        if (!*value) continue;
        if (eq(line, "name")) s->name = value;
        if (eq(line, "description")) s->description = value;
        if (list) s->profiles = value;
    }
}

static skill *resolve(morph_engine *e, const char *query) {
    size_t *index = map_slot(&e->skill_index, query, "id", false);
    if (!index) index = map_slot(&e->skill_index, query, "name", false);
    return index ? &e->catalog[*index - 1] : NULL;
}

static bool add_skill(morph_engine *e, int dir, const char *id, size_t rank, bool root_skill) {
    if (map_slot(&e->skill_index, id, "id", false)) return true;
    char *body = document(dir, "SKILL.md");
    if (!body) return false;
    skill *list = array_grow(e->catalog, e->skill_count, &e->skill_capacity, sizeof(skill));
    if (!list) {
        free(body);
        return false;
    }
    e->catalog = list;
    skill *s = list + e->skill_count++;
    *s = (skill){.id = strdup(id),
                 .rank = rank,
                 .root_skill = root_skill,
                 .body = body,
                 .description = "(not provided)"};
    if (!s->id || asprintf(&s->path, SKILL_ROOT "%s/SKILL.md", id) < 0) return false;
    const char *base = strrchr(s->id, '/');
    s->name = base ? base + 1 : s->id;
    if (!map_slot(&e->skill_index, s->id, "id", true)) return false;
    metadata(s);
    return true;
}

static bool discover(morph_engine *e, int fd, const char *id, size_t rank, unsigned depth) {
    DIR *dir = fdopendir(fd);
    if (!dir) {
        close(fd);
        return false;
    }
    bool ok = true;
    struct dirent *entry;
    while (ok && (entry = readdir(dir))) {
        const char *name = entry->d_name;
        if (*name == '.' || strpbrk(name, "\r\n`")) continue;
        struct stat st;
        if (fstatat(fd, name, &st, AT_SYMLINK_NOFOLLOW)) continue;
        if (S_ISREG(st.st_mode) && eq(name, "SKILL.md")) {
            if (*id)
                ok = add_skill(e, fd, id, rank, false);
            else {
                char *root = realpath(e->cfg.skill_roots[rank], NULL);
                const char *base = root ? strrchr(root, '/') : NULL;
                ok = base && base[1] && add_skill(e, fd, base + 1, rank, true);
                free(root);
            }
        } else if (S_ISDIR(st.st_mode) && depth < DIRECTORY_DEPTH) {
            char *path;
            if (asprintf(&path, "%s%s%s", id, *id ? "/" : "", name) < 0) {
                ok = false;
                break;
            }
            int child = openat(fd, name, O_DIRECTORY | O_NOFOLLOW | O_RDONLY | O_CLOEXEC);
            ok = child >= 0 && discover(e, child, path, rank, depth + 1);
            free(path);
        }
    }
    closedir(dir);
    return ok;
}

static int by_id(const void *a, const void *b) {
    return strcmp(((const skill *)a)->id, ((const skill *)b)->id);
}

bool discover_skills(morph_engine *e) {
    const morph_config *cfg = &e->cfg;
    e->skill_index.ignore_case = true;
    if ((cfg->skill_root_count && !cfg->skill_roots) || (cfg->skill_count && !cfg->skills)) return false;
    for (size_t i = 0; i < cfg->skill_root_count; i++) {
        if (!cfg->skill_roots[i]) return false;
        int fd = open(cfg->skill_roots[i], O_DIRECTORY | O_RDONLY | O_CLOEXEC);
        if (fd < 0 || !discover(e, fd, "", i, 0)) return false;
    }
    if (e->skill_count) qsort(e->catalog, e->skill_count, sizeof(skill), by_id);
    // Index sorted positions. Equal names prefer earlier roots, then the first sorted ID.
    for (size_t i = 0; i < e->skill_count; i++) {
        skill *s = &e->catalog[i];
        *map_slot(&e->skill_index, s->id, "id", false) = i + 1;
        size_t *alias = map_slot(&e->skill_index, s->name, "name", true);
        if (!alias) return false;
        if (!*alias || s->rank < e->catalog[*alias - 1].rank) *alias = i + 1;
    }
    for (size_t i = 0; i < cfg->skill_count; i++) {
        const char *q = cfg->skills[i];
        if (!q || (!eq(q, "*") && !resolve(e, q))) return false;
    }
    return true;
}

void free_skills(morph_engine *e) {
    for (size_t i = 0; i < e->skill_count; i++) {
        skill *s = e->catalog + i;
        free(s->id);
        free(s->path);
        free(s->body);
        free(s->meta);
    }
    free(e->skill_index.entries);
    free(e->catalog);
}

bool task_ref(const char *task, const char *prefix, const char *name) {
    size_t n = strlen(prefix), len = strlen(name);
    if (!len || (!n && !isalpha((unsigned char)*name) && *name != '_')) return false;
    for (const char *p = task; p && *p; p++) {
        if (*p != '$' || (p != task && (isalnum((unsigned char)p[-1]) || p[-1] == '_'))) continue;
        const char *word = p + 1;
        if (strncasecmp(word, prefix, n) || strncasecmp(word + n, name, len)) continue;
        const char *tail = word + n + len;
        tail += strspn(tail, ".-");
        if (!isalnum((unsigned char)*tail) && *tail != '_') return true;
    }
    return false;
}

static bool skills_prompt(morph_run *r, FILE *f, const char *task) {
    morph_engine *e = r->engine;
    if (!e->skill_count) return true;
    bool *selected = calloc(e->skill_count, sizeof(bool));
    if (!selected) return false;
    bool all = false, any = false;
    for (size_t i = 0; i < e->cfg.skill_count; i++) {
        const char *q = e->cfg.skills[i];
        if (eq(q, "*"))
            all = true;
        else
            selected[resolve(e, q) - e->catalog] = any = true;
    }
    for (size_t i = 0; i < e->skill_count; i++) {
        skill *s = e->catalog + i;
        if (task_ref(task, "", s->id) || (task_ref(task, "", s->name) && resolve(e, s->name) == s))
            selected[i] = any = true;
    }
    J *paths = yyjson_mut_obj_add_arr(r->doc, r->state, "skills");
    fputs(skills_header, f);
    for (size_t i = 0; i < e->skill_count; i++) {
        if (!all && any && !selected[i]) continue;
        skill *s = e->catalog + i;
        yyjson_mut_arr_add_strcpy(r->doc, paths, s->path);
        fprintf(f, skill_format, s->name, s->path, s->description);
        if (s->profiles) fprintf(f, auth_format, s->profiles);
    }
    free(selected);
    return true;
}

char *skill_read(morph_run *r, const char *path) {
    size_t i, n;
    J *v;
    each(get(r->state, "skills"), i, n, v) {
        if (!yyjson_mut_equals_str(v, path)) continue;
        for (size_t j = 0; j < r->engine->skill_count; j++) {
            skill *s = r->engine->catalog + j;
            if (eq(path, s->path)) {
                RUN_LOG(r, MORPH_INFO, "skill_loaded", .skill = s->id, .content = s->body);
                return strdup(s->body);
            }
        }
    }
    return NULL;
}

char *system_prompt(morph_run *r, const char *task) {
    const morph_config *cfg = &r->engine->cfg;
    if (cfg->system) return strdup(cfg->system);
    char *identity = NULL, *soul = NULL, *persona = NULL, *out = NULL;
    if (cfg->persona_dir) {
        int dir = open(cfg->persona_dir, O_DIRECTORY | O_RDONLY | O_CLOEXEC);
        if (dir < 0) return NULL;
        identity = document(dir, "identity.yaml");
        soul = document(dir, "soul.md");
        close(dir);
    }
    const char *id = cfg->identity ?: (identity ? trim(identity) : "");
    const char *style = cfg->soul ?: (soul ? trim(soul) : "");
    if (*id || *style) {
        if (asprintf(&persona, "%s%s%s%s%s", persona_intro, *id ? "\n\n[identity.yaml]\n" : "", id,
                     *style ? (*id ? "\n[soul.md]\n" : "\n\n[soul.md]\n") : "", style) < 0)
            goto done;
    } else if (cfg->persona_dir)
        goto done;
    size_t size = 0;
    FILE *f = open_memstream(&out, &size);
    if (!f) goto done;
    fprintf(f, persona_format, persona ?: identity_default);
    bool ok = skills_prompt(r, f, task);
    if (lookup_tool(r, "codemode"))
        fputs("\nCode Mode: use await tools.read_file({path: ...}) or other visible read-only tools. "
              "Tool results are strings. Use text(value), console.log or return to report results. "
              "Call tools that need approval directly.\n",
              f);
    fputs(prompt_tail, f);
    if (fclose(f) || !ok) {
        free(out);
        out = NULL;
    }
done:
    free(identity);
    free(soul);
    free(persona);
    return out;
}
