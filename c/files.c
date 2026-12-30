#include "cli.h"
#include "src/internal.h"
#include <errno.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <ctype.h>

char *state_path(const cli_options *o, const char *name) {
    const char *root = o->state_dir ?: getenv("MISTER_MORPH_FILE_STATE_DIR"), *home = getenv("HOME");
    char *path = NULL;
    if (!root || !*root) root = "~/.morph";
    if (!strncmp(root, "~/", 2)) {
        if (!home || asprintf(&path, "%s/%s/%s", home, root + 2, name) < 0) return NULL;
    } else if (asprintf(&path, "%s/%s", root, name) < 0)
        return NULL;
    return path;
}

bool ensure_directory(const char *path) {
    if (!path || !*path) return false;
    char *copy = strdup(path);
    if (!copy) return false;
    bool ok = true;
    for (char *p = copy + 1;; p++) {
        if (*p && *p != '/') continue;
        char sep = *p;
        *p = 0;
        struct stat st;
        ok = !mkdir(copy, 0700) || (errno == EEXIST && !lstat(copy, &st) && S_ISDIR(st.st_mode));
        if (!ok || !sep) break;
        *p = sep;
    }
    free(copy);
    return ok;
}

bool write_atomic(const char *path, const char *text, int mode) {
    if (!path || !text) return false;
    char *tmp;
    if (asprintf(&tmp, "%s.XXXXXX", path) < 0) return false;
    char *slash = strrchr(tmp, '/');
    if (slash && slash != tmp) {
        *slash = 0;
        bool ok = ensure_directory(tmp);
        *slash = '/';
        if (!ok) {
            free(tmp);
            return false;
        }
    }
    int fd = mkstemp(tmp);
    bool ok = fd >= 0;
    size_t left = strlen(text);
    while (ok && left) {
        ssize_t n = write(fd, text, left);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) {
            ok = false;
            break;
        }
        text += n;
        left -= n;
    }
    if (fd >= 0) {
        ok = ok && !fchmod(fd, mode) && !fsync(fd);
        if (close(fd) || !ok || rename(tmp, path)) {
            unlink(tmp);
            ok = false;
        }
    }
    free(tmp);
    return ok;
}
