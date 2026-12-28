package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var jsExportIdentRE = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]{0,127}$`)

func validJSExportName(name string) bool {
	return jsExportIdentRE.MatchString(name)
}

// validateJSModuleEntry checks a relative .js or .mjs module entry path inside root:
// clean POSIX relative path, inside root (symlinks resolved), regular file <= maxChannelScriptBytes,
// and listed in listedFiles when hasFiles is true.
// candidateAbs is returned whenever insideRootExact succeeds so callers can watch missing files.
func validateJSModuleEntry(root, fieldLabel, rawEntry string, listedFiles []string, hasFiles bool) (entryRel string, candidateAbs string, err error) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(rawEntry), "./")
	entryRel, err = validateManifestFilePath(trimmed)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", fieldLabel, err)
	}
	if ext := strings.ToLower(path.Ext(entryRel)); ext != ".js" && ext != ".mjs" {
		return "", "", fmt.Errorf("%s %q must be a .js or .mjs module", fieldLabel, entryRel)
	}
	entryAbs, ok := insideRootExact(root, entryRel)
	if !ok {
		return "", "", fmt.Errorf("%s %q escapes plugin root", fieldLabel, entryRel)
	}
	realFile, err := filepath.EvalSymlinks(entryAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", entryAbs, fmt.Errorf("%s %q does not exist", fieldLabel, entryRel)
		}
		return "", entryAbs, fmt.Errorf("%s %q: %w", fieldLabel, entryRel, err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", entryAbs, fmt.Errorf("%s %q: %w", fieldLabel, entryRel, err)
	}
	realRoot = filepath.Clean(realRoot)
	if realFile != realRoot && !strings.HasPrefix(realFile, realRoot+string(filepath.Separator)) {
		return "", entryAbs, fmt.Errorf("%s %q leaves the plugin's folder", fieldLabel, entryRel)
	}
	info, err := os.Stat(realFile)
	if err != nil || !info.Mode().IsRegular() {
		return "", entryAbs, fmt.Errorf("%s %q does not exist as a regular file", fieldLabel, entryRel)
	}
	if info.Size() > maxChannelScriptBytes {
		return "", entryAbs, fmt.Errorf("%s %q exceeds %d bytes", fieldLabel, entryRel, maxChannelScriptBytes)
	}
	if hasFiles && !slices.Contains(listedFiles, entryRel) {
		return "", entryAbs, fmt.Errorf("%s %q is not listed in files", fieldLabel, entryRel)
	}
	return entryRel, entryAbs, nil
}

// ToolsSearchSpec configures tool_search deferral on a plugin's tools declaration.
type ToolsSearchSpec struct {
	Enabled bool `json:"enabled,omitempty"`
}

// ToolsSpec declares an embedded moejs module exporting custom tools (`tools` array + `execute`)
// registered as `plugin_<plugin>__<tool>`.
//
//	"tools": { "entry": "tools.js", "description": "...", "on_demand": true }
type ToolsSpec struct {
	Entry       string           `json:"entry"`
	Description string           `json:"description,omitempty"`
	OnDemand    bool             `json:"on_demand,omitempty"`
	ToolSearch  *ToolsSearchSpec `json:"tool_search,omitempty"`
}

// Deferred reports whether tools from this module should be marked Deferred (discoverable via
// tool_search or explicit $plugin_<name> references when tool search is active).
func (t *ToolsSpec) Deferred() bool {
	return t != nil && (t.OnDemand || (t.ToolSearch != nil && t.ToolSearch.Enabled))
}

const maxToolsDescriptionRunes = 1024

func parseManifestTools(root, manifestFile string, raw json.RawMessage, listedFiles []string, hasFiles bool) (*ToolsSpec, []string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, fmt.Errorf("%s: tools must be an object", manifestFile)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil {
		return nil, nil, fmt.Errorf("%s: tools must be an object: %w", manifestFile, err)
	}
	var in struct {
		Entry       *string          `json:"entry"`
		Description *string          `json:"description"`
		OnDemand    *bool            `json:"on_demand"`
		ToolSearch  *ToolsSearchSpec `json:"tool_search"`
	}
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return nil, nil, fmt.Errorf("%s: tools: %w", manifestFile, err)
	}
	if rawEntry, exists := rawMap["entry"]; !exists || len(bytes.TrimSpace(rawEntry)) == 0 || string(bytes.TrimSpace(rawEntry)) == "null" || in.Entry == nil {
		return nil, nil, fmt.Errorf("%s: tools.entry is required", manifestFile)
	}
	entryRel, candidateAbs, err := validateJSModuleEntry(root, manifestFile+": tools.entry", *in.Entry, listedFiles, hasFiles)
	var sources []string
	if candidateAbs != "" {
		sources = []string{candidateAbs}
	}
	if err != nil {
		return nil, sources, err
	}
	desc := ""
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
		if utf8.RuneCountInString(desc) > maxToolsDescriptionRunes {
			return nil, sources, fmt.Errorf("%s: tools.description exceeds %d characters", manifestFile, maxToolsDescriptionRunes)
		}
	}
	spec := &ToolsSpec{
		Entry:       entryRel,
		Description: desc,
	}
	if in.OnDemand != nil {
		spec.OnDemand = *in.OnDemand
	}
	if in.ToolSearch != nil {
		spec.ToolSearch = &ToolsSearchSpec{Enabled: in.ToolSearch.Enabled}
	}
	return spec, sources, nil
}
