#include "state.h"
#include "../cli.h"

static char *loop_results(V *steps) {
    morph_run r = {.doc = yyjson_mut_doc_new(NULL)};
    r.state = yyjson_mut_obj(r.doc);
    J *results = yyjson_mut_arr(r.doc);
    size_t i, n;
    V *step;
    yyjson_arr_foreach(steps, i, n, step) {
        const char *name = json_string(step, "tool"), *args = json_string(step, "args");
        unsigned blocked = loop_blocked(&r, name, args);
        if (!blocked) loop_observe(&r, name, args, json_string(step, "output"));
        yyjson_mut_arr_add_uint(r.doc, results, blocked);
    }
    char *out = yyjson_mut_val_write(results, 0, NULL);
    yyjson_mut_doc_free(r.doc);
    return out;
}

static char *replay(V *events) {
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *messages = yyjson_mut_arr(d);
    strmap seen = {0};
    bool ok = true;
    for (size_t i = yyjson_arr_size(events); ok && i > 0; i--) {
        V *event = yyjson_arr_get(events, i - 1);
        if (yyjson_equals_str(yyjson_obj_get(event, "domain"), "task"))
            ok = replay_event(d, messages, &seen, yyjson_obj_get(event, "payload"));
    }
    char *out = ok ? yyjson_mut_val_write(messages, 0, NULL) : NULL;
    free(seen.entries);
    yyjson_mut_doc_free(d);
    return out;
}

// Exercise the production codecs and rules without opening a store.
int main(int argc, char **argv) {
    if (argc >= 2 && eq(argv[1], "cli")) {
        cli_options opts = {0};
        int rc = parse_cli(&opts, argc - 1, argv + 1);
        if (rc == CLI_NATIVE) {
            if (eq(opts.command, "run")) {
                const char *fixture = "{\"task\":\"configured task\"}";
                yyjson_doc *doc = yyjson_read(fixture, strlen(fixture), 0);
                if (!opts.cfg.model.model) opts.cfg.model.model = "test";
                rc = !configure(&opts, doc);
                if (!rc) fputs(opts.task, stdout);
                yyjson_doc_free(doc);
            } else {
                printf("%s|%s|%s", opts.command, opts.cfg.model.model ?: "", opts.config ?: "");
                rc = 0;
            }
        }
        free(opts.task);
        free(opts.skills);
        free(opts.skip);
        free(opts.log.redact);
        free(opts.roots);
        return rc;
    }
    if (argc != 2) return 2;
    const char *mode = argv[1];
    static char input[1024 * 1024];
    size_t n = fread(input, 1, sizeof(input), stdin);
    if (n == sizeof(input) || ferror(stdin)) return 2;
    yyjson_doc *doc = NULL;
    char *out = NULL;
    if (eq(mode, "deflate"))
        out = raw_deflate(input, &n);
    else if (eq(mode, "inflate"))
        out = raw_inflate(input, n);
    else {
        doc = yyjson_read(input, n, 0);
        V *v = yyjson_doc_get_root(doc);
        if (!v) return 2;
        if (eq(mode, "schedule")) {
            size_t i, len;
            V *row;
            yyjson_arr_foreach(v, i, len, row) {
                time_t value = yyjson_get_sint(yyjson_arr_get(row, 1));
                putchar(schedule_due(yyjson_get_str(yyjson_arr_get(row, 2)) ?: "",
                                     yyjson_get_str(yyjson_arr_get(row, 0)),
                                     yyjson_get_str(yyjson_arr_get(row, 3)) ?: "UTC", value)
                            ? '1'
                            : '0');
            }
            yyjson_doc_free(doc);
            return 0;
        }
        if (eq(mode, "replay")) out = replay(v);
        if (eq(mode, "loop")) out = loop_results(v);
        if (eq(mode, "index"))
            out = index_text(json_string(v, "domain"), json_string(v, "type"), yyjson_obj_get(v, "payload"));
        if (eq(mode, "memory"))
            out = strdup(memory_rule(v, json_string(v, "audience"),
                                     yyjson_get_bool(yyjson_obj_get(v, "speaker_owner")))
                             ?: "-");
        yyjson_doc_free(doc);
    }
    if (!out) return 1;
    if (!eq(mode, "deflate")) n = strlen(out);
    bool ok = fwrite(out, 1, n, stdout) == n;
    free(out);
    return !ok;
}
