#include <morph.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <limits.h>
#include <time.h>

static int timing(void *data, const chacha_event *ev) {
    struct timespec *start = data, now;
    if (start->tv_sec && (ev->text_len || ev->tool_delta)) {
        clock_gettime(CLOCK_MONOTONIC, &now);
        fprintf(stderr, "first_ms=%.3f\n",
                1000.0 * (now.tv_sec - start->tv_sec) + (now.tv_nsec - start->tv_nsec) / 1e6);
        start->tv_sec = 0;
    }
    return 0;
}

static int positive(const char *s) {
    char *end;
    long n = strtol(s, &end, 10);
    return *end || n < 1 || n > INT_MAX ? -1 : (int)n;
}

int main(int argc, char **argv) {
    const char *mcp = NULL;
    struct timespec start;
    clock_gettime(CLOCK_MONOTONIC, &start);
    morph_config cfg = {.model = {.model = getenv("MORPH_MODEL"),
                                  .api_key = getenv("OPENAI_API_KEY"),
                                  .base_url = getenv("OPENAI_BASE_URL"),
                                  .ca_file = getenv("SSL_CERT_FILE")},
                        .retries = 1,
                        .plan = true};
    if (getenv("MORPH_TIMING")) {
        cfg.stream = timing;
        cfg.data = &start;
    }
    if (argc < 3 || strcmp(argv[1], "run")) goto usage;
    for (int i = 2; i < argc - 1; i++) {
        const char *arg = argv[i];
        if (!strcmp(arg, "--bash"))
            cfg.shell = true;
        else if (!strcmp(arg, "--workers"))
            cfg.workers = true;
        else if (++i >= argc - 1)
            goto usage;
        else if (!strcmp(arg, "--mcp"))
            mcp = argv[i];
        else if (!strcmp(arg, "--model"))
            cfg.model.model = argv[i];
        else if (!strcmp(arg, "--base-url"))
            cfg.model.base_url = argv[i];
        else if (!strcmp(arg, "--dir")) {
            cfg.directory = argv[i];
            cfg.files = true;
        } else if (!strcmp(arg, "--steps"))
            cfg.steps = positive(argv[i]);
        else if (!strcmp(arg, "--timeout-ms"))
            cfg.timeout_ms = positive(argv[i]);
        else if (!strcmp(arg, "--context"))
            cfg.context_tokens = positive(argv[i]);
        else
            goto usage;
    }
    if (!cfg.model.model || cfg.steps < 0 || cfg.timeout_ms < 0 || cfg.context_tokens < 0 ||
        (cfg.shell && !cfg.directory))
        goto usage;
    morph_engine *e = morph_new(&cfg);
    char error[256];
    if (e && mcp && !morph_mcp_load(e, mcp, argv[argc - 1], error, sizeof(error))) {
        fprintf(stderr, "%s\n", error);
        morph_free(e);
        return 1;
    }
    morph_run *r = morph_start(e, argv[argc - 1]);
    if (!r) {
        fprintf(stderr, "cannot start task, check configuration and directory\n");
        morph_free(e);
        return 1;
    }
    morph_status s = morph_execute(r);
    fprintf(s == MORPH_DONE ? stdout : stderr, "%s\n", morph_output(r));
    morph_run_free(r);
    morph_free(e);
    return s == MORPH_DONE ? 0 : 1;
usage:
    fprintf(stderr, "morph run --model NAME [--base-url HTTPS_URL] [--dir WRITABLE_DIR [--bash]] "
                    "[--mcp FILE] [--workers] [--steps N] [--timeout-ms N] [--context TOKENS] TASK\n");
    return 2;
}
