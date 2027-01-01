package com.longbridge.nsh;

import android.content.Context;
import android.view.View;
import java.nio.charset.StandardCharsets;

// Keep access to the pinned runtime's in-memory load API here. NshView's
// public loadBundleFile would require staging executable code on disk.
public final class MorphCanvas implements NshComponent {
    private static final String GRANT = "{\"host\":[\"canvas.message\"]}";
    private final NshView child;
    private final boolean granted;

    public MorphCanvas(Context activity, NshComponentContext parent) {
        child = new NshView(activity);
        child.setLimits(64, 0, 3000, 1000, 20000);
        granted = child.setGrantedCapabilities(GRANT);
        child.handle("canvas.message", (data, reply) -> {
            if (data instanceof String && ((String) data).getBytes(StandardCharsets.UTF_8).length <= 65536) {
                parent.emit("message", data);
            }
            reply.resolve(null);
        });
    }

    @Override public View view() { return child; }

    @Override public void setProp(String name, Object value) {
        if (!name.equals("source") || !granted) return;
        byte[] code = value instanceof String ? ((String) value).getBytes(StandardCharsets.UTF_8) : new byte[0];
        if (code.length > (4 << 20)) code = new byte[0];
        Native.load(child.handle, code, false, null, GRANT, null, null);
    }

    @Override public void command(String name, Object args) {
        if (name.equals("message") && args instanceof String) child.send("canvas.message", args);
    }

    @Override public void destroy() { child.destroy(); }
}
