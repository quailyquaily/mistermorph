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

// EmbeddedBuiltinFS returns the read-only embedded filesystem of compiled-in built-in plugins.
func EmbeddedBuiltinFS() fs.FS {
	return builtinFS
}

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

func canonicalBuiltinName(name string) (string, bool) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", false
	}
	for _, builtin := range embeddedBuiltinNames() {
		if strings.EqualFold(builtin, trimmed) {
			return builtin, true
		}
	}
	return "", false
}

// withBuiltins is the index's records with the built-in plugins among them: one the index does
// not have is on, one it has keeps its switch, and one the program no longer has is dropped. A
// plugin somebody installed under a built-in's name stays theirs.
func withBuiltins(records []Record) []Record {
	names := builtinNames()
	known := make(map[string]string, len(names))
	for _, name := range names {
		known[strings.ToLower(name)] = name
	}
	out := make([]Record, 0, len(records)+len(names))
	taken := map[string]bool{}
	for _, r := range records {
		lower := strings.ToLower(r.Name)
		if r.Builtin {
			canon, ok := known[lower]
			if !ok {
				continue
			}
			r = Record{Name: canon, Source: BuiltinSource, Builtin: true, Enabled: r.Enabled}
			lower = strings.ToLower(canon)
		}
		taken[lower] = true
		out = append(out, r)
	}
	for _, name := range names {
		if !taken[strings.ToLower(name)] {
			out = append(out, Record{Name: name, Source: BuiltinSource, Builtin: true, Enabled: true})
		}
	}
	return out
}

// builtinChannelClaim says which built-in plugin holds a channel a non-built-in plugin declares:
// the same channel id, or one of its contact prefixes. A built-in channel is always there, so a
// second plugin under its id (even one installed or loaded from a folder of the built-in's own
// name) would collide with it or take its contacts. The answer is "" when none does.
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
