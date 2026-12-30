package plugins

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Every change of the index reads it, changes it and writes it back while holding the store's
// lock, whoever makes it: the Console's routes, the chat tool, the CLI in another process. Update
// does not hold the index while `git fetch` runs, and reads it again for its save: a change saved
// meanwhile stays.
func TestInsight_UpdateOverwritesConcurrentIndexChange(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as git")
	}
	state := t.TempDir()
	store := NewStore(state)

	// Two installed plugins: "cloned" (a clone under the store) and "other".
	for _, name := range []string{"cloned", "other"} {
		writeFile(t, filepath.Join(store.dir, name, NativeManifest), `{"name":"`+name+`","version":"1.0.0"}`)
	}
	if err := store.save([]Record{
		{Name: "cloned", Source: "https://example.test/cloned.git", Enabled: true},
		{Name: "other", Source: "https://example.test/other.git", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}

	// A git whose fetch takes a while: it says when it started and waits to be released.
	bin, gate := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(bin, "git"), "#!/bin/sh\n"+
		"case \" $* \" in\n"+
		"  *\" fetch \"*)\n"+
		"    : > \""+gate+"/started\"\n"+
		"    while [ ! -e \""+gate+"/release\" ]; do sleep 0.02; done ;;\n"+
		"esac\n"+
		"exit 0\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	updated := make(chan error, 1)
	go func() { updated <- store.Update(context.Background(), "cloned") }()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(gate, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the update never reached git fetch")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// While the fetch runs, the other plugin is switched off (the CLI, the chat tool's store, or
	// another handler on this state folder).
	if err := NewStore(state).SetEnabled("other", false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gate, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-updated; err != nil {
		t.Fatalf("Update: %v", err)
	}

	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.Name == "other" && r.Enabled {
			t.Fatalf("\"other\" was switched off while \"cloned\" was updating, and the update's save switched it on again: %+v", records)
		}
	}
}

// Changes of different plugins made at the same time, through stores of their own as the CLI, the
// chat tool and the Console's routes have them, are all in the index afterwards.
func TestConcurrentIndexChangesAllLand(t *testing.T) {
	state := t.TempDir()
	const n = 8
	var records []Record
	for i := 0; i < n; i++ {
		name := string(rune('a'+i)) + "-plugin"
		writeFile(t, filepath.Join(NewStore(state).dir, name, NativeManifest), `{"name":"`+name+`"}`)
		records = append(records, Record{Name: name, Source: "https://example.test/" + name + ".git", Enabled: true})
	}
	if err := NewStore(state).save(records); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, r := range records {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				if err := NewStore(state).SetEnabled(name, i%2 == 1); err != nil {
					t.Errorf("SetEnabled(%s): %v", name, err)
				}
			}
			if err := NewStore(state).SetEnabled(name, false); err != nil {
				t.Errorf("SetEnabled(%s): %v", name, err)
			}
		}(r.Name)
	}
	wg.Wait()
	got, err := NewStore(state).List()
	if err != nil || len(got) != n {
		t.Fatalf("records = %+v, %v", got, err)
	}
	for _, r := range got {
		if r.Enabled {
			t.Errorf("%s is on: its last change was lost", r.Name)
		}
	}
}
