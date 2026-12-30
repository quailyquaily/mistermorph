#include "cli.h"
#include "storage/state.h"
#include <dirent.h>
#include <fcntl.h>
#include <sys/stat.h>
#include <errno.h>
#include <ctype.h>
#include <strings.h>

static const struct {
    const char *name, *path;
} dbs[] = {
    {"journal", "journal/journal.db"}, {"memory", "memory.db"}, {"agent", "agent.db"}, {"usage", "usage.db"}};
enum { DB_COUNT = sizeof(dbs) / sizeof(*dbs) };

typedef struct {
    const char *source, *target;
    bool skip[DB_COUNT], saved[DB_COUNT];
    struct stat destination;
    size_t files;
} copy_state;

static bool copy_db(const char *src, const char *dst) {
    sqlite3 *db = NULL;
    sqlite3_stmt *stmt = NULL;
    bool ok = sqlite3_open_v2(src, &db, SQLITE_OPEN_READONLY | SQLITE_OPEN_NOFOLLOW, NULL) == SQLITE_OK &&
              sqlite3_prepare_v2(db, "VACUUM INTO ?", -1, &stmt, NULL) == SQLITE_OK &&
              sqlite3_bind_text(stmt, 1, dst, -1, SQLITE_STATIC) == SQLITE_OK &&
              sqlite3_step(stmt) == SQLITE_DONE;
    if (!ok) fprintf(stderr, "snapshot %s: %s\n", src, sqlite3_errmsg(db));
    sqlite3_finalize(stmt);
    sqlite3_close(db);
    return ok;
}

static bool copy_regular(const char *src, const char *dst, mode_t mode) {
    int in = open(src, O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    if (in < 0) return false;
    int out = open(dst, O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC, mode & 0777);
    bool ok = out >= 0;
    char buf[16384];
    while (ok) {
        ssize_t n = read(in, buf, sizeof(buf));
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) {
            ok = n == 0;
            break;
        }
        for (ssize_t off = 0; off < n;) {
            ssize_t m = write(out, buf + off, n - off);
            if (m < 0 && errno == EINTR) continue;
            if (m <= 0) {
                ok = false;
                break;
            }
            off += m;
        }
    }
    close(in);
    if (out >= 0 && close(out)) ok = false;
    return ok;
}

static bool copy_tree(copy_state *c, const char *rel, unsigned depth) {
    if (depth > 128) return false;
    for (int i = 0; i < DB_COUNT; i++) {
        const char *name = dbs[i].path;
        size_t len = strlen(name);
        if (strncmp(rel, name, len)) continue;
        const char *tail = rel + len;
        if (eq(tail, "-wal") || eq(tail, "-journal") || eq(tail, "-shm") || (!*tail && c->skip[i]))
            return true;
    }
    char *src = NULL, *dst = NULL;
    bool ok = false;
    struct stat st;
    if (asprintf(&src, "%s%s", c->source, rel) < 0) return false;
    if (asprintf(&dst, "%s/%s", c->target, rel) < 0) {
        free(src);
        return false;
    }
    if (lstat(src, &st)) {
        ok = errno == ENOENT && depth;
        goto done;
    }
    if (st.st_dev == c->destination.st_dev && st.st_ino == c->destination.st_ino) {
        ok = depth > 0;
        goto done;
    }
    for (int i = 0; i < DB_COUNT; i++)
        if (eq(rel, dbs[i].path)) {
            ok = c->saved[i] = S_ISREG(st.st_mode) && copy_db(src, dst);
            goto done;
        }
    if (S_ISDIR(st.st_mode)) {
        if (depth && mkdir(dst, 0700)) goto done;
        int fd = open(src, O_DIRECTORY | O_NOFOLLOW | O_RDONLY | O_CLOEXEC);
        if (fd < 0) goto done;
        DIR *d = fdopendir(fd);
        if (!d) {
            close(fd);
            goto done;
        }
        while (1) {
            errno = 0;
            struct dirent *e = readdir(d);
            if (!e) {
                ok = errno == 0;
                break;
            }
            if (eq(e->d_name, ".") || eq(e->d_name, "..")) continue;
            char *child;
            if (asprintf(&child, "%s%s%s", rel, depth ? "/" : "", e->d_name) < 0) break;
            bool copied = copy_tree(c, child, depth + 1);
            free(child);
            if (!copied) break;
        }
        closedir(d);
    } else if (S_ISLNK(st.st_mode)) {
        char link[4096];
        ssize_t n = readlink(src, link, sizeof(link));
        if (n > 0 && (size_t)n < sizeof(link)) {
            link[n] = 0;
            ok = !symlink(link, dst);
        }
    } else if (S_ISREG(st.st_mode)) {
        ok = copy_regular(src, dst, st.st_mode);
        if (ok) c->files++;
    } else
        ok = true;
done:
    free(src);
    free(dst);
    return ok;
}

int snapshot(const cli_options *o) {
    if (o->nargs != 1 || !*o->args[0] || eq(o->args[0], ".")) {
        fprintf(stderr, "state snapshot requires a destination directory\n");
        return 1;
    }
    copy_state c = {.target = o->args[0]};
    for (int i = 0; i < o->skip_count; i++) {
        char *list = strdup(o->skip[i]), *rest = list, *part;
        if (!list) return 1;
        while ((part = strsep(&rest, ","))) {
            while (isspace((unsigned char)*part)) part++;
            size_t len = strlen(part);
            while (len && isspace((unsigned char)part[len - 1])) part[--len] = 0;
            if (!len) continue;
            int k = 0;
            while (k < DB_COUNT && strcasecmp(part, dbs[k].name)) k++;
            if (k == DB_COUNT) {
                fprintf(stderr, "unknown database: %s\n", part);
                free(list);
                return 1;
            }
            c.skip[k] = true;
        }
        free(list);
    }
    char *source = state_path(o, "");
    c.source = source;
    struct stat st;
    bool ok = source && !stat(source, &st) && S_ISDIR(st.st_mode) && ensure_directory(c.target) &&
              !lstat(c.target, &c.destination);
    DIR *dir = ok ? opendir(c.target) : NULL;
    ok = dir != NULL;
    if (dir) {
        struct dirent *e;
        errno = 0;
        while ((e = readdir(dir)))
            if (!eq(e->d_name, ".") && !eq(e->d_name, "..")) {
                ok = false;
                break;
            }
        if (errno) ok = false;
        closedir(dir);
    }
    if (ok) ok = copy_tree(&c, "", 0);
    if (ok) {
        printf("snapshot of %.*s in %s: databases ", (int)strlen(source) - 1, source, c.target);
        bool any = false;
        for (int i = 0; i < DB_COUNT; i++)
            if (c.saved[i]) {
                printf("%s%s", any ? ", " : "", dbs[i].name);
                any = true;
            }
        printf("%s; %zu other files\n", any ? "" : "none", c.files);
    } else
        fprintf(stderr, "snapshot failed; check source and empty destination\n");
    free(source);
    return !ok;
}
