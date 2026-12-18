package consolecmd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/workspace"
)

// A plugin that declares "workspace" is told the workspace of the chat its page is beside, through
// the Console's own routes and a runtime's; one that does not is told nothing.
func TestPluginCanvasWorkspaceContext(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	t.Setenv("HOME", t.TempDir())
	srv, rt := newConsoleRuntimeMountTestServer("/", "fixture")
	state := t.TempDir()
	srv.cfg.stateDir = state
	rt.workspaceStore = workspace.NewStore(filepath.Join(state, "workspace_attachments.json"))
	for name, capabilities := range map[string]string{"board": `"capabilities":["workspace"],`, "notes": ""} {
		root := t.TempDir()
		for file, contents := range map[string]string{
			plugins.NativeManifest: `{"name":"` + name + `",` + capabilities + `"canvas":{"entry":"canvas/index.html"}}`,
			"canvas/index.html":    "<p>Board</p>",
		} {
			path := filepath.Join(root, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := plugins.NewStore(state).Install(t.Context(), plugins.InstallOptions{Source: root}); err != nil {
			t.Fatal(err)
		}
	}

	dirs := map[string]string{"one": t.TempDir(), "two": t.TempDir()}
	for topic, repo := range map[string]string{"one": "alpha", "two": "beta"} {
		dir := dirs[topic]
		for _, args := range [][]string{{"init", "-q", "-b", "trunk"}, {"remote", "add", "origin", "https://example:hunter2@github.com/group/" + repo + ".git"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "PATH=" + os.Getenv("PATH")}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		if _, _, err := rt.workspaceStore.Set(buildConsoleConversationKey(topic), workspace.Attachment{WorkspaceDir: dir}); err != nil {
			t.Fatal(err)
		}
	}
	console := srv.handler()
	daemon := daemonruntime.NewHandler(daemonruntime.RoutesOptions{
		AuthToken: "fixture", AgentSettingsEnabled: true, RuntimePaths: runtimepaths.Paths{StateDir: state},
		Workspace: daemonruntime.WorkspaceRoutes{Get: func(_ context.Context, topic string) (daemonruntime.WorkspaceResolution, error) {
			if topic == "broken" {
				return daemonruntime.WorkspaceResolution{}, errors.New("the store is locked")
			}
			return daemonruntime.WorkspaceResolution{WorkspaceDir: dirs[topic], Source: "attachment"}, nil
		}},
	})
	const canvas = "/settings/plugins/canvas"
	for _, tc := range []struct {
		handler http.Handler
		path    string
		auth    bool
		status  int
		// repo is the repository the answer names; "-" an answer that names no workspace at all.
		repo string
	}{
		{console, "/api" + canvas + "/context?name=board&topic_id=one", false, 200, "group/alpha"},
		{console, "/api" + canvas + "/context?name=board&topic_id=two", false, 200, "group/beta"},
		{console, "/api" + canvas + "/context?name=board&topic_id=unbound", false, 200, ""},
		{console, "/api" + canvas + "/context?name=notes&topic_id=one", false, 403, "-"},
		{console, "/runtime" + canvas + "/context?name=board&topic_id=two", false, 401, "-"},
		{console, "/runtime" + canvas + "/context?name=board&topic_id=two", true, 200, "group/beta"},
		{daemon, canvas + "/context?name=board&topic_id=one", false, 401, "-"},
		{daemon, canvas + "/context?name=board&topic_id=one", true, 200, "group/alpha"},
		{daemon, canvas + "?name=board&topic_id=one", true, 200, "-"},
		{daemon, canvas + "/context?name=board&topic_id=two", true, 200, "group/beta"},
		{daemon, canvas + "/context?name=board", true, 200, ""},
		{daemon, canvas + "/context?name=board&topic_id=broken", true, 503, "-"},
		{daemon, canvas + "?name=notes&topic_id=two", true, 200, "-"},
		{daemon, canvas + "/state?name=board&topic_id=two", true, 200, "-"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.auth {
			req.Header.Set("Authorization", "Bearer fixture")
		}
		rec := httptest.NewRecorder()
		tc.handler.ServeHTTP(rec, req)
		raw := rec.Body.String()
		if rec.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", tc.path, rec.Code, tc.status, raw)
			continue
		}
		var body struct {
			Context *plugins.CanvasContext `json:"context"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		switch tc.repo {
		case "-":
			if body.Context != nil || strings.Contains(raw, dirs["one"]) || strings.Contains(raw, dirs["two"]) || strings.Contains(raw, "github.com") {
				t.Errorf("%s: a workspace in %s", tc.path, raw)
			}
		case "":
			if body.Context == nil || body.Context.Workspace != nil {
				t.Errorf("%s: want a context without a workspace, got %s", tc.path, raw)
			}
		default:
			if body.Context == nil || body.Context.Workspace == nil || body.Context.Workspace.Name != filepath.Base(body.Context.Workspace.Dir) ||
				body.Context.Workspace.Git == nil ||
				*body.Context.Workspace.Git != (plugins.CanvasGit{Host: "github.com", Repo: tc.repo, Branch: "trunk"}) {
				t.Errorf("%s: want %s, got %s", tc.path, tc.repo, raw)
			}
		}
		// The address's user and password never leave the machine.
		if strings.Contains(raw, "example") || strings.Contains(raw, "hunter2") {
			t.Errorf("%s: credentials in %s", tc.path, raw)
		}
	}
}
