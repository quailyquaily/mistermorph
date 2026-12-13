package com.mistermorph.console;

import android.media.AudioAttributes;
import android.media.AudioFormat;
import android.media.AudioTrack;
import android.os.SystemClock;

/**
 * Android's speaker for {@link AudioController}: an AudioTrack fed with the clip's samples, as
 * media (the media volume, the route music takes). A reply's clips are a sentence or two each and
 * come one after the other, so each starts as soon as it can: no file, no decoder, and the track's
 * smallest buffer.
 *
 * <p>It asks for no audio focus: the app holds none anywhere, and asking for each clip would make
 * another app's music duck and come back between every two sentences. The microphone stays open
 * while a clip plays, so the person can cut in by speaking: the recording's source takes the clip's
 * echo out of what it hears ({@link AndroidVoicePlatform}), and nothing is done about it here. On a
 * phone whose source does not, the microphone is closed meanwhile (voiceConversation.ts).
 */
final class AndroidAudioOutput implements AudioOutput {
    // What one write takes: about a tenth of a second of 24 kHz mono, so a stop is noticed soon.
    private static final int WRITE_BYTES = 4800;
    // The track counts the frames the mixer took, which are heard a little later (the output's
    // latency): the clip is over that much after its last frame was taken...
    private static final long TAIL_MS = 80;
    // ...and the track is let go later still, so a slower output (Bluetooth) keeps the last
    // syllable. The next clip plays on its own track meanwhile.
    private static final long LINGER_MS = 400;

    @Override
    public Playback start(WavClip clip, Finished finished) {
        int channelMask = clip.channels == 1 ? AudioFormat.CHANNEL_OUT_MONO : AudioFormat.CHANNEL_OUT_STEREO;
        int buffer = AudioTrack.getMinBufferSize(clip.sampleRate, channelMask, AudioFormat.ENCODING_PCM_16BIT);
        if (buffer <= 0) throw new IllegalStateException("This device cannot play " + clip.sampleRate + " Hz audio.");
        // Throws UnsupportedOperationException when the track cannot be made.
        AudioTrack track = new AudioTrack.Builder()
            .setAudioAttributes(new AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_MEDIA)
                .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                .build())
            .setAudioFormat(new AudioFormat.Builder()
                .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                .setSampleRate(clip.sampleRate)
                .setChannelMask(channelMask)
                .build())
            .setTransferMode(AudioTrack.MODE_STREAM)
            .setBufferSizeInBytes(buffer)
            .build();
        if (track.getState() != AudioTrack.STATE_INITIALIZED) {
            track.release();
            throw new IllegalStateException("The speaker could not be opened.");
        }
        Clip playing = new Clip(track, clip, finished);
        Thread thread = new Thread(playing, "morph-audio");
        thread.setDaemon(true);
        thread.start();
        return playing;
    }

    /** One clip on its track: written on its own thread (a write waits for room), stopped from the UI thread. */
    private static final class Clip implements Playback, Runnable {
        private final AudioTrack track;
        private final WavClip clip;
        private final Finished finished;
        // Guards `stopped` and `released`: the track is not touched once it was released.
        private final Object lock = new Object();
        private boolean stopped;
        private boolean released;

        Clip(AudioTrack track, WavClip clip, Finished finished) {
            this.track = track;
            this.clip = clip;
            this.finished = finished;
        }

        @Override
        public void stop() {
            synchronized (lock) {
                if (stopped) return;
                stopped = true;
                if (!released) {
                    try {
                        // Silent at once, and a write that waits for room returns.
                        track.pause();
                        track.flush();
                    } catch (IllegalStateException ignored) {
                        // The track already failed: the thread releases it.
                    }
                }
                lock.notifyAll();
            }
        }

        private boolean stopped() {
            synchronized (lock) {
                return stopped;
            }
        }

        /** Waits {@code millis}, or less when the clip is stopped meanwhile; whether it was stopped. */
        private boolean stoppedWithin(long millis) throws InterruptedException {
            long until = SystemClock.elapsedRealtime() + millis;
            synchronized (lock) {
                while (!stopped) {
                    long left = until - SystemClock.elapsedRealtime();
                    if (left <= 0) break;
                    lock.wait(left);
                }
                return stopped;
            }
        }

        @Override
        public void run() {
            String error = null;
            boolean over = false;
            try {
                track.play();
                int at = clip.offset;
                int end = clip.offset + clip.length;
                while (at < end && !stopped()) {
                    int written = track.write(clip.bytes, at, Math.min(WRITE_BYTES, end - at));
                    if (stopped()) break;
                    // A write takes nothing only from a track that no longer plays.
                    if (written <= 0) throw new IllegalStateException("The speaker stopped taking audio (" + written + ").");
                    at += written;
                }
                if (!stopped()) {
                    // Frames the mixer has taken so far; the rest is still to be played. (After
                    // stop() the track tells no position any more.)
                    long taken = track.getPlaybackHeadPosition() & 0xFFFFFFFFL;
                    long left = Math.max(0, clip.frames() - taken) * 1000L / clip.sampleRate;
                    // Plays what was written to its end; a clip shorter than the track's buffer
                    // only starts with this.
                    track.stop();
                    over = !stoppedWithin(left + TAIL_MS);
                }
            } catch (InterruptedException e) {
                error = "interrupted";
            } catch (RuntimeException e) {
                String message = e.getMessage();
                error = message == null || message.trim().isEmpty() ? e.getClass().getSimpleName() : message.trim();
            }
            // Stopped: the controller already answered, and hears nothing.
            if (!stopped() && (over || error != null)) finished.done(error);
            try {
                if (over) stoppedWithin(LINGER_MS);
            } catch (InterruptedException ignored) {
                // Released below either way.
            }
            synchronized (lock) {
                released = true;
                track.release();
            }
        }
    }
}
