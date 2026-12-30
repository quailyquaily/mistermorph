#include "internal.h"
#include <assert.h>

// Deterministic mutation runner. A failing iteration can be replayed with
// the same seed and iteration count without external fuzzing dependencies.
static uint32_t seed;
static unsigned random_word(void) {
    seed ^= seed << 13;
    seed ^= seed >> 17;
    seed ^= seed << 5;
    return seed;
}
int main(int argc, char **argv) {
    unsigned iterations = argc > 1 ? strtoul(argv[1], NULL, 10) : 100000;
    seed = argc > 2 ? strtoul(argv[2], NULL, 10) : 427901;
    unsigned initial = seed;
    const char *corpus[] = {"*/10 8-18 * * 1,3,5",
                            "0 0 * * 7",
                            "1-2/3 9 4 5 0",
                            "* * * * *",
                            "$.profiles.0.name",
                            "a.b.c",
                            "a.18446744073709551616.z",
                            "$mcp_local",
                            "model",
                            "9 5 1 * 7",
                            "x...y",
                            "_",
                            "..",
                            "name",
                            ""};
    const char alphabet[] = "01+.,-/* 279$[]_abcdefghij\"\\\t\r\n";
    struct tm when = {.tm_hour = 9, .tm_mday = 1, .tm_mon = 4};
    for (unsigned i = 0; i < iterations; i++) {
        char buf[256] = {0};
        strcpy(buf, corpus[random_word() % (sizeof corpus / sizeof *corpus)]);
        unsigned edits = 1 + random_word() % 16;
        for (unsigned j = 0; j < edits; j++) {
            size_t pos = random_word() % (strlen(buf) + 1);
            buf[pos] =
                random_word() % 5 ? alphabet[random_word() % (sizeof alphabet - 1)] : (char)random_word();
        }
        cron_matches(buf, &when);
        task_ref(buf, "mcp_", "local");
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        J *root = yyjson_mut_obj(d), *found = NULL;
        if (change_value(d, root, buf, yyjson_mut_uint(d, i), false, NULL)) {
            assert(change_value(d, root, buf, NULL, false, &found));
            assert(yyjson_mut_get_uint(found) == i);
            assert(change_value(d, root, buf, NULL, true, NULL));
            assert(!change_value(d, root, buf, NULL, false, &found));
        }
        yyjson_mut_doc_free(d);
    }
    printf("mutations=%u seed=%u\n", iterations, initial);
}
