package com.mistermorph.console;

/**
 * What playing a clip needs from the system: Android's in {@link AndroidAudioOutput}, a fake one
 * in the JVM tests. {@link AudioController} calls it on the UI thread.
 */
interface AudioOutput {
    /**
     * Starts playing {@code clip}. Throws when the speaker cannot be opened for it; then nothing
     * is held. {@code finished} hears once, on any thread, that the clip played to its end
     * ({@code error} null) or failed on the way; it hears nothing after {@link Playback#stop}.
     */
    Playback start(WavClip clip, Finished finished) throws Exception;

    /** A clip that plays. */
    interface Playback {
        /** Silences the clip at once and lets go of the speaker. */
        void stop();
    }

    interface Finished {
        void done(String error);
    }
}
