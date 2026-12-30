#include "storage/state.h"
#include "morph_sqlite.h"
#include <sqlite3.h>
#include <string.h>

static bool load(void *db, const char *topic, char **json) {
    *json = NULL;
    sqlite3_stmt *stmt = NULL;
    bool ok = false;
    if (sqlite3_prepare_v2(db, "SELECT history FROM morph_sessions WHERE topic=?1", -1, &stmt, NULL) ==
            SQLITE_OK &&
        sqlite3_bind_text(stmt, 1, topic, -1, SQLITE_STATIC) == SQLITE_OK) {
        int rc = sqlite3_step(stmt);
        if (rc == SQLITE_DONE) ok = true;
        if (rc == SQLITE_ROW) {
            const unsigned char *text = sqlite3_column_text(stmt, 0);
            ok = text && (*json = strdup((const char *)text));
        }
    }
    sqlite3_finalize(stmt);
    return ok;
}

static bool save(void *db, const char *topic, const char *json) {
    sqlite3_stmt *stmt = NULL;
    const char *sql = "INSERT INTO morph_sessions(topic,history) VALUES(?1,?2) "
                      "ON CONFLICT(topic) DO UPDATE SET history=excluded.history";
    bool ok = sqlite3_prepare_v2(db, sql, -1, &stmt, NULL) == SQLITE_OK &&
              sqlite3_bind_text(stmt, 1, topic, -1, SQLITE_STATIC) == SQLITE_OK &&
              sqlite3_bind_text(stmt, 2, json, -1, SQLITE_STATIC) == SQLITE_OK &&
              sqlite3_step(stmt) == SQLITE_DONE;
    return sqlite3_finalize(stmt) == SQLITE_OK && ok;
}

static char *topics(void *data) {
    return sqlite_topic_ids(data, "SELECT json_group_array(topic) FROM (SELECT topic FROM morph_sessions "
                                  "ORDER BY rowid DESC LIMIT 512)");
}

bool morph_sqlite_open(morph_store *store, const char *path) {
    sqlite3 *db = NULL;
    int flags = SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE | SQLITE_OPEN_FULLMUTEX | SQLITE_OPEN_NOFOLLOW;
    if (!store || !path || !*path || !sqlite3_threadsafe()) return false;
    if (sqlite3_open_v2(path, &db, flags, NULL) != SQLITE_OK ||
        sqlite3_exec(
            db, "CREATE TABLE IF NOT EXISTS morph_sessions(topic TEXT PRIMARY KEY,history TEXT NOT NULL)",
            NULL, NULL, NULL) != SQLITE_OK) {
        sqlite3_close(db);
        return false;
    }
    *store = (morph_store){.data = db, .load = load, .save = save, .topics = topics};
    return true;
}

void morph_sqlite_close(morph_store *store) {
    if (store && store->data) {
        sqlite3_close(store->data);
        *store = (morph_store){0};
    }
}
