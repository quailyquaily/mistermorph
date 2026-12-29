#include "internal.h"
#include <errno.h>
#include <signal.h>
#include <sys/wait.h>

pid_t start_process(int dir, char **argv, char **env, int input, int output, bool merge_err) {
    pid_t pid = fork();
    if (pid == 0) {
        if (input < 0) input = open("/dev/null", O_RDONLY);
        if (setpgid(0, 0) || (dir >= 0 && fchdir(dir)) || dup2(input, 0) < 0 || dup2(output, 1) < 0 ||
            (merge_err && dup2(output, 2) < 0))
            _exit(126);
        execvpe(argv[0], argv, env);
        _exit(127);
    }
    if (pid > 0) setpgid(pid, pid);
    return pid;
}

int stop_process(pid_t pid, bool reaped, int status) {
    if (pid <= 0) return -1;
    kill(-pid, SIGKILL);
    if (!reaped) {
        kill(pid, SIGKILL);
        while (waitpid(pid, &status, 0) < 0 && errno == EINTR) {
        }
    }
    return status;
}
