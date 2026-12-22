package daemonruntime

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestConsoleFileStoreCoderTopicPersistenceAndReplay(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	journalDir := filepath.Join(tmp, "journal")
	projPath := filepath.Join(tmp, "topics.json")
	rootDir := filepath.Join(tmp, "tasks")

	openStore := func() *ConsoleFileStore {
		t.Helper()
		store, err := NewConsoleFileStore(ConsoleFileStoreOptions{
			RootDir:              rootDir,
			Persist:              true,
			JournalDir:           journalDir,
			TopicsProjectionPath: projPath,
		})
		if err != nil {
			t.Fatalf("NewConsoleFileStore() error = %v", err)
		}
		return store
	}

	store := openStore()
	if _, err := store.CreateCoderTopic("Bad", "", "", TopicCoder{Backend: "unknown"}); err == nil {
		t.Fatal("CreateCoderTopic(unknown) succeeded, want error")
	}

	created, err := store.CreateCoderTopic("Fix auth", ConsoleSoloTopicID, "", TopicCoder{
		Backend:         "CLAUDE",
		WorkspaceDir:    "/tmp/work",
		BypassApprovals: false,
	})
	if err != nil {
		t.Fatalf("CreateCoderTopic() error = %v", err)
	}
	if created.Coder == nil || created.Coder.Backend != "claude" || created.Coder.WorkspaceDir != "/tmp/work" || created.Coder.BypassApprovals {
		t.Fatalf("created.Coder = %+v, want claude /tmp/work bypass=false", created.Coder)
	}
	if created.StartedFrom != ConsoleSoloTopicID {
		t.Fatalf("created.StartedFrom = %q, want %q", created.StartedFrom, ConsoleSoloTopicID)
	}

	updated, err := store.UpdateTopicCoder(created.ID, func(c *TopicCoder) error {
		c.SessionID = "sess-42"
		c.BypassApprovals = true
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateTopicCoder() error = %v", err)
	}
	if updated.Coder == nil || updated.Coder.SessionID != "sess-42" || !updated.Coder.BypassApprovals {
		t.Fatalf("updated.Coder = %+v, want sess-42 bypass=true", updated.Coder)
	}

	// Reload from projection + journal.
	reloaded := openStore()
	got, ok := reloaded.GetTopic(created.ID)
	if !ok || got == nil || got.Coder == nil {
		t.Fatalf("reloaded.GetTopic(%q) = %+v, %v", created.ID, got, ok)
	}
	if got.Coder.Backend != "claude" || got.Coder.WorkspaceDir != "/tmp/work" || got.Coder.SessionID != "sess-42" || !got.Coder.BypassApprovals {
		t.Fatalf("reloaded Coder = %+v", got.Coder)
	}
}

func TestUpdateTopicCoderRoute(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	store, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: filepath.Join(tmp, "tasks"),
	})
	if err != nil {
		t.Fatalf("NewConsoleFileStore() error = %v", err)
	}

	topic, err := store.CreateCoderTopic("Codex session", "", "", TopicCoder{
		Backend:      "codex",
		WorkspaceDir: tmp,
		SessionID:    "thr-1",
	})
	if err != nil {
		t.Fatalf("CreateCoderTopic() error = %v", err)
	}

	handler := NewHandler(RoutesOptions{
		Mode:      "console",
		AuthToken: "secret",
		TaskTopic: TaskTopicRoutes{
			TaskReader:  store,
			TopicReader: store,
			UpdateTopicCoder: func(id string, req UpdateTopicCoderRequest) (TopicInfo, error) {
				return store.UpdateTopicCoder(id, func(c *TopicCoder) error {
					if req.BypassApprovals != nil {
						c.BypassApprovals = *req.BypassApprovals
					}
					if req.ResetSession {
						c.SessionID = ""
					}
					return nil
				})
			},
		},
	})

	bypass := true
	body, _ := json.Marshal(UpdateTopicCoderRequest{
		BypassApprovals: &bypass,
		ResetSession:    true,
	})
	req := httptest.NewRequest(http.MethodPut, "/topics/"+topic.ID+"/coder", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /topics/{id}/coder status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got TopicInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Coder == nil || !got.Coder.BypassApprovals || got.Coder.SessionID != "" {
		t.Fatalf("got.Coder = %+v, want bypass=true session_id=\"\"", got.Coder)
	}
}

// A coder topic keeps whether a role was chosen for it: over a session change, and over a restart
// that reads the journal back. What the caller puts in the field itself is not used.
func TestConsoleFileStoreCoderTopicKeepsRoleGiven(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	openStore := func() *ConsoleFileStore {
		t.Helper()
		store, err := NewConsoleFileStore(ConsoleFileStoreOptions{
			RootDir:              filepath.Join(tmp, "tasks"),
			Persist:              true,
			JournalDir:           filepath.Join(tmp, "journal"),
			TopicsProjectionPath: filepath.Join(tmp, "topics.json"),
		})
		if err != nil {
			t.Fatalf("NewConsoleFileStore() error = %v", err)
		}
		return store
	}

	store := openStore()
	chosen, err := store.CreateCoderTopic("With a role", ConsoleSoloTopicID, "builder", TopicCoder{Backend: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := store.CreateCoderTopic("Plain", "", "", TopicCoder{Backend: "codex", RoleGiven: true})
	if err != nil {
		t.Fatal(err)
	}
	if chosen.Coder == nil || !chosen.Coder.RoleGiven || plain.Coder == nil || plain.Coder.RoleGiven {
		t.Fatalf("created: chosen = %+v, plain = %+v", chosen.Coder, plain.Coder)
	}
	if _, err := store.UpdateTopicCoder(chosen.ID, func(c *TopicCoder) error {
		c.SessionID = "sess-1"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	reopened := openStore()
	got, ok := reopened.GetTopic(chosen.ID)
	if !ok || got.Coder == nil || !got.Coder.RoleGiven || got.Coder.SessionID != "sess-1" {
		t.Fatalf("reopened chosen = %+v", got.Coder)
	}
	if got, ok := reopened.GetTopic(plain.ID); !ok || got.Coder == nil || got.Coder.RoleGiven {
		t.Fatalf("reopened plain = %+v", got.Coder)
	}
}
