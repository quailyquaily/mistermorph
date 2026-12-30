#include <quickjs.h>
#include "src/internal.h"
#include "cli.h"

typedef struct {
    morph_run *run;
    long deadline;
    uint64_t remaining;
    size_t bytes;
    yyjson_mut_doc *doc;
    J *output, *calls;
    const char *failure;
} script;

static int interrupted(JSRuntime *rt, void *opaque) {
    (void)rt;
    script *s = opaque;
    if (!morph_remaining_ms(s->run))
        s->failure = "cancelled";
    else if (now_ms() >= s->deadline)
        s->failure = "timed_out";
    return s->failure != NULL;
}

static JSValue emit(JSContext *ctx, JSValueConst self, int argc, JSValueConst *argv) {
    (void)self;
    script *s = JS_GetContextOpaque(ctx);
    if (argc != 1 || !JS_IsString(argv[0])) return JS_ThrowTypeError(ctx, "expected text");
    size_t n;
    const char *value = JS_ToCStringLen(ctx, &n, argv[0]);
    if (!value) return JS_EXCEPTION;
    if (n + 1 > 65536 - s->bytes || count(s->output) >= 1024)
        s->failure = "output_limit";
    else {
        s->bytes += n + 1;
        yyjson_mut_arr_add_strncpy(s->doc, s->output, value, n);
    }
    JS_FreeCString(ctx, value);
    return s->failure ? JS_ThrowRangeError(ctx, "output limit") : JS_UNDEFINED;
}

static JSValue call_read(JSContext *ctx, JSValueConst self, int argc, JSValueConst *argv) {
    (void)self;
    script *s = JS_GetContextOpaque(ctx);
    if (argc != 2 || !JS_IsString(argv[0]) || !JS_IsString(argv[1]))
        return JS_ThrowTypeError(ctx, "invalid tool call");
    if (!s->remaining || interrupted(JS_GetRuntime(ctx), s)) return JS_ThrowRangeError(ctx, "script limit");
    s->remaining--;
    const char *name = JS_ToCString(ctx, argv[0]), *args = JS_ToCString(ctx, argv[1]);
    char *result = NULL;
    morph_config *cfg = &s->run->engine->cfg;
    morph_tool *t = name ? lookup_tool(s->run, name) : NULL;
    if (t && args && !cfg->rewrite &&
        (eq(name, "read_file") || eq(name, "search_files") || eq(name, "contacts_list") ||
         eq(name, "job_list") || eq(name, "list_model_profiles") || eq(name, "memory_search") ||
         eq(name, "journal_search") || eq(name, "journal_read") || eq(name, "tool_search")) &&
        (!cfg->guard || cfg->guard(cfg->data, name, args) == MORPH_ALLOW)) {
        result = t->execute(s->run, args, t->data);
        if (result && cfg->redact) {
            char *raw = result;
            result = cfg->redact(cfg->data, name, raw);
            free(raw);
        }
    }
    J *row = yyjson_mut_arr_add_obj(s->doc, s->calls);
    yyjson_mut_obj_add_strcpy(s->doc, row, "tool", name && strlen(name) < 128 ? name : "");
    yyjson_mut_obj_add_str(s->doc, row, "outcome", result ? "success" : "error");
    JS_FreeCString(ctx, name);
    JS_FreeCString(ctx, args);
    JSValue v =
        result ? JS_NewString(ctx, result) : JS_ThrowTypeError(ctx, "tool failed or requires a direct call");
    free(result);
    return v;
}

char *run_code(morph_run *r, const char *args, void *data) {
    yyjson_doc *input = yyjson_read(args, strlen(args), 0);
    const char *code = json_string(yyjson_doc_get_root(input), "code");
    V *config = data, *mem = yyjson_obj_get(config, "max_memory_bytes"),
      *calls = yyjson_obj_get(config, "max_tool_calls");
    const char *timeout = json_string(config, "timeout");
    int ms = timeout ? duration_ms(timeout) : 120000;
    uint64_t limit = mem ? yyjson_get_uint(mem) : 67108864;
    long start = now_ms();
    script s = {.run = r, .remaining = calls ? yyjson_get_uint(calls) : 256, .deadline = start + ms};
    char *source = NULL, *out = NULL;
    JSRuntime *rt = NULL;
    JSContext *ctx = NULL;
    if (!code || !*code || strlen(code) > 65536 || ms <= 0 || limit < 1048576 || limit > SIZE_MAX ||
        !s.remaining || s.remaining > 65536)
        goto done;
    rt = JS_NewRuntime();
    if (!rt) goto done;
    JS_SetMemoryLimit(rt, limit);
    JS_SetMaxStackSize(rt, 512 * 1024);
    JS_SetInterruptHandler(rt, interrupted, &s);
    ctx = JS_NewContext(rt);
    if (!ctx) goto done;
    JS_SetContextOpaque(ctx, &s);
    s.doc = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(s.doc);
    s.output = yyjson_mut_obj_add_arr(s.doc, root, "output");
    s.calls = yyjson_mut_obj_add_arr(s.doc, root, "calls");
    JSValue global = JS_GetGlobalObject(ctx);
    JS_SetPropertyStr(ctx, global, "__emit", JS_NewCFunction(ctx, emit, "emit", 1));
    JS_SetPropertyStr(ctx, global, "__read", JS_NewCFunction(ctx, call_read, "read", 2));
    JS_FreeValue(ctx, global);
    if (asprintf(&source,
                 "(async()=>{const fmt=v=>typeof v==='string'?v:JSON.stringify(v)??String(v);"
                 "const text=v=>__emit(fmt(v)),console={log:(...a)=>__emit(a.map(fmt).join(' '))};"
                 "const tools=new "
                 "Proxy(Object.create(null),{get:(_,k)=>async(a={})=>__read(k,JSON.stringify(a))});"
                 "const searchTools=async(query)=>JSON.parse(await tools.tool_search({query}));"
                 "const result=await(async()=>{\n%s\n})();if(result!==undefined)text(result)})()",
                 code) < 0)
        goto done;
    JSValue promise = JS_Eval(ctx, source, strlen(source), "codemode", JS_EVAL_TYPE_GLOBAL);
    JSContext *job = ctx;
    int rc = 0;
    while (!JS_IsException(promise) && JS_PromiseState(ctx, promise) == JS_PROMISE_PENDING &&
           !interrupted(rt, &s)) {
        rc = JS_ExecutePendingJob(rt, &job);
        if (rc <= 0) break;
    }
    if (!s.failure &&
        (JS_IsException(promise) || rc < 0 || JS_PromiseState(ctx, promise) != JS_PROMISE_FULFILLED)) {
        JSValue err =
            JS_IsException(promise) || rc < 0 ? JS_GetException(ctx) : JS_PromiseResult(ctx, promise);
        const char *msg = JS_ToCString(ctx, err);
        yyjson_mut_obj_add_strncpy(s.doc, root, "error", msg ?: "failed", msg ? strnlen(msg, 1024) : 6);
        s.failure = msg && strstr(msg, "out of memory") ? "memory_limit" : "failed";
        JS_FreeCString(ctx, msg);
        JS_FreeValue(ctx, err);
    }
    JS_FreeValue(ctx, promise);
    yyjson_mut_obj_add_str(s.doc, root, "status", s.failure ?: "completed");
    yyjson_mut_obj_add_int(s.doc, root, "elapsed_ms", now_ms() - start);
    out = yyjson_mut_val_write(root, 0, NULL);
done:
    if (ctx) JS_FreeContext(ctx);
    if (rt) JS_FreeRuntime(rt);
    yyjson_doc_free(input);
    yyjson_mut_doc_free(s.doc);
    free(source);
    return out ?: strdup("invalid codemode input or limits");
}
