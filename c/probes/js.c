#include <quickjs.h>
#include <stdio.h>
#include <string.h>

static JSValue answer(JSContext *ctx, JSValueConst self, int argc, JSValueConst *argv) {
    return JS_NewInt32(ctx, 42);
}

static int interrupt(JSRuntime *rt, void *data) { return ++*(int *)data >= 5; }

int main(void) {
    JSRuntime *rt = JS_NewRuntime();
    if (!rt) return 1;
    JS_SetMemoryLimit(rt, 4 << 20);
    JSContext *ctx = JS_NewContext(rt);
    if (!ctx) return 1;
    JSValue global = JS_GetGlobalObject(ctx);
    JS_SetPropertyStr(ctx, global, "answer", JS_NewCFunction(ctx, answer, "answer", 0));
    JS_FreeValue(ctx, global);
    int ticks = 0;
    const char *cases[] = {"answer()", "new ArrayBuffer(8388608)", "for (;;) {}"};
    for (int i = 0; i < 3; ++i) {
        if (i == 2) JS_SetInterruptHandler(rt, interrupt, &ticks);
        JSValue v = JS_Eval(ctx, cases[i], strlen(cases[i]), "probe", JS_EVAL_TYPE_GLOBAL);
        if (JS_IsException(v) != (i != 0)) return 1;
        if (i) v = JS_GetException(ctx);
        const char *s = JS_ToCString(ctx, v);
        if (!s || !strstr(s, i == 0 ? "42" : i == 1 ? "memory" : "interrupted")) return 1;
        puts(s);
        JS_FreeCString(ctx, s);
        JS_FreeValue(ctx, v);
    }
    JS_FreeContext(ctx);
    JS_FreeRuntime(rt);
    return ticks < 5;
}
