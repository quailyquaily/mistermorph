package com.mistermorph.console;

/**
 * A WAV file's sound: where its samples are in the file's bytes and how to play them. Only what a
 * spoken reply comes as is read, uncompressed 16-bit PCM with one or two channels; anything else
 * is refused with a sentence that says why.
 */
final class WavClip {
    /** The file's bytes; the samples are {@code length} bytes from {@code offset}. */
    final byte[] bytes;
    final int offset;
    final int length;
    final int sampleRate;
    final int channels;

    private WavClip(byte[] bytes, int offset, int length, int sampleRate, int channels) {
        this.bytes = bytes;
        this.offset = offset;
        this.length = length;
        this.sampleRate = sampleRate;
        this.channels = channels;
    }

    /** Bytes of one frame: a 16-bit sample for each channel. */
    int frameSize() {
        return 2 * channels;
    }

    int frames() {
        return length / frameSize();
    }

    /** How long it plays, in milliseconds. */
    long millis() {
        return frames() * 1000L / sampleRate;
    }

    /** Reads a WAV file; throws IllegalArgumentException when it is not one this app plays. */
    static WavClip parse(byte[] file) {
        if (file.length < 12 || !tag(file, 0, "RIFF") || !tag(file, 8, "WAVE")) {
            throw new IllegalArgumentException("The clip is not a WAV file.");
        }
        int sampleRate = 0;
        int channels = 0;
        boolean format = false;
        // The chunks after "RIFF", its size and "WAVE": a name, a size, that many bytes (and one
        // more after an odd size). "fmt " comes before "data"; others (LIST, fact) are skipped.
        int at = 12;
        while (at + 8 <= file.length) {
            long size = uint32(file, at + 4);
            int body = at + 8;
            if (tag(file, at, "fmt ")) {
                if (size < 16 || body + 16 > file.length) throw new IllegalArgumentException("The clip's WAV header is cut short.");
                int encoding = uint16(file, body);
                channels = uint16(file, body + 2);
                sampleRate = (int) uint32(file, body + 4);
                int bits = uint16(file, body + 14);
                // 0xFFFE (extensible) names its encoding in a sub-format, whose first two bytes are
                // the plain code.
                if (encoding == 0xFFFE && size >= 26 && body + 26 <= file.length) encoding = uint16(file, body + 24);
                if (encoding != 1 || bits != 16) throw new IllegalArgumentException("Only 16-bit PCM WAV clips can be played here.");
                if (channels < 1 || channels > 2) throw new IllegalArgumentException("Only mono and stereo WAV clips can be played here.");
                if (sampleRate < 4000 || sampleRate > 192_000) throw new IllegalArgumentException("The clip's sample rate (" + sampleRate + " Hz) cannot be played.");
                format = true;
            } else if (tag(file, at, "data")) {
                if (!format) throw new IllegalArgumentException("The clip's WAV header has no format.");
                // A WAV written while the speech was still being made has no true size (0, or all
                // ones): then, as with a size past the end, the samples run to the end of the file.
                long rest = file.length - body;
                int length = (int) (size == 0 || size > rest ? rest : size);
                length -= length % (2 * channels);
                if (length <= 0) throw new IllegalArgumentException("The clip holds no sound.");
                return new WavClip(file, body, length, sampleRate, channels);
            }
            long next = body + size + (size & 1);
            if (next > file.length) break;
            at = (int) next;
        }
        throw new IllegalArgumentException("The clip's WAV file has no sound data.");
    }

    private static boolean tag(byte[] file, int at, String name) {
        for (int i = 0; i < 4; i++) {
            if (file[at + i] != (byte) name.charAt(i)) return false;
        }
        return true;
    }

    private static int uint16(byte[] file, int at) {
        return (file[at] & 0xFF) | (file[at + 1] & 0xFF) << 8;
    }

    private static long uint32(byte[] file, int at) {
        return (file[at] & 0xFFL) | (file[at + 1] & 0xFFL) << 8 | (file[at + 2] & 0xFFL) << 16 | (file[at + 3] & 0xFFL) << 24;
    }
}
