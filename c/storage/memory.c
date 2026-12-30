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

static char *save(morph_run *r, const char *args, void *data) {
    sqlite3 *db = ((morph_state *)data)->memory;
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    V *v = yyjson_doc_get_root(d);
    char stamp[32], id[41];
    utc_now(stamp);
    const char *values[] = {id,
                            json_string(v, "subject"),
                            json_string(v, "name"),
                            json_string(v, "type"),
                            json_string(v, "description"),
                            json_string(v, "body"),
                            memory_rule(v, "owner", true),
                            stamp,
                            r->task_id ?: ""};
    const char *sql =
        "INSERT INTO memories(id,subject,name,type,description,body,visibility,learned_in,"
        "created_at,updated_at,updated_by_task) SELECT ?1,?2,?3,?4,?5,?6,?7,'owner',?8,?8,?9 "
        "WHERE EXISTS(SELECT 1 FROM memories WHERE subject=?2 AND name=?3 AND learned_in='owner') OR "
        "((SELECT count(*) FROM memories WHERE subject=?2 AND learned_in='owner')<64 AND "
        "(SELECT count(*) FROM memories WHERE learned_in='owner')<256) "
        "ON CONFLICT(subject,learned_in,name) DO UPDATE SET "
        "type=excluded.type,description=excluded.description,"
        "body=excluded.body,visibility=excluded.visibility,updated_at=excluded.updated_at,"
        "updated_by_task=excluded.updated_by_task,source_events='[]' RETURNING id";
    sqlite3_stmt *q = NULL;
    bool ok = values[6] && record_id(id, "mem_") && !sqlite3_prepare_v2(db, sql, -1, &q, NULL);
    for (int i = 0; ok && i < 9; i++) ok = !sqlite3_bind_text(q, i + 1, values[i], -1, SQLITE_STATIC);
    char *out = NULL;
    if (ok && sqlite3_step(q) == SQLITE_ROW) out = strdup((const char *)sqlite3_column_text(q, 0));
    if (sqlite3_finalize(q) != SQLITE_OK) {
        free(out);
        out = NULL;
    }
    yyjson_doc_free(d);
    return out ?: strdup("invalid memory or save failed");
}

static char *search(morph_run *r, const char *args, void *data) {
    (void)r;
    sqlite3 *db = ((morph_state *)data)->memory;
    yyjson_doc *d = yyjson_read(args, strlen(args), 0);
    const char *term = json_string(yyjson_doc_get_root(d), "query");
    const char *sql =
        "SELECT json_object('id',id,'subject',subject,'name',name,'type',type,'description',description,"
        "'body',body,'visibility',visibility,'learned_in',learned_in) FROM memories WHERE "
        "(length(?1)<3 AND instr(lower(name||char(10)||description||char(10)||body),lower(?1))>0) OR "
        "(length(?1)>=3 AND rowid IN (SELECT rowid FROM memory_text WHERE memory_text MATCH "
        "char(34)||replace(?1,char(34),char(34)||char(34))||char(34))) ORDER BY updated_at DESC LIMIT 10";
    sqlite3_stmt *q = NULL;
    bool ok = term && *term && !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
              !sqlite3_bind_text(q, 1, term, -1, SQLITE_STATIC);
    yyjson_mut_doc *results = yyjson_mut_doc_new(NULL);
    J *items = yyjson_mut_arr(results);
    while (ok) {
        int rc = sqlite3_step(q);
        if (rc == SQLITE_DONE) break;
        ok =
            rc == SQLITE_ROW &&
            yyjson_mut_arr_append(items, yyjson_mut_rawcpy(results, (const char *)sqlite3_column_text(q, 0)));
    }
    char *out = ok ? yyjson_mut_val_write(items, 0, NULL) : NULL;
    sqlite3_finalize(q);
    yyjson_mut_doc_free(results);
    yyjson_doc_free(d);
    return out;
}

bool morph_state_install_memory(morph_engine *e, morph_state *s) {
    static const char schema[] = "{\"type\":\"object\",\"properties\":{\"subject\":{\"type\":\"string\"},"
                                 "\"name\":{\"type\":\"string\"},\"type\":{\"enum\":[\"person\",\"feedback\","
                                 "\"context\",\"reference\"]},"
                                 "\"description\":{\"type\":\"string\"},\"body\":{\"type\":\"string\"},"
                                 "\"visibility\":{\"enum\":[\"private\",\"conversation\",\"public\"]}},"
                                 "\"required\":[\"subject\",\"name\",\"type\",\"description\",\"body\"]}";
    return morph_register(e,
                          (morph_tool){.definition = {.name = "memory_search",
                                                      .description = "Find saved owner memories",
                                                      .parameters_json =
                                                          "{\"type\":\"object\",\"properties\":{\"query\":{"
                                                          "\"type\":\"string\"}},\"required\":[\"query\"]}"},
                                       .execute = search,
                                       .data = s}) &&
           morph_register(
               e, (morph_tool){.definition = {.name = "memory_save",
                                              .description =
                                                  "Save a fact for owner or general using a kebab-case name",
                                              .parameters_json = schema},
                               .execute = save,
                               .data = s});
}
