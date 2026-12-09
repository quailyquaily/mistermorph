package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
)

// DirName is the plugins folder under the state folder.
const DirName = "plugins"

// Record is an installed plugin as the index keeps it.
type Record struct {
	Name string `json:"name"`
	// Source is what it was installed from: a git URL or a local folder.
	Source string `json:"source"`
	// Linked plugins are read from Source in place; the others are clones under the store.
	Linked bool `json:"linked,omitempty"`
	// Builtin plugins come inside the program (builtin.go): they are not fetched, updated or
	// removed, only switched on and off.
	Builtin bool `json:"builtin,omitempty"`
	// Subdir is the plugin's folder inside the clone or the linked folder.
	Subdir string `json:"subdir,omitempty"`
	// Skills, when set, are the only skill folders taken (a marketplace entry's list).
	Skills      []string `json:"skills,omitempty"`
	Enabled     bool     `json:"enabled"`
	InstalledAt string   `json:"installed_at,omitempty"`
	UpdatedAt   string   `json:"updated_at,omitempty"`
}

type index struct {
	Plugins []Record `json:"plugins"`
}

// Store is the installed plugins of one state folder.
type Store struct {
	stateDir string
	dir      string
}

// NewStore is the store under stateDir.
func NewStore(stateDir string) *Store {
	return &Store{stateDir: stateDir, dir: filepath.Join(stateDir, DirName)}
}

// indexName is the index of installed plugins, a file beside their folders: no plugin is named so.
const indexName = "plugins.json"

// indexLockWait is how long a change waits for another one's hold on the index.
const indexLockWait = 30 * time.Second

func (s *Store) indexPath() string { return filepath.Join(s.dir, indexName) }

// locked runs fn while holding the index: every change reads it, changes it and writes it back, in
// this process (the Console's routes, the chat tools) and in others (the CLI, another runtime on
// the same state folder), and none may write over another's.
func (s *Store) locked(fn func() error) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), indexLockWait)
	defer cancel()
	return fsstore.WithLock(ctx, filepath.Join(s.dir, ".index.lck"), fn)
}

// DataDir is the folder a plugin keeps its own data in.
func (s *Store) DataDir(name string) string { return filepath.Join(s.dir, ".data", name) }

// Root is the folder the record's plugin is read from.
func (s *Store) Root(r Record) string {
	base := filepath.Join(s.dir, r.Name)
	if r.Linked {
		base = r.Source
	}
	if r.Builtin {
		return filepath.Join(s.builtinDir(), r.Name)
	}
	if r.Subdir != "" {
		return filepath.Join(base, filepath.FromSlash(r.Subdir))
	}
	return base
}

// Stamp changes whenever the index is written; "" without an index.
func (s *Store) Stamp() string {
	info, err := os.Stat(s.indexPath())
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d/%d", info.ModTime().UnixNano(), info.Size())
}

// List returns the installed plugins by name.
func (s *Store) List() ([]Record, error) {
	var idx index
	if _, err := fsstore.ReadJSON(s.indexPath(), &idx); err != nil {
		return nil, err
	}
	records := withBuiltins(idx.Plugins)
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	return records, nil
}

func (s *Store) save(records []Record) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	return fsstore.WriteJSONAtomic(s.indexPath(), index{Plugins: records}, fsstore.FileOptions{})
}

// Load reads a record's plugin from its folder.
func (s *Store) Load(r Record) (*Plugin, error) {
	if r.Builtin {
		if err := s.unpackBuiltin(r.Name); err != nil {
			return nil, err
		}
	}
	return Load(s.Root(r), LoadOptions{Name: r.Name, SkillDirs: r.Skills, DataDir: s.DataDir(r.Name), StateDir: s.stateDir})
}

// InstallOptions say what to install.
type InstallOptions struct {
	// Source is a local folder, a git URL, or a GitHub "owner/repo".
	Source string
	// Entry picks a plugin of a marketplace by name; empty takes the source's own plugin.
	Entry string
}

// Install adds a plugin, enabled. A local folder is linked: it is read in place and later changes
// to it apply. Anything else is cloned with git.
func (s *Store) Install(ctx context.Context, opts InstallOptions) (Record, error) {
	source := strings.TrimSpace(opts.Source)
	if source == "" {
		return Record{}, errors.New("no plugin source given")
	}
	// An index that cannot be read fails the install before anything is fetched.
	if _, err := s.List(); err != nil {
		return Record{}, err
	}
	record := Record{Enabled: true, InstalledAt: time.Now().UTC().Format(time.RFC3339)}
	var checkout, staging string
	var err error
	if info, statErr := os.Stat(source); statErr == nil && info.IsDir() {
		abs, err := filepath.Abs(source)
		if err != nil {
			return Record{}, err
		}
		record.Source, record.Linked, checkout = abs, true, abs
	} else {
		record.Source = gitURL(source)
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return Record{}, err
		}
		staging, err = os.MkdirTemp(s.dir, ".install-")
		if err != nil {
			return Record{}, err
		}
		defer os.RemoveAll(staging)
		checkout = filepath.Join(staging, "repo")
		if err := git(ctx, "", "clone", "--depth", "1", "--", record.Source, checkout); err != nil {
			return Record{}, err
		}
	}
	if err := resolveEntry(checkout, strings.TrimSpace(opts.Entry), &record); err != nil {
		return Record{}, err
	}
	return s.adopt(record, checkout)
}

// adopt makes a fetched plugin an installed one: a clone is moved into the store, and the record
// is saved once the plugin loads. The index is held from reading it to saving it.
func (s *Store) adopt(record Record, checkout string) (Record, error) {
	// The name is also the clone's folder beside the index: checked here too, whoever made the record.
	if !ValidName(record.Name) {
		return Record{}, fmt.Errorf("invalid plugin name %q", record.Name)
	}
	err := s.locked(func() error {
		records, err := s.List()
		if err != nil {
			return err
		}
		for _, existing := range records {
			if strings.EqualFold(existing.Name, record.Name) {
				return fmt.Errorf("plugin %q is already installed (update or remove it first)", existing.Name)
			}
		}
		if !record.Linked {
			target := filepath.Join(s.dir, record.Name)
			// What an install that did not finish left is replaced; anything else there is not a
			// plugin's folder and is not this install's to delete.
			if info, err := os.Lstat(target); err == nil {
				if !info.IsDir() {
					return fmt.Errorf("cannot install plugin %q: %s is in the way and is not a plugin folder", record.Name, target)
				}
				if err := os.RemoveAll(target); err != nil {
					return err
				}
			}
			if err := os.Rename(checkout, target); err != nil {
				return err
			}
		}
		if _, err := s.Load(record); err != nil {
			if !record.Linked {
				_ = os.RemoveAll(filepath.Join(s.dir, record.Name))
			}
			return err
		}
		return s.save(append(records, record))
	})
	if err != nil {
		return Record{}, err
	}
	return record, nil
}

// resolveEntry names the plugin in checkout: its own plugin.json, or the marketplace entry asked for.
func resolveEntry(checkout, entry string, record *Record) error {
	type marketEntry struct {
		Name   string          `json:"name"`
		Source json.RawMessage `json:"source"`
		Skills []string        `json:"skills"`
	}
	var market struct {
		Plugins []marketEntry `json:"plugins"`
	}
	hasMarket := false
	if data, err := os.ReadFile(filepath.Join(checkout, ".claude-plugin", "marketplace.json")); err == nil {
		if err := json.Unmarshal(data, &market); err != nil {
			return fmt.Errorf(".claude-plugin/marketplace.json: %w", err)
		}
		hasMarket = true
	}
	m, err := readManifest(checkout)
	if err != nil {
		return err
	}
	if entry == "" {
		switch {
		case strings.TrimSpace(m.Name) != "":
			record.Name = strings.TrimSpace(m.Name)
		case hasMarket && len(market.Plugins) == 1:
			entry = market.Plugins[0].Name
		case hasMarket:
			names := make([]string, 0, len(market.Plugins))
			for _, p := range market.Plugins {
				names = append(names, p.Name)
			}
			return fmt.Errorf("this is a marketplace of several plugins; pick one with --plugin (%s)", strings.Join(names, ", "))
		default:
			record.Name = filepath.Base(strings.TrimSuffix(strings.TrimSuffix(record.Source, "/"), ".git"))
		}
	}
	if entry != "" {
		if !hasMarket {
			return fmt.Errorf("--plugin %s: the source has no .claude-plugin/marketplace.json", entry)
		}
		found := false
		for _, p := range market.Plugins {
			if p.Name != entry {
				continue
			}
			var rel string
			if json.Unmarshal(p.Source, &rel) != nil {
				return fmt.Errorf("plugin %s is kept outside this marketplace's repository; install it from its own source", entry)
			}
			sub, ok := insideRoot(checkout, rel)
			if !ok {
				return fmt.Errorf("plugin %s has a source outside the marketplace", entry)
			}
			if relSub, err := filepath.Rel(checkout, sub); err == nil && relSub != "." {
				record.Subdir = filepath.ToSlash(relSub)
			}
			record.Name, record.Skills, found = p.Name, p.Skills, true
			break
		}
		if !found {
			return fmt.Errorf("the marketplace has no plugin named %q", entry)
		}
	}
	if !ValidName(record.Name) {
		return fmt.Errorf("invalid plugin name %q", record.Name)
	}
	return nil
}

// gitURL turns a GitHub "owner/repo" into its URL and leaves other sources alone.
func gitURL(source string) string {
	if strings.Contains(source, "://") || strings.HasPrefix(source, "git@") {
		return source
	}
	parts := strings.Split(source, "/")
	if len(parts) == 2 && parts[0] != "" && parts[1] != "" && !strings.HasPrefix(source, ".") {
		return "https://github.com/" + source + ".git"
	}
	return source
}

func git(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// find returns the record named name in records and its place there.
func find(records []Record, name string) (int, error) {
	for i := range records {
		if strings.EqualFold(records[i].Name, name) {
			return i, nil
		}
	}
	return -1, fmt.Errorf("plugin %q is not installed", name)
}

// change applies fn to the index as it is now, holding it from the read to the save.
func (s *Store) change(name string, fn func(records []Record, i int) ([]Record, error)) error {
	return s.locked(func() error {
		records, err := s.List()
		if err != nil {
			return err
		}
		i, err := find(records, name)
		if err != nil {
			return err
		}
		records, err = fn(records, i)
		if err != nil {
			return err
		}
		return s.save(records)
	})
}

// SetEnabled switches a plugin on or off.
func (s *Store) SetEnabled(name string, enabled bool) error {
	return s.change(name, func(records []Record, i int) ([]Record, error) {
		records[i].Enabled = enabled
		return records, nil
	})
}

// Remove uninstalls a plugin: its clone is deleted, a linked folder is left alone. Its data
// folder is deleted too.
func (s *Store) Remove(name string) error {
	return s.change(name, func(records []Record, i int) ([]Record, error) {
		r := records[i]
		if r.Builtin {
			return nil, fmt.Errorf("plugin %q comes with the program: switch it off instead", r.Name)
		}
		if !r.Linked && ValidName(r.Name) {
			if err := os.RemoveAll(filepath.Join(s.dir, r.Name)); err != nil {
				return nil, err
			}
		}
		_ = os.RemoveAll(s.DataDir(r.Name))
		return append(records[:i], records[i+1:]...), nil
	})
}

// Update brings a cloned plugin to its source's latest commit. A linked plugin has nothing to
// update: it is read in place.
func (s *Store) Update(ctx context.Context, name string) error {
	records, err := s.List()
	if err != nil {
		return err
	}
	i, err := find(records, name)
	if err != nil {
		return err
	}
	r := records[i]
	if r.Builtin {
		return fmt.Errorf("plugin %q comes with the program and is updated with it", r.Name)
	}
	if r.Linked {
		return nil
	}
	// The fetch can take minutes: the index is not held meanwhile, and is read again for the save,
	// so what others changed in that time stays.
	dir := filepath.Join(s.dir, r.Name)
	if err := git(ctx, dir, "fetch", "--depth", "1", "origin"); err != nil {
		return err
	}
	if err := git(ctx, dir, "reset", "--hard", "FETCH_HEAD"); err != nil {
		return err
	}
	return s.change(r.Name, func(records []Record, i int) ([]Record, error) {
		records[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return records, nil
	})
}
