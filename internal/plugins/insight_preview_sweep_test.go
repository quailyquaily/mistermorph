package plugins

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A preview owns its staging folder from before the folder is made: the sweep another preview
// starts with (of staging folders no preview of this process owns) leaves a preview that is still
// cloning alone.
func TestInsight_ConcurrentPreviewSweepsInFlightStaging(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin := filepath.Join(t.TempDir(), "origin")
	writeFile(t, filepath.Join(origin, NativeManifest), `{"name":"demo","version":"2.0.0"}`)
	writeFile(t, filepath.Join(origin, "skills", "greet", "SKILL.md"), "---\nname: greet\ndescription: Says hello.\n---\nHello.\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = origin
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	stubPublicDNS(t)
	started, release := make(chan struct{}), make(chan struct{})
	var sweptWhileCloning error
	old := clonePreview
	clonePreview = func(ctx context.Context, url, dir string) error {
		if !strings.Contains(url, "slow") {
			return git(ctx, "", "clone", "-q", "--", origin, dir)
		}
		// A clone in progress: the target folder exists and git is still fetching into it.
		if err := git(ctx, "", "init", "-q", dir); err != nil {
			return err
		}
		close(started)
		<-release
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			sweptWhileCloning = fmt.Errorf("the clone's folder was deleted while it was being cloned: %w", err)
			return sweptWhileCloning
		}
		if err := git(ctx, dir, "pull", "-q", origin); err != nil {
			return err
		}
		return nil
	}
	t.Cleanup(func() { clonePreview = old })

	ctx := context.Background()
	store := NewStore(t.TempDir())

	type result struct {
		preview Preview
		err     error
	}
	first := make(chan result, 1)
	go func() {
		p, err := store.Preview(ctx, InstallOptions{Source: "https://github.com/acme/slow"})
		first <- result{p, err}
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the first preview never started cloning")
	}

	// A second conversation previews another plugin meanwhile.
	if _, err := store.Preview(ctx, InstallOptions{Source: "https://github.com/acme/fast"}); err != nil {
		t.Fatalf("second Preview: %v", err)
	}
	close(release)

	got := <-first
	if sweptWhileCloning != nil {
		t.Errorf("%v", sweptWhileCloning)
	}
	if got.err != nil {
		t.Fatalf("the first Preview failed because a concurrent Preview swept its staging folder: %v", got.err)
	}
	// Both are staged now, and nothing is left marked as being fetched.
	if entries, _ := os.ReadDir(store.stagingDir()); len(entries) != 2 {
		t.Fatalf("staging holds %d folders, want the two previews", len(entries))
	}
	previews.Lock()
	fetching := len(previews.fetching)
	previews.Unlock()
	if fetching != 0 {
		t.Fatalf("%d staging folders are still marked as being fetched", fetching)
	}
}

// A preview that fails leaves no staging folder and no mark behind.
func TestFailedPreviewLeavesNothingStaged(t *testing.T) {
	stubPublicDNS(t)
	old := clonePreview
	clonePreview = func(context.Context, string, string) error { return fmt.Errorf("no such repository") }
	t.Cleanup(func() { clonePreview = old })
	store := NewStore(t.TempDir())
	if _, err := store.Preview(context.Background(), InstallOptions{Source: "https://github.com/acme/missing"}); err == nil {
		t.Fatal("the preview of a source that cannot be cloned succeeded")
	}
	if entries, _ := os.ReadDir(store.stagingDir()); len(entries) != 0 {
		t.Fatalf("staging left behind: %v", entries)
	}
	previews.Lock()
	defer previews.Unlock()
	for staging := range previews.fetching {
		if strings.HasPrefix(staging, store.stagingDir()) {
			t.Fatalf("%s is still marked as being fetched", staging)
		}
	}
}
