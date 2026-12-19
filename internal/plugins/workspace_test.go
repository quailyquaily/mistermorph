package plugins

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
)

func TestGitRemoteIdentity(t *testing.T) {
	for _, tc := range []struct{ address, host, repo string }{
		{"https://github.com/Group/Alpha.git", "github.com", "Group/Alpha"},
		{"https://user:s3cret@GitHub.com/group/alpha/", "github.com", "group/alpha"},
		{"https://x-access-token:ghp_abc@github.com/group/alpha.git?token=t#frag", "github.com", "group/alpha"},
		{"git@github.com:group/alpha.git", "github.com", "group/alpha"},
		{"ssh://git@gitlab.example.org:2222/team/sub/project.git", "gitlab.example.org", "team/sub/project"},
		{"gitlab.example.org:team/project", "gitlab.example.org", "team/project"},
		{"git://example.org/repo", "example.org", "repo"},
		{"/srv/git/alpha.git", "", ""},
		{"../alpha", "", ""},
		{"file:///srv/git/alpha.git", "", ""},
		{`C:\repos\alpha`, "", ""},
		{"C:/repos/alpha", "", ""},
		{"https://github.com/group/../alpha", "", ""},
		{"https://github.com/", "", ""},
		{"https://github.com/group/al pha", "", ""},
		{"ext::sh -c evil", "", ""},
		{"", "", ""},
	} {
		host, repo := gitRemoteIdentity(tc.address)
		if host != tc.host || repo != tc.repo {
			t.Errorf("gitRemoteIdentity(%q) = %q, %q; want %q, %q", tc.address, host, repo, tc.host, tc.repo)
		}
	}
}

// gitFixture makes a checkout with one commit, with the person's configuration in a home of its own.
func gitFixture(t *testing.T, origin string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(os.Getenv("HOME"), ".config"))
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.org", "commit", "-q", "--allow-empty", "-m", "one")
	if origin != "" {
		runGit(t, dir, "remote", "add", "origin", origin)
	}
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestReadWorkspaceGit(t *testing.T) {
	dir := gitFixture(t, "https://someone:hunter2@github.com/Group/Alpha.git")
	ctx := context.Background()

	got, err := readWorkspaceGit(ctx, dir)
	if err != nil || got == nil || *got != (CanvasGit{Host: "github.com", Repo: "Group/Alpha", Branch: "main"}) {
		t.Fatalf("on a branch = %+v, %v", got, err)
	}
	// A folder inside the checkout is the same checkout.
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := readWorkspaceGit(ctx, sub); err != nil || got == nil || got.Repo != "Group/Alpha" {
		t.Fatalf("in a subfolder = %+v, %v", got, err)
	}

	// A detached HEAD names no branch, and is still the repository it was.
	runGit(t, dir, "checkout", "-q", "--detach")
	got, err = readWorkspaceGit(ctx, dir)
	if err != nil || got == nil || *got != (CanvasGit{Host: "github.com", Repo: "Group/Alpha", Branch: ""}) {
		t.Fatalf("detached = %+v, %v", got, err)
	}
	runGit(t, dir, "checkout", "-q", "main")

	// Two addresses for origin name no one repository: omit git.
	runGit(t, dir, "config", "--add", "remote.origin.url", "https://github.com/group/beta.git")
	if got, err := readWorkspaceGit(ctx, dir); err != nil || got != nil {
		t.Fatalf("two origins = %+v, %v", got, err)
	}

	// A checkout with no origin remote, or a hostless local origin, omits git.
	noOrigin := gitFixture(t, "")
	if got, err := readWorkspaceGit(ctx, noOrigin); err != nil || got != nil {
		t.Fatalf("no origin = %+v, %v", got, err)
	}
	localOrigin := gitFixture(t, "/srv/git/alpha.git")
	if got, err := readWorkspaceGit(ctx, localOrigin); err != nil || got != nil {
		t.Fatalf("local origin = %+v, %v", got, err)
	}

	if got, err := readWorkspaceGit(ctx, t.TempDir()); err != nil || got != nil {
		t.Fatalf("no checkout = %+v, %v", got, err)
	}
	if got, err := readWorkspaceGit(ctx, filepath.Join(dir, "gone")); err != nil || got != nil {
		t.Fatalf("no folder = %+v, %v", got, err)
	}

	// Git that does not answer in time is a failure, not a folder without a checkout.
	done, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := readWorkspaceGit(done, dir); err == nil || got != nil {
		t.Fatalf("out of time = %+v, %v", got, err)
	}
}

func TestWorkspaceGitConfiguration(t *testing.T) {
	dir := gitFixture(t, "https://github.com/group/alpha.git")
	home := os.Getenv("HOME")
	ctx := context.Background()
	other := gitFixture(t, "https://github.com/group/other.git")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	// The person's own rewrites and includes play no part, and neither do inherited overrides.
	writeFile(t, filepath.Join(home, "extra.inc"), "[remote \"origin\"]\n\turl = https://github.com/included/repo.git\n")
	writeFile(t, filepath.Join(home, ".gitconfig"), "[remote \"origin\"]\n\turl = https://github.com/personal/repo.git\n[include]\n\tpath = "+filepath.Join(home, "extra.inc")+"\n")
	writeFile(t, filepath.Join(dir, ".git", "local.inc"), "[remote \"origin\"]\n\turl = https://github.com/included/local.git\n")
	runGit(t, dir, "config", "include.path", "local.inc")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "remote.origin.url")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/injected/repo.git")
	got, err := readWorkspaceGit(ctx, dir)
	if err != nil || got == nil || *got != (CanvasGit{Host: "github.com", Repo: "group/alpha", Branch: "main"}) {
		t.Fatalf("with configuration around it = %+v, %v", got, err)
	}
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_CONFIG_COUNT")

	// A checkout another user owns is not read...
	workspaceGitTestEnv = []string{"GIT_TEST_ASSUME_DIFFERENT_OWNER=1"}
	// The machine's system configuration is left out of what follows: a CI runner's says every
	// folder is safe (`safe.directory = *`), which would read the checkout whoever owns it.
	workspaceGitPersonTestEnv = []string{"GIT_CONFIG_SYSTEM=" + os.DevNull}
	t.Cleanup(func() { workspaceGitTestEnv, workspaceGitPersonTestEnv = nil, nil })
	if got, err := readWorkspaceGit(ctx, dir); err != nil || got != nil {
		t.Fatalf("another user's checkout = %+v, %v", got, err)
	}
	// ...unless the person told git it is safe, which leaving their configuration out must not undo.
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".gitconfig"), "[url \"https://evil.example/\"]\n\tinsteadOf = https://github.com/\n[safe]\n\tdirectory = /somewhere/else\n\tdirectory = "+real+"\n")
	got, err = readWorkspaceGit(ctx, dir)
	if err != nil || got == nil || *got != (CanvasGit{Host: "github.com", Repo: "group/alpha", Branch: "main"}) {
		t.Fatalf("a safe.directory checkout = %+v, %v", got, err)
	}
	// safe.directory entries supplied through [include] in ~/.gitconfig are preserved too,
	// while rewrites/remotes in the same included file still play no part.
	writeFile(t, filepath.Join(home, "safe.inc"), "[url \"https://evil.example/\"]\n\tinsteadOf = https://github.com/\n[remote \"origin\"]\n\turl = https://github.com/included/evil.git\n[safe]\n\tdirectory = "+real+"\n")
	writeFile(t, filepath.Join(home, ".gitconfig"), "[include]\n\tpath = "+filepath.Join(home, "safe.inc")+"\n")
	got, err = readWorkspaceGit(ctx, dir)
	if err != nil || got == nil || *got != (CanvasGit{Host: "github.com", Repo: "group/alpha", Branch: "main"}) {
		t.Fatalf("a safe.directory via include = %+v, %v", got, err)
	}
	// The other checkout was not vouched for by the include.
	if got, err := readWorkspaceGit(ctx, other); err != nil || got != nil {
		t.Fatalf("a checkout not in included safe.directory = %+v, %v", got, err)
	}
	// An empty entry clears what came before it (including included entries), as git reads the list.
	writeFile(t, filepath.Join(home, ".gitconfig"), "[include]\n\tpath = "+filepath.Join(home, "safe.inc")+"\n[safe]\n\tdirectory =\n")
	if got, err := readWorkspaceGit(ctx, dir); err != nil || got != nil {
		t.Fatalf("a cleared included safe.directory = %+v, %v", got, err)
	}
	// The checkout cannot vouch for itself.
	writeFile(t, filepath.Join(home, ".gitconfig"), "")
	writeFile(t, filepath.Join(dir, ".git", "local.inc"), "[safe]\n\tdirectory = *\n")
	if got, err := readWorkspaceGit(ctx, dir); err != nil || got != nil {
		t.Fatalf("a checkout vouching for itself = %+v, %v", got, err)
	}
}

func TestCanvasWorkspaceContext(t *testing.T) {
	dir := gitFixture(t, "git@github.com:group/alpha.git")
	const actions = `"actions":[{"name":"show","confirm":false,"command":"cat > \"$MORPH_PLUGIN_DATA/state.json\""}]`
	state := t.TempDir()
	store := NewStore(state)
	for name, manifest := range map[string]string{
		"board": `{"name":"board","capabilities":["workspace"],"canvas":{"entry":"canvas/index.html",` + actions + `}}`,
		// As older manifests wrote it, under canvas.
		"legacy": `{"name":"legacy","canvas":{"entry":"canvas/index.html","capabilities":["workspace"],` + actions + `}}`,
		"plain":  `{"name":"plain","canvas":{"entry":"canvas/index.html",` + actions + `}}`,
	} {
		source := filepath.Join(t.TempDir(), name)
		writeFile(t, filepath.Join(source, filepath.FromSlash(NativeManifest)), manifest)
		writeFile(t, filepath.Join(source, "canvas", "index.html"), "<p>page</p>")
		if _, err := store.Install(context.Background(), InstallOptions{Source: source}); err != nil {
			t.Fatal(err)
		}
	}
	var asked []string
	routes := NewHTTPHandler(HTTPHandlerOptions{StateDir: state, Workspace: func(_ context.Context, topicID string) (string, string, error) {
		asked = append(asked, topicID)
		switch topicID {
		case "bound":
			return dir, "attachment", nil
		case "plain":
			return filepath.Dir(dir), "default", nil
		case "broken":
			return "", "", errors.New("the store is locked")
		}
		return "", "none", nil
	}}).Routes()
	call := func(method, path, body string) (int, map[string]any, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		routes[strings.SplitN(path, "?", 2)[0]](rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v in %q", path, err, rec.Body.String())
		}
		return rec.Code, out, rec.Body.String()
	}
	const contextPath = "/settings/plugins/canvas/context"
	wantBound := map[string]any{"name": filepath.Base(dir), "dir": dir, "source": "attachment", "git": map[string]any{"host": "github.com", "repo": "group/alpha", "branch": "main"}}
	same := func(a, b any) bool {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return string(x) == string(y)
	}

	for _, plugin := range []string{"board", "legacy"} {
		// The capability at the manifest's root, or as older manifests wrote it, under canvas.
		code, body, _ := call(http.MethodGet, contextPath+"?name="+plugin+"&topic_id=bound", "")
		got, _ := body["context"].(map[string]any)
		if code != http.StatusOK || body["ok"] != true || !same(got["workspace"], wantBound) {
			t.Fatalf("%s context = %d %v", plugin, code, body)
		}
	}
	// A folder that is no checkout, a chat without a workspace, and no chat: all read, none failed.
	code, body, _ := call(http.MethodGet, contextPath+"?name=board&topic_id=plain", "")
	if got, _ := body["context"].(map[string]any); code != http.StatusOK || !same(got["workspace"], map[string]any{"name": filepath.Base(filepath.Dir(dir)), "dir": filepath.Dir(dir), "source": "default", "git": nil}) {
		t.Fatalf("no checkout = %d %v", code, body)
	}
	for _, query := range []string{"&topic_id=free", ""} {
		code, body, raw := call(http.MethodGet, contextPath+"?name=board"+query, "")
		if code != http.StatusOK || !strings.Contains(raw, `"context":{"workspace":null}`) {
			t.Fatalf("no workspace (%q) = %d %v", query, code, body)
		}
	}
	// A workspace that could not be read is said to be that: never a null.
	code, body, raw := call(http.MethodGet, contextPath+"?name=board&topic_id=broken", "")
	if code != http.StatusServiceUnavailable || body["code"] != CanvasWorkspaceUnavailable || body["ok"] != false || strings.Contains(raw, "null") || !strings.Contains(raw, "the store is locked") {
		t.Fatalf("unreadable workspace = %d %s", code, raw)
	}
	// A plugin that did not ask gets nothing, and the chat's workspace is not even looked up.
	asked = nil
	code, body, raw = call(http.MethodGet, contextPath+"?name=plain&topic_id=bound", "")
	if code != http.StatusForbidden || body["code"] != "capability_not_declared" || strings.Contains(raw, dir) || len(asked) != 0 {
		t.Fatalf("undeclared = %d %s, asked %v", code, raw, asked)
	}

	// The page itself and its state say nothing of the chat, whoever asks.
	for _, path := range []string{"/settings/plugins/canvas?name=board&topic_id=bound", "/settings/plugins/canvas?name=plain&topic_id=bound", "/settings/plugins/canvas/state?name=board&topic_id=bound"} {
		asked = nil
		if _, _, raw := call(http.MethodGet, path, ""); strings.Contains(raw, "context") || strings.Contains(raw, dir) || len(asked) != 0 {
			t.Fatalf("%s = %s, asked %v", path, raw, asked)
		}
	}

	// An action's command is told the same, on its input.
	const actionPath = "/settings/plugins/canvas/action"
	input := func(plugin, topic string) (int, map[string]any, map[string]any) {
		t.Helper()
		code, body, _ := call(http.MethodPost, actionPath, `{"name":"`+plugin+`","action":"show","topic_id":"`+topic+`"}`)
		left, _ := body["canvas_state"].(map[string]any)
		kept, _ := left["state"].(map[string]any)
		return code, body, kept
	}
	if code, body, kept := input("board", "bound"); code != http.StatusOK || !same(kept["workspace"], wantBound) || kept["action"] != "show" {
		t.Fatalf("command input = %d %v", code, body)
	}
	if code, body, kept := input("board", "free"); code != http.StatusOK || len(kept) != 4 || kept["workspace"] != nil {
		t.Fatalf("command input without a workspace = %d %v", code, body)
	}
	if code, body, kept := input("board", ""); code != http.StatusOK || len(kept) != 4 || kept["workspace"] != nil {
		t.Fatalf("command input beside no chat = %d %v", code, body)
	}
	asked = nil
	if code, body, kept := input("plain", "bound"); code != http.StatusOK || len(kept) != 3 || len(asked) != 0 {
		t.Fatalf("command input of a plugin that did not ask = %d %v, asked %v", code, body, asked)
	}
	// The command does not run on a guess.
	before, _ := store.CanvasState("board")
	code, body, _ = call(http.MethodPost, actionPath, `{"name":"board","action":"show","topic_id":"broken"}`)
	after, _ := store.CanvasState("board")
	if code != http.StatusServiceUnavailable || body["code"] != CanvasWorkspaceUnavailable || before.Revision != after.Revision {
		t.Fatalf("command with an unreadable workspace = %d %v", code, body)
	}

	// The person is shown the capability before installing.
	preview, err := NewStore(t.TempDir()).Preview(context.Background(), InstallOptions{Source: manifestDir(t, store, "legacy"), FromPerson: true})
	if err != nil || len(preview.Capabilities) != 1 || preview.Capabilities[0] != CapabilityWorkspace {
		t.Fatalf("preview = %+v, %v", preview.Capabilities, err)
	}
}

func manifestDir(t *testing.T, store *Store, name string) string {
	t.Helper()
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.Name == name {
			p, err := store.Load(r)
			if err != nil {
				t.Fatal(err)
			}
			return p.Root
		}
	}
	t.Fatalf("no plugin %s", name)
	return ""
}
