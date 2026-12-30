#include "cli.h"
#include "storage/state.h"
#include "src/transport.h"
#include <errno.h>
#include <sys/stat.h>
#include <strings.h>

enum { CONFIG, IDENTITY, SOUL, HEARTBEAT, ACTIVE, INACTIVE, CRON, NFILES };
static const char *names[NFILES] = {"config.yaml",  "persona/identity.yaml", "persona/soul.md",
                                    "HEARTBEAT.md", "contacts/ACTIVE.md",    "contacts/INACTIVE.md",
                                    "cron.yaml"};

static J *parse_markdown(yyjson_mut_doc *d, int kind, char *text) {
    char *p = text;
    while ((p = strstr(p, "<!--"))) {
        char *end = strstr(p + 4, "-->");
        if (!end) return NULL;
        memset(p, ' ', end + 3 - p);
        p = end + 3;
    }
    J *items = yyjson_mut_arr(d);
    char *next = text, *body = NULL, *title = NULL;
    bool fence = false;
    if (kind == HEARTBEAT) body = text;
    while (next) {
        char *line = next, *nl = strchr(line, '\n');
        next = nl ? nl + 1 : NULL;
        bool tick = !strncmp(line, "\x60\x60\x60", 3);
        if (kind != HEARTBEAT) {
            if (!tick) continue;
            if (!body) {
                if (!strncasecmp(line + 3, "yaml", 4) || !strncasecmp(line + 3, "yml", 3)) {
                    if (!next) return NULL;
                    body = next;
                }
                continue;
            }
            *line = 0;
            J *v = parse_value(d, body);
            if (!yyjson_mut_is_obj(v) || !*str(v, "contact_id") || !yyjson_mut_arr_append(items, v))
                return NULL;
            body = NULL;
            continue;
        }
        if (tick || !strncmp(line, "~~~", 3)) fence = !fence;
        bool heading = !fence && !strncmp(line, "## ", 3);
        if (heading) {
            *line = 0;
        } else {
            if (!title && *line == '#') memset(line, ' ', nl ? (size_t)(nl - line) : strlen(line));
            if (next) continue;
            line += strlen(line);
        }
        trim_task(body);
        if (title || *body) {
            bool off = title && !strncmp(title, "[off] ", 6);
            if (off) title += 6;
            J *w = yyjson_mut_arr_add_obj(d, items);
            yyjson_mut_obj_add_strcpy(d, w, "title", title && *title ? title : "Checklist");
            yyjson_mut_obj_add_strcpy(d, w, "instructions", body);
            yyjson_mut_obj_add_bool(d, w, "enabled", !off);
        }
        if (!next) {
            if (heading) {
                title = line + 3;
                trim_task(title);
                J *w = yyjson_mut_arr_add_obj(d, items);
                yyjson_mut_obj_add_strcpy(d, w, "title", title);
                yyjson_mut_obj_add_str(d, w, "instructions", "");
                yyjson_mut_obj_add_bool(d, w, "enabled", true);
            }
            break;
        }
        *nl = 0;
        title = line + 3;
        trim_task(title);
        body = next;
    }
    if (kind != HEARTBEAT && (body || (!count(items) && !strstr(text, " Contacts")))) return NULL;
    return items;
}

static J *parse_state(yyjson_mut_doc *d, int kind, char *text) {
    char *dest = text;
    for (char *src = text; *src; src++)
        if (*src != '\r' || src[1] != '\n') *dest++ = *src;
    *dest = 0;
    if (kind == SOUL) {
        if (!strncmp(text, "---\n", 4)) {
            char *end = strstr(text + 3, "\n---\n");
            if (!end) return NULL;
            *end = 0;
            J *front = parse_value(d, text + 4);
            text = eq(str(front, "status"), "draft") ? NULL : end + 5;
        }
        if (text) trim_task(text);
        return yyjson_mut_strcpy(d, text ?: "");
    }
    if (kind >= HEARTBEAT && kind <= INACTIVE) return parse_markdown(d, kind, text);
    J *v = *text ? parse_value(d, text) : yyjson_mut_obj(d);
    if (!yyjson_mut_is_obj(v)) return NULL;
    if (kind == IDENTITY && get(v, "name_alts") && !yyjson_mut_is_arr(get(v, "name_alts"))) return NULL;
    if (kind == CRON) {
        if (get(v, "version") && yyjson_mut_get_uint(get(v, "version")) != 1) return NULL;
        J *tasks = get(v, "tasks"), *task;
        if (!tasks && !yyjson_mut_obj_size(v)) tasks = yyjson_mut_arr(d);
        if (!yyjson_mut_is_arr(tasks)) return NULL;
        size_t i, n;
        each(tasks, i, n, task) {
            const char *id = str(task, "id");
            if (!*id || strpbrk(id, " \r\n\t") || !*str(task, "content") ||
                (*str(task, "at") && *str(task, "cron")) ||
                (*str(task, "coder") && *str(task, "llm_profile")))
                return NULL;
        }
        return tasks;
    }
    return v;
}

static bool apply_rows(sqlite3 *db, const char *sql, J *item) {
    char *json = yyjson_mut_val_write(item, 0, NULL);
    sqlite3_stmt *q = NULL;
    bool ok = json && !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
              !sqlite3_bind_text(q, 1, json, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    free(json);
    return ok;
}
#define STAMP "strftime('%Y-%m-%dT%H:%M:%SZ','now')"
static bool import_state(sqlite3 *db, J **items) {
    if (items[CONFIG] && !replace_settings(db, items[CONFIG])) return false;
    if (items[IDENTITY] &&
        !apply_rows(db,
                    "INSERT INTO identity(id,name,name_alts,creature,vibe,emoji,extra,updated_at,updated_by) "
                    "VALUES(1,"
                    "coalesce(?1->>'name',''),coalesce(?1->'name_alts','[]'),coalesce(?1->>'creature',''),"
                    "coalesce(?1->>'vibe',''),coalesce(?1->>'emoji',''),json_remove(?1,'$.name','$.name_alts'"
                    ",'$.creature','$.vibe','$.emoji')," STAMP
                    ",'import') ON CONFLICT(id) DO UPDATE SET "
                    "name=excluded.name,name_alts=excluded.name_alts,creature=excluded.creature,"
                    "vibe=excluded.vibe,emoji=excluded.emoji,extra=excluded.extra,updated_at=excluded."
                    "updated_at,updated_by='import'",
                    items[IDENTITY]))
        return false;
    if (items[SOUL] &&
        !apply_rows(db,
                    "INSERT INTO identity(id,soul,updated_at,updated_by) VALUES(1,json_extract(?1,'$')," STAMP
                    ",'import') "
                    "ON CONFLICT(id) DO UPDATE SET "
                    "soul=excluded.soul,updated_at=excluded.updated_at,updated_by='import'",
                    items[SOUL]))
        return false;
    if (items[HEARTBEAT]) {
        if (!sql_exec(db, "CREATE TEMP TABLE previous AS SELECT *,row_number() OVER(PARTITION BY title ORDER "
                          "BY position) AS rank FROM heartbeat_workflows;DELETE FROM heartbeat_workflows;") ||
            !apply_rows(
                db,
                "WITH w AS (SELECT key AS pos,value->>'title' AS title,value->>'instructions' AS "
                "steps,value->>'enabled' AS enabled,"
                "row_number() OVER(PARTITION BY value->>'title' ORDER BY key) AS rank FROM json_each(?1)) "
                "INSERT INTO "
                "heartbeat_workflows(id,position,title,instructions,enabled,created_at,updated_at) "
                "SELECT "
                "coalesce(p.id,lower(hex(randomblob(16)))),w.pos,w.title,w.steps,w.enabled,coalesce(p."
                "created_at," STAMP ")," STAMP " FROM w LEFT JOIN previous p USING(title,rank)",
                items[HEARTBEAT]))
            return false;
    }
    if (items[ACTIVE] && !sql_exec(db, "DELETE FROM contacts WHERE status='active'")) return false;
    if (items[INACTIVE] && !sql_exec(db, "DELETE FROM contacts WHERE status='inactive'")) return false;
    for (int i = ACTIVE; i <= INACTIVE; i++)
        if (items[i]) {
            const char *sql = "INSERT INTO "
                              "contacts(contact_id,status,kind,channel,nickname,paired,owner,cooldown_until,"
                              "last_interaction_at,created_at,updated_at) "
                              "SELECT "
                              "value->>'contact_id',?2,coalesce(value->>'kind','human'),coalesce(value->>'"
                              "channel',''),coalesce(value->>'nickname',''),"
                              "coalesce(value->>'paired',0),coalesce(value->>'owner',0),value->>'cooldown_"
                              "until',value->>'last_interaction_at'," STAMP "," STAMP " FROM json_each(?1)";
            sqlite3_stmt *q = NULL;
            char *json = yyjson_mut_val_write(items[i], 0, NULL);
            bool ok = json && !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
                      !sqlite3_bind_text(q, 1, json, -1, SQLITE_STATIC) &&
                      !sqlite3_bind_text(q, 2, i == ACTIVE ? "active" : "inactive", -1, SQLITE_STATIC) &&
                      sqlite3_step(q) == SQLITE_DONE;
            sqlite3_finalize(q);
            free(json);
            if (!ok ||
                !apply_rows(db,
                            "INSERT INTO contact_handles(contact_id,field,value,position) "
                            "SELECT c.value->>'contact_id',h.key,v.value,v.key FROM json_each(?1) "
                            "c,json_each(c.value) h,"
                            "json_each(CASE h.type WHEN 'array' THEN h.value ELSE json_array(h.value) END) v "
                            "WHERE h.key NOT IN "
                            "('contact_id','kind','channel','nickname','paired','owner','cooldown_until','"
                            "last_interaction_at','persona_brief','topic_preferences') AND v.value!=''",
                            items[i]))
                return false;
        }
    if (items[CRON] &&
        (!sql_exec(db, "DELETE FROM jobs") ||
         !apply_rows(db,
                     "INSERT INTO "
                     "jobs(id,position,title,enabled,at,cron,tz,content,chat_id,mention,llm_profile,coder,"
                     "workspace_dir,bash_env,triggers,uses,join_mode,created_at,updated_at) "
                     "SELECT "
                     "value->>'id',key,coalesce(value->>'title',''),coalesce(value->>'enabled',1),coalesce("
                     "value->>'at',''),coalesce(value->>'cron',''),"
                     "coalesce(value->>'tz',''),value->>'content',coalesce(value->>'chat_id',''),coalesce("
                     "value->>'mention',''),coalesce(value->>'llm_profile',''),"
                     "coalesce(value->>'coder',''),coalesce(value->>'workspace_dir',''),coalesce(value->'"
                     "bash_env','[]'),coalesce(value->'triggers','[]'),"
                     "coalesce(value->'uses','[]'),coalesce(value->>'join','')," STAMP "," STAMP
                     " FROM json_each(?1)",
                     items[CRON])))
        return false;
    return true;
}

static J *read_rows(sqlite3 *db, yyjson_mut_doc *d, int kind, const char *sql) {
    sqlite3_stmt *q = NULL;
    J *list = yyjson_mut_arr(d);
    bool ok = !sqlite3_prepare_v2(db, sql, -1, &q, NULL);
    if (ok && (kind == ACTIVE || kind == INACTIVE))
        ok = !sqlite3_bind_text(q, 1, kind == ACTIVE ? "active" : "inactive", -1, SQLITE_STATIC);
    while (ok) {
        int rc = sqlite3_step(q);
        if (rc == SQLITE_DONE) break;
        if (rc != SQLITE_ROW) {
            ok = false;
            break;
        }
        J *v = yyjson_mut_arr_add_obj(d, list);
        for (int i = 0; ok && i < sqlite3_column_count(q); i++) {
            const char *name = sqlite3_column_name(q, i), *text = (const char *)sqlite3_column_text(q, i);
            if (!text || !*text) continue;
            if (eq(name, "owner") || eq(name, "paired") || eq(name, "enabled"))
                ok = yyjson_mut_obj_add(v, yyjson_mut_strcpy(d, name),
                                        yyjson_mut_bool(d, sqlite3_column_int(q, i) != 0));
            else if (eq(name, "name_alts") || eq(name, "bash_env") || eq(name, "triggers") ||
                     eq(name, "uses") || eq(name, "extra")) {
                yyjson_doc *raw = yyjson_read(text, strlen(text), 0);
                V *root = yyjson_doc_get_root(raw);
                if (eq(name, "extra")) {
                    size_t j, n;
                    V *key, *item;
                    ok = yyjson_is_obj(root);
                    yyjson_obj_foreach(root, j, n, key, item) {
                        J *val = yyjson_val_mut_copy(d, item);
                        if (yyjson_is_arr(item) && !strstr(yyjson_get_str(key), "_ids") && kind != IDENTITY)
                            val = at(val, 0);
                        if (!yyjson_mut_obj_add(v, yyjson_val_mut_copy(d, key), val)) ok = false;
                    }
                } else
                    ok = yyjson_is_arr(root) &&
                         yyjson_mut_obj_add(v, yyjson_mut_strcpy(d, name), yyjson_val_mut_copy(d, root));
                yyjson_doc_free(raw);
            } else
                ok = yyjson_mut_obj_add(v, yyjson_mut_strcpy(d, name), yyjson_mut_strcpy(d, text));
        }
    }
    sqlite3_finalize(q);
    return ok ? list : NULL;
}

static bool export_state(sqlite3 *db, yyjson_mut_doc *d, J **items) {
    J *persona = read_rows(db, d, IDENTITY,
                           "SELECT name,name_alts,creature,vibe,emoji,extra FROM identity WHERE id=1");
    J *soul = read_rows(db, d, SOUL, "SELECT soul FROM identity WHERE id=1");
    if (!persona || !soul) return false;
    items[IDENTITY] = at(persona, 0);
    if (items[IDENTITY]) items[SOUL] = yyjson_mut_strcpy(d, str(at(soul, 0), "soul"));
    items[HEARTBEAT] = read_rows(
        db, d, HEARTBEAT, "SELECT title,instructions,enabled FROM heartbeat_workflows ORDER BY position");
    for (int i = ACTIVE; i <= INACTIVE; i++)
        items[i] = read_rows(
            db, d, i,
            "SELECT c.contact_id,nickname,kind,channel,paired,owner,cooldown_until,last_interaction_at,"
            "(SELECT json_group_object(field,json(vals)) FROM (SELECT field,json_group_array(value ORDER BY "
            "position) AS vals FROM contact_handles h "
            "WHERE h.contact_id=c.contact_id GROUP BY field)) AS extra FROM contacts c WHERE status=? ORDER "
            "BY c.contact_id");
    J *jobs = read_rows(db, d, CRON,
                        "SELECT "
                        "id,title,enabled,at,cron,tz,content,chat_id,mention,llm_profile,coder,workspace_dir,"
                        "bash_env,triggers,uses,join_mode AS \"join\" FROM jobs ORDER BY position");
    if (!items[HEARTBEAT] || !items[ACTIVE] || !items[INACTIVE] || !jobs) return false;
    items[CRON] = yyjson_mut_obj(d);
    return yyjson_mut_obj_add_int(d, items[CRON], "version", 1) &&
           yyjson_mut_obj_add_val(d, items[CRON], "tasks", jobs);
}

static char *render_state(int kind, J *item) {
    if (kind == SOUL) return strdup(yyjson_mut_get_str(item));
    if (kind < HEARTBEAT || kind == CRON) return encode_config(item, false);
    const char *head = kind == HEARTBEAT ? "# Heartbeat Checklist\n"
                       : kind == ACTIVE  ? "# Active Contacts\n"
                                         : "# Inactive Contacts\n";
    char *text = strdup(head);
    size_t len = strlen(head), i, n;
    J *row;
    each(item, i, n, row) {
        char *part = NULL;
        if (kind == HEARTBEAT) {
            if (asprintf(&part, "\n## %s%s\n\n%s\n", yyjson_mut_get_bool(get(row, "enabled")) ? "" : "[off] ",
                         str(row, "title"), str(row, "instructions")) < 0)
                part = NULL;
        } else {
            char *yaml = encode_config(row, false);
            if (yaml && asprintf(&part, "\n## %s\n\n\x60\x60\x60yaml\n%s\x60\x60\x60\n",
                                 str(row, "contact_id"), yaml) < 0)
                part = NULL;
            free(yaml);
        }
        bool ok = text && part && append_text(&text, &len, part, strlen(part));
        free(part);
        if (!ok) {
            free(text);
            return NULL;
        }
    }
    return text;
}

int state_files(cli_options *o) {
    bool load = eq(o->command, "state import");
    if (o->nargs != 1 || !*o->args[0] || eq(o->args[0], ".")) {
        fprintf(stderr, "state import/export requires a folder\n");
        return 1;
    }
    struct stat st;
    if ((load && (lstat(o->args[0], &st) || !S_ISDIR(st.st_mode))) ||
        (!load && !ensure_directory(o->args[0])))
        return 1;
    char *root = state_path(o, ""), *paths[NFILES] = {0};
    if (!root) return 1;
    root[strlen(root) - 1] = 0;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *items[NFILES] = {0};
    bool ok = d != NULL, any = false;
    for (int i = 0; ok && i < NFILES; i++) {
        if (asprintf(&paths[i], "%s/%s", o->args[0], names[i]) < 0) {
            paths[i] = NULL;
            ok = false;
            break;
        }
        if (!load) continue;
        if (lstat(paths[i], &st)) {
            ok = errno == ENOENT;
            continue;
        }
        char *text = S_ISREG(st.st_mode) ? read_document(paths[i]) : NULL;
        items[i] = text ? parse_state(d, i, text) : NULL;
        free(text);
        if (!items[i]) {
            fprintf(stderr, "invalid state file: %s\n", names[i]);
            ok = false;
        }
        any = true;
    }
    if (load && !any) ok = false;
    if (!load && ok) {
        bool missing = false;
        yyjson_doc *cfg = o->config ? read_config(o->config) : load_settings(root, &missing);
        if (cfg)
            items[CONFIG] = yyjson_val_mut_copy(d, yyjson_doc_get_root(cfg));
        else
            ok = missing;
        yyjson_doc_free(cfg);
    }
    sqlite3 *db = ok ? open_agent_config(root) : NULL;
    if (ok) ok = db && sql_exec(db, load ? "BEGIN IMMEDIATE" : "BEGIN");
    if (ok && load) {
        J *cfg = items[CONFIG];
        if (o->config) items[CONFIG] = NULL;
        ok = import_state(db, items);
        if (ok && o->config && cfg) {
            cli_options copy = *o;
            copy.command = "config import";
            copy.args[0] = paths[CONFIG];
            copy.nargs = 1;
            ok = !admin_command(&copy);
        }
        items[CONFIG] = cfg;
    } else if (ok)
        ok = export_state(db, d, items);
    if (ok) ok = sql_exec(db, "COMMIT");
    if (!ok && db) {
        fprintf(stderr, "state transaction failed: %s\n", sqlite3_errmsg(db));
        sql_exec(db, "ROLLBACK");
    }
    sqlite3_close(db);
    for (int i = 0; i < NFILES; i++) {
        if (ok && items[i]) {
            if (!load) {
                char *text = render_state(i, items[i]);
                ok = text && write_atomic(paths[i], text, 0600);
                free(text);
            }
            if (ok) puts(names[i]);
        }
        free(paths[i]);
    }
    yyjson_mut_doc_free(d);
    free(root);
    return !ok;
}
