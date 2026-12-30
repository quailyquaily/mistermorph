#include "cli.h"
#include "src/internal.h"
#include <errno.h>
#include <dirent.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <ctype.h>
#include <sys/random.h>

bool random_hex_32(char out[65]) {
    unsigned char bytes[32];
    if (getrandom(bytes, sizeof(bytes), 0) != sizeof(bytes)) return false;
    for (size_t i = 0; i < sizeof(bytes); i++) snprintf(out + i * 2, 3, "%02x", bytes[i]);
    return true;
}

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
    if (!(tmp = strdup(path))) return false;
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
    free(tmp);
    return write_atomic_at(AT_FDCWD, path, text, mode);
}

bool write_atomic_at(int dir, const char *path, const char *text, int mode) {
    char suffix[65], *tmp;
    if (!random_hex_32(suffix) || asprintf(&tmp, "%s.%.16s", path, suffix) < 0) return false;
    int fd = openat(dir, tmp, O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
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
        if (close(fd) || !ok || renameat(dir, tmp, dir, path)) {
            unlinkat(dir, tmp, 0);
            ok = false;
        }
    }
    free(tmp);
    return ok;
}

// Consumes fd. The caller opens it below a trusted directory descriptor.
int directory_entries(int fd, const char *path, enum directory_view view, bool hidden, yyjson_mut_doc *doc,
                      J *result) {
    DIR *dir = fdopendir(fd);
    if (!dir) {
        close(fd);
        return 500;
    }
    J *items = yyjson_mut_obj_add_arr(doc, result, view == SKILL_FILES ? "entries" : "items");
    int status = 200;
    struct dirent *entry;
    while ((entry = readdir(dir))) {
        const char *name = entry->d_name;
        if (eq(name, ".") || eq(name, "..") || (!hidden && *name == '.')) continue;
        struct stat st;
        if (fstatat(fd, name, &st, AT_SYMLINK_NOFOLLOW)) continue;
        bool folder = S_ISDIR(st.st_mode);
        if (view != SKILL_FILES && !folder && (view == WORKSPACE_DIRS || !S_ISREG(st.st_mode))) continue;
        if (count(items) >= 2048) {
            status = 413;
            break;
        }
        J *item = yyjson_mut_arr_add_obj(doc, items);
        yyjson_mut_obj_add_strcpy(doc, item, "name", name);
        if (view == SKILL_FILES) {
            yyjson_mut_obj_add_str(doc, item, "kind",
                                   S_ISLNK(st.st_mode) ? "symlink"
                                   : folder            ? "dir"
                                                       : "file");
            yyjson_mut_obj_add_int(doc, item, "size", st.st_size);
        } else {
            char *child;
            if (asprintf(&child, "%s%s%s", path, *path ? "/" : "", name) < 0) {
                status = 500;
                break;
            }
            yyjson_mut_obj_add_strcpy(doc, item, "path", child);
            free(child);
            yyjson_mut_obj_add_bool(doc, item, "is_dir", folder);
            yyjson_mut_obj_add_bool(doc, item, "has_children", folder);
            yyjson_mut_obj_add_int(doc, item, "size_bytes", st.st_size);
        }
    }
    closedir(dir);
    return status;
}
