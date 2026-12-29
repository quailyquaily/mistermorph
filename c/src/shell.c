#include "internal.h"
#include <signal.h>
#include <sys/wait.h>
#include <errno.h>

char *run_shell(morph_run *r, const char *command) {
    int p[2];
    if (pipe2(p, O_CLOEXEC)) return NULL;
    char *argv[] = {"/bin/bash", "-c", (char *)command, NULL};
    char *env[] = {"PATH=/usr/bin:/bin", "LANG=C.UTF-8", NULL};
    pid_t pid = start_process(r->engine->dir, argv, env, -1, p[1], true);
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
    while (out && morph_remaining_ms(r)) {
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
    if (out)
        snprintf(out + used, 64, "%s\nexit=%d", truncated ? "\n[truncated]" : "",
                 WIFEXITED(status) ? WEXITSTATUS(status) : 128 + WTERMSIG(status));
    return out;
}
