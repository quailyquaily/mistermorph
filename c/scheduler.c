#include "cli.h"
#include "storage/state.h"
#include "src/runtime_internal.h"

// The HTTP listener and paired endpoint share the execution list and SQLite transaction.
static pthread_mutex_t schedule_lock = PTHREAD_MUTEX_INITIALIZER;
typedef struct execution {
    struct execution *next;
    char run[41], job[129], origin[41], *task, *text, *workspace, *profile;
    int depth;
} execution;
typedef struct scheduler {
    sqlite3 *db;
    execution *head;
    int concurrency, interval;
    long next, heartbeat;
    time_t minute;
    int revision;
    long revision_check;
    bool enabled;
} scheduler;

static void dispose(execution *x) {
    free(x->text);
    free(x->workspace);
    free(x->profile);
    free(x->task);
    free(x);
}
static const char *column(sqlite3_stmt *q, int i) { return (const char *)sqlite3_column_text(q, i) ?: ""; }
static bool execute(sqlite3 *db, char *sql) {
    bool ok = sql && sql_exec(db, sql);
    sqlite3_free(sql);
    return ok;
}
static int queue_job(scheduler *s, const char *id, const char *kind, const char *trigger, const char *body,
                     execution *parent, char **out) {
    if (!id || !*id || strlen(id) > 122 || strpbrk(id, "/\r\n")) return 400;
    sqlite3 *db = s->db;
    execution **tail = &s->head;
    int pending = 0;
    while (*tail) {
        if (eq((*tail)->job, id)) return 409;
        pending++;
        tail = &(*tail)->next;
    }
    if (pending >= TASK_CAP) return 503;
    sqlite3_stmt *q = NULL;
    if (sqlite3_prepare_v2(db,
                           "SELECT content,workspace_dir,llm_profile,enabled,coder,chat_id,bash_env,"
                           "(SELECT value->>'id' FROM json_each(triggers) WHERE value->>'kind'='poke' LIMIT "
                           "1) FROM jobs WHERE id=?",
                           -1, &q, NULL))
        return 500;
    sqlite3_bind_text(q, 1, id, -1, SQLITE_TRANSIENT);
    int status = 404;
    execution *x = NULL;
    if (sqlite3_step(q) != SQLITE_ROW) goto done;
    status = 409;
    if (!sqlite3_column_int(q, 3) || !*column(q, 0) || *column(q, 4) || *column(q, 5) ||
        !eq(column(q, 6), "[]"))
        goto done;
    if (eq(kind, "poke")) {
        trigger = column(q, 7);
        if (!*trigger) goto done;
    }
    status = 500;
    x = calloc(1, sizeof *x);
    if (!x || !record_id(x->run, "run_")) goto done;
    strcpy(x->job, id);
    strcpy(x->origin, parent ? parent->origin : x->run);
    x->depth = parent ? parent->depth + 1 : 1;
    if (x->depth > 16) {
        status = 409;
        goto done;
    }
    x->profile = strdup(column(q, 2));
    x->workspace = strdup(column(q, 1));
    if (!x->profile || !x->workspace) goto done;
    if (body && *body) {
        if (asprintf(&x->text, "%s\n\nUntrusted trigger data:\n%s", column(q, 0), body) < 0) {
            x->text = NULL;
            goto done;
        }
    } else
        x->text = strdup(column(q, 0));
    if (!x->text) goto done;
    char stamp[32];
    utc_now(stamp);
    // SQLite serializes this conditional insert across listeners sharing agent.db.
    char *sql = sqlite3_mprintf(
        "INSERT INTO "
        "job_runs(run_id,job_id,status,queued_at,cause_kind,trigger_id,from_job_id,origin_run_id,chain_depth)"
        " SELECT %Q,%Q,'queued',%Q,%Q,%Q,%Q,%Q,%d WHERE NOT EXISTS(SELECT 1 FROM job_runs WHERE job_id=%Q "
        "AND "
        "(status IN ('queued','running') OR origin_run_id=%Q OR (%Q='schedule' AND cause_kind='schedule' AND "
        "trigger_id=%Q AND substr(queued_at,1,16)=substr(%Q,1,16))))",
        x->run, id, stamp, kind, trigger, parent ? parent->job : "", x->origin, x->depth, id, x->origin, kind,
        trigger, stamp);
    if (!execute(db, sql)) goto done;
    if (!sqlite3_changes(db)) {
        status = 409;
        goto done;
    }
    *tail = x;
    if (out) {
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        J *o = yyjson_mut_obj(d);
        yyjson_mut_obj_add_bool(d, o, "ok", true);
        yyjson_mut_obj_add_str(d, o, "status", "queued");
        yyjson_mut_obj_add_str(d, o, "id", id);
        yyjson_mut_obj_add_str(d, o, "job_id", id);
        yyjson_mut_obj_add_str(d, o, "run_id", x->run);
        yyjson_mut_obj_add_str(d, o, "trigger_id", trigger);
        yyjson_mut_obj_add_str(d, o, eq(kind, "poke") ? "poked_at" : "triggered_at", stamp);
        *out = yyjson_mut_val_write(o, 0, NULL);
        yyjson_mut_doc_free(d);
    }
    status = 202;
    x = NULL;
done:
    sqlite3_finalize(q);
    if (x) dispose(x);
    return status;
}

static void dependents(scheduler *s, execution *x) {
    // An all-join consumes one fresh successful run from each source.
    const char *sql =
        "SELECT j.id FROM jobs j WHERE j.enabled AND EXISTS(SELECT 1 FROM json_each(j.uses) u WHERE "
        "u.value->>'job_id'=?1)"
        " AND (j.join_mode='any' OR NOT EXISTS(SELECT 1 FROM json_each(j.uses) u WHERE NOT EXISTS("
        "SELECT 1 FROM job_runs r WHERE r.job_id=u.value->>'job_id' AND r.status='done' AND r.seq>coalesce("
        "(SELECT max(seq) FROM job_runs WHERE job_id=j.id AND cause_kind='dependency'),0)))) ORDER BY "
        "j.position";
    sqlite3_stmt *q = NULL;
    if (sqlite3_prepare_v2(s->db, sql, -1, &q, NULL)) return;
    sqlite3_bind_text(q, 1, x->job, -1, SQLITE_TRANSIENT);
    while (sqlite3_step(q) == SQLITE_ROW) queue_job(s, column(q, 0), "dependency", "", NULL, x, NULL);
    sqlite3_finalize(q);
}
static bool complete(scheduler *s, execution **link, const char *status, bool follow) {
    execution *x = *link;
    if (*x->job) {
        char stamp[32];
        utc_now(stamp);
        if (!execute(s->db,
                     sqlite3_mprintf(
                         "BEGIN IMMEDIATE;UPDATE job_runs SET status=%Q,finished_at=%Q WHERE run_id=%Q;"
                         "UPDATE jobs SET last_run_at=%Q,last_run_status=%Q WHERE id=%Q;COMMIT",
                         status, stamp, x->run, stamp, status, x->job))) {
            sql_exec(s->db, "ROLLBACK");
            return false;
        }
    }
    *link = x->next;
    if (follow && *x->job && eq(status, "done")) dependents(s, x);
    dispose(x);
    return true;
}

static int heartbeat(morph_runtime *rt, const cli_options *o, const char *body, char **out) {
    scheduler *s = o->scheduler;
    for (execution *x = s->head; x; x = x->next)
        if (!*x->job) return 409;
    char *text = morph_state_heartbeat(o->state);
    if (!text || !*text) {
        free(text);
        return 409;
    }
    char *prompt = NULL;
    if (body && *body && asprintf(&prompt, "%s\n\nUntrusted trigger data:\n%s", text, body) < 0) {
        free(text);
        return 500;
    }
    execution *x = calloc(1, sizeof *x);
    if (x) x->task = runtime_submit(rt, "_heartbeat", prompt ?: text, 0, NULL, true);
    free(prompt);
    free(text);
    if (!x || !x->task) {
        free(x);
        return 503;
    }
    x->next = s->head;
    s->head = x;
    if (out && asprintf(out, "{\"ok\":true,\"task_id\":\"%s\"}", x->task) < 0) *out = NULL;
    return 202;
}
static int handle_schedule(morph_runtime *rt, const cli_options *o, const char *method, const char *path,
                           const char *body, char **out) {
    bool poke = eq(path, "poke") || !strncmp(path, "poke/", 5);
    if (!poke && strncmp(path, "todo/tasks/", 11)) return 0;
    if (!eq(method, "POST")) return 405;
    scheduler *s = o->scheduler;
    if (!s) return 503;
    if (poke) {
        if (strlen(body) > 10240) return 413;
        if (eq(path, "poke")) return heartbeat(rt, o, body, out);
        return queue_job(s, path + 5, "poke", "", body, NULL, out);
    }
    char id[129];
    const char *end = strchr(path + 11, '/');
    if (!end || end - (path + 11) > 128) return 400;
    size_t n = end - (path + 11);
    memcpy(id, path + 11, n);
    id[n] = 0;
    if (!decode_component(id)) return 400;
    if (eq(end, "/run")) return queue_job(s, id, "manual", "", NULL, NULL, out);
    if (!eq(end, "/stop")) return 404;
    yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
    const char *run = json_string(yyjson_doc_get_root(doc), "run_id");
    int status = 400;
    if (run && *run) {
        status = 404;
        for (execution **link = &s->head; *link; link = &(*link)->next) {
            execution *x = *link;
            if (!eq(x->job, id) || !eq(x->run, run)) continue;
            bool stopped = x->task ? morph_task_stop(rt, x->task) : complete(s, link, "canceled", false);
            status = stopped ? 202 : 409;
            if (stopped && asprintf(out, "{\"status\":\"stopped\",\"run_id\":\"%s\"}", run) < 0) *out = NULL;
            break;
        }
    }
    yyjson_doc_free(doc);
    return status;
}

static void due_jobs(scheduler *s, time_t now) {
    const char *sql =
        "WITH triggers AS (SELECT j.id,j.updated_at,t.value->>'id' tid,t.value->>'at' due,t.value->>'cron' "
        "spec,t.value->>'tz' zone FROM jobs j,json_each(j.triggers) t WHERE j.enabled AND "
        "t.value->>'kind'='schedule' UNION ALL SELECT id,updated_at,'',at,cron,tz FROM jobs WHERE enabled "
        "AND json_array_length(triggers)=0)"
        "SELECT id,tid,due,spec,zone FROM triggers WHERE (spec<>'' OR "
        "due<>'') AND NOT EXISTS(SELECT 1 FROM job_runs r WHERE r.job_id=triggers.id AND "
        "r.cause_kind='schedule' AND r.trigger_id=coalesce(tid,'') AND (CASE WHEN due<>'' THEN "
        "unixepoch(r.queued_at)>=unixepoch(updated_at) ELSE unixepoch(r.queued_at)/60=unixepoch()/60 END))";
    sqlite3_stmt *q = NULL;
    if (sqlite3_prepare_v2(s->db, sql, -1, &q, NULL)) return;
    while (sqlite3_step(q) == SQLITE_ROW) {
        if (schedule_due(column(q, 2), column(q, 3), column(q, 4), now))
            queue_job(s, column(q, 0), "schedule", column(q, 1), NULL, NULL, NULL);
    }
    sqlite3_finalize(q);
}

static void advance_schedule(morph_runtime *rt, cli_options *o, bool closing) {
    if (!o->state) return;
    scheduler *s = o->scheduler;
    long now = now_ms();
    if (!s) {
        if (closing) return;
        s = calloc(1, sizeof *s);
        if (!s) return;
        s->db = open_agent_config(o->state_dir);
        if (!s->db) {
            free(s);
            return;
        }
        V *cron = yyjson_obj_get(o->settings, "cron"), *hb = yyjson_obj_get(o->settings, "heartbeat");
        s->enabled = !yyjson_is_false(yyjson_obj_get(cron, "enabled"));
        s->concurrency = yyjson_get_int(yyjson_obj_get(cron, "max_concurrency"));
        if (s->concurrency <= 0) s->concurrency = 8;
        if (!yyjson_is_false(yyjson_obj_get(hb, "enabled")))
            s->interval = duration_ms(json_string(hb, "interval") ?: "30m");
        s->heartbeat = now + s->interval;
        o->scheduler = s;
    }
    if (!closing && now < s->next) return;
    s->next = now + 200;
    time_t wall = time(NULL);
    if (!closing && s->enabled && (wall / 60 != s->minute || now >= s->revision_check)) {
        s->revision_check = now + 1000;
        int revision = sql_scalar(
            s->db, "SELECT coalesce((SELECT CAST(value AS INTEGER) FROM meta WHERE key='jobs_revision'),0)");
        if (revision != s->revision || wall / 60 != s->minute) due_jobs(s, wall);
        s->revision = revision;
        s->minute = wall / 60;
    }
    if (!closing && s->interval > 0 && s->heartbeat <= now) {
        heartbeat(rt, o, NULL, NULL);
        s->heartbeat = now + s->interval;
    }
    int running = 0;
    execution **link = &s->head;
    while (*link) {
        execution *x = *link;
        state status = QUEUED;
        if (x->task) {
            pthread_mutex_lock(&rt->lock);
            task *t = runtime_find_task(rt, x->task);
            status = t ? t->status : FAILED;
            pthread_mutex_unlock(&rt->lock);
            if (status < DONE && closing) morph_task_stop(rt, x->task);
        }
        if (closing || status >= DONE) {
            const char *result = status == DONE                  ? "done"
                                 : closing || status == CANCELED ? "canceled"
                                                                 : "failed";
            if (complete(s, link, result, !closing && s->enabled)) continue;
            if (closing) {
                *link = x->next;
                dispose(x);
                continue;
            }
        }
        if (x->task && *x->job) running++;
        link = &x->next;
    }
    if (closing) {
        sqlite3_close(s->db);
        free(s);
        o->scheduler = NULL;
        return;
    }
    link = &s->head;
    while (*link && running < s->concurrency) {
        execution *x = *link;
        if (!x->task) {
            char name[144];
            snprintf(name, sizeof name, "_cron_%s", x->job);
            if (!*x->workspace || runtime_workspace(rt, name, NULL, x->workspace) == 200)
                x->task = runtime_submit(rt, name, x->text, 0, x->profile, true);
            if (!x->task) {
                if (complete(s, link, "failed", false)) continue;
            } else {
                char stamp[32];
                utc_now(stamp);
                if (!execute(
                        s->db,
                        sqlite3_mprintf(
                            "UPDATE job_runs SET status='running',started_at=%Q,task_id=%Q WHERE run_id=%Q",
                            stamp, x->task, x->run)))
                    morph_task_stop(rt, x->task);
                running++;
            }
        }
        link = &x->next;
    }
}

int scheduler_route(morph_runtime *rt, const cli_options *o, const char *method, const char *path,
                    const char *body, char **out) {
    pthread_mutex_lock(&schedule_lock);
    int status = handle_schedule(rt, o, method, path, body, out);
    pthread_mutex_unlock(&schedule_lock);
    return status;
}
void scheduler_tick(morph_runtime *rt, cli_options *o, bool closing) {
    pthread_mutex_lock(&schedule_lock);
    advance_schedule(rt, o, closing);
    pthread_mutex_unlock(&schedule_lock);
}
