package plugins

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
)

// builtinFS holds the plugins that come inside the program, one folder each under builtin/.
// A hook is a shell command, so a plugin has to be on disk to run: it is written out under the
// store (unpackBuiltin) when it is first read and again whenever the program brings a changed one.
//
//go:embed all:builtin
var builtinEmbedFS embed.FS

var builtinFS fs.FS = builtinEmbedFS

var hasBash = sync.OnceValue(func() bool {
	_, err := exec.LookPath("bash")
	return err == nil
})

// BuiltinSource is the source a built-in plugin's record has.
const BuiltinSource = "builtin"

// builtinsInTests turns the built-in plugins on in a test. Under `go test` they are off unless a
// test asks: this program is then a test binary, and a hook that calls it back
// ($MISTERMORPH_BIN) would run that package's tests again.
var builtinsInTests bool

// BuiltinsForTest turns the built-in plugins on for the rest of a test in another package, which
// are off under `go test` (builtinsInTests). The program's own path is hidden from plugins
// meanwhile, so that none can run the test binary.
func BuiltinsForTest(t testing.TB) {
	t.Helper()
	prevBuiltins, prevSelf := builtinsInTests, selfPath
	builtinsInTests, selfPath = true, func() string { return "" }
	t.Cleanup(func() { builtinsInTests, selfPath = prevBuiltins, prevSelf })
}

// embeddedBuiltinNames are the built-in plugins inside builtinFS, by name.
func embeddedBuiltinNames() []string {
	entries, _ := fs.ReadDir(builtinFS, "builtin")
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && ValidName(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names
}

// builtinNames are the built-in plugins listed by default, by name.
func builtinNames() []string {
	if testing.Testing() && !builtinsInTests {
		return nil
	}
	return embeddedBuiltinNames()
}

// withBuiltins is the index's records with the built-in plugins among them: one the index does
// not have is on, one it has keeps its switch, and one the program no longer has is dropped. A
// plugin somebody installed under a built-in's name stays theirs.
func withBuiltins(records []Record) []Record {
	names := builtinNames()
	known := map[string]bool{}
	for _, name := range names {
		known[name] = true
	}
	out := make([]Record, 0, len(records)+len(names))
	taken := map[string]bool{}
	for _, r := range records {
		if r.Builtin && !known[r.Name] {
			continue
		}
		taken[strings.ToLower(r.Name)] = true
		out = append(out, r)
	}
	for _, name := range names {
		if !taken[name] {
			out = append(out, Record{Name: name, Source: BuiltinSource, Builtin: true, Enabled: true})
		}
	}
	return out
}

// builtinChannelClaim says which built-in plugin holds a channel a plugin that is not built in
// declares: the same channel id, or one of its contact prefixes. A built-in channel is always
// there, so a second plugin under its id would be picked or passed over by the order of a list,
// and one under its contact prefix would take the built-in's contacts. A plugin installed under
// the built-in plugin's own name is refused the channel like any other: the channel, and the
// settings the program keeps for it, are the built-in's alone. The answer is "" when none does.
func builtinChannelClaim(spec *ChannelSpec) string {
	if spec == nil {
		return ""
	}
	for _, name := range builtinNames() {
		data, err := fs.ReadFile(builtinFS, path.Join("builtin", name, NativeManifest))
		if err != nil {
			continue
		}
		var manifest struct {
			Channel *struct {
				ID       string   `json:"id"`
				Prefixes []string `json:"contact_prefixes"`
			} `json:"channel"`
		}
		if json.Unmarshal(data, &manifest) != nil || manifest.Channel == nil {
			continue
		}
		id := strings.ToLower(strings.TrimSpace(manifest.Channel.ID))
		if id == "" {
			continue
		}
		held := map[string]bool{id: true}
		for _, prefix := range manifest.Channel.Prefixes {
			if clean := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(prefix)), ":"); clean != "" {
				held[clean] = true
			}
		}
		if strings.EqualFold(strings.TrimSpace(spec.ID), id) {
			return fmt.Sprintf("channel.id %q is provided by the built-in plugin %q", spec.ID, name)
		}
		for _, protocol := range spec.ContactProtocols {
			if held[strings.ToLower(strings.TrimSpace(protocol))] {
				return fmt.Sprintf("channel contact prefix %q is held by the built-in plugin %q", protocol, name)
			}
		}
	}
	return ""
}

// LoadBuiltin loads the built-in plugin of this name as the program has it, whatever else is
// installed: a folder of the same name, a plugin somebody installed under the name, or one that
// declares the same channel is never read in its place. It is how a command that is a built-in
// channel under another name (`morph slack`) finds its plugin. A built-in plugin that was
// switched off is refused.
func (s *Store) LoadBuiltin(name string) (*Plugin, error) {
	name = strings.TrimSpace(name)
	known := false
	for _, builtin := range embeddedBuiltinNames() {
		if builtin == name {
			known = true
			break
		}
	}
	if !known {
		return nil, fmt.Errorf("the built-in %s plugin is not available", name)
	}
	var idx index
	if _, err := fsstore.ReadJSON(s.indexPath(), &idx); err != nil {
		return nil, err
	}
	for _, r := range idx.Plugins {
		if r.Builtin && r.Name == name && !r.Enabled {
			return nil, fmt.Errorf("plugin %q is disabled (enable it with `morph plugins enable %s`)", name, name)
		}
	}
	return s.Load(Record{Name: name, Source: BuiltinSource, Builtin: true, Enabled: true})
}

// BuiltinChannelPlugin is the name of the built-in plugin that provides channelID, or "".
func BuiltinChannelPlugin(channelID string) string {
	channelID = strings.ToLower(strings.TrimSpace(channelID))
	for _, name := range embeddedBuiltinNames() {
		data, err := fs.ReadFile(builtinFS, path.Join("builtin", name, NativeManifest))
		if err != nil {
			continue
		}
		var manifest struct {
			Channel *struct {
				ID string `json:"id"`
			} `json:"channel"`
		}
		if json.Unmarshal(data, &manifest) == nil && manifest.Channel != nil && channelID != "" &&
			strings.ToLower(strings.TrimSpace(manifest.Channel.ID)) == channelID {
			return name
		}
	}
	return ""
}

func (s *Store) builtinDir() string { return filepath.Join(s.dir, ".builtin") }

// unpackBuiltin writes a built-in plugin's files under the store, unless they are there already
// as this program has them.
func (s *Store) unpackBuiltin(name string) error {
	root := path.Join("builtin", name)
	files := map[string][]byte{}
	sum := sha256.New()
	err := fs.WalkDir(builtinFS, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(builtinFS, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, root+"/")
		files[rel] = data
		sum.Write([]byte(rel + "\x00"))
		sum.Write(data)
		sum.Write([]byte{0})
		return nil
	})
	if err != nil {
		return err
	}
	want := hex.EncodeToString(sum.Sum(nil))
	target := filepath.Join(s.builtinDir(), name)
	stamp := filepath.Join(s.builtinDir(), name+".sum")
	if have, err := os.ReadFile(stamp); err == nil && string(have) == want {
		if _, err := os.Stat(target); err == nil {
			return nil
		}
	}
	if err := os.MkdirAll(s.builtinDir(), 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(s.builtinDir(), ".unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	for rel, data := range files {
		file := filepath.Join(staging, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		mode := os.FileMode(0o600)
		if strings.HasSuffix(rel, ".sh") {
			mode = 0o700
		}
		if err := os.WriteFile(file, data, mode); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.Rename(staging, target); err != nil {
		return err
	}
	return os.WriteFile(stamp, []byte(want), 0o600)
}
