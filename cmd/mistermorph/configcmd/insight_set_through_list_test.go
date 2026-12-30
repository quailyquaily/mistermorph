package configcmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `morph config set` walks a path as `morph config get` reads it: through mappings by key and
// through lists by index. Setting a key of one list entry changes that entry and leaves the list
// and its other entries as they were.
func TestInsight_ConfigSetThroughListKeepsTheList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	before := "mcp:\n  servers:\n    - name: alpha\n      command: alpha-bin\n      enable: true\n    - name: beta\n      command: beta-bin\n      enable: true\nllm:\n  model: gpt-test\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	useConfig(t, path)

	get := func(key string) (string, error) {
		cmd := newGetCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{key})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		err := cmd.Execute()
		return strings.TrimSpace(out.String()), err
	}
	if got, err := get("mcp.servers.1.name"); err != nil || got != "beta" {
		t.Fatalf("before: get mcp.servers.1.name = %q, %v; want beta", got, err)
	}

	setErr := runSet("mcp.servers.0.enable", "false")

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := get("mcp.servers.0.enable"); setErr != nil || err != nil || got != "false" {
		t.Fatalf("`config set mcp.servers.0.enable false` err = %v: get = %q, %v; want false.\nconfig now:\n%s", setErr, got, err, after)
	}
	if got, err := get("mcp.servers.1.enable"); err != nil || got != "true" {
		t.Fatalf("the other entry: get mcp.servers.1.enable = %q, %v; want true", got, err)
	}
	for _, key := range []string{"mcp.servers.0.name", "mcp.servers.1.name"} {
		want := map[string]string{"mcp.servers.0.name": "alpha", "mcp.servers.1.name": "beta"}[key]
		if got, err := get(key); err != nil || got != want {
			t.Fatalf("after `config set mcp.servers.0.enable false` (err = %v): get %s = %q, %v; want %q.\nconfig now:\n%s",
				setErr, key, got, err, want, after)
		}
	}
}

// A value on the way is never replaced: a key "under" a scalar (llm.model.name) is refused, and
// the config stays as it was.
func TestInsight_ConfigSetThroughScalarKeepsTheScalar(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("llm:\n  model: gpt-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	useConfig(t, path)

	setErr := runSet("llm.model.name", "other")

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if setErr == nil || !strings.Contains(string(after), "model: gpt-test") {
		t.Fatalf("`config set llm.model.name other` err = %v, want a refusal that leaves llm.model as it was.\nconfig now:\n%s", setErr, after)
	}
}

const listConfigBefore = "mcp:\n  servers:\n    - name: alpha\n      args: [one, two]\n    - name: beta\nllm:\n  model: gpt-test\n  routes:\nlogging: info\n"

var listConfigCases = []struct {
	name    string
	args    []string
	unset   bool
	wantErr bool
	// want is what the config holds afterwards; "" means it is as it was before.
	want string
}{
	{name: "a whole entry", args: []string{"mcp.servers.1", "{name: gamma}"},
		want: "mcp:\n  servers:\n    - name: alpha\n      args: [one, two]\n    - {name: gamma}\nllm:\n  model: gpt-test\n  routes:\nlogging: info\n"},
	{name: "an entry of a list in an entry", args: []string{"mcp.servers.0.args.1", "three"},
		want: "mcp:\n  servers:\n    - name: alpha\n      args: [one, three]\n    - name: beta\nllm:\n  model: gpt-test\n  routes:\nlogging: info\n"},
	{name: "an index past the end is refused", args: []string{"mcp.servers.2", "{name: gamma}"}, wantErr: true},
	{name: "an index past the end on the way is refused", args: []string{"mcp.servers.2.name", "gamma"}, wantErr: true},
	{name: "a negative index is refused", args: []string{"mcp.servers.-1.name", "gamma"}, wantErr: true},
	{name: "a key of a list is refused", args: []string{"mcp.servers.name", "gamma"}, wantErr: true},
	{name: "a key under a scalar deeper down is refused", args: []string{"mcp.servers.0.name.first", "a"}, wantErr: true},
	{name: "a key under a top-level scalar is refused", args: []string{"logging.level", "debug"}, wantErr: true},
	{name: "a section set to nothing is made", args: []string{"llm.routes.fast", "cheap"},
		want: "mcp:\n  servers:\n    - name: alpha\n      args: [one, two]\n    - name: beta\nllm:\n  model: gpt-test\n  routes:\n    fast: cheap\nlogging: info\n"},
	{name: "a section that is not set is made", args: []string{"tools.bash.enabled", "false"},
		want: listConfigBefore + "tools:\n  bash:\n    enabled: false\n"},
	{name: "unset removes an entry", args: []string{"mcp.servers.0"}, unset: true,
		want: "mcp:\n  servers:\n    - name: beta\nllm:\n  model: gpt-test\n  routes:\nlogging: info\n"},
	{name: "unset removes a key of an entry", args: []string{"mcp.servers.0.args"}, unset: true,
		want: "mcp:\n  servers:\n    - name: alpha\n    - name: beta\nllm:\n  model: gpt-test\n  routes:\nlogging: info\n"},
	{name: "unset of an index past the end changes nothing", args: []string{"mcp.servers.5"}, unset: true},
	{name: "unset under a scalar changes nothing", args: []string{"llm.model.name"}, unset: true},
}

func TestConfigSetWalksListsByIndex(t *testing.T) {
	const before = listConfigBefore
	for _, tc := range listConfigCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			useConfig(t, path)
			args := tc.args
			if tc.unset {
				args = append([]string{"--unset"}, args...)
			}
			err := runSet(args...)
			if (err != nil) != tc.wantErr {
				t.Fatalf("config set %v err = %v, want an error: %v", args, err, tc.wantErr)
			}
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			want := tc.want
			if want == "" {
				want = before
			}
			if string(after) != want {
				t.Fatalf("config set %v (err = %v) left:\n%s\nwant:\n%s", args, err, after, want)
			}
		})
	}
}
