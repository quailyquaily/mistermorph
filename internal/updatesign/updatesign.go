// Package updatesign signs and verifies a release's update manifest
// (update.json). The signature is detached: Ed25519 over a fixed context
// prefix followed by the file's exact bytes, published beside the file as
// update.json.sig in standard base64. The desktop app verifies it against the
// public key compiled into it (desktop/nsh/update-signing.pub) before it
// installs an update by itself.
package updatesign

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Context is signed in front of the manifest's bytes, so the key signs
// nothing else by accident. desktop/nsh/src/update.rs has the same bytes.
const Context = "mistermorph update manifest v1\n"

// SignatureSuffix is added to a manifest's name for its signature's.
const SignatureSuffix = ".sig"

// KeyEnv is the environment variable that holds the secret key's seed.
const KeyEnv = "UPDATE_SIGNING_KEY"

// ErrBadSignature means the signature is not the key's over the manifest.
var ErrBadSignature = errors.New("update manifest signature does not verify")

// ParseSeed reads a secret key: the 32-byte Ed25519 seed in standard base64,
// with any space around it trimmed.
func ParseSeed(text string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("decode update signing key: %w", err)
	}
	if len(raw) != ed25519.SeedSize {
		return nil, fmt.Errorf("update signing key is %d bytes, want the %d-byte seed", len(raw), ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(raw), nil
}

// ParsePublicKey reads a public key: its 32 bytes in standard base64, with any
// space around them trimmed.
func ParsePublicKey(text string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("decode update public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("update public key is %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// EncodePublicKey is the public key file's one line, without the newline.
func EncodePublicKey(key ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(key)
}

// GenerateSeed makes a new key: its seed in standard base64 and its public key.
func GenerateSeed() (seed string, public ed25519.PublicKey, err error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", nil, err
	}
	return base64.StdEncoding.EncodeToString(private.Seed()), public, nil
}

func message(manifest []byte) []byte {
	out := make([]byte, 0, len(Context)+len(manifest))
	out = append(out, Context...)
	return append(out, manifest...)
}

// Sign returns the signature file's content for manifest: the signature in
// standard base64 and a newline.
func Sign(key ed25519.PrivateKey, manifest []byte) []byte {
	sig := ed25519.Sign(key, message(manifest))
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n")
}

// Verify checks a signature file's content against manifest.
func Verify(key ed25519.PublicKey, manifest []byte, signature []byte) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signature)))
	if err != nil {
		return fmt.Errorf("decode update manifest signature: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("update manifest signature is %d bytes, want %d", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(key, message(manifest), sig) {
		return ErrBadSignature
	}
	return nil
}
