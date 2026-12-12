package com.mistermorph.console;

import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * The phone app's speaker, behind the console's `morph.audio.*` host calls (lib/mobileHost.ts): a
 * voice conversation's replies, one clip at a time.
 *
 * <ul>
 *   <li>{@code play} takes {@code {data, type}}, a WAV file in base64, and answers when the clip is
 *   over: {@code {ok: true}} once it played to its end, {@code {ok: false, error: "stopped"}} when
 *   it was stopped or another clip took its place, {@code {ok: false, error}} with a sentence when
 *   it cannot be played.</li>
 *   <li>{@code stop}, the app leaving the foreground ({@link #background}) and the activity going
 *   ({@link #close}) silence the clip that plays; its {@code play} answers {@code stopped}. Nothing
 *   plays while the app is not in front.</li>
 * </ul>
 *
 * Its methods run on the UI thread, except the end of a clip; they are synchronized.
 */
final class AudioController {
    private final AudioOutput output;
    // Bumped by every play and stop: the end of an older clip is stale.
    private int generation;
    private AudioOutput.Playback playing;
    private VoiceController.Reply pending;
    private boolean foreground = true;
    private boolean closed;

    AudioController(AudioOutput output) {
        this.output = output;
    }

    synchronized void play(Map<?, ?> args, VoiceController.Reply reply) {
        // One clip at a time: the one that plays gives way.
        stopPlaying();
        if (closed || !foreground) {
            reply.resolve(failure("stopped"));
            return;
        }
        final WavClip clip;
        try {
            clip = WavClip.parse(Base64.getMimeDecoder().decode(MultipartUpload.text(args.get("data"))));
        } catch (IllegalArgumentException e) {
            reply.resolve(failure(message(e)));
            return;
        }
        final int token = ++generation;
        try {
            // Set before the clip starts: a clip that fails at once says so through `finished`.
            pending = reply;
            AudioOutput.Playback started = output.start(clip, error -> finished(token, error));
            if (pending == reply) playing = started;
        } catch (Exception e) {
            if (pending == reply) {
                pending = null;
                reply.resolve(failure(message(e)));
            }
        }
    }

    /** The clip ended by itself: played through, or failed on the way. */
    private synchronized void finished(int token, String error) {
        // Stopped or replaced meanwhile: that already answered.
        if (token != generation || pending == null) return;
        VoiceController.Reply reply = pending;
        pending = null;
        playing = null;
        reply.resolve(error == null ? success() : failure(error.isEmpty() ? "failed" : error));
    }

    synchronized void stop() {
        stopPlaying();
    }

    /** The activity is visible again. */
    synchronized void foreground() {
        foreground = true;
    }

    /** The activity is no longer visible: nothing speaks in the background. */
    synchronized void background() {
        foreground = false;
        stopPlaying();
    }

    /** The activity is gone. */
    synchronized void close() {
        closed = true;
        stopPlaying();
    }

    /** Whether nothing plays and no play waits for its answer (tests). */
    synchronized boolean idle() {
        return playing == null && pending == null;
    }

    private void stopPlaying() {
        generation++;
        AudioOutput.Playback current = playing;
        VoiceController.Reply reply = pending;
        playing = null;
        pending = null;
        if (current != null) {
            try {
                current.stop();
            } catch (RuntimeException ignored) {
                // The speaker already failed: there is nothing left to silence.
            }
        }
        if (reply != null) reply.resolve(failure("stopped"));
    }

    private static Map<String, Object> success() {
        Map<String, Object> map = new LinkedHashMap<>();
        map.put("ok", true);
        return map;
    }

    private static Map<String, Object> failure(String error) {
        Map<String, Object> map = new LinkedHashMap<>();
        map.put("ok", false);
        map.put("error", error);
        return map;
    }

    private static String message(Throwable e) {
        String message = e.getMessage();
        return message == null || message.trim().isEmpty() ? e.getClass().getSimpleName() : message.trim();
    }
}
