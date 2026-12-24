package com.mistermorph.console;

import android.app.Activity;
import android.app.KeyguardManager;
import android.content.Context;
import android.hardware.biometrics.BiometricManager;
import android.hardware.biometrics.BiometricPrompt;
import android.os.Build;
import android.os.CancellationSignal;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyPermanentlyInvalidatedException;
import android.security.keystore.KeyProperties;
import android.util.Base64;

import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.Signature;
import java.security.spec.ECGenParameterSpec;
import java.util.Map;

/**
 * The trusted device's key, in the Android Keystore ({@link DeviceTrust} says what it is for).
 *
 * <p>The key is an ECDSA P-256 pair made in the Keystore and never exported. Every signature with
 * it asks for the screen lock, by the system's own prompt: a strong biometric or the PIN, pattern
 * or password. That rule is the key's own, set when it is made (it cannot be added to a key later),
 * so the app cannot sign behind the user's back, and neither can anything that takes over the app.
 * A phone without a screen lock, or older than Android 11 (where a key cannot ask for the PIN at
 * each use), holds no such key: the app then shows no way to trust it.
 */
final class AndroidDeviceTrust {
    private static final String KEYSTORE = "AndroidKeyStore";
    // Android 11: setUserAuthenticationParameters and BiometricPrompt.setAllowedAuthenticators.
    private static final int MIN_SDK = 30;

    /** What a signing answers with: from the UI thread or the prompt's. */
    interface Reply {
        void resolve(Map<String, Object> answer);
    }

    private AndroidDeviceTrust() {}

    static boolean available(Context context) {
        if (Build.VERSION.SDK_INT < MIN_SDK) return false;
        KeyguardManager keyguard = (KeyguardManager) context.getSystemService(Context.KEYGUARD_SERVICE);
        return keyguard != null && keyguard.isDeviceSecure();
    }

    /** Makes the key for `server`, in place of one there was, and answers its public half. */
    static Map<String, Object> enroll(Context context, String server) {
        String alias = DeviceTrust.alias(server);
        if (alias == null || !available(context)) return DeviceTrust.refused(DeviceTrust.UNAVAILABLE);
        try {
            KeyPairGenerator generator = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, KEYSTORE);
            KeyGenParameterSpec.Builder spec = new KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_SIGN)
                .setAlgorithmParameterSpec(new ECGenParameterSpec("secp256r1"))
                .setDigests(KeyProperties.DIGEST_SHA256)
                .setUserAuthenticationRequired(true);
            if (Build.VERSION.SDK_INT >= MIN_SDK) {
                // 0: each signature asks again; no window in which the key signs unasked.
                spec.setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG | KeyProperties.AUTH_DEVICE_CREDENTIAL);
            }
            generator.initialize(spec.build());
            KeyPair pair = generator.generateKeyPair();
            return DeviceTrust.enrolled(Base64.encodeToString(pair.getPublic().getEncoded(), Base64.NO_WRAP));
        } catch (Exception error) {
            return DeviceTrust.refused(DeviceTrust.FAILED);
        }
    }

    /** Deletes the key for `server`, if there is one. */
    static void forget(String server) {
        String alias = DeviceTrust.alias(server);
        if (alias == null) return;
        try {
            KeyStore store = KeyStore.getInstance(KEYSTORE);
            store.load(null);
            store.deleteEntry(alias);
        } catch (Exception ignored) {
            // No key to delete, or no Keystore: nothing is left to sign with either way.
        }
    }

    /**
     * Signs `message` with the key for `server`, after the system's prompt (`title`, `subtitle`).
     * Called on the UI thread; answers once, with the signature or why there is none.
     */
    static void sign(Activity activity, String server, String message, String title, String subtitle, Reply reply) {
        String alias = DeviceTrust.alias(server);
        if (alias == null || message == null || message.isEmpty() || !available(activity)) {
            reply.resolve(DeviceTrust.refused(DeviceTrust.UNAVAILABLE));
            return;
        }
        if (Build.VERSION.SDK_INT < MIN_SDK) {
            reply.resolve(DeviceTrust.refused(DeviceTrust.UNAVAILABLE));
            return;
        }
        Signature signature;
        try {
            KeyStore store = KeyStore.getInstance(KEYSTORE);
            store.load(null);
            java.security.Key key = store.getKey(alias, null);
            if (!(key instanceof PrivateKey)) {
                reply.resolve(DeviceTrust.refused(DeviceTrust.NO_KEY));
                return;
            }
            signature = Signature.getInstance("SHA256withECDSA");
            signature.initSign((PrivateKey) key);
        } catch (KeyPermanentlyInvalidatedException invalidated) {
            // The screen lock was removed or its biometrics changed: the key signs nothing any more.
            forget(server);
            reply.resolve(DeviceTrust.refused(DeviceTrust.NO_KEY));
            return;
        } catch (Exception error) {
            reply.resolve(DeviceTrust.refused(DeviceTrust.FAILED));
            return;
        }
        final byte[] bytes = message.getBytes(StandardCharsets.UTF_8);
        final boolean[] answered = {false};
        final Reply once = answer -> {
            synchronized (answered) {
                if (answered[0]) return;
                answered[0] = true;
            }
            reply.resolve(answer);
        };
        try {
            BiometricPrompt prompt = new BiometricPrompt.Builder(activity)
                .setTitle(title == null || title.isEmpty() ? "Mister Morph" : title)
                .setSubtitle(subtitle == null ? "" : subtitle)
                // With the PIN allowed there is no negative button: the system gives its own way out.
                .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG | BiometricManager.Authenticators.DEVICE_CREDENTIAL)
                .build();
            prompt.authenticate(new BiometricPrompt.CryptoObject(signature), new CancellationSignal(), activity.getMainExecutor(), new BiometricPrompt.AuthenticationCallback() {
                @Override
                public void onAuthenticationSucceeded(BiometricPrompt.AuthenticationResult result) {
                    try {
                        Signature unlocked = result.getCryptoObject().getSignature();
                        unlocked.update(bytes);
                        once.resolve(DeviceTrust.signed(Base64.encodeToString(unlocked.sign(), Base64.NO_WRAP)));
                    } catch (Exception error) {
                        once.resolve(DeviceTrust.refused(DeviceTrust.FAILED));
                    }
                }

                @Override
                public void onAuthenticationError(int code, CharSequence text) {
                    boolean cancelled = code == BiometricPrompt.BIOMETRIC_ERROR_USER_CANCELED || code == BiometricPrompt.BIOMETRIC_ERROR_CANCELED;
                    once.resolve(DeviceTrust.refused(cancelled ? DeviceTrust.CANCELLED : DeviceTrust.FAILED));
                }
                // onAuthenticationFailed: one try was not recognised; the prompt stays for another.
            });
        } catch (Exception error) {
            once.resolve(DeviceTrust.refused(DeviceTrust.FAILED));
        }
    }

}
