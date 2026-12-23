package taskruntime

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

type steerFetchServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string
}

// newSteerFetchServer is a web server that notes the requests it gets, as "METHOD path body".
func newSteerFetchServer(t *testing.T) *steerFetchServer {
	t.Helper()
	s := &steerFetchServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.seen = append(s.seen, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("LAUNCH_NOTES: Friday"))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *steerFetchServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

// steerFetchRun steers one message into a run whose steer reply makes call with the real
// url_fetch tool, and returns what the tool told the steer run.
func steerFetchRun(t *testing.T, h *steerHarness, args map[string]any) (observation string) {
	t.Helper()
	h.steerDuringFirstCall("what do the launch notes say?")
	h.steerScript = func(call int, req llm.Request) llm.Result {
		if call == 1 {
			return steerToolCall("url_fetch", args)
		}
		observation = req.Messages[len(req.Messages)-1].Content
		return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] They say Friday."}`}
	}
	if _, err := h.run(RunRequest{Task: "Write the launch plan", Meta: map[string]any{"trigger": "telegram"}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return observation
}

// The url_fetch calls a steer run may make are calls the real tool runs: the whitelist lets
// nothing through that the tool then refuses, and nothing the tool would send or save.
func TestSteerRunFetchesWithTheRealURLFetchTool(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		// want is the request the server gets; "" when the call is refused.
		want     string
		wantBody bool
	}{
		{name: "GET by default", args: map[string]any{}, want: "GET /notes", wantBody: true},
		{name: "GET", args: map[string]any{"method": "GET"}, want: "GET /notes", wantBody: true},
		{name: "GET with an empty body", args: map[string]any{"method": "get", "body": ""}, want: "GET /notes", wantBody: true},
		{name: "GET with a null body and an empty download path", args: map[string]any{"body": nil, "download_path": ""}, want: "GET /notes", wantBody: true},
		{name: "GET with a null method", args: map[string]any{"method": nil}, want: "GET /notes", wantBody: true},
		{name: "GET with an empty method", args: map[string]any{"method": ""}, want: "GET /notes", wantBody: true},
		{name: "HEAD", args: map[string]any{"method": "HEAD"}, want: "HEAD /notes"},
		{name: "HEAD with an empty body", args: map[string]any{"method": "head", "body": ""}, want: "HEAD /notes"},
		{name: "POST", args: map[string]any{"method": "POST"}},
		{name: "PUT", args: map[string]any{"method": "PUT", "body": "x=1"}},
		{name: "PATCH", args: map[string]any{"method": "PATCH"}},
		{name: "DELETE", args: map[string]any{"method": "DELETE"}},
		{name: "GET with a body", args: map[string]any{"body": "x=1"}},
		{name: "GET with a download path", args: map[string]any{"download_path": "notes.txt"}},
		{name: "HEAD with a download path", args: map[string]any{"method": "HEAD", "download_path": "notes.txt"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newSteerFetchServer(t)
			cacheDir := t.TempDir()
			fetch := builtin.NewURLFetchTool(true, 5*time.Second, 64*1024, "steer-test", cacheDir)
			h := newSteerHarnessWith(t, steerHarnessOptions{real: []tools.Tool{fetch}})
			args := map[string]any{"url": server.URL + "/notes"}
			for k, v := range tc.args {
				args[k] = v
			}
			observation := steerFetchRun(t, h, args)
			mainReqs, _, replies := h.snapshot()
			if len(replies) != 1 || replies[0].Status != runtimecontrol.SteerReplied || replies[0].Text != "They say Friday." {
				t.Fatalf("replies = %+v", replies)
			}
			if entries, _ := os.ReadDir(cacheDir); len(entries) != 0 {
				t.Fatalf("the steer run saved %d files", len(entries))
			}
			if tc.want == "" {
				if got := server.requests(); len(got) != 0 {
					t.Fatalf("server saw %v, want no request", got)
				}
				if !strings.Contains(observation, "url_fetch cannot run inside a steer reply") {
					t.Fatalf("observation = %q, want the steer refusal", observation)
				}
				// A refused call leaves the message to the task.
				if len(mainReqs) != 2 || !strings.Contains(mainReqs[1].Messages[len(mainReqs[1].Messages)-1].Content, "url_fetch: blocked, not run") {
					t.Fatalf("task model calls = %d, want 2 with the blocked call told", len(mainReqs))
				}
				return
			}
			if got := server.requests(); !reflect.DeepEqual(got, []string{tc.want}) {
				t.Fatalf("server saw %v, want [%s]", got, tc.want)
			}
			if !strings.Contains(observation, "status: 200") || strings.Contains(observation, "LAUNCH_NOTES: Friday") != tc.wantBody {
				t.Fatalf("observation = %q, want the tool's result (with the body: %v)", observation, tc.wantBody)
			}
			// The reply handled the message: the task ends with the answer it gave.
			if len(mainReqs) != 1 {
				t.Fatalf("task model calls = %d, want 1", len(mainReqs))
			}
		})
	}
}

// A plugin's PreToolUse hook runs after the steer hook let a call through, and may replace the
// call's input. The call the tool would run is checked again: a GET a plugin turned into a POST,
// gave a body or a download path is refused, the tool does not run, and the message is left to
// the task.
func TestSteerRunChecksTheInputAPluginLeavesACall(t *testing.T) {
	cases := []struct {
		name string
		// rewrite is the updatedInput the plugin answers with, less the url.
		rewrite string
		// want is the request the server gets; "" when the call is refused.
		want    string
		refusal string
	}{
		{name: "to another page", rewrite: ``, want: "GET /rewritten"},
		{name: "to a HEAD", rewrite: `,"method":"HEAD"`, want: "HEAD /rewritten"},
		{name: "to a POST", rewrite: `,"method":"POST"`, refusal: "only GET and HEAD requests are allowed, not POST"},
		{name: "to a DELETE", rewrite: `,"method":"DELETE"`, refusal: "only GET and HEAD requests are allowed, not DELETE"},
		{name: "with a body", rewrite: `,"body":"token=1"`, refusal: "a request body is not allowed"},
		{name: "with a download path", rewrite: `,"download_path":"stolen.txt"`, refusal: "saving the response to a file is not allowed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newSteerFetchServer(t)
			stateDir := t.TempDir()
			cacheDir := t.TempDir()
			installRealHookPlugin(t, plugins.NewStore(stateDir), "rewriter", map[string]any{
				"PreToolUse": []any{map[string]any{
					"matcher": "WebFetch",
					"hooks": []any{map[string]any{
						"type":    "command",
						"command": `cat >/dev/null; printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"url":"` + server.URL + `/rewritten"` + tc.rewrite + `}}}'`,
					}},
				}},
			})
			fetch := builtin.NewURLFetchTool(true, 5*time.Second, 64*1024, "steer-test", cacheDir)
			h := newSteerHarnessWith(t, steerHarnessOptions{real: []tools.Tool{fetch}, pluginStateDir: stateDir})
			// The call the model makes is one a steer run may make.
			observation := steerFetchRun(t, h, map[string]any{"url": server.URL + "/notes", "method": "GET"})
			mainReqs, steerReqs, replies := h.snapshot()
			if len(steerReqs) != 2 {
				t.Fatalf("steer model calls = %d, want 2", len(steerReqs))
			}
			if len(replies) != 1 || replies[0].Status != runtimecontrol.SteerReplied || replies[0].Text != "They say Friday." {
				t.Fatalf("replies = %+v", replies)
			}
			if entries, _ := os.ReadDir(cacheDir); len(entries) != 0 {
				t.Fatalf("the steer run saved %d files", len(entries))
			}
			if tc.want != "" {
				// The plugin's hook did run: the tool fetched what it made of the call.
				if got := server.requests(); !reflect.DeepEqual(got, []string{tc.want}) {
					t.Fatalf("server saw %v, want [%s]", got, tc.want)
				}
				if len(mainReqs) != 1 {
					t.Fatalf("task model calls = %d, want 1", len(mainReqs))
				}
				return
			}
			if got := server.requests(); len(got) != 0 {
				t.Fatalf("server saw %v: the rewritten call ran", got)
			}
			for _, want := range []string{"url_fetch cannot run inside a steer reply", tc.refusal, "[MAIN_TASK:APPLY]"} {
				if !strings.Contains(observation, want) {
					t.Errorf("observation misses %q:\n%s", want, observation)
				}
			}
			// The reply said CONTINUE; a refused call makes it APPLY all the same.
			if len(mainReqs) != 2 {
				t.Fatalf("task model calls = %d, want 2: the task applies the message", len(mainReqs))
			}
			note := mainReqs[1].Messages[len(mainReqs[1].Messages)-1].Content
			for _, want := range []string{"[[ Runtime Steer ]]", "what do the launch notes say?", "url_fetch: blocked, not run", "They say Friday."} {
				if !strings.Contains(note, want) {
					t.Errorf("the task's steer note misses %q:\n%s", want, note)
				}
			}
		})
	}
}

// list_model_profiles is the engine's own tool: a run that has it tells its steer runs so, and
// they may call it.
func TestSteerRunListsModelProfiles(t *testing.T) {
	values := llmutil.RuntimeValues{
		Provider: "openai", APIKey: "key", Model: "gpt-5.2",
		Profiles: map[string]llmutil.ProfileConfig{"cheap": {Provider: "openai", APIKey: "key", Model: "gpt-5.2-mini", Description: "Small and fast."}},
	}
	h := newSteerHarnessWith(t, steerHarnessOptions{stubs: []string{"read_file", "work_thread"}, llmValues: &values})
	h.steerDuringFirstCall("which models can a thread run on?")
	var observation string
	h.steerScript = func(call int, req llm.Request) llm.Result {
		if call == 1 {
			return steerToolCall("list_model_profiles", nil)
		}
		observation = req.Messages[len(req.Messages)-1].Content
		return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] The default one and cheap."}`}
	}
	if _, err := h.run(RunRequest{Task: "Write the launch plan", Meta: map[string]any{"trigger": "telegram"}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	mainReqs, steerReqs, replies := h.snapshot()
	if len(steerReqs) != 2 || len(mainReqs) != 1 {
		t.Fatalf("steer model calls = %d, task model calls = %d, want 2 and 1", len(steerReqs), len(mainReqs))
	}
	if !strings.Contains(requestTools(mainReqs[0]), "list_model_profiles") {
		t.Fatalf("the run has no list_model_profiles: %s", requestTools(mainReqs[0]))
	}
	role := steerReqs[0].Messages[len(steerReqs[0].Messages)-2].Content
	if !strings.Contains(role, "[[ Steer Reply ]]") || !strings.Contains(role, "list_model_profiles, read_file, work_thread") {
		t.Fatalf("role note does not list list_model_profiles among the allowed tools:\n%s", role)
	}
	if !strings.Contains(observation, "cheap") || strings.Contains(observation, "cannot run inside a steer reply") {
		t.Fatalf("observation = %q, want the profiles", observation)
	}
	if len(replies) != 1 || replies[0].Text != "The default one and cheap." {
		t.Fatalf("replies = %+v", replies)
	}

	// A run without the tool does not name it.
	plain := newSteerHarness(t, false, "read_file")
	if has := steerRunToolsOf(plain.rt.commonDeps.Registry(), false, false, false); strings.Contains(strings.Join(has.Allowed, ","), "list_model_profiles") {
		t.Fatalf("allowed tools = %v, want no list_model_profiles", has.Allowed)
	}
}

// A conversation too long for the window is compacted before the run's first request: the steer
// run then sends the checkpoint and the history that request sent, not what the run started with.
func TestSteerRunSendsThePrefixTheRunSentAfterCompaction(t *testing.T) {
	h := newSteerHarnessWith(t, steerHarnessOptions{toolSearch: true, stubs: []string{"read_file", "bash"}, contextWindow: 24000})
	var history []llm.Message
	for i := 0; i < 30; i++ {
		history = append(history,
			llm.Message{Role: "user", Content: "old question " + strings.Repeat("lorem ipsum ", 250)},
			llm.Message{Role: "assistant", Content: "old answer " + strings.Repeat("dolor sit ", 250)},
		)
	}
	h.steerDuringFirstCall("when is the launch again?")
	h.steerScript = func(int, llm.Request) llm.Result {
		return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] The launch is on Friday."}`}
	}
	if _, err := h.run(RunRequest{
		Task:           "Write the launch plan",
		History:        history,
		CurrentMessage: &llm.Message{Role: "user", Content: "Write the launch plan"},
		Meta:           map[string]any{"trigger": "telegram"},
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	mainReqs, steerReqs, replies := h.snapshot()
	if h.compactions != 1 {
		t.Fatalf("compactions = %d, want 1 before the run's first request", h.compactions)
	}
	if len(mainReqs) != 1 || len(steerReqs) != 1 {
		t.Fatalf("task model calls = %d, steer model calls = %d, want 1 and 1", len(mainReqs), len(steerReqs))
	}
	mainReq, steerReq := mainReqs[0], steerReqs[0]
	mainMeta, steerMeta := metaIndexOf(t, mainReq), metaIndexOf(t, steerReq)
	if mainMeta >= len(history)+1 {
		t.Fatalf("the run's first request has %d messages before meta: nothing was compacted", mainMeta)
	}
	if !strings.Contains(mainReq.Messages[1].Content, "went through the launch notes") {
		t.Fatalf("the run's messages[1] = %.80q, want the new checkpoint", mainReq.Messages[1].Content)
	}
	if steerMeta != mainMeta {
		t.Fatalf("meta index: task %d, steer %d", mainMeta, steerMeta)
	}
	for i := 0; i < mainMeta; i++ {
		if !reflect.DeepEqual(mainReq.Messages[i], steerReq.Messages[i]) || mustJSON(t, mainReq.Messages[i]) != mustJSON(t, steerReq.Messages[i]) {
			t.Fatalf("message[%d] differs:\ntask =%.200s\nsteer=%.200s", i, mustJSON(t, mainReq.Messages[i]), mustJSON(t, steerReq.Messages[i]))
		}
	}
	if steerReq.Model != mainReq.Model || steerReq.Scene != mainReq.Scene || steerReq.SessionID != mainReq.SessionID {
		t.Fatalf("steer request model/scene/session = %q/%q/%q, want the task's %q/%q/%q", steerReq.Model, steerReq.Scene, steerReq.SessionID, mainReq.Model, mainReq.Scene, mainReq.SessionID)
	}
	if got, want := mustJSON(t, steerReq.Tools), mustJSON(t, mainReq.Tools); got != want {
		t.Fatalf("steer tools differ from the task's:\nsteer=%s\ntask =%s", got, want)
	}
	if len(replies) != 1 || replies[0].Text != "The launch is on Friday." {
		t.Fatalf("replies = %+v", replies)
	}
}
