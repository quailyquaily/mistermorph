#include "state.h"
#include <zlib.h>
#include <ctype.h>

static void *allocate(void *ctx, unsigned count, unsigned size) {
    (void)ctx;
    return calloc(count, size);
}
static void release(void *ctx, void *p) {
    (void)ctx;
    free(p);
}

// Go's compress/flate uses raw DEFLATE, with no zlib or gzip header.
enum { PAYLOAD_LIMIT = 32 * 1024 * 1024 };
void *raw_deflate(const char *json, size_t *len) {
    size_t n = strlen(json);
    if (n > PAYLOAD_LIMIT) return NULL;
    z_stream z = {.zalloc = allocate, .zfree = release, .next_in = (Bytef *)json, .avail_in = (unsigned)n};
    if (deflateInit2(&z, Z_DEFAULT_COMPRESSION, Z_DEFLATED, -MAX_WBITS, 8, Z_DEFAULT_STRATEGY) != Z_OK)
        return NULL;
    z.avail_out = deflateBound(&z, n);
    void *blob = z.next_out = malloc(z.avail_out);
    if (blob && deflate(&z, Z_FINISH) == Z_STREAM_END)
        *len = z.total_out;
    else {
        free(blob);
        blob = NULL;
    }
    deflateEnd(&z);
    return blob;
}

char *raw_inflate(const void *data, size_t len) {
    if (!data || !len || len > PAYLOAD_LIMIT * 2) return NULL;
    z_stream z = {.zalloc = allocate, .zfree = release, .next_in = (Bytef *)data, .avail_in = (unsigned)len};
    if (inflateInit2(&z, -MAX_WBITS) != Z_OK) return NULL;
    char *out = NULL;
    for (size_t cap = 4096; cap <= PAYLOAD_LIMIT; cap *= 2) {
        char *p = realloc(out, cap + 1);
        if (!p) break;
        out = p;
        z.next_out = (Bytef *)out + z.total_out;
        z.avail_out = cap - z.total_out;
        int rc = inflate(&z, Z_NO_FLUSH);
        if (rc == Z_STREAM_END && !z.avail_in && !memchr(out, 0, z.total_out)) {
            out[z.total_out] = 0;
            inflateEnd(&z);
            return out;
        }
        if (rc != Z_OK || z.avail_out) break;
    }
    inflateEnd(&z);
    free(out);
    return NULL;
}

char *index_text(const char *domain, const char *type, V *payload) {
    const char *text = NULL;
    char *structured = NULL;
    V *task = yyjson_obj_get(payload, "task");
    if (eq(domain, "task") && eq(type, "task_upsert"))
        text = json_string(task, "task");
    else if (eq(domain, "conversation") && eq(type, "untriggered_inbound"))
        text = json_string(payload, "text");
    else if (eq(domain, "task") && eq(type, "task_update")) {
        const char *status = json_string(task, "status") ?: "";
        if (eq(status, "done") || eq(status, "failed") || eq(status, "canceled")) {
            V *final = yyjson_obj_get(yyjson_obj_get(task, "result"), "final");
            V *output = yyjson_obj_get(final, "output");
            text = json_string(final, "output");
            if (!text && output && !yyjson_is_null(output))
                text = structured = yyjson_val_write(output, 0, NULL);
        }
    }
    if (!text) return strdup("");
    while (isspace((unsigned char)*text)) text++;
    size_t n = strlen(text);
    while (n && isspace((unsigned char)text[n - 1])) n--;
    if (n > 16384) {
        n = 16384;
        while (n && (text[n] & 0xc0) == 0x80) n--;
    }
    char *out = strndup(text, n);
    free(structured);
    return out;
}
