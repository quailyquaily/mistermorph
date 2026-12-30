#include "internal.h"

// A path may traverse existing list entries, but never replace a scalar
// just because a child was requested.
bool change_value(yyjson_mut_doc *d, J *parent, const char *path, J *value, bool unset, J **found) {
    char *parts = strdup(path), *rest = parts, *key;
    bool ok = false;
    J *objects[80];
    char *names[80];
    size_t depth = 0;
    while (rest && (key = strsep(&rest, "."))) {
        if (!*key || depth >= 80) break;
        bool array = yyjson_mut_is_arr(parent);
        if (!array && !yyjson_mut_is_obj(parent)) {
            ok = unset;
            break;
        }
        size_t index = 0;
        if (array) {
            if (key[strspn(key, "0123456789")] || (index = strtoul(key, NULL, 10)) >= count(parent)) {
                ok = unset;
                break;
            }
        }
        J *v = array ? at(parent, index) : get(parent, key);
        if (!rest) {
            if (found) {
                *found = v;
                ok = v != NULL;
                break;
            }
            if (unset) {
                if (v) {
                    if (array)
                        yyjson_mut_arr_remove(parent, index);
                    else
                        yyjson_mut_obj_remove_key(parent, key);
                    while (depth && yyjson_mut_is_obj(parent) && !yyjson_mut_obj_size(parent)) {
                        parent = objects[--depth];
                        if (!yyjson_mut_is_obj(parent)) break;
                        yyjson_mut_obj_remove_key(parent, names[depth]);
                    }
                }
                ok = true;
            } else if (value)
                ok = array ? yyjson_mut_arr_replace(parent, index, value) != NULL
                           : yyjson_mut_obj_put(parent, yyjson_mut_strcpy(d, key), value);
            break;
        }
        if (!v || yyjson_mut_is_null(v)) {
            if (!value) {
                ok = unset;
                break;
            }
            v = yyjson_mut_obj(d);
            if (!v || !(array ? yyjson_mut_arr_replace(parent, index, v) != NULL
                              : yyjson_mut_obj_put(parent, yyjson_mut_strcpy(d, key), v)))
                break;
        }
        objects[depth] = parent;
        names[depth++] = key;
        parent = v;
    }
    free(parts);
    return ok;
}
