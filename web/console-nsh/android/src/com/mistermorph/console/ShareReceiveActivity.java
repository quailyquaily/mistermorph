package com.mistermorph.console;

import android.app.Activity;
import android.content.ClipData;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.OpenableColumns;

import java.io.File;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

/**
 * What another app's Share starts (`ACTION_SEND`, `ACTION_SEND_MULTIPLE`): it copies the shared
 * files into the app's private storage ({@link SharedFiles}) while Android lets this activity read
 * them, then brings the app to the front as its launcher icon would, starting it when Android had
 * ended it. The app takes what waits once it runs (`morph.share.pending`) and decides where it
 * goes; nothing is sent from here. It shows nothing.
 *
 * <p>What comes in is another app's word: only `content:` addresses are read (never a path, which
 * could name this app's own files), through the ContentResolver and under the grant the share
 * came with; names and types are kept as text only; sizes are bounded while copying.
 */
public final class ShareReceiveActivity extends Activity {
    private static final String HANDLED = "handled";

    /** The store of what was shared, in the app's private files (never the cache: Android may clear that). */
    static SharedFiles store(Context context) {
        return new SharedFiles(new File(context.getApplicationContext().getFilesDir(), "shared"), System::currentTimeMillis);
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        Intent intent = getIntent();
        // Made again (a rotation, a restore) with the intent it had: the share was taken the first time.
        boolean handled = state != null && state.getBoolean(HANDLED);
        // Opened from Recents, the intent is the old one again: no share.
        boolean fromHistory = intent != null && (intent.getFlags() & Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) != 0;
        if (handled || fromHistory || intent == null) {
            openApp();
            return;
        }
        final List<Uri> shared = sharedUris(intent);
        final String toldType = intent.getType();
        final SharedFiles.Incoming incoming = store(this).begin();
        if (incoming == null) {
            openApp();
            return;
        }
        final ContentResolver resolver = getContentResolver();
        final Handler main = new Handler(Looper.getMainLooper());
        // Copying waits on the other app's provider: not on the UI thread. The activity stays until
        // it is done, since the grant to read is this activity's.
        new Thread(() -> {
            try {
                for (Uri uri : shared) keep(resolver, incoming, uri, toldType);
                // Without a file (text or a link alone) it is kept empty: the app says it takes files only.
                incoming.commit();
            } catch (RuntimeException failed) {
                incoming.discard();
            }
            main.post(this::openApp);
        }, "morph-share").start();
    }

    @Override
    protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        state.putBoolean(HANDLED, true);
    }

    /** The files a share names, in its order, each once: `EXTRA_STREAM` and the clip's `content:` items. */
    @SuppressWarnings("deprecation")
    private static List<Uri> sharedUris(Intent intent) {
        Set<Uri> found = new LinkedHashSet<>();
        String action = intent.getAction();
        try {
            if (Intent.ACTION_SEND.equals(action)) {
                Object stream = intent.getParcelableExtra(Intent.EXTRA_STREAM);
                if (stream instanceof Uri) found.add((Uri) stream);
            } else if (Intent.ACTION_SEND_MULTIPLE.equals(action)) {
                ArrayList<?> streams = intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM);
                if (streams != null) for (Object stream : streams) if (stream instanceof Uri) found.add((Uri) stream);
            } else {
                return new ArrayList<>();
            }
            ClipData clip = intent.getClipData();
            if (clip != null) {
                for (int i = 0; i < clip.getItemCount(); i++) {
                    Uri uri = clip.getItemAt(i).getUri();
                    // A clip also carries what is no file: a link that was shared as text has its
                    // address here. Only what a provider serves is a file of the share.
                    if (uri != null && ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) found.add(uri);
                }
            }
        } catch (RuntimeException unreadable) {
            // Extras this app cannot unpack: what was read so far.
        }
        return new ArrayList<>(found);
    }

    private static void keep(ContentResolver resolver, SharedFiles.Incoming incoming, Uri uri, String toldType) {
        String name = uri.getLastPathSegment();
        long size = 0;
        // Only what a provider serves: a path could name anything this app itself may read.
        if (!ContentResolver.SCHEME_CONTENT.equals(uri.getScheme())) {
            incoming.reject(name, toldType, SharedFiles.UNREADABLE, 0);
            return;
        }
        String type = null;
        try {
            type = resolver.getType(uri);
            try (Cursor cursor = resolver.query(uri, new String[] {OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE}, null, null, null)) {
                if (cursor != null && cursor.moveToFirst()) {
                    int nameAt = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                    int sizeAt = cursor.getColumnIndex(OpenableColumns.SIZE);
                    if (nameAt >= 0 && !cursor.isNull(nameAt)) name = cursor.getString(nameAt);
                    if (sizeAt >= 0 && !cursor.isNull(sizeAt)) size = cursor.getLong(sizeAt);
                }
            }
        } catch (RuntimeException unknown) {
            // A provider that tells nothing of its file: its bytes may still be read.
        }
        if (type == null || type.isEmpty()) type = toldType;
        // Told to be too large: not copied at all. One that tells no size is bounded while copying.
        if (size > SharedFiles.MAX_FILE_BYTES) {
            incoming.reject(name, type, SharedFiles.TOO_LARGE, size);
            return;
        }
        InputStream in = null;
        try {
            in = resolver.openInputStream(uri);
        } catch (Exception denied) {
            // No grant, or the file is gone.
        }
        incoming.add(in, name, type, size);
    }

    private void openApp() {
        Intent launch = getPackageManager().getLaunchIntentForPackage(getPackageName());
        if (launch != null) {
            launch.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_RESET_TASK_IF_NEEDED);
            try {
                startActivity(launch);
            } catch (RuntimeException e) {
                // Nothing to open: the share waits for the next start.
            }
        }
        finish();
        overridePendingTransition(0, 0);
    }
}
