package pluginchannel

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStageOutboundFile(t *testing.T) {
	cache := t.TempDir()
	elsewhere := t.TempDir()
	outside := filepath.Join(elsewhere, "notes v1.txt")
	if err := os.WriteFile(outside, []byte("NOTES"), 0o644); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(cache, "made.bin")
	if err := os.WriteFile(inside, []byte("MADE"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged := func() []string {
		left, _ := filepath.Glob(filepath.Join(cache, "notes", "outbound", "*"))
		return left
	}

	t.Run("a file of the cache is passed as it is", func(t *testing.T) {
		path, discard, err := stageOutboundFile(cache, "notes", inside, "made.bin", 0)
		if err != nil {
			t.Fatal(err)
		}
		discard()
		if want, _ := filepath.EvalSymlinks(inside); path != want || len(staged()) != 0 {
			t.Fatalf("path = %q (staged %v), want %q and no copy", path, staged(), want)
		}
		if _, err := os.Stat(inside); err != nil {
			t.Fatalf("the cache file after discard: %v", err)
		}
	})
	t.Run("a file from elsewhere is copied into the cache and removed after", func(t *testing.T) {
		path, discard, err := stageOutboundFile(cache, "notes", outside, "notes v1.txt", 0)
		if err != nil {
			t.Fatal(err)
		}
		rel, relErr := filepath.Rel(filepath.Join(cache, "notes", "outbound"), path)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("the copy is at %q, want it under the channel's outbound folder", path)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "NOTES" {
			t.Fatalf("the copy holds %q, %v", data, err)
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Fatalf("the copy's mode is %v", info.Mode().Perm())
		}
		discard()
		if len(staged()) != 0 {
			t.Fatalf("after discard the cache still holds %v", staged())
		}
		if _, err := os.Stat(outside); err != nil {
			t.Fatalf("the file itself after discard: %v", err)
		}
	})
	t.Run("what is not a sendable file is refused, and nothing is left", func(t *testing.T) {
		if _, _, err := stageOutboundFile(cache, "notes", outside, "notes.txt", 3); err == nil || !strings.Contains(err.Error(), "too large") {
			t.Fatalf("a file over the channel's limit: err = %v", err)
		}
		if _, _, err := stageOutboundFile(cache, "notes", elsewhere, "dir", 0); err == nil {
			t.Fatal("a folder was staged")
		}
		if _, _, err := stageOutboundFile(cache, "notes", filepath.Join(elsewhere, "gone.txt"), "gone.txt", 0); err == nil {
			t.Fatal("a missing file was staged")
		}
		if len(staged()) != 0 {
			t.Fatalf("refused files left %v", staged())
		}
	})
}

// The host's rule stays: a channel module that names a file outside the file cache is refused.
// Only the process's own sender (livesend) hands over a file from elsewhere, as a copy.
func TestTelegramPluginCannotUploadAFileOutsideTheCache(t *testing.T) {
	mock := newTelegramMock(t, telegramTestToken)
	host, _ := startTelegramHost(t, mock, nil)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := host.CallHook(context.Background(), "sendFile", SendFileRequest{ChatID: "5", Path: outside, Name: "secret.txt", As: SendAsFile}, nil)
	if err == nil || !strings.Contains(err.Error(), "outside file_cache_dir") {
		t.Fatalf("sendFile with a path outside the cache: err = %v, want a refusal", err)
	}
	if calls := mock.callsOf("sendDocument"); len(calls) != 0 {
		t.Fatalf("the file was uploaded: %+v", calls)
	}
}
