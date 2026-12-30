#include <sys/random.h>
#include "internal.h"
#include <signal.h>
#include <sys/wait.h>
#include <errno.h>

char *run_shell(morph_run *r, const char *name, V *args) {
    const char *command = json_string(args, "cmd") ?: json_string(args, "command");
    bool coder = eq(name, "coder");
    const char *backend = json_string(args, "coder") ?: "";
    if (coder) command = json_string(args, "task");
    const char *cwd = json_string(args, "cwd");
    V *timeout = yyjson_obj_get(args, "timeout_seconds");
    uint64_t seconds = yyjson_get_uint(timeout);
    if (!command || !*command || (timeout && (!seconds || seconds > 2147483)) ||
        (yyjson_obj_get(args, "cwd") && !cwd))
        return strdup("invalid cmd, cwd or timeout_seconds");
    const char *kind = coder ? "bash" : name;
    V *settings = r->engine->settings, *config = yyjson_obj_get(yyjson_obj_get(settings, "tools"), kind);
    if (!coder && denied_path(settings, kind, command)) return strdup("command references a denied path");
    bool keep = yyjson_is_true(yyjson_obj_get(args, "keep_running"));
    bool subtask = yyjson_is_true(yyjson_obj_get(args, "run_in_subtask"));
    bool elevated = yyjson_is_true(yyjson_obj_get(args, "elevated"));
    V *elevation = yyjson_obj_get(config, "elevation");
    const char *askpass = json_string(elevation, "askpass");
    if (elevated && (!r->managed || coder || !eq(name, "bash") || !askpass || *askpass != '/' ||
                     yyjson_is_false(yyjson_obj_get(elevation, "enabled"))))
        return strdup("elevation requires Console approval and an absolute askpass path");
    if (keep && (!r->managed || coder || elevated))
        return strdup("keep_running requires a Console shell approval");
    long deadline = seconds ? now_ms() + 1000L * (long)seconds : r->deadline;

    char *bash[] = {"/bin/bash", "-c", (char *)command, NULL};
    char *pwsh[] = {"pwsh", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", (char *)command, NULL};
    char **argv = eq(name, "powershell") ? pwsh : bash;
    char *codex[] = {"codex", "exec", "--", (char *)command, NULL};
    char *claude[] = {"claude", "-p", "--", (char *)command, NULL};
    char *agy[] = {"agy", "-p", (char *)command, NULL};
    if (coder) {
        if (*command == '-') return strdup("invalid coder task");
        if (eq(backend, "codex"))
            argv = codex;
        else if (eq(backend, "claude"))
            argv = claude;
        else if (eq(backend, "agy"))
            argv = agy;
        else if (!eq(backend, "copilot") && !eq(backend, "grok"))
            return strdup("invalid coder");
    }
    int dir = r->dir;
    if (cwd && *cwd && !eq(cwd, ".")) dir = workspace_open(dir, cwd, O_RDONLY | O_DIRECTORY);
    if (dir < 0) return strdup("invalid cwd");
    if (coder && (eq(backend, "copilot") || eq(backend, "grok"))) {
        char *result = acp_coder(r, backend, command, dir);
        if (dir != r->dir) close(dir);
        char *out = subtask_result(NULL, NULL, result, result != NULL);
        free(result);
        return out;
    }
    int p[2];
    if (pipe2(p, O_CLOEXEC)) {
        if (dir != r->dir) close(dir);
        return NULL;
    }
    char *env[72] = {"PATH=/usr/bin:/bin", "LANG=C.UTF-8"};
    size_t used_env = 2;
    bool ok_env = true;
    if (coder && getenv("HOME")) {
        if (asprintf(&env[used_env], "HOME=%s", getenv("HOME")) < 0)
            ok_env = false;
        else
            used_env++;
    }
    V *list = yyjson_obj_get(config, "injected_env_vars"), *item;
    size_t idx, n;
    yyjson_arr_foreach(list, idx, n, item) {
        const char *key = yyjson_is_str(item) ? yyjson_get_str(item) : json_string(item, "name");
        if (!key || !*key ||
            strspn(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz_0123456789") != strlen(key) ||
            used_env >= 68 || eq(key, "SUDO_ASKPASS") || eq(key, "MISTERMORPH_ELEVATE_COMMAND")) {
            ok_env = false;
            break;
        }
        const char *val = yyjson_is_str(item) ? getenv(key) : json_string(item, "value");
        if (!val) continue;
        if (asprintf(&env[used_env], "%s=%s", key, val) < 0) {
            ok_env = false;
            break;
        }
        used_env++;
    }
    char *sudo[] = {"/usr/bin/sudo", "-k", "-A", "--", "/bin/bash", "-c", (char *)command, NULL};
    if (elevated && ok_env) {
        argv = sudo;
        if (asprintf(&env[used_env], "SUDO_ASKPASS=%s", askpass) < 0)
            ok_env = false;
        else
            used_env++;
        if (ok_env) {
            if (asprintf(&env[used_env], "MISTERMORPH_ELEVATE_COMMAND=%s", command) < 0)
                ok_env = false;
            else
                used_env++;
        }
    }
    pid_t pid = ok_env ? start_process(dir, argv, env, -1, p[1], true) : -1;
    for (size_t i = 2; i < used_env; i++) free(env[i]);
    if (dir != r->dir) close(dir);
    close(p[1]);
    if (pid < 0) {
        close(p[0]);
        return NULL;
    }
    size_t budget = yyjson_get_uint(yyjson_obj_get(config, "max_output_bytes"));
    if (!budget || budget > 1024 * 1024) budget = coder ? 65536 : 30000;
    char *out = calloc(budget + 256, 1);
    size_t saved = 0, received = 0, published = 0;
    long last = now_ms();
    int spill = -1;
    char path[64] = "";
    size_t used = 0;
    int status = 0;
    bool reaped = false, truncated = false;
    struct pollfd fds[] = {{p[0], POLLIN, 0}, {r->wake[0], POLLIN, 0}};
    while (out && morph_remaining_ms(r) && now_ms() < deadline) {
        if (!reaped) reaped = waitpid(pid, &status, WNOHANG) == pid;
        if (reaped && fds[0].fd < 0) break;
        int rc = poll(fds, 2, reaped ? 0 : 25);
        if (rc < 0 && errno == EINTR) continue;
        if (rc < 0 || fds[1].revents || (reaped && rc == 0)) break;
        if (fds[0].revents) {
            char buf[4096];
            ssize_t n = read(p[0], buf, sizeof(buf));
            if (n <= 0)
                fds[0].fd = -1;
            else {
                size_t take = (size_t)n < budget - used ? (size_t)n : budget - used;
                if (take < (size_t)n && !truncated) {
                    truncated = true;
                    uint64_t nonce;
                    if (!coder && getrandom(&nonce, sizeof nonce, 0) == sizeof nonce) {
                        snprintf(path, sizeof path, "shell-output-%016llx.log", (unsigned long long)nonce);
                        spill = workspace_open(r->dir, path, O_WRONLY | O_CREAT | O_EXCL);
                        if (spill >= 0 && write(spill, out, used) != (ssize_t)used) {
                            close(spill);
                            spill = -1;
                        }
                        saved = used;
                    }
                }
                if (spill >= 0 && saved < 8388608) {
                    size_t bytes = (size_t)n < 8388608 - saved ? (size_t)n : 8388608 - saved;
                    if (write(spill, buf, bytes) != (ssize_t)bytes) {
                        close(spill);
                        spill = -1;
                    } else
                        saved += bytes;
                }

                memcpy(out + used, buf, take);
                used += take;
                received += n;
                if (r->shell_observer && (received - published >= 256 || now_ms() - last >= 2000)) {
                    // Shell output may contain credentials. Publish progress without the raw bytes.
                    char progress[96];
                    snprintf(progress, sizeof progress, "Shell running (%zu bytes)", received);
                    preview_text(r->shell_observer, NULL, 0);
                    preview_text(r->shell_observer, progress, strlen(progress));
                    last = now_ms();
                    published = received;
                }
            }
        }
    }
    if (spill >= 0) close(spill);
    if (!keep || !reaped || !WIFEXITED(status) || WEXITSTATUS(status))
        status = stop_process(pid, reaped, status);
    close(p[0]);
    if (coder) {
        bool ok = WIFEXITED(status) && WEXITSTATUS(status) == 0 && !truncated;
        char *result = subtask_result(NULL, NULL, out && *out ? out : ok ? "" : "coder failed", ok);
        free(out);
        return result;
    }
    if (out) {
        snprintf(out + used, 256, "%s%s\nexit=%d", truncated ? "\n[truncated] " : "", spill >= 0 ? path : "",
                 WIFEXITED(status) ? WEXITSTATUS(status) : 128 + WTERMSIG(status));
        if (subtask) {
            char *result = subtask_result(r->task_id, NULL, out, WIFEXITED(status) && !WEXITSTATUS(status));
            free(out);
            return result;
        }
    }
    return out;
}
