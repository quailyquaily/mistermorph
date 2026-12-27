package com.mistermorph.console;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.io.FileInputStream;
import java.io.RandomAccessFile;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.regex.Pattern;

/**
 * What other apps shared to this one (files, and the text that came with them or alone), kept in the app's private storage until the app took
 * them (`morph.share.*`): the part that needs no Android. {@link ShareReceiveActivity} copies what
 * a share names in here while Android still lets it read them; the app lists what waits
 * ({@link #pending}), uploads each file from here and lets it go ({@link #release}).
 *
 * <p>One directory per share, named by the share's id; in it one numbered directory per file, in
 * the order the files were shared, holding its bytes as {@code data} and what is known of it as
 * {@code name}, {@code type} and {@code size} (and {@code error} for one that could not be kept).
 * The text of a share (a link, a caption, words alone) is its {@code text} file and its subject or
 * title its {@code subject} file, both bounded here; a share without them has neither file.
 * A share counts once its {@code ready} file is there: one cut short while it was copied never
 * shows, and is removed. Nothing a sharing app says names a path here: a file's name is only
 * text, kept for the upload.
 */
final class SharedFiles {
    /** The agent's limit for one upload (upload_limits.go, lib/core/upload-limits): 128 MiB. */
    static final long MAX_FILE_BYTES = 128L * 1024 * 1024;
    /** More files than this in one share are refused, each by name. */
    static final int MAX_FILES = 32;
    /** A share nobody took is removed after this long. */
    static final long KEEP_MS = 3L * 24 * 60 * 60 * 1000;
    /** A share still without its `ready` after this long was cut short. */
    static final long STAGING_MS = 30L * 60 * 1000;
    private static final int NAME_MAX = 120;
    /**
     * The most of a share's text that is kept, in UTF-8 bytes: 64 KiB. Longer text is cut there, at
     * a whole character. This store owns the bound: whatever a sharing app sends, no more is
     * written, and no more is read back.
     */
    static final int MAX_TEXT_BYTES = 64 * 1024;
    /** The most of a share's subject or title that is kept, in UTF-8 bytes: a title, not a body. */
    static final int MAX_SUBJECT_BYTES = 1024;

    /** Why a file of a share is not here: the app words them. */
    static final String TOO_LARGE = "too_large";
    static final String UNREADABLE = "unreadable";
    static final String TOO_MANY = "too_many";
    static final String NO_SPACE = "no_space";

    /** A file's number in its share: as many as were shared, so never a fixed few digits. It fits an int. */
    private static final String FILE_NUMBER = "[0-9]{1,9}";
    private static final Pattern SHARE_ID = Pattern.compile("[0-9a-f]{8,40}");
    private static final Pattern FILE_ID = Pattern.compile("([0-9a-f]{8,40})/(" + FILE_NUMBER + ")");
    private static final SecureRandom RANDOM = new SecureRandom();

    /** The time, so a test can move it. */
    interface Clock {
        long now();
    }

    private final File root;
    private final Clock clock;

    SharedFiles(File root, Clock clock) {
        this.root = root;
        this.clock = clock;
    }

    /** A share being received: its files are added in order, then it is committed. */
    final class Incoming {
        final String id;
        private final File dir;
        private int count;

        private Incoming(String id, File dir) {
            this.id = id;
            this.dir = dir;
        }

        /**
         * Keeps one file: its bytes from {@code in} (closed here), at most {@link #MAX_FILE_BYTES}
         * of them whatever size was told. One that is too large, cannot be read or does not fit on
         * the device is kept by name with why, without bytes.
         */
        void add(InputStream in, String name, String type, long toldSize) {
            File entry = next(name, type);
            if (entry == null) {
                close(in);
                return;
            }
            if (count > MAX_FILES) {
                close(in);
                refuse(entry, TOO_MANY, toldSize);
                return;
            }
            if (in == null) {
                refuse(entry, UNREADABLE, toldSize);
                return;
            }
            File data = new File(entry, "data");
            long copied = 0;
            String error = null;
            try (InputStream source = in; OutputStream out = new FileOutputStream(data)) {
                byte[] buffer = new byte[64 * 1024];
                int read;
                while ((read = source.read(buffer)) >= 0) {
                    copied += read;
                    if (copied > MAX_FILE_BYTES) {
                        error = TOO_LARGE;
                        break;
                    }
                    out.write(buffer, 0, read);
                }
            } catch (IOException | RuntimeException failed) {
                // A provider that takes its grant back, or a full disk.
                error = data.getParentFile().getUsableSpace() < 64 * 1024 ? NO_SPACE : UNREADABLE;
            }
            if (error != null) {
                data.delete();
                refuse(entry, error, Math.max(toldSize, copied));
                return;
            }
            write(new File(entry, "size"), String.valueOf(copied));
        }

        /**
         * Keeps the share's text (`EXTRA_TEXT`: a link, a caption, words) and its subject or title,
         * each as it came but for its bound ({@link #MAX_TEXT_BYTES}, {@link #MAX_SUBJECT_BYTES}).
         * One that is null or only white space is not kept: such a share is as one without it.
         * The text is only ever text here: a link in it is never opened.
         */
        void setText(String text, String subject) {
            keepText(new File(dir, "text"), text, MAX_TEXT_BYTES);
            keepText(new File(dir, "subject"), subject, MAX_SUBJECT_BYTES);
        }

        /** Keeps a file by name with why it is not here. */
        void reject(String name, String type, String reason, long toldSize) {
            File entry = next(name, type);
            if (entry != null) refuse(entry, count > MAX_FILES ? TOO_MANY : reason, toldSize);
        }

        private File next(String name, String type) {
            count++;
            File entry = new File(dir, String.valueOf(count));
            if (!entry.mkdirs()) return null;
            write(new File(entry, "name"), cleanName(name));
            write(new File(entry, "type"), cleanType(type));
            return entry;
        }

        private void refuse(File entry, String reason, long toldSize) {
            write(new File(entry, "error"), reason);
            write(new File(entry, "size"), String.valueOf(Math.max(0, toldSize)));
        }

        /** The share is whole: the app may take it. One without a file or text is kept too, as an empty one. */
        void commit() {
            write(new File(dir, "ready"), String.valueOf(clock.now()));
        }

        /** Nothing of it is kept. */
        void discard() {
            delete(dir);
        }
    }

    /** A new share; null when the storage cannot be written. */
    Incoming begin() {
        byte[] random = new byte[8];
        RANDOM.nextBytes(random);
        // Ids sort by when the share came.
        StringBuilder id = new StringBuilder(String.format("%012x", clock.now()));
        for (byte b : random) id.append(String.format("%02x", b & 0xff));
        File dir = new File(root, id.toString());
        return dir.mkdirs() ? new Incoming(id.toString(), dir) : null;
    }

    /**
     * The shares that wait, oldest first: `{ id, files: [{ id, name, type, size, error? }], text?, subject? }`
     * (`text` and `subject` only for a share that has them).
     * Removes what is too old to wait and what was cut short.
     */
    List<Map<String, Object>> pending() {
        List<Map<String, Object>> shares = new ArrayList<>();
        File[] dirs = root.listFiles();
        if (dirs == null) return shares;
        Arrays.sort(dirs);
        long now = clock.now();
        for (File dir : dirs) {
            if (!dir.isDirectory() || !SHARE_ID.matcher(dir.getName()).matches()) {
                delete(dir);
                continue;
            }
            long came = came(dir.getName());
            if (!new File(dir, "ready").isFile()) {
                if (now - came > STAGING_MS || came > now) delete(dir);
                continue;
            }
            if (now - came > KEEP_MS) {
                delete(dir);
                continue;
            }
            List<Map<String, Object>> files = new ArrayList<>();
            // Every file that was recorded, also those past MAX_FILES: each is listed with why it
            // is refused and can be let go, so no share is left that shows nothing. Released ones
            // leave gaps.
            int last = highest(dir);
            for (int index = 1; index <= last; index++) {
                File entry = new File(dir, String.valueOf(index));
                if (!entry.isDirectory()) continue;
                Map<String, Object> file = new LinkedHashMap<>();
                file.put("id", dir.getName() + "/" + index);
                file.put("name", read(new File(entry, "name"), "file"));
                file.put("type", read(new File(entry, "type"), "application/octet-stream"));
                file.put("size", size(read(new File(entry, "size"), "0")));
                String error = read(new File(entry, "error"), "");
                if (!error.isEmpty()) file.put("error", error);
                files.add(file);
            }
            Map<String, Object> share = new LinkedHashMap<>();
            share.put("id", dir.getName());
            share.put("files", files);
            String text = readText(new File(dir, "text"), MAX_TEXT_BYTES);
            if (!text.isEmpty()) share.put("text", text);
            String subject = readText(new File(dir, "subject"), MAX_SUBJECT_BYTES);
            if (!subject.isEmpty()) share.put("subject", subject);
            shares.add(share);
        }
        return shares;
    }

    /** Whether a share waits. */
    boolean hasPending() {
        return !pending().isEmpty();
    }

    /** A kept file's bytes by its id, or null: no such file, or one kept by name only. */
    File data(String fileID) {
        File entry = entry(fileID);
        if (entry == null) return null;
        File data = new File(entry, "data");
        return data.isFile() ? data : null;
    }

    /** The name and type a kept file is uploaded under. */
    String name(String fileID) {
        File entry = entry(fileID);
        return entry == null ? "file" : read(new File(entry, "name"), "file");
    }

    String type(String fileID) {
        File entry = entry(fileID);
        return entry == null ? "application/octet-stream" : read(new File(entry, "type"), "application/octet-stream");
    }

    /** Why a file is kept by name only, or "". */
    String error(String fileID) {
        File entry = entry(fileID);
        return entry == null ? UNREADABLE : read(new File(entry, "error"), "");
    }

    static final int MAX_READ_CHUNK_BYTES = 4 * 1024 * 1024;

    /**
     * Reads a bounded slice of a kept file as base64 for foreground JS E2EE upload without deleting the file.
     * Returns null when no kept bytes exist for {@code fileID}.
     */
    Map<String, Object> readChunk(String fileID, long offset, int maxBytes) throws IOException {
        File file = data(fileID);
        if (file == null) return null;
        long total = file.length();
        long pos = Math.max(0L, offset);
        int limit = maxBytes <= 0 ? MAX_READ_CHUNK_BYTES : Math.min(maxBytes, MAX_READ_CHUNK_BYTES);
        int want = pos >= total ? 0 : (int) Math.min((long) limit, total - pos);
        byte[] buf = new byte[want];
        int filled = 0;
        if (want > 0) {
            try (RandomAccessFile raf = new RandomAccessFile(file, "r")) {
                raf.seek(pos);
                while (filled < want) {
                    int n = raf.read(buf, filled, want - filled);
                    if (n <= 0) break;
                    filled += n;
                }
            }
        }
        byte[] slice = filled == buf.length ? buf : Arrays.copyOf(buf, filled);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("name", name(fileID));
        out.put("type", type(fileID));
        out.put("size", total);
        out.put("base64", Base64.getEncoder().encodeToString(slice));
        out.put("eof", pos + filled >= total);
        return out;
    }

    /**
     * Lets a file go (its id), or a whole share (the share's id). A share without files goes too.
     * A share's text goes with the share, or with the last of its files.
     */
    void release(String id) {
        String text = id == null ? "" : id;
        if (SHARE_ID.matcher(text).matches()) {
            delete(new File(root, text));
            return;
        }
        File entry = entry(text);
        if (entry == null) return;
        File dir = entry.getParentFile();
        delete(entry);
        if (highest(dir) == 0) delete(dir);
    }

    private File entry(String fileID) {
        java.util.regex.Matcher match = FILE_ID.matcher(fileID == null ? "" : fileID);
        if (!match.matches()) return null;
        File entry = new File(new File(root, match.group(1)), String.valueOf(Integer.parseInt(match.group(2))));
        return entry.isDirectory() ? entry : null;
    }

    private static int highest(File dir) {
        int highest = 0;
        String[] names = dir.list();
        if (names == null) return 0;
        for (String name : names) {
            if (name.matches(FILE_NUMBER)) highest = Math.max(highest, Integer.parseInt(name));
        }
        return highest;
    }

    private static long size(String text) {
        try {
            return Math.max(0, Long.parseLong(text));
        } catch (NumberFormatException e) {
            return 0;
        }
    }

    private static long came(String shareID) {
        try {
            return Long.parseLong(shareID.substring(0, 12), 16);
        } catch (RuntimeException e) {
            return 0;
        }
    }

    /**
     * A shared file's name as text for the upload: the last part of what was told, without control
     * characters or separators, not hidden, of a bounded length with its extension kept.
     */
    static String cleanName(String told) {
        String name = told == null ? "" : told;
        int slash = Math.max(name.lastIndexOf('/'), name.lastIndexOf('\\'));
        if (slash >= 0) name = name.substring(slash + 1);
        StringBuilder kept = new StringBuilder();
        for (int i = 0; i < name.length(); ) {
            int point = name.codePointAt(i);
            i += Character.charCount(point);
            if (Character.isISOControl(point) || point == '"' || point == ':' || point == '*' || point == '?' || point == '<' || point == '>' || point == '|') continue;
            kept.appendCodePoint(point);
        }
        name = kept.toString().trim();
        while (name.startsWith(".")) name = name.substring(1).trim();
        if (name.isEmpty()) return "file";
        if (name.length() > NAME_MAX) {
            int dot = name.lastIndexOf('.');
            String extension = dot > 0 && name.length() - dot <= 12 ? name.substring(dot) : "";
            name = name.substring(0, name.offsetByCodePoints(0, name.codePointCount(0, NAME_MAX - extension.length()))).trim() + extension;
        }
        return name;
    }

    /** A MIME type as a header's value, else the type of any bytes. */
    static String cleanType(String told) {
        String type = told == null ? "" : told.trim().toLowerCase(java.util.Locale.ROOT);
        return type.matches("[a-z0-9][a-z0-9!#$&^_.+-]{0,60}/[a-z0-9][a-z0-9!#$&^_.+-]{0,80}") && !type.contains("*") ? type : "application/octet-stream";
    }

    private static void write(File file, String text) {
        try (OutputStream out = new FileOutputStream(file)) {
            out.write(text.getBytes(StandardCharsets.UTF_8));
        } catch (IOException e) {
            // Read back as its default.
        }
    }

    /**
     * `text` cut to at most `max` UTF-8 bytes, at a whole character: never in the middle of one's
     * bytes, so what is kept is valid UTF-8.
     */
    static byte[] bounded(String text, int max) {
        byte[] bytes = (text == null ? "" : text).getBytes(StandardCharsets.UTF_8);
        if (bytes.length <= max) return bytes;
        int end = Math.max(0, max);
        // The first byte left out is inside a character: that character goes whole.
        while (end > 0 && (bytes[end] & 0xC0) == 0x80) end--;
        return Arrays.copyOf(bytes, end);
    }

    /** The first of `candidates` that has more than white space, as it is; "" when none has. */
    static String firstText(String... candidates) {
        for (String candidate : candidates) {
            if (candidate != null && !candidate.trim().isEmpty()) return candidate;
        }
        return "";
    }

    private static void keepText(File file, String text, int max) {
        if (text == null || text.trim().isEmpty()) return;
        try (OutputStream out = new FileOutputStream(file)) {
            out.write(bounded(text, max));
        } catch (IOException | RuntimeException e) {
            // Not kept: the share is as one without it.
            file.delete();
        }
    }

    /**
     * A share's kept text as it was written, or "": none, or only white space. No more than `max`
     * bytes are read whatever is in the file, and what is read is cut to whole characters again.
     */
    private static String readText(File file, int max) {
        try {
            if (!file.isFile()) return "";
            byte[] bytes = new byte[(int) Math.min(file.length(), (long) max + 4)];
            int filled = 0;
            try (InputStream in = new FileInputStream(file)) {
                int read;
                while (filled < bytes.length && (read = in.read(bytes, filled, bytes.length - filled)) > 0) filled += read;
            }
            String text = new String(bounded(new String(bytes, 0, filled, StandardCharsets.UTF_8), max), StandardCharsets.UTF_8);
            return text.trim().isEmpty() ? "" : text;
        } catch (IOException | RuntimeException e) {
            return "";
        }
    }

    private static String read(File file, String fallback) {
        try {
            if (!file.isFile() || file.length() > 4096) return fallback;
            byte[] bytes = new byte[(int) file.length()];
            int filled = 0;
            try (InputStream in = new FileInputStream(file)) {
                int read;
                while (filled < bytes.length && (read = in.read(bytes, filled, bytes.length - filled)) > 0) filled += read;
            }
            String text = new String(bytes, 0, filled, StandardCharsets.UTF_8).trim();
            return text.isEmpty() ? fallback : text;
        } catch (IOException | RuntimeException e) {
            return fallback;
        }
    }

    private static void close(InputStream in) {
        if (in == null) return;
        try {
            in.close();
        } catch (IOException ignored) {
            // Nothing was read from it.
        }
    }

    static void delete(File file) {
        if (file == null) return;
        File[] children = file.listFiles();
        if (children != null) for (File child : children) delete(child);
        file.delete();
    }
}
