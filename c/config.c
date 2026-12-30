#include "cli.h"
#include "src/internal.h"
#include <limits.h>
#include <sys/stat.h>
#include <strings.h>

static const char *setting(V *obj, const char *key, const char *env) {
    const char *value = env ? getenv(env) : NULL;
    if (value && *value) return value;
    value = json_string(obj, key);
    if (!value || strncmp(value, "${", 2)) return value;
    size_t n = strlen(value);
    if (n < 4 || value[n - 1] != '}') return NULL;
    char *name = strndup(value + 2, n - 3);
    const char *resolved = name ? getenv(name) : NULL;
    free(name);
    return resolved;
}

// Expand only ${NAME} in paths from configuration, without invoking a shell.
static char *configured_root(const char *s) {
    char buf[PATH_MAX];
    size_t used = 0;
    while (*s) {
        const char *name = s + 1;
        if (*s == '$' && *name == '{' && name[1] && !strchr("0123456789", name[1])) {
            name++;
            size_t n = strspn(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_");
            if (n && name[n] == '}') {
                char *key = strndup(name, n);
                if (!key) return NULL;
                const char *value = getenv(key) ?: "";
                free(key);
                size_t len = strlen(value);
                if (len >= sizeof buf - used) return NULL;
                memcpy(buf + used, value, len);
                used += len;
                s = name + n + 1;
                continue;
            }
        }
        if (used >= sizeof buf - 1) return NULL;
        buf[used++] = *s++;
    }
    buf[used] = 0;
    return strdup(buf);
}

// Match bootstrapStateDir in cmd/mistermorph/root.go. The old file may
// already have been renamed by Go. Consult only its directory hint.
char *resolve_state_root(const cli_options *o, yyjson_doc *config) {
    const char *home = getenv("HOME");
    const char *candidates[] = {o->state_dir, getenv("MISTER_MORPH_FILE_STATE_DIR")};
    char *root = NULL;
    for (size_t i = 0; i < 2 && !root; i++) {
        if (!candidates[i]) continue;
        root = strdup(candidates[i]);
        if (!root) return NULL;
        if (!trim_task(root)) {
            free(root);
            root = NULL;
        }
    }
    const char *legacy[] = {"config.yaml", "config.yaml.imported"};
    for (size_t i = 0; i < 2 && !root; i++) {
        yyjson_doc *doc = config;
        if (!o->config) {
            char *file = NULL;
            if (!home || asprintf(&file, "%s/.morph/%s", home, legacy[i]) < 0) return NULL;
            struct stat st;
            if (!lstat(file, &st) && S_ISREG(st.st_mode)) doc = read_config(file);
            free(file);
        }
        const char *dir = json_string(yyjson_doc_get_root(doc), "file_state_dir");
        if (dir && !(root = configured_root(dir))) {
            if (!o->config) yyjson_doc_free(doc);
            return NULL;
        }
        if (!o->config) yyjson_doc_free(doc);
        if (root && !trim_task(root)) {
            free(root);
            root = NULL;
        }
        if (o->config) break;
    }
    if (!root) root = strdup("~/.morph");
    if (root && root[0] == '~' && (!root[1] || root[1] == '/')) {
        char *path = NULL;
        if (!home || !*home || asprintf(&path, "%s%s", home, root + 1) < 0) path = NULL;
        free(root);
        root = path;
    }
    if (root) {
        size_t n = strlen(root);
        while (n > 1 && root[n - 1] == '/') root[--n] = 0;
    }
    return root;
}

static bool integer(int *dst, V *obj, const char *key) {
    V *v = yyjson_obj_get(obj, key);
    if (*dst || !v) return true;
    uint64_t n = yyjson_get_uint(v);
    if (!n || n > INT_MAX) return false;
    *dst = (int)n;
    return true;
}

static bool model(chacha_config *cfg, V *obj, bool primary) {
    if (obj && !yyjson_is_obj(obj)) return false;
    if (primary && !cfg->model) cfg->model = getenv("MISTER_MORPH_LLM_MODEL");
    if (!cfg->model) cfg->model = setting(obj, "model", primary ? "MORPH_MODEL" : NULL);
    if (primary && !cfg->provider) cfg->provider = getenv("MISTER_MORPH_LLM_PROVIDER");
    if (!cfg->provider) cfg->provider = setting(obj, "provider", primary ? "MORPH_PROVIDER" : NULL);
    if (!cfg->provider || !*cfg->provider) cfg->provider = setting(obj, "inference_provider", NULL);
    if (primary && !cfg->base_url) cfg->base_url = getenv("MISTER_MORPH_LLM_ENDPOINT");
    if (!cfg->base_url) cfg->base_url = setting(obj, "endpoint", primary ? "MORPH_BASE_URL" : NULL);
    if (primary && !cfg->api_key) cfg->api_key = getenv("MISTER_MORPH_LLM_API_KEY");
    if (!cfg->api_key) cfg->api_key = setting(obj, "api_key", primary ? "MORPH_API_KEY" : NULL);
    if ((!cfg->base_url && yyjson_obj_get(obj, "endpoint")) ||
        (!cfg->api_key && yyjson_obj_get(obj, "api_key")) ||
        (!cfg->provider && yyjson_obj_get(obj, "provider")))
        return false;
    if ((!cfg->model || !*cfg->model) && cfg->provider) {
        if (eq(cfg->provider, "openai_codex")) cfg->model = oauth_models[0];
        if (eq(cfg->provider, "xai_oauth")) cfg->model = oauth_models[1];
    }
    if (primary && (!cfg->provider || eq(cfg->provider, "openai") || eq(cfg->provider, "openai_resp"))) {
        if (!cfg->api_key) cfg->api_key = getenv("OPENAI_API_KEY");
        if (!cfg->base_url) cfg->base_url = getenv("OPENAI_BASE_URL");
    }
    cfg->ca_file = getenv("SSL_CERT_FILE");
    return cfg->model && *cfg->model;
}

bool configure(cli_options *opts, yyjson_doc *doc) {
    morph_config *cfg = &opts->cfg;
    V *root = yyjson_doc_get_root(doc), *llm = yyjson_obj_get(root, "llm"),
      *fallback = yyjson_obj_get(root, "fallback");
    if (doc && !yyjson_is_obj(root)) return false;
    V *targets = yyjson_obj_get(yyjson_obj_get(root, "tasks"), "persistence_targets");
    opts->persist_tasks = !targets;
    if (targets) {
        opts->config_error = "tasks.persistence_targets must be a list of strings";
        if (!yyjson_is_arr(targets)) return false;
        size_t i, n;
        V *item;
        yyjson_arr_foreach(targets, i, n, item) {
            const char *name = yyjson_get_str(item);
            if (!name) return false;
            if (!strcasecmp(name, "console")) opts->persist_tasks = true;
        }
    }
    if (eq(opts->command, "console")) {
        opts->config_error = "invalid console listen address, session TTL or relay configuration";
        V *server = yyjson_obj_get(root, "server"), *relay = yyjson_obj_get(server, "relay");
        opts->server_token = setting(server, "auth_token", "MISTER_MORPH_SERVER_AUTH_TOKEN");
        V *console = yyjson_obj_get(root, "console");
        if (!opts->base_path)
            opts->base_path = setting(console, "base_path", "MISTER_MORPH_CONSOLE_BASE_PATH");
        if (!opts->static_dir)
            opts->static_dir = setting(console, "static_dir", "MISTER_MORPH_CONSOLE_STATIC_DIR");
        const char *keys[] = {"password", "password_hash"};
        const char *envs[] = {"MISTER_MORPH_CONSOLE_PASSWORD", "MISTER_MORPH_CONSOLE_PASSWORD_HASH"};
        const char **values[] = {&opts->password, &opts->password_hash};
        for (int i = 0; i < 2; i++) {
            V *raw = yyjson_obj_get(console, keys[i]);
            const char *v = setting(console, keys[i], envs[i]);
            if (raw && !yyjson_is_null(raw) && (!v || (!*v && yyjson_get_len(raw)))) {
                opts->config_error = "cannot resolve configured Console credential";
                return false;
            }
            *values[i] = v && *v ? v : NULL;
        }
        const char *hash = opts->password_hash;
        if (hash &&
            (strlen(hash) != 60 || strncmp(hash, "$2", 2) || !strchr("aby", hash[2]) || hash[3] != '$')) {
            opts->config_error = "console.password_hash requires a bcrypt hash";
            return false;
        }
        opts->console_user = json_string(console, "user_name");
        if (!opts->ttl) {
            const char *ttl = setting(console, "session_ttl", "MISTER_MORPH_CONSOLE_SESSION_TTL");
            opts->ttl = ttl ? duration_ms(ttl) : 604800000;
            if (opts->ttl <= 0) return false;
        }
        const char *listen = setting(console, "listen", "MISTER_MORPH_CONSOLE_LISTEN");
        if (!opts->listen_set && listen && *listen) {
            if (strncmp(listen, "127.0.0.1:", 10) && strncmp(listen, "localhost:", 10)) return false;
            char *end;
            long port = strtol(listen + 10, &end, 10);
            if (*end || port < 1 || port > 65535) return false;
            opts->port = port;
        }
        V *enabled = yyjson_obj_get(yyjson_obj_get(console, "pairing"), "enabled");
        if (enabled && !yyjson_is_bool(enabled)) return false;
        if (!yyjson_is_false(enabled) &&
            (yyjson_is_true(yyjson_obj_get(relay, "enabled")) || getenv("MISTER_MORPH_SERVER_RELAY_URL"))) {
            opts->relay_url = setting(relay, "url", "MISTER_MORPH_SERVER_RELAY_URL");
            opts->registration = setting(relay, "token", "MISTER_MORPH_SERVER_RELAY_TOKEN");
            if (!opts->relay_url || !*opts->relay_url) return false;
        }
    }
    if ((!opts->profile || !*opts->profile) && !cfg->acp_config && !eq(opts->command, "tools")) {
        opts->profile = main_profile(yyjson_obj_get(yyjson_obj_get(llm, "routes"), "main_loop"));
        if (!opts->profile) {
            opts->config_error = "invalid llm.routes.main_loop";
            return false;
        }
    }
    if (opts->profile && *opts->profile && !eq(opts->profile, "default")) {
        llm = yyjson_obj_get(yyjson_obj_get(llm, "profiles"), opts->profile);
        if (!yyjson_is_obj(llm)) {
            opts->config_error = "selected profile missing from llm.profiles";
            return false;
        }
    }
    if (eq(opts->command, "run") && (!opts->task || !*opts->task)) {
        const char *text = opts->task ? NULL : json_string(root, "task");
        free(opts->task);
        opts->task = text && *text ? strdup(text) : NULL;
        if (opts->task && !trim_task(opts->task)) {
            free(opts->task);
            opts->task = NULL;
        }
        if (!opts->task) {
            size_t cap = 0;
            ssize_t n = getdelim(&opts->task, &cap, 0, stdin);
            if (n < 0 || !opts->task || (size_t)n != strlen(opts->task) || !trim_task(opts->task)) {
                opts->config_error = "missing task: provide task arguments, --task, or stdin";
                return false;
            }
        }
    }
    opts->config_error = "invalid timeout or llm.request_timeout";
    if (!cfg->timeout_ms && yyjson_obj_get(root, "timeout")) {
        const char *s = json_string(root, "timeout");
        if (!s || (cfg->timeout_ms = duration_ms(s)) < 0) return false;
        if (!cfg->timeout_ms) cfg->timeout_ms = INT_MAX;
    }
    if (!cfg->model.timeout_ms && yyjson_obj_get(llm, "request_timeout")) {
        const char *s = json_string(llm, "request_timeout");
        if (!s || (cfg->model.timeout_ms = duration_ms(s)) < 0) return false;
    }
    opts->config_error = "invalid steps, timeout_ms or context_window_tokens";
    if (!integer(&cfg->steps, root, "max_steps") || !integer(&cfg->steps, root, "steps") ||
        !integer(&cfg->timeout_ms, root, "timeout_ms") ||
        !integer(&cfg->context_tokens, llm, "context_window_tokens"))
        return false;
    opts->config_error = NULL;
    cli_defaults(opts);
    if (cfg->acp_config) return true;
    if (!model(&cfg->model, llm, true)) {
        if (!cfg->model.model || !*cfg->model.model) {
#ifdef MORPH_SQLITE
            opts->config_error =
                "missing llm.model in the selected profile; use --model, --profile or MISTER_MORPH_LLM_MODEL";
#else
            opts->config_error = "missing llm.model; this lite build cannot read agent.db, use --config, "
                                 "--model or the SQLite build";
#endif
        } else
            opts->config_error = "invalid llm provider, endpoint or API key reference";
        return false;
    }
    if (fallback && !model(&cfg->fallback, fallback, false)) {
        opts->config_error = "invalid fallback model configuration";
        return false;
    }
    const char *provider = cfg->model.provider;
    if (provider && (!cfg->model.api_key || !*cfg->model.api_key) &&
        (eq(provider, "openai_codex") || eq(provider, "xai_oauth"))) {
        opts->token_file =
            state_path(opts, eq(provider, "openai_codex") ? "auth/codex.json" : "auth/xai.json");
        cfg->subscription_token = opts->token_file;
        if (!opts->token_file) return false;
    }
    return true;
}

void bind_profiles(morph_engine *e, cli_options *opts) {
    e->settings = opts->settings;
    e->profiles = yyjson_obj_get(yyjson_obj_get(opts->settings, "llm"), "profiles");
    e->load_profile = model;
}
