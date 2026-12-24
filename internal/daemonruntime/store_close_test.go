package daemonruntime

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
)

func closeTestEvent(id string) domainjournal.Event {
	return domainjournal.Event{
		ID:            id,
		Time:          "2026-12-24T01:02:03Z",
		Domain:        "store_close_test",
		Type:          "probe",
		SchemaVersion: 1,
		Payload:       json.RawMessage(`{}`),
	}
}

// A store closes the journal it opened for itself and never one it was handed: the holder that
// opened that one still writes to it.
func TestStoreCloseClosesOnlyTheJournalItOpened(t *testing.T) {
	type closer interface{ Close() error }
	stores := map[string]func(t *testing.T, root string, journal *domainjournal.Journal, journalDir string) (closer, *domainjournal.Journal){
		"FileTaskStore": func(t *testing.T, root string, journal *domainjournal.Journal, journalDir string) (closer, *domainjournal.Journal) {
			s, err := NewFileTaskStore(FileTaskStoreOptions{RootDir: root, Target: "telegram", Persist: true, Journal: journal, JournalDir: journalDir})
			if err != nil {
				t.Fatalf("NewFileTaskStore() error = %v", err)
			}
			return s, s.journal
		},
		"ConsoleFileStore": func(t *testing.T, root string, journal *domainjournal.Journal, journalDir string) (closer, *domainjournal.Journal) {
			s, err := NewConsoleFileStore(ConsoleFileStoreOptions{RootDir: root, Persist: true, Journal: journal, JournalDir: journalDir})
			if err != nil {
				t.Fatalf("NewConsoleFileStore() error = %v", err)
			}
			return s, s.journal
		},
	}
	for name, open := range stores {
		t.Run(name+" owns the journal it opened", func(t *testing.T) {
			journalDir := filepath.Join(t.TempDir(), "journal")
			other, err := taskdomain.NewJournal(journalDir)
			if err != nil {
				t.Fatalf("NewJournal() error = %v", err)
			}
			defer func() { _ = other.Close() }()
			store, own := open(t, filepath.Join(t.TempDir(), "tasks"), nil, journalDir)
			if own == other {
				t.Fatal("the store did not open a handle of its own")
			}
			if _, err := own.Append(closeTestEvent("evt_open")); err != nil {
				t.Fatalf("Append() before Close: %v", err)
			}
			for i := 0; i < 2; i++ {
				if err := store.Close(); err != nil {
					t.Fatalf("Close() #%d error = %v", i+1, err)
				}
			}
			if _, err := own.Append(closeTestEvent("evt_closed")); err == nil {
				t.Fatal("the store's own journal handle still appends after Close")
			}
			// The other holder of the same directory is not disturbed.
			if _, err := other.Append(closeTestEvent("evt_other")); err != nil {
				t.Fatalf("Append() on another holder after the store closed: %v", err)
			}
		})
		t.Run(name+" leaves a journal it was handed", func(t *testing.T) {
			journalDir := filepath.Join(t.TempDir(), "journal")
			injected, err := taskdomain.NewJournal(journalDir)
			if err != nil {
				t.Fatalf("NewJournal() error = %v", err)
			}
			defer func() { _ = injected.Close() }()
			store, held := open(t, filepath.Join(t.TempDir(), "tasks"), injected, journalDir)
			if held != injected {
				t.Fatal("the store did not keep the journal it was handed")
			}
			if err := store.Close(); err != nil {
				t.Fatalf("Close() error = %v", err)
			}
			if _, err := injected.Append(closeTestEvent("evt_after")); err != nil {
				t.Fatalf("Append() on the handed journal after the store closed: %v", err)
			}
		})
	}
}

// ApplyConfig opens a journal handle when given only a directory. The handle it replaces is
// closed, and so is the new one when the config is refused.
func TestConsoleFileStoreApplyConfigClosesTheJournalItReplaces(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tasks")
	journalDir := filepath.Join(t.TempDir(), "journal")
	store, err := NewConsoleFileStore(ConsoleFileStoreOptions{RootDir: root, Persist: true, JournalDir: journalDir})
	if err != nil {
		t.Fatalf("NewConsoleFileStore() error = %v", err)
	}
	defer func() { _ = store.Close() }()
	first := store.journal

	if err := store.ApplyConfig(ConsoleFileStoreOptions{RootDir: root, Persist: true, JournalDir: journalDir}); err != nil {
		t.Fatalf("ApplyConfig() error = %v", err)
	}
	second := store.journal
	if second == first {
		t.Fatal("ApplyConfig() kept the old handle; this test expects a new one")
	}
	if _, err := first.Append(closeTestEvent("evt_first")); err == nil {
		t.Fatal("the replaced journal handle was left open")
	}
	if _, err := second.Append(closeTestEvent("evt_second")); err != nil {
		t.Fatalf("Append() on the new handle: %v", err)
	}

	// A journal handed in replaces the store's own, which is closed; the handed one is not the
	// store's to close.
	injected, err := taskdomain.NewJournal(journalDir)
	if err != nil {
		t.Fatalf("NewJournal() error = %v", err)
	}
	defer func() { _ = injected.Close() }()
	if err := store.ApplyConfig(ConsoleFileStoreOptions{RootDir: root, Persist: true, Journal: injected, JournalDir: journalDir}); err != nil {
		t.Fatalf("ApplyConfig(injected) error = %v", err)
	}
	if _, err := second.Append(closeTestEvent("evt_second_again")); err == nil {
		t.Fatal("the store's own handle was left open after a handed journal replaced it")
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := injected.Append(closeTestEvent("evt_injected")); err != nil {
		t.Fatalf("Append() on the handed journal after the store closed: %v", err)
	}
}
