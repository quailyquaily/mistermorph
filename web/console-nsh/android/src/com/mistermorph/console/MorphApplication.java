package com.mistermorph.console;

import android.app.Activity;
import android.app.Application;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.res.Configuration;
import android.os.Build;
import android.os.Bundle;
import android.view.View;
import android.view.ViewGroup;
import com.longbridge.nsh.MorphCanvas;
import com.longbridge.nsh.NshHostReply;
import com.longbridge.nsh.NshView;
import com.longbridge.nsh.PasteNotices;
import java.util.Map;
import java.util.WeakHashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * The phone app's own native part: `nsh package` builds the app around nsh's AppActivity, which is
 * final, so this Application (named in the manifest by scripts/build-android.sh) finds the activity's
 * NshView and answers the console's `morph.voice.*` host calls on it with a {@link VoiceController}.
 * The activity's start and stop are the controller's foreground: leaving the app ends a recording.
 *
 * <p>It also answers `morph.audio.*`, the speaker of a voice conversation's replies
 * ({@link AudioController}); leaving the app silences a clip as it ends a recording.
 *
 * <p>It also answers `morph.notify.*`: the notification permission, the settings of the
 * {@link TaskNotifier} that tells of finished tasks while the app is away (which the activity's
 * stop starts and its start ends) and the topic of a pressed notification.
 *
 * <p>And `morph.file.*` saving (nsh has no save dialog on Android): {@link FileSaver} asks where
 * with the system's picker for a new document (SaveDocumentActivity) and writes the file there.
 *
 * <p>And `morph.shell.info`: this installed app's version name and code ({@link ShellInfo}), which
 * the console shows as its shell's version.
 *
 * <p>And `morph.keyboard.state`: whether a hardware keyboard is connected
 * ({@link AndroidHardwareKeyboard}), which decides whether the console's keyboard shortcuts are on;
 * it tells the console (`morph.keyboard.changed`) when one is connected or taken away.
 *
 * <p>And pasted images the runtime could not read (too large, an expired grant; the patched
 * InputBox's {@link PasteNotices}): it tells the console (`morph.paste.refused`, the reason and how
 * many), which says so next to the composer.
 *
 * <p>And `morph.net.diagnose`: why nothing answers at an address ({@link ConnectionProbe}), told by
 * the type of the exception its own attempt ends with, which the login page words its error from.
 */
public final class MorphApplication extends Application implements Application.ActivityLifecycleCallbacks {
    private final Map<Activity, Attached> attached = new WeakHashMap<>();
    private TaskNotifier notifier;

    private static final class Attached {
        final VoiceController voice;
        final AudioController audio;
        final ExecutorService executor;
        final NshView view;
        // Saves download on their own thread: a long one does not hold up a voice upload.
        final ExecutorService saves;
        final AndroidHardwareKeyboard keyboard;
        final PasteNotices.Listener pastes;
        // Connection attempts wait on the network: on threads of their own, never the UI's.
        final ExecutorService probes;

        Attached(VoiceController voice, AudioController audio, ExecutorService executor, NshView view, ExecutorService saves, AndroidHardwareKeyboard keyboard, PasteNotices.Listener pastes, ExecutorService probes) {
            this.voice = voice;
            this.audio = audio;
            this.executor = executor;
            this.view = view;
            this.saves = saves;
            this.keyboard = keyboard;
            this.pastes = pastes;
            this.probes = probes;
        }
    }

    @Override
    public void onCreate() {
        super.onCreate();
        AndroidVoicePlatform.clearLeftovers(this);
        notifier = AndroidTaskNotifications.notifier(this);
        registerActivityLifecycleCallbacks(this);
    }

    private static NshView findView(View view) {
        if (view instanceof NshView) return (NshView) view;
        if (view instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) view;
            for (int i = 0; i < group.getChildCount(); i++) {
                NshView found = findView(group.getChildAt(i));
                if (found != null) return found;
            }
        }
        return null;
    }

    /** Answers `morph.voice.*` on the activity's NshView, once it has one (AppActivity makes it in onCreate). */
    private Attached attach(Activity activity) {
        Attached existing = attached.get(activity);
        if (existing != null || ours(activity) || activity.getWindow() == null) return existing;
        NshView view = findView(activity.getWindow().getDecorView());
        if (view == null) return null;
        view.registerComponent("morph/Canvas", parent -> new MorphCanvas(activity, parent));
        ExecutorService executor = Executors.newSingleThreadExecutor();
        VoiceController voice = new VoiceController(new AndroidVoicePlatform(activity, view, executor));
        view.handle("morph.voice.support", (data, reply) -> reply.resolve(voice.support()));
        // `level: true` (a voice conversation): the recording also tells how loud the microphone is;
        // `levelOnly: true`: it is there for nothing else.
        view.handle("morph.voice.start", (data, reply) -> voice.start(isTrue(data, "level"), isTrue(data, "levelOnly"), answer(reply)));
        // That this native part tells the level at all; one built before it has no such call.
        view.handle("morph.voice.levels", (data, reply) -> reply.resolve(true));
        view.handle("morph.voice.stop", (data, reply) -> voice.stop(answer(reply)));
        view.handle("morph.voice.cancel", (data, reply) -> {
            voice.cancel();
            reply.resolve(null);
        });
        view.handle("morph.voice.upload", (data, reply) -> voice.upload(data instanceof Map ? (Map<?, ?>) data : new java.util.HashMap<>(), answer(reply)));
        view.handle("morph.voice.read", (data, reply) -> voice.read(data instanceof Map ? MultipartUpload.text(((Map<?, ?>) data).get("id")) : "", answer(reply)));
        view.handle("morph.voice.release", (data, reply) -> {
            voice.release(data instanceof Map ? MultipartUpload.text(((Map<?, ?>) data).get("id")) : "");
            reply.resolve(null);
        });
        AudioController audio = new AudioController(new AndroidAudioOutput());
        view.handle("morph.audio.play", (data, reply) -> audio.play(data instanceof Map ? (Map<?, ?>) data : new java.util.HashMap<>(), answer(reply)));
        view.handle("morph.audio.stop", (data, reply) -> {
            audio.stop();
            reply.resolve(null);
        });
        view.handle("morph.shell.info", (data, reply) -> reply.resolve(shellInfo()));
        view.handle("morph.notify.state", (data, reply) -> reply.resolve(AndroidTaskNotifications.state(activity)));
        view.handle("morph.notify.request", (data, reply) -> AndroidTaskNotifications.request(activity, reply::resolve));
        view.handle("morph.notify.configure", (data, reply) -> {
            notifier.configure(data instanceof Map ? (Map<?, ?>) data : new java.util.HashMap<>());
            reply.resolve(null);
        });
        view.handle("morph.notify.take", (data, reply) -> {
            String topicID = notifier.takeOpened();
            if (topicID.isEmpty()) {
                reply.resolve(null);
                return;
            }
            Map<String, Object> opened = new java.util.HashMap<>();
            opened.put("topic_id", topicID);
            reply.resolve(opened);
        });
        ExecutorService saves = Executors.newSingleThreadExecutor();
        FileSaver saver = new FileSaver(new AndroidFileSavePlatform(activity, saves));
        view.handle("morph.file.saveSupport", (data, reply) -> reply.resolve(saver.support()));
        view.handle("morph.file.save", (data, reply) -> saver.save(data instanceof Map ? (Map<?, ?>) data : new java.util.HashMap<>(), new FileSaver.Reply() {
            @Override
            public void resolve(Object value) {
                reply.resolve(value);
            }

            @Override
            public void reject(String message) {
                reply.reject(message);
            }
        }));
        AndroidHardwareKeyboard keyboard = new AndroidHardwareKeyboard(activity, view);
        view.handle("morph.keyboard.state", (data, reply) -> reply.resolve(keyboard.answer()));
        // Heard on the UI thread, in the paste the user made: nothing of the image is sent.
        PasteNotices.Listener pastes = (reason, count) -> {
            Map<String, Object> refused = new java.util.HashMap<>();
            refused.put("reason", reason);
            refused.put("count", count);
            view.send("morph.paste.refused", refused);
        };
        PasteNotices.listen(pastes);
        ExecutorService probes = Executors.newCachedThreadPool();
        view.handle("morph.net.diagnose", (data, reply) -> {
            String url = data instanceof Map ? MultipartUpload.text(((Map<?, ?>) data).get("url")) : "";
            try {
                // The reply may be given from any thread.
                probes.execute(() -> reply.resolve(ConnectionProbe.diagnose(url, ConnectionProbe.TIMEOUT_MS)));
            } catch (java.util.concurrent.RejectedExecutionException closing) {
                reply.resolve(null);
            }
        });
        // A trusted device's key (DeviceTrust.java): whether this phone can hold one, making it,
        // signing a console's challenge with it behind the screen lock, and deleting it.
        view.handle("morph.trust.support", (data, reply) -> reply.resolve(DeviceTrust.support(AndroidDeviceTrust.available(activity))));
        view.handle("morph.trust.enroll", (data, reply) -> {
            String server = data instanceof Map ? MultipartUpload.text(((Map<?, ?>) data).get("server")) : "";
            try {
                // Making a key takes a moment: not on the UI thread.
                probes.execute(() -> reply.resolve(AndroidDeviceTrust.enroll(activity, server)));
            } catch (java.util.concurrent.RejectedExecutionException closing) {
                reply.resolve(DeviceTrust.refused(DeviceTrust.FAILED));
            }
        });
        view.handle("morph.trust.sign", (data, reply) -> {
            Map<?, ?> asked = data instanceof Map ? (Map<?, ?>) data : java.util.Collections.emptyMap();
            String server = MultipartUpload.text(asked.get("server"));
            String message = MultipartUpload.text(asked.get("message"));
            String title = MultipartUpload.text(asked.get("title"));
            String subtitle = MultipartUpload.text(asked.get("subtitle"));
            // The system's prompt is shown from the UI thread.
            activity.runOnUiThread(() -> AndroidDeviceTrust.sign(activity, server, message, title, subtitle, reply::resolve));
        });
        view.handle("morph.trust.forget", (data, reply) -> {
            AndroidDeviceTrust.forget(data instanceof Map ? MultipartUpload.text(((Map<?, ?>) data).get("server")) : "");
            reply.resolve(DeviceTrust.support(true));
        });
        // Files other apps shared (ShareReceiveActivity, SharedFiles): what waits, sending one of
        // them where the app says, and letting them go.
        SharedFiles shared = ShareReceiveActivity.store(activity);
        view.handle("morph.share.pending", (data, reply) -> {
            try {
                probes.execute(() -> reply.resolve(shared.pending()));
            } catch (java.util.concurrent.RejectedExecutionException closing) {
                reply.resolve(new java.util.ArrayList<Object>());
            }
        });
        view.handle("morph.share.upload", (data, reply) -> {
            Map<?, ?> asked = data instanceof Map ? (Map<?, ?>) data : java.util.Collections.emptyMap();
            String id = MultipartUpload.text(asked.get("id"));
            try {
                // Its own thread: an upload is long, and two run at once.
                probes.execute(() -> {
                    java.io.File file = shared.data(id);
                    if (file == null) {
                        reply.reject("shared_file_" + (shared.error(id).isEmpty() ? SharedFiles.UNREADABLE : shared.error(id)));
                        return;
                    }
                    try {
                        reply.resolve(MultipartUpload.from(asked, file, shared.name(id), shared.type(id)).send().toMap());
                    } catch (Exception failed) {
                        reply.reject(failed.getMessage() == null ? failed.toString() : failed.getMessage());
                    }
                });
            } catch (java.util.concurrent.RejectedExecutionException closing) {
                reply.reject("closing");
            }
        });
        view.handle("morph.share.read", (data, reply) -> {
            Map<?, ?> asked = data instanceof Map ? (Map<?, ?>) data : java.util.Collections.emptyMap();
            String id = MultipartUpload.text(asked.get("id"));
            long offset = Json.number(asked.get("offset"), 0L);
            int length = (int) Math.min(SharedFiles.MAX_READ_CHUNK_BYTES, Math.max(0L, Json.number(asked.get("length"), SharedFiles.MAX_READ_CHUNK_BYTES)));
            try {
                probes.execute(() -> {
                    try {
                        java.util.Map<String, Object> chunk = shared.readChunk(id, offset, length);
                        if (chunk == null) {
                            reply.reject("shared_file_" + (shared.error(id).isEmpty() ? SharedFiles.UNREADABLE : shared.error(id)));
                            return;
                        }
                        reply.resolve(chunk);
                    } catch (Exception failed) {
                        reply.reject(failed.getMessage() == null ? failed.toString() : failed.getMessage());
                    }
                });
            } catch (java.util.concurrent.RejectedExecutionException closing) {
                reply.reject("closing");
            }
        });
        view.handle("morph.share.release", (data, reply) -> {
            String id = data instanceof Map ? MultipartUpload.text(((Map<?, ?>) data).get("id")) : "";
            try {
                probes.execute(() -> {
                    shared.release(id);
                    reply.resolve(null);
                });
            } catch (java.util.concurrent.RejectedExecutionException closing) {
                reply.resolve(null);
            }
        });
        Attached result = new Attached(voice, audio, executor, view, saves, keyboard, pastes, probes);
        attached.put(activity, result);
        return result;
    }

    /** This package's version name and code as installed, and its build/install store; empty when the package manager cannot tell. */
    @SuppressWarnings("deprecation")
    private java.util.Map<String, Object> shellInfo() {
        try {
            PackageInfo info = getPackageManager().getPackageInfo(getPackageName(), 0);
            long code = Build.VERSION.SDK_INT >= 28 ? info.getLongVersionCode() : info.versionCode;
            return ShellInfo.describe(info.versionName, code, BuildDistribution.STORE, installer());
        } catch (PackageManager.NameNotFoundException | RuntimeException error) {
            return ShellInfo.describe("", 0, BuildDistribution.STORE, null);
        }
    }

    /** The package that installed this app (Google Play's is `com.android.vending`), or null when Android cannot tell. */
    @SuppressWarnings("deprecation")
    private String installer() {
        try {
            PackageManager packages = getPackageManager();
            if (Build.VERSION.SDK_INT >= 30) return packages.getInstallSourceInfo(getPackageName()).getInstallingPackageName();
            return packages.getInstallerPackageName(getPackageName());
        } catch (PackageManager.NameNotFoundException | RuntimeException error) {
            return null;
        }
    }

    /** The app's own activities over nsh's: asking for a permission, opening a notification, asking where to save. */
    private static boolean ours(Activity activity) {
        return activity instanceof VoicePermissionActivity || activity instanceof NotificationPermissionActivity
            || activity instanceof NotificationOpenActivity || activity instanceof SaveDocumentActivity
            || activity instanceof ShareReceiveActivity;
    }

    private static boolean isTrue(Object data, String key) {
        return data instanceof Map && Boolean.TRUE.equals(((Map<?, ?>) data).get(key));
    }

    private static VoiceController.Reply answer(NshHostReply reply) {
        return new VoiceController.Reply() {
            @Override
            public void resolve(Object value) {
                reply.resolve(value);
            }

            @Override
            public void reject(String message) {
                reply.reject(message);
            }
        };
    }

    // The app asks `morph.voice.support` once at boot (lib/mobileHost.ts), after reading its saved
    // values, to know whether it can record: the handlers must be there by then. AppActivity's
    // onCreate makes the view and starts loading the app last; the handlers are registered right
    // after it, in the same turn of the UI thread.
    @Override
    public void onActivityPostCreated(Activity activity, Bundle state) {
        // Android 10 and newer: right after onCreate.
        attach(activity);
    }

    @Override
    public void onActivityStarted(Activity activity) {
        // Android 9 has no onActivityPostCreated: onStart runs in the same launch transaction.
        Attached current = attach(activity);
        if (current != null) {
            current.voice.foreground();
            current.audio.foreground();
        }
        if (ours(activity)) return;
        notifier.foreground();
        // A pressed notification brought the app back: the app takes its topic (on a cold start it
        // asks at boot instead, before it listens).
        if (current != null && notifier.hasOpened()) current.view.send("morph.notify.opened", new java.util.HashMap<String, Object>());
        // Another app shared files meanwhile: the app takes them (on a cold start it asks at boot).
        if (current != null) {
            final NshView view = current.view;
            try {
                current.probes.execute(() -> {
                    if (ShareReceiveActivity.store(this).hasPending()) view.send("morph.share.arrived", new java.util.HashMap<String, Object>());
                });
            } catch (java.util.concurrent.RejectedExecutionException closing) {
                // The activity is going: the next one asks.
            }
        }
    }

    @Override
    public void onActivityStopped(Activity activity) {
        Attached current = attached.get(activity);
        if (current != null) {
            current.voice.background();
            current.audio.background();
        }
        // Rotations do not stop the activity (it handles them itself), so this is leaving the app.
        if (!ours(activity) && !activity.isChangingConfigurations()) notifier.background();
    }

    @Override
    public void onActivityDestroyed(Activity activity) {
        Attached current = attached.remove(activity);
        if (current == null) return;
        current.voice.close();
        current.audio.close();
        current.keyboard.close();
        PasteNotices.stop(current.pastes);
        current.executor.shutdown();
        current.probes.shutdown();
        // A save under way still finishes (its document is the user's); nothing new starts.
        current.saves.shutdown();
    }

    @Override
    public void onActivityCreated(Activity activity, Bundle state) {}

    @Override
    public void onActivityResumed(Activity activity) {
        // Back in front: a keyboard may have come or gone while the app was away.
        Attached current = attached.get(activity);
        if (current != null) current.keyboard.refresh(null);
    }

    // The activity handles the keyboard's configuration changes itself (it is not made again), so
    // a hardware keyboard shown or hidden (a slider, a cover) arrives here.
    @Override
    public void onConfigurationChanged(Configuration configuration) {
        super.onConfigurationChanged(configuration);
        for (Attached current : new java.util.ArrayList<>(attached.values())) current.keyboard.refresh(configuration);
    }

    @Override
    public void onActivityPaused(Activity activity) {}

    @Override
    public void onActivitySaveInstanceState(Activity activity, Bundle state) {}
}
