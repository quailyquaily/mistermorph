#include "tui.h"
#include <locale.h>
#include <strings.h>
#include "src/transport.h"
#include <fcntl.h>
#ifdef MORPH_SQLITE
#include "morph_sqlite.h"
#include <sys/stat.h>
#endif
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <limits.h>
#include <time.h>
#include <signal.h>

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

static morph_decision approval(void *data, const char *name, const char *args) {
    (void)data;
    if (eq(name, "job_manage")) {
        yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
        bool read = yyjson_equals_str(yyjson_obj_get(yyjson_doc_get_root(doc), "action"), "get");
        yyjson_doc_free(doc);
        return read ? MORPH_ALLOW : MORPH_ASK;
    }
    if (eq(name, "url_fetch")) {
        yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
        V *root = yyjson_doc_get_root(doc);
        const char *method = json_string(root, "method");
        bool read = !yyjson_obj_get(root, "method") ||
                    (method && (!strcasecmp(method, "GET") || !strcasecmp(method, "HEAD")));
        if (yyjson_obj_get(root, "download_path") || yyjson_obj_get(root, "auth_profile")) read = false;
        yyjson_doc_free(doc);
        return read ? MORPH_ALLOW : MORPH_ASK;
    }
    return eq(name, "workspace_use") || eq(name, "ask_user") || eq(name, "work_thread") ||
                   eq(name, "config_set") || eq(name, "write_file") || eq(name, "edit_file") ||
                   eq(name, "bash") || eq(name, "powershell") || eq(name, "contacts_send") ||
                   eq(name, "agent_send") || eq(name, "skill_install") || eq(name, "coder") ||
                   eq(name, "image_generate") || eq(name, "image_edit") || eq(name, "memory_save") ||
                   eq(name, "memory_forget") || !strncmp(name, "mcp_", 4)
               ? MORPH_ASK
               : MORPH_ALLOW;
}

static char *list_profiles(morph_run *r, const char *args, void *data) {
    (void)args;
    cli_options *o = data;
    V *llm = yyjson_obj_get(o->settings, "llm"), *profiles = yyjson_obj_get(llm, "profiles"), *k, *p;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *rows = yyjson_mut_obj_add_arr(d, root, "profiles");
    const char *selected = r->profile_name ?: o->profile ?: "default";
    size_t i, n;
    if (!yyjson_obj_get(profiles, "default") && (json_string(llm, "model") || eq(selected, "default"))) {
        J *row = yyjson_mut_arr_add_obj(d, rows);
        yyjson_mut_obj_add_str(d, row, "name", "default");
        yyjson_mut_obj_add_str(
            d, row, "model", eq(selected, "default") ? o->cfg.model.model ?: "" : json_string(llm, "model"));
        yyjson_mut_obj_add_str(d, row, "description", json_string(llm, "description") ?: "");
        if (eq(selected, "default")) yyjson_mut_obj_add_bool(d, row, "current", true);
    }
    yyjson_obj_foreach(profiles, i, n, k, p) {
        const char *name = yyjson_get_str(k);
        J *row = yyjson_mut_arr_add_obj(d, rows);
        yyjson_mut_obj_add_str(d, row, "name", name);
        yyjson_mut_obj_add_str(d, row, "model", json_string(p, "model") ?: "");
        yyjson_mut_obj_add_str(d, row, "description", json_string(p, "description") ?: "");
        if (eq(selected, name)) yyjson_mut_obj_add_bool(d, row, "current", true);
    }
    char *out = yyjson_mut_val_write(root, 0, NULL);
    yyjson_mut_doc_free(d);
    return out;
}

static volatile sig_atomic_t interrupted;
static void interrupt_chat(int sig) {
    (void)sig;
    interrupted = 1;
}

typedef struct {
    FILE *terminal, *prompt, *request;
} observer;

static void pause_run(void *data, morph_run *run, uint64_t step) {
    if (!interrupted) return;
    interrupted = 0;
    observer *obs = data;
    fprintf(stderr,
            "\n[interactive] paused at step=%llu. Enter context, then a blank line, /continue or /abort.\n",
            (unsigned long long)step);
    char *line = NULL, *input = NULL;
    size_t capacity = 0, len = 0;
    for (;;) {
        ssize_t n = getline(&line, &capacity, obs->terminal);
        if (n < 0 || eq(line, "/abort\n")) {
            morph_cancel(run);
            break;
        }
        if (eq(line, "/continue\n")) break;
        if (eq(line, "\n")) {
            if (input && !morph_steer(run, input)) morph_cancel(run);
            break;
        }
        if (!append_text(&input, &len, line, n)) {
            morph_cancel(run);
            break;
        }
    }
    free(input);
    free(line);
}

static FILE *dump_file(const char *name) {
    char path[128], stamp[32];
    time_t now = time(NULL);
    struct tm tm;
    if (!ensure_directory("dump") || !localtime_r(&now, &tm) ||
        !strftime(stamp, sizeof(stamp), "%Y%m%d_%H%M", &tm))
        return NULL;
    snprintf(path, sizeof(path), "dump/%s_%s_%ld.md", name, stamp, (long)getpid());
    int fd = open(path, O_CREAT | O_EXCL | O_CLOEXEC | O_WRONLY, 0600);
    if (fd < 0) return NULL;
    FILE *f = fdopen(fd, "w");
    if (!f)
        close(fd);
    else
        fprintf(stderr, "Inspect %s: %s\n", name, path);
    return f;
}

static void inspect(void *data, const chacha_request *request, bool summary) {
    observer *obs = data;
    FILE *files[] = {obs->prompt, obs->request};
    for (int k = 0; k < 2; k++) {
        FILE *out = files[k];
        if (!out) continue;
        flockfile(out);
        fprintf(out, "## %s (%s)\n\n", summary ? "Summary" : "Chat", request->model ?: "");
        for (size_t i = 0; i < request->message_count; i++) {
            const chacha_message *m = &request->messages[i];
            if (!k && !eq(m->role, "system")) continue;
            fprintf(out, "### %s\n\n%s\n\n", m->role, m->content ?: "");
            if (k)
                for (size_t j = 0; j < m->tool_call_count; j++)
                    fprintf(out, "Tool call %s\n\n", m->tool_calls[j].name);
        }
        if (k)
            for (size_t i = 0; i < request->tool_count; i++) {
                const chacha_tool *t = &request->tools[i];
                fprintf(out, "### Tool %s\n\n%s\n\n%s\n\n", t->name, t->description ?: "",
                        t->parameters_json ?: "");
            }
        fflush(out);
        funlockfile(out);
    }
}

static int chat(morph_runtime *rt, cli_options *opts) {
    const char *remote = opts->remote;
    const char *topic = opts->topic;
    char *created = NULL;

    bool interactive = isatty(STDIN_FILENO) && isatty(STDOUT_FILENO);
    if (remote && !remote_valid(remote)) return 1;
    if (interactive && remote) {
        fputs("Connecting to endpoint…\n", stdout);
        fflush(stdout);
    }
    paired *session = NULL;
    const char *code = getenv("MISTER_MORPH_CONNECT_CODE");
    if (remote && code && !(session = connect_endpoint(remote, code))) {
        CLI_LOG(opts, MORPH_ERR, "pairing_failed",
                .error = "encrypted endpoint unavailable or authentication failed");
        return 1;
    }
    struct sigaction action = {.sa_handler = interrupt_chat};
    sigaction(SIGINT, &action, NULL);
    char *line = NULL;
    size_t cap = 0;
    int status = 0;
    chat_ui ui = {.model = remote ? "remote" : opts->cfg.acp_config ? "ACP" : opts->cfg.model.model};
    if (interactive) {
        printf("\033[1;36mMorph\033[0m  ·  %.*s  ·  /help  ·  /exit to quit\n\n",
               (int)strcspn(ui.model, "\r\n\033"), ui.model);
        opts->log.tui = true;
    }
    for (;;) {
        if (interactive) {
            free(line);
            line = tui_input(&ui, topic);
            if (!line) break;
            bool fresh = eq(line, "/new") || eq(line, "/topic new");
            if (eq(line, "/topic delete") || !strncmp(line, "/topic delete ", 14)) {
                if (!topic) {
                    puts("Send a message first to create a topic.");
                    continue;
                }
                if (remote) {
                    puts("Delete topics on the endpoint.");
                    continue;
                }
                if (strncmp(line, "/topic delete confirm ", 22) || !eq(line + 22, topic)) {
                    printf("To delete this topic, enter /topic delete confirm %.*s\n",
                           (int)strcspn(topic, "\r\n\033"), topic);
                    continue;
                }
                char *reply = NULL;
                int status = morph_change_topic(rt, topic, NULL, &reply);
                free(reply);
                if (status != 204) {
                    puts("Could not delete topic.");
                    continue;
                }
                fresh = true;
            }
            if (!fresh && (eq(line, "/topics") || !strncmp(line, "/topic ", 7))) {
                const char *selected = eq(line, "/topics") ? NULL : line + 7;
                if (selected && !strncmp(selected, "switch ", 7)) selected += 7;
                if (selected && eq(selected, "history")) {
                    if (!topic) {
                        puts("Send a message first to create a topic.");
                        continue;
                    }
                    selected = topic;
                }
                char *next = tui_topics(&ui, rt, session, remote, topic, selected);
                if (next) {
                    free(created);
                    topic = created = next;
                }
                continue;
            }
            if (fresh) {
                ui.context[0] = 0;
                free(created);
                topic = created = NULL;
                puts("New topic");
                continue;
            }
        } else {
            if (getline(&line, &cap, stdin) < 0) break;
            line[strcspn(line, "\r\n")] = 0;
            if (eq(line, "/exit")) break;
        }
        if (!*line) continue;
        interrupted = 0;
        char *id = remote ? NULL : morph_submit(rt, topic, line, 0);
        yyjson_doc *d = NULL;
        V *root = NULL;
        while (remote || id) {
            if (remote) {
                d = remote_task(session, remote, id, topic, id ? NULL : line, id && interrupted);
                root = yyjson_doc_get_root(d);
                if (interrupted) break;
                const char *key = json_string(root, "id");
                if (!id && key) id = strdup(key);
                if (!id) break;
            } else {
                if (interrupted) morph_task_stop(rt, id);
                char *json = morph_task_json(rt, id, false);
                d = json ? yyjson_read(json, strlen(json), 0) : NULL;
                free(json);
                root = yyjson_doc_get_root(d);
            }
            const char *returned = json_string(root, "topic_id");
            if (!topic && returned) topic = created = strdup(returned);
            if (interactive) tui_context(&ui, root);
            const char *state = json_string(root, "status");
            if (!state || (!eq(state, "queued") && !eq(state, "running"))) break;
            if (interactive && !interrupted) {
                char *text = tui_progress(&ui, &opts->log, root);
                if (ui.stop) interrupted = 1;
                if (text) {
                    bool accepted;
                    if (remote) {
                        yyjson_doc *reply = remote_task(session, remote, id, NULL, text, false);
                        accepted = yyjson_equals_str(yyjson_obj_get(yyjson_doc_get_root(reply), "status"),
                                                     "accepted");
                        yyjson_doc_free(reply);
                    } else
                        accepted = morph_task_steer(rt, id, text);
                    tui_steered(&ui, text, accepted);
                    free(text);
                }
            }
            yyjson_doc_free(d);
            if (!interrupted)
                usleep(remote ? 100000 : 25000);
            else
                usleep(10000);
        }
        free(id);
        const char *output = json_string(yyjson_obj_get(yyjson_obj_get(root, "result"), "final"), "output");
        if (output) {
            if (interactive)
                tui_answer(&ui, output, false);
            else {
                puts(output);
                fflush(stdout);
            }
        } else {
            const char *failure = json_string(root, "error");
            if (interactive)
                tui_answer(&ui, interrupted ? "Stopped" : failure ?: "Conversation failed", true);
            CLI_LOG(opts, MORPH_ERR, "chat_failed",
                    .error = !remote && failure ? failure : "conversation failed or cancelled");
            if (!interactive) status = 1;
        }
        yyjson_doc_free(d);
    }
    for (size_t i = 0; i < ui.history_count; i++) free(ui.history[i]);
    free(ui.draft);
    if (session) pair_close(session);
    free(created);
    free(line);
    return status;
}

#ifdef MORPH_SERVICES
#include <sys/socket.h>

static bool service_path(char path[4096]) {
    ssize_t n = readlink("/proc/self/exe", path, 4096 - sizeof("/morph-services"));
    if (n <= 0 || (size_t)n >= 4096 - sizeof("/morph-services")) return false;
    path[n] = 0;
    char *slash = strrchr(path, '/');
    if (!slash) return false;
    strcpy(slash, "/morph-services");
    return true;
}

typedef struct {
    cli_options *opts;
    char *name;
} channel_route;

static char *channel_send(morph_run *r, const char *args, void *data) {
    channel_route *route = data;
    cli_options *o = route->opts;
    char path[4096], dir[64];
    if (!service_path(path)) return NULL;
    char *argv[] = {path,
                    "channel-tool",
                    route->name,
                    "--state-dir",
                    (char *)o->state_dir,
                    o->config ? "--config" : NULL,
                    (char *)o->config,
                    NULL};
    snprintf(dir, sizeof dir, "/proc/self/fd/%d", r->dir);
    char *workspace = realpath(dir, NULL);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *obj = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, obj, "workspace", workspace ?: "");
    yyjson_mut_obj_add_val(d, obj, "params", yyjson_mut_raw(d, args));
    char *body = yyjson_mut_val_write(obj, 0, NULL), *out = NULL;
    channel io = {.fd = -1};
    limit l = {r, r->deadline};
    if (body && channel_launch(&io, argv, NULL) && send_text(&io, l, body) && !shutdown(io.fd, SHUT_WR))
        out = curl_response(&io, l, 1048576);
    channel_stop(&io);
    free(body);
    free(workspace);
    yyjson_mut_doc_free(d);
    return out ?: strdup("channel unavailable or delivery failed");
}
#endif

int main(int argc, char **argv) {
    setlocale(LC_CTYPE, "C.UTF-8");
    cli_options opts = {0};
    observer obs = {0};
    char *skill_dir = NULL, *root = NULL;
    yyjson_doc *doc = NULL;
    int status = parse_cli(&opts, argc, argv);
    if (status == CLI_GO) {
#ifdef MORPH_SERVICES
        char path[4096];
        if (!service_path(path)) {
            status = 1;
            goto cleanup;
        }
        execv(path, argv);
        perror("cannot execute morph-services");
        status = 1;
#else
        const char *path = getenv("MORPH_GO_BIN");
        status = 1;
        if (!path || path[0] != '/') {
            fprintf(stderr, "MORPH_GO_BIN must be an absolute path\n");
            goto cleanup;
        }
        char *bin = strdup(path);
        if (!bin) goto cleanup;
        // Avoid recursion when the configured binary points back to this CLI.
        if (!unsetenv("MORPH_GO_BIN")) execv(bin, argv);
        perror("cannot execute MORPH_GO_BIN");
        free(bin);
#endif
        goto cleanup;
    }
    if (status >= 0) goto cleanup;
    bool run = eq(opts.command, "run"), server = eq(opts.command, "console");
    bool local = !opts.remote && (run || server || eq(opts.command, "chat"));
    bool explicit_dir = opts.state_dir && *opts.state_dir;
    if (opts.config && (local || eq(opts.command, "console stop") || eq(opts.command, "tools") ||
                        eq(opts.command, "benchmark")))
        doc = read_config(opts.config);
    if (!eq(opts.command, "relay serve")) {
        root = resolve_state_root(&opts, doc);
        if (!root) {
            fprintf(stderr, "cannot resolve state directory\n");
            status = 1;
            goto cleanup;
        }
        opts.state_dir = root;
    }
    status = admin_command(&opts);
    if (status >= 0) goto cleanup;
    bool listing = eq(opts.command, "skills list");
    if (opts.skills_enabled && !opts.cfg.skill_root_count && !opts.remote && !opts.cfg.acp_config &&
        (listing || local || explicit_dir)) {
        skill_dir = state_path(&opts, "skills");
        if (skill_dir && !access(skill_dir, F_OK)) opts.roots[opts.cfg.skill_root_count++] = skill_dir;
    }
    if (listing) {
        morph_engine catalog = {.cfg = opts.cfg};
        status = !discover_skills(&catalog);
        if (status)
            fprintf(stderr, "cannot read skills directory\n");
        else {
            puts("Available skills");
            puts(catalog.skill_count ? "NAME\tDETAILS" : "No skills were discovered.");
            for (size_t i = 0; i < catalog.skill_count; i++) {
                skill *s = catalog.catalog + i;
                printf("%s\tid=%s  path=%s/%s%sSKILL.md\n", s->name, s->id, opts.roots[s->rank],
                       s->root_skill ? "" : s->id, s->root_skill ? "" : "/");
            }
        }
        free_skills(&catalog);
        goto cleanup;
    }
    if (opts.remote) {
        const char *error = configure_log(&opts, NULL);
        if (error) {
            CLI_LOG(&opts, MORPH_ERR, "config_error", .error = error);
            status = 2;
            goto cleanup;
        }
        status = chat(NULL, &opts);
        goto cleanup;
    }
    status = 1;
    const char *db = opts.db, *config = opts.config;
    const char *state_dir = NULL;
    struct timespec start;
    clock_gettime(CLOCK_MONOTONIC, &start);
    if (server) opts.cfg.guard = approval;
    opts.cfg.observer = &obs;
    if (opts.interactive) {
        obs.terminal = fopen("/dev/tty", "re");
        struct sigaction action = {.sa_handler = interrupt_chat, .sa_flags = SA_RESTART};
        if (!obs.terminal || sigaction(SIGINT, &action, NULL)) {
            fprintf(stderr, "interactive mode requires /dev/tty\n");
            status = 1;
            goto cleanup;
        }
        opts.cfg.after_step = pause_run;
    }
    if (opts.inspect_request || opts.inspect_prompt) {
        if ((opts.inspect_request && !(obs.request = dump_file("request"))) ||
            (opts.inspect_prompt && !(obs.prompt = dump_file("prompt")))) {
            perror("cannot create inspection file");
            status = 1;
            goto cleanup;
        }
        opts.cfg.inspect = inspect;
    }
    if (run && getenv("MORPH_TIMING")) {
        opts.cfg.stream = timing;
        opts.cfg.data = &start;
    }
    bool tools = eq(opts.command, "tools");
    if (tools) opts.cfg.model.model = "tool-list";
    morph_engine *e = NULL;
    morph_store store = {0};

    const char *source = config ? "--config" : opts.cfg.acp_config ? "ACP" : "flags/env";
#ifdef MORPH_SQLITE
    morph_state *state = NULL;
    if ((local || explicit_dir) && !db && !opts.cfg.acp_config && (!config || doc)) {
        state_dir = opts.state_dir;
        if (ensure_directory(state_dir)) state = morph_state_open(state_dir);
        if (!state || !morph_state_bind(state, &opts.cfg, &store)) {
            fprintf(stderr, "cannot open state directory or migrate schema\n");
            goto done;
        }
        opts.state = state;
        if (opts.heartbeat) {
            char *task = morph_state_heartbeat(state);
            if (!task) goto done;
            if (*task) {
                free(opts.task);
                opts.task = task;
            } else
                free(task);
        }
    }
    // Never forward the stored credential to an endpoint supplied outside the profile.
    if (!config && state) {
        bool override = opts.cfg.model.provider || opts.cfg.model.base_url || getenv("MORPH_PROVIDER") ||
                        getenv("MORPH_BASE_URL") || getenv("OPENAI_BASE_URL") ||
                        getenv("MISTER_MORPH_LLM_PROVIDER") || getenv("MISTER_MORPH_LLM_ENDPOINT");
        char *json = morph_state_config(state, opts.profile, !override);
        source = "agent.db";
        opts.profile = NULL;
        doc = json ? yyjson_read(json, strlen(json), 0) : NULL;
        free(json);
        if (!doc) {
            configure_log(&opts, NULL);
            CLI_LOG(&opts, MORPH_ERR, "config_error", .source = source,
                    .error = "cannot read the selected profile from agent.db; check --profile or specify "
                             "--config or --model");
            goto done;
        }
    }
#else
    if (explicit_dir || db || opts.memory) {
        fprintf(stderr, "storage requires SQLite support (make WITH_SQLITE=1)\n");
        goto done;
    }
#endif
    const char *log_error = configure_log(&opts, doc);
    if (log_error) {
        CLI_LOG(&opts, MORPH_ERR, "config_error", .source = source, .error = log_error);
        status = 2;
        goto done;
    }
    if (eq(opts.command, "benchmark")) {
        status = (config && !doc) ? 1 : benchmark(&opts, doc);
        goto done;
    }
    if ((config && !doc) || !configure(&opts, doc)) {
        CLI_LOG(&opts, MORPH_ERR, "config_error", .source = source,
                .error = opts.config_error
                             ?: (config && !doc ? "cannot read --config as YAML or JSON"
                                                : "invalid configuration"));
        status = 2;
        goto done;
    }
    if (!tools)
        CLI_LOG(&opts, opts.verbose ? MORPH_INFO : MORPH_DEBUG, "config_loaded", .source = source,
                .provider = opts.cfg.model.provider, .model = opts.cfg.model.model);
    opts.settings = yyjson_doc_get_root(doc);
    V *tool_config = yyjson_obj_get(opts.settings, "tools");
    V *code = yyjson_obj_get(tool_config, "codemode");
    opts.cfg.powershell =
        opts.cfg.directory &&
        yyjson_is_true(yyjson_obj_get(yyjson_obj_get(tool_config, "powershell"), "enabled"));
    opts.cfg.coder =
        opts.cfg.directory && yyjson_is_true(yyjson_obj_get(yyjson_obj_get(tool_config, "coder"), "enabled"));
    if (yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tool_config, "bash"), "enabled")))
        opts.cfg.shell = false;
    if (yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tool_config, "plan_create"), "enabled")))
        opts.cfg.plan = false;
    if (yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tool_config, "spawn"), "enabled")))
        opts.cfg.workers = false;
    if (yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tool_config, "url_fetch"), "enabled")))
        opts.cfg.fetch_origin = NULL;
    if (yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tool_config, "web_search"), "enabled")))
        opts.cfg.search_url = NULL;
    e = morph_new(&opts.cfg);
    if (e && !install_owner_tools(e, &opts, server)) goto done;
    if (e) bind_profiles(e, &opts);
    if (e && server && opts.cfg.skill_root_count && !install_skill_tools(e)) goto done;
    if (e && opts.cfg.files && !install_image_tools(e, &opts)) goto done;
    if (e && !register_builtin(e, "list_model_profiles", list_profiles, &opts, true, true)) goto done;
    if (e && !yyjson_is_false(yyjson_obj_get(code, "enabled")) &&
        !register_builtin(e, "codemode", run_code, code, false, true))
        goto done;
#ifdef MORPH_SQLITE
    if (e && opts.state && !install_state_tools(e, &opts)) goto done;
#ifdef MORPH_SERVICES
    channel_route routes[] = {{&opts, "contacts_send"}, {&opts, "agent_send"}};
    if (e && server && opts.state && (!opts.config || !eq(opts.config, "-"))) {
        for (size_t i = 0; i < 2; i++) {
            if (yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tool_config, routes[i].name), "enabled")))
                continue;
            if (!register_builtin(e, routes[i].name, channel_send, routes + i, false, false)) goto done;
        }
    }
#endif
    if (e && opts.memory && !morph_state_install_memory(e, state)) goto done;
#endif
    if (!e) {
        CLI_LOG(&opts, MORPH_ERR, "engine_init_failed", .error = "check configuration, workspace and skills");
        goto done;
    }
    char error[256];
    V *mcp = yyjson_obj_get(yyjson_doc_get_root(doc), "mcp");
    if (opts.mcp || yyjson_obj_get(mcp, "servers")) {
        yyjson_doc *servers = opts.mcp ? read_config(opts.mcp) : doc;
        if (!opts.mcp) doc = NULL;
        CLI_LOG(&opts, MORPH_INFO, "mcp_discovery_start");
        if (!mcp_load_doc(e, servers, run ? opts.task : "", error, sizeof(error))) {
            CLI_LOG(&opts, MORPH_ERR, "mcp_discovery_failed", .error = error);
            goto done;
        }
    }
    if (tools) {
        puts("Core tools\nNAME\tDESCRIPTION");
        for (size_t i = 0; i < e->n; i++)
            printf("%s\t%s\n", e->tools[i].definition.name, e->tools[i].definition.description ?: "");
        status = 0;
    } else if (run) {
        morph_run *r = morph_start(e, opts.task);
        if (!r) {
            CLI_LOG(&opts, MORPH_ERR, "task_init_failed",
                    .error = "check model, workspace, persona and requested skills");
            goto done;
        }
        morph_status result = morph_execute(r);
        if (result == MORPH_DONE)
            puts(morph_output(r));
        else
            CLI_LOG(&opts, MORPH_ERR, "task_failed", .error = morph_output(r));
        morph_run_free(r);
        status = result != MORPH_DONE;
    } else {
#ifdef MORPH_SQLITE
        if (db) {
            mode_t mask = umask(0077);
            bool opened = morph_sqlite_open(&store, db);
            umask(mask);
            if (!opened) {
                fprintf(stderr, "cannot open conversation store\n");
                goto done;
            }
        }
#endif
        morph_runtime *rt =
            morph_runtime_new(e, (db || (state_dir && opts.persist_tasks)) ? &store : NULL, opts.concurrency);
        if (rt) {
            status = server ? serve(rt, &opts, opts.server_token) : chat(rt, &opts);
            morph_runtime_free(rt);
        }
#ifdef MORPH_SQLITE
        if (db) morph_sqlite_close(&store);
#endif
    }
done:
    morph_free(e);
#ifdef MORPH_SQLITE
    morph_state_close(state);
#endif
cleanup:
    yyjson_doc_free(doc);
    free(root);
    if (obs.prompt) fclose(obs.prompt);
    if (obs.request) fclose(obs.request);
    if (obs.terminal) fclose(obs.terminal);
    if (opts.log.file) fclose(opts.log.file);
    free(opts.log.dir);
    free(opts.log.redact);
    free(skill_dir);
    free(opts.skip);
    free(opts.roots);
    free(opts.skills);
    free(opts.task);
    free(opts.token_file);
    if (opts.restart) {
        execv("/proc/self/exe", argv);
        perror("restart");
        return 1;
    }
    return status;
}
