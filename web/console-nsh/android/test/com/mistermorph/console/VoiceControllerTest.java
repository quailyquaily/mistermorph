package com.mistermorph.console;

import com.sun.net.httpserver.HttpServer;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;

/**
 * The phone app's recorder without Android: {@link VoiceController} on a fake platform, the
 * permission outcomes, the microphone's level and the upload against a local HTTP server; it runs
 * the speaker's tests ({@link AudioControllerTest}) as well. Plain Java (no test framework):
 * scripts/android-host.sh test compiles and runs it on the JDK.
 */
public final class VoiceControllerTest {
    private static int passed;
    private static final List<String> failures = new ArrayList<>();

    public static void main(String[] args) throws Exception {
        File dir = Files.createTempDirectory("morph-voice-test").toFile();
        try {
            run("permission outcomes", VoiceControllerTest::permissionOutcomes);
            run("support says whether there is a microphone", () -> support(dir));
            run("granted: records, stops, uploads, deletes", () -> recordAndUpload(dir));
            run("first use asks, then records", () -> firstUseAsks(dir));
            run("denied and blocked say so and record nothing", () -> deniedAndBlocked(dir));
            run("cancel while asking drops a late grant", () -> cancelWhileAsking(dir));
            run("leaving the app ends the recording and tells the app", () -> background(dir));
            run("leaving the app while asking answers cancelled", () -> backgroundWhileAsking(dir));
            run("a recording without audio is no file", () -> emptyRecording(dir));
            run("a busy microphone holds nothing", () -> busyMicrophone(dir));
            run("a recorder error ends it; a stale one is ignored", () -> recorderError(dir));
            run("cancel aborts an upload and deletes the file", () -> cancelUpload(dir));
            run("release and close delete what is left", () -> releaseAndClose(dir));
            run("an upload without a field sends the file as the body", () -> rawUpload(dir));
            run("an HTTP error comes back as the answer", () -> httpError(dir));
            run("a recording started with level tells the microphone's level", () -> levels(dir));
            run("no level once the recording ended, however it ended", () -> levelsEnd(dir));
            run("a start that had to ask keeps its level", () -> levelAfterAsking(dir));
            run("a start says whether the phone cancels its own echo", () -> echoCancelled(dir));
            run("a recording for its level alone is started as one", () -> levelOnly(dir));
            run("read returns base64 bytes once and deletes the recording file", () -> readRecording(dir));
            run("a source is deaf once somebody was heard without it in three recordings, and one that was heard is not", VoiceControllerTest::deafSource);
            AudioControllerTest.all();
        } finally {
            File[] left = dir.listFiles();
            if (left != null) for (File file : left) file.delete();
            dir.delete();
        }
        System.out.println(passed + " passed, " + failures.size() + " failed");
        for (String failure : failures) System.out.println("FAIL " + failure);
        if (!failures.isEmpty()) System.exit(1);
    }

    interface Body {
        void run() throws Exception;
    }

    static void run(String name, Body body) {
        try {
            body.run();
            passed++;
            System.out.println("ok   " + name);
        } catch (Throwable e) {
            failures.add(name + ": " + e);
            System.out.println("FAIL " + name + ": " + e);
        }
    }

    static void check(boolean condition, String what) {
        if (!condition) throw new AssertionError(what);
    }

    static void equal(Object actual, Object expected, String what) {
        if (expected == null ? actual != null : !expected.equals(actual)) {
            throw new AssertionError(what + ": expected <" + expected + "> but was <" + actual + ">");
        }
    }

    /* ---------- fakes ---------- */

    static final class FakeRecording implements VoicePlatform.Recording {
        final File file;
        final VoicePlatform.RecordingErrorListener onError;
        boolean stopped;
        boolean released;
        boolean audio = true;
        boolean echoCancelled = true;
        boolean level;
        boolean levelOnly;
        // What the recorder says next of its loudest sample; -1: it throws.
        int amplitude;

        FakeRecording(File file, VoicePlatform.RecordingErrorListener onError) {
            this.file = file;
            this.onError = onError;
        }

        @Override
        public int maxAmplitude() {
            check(!stopped && !released, "amplitude asked of an ended recording");
            if (amplitude < 0) throw new IllegalStateException("recorder failed");
            return amplitude;
        }

        @Override
        public boolean echoCancelled() {
            return echoCancelled;
        }

        @Override
        public boolean stop() {
            check(!released, "stopped after release");
            stopped = true;
            return audio;
        }

        @Override
        public void release() {
            check(!released, "released twice");
            released = true;
        }
    }

    static final class FakePlatform implements VoicePlatform {
        final File dir;
        boolean microphone = true;
        boolean permission = true;
        boolean busy;
        boolean writeAudio = true;
        boolean echoCancelled = true;
        final List<PermissionCallback> asked = new ArrayList<>();
        final List<FakeRecording> recordings = new ArrayList<>();
        final List<String> events = new ArrayList<>();
        final List<Thread> background = new ArrayList<>();
        // The repeating tasks asked for, each with its period; a cancelled one is taken out.
        final List<Runnable> ticking = new ArrayList<>();
        final List<Long> periods = new ArrayList<>();
        // Every task ever asked for, cancelled or not: a tick already on its way.
        final List<Runnable> everTicking = new ArrayList<>();

        FakePlatform(File dir) {
            this.dir = dir;
        }

        @Override
        public boolean hasMicrophone() {
            return microphone;
        }

        @Override
        public boolean hasPermission() {
            return permission;
        }

        @Override
        public void requestPermission(PermissionCallback callback) {
            asked.add(callback);
        }

        @Override
        public File createRecordingFile() throws IOException {
            return File.createTempFile("voice-", ".m4a", dir);
        }

        @Override
        public Recording startRecording(File file, boolean level, boolean levelOnly, RecordingErrorListener onError) throws Exception {
            if (busy) throw new IllegalStateException("start failed");
            if (writeAudio) {
                try (OutputStream out = new FileOutputStream(file)) {
                    out.write("fake aac audio".getBytes(StandardCharsets.UTF_8));
                }
            }
            FakeRecording recording = new FakeRecording(file, onError);
            recording.echoCancelled = level && echoCancelled;
            recording.level = level;
            recording.levelOnly = levelOnly;
            recordings.add(recording);
            return recording;
        }

        @Override
        public void send(String name, Map<String, Object> data) {
            events.add(name + " " + data);
        }

        @Override
        public void runInBackground(Runnable task) {
            Thread thread = new Thread(task);
            background.add(thread);
            thread.start();
        }

        @Override
        public Repeating every(long millis, Runnable task) {
            ticking.add(task);
            everTicking.add(task);
            periods.add(millis);
            return () -> ticking.remove(task);
        }

        /** The time of one period passes. */
        void tick() {
            for (Runnable task : new ArrayList<>(ticking)) task.run();
        }

        FakeRecording last() {
            return recordings.get(recordings.size() - 1);
        }

        void join() throws InterruptedException {
            for (Thread thread : background) thread.join(10_000);
        }

        int files() {
            String[] names = dir.list();
            return names == null ? 0 : names.length;
        }
    }

    static final class Answer implements VoiceController.Reply {
        final CountDownLatch done = new CountDownLatch(1);
        volatile Object value;
        volatile String error;
        volatile int answers;

        @Override
        public void resolve(Object value) {
            this.value = value;
            answers++;
            done.countDown();
        }

        @Override
        public void reject(String message) {
            this.error = message;
            answers++;
            done.countDown();
        }

        Answer await() throws InterruptedException {
            check(done.await(10, TimeUnit.SECONDS), "no answer");
            return this;
        }

        @SuppressWarnings("unchecked")
        Map<String, Object> map() {
            return (Map<String, Object>) value;
        }
    }

    /** A local server: each request's headers and body, answered with {@code status} and {@code body}. */
    static final class Server implements AutoCloseable {
        final HttpServer http;
        final List<Map<String, String>> headers = new ArrayList<>();
        final List<String> bodies = new ArrayList<>();
        volatile int status = 200;
        volatile String body = "{\"text\":\"book a table\"}";
        volatile CountDownLatch hold;
        final CountDownLatch received = new CountDownLatch(1);

        Server() throws IOException {
            http = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
            http.createContext("/", exchange -> {
                Map<String, String> seen = new LinkedHashMap<>();
                exchange.getRequestHeaders().forEach((key, values) -> seen.put(key.toLowerCase(), String.join(",", values)));
                seen.put(":method", exchange.getRequestMethod());
                headers.add(seen);
                bodies.add(new String(readAll(exchange.getRequestBody()), StandardCharsets.ISO_8859_1));
                received.countDown();
                CountDownLatch wait = hold;
                if (wait != null) {
                    try {
                        wait.await(10, TimeUnit.SECONDS);
                    } catch (InterruptedException ignored) {
                        Thread.currentThread().interrupt();
                    }
                }
                byte[] answer = body.getBytes(StandardCharsets.UTF_8);
                exchange.sendResponseHeaders(status, answer.length);
                try (OutputStream out = exchange.getResponseBody()) {
                    out.write(answer);
                }
            });
            http.start();
        }

        String url() {
            return "http://127.0.0.1:" + http.getAddress().getPort() + "/api/proxy?endpoint=ep&uri=%2Fvoice%2Ftranscribe";
        }

        @Override
        public void close() {
            CountDownLatch wait = hold;
            if (wait != null) wait.countDown();
            http.stop(0);
        }
    }

    static byte[] readAll(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buffer = new byte[4096];
        int read;
        while ((read = in.read(buffer)) > 0) out.write(buffer, 0, read);
        return out.toByteArray();
    }

    static Map<String, Object> uploadArgs(String id, String url, String field) {
        Map<String, Object> args = new LinkedHashMap<>();
        args.put("id", id);
        args.put("url", url);
        args.put("method", "POST");
        Map<String, Object> headers = new LinkedHashMap<>();
        headers.put("Authorization", "Bearer token-1");
        args.put("headers", headers);
        if (field != null) {
            args.put("field", field);
            Map<String, Object> fields = new LinkedHashMap<>();
            fields.put("language", "en");
            args.put("fields", fields);
        }
        return args;
    }

    /** Starts (granted) and stops a recording: its file's id. */
    static String recorded(VoiceController voice) throws Exception {
        Answer started = new Answer();
        voice.start(false, started);
        equal(started.await().map().get("ok"), true, "started");
        Answer stopped = new Answer();
        voice.stop(stopped);
        return String.valueOf(stopped.await().map().get("id"));
    }

    /* ---------- tests ---------- */

    static void permissionOutcomes() {
        VoicePermission.Outcome granted = VoicePermission.Outcome.GRANTED;
        VoicePermission.Outcome denied = VoicePermission.Outcome.DENIED;
        VoicePermission.Outcome blocked = VoicePermission.Outcome.BLOCKED;
        equal(VoicePermission.decide(true, false, false, false), granted, "granted");
        equal(VoicePermission.decide(true, true, false, true), granted, "granted after a refusal");
        // First refusal: the system asks again next time.
        equal(VoicePermission.decide(false, false, true, false), denied, "first refusal");
        // The first request dismissed (Android 11+ keeps no rationale): asked again next time.
        equal(VoicePermission.decide(false, false, false, false), denied, "first request dismissed");
        // Refused again after a rationale, or "Don't ask again": blocked.
        equal(VoicePermission.decide(false, true, false, true), blocked, "second refusal");
        equal(VoicePermission.decide(false, true, false, false), blocked, "don't ask again");
        // Asked before, and the system answered at once without a rationale: blocked earlier.
        equal(VoicePermission.decide(false, false, false, true), blocked, "blocked earlier");
        equal(VoicePermission.decide(false, true, true, true), denied, "refused again, still asking");
    }

    static void support(File dir) {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        equal(voice.support(), "", "with a microphone");
        platform.microphone = false;
        equal(voice.support(), "no_mic", "without one");
        Answer started = new Answer();
        voice.start(false, started);
        equal(started.map().get("error"), "no_mic", "start without a microphone");
        equal(platform.recordings.size(), 0, "no recorder");
    }

    static void recordAndUpload(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        Answer started = new Answer();
        voice.start(false, started);
        equal(started.map().get("ok"), true, "started");
        equal(platform.asked.size(), 0, "no question when allowed");
        FakeRecording recording = platform.last();
        check(recording.file.exists(), "recording into a file");
        Answer second = new Answer();
        voice.start(false, second);
        equal(second.map().get("error"), "busy", "one recording at a time");

        Answer stopped = new Answer();
        voice.stop(stopped);
        Map<String, Object> file = stopped.map();
        check(recording.stopped && recording.released, "microphone released");
        equal(file.get("name"), "voice.m4a", "name");
        equal(file.get("type"), "audio/mp4", "type");
        equal(file.get("size"), recording.file.length(), "size");

        try (Server server = new Server()) {
            Answer uploaded = new Answer();
            voice.upload(uploadArgs(String.valueOf(file.get("id")), server.url(), "audio"), uploaded);
            uploaded.await();
            check(uploaded.error == null, "upload failed: " + uploaded.error);
            Map<String, Object> result = uploaded.map();
            equal(result.get("ok"), true, "ok");
            equal(result.get("status"), 200, "status");
            equal(result.get("body"), "{\"text\":\"book a table\"}", "body");
            Map<String, String> headers = server.headers.get(0);
            equal(headers.get(":method"), "POST", "method");
            equal(headers.get("authorization"), "Bearer token-1", "auth header");
            check(headers.get("content-type").startsWith("multipart/form-data; boundary="), "multipart: " + headers.get("content-type"));
            String body = server.bodies.get(0);
            check(body.contains("Content-Disposition: form-data; name=\"language\"\r\n\r\nen\r\n"), "extra field: " + body);
            check(body.contains("Content-Disposition: form-data; name=\"audio\"; filename=\"voice.m4a\"\r\nContent-Type: audio/mp4\r\n\r\nfake aac audio\r\n--"), "file part: " + body);
            check(body.endsWith("--\r\n"), "closing boundary");
        }
        platform.join();
        check(!recording.file.exists(), "file deleted once sent");
        check(voice.idle(), "nothing held");
        equal(platform.events.size(), 0, "no events");
    }

    static void firstUseAsks(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        platform.permission = false;
        VoiceController voice = new VoiceController(platform);
        Answer started = new Answer();
        voice.start(false, started);
        equal(platform.asked.size(), 1, "asked");
        equal(started.answers, 0, "waits for the answer");
        equal(platform.recordings.size(), 0, "no recording before the answer");
        platform.permission = true;
        platform.asked.get(0).done(VoicePermission.Outcome.GRANTED);
        equal(started.map().get("ok"), true, "records once allowed");
        equal(platform.recordings.size(), 1, "recording");
        voice.cancel();
        check(platform.last().released && !platform.last().file.exists(), "cancel releases and deletes");
        check(voice.idle(), "nothing held");
    }

    static void deniedAndBlocked(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        platform.permission = false;
        VoiceController voice = new VoiceController(platform);
        Answer denied = new Answer();
        voice.start(false, denied);
        platform.asked.get(0).done(VoicePermission.Outcome.DENIED);
        equal(denied.map().get("ok"), false, "denied");
        equal(denied.map().get("error"), "permission-denied", "denied error");
        // Retry: asks again.
        Answer blocked = new Answer();
        voice.start(false, blocked);
        equal(platform.asked.size(), 2, "asked again on retry");
        platform.asked.get(1).done(VoicePermission.Outcome.BLOCKED);
        equal(blocked.map().get("error"), "permission-blocked", "blocked error");
        equal(platform.recordings.size(), 0, "never recorded");
        equal(platform.files(), 0, "no files");
        check(voice.idle(), "nothing held");
    }

    static void cancelWhileAsking(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        platform.permission = false;
        VoiceController voice = new VoiceController(platform);
        Answer started = new Answer();
        voice.start(false, started);
        voice.cancel();
        equal(started.map().get("error"), "cancelled", "answered cancelled");
        platform.permission = true;
        platform.asked.get(0).done(VoicePermission.Outcome.GRANTED);
        equal(started.answers, 1, "answered once");
        equal(platform.recordings.size(), 0, "the late grant records nothing");
        check(voice.idle(), "nothing held");
        equal(platform.events.size(), 0, "cancel by the app tells it nothing");
    }

    static void background(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        Answer started = new Answer();
        voice.start(false, started);
        FakeRecording recording = platform.last();
        voice.background();
        check(recording.stopped && recording.released, "microphone released");
        check(!recording.file.exists(), "file deleted");
        equal(platform.events, List.of("morph.voice.ended {reason=background}"), "the app is told");
        Answer stopped = new Answer();
        voice.stop(stopped);
        equal(stopped.value, null, "nothing to stop");
        // No recording while in the background.
        Answer away = new Answer();
        voice.start(false, away);
        equal(away.map().get("error"), "cancelled", "start in the background");
        equal(platform.recordings.size(), 1, "no new recording");
        // Leaving again with nothing under way says nothing.
        voice.background();
        equal(platform.events.size(), 1, "one event");
        voice.foreground();
        Answer back = new Answer();
        voice.start(false, back);
        equal(back.map().get("ok"), true, "records again in front");
        voice.cancel();
    }

    static void backgroundWhileAsking(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        platform.permission = false;
        VoiceController voice = new VoiceController(platform);
        Answer started = new Answer();
        voice.start(false, started);
        voice.background();
        equal(started.map().get("error"), "cancelled", "answered cancelled");
        platform.permission = true;
        platform.asked.get(0).done(VoicePermission.Outcome.GRANTED);
        equal(platform.recordings.size(), 0, "a grant after leaving records nothing");
        check(voice.idle(), "nothing held");
    }

    static void emptyRecording(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        platform.writeAudio = false;
        VoiceController voice = new VoiceController(platform);
        voice.start(false, new Answer());
        FakeRecording recording = platform.last();
        recording.audio = false;
        Answer stopped = new Answer();
        voice.stop(stopped);
        equal(stopped.value, null, "no file");
        check(recording.released, "released");
        check(!recording.file.exists(), "deleted");
        check(voice.idle(), "nothing held");
    }

    static void busyMicrophone(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        platform.busy = true;
        VoiceController voice = new VoiceController(platform);
        Answer started = new Answer();
        voice.start(false, started);
        equal(started.map().get("error"), "busy", "busy");
        equal(started.map().get("message"), "start failed", "message");
        equal(platform.files(), 0, "the empty file is gone");
        check(voice.idle(), "nothing held");
    }

    static void recorderError(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        voice.start(false, new Answer());
        FakeRecording first = platform.last();
        first.onError.failed("recorder died");
        check(first.released && !first.file.exists(), "released and deleted");
        equal(platform.events, List.of("morph.voice.ended {reason=error, message=recorder died}"), "the app is told");
        // An error of an older recording does not end the next one.
        voice.start(false, new Answer());
        FakeRecording second = platform.last();
        first.onError.failed("late");
        check(!second.released && second.file.exists(), "the new recording goes on");
        equal(platform.events.size(), 1, "no second event");
        voice.cancel();
    }

    static void cancelUpload(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        String id = recorded(voice);
        try (Server server = new Server()) {
            server.hold = new CountDownLatch(1);
            Answer uploaded = new Answer();
            voice.upload(uploadArgs(id, server.url(), "audio"), uploaded);
            check(server.received.await(10, TimeUnit.SECONDS), "request sent");
            voice.cancel();
            uploaded.await();
            equal(uploaded.error, "The recording was discarded.", "rejected");
            platform.join();
        }
        equal(platform.files(), 0, "file deleted");
        check(voice.idle(), "nothing held");
    }

    static void releaseAndClose(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        String id = recorded(voice);
        equal(platform.files(), 1, "kept until sent");
        voice.release(id);
        equal(platform.files(), 0, "released");
        Answer gone = new Answer();
        voice.upload(uploadArgs(id, "http://127.0.0.1:1/", "audio"), gone);
        equal(gone.error, "The recording is no longer available.", "a released file cannot be sent");

        recorded(voice);
        voice.start(false, new Answer());
        FakeRecording open = platform.last();
        voice.close();
        check(open.released, "microphone released");
        equal(platform.files(), 0, "everything deleted");
        Answer after = new Answer();
        voice.start(false, after);
        equal(after.map().get("error"), "cancelled", "nothing starts after close");
        check(voice.idle(), "nothing held");
    }

    static void rawUpload(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        String id = recorded(voice);
        try (Server server = new Server()) {
            Answer uploaded = new Answer();
            voice.upload(uploadArgs(id, server.url(), null), uploaded);
            uploaded.await();
            equal(server.bodies.get(0), "fake aac audio", "the file is the body");
            equal(server.headers.get(0).get("content-type"), "audio/mp4", "its type");
        }
        platform.join();
        equal(platform.files(), 0, "deleted");
    }

    static void httpError(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        String id = recorded(voice);
        AtomicReference<Answer> answer = new AtomicReference<>(new Answer());
        try (Server server = new Server()) {
            server.status = 502;
            server.body = "transcription failed: upstream";
            voice.upload(uploadArgs(id, server.url(), "audio"), answer.get());
            answer.get().await();
        }
        Map<String, Object> result = answer.get().map();
        equal(result.get("ok"), false, "not ok");
        equal(result.get("status"), 502, "status");
        equal(result.get("body"), "transcription failed: upstream", "body");
        platform.join();
        equal(platform.files(), 0, "deleted after a failed upload too");
    }

    static void levels(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        // Without `level` nothing is measured.
        voice.start(false, new Answer());
        equal(platform.ticking.size(), 0, "no meter unless asked for");
        voice.cancel();

        Answer started = new Answer();
        voice.start(true, started);
        equal(started.map().get("ok"), true, "started");
        equal(platform.periods, List.of(100L), "ten times a second");
        equal(platform.events.size(), 0, "nothing before the first tenth of a second");
        FakeRecording recording = platform.last();
        recording.amplitude = 0;
        platform.tick();
        recording.amplitude = 16384;
        platform.tick();
        recording.amplitude = 32767;
        platform.tick();
        // Past full scale (-32768 as a sample) is still 1.
        recording.amplitude = 32768;
        platform.tick();
        equal(
            platform.events,
            List.of("morph.voice.level {level=0.0}", "morph.voice.level {level=" + (16384 / 32767.0) + "}", "morph.voice.level {level=1.0}", "morph.voice.level {level=1.0}"),
            "the loudest sample as a fraction of full scale"
        );
        // A recorder that cannot say tells nothing; the recording goes on.
        recording.amplitude = -1;
        platform.tick();
        equal(platform.events.size(), 4, "no event from a failing recorder");
        check(!recording.released, "still recording");
        voice.cancel();
    }

    static void levelsEnd(File dir) throws Exception {
        // stop, cancel, leaving the app, the activity going, a recorder error: each ends the meter,
        // and a tick already on its way says nothing.
        String[] ways = {"stop", "cancel", "background", "close", "error"};
        for (String way : ways) {
            FakePlatform platform = new FakePlatform(dir);
            VoiceController voice = new VoiceController(platform);
            voice.start(true, new Answer());
            FakeRecording recording = platform.last();
            recording.amplitude = 1000;
            platform.tick();
            equal(platform.events.size(), 1, way + ": a level while recording");
            platform.events.clear();
            switch (way) {
                case "stop":
                    voice.stop(new Answer());
                    break;
                case "cancel":
                    voice.cancel();
                    break;
                case "background":
                    voice.background();
                    break;
                case "close":
                    voice.close();
                    break;
                default:
                    recording.onError.failed("recorder died");
            }
            equal(platform.ticking.size(), 0, way + ": the meter is cancelled");
            platform.events.clear();
            for (Runnable late : platform.everTicking) late.run();
            equal(platform.events.size(), 0, way + ": a late tick says nothing");
            voice.release("voice-1");
            check(voice.idle(), way + ": nothing held");
        }
        // The next recording's meter is its own: the old one's tick does not speak for it.
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        voice.start(true, new Answer());
        voice.cancel();
        voice.start(false, new Answer());
        platform.last().amplitude = 5000;
        for (Runnable late : platform.everTicking) late.run();
        equal(platform.events.size(), 0, "an older meter says nothing of a newer recording");
        voice.cancel();
    }

    static void levelAfterAsking(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        platform.permission = false;
        VoiceController voice = new VoiceController(platform);
        voice.start(true, new Answer());
        equal(platform.ticking.size(), 0, "no meter while the system asks");
        platform.permission = true;
        platform.asked.get(0).done(VoicePermission.Outcome.GRANTED);
        equal(platform.ticking.size(), 1, "measured once it records");
        platform.last().amplitude = 32767;
        platform.tick();
        equal(platform.events, List.of("morph.voice.level {level=1.0}"), "level");
        voice.cancel();
        // A busy microphone starts no meter.
        platform.busy = true;
        voice.start(true, new Answer());
        equal(platform.ticking.size(), 0, "no meter without a recording");
        check(voice.idle(), "nothing held");
    }

    static void echoCancelled(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        for (boolean cancelled : new boolean[] {true, false}) {
            platform.echoCancelled = cancelled;
            Answer started = new Answer();
            voice.start(true, started);
            equal(started.map(), Map.of("ok", true, "echoCancelled", cancelled), "started");
            equal(platform.last().level, true, "with level");
            voice.cancel();
        }
        // Dictation starts without `level`: it records from the plain microphone without echo cancellation.
        platform.echoCancelled = true;
        Answer dictation = new Answer();
        voice.start(false, dictation);
        equal(dictation.map(), Map.of("ok", true, "echoCancelled", false), "dictation uses the plain microphone");
        equal(platform.last().level, false, "without level");
        voice.cancel();
        platform.busy = true;
        Answer refused = new Answer();
        voice.start(true, refused);
        equal(refused.map().containsKey("echoCancelled"), false, "nothing records");
    }

    static void levelOnly(File dir) {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        voice.start(true, new Answer());
        equal(platform.last().levelOnly, false, "a recording that is kept");
        voice.cancel();
        voice.start(true, true, new Answer());
        equal(platform.last().levelOnly, true, "one for its level alone");
        voice.cancel();
        // Asked for first: it is still that one.
        platform.permission = false;
        voice.start(true, true, new Answer());
        platform.asked.get(0).done(VoicePermission.Outcome.GRANTED);
        equal(platform.last().levelOnly, true, "after asking");
        equal(platform.ticking.size(), 1, "it tells its level");
        voice.cancel();
        check(voice.idle(), "nothing held");
    }

    static void readRecording(File dir) throws Exception {
        FakePlatform platform = new FakePlatform(dir);
        VoiceController voice = new VoiceController(platform);
        voice.start(false, new Answer());
        Answer stopped = new Answer();
        voice.stop(stopped);
        String id = String.valueOf(stopped.map().get("id"));
        Answer readOut = new Answer();
        voice.read(id, readOut);
        platform.runBackground();
        Map<String, Object> payload = readOut.map();
        equal(payload.get("name"), VoiceController.FILE_NAME, "recording file name");
        equal(payload.get("type"), VoiceController.FILE_TYPE, "recording file type");
        byte[] decoded = java.util.Base64.getDecoder().decode(String.valueOf(payload.get("base64")));
        check(decoded.length > 0, "decoded recording bytes non-empty");
        check(voice.idle(), "recording deleted after read");
        Answer second = new Answer();
        voice.read(id, second);
        equal(second.error, "The recording is no longer available.", "cannot read twice");
    }

    /** {@code times} readings of nothing; after how many of them the recording is to go on from the plain one, 0 for never. */
    private static int zeros(DeafSource source, boolean plain, int times) {
        for (int i = 1; i <= times; i++) {
            if (source.reads(plain, 0)) return i;
        }
        return 0;
    }

    /** A recording in which the better source says nothing, and the plain one then reads {@code amplitudes}. */
    private static void silentFirst(DeafSource deaf, int... amplitudes) {
        deaf.begins(false);
        equal(zeros(deaf, false, 100), 30, "after three seconds the plain one");
        for (int amplitude : amplitudes) equal(deaf.reads(true, amplitude), false, "there is nothing plainer");
    }

    static void deafSource() {
        // Nothing at all from it, and then somebody from the plain one: deaf once that happened in
        // three recordings, however long they spoke in each.
        DeafSource deaf = new DeafSource();
        for (int recording = 1; recording <= 3; recording++) {
            equal(deaf.plainOnly(), false, "it is tried again, recording " + recording);
            silentFirst(deaf, 40, 9000, 12_000, 9000);
        }
        equal(deaf.plainOnly(), true, "the plain one from then on");

        // Somebody who is slow to begin, twice: heard from it the next time, it never gives way again.
        DeafSource slow = new DeafSource();
        silentFirst(slow, 9000);
        silentFirst(slow, 9000);
        slow.begins(false);
        equal(zeros(slow, false, 20), 0, "not yet");
        slow.reads(false, 1);
        equal(zeros(slow, false, 600), 0, "silence");
        for (int recording = 0; recording < 5; recording++) {
            slow.begins(false);
            equal(zeros(slow, false, 600), 0, "silence in the recordings after it");
        }
        equal(slow.plainOnly(), false, "it stays");

        // The plain one hears the room alone, or nothing (the microphone is muted): that proves nothing.
        DeafSource quiet = new DeafSource();
        for (int recording = 0; recording < 10; recording++) silentFirst(quiet, 0, 40, 300, 0);
        equal(quiet.plainOnly(), false, "nobody spoke");

        // While the agent thinks and speaks, silence is what there is to hear.
        DeafSource overhears = new DeafSource();
        for (int recording = 0; recording < 10; recording++) {
            overhears.begins(true);
            equal(zeros(overhears, false, 300), 0, "no source is judged by it");
        }
        equal(overhears.plainOnly(), false, "nor by many");
        // Heard there, it is heard.
        overhears.reads(false, 9000);
        overhears.begins(false);
        equal(zeros(overhears, false, 300), 0, "silence");

        // The phone took no other source than the plain one: nothing gave way.
        DeafSource plain = new DeafSource();
        for (int recording = 0; recording < 5; recording++) {
            plain.begins(false);
            plain.reads(true, 9000);
        }
        equal(plain.plainOnly(), false, "the phone is asked for the better one again");
    }
}
