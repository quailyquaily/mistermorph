#include "state.h"

// Trigrams cannot match one- or two-rune words. Keep these as literal
// substring filters and quote each longer word separately for FTS5.
static bool bind_words(sqlite3_stmt *q, const char *query) {
    char *copy = strdup(query ?: "");
    if (!copy) return false;
    sqlite3_str *fts = sqlite3_str_new(NULL);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *shorts = yyjson_mut_arr(d);
    char *p = copy, *word;
    bool ok = shorts != NULL;
    while (ok && (word = strsep(&p, " \t\n\r\v\f"))) {
        if (!*word) continue;
        int n = 0;
        for (char *s = word; *s && n < 3; s++)
            if ((*s & 0xc0) != 0x80) n++;
        if (n < 3)
            ok = yyjson_mut_arr_add_str(d, shorts, word);
        else
            sqlite3_str_appendf(fts, " \"%w\"", word);
    }
    ok = ok && !sqlite3_str_errcode(fts);
    int len = sqlite3_str_length(fts);
    char *match = sqlite3_str_finish(fts), *json = yyjson_mut_val_write(shorts, 0, NULL);
    ok = ok && json && (!len || match) && !sqlite3_bind_text(q, 1, match ?: "", -1, SQLITE_TRANSIENT) &&
         !sqlite3_bind_text(q, 2, json, -1, SQLITE_TRANSIENT);
    free(json);
    sqlite3_free(match);
    yyjson_mut_doc_free(d);
    free(copy);
    return ok;
}

static char *page(sqlite3_stmt *q, const char *name, int limit) {
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, root, name);
    bool ok = items != NULL, more = false;
    while (ok) {
        int rc = sqlite3_step(q);
        if (rc == SQLITE_DONE) break;
        if (rc != SQLITE_ROW) {
            ok = false;
            break;
        }
        if (!limit--) {
            more = true;
            break;
        }
        const char *row = (const char *)sqlite3_column_text(q, 0);
        ok = row && yyjson_mut_arr_append(items, yyjson_mut_rawcpy(d, row));
    }
    char *out =
        ok && yyjson_mut_obj_add_bool(d, root, "has_more", more) ? yyjson_mut_val_write(root, 0, NULL) : NULL;
    yyjson_mut_doc_free(d);
    return out;
}

char *memory_search(morph_run *r, const char *args, void *data) {
    (void)r;
    sqlite3 *db = ((morph_state *)data)->memory;
    const char *sql =
        "SELECT "
        "json_patch(json_object('id',id,'subject',subject,'name',name,'type',type,'description',description,"
        "'body',body,'visibility',visibility,'updated_at',updated_at),json_object('told_by',nullif(told_by,''"
        "))) "
        "FROM memories WHERE (?1='' OR rowid IN (SELECT rowid FROM memory_text WHERE memory_text MATCH ?1)) "
        "AND NOT EXISTS(SELECT 1 FROM json_each(?2) WHERE instr(lower(name||' '||description||' "
        "'||body),lower(value))=0) "
        "AND (?3='' OR subject=?3) AND (?4='' OR type=?4) ORDER BY updated_at DESC,id LIMIT ?5";
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    V *v = yyjson_doc_get_root(d);
    int64_t n = yyjson_get_sint(yyjson_obj_get(v, "limit"));
    int limit = n <= 0 ? 10 : n > 50 ? 50 : (int)n;
    sqlite3_stmt *q = NULL;
    bool ok = yyjson_is_obj(v) && !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
              bind_words(q, json_string(v, "query")) &&
              !sqlite3_bind_text(q, 3, json_string(v, "subject") ?: "", -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 4, json_string(v, "type") ?: "", -1, SQLITE_STATIC) &&
              !sqlite3_bind_int(q, 5, limit + 1);
    char *out = ok ? page(q, "memories", limit) : NULL;
    sqlite3_finalize(q);
    yyjson_doc_free(d);
    return out;
}

char *search_events(morph_state *state, const char *query, const char *domain, const char *since,
                    const char *until, const char *ids, int limit, bool console) {
    const char *sql =
        "SELECT CASE WHEN ?8 THEN json_object('seq',seq,'id',id,'time',time,'domain',domain,'type',type,"
        "'audience',audience,'text',text,'trace',json_object('trace_id',trace_id,'runtime',runtime,'target',"
        "target,'topic_id',topic_id,'task_id',task_id)) ELSE "
        "json_patch(json_object('seq',seq,'id',id,'time',time,'domain',domain,'type',type,"
        "'text',CASE WHEN length(text)>300 THEN substr(text,1,300)||'…' ELSE text END),"
        "json_object('task_id',nullif(task_id,''))) END FROM journal_events WHERE text!='' "
        "AND (?1='' OR seq IN (SELECT rowid FROM journal_text WHERE journal_text MATCH ?1)) "
        "AND NOT EXISTS(SELECT 1 FROM json_each(?2) WHERE instr(lower(text),lower(value))=0) "
        "AND (?3='' OR domain=?3) AND (?4='' OR at_ms>=round(unixepoch(?4,'subsec')*1000)) "
        "AND (?5='' OR at_ms<round(unixepoch(?5,'subsec')*1000)) "
        "AND (?7='' OR instr(','||?7||',',','||id||',')>0) ORDER BY seq DESC LIMIT ?6";
    sqlite3_stmt *q = NULL;
    bool ok = !sqlite3_prepare_v2(state->journal, sql, -1, &q, NULL) && bind_words(q, query) &&
              !sqlite3_bind_text(q, 3, domain ?: "", -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 4, since ?: "", -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 5, until ?: "", -1, SQLITE_STATIC) &&
              !sqlite3_bind_int(q, 6, limit + 1) && !sqlite3_bind_text(q, 7, ids ?: "", -1, SQLITE_STATIC) &&
              !sqlite3_bind_int(q, 8, console);
    char *out = ok ? page(q, "events", limit) : NULL;
    sqlite3_finalize(q);
    return out;
}

char *journal_search(morph_run *r, const char *args, void *data) {
    (void)r;
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    V *v = yyjson_doc_get_root(d);
    int64_t n = yyjson_get_sint(yyjson_obj_get(v, "limit"));
    char *out = yyjson_is_obj(v) ? search_events(data, json_string(v, "query"), json_string(v, "domain"),
                                                 json_string(v, "since"), json_string(v, "until"), NULL,
                                                 n <= 0    ? 20
                                                 : n > 100 ? 100
                                                           : (int)n,
                                                 false)
                                 : NULL;
    yyjson_doc_free(d);
    return out;
}

char *journal_read(morph_run *r, const char *args, void *data) {
    (void)r;
    sqlite3 *db = ((morph_state *)data)->journal;
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    int64_t seq = yyjson_get_sint(yyjson_obj_get(yyjson_doc_get_root(d), "seq"));
    yyjson_doc_free(d);
    sqlite3_stmt *q = NULL;
    char *out = NULL;
    const char *sql = "SELECT id,time,domain,type,task_id,payload FROM journal_events WHERE seq=?";
    if (seq > 0 && !sqlite3_prepare_v2(db, sql, -1, &q, NULL) && !sqlite3_bind_int64(q, 1, seq) &&
        sqlite3_step(q) == SQLITE_ROW) {
        char *payload = raw_inflate(sqlite3_column_blob(q, 5), sqlite3_column_bytes(q, 5));
        if (payload) {
            size_t n = strlen(payload);
            if (n > 8192) {
                size_t end = 8192;
                while (end && (payload[end] & 0xc0) == 0x80) end--;
                payload[end] = 0;
            }
            yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
            J *obj = yyjson_mut_obj(doc);
            bool ok = yyjson_mut_obj_add_sint(doc, obj, "seq", seq) &&
                      yyjson_mut_obj_add_str(doc, obj, "payload", payload) &&
                      yyjson_mut_obj_add_bool(doc, obj, "truncated", n > 8192);
            for (int i = 0; ok && i < 5; i++)
                ok = yyjson_mut_obj_add_str(doc, obj, sqlite3_column_name(q, i),
                                            (const char *)sqlite3_column_text(q, i) ?: "");
            if (ok) out = yyjson_mut_val_write(obj, 0, NULL);
            yyjson_mut_doc_free(doc);
            free(payload);
        }
    }
    sqlite3_finalize(q);
    return out ?: strdup("journal event not found");
}

// Automatic recall only uses owner records. Quote terms, never interpret
// task text as a MATCH expression. Leave explicit search semantics unchanged.
char *recall_memory(void *data, const char *text) {
    sqlite3 *db = ((morph_state *)data)->memory;
    char *input = strndup(text, 2048), *cursor = input, *word;
    if (!input) return NULL;
    sqlite3_str *query = sqlite3_str_new(NULL);
    int terms = 0;
    while (terms < 16 && (word = strsep(&cursor, " \r\n\t.,:;!?()[]{}\""))) {
        int runes = 0;
        for (char *p = word; *p; p++)
            if ((*p & 0xc0) != 0x80) runes++;
        if (runes < 3 || runes > 64) continue;
        sqlite3_str_appendf(query, "%s\"%w\"", terms ? " OR " : "", word);
        terms++;
    }
    free(input);
    char *match = sqlite3_str_finish(query), *answer = NULL;
    if (!match || !terms) {
        sqlite3_free(match);
        return NULL;
    }
    sqlite3_stmt *q = NULL;
    const char *sql =
        "SELECT json_group_array(json_object('name',name,'description',description,'body',body)) FROM "
        "(SELECT substr(m.name,1,128) name,substr(m.description,1,256) description,substr(m.body,1,768) body "
        "FROM memory_text JOIN memories m ON m.rowid=memory_text.rowid WHERE memory_text MATCH ? AND "
        "m.learned_in='owner' "
        "ORDER BY bm25(memory_text,5,2,1),m.updated_at DESC,m.id LIMIT 4)";
    if (!sqlite3_prepare_v2(db, sql, -1, &q, NULL) && !sqlite3_bind_text(q, 1, match, -1, SQLITE_TRANSIENT) &&
        sqlite3_step(q) == SQLITE_ROW) {
        const char *result = (const char *)sqlite3_column_text(q, 0);
        if (result && !eq(result, "[]")) answer = strdup(result);
    }
    sqlite3_finalize(q);
    sqlite3_free(match);
    return answer;
}
