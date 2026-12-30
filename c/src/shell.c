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
    if (yyjson_is_true(yyjson_obj_get(args, "elevated")) ||
        yyjson_is_true(yyjson_obj_get(args, "keep_running")) ||
        yyjson_is_true(yyjson_obj_get(args, "run_in_subtask")))
        return strdup("elevated, background or subtask execution is unavailable");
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
    int dir = r->engine->dir;
    if (cwd && *cwd && !eq(cwd, ".")) dir = workspace_open(dir, cwd, O_RDONLY | O_DIRECTORY);
    if (dir < 0) return strdup("invalid cwd");
    if (coder && (eq(backend, "copilot") || eq(backend, "grok"))) {
        char *result = acp_coder(r, backend, command, dir);
        if (dir != r->engine->dir) close(dir);
        char *out = subtask_result(NULL, NULL, result, result != NULL);
        free(result);
        return out;
    }
    int p[2];
    if (pipe2(p, O_CLOEXEC)) {
        if (dir != r->engine->dir) close(dir);
        return NULL;
    }
    char *home = NULL;
    if (coder && getenv("HOME") && asprintf(&home, "HOME=%s", getenv("HOME")) < 0) home = NULL;
    char *env[] = {"PATH=/usr/bin:/bin", "LANG=C.UTF-8", home, NULL};
    pid_t pid = start_process(dir, argv, env, -1, p[1], true);
    free(home);
    if (dir != r->engine->dir) close(dir);
    close(p[1]);
    if (pid < 0) {
        close(p[0]);
        return NULL;
    }
    char *out = calloc(65536 + 64, 1);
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
                size_t take = (size_t)n < 65536 - used ? (size_t)n : 65536 - used;
                if (take < (size_t)n) truncated = true;
                memcpy(out + used, buf, take);
                used += take;
            }
        }
    }
    status = stop_process(pid, reaped, status);
    close(p[0]);
    if (coder) {
        bool ok = WIFEXITED(status) && WEXITSTATUS(status) == 0 && !truncated;
        char *result = subtask_result(NULL, NULL, out && *out ? out : ok ? "" : "coder failed", ok);
        free(out);
        return result;
    }
    if (out)
        snprintf(out + used, 64, "%s\nexit=%d", truncated ? "\n[truncated]" : "",
                 WIFEXITED(status) ? WEXITSTATUS(status) : 128 + WTERMSIG(status));
    return out;
}
