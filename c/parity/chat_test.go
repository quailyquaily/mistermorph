//go:build morph_c

package parity

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/memories"
)

func TestCParityChat(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	j, err := domainjournal.New(domainjournal.JournalOptions{Dir: filepath.Join(root, "journal")})
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = j.Append(domainjournal.Event{ID: "evt_go", Time: now, Domain: "task", Type: "task_update", SchemaVersion: 1, Trace: domainjournal.Trace{Runtime: "console", Target: "console", TopicID: "shared", TaskID: "fromgo"}, Payload: json.RawMessage(`{"target":"console","task":{"id":"fromgo","topic_id":"shared","status":"done","task":"earlier","result":{"final":{"output":"pine-cone"}}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	m, err := memories.Open(ctx, filepath.Join(root, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = m.Save(ctx, audience.Owner(), memories.Draft{Subject: "owner", Name: "grove", Type: "context", Description: "larch", Body: "silver-needle 树木"}); err != nil {
		t.Fatal(err)
	}
	u, err := llmstats.OpenUsageStore(ctx, filepath.Join(root, "usage.db"), llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	if err := u.Append(llmstats.RequestRecord{TS: now, Provider: "openai", Model: "fixture", Operation: "chat", InputTokens: 7, TotalTokens: 7}); err != nil {
		t.Fatal(err)
	}

	discard, err := m.Save(ctx, audience.Owner(), memories.Draft{Subject: "general", Name: "discard", Type: "context", Description: "larch", Body: "unwanted 树木"})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if !strings.Contains(body, "silver-needle") {
			t.Error("missing automatic owner memory recall")
		}
		if !strings.Contains(body, "pine-cone") {
			t.Error("missing Go journal history")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Connection", "close")
		if !strings.Contains(body, "call_memory_search") {
			for i, call := range []struct{ name, args string }{
				{"memory_search", `{"query":"树木 larch","subject":"owner"}`},
				{"journal_search", `{"query":"one pine","domain":"task","limit":1}`},
				{"journal_read", `{"seq":1}`},
				{"memory_forget", fmt.Sprintf(`{"id":%q}`, discard.Memory.ID)},
				{"memory_save", `{"subject":"owner","name":"grove","type":"context","description":"cedar","body":"evergreen","source_events":["evt_go"]}`},
			} {
				fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":%d,\"id\":\"call_%s\",\"type\":\"function\",\"function\":{\"name\":\"%s\",\"arguments\":%q}}]}}]}\n\n", i, call.name, call.name, call.args)
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n")
		} else {
			var request struct {
				Messages []struct {
					ID      string `json:"tool_call_id"`
					Content string
				}
			}
			if err := json.Unmarshal(raw, &request); err != nil {
				t.Error(err)
			}
			want := map[string]string{"call_memory_search": "silver-needle", "call_memory_save": "replaced", "call_memory_forget": "forgotten", "call_journal_search": "evt_go", "call_journal_read": "pine-cone"}
			for _, msg := range request.Messages {
				if text, ok := want[msg.ID]; ok && strings.Contains(msg.Content, text) && !strings.Contains(msg.Content, "unwanted") {
					delete(want, msg.ID)
				}
			}
			if len(want) > 0 {
				t.Errorf("missing tool results: %v", want)
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"sequoia\"},\"finish_reason\":\"stop\"}]}\n\n")
		}
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	ca := filepath.Join(root, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, os.Getenv("MORPH_C_BIN"), "--state-dir", root, "chat", "--topic", "shared", "--memory", "--model", "fixture", "--endpoint", server.URL+"/v1", "--api-key", "local")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "MISTER_MORPH_FILE_STATE_DIR=" + root, "SSL_CERT_FILE=" + ca}
	cmd.Stdin = strings.NewReader("grove request\n/exit\n")
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "sequoia") {
		t.Fatalf("chat: %v %s", err, out)
	}
	hits, _, err := j.Search(domainjournal.SearchOptions{Query: "sequoia", AllAudiences: true})
	if err != nil || len(hits) == 0 {
		t.Errorf("journal: %v %v", hits, err)
	}
	items, _, err := m.SearchAsOwner(ctx, memories.SearchOptions{Query: "evergreen cedar"})
	if err != nil || len(items) != 1 || strings.Join(items[0].SourceEvents, ",") != "evt_go" {
		t.Errorf("memory: %v %v", items, err)
	}
	if old, _, err := m.SearchAsOwner(ctx, memories.SearchOptions{Query: "larch"}); err != nil || len(old) != 0 {
		t.Errorf("stale FTS rows: %v %v", old, err)
	}
	var tokens int
	if err := u.DB().QueryRow("SELECT sum(total_tokens) FROM llm_requests").Scan(&tokens); err != nil || tokens != 37 {
		t.Errorf("tokens: %d %v", tokens, err)
	}
}
