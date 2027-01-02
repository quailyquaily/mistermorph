package plugins

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/gitexec"
)

// previewTTL is how long a previewed plugin waits to be installed.
const previewTTL = 30 * time.Minute

// HookView is one command a plugin would run, as a preview shows it.
type HookView struct {
	Event   string `json:"event"`
	Matcher string `json:"matcher,omitempty"`
	Command string `json:"command"`
	Async   bool   `json:"async,omitempty"`
}

// PreviewSource is where a previewed plugin came from: a git URL, pinned to the commit that was
// fetched, or a folder on this machine (no commit, Linked).
type PreviewSource struct {
	URL    string `json:"url"`
	Commit string `json:"commit"`
	// Subdir is the plugin's folder in the repository.
	Subdir string `json:"subdir,omitempty"`
	// Linked: the folder is read in place once installed, so what it holds can change afterwards.
	Linked bool `json:"linked,omitempty"`
}

// Preview is a plugin fetched and read, not yet installed: what the person approves. Installing
// it installs these very files.
type Preview struct {
	ID   string `json:"preview_id,omitempty"`
	Name string `json:"name"`
	// PluginID is the identifier the plugin's developer gave it, and Title the name it is shown
	// under.
	PluginID     string        `json:"id,omitempty"`
	Title        string        `json:"title,omitempty"`
	Version      string        `json:"version,omitempty"`
	Description  string        `json:"description,omitempty"`
	Logo         string        `json:"logo,omitempty"`
	LogoHash     string        `json:"logo_hash,omitempty"`
	LogoProblem  string        `json:"logo_problem,omitempty"`
	Source       PreviewSource `json:"source"`
	Skills       []SkillView   `json:"skills"`
	Capabilities []string      `json:"capabilities,omitempty"`
	// Hooks are the shell commands, MCP calls, or JS modules the plugin runs by itself, outside the guard.
	Hooks        []HookView `json:"hooks"`
	HookProblems []string   `json:"hook_problems,omitempty"`
	// MCPServers are the MCP servers the plugin starts or calls while it is switched on, outside
	// the guard: a stdio server is a program run with the user's rights, like a hook.
	// MCPProblems names the servers left out.
	MCPServers  []MCPServer `json:"mcp_servers,omitempty"`
	MCPProblems []string    `json:"mcp_problems,omitempty"`
	// Env is what the plugin adds to the environment of its hooks and of the shell tools.
	Env map[string]string `json:"env,omitempty"`
	// Canvas is the page the plugin brings to the Console.
	Canvas        *Canvas       `json:"canvas,omitempty"`
	Config        []ConfigField `json:"config,omitempty"`
	ConfigProblem string        `json:"config_problem,omitempty"`
	Skipped       []string      `json:"skipped,omitempty"`
	// Agents are the roles the plugin's agent files make: one role set, RoleSet, which the owner
	// may put the helpers on. AgentProblems names the files left out; AgentNotes the caveats.
	Agents        []Agent  `json:"agents,omitempty"`
	RoleSet       string   `json:"role_set,omitempty"`
	AgentProblems []string `json:"agent_problems,omitempty"`
	AgentNotes    []string `json:"agent_notes,omitempty"`
	// Jobs are the scheduled jobs the plugin offers. Installing adds none of them.
	Jobs           []JobOffer   `json:"jobs,omitempty"`
	JobsProblem    string       `json:"jobs_problem,omitempty"`
	Channel        *ChannelSpec `json:"channel,omitempty"`
	ChannelProblem string       `json:"channel_problem,omitempty"`
	// Memory is the memory the plugin keeps in place of the built-in one; MemoryProblem says why
	// a declaration was left out.
	Memory         *MemorySpec  `json:"memory,omitempty"`
	MemoryProblem  string       `json:"memory_problem,omitempty"`
	Tools          *ToolsSpec   `json:"tools,omitempty"`
	ToolsProblem   string       `json:"tools_problem,omitempty"`
	Service        *ServiceSpec `json:"service,omitempty"`
	ServiceProblem string       `json:"service_problem,omitempty"`
	Reader         *ReaderSpec  `json:"reader,omitempty"`
	ReaderProblem  string       `json:"reader_problem,omitempty"`
	// Installed is set when a plugin of this name is installed already: installing requires Replace.
	Installed bool `json:"installed,omitempty"`
	// Builtin is set when the installed plugin of this name comes inside the program and cannot be replaced.
	Builtin bool `json:"builtin,omitempty"`
	// InstalledSource and InstalledVersion describe the currently installed plugin when Installed is true.
	InstalledSource  string    `json:"installed_source,omitempty"`
	InstalledVersion string    `json:"installed_version,omitempty"`
	ExpiresAt        time.Time `json:"expires_at,omitzero"`
}

type stagedPreview struct {
	preview  Preview
	storeDir string
	staging  string
	checkout string
	record   Record
}

// previews are the fetched plugins of this process, by preview id, and the staging folders of the
// previews still being fetched: a folder is this process's from before it is made.
var previews = struct {
	sync.Mutex
	byID     map[string]*stagedPreview
	fetching map[string]bool
}{byID: map[string]*stagedPreview{}, fetching: map[string]bool{}}

func (s *Store) stagingDir() string { return filepath.Join(s.dir, ".staging") }

// sweepPreviews drops expired previews, and staging folders no preview of this process owns (an
// earlier process's).
func (s *Store) sweepPreviews(now time.Time) {
	owned := map[string]bool{}
	for id, staged := range previews.byID {
		if now.After(staged.preview.ExpiresAt) {
			_ = os.RemoveAll(staged.staging)
			delete(previews.byID, id)
			continue
		}
		owned[staged.staging] = true
	}
	for staging := range previews.fetching {
		owned[staging] = true
	}
	entries, _ := os.ReadDir(s.stagingDir())
	for _, entry := range entries {
		if dir := filepath.Join(s.stagingDir(), entry.Name()); !owned[dir] {
			_ = os.RemoveAll(dir)
		}
	}
}

// Preview fetches a plugin and reads it without installing it: what a person is shown before they
// say yes. Git repositories, ZIP archives, and HTTP manifest trees are staged into a staging folder,
// and installing the preview installs those very files. A local folder (opts.FromPerson only) is
// read where it is, and is linked on install.
func (s *Store) Preview(ctx context.Context, opts InstallOptions) (Preview, error) {
	records, err := s.List()
	if err != nil {
		return Preview{}, err
	}
	var plan sourcePlan
	var existingName string
	if updateName := strings.TrimSpace(opts.UpdateName); updateName != "" {
		i, err := find(records, updateName)
		if err != nil {
			return Preview{}, err
		}
		existing := records[i]
		if existing.Builtin {
			return Preview{}, fmt.Errorf("plugin %q comes with the program and is updated with it", existing.Name)
		}
		if existing.Linked {
			return Preview{}, fmt.Errorf("plugin %q is linked to %s and read in place", existing.Name, existing.Source)
		}
		plan, err = planForExistingRecord(existing)
		if err != nil {
			return Preview{}, err
		}
		if !opts.FromPerson && plan.mode == sourceModeLocalZip {
			return Preview{}, errors.New("a plugin is installed here from an https URL, not from a local path on the agent's machine")
		}
		existingName = existing.Name
	} else {
		plan, err = classifySource(opts.Source, opts.FromPerson)
		if err != nil {
			return Preview{}, err
		}
	}

	now := time.Now().UTC()
	id, err := newPreviewID()
	if err != nil {
		return Preview{}, err
	}
	staging := filepath.Join(s.stagingDir(), id)
	// The folder is owned before it exists, so another preview's sweep leaves it alone while this
	// one is fetched and read.
	previews.Lock()
	s.sweepPreviews(now)
	previews.fetching[staging] = true
	previews.Unlock()
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(staging)
		}
		previews.Lock()
		delete(previews.fetching, staging)
		previews.Unlock()
	}()

	if plan.mode != sourceModeLocalDir {
		if err := os.MkdirAll(staging, 0o700); err != nil {
			return Preview{}, err
		}
	}
	fetched, err := fetchPluginSource(ctx, plan, staging, opts.FromPerson)
	if err != nil {
		return Preview{}, err
	}
	record := Record{
		Source:  fetched.sourceURL,
		Kind:    fetched.kind,
		Linked:  fetched.linked,
		Subdir:  fetched.subdir,
		Enabled: true,
	}
	if err := nameRecord(fetched.checkout, &record); err != nil {
		return Preview{}, err
	}
	if existingName != "" {
		record.Name = existingName
	}
	root := fetched.checkout
	if record.Subdir != "" {
		root = filepath.Join(fetched.checkout, filepath.FromSlash(record.Subdir))
	}
	commit := fetched.commit
	if !fetched.linked && commit == "" {
		commit, err = stagedDigest(fetched.checkout)
		if err != nil {
			return Preview{}, err
		}
	}
	preview, err := s.finishPreview(records, now, id, staging, fetched.checkout, root, record, commit)
	if err != nil {
		return Preview{}, err
	}
	keep = true
	return preview, nil
}

// PreviewArchive stages an uploaded .zip archive without installing it, returning a Preview whose
// Commit is a deterministic sha256 digest of the extracted plugin files.
func (s *Store) PreviewArchive(ctx context.Context, data []byte, filename string) (Preview, error) {
	if err := ctx.Err(); err != nil {
		return Preview{}, err
	}
	records, err := s.List()
	if err != nil {
		return Preview{}, err
	}
	if len(data) == 0 {
		return Preview{}, errors.New("zip archive is empty")
	}
	if len(data) > maxArchiveBytes {
		return Preview{}, fmt.Errorf("zip archive exceeds maximum size of %d MiB", maxArchiveBytes>>20)
	}
	sourceName := cleanArchiveFilename(filename)

	now := time.Now().UTC()
	id, err := newPreviewID()
	if err != nil {
		return Preview{}, err
	}
	staging := filepath.Join(s.stagingDir(), id)
	previews.Lock()
	s.sweepPreviews(now)
	previews.fetching[staging] = true
	previews.Unlock()
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(staging)
		}
		previews.Lock()
		delete(previews.fetching, staging)
		previews.Unlock()
	}()

	if err := os.MkdirAll(staging, 0o700); err != nil {
		return Preview{}, err
	}
	checkout, err := extractZip(data, filepath.Join(staging, "archive"))
	if err != nil {
		return Preview{}, err
	}
	record := Record{
		Source:  sourceName,
		Kind:    KindArchive,
		Enabled: true,
	}
	if err := nameRecord(checkout, &record); err != nil {
		return Preview{}, err
	}
	commit, err := stagedDigest(checkout)
	if err != nil {
		return Preview{}, err
	}
	preview, err := s.finishPreview(records, now, id, staging, checkout, checkout, record, commit)
	if err != nil {
		return Preview{}, err
	}
	keep = true
	return preview, nil
}

func cleanArchiveFilename(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if name == "" {
		return "uploaded.zip"
	}
	base := filepath.Base(name)
	if base == "" || base == "." || base == "/" || base == ".." {
		return "uploaded.zip"
	}
	return base
}

func (s *Store) finishPreview(records []Record, now time.Time, id, staging, checkout, root string, record Record, commit string) (Preview, error) {
	p, err := Load(root, LoadOptions{Name: record.Name, SkillDirs: record.Skills})
	if err != nil {
		return Preview{}, err
	}
	if claim := builtinChannelClaim(p.Channel); claim != "" {
		p.Channel, p.ChannelProblem = nil, claim
	}
	preview := PreviewOf(p)
	preview.ID = id
	preview.Source = PreviewSource{URL: record.Source, Commit: commit, Subdir: record.Subdir, Linked: record.Linked}
	preview.ExpiresAt = now.Add(previewTTL)
	for _, existing := range records {
		if strings.EqualFold(existing.Name, record.Name) {
			preview.Installed = true
			preview.Builtin = existing.Builtin
			if !existing.Builtin {
				preview.InstalledSource = existing.Source
			}
			if loaded, err := s.Load(existing); err == nil {
				preview.InstalledVersion = loaded.Version
			}
			break
		}
	}
	previews.Lock()
	previews.byID[id] = &stagedPreview{preview: preview, storeDir: s.dir, staging: staging, checkout: checkout, record: record}
	previews.Unlock()
	return preview, nil
}

// CapabilitySummary describes what a declared root capability permits, for install previews.
func CapabilitySummary(name string) string {
	switch strings.TrimSpace(name) {
	case CapabilityOrchestration:
		return "create, message, read, and stop conversations"
	case CapabilityVoice:
		return "host-proxied voice turns"
	case CapabilityWorkspace:
		return "read the adjacent conversation's workspace"
	default:
		return ""
	}
}

// FormatPreviewCapabilities formats capability names with their human-readable preview summaries.
func FormatPreviewCapabilities(capabilities []string) []string {
	if len(capabilities) == 0 {
		return nil
	}
	out := make([]string, 0, len(capabilities))
	for _, capName := range capabilities {
		if desc := CapabilitySummary(capName); desc != "" {
			out = append(out, capName+" ("+desc+")")
		} else {
			out = append(out, capName)
		}
	}
	return out
}

// PreviewOf is what a loaded plugin brings, as a preview shows it: no source, no preview ID.
func PreviewOf(p *Plugin) Preview {
	preview := Preview{
		Name:           p.Name,
		PluginID:       p.ID,
		Title:          p.Title,
		Version:        p.Version,
		Description:    p.Description,
		Logo:           p.Logo,
		LogoHash:       p.LogoHash,
		LogoProblem:    p.LogoProblem,
		Skills:         []SkillView{},
		Capabilities:   append([]string(nil), p.Capabilities...),
		Hooks:          []HookView{},
		HookProblems:   append([]string(nil), p.HookProblems...),
		MCPServers:     p.MCPServers,
		MCPProblems:    p.MCPProblems,
		Env:            p.Env,
		Canvas:         p.Canvas,
		Config:         p.Config,
		ConfigProblem:  p.ConfigProblem,
		Skipped:        p.Skipped,
		Agents:         p.Agents,
		AgentProblems:  p.AgentProblems,
		AgentNotes:     p.AgentNotes,
		Jobs:           p.Jobs,
		JobsProblem:    p.JobsProblem,
		Channel:        p.Channel,
		ChannelProblem: p.ChannelProblem,
		Memory:         p.Memory,
		MemoryProblem:  p.MemoryProblem,
		Tools:          p.Tools,
		ToolsProblem:   p.ToolsProblem,
		Service:        p.Service,
		ServiceProblem: p.ServiceProblem,
		Reader:         p.Reader,
		ReaderProblem:  p.ReaderProblem,
	}
	if len(p.Agents) > 0 {
		preview.RoleSet = RoleSetID(p.Name)
	}
	for _, skill := range p.Skills {
		preview.Skills = append(preview.Skills, SkillView{Name: skill.Name, Description: skill.Description})
	}
	events := make([]string, 0, len(p.Hooks))
	for event := range p.Hooks {
		events = append(events, event)
	}
	sort.Strings(events)
	for _, event := range events {
		for _, group := range p.Hooks[event] {
			for _, handler := range group.Handlers {
				what := handler.Command
				if handler.MCPTool != "" {
					what = "MCP tool " + handler.MCPTool + " of the server " + handler.MCPServer
				} else if handler.Type == HookTypeJS {
					what = "JS module " + handler.Entry + " (" + handler.Export + ")"
				}
				preview.Hooks = append(preview.Hooks, HookView{Event: event, Matcher: group.Matcher, Command: what, Async: handler.Async})
			}
		}
	}
	return preview
}

// LookupPreview returns a preview that can still be installed.
func LookupPreview(id string) (Preview, bool) {
	previews.Lock()
	defer previews.Unlock()
	staged, ok := previews.byID[strings.TrimSpace(id)]
	if !ok || time.Now().After(staged.preview.ExpiresAt) {
		return Preview{}, false
	}
	return staged.preview, true
}

// LookupPreviewLogo returns the validated logo asset of a non-expired staged preview owned by s.
func (s *Store) LookupPreviewLogo(id string) (LogoAsset, bool) {
	previews.Lock()
	staged, ok := previews.byID[strings.TrimSpace(id)]
	if !ok || staged.storeDir != s.dir || time.Now().After(staged.preview.ExpiresAt) || staged.preview.Logo == "" {
		previews.Unlock()
		return LogoAsset{}, false
	}
	root := staged.checkout
	if staged.record.Subdir != "" {
		root = filepath.Join(staged.checkout, filepath.FromSlash(staged.record.Subdir))
	}
	rel := staged.preview.Logo
	previews.Unlock()

	validated, err := readLogoData(root, rel)
	if err != nil {
		return LogoAsset{}, false
	}
	return LogoAsset{MIME: validated.MIME, Hash: validated.Hash, Data: validated.Data}, true
}

// PreviewedInstall names the preview to install, with what the caller believes it holds.
type PreviewedInstall struct {
	PreviewID   string
	Name        string
	Source      string
	Commit      string
	Replace     bool
	KeepEnabled bool
}

// InstallPreviewed installs the files of a preview. The name, source and commit must be the
// preview's: what the person approved is what is installed.
func (s *Store) InstallPreviewed(req PreviewedInstall) (Record, error) {
	previews.Lock()
	defer previews.Unlock()
	id := strings.TrimSpace(req.PreviewID)
	staged, ok := previews.byID[id]
	if !ok || staged.storeDir != s.dir || time.Now().After(staged.preview.ExpiresAt) {
		return Record{}, errors.New("the preview has expired; preview the plugin again")
	}
	p := staged.preview
	if strings.TrimSpace(req.Name) != p.Name || strings.TrimSpace(req.Source) != p.Source.URL || strings.TrimSpace(req.Commit) != p.Source.Commit {
		return Record{}, errors.New("name, source and commit must be the preview's own")
	}
	record := staged.record
	record.InstalledAt = time.Now().UTC().Format(time.RFC3339)
	installed, err := s.adoptWith(record, staged.checkout, adoptOptions{replace: req.Replace, keepEnabled: req.KeepEnabled})
	if err != nil {
		return Record{}, err
	}
	_ = os.RemoveAll(staged.staging)
	delete(previews.byID, id)
	return installed, nil
}

func newPreviewID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "pp_" + hex.EncodeToString(b[:]), nil
}

func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	res, err := gitexec.Run(ctx, gitexec.Options{
		Dir:      dir,
		Args:     args,
		Priority: gitexec.PriorityHigh,
	})
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(res.Stdout), nil
}

// clonePreview fetches a preview's source over https through an SSRF-checked CONNECT proxy (tests replace it).
var clonePreview = clonePreviewWithSSRFProxy

func clonePreviewWithSSRFProxy(ctx context.Context, rawURL, dir string) error {
	proxy, err := startSSRFConnectProxy(nil)
	if err != nil {
		return err
	}
	defer proxy.Close()

	res, err := gitexec.Run(ctx, gitexec.Options{
		Env: filteredGitPreviewEnv(os.Environ()),
		Args: []string{
			"-c", "protocol.allow=never",
			"-c", "protocol.https.allow=always",
			"-c", "http.proxy=" + proxy.proxyURL,
			"-c", "http.noProxy=",
			"clone", "--depth", "1", "--", rawURL, dir,
		},
		Priority: gitexec.PriorityHigh,
		Combined: true,
	})
	if err != nil {
		if ssrfErr := proxy.ssrfErr(); ssrfErr != nil {
			return ssrfErr
		}
		msg := strings.TrimSpace(res.Combined)
		msg = strings.ReplaceAll(msg, proxy.proxyURL, "<ssrf-proxy>")
		return fmt.Errorf("git clone: %w: %s", err, msg)
	}
	return nil
}

func filteredGitPreviewEnv(base []string) []string {
	out := make([]string, 0, len(base)+4)
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "GIT_CONFIG_GLOBAL", "GIT_TERMINAL_PROMPT":
			continue
		}
		out = append(out, entry)
	}
	return append(out,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"NO_PROXY=",
		"no_proxy=",
	)
}

// clonePerson fetches a source the person typed themselves, as their own git would.
var clonePerson = func(ctx context.Context, url, dir string) error {
	return git(ctx, "", "clone", "--depth", "1", "--", url, dir)
}
