#include "cli.h"
#include "storage/state.h"
#include <errno.h>
#include <sys/stat.h>

// A malformed payload must never make a journal row eligible for folding.
static void event_json(sqlite3_context *ctx, int argc, sqlite3_value **argv) {
    (void)argc;
    char *json = raw_inflate(sqlite3_value_blob(argv[0]), sqlite3_value_bytes(argv[0]));
    yyjson_doc *doc = json ? yyjson_read(json, strlen(json), 0) : NULL;
    if (yyjson_is_obj(yyjson_doc_get_root(doc)))
        sqlite3_result_text(ctx, json, -1, free);
    else {
        free(json);
        sqlite3_result_null(ctx);
    }
    yyjson_doc_free(doc);
}

static bool expire(sqlite3 *db, const char *sql, int64_t cutoff) {
    sqlite3_stmt *q = NULL;
    bool ok = !sqlite3_prepare_v2(db, sql, -1, &q, NULL) && !sqlite3_bind_int64(q, 1, cutoff) &&
              sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    return ok;
}

// All candidates are selected and deleted under one writer transaction.
// Keep the newest sequence as a replay cursor, including during retention.
static bool compact_events(sqlite3 *db, const cli_options *o, int64_t now, char **deleted) {
    if (sqlite3_create_function(db, "event_json", 1, SQLITE_UTF8 | SQLITE_DETERMINISTIC | SQLITE_DIRECTONLY,
                                NULL, event_json, NULL, NULL))
        return false;
    sqlite3_stmt *q = NULL;
    bool ok = sql_exec(
        db, "CREATE TEMP TABLE removed AS SELECT target,topic_id,max(seq) AS last FROM journal_events "
            "WHERE domain='task' AND topic_id!='' GROUP BY target,topic_id HAVING type='topic_deleted';"
            "CREATE INDEX removed_key ON removed(target,topic_id);"
            "DELETE FROM journal_events AS e WHERE domain='task' AND EXISTS "
            "(SELECT 1 FROM removed r WHERE e.target=r.target AND e.topic_id=r.topic_id AND e.seq<r.last);"
            "WITH metadata AS (SELECT seq,max(seq) OVER(PARTITION BY target,topic_id) AS last FROM "
            "journal_events "
            "WHERE domain='task' AND topic_id!='' AND task_id='' AND type IN "
            "('topic_upsert','topic_title_updated','topic_tags_updated','topic_plugins_updated','topic_"
            "deleted')) "
            "DELETE FROM journal_events WHERE text='' AND seq IN (SELECT seq FROM metadata WHERE seq<last);"
            "WITH replaced AS MATERIALIZED (SELECT e.target,j.value AS id,max(e.seq) AS last FROM "
            "journal_events e,"
            "json_each(event_json(e.payload),'$.removed_task_ids') j WHERE e.domain='task' AND "
            "e.type='task_replace' "
            "AND j.type='text' AND j.value!='' GROUP BY e.target,j.value) "
            "DELETE FROM journal_events AS e WHERE e.domain='task' AND e.type!='task_replace' AND EXISTS "
            "(SELECT 1 FROM replaced r WHERE e.target=r.target AND e.task_id=r.id AND e.seq<r.last);"
            "WITH latest AS (SELECT target,task_id,max(seq) AS last FROM journal_events WHERE domain='task' "
            "AND task_id!='' GROUP BY target,task_id HAVING count(*)>1),"
            "fold AS (SELECT e.seq,event_json(e.payload) AS old,event_json(t.payload) AS final "
            "FROM latest l JOIN journal_events t ON t.seq=l.last JOIN journal_events e ON e.target=l.target "
            "AND e.task_id=l.task_id AND e.seq<l.last WHERE e.domain='task' AND e.type='task_update' AND "
            "e.text='') "
            "DELETE FROM journal_events WHERE seq IN (SELECT seq FROM fold WHERE old IS NOT NULL AND "
            "json_extract(final,'$.task.status') IN ('done','failed','canceled') AND "
            "json_extract(old,'$.topic') IS NULL "
            "AND (json_extract(old,'$.trigger') IS NULL OR json_extract(final,'$.trigger') IS NOT NULL));");
    if (ok && o->retention_ms)
        ok = expire(db,
                    "DELETE FROM journal_events WHERE domain='conversation' AND type='untriggered_inbound' "
                    "AND at_ms<? AND seq<(SELECT max(seq) FROM journal_events)",
                    now - o->retention_ms);
    if (ok)
        ok = !sqlite3_prepare_v2(db, "SELECT json_group_array(json_array(target,topic_id)) FROM removed", -1,
                                 &q, NULL) &&
             sqlite3_step(q) == SQLITE_ROW;
    if (ok) {
        const char *text = (const char *)sqlite3_column_text(q, 0);
        ok = text && (*deleted = strdup(text));
    }
    sqlite3_finalize(q);
    return ok;
}

static bool compact_agent(sqlite3 *db, const cli_options *o, int64_t now, const char *deleted) {
    if (deleted) {
        sqlite3_stmt *q = NULL;
        bool ok = !sqlite3_prepare_v2(db,
                                      "CREATE TEMP TABLE removed AS SELECT value->>0 AS runtime,value->>1 AS "
                                      "topic FROM json_each(?)",
                                      -1, &q, NULL) &&
                  !sqlite3_bind_text(q, 1, deleted, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
        sqlite3_finalize(q);
        if (!ok ||
            !sql_exec(db, "CREATE TEMP TABLE orphan AS SELECT c.conversation_key AS key FROM topic_contexts "
                          "c JOIN removed r "
                          "ON c.topic_id=r.topic AND (lower(c.runtime)=lower(r.runtime) OR (r.runtime!='' "
                          "AND c.conversation_key=r.runtime||':'||r.topic)) WHERE c.conversation_key!='';"
                          "DELETE FROM topic_contexts WHERE conversation_key IN (SELECT key FROM orphan);"
                          "DELETE FROM topic_context_snapshots WHERE conversation_key IN (SELECT key FROM "
                          "orphan UNION SELECT runtime||':'||topic FROM removed WHERE runtime!='');"))
            return false;
    }
    int64_t bus = now - 86400000LL * o->bus_days;
    return (!o->cold_days || expire(db,
                                    "UPDATE topic_context_snapshots SET request=NULL WHERE request IS NOT "
                                    "NULL AND captured_at!='' AND unixepoch(captured_at)<?",
                                    now / 1000 - 86400LL * o->cold_days)) &&
           (!o->bus_days ||
            (expire(db, "DELETE FROM contact_bus_inbox WHERE seen_at!='' AND unixepoch(seen_at)<?",
                    bus / 1000) &&
             expire(db,
                    "DELETE FROM contact_bus_outbox WHERE status IN ('sent','failed') AND updated_at!='' AND "
                    "unixepoch(updated_at)<?",
                    bus / 1000)));
}

int compact_state(const cli_options *o) {
    char stamp[32], *deleted = NULL;
    int64_t now = utc_now(stamp);
    int days = 0;
    if (o->config) {
        yyjson_doc *cfg = read_config(o->config);
        if (!cfg) return 1;
        V *v = yyjson_obj_get(yyjson_obj_get(yyjson_obj_get(yyjson_doc_get_root(cfg), "stats"), "llm_usage"),
                              "retention_days");
        if (yyjson_is_uint(v) && yyjson_get_uint(v) <= INT32_MAX) days = yyjson_get_uint(v);
        yyjson_doc_free(cfg);
    }
    bool ok = true;
    const char *files[] = {"journal/journal.db", "agent.db", "usage.db"};
    for (int i = 0; i < 3 && ok; i++) {
        char *path = state_path(o, files[i]);
        if (!path) {
            ok = false;
            break;
        }
        struct stat st;
        if (lstat(path, &st)) {
            ok = errno == ENOENT;
            free(path);
            continue;
        }
        sqlite3 *db = NULL;
        ok = S_ISREG(st.st_mode) &&
             !sqlite3_open_v2(path, &db, SQLITE_OPEN_READWRITE | SQLITE_OPEN_NOFOLLOW, NULL) &&
             !sqlite3_busy_timeout(db, 5000) && sql_exec(db, "PRAGMA foreign_keys=ON;BEGIN IMMEDIATE");
        free(path);
        if (ok && i == 0) ok = compact_events(db, o, now, &deleted);
        if (ok && i == 1) {
            ok = compact_agent(db, o, now, deleted);
            if (ok && !o->config) {
                int n = sql_scalar(db, "SELECT cast(value AS INTEGER) FROM settings WHERE "
                                       "path='stats.llm_usage.retention_days'");
                if (n > 0) days = n;
            }
        }
        if (ok && i == 2 && days > 0)
            ok = expire(db, "DELETE FROM llm_requests WHERE ts<?", now - 86400000LL * days);
        if (ok) ok = sql_exec(db, "COMMIT");
        if (ok) {
            int pages = sql_scalar(db, "PRAGMA page_count"), unused = sql_scalar(db, "PRAGMA freelist_count"),
                size = sql_scalar(db, "PRAGMA page_size");
            bool vacuum = o->force || (int64_t)unused * size >= 4194304 ||
                          (pages > 0 && o->ratio > 0 && unused >= pages * o->ratio);
            ok = pages >= 0 && unused >= 0 && size > 0 && (!vacuum || sql_exec(db, "VACUUM"));
            if (ok)
                printf("  %s: changed=%lld, vacuumed=%s\n", files[i], (long long)sqlite3_total_changes64(db),
                       vacuum ? "true" : "false");
        }
        if (!ok)
            fprintf(stderr, "cannot compact %s: %s\n", files[i], db ? sqlite3_errmsg(db) : "invalid file");
        sqlite3_close(db);
    }
    free(deleted);
    char *root = state_path(o, "");
    if (ok && root) printf("compacted %.*s\n", (int)strlen(root) - 1, root);
    free(root);
    return !ok;
}
