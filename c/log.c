#include "cli.h"
#include "src/internal.h"
#include <dirent.h>
#include <limits.h>
#include <strings.h>
#include <sys/stat.h>

static const char *levels[] = {"DEBUG", "INFO", "WARN", "ERROR"};

const char *configure_log(cli_options *o, yyjson_doc *doc) {
    log_options *l = &o->log;
    V *cfg = yyjson_obj_get(yyjson_doc_get_root(doc), "logging");
    V *file = yyjson_obj_get(cfg, "file");
    if (cfg && !yyjson_is_null(cfg) && !yyjson_is_obj(cfg)) return "logging must be an object";
    if (file && !yyjson_is_null(file) && !yyjson_is_obj(file)) return "logging.file must be an object";
    const char *level = l->level ?: getenv("MISTER_MORPH_LOGGING_LEVEL");
    const char *format = l->format ?: getenv("MISTER_MORPH_LOGGING_FORMAT");
    if (!level || (!l->level && !*level)) level = json_string(cfg, "level");
    if (!format || (!l->format && !*format)) format = json_string(cfg, "format");
    V *value = yyjson_obj_get(cfg, "format");
    int style = log_choice("format", format ?: "");
    if (style < 0 || (!format && value && !yyjson_is_null(value)))
        return "invalid logging.format (expected text or json)";
    l->json = style == 1;
    value = yyjson_obj_get(cfg, "level");
    int index = log_choice("level", level ?: "");
    if (index < 0 || (!level && value && !yyjson_is_null(value)))
        return "invalid logging.level (expected debug, info, warn or error)";
    l->threshold = index;
    struct log_field {
        const char *key;
        int *value;
        int fallback;
        bool boolean;
        const char *error;
    };
#define BOOL_FIELD(key, member, def) {#key, &l->member, def, true, "logging." #key " must be a boolean"}
#define LIMIT_FIELD(key, member, def)                                                                        \
    {#key, &l->member, def, false, "logging." #key " must be a non-negative integer"}
    const struct log_field fields[] = {BOOL_FIELD(add_source, source, 0),
                                       BOOL_FIELD(include_thoughts, thoughts, 1),
                                       BOOL_FIELD(include_tool_params, params, 1),
                                       BOOL_FIELD(include_skill_contents, skills, 0),
                                       LIMIT_FIELD(max_thought_chars, thought_chars, 2000),
                                       LIMIT_FIELD(max_json_bytes, json_bytes, 32768),
                                       LIMIT_FIELD(max_string_value_chars, string_chars, 2000),
                                       LIMIT_FIELD(max_skill_content_chars, skill_chars, 8000)};
#undef BOOL_FIELD
#undef LIMIT_FIELD
    for (size_t i = 0; i < sizeof(fields) / sizeof(*fields); i++) {
        int *value = fields[i].value;
        if (*value != -1) continue;
        V *v = yyjson_obj_get(cfg, fields[i].key);
        if (!v || yyjson_is_null(v))
            *value = fields[i].fallback;
        else if (fields[i].boolean && yyjson_is_bool(v))
            *value = yyjson_get_bool(v);
        else if (!fields[i].boolean && yyjson_is_uint(v) && yyjson_get_uint(v) <= INT_MAX)
            *value = yyjson_get_uint(v);
        else
            return fields[i].error;
    }
    V *keys = yyjson_obj_get(cfg, "redact_keys");
    if (keys && !yyjson_is_null(keys) && !yyjson_is_arr(keys)) return "logging.redact_keys must be a list";
    size_t n = yyjson_arr_size(keys);
    if (n) {
        const char **list = realloc(l->redact, (l->nredact + n) * sizeof(*list));
        if (!list) return "cannot allocate logging.redact_keys";
        l->redact = list;
        for (size_t i = 0; i < n; i++) {
            const char *key = yyjson_get_str(yyjson_arr_get(keys, i));
            if (!key || strlen(key) != yyjson_get_len(yyjson_arr_get(keys, i)))
                return "logging.redact_keys must contain strings";
            l->redact[l->nredact++] = key;
        }
    }
    const char *age = json_string(file, "max_age");
    value = yyjson_obj_get(file, "max_age");
    if (!age && value && !yyjson_is_null(value)) return "logging.file.max_age must be a duration string";
    char *duration = strdup(age ?: "");
    if (!duration) return "cannot allocate logging.file.max_age";
    l->max_age = trim_task(duration) ? duration_limit(duration, INT64_MAX / 1000000) : 604800000;
    free(duration);
    if (l->max_age <= 0) return "invalid logging.file.max_age (expected a positive duration such as 168h)";
    const char *dir = json_string(file, "dir");
    value = yyjson_obj_get(file, "dir");
    if (!dir && value && !yyjson_is_null(value)) return "logging.file.dir must be a string";
    char *path = strdup(dir ?: "");
    if (!path) return "cannot allocate logging.file.dir";
    if (!trim_task(path)) {
        l->dir = state_path(o, "logs");
        free(path);
    } else if (path[0] == '~' && (!path[1] || path[1] == '/')) {
        const char *home = getenv("HOME");
        if (!home || !*home || asprintf(&l->dir, "%s%s", home, path + 1) < 0) l->dir = NULL;
        free(path);
    } else
        l->dir = path;
    if (!l->dir) return "cannot resolve logging.file.dir";
    o->cfg.log = log_event;
    o->cfg.log_data = l;
    return NULL;
}

static void daily_file(log_options *l, time_t now) {
    struct tm tm;
    char date[11], name[48];
    localtime_r(&now, &tm);
    strftime(date, sizeof date, "%Y-%m-%d", &tm);
    if (eq(date, l->day)) return;
    strcpy(l->day, date);
    if (l->file) fclose(l->file);
    l->file = NULL;
    if (!ensure_directory(l->dir)) return;
    int dir = open(l->dir, O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC | O_RDONLY);
    if (dir < 0) return;
    snprintf(name, sizeof name, "mistermorph-%s.jsonl", date);
    int fd = openat(dir, name, O_CREAT | O_APPEND | O_WRONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC, 0600);
    struct stat st;
    if (fd >= 0 && !fstat(fd, &st) && S_ISREG(st.st_mode) && st.st_nlink == 1 && st.st_uid == geteuid() &&
        !(st.st_mode & 0077))
        l->file = fdopen(fd, "a");
    if (fd >= 0 && !l->file) close(fd);
    DIR *files = fdopendir(dir);
    if (!files) {
        close(dir);
        return;
    }
    struct dirent *entry;
    while (l->file && (entry = readdir(files))) {
        const char *s = entry->d_name;
        if (strncmp(s, "mistermorph-", 12) || strlen(s) != 28 || strcmp(s + 22, ".jsonl") || eq(s, name))
            continue;
        struct tm day = {.tm_isdst = -1};
        char *end = strptime(s + 12, "%Y-%m-%d", &day);
        if (!end || end != s + 22) continue;
        day.tm_mday++;
        time_t next = mktime(&day);
        if (next > 0 && difftime(now, next) * 1000 >= l->max_age &&
            !fstatat(dir, s, &st, AT_SYMLINK_NOFOLLOW) && S_ISREG(st.st_mode) && st.st_uid == geteuid() &&
            st.st_nlink == 1 && difftime(now, st.st_mtime) * 1000 >= l->max_age)
            unlinkat(dir, s, 0);
    }
    closedir(files);
}

static bool secret(const log_options *l, const char *key) {
    static const char *fields[] = {"api_key",      "apikey",      "api-key",      "authorization",
                                   "bearer",       "cookie",      "set-cookie",   "password",
                                   "secret",       "token",       "access_token", "refresh_token",
                                   "connect_code", "pairing_uri", "private_key",  "headers"};
    for (size_t i = 0; i < sizeof(fields) / sizeof(*fields); i++)
        if (!strcasecmp(key, fields[i])) return true;
    for (size_t i = 0; i < l->nredact; i++)
        if (!strcasecmp(key, l->redact[i])) return true;
    return false;
}

// Limit by Unicode code points without splitting a UTF-8 sequence.
static J *limited(yyjson_mut_doc *d, const char *s, int chars) {
    const char *end = s;
    while (*end && chars-- > 0) {
        end++;
        while ((*end & 0xc0) == 0x80) end++;
    }
    return yyjson_mut_strn(d, s, end - s);
}

static J *sanitize(yyjson_mut_doc *d, V *v, const log_options *l, int depth) {
    if (depth > 32) return yyjson_mut_str(d, "[truncated]");
    size_t i, n;
    V *key, *value;
    if (yyjson_is_obj(v)) {
        J *obj = yyjson_mut_obj(d);
        yyjson_obj_foreach(v, i, n, key, value) {
            const char *k = yyjson_get_str(key);
            J *safe = secret(l, k) ? yyjson_mut_str(d, "[REDACTED]") : sanitize(d, value, l, depth + 1);
            yyjson_mut_obj_add(obj, yyjson_mut_strcpy(d, k), safe);
        }
        return obj;
    }
    if (yyjson_is_arr(v)) {
        J *arr = yyjson_mut_arr(d);
        yyjson_arr_foreach(v, i, n, value) yyjson_mut_arr_append(arr, sanitize(d, value, l, depth + 1));
        return arr;
    }
    if (yyjson_is_str(v)) return limited(d, yyjson_get_str(v), l->string_chars);
    return yyjson_val_mut_copy(d, v);
}

void log_event(void *data, const morph_event *e) {
    log_options *l = data;
    if (l->tui) {
        flockfile(stderr);
        if (eq(e->event, "tool_call") && e->tool)
            snprintf(l->activity, sizeof l->activity, "%s", e->tool);
        else if (eq(e->event, "llm_call_start"))
            strcpy(l->activity, "Thinking");
        else if (eq(e->event, "run_start"))
            l->activity[0] = 0;
        funlockfile(stderr);
    }
    if (e->level < l->threshold || (e->thought && !l->thoughts)) return;
    struct timespec now;
    struct tm tm;
    char stamp[48], source[128];
    clock_gettime(CLOCK_REALTIME, &now);
    gmtime_r(&now.tv_sec, &tm);
    size_t n = strftime(stamp, sizeof stamp, "%Y-%m-%dT%H:%M:%S", &tm);
    snprintf(stamp + n, sizeof stamp - n, ".%03ldZ", now.tv_nsec / 1000000);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *o = yyjson_mut_obj(d);
    yyjson_mut_doc_set_root(d, o);
    yyjson_mut_obj_add_str(d, o, "time", stamp);
    yyjson_mut_obj_add_str(d, o, "level", levels[e->level]);
    yyjson_mut_obj_add_str(d, o, "msg", e->event);
    if (l->source > 0 && e->file) {
        const char *base = strrchr(e->file, '/');
        snprintf(source, sizeof source, "%s:%d", base ? base + 1 : e->file, e->line);
        yyjson_mut_obj_add_str(d, o, "source", source);
    }
    if (e->listen) yyjson_mut_obj_add_str(d, o, "listen", e->listen);
    if (e->source) yyjson_mut_obj_add_str(d, o, "config_source", e->source);
    if (e->model) yyjson_mut_obj_add_str(d, o, "model", e->model);
    if (e->provider) yyjson_mut_obj_add_str(d, o, "provider", e->provider);
    if (e->task_id) yyjson_mut_obj_add_str(d, o, "task_id", e->task_id);
    if (e->run_id) yyjson_mut_obj_add_uint(d, o, "run_id", e->run_id);
    if (e->step) yyjson_mut_obj_add_uint(d, o, "step", e->step);
    if (e->tool) yyjson_mut_obj_add_str(d, o, "tool", e->tool);
    if (e->error) yyjson_mut_obj_add_str(d, o, "error", e->error);
    if (e->skill) yyjson_mut_obj_add_str(d, o, "skill", e->skill);
    if (e->attempt) yyjson_mut_obj_add_int(d, o, "attempt", e->attempt);
    if (e->http_status) yyjson_mut_obj_add_int(d, o, "http_status", e->http_status);
    if (e->messages) yyjson_mut_obj_add_uint(d, o, "messages", e->messages);
    if (e->tokens) yyjson_mut_obj_add_uint(d, o, "total_tokens", e->tokens);
    if (e->duration_ms || e->tokens || eq(e->event, "tool_done"))
        yyjson_mut_obj_add_int(d, o, "duration_ms", e->duration_ms);
    if (e->content && l->skills)
        yyjson_mut_obj_add(o, yyjson_mut_str(d, "content"), limited(d, e->content, l->skill_chars));
    if (e->thought)
        yyjson_mut_obj_add(o, yyjson_mut_str(d, "thought"), limited(d, e->thought, l->thought_chars));
    yyjson_doc *args = NULL;
    if (e->params && l->params && l->json_bytes) {
        args = yyjson_read(e->params, strlen(e->params), 0);
        if (args) {
            J *safe = sanitize(d, yyjson_doc_get_root(args), l, 0);
            size_t bytes = 0;
            char *json = yyjson_mut_val_write(safe, 0, &bytes);
            yyjson_mut_obj_add(o, yyjson_mut_str(d, "params"),
                               json && bytes <= (size_t)l->json_bytes ? safe
                                                                      : yyjson_mut_str(d, "[truncated]"));
            free(json);
        }
    }
    char *line = yyjson_mut_write(d, YYJSON_WRITE_ALLOW_INVALID_UNICODE, NULL);
    if (line) {
        flockfile(stderr);
        if (l->dir) {
            daily_file(l, now.tv_sec);
            if (l->file) {
                fprintf(l->file, "%s\n", line);
                fflush(l->file);
            }
        }
        bool console = !l->tui || !isatty(STDERR_FILENO) || l->level || l->format;
        if (console && l->json)
            fprintf(stderr, "%s\n", line);
        else if (console) {
            J *key, *v;
            size_t i, count;
            yyjson_mut_obj_foreach(o, i, count, key, v) {
                char *value = yyjson_mut_val_write(v, YYJSON_WRITE_ALLOW_INVALID_UNICODE, NULL);
                if (value) fprintf(stderr, "%s%s=%s", i ? " " : "", yyjson_mut_get_str(key), value);
                free(value);
            }
            fputc('\n', stderr);
        }
        funlockfile(stderr);
        free(line);
    }
    yyjson_doc_free(args);
    yyjson_mut_doc_free(d);
}
