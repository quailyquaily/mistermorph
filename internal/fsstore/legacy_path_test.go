package fsstore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveLegacyPath(t *testing.T) {
	write := func(t *testing.T, path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(t *testing.T, path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return string(raw)
	}
	gone := func(t *testing.T, path string) {
		t.Helper()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s still there (err=%v)", path, err)
		}
	}

	t.Run("nothing at the old path", func(t *testing.T) {
		dir := t.TempDir()
		if err := MoveLegacyPath(filepath.Join(dir, "old"), filepath.Join(dir, "new")); err != nil {
			t.Fatal(err)
		}
		gone(t, filepath.Join(dir, "new"))
	})
	t.Run("a file moves", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "persona", "avatar.webp"), "image")
		if err := MoveLegacyPath(filepath.Join(dir, "persona", "avatar.webp"), filepath.Join(dir, "persona", "profile_image.webp")); err != nil {
			t.Fatal(err)
		}
		if got := read(t, filepath.Join(dir, "persona", "profile_image.webp")); got != "image" {
			t.Fatalf("moved = %q", got)
		}
		gone(t, filepath.Join(dir, "persona", "avatar.webp"))
	})
	t.Run("a new file is kept", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "old.webp"), "old")
		write(t, filepath.Join(dir, "new.webp"), "new")
		if err := MoveLegacyPath(filepath.Join(dir, "old.webp"), filepath.Join(dir, "new.webp")); err != nil {
			t.Fatal(err)
		}
		if got := read(t, filepath.Join(dir, "new.webp")); got != "new" {
			t.Fatalf("new = %q", got)
		}
	})
	t.Run("a folder moves", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "avatars", "a.image"), "a")
		if err := MoveLegacyPath(filepath.Join(dir, "avatars"), filepath.Join(dir, "profile_images")); err != nil {
			t.Fatal(err)
		}
		if got := read(t, filepath.Join(dir, "profile_images", "a.image")); got != "a" {
			t.Fatalf("moved = %q", got)
		}
		gone(t, filepath.Join(dir, "avatars"))
	})
	t.Run("folders merge, the new one's files kept", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "avatars", "a.image"), "old a")
		write(t, filepath.Join(dir, "avatars", "b.image"), "old b")
		write(t, filepath.Join(dir, "profile_images", "a.image"), "new a")
		if err := MoveLegacyPath(filepath.Join(dir, "avatars"), filepath.Join(dir, "profile_images")); err != nil {
			t.Fatal(err)
		}
		if got := read(t, filepath.Join(dir, "profile_images", "a.image")); got != "new a" {
			t.Fatalf("a = %q", got)
		}
		if got := read(t, filepath.Join(dir, "profile_images", "b.image")); got != "old b" {
			t.Fatalf("b = %q", got)
		}
	})
}
