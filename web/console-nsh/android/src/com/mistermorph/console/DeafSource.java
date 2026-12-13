package com.mistermorph.console;

/**
 * Tells whether the microphone source with the phone's echo cancellation is deaf: on some phones it
 * records and reports a loudness of nothing at all, so a voice conversation would never hear the
 * person. But its noise suppression makes a quiet room exactly that too, so silence alone says little:
 *
 * <ul>
 *   <li>A recording in which it says nothing for three seconds goes on from the plain microphone.
 *   <li>The next one begins with the better source again. Only after several recordings in which the
 *       plain microphone then heard somebody speak is it deaf, and the recordings begin with the plain
 *       one for as long as the app runs. That hearing no more than the room says nothing about a
 *       source, nor does its hearing nothing either (the microphone itself is muted).
 *   <li>A source that was heard once is never deaf.
 *   <li>While the agent thinks and speaks nobody is expected to say anything, and the recording is
 *       there for its level alone: no source is judged by it, and it stays on the one it began with.
 * </ul>
 *
 * <p>{@link AndroidVoicePlatform} asks it on the UI thread.
 */
final class DeafSource {
    /** So many readings of nothing, a tenth of a second apart: three seconds. */
    static final int DEAF_AFTER = 30;
    /** In so many recordings somebody was heard from the plain microphone alone. */
    static final int DEAF_RECORDINGS = 3;
    /** Somebody speaks: what the conversation takes for speech (voiceConversation.ts: LOUD_LEAST), of 32767. */
    static final int SPEECH = 1147;

    // The source with echo cancellation was heard, in this recording or an earlier one.
    private boolean heard;
    private int deafRecordings;
    // The recording under way.
    private boolean levelOnly;
    private int zeros;
    private boolean fellBack;

    /** Whether a recording is to begin with the plain microphone: the other source is deaf. */
    boolean plainOnly() {
        return deafRecordings >= DEAF_RECORDINGS;
    }

    /** A recording begins; {@code levelOnly}: one that is there for its level alone. */
    void begins(boolean levelOnly) {
        this.levelOnly = levelOnly;
        zeros = 0;
        fellBack = false;
    }

    /**
     * A reading of the recording under way, from the plain microphone or another source; whether the
     * recording is to go on from the plain one.
     */
    boolean reads(boolean plain, int amplitude) {
        if (plain) {
            if (fellBack && amplitude >= SPEECH) {
                // Once in a recording.
                fellBack = false;
                deafRecordings++;
            }
            return false;
        }
        if (amplitude > 0) heard = true;
        if (heard || levelOnly || ++zeros < DEAF_AFTER) return false;
        fellBack = true;
        return true;
    }
}
