#include "state.h"
#include "schema.inc"
#include <errno.h>
#include <sys/stat.h>

bool sql_exec(sqlite3 *db, const char *sql) {
    if (sqlite3_exec(db, sql, NULL, NULL, NULL) == SQLITE_OK) return true;
    fprintf(stderr, "state: %s\n", sqlite3_errmsg(db));
    return false;
}

int64_t utc_now(char stamp[32]) {
    struct timespec ts;
    struct tm tm;
    clock_gettime(CLOCK_REALTIME, &ts);
    gmtime_r(&ts.tv_sec, &tm);
    strftime(stamp, 32, "%Y-%m-%dT%H:%M:%SZ", &tm);
    return (int64_t)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static bool directory(const char *path) {
    struct stat st;
    if (mkdir(path, 0700) && errno != EEXIST) return false;
    return !lstat(path, &st) && S_ISDIR(st.st_mode);
}

int sql_scalar(sqlite3 *db, const char *sql) {
    sqlite3_stmt *q = NULL;
    int result = -1;
    if (sqlite3_prepare_v2(db, sql, -1, &q, NULL) == SQLITE_OK && sqlite3_step(q) == SQLITE_ROW)
        result = sqlite3_column_int(q, 0);
    sqlite3_finalize(q);
    return result;
}

static bool migrate(sqlite3 *db, const char *root, const char *const *steps, int count) {
    int version = sql_scalar(db, "PRAGMA user_version");
    if (version < 0 || version > count) return false;
    if (!version && sql_scalar(db, "SELECT count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'") != 0)
        return false;
    for (int i = version; i < count; i++) {
        if (steps[i]) {
            if (!sql_exec(db, steps[i])) return false;
        } else if (!import_segments(db, root, steps == journal_steps))
            return false;
    }
    if (steps == usage_steps) {
        int have = sql_scalar(
            db, "SELECT count(*) FROM pragma_table_info('llm_requests') WHERE name='pricing_parts'");
        if (have < 0 || (!have && !sql_exec(db, parts_sql)) || !sql_exec(db, quota_sql) ||
            !sql_exec(db, index_sql))
            return false;
    }
    if (version == count) return true;
    char sql[64];
    snprintf(sql, sizeof(sql), "PRAGMA user_version=%d", count);
    return sql_exec(db, sql);
}

static bool open_db(sqlite3 **out, const char *root, const char *name, const char *const *steps, int count,
                    bool durable) {
    char *path;
    if (asprintf(&path, "%s/%s", root, name) < 0) return false;
    int fd = open(path, O_RDWR | O_CREAT | O_EXCL | O_CLOEXEC | O_NOFOLLOW, 0600);
    if (fd < 0 && errno != EEXIST) {
        free(path);
        return false;
    }
    if (fd >= 0) close(fd);
    int flags = SQLITE_OPEN_READWRITE | SQLITE_OPEN_FULLMUTEX | SQLITE_OPEN_NOFOLLOW;
    int rc = sqlite3_open_v2(path, out, flags, NULL);
    free(path);
    sqlite3 *db = *out;
    if (rc != SQLITE_OK || sqlite3_busy_timeout(db, busy_ms) != SQLITE_OK ||
        !sql_exec(db, "PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL") ||
        !sql_exec(db, durable ? "PRAGMA synchronous=FULL" : "PRAGMA synchronous=NORMAL") ||
        !sql_exec(db, "BEGIN IMMEDIATE"))
        return false;
    if (migrate(db, root, steps, count) && sql_exec(db, "COMMIT")) return true;
    sql_exec(db, "ROLLBACK");
    return false;
}

#define OPEN(name, durable)                                                                                  \
    open_db(&s->name, root, name##_path, name##_steps, sizeof(name##_steps) / sizeof(*name##_steps), durable)
sqlite3 *open_agent_config(const char *root) {
    sqlite3 *db = NULL;
    if (root && *root && directory(root) &&
        open_db(&db, root, agent_path, agent_steps, sizeof(agent_steps) / sizeof(*agent_steps), true))
        return db;
    sqlite3_close(db);
    return NULL;
}

static char *journal_topics(void *data);
morph_state *morph_state_open(const char *root) {
    if (!root || !*root || !sqlite3_threadsafe() || !directory(root)) return NULL;
    char *dir;
    if (asprintf(&dir, "%s/journal", root) < 0) return NULL;
    bool ok = directory(dir);
    free(dir);
    if (!ok) return NULL;
    morph_state *s = calloc(1, sizeof(*s));
    if (!s) return NULL;
    if (OPEN(agent, true) && OPEN(journal, true) && OPEN(memory, false) && OPEN(usage, false)) return s;
    morph_state_close(s);
    return NULL;
}

void morph_state_close(morph_state *s) {
    if (!s) return;
    sqlite3_close(s->usage);
    sqlite3_close(s->memory);
    sqlite3_close(s->journal);
    sqlite3_close(s->agent);
    free(s->identity);
    free(s->soul);
    free(s);
}

// One suspended head per topic. DELETE RETURNING performs the claim
// atomically across processes, before the external action is dispatched.
static int approval(void *data, const char *topic, const char *record, bool consume) {
    sqlite3 *db = ((morph_state *)data)->agent;
    const char *sql = consume ? "DELETE FROM meta WHERE key='c.pending.'||?1 AND value=?2 RETURNING 1"
                              : "INSERT INTO meta(key,value) VALUES('c.pending.'||?1,?2) RETURNING 1";
    sqlite3_stmt *q = NULL;
    int result = -1;
    if (!sqlite3_prepare_v2(db, sql, -1, &q, NULL) && !sqlite3_bind_text(q, 1, topic, -1, SQLITE_STATIC) &&
        !sqlite3_bind_text(q, 2, record, -1, SQLITE_STATIC)) {
        int rc = sqlite3_step(q);
        if (rc == SQLITE_DONE)
            result = 0;
        else if (rc == SQLITE_ROW && sqlite3_step(q) == SQLITE_DONE)
            result = 1;
    }
    return sqlite3_finalize(q) == SQLITE_OK ? result : -1;
}

static bool recover(void *data, void *ctx, bool (*visit)(void *, const char *, const char *)) {
    sqlite3 *db = ((morph_state *)data)->agent;
    sqlite3_stmt *q = NULL;
    if (!sql_exec(db, "DELETE FROM meta WHERE key GLOB 'c.pending.*' AND "
                      "json_extract(value,'$.paused')<=unixepoch()-86400") ||
        sqlite3_prepare_v2(
            db, "SELECT substr(key,11),value FROM meta WHERE key GLOB 'c.pending.*' ORDER BY rowid", -1, &q,
            NULL))
        return false;
    int rc;
    while ((rc = sqlite3_step(q)) == SQLITE_ROW) {
        const char *topic = (const char *)sqlite3_column_text(q, 0),
                   *record = (const char *)sqlite3_column_text(q, 1);
        if (!topic || !record || !visit(ctx, topic, record)) break;
    }
    sqlite3_finalize(q);
    return rc == SQLITE_DONE;
}

static bool load_workspace(void *data, const char *name, char **path) {
    sqlite3 *db = ((morph_state *)data)->agent;
    sqlite3_stmt *q = NULL;
    bool ok = false;
    if (!sqlite3_prepare_v2(db,
                            "SELECT workspace_dir FROM workspace_attachments WHERE scope_key='console:'||?",
                            -1, &q, NULL) &&
        !sqlite3_bind_text(q, 1, name, -1, SQLITE_STATIC)) {
        int rc = sqlite3_step(q);
        ok = rc == SQLITE_DONE;
        if (rc == SQLITE_ROW) {
            const char *value = (const char *)sqlite3_column_text(q, 0);
            ok = value && strlen(value) == (size_t)sqlite3_column_bytes(q, 0) && (*path = strdup(value));
        }
    }
    sqlite3_finalize(q);
    return ok;
}
static bool save_workspace(void *data, const char *name, const char *path) {
    sqlite3 *db = ((morph_state *)data)->agent;
    char stamp[32];
    utc_now(stamp);
    char *sql =
        !path ? sqlite3_mprintf("DELETE FROM workspace_attachments WHERE scope_key='console:'||%Q", name)
              : sqlite3_mprintf(
                    "INSERT INTO workspace_attachments(scope_key,workspace_dir,updated_at) SELECT "
                    "'console:'||%Q,%Q,%Q WHERE %Q IS NOT NULL ON CONFLICT(scope_key) DO UPDATE SET "
                    "workspace_dir=excluded.workspace_dir,updated_at=excluded.updated_at;"
                    "INSERT INTO workspace_uses VALUES(%Q,%Q) ON CONFLICT(workspace_dir) DO UPDATE SET "
                    "used_at=excluded.used_at",
                    name, path, stamp, name, path, stamp);
    bool ok = sql && sql_exec(db, sql);
    sqlite3_free(sql);
    return ok;
}

bool morph_state_bind(morph_state *s, morph_config *cfg, morph_store *store) {
    if (!s || !cfg || !store || !read_identity(s, cfg)) return false;
    *store = (morph_store){.data = s,
                           .load = journal_load,
                           .event = journal_event,
                           .topics = journal_topics,
                           .topic = journal_topic};
    if (cfg->guard) {
        store->load_workspace = load_workspace;
        store->save_workspace = save_workspace;
        store->approval = approval;
        store->recover = recover;
    }
    cfg->report = record_usage;
    cfg->report_data = s;
    return true;
}

char *sqlite_topic_ids(sqlite3 *db, const char *sql) {
    sqlite3_stmt *q = NULL;
    char *out = NULL;
    if (!sqlite3_prepare_v2(db, sql, -1, &q, NULL) && sqlite3_step(q) == SQLITE_ROW) {
        const char *json = (const char *)sqlite3_column_text(q, 0);
        if (json) out = strdup(json);
    }
    sqlite3_finalize(q);
    return out;
}

static char *journal_topics(void *data) {
    morph_state *s = data;
    return sqlite_topic_ids(
        s->journal,
        "SELECT json_group_array(topic_id) FROM (SELECT topic_id FROM journal_events "
        "WHERE target='console' AND domain='task' AND audience IN ('','owner') AND topic_id<>'' "
        "AND type IN "
        "('task_upsert','task_update','task_replace','topic_upsert','topic_title_updated','topic_deleted') "
        "GROUP BY topic_id "
        "HAVING max(CASE WHEN type<>'topic_deleted' THEN seq ELSE 0 END)>"
        "max(CASE WHEN type='topic_deleted' THEN seq ELSE 0 END) ORDER BY max(seq) DESC LIMIT 512)");
}
