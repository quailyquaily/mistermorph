package com.mistermorph.console;

/** Runs on the JDK alone (scripts/android-host.sh test): which key is which console's, and the answers. */
public final class DeviceTrustTest {
    private static void check(boolean ok, String what) {
        if (!ok) throw new AssertionError(what);
    }

    public static void main(String[] args) {
        String home = DeviceTrust.alias("https://morph.example:9080");
        check(home != null && home.matches("morph\\.trust\\.[0-9a-f]{32}"), "an alias is the prefix and 32 hex digits: " + home);
        check(home.equals(DeviceTrust.alias("  https://morph.example:9080  ")), "the address is trimmed");
        check(!home.equals(DeviceTrust.alias("https://morph.example:9081")), "another console has another key");
        check(!home.equals(DeviceTrust.alias("https://morph.example:9080/console")), "a path makes it another console");
        check(DeviceTrust.alias("") == null && DeviceTrust.alias("   ") == null && DeviceTrust.alias(null) == null, "no address, no key");

        check(Boolean.TRUE.equals(DeviceTrust.support(true).get("available")), "support says available");
        check(Boolean.FALSE.equals(DeviceTrust.support(false).get("available")), "support says unavailable");
        check("abc".equals(DeviceTrust.enrolled("abc").get("public_key")), "enroll answers the public key");
        check("sig".equals(DeviceTrust.signed("sig").get("signature")), "sign answers the signature");
        check(DeviceTrust.NO_KEY.equals(DeviceTrust.refused(DeviceTrust.NO_KEY).get("error")), "a refusal names its reason");
        check(DeviceTrust.refused(DeviceTrust.CANCELLED).get("signature") == null, "a refusal has no signature");
        System.out.println("DeviceTrustTest: ok");
    }
}
