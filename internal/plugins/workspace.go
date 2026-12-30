package plugins

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/gitexec"
)

// A plugin that declares the "workspace" capability is told about the workspace of the chat its
// page is open beside: the folder, how the chat came by it, and what the checkout there says of
// itself (the origin's host and repository, the branch). Nothing is fetched, and no credential a
// remote's address may carry is passed on. What a repository means to the plugin is the plugin's
// business: the agent only says which one it is.

// CanvasGit is the local Git identity of a workspace. Host and Repo come from the address of the
// one `origin` remote, without its user, password, port, query or `.git`. Branch is empty on a
// detached HEAD.
type CanvasGit struct {
	Host   string `json:"host"`
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
}

// CanvasWorkspace is the workspace of a chat, as a plugin's page and its commands get it.
type CanvasWorkspace struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	// Source is how the chat came by the folder ("attachment", "default", ...).
	Source string `json:"source,omitempty"`
	// Git is nil when the folder is not in a checkout or has no unique hosted origin remote.
	Git *CanvasGit `json:"git"`
}

// CanvasContext is what a plugin with the "workspace" capability is told. Workspace is nil (JSON
// null) when the chat has none, or the page is open beside no chat.
type CanvasContext struct {
	Workspace *CanvasWorkspace `json:"workspace"`
}

// CanvasWorkspaceUnavailable is the code of a context that could not be read.
const CanvasWorkspaceUnavailable = "workspace_unavailable"

// CanvasWorkspaceFunc finds the workspace folder of a chat: "" when it has none. An error means
// the answer is not known, which is not the same thing.
type CanvasWorkspaceFunc func(ctx context.Context, topicID string) (dir string, source string, err error)

// canvasContext reads the context of topicID for a plugin that declares the capability.
func canvasContext(ctx context.Context, find CanvasWorkspaceFunc, topicID string) (CanvasContext, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || find == nil {
		return CanvasContext{}, nil
	}
	unavailable := func(err error) error {
		return &canvasError{http.StatusServiceUnavailable, "the workspace could not be read: " + strings.TrimSpace(err.Error()), CanvasWorkspaceUnavailable}
	}
	dir, source, err := find(ctx, topicID)
	if err != nil {
		return CanvasContext{}, unavailable(err)
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return CanvasContext{}, nil
	}
	if !filepath.IsAbs(dir) {
		return CanvasContext{}, unavailable(errors.New("its path is not absolute"))
	}
	git, err := readWorkspaceGit(ctx, dir)
	if err != nil {
		return CanvasContext{}, unavailable(err)
	}
	return CanvasContext{Workspace: &CanvasWorkspace{Name: workspaceName(dir), Dir: dir, Source: strings.TrimSpace(source), Git: git}}, nil
}

func workspaceName(dir string) string {
	name := filepath.Base(filepath.Clean(dir))
	if name == "." || name == "" {
		return ""
	}
	return name
}

// CanvasContext reads what an installed plugin's page is told about the chat topicID. A plugin
// that does not declare the capability is refused.
func (s *Store) CanvasContext(ctx context.Context, name, topicID string, find CanvasWorkspaceFunc) (CanvasContext, error) {
	p, err := s.canvasPlugin(name)
	if err != nil {
		return CanvasContext{}, err
	}
	if !p.HasCapability(CapabilityWorkspace) {
		return CanvasContext{}, &canvasError{http.StatusForbidden, "this plugin does not declare the workspace capability", "capability_not_declared"}
	}
	return canvasContext(ctx, find, topicID)
}

const workspaceGitTimeout = 3 * time.Second

// workspaceGitTestEnv is added to the environment a workspace is read with, for tests.
var workspaceGitTestEnv []string

// workspaceGitPersonTestEnv is added to the environment the person's safe directories are read
// with, for tests: the machine's own system configuration must not decide what a test sees.
var workspaceGitPersonTestEnv []string

// gitRun runs one read-only git command and returns what it printed. exit is the command's exit
// status when it ran and said no.
func gitRun(ctx context.Context, dir string, env []string, args ...string) (out string, exit int, err error) {
	if env == nil {
		env = []string{}
	}
	res, err := gitexec.Run(ctx, gitexec.Options{
		Dir:      dir,
		Env:      env,
		Args:     args,
		Priority: gitexec.PriorityBackground,
	})
	if ctx.Err() != nil {
		return "", 0, ctx.Err()
	}
	var failed *exec.ExitError
	if errors.As(err, &failed) {
		return res.Stdout, failed.ExitCode(), nil
	}
	return res.Stdout, 0, err
}

// personGitEnv is the environment git reads the person's own configuration with: where their home
// is and nothing else, so no GIT_* variable of this process points it elsewhere.
func personGitEnv() []string {
	env := []string{}
	for _, name := range []string{"PATH", "HOME", "XDG_CONFIG_HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "PROGRAMDATA", "SYSTEMROOT"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// workspaceGitEnv is the environment git reads a workspace with. The checkout is not trusted, and
// neither is anything this process inherited: the system and personal configuration files are
// left out (with their includes, aliases and URL rewrites), and no GIT_* variable is passed on.
// One thing of the person's is kept: the folders they told git are safe to read though another
// user owns them (safe.directory), in the order git read them, so a checkout they vouched for
// still answers and one they did not is still refused.
func workspaceGitEnv(ctx context.Context) []string {
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}
	person := append(personGitEnv(), workspaceGitPersonTestEnv...)
	for _, entry := range person {
		if strings.HasPrefix(entry, "PATH=") || strings.HasPrefix(entry, "SYSTEMROOT=") {
			env = append(env, entry)
		}
	}
	var safe []string
	for _, scope := range []string{"--system", "--global"} {
		// Read beside no checkout: the folder asked about has no say in this.
		// --includes preserves safe.directory entries declared via [include] directives
		// (--system/--global disable includes by default in git config).
		out, exit, err := gitRun(ctx, string(filepath.Separator), person, "config", scope, "--includes", "--null", "--get-all", "safe.directory")
		if err != nil || exit != 0 || out == "" {
			continue
		}
		// An empty value clears the list, as git reads it; it is passed on as it is.
		safe = append(safe, strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")...)
	}
	env = append(env, workspaceGitTestEnv...)
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(safe)))
	for i, value := range safe {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"=safe.directory", "GIT_CONFIG_VALUE_"+n+"="+value)
	}
	return env
}

// readWorkspaceGit reads the Git identity of the checkout dir is in, from the checkout alone: no
// remote is asked. nil when dir is in no checkout git will read, has no unique hosted origin
// remote (or git is not installed); an error when git did not answer in time.
func readWorkspaceGit(ctx context.Context, dir string) (*CanvasGit, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, nil
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, workspaceGitTimeout)
	defer cancel()
	env := workspaceGitEnv(ctx)
	if ctx.Err() != nil {
		return nil, errors.New("git did not answer in time")
	}
	slow := func(err error) (*CanvasGit, error) {
		if ctx.Err() != nil {
			return nil, errors.New("git did not answer in time")
		}
		return nil, err
	}
	if out, exit, err := gitRun(ctx, dir, env, "rev-parse", "--is-inside-work-tree"); err != nil {
		return slow(nil)
	} else if exit != 0 || strings.TrimSpace(out) != "true" {
		return nil, nil
	}
	// The common and worktree configuration, without includes.
	out, exit, err := gitRun(ctx, dir, env, "config", "--no-includes", "--null", "--get-all", "remote.origin.url")
	if err != nil {
		return slow(nil)
	}
	if exit != 0 {
		return nil, nil
	}
	// Two addresses for origin name no one repository; omit git when origin is not unique.
	origin, rest, ok := strings.Cut(out, "\x00")
	if !ok || rest != "" {
		return nil, nil
	}
	host, repo := gitRemoteIdentity(origin)
	if host == "" || repo == "" {
		return nil, nil
	}
	git := &CanvasGit{Host: host, Repo: repo}
	// A detached HEAD names no branch (exit 1): the checkout is still the repository it is.
	out, exit, err = gitRun(ctx, dir, env, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return slow(nil)
	}
	if exit == 0 {
		git.Branch = strings.TrimSpace(out)
	}
	return git, nil
}

var (
	gitHostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	gitRepoPath = regexp.MustCompile(`^[A-Za-z0-9._~-]+(/[A-Za-z0-9._~-]+)*$`)
	gitScpLike  = regexp.MustCompile(`^(?:[^@/:]*@)?([^@/:]+):([^/].*)$`)
)

// gitRemoteIdentity is the host and repository path a remote's address names, and nothing else of
// it: the user, password, port, query and fragment are dropped, with a trailing "/" and ".git".
// Both are "" for an address that names no host (a path, a bundle) or does not read cleanly.
func gitRemoteIdentity(address string) (host, repo string) {
	address = strings.TrimSpace(address)
	if address == "" || strings.ContainsAny(address, "\r\n\t \\") {
		return "", ""
	}
	if strings.Contains(address, "://") {
		u, err := url.Parse(address)
		if err != nil {
			return "", ""
		}
		switch strings.ToLower(u.Scheme) {
		case "https", "http", "ssh", "git", "git+ssh", "ssh+git":
		default:
			return "", ""
		}
		host, repo = u.Hostname(), u.EscapedPath()
	} else if m := gitScpLike.FindStringSubmatch(address); m != nil && len(m[1]) > 1 {
		// One letter before the colon is a Windows drive.
		host, repo = m[1], m[2]
	} else {
		return "", ""
	}
	host = strings.ToLower(host)
	repo = strings.TrimSuffix(strings.Trim(repo, "/"), ".git")
	if !gitHostName.MatchString(host) || !gitRepoPath.MatchString(repo) {
		return "", ""
	}
	for _, part := range strings.Split(repo, "/") {
		if part == "." || part == ".." {
			return "", ""
		}
	}
	return host, repo
}
