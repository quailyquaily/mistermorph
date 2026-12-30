#include "collections.h"
#include <ctype.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>

void *array_grow(void *items, size_t count, size_t *capacity, size_t width) {
    if (count < *capacity) return items;
    size_t next = *capacity ? *capacity * 2 : 8;
    if (next <= count || next > SIZE_MAX / width) return NULL;
    void *p = realloc(items, next * width);
    if (p) *capacity = next;
    return p;
}

typedef struct map_entry {
    const char *key, *tag;
    size_t hash, value;
} entry;

size_t hash_string(size_t hash, const char *s, bool fold) {
    for (const unsigned char *p = (const unsigned char *)s; *p; p++)
        hash = (hash ^ (fold ? tolower(*p) : *p)) * 1099511628211ULL;
    return hash * 1099511628211ULL; // Include the string terminator between components.
}

static entry *probe(strmap *m, size_t hash, const char *key, const char *tag) {
    size_t mask = m->capacity - 1;
    for (size_t i = hash & mask;; i = (i + 1) & mask) {
        entry *e = &m->entries[i];
        if (!e->key || (e->hash == hash && !strcmp(e->tag, tag) &&
                        !(m->ignore_case ? strcasecmp(e->key, key) : strcmp(e->key, key))))
            return e;
    }
}

size_t *map_slot(strmap *m, const char *key, const char *tag, bool create) {
    size_t hash = hash_string(14695981039346656037ULL, key, m->ignore_case);
    hash = hash_string(hash, tag, false);
    entry *slot = m->capacity ? probe(m, hash, key, tag) : NULL;
    if (slot && slot->key) return &slot->value;
    if (!create) return NULL;
    if (m->used >= m->capacity - m->capacity / 4) {
        size_t cap = m->capacity ? m->capacity * 2 : 16;
        if (cap <= m->capacity || cap > SIZE_MAX / sizeof(entry)) return NULL;
        entry *items = calloc(cap, sizeof(entry));
        if (!items) return NULL;
        strmap old = *m;
        m->entries = items;
        m->capacity = cap;
        for (size_t i = 0; i < old.capacity; i++) {
            entry *e = &old.entries[i];
            if (e->key) *probe(m, e->hash, e->key, e->tag) = *e;
        }
        free(old.entries);
        slot = probe(m, hash, key, tag);
    }
    *slot = (entry){.key = key, .tag = tag, .hash = hash};
    m->used++;
    return &slot->value;
}

void map_clear(strmap *m) {
    if (m->used) memset(m->entries, 0, m->capacity * sizeof(entry));
    m->used = 0;
}
