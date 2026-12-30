#include "state.h"
#include <ctype.h>

static bool slug(const char *name) {
    if (!name || !*name || strlen(name) > 64) return false;
    for (const char *p = name; *p; p++) {
        if (*p == '-' && p != name && p[1] && p[1] != '-') continue;
        if ((*p < 'a' || *p > 'z') && (*p < '0' || *p > '9')) return false;
    }
    return true;
}

// Match internal/memories.checkWrite. The caller supplies the audience,
// never accept it from model-generated arguments.
const char *memory_rule(V *v, const char *audience, bool speaker_owner) {
    const char *subject = json_string(v, "subject"), *name = json_string(v, "name"),
               *type = json_string(v, "type");
    const char *desc = json_string(v, "description"), *body = json_string(v, "body"),
               *visibility = json_string(v, "visibility");
    if (!subject || !*subject) subject = audience;
    if (!subject || !type || !slug(name) || !desc || !*desc || strpbrk(desc, "\r\n") || !body || !*body ||
        strlen(body) > 4096 || yyjson_arr_size(yyjson_obj_get(v, "source_events")) > 20)
        return NULL;
    unsigned runes = 0;
    for (const char *p = desc; *p; p++)
        if ((*p & 0xc0) != 0x80) runes++;
    if (runes > 200 ||
        (!eq(type, "context") && !eq(type, "person") && !eq(type, "feedback") && !eq(type, "reference")))
        return NULL;
    if (visibility && *visibility && !eq(visibility, "private") && !eq(visibility, "public") &&
        !eq(visibility, "conversation"))
        return NULL;
    bool contact = !strncmp(subject, "contact:", 8) && subject[8];
    bool group = !strncmp(subject, "conversation:", 13) && subject[13];
    if (!contact && !group && !eq(subject, "general") && !eq(subject, "owner")) return NULL;
    bool here = eq(subject, audience);
    if (eq(audience, "owner")) return visibility && *visibility ? visibility : "private";
    if (!strncmp(audience, "contact:", 8)) {
        if (!contact || (!here && eq(type, "feedback"))) return NULL;
        return here && visibility && *visibility ? visibility : "private";
    }
    if (!strncmp(audience, "conversation:", 13)) {
        if ((!here && !contact) || (eq(type, "feedback") && (!here || !speaker_owner))) return NULL;
        return visibility && eq(visibility, "private") ? "private" : "conversation";
    }
    return NULL;
}

static char *memory_save(morph_run *r, const char *args, void *data) {
    sqlite3 *db = ((morph_state *)data)->memory;
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    V *v = yyjson_doc_get_root(d);
    char stamp[32], id[41];
    utc_now(stamp);
    V *sources = yyjson_obj_get(v, "source_events");
    char *events = sources ? yyjson_val_write(sources, 0, NULL) : strdup("[]");
    const char *subject = json_string(v, "subject");
    const char *values[] = {id,
                            subject && *subject ? subject : "owner",
                            json_string(v, "name"),
                            json_string(v, "type"),
                            json_string(v, "description"),
                            json_string(v, "body"),
                            memory_rule(v, "owner", true),
                            stamp,
                            r->task_id ?: "",
                            events};
    const char *sql =
        "INSERT INTO memories(id,subject,name,type,description,body,visibility,learned_in,"
        "created_at,updated_at,updated_by_task,source_events) SELECT ?1,?2,?3,?4,?5,?6,?7,'owner',?8,?8,?9,"
        "(SELECT json_group_array(trim(value)) FROM json_each(?10) WHERE type='text' AND trim(value)!='') "
        "WHERE EXISTS(SELECT 1 FROM memories WHERE subject=?2 AND name=?3 AND learned_in='owner') OR "
        "((SELECT count(*) FROM memories WHERE subject=?2 AND learned_in='owner')<64 AND "
        "(SELECT count(*) FROM memories WHERE learned_in='owner')<256) "
        "ON CONFLICT(subject,learned_in,name) DO UPDATE SET "
        "type=excluded.type,description=excluded.description,"
        "body=excluded.body,visibility=excluded.visibility,updated_at=excluded.updated_at,"
        "updated_by_task=excluded.updated_by_task,source_events=excluded.source_events,told_by='' "
        "RETURNING json_object('status',CASE WHEN id=?1 THEN 'created' ELSE 'replaced' END,"
        "'id',id,'subject',subject,'name',name,'visibility',visibility,'notes',NULL)";
    sqlite3_stmt *q = NULL;
    sqlite3_mutex *mutex = sqlite3_db_mutex(db);
    sqlite3_mutex_enter(mutex);
    bool begun =
        values[6] && events && (!sources || yyjson_is_arr(sources)) && sql_exec(db, "BEGIN IMMEDIATE");
    bool ok = begun && record_id(id, "mem_") && !sqlite3_prepare_v2(db, sql, -1, &q, NULL);
    for (int i = 0; ok && i < 10; i++) ok = !sqlite3_bind_text(q, i + 1, values[i], -1, SQLITE_STATIC);
    char *out = NULL;
    if (ok && sqlite3_step(q) == SQLITE_ROW) out = strdup((const char *)sqlite3_column_text(q, 0));
    ok = sqlite3_finalize(q) == SQLITE_OK && out;
    if (ok) {
        const char *review =
            "INSERT INTO memory_review(audience,turns_since_save,updated_at) VALUES('owner',0,?) "
            "ON CONFLICT(audience) DO UPDATE SET turns_since_save=0,updated_at=excluded.updated_at";
        q = NULL;
        ok = !sqlite3_prepare_v2(db, review, -1, &q, NULL) &&
             !sqlite3_bind_text(q, 1, stamp, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
        sqlite3_finalize(q);
    }
    if (!ok || !sql_exec(db, "COMMIT")) {
        if (begun) sql_exec(db, "ROLLBACK");
        free(out);
        out = NULL;
    }
    sqlite3_mutex_leave(mutex);
    free(events);
    yyjson_doc_free(d);
    return out ?: strdup("invalid memory or save failed");
}

static char *memory_forget(morph_run *r, const char *args, void *data) {
    (void)r;
    sqlite3 *db = ((morph_state *)data)->memory;
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    const char *id = json_string(yyjson_doc_get_root(d), "id");
    sqlite3_stmt *q = NULL;
    char *out = NULL;
    if (id && *id &&
        !sqlite3_prepare_v2(db, "DELETE FROM memories WHERE id=? RETURNING json_object('forgotten',id)", -1,
                            &q, NULL) &&
        !sqlite3_bind_text(q, 1, id, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_ROW)
        out = strdup((const char *)sqlite3_column_text(q, 0));
    if (sqlite3_finalize(q) != SQLITE_OK) {
        free(out);
        out = NULL;
    }
    yyjson_doc_free(d);
    return out ?: strdup("memory not found or delete failed");
}

bool morph_state_install_memory(morph_engine *e, morph_state *s) {
    e->recall = recall_memory;
    e->recall_data = s;
    return register_builtin(e, "memory_save", memory_save, s, false, false) &&
           register_builtin(e, "memory_forget", memory_forget, s, false, false) &&
           register_builtin(e, "memory_search", memory_search, s, false, false) &&
           register_builtin(e, "journal_read", journal_read, s, false, false) &&
           register_builtin(e, "journal_search", journal_search, s, false, false);
}
