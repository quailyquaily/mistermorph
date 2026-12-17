package daemonruntime

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// FactoryBoardForTopic selects from the very state being served. A lookup failure
// leaves the page usable, and no workspace or origin data goes into the response.
func FactoryBoardForTopic(get WorkspaceGetFunc) func(context.Context, string, json.RawMessage) string {
	return func(ctx context.Context, topicID string, state json.RawMessage) string {
		var board struct {
			Repos []struct {
				Repo string `json:"repo"`
			} `json:"repos"`
		}
		if get == nil || topicID == "" || json.Unmarshal(state, &board) != nil || len(board.Repos) == 0 {
			return ""
		}
		workspace, err := get(ctx, topicID)
		if err != nil || !filepath.IsAbs(workspace.WorkspaceDir) {
			return ""
		}
		repo := workspaceGitHubRepo(ctx, workspace.WorkspaceDir)
		if repo == "" {
			return ""
		}
		match := ""
		for _, item := range board.Repos {
			if !strings.EqualFold(item.Repo, repo) || !gitHubRepoName.MatchString(item.Repo) {
				continue
			}
			if match != "" {
				return ""
			}
			match = item.Repo
		}
		return match
	}
}

func workspaceGitHubRepo(ctx context.Context, dir string) string {
	// Let Git find the checkout from a subdirectory. Include the common and
	// worktree configs, without inherited Git overrides, includes or URL rewrites.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "config", "--no-includes", "--null", "--get-all", "remote.origin.url")
	cmd.Dir = dir
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	origin, rest, ok := strings.Cut(string(out), "\x00")
	if !ok || rest != "" {
		return "" // multiple origins
	}
	return gitHubOriginRepo(origin)
}

var gitHubRepoName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*/[A-Za-z0-9._-]+$`)

func gitHubOriginRepo(origin string) string {
	host, repo, _ := strings.Cut(origin, ":")
	if !strings.EqualFold(host, "git@github.com") && !strings.EqualFold(host, "github.com") {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") || u.RawQuery != "" || u.Fragment != "" {
			return ""
		}
		switch u.Scheme {
		case "https", "http", "ssh", "git":
			repo = strings.TrimPrefix(u.EscapedPath(), "/")
		default:
			return ""
		}
	}
	repo = strings.TrimSuffix(strings.TrimSuffix(repo, "/"), ".git")
	if !gitHubRepoName.MatchString(repo) || strings.HasSuffix(repo, "/.") || strings.HasSuffix(repo, "/..") {
		return ""
	}
	return repo
}
