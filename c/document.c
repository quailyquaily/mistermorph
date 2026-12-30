#include "cli.h"
#include "src/transport.h"
#include <yaml.h>
#include <ctype.h>
#include <strings.h>

// Decode mappings once for the config CLI, model profiles and MCP. Bound
// both alias expansion and nesting before allocating the destination tree.
static J *convert(yyjson_mut_doc *doc, yaml_document_t *src, int id, unsigned depth, size_t *left) {
    yaml_node_t *v = yaml_document_get_node(src, id);
    if (!v || !depth || *left < 32) return NULL;
    *left -= 32;
    if (v->type == YAML_MAPPING_NODE) {
        J *obj = yyjson_mut_obj(doc);
        for (yaml_node_pair_t *p = v->data.mapping.pairs.start; p < v->data.mapping.pairs.top; p++) {
            yaml_node_t *key = yaml_document_get_node(src, p->key);
            if (!key || key->type != YAML_SCALAR_NODE) return NULL;
            const char *name = (const char *)key->data.scalar.value;
            if (key->data.scalar.length > *left) return NULL;
            *left -= key->data.scalar.length;
            if (strlen(name) != key->data.scalar.length || get(obj, name) || eq(name, "<<")) return NULL;
            J *item = convert(doc, src, p->value, depth - 1, left);
            if (!item || !yyjson_mut_obj_add(obj, yyjson_mut_strcpy(doc, name), item)) return NULL;
        }
        return obj;
    }
    if (v->type == YAML_SEQUENCE_NODE) {
        J *arr = yyjson_mut_arr(doc);
        for (yaml_node_item_t *p = v->data.sequence.items.start; p < v->data.sequence.items.top; p++) {
            J *item = convert(doc, src, *p, depth - 1, left);
            if (!item || !yyjson_mut_arr_append(arr, item)) return NULL;
        }
        return arr;
    }
    if (v->type != YAML_SCALAR_NODE) return NULL;
    const char *s = (const char *)v->data.scalar.value;
    size_t n = v->data.scalar.length;
    if (strlen(s) != n || n > *left) return NULL;
    *left -= n;
    if (v->data.scalar.style == YAML_PLAIN_SCALAR_STYLE) {
        if (!*s || !strcasecmp(s, "null") || eq(s, "~")) return yyjson_mut_null(doc);
        if (!strcasecmp(s, "true") || !strcasecmp(s, "false"))
            return yyjson_mut_bool(doc, !strcasecmp(s, "true"));
        if (isdigit((unsigned char)*s) || *s == '-') {
            yyjson_doc *num = yyjson_read(s, n, 0);
            if (num) {
                J *val = yyjson_val_mut_copy(doc, yyjson_doc_get_root(num));
                yyjson_doc_free(num);
                return val;
            }
        }
    }
    return yyjson_mut_strcpy(doc, s);
}

J *parse_value(yyjson_mut_doc *doc, const char *input) {
    yaml_parser_t parser;
    yaml_document_t tree;
    if (!yaml_parser_initialize(&parser)) return NULL;
    yaml_parser_set_input_string(&parser, (const unsigned char *)input, strlen(input));
    J *value = NULL;
    size_t left = 4 * 1024 * 1024;
    if (yaml_parser_load(&parser, &tree)) {
        if (yaml_document_get_root_node(&tree)) {
            value = convert(doc, &tree, 1, 80, &left);
            yaml_document_delete(&tree);
            if (yaml_parser_load(&parser, &tree)) {
                if (yaml_document_get_root_node(&tree)) value = NULL;
                yaml_document_delete(&tree);
            } else
                value = NULL;
        } else {
            yaml_document_delete(&tree);
            value = yyjson_mut_str(doc, "");
        }
    }
    yaml_parser_delete(&parser);
    return value;
}

char *read_document(const char *path) {
    FILE *fp = eq(path, "-") ? stdin : fopen(path, "rb");
    if (!fp) return NULL;
    char *input = NULL;
    size_t len = 0;
    char buf[8192];
    bool ok = true;
    for (size_t n; (n = fread(buf, 1, sizeof(buf), fp));) {
        if (memchr(buf, 0, n) || !append_text(&input, &len, buf, n)) {
            ok = false;
            break;
        }
    }
    ok = ok && !ferror(fp);
    if (fp != stdin) fclose(fp);
    if (!ok) {
        free(input);
        return NULL;
    }
    return input ?: strdup("");
}

yyjson_doc *read_config(const char *path) {
    char *input = read_document(path);
    if (!input) return NULL;
    yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
    J *root = *input ? parse_value(doc, input) : yyjson_mut_obj(doc);
    yyjson_doc *out = NULL;
    if (yyjson_mut_is_obj(root)) {
        yyjson_mut_doc_set_root(doc, root);
        out = yyjson_mut_doc_imut_copy(doc, NULL);
    }
    yyjson_mut_doc_free(doc);
    free(input);
    return out;
}

static int encode(yaml_document_t *doc, J *v, unsigned depth) {
    if (!depth) return 0;
    size_t i, n;
    J *key, *item;
    if (yyjson_mut_is_obj(v)) {
        int obj = yaml_document_add_mapping(doc, NULL, YAML_BLOCK_MAPPING_STYLE);
        yyjson_mut_obj_foreach(v, i, n, key, item) {
            int k = encode(doc, key, depth - 1), j = encode(doc, item, depth - 1);
            if (!obj || !k || !j || !yaml_document_append_mapping_pair(doc, obj, k, j)) return 0;
        }
        return obj;
    }
    if (yyjson_mut_is_arr(v)) {
        int arr = yaml_document_add_sequence(doc, NULL, YAML_BLOCK_SEQUENCE_STYLE);
        each(v, i, n, item) {
            int j = encode(doc, item, depth - 1);
            if (!arr || !j || !yaml_document_append_sequence_item(doc, arr, j)) return 0;
        }
        return arr;
    }
    const char *s = yyjson_mut_get_str(v);
    char *raw = NULL;
    yaml_scalar_style_t style = YAML_PLAIN_SCALAR_STYLE;
    if (!s)
        s = raw = yyjson_mut_val_write(v, 0, NULL);
    else if (!*s || !strcasecmp(s, "null") || !strcasecmp(s, "true") || !strcasecmp(s, "false") ||
             strchr("~0123456789.+-", *s))
        style = YAML_DOUBLE_QUOTED_SCALAR_STYLE;
    int id = s ? yaml_document_add_scalar(doc, NULL, (const yaml_char_t *)s, -1, style) : 0;
    free(raw);
    return id;
}

typedef struct {
    char *s;
    size_t len;
} yaml_output_buffer;
static int write_yaml(void *data, unsigned char *bytes, size_t n) {
    yaml_output_buffer *b = data;
    return append_text(&b->s, &b->len, (const char *)bytes, n);
}

char *encode_config(J *root, bool json) {
    if (json) return yyjson_mut_val_write(root, YYJSON_WRITE_PRETTY, NULL);
    yaml_document_t doc;
    yaml_emitter_t emitter;
    if (!yaml_document_initialize(&doc, NULL, NULL, NULL, 1, 1)) return NULL;
    if (!encode(&doc, root, 80) || !yaml_emitter_initialize(&emitter)) {
        yaml_document_delete(&doc);
        return NULL;
    }
    yaml_output_buffer out = {0};
    yaml_emitter_set_unicode(&emitter, 1);
    yaml_emitter_set_output(&emitter, write_yaml, &out);
    bool ok = yaml_emitter_dump(&emitter, &doc) && yaml_emitter_close(&emitter);
    yaml_emitter_delete(&emitter);
    if (ok) return out.s;
    free(out.s);
    return NULL;
}
