package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/gitexec"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
)

// DirName is the plugins folder under the state folder.
const DirName = "plugins"

// Record is an installed plugin as the index keeps it.
type Record struct {
	Name string `json:"name"`
	// Source is what it was installed from: a git URL, an HTTP(S) URL, a local path, or an uploaded filename.
	Source string `json:"source"`
	// Kind is the install transport: "" / "git", "zip", "manifest", or "archive".
	Kind string `json:"kind,omitempty"`
	// Linked plugins are read from Source in place; the others live under the store.
	Linked bool `json:"linked,omitempty"`
	// Builtin plugins come inside the program (builtin.go): they are not fetched, updated or
	// removed, only switched on and off.
	Builtin bool `json:"builtin,omitempty"`
	// Subdir is the plugin's folder inside the clone or the linked folder.
	Subdir string `json:"subdir,omitempty"`
	// Skills, when set, are the only skill folders taken. No install sets it any more: a record
	// from when a plugin could be picked out of a marketplace file keeps its list.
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

	secretOnce   sync.Once
	osStore      secref.OSStore
	secretSource secref.Source
	customSecret bool

	modelsCatalog func(context.Context) (any, error)
	imageOp       func(context.Context, *Plugin, string, json.RawMessage) (any, int, error)
}

// NewStore is the store under stateDir.
func NewStore(stateDir string) *Store {
	return &Store{stateDir: stateDir, dir: filepath.Join(stateDir, DirName)}
}

// WithSecretStore overrides the OS secret store and secret resolver source used for plugin secret
// fields (primarily for tests or custom host wiring).
func (s *Store) WithSecretStore(osStore secref.OSStore, source secref.Source) *Store {
	s.osStore = osStore
	s.secretSource = source
	s.customSecret = true
	return s
}

// WithModelsCatalog sets the runtime callback supplying `host.models.catalog()` for plugins
// declaring the "models" capability (for example, resolving a custom `llm.pricing_file`).
func (s *Store) WithModelsCatalog(fn func(context.Context) (any, error)) *Store {
	s.modelsCatalog = fn
	return s
}

// WithImageOp sets the runtime callback supplying `host.image.*` operations for Canvas actions
// and hooks of plugins declaring the "image" capability.
func (s *Store) WithImageOp(fn func(context.Context, *Plugin, string, json.RawMessage) (any, int, error)) *Store {
	s.imageOp = fn
	return s
}

func (s *Store) imageOpFor(p *Plugin) func(context.Context, string, json.RawMessage) (any, int, error) {
	if p == nil || !p.HasCapability(CapabilityImage) {
		return nil
	}
	return func(ctx context.Context, op string, raw json.RawMessage) (any, int, error) {
		if s != nil && s.imageOp != nil {
			return s.imageOp(ctx, p, op, raw)
		}
		return nil, 503, errors.New("image host capability is unavailable in this runtime")
	}
}

func (s *Store) modelsCatalogFor(p *Plugin) func(context.Context) (any, int, error) {
	if p == nil || !p.HasCapability(CapabilityModels) {
		return nil
	}
	return func(ctx context.Context) (any, int, error) {
		if s != nil && s.modelsCatalog != nil {
			res, err := s.modelsCatalog(ctx)
			return res, 0, err
		}
		return llm.BuildPricedCatalog(uniaiapi.DefaultPricingCatalog()), 0, nil
	}
}

func (s *Store) initDefaultSecrets() {
	s.secretOnce.Do(func() {
		if s.customSecret {
			return
		}
		s.osStore = secref.NewOSStore()
		s.secretSource = secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, s.osStore)
	})
}

func (s *Store) effectiveOSStore() secref.OSStore {
	if !s.customSecret {
		s.initDefaultSecrets()
	}
	return s.osStore
}

func (s *Store) effectiveSecretSource() secref.Source {
	if !s.customSecret {
		s.initDefaultSecrets()
	}
	if s.secretSource != nil {
		return s.secretSource
	}
	return secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, s.osStore)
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
	if r.Builtin {
		return filepath.Join(s.builtinDir(), r.Name)
	}
	base := filepath.Join(s.dir, r.Name)
	if r.Linked {
		base = r.Source
	}
	if r.Subdir != "" {
		return filepath.Join(base, filepath.FromSlash(r.Subdir))
	}
	return base
}

// Stamp changes whenever the index or a plugin's saved configuration is written; "" when neither exists.
func (s *Store) Stamp() string {
	cfg := s.configStamp()
	info, err := os.Stat(s.indexPath())
	if err != nil {
		return cfg
	}
	return fmt.Sprintf("%d/%d%s", info.ModTime().UnixNano(), info.Size(), cfg)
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

// Load reads a record's plugin from its folder and resolves any saved configuration for it.
func (s *Store) Load(r Record) (*Plugin, error) {
	if r.Builtin {
		canon, ok := canonicalBuiltinName(r.Name)
		if !ok {
			return nil, fmt.Errorf("the built-in %s plugin is not available", strings.TrimSpace(r.Name))
		}
		r = Record{Name: canon, Source: BuiltinSource, Builtin: true, Enabled: r.Enabled}
		if err := s.unpackBuiltin(r.Name); err != nil {
			return nil, err
		}
	}
	p, err := Load(s.Root(r), LoadOptions{Name: r.Name, SkillDirs: r.Skills, DataDir: s.DataDir(r.Name), StateDir: s.stateDir, builtin: r.Builtin})
	if err != nil {
		return nil, err
	}
	p.Builtin = r.Builtin
	if !r.Builtin {
		// A channel a built-in plugin provides is that plugin's alone; the rest of this one works.
		if claim := builtinChannelClaim(p.Channel); claim != "" {
			p.Channel, p.ChannelProblem = nil, claim
		}
	}
	p.store = s
	s.populatePluginConfigEnv(p)
	return p, nil
}

// LoadBuiltin loads the compiled-in built-in plugin named name. It never resolves a local folder
// or a non-built-in plugin installed under the same name.
func (s *Store) LoadBuiltin(name string) (*Plugin, error) {
	canon, ok := canonicalBuiltinName(name)
	if !ok {
		return nil, fmt.Errorf("the built-in %s plugin is not available", strings.TrimSpace(name))
	}
	records, err := s.List()
	if err != nil {
		return nil, err
	}
	// A legacy plugin installed as channel-slack must not hide the embedded Slack
	// transport. Other channels report a shadowed install until it is removed.
	for _, rec := range records {
		if !strings.EqualFold(rec.Name, canon) {
			continue
		}
		if !rec.Builtin {
			if canon == "channel-slack" {
				continue
			}
			return nil, fmt.Errorf("built-in plugin %q is shadowed by an installed plugin of the same name (remove it with 'morph plugins remove %s')", canon, rec.Name)
		}
		if !rec.Enabled {
			return nil, fmt.Errorf("plugin %q is disabled (enable it with 'morph plugins enable %s')", rec.Name, rec.Name)
		}
		return s.Load(rec)
	}
	if canon == "channel-slack" {
		return s.Load(Record{Name: canon, Source: BuiltinSource, Builtin: true, Enabled: true})
	}
	return nil, fmt.Errorf("the built-in %s plugin is not available", canon)
}

// LoadDir loads an uninstalled local plugin folder against this store and applies the same
// built-in channel claim guard as a non-built-in installed plugin.
func (s *Store) LoadDir(root, name string) (*Plugin, error) {
	p, err := Load(root, LoadOptions{
		Name:     name,
		DataDir:  s.DataDir(name),
		StateDir: s.stateDir,
	})
	if err != nil {
		return nil, err
	}
	p.localDir = true
	if claim := builtinChannelClaim(p.Channel); claim != "" {
		p.Channel, p.ChannelProblem = nil, claim
	}
	p.store = s
	s.populatePluginConfigEnv(p)
	return p, nil
}

// InstallOptions say what to install.
type InstallOptions struct {
	// Source is a local folder or a git URL (ParseSource).
	Source string
	// UpdateName, when set in place of Source, previews the latest commit of an installed git plugin
	// (keeping its Subdir).
	UpdateName string
	// FromPerson says the person typed the source themselves (the command line or Settings). A source
	// from a conversation is a git URL over https only: no local path, ssh key or git helper transport
	// is reached through it.
	FromPerson bool
	// Replace overwrites an already installed plugin of the same name, keeping its data folder.
	Replace bool
}

// Source is where a plugin is installed from: a folder on this machine, or a git repository and
// the plugin's folder in it.
type Source struct {
	// Local is the folder, absolute; empty for a git source.
	Local string
	// URL is the repository to clone.
	URL string
	// Subdir is the plugin's folder in the repository, with forward slashes; empty for its root.
	Subdir string
}

// looksLikeLocalSource reports whether source is written as a local filesystem path or file URI.
func looksLikeLocalSource(source string) bool {
	return strings.HasPrefix(source, "/") || strings.HasPrefix(source, ".") || strings.HasPrefix(source, "~") || strings.HasPrefix(source, "file:")
}

func resolveLocalCandidate(source string) (string, bool) {
	if strings.HasPrefix(source, "file:") {
		u, err := url.Parse(source)
		if err != nil || u.Scheme != "file" || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) || u.Path == "" {
			return "", false
		}
		p := u.Path
		if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
			p = p[1:]
		}
		return filepath.FromSlash(p), true
	}
	if source == "~" || strings.HasPrefix(source, "~/") || strings.HasPrefix(source, `~\`) {
		return pathutil.ExpandHomePath(strings.ReplaceAll(source, `\`, "/")), true
	}
	return source, true
}

// ParseSource reads what a person gives as a plugin's source: a folder or .zip archive on this
// machine, an HTTP(S) manifest/zip URL, or a git URL. A link to a folder of a GitHub repository
// (.../tree/<branch>/<folder>) names the plugin in that folder; the repository's default branch is
// the one taken when cloned with git.
func ParseSource(source string) (Source, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return Source{}, errors.New("no plugin source given")
	}
	if candidate, ok := resolveLocalCandidate(source); ok && candidate != "" {
		if info, err := os.Stat(candidate); err == nil && (info.IsDir() || isLocalZipFile(candidate, info)) {
			abs, err := filepath.Abs(candidate)
			if err != nil {
				return Source{}, err
			}
			return Source{Local: abs}, nil
		}
	}
	if looksLikeLocalSource(source) {
		return Source{}, fmt.Errorf("there is no folder or .zip archive at %s", source)
	}
	if gh, isGH, ghErr := parseGitHubRepoURL(source); isGH {
		if ghErr != nil {
			return Source{}, ghErr
		}
		return Source{
			URL:    "https://github.com/" + gh.owner + "/" + gh.repo + ".git",
			Subdir: gh.subdir,
		}, nil
	}
	if strings.Contains(source, "://") || strings.HasPrefix(source, "git@") {
		return Source{URL: source}, nil
	}
	return Source{}, fmt.Errorf("%q is neither a folder on this machine nor a valid URL", source)
}

// Install adds a plugin, enabled, without asking: the command line, the Console and a conversation
// show a Preview first and install that. A local folder is linked: it is read in place and later
// changes to it apply. Archives, HTTP manifests, and git repositories are copied into the store.
func (s *Store) Install(ctx context.Context, opts InstallOptions) (Record, error) {
	plan, err := classifySource(opts.Source, true)
	if err != nil {
		return Record{}, err
	}
	// An index that cannot be read fails the install before anything is fetched.
	if _, err := s.List(); err != nil {
		return Record{}, err
	}
	var staging string
	if plan.mode != sourceModeLocalDir {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return Record{}, err
		}
		staging, err = os.MkdirTemp(s.dir, ".install-")
		if err != nil {
			return Record{}, err
		}
		defer os.RemoveAll(staging)
	}
	fetched, err := fetchPluginSource(ctx, plan, staging, true)
	if err != nil {
		return Record{}, err
	}
	record := Record{
		Source:      fetched.sourceURL,
		Kind:        fetched.kind,
		Linked:      fetched.linked,
		Subdir:      fetched.subdir,
		Enabled:     true,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := nameRecord(fetched.checkout, &record); err != nil {
		return Record{}, err
	}
	return s.adoptWith(record, fetched.checkout, adoptOptions{replace: opts.Replace})
}

type adoptOptions struct {
	replace     bool
	keepEnabled bool
}

func (s *Store) adopt(record Record, checkout string) (Record, error) {
	return s.adoptWith(record, checkout, adoptOptions{})
}

// idTaken refuses a plugin whose id another installed plugin has: the same plugin under a second
// name. skip is the index of the record being replaced, or -1. A plugin without an id is never
// refused, and neither is one whose namesake cannot be read.
func (s *Store) idTaken(records []Record, skip int, p *Plugin) error {
	if p == nil || p.ID == "" {
		return nil
	}
	for i, other := range records {
		if i == skip {
			continue
		}
		installed, err := s.Load(other)
		if err != nil || installed.ID != p.ID {
			continue
		}
		return fmt.Errorf("plugin %q has the id %s, which the installed plugin %q has too (remove that one first)", p.Name, p.ID, installed.Name)
	}
	return nil
}

// adoptWith makes a fetched plugin an installed one: a clone is moved into the store, and the
// record is saved once the plugin loads. The index is held from reading it to saving it.
func (s *Store) adoptWith(record Record, checkout string, opts adoptOptions) (Record, error) {
	// The name is also the clone's folder beside the index: checked here too, whoever made the record.
	if !ValidName(record.Name) {
		return Record{}, fmt.Errorf("invalid plugin name %q", record.Name)
	}
	err := s.locked(func() error {
		records, err := s.List()
		if err != nil {
			return err
		}
		existingIdx := -1
		for i, existing := range records {
			if strings.EqualFold(existing.Name, record.Name) {
				if existing.Builtin {
					return fmt.Errorf("plugin %q comes with the program and cannot be replaced", existing.Name)
				}
				if !opts.replace {
					return fmt.Errorf("plugin %q is already installed (update or remove it first)", existing.Name)
				}
				existingIdx = i
				break
			}
		}
		var existing Record
		if existingIdx >= 0 {
			existing = records[existingIdx]
			record.Name = existing.Name
			if existing.InstalledAt != "" {
				record.InstalledAt = existing.InstalledAt
			}
			record.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			if opts.keepEnabled {
				record.Enabled = existing.Enabled
			}
		}
		target := filepath.Join(s.dir, record.Name)
		var backup string
		restoreBackup := func() {
			if backup != "" {
				_ = os.RemoveAll(target)
				_ = os.Rename(backup, target)
				_ = os.RemoveAll(filepath.Dir(backup))
			}
		}
		if !record.Linked {
			if info, err := os.Lstat(target); err == nil {
				if !info.IsDir() {
					return fmt.Errorf("cannot install plugin %q: %s is in the way and is not a plugin folder", record.Name, target)
				}
				if existingIdx >= 0 && !existing.Linked {
					backupDir, err := os.MkdirTemp(s.dir, ".replace-")
					if err != nil {
						return err
					}
					backup = filepath.Join(backupDir, "prev")
					if err := os.Rename(target, backup); err != nil {
						_ = os.RemoveAll(backupDir)
						return err
					}
				} else if err := os.RemoveAll(target); err != nil {
					return err
				}
			}
			if err := os.Rename(checkout, target); err != nil {
				restoreBackup()
				return err
			}
		}
		loaded, err := s.Load(record)
		if err == nil {
			err = s.idTaken(records, existingIdx, loaded)
		}
		if err == nil && loaded.Canvas != nil && loaded.Canvas.Type == CanvasTypeNative {
			var source []byte
			source, err = readCanvasFile(loaded.Root, filepath.Join(loaded.Root, filepath.FromSlash(loaded.Canvas.Entry)), maxCanvasEntryBytes)
			if err == nil {
				_, err = s.nativeModule(context.Background(), loaded.Name, source, true)
			}
		}
		if err != nil {
			if !record.Linked {
				_ = os.RemoveAll(target)
				restoreBackup()
			}
			return err
		}
		if backup != "" {
			_ = os.RemoveAll(filepath.Dir(backup))
		}
		if existingIdx >= 0 {
			// Switching a cloned plugin to a linked local folder removes the old clone while keeping DataDir.
			if !existing.Linked && record.Linked {
				_ = os.RemoveAll(target)
			}
			// Switching out of a legacy marketplace skill subset takes the new plugin's whole skills list.
			records[existingIdx] = record
			return s.save(records)
		}
		return s.save(append(records, record))
	})
	if err != nil {
		return Record{}, err
	}
	return record, nil
}

// nameRecord names the plugin of a fetched source, in checkout or the record's folder of it: by
// its manifest, else by its folder. The folder must hold a plugin: a manifest, skills or hooks.
func nameRecord(checkout string, record *Record) error {
	root := checkout
	if record.Subdir != "" {
		sub, ok := insideRoot(checkout, record.Subdir)
		if !ok {
			return fmt.Errorf("the folder %s is outside the repository", record.Subdir)
		}
		if info, err := os.Stat(sub); err != nil || !info.IsDir() {
			return fmt.Errorf("the repository has no folder %s", record.Subdir)
		}
		root = sub
	}
	m, err := readManifest(root)
	if err != nil {
		return err
	}
	if m.file == "" && !hasPluginFiles(root) {
		return errors.New("no plugin is here: the folder has no plugin manifest, no skills and no hooks. For a plugin kept in a folder of a repository, give that folder (on GitHub, the link to it)")
	}
	record.Name = strings.TrimSpace(m.Name)
	if record.Name == "" {
		record.Name = defaultRecordName(*record)
	}
	if !ValidName(record.Name) {
		return fmt.Errorf("invalid plugin name %q", record.Name)
	}
	return nil
}

func defaultRecordName(record Record) string {
	if record.Subdir != "" {
		return filepath.Base(filepath.FromSlash(record.Subdir))
	}
	if record.Linked {
		return filepath.Base(record.Source)
	}
	named := record.Source
	isURL := strings.Contains(named, "://")
	if isURL {
		named, _, _ = strings.Cut(named, "?")
		named, _, _ = strings.Cut(named, "#")
	}
	named = strings.TrimSuffix(named, "/")
	switch record.Kind {
	case KindZip, KindArchive:
		if strings.HasSuffix(strings.ToLower(named), ".zip") {
			named = named[:len(named)-4]
		}
	case "", KindGit:
		if strings.HasSuffix(strings.ToLower(named), ".git") {
			named = named[:len(named)-4]
		}
	}
	if isURL || strings.HasPrefix(named, "git@") {
		if strings.HasPrefix(named, "git@") {
			if _, rest, ok := strings.Cut(named, ":"); ok && rest != "" {
				named = rest
			}
		}
		return filepath.Base(filepath.FromSlash(named))
	}
	return filepath.Base(named)
}

// hasPluginFiles reports whether root, a folder without a manifest, is still a plugin: one with a
// skill or a hook to read.
func hasPluginFiles(root string) bool {
	p, err := Load(root, LoadOptions{Name: "plugin"})
	return err == nil && (len(p.Skills) > 0 || len(p.Hooks) > 0)
}

func git(ctx context.Context, dir string, args ...string) error {
	res, err := gitexec.Run(ctx, gitexec.Options{
		Dir:      dir,
		Args:     args,
		Priority: gitexec.PriorityHigh,
		Combined: true,
	})
	if err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(res.Combined))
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
		_ = os.Remove(filepath.Join(s.dir, ".canvas-cache", r.Name+".js"))
		s.deleteStoredPluginConfig(context.Background(), r.Name)
		return append(records[:i], records[i+1:]...), nil
	})
}

// Update brings an installed plugin up to date from its source. A linked plugin has nothing to
// update (it is read in place); an uploaded archive has no remote source and is refused.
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
	if r.Kind == KindArchive {
		return fmt.Errorf("plugin %q was installed from an uploaded archive and has no remote source to update from", r.Name)
	}
	if r.Kind == KindZip || r.Kind == KindManifest {
		return s.updateByRefetch(ctx, r)
	}
	// Git plugin: if git is absent and this is a GitHub URL, fall back to re-fetching the archive.
	if _, err := lookPathGit(); err != nil {
		if _, isGH, ghErr := parseGitHubRepoURL(r.Source); isGH && ghErr == nil {
			return s.updateByRefetch(ctx, r)
		}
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

func (s *Store) updateByRefetch(ctx context.Context, existing Record) error {
	plan, err := planForExistingRecord(existing)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(s.dir, ".update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	fetched, err := fetchPluginSource(ctx, plan, staging, true)
	if err != nil {
		return err
	}
	updated := Record{
		Name:        existing.Name,
		Source:      fetched.sourceURL,
		Kind:        fetched.kind,
		Subdir:      fetched.subdir,
		Enabled:     existing.Enabled,
		InstalledAt: existing.InstalledAt,
	}
	if err := nameRecord(fetched.checkout, &updated); err != nil {
		return err
	}
	// Preserve the installed plugin's registered name on in-place update.
	updated.Name = existing.Name
	_, err = s.adoptWith(updated, fetched.checkout, adoptOptions{replace: true, keepEnabled: true})
	return err
}
