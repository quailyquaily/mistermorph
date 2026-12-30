#include "state.h"
#include <sys/random.h>

bool record_id(char id[41], const char *prefix) {
    unsigned char b[16];
    if (getrandom(b, sizeof(b), 0) != sizeof(b)) return false;
    b[6] = (b[6] & 15) | 64;
    b[8] = (b[8] & 63) | 128;
    return snprintf(id, 41, "%s%02x%02x%02x%02x-%02x%02x-%02x%02x-%02x%02x-%02x%02x%02x%02x%02x%02x", prefix,
                    b[0], b[1], b[2], b[3], b[4], b[5], b[6], b[7], b[8], b[9], b[10], b[11], b[12], b[13],
                    b[14], b[15]) == 40;
}

bool journal_event(void *data, const char *type, const char *task_json) {
    sqlite3 *db = ((morph_state *)data)->journal;
    char stamp[32], id[41];
    int64_t ms = utc_now(stamp);
    if (!record_id(id, "evt_")) return false;
    char *payload = NULL;
    bool metadata = eq(type, "topic_title_updated") || eq(type, "topic_deleted");
    const char *key = metadata ? "topic" : "task";
    if (asprintf(&payload, "{\"at\":\"%s\",\"target\":\"console\",\"%s\":%s}", stamp, key, task_json) < 0)
        return false;
    yyjson_doc *d = yyjson_read(payload, strlen(payload), 0);
    V *root = yyjson_doc_get_root(d), *task = yyjson_obj_get(root, key);
    const char *task_id = metadata ? "" : json_string(task, "id"),
               *topic = json_string(task, metadata ? "id" : "topic_id");
    if (eq(type, "task_replace")) {
        yyjson_mut_doc *editor = yyjson_doc_mut_copy(d, NULL);
        J *event = yyjson_mut_doc_get_root(editor);
        J *removed = yyjson_mut_obj_remove_key(get(event, "task"), "removed_task_ids");
        free(payload);
        payload = removed && yyjson_mut_obj_add_val(editor, event, "removed_task_ids", removed)
                      ? yyjson_mut_val_write(event, 0, NULL)
                      : NULL;
        yyjson_mut_doc_free(editor);
        if (!payload) {
            yyjson_doc_free(d);
            return false;
        }
    }
    char *text = index_text("task", type, root);
    size_t len = 0;
    void *blob = raw_deflate(payload, &len);
    const char *sql =
        "INSERT INTO journal_events(id,time,at_ms,domain,type,schema_version,trace_id,runtime,"
        "target,topic_id,task_id,audience,text,payload) VALUES(?1,?2,?3,'task',?4,1,?5,'console',"
        "'console',?6,?5,'',?7,?8)";
    sqlite3_stmt *q = NULL;
    bool ok = blob && text && task_id && topic && sqlite3_prepare_v2(db, sql, -1, &q, NULL) == SQLITE_OK &&
              !sqlite3_bind_text(q, 1, id, -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 2, stamp, -1, SQLITE_STATIC) && !sqlite3_bind_int64(q, 3, ms) &&
              !sqlite3_bind_text(q, 4, type, -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 5, task_id, -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 6, topic, -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 7, text, -1, SQLITE_STATIC) &&
              !sqlite3_bind_blob(q, 8, blob, (int)len, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    free(blob);
    free(text);
    free(payload);
    yyjson_doc_free(d);
    return ok;
}

// IDs are borrowed by the index, so retain them in the replay document.
static bool mark(yyjson_mut_doc *d, strmap *seen, const char *id) {
    if (!id || !*id) return false;
    if (map_slot(seen, id, "", false)) return true;
    const char *copy = yyjson_mut_get_str(yyjson_mut_strcpy(d, id));
    return copy && map_slot(seen, copy, "", true);
}

static bool prepend(yyjson_mut_doc *d, J *messages, const char *role, const char *text) {
    J *m = yyjson_mut_obj(d);
    return yyjson_mut_obj_add_str(d, m, "role", role) && yyjson_mut_obj_add_strcpy(d, m, "text", text) &&
           yyjson_mut_arr_prepend(messages, m);
}

// Replay newest revisions first. A replacement invalidates older records even
// when its own task has failed. Never expose trace or tool arguments as chat.
bool replay_event(yyjson_mut_doc *d, J *messages, strmap *seen, V *payload) {
    V *removed = yyjson_obj_get(payload, "removed_task_ids"), *item;
    size_t i, n;
    yyjson_arr_foreach(removed, i, n, item) {
        if (!mark(d, seen, yyjson_get_str(item))) return false;
    }
    V *task = yyjson_obj_get(payload, "task");
    const char *id = json_string(task, "id");
    if (!id || !*id || map_slot(seen, id, "", false)) return true;
    if (!mark(d, seen, id)) return false;
    if (!yyjson_equals_str(yyjson_obj_get(task, "status"), "done")) return true;
    V *final = yyjson_obj_get(yyjson_obj_get(task, "result"), "final");
    const char *input = json_string(task, "task"), *output = json_string(final, "output");
    char *json = NULL;
    V *value = yyjson_obj_get(final, "output");
    if (!output && value && !yyjson_is_null(value)) output = json = yyjson_val_write(value, 0, NULL);
    bool ok = !input || !output ||
              (prepend(d, messages, "assistant", output) && prepend(d, messages, "user", input));
    free(json);
    return ok;
}

bool journal_load(void *data, const char *topic, char **out) {
    sqlite3 *db = ((morph_state *)data)->journal;
    const char *sql = "SELECT type,payload FROM journal_events WHERE target='console' AND topic_id=?1 "
                      "AND domain='task' AND audience IN ('','owner') AND type IN "
                      "('task_upsert','task_update','task_replace','topic_deleted') ORDER BY seq DESC";
    *out = NULL;
    sqlite3_stmt *q = NULL;
    bool ok = sqlite3_prepare_v2(db, sql, -1, &q, NULL) == SQLITE_OK &&
              !sqlite3_bind_text(q, 1, topic, -1, SQLITE_STATIC);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *history = yyjson_mut_obj(d);
    yyjson_mut_obj_add_uint(d, history, "version", 1);
    J *messages = yyjson_mut_obj_add_arr(d, history, "messages");
    strmap seen = {0};
    while (ok && count(messages) < 512) {
        int rc = sqlite3_step(q);
        if (rc == SQLITE_DONE) break;
        if (rc != SQLITE_ROW) {
            ok = false;
            break;
        }
        if (eq((const char *)sqlite3_column_text(q, 0), "topic_deleted")) break;
        const void *blob = sqlite3_column_blob(q, 1);
        char *raw = raw_inflate(blob, sqlite3_column_bytes(q, 1));
        yyjson_doc *event = raw ? yyjson_read(raw, strlen(raw), 0) : NULL;
        size_t before = count(messages);
        ok = event && replay_event(d, messages, &seen, yyjson_doc_get_root(event));
        if (ok && count(messages) > before) {
            const char *id = json_string(yyjson_obj_get(yyjson_doc_get_root(event), "task"), "id");
            if (id) yyjson_mut_obj_add_strcpy(d, at(messages, 0), "task_id", id);
        }
        yyjson_doc_free(event);
        free(raw);
    }
    sqlite3_finalize(q);
    if (ok && count(messages)) ok = (*out = yyjson_mut_val_write(history, 0, NULL)) != NULL;
    free(seen.entries);
    yyjson_mut_doc_free(d);
    return ok;
}

// Read the last explicit metadata event. Later task events need not repeat
// the title, tags or icon. Do not carry metadata across a deletion.
char *journal_topic(void *data, const char *id) {
    sqlite3 *db = ((morph_state *)data)->journal;
    const char *sql =
        "WITH events AS (SELECT seq,type,time FROM journal_events WHERE target='console' AND domain='task' "
        "AND audience IN ('','owner') AND topic_id=?1), live AS (SELECT * FROM events WHERE seq>"
        "coalesce((SELECT max(seq) FROM events WHERE type='topic_deleted'),0)) "
        "SELECT (SELECT payload FROM journal_events WHERE seq=(SELECT max(seq) FROM live WHERE type IN "
        "('topic_upsert','topic_title_updated','topic_tags_updated','topic_plugins_updated','topic_coder_"
        "updated'))),"
        "min(time),max(time) FROM live HAVING count(*)>0";
    sqlite3_stmt *q = NULL;
    char *out = NULL;
    if (!sqlite3_prepare_v2(db, sql, -1, &q, NULL) && !sqlite3_bind_text(q, 1, id, -1, SQLITE_STATIC) &&
        sqlite3_step(q) == SQLITE_ROW) {
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        J *topic = NULL;
        if (sqlite3_column_type(q, 0) != SQLITE_NULL) {
            char *payload = raw_inflate(sqlite3_column_blob(q, 0), sqlite3_column_bytes(q, 0));
            yyjson_doc *doc = payload ? yyjson_read(payload, strlen(payload), 0) : NULL;
            V *v = yyjson_obj_get(yyjson_doc_get_root(doc), "topic");
            if (yyjson_is_obj(v) && eq(json_string(v, "id") ?: "", id)) topic = yyjson_val_mut_copy(d, v);
            yyjson_doc_free(doc);
            free(payload);
        } else {
            topic = yyjson_mut_obj(d);
            yyjson_mut_obj_add_str(d, topic, "id", id);
            yyjson_mut_obj_add_str(d, topic, "title", id);
            yyjson_mut_obj_add_str(d, topic, "created_at", (const char *)sqlite3_column_text(q, 1));
            yyjson_mut_obj_add_str(d, topic, "updated_at", (const char *)sqlite3_column_text(q, 2));
        }
        if (topic) out = yyjson_mut_val_write(topic, 0, NULL);
        yyjson_mut_doc_free(d);
    }
    sqlite3_finalize(q);
    return out;
}
