package updatesign

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
)

// A key made as the release's was: `openssl genpkey -algorithm ed25519`, the
// last 32 bytes of the DER private key (the seed) and of the DER public key.
// The signature is openssl's (`pkeyutl -sign -rawin`) over Context and the
// manifest. desktop/nsh/src/update.rs verifies the same values.
const (
	fixedSeed      = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	fixedPublicKey = "A6EHv/POEL4dcN0Y50vAmWfk1jCbpQ1fHdyGZBJVMbg="
	fixedManifest  = "{\"version\":\"1.2.3\"}\n"
	fixedSignature = "FeXV7Kj0NBD18hRSm347IVYIoci4eQcYF6mtq58yweh+0byYHFvEegajelMNShDDaxN23f07dtJSC/umD00ZCg=="
)

func TestSeedPairsWithThePublicKeyFile(t *testing.T) {
	t.Parallel()

	// The secret as the Actions secret holds it: one line, a newline after it.
	key, err := ParseSeed(fixedSeed + "\n")
	if err != nil {
		t.Fatalf("ParseSeed() error = %v", err)
	}
	public, err := ParsePublicKey(fixedPublicKey + "\n")
	if err != nil {
		t.Fatalf("ParsePublicKey() error = %v", err)
	}
	if got := EncodePublicKey(key.Public().(ed25519.PublicKey)); got != fixedPublicKey {
		t.Fatalf("public key of the seed = %q, want %q", got, fixedPublicKey)
	}

	signature := Sign(key, []byte(fixedManifest))
	if got := string(signature); got != fixedSignature+"\n" {
		t.Fatalf("Sign() = %q, want %q and a newline", got, fixedSignature)
	}
	if err := Verify(public, []byte(fixedManifest), signature); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
}

func TestVerifyRefuses(t *testing.T) {
	t.Parallel()

	key, _ := ParseSeed(fixedSeed)
	public, _ := ParsePublicKey(fixedPublicKey)
	manifest := []byte(fixedManifest)
	signature := Sign(key, manifest)

	otherSeed, otherPublic, err := GenerateSeed()
	if err != nil {
		t.Fatalf("GenerateSeed() error = %v", err)
	}
	otherKey, err := ParseSeed(otherSeed)
	if err != nil {
		t.Fatalf("ParseSeed(generated) error = %v", err)
	}
	if err := Verify(otherPublic, manifest, Sign(otherKey, manifest)); err != nil {
		t.Fatalf("a generated key does not verify its own signature: %v", err)
	}

	t.Run("another key", func(t *testing.T) {
		if err := Verify(otherPublic, manifest, signature); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("Verify() error = %v, want ErrBadSignature", err)
		}
	})
	t.Run("an altered manifest", func(t *testing.T) {
		altered := []byte(strings.Replace(fixedManifest, "1.2.3", "1.2.4", 1))
		if err := Verify(public, altered, signature); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("Verify() error = %v, want ErrBadSignature", err)
		}
	})
	t.Run("a signature without the context", func(t *testing.T) {
		bare := ed25519.Sign(key, manifest)
		if ed25519.Verify(public, message(manifest), bare) {
			t.Fatal("a signature over the bare manifest verifies with the context")
		}
	})
	t.Run("not a signature", func(t *testing.T) {
		for _, text := range []string{"", "not base64!", "AAAA"} {
			if err := Verify(public, manifest, []byte(text)); err == nil || errors.Is(err, ErrBadSignature) {
				t.Fatalf("Verify(%q) error = %v, want a decode error", text, err)
			}
		}
	})
}

func TestParseKeysRefuseOtherSizes(t *testing.T) {
	t.Parallel()

	if _, err := ParseSeed("AAAA"); err == nil || !strings.Contains(err.Error(), "32-byte seed") {
		t.Fatalf("ParseSeed(short) error = %v", err)
	}
	if _, err := ParseSeed(""); err == nil {
		t.Fatal("ParseSeed(empty) = nil error")
	}
	if _, err := ParsePublicKey("AAAA"); err == nil || !strings.Contains(err.Error(), "want 32") {
		t.Fatalf("ParsePublicKey(short) error = %v", err)
	}
}
