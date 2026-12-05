package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/updatesign"
)

func TestKeygenSignVerify(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	secretPath := filepath.Join(dir, "update-signing.key")
	var out bytes.Buffer
	if err := run([]string{"keygen", "-secret-out", secretPath}, &out, os.Getenv); err != nil {
		t.Fatalf("keygen error = %v", err)
	}
	publicLine := out.String()
	if _, err := updatesign.ParsePublicKey(publicLine); err != nil {
		t.Fatalf("keygen printed %q: %v", publicLine, err)
	}
	info, err := os.Stat(secretPath)
	if err != nil {
		t.Fatalf("Stat(secret) error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("secret mode = %o, want 600", mode)
	}
	secret, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatalf("ReadFile(secret) error = %v", err)
	}
	if strings.Contains(publicLine, strings.TrimSpace(string(secret))) {
		t.Fatal("keygen printed the secret")
	}
	// A second keygen never writes over the first key.
	if err := run([]string{"keygen", "-secret-out", secretPath}, &out, os.Getenv); err == nil {
		t.Fatal("keygen over an existing secret = nil error")
	}

	publicPath := filepath.Join(dir, "update-signing.pub")
	if err := os.WriteFile(publicPath, []byte(publicLine), 0o644); err != nil {
		t.Fatalf("WriteFile(public) error = %v", err)
	}
	manifestPath := filepath.Join(dir, "update.json")
	if err := os.WriteFile(manifestPath, []byte("{\"version\":\"1.2.3\"}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(manifest) error = %v", err)
	}
	env := func(name string) string {
		if name == updatesign.KeyEnv {
			return string(secret)
		}
		return ""
	}
	noEnv := func(string) string { return "" }

	if err := run([]string{"sign", "-file", manifestPath}, &out, noEnv); err == nil || !strings.Contains(err.Error(), "UPDATE_SIGNING_KEY is not set") {
		t.Fatalf("sign without the key error = %v", err)
	}
	if err := run([]string{"verify", "-file", manifestPath, "-public-key", publicPath}, &out, noEnv); err == nil {
		t.Fatal("verify without a signature file = nil error")
	}
	if err := run([]string{"sign", "-file", manifestPath}, &out, env); err != nil {
		t.Fatalf("sign error = %v", err)
	}
	if err := run([]string{"verify", "-file", manifestPath, "-public-key", publicPath}, &out, noEnv); err != nil {
		t.Fatalf("verify error = %v", err)
	}

	if err := os.WriteFile(manifestPath, []byte("{\"version\":\"1.2.4\"}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(altered) error = %v", err)
	}
	if err := run([]string{"verify", "-file", manifestPath, "-public-key", publicPath}, &out, noEnv); err == nil {
		t.Fatal("verify of an altered manifest = nil error")
	}
}

func TestUnknownCommand(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	if err := run(nil, &out, os.Getenv); err == nil {
		t.Fatal("run() without a command = nil error")
	}
	if err := run([]string{"publish"}, &out, os.Getenv); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("run(publish) error = %v", err)
	}
}
