#include "state.h"
#include <ctype.h>
#include <dirent.h>
#include <errno.h>
#include <sys/stat.h>

// Each segment family uses fixed-width names, so byte order is also chronological.
static bool segment(const char *name, bool journal) {
    const char *pattern = journal ? "events.##################.jsonl" : "since-####-##-##-####.jsonl";
    for (size_t i = 0; pattern[i]; i++) {
        if (pattern[i] == '#' ? !isdigit((unsigned char)name[i]) : name[i] != pattern[i]) return false;
    }
    return !name[strlen(pattern)] && strtoull(name + (journal ? 7 : 17), NULL, 10) > 0;
}

static int by_name(const void *a, const void *b) { return strcmp(*(char *const *)a, *(char *const *)b); }

static bool reject_line(sqlite3 *db, bool journal, const char *file, long line, const char *raw, size_t n) {
    const char *sql =
        journal
            ? "INSERT INTO journal_import_rejects(file,line,error,raw) VALUES(?1,?2,'invalid journal "
              "event',?3)"
            : "INSERT INTO meta(key,value) VALUES('import_rejects:llm_usage',"
              "json_object('count',1,'rejects',json_array(json_object('source','stats/llm_usage/'||?1,"
              "'line',?2,'error','invalid usage record','raw',?3)))) ON CONFLICT(key) DO UPDATE SET value="
              "json_set(value,'$.count',(value->>'count')+1,'$.rejects',json(CASE WHEN value->>'count'<1000 "
              "THEN json_insert(value->'rejects','$[#]',json_extract(excluded.value,'$.rejects[0]')) ELSE "
              "value->'rejects' END))";
    if (!journal && n > 2048) {
        n = 2048;
        while (n && (raw[n] & 0xc0) == 0x80) n--;
    }
    sqlite3_stmt *q = NULL;
    bool ok = !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
              !sqlite3_bind_text(q, 1, file, -1, SQLITE_STATIC) && !sqlite3_bind_int64(q, 2, line) &&
              !(journal ? sqlite3_bind_blob(q, 3, raw, (int)n, SQLITE_STATIC)
                        : sqlite3_bind_text(q, 3, raw, (int)n, SQLITE_STATIC)) &&
              sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    return ok;
}

// SQLite rounds fractional seconds. Go stores the first three digits.
static bool event_time(sqlite3 *db, const char *stamp, int64_t *out) {
    if (!stamp || strlen(stamp) < 20 || stamp[10] != 'T') return false;
    const char *zone = stamp + 19;
    int ms = 0;
    if (*zone == '.' || *zone == ',') {
        zone++;
        if (!isdigit((unsigned char)*zone)) return false;
        for (int scale = 100; isdigit((unsigned char)*zone); scale /= 10) ms += (*zone++ - '0') * scale;
    }
    if (!eq(zone, "Z") && !(strlen(zone) == 6 && (*zone == '-' || *zone == '+') && zone[3] == ':'))
        return false;
    char seconds[32];
    snprintf(seconds, sizeof seconds, "%.19s%s", stamp, zone);
    sqlite3_stmt *q = NULL;
    bool ok = !sqlite3_prepare_v2(db, "SELECT unixepoch(?1) WHERE date(substr(?1,1,10))=substr(?1,1,10)", -1,
                                  &q, NULL) &&
              !sqlite3_bind_text(q, 1, seconds, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_ROW &&
              sqlite3_column_type(q, 0) == SQLITE_INTEGER;
    if (ok) *out = sqlite3_column_int64(q, 0) * 1000 + ms;
    sqlite3_finalize(q);
    return ok;
}

static bool canonical(const char *s) {
    return s && *s && !isspace((unsigned char)*s) && !isspace((unsigned char)s[strlen(s) - 1]);
}

static const char event_sql[] =
    "INSERT INTO "
    "journal_events(id,time,at_ms,domain,type,schema_version,trace_id,runtime,target,topic_id,task_id,"
    "audience,text,payload) "
    "SELECT ?1->>'id',?1->>'time',?2,?1->>'domain',?1->>'type',?1->>'schema_version',"
    "trim(coalesce(?1->>'$.trace.trace_id','')),trim(coalesce(?1->>'$.trace.runtime','')),"
    "trim(coalesce(?1->>'$.trace.target','')),trim(coalesce(?1->>'$.trace.topic_id','')),"
    "trim(coalesce(?1->>'$.trace.task_id','')),trim(coalesce(?1->>'audience','')),?3,?4";

static bool append_event(sqlite3_stmt *q, V *v) {
    V *payload = yyjson_obj_get(v, "payload");
    char *body = yyjson_val_write(payload, 0, NULL);
    char *text = index_text(json_string(v, "domain"), json_string(v, "type"), payload);
    size_t size = 0;
    void *blob = body ? raw_deflate(body, &size) : NULL;
    bool ok = blob && text && !sqlite3_bind_text(q, 3, text, -1, SQLITE_TRANSIENT) &&
              !sqlite3_bind_blob(q, 4, blob, (int)size, SQLITE_TRANSIENT) && sqlite3_step(q) == SQLITE_DONE;
    free(body);
    free(text);
    free(blob);
    return ok;
}

#define POS(field) "max(coalesce(?1->>'" #field "',0),0)"
// clang-format off
static const char usage_sql[] =
    "INSERT INTO llm_requests(ts,run_id,origin_event_id,provider,api_base,api_host,model,operation,scene,"
    "input_tokens,output_tokens,total_tokens,cached_input_tokens,cache_creation_input_tokens,cache_details,"
    "cost_currency,cost_estimated,cost_source,input_cost,cached_input_cost,cache_creation_input_cost,"
    "output_cost,total_cost,duration_ms,evaluation) "
    "WITH normalized AS (SELECT lower(coalesce(nullif(trim(?1->>'provider'),''),'unknown')) "
    "provider," POS(input_tokens) " inp," POS(output_tokens) " outp) "
    "SELECT ?2,trim(coalesce(?1->>'run_id','')),trim(coalesce(?1->>'origin_event_id','')),provider,?3,"
    "lower(coalesce(nullif(trim(?1->>'api_host'),''),nullif(?4,''),'provider:'||provider)),"
    "coalesce(nullif(trim(?1->>'model'),''),'unknown'),coalesce(nullif(trim(?1->>'operation'),''),'chat'),"
    "coalesce(nullif(trim(?1->>'scene'),''),'unknown'),inp,outp,coalesce(nullif(" POS(total_tokens) ",0),inp+outp),"
    POS(cached_input_tokens) "," POS(cache_creation_input_tokens) ",coalesce(?1->>'cache_details','{}'),"
    "upper(trim(coalesce(?1->>'cost_currency',''))),coalesce(?1->>'cost_estimated',0),"
    "CASE WHEN " POS(total_cost) "+" POS(input_cost) "+" POS(output_cost) "+"
    POS(cached_input_cost) "+" POS(cache_creation_input_cost) ">0 THEN 'provider' ELSE '' END,"
    POS(input_cost) "," POS(cached_input_cost) "," POS(cache_creation_input_cost) ","
    POS(output_cost) "," POS(total_cost) "," POS(duration_ms) ",?1->>'evaluation' FROM normalized";
// clang-format on
#undef POS

static bool append_usage(sqlite3_stmt *q, V *v) {
    const char *base = json_string(v, "api_base") ?: "", *host = strstr(base, "://");
    size_t len = strcspn(base, "?#");
    while (len && base[len - 1] == '/') len--;
    host = host ? host + 3 : "";
    if (strchr(host, '@')) {
        host = "";
        len = 0;
    }
    size_t n = strcspn(host, ":/?#");
    return !sqlite3_bind_text(q, 3, base, (int)len, SQLITE_TRANSIENT) &&
           !sqlite3_bind_text(q, 4, host, (int)n, SQLITE_TRANSIENT) && sqlite3_step(q) == SQLITE_DONE;
}

static bool valid_usage(V *v) {
    static const char *ints[] = {
        "input_tokens", "output_tokens", "total_tokens", "cached_input_tokens", "cache_creation_input_tokens",
        "duration_ms"};
    for (size_t i = 0; i < sizeof ints / sizeof *ints; i++) {
        V *x = yyjson_obj_get(v, ints[i]);
        if (x && !yyjson_is_null(x) &&
            (!yyjson_is_int(x) || (yyjson_is_uint(x) && yyjson_get_uint(x) > INT64_MAX)))
            return false;
    }
    static const char *strings[] = {"run_id", "origin_event_id", "provider", "api_base",      "api_host",
                                    "model",  "operation",       "scene",    "cost_currency", "cost_source"};
    static const char *costs[] = {"total_cost", "input_cost", "cached_input_cost",
                                  "cache_creation_input_cost", "output_cost"};
    for (size_t i = 0; i < sizeof strings / sizeof *strings; i++) {
        V *x = yyjson_obj_get(v, strings[i]);
        if (x && !yyjson_is_null(x) && !yyjson_is_str(x)) return false;
    }
    for (size_t i = 0; i < sizeof costs / sizeof *costs; i++) {
        V *x = yyjson_obj_get(v, costs[i]);
        if (x && !yyjson_is_null(x) && !yyjson_is_num(x)) return false;
    }
    V *estimated = yyjson_obj_get(v, "cost_estimated");
    return !estimated || yyjson_is_null(estimated) || yyjson_is_bool(estimated);
}

static bool import_segment(sqlite3 *db, sqlite3_stmt *q, bool journal, int dir, const char *name) {
    int fd = openat(dir, name, O_RDONLY | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK);
    if (fd < 0) return false;
    struct stat st;
    FILE *in = !fstat(fd, &st) && S_ISREG(st.st_mode) ? fdopen(fd, "r") : NULL;
    if (!in) {
        close(fd);
        return false;
    }
    char *line = NULL;
    size_t cap = 0;
    long number = 0;
    bool ok = true;
    while (ok && !feof(in)) {
        size_t n = 0;
        int ch;
        while ((ch = fgetc(in)) != EOF && ch != '\n') {
            if (n == 32 * 1024 * 1024) {
                ok = false;
                break;
            }
            if (n == cap) {
                size_t next = cap ? cap * 2 : 4096;
                char *buf = realloc(line, next + 1);
                if (!buf) {
                    ok = false;
                    break;
                }
                line = buf;
                cap = next;
            }
            line[n++] = (char)ch;
        }
        if (!ok || ferror(in)) break;
        number++;
        char *raw = line;
        while (n && isspace((unsigned char)*raw)) {
            raw++;
            n--;
        }
        while (n && isspace((unsigned char)raw[n - 1])) n--;
        if (!n) continue;
        raw[n] = 0;
        yyjson_doc *doc = yyjson_read(raw, n, 0);
        V *v = yyjson_doc_get_root(doc);
        const char *stamp = json_string(v, journal ? "time" : "ts");
        int64_t ms = 0;
        bool valid = yyjson_is_obj(v);
        if (journal)
            valid = valid && canonical(json_string(v, "id")) && canonical(json_string(v, "domain")) &&
                    canonical(json_string(v, "type")) &&
                    yyjson_get_sint(yyjson_obj_get(v, "schema_version")) > 0 &&
                    yyjson_obj_get(v, "payload") && event_time(db, stamp, &ms);
        else {
            valid = valid && valid_usage(v);
            if (!yyjson_obj_get(v, "ts") || (stamp && !*stamp)) {
                char now[32];
                ms = utc_now(now);
            } else
                valid = valid && event_time(db, stamp, &ms);
        }
        if (!valid)
            ok = reject_line(db, journal, name, number, raw, n);
        else {
            ok = !sqlite3_bind_text(q, 1, raw, (int)n, SQLITE_STATIC) && !sqlite3_bind_int64(q, 2, ms) &&
                 (journal ? append_event(q, v) : append_usage(q, v));
            sqlite3_reset(q);
            sqlite3_clear_bindings(q);
        }
        yyjson_doc_free(doc);
    }
    ok = ok && feof(in) && !ferror(in);
    free(line);
    fclose(in);
    return ok;
}

// The caller wraps all segments and the schema version in one transaction.
// Keep source files untouched. A retry always starts at the first segment.
bool import_segments(sqlite3 *db, const char *root, bool journal) {
    int parent = open(root, O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC | O_RDONLY);
    if (parent < 0) return false;
    if (!journal) {
        int stats = openat(parent, "stats", O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC | O_RDONLY);
        int err = errno;
        close(parent);
        if (stats < 0) return err == ENOENT;
        parent = stats;
    }
    int fd =
        openat(parent, journal ? "journal" : "llm_usage", O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC | O_RDONLY);
    int err = errno;
    close(parent);
    if (fd < 0) return err == ENOENT;
    DIR *dir = fdopendir(fd);
    if (!dir) {
        close(fd);
        return false;
    }
    char **names = NULL;
    size_t n = 0, cap = 0;
    bool ok = true;
    for (;;) {
        errno = 0;
        struct dirent *entry = readdir(dir);
        if (!entry) {
            ok = !errno;
            break;
        }
        if (!segment(entry->d_name, journal)) continue;
        char **next = array_grow(names, n, &cap, sizeof *names);
        if (!next) {
            ok = false;
            break;
        }
        names = next;
        if (!(names[n] = strdup(entry->d_name))) {
            ok = false;
            break;
        }
        n++;
    }
    sqlite3_stmt *q = NULL;
    if (ok && n) {
        qsort(names, n, sizeof *names, by_name);
        ok = !sqlite3_prepare_v2(db, journal ? event_sql : usage_sql, -1, &q, NULL);
        for (size_t i = 0; ok && i < n; i++) ok = import_segment(db, q, journal, fd, names[i]);
        if (!ok)
            fprintf(stderr, "state: %s JSONL migration failed, transaction rolled back\n",
                    journal ? "journal" : "usage");
    }
    sqlite3_finalize(q);
    for (size_t i = 0; i < n; i++) free(names[i]);
    free(names);
    closedir(dir);
    return ok;
}
