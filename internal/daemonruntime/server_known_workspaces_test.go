package daemonruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKnownWorkspacesRoute(t *testing.T) {
	t.Parallel()
	var calls []string
	change := func(op string) WorkspaceKnownChangeFunc {
		return func(_ context.Context, dir string) (KnownWorkspaceChange, error) {
			calls = append(calls, op+" "+dir)
			switch dir {
			case "/bad":
				return KnownWorkspaceChange{}, BadRequest("workspace dir does not exist: /bad")
			case "/broken":
				return KnownWorkspaceChange{}, errors.New("the database is away")
			}
			return KnownWorkspaceChange{Path: dir, Changed: true, Workspaces: []KnownWorkspace{{Path: dir, Display: dir, Kinds: []string{KnownWorkspaceRecent}}}}, nil
		}
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "console", AuthToken: "token", Workspace: WorkspaceRoutes{
		Known:    func(context.Context) ([]KnownWorkspace, error) { return nil, nil },
		Remember: change("remember"),
		Forget:   change("forget"),
	}})
	bare := http.NewServeMux()
	RegisterRoutes(bare, RoutesOptions{Mode: "telegram", AuthToken: "token"})

	for _, c := range []struct {
		name, method, target, body, token string
		bare                              bool
		status                            int
		want, call                        string
	}{
		{name: "an empty list", method: "GET", target: "/workspace/known", token: "token", status: 200, want: `{"workspaces":[]}`},
		{name: "remember", method: "POST", target: "/workspace/known", body: `{"path":" /repo "}`, token: "token", status: 200, want: `"changed":true`, call: "remember /repo"},
		{name: "forget", method: "DELETE", target: "/workspace/known?path=%2Fmy%20repo", token: "token", status: 200, want: `"path":"/my repo"`, call: "forget /my repo"},
		{name: "a refused folder", method: "POST", target: "/workspace/known", body: `{"path":"/bad"}`, token: "token", status: 400, want: "does not exist", call: "remember /bad"},
		{name: "a failure", method: "DELETE", target: "/workspace/known?path=/broken", token: "token", status: 503, want: "database is away", call: "forget /broken"},
		{name: "no path to remember", method: "POST", target: "/workspace/known", body: `{}`, token: "token", status: 400, want: "path is required"},
		{name: "no path to forget", method: "DELETE", target: "/workspace/known", token: "token", status: 400, want: "path is required"},
		{name: "not json", method: "POST", target: "/workspace/known", body: `{`, token: "token", status: 400, want: "invalid json"},
		{name: "another method", method: "PUT", target: "/workspace/known", body: `{"path":"/repo"}`, token: "token", status: 405},
		{name: "unauthorized", method: "GET", target: "/workspace/known", status: 401},
		{name: "unauthorized to remember", method: "POST", target: "/workspace/known", body: `{"path":"/repo"}`, token: "other", status: 401},
		{name: "unauthorized to forget", method: "DELETE", target: "/workspace/known?path=/repo", status: 401},
		{name: "a runtime without it", bare: true, method: "GET", target: "/workspace/known", token: "token", status: 503},
		{name: "a runtime without it to remember", bare: true, method: "POST", target: "/workspace/known", body: `{"path":"/repo"}`, token: "token", status: 503},
		{name: "a runtime without it to forget", bare: true, method: "DELETE", target: "/workspace/known?path=/repo", token: "token", status: 503},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls = nil
			req := httptest.NewRequest(c.method, c.target, strings.NewReader(c.body))
			if c.token != "" {
				req.Header.Set("Authorization", "Bearer "+c.token)
			}
			rec := httptest.NewRecorder()
			handler := http.Handler(mux)
			if c.bare {
				handler = bare
			}
			handler.ServeHTTP(rec, req)
			if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.want) {
				t.Fatalf("%d %s, want %d %q", rec.Code, rec.Body.String(), c.status, c.want)
			}
			if c.status == 200 && !json.Valid(rec.Body.Bytes()) {
				t.Fatalf("body = %s", rec.Body.String())
			}
			if got := strings.Join(calls, ","); got != c.call {
				t.Fatalf("calls = %q, want %q", got, c.call)
			}
		})
	}
}
