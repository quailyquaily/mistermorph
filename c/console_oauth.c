#include "cli.h"
#include "src/internal.h"
#include <chacha/subscription.h>
#include <errno.h>
#include <stdatomic.h>
#include <sys/stat.h>

// chacha owns the provider polling loop. The HTTP listener only waits for the
// initial device code, then serves status requests while the user signs in.
typedef struct {
    pthread_t thread;
    chacha_subscription sub;
    char id[65], url[2048], code[129];
    int cancel[2];
    atomic_bool ready, done;
    bool ok;
} device_login;
static device_login logins[2];

static int device_prompt(void *data, const char *url, const char *code, char *callback, size_t size) {
    (void)callback;
    (void)size;
    device_login *login = data;
    if (!url || !code || strlen(url) >= sizeof login->url || strlen(code) >= sizeof login->code) return 1;
    strcpy(login->url, url);
    strcpy(login->code, code);
    atomic_store(&login->ready, true);
    return 0;
}

static void *authorize_device(void *data) {
    device_login *login = data;
    chacha_error err = {0};
    login->ok = chacha_login(&login->sub, device_prompt, login, &err);
    atomic_store(&login->done, true);
    return NULL;
}

static void stop_login(device_login *login) {
    if (!login->id[0]) return;
    close(login->cancel[1]);
    pthread_join(login->thread, NULL);
    close(login->cancel[0]);
    free((void *)login->sub.token_file);
    memset(login, 0, sizeof *login);
}

void console_oauth_stop(void) {
    for (size_t i = 0; i < 2; i++) stop_login(logins + i);
}

static int start_login(device_login *login, chacha_subscription sub, yyjson_mut_doc *d, J *reply) {
    stop_login(login);
    char id[65];
    if (!random_hex_32(id) || pipe2(login->cancel, O_CLOEXEC)) return 500;
    login->sub = sub;
    login->sub.token_file = strdup(sub.token_file);
    login->sub.timeout_ms = 900000;
    login->sub.cancel_fd = &login->cancel[0];
    if (!login->sub.token_file || pthread_create(&login->thread, NULL, authorize_device, login)) {
        close(login->cancel[0]);
        close(login->cancel[1]);
        free((void *)login->sub.token_file);
        return 500;
    }
    strcpy(login->id, id);
    long deadline = now_ms() + 10000;
    while (!atomic_load(&login->ready) && !atomic_load(&login->done) && now_ms() < deadline)
        poll(NULL, 0, 20);
    if (!atomic_load(&login->ready)) {
        stop_login(login);
        return 502;
    }
    yyjson_mut_obj_add_str(d, reply, "session_id", login->id);
    yyjson_mut_obj_add_str(d, reply, "verification_url", login->url);
    yyjson_mut_obj_add_str(d, reply, "user_code", login->code);
    yyjson_mut_obj_add_int(d, reply, "interval_seconds", 5);
    return 200;
}

int console_oauth(const cli_options *o, bool post, const char *resource, const char *body, char **out) {
    bool xai = !strncmp(resource, "auth/xai/", 9);
    const char *action = resource + (xai ? 9 : 11);
    if (post == eq(action, "status")) return 405;
    device_login *login = &logins[xai];
    char *file = state_path(o, xai ? "auth/xai.json" : "auth/codex.json");
    if (!file) return 500;
    chacha_subscription sub = {.backend = xai ? "xai" : "codex",
                               .token_file = file,
                               .ca_file = getenv("SSL_CERT_FILE"),
                               .timeout_ms = 10000};
    chacha_error err = {0};
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *reply = yyjson_mut_obj(d);
    int status = 200;
    if (eq(action, "login/start")) {
        char *dir = state_path(o, "auth");
        status = dir && ensure_directory(dir) ? start_login(login, sub, d, reply) : 500;
        free(dir);
        goto done;
    }
    if (eq(action, "login/poll")) {
        yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
        V *v = yyjson_doc_get_root(doc);
        bool valid = login->id[0] && yyjson_equals_str(yyjson_obj_get(v, "session_id"), login->id);
        bool set_default = yyjson_is_true(yyjson_obj_get(v, "set_default"));
        yyjson_doc_free(doc);
        if (!valid) {
            status = 404;
            goto done;
        }
        bool pending = !atomic_load(&login->done);
        yyjson_mut_obj_add_bool(d, reply, "pending", pending);
        if (pending) goto done;
        bool ok = login->ok;
        stop_login(login);
        if (!ok) {
            status = 502;
            goto done;
        }
        if (set_default) {
            cli_options update = *o;
            update.command = "config oauth";
            update.args[0] = sub.backend;
            update.nargs = 1;
            update.set_default = true;
            if (admin_command(&update)) {
                status = 500;
                goto done;
            }
            yyjson_mut_obj_add_bool(d, reply, "settings_updated", true);
        }
    } else if (eq(action, "logout")) {
        stop_login(login);
        if (!access(file, F_OK) && !chacha_logout(&sub, &err)) {
            status = 500;
            goto done;
        }
    } else if (eq(action, "refresh") && !xai) {
        if (!chacha_refresh(&sub, true, &err)) {
            status = 502;
            goto done;
        }
    } else if (!eq(action, "status")) {
        status = 404;
        goto done;
    }
    struct stat st;
    bool exists = !lstat(file, &st);
    if (!exists && errno != ENOENT) {
        status = 500;
        goto done;
    }
    bool mode = !exists || (S_ISREG(st.st_mode) && !(st.st_mode & 077));
    chacha_token_status t = {0};
    bool logged = exists && mode && chacha_status(&sub, &t, &err);
    yyjson_mut_obj_add_bool(d, reply, "logged_in", logged);
    yyjson_mut_obj_add_bool(d, reply, "file_mode_ok", mode);
    yyjson_mut_obj_add_bool(d, reply, "access_token_present", logged);
    yyjson_mut_obj_add_bool(d, reply, "refresh_token_present", t.refreshable);
    yyjson_mut_obj_add_bool(d, reply, "access_token_expired", t.expired);
    if (t.expires_at) {
        time_t at = t.expires_at;
        struct tm utc;
        char stamp[32];
        if (gmtime_r(&at, &utc) && strftime(stamp, sizeof stamp, "%Y-%m-%dT%H:%M:%SZ", &utc))
            yyjson_mut_obj_add_strcpy(d, reply, "expires_at", stamp);
    }
done:
    if (status == 200) {
        *out = yyjson_mut_val_write(reply, 0, NULL);
        if (!*out) status = 500;
    }
    yyjson_mut_doc_free(d);
    free(file);
    return status;
}
