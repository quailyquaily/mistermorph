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

// BuiltinSource is the source a built-in plugin's record has.
const BuiltinSource = "builtin"

// builtinsInTests turns the built-in plugins on in a test. Under `go test` they are off unless a
// test asks: this program is then a test binary, and a hook that calls it back
// ($MISTERMORPH_BIN) would run that package's tests again.
var builtinsInTests bool

// builtinNames are the built-in plugins, by name.
func builtinNames() []string {
	if testing.Testing() && !builtinsInTests {
		return nil
	}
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

// builtinChannelClaim says which built-in plugin holds a channel id or a contact prefix among
// those given, and which one it is. Built-in channels (Discord, X, Bluesky) had Go runtimes
// once: contacts, saved conversations and `console.managed_runtimes` name them by these ids, so
// no installed plugin may answer for them.
func builtinChannelClaim(channelID string, protocols []string) (owner, claim string) {
	for _, name := range builtinNames() {
		raw, err := fs.ReadFile(builtinFS, path.Join("builtin", name, NativeManifest))
		if err != nil {
			continue
		}
		var manifest struct {
			Channel *struct {
				ID              string   `json:"id"`
				ContactPrefixes []string `json:"contact_prefixes"`
			} `json:"channel"`
		}
		if json.Unmarshal(raw, &manifest) != nil || manifest.Channel == nil {
			continue
		}
		id := strings.TrimSpace(manifest.Channel.ID)
		if id != "" && id == channelID {
			return name, "channel id " + fmt.Sprintf("%q", id)
		}
		held := map[string]bool{id: true}
		for _, prefix := range manifest.Channel.ContactPrefixes {
			held[strings.TrimSuffix(strings.ToLower(strings.TrimSpace(prefix)), ":")] = true
		}
		delete(held, "")
		for _, protocol := range protocols {
			if held[protocol] {
				return name, "contact prefix " + fmt.Sprintf("%q", protocol)
			}
		}
	}
	return "", ""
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
