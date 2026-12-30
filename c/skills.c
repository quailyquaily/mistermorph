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

static char *download(const char *url, int timeout, int max_bytes) {
    if (!web_endpoint(url, false)) return NULL;
    channel io = {.fd = -1};
    limit l = {.deadline = now_ms() + timeout};
    char max[20];
    snprintf(max, sizeof(max), "%d", max_bytes);
    char *args[] = {"curl",           "-q", "-fsS", "--proto", "=https", "--globoff",
                    "--max-filesize", max,  "-K",   "-",       NULL};
    char *text = NULL;
    const char *ca = getenv("SSL_CERT_FILE");
    if (channel_launch(&io, args, NULL) && curl_option(&io, l, "url = ", url) &&
        (!ca || curl_option(&io, l, "cacert = ", ca)) && !shutdown(io.fd, SHUT_WR))
        text = curl_response(&io, l, max_bytes);
    channel_stop(&io);
    return text;
}

static int remote_skill(cli_options *o, const char *dest) {
    if (o->dest && strcmp(o->dest, dest)) return 1;
    char *text = download(o->args[0], o->cfg.timeout_ms ?: 20000, o->max_bytes ?: 524288);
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
