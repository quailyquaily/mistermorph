package com.mistermorph.console;

import android.Manifest;
import android.app.Activity;
import android.content.pm.PackageManager;
import android.media.MediaRecorder;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import com.longbridge.nsh.NshView;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.util.Map;
import java.util.concurrent.ExecutorService;

/** Android's microphone for {@link VoiceController}: MediaRecorder writing AAC (MPEG-4) into the cache. */
final class AndroidVoicePlatform implements VoicePlatform {
    // Speech: one channel is enough, and 64 kbit/s AAC keeps five minutes under 3 MB.
    private static final int SAMPLE_RATE = 44_100;
    private static final int BIT_RATE = 64_000;
    // Where the sound comes from, the first the phone takes. A voice conversation listens for the
    // person while the agent speaks, so what leaks into the microphone is the phone's own speaker:
    // VOICE_COMMUNICATION carries the phone's built-in echo cancellation, which takes just that out.
    // It also suppresses noise and evens the level out, so the conversation's thresholds
    // (voiceConversation.ts: LOUD_LEAST, LOUD_MOST, LOUD_OVER_ROOM, CUT_IN_OVER_ECHO, ECHO_MOST) have
    // to be tuned again on real phones. The other two have none, and the conversation is told so.
    // Where a source's getMaxAmplitude() stays 0, the recording goes on from MIC (DeafSource).
    private static final int[] AUDIO_SOURCES = {
        MediaRecorder.AudioSource.VOICE_COMMUNICATION,
        MediaRecorder.AudioSource.VOICE_RECOGNITION,
        MediaRecorder.AudioSource.MIC,
    };
    private static final int[] PLAIN_SOURCE = {MediaRecorder.AudioSource.MIC};

    private final Activity activity;
    private final NshView view;
    private final ExecutorService executor;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final DeafSource deaf = new DeafSource();

    AndroidVoicePlatform(Activity activity, NshView view, ExecutorService executor) {
        this.activity = activity;
        this.view = view;
        this.executor = executor;
    }

    /** Where recordings are kept until they are sent or thrown away. */
    static File directory(android.content.Context context) {
        return new File(context.getCacheDir(), "voice");
    }

    /** Deletes recordings a killed process left behind. */
    static void clearLeftovers(android.content.Context context) {
        File[] leftovers = directory(context).listFiles();
        if (leftovers == null) return;
        for (File file : leftovers) {
            if (!file.delete()) file.deleteOnExit();
        }
    }

    @Override
    public boolean hasMicrophone() {
        return activity.getPackageManager().hasSystemFeature(PackageManager.FEATURE_MICROPHONE);
    }

    @Override
    public boolean hasPermission() {
        return activity.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED;
    }

    @Override
    public void requestPermission(PermissionCallback callback) {
        VoicePermissionActivity.request(activity, callback);
    }

    @Override
    public File createRecordingFile() throws IOException {
        File dir = directory(activity);
        if (!dir.isDirectory() && !dir.mkdirs()) throw new IOException("cannot create " + dir);
        return File.createTempFile("voice-", ".m4a", dir);
    }

    @Override
    public Recording startRecording(File file, boolean level, boolean levelOnly, RecordingErrorListener onError) throws Exception {
        return new MicrophoneRecording(file, level, levelOnly, onError);
    }

    /** A recording on a MediaRecorder, or on a second one where the first one's source was deaf. */
    private final class MicrophoneRecording implements Recording {
        private final File file;
        private final boolean level;
        private final RecordingErrorListener onError;
        // Null once it is released.
        private MediaRecorder recorder;
        // The one of AUDIO_SOURCES it records from.
        private int source;

        MicrophoneRecording(File file, boolean level, boolean levelOnly, RecordingErrorListener onError) throws Exception {
            this.file = file;
            this.level = level;
            this.onError = onError;
            // Dictation starts without `level`: no meter polls getMaxAmplitude(), so DeafSource could
            // never fall back, and nothing plays from our speaker anyway.
            open(level && !deaf.plainOnly() ? AUDIO_SOURCES : PLAIN_SOURCE);
            if (level) deaf.begins(levelOnly);
        }

        /** Records into the file from the first of {@code sources} that the phone takes. */
        private void open(int[] sources) throws Exception {
            MediaRecorder opened = Build.VERSION.SDK_INT >= 31 ? new MediaRecorder(activity) : new MediaRecorder();
            try {
                source = takeSource(opened, sources);
                opened.setOutputFormat(MediaRecorder.OutputFormat.MPEG_4);
                opened.setAudioEncoder(MediaRecorder.AudioEncoder.AAC);
                opened.setAudioChannels(1);
                opened.setAudioSamplingRate(SAMPLE_RATE);
                opened.setAudioEncodingBitRate(BIT_RATE);
                opened.setOutputFile(file.getPath());
                opened.setOnErrorListener((mr, what, extra) -> onError.failed("The recorder stopped (" + what + ", " + extra + ")."));
                opened.prepare();
                opened.start();
            } catch (Exception e) {
                opened.release();
                throw e;
            }
            recorder = opened;
        }

        private int takeSource(MediaRecorder opened, int[] sources) {
            for (int i = 0; ; i++) {
                try {
                    opened.setAudioSource(sources[i]);
                    return sources[i];
                } catch (RuntimeException e) {
                    // This phone does not have it. The last one, MIC, is the recording's own failure.
                    if (i == sources.length - 1) throw e;
                    // A refused source leaves the recorder in its error state, where it takes no other.
                    opened.reset();
                }
            }
        }

        @Override
        public int maxAmplitude() {
            int amplitude = recorder.getMaxAmplitude();
            if (level && deaf.reads(source == MediaRecorder.AudioSource.MIC, amplitude)) goOnFromPlainSource();
            return amplitude;
        }

        /** The recording begins anew in its file: there is nothing in it yet that was heard. */
        private void goOnFromPlainSource() {
            recorder.release();
            recorder = null;
            try {
                // Emptied here: a recorder only opens the file it is given.
                new FileOutputStream(file).close();
                open(PLAIN_SOURCE);
            } catch (Exception e) {
                // Ends the recording; the level is not told any more.
                onError.failed("The microphone could not be opened again (" + e.getMessage() + ").");
                throw new IllegalStateException(e);
            }
        }

        @Override
        public boolean echoCancelled() {
            return source == MediaRecorder.AudioSource.VOICE_COMMUNICATION;
        }

        @Override
        public boolean stop() {
            if (recorder == null) return false;
            try {
                recorder.stop();
                return true;
            } catch (RuntimeException e) {
                // Stopped before any audio was written: MediaRecorder deletes nothing, it throws.
                return false;
            }
        }

        @Override
        public void release() {
            if (recorder == null) return;
            recorder.release();
            recorder = null;
        }
    }

    @Override
    public void send(String name, Map<String, Object> data) {
        view.send(name, data);
    }

    @Override
    public void runInBackground(Runnable task) {
        executor.execute(task);
    }

    @Override
    public Repeating every(long millis, Runnable task) {
        // Posted and cancelled on the UI thread, where the ticks run.
        final boolean[] cancelled = {false};
        Runnable tick = new Runnable() {
            @Override
            public void run() {
                if (cancelled[0]) return;
                task.run();
                // The task may have cancelled it.
                if (!cancelled[0]) ui.postDelayed(this, millis);
            }
        };
        ui.postDelayed(tick, millis);
        return () -> {
            cancelled[0] = true;
            ui.removeCallbacks(tick);
        };
    }
}
