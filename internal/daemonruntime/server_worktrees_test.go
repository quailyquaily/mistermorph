package daemonruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkspaceWorktreesRoutes(t *testing.T) {
	t.Parallel()

	var calls []string
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{
		Mode:      "console",
		AuthToken: "token",
		Workspace: WorkspaceRoutes{
			WorktreesList: func(context.Context) ([]ManagedWorktree, error) {
				calls = append(calls, "list")
				return []ManagedWorktree{
					{
						ID:           "repo-1a2b3c4d",
						RepoRoot:     "/repo",
						WorktreeDir:  "/state/worktrees/repo-1a2b3c4d",
						WorkspaceDir: "/state/worktrees/repo-1a2b3c4d",
						Branch:       "morph/repo-1a2b3c4d",
						BaseRef:      "HEAD",
						BaseSHA:      "deadbeef",
						OriginScope:  "runtime:http",
						Blockers:     []string{"dirty"},
					},
				}, nil
			},
			WorktreesCreate: func(_ context.Context, req CreateWorktreeRequest) (ManagedWorktree, error) {
				calls = append(calls, fmt.Sprintf("create:%s:%s:%s:untrusted=%v:%s", req.WorkspaceDir, req.Title, req.BaseRef, req.Untrusted, req.UntrustedSource))
				if req.WorkspaceDir == "/bad" {
					return ManagedWorktree{}, BadRequest("workspace dir does not exist: /bad")
				}
				return ManagedWorktree{
					ID:              "repo-99887766",
					RepoRoot:        req.WorkspaceDir,
					WorktreeDir:     "/state/worktrees/repo-99887766",
					WorkspaceDir:    "/state/worktrees/repo-99887766",
					Branch:          "morph/test-99887766",
					BaseRef:         "HEAD",
					BaseSHA:         "cafebabe",
					OriginScope:     "runtime:http",
					Untrusted:       req.Untrusted,
					UntrustedSource: req.UntrustedSource,
				}, nil
			},
			WorktreesTrust: func(_ context.Context, id string) (ManagedWorktree, error) {
				calls = append(calls, "trust:"+id)
				switch id {
				case "missing":
					return ManagedWorktree{}, NotFound("worktree \"missing\" is not a managed worktree")
				case "broken":
					return ManagedWorktree{}, errors.New("storage offline")
				default:
					return ManagedWorktree{
						ID:           id,
						RepoRoot:     "/repo",
						WorktreeDir:  "/state/worktrees/" + id,
						WorkspaceDir: "/state/worktrees/" + id,
						Branch:       "morph/" + id,
						BaseRef:      "HEAD",
						BaseSHA:      "deadbeef",
						OriginScope:  "runtime:http",
					}, nil
				}
			},
			WorktreesRemove: func(_ context.Context, id string, force bool) error {
				calls = append(calls, fmt.Sprintf("remove:%s:force=%v", id, force))
				switch {
				case id == "missing":
					return BadRequest("worktree \"missing\" is not a managed worktree")
				case id == "broken":
					return errors.New("storage offline")
				case id == "dirty-wt" && !force:
					return fmt.Errorf("%w: blocked by dirty", ErrWorktreeBlocked)
				default:
					return nil
				}
			},
		},
	})

	bare := http.NewServeMux()
	RegisterRoutes(bare, RoutesOptions{Mode: "telegram", AuthToken: "token"})

	cases := []struct {
		name, method, target, body, token string
		bare                              bool
		status                            int
		want, call                        string
	}{
		{
			name:   "list worktrees",
			method: "GET",
			target: "/workspace/worktrees",
			token:  "token",
			status: http.StatusOK,
			want:   `"id":"repo-1a2b3c4d"`,
			call:   "list",
		},
		{
			name:   "create worktree",
			method: "POST",
			target: "/workspace/worktrees",
			body:   `{"workspace_dir":" /repo ","title":" Feature ","base_ref":" main "}`,
			token:  "token",
			status: http.StatusCreated,
			want:   `"id":"repo-99887766"`,
			call:   "create:/repo:Feature:main:untrusted=false:",
		},
		{
			name:   "create untrusted worktree",
			method: "POST",
			target: "/workspace/worktrees",
			body:   `{"workspace_dir":"/repo","untrusted":true,"untrusted_source":" pr:42 "}`,
			token:  "token",
			status: http.StatusCreated,
			want:   `"untrusted":true,"untrusted_source":"pr:42"`,
			call:   "create:/repo:::untrusted=true:pr:42",
		},
		{
			name:   "create bad dir 400",
			method: "POST",
			target: "/workspace/worktrees",
			body:   `{"workspace_dir":"/bad"}`,
			token:  "token",
			status: http.StatusBadRequest,
			want:   "does not exist",
			call:   "create:/bad:::untrusted=false:",
		},
		{
			name:   "create missing workspace_dir 400",
			method: "POST",
			target: "/workspace/worktrees",
			body:   `{"title":"x"}`,
			token:  "token",
			status: http.StatusBadRequest,
			want:   "workspace_dir is required",
		},
		{
			name:   "create invalid json 400",
			method: "POST",
			target: "/workspace/worktrees",
			body:   `{`,
			token:  "token",
			status: http.StatusBadRequest,
			want:   "invalid json",
		},
		{
			name:   "delete blocked 409",
			method: "DELETE",
			target: "/workspace/worktrees/dirty-wt",
			token:  "token",
			status: http.StatusConflict,
			want:   "blocked by dirty",
			call:   "remove:dirty-wt:force=false",
		},
		{
			name:   "delete force 200",
			method: "DELETE",
			target: "/workspace/worktrees/dirty-wt?force=true",
			token:  "token",
			status: http.StatusOK,
			want:   `"ok":true`,
			call:   "remove:dirty-wt:force=true",
		},
		{
			name:   "delete unknown 400",
			method: "DELETE",
			target: "/workspace/worktrees/missing",
			token:  "token",
			status: http.StatusBadRequest,
			want:   "not a managed worktree",
			call:   "remove:missing:force=false",
		},
		{
			name:   "delete internal failure 503",
			method: "DELETE",
			target: "/workspace/worktrees/broken",
			token:  "token",
			status: http.StatusServiceUnavailable,
			want:   "storage offline",
			call:   "remove:broken:force=false",
		},
		{
			name:   "method not allowed on collection",
			method: "PUT",
			target: "/workspace/worktrees",
			token:  "token",
			status: http.StatusMethodNotAllowed,
		},
		{
			name:   "method not allowed on item",
			method: "GET",
			target: "/workspace/worktrees/repo-1a2b3c4d",
			token:  "token",
			status: http.StatusMethodNotAllowed,
		},
		{
			name:   "unauthorized list",
			method: "GET",
			target: "/workspace/worktrees",
			status: http.StatusUnauthorized,
		},
		{
			name:   "unauthorized create",
			method: "POST",
			target: "/workspace/worktrees",
			body:   `{"workspace_dir":"/repo"}`,
			token:  "wrong",
			status: http.StatusUnauthorized,
		},
		{
			name:   "unauthorized delete",
			method: "DELETE",
			target: "/workspace/worktrees/repo-1a2b3c4d",
			status: http.StatusUnauthorized,
		},
		{
			name:   "nil list 503",
			bare:   true,
			method: "GET",
			target: "/workspace/worktrees",
			token:  "token",
			status: http.StatusServiceUnavailable,
		},
		{
			name:   "nil create 503",
			bare:   true,
			method: "POST",
			target: "/workspace/worktrees",
			body:   `{"workspace_dir":"/repo"}`,
			token:  "token",
			status: http.StatusServiceUnavailable,
		},
		{
			name:   "nil delete 503",
			bare:   true,
			method: "DELETE",
			target: "/workspace/worktrees/repo-1a2b3c4d",
			token:  "token",
			status: http.StatusServiceUnavailable,
		},
		{
			name:   "trust worktree 200",
			method: "POST",
			target: "/workspace/worktrees/repo-1a2b3c4d/trust",
			token:  "token",
			status: http.StatusOK,
			want:   `"id":"repo-1a2b3c4d"`,
			call:   "trust:repo-1a2b3c4d",
		},
		{
			name:   "trust unknown worktree 404",
			method: "POST",
			target: "/workspace/worktrees/missing/trust",
			token:  "token",
			status: http.StatusNotFound,
			want:   "not a managed worktree",
			call:   "trust:missing",
		},
		{
			name:   "trust internal failure 503",
			method: "POST",
			target: "/workspace/worktrees/broken/trust",
			token:  "token",
			status: http.StatusServiceUnavailable,
			want:   "storage offline",
			call:   "trust:broken",
		},
		{
			name:   "trust nested slash id 400",
			method: "POST",
			target: "/workspace/worktrees/nested/id/trust",
			token:  "token",
			status: http.StatusBadRequest,
			want:   "worktree id is required",
		},
		{
			name:   "trust method not allowed 405",
			method: "GET",
			target: "/workspace/worktrees/repo-1a2b3c4d/trust",
			token:  "token",
			status: http.StatusMethodNotAllowed,
		},
		{
			name:   "trust unauthorized 401",
			method: "POST",
			target: "/workspace/worktrees/repo-1a2b3c4d/trust",
			status: http.StatusUnauthorized,
		},
		{
			name:   "nil trust 503",
			bare:   true,
			method: "POST",
			target: "/workspace/worktrees/repo-1a2b3c4d/trust",
			token:  "token",
			status: http.StatusServiceUnavailable,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls = nil
			req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rec := httptest.NewRecorder()
			handler := http.Handler(mux)
			if tc.bare {
				handler = bare
			}
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("got %d %q, want %d containing %q", rec.Code, rec.Body.String(), tc.status, tc.want)
			}
			if (tc.status == http.StatusOK || tc.status == http.StatusCreated) && !json.Valid(rec.Body.Bytes()) {
				t.Fatalf("invalid json body: %s", rec.Body.String())
			}
			if got := strings.Join(calls, ","); got != tc.call {
				t.Fatalf("calls = %q, want %q", got, tc.call)
			}
		})
	}
}
