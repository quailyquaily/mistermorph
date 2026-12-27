package com.mistermorph.console;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.List;
import java.util.Map;

/** Runs on the JDK alone (scripts/android-host.sh test): the store of files other apps shared. */
public final class SharedFilesTest {
    private static long now = 1_800_000_000_000L;

    private static void check(boolean ok, String what) {
        if (!ok) throw new AssertionError(what);
    }

    private static InputStream bytes(String text) {
        return new ByteArrayInputStream(text.getBytes(StandardCharsets.UTF_8));
    }

    /** A stream of `length` zero bytes that is never held in memory. */
    private static InputStream zeros(long length) {
        return new InputStream() {
            private long left = length;

            @Override
            public int read() {
                return left-- > 0 ? 0 : -1;
            }

            @Override
            public int read(byte[] buffer, int offset, int count) {
                if (left <= 0) return -1;
                int given = (int) Math.min(count, left);
                java.util.Arrays.fill(buffer, offset, offset + given, (byte) 0);
                left -= given;
                return given;
            }
        };
    }

    @SuppressWarnings("unchecked")
    private static List<Map<String, Object>> files(Map<String, Object> share) {
        return (List<Map<String, Object>>) share.get("files");
    }

    public static void main(String[] args) throws IOException {
        File root = Files.createTempDirectory("shared-files-test").toFile();
        try {
            run(root);
        } finally {
            SharedFiles.delete(root);
        }
        System.out.println("SharedFilesTest: ok");
    }

    private static void run(File root) throws IOException {
        SharedFiles store = new SharedFiles(new File(root, "shared"), () -> now);
        check(store.pending().isEmpty() && !store.hasPending(), "nothing waits in a store that was never written");

        // A share shows only once it is whole, with its files in the order they came.
        SharedFiles.Incoming first = store.begin();
        first.add(bytes("hello"), "notes.txt", "text/plain", 5);
        first.add(bytes("png!"), "photo.png", "image/png", 0);
        check(store.pending().isEmpty(), "a share being copied does not wait yet");
        first.commit();
        List<Map<String, Object>> pending = store.pending();
        check(pending.size() == 1 && first.id.equals(pending.get(0).get("id")), "the committed share waits: " + pending);
        List<Map<String, Object>> kept = files(pending.get(0));
        check(kept.size() == 2, "both files: " + kept);
        check("notes.txt".equals(kept.get(0).get("name")) && "text/plain".equals(kept.get(0).get("type")) && Long.valueOf(5).equals(kept.get(0).get("size")), "the first file: " + kept.get(0));
        // The size is what was copied, whatever was told.
        check("photo.png".equals(kept.get(1).get("name")) && Long.valueOf(4).equals(kept.get(1).get("size")), "the second file: " + kept.get(1));
        String firstID = (String) kept.get(0).get("id");
        check((first.id + "/1").equals(firstID), "a file's id is its share's and its place: " + firstID);
        check("hello".equals(new String(Files.readAllBytes(store.data(firstID).toPath()), StandardCharsets.UTF_8)), "the bytes are kept");
        check("notes.txt".equals(store.name(firstID)) && "text/plain".equals(store.type(firstID)), "name and type for the upload");
        Map<String, Object> c1 = store.readChunk(firstID, 0, 3);
        Map<String, Object> c2 = store.readChunk(firstID, 3, 3);
        check(Boolean.FALSE.equals(c1.get("eof")) && "hel".equals(new String(java.util.Base64.getDecoder().decode((String) c1.get("base64")), StandardCharsets.UTF_8)), "chunk 1: " + c1);
        check(Boolean.TRUE.equals(c2.get("eof")) && "lo".equals(new String(java.util.Base64.getDecoder().decode((String) c2.get("base64")), StandardCharsets.UTF_8)), "chunk 2: " + c2);
        // Asked again, it is the same share: nothing is made twice.
        check(store.pending().equals(pending), "listing changes nothing");

        // Two shares of the same file are two shares.
        now += 1000;
        SharedFiles.Incoming second = store.begin();
        second.add(bytes("hello"), "notes.txt", "text/plain", 5);
        second.commit();
        check(!second.id.equals(first.id) && store.pending().size() == 2, "a second share of the same file waits beside the first");
        check(first.id.equals(store.pending().get(0).get("id")), "oldest first");

        // Letting files go: one by one, the share with its last; a whole share by its id.
        store.release(firstID);
        check(store.data(firstID) == null && files(store.pending().get(0)).size() == 1, "a released file is gone, the other stays");
        check((first.id + "/2").equals(files(store.pending().get(0)).get(0).get("id")), "the other keeps its id");
        store.release(first.id + "/2");
        check(store.pending().size() == 1 && !new File(root, "shared/" + first.id).exists(), "a share goes with its last file");
        store.release(second.id);
        check(store.pending().isEmpty(), "a share released whole is gone");

        // Ids that are not ids name nothing, and no path.
        new File(root, "outside").mkdirs();
        Files.write(new File(root, "outside/data").toPath(), new byte[] {1});
        for (String bad : new String[] {null, "", "../outside", "..", "../outside/1", "abc/../../outside", first.id + "/../1", "/etc/passwd", first.id + "/1/data", "ZZZZZZZZZZ/1"}) {
            check(store.data(bad) == null, "no file for the id " + bad);
            store.release(bad);
        }
        check(new File(root, "outside/data").isFile(), "releasing a bad id deletes nothing outside");

        // A name is text only: no directories, no control characters, never hidden, bounded.
        check("passwd".equals(SharedFiles.cleanName("../../etc/passwd")), "the last part of a path");
        check("evil.txt".equals(SharedFiles.cleanName("C:\\Users\\x\\evil.txt")), "also of a Windows path");
        check("ab.txt".equals(SharedFiles.cleanName("a\r\nb\u0000.txt")), "no control characters");
        check("bashrc".equals(SharedFiles.cleanName(".bashrc")) && "file".equals(SharedFiles.cleanName("...")), "not hidden, never empty");
        check("file".equals(SharedFiles.cleanName(null)) && "file".equals(SharedFiles.cleanName("  ")), "no name is `file`");
        check("a b.pdf".equals(SharedFiles.cleanName("a\" b.pdf")), "no quote, which would end the upload's header");
        StringBuilder longName = new StringBuilder();
        for (int i = 0; i < 300; i++) longName.append('n');
        String shortened = SharedFiles.cleanName(longName + ".jpeg");
        check(shortened.length() <= 120 && shortened.endsWith(".jpeg"), "a long name is cut, its extension kept: " + shortened.length());
        check("报告 final.pdf".equals(SharedFiles.cleanName("报告 final.pdf")), "other scripts are kept");
        check("image/png".equals(SharedFiles.cleanType(" Image/PNG ")), "a type, lower case");
        for (String bad : new String[] {null, "", "image/*", "*/*", "text/plain\r\nX-Evil: 1", "nonsense", "a/b c"}) {
            check("application/octet-stream".equals(SharedFiles.cleanType(bad)), "any bytes for the type " + bad);
        }

        // Too large is found while copying, whatever size was told, and nothing of it is kept.
        SharedFiles.Incoming big = store.begin();
        big.add(zeros(SharedFiles.MAX_FILE_BYTES + 1), "big.bin", "application/octet-stream", 0);
        big.add(zeros(1024), "small.bin", null, 0);
        big.add(null, "gone.pdf", "application/pdf", 77);
        big.add(new InputStream() {
            @Override
            public int read() throws IOException {
                throw new IOException("the grant was taken back");
            }
        }, "denied.pdf", "application/pdf", 9);
        big.reject("told-big.mov", "video/quicktime", SharedFiles.TOO_LARGE, SharedFiles.MAX_FILE_BYTES * 2);
        big.commit();
        List<Map<String, Object>> mixed = files(store.pending().get(0));
        check(mixed.size() == 5, "every file of the share is told, kept or not: " + mixed);
        check(SharedFiles.TOO_LARGE.equals(mixed.get(0).get("error")) && (Long) mixed.get(0).get("size") > SharedFiles.MAX_FILE_BYTES, "too large, with a size over the limit: " + mixed.get(0));
        check(store.data(big.id + "/1") == null && !new File(root, "shared/" + big.id + "/1/data").exists(), "nothing of a too large file is kept");
        check(mixed.get(1).get("error") == null && Long.valueOf(1024).equals(mixed.get(1).get("size")) && "application/octet-stream".equals(mixed.get(1).get("type")), "the small one is kept: " + mixed.get(1));
        check(SharedFiles.UNREADABLE.equals(mixed.get(2).get("error")) && SharedFiles.UNREADABLE.equals(mixed.get(3).get("error")), "unreadable ones say so");
        check(!new File(root, "shared/" + big.id + "/4/data").exists(), "a file cut short is not kept");
        check(SharedFiles.TOO_LARGE.equals(mixed.get(4).get("error")) && SharedFiles.TOO_LARGE.equals(store.error(big.id + "/5")), "one told to be too large is not copied");
        check(store.error(big.id + "/2").isEmpty(), "a kept file has no error");
        store.release(big.id);

        // More files than a share may hold: the rest are told by name.
        SharedFiles.Incoming many = store.begin();
        for (int i = 0; i < SharedFiles.MAX_FILES + 2; i++) many.add(bytes("x"), "f" + i + ".txt", "text/plain", 1);
        many.commit();
        List<Map<String, Object>> all = files(store.pending().get(0));
        check(all.size() == SharedFiles.MAX_FILES + 2, "all are told: " + all.size());
        check(all.get(SharedFiles.MAX_FILES - 1).get("error") == null && SharedFiles.TOO_MANY.equals(all.get(SharedFiles.MAX_FILES).get("error")), "the ones past the limit are refused");
        store.release(many.id);

        // Far more than that, and past three digits: every one is told and can be let go, and the
        // share goes with its last. None is left that shows nothing.
        for (int total : new int[] {140, 1005}) {
            SharedFiles.Incoming crowd = store.begin();
            for (int i = 0; i < total; i++) {
                if (i % 2 == 0) crowd.add(bytes("x"), "c" + i + ".txt", "text/plain", 1);
                else crowd.reject("c" + i + ".txt", "text/plain", SharedFiles.UNREADABLE, 1);
            }
            crowd.commit();
            List<Map<String, Object>> crowded = files(store.pending().get(0));
            check(crowded.size() == total, "all " + total + " are told: " + crowded.size());
            for (int i = 0; i < total; i++) {
                Map<String, Object> file = crowded.get(i);
                check((crowd.id + "/" + (i + 1)).equals(file.get("id")) && ("c" + i + ".txt").equals(file.get("name")), "in order, by name: " + file);
                Object expected = i >= SharedFiles.MAX_FILES ? SharedFiles.TOO_MANY : i % 2 == 0 ? null : SharedFiles.UNREADABLE;
                check(expected == null ? file.get("error") == null : expected.equals(file.get("error")), "file " + (i + 1) + " of " + total + ": " + file);
            }
            check(SharedFiles.TOO_MANY.equals(store.error(crowd.id + "/" + total)) && store.data(crowd.id + "/" + total) == null, "the last one is refused, by its id");
            // The first ones let go: the rest still shows, the last ones too.
            for (int i = 0; i < 128; i++) store.release((String) crowded.get(i).get("id"));
            List<Map<String, Object>> rest = files(store.pending().get(0));
            check(rest.size() == total - 128 && (crowd.id + "/129").equals(rest.get(0).get("id")) && SharedFiles.TOO_MANY.equals(rest.get(0).get("error")), "what is past the first 128 still shows: " + rest.size());
            for (Map<String, Object> file : rest) store.release((String) file.get("id"));
            check(store.pending().isEmpty() && !new File(root, "shared/" + crowd.id).exists(), "the share goes with its last file, however many it had");
        }

        // A share without a file or text waits empty, for the app to say so.
        SharedFiles.Incoming empty = store.begin();
        empty.commit();
        check(store.pending().size() == 1 && files(store.pending().get(0)).isEmpty(), "an empty share waits");
        store.release(empty.id);
        check(store.pending().isEmpty(), "and goes when released");

        // A file-only share tells of no text: its answer is as it was before text was kept.
        SharedFiles.Incoming plain = store.begin();
        plain.add(bytes("x"), "x.txt", "text/plain", 1);
        plain.setText(null, "  ");
        plain.commit();
        Map<String, Object> plainShare = store.pending().get(0);
        check(!plainShare.containsKey("text") && !plainShare.containsKey("subject"), "a file-only share has no text or subject: " + plainShare.keySet());
        check(!new File(root, "shared/" + plain.id + "/text").exists() && !new File(root, "shared/" + plain.id + "/subject").exists(), "and nothing is written for them");
        store.release(plain.id);

        // A page that was shared: its address as the text, its title as the subject, no file.
        SharedFiles.Incoming page = store.begin();
        page.setText("https://example.com/page?a=1&b=2", "Example page");
        page.commit();
        check(store.hasPending() && store.pending().size() == 1, "text alone is a share that waits");
        Map<String, Object> pageShare = store.pending().get(0);
        check(files(pageShare).isEmpty(), "with no files");
        check("https://example.com/page?a=1&b=2".equals(pageShare.get("text")), "its text as it came: " + pageShare.get("text"));
        check("Example page".equals(pageShare.get("subject")), "and its subject: " + pageShare.get("subject"));
        store.release(page.id);
        check(store.pending().isEmpty() && !new File(root, "shared/" + page.id).exists(), "released, nothing of the text is left");

        // Text is kept as it came, its own lines and outer spaces too; a subject alone is kept.
        SharedFiles.Incoming words = store.begin();
        words.setText("  first line\n\nsecond line \n", null);
        words.commit();
        check("  first line\n\nsecond line \n".equals(store.pending().get(0).get("text")) && !store.pending().get(0).containsKey("subject"), "text is not trimmed or rewritten");
        store.release(words.id);
        SharedFiles.Incoming titled = store.begin();
        titled.setText("", "Only a title");
        titled.commit();
        check("Only a title".equals(store.pending().get(0).get("subject")) && !store.pending().get(0).containsKey("text"), "a subject alone waits");
        store.release(titled.id);

        // A file with a caption: both, and the caption goes with the last of the files.
        SharedFiles.Incoming captioned = store.begin();
        captioned.add(bytes("img"), "photo.jpg", "image/jpeg", 3);
        captioned.setText("look at this", null);
        captioned.commit();
        Map<String, Object> captionedShare = store.pending().get(0);
        check(files(captionedShare).size() == 1 && "look at this".equals(captionedShare.get("text")), "a file and its caption");
        check(store.data(captioned.id + "/1") != null && store.data(captioned.id + "/text") == null, "the text is no file of the share");
        store.release(captioned.id + "/1");
        check(store.pending().isEmpty() && !new File(root, "shared/" + captioned.id).exists(), "the caption goes with the last file");

        // Text past 64 KiB is cut there, at a whole character: what waits is valid UTF-8 within the bound.
        {
            StringBuilder longText = new StringBuilder("a");
            // Three bytes each, so the bound falls inside one; then four-byte ones (surrogate pairs).
            while (longText.length() < 30_000) longText.append('\u4e2d');
            while (longText.length() < 60_000) longText.append("\ud83d\ude00");
            StringBuilder longSubject = new StringBuilder();
            while (longSubject.length() < 5_000) longSubject.append('\u00e9');
            SharedFiles.Incoming wordy = store.begin();
            wordy.setText(longText.toString(), longSubject.toString());
            wordy.commit();
            check(new File(root, "shared/" + wordy.id + "/text").length() <= SharedFiles.MAX_TEXT_BYTES, "no more than the bound is written");
            String cut64 = (String) store.pending().get(0).get("text");
            byte[] cutBytes = cut64.getBytes(StandardCharsets.UTF_8);
            check(cutBytes.length <= SharedFiles.MAX_TEXT_BYTES && cutBytes.length > SharedFiles.MAX_TEXT_BYTES - 4, "the text is cut at the bound: " + cutBytes.length);
            check(longText.toString().startsWith(cut64) && !cut64.contains("\ufffd"), "at a whole character, as a prefix of what came");
            check(!Character.isHighSurrogate(cut64.charAt(cut64.length() - 1)), "no half of a pair is left");
            String cutSubject = (String) store.pending().get(0).get("subject");
            check(cutSubject.getBytes(StandardCharsets.UTF_8).length == SharedFiles.MAX_SUBJECT_BYTES && longSubject.toString().startsWith(cutSubject), "the subject has its own bound");
            // A text file that grew past the bound by other hands is read within it all the same.
            byte[] huge = new byte[SharedFiles.MAX_TEXT_BYTES * 3];
            java.util.Arrays.fill(huge, (byte) 'z');
            Files.write(new File(root, "shared/" + wordy.id + "/text").toPath(), huge);
            check(((String) store.pending().get(0).get("text")).length() == SharedFiles.MAX_TEXT_BYTES, "reading is bounded too");
            // Bytes that are no text do not break the answer.
            Files.write(new File(root, "shared/" + wordy.id + "/text").toPath(), new byte[] {(byte) 0xff, (byte) 0xfe, (byte) 0x80, 'o', 'k'});
            check(store.pending().size() == 1 && store.pending().get(0).get("text") instanceof String, "garbage is read as some text");
            store.release(wordy.id);
        }
        check(SharedFiles.bounded("h\u00e9llo", 2).length == 1 && SharedFiles.bounded("h\u00e9llo", 3).length == 3 && SharedFiles.bounded(null, 3).length == 0, "the cut never splits a character");
        // Which of a share's texts is taken: the first with more than white space (subject, else title).
        check("Title".equals(SharedFiles.firstText(null, " \n", "Title", "Later")) && SharedFiles.firstText(null, "").isEmpty(), "the first text that says something");

        // What was cut short, or waited too long, is removed.
        SharedFiles.Incoming cut = store.begin();
        cut.add(bytes("half"), "half.txt", "text/plain", 4);
        SharedFiles.Incoming old = store.begin();
        old.add(bytes("old"), "old.txt", "text/plain", 3);
        old.commit();
        now += SharedFiles.STAGING_MS + 1;
        check(store.pending().size() == 1, "the committed one still waits");
        check(!new File(root, "shared/" + cut.id).exists(), "the one cut short is removed");
        now += SharedFiles.KEEP_MS;
        check(store.pending().isEmpty() && !new File(root, "shared/" + old.id).exists(), "one nobody took is removed in the end");

        // A discarded share leaves nothing; stray files in the store are cleared.
        SharedFiles.Incoming dropped = store.begin();
        dropped.add(bytes("x"), "x.txt", "text/plain", 1);
        dropped.discard();
        Files.write(new File(root, "shared/stray.tmp").toPath(), new byte[] {1});
        check(store.pending().isEmpty() && new File(root, "shared").list().length == 0, "nothing is left behind");
    }
}
