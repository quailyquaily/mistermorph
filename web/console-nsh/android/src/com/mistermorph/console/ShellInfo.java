package com.mistermorph.console;

import java.util.HashMap;
import java.util.Map;

/**
 * The installed app's own version, the answer to the console's `morph.shell.info` host call
 * (lib/mobileHost.ts): Android's version name and version code of this package, which
 * scripts/build-android.sh sets from VERSION (0.3.80 is version code 3080). The console shows it as
 * the shell's version, apart from the connected server's.
 *
 * <p>And its distribution channel: `store` is "play" for the dedicated Google Play build
 * ({@link BuildDistribution#STORE}, `scripts/build-android.sh --store play` / `--format aab`)—or
 * if Google Play itself installed the package—so the Play build unconditionally disables in-app APK
 * update checks and downloads (docs/release/android_release.md, Part 1), while the standalone APK build
 * keeps them.
 */
final class ShellInfo {
    private ShellInfo() {}

    /** The package of Google Play's store app, which Android names as the installer of what it installs. */
    static final String PLAY_INSTALLER = "com.android.vending";

    /** {@link #describe(String, long, String, String)} with no build-time store and unknown installer. */
    static Map<String, Object> describe(String versionName, long versionCode) {
        return describe(versionName, versionCode, "", null);
    }

    /** {@link #describe(String, long, String, String)} for a standalone build with a runtime `installer`. */
    static Map<String, Object> describe(String versionName, long versionCode, String installer) {
        return describe(versionName, versionCode, "", installer);
    }

    /**
     * `{version, build, store}`: the version name ("" when the package has none), the version code
     * ("" when not positive), and the store channel ("play" when built for Google Play via
     * `builtStore`, or when `installer` is Google Play; "" for standalone APK installs).
     */
    static Map<String, Object> describe(String versionName, long versionCode, String builtStore, String installer) {
        Map<String, Object> info = new HashMap<>();
        info.put("version", versionName == null ? "" : versionName.trim());
        info.put("build", versionCode > 0 ? Long.toString(versionCode) : "");
        String configured = builtStore == null ? "" : builtStore.trim();
        String store;
        if (!configured.isEmpty()) {
            store = configured;
        } else if (installer != null && PLAY_INSTALLER.equals(installer.trim())) {
            store = "play";
        } else {
            store = "";
        }
        info.put("store", store);
        return info;
    }
}
