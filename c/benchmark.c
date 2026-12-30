#include "cli.h"
#include "src/internal.h"
#include <chacha/subscription.h>

static const struct {
    const char *id, *system, *prompt;
} checks[] = {{"text_reply", "Echo the input verbatim.", "OK"},
              {"json_response", "Wrap the input in a JSON object with a message field.", "Hello"},
              {"tool_calling", "Always call the ping tool exactly once.", "Call the ping tool now."},
              {"evaluate",
               "Return a JSON object. asks is true if action is requested. reply is text or emoji.",
               "Can you check why the build failed and fix it?"},
              {"speed", "Follow the instruction exactly and write nothing else.",
               "Count from 1 to 200. Write one number per line."}};

static int first(void *data, const chacha_event *ev) {
    long *at = data;
    if (!*at && (ev->text_len || ev->tool_delta || ev->reasoning_delta)) *at = now_ms();
    return 0;
}

static bool check_reply(size_t i, chacha_result *result) {
    if (!result || !result->choice_count) return false;
    chacha_choice *c = result->choices;
    if (i == 2) return c->tool_call_count == 1 && c->tool_calls->name && eq(c->tool_calls->name, "ping");
    if (!c->text || !*c->text) return false;
    if (i == 0 || i == 4) return true;
    yyjson_doc *d = yyjson_read(c->text, strlen(c->text), 0);
    V *v = yyjson_doc_get_root(d);
    bool ok = i == 1 ? yyjson_equals_str(yyjson_obj_get(v, "message"), "Hello")
                     : yyjson_get_bool(yyjson_obj_get(v, "asks")) &&
                           yyjson_equals_str(yyjson_obj_get(v, "reply"), "text");
    yyjson_doc_free(d);
    return ok;
}

int benchmark(cli_options *o, yyjson_doc *doc) {
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *profiles = yyjson_mut_obj_add_arr(d, root, "profiles");
    V *llm = yyjson_obj_get(yyjson_doc_get_root(doc), "llm"), *list = yyjson_obj_get(llm, "profiles");
    size_t passed = 0, failed = 0, errors = 0;
    long deadline = o->cfg.timeout_ms ? now_ms() + o->cfg.timeout_ms : 0;
    yyjson_obj_iter it = yyjson_obj_iter_with(list);
    for (size_t j = 0; j <= (o->nargs ? 0 : yyjson_obj_size(list)); j++) {
        const char *name = o->nargs ? o->args[0] : j ? yyjson_get_str(yyjson_obj_iter_next(&it)) : "default";
        if (!j && !o->nargs && yyjson_obj_size(list) && !json_string(llm, "model")) continue;
        cli_options profile = *o;
        profile.profile = name;
        J *p = yyjson_mut_arr_add_obj(d, profiles);
        yyjson_mut_obj_add_str(d, p, "profile", name);
        if (!configure(&profile, doc)) {
            yyjson_mut_obj_add_str(d, p, "error", "invalid profile");
            errors++;
            continue;
        }
        chacha_config cfg = profile.cfg.model;
        yyjson_mut_obj_add_str(d, p, "model", cfg.model);
        yyjson_mut_obj_add_str(d, p, "provider", cfg.provider ?: "openai");
        J *results = yyjson_mut_obj_add_arr(d, p, "benchmarks");
        for (size_t i = 0; i < sizeof(checks) / sizeof(*checks); i++) {
            long start = now_ms(), piece = 0;
            chacha_message msgs[] = {{.role = "system", .content = checks[i].system},
                                     {.role = "user", .content = checks[i].prompt}};
            chacha_tool tool = {.name = "ping",
                                .description = "Ping",
                                .parameters_json = "{\"type\":\"object\",\"properties\":{}}"};
            int max_tokens = 4096;
            chacha_request req = {
                .model = cfg.model,
                .messages = msgs,
                .message_count = 2,
                .tools = i == 2 ? &tool : NULL,
                .tool_count = i == 2,
                .on_stream = i == 4 ? first : NULL,
                .context = &piece,
                .options = {.discard_raw = true, .max_tokens = i == 4 ? &max_tokens : NULL}};
            chacha_error err = {0};
            chacha_result *res = NULL;
            if (deadline && start >= deadline)
                strcpy(err.message, "benchmark timed out");
            else {
                if (deadline && (!cfg.timeout_ms || cfg.timeout_ms > deadline - start))
                    cfg.timeout_ms = deadline - start;
                if (profile.token_file) {
                    chacha_subscription sub = {.backend = eq(cfg.provider, "xai_oauth") ? "xai" : "codex",
                                               .token_file = profile.token_file,
                                               .timeout_ms = cfg.timeout_ms,
                                               .ca_file = cfg.ca_file};
                    res = chacha_subscription_chat(&sub, &req, &err);
                } else {
                    chacha_client *client = chacha_client_new(&cfg, &err);
                    if (client) res = chacha_chat(client, &req, &err);
                    chacha_client_free(client);
                }
            }
            bool ok = check_reply(i, res);
            long ms = now_ms() - start;
            J *row = yyjson_mut_arr_add_obj(d, results);
            yyjson_mut_obj_add_str(d, row, "id", checks[i].id);
            yyjson_mut_obj_add_bool(d, row, "ok", ok);
            yyjson_mut_obj_add_int(d, row, "duration_ms", ms);
            if (!ok)
                yyjson_mut_obj_add_strcpy(d, row, "error", *err.message ? err.message : "unexpected reply");
            if (i == 4 && res) {
                if (piece) yyjson_mut_obj_add_int(d, row, "first_token_ms", piece - start);
                yyjson_mut_obj_add_uint(d, row, "output_tokens", res->usage.completion_tokens);
                if (ms)
                    yyjson_mut_obj_add_real(d, row, "tokens_per_second",
                                            1000.0 * res->usage.completion_tokens / ms);
            }
            if (!o->json) printf("%s  %s  %s  %ldms\n", name, checks[i].id, ok ? "OK" : "FAILED", ms);
            if (ok)
                passed++;
            else
                failed++;
            chacha_result_free(res);
        }
        free(profile.token_file);
    }
    J *summary = yyjson_mut_obj_add_obj(d, root, "summary");
    yyjson_mut_obj_add_uint(d, summary, "profile_count", count(profiles));
    yyjson_mut_obj_add_uint(d, summary, "benchmark_count", passed + failed);
    yyjson_mut_obj_add_uint(d, summary, "passed", passed);
    yyjson_mut_obj_add_uint(d, summary, "failed", failed);
    yyjson_mut_obj_add_uint(d, summary, "profile_errors", errors);
    if (o->json) {
        char *json = yyjson_mut_val_write(root, YYJSON_WRITE_PRETTY, NULL);
        if (json)
            puts(json);
        else
            errors++;
        free(json);
    } else
        printf("Summary\nPassed %zu  Failed %zu  Profile errors %zu\n", passed, failed, errors);
    yyjson_mut_doc_free(d);
    return errors || failed;
}
