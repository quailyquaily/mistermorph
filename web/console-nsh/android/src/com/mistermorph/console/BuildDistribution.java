package com.mistermorph.console;

/**
 * Which distribution channel this Android binary was built for.
 *
 * <p>Standalone APK builds (GitHub / self-hosted releases) keep {@link #STORE} empty so users who
 * install via APK can check and download APK updates in Settings. Google Play builds
 * ({@code scripts/build-android.sh --store play}, including {@code --format aab}) replace this
 * class at build time in {@code scripts/android-host.sh} with {@code STORE = "play"}, ensuring the
 * Play artifact never checks for or offers an APK download—even on Play review / pre-launch test
 * devices where Android's {@code getInstallSourceInfo()} does not report {@code com.android.vending}.
 */
final class BuildDistribution {
    private BuildDistribution() {}

    static final String STORE = "";
}
