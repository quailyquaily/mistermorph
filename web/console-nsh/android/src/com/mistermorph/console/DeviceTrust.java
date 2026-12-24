package com.mistermorph.console;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.HashMap;
import java.util.Map;

/**
 * A trusted device's side of `morph.trust.*`, the part that needs no Android: which key belongs to
 * which console, and what the calls answer. The key itself is {@link AndroidDeviceTrust}'s.
 *
 * <p>A device the owner trusts logs in to its console again without the password: it holds a key
 * pair in the Android Keystore, the console has the public half, and a login is the device's
 * signature of the console's challenge. The private half never leaves the Keystore, and signing
 * with it asks for the screen lock (a fingerprint, a face, or the PIN) each time.
 */
public final class DeviceTrust {
    /** Why a call did not do what it was asked: the app words them, never these. */
    public static final String UNAVAILABLE = "unavailable";
    public static final String CANCELLED = "cancelled";
    /** The key is gone: never made, deleted, or invalidated by a change of the screen lock. */
    public static final String NO_KEY = "no_key";
    public static final String FAILED = "failed";

    private static final String ALIAS_PREFIX = "morph.trust.";

    private DeviceTrust() {}

    /**
     * The Keystore alias of the key for the console at `server` (its address as the app saved it):
     * one key per console, so a console only ever sees its own. Null for no address.
     */
    public static String alias(String server) {
        String address = server == null ? "" : server.trim();
        if (address.isEmpty()) return null;
        try {
            byte[] sum = MessageDigest.getInstance("SHA-256").digest(address.getBytes(StandardCharsets.UTF_8));
            StringBuilder hex = new StringBuilder(ALIAS_PREFIX);
            for (int i = 0; i < 16; i++) hex.append(String.format("%02x", sum[i] & 0xff));
            return hex.toString();
        } catch (NoSuchAlgorithmException impossible) {
            return null;
        }
    }

    /** `morph.trust.support`: whether this phone can hold such a key at all. */
    public static Map<String, Object> support(boolean available) {
        Map<String, Object> answer = new HashMap<>();
        answer.put("available", available);
        return answer;
    }

    /** `morph.trust.enroll`: the new key's public half, base64 of its DER SubjectPublicKeyInfo. */
    public static Map<String, Object> enrolled(String publicKey) {
        Map<String, Object> answer = new HashMap<>();
        answer.put("public_key", publicKey);
        return answer;
    }

    /** `morph.trust.sign`: the signature, base64 of its ASN.1 DER form. */
    public static Map<String, Object> signed(String signature) {
        Map<String, Object> answer = new HashMap<>();
        answer.put("signature", signature);
        return answer;
    }

    /** A call that did not do what it was asked: one of the reasons above. */
    public static Map<String, Object> refused(String reason) {
        Map<String, Object> answer = new HashMap<>();
        answer.put("error", reason);
        return answer;
    }
}
