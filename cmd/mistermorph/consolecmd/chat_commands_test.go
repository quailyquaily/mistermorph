package consolecmd

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

func TestSharedChatProjectGuideCommands(t *testing.T) {
	a, b, provider, dir := newSharedTopicsAcceptance(t)
	init := a.submit("", "/INIT", dir)
	a.wait(init.ID, daemonruntime.TaskDone)
	path := filepath.Join(dir, "AGENTS.md")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "acceptance-answer\n" {
		t.Fatalf("/init did not write its workspace guide: %q %v", data, err)
	}
	calls := len(provider.snapshot())
	read := b.submit(init.TopicID, "/init", "")
	result := b.wait(read.ID, daemonruntime.TaskDone)
	if !strings.Contains(chathistory.TaskReplyText(result), "acceptance-answer") || len(provider.snapshot()) != calls {
		t.Fatal("/init did not read the existing guide")
	}
	if err := os.WriteFile(path, []byte("old guide"), 0600); err != nil {
		t.Fatal(err)
	}
	update := a.submit(init.TopicID, "/update ignored-argument", "")
	a.wait(update.ID, daemonruntime.TaskDone)
	data, err = os.ReadFile(path)
	if err != nil || string(data) != "acceptance-answer\n" {
		t.Fatalf("/update did not replace the guide: %q %v", data, err)
	}
}

func TestSharedChatClearClearsContextAcrossClients(t *testing.T) {
	for _, command := range []string{"/clear", "/CLEAR", "/RESET"} {
		t.Run(command, func(t *testing.T) {
			a, b, provider, _ := newSharedTopicsAcceptance(t)
			first := a.submit("", "before-clear-marker", "")
			a.wait(first.ID, daemonruntime.TaskDone)
			compact := a.submit(first.TopicID, "/ctx compact", "")
			compactDone := a.wait(compact.ID, daemonruntime.TaskDone)
			resMap, _ := compactDone.Result.(map[string]any)
			if cpText, _ := resMap["context_checkpoint"].(string); !strings.Contains(cpText, "acceptance-checkpoint-summary") || strings.Contains(cpText, "<context_checkpoint>") {
				t.Fatalf("compact result context_checkpoint = %q, want unwrapped summary", cpText)
			}
			cleared := b.submit(first.TopicID, command, "")
			result := b.wait(cleared.ID, daemonruntime.TaskDone)
			if !strings.Contains(chathistory.TaskReplyText(result), "Session reset") {
				t.Fatalf("%s was not handled: %+v", command, result)
			}
			next := b.submit(first.TopicID, "after-clear-marker", "")
			b.wait(next.ID, daemonruntime.TaskDone)
			requests := provider.snapshot()
			raw, _ := json.Marshal(requests[len(requests)-1].Messages)
			if strings.Contains(string(raw), "before-clear-marker") || strings.Contains(string(raw), "acceptance-checkpoint-summary") {
				t.Fatalf("%s restored stale context: %s", command, raw)
			}
			// The conversation is gone for every client, not only for the model: the cleared
			// messages are no longer there, the command and what came after it are, and the topic stays.
			for _, id := range []string{first.ID, compact.ID} {
				if status := a.request("GET", "/tasks/"+id, nil, nil); status != http.StatusNotFound {
					t.Fatalf("%s left task %s readable: HTTP %d", command, id, status)
				}
			}
			var list struct {
				Items []daemonruntime.TaskInfo `json:"items"`
			}
			a.ok("GET", "/tasks?limit=50&topic_id="+first.TopicID, nil, &list)
			var texts []string
			for _, item := range list.Items {
				texts = append(texts, item.Task)
			}
			if len(texts) != 2 || texts[0] != "after-clear-marker" || texts[1] != command {
				t.Fatalf("%s left history %v", command, texts)
			}
			var topic daemonruntime.TopicInfo
			a.ok("GET", "/topics/"+first.TopicID, nil, &topic)
			if topic.ID != first.TopicID || topic.DeletedAt != nil {
				t.Fatalf("%s changed the topic: %+v", command, topic)
			}
		})
	}
}

// An incognito topic over the real runtime: it runs, shows in the Console's topic list as such,
// writes nothing of what was said under the runtime's directories, and is gone once left.
func TestIncognitoTopicIsKeptOutOfTheStateAndErasedOnLeaving(t *testing.T) {
	stateDir, otherDir := t.TempDir(), t.TempDir()
	a, b, provider, _ := newSharedTopicsAcceptanceIn(t, stateDir, otherDir)
	const secret = "incognito-secret-marker"
	var first daemonruntime.SubmitTaskResponse
	a.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{Task: secret, Incognito: true}, &first)
	if first.ID == "" || first.TopicID == "" {
		t.Fatalf("missing server IDs: %+v", first)
	}
	a.wait(first.ID, daemonruntime.TaskDone)
	second := b.submit(first.TopicID, "incognito-second-marker", "")
	b.wait(second.ID, daemonruntime.TaskDone)

	// The second message's prompt has the first: the history is there while the topic lives.
	requests := provider.snapshot()
	if raw, _ := json.Marshal(requests[len(requests)-1].Messages); !strings.Contains(string(raw), secret) {
		t.Fatalf("the incognito topic lost its own history: %s", raw)
	}
	var topic daemonruntime.TopicInfo
	b.ok("GET", "/topics/"+first.TopicID, nil, &topic)
	if !topic.Incognito || topic.Title != consoleIncognitoTopicTitle {
		t.Fatalf("topic = %+v", topic)
	}
	var topics struct {
		Items []daemonruntime.TopicInfo `json:"items"`
	}
	b.ok("GET", "/topics?limit=50", nil, &topics)
	listed := false
	for _, item := range topics.Items {
		listed = listed || (item.ID == first.TopicID && item.Incognito)
	}
	if !listed {
		t.Fatalf("the Console's topic list is without the incognito topic: %+v", topics.Items)
	}

	// Nothing said in it is in any file the runtime wrote (the journal, snapshots, projections).
	for _, dir := range []string{stateDir, otherDir} {
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			// The context checkpoint of a live conversation is its own, and goes when it is left.
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			for _, marker := range []string{secret, "incognito-second-marker"} {
				if bytes.Contains(data, []byte(marker)) {
					t.Errorf("%s holds %q", path, marker)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// Leaving erases it.
	a.ok("DELETE", "/topics/"+first.TopicID, nil, nil)
	for _, path := range []string{"/topics/" + first.TopicID, "/tasks/" + first.ID, "/tasks/" + second.ID} {
		if status := b.request("GET", path, nil, nil); status != http.StatusNotFound {
			t.Fatalf("GET %s after leaving: HTTP %d", path, status)
		}
	}
}
