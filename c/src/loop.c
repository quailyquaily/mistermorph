#include "internal.h"
#include <ctype.h>
#include <strings.h>

static bool timing(const char *k) {
    size_t n = strlen(k);
    if (!strcasecmp(k, "timestamp") || !strcasecmp(k, "duration") || !strcasecmp(k, "elapsed")) return true;
    if (n > 3 && (!strcasecmp(k + n - 3, "_ms") || !strcasecmp(k + n - 3, "_at"))) return true;
    if (n <= 2) return false;
    if (eq(k + n - 2, "Ms") || eq(k + n - 2, "At")) return true;
    if (eq(k + n - 2, "MS"))
        for (size_t i = 0; i < n - 2; i++)
            if (islower((unsigned char)k[i])) return true;
    return false;
}

// Object keys are unordered. Arrays and the data inside timing-like arguments
// remain significant. Only observations drop volatile fields.
static uint64_t fingerprint(V *v, bool observation, unsigned depth) {
    size_t i, n;
    V *k, *item;
    uint64_t h = 14695981039346656037ULL;
    if (depth < 128 && yyjson_is_obj(v)) {
        yyjson_obj_foreach(v, i, n, k, item) {
            const char *key = yyjson_get_str(k);
            if (observation && timing(key)) continue;
            h += hash_string(fingerprint(item, observation, depth + 1), key, false);
        }
        return h;
    }
    if (depth < 128 && yyjson_is_arr(v)) {
        h++;
        yyjson_arr_foreach(v, i, n, item) h =
            (h ^ fingerprint(item, observation, depth + 1)) * 1099511628211ULL;
        return h;
    }
    char *s = yyjson_val_write(v, 0, NULL);
    h = hash_string(h, s ?: "", false);
    free(s);
    return h;
}

static bool timestamp(const char *s, size_t n) {
    if (n && s[n - 1] == '\r') n--;
    if (n >= 2 && s[0] == '[' && s[n - 1] == ']') {
        s++;
        n -= 2;
    }
    if (n == 13 && *s != '0') return strspn(s, "0123456789") == 13;
    if (n < 20 || n > 48) return false;
    struct tm tm = {0};
    const char *p = strptime(s, "%Y-%m-%dT%H:%M:%S", &tm);
    if (!p) return false;
    if (*p == '.') {
        p++;
        p += strspn(p, "0123456789");
    }
    if (*p == 'Z') return p + 1 == s + n;
    return s + n - p == 6 && (*p == '+' || *p == '-') && p[3] == ':' && strspn(p + 1, "0123456789") == 2 &&
           strspn(p + 4, "0123456789") == 2;
}

static uint64_t digest(const char *s, bool observation) {
    while (isspace((unsigned char)*s)) s++;
    const char *end = s + strlen(s);
    while (end > s && isspace((unsigned char)end[-1])) end--;
    bool prefix = false;
    while (observation) {
        const char *nl = memchr(s, '\n', end - s);
        if (!nl || !timestamp(s, nl - s)) break;
        s = nl + strspn(nl, "\r\n");
        prefix = true;
    }
    uint64_t h = 14695981039346656037ULL;
    yyjson_doc *doc = (*s == '{' || *s == '[') ? yyjson_read(s, end - s, 0) : NULL;
    if (doc) {
        h = fingerprint(yyjson_doc_get_root(doc), observation, 0);
        yyjson_doc_free(doc);
    } else
        for (; s < end; s++) h = (h ^ (unsigned char)*s) * 1099511628211ULL;
    return prefix ? ~h : h;
}

static uint64_t value(J *e, const char *key) { return yyjson_mut_get_uint(get(e, key)); }
static J *find_call(J *table, const char *name, uint64_t args) {
    size_t i, n;
    J *e;
    each(table, i, n, e) if (eq(name, str(e, "name")) && value(e, "args") == args) return e;
    return NULL;
}

unsigned loop_blocked(morph_run *r, const char *name, const char *args) {
    unsigned limit =
        r->engine && r->engine->cfg.repeat_limit > 0 ? (unsigned)r->engine->cfg.repeat_limit : 256;
    if (value(get(r->state, "tool_counts"), name) >= limit) return 1;
    J *e = find_call(get(r->state, "loop"), name, digest(args, false));
    if (!e) return 0;
    if (!eq(name, "tool_search") && (value(e, "extra") || (value(e, "same") < 4 && value(e, "runs") < 19)))
        return 0;
    unsigned blocked = value(e, "blocked") + 1;
    number(r, e, "blocked", blocked);
    return blocked;
}

// Keep the three active signatures in the checkpoint, independent of history compaction.
void loop_observe(morph_run *r, const char *name, const char *args, const char *output) {
    J *counts = get(r->state, "tool_counts");
    if (!counts) counts = yyjson_mut_obj_add_obj(r->doc, r->state, "tool_counts");
    yyjson_mut_obj_put(counts, yyjson_mut_strcpy(r->doc, name),
                       yyjson_mut_uint(r->doc, value(counts, name) + 1));
    J *table = get(r->state, "loop");
    if (!table) table = yyjson_mut_obj_add_arr(r->doc, r->state, "loop");
    uint64_t a = digest(args, false), o = digest(output, true);
    J *e = find_call(table, name, a);
    if (!e) {
        if (count(table) >= 3) yyjson_mut_arr_clear(table);
        size_t i, n;
        each(table, i, n, e) {
            number(r, e, "extra", 1);
            number(r, e, "blocked", 0);
        }
        e = yyjson_mut_arr_add_obj(r->doc, table);
        put(r, e, "name", name);
        number(r, e, "args", a);
    }
    number(r, e, "blocked", 0);
    number(r, e, "extra", 0);
    number(r, e, "runs", value(e, "runs") + 1);
    number(r, e, "same", value(e, "output") == o ? value(e, "same") + 1 : 1);
    number(r, e, "output", o);
}
