package com.mistermorph.console;

import java.util.Map;

/** Runs on the JDK alone (scripts/android-host.sh test): what `morph.shell.info` answers. */
public final class ShellInfoTest {
    private static void check(boolean ok, String what) {
        if (!ok) throw new AssertionError(what);
    }

    public static void main(String[] args) {
        check("".equals(BuildDistribution.STORE), "source default is the standalone APK flavor");

        Map<String, Object> release = ShellInfo.describe(" 0.3.80 ", 3080);
        check("0.3.80".equals(release.get("version")), "the version name, trimmed: " + release);
        check("3080".equals(release.get("build")), "the version code as text: " + release);

        Map<String, Object> missing = ShellInfo.describe(null, 0);
        check("".equals(missing.get("version")), "no version name is empty, never another version: " + missing);
        check("".equals(missing.get("build")), "no version code is empty: " + missing);

        Map<String, Object> big = ShellInfo.describe("12.0.1", 12000001L);
        check("12000001".equals(big.get("build")), "long version codes: " + big);

        // Build-time Google Play flavor unconditionally reports store="play", even when installed
        // via bundletool / adb / packageinstaller during Google Play review or pre-launch testing.
        check("play".equals(ShellInfo.describe("0.3.80", 3080, "play", null).get("store")), "Play flavor with null installer (adb/bundletool)");
        check("play".equals(ShellInfo.describe("0.3.80", 3080, "play", "com.google.android.packageinstaller").get("store")), "Play flavor with system package installer");
        check("play".equals(ShellInfo.describe("", 0, "play", null).get("store")), "Play flavor keeps store even if PackageManager fails");

        // Standalone APK flavor keeps store="" for user APK installs, while still honoring Google Play's installer.
        check("".equals(ShellInfo.describe("0.3.80", 3080, "", "com.google.android.packageinstaller").get("store")), "standalone APK installed by hand keeps APK updates");
        check("".equals(ShellInfo.describe("0.3.80", 3080, "", null).get("store")), "standalone APK installed via adb keeps APK updates");
        check("play".equals(ShellInfo.describe("0.3.80", 3080, "", "com.android.vending").get("store")), "installed by Google Play");
        check("".equals(release.get("store")), "the two-argument form knows no store: " + release);
        System.out.println("ShellInfoTest: ok");
    }
}
