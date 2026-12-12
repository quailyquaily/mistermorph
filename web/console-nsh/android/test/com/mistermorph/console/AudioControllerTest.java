package com.mistermorph.console;

import static com.mistermorph.console.VoiceControllerTest.check;
import static com.mistermorph.console.VoiceControllerTest.equal;
import static com.mistermorph.console.VoiceControllerTest.run;

import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * The phone app's speaker without Android: {@link WavClip} on WAV files made here and
 * {@link AudioController} on a fake output whose clips end when the test says so.
 * {@link VoiceControllerTest} runs it (scripts/android-host.sh test).
 */
final class AudioControllerTest {
    static void all() {
        run("a WAV file's format and samples are found", AudioControllerTest::wavParsed);
        run("a WAV without a true size plays to the end of the file", AudioControllerTest::wavStreamed);
        run("what is not a 16-bit PCM WAV is refused", AudioControllerTest::wavRefused);
        run("a clip plays and answers ok when it ended", AudioControllerTest::plays);
        run("stop answers the playing clip stopped", AudioControllerTest::stops);
        run("another clip takes the playing one's place", AudioControllerTest::replaces);
        run("a clip that cannot be played says why", AudioControllerTest::fails);
        run("leaving the app silences the clip; nothing plays in the background", AudioControllerTest::background);
    }

    /* ---------- WAV files ---------- */

    static void le(ByteArrayOutputStream out, long value, int bytes) {
        for (int i = 0; i < bytes; i++) out.write((int) (value >> (8 * i)) & 0xFF);
    }

    static void chunk(ByteArrayOutputStream out, String name, byte[] body, long size) {
        out.write(name.getBytes(StandardCharsets.US_ASCII), 0, 4);
        le(out, size, 4);
        out.write(body, 0, body.length);
        if (body.length % 2 == 1) out.write(0);
    }

    static byte[] fmt(int encoding, int channels, int rate, int bits) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        le(out, encoding, 2);
        le(out, channels, 2);
        le(out, rate, 4);
        le(out, (long) rate * channels * bits / 8, 4);
        le(out, channels * bits / 8, 2);
        le(out, bits, 2);
        return out.toByteArray();
    }

    /** A WAV file of {@code chunks} (made with {@link #chunk}). */
    static byte[] riff(ByteArrayOutputStream chunks) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        out.write("RIFF".getBytes(StandardCharsets.US_ASCII), 0, 4);
        le(out, 4 + chunks.size(), 4);
        out.write("WAVE".getBytes(StandardCharsets.US_ASCII), 0, 4);
        out.write(chunks.toByteArray(), 0, chunks.size());
        return out.toByteArray();
    }

    /** A reply's clip: 24 kHz mono 16-bit, {@code frames} samples counting up from 1. */
    static byte[] speech(int frames) {
        ByteArrayOutputStream samples = new ByteArrayOutputStream();
        for (int i = 1; i <= frames; i++) le(samples, i, 2);
        ByteArrayOutputStream chunks = new ByteArrayOutputStream();
        chunk(chunks, "fmt ", fmt(1, 1, 24_000, 16), 16);
        chunk(chunks, "data", samples.toByteArray(), samples.size());
        return riff(chunks);
    }

    static String refusal(byte[] file) {
        try {
            WavClip.parse(file);
            return "";
        } catch (IllegalArgumentException e) {
            return e.getMessage();
        }
    }

    static void wavParsed() {
        WavClip clip = WavClip.parse(speech(2400));
        equal(clip.sampleRate, 24_000, "rate");
        equal(clip.channels, 1, "channels");
        equal(clip.offset, 44, "samples after the plain header");
        equal(clip.length, 4800, "bytes of samples");
        equal(clip.frames(), 2400, "frames");
        equal(clip.millis(), 100L, "a tenth of a second");
        equal(clip.bytes[clip.offset] & 0xFF, 1, "the first sample");

        // Other chunks before the samples (a LIST of odd size, padded), stereo, and bytes after the
        // samples that are not sound.
        ByteArrayOutputStream chunks = new ByteArrayOutputStream();
        chunk(chunks, "LIST", new byte[] {1, 2, 3}, 3);
        chunk(chunks, "fmt ", fmt(1, 2, 44_100, 16), 16);
        chunk(chunks, "data", new byte[] {9, 0, 8, 0, 7, 0, 6, 0}, 8);
        chunk(chunks, "LIST", new byte[] {1, 2}, 2);
        clip = WavClip.parse(riff(chunks));
        equal(clip.channels, 2, "stereo");
        equal(clip.sampleRate, 44_100, "its rate");
        equal(clip.length, 8, "only the data chunk's bytes");
        equal(clip.frames(), 2, "two frames of two samples");
        equal(clip.bytes[clip.offset] & 0xFF, 9, "found after the LIST");

        // The extensible header names PCM in its sub-format.
        ByteArrayOutputStream format = new ByteArrayOutputStream();
        byte[] plain = fmt(0xFFFE, 1, 24_000, 16);
        format.write(plain, 0, plain.length);
        le(format, 22, 2);
        le(format, 16, 2);
        le(format, 4, 4);
        le(format, 1, 2);
        format.write(new byte[14], 0, 14);
        chunks = new ByteArrayOutputStream();
        chunk(chunks, "fmt ", format.toByteArray(), format.size());
        chunk(chunks, "data", new byte[] {1, 0, 2, 0}, 4);
        equal(WavClip.parse(riff(chunks)).frames(), 2, "extensible PCM");
    }

    static void wavStreamed() {
        for (long size : new long[] {0, 0xFFFFFFFFL, 1_000_000}) {
            ByteArrayOutputStream chunks = new ByteArrayOutputStream();
            chunk(chunks, "fmt ", fmt(1, 1, 24_000, 16), 16);
            // Seven bytes: the half sample at the end is dropped.
            chunk(chunks, "data", new byte[] {1, 0, 2, 0, 3, 0, 4}, size);
            WavClip clip = WavClip.parse(riff(chunks));
            equal(clip.frames(), 4, "size " + size + ": to the end of the file (with its padding byte)");
        }
    }

    static void wavRefused() {
        equal(refusal(new byte[0]), "The clip is not a WAV file.", "empty");
        equal(refusal("ID3 this is an mp3 file".getBytes(StandardCharsets.US_ASCII)), "The clip is not a WAV file.", "another format");
        ByteArrayOutputStream chunks = new ByteArrayOutputStream();
        chunk(chunks, "fmt ", fmt(3, 1, 24_000, 32), 16);
        chunk(chunks, "data", new byte[8], 8);
        equal(refusal(riff(chunks)), "Only 16-bit PCM WAV clips can be played here.", "float samples");
        chunks = new ByteArrayOutputStream();
        chunk(chunks, "fmt ", fmt(1, 1, 8000, 8), 16);
        chunk(chunks, "data", new byte[8], 8);
        equal(refusal(riff(chunks)), "Only 16-bit PCM WAV clips can be played here.", "8-bit samples");
        chunks = new ByteArrayOutputStream();
        chunk(chunks, "fmt ", fmt(1, 6, 48_000, 16), 16);
        chunk(chunks, "data", new byte[12], 12);
        equal(refusal(riff(chunks)), "Only mono and stereo WAV clips can be played here.", "surround");
        chunks = new ByteArrayOutputStream();
        chunk(chunks, "fmt ", fmt(1, 1, 24_000, 16), 16);
        equal(refusal(riff(chunks)), "The clip's WAV file has no sound data.", "no data chunk");
        chunk(chunks, "data", new byte[0], 0);
        equal(refusal(riff(chunks)), "The clip holds no sound.", "an empty data chunk");
        chunks = new ByteArrayOutputStream();
        chunk(chunks, "data", new byte[8], 8);
        equal(refusal(riff(chunks)), "The clip's WAV header has no format.", "data before fmt");
        chunks = new ByteArrayOutputStream();
        chunk(chunks, "fmt ", new byte[6], 16);
        equal(refusal(riff(chunks)), "The clip's WAV header is cut short.", "a cut header");
    }

    /* ---------- the controller ---------- */

    static final class FakePlayback implements AudioOutput.Playback {
        final WavClip clip;
        final AudioOutput.Finished finished;
        int stops;

        FakePlayback(WavClip clip, AudioOutput.Finished finished) {
            this.clip = clip;
            this.finished = finished;
        }

        @Override
        public void stop() {
            stops++;
        }
    }

    static final class FakeOutput implements AudioOutput {
        final List<FakePlayback> clips = new ArrayList<>();
        // The speaker cannot be opened.
        boolean broken;
        // The clip fails as it starts, before `start` returns.
        boolean failsAtOnce;

        @Override
        public Playback start(WavClip clip, Finished finished) {
            if (broken) throw new IllegalStateException("The speaker could not be opened.");
            FakePlayback playback = new FakePlayback(clip, finished);
            clips.add(playback);
            if (failsAtOnce) finished.done("write failed");
            return playback;
        }

        FakePlayback last() {
            return clips.get(clips.size() - 1);
        }
    }

    static Map<String, Object> clip(byte[] file) {
        Map<String, Object> args = new LinkedHashMap<>();
        args.put("data", Base64.getEncoder().encodeToString(file));
        args.put("type", "audio/wav");
        return args;
    }

    static VoiceControllerTest.Answer play(AudioController audio, byte[] file) {
        VoiceControllerTest.Answer answer = new VoiceControllerTest.Answer();
        audio.play(clip(file), answer);
        return answer;
    }

    static void plays() {
        FakeOutput output = new FakeOutput();
        AudioController audio = new AudioController(output);
        VoiceControllerTest.Answer answer = play(audio, speech(2400));
        equal(output.clips.size(), 1, "playing");
        equal(output.last().clip.frames(), 2400, "the clip's samples");
        equal(answer.answers, 0, "no answer while it plays");
        check(!audio.idle(), "held while it plays");
        output.last().finished.done(null);
        equal(answer.map(), Map.of("ok", true), "ok at its end");
        equal(output.last().stops, 0, "an ended clip is not stopped");
        check(audio.idle(), "nothing held");
        // The end told twice, or a stop after it, answers nothing more.
        output.last().finished.done(null);
        audio.stop();
        equal(answer.answers, 1, "answered once");
        // Back to back: the next one plays.
        VoiceControllerTest.Answer next = play(audio, speech(10));
        output.last().finished.done(null);
        equal(next.map().get("ok"), true, "the next clip");
    }

    static void stops() {
        FakeOutput output = new FakeOutput();
        AudioController audio = new AudioController(output);
        // Nothing plays: nothing to stop.
        audio.stop();
        VoiceControllerTest.Answer answer = play(audio, speech(2400));
        audio.stop();
        equal(output.last().stops, 1, "silenced");
        equal(answer.map(), Map.of("ok", false, "error", "stopped"), "stopped");
        check(audio.idle(), "nothing held");
        // The output saying it ended after all changes nothing.
        output.last().finished.done(null);
        output.last().finished.done("late");
        equal(answer.answers, 1, "answered once");
        audio.stop();
        equal(output.last().stops, 1, "stopped once");
    }

    static void replaces() {
        FakeOutput output = new FakeOutput();
        AudioController audio = new AudioController(output);
        VoiceControllerTest.Answer first = play(audio, speech(2400));
        FakePlayback one = output.last();
        VoiceControllerTest.Answer second = play(audio, speech(1200));
        equal(one.stops, 1, "the first is silenced");
        equal(first.map(), Map.of("ok", false, "error", "stopped"), "the first answers stopped");
        equal(output.clips.size(), 2, "the second plays");
        equal(second.answers, 0, "and waits for its end");
        // The first one's end, late, is not the second's.
        one.finished.done(null);
        equal(second.answers, 0, "a stale end is ignored");
        output.last().finished.done(null);
        equal(second.map().get("ok"), true, "the second ends");
        // A clip that cannot be read still takes the playing one's place.
        VoiceControllerTest.Answer third = play(audio, speech(100));
        VoiceControllerTest.Answer bad = play(audio, new byte[] {1, 2, 3});
        equal(third.map().get("error"), "stopped", "replaced by an unreadable clip");
        equal(bad.map().get("ok"), false, "which fails");
        check(audio.idle(), "nothing held");
    }

    static void fails() {
        FakeOutput output = new FakeOutput();
        AudioController audio = new AudioController(output);
        equal(play(audio, new byte[] {1, 2, 3}).map(), Map.of("ok", false, "error", "The clip is not a WAV file."), "not a WAV");
        VoiceControllerTest.Answer empty = new VoiceControllerTest.Answer();
        audio.play(new LinkedHashMap<String, Object>(), empty);
        equal(empty.map().get("ok"), false, "no data");
        equal(output.clips.size(), 0, "nothing played");

        output.broken = true;
        equal(play(audio, speech(100)).map(), Map.of("ok", false, "error", "The speaker could not be opened."), "no speaker");
        check(audio.idle(), "nothing held");
        output.broken = false;

        // Failing on the way.
        VoiceControllerTest.Answer answer = play(audio, speech(100));
        output.last().finished.done("The speaker stopped taking audio (-6).");
        equal(answer.map(), Map.of("ok", false, "error", "The speaker stopped taking audio (-6)."), "the failure's text");
        check(audio.idle(), "nothing held");

        // Failing before the output handed its clip over: answered once, nothing left held.
        output.failsAtOnce = true;
        VoiceControllerTest.Answer atOnce = play(audio, speech(100));
        equal(atOnce.map().get("error"), "write failed", "failed at once");
        equal(atOnce.answers, 1, "answered once");
        check(audio.idle(), "nothing held");
    }

    static void background() {
        FakeOutput output = new FakeOutput();
        AudioController audio = new AudioController(output);
        VoiceControllerTest.Answer answer = play(audio, speech(2400));
        audio.background();
        equal(output.last().stops, 1, "silenced");
        equal(answer.map().get("error"), "stopped", "answered stopped");
        VoiceControllerTest.Answer away = play(audio, speech(100));
        equal(away.map().get("error"), "stopped", "nothing plays in the background");
        equal(output.clips.size(), 1, "no new clip");
        audio.foreground();
        VoiceControllerTest.Answer back = play(audio, speech(100));
        equal(back.answers, 0, "plays again in front");
        audio.close();
        equal(back.map().get("error"), "stopped", "the activity going stops it");
        equal(play(audio, speech(100)).map().get("error"), "stopped", "nothing plays after close");
        check(audio.idle(), "nothing held");
    }
}
