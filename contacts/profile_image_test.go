package contacts

import (
	"context"
	"encoding/base64"
	"os"
	"testing"
	"time"
)

const testContactProfileImagePNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func testContactProfileImagePNG(t *testing.T) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(testContactProfileImagePNGBase64)
	if err != nil {
		t.Fatalf("decode test png: %v", err)
	}
	return raw
}

func TestFileStoreContactProfileImageLifecycle(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := NewStore(t.TempDir())
	contactID := "tg:../../1234"
	raw := testContactProfileImagePNG(t)

	if err := store.PutContactProfileImage(ctx, contactID, raw); err != nil {
		t.Fatalf("PutContactProfileImage() error = %v", err)
	}

	profileImage, ok, err := store.ReadContactProfileImage(ctx, contactID)
	if err != nil {
		t.Fatalf("ReadContactProfileImage() error = %v", err)
	}
	if !ok {
		t.Fatal("ReadContactProfileImage() found = false, want true")
	}
	if profileImage.ContentType != "image/png" {
		t.Fatalf("content type = %q, want image/png", profileImage.ContentType)
	}
	if string(profileImage.Data) != string(raw) {
		t.Fatal("profile image data mismatch")
	}
	if profileImage.ModTime.IsZero() {
		t.Fatal("profile image mod time is zero")
	}

	revisions, err := store.ContactProfileImageRevisions(ctx, []string{contactID, "tg:missing"})
	if err != nil {
		t.Fatalf("ContactProfileImageRevisions() error = %v", err)
	}
	if _, ok := revisions[contactID]; !ok {
		t.Fatalf("revisions missing %q: %#v", contactID, revisions)
	}
	if _, ok := revisions["tg:missing"]; ok {
		t.Fatalf("revisions unexpectedly contains missing contact: %#v", revisions)
	}

	old := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(store.contactProfileImagePath(contactID), old, old); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	fresh, err := store.ContactProfileImageFresh(ctx, contactID, old.Add(7*24*time.Hour), 7*24*time.Hour)
	if err != nil {
		t.Fatalf("ContactProfileImageFresh() boundary error = %v", err)
	}
	if !fresh {
		t.Fatal("profile image at refresh boundary should be fresh")
	}
	fresh, err = store.ContactProfileImageFresh(ctx, contactID, old.Add(7*24*time.Hour+time.Nanosecond), 7*24*time.Hour)
	if err != nil {
		t.Fatalf("ContactProfileImageFresh() stale error = %v", err)
	}
	if fresh {
		t.Fatal("profile image past refresh boundary should be stale")
	}

	if err := store.DeleteContactProfileImage(ctx, contactID); err != nil {
		t.Fatalf("DeleteContactProfileImage() error = %v", err)
	}
	if _, ok, err := store.ReadContactProfileImage(ctx, contactID); err != nil || ok {
		t.Fatalf("profile image after delete = (found=%v, err=%v), want false, nil", ok, err)
	}
	if err := store.DeleteContactProfileImage(ctx, contactID); err != nil {
		t.Fatalf("DeleteContactProfileImage() missing error = %v", err)
	}
}

func TestFileStoreContactProfileImageValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := NewStore(t.TempDir())

	tests := []struct {
		name      string
		contactID string
		data      []byte
	}{
		{name: "empty contact id", data: testContactProfileImagePNG(t)},
		{name: "svg", contactID: "tg:1", data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
		{name: "plain text", contactID: "tg:1", data: []byte("not an image")},
		{name: "too large", contactID: "tg:1", data: make([]byte, ContactProfileImageMaxBytes+1)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := store.PutContactProfileImage(ctx, test.contactID, test.data); err == nil {
				t.Fatal("PutContactProfileImage() error = nil, want validation error")
			}
		})
	}
}

func TestFileStoreContactProfileImageHonorsCanceledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := NewStore(t.TempDir())
	if err := store.PutContactProfileImage(ctx, "tg:1", testContactProfileImagePNG(t)); err == nil {
		t.Fatal("PutContactProfileImage() error = nil, want context error")
	}
}
