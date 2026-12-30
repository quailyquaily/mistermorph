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

static J *job_list(yyjson_mut_doc *d, J *v) {
    if (get(v, "version") && yyjson_mut_get_uint(get(v, "version")) != 1) return NULL;
    J *tasks = get(v, "tasks"), *task;
    if (!tasks && !yyjson_mut_obj_size(v)) tasks = yyjson_mut_arr(d);
    if (!yyjson_mut_is_arr(tasks)) return NULL;
    size_t i, n;
    each(tasks, i, n, task) {
        const char *id = str(task, "id");
        if (!*id || strpbrk(id, " \r\n\t") || !*str(task, "content") ||
            (*str(task, "at") && *str(task, "cron")) || (*str(task, "coder") && *str(task, "llm_profile")))
            return NULL;
    }
    return tasks;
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
    if (kind == CRON) return job_list(d, v);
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
static const char contact_handles_sql[] =
    "INSERT INTO contact_handles(contact_id,field,value,position) "
    "SELECT c.value->>'contact_id',h.key,v.value,v.key FROM json_each(?1) "
    "c,json_each(c.value) h,"
    "json_each(CASE h.type WHEN 'array' THEN h.value ELSE json_array(h.value) END) v "
    "WHERE h.key NOT IN "
    "('contact_id','kind','channel','nickname','paired','owner','cooldown_until','"
    "last_interaction_at','persona_brief','topic_preferences') AND v.value!=''";

static bool import_state(sqlite3 *db, J **items) {
    if (items[CONFIG] && !replace_settings(db, items[CONFIG])) return false;
    if (items[IDENTITY] &&
        !apply_rows(db,
                    "INSERT INTO identity(id,name,name_alts,creature,vibe,emoji,extra,updated_at,updated_by) "
                    "VALUES(1,"
                    "coalesce(?1->>'name',''),coalesce(?1->'name_alts','[]'),coalesce(?1->>'creature',''),"
                    "coalesce(?1->>'vibe',''),coalesce(?1->>'emoji',''),json_remove(?1,'$.name','$.name_alts'"
                    ",'$.creature','$.vibe','$.emoji')," STAMP ",'import') ON CONFLICT(id) DO UPDATE SET "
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
                "steps,value->>'enabled' AS enabled,value->>'id' AS id,"
                "row_number() OVER(PARTITION BY value->>'title' ORDER BY key) AS rank FROM json_each(?1)) "
                "INSERT INTO "
                "heartbeat_workflows(id,position,title,instructions,enabled,created_at,updated_at) "
                "SELECT "
                "coalesce(p.id,lower(hex(randomblob(16)))),w.pos,w.title,w.steps,w.enabled,coalesce(p."
                "created_at," STAMP ")," STAMP " FROM w LEFT JOIN previous p ON "
                "CASE WHEN coalesce(w.id,'')<>'' THEN w.id=p.id ELSE w.title=p.title AND w.rank=p.rank END",
                items[HEARTBEAT]) ||
            !sql_exec(db, "DROP TABLE previous"))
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
            if (!ok || !apply_rows(db, contact_handles_sql, items[i])) return false;
        }
    if (items[CRON] &&
        (!sql_exec(db, "CREATE TEMP TABLE old_jobs AS SELECT id,created_at,last_run_at,last_run_status FROM "
                       "jobs;DELETE FROM jobs") ||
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
                     items[CRON]) ||
         !sql_exec(db, "UPDATE jobs SET (created_at,last_run_at,last_run_status)=(SELECT "
                       "created_at,last_run_at,last_run_status FROM old_jobs WHERE old_jobs.id=jobs.id) "
                       "WHERE id IN (SELECT id FROM old_jobs);"
                       "DROP TABLE old_jobs;INSERT INTO meta(key,value) VALUES('jobs_revision','1') ON "
                       "CONFLICT(key) DO UPDATE SET value=CAST(value AS INTEGER)+1")))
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
            if ((kind == ACTIVE || kind == INACTIVE) && eq(name, "status")) continue;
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

static const char jobs_sql[] =
    "SELECT "
    "id,title,enabled,at,cron,tz,content,chat_id,mention,llm_profile,coder,workspace_dir,"
    "bash_env,triggers,uses,join_mode AS \"join\" FROM jobs ORDER BY position";

#define CONTACT_ROWS                                                                                         \
    "SELECT c.contact_id,nickname,kind,channel,status,paired,owner,cooldown_until,last_interaction_at,"      \
    "(SELECT json_group_object(field,json(vals)) FROM (SELECT field,json_group_array(value ORDER BY "        \
    "position) AS vals FROM contact_handles h "                                                              \
    "WHERE h.contact_id=c.contact_id GROUP BY field)) AS extra FROM contacts c WHERE "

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
        items[i] = read_rows(db, d, i, CONTACT_ROWS "status=? ORDER BY c.contact_id");
    J *jobs = read_rows(db, d, CRON, jobs_sql);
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
        yyjson_doc *cfg = o->config ? read_config(o->config) : load_settings(root, &missing, NULL);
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

// Each query returns a single JSON document. Copy it before finalizing the statement.
static int query_document(sqlite3 *db, const char *sql, char **out) {
    sqlite3_stmt *q = NULL;
    int rc = sqlite3_prepare_v2(db, sql, -1, &q, NULL);
    if (rc == SQLITE_OK) rc = sqlite3_step(q);
    if (rc == SQLITE_ROW) {
        const unsigned char *s = sqlite3_column_text(q, 0);
        if (s) *out = strdup((const char *)s);
    }
    sqlite3_finalize(q);
    return *out ? 200 : rc == SQLITE_DONE ? 404 : 500;
}

#define TOTALS                                                                                               \
    "'requests',count(*),'input_tokens',coalesce(sum(input_tokens),0),'output_tokens',coalesce(sum(output_"  \
    "tokens),0),"                                                                                            \
    "'total_tokens',coalesce(sum(total_tokens),0),'cached_input_tokens',coalesce(sum(cached_input_tokens),"  \
    "0),"                                                                                                    \
    "'cache_creation_input_tokens',coalesce(sum(cache_creation_input_tokens),0),'cost_currency',coalesce("   \
    "max(cost_currency),''),"                                                                                \
    "'total_cost',coalesce(sum(total_cost),0),'input_cost',coalesce(sum(input_cost),0),'output_cost',"       \
    "coalesce(sum(output_cost),0),"                                                                          \
    "'cached_input_cost',coalesce(sum(cached_input_cost),0),'cache_creation_input_cost',coalesce(sum(cache_" \
    "creation_input_cost),0)"
static const char usage_view[] =
    "WITH models AS (SELECT json_object('model',model," TOTALS
    ") v FROM llm_requests GROUP BY model ORDER BY sum(total_tokens) DESC),"
    "hosts AS (SELECT json_object('api_host',api_host," TOTALS
    ") v FROM llm_requests GROUP BY api_host ORDER BY sum(total_tokens) DESC) "
    "SELECT json_object('generated_at'," STAMP
    ",'updated_at',coalesce(strftime('%Y-%m-%dT%H:%M:%SZ',max(ts)/1000,'unixepoch'),''),"
    "'projected_records',count(*),'summary',json_object(" TOTALS "),"
    "'models',(SELECT json_group_array(json(v)) FROM models),'api_hosts',(SELECT json_group_array(json(v)) "
    "FROM hosts)) FROM llm_requests";
// Calendar boundaries use SQLite's localtime only for the host's own zone.
// Changing TZ process-wide would also change timestamps in concurrent tasks.
static int daily_usage(sqlite3 *db, char *query, char **out) {
    long days = 30;
    const char *zone = "UTC";
    while (query) {
        char *arg = strsep(&query, "&"), *key = strsep(&arg, "=");
        if (!arg || !decode_component(arg)) return 400;
        if (eq(key, "days")) {
            char *end;
            days = strtol(arg, &end, 10);
            if (*end || days < 1) return 400;
            if (days > 366) days = 366;
        } else if (eq(key, "tz") && *arg)
            zone = arg;
    }
    bool utc = eq(zone, "UTC") || eq(zone, "Etc/UTC");
    if (!utc) {
        char file[256];
        ssize_t len = readlink("/etc/localtime", file, sizeof file - 1);
        const char *local = getenv("TZ");
        if (!local && len > 0) {
            file[len] = 0;
            char *p = strstr(file, "zoneinfo/");
            if (p) local = p + 9;
        }
        if (!local || !eq(local, zone)) {
            *out = strdup("{\"error\":\"This build supports UTC and the server time zone.\"}");
            return 400;
        }
    }
    const char *modifier = utc ? "" : ",'localtime'";
    char *sql = sqlite3_mprintf(
        "WITH RECURSIVE dates(d) AS (SELECT date('now'%s,'-%ld days') UNION ALL SELECT date(d,'+1 day') FROM "
        "dates WHERE d<date('now'%s)),"
        "requests AS MATERIALIZED (SELECT date(ts/1000,'unixepoch'%s) d,* FROM llm_requests WHERE "
        "ts>=unixepoch('now','-%ld days')*1000),"
        "period AS MATERIALIZED (SELECT * FROM requests WHERE d IN dates),"
        "models AS (SELECT d,json_object('model',model," TOTALS ") v FROM period GROUP BY d,model),"
        "summary_models AS (SELECT json_object('model',model," TOTALS ") v FROM period GROUP BY model),"
        "daily AS (SELECT json_object('date',d,'models',(SELECT json_group_array(json(v)) FROM models WHERE "
        "models.d=dates.d),"
        "'requests',count(ts),'input_tokens',coalesce(sum(input_tokens),0),'output_tokens',coalesce(sum("
        "output_tokens),0),"
        "'total_tokens',coalesce(sum(total_tokens),0),'cached_input_tokens',coalesce(sum(cached_input_tokens)"
        ",0),"
        "'cost_currency',coalesce(max(cost_currency),''),'total_cost',coalesce(sum(total_cost),0)) v FROM "
        "dates LEFT JOIN period USING(d) GROUP BY d ORDER BY d) "
        "SELECT "
        "json_object('generated_at',strftime('%%Y-%%m-%%dT%%H:%%M:%%SZ','now'),'time_zone',%Q,'from',(SELECT "
        "min(d) FROM dates),"
        "'to',(SELECT max(d) FROM dates),'summary',json_object(" TOTALS
        "),'models',(SELECT json_group_array(json(v)) FROM summary_models),"
        "'days',(SELECT json_group_array(json(v)) FROM daily)) FROM period",
        modifier, days - 1, modifier, modifier, days + 1, zone);
    int rc = sql ? query_document(db, sql, out) : 500;
    sqlite3_free(sql);
    return rc;
}

#undef TOTALS

static const char jobs_revision[] =
    "SELECT coalesce((SELECT CAST(value AS INTEGER) FROM meta WHERE key='jobs_revision'),0)";

static int save_workflows(const cli_options *o, int kind, const char *body) {
    yyjson_doc *input = yyjson_read(body, strlen(body), 0);
    V *root = yyjson_doc_get_root(input), *revision = yyjson_obj_get(root, "revision");
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    int status = 400;
    J *items[NFILES] = {0};
    if (!yyjson_is_obj(root) || (revision && !yyjson_is_uint(revision))) goto done;
    if (kind == CRON) {
        if (!yyjson_is_arr(yyjson_obj_get(root, "tasks"))) goto done;
        items[CRON] = job_list(d, yyjson_val_mut_copy(d, root));
        if (!items[CRON]) goto done;
    } else {
        V *rows = yyjson_obj_get(root, "items"), *row;
        if (!yyjson_is_arr(rows)) goto done;
        size_t i, n;
        yyjson_arr_foreach(rows, i, n, row) {
            const char *title = json_string(row, "title"), *instructions = json_string(row, "instructions");
            if (!title || !*title || !instructions || !yyjson_is_bool(yyjson_obj_get(row, "enabled")))
                goto done;
        }
        items[HEARTBEAT] = yyjson_val_mut_copy(d, rows);
    }
    sqlite3 *db = open_agent_config(o->state_dir);
    status = 500;
    if (db && sql_exec(db, "BEGIN IMMEDIATE")) {
        if (kind == CRON && revision && yyjson_get_uint(revision) != (uint64_t)sql_scalar(db, jobs_revision))
            status = 409;
        else if (import_state(db, items) && sql_exec(db, "COMMIT"))
            status = 200;
        else if ((sqlite3_errcode(db) & 255) == SQLITE_CONSTRAINT)
            status = 400;
        if (status != 200) sql_exec(db, "ROLLBACK");
    }
    if (db) sqlite3_close(db);
done:
    yyjson_mut_doc_free(d);
    yyjson_doc_free(input);
    return status;
}

static char *contacts_tool(morph_run *run, const char *args, void *data) {
    (void)run;
    cli_options *o = data;
    yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
    V *v = yyjson_doc_get_root(doc);
    const char *status = json_string(v, "status") ?: "active", *kind = json_string(v, "kind") ?: "",
               *channel = json_string(v, "channel") ?: "";
    uint64_t limit = yyjson_get_uint(yyjson_obj_get(v, "limit")) ?: 50;
    if (limit > 200) limit = 200;
    if (!*status) status = "active";
    if ((strcasecmp(status, "active") && strcasecmp(status, "inactive") && strcasecmp(status, "all")) ||
        (*kind && strcasecmp(kind, "agent") && strcasecmp(kind, "human"))) {
        yyjson_doc_free(doc);
        return strdup("invalid contact status or kind");
    }
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d);
    char *sql =
        sqlite3_mprintf(CONTACT_ROWS "(lower(%Q)='all' OR status=lower(%Q)) AND (%Q='' OR kind=lower(%Q)) "
                                     "AND (%Q='' OR channel=lower(%Q)) ORDER BY c.contact_id",
                        status, status, kind, kind, channel, channel);
    morph_state *state = o->state;
    J *rows = sql ? read_rows(state->agent, d, -1, sql) : NULL;
    sqlite3_free(sql);
    size_t total = count(rows);
    if (total > limit) yyjson_mut_arr_remove_range(rows, limit, total - limit);
    yyjson_mut_obj_add_uint(d, root, "count", count(rows));
    yyjson_mut_obj_add_uint(d, root, "total", total);
    yyjson_mut_obj_add_bool(d, root, "truncated", total > limit);
    yyjson_mut_obj_add_val(d, root, "contacts", rows);
    char *out = rows ? yyjson_mut_val_write(root, 0, NULL) : NULL;
    yyjson_mut_doc_free(d);
    yyjson_doc_free(doc);
    return out;
}

static void redact_job(yyjson_mut_doc *d, J *job) {
    J *env = yyjson_mut_obj_remove_key(job, "bash_env"), *entry;
    if (!count(env)) return;
    J *names = yyjson_mut_obj_add_arr(d, job, "bash_env_names");
    size_t i, n;
    each(env, i, n, entry) if (*str(entry, "name")) yyjson_mut_arr_add_str(d, names, str(entry, "name"));
}

static bool patch_job(yyjson_mut_doc *d, J *job, V *v, J *fields) {
    const char *keys[] = {"at",    "cron", "title",    "content", "tz", "chat_id", "workspace_dir",
                          "coder", "join", "bash_env", "uses"};
    V *people = yyjson_obj_get(v, "people");
    if (people && (!yyjson_is_arr(people) || yyjson_arr_size(people))) return false;
    if (yyjson_arr_size(yyjson_obj_get(v, "uses")) > 8) return false;
    const char *join = json_string(v, "join"), *coder = json_string(v, "coder"),
               *cwd = json_string(v, "workspace_dir");
    if (join && *join && !eq(join, "all") && !eq(join, "any")) return false;
    if (coder && *coder && !eq(coder, "codex") && !eq(coder, "claude") && !eq(coder, "agy") &&
        !eq(coder, "grok") && !eq(coder, "copilot"))
        return false;
    if (cwd && *cwd && *cwd != '/' && strncmp(cwd, "~/", 2)) return false;
    for (size_t k = 0; k < sizeof keys / sizeof *keys; k++) {
        const char *key = keys[k];
        V *val = yyjson_obj_get(v, key);
        if (!val) continue;
        if (eq(key, "bash_env") || eq(key, "uses")) {
            if (!yyjson_is_arr(val)) return false;
            size_t i, n;
            V *item;
            yyjson_arr_foreach(val, i, n, item) {
                if (eq(key, "uses")) {
                    const char *id = json_string(item, "job_id");
                    if (!id || !*id || eq(id, str(job, "id"))) return false;
                } else {
                    const char *name = json_string(item, "name");
                    if (!name || !*name || (*name >= '0' && *name <= '9') ||
                        name[strspn(name,
                                    "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_")] ||
                        !json_string(item, "value"))
                        return false;
                }
            }
        } else if (!json_string(v, key))
            return false;
        yyjson_mut_obj_remove_key(job, key);
        yyjson_mut_obj_add_val(d, job, key, yyjson_val_mut_copy(d, val));
        yyjson_mut_arr_add_str(d, fields, key);
    }
    V *add = yyjson_obj_get(v, "add_triggers"), *remove = yyjson_obj_get(v, "remove_triggers"), *item;
    if ((add && !yyjson_is_arr(add)) || (remove && !yyjson_is_arr(remove))) return false;
    J *triggers = get(job, "triggers");
    if (!triggers) triggers = yyjson_mut_obj_add_arr(d, job, "triggers");
    size_t i, n;
    yyjson_arr_foreach(remove, i, n, item) {
        size_t j, m;
        J *row;
        each(triggers, j, m, row) if (yyjson_equals_str(item, str(row, "id"))) break;
        if (j == m) return false;
        yyjson_mut_arr_remove(triggers, j);
    }
    yyjson_arr_foreach(add, i, n, item) {
        const char *kind = json_string(item, "kind") ?: "";
        if (!eq(kind, "schedule") && !eq(kind, "poke") && !eq(kind, "message")) return false;
        if (yyjson_obj_get(item, "id")) return false;
        J *row = yyjson_val_mut_copy(d, item);
        char id[65];
        if (!random_hex_32(id)) return false;
        memcpy(id, "trg-", 4);
        id[16] = 0;
        yyjson_mut_obj_add_strcpy(d, row, "id", id);
        yyjson_mut_arr_append(triggers, row);
    }
    if (add || remove) yyjson_mut_arr_add_str(d, fields, "triggers");
    if (*str(job, "at") && *str(job, "cron")) {
        if (yyjson_obj_get(v, "at") && yyjson_obj_get(v, "cron")) return false;
        yyjson_mut_obj_remove_key(job, yyjson_obj_get(v, "at") ? "cron" : "at");
    }
    if (!count(fields) || !*str(job, "content")) return false;
    // Go uses the first schedule trigger for at, cron and tz. Keep both
    // representations consistent when editing a task created by either CLI.
    J *row, *schedule = NULL;
    unsigned pokes = 0;
    each(triggers, i, n, row) {
        if (eq(str(row, "kind"), "schedule") && !schedule) schedule = row;
        if (eq(str(row, "kind"), "poke") && ++pokes > 1) return false;
    }
    bool changed = yyjson_obj_get(v, "at") || yyjson_obj_get(v, "cron") || yyjson_obj_get(v, "tz");
    if (!schedule && (*str(job, "at") || *str(job, "cron")) && (changed || !remove)) {
        schedule = yyjson_mut_obj(d);
        yyjson_mut_obj_add_str(d, schedule, "kind", "schedule");
        yyjson_mut_obj_add_str(d, schedule, "id", "trg-schedule");
        yyjson_mut_arr_prepend(triggers, schedule);
        changed = true;
    }
    if (count(triggers) > 16) return false;
    const char *parts[] = {"at", "cron", "tz"};
    for (size_t k = 0; k < 3; k++) {
        const char *key = parts[k];
        J *src = changed ? job : schedule, *dst = changed ? schedule : job;
        if (!dst) continue;
        yyjson_mut_obj_remove_key(dst, key);
        if (*str(src, key)) yyjson_mut_obj_add_str(d, dst, key, str(src, key));
    }
    each(triggers, i, n, row) if (eq(str(row, "kind"), "schedule")) {
        const char *when = str(row, "at"), *expr = str(row, "cron");
        if ((!*when) == (!*expr)) return false;
        if (*expr && *expr != '@') {
            size_t parts = 0;
            while (*expr) {
                expr += strspn(expr, " \t");
                if (!*expr) break;
                size_t width = strcspn(expr, " \t");
                if (width >
                    strspn(expr, "0123456789*/,-?abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"))
                    return false;
                expr += width;
                parts++;
            }
            if (parts != 5) return false;
        }
    }
    return true;
}

static char *list_jobs_tool(morph_run *run, const char *args, void *data) {
    (void)run;
    (void)args;
    morph_state *s = data;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d),
      *tasks = read_rows(s->agent, d, CRON,
                         "SELECT "
                         "id,title,enabled,at,cron,tz,content,chat_id,workspace_dir,bash_env,last_run_at,"
                         "last_run_status FROM jobs ORDER BY position"),
      *row;
    size_t i, n;
    each(tasks, i, n, row) {
        redact_job(d, row);
        if (!get(row, "title")) yyjson_mut_obj_add_str(d, row, "title", "");
    }
    yyjson_mut_obj_add_uint(d, root, "count", count(tasks));
    yyjson_mut_obj_add_val(d, root, "tasks", tasks);
    char *out = tasks ? yyjson_mut_val_write(root, 0, NULL) : NULL;
    yyjson_mut_doc_free(d);
    return out;
}

static char *jobs_tool(morph_run *run, const char *args, void *data) {
    (void)run;
    cli_options *o = data;
    morph_state *state = o->state;
    sqlite3 *db = state->agent;
    yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
    V *v = yyjson_doc_get_root(doc);
    const char *action = json_string(v, "action"), *id = json_string(v, "id");
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *job = NULL, *row;
    char *out = NULL;
    int revision = sql_scalar(db, jobs_revision);
    J *tasks = read_rows(db, d, CRON, jobs_sql);
    size_t i, n;
    if (!tasks || revision < 0 || !action) goto done;
    bool del = eq(action, "delete"), add = eq(action, "add_once") || eq(action, "add_recurring");
    if (add) {
        char hex[65], key[48];
        if (!random_hex_32(hex)) goto done;
        snprintf(key, sizeof key, "job-%.8s-%.4s-4%.3s-a%.3s-%.12s", hex, hex + 8, hex + 12, hex + 15,
                 hex + 18);
        job = yyjson_mut_arr_add_obj(d, tasks);
        yyjson_mut_obj_add_strcpy(d, job, "id", key);
        yyjson_mut_obj_add_bool(d, job, "enabled", true);
        if (eq(o->command, "console") && !yyjson_obj_get(v, "chat_id"))
            yyjson_mut_obj_add_str(d, job, "chat_id", "console:user");
    } else {
        if (!id || !*id) goto done;
        each(tasks, i, n, row) if (eq(str(row, "id"), id)) {
            job = row;
            break;
        }
        if (!job) {
            out = strdup("job not found");
            goto done;
        }
        if (del) yyjson_mut_arr_remove(tasks, i);
    }
    if (add || eq(action, "update")) {
        if (!patch_job(d, job, v, yyjson_mut_obj_add_arr(d, root, "fields"))) goto done;
        if (add && !*str(job, eq(action, "add_once") ? "at" : "cron") && !count(get(job, "triggers")))
            goto done;
    } else if (!del && !eq(action, "get"))
        goto done;
    if (!eq(action, "get")) {
        J *save = yyjson_mut_obj(d);
        yyjson_mut_obj_add_int(d, save, "revision", revision);
        yyjson_mut_obj_add_val(d, save, "tasks", tasks);
        char *body = yyjson_mut_val_write(save, 0, NULL);
        int status = body ? save_workflows(o, CRON, body) : 500;
        free(body);
        if (status != 200) {
            out = strdup(status == 409 ? "job revision conflict" : "job save failed");
            goto done;
        }
    }
    redact_job(d, job);
    yyjson_mut_obj_add_bool(d, root, "ok", true);
    yyjson_mut_obj_add_str(d, root, "action", action);
    yyjson_mut_obj_add_uint(d, root, "task_count", count(tasks));
    yyjson_mut_obj_add_val(d, root, del ? "deleted" : "task", yyjson_mut_val_mut_copy(d, job));
    out = yyjson_mut_val_write(root, 0, NULL);
done:
    yyjson_mut_doc_free(d);
    yyjson_doc_free(doc);
    return out ?: strdup("invalid job or state unavailable");
}

bool install_state_tools(morph_engine *e, cli_options *o) {
    V *tools = yyjson_obj_get(o->settings, "tools");
    bool manage = !yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tools, "job_manage"), "enabled"));
    return register_builtin(e, "contacts_list", contacts_tool, o, false, true) &&
           register_builtin(e, "job_list", list_jobs_tool, o->state, false, true) &&
           (!manage || register_builtin(e, "job_manage", jobs_tool, o, false, false));
}

#define MEMORY_ROW                                                                                           \
    "json_object('id',id,'subject',subject,'name',name,'type',type,'description',description,'body',body,'"  \
    "visibility',visibility,'learned_in',learned_in,'told_by',told_by,'source_events',json(source_events),'" \
    "created_at',created_at,'updated_at',updated_at,'updated_by_task',updated_by_task)"

static int edit_memory(sqlite3 *db, const char *body, char **out) {
    yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
    V *input = yyjson_doc_get_root(doc), *key, *v;
    const char *id = json_string(input, "id");
    int status = 400;
    if (!id || !*id || yyjson_obj_size(input) < 2) goto done;
    size_t i, n;
    yyjson_obj_foreach(input, i, n, key, v) {
        const char *name = yyjson_get_str(key), *value = yyjson_get_str(v);
        if (!value || !*value || strlen(value) != yyjson_get_len(v)) goto done;
        if (eq(name, "type")) {
            if (!eq(value, "person") && !eq(value, "feedback") && !eq(value, "context") &&
                !eq(value, "reference"))
                goto done;
        } else if (eq(name, "visibility")) {
            if (!eq(value, "private") && !eq(value, "conversation") && !eq(value, "public")) goto done;
        } else if (!eq(name, "id") && !eq(name, "description") && !eq(name, "body"))
            goto done;
    }
    const char *sql =
        "UPDATE memories SET "
        "type=coalesce(?1->>'type',type),visibility=coalesce(?1->>'visibility',visibility),description="
        "coalesce(?1->>'description',description),body=coalesce(?1->>'body',body),updated_at=" STAMP
        " WHERE id=?1->>'id' RETURNING json_object('item'," MEMORY_ROW ")";
    sqlite3_stmt *q = NULL;
    status = 500;
    if (!sqlite3_prepare_v2(db, sql, -1, &q, NULL) && !sqlite3_bind_text(q, 1, body, -1, SQLITE_STATIC)) {
        int rc = sqlite3_step(q);
        if (rc == SQLITE_DONE)
            status = 404;
        else if (rc == SQLITE_ROW) {
            const char *json = (const char *)sqlite3_column_text(q, 0);
            if (json && (*out = strdup(json))) status = 200;
        }
    }
    if (sqlite3_finalize(q) != SQLITE_OK) {
        free(*out);
        *out = NULL;
        status = 500;
    }
done:
    yyjson_doc_free(doc);
    return status;
}

static int contact_item(const cli_options *o, const char *method, char *path, const char *body, char **out) {
    bool remove = eq(method, "DELETE"), owner = eq(method, "PATCH"), put = eq(method, "PUT");
    if (!remove && !owner && !put && !eq(method, "GET") && !eq(method, "HEAD")) return 405;
    yyjson_doc *input = (put || owner) ? yyjson_read(body, strlen(body), 0) : NULL;
    V *request = yyjson_doc_get_root(input);
    const char *id = json_string(request, "contact_id");
    char *q = strchr(path, '?');
    if (!put && !owner && q && !strncmp(q, "?contact_id=", 12) && !strchr(q, '&') && decode_component(q + 12))
        id = q + 12;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *reply = yyjson_mut_obj(d);
    int status = 400;
    sqlite3 *db = NULL;
    char *yaml = NULL;
    if (!id || !*id || strlen(id) > 512) goto done;
    status = 500;
    db = open_agent_config(o->state_dir);
    if (!db || !sql_exec(db, remove || owner || put ? "BEGIN IMMEDIATE" : "BEGIN")) goto done;
    char *sql = sqlite3_mprintf(CONTACT_ROWS "contact_id=%Q", id);
    J *rows = sql ? read_rows(db, d, -1, sql) : NULL;
    sqlite3_free(sql);
    if (!rows) goto done;
    J *item = at(rows, 0);
    if (!item) {
        status = 404;
        goto done;
    }
    if (remove) {
        sql = sqlite3_mprintf("DELETE FROM contacts WHERE contact_id=%Q", id);
        bool ok = sql && sql_exec(db, sql);
        sqlite3_free(sql);
        if (!ok) goto done;
        yyjson_mut_obj_add_bool(d, reply, "deleted", true);
    } else if (owner) {
        V *value = yyjson_obj_get(request, "owner");
        if (!yyjson_is_bool(value)) {
            status = 400;
            goto done;
        }
        bool flag = yyjson_get_bool(value);
        yyjson_mut_obj_put(item, yyjson_mut_str(d, "owner"), yyjson_mut_bool(d, flag));
        if (!apply_rows(db,
                        "UPDATE contacts SET owner=?1->>'owner', updated_at=" STAMP
                        " WHERE contact_id=?1->>'contact_id'",
                        item))
            goto done;
    } else if (put) {
        const char *text = json_string(request, "yaml");
        item = text && *text ? parse_value(d, text) : NULL;
        if (!yyjson_mut_is_obj(item) || !eq(str(item, "contact_id"), id) ||
            (get(item, "owner") && !yyjson_mut_is_bool(get(item, "owner"))) ||
            (get(item, "paired") && !yyjson_mut_is_bool(get(item, "paired")))) {
            status = 400;
            goto done;
        }
        if (!apply_rows(
                db,
                "UPDATE contacts SET "
                "nickname=coalesce(?1->>'nickname',''),kind=coalesce(?1->>'kind','human'),channel=coalesce(?"
                "1->>'channel',''),paired=coalesce(?1->>'paired',0),owner=coalesce(?1->>'owner',0),cooldown_"
                "until=?1->>'cooldown_until',last_interaction_at=?1->>'last_interaction_at',updated_at=" STAMP
                " WHERE contact_id=?1->>'contact_id'",
                item) ||
            !apply_rows(db, "DELETE FROM contact_handles WHERE contact_id=?1->>'contact_id'", item)) {
            status = 400;
            goto done;
        }
        J *list = yyjson_mut_arr(d);
        if (!yyjson_mut_arr_append(list, item) || !apply_rows(db, contact_handles_sql, list)) {
            status = 400;
            goto done;
        }
    }
    yaml = encode_config(item, false);
    if (!yaml) goto done;
    yyjson_mut_obj_add_str(d, reply, "yaml", yaml);
    yyjson_mut_obj_add_str(d, reply, "contact_id", id);
    yyjson_mut_obj_add_bool(d, reply, "ok", true);
    *out = yyjson_mut_val_write(reply, 0, NULL);
    if (*out && sql_exec(db, "COMMIT")) status = 200;
done:
    if (db) {
        if (!sqlite3_get_autocommit(db)) sql_exec(db, "ROLLBACK");
        sqlite3_close(db);
    }
    if (status != 200) {
        free(*out);
        *out = NULL;
    }
    free(yaml);
    yyjson_doc_free(input);
    yyjson_mut_doc_free(d);
    return status;
}

static int chat_profiles(const cli_options *o, char **out) {
    char *path = state_path(o, "contacts/chat_profile.json");
    if (!path) return 500;
    struct stat st;
    bool exists = !lstat(path, &st);
    if ((!exists && errno != ENOENT) || (exists && (!S_ISREG(st.st_mode) || st.st_size > 4194304))) {
        free(path);
        return 500;
    }
    yyjson_doc *doc = exists ? yyjson_read_file(path, 0, NULL, NULL) : NULL;
    free(path);
    V *items = yyjson_obj_get(yyjson_doc_get_root(doc), "items");
    if (exists && !yyjson_is_arr(items)) {
        yyjson_doc_free(doc);
        return 500;
    }
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *reply = yyjson_mut_obj(d);
    yyjson_mut_obj_add_bool(d, reply, "exists", exists);
    yyjson_mut_obj_add_uint(d, reply, "item_count", yyjson_arr_size(items));
    yyjson_mut_obj_add_val(d, reply, "items", items ? yyjson_val_mut_copy(d, items) : yyjson_mut_arr(d));
    *out = yyjson_mut_val_write(reply, 0, NULL);
    yyjson_doc_free(doc);
    yyjson_mut_doc_free(d);
    return *out ? 200 : 500;
}

// Codex exposes subscription limits over its local JSON-RPC stdio server.
// Never read credentials here. A failed refresh keeps the previous sample.
static bool refresh_codex(sqlite3 *db) {
    const char *request =
        "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"clientInfo\":{\"name\":"
        "\"mistermorph\",\"version\":\"1\"}}}\n"
        "{\"jsonrpc\":\"2.0\",\"method\":\"initialized\"}\n"
        "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"account/rateLimits/read\",\"params\":{}}\n";
    channel io = {.fd = -1};
    char *argv[] = {"codex", "app-server", "-c", "analytics.enabled=false", NULL};
    limit l = {NULL, now_ms() + 8000};
    bool saved = false;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *env = yyjson_mut_obj(d);
    if (getenv("HOME")) yyjson_mut_obj_add_str(d, env, "HOME", getenv("HOME"));
    yyjson_doc *vars = yyjson_mut_val_imut_copy(env, NULL);
    if (!channel_launch(&io, argv, yyjson_doc_get_root(vars)) || !send_text(&io, l, request)) goto done;
    for (int i = 0; i < 64; i++) {
        bool eof = false;
        char *line = read_line(&io, l, &eof);
        if (!line) break;
        yyjson_doc *doc = yyjson_read(line, strlen(line), 0);
        free(line);
        V *root = yyjson_doc_get_root(doc);
        if (yyjson_get_int(yyjson_obj_get(root, "id")) != 2) {
            yyjson_doc_free(doc);
            continue;
        }
        V *rate = yyjson_obj_get(yyjson_obj_get(root, "result"), "rateLimits");
        J *obj = yyjson_mut_obj(d), *windows = yyjson_mut_obj_add_arr(d, obj, "windows");
        char stamp[32];
        int64_t observed = utc_now(stamp);
        yyjson_mut_obj_add_str(d, obj, "observed_at", stamp);
        yyjson_mut_obj_add_str(d, obj, "backend", "codex");
        yyjson_mut_obj_add_str(d, obj, "source", "read");
        yyjson_mut_obj_add_str(d, obj, "plan", json_string(rate, "planType") ?: "");
        bool limited = false;
        for (int k = 0; k < 2; k++) {
            const char *kind = k ? "secondary" : "primary";
            V *v = yyjson_obj_get(rate, kind);
            V *used = yyjson_obj_get(v, "usedPercent");
            if (!yyjson_is_num(used)) continue;
            J *w = yyjson_mut_arr_add_obj(d, windows);
            yyjson_mut_obj_add_str(d, w, "kind", kind);
            double percent = yyjson_get_num(used);
            if (percent >= 100) limited = true;
            yyjson_mut_obj_add_real(d, w, "used_percent", percent < 0 ? 0 : percent > 100 ? 100 : percent);
            yyjson_mut_obj_add_uint(d, w, "window_minutes",
                                    yyjson_get_uint(yyjson_obj_get(v, "windowDurationMins")));
            time_t when = yyjson_get_sint(yyjson_obj_get(v, "resetsAt"));
            struct tm tm;
            char reset[32];
            if (when > 0 && gmtime_r(&when, &tm) && strftime(reset, sizeof reset, "%FT%TZ", &tm))
                yyjson_mut_obj_add_strcpy(d, w, "resets_at", reset);
        }
        yyjson_mut_obj_add_str(d, obj, "status", limited ? "rejected" : "allowed");
        char *data = count(windows) ? yyjson_mut_val_write(obj, 0, NULL) : NULL;
        sqlite3_stmt *q = NULL;
        if (data && !sqlite3_prepare_v2(
                        db,
                        "INSERT INTO coder_quota(backend,observed_at,data) VALUES('codex',?,?) ON "
                        "CONFLICT(backend) DO UPDATE SET observed_at=excluded.observed_at,data=excluded.data "
                        "WHERE excluded.observed_at>=coder_quota.observed_at",
                        -1, &q, NULL))
            saved = sqlite3_bind_int64(q, 1, observed) == SQLITE_OK &&
                    !sqlite3_bind_text(q, 2, data, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
        sqlite3_finalize(q);
        free(data);
        yyjson_doc_free(doc);
        break;
    }
done:
    channel_stop(&io);
    yyjson_doc_free(vars);
    yyjson_mut_doc_free(d);
    return saved;
}

int console_state(const cli_options *o, const char *method, char *path, const char *body, char **out) {
    morph_state *s = o->state;
    if (!s) return 0;
    sqlite3 *db = s->agent;
    bool read = eq(method, "GET") || eq(method, "HEAD");
    if (eq(path, "contacts/item") || !strncmp(path, "contacts/item?", 14))
        return contact_item(o, method, path, body, out);
    if (read && eq(path, "contacts/chat-profile")) return chat_profiles(o, out);
    if (read && (eq(path, "journal/search") || !strncmp(path, "journal/search?", 15))) {
        char *query = strchr(path, '?');
        if (query) query++;
        const char *text = NULL, *domain = NULL, *since = NULL, *until = NULL, *ids = NULL;
        long limit = 50;
        while (query) {
            char *value = strsep(&query, "&"), *key = strsep(&value, "=");
            if (!value || !decode_component(value)) return 400;
            if (eq(key, "q"))
                text = value;
            else if (eq(key, "ids"))
                ids = value;
            else if (eq(key, "domain"))
                domain = value;
            else if (eq(key, "since"))
                since = value;
            else if (eq(key, "until"))
                until = value;
            else if (eq(key, "limit")) {
                char *end;
                limit = strtol(value, &end, 10);
                if (*end || limit <= 0 || limit > 100) return 400;
            } else
                return 400;
        }
        *out = search_events(s, text, domain, since, until, ids, (int)limit, true);
        return *out ? 200 : 500;
    }
    if (eq(method, "DELETE") && !strncmp(path, "memories?id=", 12)) {
        char *id = path + 12;
        if (!*id || strchr(id, '&') || !decode_component(id)) return 400;
        char *sql = sqlite3_mprintf(
            "DELETE FROM memories WHERE id=%Q RETURNING json_object('id',id,'ok',json('true'))", id);
        int status = sql ? query_document(s->memory, sql, out) : 500;
        sqlite3_free(sql);
        return status;
    }
    if (read && eq(path, "todo/runs"))
        return query_document(
            db,
            "SELECT "
            "json_object('runs',json_group_array(json_object('id',job_id,'run_id',run_id,'state',status,'"
            "queued_at',queued_at,'started_at',started_at,'cause',json_object('kind',cause_kind))) FILTER "
            "(WHERE status IN ('queued','running')),"
            "'finished',json_group_array(json_object('id',job_id,'run_id',run_id,'status',status,'finished_"
            "at',finished_at,'cause',json_object('kind',cause_kind))) FILTER (WHERE finished_at IS NOT NULL "
            "AND finished_at<>'')) FROM (SELECT * FROM job_runs ORDER BY queued_at DESC LIMIT 500)",
            out);
    if (read && (eq(path, "stats/llm/daily") || !strncmp(path, "stats/llm/daily?", 16)))
        return daily_usage(s->usage, path[15] ? path + 16 : NULL, out);
    if (eq(method, "PUT") && (eq(path, "todo/tasks") || eq(path, "heartbeat/workflows"))) {
        int status = save_workflows(o, eq(path, "todo/tasks") ? CRON : HEARTBEAT, body);
        if (status != 200) return status;
        read = true;
    }
    if (eq(path, "memories")) {
        if (eq(method, "PUT")) return edit_memory(s->memory, body, out);
        if (!read) return 405;
        return query_document(s->memory,
                              "SELECT json_object('items',json_group_array(" MEMORY_ROW
                              " ORDER BY updated_at DESC,id)) FROM memories",
                              out);
    }
    if (read && eq(path, "todo/tasks")) {
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        int revision = sql_scalar(db, jobs_revision);
        J *root = yyjson_mut_obj(d), *jobs = read_rows(db, d, CRON, jobs_sql);
        if (jobs && revision >= 0) {
            yyjson_mut_obj_add_int(d, root, "version", 1);
            yyjson_mut_obj_add_bool(d, root, "exists", true);
            yyjson_mut_obj_add_int(d, root, "revision", revision);
            yyjson_mut_obj_add_uint(d, root, "task_count", count(jobs));
            yyjson_mut_obj_add_val(d, root, "tasks", jobs);
            *out = yyjson_mut_val_write(root, 0, NULL);
        }
        yyjson_mut_doc_free(d);
        return *out ? 200 : 500;
    }
    if (read && (!strncmp(path, "todo/runs/history?", 18) || eq(path, "todo/runs/history"))) {
        char *q = strchr(path, '?');
        if (q) q++;
        const char *job = NULL, *from = NULL, *to = NULL;
        long limit = 50;
        while (q) {
            char *arg = strsep(&q, "&"), *key = strsep(&arg, "=");
            if (!arg || !decode_component(arg)) return 400;
            if (eq(key, "limit")) {
                char *end;
                limit = strtol(arg, &end, 10);
                if (*end || limit < 1 || limit > 500) return 400;
            } else if (eq(key, "job_id"))
                job = arg;
            else if (eq(key, "from"))
                from = arg;
            else if (eq(key, "to"))
                to = arg;
        }
        char *sql = sqlite3_mprintf(
            "SELECT "
            "json_object('limit',%ld,'items',json_group_array(json_object('job_id',job_id,'run_id',run_id,'"
            "status',status,"
            "'queued_at',queued_at,'started_at',started_at,'finished_at',finished_at,'task_id',task_id,'"
            "error',error,'cause',json_object('kind',cause_kind,"
            "'trigger_id',trigger_id,'from_job_id',from_job_id,'origin_run_id',origin_run_id,'note',note)))) "
            "FROM (SELECT * FROM job_runs WHERE "
            "(%Q IS NULL OR job_id=%Q) AND (%Q IS NULL OR julianday(queued_at)>=julianday(%Q)) AND (%Q IS "
            "NULL OR julianday(queued_at)<julianday(%Q)) "
            "ORDER BY queued_at DESC,seq DESC LIMIT %ld)",
            limit, job, job, from, from, to, to, limit);
        int rc = sql ? query_document(db, sql, out) : 500;
        sqlite3_free(sql);
        return rc;
    }
    if (eq(method, "POST") &&
        (eq(path, "stats/coder/quota/refresh") || !strncmp(path, "stats/coder/quota/refresh?", 26))) {
        bool ok = !strstr(path, "grok=only") && refresh_codex(s->usage);
        const char *sql =
            ok ? "SELECT json_object('generated_at'," STAMP ",'quotas',json_group_array(json(data) ORDER BY "
                 "backend),'available',json_group_object(backend,json('true'))) FROM coder_quota"
               : "SELECT json_object('generated_at'," STAMP ",'quotas',json_group_array(json(data) ORDER BY "
                 "backend),'available',json_group_object(backend,json('true')),'errors',json_object('codex','"
                 "live quota unavailable')) FROM coder_quota";
        return query_document(s->usage, sql, out);
    }
    if (read && eq(path, "stats/coder/quota"))
        return query_document(
            s->usage,
            "SELECT json_object('generated_at'," STAMP ",'quotas',json_group_array(json(data) ORDER BY "
            "backend),'available',json_group_object(backend,json('true'))) FROM coder_quota",
            out);
    if (read && (eq(path, "state/files") || eq(path, "persona/files"))) {
        const char *sql =
            "SELECT "
            "json_object('items',json_group_array(json_object('name',name,'group',category,'exists',json("
            "case when present then 'true' else 'false' end),'path','agent.db'))) "
            "FROM (SELECT 'identity.yaml' name,'persona' category,exists(SELECT 1 FROM identity WHERE id=1) "
            "present "
            "UNION ALL SELECT 'soul.md','persona',exists(SELECT 1 FROM identity WHERE id=1 AND "
            "length(trim(soul))>0) "
            "UNION ALL SELECT 'cron.yaml','cron',1 UNION ALL SELECT 'HEARTBEAT.md','heartbeat',1) ";
        char *query = NULL;
        if (asprintf(&query, "%s%s", sql, eq(path, "persona/files") ? "WHERE category='persona'" : "") < 0)
            return 500;
        int rc = query_document(db, query, out);
        free(query);
        return rc;
    }
    if (read && eq(path, "setup/integrity")) {
        yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
        J *root = yyjson_mut_obj(doc), *items = yyjson_mut_obj_add_arr(doc, root, "items");
        yyjson_doc *cfg = o->config ? read_config(o->config) : load_settings(o->state_dir, NULL, NULL);
        if (!cfg) {
            J *row = yyjson_mut_arr_add_obj(doc, items);
            yyjson_mut_obj_add_str(doc, row, "key", "config");
            yyjson_mut_obj_add_str(doc, row, "name", "config.yaml");
            yyjson_mut_obj_add_str(doc, row, "stage", "llm");
            yyjson_mut_obj_add_str(doc, row, "status", "unreadable");
            yyjson_mut_obj_add_str(doc, row, "error", "Cannot load configuration");
        }
        yyjson_doc_free(cfg);
        int valid = sql_scalar(
            db, "SELECT count(*) FROM identity WHERE NOT json_valid(name_alts) OR NOT json_valid(extra) OR "
                "json_type(name_alts)!='array' OR json_type(extra)!='object'");
        if (valid != 0) {
            J *row = yyjson_mut_arr_add_obj(doc, items);
            yyjson_mut_obj_add_str(doc, row, "key", "identity");
            yyjson_mut_obj_add_str(doc, row, "name", "identity.yaml");
            yyjson_mut_obj_add_str(doc, row, "stage", "persona");
            yyjson_mut_obj_add_str(doc, row, "status", valid < 0 ? "unreadable" : "malformed");
            yyjson_mut_obj_add_str(doc, row, "error", "Invalid saved identity");
        }
        *out = yyjson_mut_val_write(root, 0, NULL);
        yyjson_mut_doc_free(doc);
        return *out ? 200 : 500;
    }
    if (eq(path, "persona/identity") && (eq(method, "PUT") || eq(method, "PATCH"))) {
        yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
        V *input = yyjson_doc_get_root(doc), *k, *v;
        bool valid = yyjson_is_obj(input);
        size_t i, n;
        yyjson_obj_foreach(input, i, n, k, v) {
            const char *key = yyjson_get_str(k);
            if (eq(key, "name_alts")) {
                if (!yyjson_is_arr(v)) valid = false;
                V *alt;
                size_t j, m;
                yyjson_arr_foreach(v, j, m, alt) if (!yyjson_is_str(alt)) valid = false;
            } else if (eq(key, "extra")) {
                if (!yyjson_is_obj(v)) valid = false;
            } else if (!json_string(input, key) || !(eq(key, "name") || eq(key, "creature") ||
                                                     eq(key, "vibe") || eq(key, "emoji") || eq(key, "soul")))
                valid = false;
        }
        yyjson_doc_free(doc);
        if (!valid) return 400;
        const char *sql =
            "INSERT INTO identity(id,name,name_alts,creature,vibe,emoji,soul,extra,updated_at,updated_by) "
            "VALUES(1,coalesce(?1->>'name',''),coalesce(?1->'name_alts','[]'),coalesce(?1->>'creature',''),"
            "coalesce(?1->>'vibe',''),coalesce(?1->>'emoji',''),coalesce(?1->>'soul',''),coalesce(?1->'extra'"
            ",'{}')," STAMP ",'console') "
            "ON CONFLICT(id) DO UPDATE SET "
            "name=coalesce(?1->>'name',name),name_alts=coalesce(?1->'name_alts',name_alts),"
            "creature=coalesce(?1->>'creature',creature),vibe=coalesce(?1->>'vibe',vibe),emoji=coalesce(?1->>"
            "'emoji',emoji),"
            "soul=coalesce(?1->>'soul',soul),extra=coalesce(?1->'extra',extra),updated_at=excluded.updated_"
            "at,updated_by='console'";
        sqlite3_stmt *q = NULL;
        bool ok = !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
                  !sqlite3_bind_text(q, 1, body, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
        sqlite3_finalize(q);
        if (!ok) return 500;
        read = true;
    }
    if (read && eq(path, "persona/identity"))
        return query_document(
            db,
            "SELECT json_object('exists',json(case when i.id is null then 'false' else 'true' end),"
            "'identity',json_object('name',coalesce(name,''),'name_alts',json(coalesce(name_alts,'[]')),"
            "'creature',coalesce(creature,''),'vibe',coalesce(vibe,''),'emoji',coalesce(emoji,''),"
            "'soul',coalesce(soul,''),'extra',json(coalesce(extra,'{}')),'updated_at',coalesce(updated_at,'')"
            ","
            "'updated_by',coalesce(updated_by,''))) FROM (SELECT 1) LEFT JOIN identity i ON i.id=1",
            out);
    if (read && eq(path, "contacts/list"))
        return query_document(
            db,
            "SELECT json_object('items',json_group_array(json_patch(json_object("
            "'contact_id',contact_id,'nickname',nickname,'kind',kind,'channel',channel,'status',status,"
            "'paired',json(case paired when 1 then 'true' else 'false' end),'owner',json(case owner when 1 "
            "then 'true' else 'false' end),"
            "'last_interaction_at',last_interaction_at,'cooldown_until',cooldown_until),"
            "(SELECT json_group_object(field,json(vals)) FROM (SELECT field,json_group_array(value ORDER BY "
            "position) vals "
            "FROM contact_handles h WHERE h.contact_id=c.contact_id GROUP BY field))) ORDER BY "
            "last_interaction_at DESC,contact_id)) FROM contacts c",
            out);
    if (read && eq(path, "stats/llm/usage")) return query_document(s->usage, usage_view, out);
    if (read && eq(path, "heartbeat/workflows")) {
        char *task = morph_state_heartbeat(s);
        char *items = NULL;
        int rc = query_document(
            db,
            "SELECT json_group_array(json_object('id',id,'title',title,'instructions',instructions,"
            "'enabled',json(case enabled when 1 then 'true' else 'false' end),'position',position) ORDER BY "
            "position) FROM heartbeat_workflows",
            &items);
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        J *root = yyjson_mut_obj(d);
        if (task && rc == 200) {
            yyjson_mut_obj_add_str(d, root, "task", task);
            yyjson_mut_obj_add_bool(d, root, "task_empty", !*task);
            yyjson_mut_obj_add_val(d, root, "items", yyjson_mut_raw(d, items));
            *out = yyjson_mut_val_write(root, 0, NULL);
        }
        yyjson_mut_doc_free(d);
        free(task);
        free(items);
        return *out ? 200 : 500;
    }
    bool persona = !strncmp(path, "persona/files/", 14);
    if (!persona && strncmp(path, "state/files/", 12)) return 0;
    const char *name = path + (persona ? 14 : 12);
    int kind = eq(name, "identity.yaml") ? IDENTITY : eq(name, "soul.md") ? SOUL : -1;
    if (kind < 0) return 400;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *items[NFILES] = {0};
    int status = 500;
    char *text = NULL;
    if (read) {
        J *rows = read_rows(db, d, kind,
                            kind == IDENTITY
                                ? "SELECT name,name_alts,creature,vibe,emoji,extra FROM identity WHERE id=1"
                                : "SELECT soul FROM identity WHERE id=1 AND length(trim(soul))>0");
        if (!rows) goto done;
        if (!count(rows)) {
            status = 404;
            goto done;
        }
        text = render_state(kind, kind == IDENTITY ? at(rows, 0) : get(at(rows, 0), "soul"));
        if (!text) goto done;
        yyjson_mut_obj_add_str(d, root, "key", kind == IDENTITY ? "identity" : "soul");
        yyjson_mut_obj_add_str(d, root, "path", names[kind]);
        yyjson_mut_obj_add_str(d, root, "name", name);
        yyjson_mut_obj_add_str(d, root, "content", text);
    } else if (eq(method, "PUT")) {
        yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
        const char *content = json_string(yyjson_doc_get_root(doc), "content");
        if (content) text = strdup(content);
        yyjson_doc_free(doc);
        if (!text || !(items[kind] = parse_state(d, kind, text))) {
            status = 400;
            goto done;
        }
        if (!import_state(db, items)) goto done;
        yyjson_mut_obj_add_bool(d, root, "ok", true);
    } else {
        status = 405;
        goto done;
    }
    *out = yyjson_mut_val_write(root, 0, NULL);
    if (*out) status = 200;
done:
    free(text);
    yyjson_mut_doc_free(d);
    return status;
}
