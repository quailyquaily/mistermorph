package telegram

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// stubWebPEncoders replaces go-webpbin and the cwebp lookup for one test.
func stubWebPEncoders(t *testing.T, webpbin func([]byte) ([]byte, error), localCwebp string) {
	t.Helper()
	origEncode, origFind := encodeWebPWithWebpbin, findLocalCwebp
	encodeWebPWithWebpbin = webpbin
	findLocalCwebp = func() string { return localCwebp }
	webpbinFailed.Store(false)
	t.Cleanup(func() {
		encodeWebPWithWebpbin, findLocalCwebp = origEncode, origFind
		webpbinFailed.Store(false)
	})
}

// writeFakeCwebp writes a script that stands in for cwebp.
func writeFakeCwebp(t *testing.T, dir string, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	path := filepath.Join(dir, "cwebp")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	return path
}

func TestDefaultEncodeImageToWebP(t *testing.T) {
	badCPU := errors.New("fork/exec .bin/webp/cwebp: bad CPU type in executable")

	t.Run("go-webpbin result is used when it works", func(t *testing.T) {
		stubWebPEncoders(t, func([]byte) ([]byte, error) { return []byte("from-webpbin"), nil }, "")
		out, err := defaultEncodeImageToWebP([]byte("jpeg"))
		if err != nil || string(out) != "from-webpbin" {
			t.Fatalf("out = %q, err = %v", out, err)
		}
	})

	t.Run("local cwebp is used when go-webpbin fails, and go-webpbin is not tried again", func(t *testing.T) {
		// The script checks its arguments and echoes stdin back behind a marker.
		cwebp := writeFakeCwebp(t, t.TempDir(), `[ "$*" = "-quiet -o - -- -" ] || exit 3
printf 'local:'
cat`)
		calls := 0
		stubWebPEncoders(t, func([]byte) ([]byte, error) { calls++; return nil, badCPU }, cwebp)
		for i := 0; i < 2; i++ {
			out, err := defaultEncodeImageToWebP([]byte("jpeg"))
			if err != nil || string(out) != "local:jpeg" {
				t.Fatalf("call %d: out = %q, err = %v", i, out, err)
			}
		}
		if calls != 1 {
			t.Fatalf("go-webpbin calls = %d, want 1", calls)
		}
	})

	t.Run("error when go-webpbin fails and there is no local cwebp", func(t *testing.T) {
		stubWebPEncoders(t, func([]byte) ([]byte, error) { return nil, badCPU }, "")
		_, err := defaultEncodeImageToWebP([]byte("jpeg"))
		if err == nil || !strings.Contains(err.Error(), "bad CPU type") || !strings.Contains(err.Error(), "no local cwebp") {
			t.Fatalf("err = %v", err)
		}
		if _, err := defaultEncodeImageToWebP([]byte("jpeg")); err == nil || !strings.Contains(err.Error(), "no local cwebp") {
			t.Fatalf("second err = %v", err)
		}
	})

	t.Run("error when the local cwebp fails", func(t *testing.T) {
		cwebp := writeFakeCwebp(t, t.TempDir(), `echo 'cannot read input' >&2; exit 1`)
		stubWebPEncoders(t, func([]byte) ([]byte, error) { return nil, badCPU }, cwebp)
		_, err := defaultEncodeImageToWebP([]byte("jpeg"))
		if err == nil || !strings.Contains(err.Error(), "cannot read input") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("an unreadable image does not mark go-webpbin as failed", func(t *testing.T) {
		stubWebPEncoders(t, defaultEncodeWebPWithWebpbin, "")
		if _, err := defaultEncodeImageToWebP([]byte("not an image")); err == nil {
			t.Fatalf("expected error")
		}
		if webpbinFailed.Load() {
			t.Fatalf("webpbinFailed = true, want false")
		}
	})
}

func TestDefaultFindLocalCwebp(t *testing.T) {
	origDirs := localCwebpDirs
	t.Cleanup(func() { localCwebpDirs = origDirs })
	t.Setenv("PATH", t.TempDir())

	empty, withDir, withFile, withCwebp := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(withDir, "cwebp"), 0o755); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(withFile, "cwebp"), []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	want := writeFakeCwebp(t, withCwebp, "exit 0")

	localCwebpDirs = []string{empty, withDir, withFile}
	if got := defaultFindLocalCwebp(); got != "" {
		t.Fatalf("got %q, want none", got)
	}
	localCwebpDirs = []string{empty, withDir, withFile, withCwebp}
	if got := defaultFindLocalCwebp(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// PATH comes first.
	onPath := t.TempDir()
	wantOnPath := writeFakeCwebp(t, onPath, "exit 0")
	t.Setenv("PATH", onPath)
	if got := defaultFindLocalCwebp(); got != wantOnPath {
		t.Fatalf("got %q, want %q", got, wantOnPath)
	}
}

func TestBuildTelegramCurrentMessageKeepsOriginalWhenWebPFails(t *testing.T) {
	orig := encodeImageToWebP
	encodeImageToWebP = func(raw []byte) ([]byte, error) { return nil, errors.New("no local cwebp found") }
	t.Cleanup(func() { encodeImageToWebP = orig })

	dir := t.TempDir()
	for _, tc := range []struct{ name, mime string }{{"x.jpg", "image/jpeg"}, {"x.png", "image/png"}} {
		t.Run(tc.mime, func(t *testing.T) {
			imgPath := filepath.Join(dir, tc.name)
			if err := os.WriteFile(imgPath, []byte("abc"), 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			msg, err := buildTelegramCurrentMessage("history", "gpt-5.2", nil, []string{imgPath}, nil)
			if err != nil {
				t.Fatalf("buildTelegramCurrentMessage() error = %v", err)
			}
			if len(msg.Parts) != 2 {
				t.Fatalf("parts len = %d, want 2", len(msg.Parts))
			}
			if msg.Parts[1].MIMEType != tc.mime {
				t.Fatalf("mime = %q, want %q", msg.Parts[1].MIMEType, tc.mime)
			}
			if msg.Parts[1].DataBase64 != base64.StdEncoding.EncodeToString([]byte("abc")) {
				t.Fatalf("data mismatch")
			}
		})
	}
}
