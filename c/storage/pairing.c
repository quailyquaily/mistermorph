#include "state.h"

// First startup reuses the active code if present. Rotation replaces it in
// one transaction and keeps Go's bounded retirement history.
bool store_pairing_code(const char *root, char code[44], char rid[65], bool rotate) {
    sqlite3 *db = open_agent_config(root);
    if (!db) return false;
    sqlite3_stmt *q = NULL;
    bool ok = sql_exec(db, "BEGIN IMMEDIATE");
    if (!ok) goto done;
    if (rotate) {
        ok = sql_exec(db, "UPDATE console_pairing_codes SET status='retired',"
                          "retired_at=strftime('%Y-%m-%dT%H:%M:%SZ','now'),"
                          "expires_at=strftime('%Y-%m-%dT%H:%M:%SZ','now','+30 days') WHERE status='active';"
                          "DELETE FROM console_pairing_revoked_clients;");
        if (!ok) goto done;
    }
    ok = sql_exec(db, "DELETE FROM console_pairing_codes WHERE status='retired' AND "
                      "((expires_at<>'' AND expires_at<=strftime('%Y-%m-%dT%H:%M:%SZ','now')) OR id NOT IN "
                      "(SELECT id FROM console_pairing_codes WHERE status='retired' ORDER BY retired_at "
                      "DESC,id DESC LIMIT 3));");
    if (!ok) goto done;
    // A code shared by revoked devices cannot authorize a code-only session.
    ok = !sqlite3_prepare_v2(
        db,
        "SELECT code,routing_id,EXISTS(SELECT 1 FROM console_pairing_revoked_clients r "
        "WHERE r.routing_id=c.routing_id) FROM console_pairing_codes c WHERE status='active'",
        -1, &q, NULL);
    if (!ok) goto done;
    int rc = sqlite3_step(q);
    if (rc == SQLITE_ROW) {
        ok =
            !sqlite3_column_int(q, 2) && sqlite3_column_bytes(q, 0) == 43 && sqlite3_column_bytes(q, 1) == 64;
        if (ok) {
            memcpy(code, sqlite3_column_text(q, 0), 44);
            memcpy(rid, sqlite3_column_text(q, 1), 65);
            ok = sqlite3_step(q) == SQLITE_DONE;
        }
    } else if (rc == SQLITE_DONE) {
        sqlite3_finalize(q);
        q = NULL;
        ok = !sqlite3_prepare_v2(db,
                                 "INSERT INTO console_pairing_codes(status,code,routing_id,created_at) "
                                 "VALUES('active',?1,?2,strftime('%Y-%m-%dT%H:%M:%SZ','now'))",
                                 -1, &q, NULL) &&
             !sqlite3_bind_text(q, 1, code, -1, SQLITE_STATIC) &&
             !sqlite3_bind_text(q, 2, rid, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    } else
        ok = false;
done:
    sqlite3_finalize(q);
    if (ok) ok = sql_exec(db, "COMMIT");
    if (!ok && !sqlite3_get_autocommit(db)) sql_exec(db, "ROLLBACK");
    sqlite3_close(db);
    return ok;
}
