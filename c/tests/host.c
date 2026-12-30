#include <morph_runtime.h>
#include <assert.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static atomic_int calls, active, overlap;
static char *approval, *checkpoint;
static atomic_int usage_count;
static morph_run *current;
static const char *task;

static char *probe(morph_run *r, const char *args, void *data) {
    ++calls;
    if (++active == 2) overlap = 1;
    if (!strcmp(task, "parallel"))
        for (int i = 0; i < 500 && !overlap; i++) usleep(1000);
    if (!strcmp(task, "tool-steer")) assert(morph_steer(r, "from tool"));
    if (strstr(args, "slow")) usleep(100000);
    --active;
    return strdup(args);
}

static char *rewrite(void *data, const char *name, const char *args) {
    return strdup(strstr(args, "before") ? "{\"value\":\"updated\"}" : args);
}

static morph_decision guard(void *data, const char *name, const char *args) {
    if (!strcmp(task, "child-approval") && !strcmp(name, "tool_search")) return MORPH_ASK;
    if (strstr(args, "updated")) return MORPH_ASK;
    return strstr(args, "denied") ? MORPH_DENY : MORPH_ALLOW;
}

static bool claim(void *data, const char *pending) {
    if (!approval || strcmp(approval, pending)) return false;
    free(approval);
    approval = NULL;
    return true;
}

static void save(void *data, const char *s) {
    if (strstr(s, "id0_0") && (!checkpoint || !strcmp(task, "bad-summary"))) {
        free(checkpoint);
        checkpoint = strdup(s);
    }
}

static void usage(void *data, const char *model, const chacha_usage *u) {
    morph_cost cost;
    assert(morph_estimate("openai", model, u, &cost));
    assert(cost.input > 0 && cost.cached > 0 && cost.output > 0);
    if (u->prompt_tokens == 10 && u->completion_tokens == 5 && u->cached_tokens == 3) ++usage_count;
}

static char *redact(void *data, const char *name, const char *value) {
    return strdup(strstr(value, "sensitive") ? "[redacted]" : value);
}

static int stream(void *data, const chacha_event *event) {
    if (!strcmp(task, "cancel")) return 1;
    if (!strcmp(task, "steer") && event->text && strstr(event->text, "initial"))
        assert(morph_steer(current, "another turn"));
    return 0;
}

static void *cancel_run(void *ptr) {
    usleep(150000);
    morph_cancel(ptr);
    return NULL;
}

static void *run_second(void *ptr) {
    if (morph_execute(ptr) != MORPH_DONE) {
        fprintf(stderr, "second: %s\n", morph_output(ptr));
        abort();
    }
    assert(!strcmp(morph_output(ptr), "ok"));
    return NULL;
}

static bool load_history(void *data, const char *topic, char **out) {
    assert(!strcmp(topic, "store"));
    char *saved = *(char **)data;
    *out = saved ? strdup(saved) : NULL;
    return true;
}

static char *stored_topics(void *data) { return strdup(*(char **)data ? "[\"store\"]" : "[]"); }

static bool save_history(void *data, const char *topic, const char *json) {
    char **saved = data;
    free(*saved);
    *saved = strdup(json);
    return *saved != NULL;
}

int main(int argc, char **argv) {
    task = argv[1];
    morph_config cfg = {.model = {.model = "demo",
                                  .base_url = getenv("OPENAI_BASE_URL"),
                                  .ca_file = getenv("SSL_CERT_FILE"),
                                  .api_key = "fixture"},
                        .timeout_ms = 4000,
                        .steps = 6,
                        .workers = true,
                        .rewrite = rewrite,
                        .guard = guard,
                        .claim = claim,
                        .stream = stream,
                        .directory = ".",
                        .shell = true};
    if (!strcmp(task, "fallback")) {
        cfg.fallback = cfg.model;
        cfg.fallback.model = "second";
    }
    double temperature = 0.4;
    if (!strcmp(task, "heal")) cfg.temperature = &temperature;
    if (!strcmp(task, "timeout-shell")) cfg.timeout_ms = 350;
    if (!strcmp(task, "parts")) {
        cfg.model.model = "gpt-6.3-astra";
        cfg.cache_key = "fixture-session";
        cfg.usage = usage;
    }
    if (!strcmp(task, "checkpoint") || !strcmp(task, "bad-summary")) cfg.checkpoint = save;
    if (!strcmp(task, "bad-summary")) {
        cfg.context_tokens = 50;
        cfg.files = true;
    }
    const char *roots[] = {"skills", "other"};
    if (!strcmp(task, "restore $label")) {
        cfg.skill_roots = roots;
        cfg.skill_root_count = 2;
        cfg.identity = "name: Iris";
        cfg.soul = "Speak softly";
    }
    cfg.redact = redact;
    morph_engine *e = morph_new(&cfg);
    assert(e && morph_register(e, (morph_tool){.definition = {.name = "probe",
                                                              .description = "echo",
                                                              .parameters_json = "{\"type\":\"object\"}"},
                                               .execute = probe,
                                               .parallel = true}));
    if (!strcmp(task, "store")) {
        char *history = NULL;
        morph_store store = {
            .data = &history, .load = load_history, .save = save_history, .topics = stored_topics};
        for (int i = 0; i < 2; i++) {
            morph_runtime *rt = morph_runtime_new(e, &store, 1);
            if (i) {
                char *topics = morph_page_json(rt, true, NULL, NULL, 10, NULL);
                char *tasks = morph_page_json(rt, false, "store", NULL, 10, NULL);
                assert(topics && strstr(topics, "store") && tasks && strstr(tasks, "earlier") &&
                       strstr(tasks, "archived"));
                free(topics);
                free(tasks);
            }
            char *id = morph_submit(rt, "store", i ? "later" : "earlier", 0);
            char *result = morph_task_json(rt, id, true);
            assert(result && strstr(result, "\"status\":\"done\""));
            free(result);
            free(id);
            morph_runtime_free(rt);
        }
        assert(history && !strstr(history, "\"system\""));
        free(history);
        morph_free(e);
        return 0;
    }
    bool mcp = !strcmp(task, "mcp-cancel");
    char error[256];
    if (mcp) {
        assert(!morph_mcp_load(e, "broken.json", task, error, sizeof(error)));
        assert(!morph_register(e, (morph_tool){.definition.name = "probe", .execute = probe}));
        assert(morph_mcp_load(e, "mcp.json", task, error, sizeof(error)));
    }
    current = morph_start(e, task);
    assert(current);
    if (!strcmp(task, "restore $label")) {
        char *snapshot = morph_snapshot(current);
        assert(snapshot && !strstr(snapshot, "private body"));
        morph_run_free(current);
        current = morph_restore(e, snapshot);
        free(snapshot);
        assert(current);
    }
    if (!strcmp(task, "parts")) {
        assert(morph_append(current,
                            &(chacha_message){.content = "first", .image_url = "https://example.invalid/a"}));
        assert(morph_append(
            current, &(chacha_message){.content = "second", .image_url = "https://example.invalid/b"}));
        assert(morph_append(current, &(chacha_message){.content = "cached", .cache_breakpoint = true}));
    }
    bool paired = !strcmp(task, "isolation");
    bool stop = mcp || paired || !strcmp(task, "stop-shell");
    pthread_t cancel, second;
    morph_run *other = NULL;
    if (paired) {
        other = morph_start(e, "second");
        assert(!pthread_create(&second, NULL, run_second, other));
    }
    if (stop) assert(!pthread_create(&cancel, NULL, cancel_run, current));
    morph_status s = morph_execute(current);
    if (stop) pthread_join(cancel, NULL);
    if (paired) {
        pthread_join(second, NULL);
        morph_run_free(other);
    }
    if (!strcmp(task, "approval") || !strcmp(task, "reject")) {
        assert(s == MORPH_PENDING && calls == 1);
        approval = morph_pending(current);
        assert(strstr(approval, "updated"));
        char *snapshot = morph_snapshot(current);
        morph_run_free(current);
        morph_run *cancelled = morph_restore(e, snapshot);
        morph_cancel(cancelled);
        assert(morph_resume(cancelled, true) == MORPH_CANCELLED && approval);
        morph_run_free(cancelled);
        char *change = strstr(snapshot, "updated");
        assert(change);
        *change = 'X';
        morph_run *altered = morph_restore(e, snapshot);
        assert(morph_resume(altered, true) == MORPH_ERROR && approval);
        morph_run_free(altered);
        *change = 'u';
        current = morph_restore(e, snapshot);
        assert(current && morph_execute(current) == MORPH_PENDING);
        bool allow = !strcmp(task, "approval");
        s = morph_resume(current, allow);
        morph_run *again = morph_restore(e, snapshot);
        assert(morph_resume(again, true) == MORPH_ERROR);
        assert(calls == (allow ? 6 : 5));
        morph_run_free(again);
        free(snapshot);
    }
    if (!strcmp(task, "bad-summary")) {
        assert(s == MORPH_ERROR && checkpoint && strstr(checkpoint, "id0_0") && strstr(checkpoint, "id1_0"));
        free(checkpoint);
        morph_run_free(current);
        morph_free(e);
        return 0;
    }
    if (!strcmp(task, "checkpoint")) {
        assert(s == MORPH_DONE && calls == 1 && checkpoint);
        morph_run_free(current);
        current = morph_restore(e, checkpoint);
        assert(current);
        s = morph_execute(current);
        assert(calls == 1);
        free(checkpoint);
    }
    if (!strcmp(task, "parts")) assert(usage_count == 1 && morph_tokens(current) == 15);
    if (!strcmp(task, "parallel")) assert(calls == 2 && overlap);
    if (stop || !strcmp(task, "cancel") || !strcmp(task, "timeout-shell"))
        assert(s == MORPH_CANCELLED && !calls);
    else if (!strcmp(task, "truncated") || !strcmp(task, "duplicate-id"))
        assert(s == MORPH_ERROR && calls == 0);
    else if (s != MORPH_DONE || strcmp(morph_output(current), "ok")) {
        fprintf(stderr, "status=%d, %s\n", s, morph_output(current));
        return 1;
    }
    morph_run_free(current);
    morph_free(e);
    return 0;
}
