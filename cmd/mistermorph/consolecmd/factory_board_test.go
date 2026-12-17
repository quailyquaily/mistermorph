package consolecmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestFactoryCanvasWorkspace(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	srv, rt := newConsoleRuntimeMountTestServer("/", "fixture")
	state := t.TempDir()
	srv.cfg.stateDir = state
	rt.workspaceStore = workspace.NewStore(filepath.Join(state, "workspace_attachments.json"))
	for _, name := range []string{"factory", "notes"} {
		root := t.TempDir()
		for file, contents := range map[string]string{
			plugins.NativeManifest: `{"name":"` + name + `","canvas":{"entry":"canvas/index.html"}}`,
			"canvas/index.html":    "<p>Board</p>",
			"canvas/state.json":    `{"repos":[{"repo":"Group/Alpha"},{"repo":"Group/Beta"}]}`,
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
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://example@github.com/group/" + repo + ".git"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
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
			return daemonruntime.WorkspaceResolution{WorkspaceDir: dirs[topic]}, nil
		}},
	})
	const canvas = "/settings/plugins/canvas"
	for _, tc := range []struct {
		handler http.Handler
		path    string
		auth    bool
		status  int
		want    string
	}{
		{console, "/api" + canvas + "?name=factory&topic_id=one", false, 200, "Group/Alpha"},
		{console, "/api" + canvas + "?name=factory&topic_id=two", false, 200, "Group/Beta"},
		{console, "/api" + canvas + "?name=factory&topic_id=one", false, 200, "Group/Alpha"},
		{console, "/runtime" + canvas + "?name=factory&topic_id=two", false, 401, ""},
		{console, "/runtime" + canvas + "?name=factory&topic_id=two", true, 200, "Group/Beta"},
		{daemon, canvas + "?name=factory&topic_id=one", false, 401, ""},
		{daemon, canvas + "?name=factory&topic_id=one", true, 200, "Group/Alpha"},
		{daemon, canvas + "?name=factory", true, 200, ""},
		{daemon, canvas + "?name=notes&topic_id=two", true, 200, ""},
		{daemon, canvas + "/state?name=factory&topic_id=two", true, 200, ""},
		{daemon, canvas + "?name=factory&topic_id=unknown&workspace_dir=" + url.QueryEscape(dirs["one"]), true, 200, ""},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.auth {
			req.Header.Set("Authorization", "Bearer fixture")
		}
		rec := httptest.NewRecorder()
		tc.handler.ServeHTTP(rec, req)
		var view plugins.CanvasView
		if rec.Code != tc.status || (rec.Code == 200 && (json.Unmarshal(rec.Body.Bytes(), &view) != nil || view.InitialRepo != tc.want)) {
			t.Errorf("%s: status %d, repo %q, want %d %q", tc.path, rec.Code, view.InitialRepo, tc.status, tc.want)
		}
		for _, private := range []string{dirs["one"], dirs["two"], "github.com", "example@"} {
			if strings.Contains(rec.Body.String(), private) {
				t.Error("canvas response exposed workspace details")
			}
		}
	}
}
