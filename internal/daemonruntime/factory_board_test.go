package daemonruntime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGitHubOriginRepo(t *testing.T) {
	for _, tc := range []struct{ origin, want string }{
		{"https://github.com/Group/Project.git", "Group/Project"},
		{"https://example@GitHub.com/Group/Project/", "Group/Project"},
		{"git@github.com:Group/project_v2.git", "Group/project_v2"},
		{"ssh://git@github.com:22/Group/a.b.git", "Group/a.b"},
		{"git://github.com/Group/Project", "Group/Project"},
		{"https://github.com.example.org/Group/Project.git", ""},
		{"https://github.com@example.org/Group/Project.git", ""},
		{"git@example.org:Group/Project.git", ""},
		{"https://github.com/Group/Project/tree/main", ""},
		{"https://github.com/Group%2FProject", ""},
		{"https://github.com/Group/..", ""},
		{"https://github.com/Project.git", ""},
		{"file://github.com/Group/Project.git", ""},
		{"Group/Project", ""},
		{"", ""},
	} {
		if got := gitHubOriginRepo(tc.origin); got != tc.want {
			t.Errorf("got %q for %q, want %q", got, tc.origin, tc.want)
		}
	}
}

func TestFactoryBoardForTopic(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, out)
		}
	}
	git("init", "-q")
	git("remote", "add", "origin", "git@github.com:group/alpha.git")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit", "--allow-empty", "-qm", "fixture")
	worktree := filepath.Join(t.TempDir(), "renamed")
	git("worktree", "add", "--detach", "-q", worktree)
	subdir := filepath.Join(worktree, "nested")
	if err := os.Mkdir(subdir, 0o700); err != nil {
		t.Fatal(err)
	}

	// The runtime itself may have been started under Git in another checkout.
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), ".git"))
	lookup := FactoryBoardForTopic(func(_ context.Context, topicID string) (WorkspaceResolution, error) {
		switch topicID {
		case "linked":
			return WorkspaceResolution{WorkspaceDir: subdir}, nil
		case "failure":
			return WorkspaceResolution{WorkspaceDir: dir}, errors.New("unavailable")
		default:
			return WorkspaceResolution{}, nil
		}
	})
	const boards = `{"repos":[{"repo":"Other/Alpha"},{"repo":"Group/Alpha"}]}`
	for _, tc := range []struct{ topic, state, want string }{
		{"linked", boards, "Group/Alpha"},
		{"linked", `{"repos":[{"repo":"Other/Alpha"},{"repo":"Alpha"}]}`, ""},
		{"linked", `{"repos":[{"repo":"GROUP/alpha"},{"repo":"Group/Alpha"}]}`, ""},
		{"linked", `{"repos":[{"repo":"group/alpha"},{"repo":"group/alpha"}]}`, ""},
		{"linked", `null`, ""},
		{"linked", `{"repos":{}}`, ""},
		{"missing", boards, ""},
		{"failure", boards, ""},
		{"", boards, ""},
	} {
		if got := lookup(t.Context(), tc.topic, json.RawMessage(tc.state)); got != tc.want {
			t.Errorf("topic %q, state %s: got %q, want %q", tc.topic, tc.state, got, tc.want)
		}
	}
	git("config", "--add", "remote.origin.url", "https://github.com/Other/Alpha.git")
	if got := lookup(t.Context(), "linked", json.RawMessage(boards)); got != "" {
		t.Errorf("multiple origins selected %q", got)
	}
	git("config", "--unset-all", "remote.origin.url")
	if got := lookup(t.Context(), "linked", json.RawMessage(boards)); got != "" {
		t.Errorf("missing origin selected %q", got)
	}
	git("config", "extensions.worktreeConfig", "true")
	git("-C", worktree, "config", "--worktree", "remote.origin.url", "https://github.com/other/alpha.git")
	if got := lookup(t.Context(), "linked", json.RawMessage(boards)); got != "Other/Alpha" {
		t.Errorf("worktree origin selected %q", got)
	}
}
