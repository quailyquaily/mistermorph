#include "cli.h"
#include "src/internal.h"
#include "src/transport.h"
#include <ctype.h>
#include <limits.h>
#include <strings.h>

typedef struct {
    const char *command, *name, *type, *initial;
} flag;
#include "cli.inc"

// Old C-only flags remain accepted for existing scripts.
static const flag extensions[] = {{"", "bash", "bool", ""},
                                  {"", "workers", "bool", ""},
                                  {"", "memory", "bool", ""},
                                  {"", "mcp", "string", ""},
                                  {"", "persona-dir", "string", ""},
                                  {"", "acp", "string", ""},
                                  {"", "fetch-origin", "string", ""},
                                  {"", "search-url", "string", ""},
                                  {"", "context", "int", ""},
                                  {"", "db", "string", ""},
                                  {"", "timeout-ms", "int", ""},
                                  {"console", "port", "int", ""},
                                  {"console", "concurrency", "int", ""}};

static const flag *lookup(const char *command, const char *key) {
    if (command && eq(command, "console serve")) command = "console";
    for (size_t i = 0; i < sizeof(go_flags) / sizeof(*go_flags); i++) {
        const flag *f = &go_flags[i];
        if (eq(f->name, key) && (!*f->command || !command || eq(command, f->command))) return f;
    }
    for (size_t i = 0; i < sizeof(extensions) / sizeof(*extensions); i++) {
        const flag *f = &extensions[i];
        if (eq(f->name, key) && (!*f->command || !command || eq(command, f->command))) return f;
    }
    return NULL;
}

static bool channel_command(const char *cmd) {
    if (!cmd) return false;
    static const char *names[] = {"telegram", "bluesky", "lark",   "line",
                                  "mixin",    "slack",   "wechat", "whatsapp"};
    size_t n = strcspn(cmd, " ");
    for (size_t i = 0; i < sizeof(names) / sizeof(*names); i++)
        if (n == strlen(names[i]) && !strncmp(cmd, names[i], n)) return true;
    return false;
}
static bool native(const char *cmd) { return !cmd || (!channel_command(cmd) && strncmp(cmd, "plugins", 7)); }

static const char *subcommand(const char *parent, const char *word) {
    size_t n = parent ? strlen(parent) : 0;
    for (size_t i = 1; i < sizeof(commands) / sizeof(*commands); i++) {
        const char *path = commands[i].path;
        if (parent && (strncmp(path, parent, n) || path[n] != ' ')) continue;
        if (!strchr(word, ' ') && eq(path + n + (parent != NULL), word)) return path;
    }
    return NULL;
}

static int complete(int argc, char **argv) {
    const char *cmd = NULL;
    for (int i = 2; i < argc - 1; i++) {
        if (!strncmp(argv[i], "--", 2)) {
            const flag *f = lookup(cmd, argv[i] + 2);
            if (f && !eq(f->type, "bool")) i++;
        } else {
            const char *next = subcommand(cmd, argv[i]);
            if (next) cmd = next;
        }
    }
    const char *partial = argc > 2 ? argv[argc - 1] : "";
    if (*partial == '-') {
        for (size_t i = 0; i < sizeof(go_flags) / sizeof(*go_flags); i++) {
            const flag *f = &go_flags[i];
            if (*f->command && !eq(f->command, cmd ?: "chat")) continue;
            if (partial[1] && strncmp(f->name, partial + 2, strlen(partial + 2))) continue;
            printf("--%s\n", f->name);
        }
    } else {
        size_t n = cmd ? strlen(cmd) : 0;
        for (size_t i = 1; i < sizeof(commands) / sizeof(*commands); i++) {
            const char *p = commands[i].path;
            if (cmd && (strncmp(p, cmd, n) || p[n] != ' ')) continue;
            const char *name = p + n + (cmd != NULL);
            if (!strchr(name, ' ') && !strncmp(name, partial, strlen(partial))) puts(name);
        }
    }
    puts(":0");
    return 0;
}

static void usage(const char *cmd) {
    for (size_t i = 0; i < sizeof(commands) / sizeof(*commands); i++) {
        if (eq(commands[i].path, cmd ?: "")) {
            fputs(commands[i].help, stdout);
            if (cmd && !strncmp(cmd, "plugins", 7)) fputs("Plugins are not enabled in this build.\n", stderr);
#ifndef MORPH_SERVICES
            else if (channel_command(cmd))
                fputs("Channel commands require the Go runtime.\n", stderr);
#endif
            return;
        }
    }
}

int64_t duration_limit(const char *s, int64_t limit) {
    if (!s) return 0;
    if (*s == '+') s++;
    if (eq(s, "0")) return 0;
    if (!*s) return -1;
    double total = 0;
    while (*s) {
        size_t n = strspn(s, "0123456789");
        if (s[n] == '.') n += 1 + strspn(s + n + 1, "0123456789");
        char *end;
        double v = strtod(s, &end);
        if (!n || end != s + n || end == s) return -1;
        s = end;
        double scale;
        if (!strncmp(s, "ms", 2)) {
            scale = 1;
            s += 2;
        } else if (!strncmp(s, "us", 2)) {
            scale = .001;
            s += 2;
        } else if (!strncmp(s, "µs", 3) || !strncmp(s, "μs", 3)) {
            scale = .001;
            s += 3;
        } else if (!strncmp(s, "ns", 2)) {
            scale = .000001;
            s += 2;
        } else if (*s == 'h') {
            scale = 3600000;
            s++;
        } else if (*s == 'm') {
            scale = 60000;
            s++;
        } else if (*s == 's') {
            scale = 1000;
            s++;
        } else
            return -1;
        total += v * scale;
        if (total > limit) return -1;
    }
    return total > 0 && total < 1 ? 1 : (int64_t)total;
}

int duration_ms(const char *s) { return (int)duration_limit(s, INT_MAX); }

static int integer(const char *s) {
    char *end;
    long n = strtol(s, &end, 10);
    return !*s || *end || n < 0 || n > INT_MAX ? -1 : (int)n;
}

// Go accepts the empty level/format as info/text, including stored defaults.
int log_choice(const char *kind, const char *s) {
    while (isspace((unsigned char)*s)) s++;
    size_t n = strlen(s);
    while (n && isspace((unsigned char)s[n - 1])) n--;
    if (eq(kind, "format")) {
        if (!n || (n == 4 && !strncasecmp(s, "text", n))) return 0;
        return n == 4 && !strncasecmp(s, "json", n) ? 1 : -1;
    }
    if (!n) return MORPH_INFO;
    if (n == 7 && !strncasecmp(s, "warning", n)) return MORPH_WARN;
    static const char *names[] = {"debug", "info", "warn", "error"};
    for (int i = 0; i < 4; i++)
        if (strlen(names[i]) == n && !strncasecmp(s, names[i], n)) return i;
    return -1;
}

static bool assign(cli_options *o, const flag *f, const char *v, int n) {
    morph_config *c = &o->cfg;
    const char *k = f->name;
    if (eq(k, "profile-startup"))
        o->profile_startup = n;
    else if (eq(k, "allow-empty-password"))
        return true;
    else if (eq(k, "log-level")) {
        if (log_choice("level", v) < 0) return false;
        o->log.level = v;
    } else if (eq(k, "log-format")) {
        if (log_choice("format", v) < 0) return false;
        o->log.format = v;
    } else if (eq(k, "log-add-source"))
        o->log.source = n;
    else if (eq(k, "log-include-thoughts"))
        o->log.thoughts = n;
    else if (eq(k, "log-include-tool-params"))
        o->log.params = n;
    else if (eq(k, "log-include-skill-contents"))
        o->log.skills = n;
    else if (eq(k, "log-max-thought-chars"))
        o->log.thought_chars = n;
    else if (eq(k, "log-max-json-bytes"))
        o->log.json_bytes = n;
    else if (eq(k, "log-max-string-value-chars"))
        o->log.string_chars = n;
    else if (eq(k, "log-max-skill-content-chars"))
        o->log.skill_chars = n;
    else if (eq(k, "log-redact-key")) {
        const char **keys = realloc(o->log.redact, (o->log.nredact + 1) * sizeof(*keys));
        if (!keys) return false;
        o->log.redact = keys;
        keys[o->log.nredact++] = v;
    } else if (eq(k, "listen"))
        o->listen = v;
    else if (eq(k, "token"))
        o->relay_token = v;
    else if (eq(k, "console-static-dir"))
        o->static_dir = v;
    else if (eq(k, "console-base-path"))
        o->base_path = v;
    else if (eq(k, "force-vacuum"))
        o->force = n;
    else if (eq(k, "cold-snapshot-days"))
        o->cold_days = n;
    else if (eq(k, "bus-retention-days"))
        o->bus_days = n;

    else if (eq(k, "vacuum-min-free-ratio")) {
        char *end;
        o->ratio = strtod(v, &end);
        if (end == v || *end || !(o->ratio >= 0 && o->ratio <= 1)) return false;
    } else if (eq(k, "skip"))
        o->skip[o->skip_count++] = v;
    else if (eq(k, "max-bytes"))
        o->max_bytes = n;
    else if (eq(k, "unset"))
        o->unset = n;
    else if (eq(k, "no-descriptions"))
        o->no_descriptions = n;
    else if (eq(k, "set-default"))
        o->set_default = n;
    else if (eq(k, "dry-run"))
        o->dry_run = n;
    else if (eq(k, "yes"))
        o->yes = n;
    else if (eq(k, "skip-existing"))
        o->skip_existing = n;
    else if (eq(k, "clean"))
        o->clean = n;
    else if (eq(k, "dest"))
        o->dest = v;
    else if (eq(k, "json"))
        o->json = n;
    else if (eq(k, "max-steps"))
        c->steps = n;
    else if (eq(k, "timeout") || eq(k, "timeout-ms"))
        c->timeout_ms = n == 0 && eq(k, "timeout") ? INT_MAX : n;
    else if (eq(k, "max-token-budget"))
        c->token_budget = n;
    else if (eq(k, "parse-retries"))
        c->parse_retries = n;
    else if (eq(k, "tool-repeat-limit"))
        c->repeat_limit = n;
    else if (eq(k, "llm-request-timeout"))
        c->model.timeout_ms = n;
    else if (eq(k, "context"))
        c->context_tokens = n;
    else if (eq(k, "api-key"))
        c->model.api_key = v;
    else if (eq(k, "provider"))
        c->model.provider = v;
    else if (eq(k, "model"))
        c->model.model = v;
    else if (eq(k, "endpoint"))
        c->model.base_url = v;
    else if (eq(k, "workspace"))
        c->directory = v;
    else if (eq(k, "skills-dir"))
        o->roots[c->skill_root_count++] = v;
    else if (eq(k, "skill"))
        o->skills[c->skill_count++] = v;
    else if (eq(k, "topic"))
        o->topic = v;
    else if (eq(k, "profile"))
        o->profile = v;
    else if (eq(k, "runtime-url"))
        o->remote = v;
    else if (eq(k, "config"))
        o->config = v;
    else if (eq(k, "state-dir"))
        o->state_dir = v;
    else if (eq(k, "db"))
        o->db = v;
    else if (eq(k, "mcp"))
        o->mcp = v;
    else if (eq(k, "persona-dir"))
        c->persona_dir = v;
    else if (eq(k, "acp"))
        c->acp_config = v;
    else if (eq(k, "fetch-origin"))
        c->fetch_origin = v;
    else if (eq(k, "search-url"))
        c->search_url = v;
    else if (eq(k, "bash"))
        c->shell = n;
    else if (eq(k, "workers"))
        c->workers = n;
    else if (eq(k, "memory"))
        o->memory = n;
    else if (eq(k, "interactive"))
        o->interactive = n;
    else if (eq(k, "inspect-request"))
        o->inspect_request = n;
    else if (eq(k, "inspect-prompt"))
        o->inspect_prompt = n;
    else if (eq(k, "verbose"))
        o->verbose = n;
    else if (eq(k, "port"))
        o->port = n;
    else if (eq(k, "concurrency"))
        o->concurrency = n;
    else if (eq(k, "console-listen")) {
        if (strncmp(v, "127.0.0.1:", 10) && strncmp(v, "localhost:", 10)) return false;
        o->listen_set = true;
        o->port = integer(v + 10);
    } else
        return eq(f->type, "bool") && !n;
    return true;
}

#define FAIL(...)                                                                                            \
    do {                                                                                                     \
        fprintf(stderr, "Error: " __VA_ARGS__);                                                              \
        fputc('\n', stderr);                                                                                 \
        return 1;                                                                                            \
    } while (0)

// Only dispatch known Go commands. Preserve argv verbatim for the optional Go executable.
static int require_go(const char *what) {
    if (!channel_command(what)) FAIL("plugins are not enabled in this build");
#ifdef MORPH_SERVICES

    return CLI_GO;
#else
    const char *bin = getenv("MORPH_GO_BIN");
    if (bin && *bin) return CLI_GO;
    fprintf(stderr, "Error: %s requires the Go runtime (set MORPH_GO_BIN to its absolute path)\n", what);
    return 1;
#endif
}

int parse_cli(cli_options *o, int argc, char **argv) {
    if (argc > 1 && (eq(argv[1], "__complete") || eq(argv[1], "__completeNoDesc")))
        return complete(argc, argv);
    o->started = now_ms();
    o->log = (log_options){.source = -1,
                           .thoughts = -1,
                           .params = -1,
                           .skills = -1,
                           .thought_chars = -1,
                           .json_bytes = -1,
                           .string_chars = -1,
                           .skill_chars = -1,
                           .threshold = MORPH_INFO};
    morph_config *c = &o->cfg;
    o->skip = calloc(argc, sizeof(*o->skip));
    if (!o->skip) return 1;
    o->roots = calloc(argc, sizeof(*o->roots));
    o->skills = calloc(argc, sizeof(*o->skills));
    if (!o->roots || !o->skills) return 1;
    c->skills = o->skills;
    c->skill_roots = o->roots;
    c->retries = 1;
    c->plan = true;
    o->port = integer(strrchr(lookup("console", "console-listen")->initial, ':') + 1);
    o->concurrency = 4;
    o->cold_days = integer(lookup("state compact", "cold-snapshot-days")->initial);
    o->bus_days = integer(lookup("state compact", "bus-retention-days")->initial);
    o->ratio = strtod(lookup("state compact", "vacuum-min-free-ratio")->initial, NULL);
    const char *cmd = NULL, *task = NULL, *local = NULL, *unsupported = NULL;
    bool help = false, literal = false, heartbeat = false, skills = true, no_workspace = false,
         standalone = false;
    size_t len = 0;
    // Keep command-specific defaults in Cobra. Config files may override steps and timeout.
    c->parse_retries = integer(lookup("run", "parse-retries")->initial);
    c->repeat_limit = integer(lookup("run", "tool-repeat-limit")->initial);

    for (int i = 1; i < argc; i++) {
        char *arg = argv[i];
        if (!literal && eq(arg, "--")) {
            literal = true;
            continue;
        }
        if (!literal && !cmd && eq(arg, "help")) {
            if (help || (i + 1 < argc && (eq(argv[i + 1], "-h") || eq(argv[i + 1], "--help")))) cmd = "help";
            help = true;
            continue;
        }
        if (!literal && (eq(arg, "-h") || eq(arg, "--help"))) {
            help = true;
            continue;
        }
        if (literal || arg[0] != '-' || !arg[1]) {
            const char *next = !cmd && eq(arg, "serve") ? "console serve" : subcommand(cmd, arg);
            if (next) {
                cmd = next;

            } else if (!cmd)
                FAIL("unknown command \"%s\" for \"morph\"", arg);
            else if (!native(cmd))
                return require_go(cmd);
            else if ((!strncmp(cmd, "config ", 7) ||
                      (!strncmp(cmd, "state ", 6) && !eq(cmd, "state compact")) ||
                      eq(cmd, "skills install") || eq(cmd, "install") || eq(cmd, "benchmark")) &&
                     o->nargs < 2)
                o->args[o->nargs++] = arg;
            else if (!eq(cmd, "run"))
                FAIL("unexpected argument for %s", cmd);
            else if ((o->task && !append_text(&o->task, &len, " ", 1)) ||
                     !append_text(&o->task, &len, arg, strlen(arg)))
                FAIL("task too long");
            continue;
        }
        if (!native(cmd)) return require_go(cmd);
        if (eq(arg, "-y")) arg = "--yes";
        if (arg[1] != '-') FAIL("unknown flag: %s", arg);
        char name[128];
        size_t nkey = strcspn(arg + 2, "=");
        if (nkey >= sizeof(name)) FAIL("unknown flag");
        memcpy(name, arg + 2, nkey);
        name[nkey] = 0;
        const char *k = name;
        const char *v = arg[nkey + 2] ? arg + nkey + 3 : NULL;
        if (eq(k, "dir")) k = "workspace";
        if (eq(k, "steps")) k = "max-steps";
        if (eq(k, "session")) k = "topic";
        if (eq(k, "base-url")) k = "endpoint";
        const flag *f = lookup(cmd, k);
        if (!f && cmd && (eq(cmd, "console") || eq(cmd, "console serve")) && !eq(k, "topic") &&
            !eq(k, "runtime-url") && !eq(k, "profile") && !eq(k, "standalone"))
            f = lookup("chat", k);
        if (!f) FAIL("unknown flag: --%s", k);
        k = f->name;
        if (!eq(k, "runtime-url") && !eq(k, "topic") && !eq(k, "standalone") && !eq(k, "config") &&
            strncmp(k, "log-", 4))
            local = k;
        int n = 0;
        if (eq(f->type, "bool")) {
            if (!v || eq(v, "1") || !strcasecmp(v, "true") || !strcasecmp(v, "t"))
                n = 1;
            else if (!eq(v, "0") && strcasecmp(v, "false") && strcasecmp(v, "f"))
                n = -1;
        } else {
            if (!v && ++i >= argc) FAIL("flag needs an argument: --%s", k);
            if (!v) v = argv[i];
            if (eq(f->type, "int") || eq(f->type, "int64")) n = integer(v);
            if (eq(k, "untriggered-retention") || eq(k, "console-session-ttl")) {
                int64_t ms = duration_limit(v, INT64_MAX / 1000000);
                if (ms < 0 || (!ms && eq(k, "console-session-ttl"))) FAIL("invalid argument for --%s", k);
                if (eq(k, "untriggered-retention"))
                    o->retention_ms = ms;
                else
                    o->ttl = ms;
                continue;
            }
            if (eq(f->type, "duration")) n = duration_ms(v);
        }
        if (n < 0 || (!n && (eq(k, "timeout-ms") || eq(k, "context")))) FAIL("invalid argument for --%s", k);
        if (eq(k, "task"))
            task = v;
        else if (eq(k, "heartbeat"))
            heartbeat = n;
        else if (eq(k, "skills-enabled"))
            skills = n;
        else if (eq(k, "no-workspace"))
            no_workspace = n;
        else if (eq(k, "standalone"))
            standalone = n;
        else if (!assign(o, f, v, n))
            unsupported = k;
    }
    if (cmd && (eq(cmd, "relay") || eq(cmd, "state") || eq(cmd, "completion") || eq(cmd, "skills") ||
                eq(cmd, "config") || eq(cmd, "auth") || eq(cmd, "auth xai") || eq(cmd, "auth codex")))
        help = true;
    if (help) {
        usage(cmd);
        return 0;
    }
    if (!native(cmd)) return require_go(cmd);
    if (cmd && eq(cmd, "console serve")) cmd = "console";
    o->command = cmd = cmd ?: "chat";
    for (size_t i = 0; i < sizeof(completions) / sizeof(*completions); i++) {
        if (eq(completions[i].path, cmd)) {
            fputs(completions[i].script[o->no_descriptions], stdout);
            return 0;
        }
    }
    if (eq(cmd, "version") || eq(cmd, "credits")) {
        fputs(eq(cmd, "credits") ? credits_text : version_text, stdout);
        return 0;
    }

    if (o->task && task) FAIL("provide task text either as arguments or with --task, not both");
    if (o->task && heartbeat) FAIL("task arguments cannot be used with --heartbeat");
    o->heartbeat = heartbeat;
    if (heartbeat) task = "Run the heartbeat check.";
    if (unsupported) FAIL("unsupported option --%s", unsupported);
    if (o->nargs > 1 && !eq(cmd, "config set")) FAIL("too many arguments for %s", cmd);
    if (o->remote) {
        if (!eq(cmd, "chat") || standalone) FAIL("--standalone cannot be combined with --runtime-url");
        if (local)
            FAIL("--%s requires local execution; --runtime-url uses the remote execution settings", local);
        if (!*o->remote) FAIL("--runtime-url must not be empty");
    }
    if (o->topic && !*o->topic) o->topic = NULL;
    o->skills_enabled = skills;
    if (!skills) c->skill_root_count = c->skill_count = 0;
    if (no_workspace) c->directory = NULL;
    c->files = c->directory != NULL;
    if ((c->shell && !c->directory) || o->port < 1 || o->port > 65535 || o->concurrency < 1 ||
        o->concurrency > 64 || (o->db && (o->state_dir || eq(cmd, "run"))) ||
        (o->memory && (o->db || c->acp_config)) ||
        (c->acp_config && (o->state_dir || o->db || o->mcp || c->shell || c->skill_root_count ||
                           c->skill_count || c->persona_dir || c->search_url || c->fetch_origin)))
        FAIL("invalid command options");
    if ((heartbeat || task) && !eq(cmd, "run")) FAIL("unknown flag: --task");
    if (task) o->task = strdup(task);
    if (task && !o->task) return 1;
    if (o->task && !trim_task(o->task) && !task) FAIL("task text must not be empty");
    return CLI_NATIVE;
}

bool trim_task(char *text) {
    char *start = text;
    while (isspace((unsigned char)*start)) start++;
    size_t len = strlen(start);
    while (len && isspace((unsigned char)start[len - 1])) len--;
    memmove(text, start, len);
    text[len] = 0;
    return len > 0;
}

void cli_defaults(cli_options *o) {
    morph_config *cfg = &o->cfg;
    const char *cmd = eq(o->command, "chat") ? "chat" : "run";
    if (!cfg->timeout_ms) cfg->timeout_ms = integer(lookup(cmd, "timeout")->initial);
    if (!cfg->model.timeout_ms)
        cfg->model.timeout_ms = integer(lookup("run", "llm-request-timeout")->initial);
    if (!cfg->steps) cfg->steps = integer(lookup(cmd, "max-steps")->initial);
}
