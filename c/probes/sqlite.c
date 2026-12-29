#include <sqlite3.h>
#include <stdio.h>

int main(void) {
    printf("SQLite %s, threadsafe=%d\n", sqlite3_libversion(), sqlite3_threadsafe());
    return sqlite3_libversion_number() != SQLITE_VERSION_NUMBER;
}
