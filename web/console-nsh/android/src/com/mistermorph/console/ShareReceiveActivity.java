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
 * them, keeps the text that came with them or alone (a link, a caption, a page's title), then brings the app to the front as its launcher icon would, starting it when Android had
 * ended it. The app takes what waits once it runs (`morph.share.pending`) and decides where it
 * goes; nothing is sent from here. It shows nothing.
 *
 * <p>What comes in is another app's word: only `content:` addresses are read (never a path, which
 * could name this app's own files), through the ContentResolver and under the grant the share
 * came with; names and types are kept as text only; sizes are bounded while copying. The share's
 * text is kept as text, bounded: a link in it is never opened, whatever its scheme, and the HTML
 * form of a share (`EXTRA_HTML_TEXT`) is not read at all.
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
        final String text = sharedText(intent);
        final String subject = sharedSubject(intent);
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
                // Text or a link alone is a share too. With neither file nor text it is kept empty:
                // the app says so.
                incoming.setText(text, subject);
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

    /**
     * The share's words: `EXTRA_TEXT` (several, of a share of several things, one to a line), else
     * the first text a clip item has. A clip item's address is not made text of: only what the
     * sharing app wrote as text.
     */
    private static String sharedText(Intent intent) {
        String text = SharedFiles.firstText(extraText(intent, Intent.EXTRA_TEXT));
        if (!text.isEmpty()) return text;
        try {
            ClipData clip = intent.getClipData();
            if (clip != null) {
                for (int i = 0; i < clip.getItemCount(); i++) {
                    CharSequence item = clip.getItemAt(i).getText();
                    if (item != null && !item.toString().trim().isEmpty()) return item.toString();
                }
            }
        } catch (RuntimeException unreadable) {
            // A clip this app cannot unpack: no text.
        }
        return "";
    }

    /** The share's subject (`EXTRA_SUBJECT`), else its title (`EXTRA_TITLE`: a shared page's). */
    private static String sharedSubject(Intent intent) {
        return SharedFiles.firstText(extraText(intent, Intent.EXTRA_SUBJECT), extraText(intent, Intent.EXTRA_TITLE));
    }

    /** A text extra, or null: one text, or the texts of a share of several things joined by lines. */
    private static String extraText(Intent intent, String name) {
        try {
            CharSequence one = intent.getCharSequenceExtra(name);
            if (one != null) return one.toString();
            ArrayList<CharSequence> several = intent.getCharSequenceArrayListExtra(name);
            if (several == null) return null;
            StringBuilder joined = new StringBuilder();
            for (CharSequence each : several) {
                if (each == null) continue;
                if (joined.length() > 0) joined.append('\n');
                joined.append(each);
            }
            return joined.toString();
        } catch (RuntimeException unreadable) {
            // Extras this app cannot unpack, or of another kind: no text.
            return null;
        }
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
