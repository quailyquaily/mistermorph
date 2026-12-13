package com.mistermorph.console;

import java.io.File;
import java.io.IOException;
import java.util.Map;

/**
 * What a voice recording needs from the system: Android's in {@link AndroidVoicePlatform}, a fake
 * one in the JVM tests. {@link VoiceController} calls it on the UI thread.
 */
interface VoicePlatform {
    /** Whether the device has a microphone at all. */
    boolean hasMicrophone();

    /** Whether the app may record audio now. */
    boolean hasPermission();

    /** Asks the user for the microphone; {@code callback} hears the outcome once, on the UI thread. */
    void requestPermission(PermissionCallback callback);

    /** A new, empty file in the app's private cache for one recording. */
    File createRecordingFile() throws IOException;

    /**
     * Opens the microphone and records into {@code file}. Throws when the microphone cannot be
     * opened (another app holds it, the recorder refuses its settings); then nothing is held.
     * {@code level}: its amplitude is measured (a voice conversation); without it, the plain
     * microphone is used. {@code levelOnly}: the recording is there for its level alone, and is
     * thrown away. {@code onError} hears a failure after it started.
     */
    Recording startRecording(File file, boolean level, boolean levelOnly, RecordingErrorListener onError) throws Exception;

    /** Sends event {@code name} to the app (its {@code host.on(name, ...)}). */
    void send(String name, Map<String, Object> data);

    /** Runs {@code task} off the UI thread (uploads). */
    void runInBackground(Runnable task);

    /**
     * Runs {@code task} on the UI thread every {@code millis} until the answer is cancelled (the
     * microphone's level, while a recording that asked for it runs).
     */
    Repeating every(long millis, Runnable task);

    /** A task that repeats until it is cancelled. */
    interface Repeating {
        void cancel();
    }

    /** A recording under way. */
    interface Recording {
        /**
         * The largest absolute sample since the last call, 0 to 32767 (16 bits' full scale); 0 at
         * the first call.
         */
        int maxAmplitude();

        /** Whether the phone takes what its own speaker plays out of the recording. */
        boolean echoCancelled();

        /** Stops recording; false when it holds no audio (stopped at once, or the recorder failed). */
        boolean stop();

        /** Releases the microphone and the recorder; called once, after {@link #stop} or instead of it. */
        void release();
    }

    interface PermissionCallback {
        void done(VoicePermission.Outcome outcome);
    }

    interface RecordingErrorListener {
        void failed(String message);
    }
}
