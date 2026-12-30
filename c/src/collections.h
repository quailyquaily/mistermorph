#ifndef MORPH_COLLECTIONS_H
#define MORPH_COLLECTIONS_H
#include <stdbool.h>
#include <stddef.h>

// Reserve space for one append. On failure the old allocation remains valid.
void *array_grow(void *items, size_t count, size_t *capacity, size_t width);

// Keys are borrowed string pairs. Only the first component can ignore case.
// Values start at zero. Insertion may invalidate all returned pointers.
typedef struct {
    struct map_entry *entries;
    size_t capacity, used;
    bool ignore_case;
} strmap;

size_t hash_string(size_t hash, const char *s, bool fold);
size_t *map_slot(strmap *map, const char *key, const char *tag, bool create);
void map_clear(strmap *map);
#endif
