package skillinstall

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Previews live in the process (Service.previews) and their files in StagingDir on disk. After a
// restart the folders of the previews that were never installed belong to no service: a later
// preview removes them once they are older than a preview lives, and leaves younger ones (another
// preview may be staging there right now) alone.
func TestInsight_StagingOfEarlierProcessIsNeverRemoved(t *testing.T) {
	server := fakeGitHub(t, pdfRepo())
	opts, _ := testOptions(t, server)
	link := "https://github.com/acme/skills/tree/main/pdf-tools"

	// The process previews a skill and stops before it is installed.
	orphan, err := NewService().Preview(context.Background(), opts, link, nil)
	if err != nil {
		t.Fatal(err)
	}

	// The next process: previews, installs, and lets every preview expire.
	svc := NewService()
	now := time.Now()
	svc.now = func() time.Time { return now }
	preview, err := svc.Preview(context.Background(), opts, link, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(opts.StagingDir, orphan.ID)); err != nil {
		t.Fatalf("a staging folder younger than a preview lives was swept: %v", err)
	}
	if _, err := svc.Install(context.Background(), opts, InstallRequest{PreviewID: preview.ID, Name: preview.Name, SourceURL: preview.Source.URL, Commit: preview.Source.Commit}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	if _, err := svc.Preview(context.Background(), opts, link, nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	svc.LookupPreview("none")

	if _, err := os.Stat(filepath.Join(opts.StagingDir, orphan.ID)); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(opts.StagingDir)
		t.Fatalf("the earlier process's staged preview %s is still on disk four days and three service calls later (staging holds %d folder(s)): stat err = %v", orphan.ID, len(entries), err)
	}
}
