#include <sqlite3.h>
#include <stdio.h>

int main(void) {
    int fts5 = sqlite3_compileoption_used("ENABLE_FTS5");
    printf("SQLite %s, threadsafe=%d, fts5=%d\n", sqlite3_libversion(), sqlite3_threadsafe(), fts5);
    return !fts5 || !sqlite3_threadsafe() || sqlite3_libversion_number() != SQLITE_VERSION_NUMBER;
}
