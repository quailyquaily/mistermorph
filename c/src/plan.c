#include "internal.h"

char *create_plan(morph_run *r, V *args) {
    const char *task = json_string(args, "task"), *model = json_string(args, "model");
    uint64_t max = yyjson_get_uint(yyjson_obj_get(args, "max_steps"));
    if (!task || !*task) return strdup("task is required");
    if (!max) max = 6;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *input = yyjson_mut_obj(d), *names = yyjson_mut_obj_add_arr(d, input, "available_tools");
    for (size_t i = 0; i < r->engine->n; i++) {
        morph_tool *t = r->engine->tools + i;
        if (visible(r, t)) yyjson_mut_arr_add_str(d, names, t->definition.name);
    }
    yyjson_mut_obj_add_str(d, input, "task", task);
    yyjson_mut_obj_add_uint(d, input, "max_steps", max);
    char *payload = yyjson_mut_val_write(input, 0, NULL), *out = NULL;
    if (!payload) {
        yyjson_mut_doc_free(d);
        return NULL;
    }
    J *history = yyjson_mut_arr(d), *system = yyjson_mut_arr_add_obj(d, history),
      *user = yyjson_mut_arr_add_obj(d, history);
    yyjson_mut_obj_add_str(d, system, "role", "system");
    yyjson_mut_obj_add_str(
        d, system, "text",
        "Create a concise executable plan in the language of the task. Return only JSON with a plan "
        "object containing a short thought summary and a steps array of objects with step and status "
        "fields. Use only available tools. The first step is in_progress, others pending.");
    yyjson_mut_obj_add_str(d, user, "role", "user");
    yyjson_mut_obj_add_str(d, user, "text", payload);
    chacha_result *res = auxiliary_request(r, history, model, "plan_create");
    free(payload);
    if (res) {
        const char *text = res->choice_count ? res->choices[0].text : NULL;
        yyjson_doc *doc = text ? yyjson_read(text, strlen(text), 0) : NULL;
        V *plan = yyjson_obj_get(yyjson_doc_get_root(doc), "plan"), *steps = yyjson_obj_get(plan, "steps"),
          *item;
        J *root = yyjson_mut_obj(d), *normalized = yyjson_mut_obj_add_obj(d, root, "plan"),
          *list = yyjson_mut_obj_add_arr(d, normalized, "steps");
        yyjson_mut_obj_add_str(d, normalized, "thought", json_string(plan, "thought") ?: "");
        size_t i, n;
        yyjson_arr_foreach(steps, i, n, item) {
            if (count(list) >= max) break;
            const char *step = json_string(item, "step");
            if (!step || !*step) continue;
            J *row = yyjson_mut_arr_add_obj(d, list);
            yyjson_mut_obj_add_str(d, row, "step", step);
            yyjson_mut_obj_add_str(d, row, "status", count(list) == 1 ? "in_progress" : "pending");
        }
        if (count(list)) out = yyjson_mut_val_write(root, 0, NULL);
        yyjson_doc_free(doc);
        chacha_result_free(res);
    }
    yyjson_mut_doc_free(d);
    if (out) put(r, r->state, "plan", out);
    return out ?: strdup("plan_create failed or invalid response");
}
