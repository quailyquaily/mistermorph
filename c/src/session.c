#include "session.h"

// Rebuild the prompt and all per-run state. Only conversation messages cross turns.
morph_run *session_start(session *s, morph_engine *e, const morph_store *store, const char *text) {
    if (!s->loaded && store->load) {
        if (!store->load(store->data, s->id, &s->history)) return NULL;
        s->loaded = true;
    }
    morph_run *r = morph_start(e, text);
    if (!r || !s->history) return r;
    yyjson_doc *d = yyjson_read(s->history, strlen(s->history), 0);
    yyjson_val *root = yyjson_doc_get_root(d), *v;
    yyjson_val *messages = yyjson_obj_get(root, "messages");
    J *task = yyjson_mut_arr_remove_last(r->history);
    if (yyjson_get_uint(yyjson_obj_get(root, "version")) != 1 || !yyjson_is_arr(messages)) goto fail;
    size_t i, n;
    yyjson_arr_foreach(messages, i, n, v) {
        const char *role = yyjson_get_str(yyjson_obj_get(v, "role"));
        if (!role || (!eq(role, "user") && !eq(role, "assistant") && !eq(role, "tool")) ||
            !yyjson_mut_arr_append(r->history, yyjson_val_mut_copy(r->doc, v)))
            goto fail;
    }
    number(r, r->state, "turn", count(r->history));
    yyjson_mut_arr_append(r->history, task);
    yyjson_doc_free(d);
    return r;
fail:
    yyjson_doc_free(d);
    morph_run_free(r);
    return NULL;
}

bool session_commit(session *s, const morph_store *store, morph_run *r) {
    J *history = yyjson_mut_obj(r->doc);
    yyjson_mut_obj_add_uint(r->doc, history, "version", 1);
    // The completed run is consumed here. Detach before reparenting the array.
    yyjson_mut_obj_remove_key(r->state, "messages");
    yyjson_mut_arr_remove_first(r->history);
    yyjson_mut_obj_add_val(r->doc, history, "messages", r->history);
    char *json = yyjson_mut_val_write(history, 0, NULL);
    if (!json || (store->save && !store->save(store->data, s->id, json))) {
        free(json);
        return false;
    }
    free(s->history);
    s->history = json;
    return true;
}
