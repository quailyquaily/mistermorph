package pluginchannel

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// An approval asked in a group is decided by the member whose message started the task. What
// another member of the same group types ("/deny <id>") or presses, and a press that does not say
// whose it is, is refused and leaves the approval open; then the requester approves it, by a
// press or by the command.
func TestPluginChannelApprovalNeedsRequester(t *testing.T) {
	for _, tc := range []struct{ name, decide string }{
		{name: "requester presses", decide: "press"},
		{name: "requester types", decide: "text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var recMu sync.Mutex
			var events []map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				item := map[string]any{}
				_ = json.Unmarshal(raw, &item)
				item["_path"] = r.URL.Path
				recMu.Lock()
				events = append(events, item)
				recMu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			}))
			defer srv.Close()

			manifest := `{
  "name": "mock-approval-chan",
  "description": "Mock channel with approvals",
  "channel": {
    "id": "mock_appr",
    "entry": "channel.js",
    "contact_prefixes": ["mock_appr:", "mock_appr_user:"],
    "group_trigger_default": "strict",
    "capabilities": ["dm", "group", "approvals"]
  }
}`
			plugin, _ := writeTestPlugin(t, manifest, map[string]string{
				"channel.js": `
let seq = 1;
async function post(host, path, body) {
  await host.fetch(host.config.url + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}
function say(host, senderId, text) {
  return host.deliver({ chatId: "g-1", chatType: "group", messageId: "in-" + (seq++), senderId, senderName: senderId, text, mentionedSelf: true });
}
async function press(host, approvalId, userId, approved) {
  let refusal = "";
  try {
    await host.deliverApproval({ approvalId, userId, chatId: "g-1", approved });
  } catch (err) {
    refusal = String((err && err.message) || err);
  }
  await post(host, "/press", { userId, approved, refusal });
}

export default {
  async run(host) {
    host.setStatus({ state: "online" });
    await say(host, "u-ann", "run guarded curl");
    while (true) await host.sleep(200);
  },
  async sendText(host, req) {
    await post(host, "/sendText", req);
    return { messageId: "out-" + (seq++) };
  },
  async sendApproval(host, req) {
    await post(host, "/sendApproval", req);
    const id = req.approvalId;
    setTimeout(async () => {
      // Bob, in the same group, types the command and presses both buttons.
      await say(host, "u-bob", "/deny " + id);
      await say(host, "u-bob", "/approve " + id);
      await press(host, id, "u-bob", false);
      await press(host, id, "u-bob", true);
      // A press that does not say who pressed.
      await press(host, id, "", true);
      await post(host, "/othersDone", {});
      // Ann asked.
      if (host.config.decide === "press") await press(host, id, "u-ann", true);
      else await say(host, "u-ann", "/approve " + id);
    }, 20);
    return { messageId: "appr-" + (seq++) };
  },
  async updateApproval(host, req) {
    await post(host, "/updateApproval", req);
  },
};
`,
			})

			stateDir, cacheDir := t.TempDir(), t.TempDir()
			guardDir := filepath.Join(stateDir, "guard")
			_ = os.MkdirAll(guardDir, 0o755)
			approvalStore, err := guard.NewFileApprovalStore(filepath.Join(guardDir, "approvals.json"), filepath.Join(guardDir, "locks"))
			if err != nil {
				t.Fatal(err)
			}
			g := guard.New(guard.Config{Enabled: true, Approvals: guard.ApprovalsConfig{Enabled: true}}, nil, approvalStore)
			logs := &syncBuffer{}
			logger := slog.New(slog.NewTextHandler(logs, nil))
			deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
				Logger:          func() (*slog.Logger, error) { return logger, nil },
				LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
				ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
				CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return &mixinTestLLM{}, nil },
				Registry: func() *tools.Registry {
					reg := tools.NewRegistry()
					reg.Register(stubGuardedBashTool{})
					return reg
				},
				Guard: func(*slog.Logger) (*guard.Guard, error) { return g, nil },
				PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
					return agent.DefaultPromptSpec(), nil, nil
				},
				RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": stateDir, "file_cache_dir": cacheDir}),
			}}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, deps, RunOptions{
					Plugin:       plugin,
					Config:       map[string]any{"url": srv.URL, "decide": tc.decide},
					FileCacheDir: cacheDir,
				})
			}()
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Errorf("Run returned %v", err)
				}
			}()

			snapshot := func() []map[string]any {
				recMu.Lock()
				defer recMu.Unlock()
				return append([]map[string]any(nil), events...)
			}
			waitFor := func(what string, ok func([]map[string]any) bool) {
				t.Helper()
				deadline := time.Now().Add(15 * time.Second)
				for time.Now().Before(deadline) {
					if ok(snapshot()) {
						return
					}
					time.Sleep(15 * time.Millisecond)
				}
				t.Fatalf("timed out waiting for %s\nevents: %+v\nlogs:\n%s", what, snapshot(), logs.String())
			}
			texts := func(evs []map[string]any, containing string) int {
				n := 0
				for _, ev := range evs {
					if ev["_path"] == "/sendText" && strings.Contains(asStr(ev["text"]), containing) {
						n++
					}
				}
				return n
			}
			const refusal = "only the person who asked for the task can approve or deny it"

			waitFor("the others' attempts", func(evs []map[string]any) bool {
				for _, ev := range evs {
					if ev["_path"] == "/othersDone" {
						return true
					}
				}
				return false
			})
			// What happened before the requester decided.
			evs := snapshot()
			for i, ev := range evs {
				if ev["_path"] == "/othersDone" {
					evs = evs[:i]
					break
				}
			}
			if n := texts(evs, "Approval failed: "+refusal); n != 2 {
				t.Fatalf("Bob's commands were refused %d times, want 2: %+v", n, evs)
			}
			presses := 0
			for _, ev := range evs {
				if ev["_path"] != "/press" {
					continue
				}
				presses++
				if !strings.Contains(asStr(ev["refusal"]), refusal) {
					t.Fatalf("a press that was not the requester's was taken: %+v", ev)
				}
			}
			if presses != 3 {
				t.Fatalf("%d presses were answered, want 3: %+v", presses, evs)
			}
			for _, ev := range evs {
				if ev["_path"] == "/updateApproval" || texts([]map[string]any{ev}, "Approval denied") > 0 || texts([]map[string]any{ev}, "Approved.") > 0 || texts([]map[string]any{ev}, "approved command finished") > 0 {
					t.Fatalf("the approval was decided by somebody who did not ask: %+v", ev)
				}
			}

			// It stayed open: the requester's approval resumes the task.
			waitFor("the approved command", func(evs []map[string]any) bool { return texts(evs, "approved command finished") == 1 })
			evs = snapshot()
			approvedUpdates := 0
			for _, ev := range evs {
				if ev["_path"] == "/updateApproval" {
					if ev["approved"] != true || ev["actor"] != "mock_appr_user:u-ann" {
						t.Fatalf("approval outcome = %+v", ev)
					}
					approvedUpdates++
				}
				if ev["_path"] == "/press" && ev["userId"] == "u-ann" && asStr(ev["refusal"]) != "" {
					t.Fatalf("the requester's press was refused: %+v", ev)
				}
			}
			if approvedUpdates != 1 {
				t.Fatalf("the approval was updated %d times, want 1: %+v", approvedUpdates, evs)
			}
		})
	}
}
