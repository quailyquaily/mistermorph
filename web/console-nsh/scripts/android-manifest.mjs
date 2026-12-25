// What the phone app adds to the AndroidManifest.xml `nsh package` writes (build-android.sh's aapt2
// shim runs this on the manifest before aapt2 links it):
//
// - cleartext HTTP: the console server is usually plain http:// on the local network, and nsh
//   declares `android:usesCleartextTraffic` only for its development builds;
// - voice input (android/src): the microphone permission (asked at the first recording), the
//   Application that answers `morph.voice.*` (MorphApplication) and the transparent activity that
//   asks for the permission. A microphone is not required to install the app.
// - task notifications (android/src, TaskNotifier): the notification permission (asked only from
//   Settings' notifications row), the job that watches the server while the app is away, the
//   transparent activity that asks for the permission and the one a pressed notification starts,
//   and the network-state permission the job's network constraint needs (Android 14+ refuses to
//   schedule a job with a network constraint without it for apps targeting API 34+).
// - saving files (android/src, FileSaver): the transparent activity that shows the system's picker
//   for a new document (ACTION_CREATE_DOCUMENT, which needs no storage permission), and the
//   `<queries>` entry that lets the app see that picker (Android 11+ hides other apps from
//   `resolveActivity` without one), so the app offers saving only where it can.
// - the QR scanner (pages/login/QrScanner.tsx): the camera permission, asked at the first scan
//   (nsh declares it itself from nsh.json's `webview.media`; added here when it did not). A
//   permission implies its hardware is required, and a camera is not required to install the app:
//   the server's address can be typed.
// - the display name: the launcher and the system's app settings show "Morph" (LABEL), while nsh
//   labels the app with nsh.json's name, which the desktop app and the web Console keep. It is a
//   literal, not a string resource, so no locale's resources can name the app otherwise; a launcher
//   activity, alias or intent filter that labels itself takes it too, other components keep theirs.
//
//   node scripts/android-manifest.mjs AndroidManifest.xml     patches the file in place
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

export const APPLICATION = "com.mistermorph.console.MorphApplication";
export const PERMISSION_ACTIVITY = "com.mistermorph.console.VoicePermissionActivity";
export const NOTIFICATION_PERMISSION_ACTIVITY = "com.mistermorph.console.NotificationPermissionActivity";
export const NOTIFICATION_OPEN_ACTIVITY = "com.mistermorph.console.NotificationOpenActivity";
export const SHARE_ACTIVITY = "com.mistermorph.console.ShareReceiveActivity";
export const NOTIFIER_JOB = "com.mistermorph.console.TaskNotifierJob";
export const SAVE_ACTIVITY = "com.mistermorph.console.SaveDocumentActivity";
const CREATE_DOCUMENT = "android.intent.action.CREATE_DOCUMENT";
export const LABEL = "Morph";
const LABEL_ATTRIBUTE = /(\sandroid:label\s*=\s*)("[^"]*"|'[^']*')/;
const LAUNCHER = "android.intent.category.LAUNCHER";
// The configuration changes nsh's own activity handles, so a rotation does not restart the question.
const CONFIG_CHANGES =
  "orientation|screenSize|screenLayout|smallestScreenSize|keyboard|keyboardHidden|navigation|uiMode|density|fontScale|locale|layoutDirection";

/** The manifest with the phone app's additions; a manifest that has them already comes back unchanged. */
export function patchManifest(xml) {
  let out = String(xml);
  if (!/<application\b/.test(out) || !/<\/application>/.test(out)) {
    throw new Error("the manifest has no <application>: did nsh change the manifest it links?");
  }
  if (!out.includes("usesCleartextTraffic")) {
    out = out.replace(/<application\b/, '<application android:usesCleartextTraffic="true"');
  }
  if (!out.includes("android.permission.RECORD_AUDIO")) {
    out = out.replace(
      /<application\b/,
      '<uses-permission android:name="android.permission.RECORD_AUDIO" />\n    ' +
        '<uses-feature android:name="android.hardware.microphone" android:required="false" />\n    <application',
    );
  }
  if (!out.includes("android.permission.CAMERA")) {
    out = out.replace(/<application\b/, '<uses-permission android:name="android.permission.CAMERA" />\n    <application');
  }
  if (!out.includes("android.hardware.camera")) {
    out = out.replace(/<application\b/, '<uses-feature android:name="android.hardware.camera" android:required="false" />\n    <application');
  }
  if (!out.includes("android.permission.POST_NOTIFICATIONS")) {
    out = out.replace(/<application\b/, '<uses-permission android:name="android.permission.POST_NOTIFICATIONS" />\n    <application');
  }
  if (!out.includes("android.permission.USE_BIOMETRIC")) {
    // A normal permission, granted at install: the system's screen-lock prompt, which a trusted
    // device's key asks for at each login (AndroidDeviceTrust.java).
    out = out.replace(/<application\b/, '<uses-permission android:name="android.permission.USE_BIOMETRIC" />\n    <application');
  }
  if (!out.includes("android.permission.ACCESS_NETWORK_STATE")) {
    // A normal permission, granted at install: nothing asks for it.
    out = out.replace(/<application\b/, '<uses-permission android:name="android.permission.ACCESS_NETWORK_STATE" />\n    <application');
  }
  if (!out.includes(APPLICATION)) {
    if (/<application\b[^>]*\sandroid:name=/.test(out)) {
      throw new Error("the manifest names its own Application: MorphApplication cannot replace it");
    }
    out = out.replace(/<application\b/, `<application android:name="${APPLICATION}"`);
  }
  if (!out.includes(PERMISSION_ACTIVITY)) {
    out = out.replace(
      /<\/application>/,
      `    <activity android:name="${PERMISSION_ACTIVITY}" android:exported="false"\n` +
        `            android:theme="@android:style/Theme.Translucent.NoTitleBar"\n` +
        `            android:excludeFromRecents="true"\n` +
        `            android:configChanges="${CONFIG_CHANGES}" />\n    </application>`,
    );
  }
  if (!out.includes(NOTIFICATION_PERMISSION_ACTIVITY)) {
    out = out.replace(
      /<\/application>/,
      `    <activity android:name="${NOTIFICATION_PERMISSION_ACTIVITY}" android:exported="false"\n` +
        `            android:theme="@android:style/Theme.Translucent.NoTitleBar"\n` +
        `            android:excludeFromRecents="true"\n` +
        `            android:configChanges="${CONFIG_CHANGES}" />\n    </application>`,
    );
  }
  if (!out.includes(NOTIFICATION_OPEN_ACTIVITY)) {
    // Started by a pressed notification only; it brings nsh's activity back and shows nothing.
    out = out.replace(
      /<\/application>/,
      `    <activity android:name="${NOTIFICATION_OPEN_ACTIVITY}" android:exported="false"\n` +
        `            android:theme="@android:style/Theme.NoDisplay"\n` +
        `            android:excludeFromRecents="true" android:noHistory="true"\n` +
        `            android:taskAffinity="" />\n    </application>`,
    );
  }
  if (!out.includes(SHARE_ACTIVITY)) {
    // What other apps' Share starts: exported, so the system's share sheet lists the app for
    // files of any type, one or several, and for text and links (`*/*` takes `text/plain` too).
    // It keeps the files and the text and brings nsh's activity back; it
    // shows nothing, in a task of its own that leaves no entry in Recents.
    const filter = (action) =>
      `        <intent-filter>\n            <action android:name="${action}" />\n` +
      `            <category android:name="android.intent.category.DEFAULT" />\n` +
      `            <data android:mimeType="*/*" />\n        </intent-filter>\n`;
    out = out.replace(
      /<\/application>/,
      `    <activity android:name="${SHARE_ACTIVITY}" android:exported="true"\n` +
        `            android:theme="@android:style/Theme.Translucent.NoTitleBar"\n` +
        `            android:excludeFromRecents="true" android:noHistory="true"\n` +
        `            android:taskAffinity=""\n` +
        `            android:configChanges="${CONFIG_CHANGES}">\n` +
        filter("android.intent.action.SEND") +
        filter("android.intent.action.SEND_MULTIPLE") +
        `    </activity>\n    </application>`,
    );
  }
  if (!out.includes(NOTIFIER_JOB)) {
    out = out.replace(
      /<\/application>/,
      `    <service android:name="${NOTIFIER_JOB}" android:exported="false"\n` +
        `            android:permission="android.permission.BIND_JOB_SERVICE" />\n    </application>`,
    );
  }
  if (!out.includes(CREATE_DOCUMENT)) {
    const intent =
      `<intent>\n            <action android:name="${CREATE_DOCUMENT}" />\n` +
      `            <category android:name="android.intent.category.OPENABLE" />\n` +
      `            <data android:mimeType="*/*" />\n        </intent>`;
    // Into the <queries> nsh declares (0.5 has one for text actions), else a new one.
    out = /<\/queries>/.test(out)
      ? out.replace(/<\/queries>/, `    ${intent}\n    </queries>`)
      : out.replace(/<application\b/, `<queries>\n        ${intent}\n    </queries>\n    <application`);
  }
  if (!out.includes(SAVE_ACTIVITY)) {
    out = out.replace(
      /<\/application>/,
      `    <activity android:name="${SAVE_ACTIVITY}" android:exported="false"\n` +
        `            android:theme="@android:style/Theme.Translucent.NoTitleBar"\n` +
        `            android:excludeFromRecents="true"\n` +
        `            android:configChanges="${CONFIG_CHANGES}" />\n    </application>`,
    );
  }
  // The app's label, as a literal (a string resource or another name gives way to it)...
  out = out.replace(/<application\b[^>]*>/, (tag) => labelled(tag, true));
  // ...and the launcher's, where an activity, alias or launcher intent filter labels itself.
  out = out.replace(/<(activity-alias|activity)\b[^>]*(?<!\/)>[\s\S]*?<\/\1\s*>/g, (component) => {
    if (!component.includes(LAUNCHER)) {
      return component;
    }
    return component
      .replace(/^<[^>]*>/, (tag) => labelled(tag, false))
      .replace(/<intent-filter\b[^>]*(?<!\/)>[\s\S]*?<\/intent-filter\s*>/g, (filter) =>
        filter.includes(LAUNCHER) ? filter.replace(/^<[^>]*>/, (tag) => labelled(tag, false)) : filter,
      );
  });
  return out;
}

/** A start tag labelled LABEL: its own label replaced, or (if `add`) one added after the name. */
function labelled(tag, add) {
  if (LABEL_ATTRIBUTE.test(tag)) {
    return tag.replace(LABEL_ATTRIBUTE, (_, attribute) => `${attribute}"${LABEL}"`);
  }
  return add ? tag.replace(/^<[\w-]+/, (name) => `${name} android:label="${LABEL}"`) : tag;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const file = process.argv[2];
  if (!file) {
    console.error("usage: node scripts/android-manifest.mjs AndroidManifest.xml");
    process.exit(1);
  }
  writeFileSync(file, patchManifest(readFileSync(file, "utf8")));
}
