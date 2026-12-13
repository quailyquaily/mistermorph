package com.mistermorph.console;

/**
 * Tells whether the microphone source with the phone's echo cancellation is deaf: on some phones it
 * records and reports a loudness of nothing at all, so a voice conversation would never hear the
 * person. A source that was heard once is never deaf: its zeros are silence (its noise suppression
 * makes a quiet room exactly that). The recordings go on from the plain microphone then, and begin
 * with it once that was heard, for as long as the app runs. Where that hears nothing either, the
 * microphone itself is muted, which says nothing about a source.
 *
 * <p>{@link AndroidVoicePlatform} asks it on the UI thread.
 */
final class DeafSource {
    /** So many readings of nothing, a tenth of a second apart: three seconds. */
    static final int DEAF_AFTER = 30;

    private int zeros;
    // The source with echo cancellation was heard.
    private boolean heard;
    private boolean fellBack;
    private boolean plainOnly;

    /** Whether a recording is to begin with the plain microphone: the other source is deaf. */
    boolean plainOnly() {
        return plainOnly;
    }

    /** A recording begins, or goes on from another source. */
    void opened() {
        zeros = 0;
    }

    /**
     * A reading of the recording under way, from the plain microphone or another source; whether the
     * recording is to go on from the plain one.
     */
    boolean reads(boolean plain, int amplitude) {
        if (amplitude > 0) {
            if (!plain) heard = true;
            else if (fellBack) plainOnly = true;
            return false;
        }
        if (plain || heard || ++zeros < DEAF_AFTER) return false;
        fellBack = true;
        return true;
    }
}
